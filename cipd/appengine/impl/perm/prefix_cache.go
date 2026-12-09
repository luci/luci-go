// Copyright 2026 The LUCI Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package perm

import (
	"context"

	"go.chromium.org/luci/common/logging"

	"go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/appengine/impl/prefixcfg"
)

// PrefixCache evaluates permissions against a single prefix and its resolved
// configuration, lazily caching legacy PrefixMetadata and role evaluations for
// `prefix`.
type PrefixCache struct {
	pcache  *Cache
	prefix  string
	cfg     *prefixcfg.Entry
	hasRole func(repopb.Role) (bool, error)

	writeAllowedComputed bool
	writeAllowedValue    bool
	gotMeta              bool
	metas                []*repopb.PrefixMetadata
	checkedRoles         boolCache[repopb.Role]
}

// SetHasRoleFunc overrides legacy role evaluation on `p` with `hasRole`
// (avoiding per-prefix GetMetadata calls during multi-tree prefix walks).
//
// If (and only if) a permission lookup requires falling back to legacy ACLs,
// this function will be invoked to determine if the current identity has
// this role. This laziness is important, because if the ACL checks have
// legacy fallback disabled, we never have to read metadata from the datastore
// at all.
//
// Resets any previously cached checked roles.
func (p *PrefixCache) SetHasRoleFunc(hasRole func(repopb.Role) (bool, error)) *PrefixCache {
	p.hasRole = hasRole
	p.checkedRoles = nil
	return p
}

func (p *PrefixCache) writeAllowed() bool {
	if !p.writeAllowedComputed {
		p.writeAllowedValue = IsWriteAllowed(p.pcache.ident, p.cfg)
		p.writeAllowedComputed = true
	}
	return p.writeAllowedValue
}

// Prefix returns the CIPD package prefix this PrefixCache is bound to.
func (p *PrefixCache) Prefix() string { return p.prefix }

// Config returns the resolved [prefixcfg.Entry] this PrefixCache is bound to.
func (p *PrefixCache) Config() *prefixcfg.Entry { return p.cfg }

// GetMetadata returns the inherited PrefixMetadata for `p.prefix`, fetching
// and caching it on first call.
func (p *PrefixCache) GetMetadata(ctx context.Context) ([]*repopb.PrefixMetadata, error) {
	if !p.gotMeta {
		metas, err := p.pcache.metaSvc.GetMetadata(ctx, p.prefix)
		if err != nil {
			return nil, err
		}
		p.metas = metas
		p.gotMeta = true
	}
	return p.metas, nil
}

// HasRole checks if the caller has the given legacy role on `p.prefix`,
// exploiting role implication (OWNER => WRITER => READER) across cached
// evaluations.
func (p *PrefixCache) HasRole(ctx context.Context, role repopb.Role) (bool, error) {
	if role <= repopb.Role_ROLE_UNSPECIFIED || role > repopb.Role_OWNER {
		return false, nil
	}

	for cachedRole, cachedHas := range p.checkedRoles {
		if cachedHas && cachedRole >= role {
			return true, nil
		}
		if !cachedHas && cachedRole <= role {
			return false, nil
		}
	}

	return p.checkedRoles.getOrCompute(role, func() (bool, error) {
		// NOTE: HasRole redundantly checks [IsWriteAllowed], but we need to
		// double check in the case where hasRole is set anyway, so we may
		// as well look at our pre-computed `writeAllowed` in all cases.
		if role != repopb.Role_READER && !p.writeAllowed() {
			return false, nil
		}
		if p.hasRole != nil {
			return p.hasRole(role)
		}
		metas, err := p.GetMetadata(ctx)
		if err != nil {
			return false, err
		}
		ok, _, err := HasRole(ctx, p.cfg, metas, role)
		return ok, err
	})
}

// CanDiagnose checks to see if the caller is allowed to diagnose ACL problems.
//
// This is based on [DiagnoseACL].
func (p *PrefixCache) CanDiagnose(ctx context.Context) (bool, error) {
	grant, _, err := p.CheckOne(ctx, DiagnoseACL)
	return grant.Valid(), err
}

// CheckOne checks to see if the current identity has `perm`, returning the
// [Grant] explaining how it was granted (or an invalid [Grant] if denied).
//
// The realm (if any) is implied by the `prefix` that this PrefixCache is
// bound to.
func (p *PrefixCache) CheckOne(ctx context.Context, perm Permission) (grant Grant, policyReject bool, err error) {
	if perm.core.isWrite && !p.writeAllowed() {
		return Grant{}, true, nil
	}

	if grant, err = p.pcache.HasPerm(ctx, p.cfg.Global, p.cfg.Realm, perm); grant.Valid() || err != nil {
		return grant, false, err
	}

	if p.cfg.Service.EnableLegacyAclFallback {
		has, err := p.HasRole(ctx, perm.core.role)
		if err != nil {
			return Grant{}, false, err
		}
		if has {
			if p.cfg.Realm != "" {
				// Only log this if there actually was a Realm we checked against
				// above, otherwise as we start rolling this out this will generate
				// incredible amounts of spam.
				logging.Debugf(ctx, "PrefixCache.CheckOne(prefix=%q, perm=%s): realm=%q: granted via legacy fallback", p.prefix, perm, p.cfg.Realm)
			}
			return Grant{Kind: GrantLegacyRole}, false, nil
		}
	}

	return Grant{}, false, nil
}

// CheckSet checks all permissions in `perms` against global write policy,
// group membership, realm permissions, and (if enabled) legacy role fallback.
//
// Granted permissions are returned in `granted`.
// Any missing permissions are returned in `missing`.
func (p *PrefixCache) CheckSet(ctx context.Context, perms Set) (granted Grants, missing *MissingPerms, err error) {
	missing = &MissingPerms{pchk: p}
	for perm := range perms {
		grant, policyReject, err := p.CheckOne(ctx, perm)
		if err != nil {
			return nil, nil, err
		}
		if grant.Valid() {
			granted.Add(perm, grant)
		} else if policyReject {
			missing.deniedByPolicy.Add(perm)
		} else {
			missing.deniedByACL.Add(perm)
		}
	}
	return granted, missing, nil
}

// Check verifies that the current user has all `required` permissions on
// `p.prefix`, and evaluates any `optional` permissions if `required` succeeds.
//
// Granted permissions are returned in `granted`.
//
// Panics if `required` is non-nil but resolves to an empty [Set] (pass untyped
// `nil` when no required permissions are needed).
func (p *PrefixCache) Check(ctx context.Context, required, optional Checkable) (granted Grants, err error) {
	if required != nil {
		allRequired := required.Perms()
		if len(allRequired) == 0 {
			panic("required Checkable must not resolve to an empty Set (pass untyped nil if no permissions are required)")
		}
		var grantedReq Grants
		var missingRequired *MissingPerms
		if grantedReq, missingRequired, err = p.CheckSet(ctx, allRequired); err != nil {
			return nil, err
		}
		if err = missingRequired.AsError(ctx); err != nil {
			return nil, err
		}
		granted = grantedReq
	}

	if optional != nil {
		if allOptional := optional.Perms(); len(allOptional) > 0 {
			var grantedOpt Grants
			if grantedOpt, _, err = p.CheckSet(ctx, allOptional); err != nil {
				return nil, err
			}
			granted.Update(grantedOpt)
		}
	}

	return granted, nil
}
