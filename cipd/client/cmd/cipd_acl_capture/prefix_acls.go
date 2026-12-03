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

package main

import (
	"context"
	"slices"

	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
)

// prefixACLs is a pair of CIPD prefix and principal -> max role.
type prefixACLs struct {
	prefix string
	// "group:<name>" or "user:<email>" -> max role
	principalRole map[principal]repopb.Role
}

func newPrefixACLs(prefix string) *prefixACLs {
	return &prefixACLs{
		prefix:        prefix,
		principalRole: map[principal]repopb.Role{},
	}
}

func (acl *prefixACLs) empty() bool {
	return acl == nil || len(acl.principalRole) == 0
}

// trimAncestorACLs removes any principals from `acl` whose role in `ancestor`
// is >= their role in `acl`.
func (acl *prefixACLs) trimAncestorACLs(ancestor *prefixACLs) {
	if acl.empty() || ancestor.empty() {
		return
	}
	for p, role := range acl.principalRole {
		if ancestor.principalRole[p] >= role {
			delete(acl.principalRole, p)
		}
	}
}

// addMetadata records all ACL entries from `md`.
func (acl *prefixACLs) addMetadata(ctx context.Context, md *repopb.PrefixMetadata) {
	for _, entry := range md.Acls {
		for _, principal := range entry.Principals {
			acl.add(ctx, entry.Role, principal)
		}
	}
}

// add records that `principal` has the given `role`.
//
// This will ignore the add of administrators as OWNER, as well as
// granting a principal a lower role than one it already has.
func (acl *prefixACLs) add(ctx context.Context, role repopb.Role, principalStr string) {
	// Skip the hardcoded root OWNER group:administrators.
	if role == repopb.Role_OWNER && principalStr == "group:administrators" {
		return
	}

	p := principalFromStr(ctx, principalStr)
	if p != nil {
		acl.principalRole[p] = max(acl.principalRole[p], role)
	}
}

type roleBinding struct {
	groups []string
	users  []string
}

// byRole flops acl.principalRole to return role->principals
func (acl *prefixACLs) byRole() map[repopb.Role]*roleBinding {
	if acl.empty() {
		return nil
	}
	ret := map[repopb.Role]*roleBinding{}
	ensure := func(r repopb.Role) *roleBinding {
		b := ret[r]
		if b == nil {
			b = &roleBinding{}
			ret[r] = b
		}
		return b
	}
	for p, r := range acl.principalRole {
		b := ensure(r)
		switch x := p.(type) {
		case groupPrincipal:
			b.groups = append(b.groups, string(x))
		case userPrincipal:
			b.users = append(b.users, string(x))
		default:
			panic("impossible")
		}
	}
	for _, b := range ret {
		slices.Sort(b.groups)
		slices.Sort(b.users)
	}
	return ret
}
