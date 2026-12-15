// Copyright 2018 The LUCI Authors.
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

package cipd

import (
	"slices"
	"time"

	"go.chromium.org/luci/common/errors"

	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/common/cipderr"
)

// Helper structs and functions for working with package ACLs.

// PackageACLChangeAction defines a flavor of PackageACLChange.
//
// Used by ModifyACL.
type PackageACLChangeAction string

const (
	// GrantRole is used in PackageACLChange to request a role to be granted.
	GrantRole PackageACLChangeAction = "GRANT"
	// RevokeRole is used in PackageACLChange to request a role to be revoked.
	RevokeRole PackageACLChangeAction = "REVOKE"
)

// PackageACL is per package path per role access control list that is a part of
// larger overall ACL: ACL for package "a/b/c" is a union of PackageACLs for "a"
// "a/b" and "a/b/c".
type PackageACL struct {
	// PackagePath is a package subpath this ACL is defined for.
	PackagePath string `json:"package_path"`
	// Role is a role that listed users have, e.g. 'READER', 'WRITER', ...
	Role string `json:"role"`
	// Principals list users and groups granted the role.
	Principals []string `json:"principals"`
	// ModifiedBy specifies who modified the list the last time.
	ModifiedBy string `json:"modified_by"`
	// ModifiedTs is a timestamp when the list was modified the last time.
	ModifiedTs UnixTime `json:"modified_ts"`
}

// PackageACLChange is a mutation to some package ACL.
type PackageACLChange struct {
	// Action defines what action to perform: GrantRole or RevokeRole.
	Action PackageACLChangeAction
	// Role to grant or revoke to a user or group, see Role enum repo.proto.
	Role string
	// Principal is a user or a group to grant or revoke a role for.
	Principal string
}

// PrefixPermissions describes the caller's permissions and access control
// metadata for a package prefix, as returned by Client.FetchPermissions.
type PrefixPermissions struct {
	// OwningLUCIProject is the LUCI project owning this prefix, if any.
	// Only populated if the caller has `cipd.packages.diagnoseACL`.
	OwningLUCIProject string `json:"owning_luci_project,omitempty"`

	// Realm is the globally scoped LUCI realm (e.g. "<project>:<realm>")
	// governing this prefix, if any.
	// Only populated if the caller has `cipd.packages.diagnoseACL`.
	Realm string `json:"realm,omitempty"`

	// LegacyACLsDisabled is true if legacy ACL fallback is disabled for this
	// prefix. Only populated if the caller has `cipd.packages.diagnoseACL`.
	LegacyACLsDisabled bool `json:"legacy_acls_disabled,omitempty"`

	// LegacyACLWritesDisabled is true if legacy ACL writes are disabled for this
	// prefix (either explicitly via `disable_legacy_acl_write` or implicitly
	// because LegacyACLsDisabled is true).
	//
	// Only populated if the caller has `cipd.packages.diagnoseACL`.
	LegacyACLWritesDisabled bool `json:"legacy_acl_writes_disabled,omitempty"`

	// Grants maps each CIPD permission granted to the caller in this prefix to
	// how it was granted (first matching source: GlobalGroup -> Realm ->
	// LegacyRole). Absent keys indicate ungranted permissions. Grant details are
	// only populated if the caller has `cipd.packages.diagnoseACL`; otherwise
	// entries have an empty PermissionGrant.
	Grants map[string]PermissionGrant `json:"grants,omitempty"`
}

// Has reports whether the caller has `perm` in this prefix.
func (p *PrefixPermissions) Has(perm string) bool {
	if p == nil {
		return false
	}
	_, ok := p.Grants[perm]
	return ok
}

// PermissionGrant describes how a specific permission was granted to the
// caller. At most one source field (GlobalGroup, Realm, or LegacyRole) is set;
// all fields are empty when grant origins are redacted.
type PermissionGrant struct {
	// GlobalGroup is the global ACL group from prefixes.cfg that granted the
	// permission.
	GlobalGroup string `json:"global_group,omitempty"`

	// Realm is the LUCI Realm binding (e.g. "<project>:<realm>") that granted
	// the permission.
	Realm string `json:"realm,omitempty"`

	// LegacyRole is true if the permission was granted via legacy Datastore ACL
	// fallback.
	LegacyRole bool `json:"legacy_role,omitempty"`
}

