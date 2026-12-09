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
	"maps"

	"go.chromium.org/luci/cipd/api/cipd/v1/repopb"
)

// GrantKind identifies the authorization mechanism that granted a [Permission].
type GrantKind uint8

const (
	// GrantNone indicates no grant (e.g. a denied check).
	GrantNone GrantKind = iota

	// GrantGlobalGroup indicates the permission was granted via membership in a
	// configured GlobalACLs group from prefixes.cfg.
	GrantGlobalGroup

	// GrantRealm indicates the permission was granted via a LUCI Realm binding.
	GrantRealm

	// GrantLegacyRole indicates the permission was granted via legacy Datastore
	// ACL fallback.
	GrantLegacyRole
)

// Grant describes how a [Permission] was granted to a caller (first matching
// source in evaluation order: GlobalGroup -> Realm -> LegacyRole).
type Grant struct {
	Kind GrantKind

	// Value identifies the granting source:
	//   - GrantGlobalGroup: CRIA group name from prefixes.cfg GlobalACLs.
	//   - GrantRealm: "<project>:<realm>" name.
	//   - GrantLegacyRole / GrantNone: "".
	Value string
}

// Valid reports whether this Grant represents an active permission grant.
func (g Grant) Valid() bool {
	return g.Kind != GrantNone
}

// ToProto converts this Grant into its protobuf representation.
//
// If `diagnose` is false, returns `nil`.
func (g Grant) ToProto(diagnose bool) *repopb.Permissions_Grant {
	if !diagnose {
		return nil
	}
	switch g.Kind {
	case GrantGlobalGroup:
		return &repopb.Permissions_Grant{
			Source: &repopb.Permissions_Grant_GlobalGroup{GlobalGroup: g.Value},
		}
	case GrantRealm:
		return &repopb.Permissions_Grant{
			Source: &repopb.Permissions_Grant_Realm{Realm: g.Value},
		}
	case GrantLegacyRole:
		return &repopb.Permissions_Grant{
			Source: &repopb.Permissions_Grant_LegacyRole{LegacyRole: true},
		}
	default:
		return nil
	}
}

// Grants maps [Permission]s to the valid [Grant] explaining how it was
// granted.
//
// Returned by [PrefixCache.Check] and [PrefixCache.CheckSet].
type Grants map[Permission]Grant

// Has reports whether `c` is present in `g`.
func (g Grants) Has(c Permission) bool {
	_, ok := g[c]
	return ok
}

// Add records `c` with its [Grant] in `g`.
//
// Ignores invalid permissions or invalid [Grant]s.
// If `g` is nil, this allocates a new map.
func (g *Grants) Add(c Permission, grant Grant) {
	if c.core == nil || !grant.Valid() {
		return
	}
	if *g == nil {
		*g = Grants{c: grant}
	} else {
		(*g)[c] = grant
	}
}

// Update incorporates `other` into `g`.
//
// If `g` is nil, this makes a copy of `other`.
func (g *Grants) Update(other Grants) {
	if len(other) == 0 {
		return
	}
	if *g == nil {
		*g = maps.Clone(other)
	} else {
		maps.Copy(*g, other)
	}
}

// Set returns the granted permissions as a [Set] (discarding grant origins).
// Returns nil if `g` is nil.
func (g Grants) Set() Set {
	if g == nil {
		return nil
	}
	ret := make(Set, len(g))
	for p := range g {
		ret.Add(p)
	}
	return ret
}