func permissionsFromProto(p *repopb.Permissions) *PrefixPermissions {
	if p == nil {
		return &PrefixPermissions{}
	}
	out := &PrefixPermissions{
		OwningLUCIProject:       p.OwningLuciProject,
		Realm:                   p.Realm,
		LegacyACLsDisabled:      p.LegacyAclsDisabled,
		LegacyACLWritesDisabled: p.LegacyAclWritesDisabled,
	}
	if len(p.Grants) > 0 {
		out.Grants = make(map[string]PermissionGrant, len(p.Grants))
		for permName, g := range p.Grants {
			var pg PermissionGrant
			if g != nil {
				switch src := g.Source.(type) {
				case *repopb.Permissions_Grant_GlobalGroup:
					pg.GlobalGroup = src.GlobalGroup
				case *repopb.Permissions_Grant_Realm:
					pg.Realm = src.Realm
				case *repopb.Permissions_Grant_LegacyRole:
					pg.LegacyRole = src.LegacyRole
				}
			}
			out.Grants[permName] = pg
		}
	}
	return out
}

// prefixMetadataToACLs extracts ACLs for a prefix and all its parent prefixes
// from the prefix's metadata.
func prefixMetadataToACLs(m *repopb.InheritedPrefixMetadata) (out []PackageACL) {
	for _, p := range m.PerPrefixMetadata {
		var acls []PackageACL
		for _, acl := range p.Acls {
			role := acl.Role.String()
			found := false
			for i, existing := range acls {
				if existing.Role == role {
					acls[i].Principals = append(acls[i].Principals, acl.Principals...)
					found = true
					break
				}
			}
			if !found {
				var t time.Time
				if p.UpdateTime.IsValid() {
					t = p.UpdateTime.AsTime()
				}
				acls = append(acls, PackageACL{
					PackagePath: p.Prefix,
					Role:        role,
					Principals:  acl.Principals,
					ModifiedBy:  p.UpdateUser,
					ModifiedTs:  UnixTime(t),
				})
			}
		}
		out = append(out, acls...)
	}
	return
}

// mutateACLs applies changes to ACLs in the prefix metadata.
//
// Returns true if made some changes (even if ultimately failed), false if not.
func mutateACLs(meta *repopb.PrefixMetadata, changes []PackageACLChange) (dirty bool, err error) {
	for _, ch := range changes {
		role := repopb.Role(repopb.Role_value[ch.Role])
		if role == 0 {
			return dirty, cipderr.BadArgument.Apply(errors.Fmt("unrecognized role %q, not in the API definition", ch.Role))
		}
		changed := false
		switch ch.Action {
		case GrantRole:
			changed = grantRole(meta, role, ch.Principal)
		case RevokeRole:
			changed = revokeRole(meta, role, ch.Principal)
		default:
			return dirty, cipderr.BadArgument.Apply(errors.Fmt("unrecognized PackageACLChangeAction %q", ch.Action))
		}
		dirty = dirty || changed
	}
	return
}

func grantRole(m *repopb.PrefixMetadata, role repopb.Role, principal string) bool {
	var roleACL *repopb.PrefixMetadata_ACL
	for _, acl := range m.Acls {
		if acl.Role != role {
			continue
		}
		if slices.Contains(acl.Principals, principal) {
			return false // already have it
		}
		roleACL = acl
	}

	if roleACL != nil {
		// Append to the existing ACL.
		roleACL.Principals = append(roleACL.Principals, principal)
	} else {
		// Add new ACL for this role, this is the first one.
		m.Acls = append(m.Acls, &repopb.PrefixMetadata_ACL{
			Role:       role,
			Principals: []string{principal},
		})
	}

	return true
}

func revokeRole(m *repopb.PrefixMetadata, role repopb.Role, principal string) bool {
	dirty := false
	for _, acl := range m.Acls {
		if acl.Role != role {
			continue
		}
		filtered := acl.Principals[:0]
		for _, p := range acl.Principals {
			if p != principal {
				filtered = append(filtered, p)
			}
		}
		if len(filtered) != len(acl.Principals) {
			acl.Principals = filtered
			dirty = true
		}
	}

	if !dirty {
		return false
	}

	// Kick out empty ACL entries.
	acls := m.Acls[:0]
	for _, acl := range m.Acls {
		if len(acl.Principals) != 0 {
			acls = append(acls, acl)
		}
	}
	if len(acls) == 0 {
		m.Acls = nil
	} else {
		m.Acls = acls
	}
	return true
}
