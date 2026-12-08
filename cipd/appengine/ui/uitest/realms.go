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

package uitest

import (
	"maps"
	"slices"
	"strings"

	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/errors"
	realmsconf "go.chromium.org/luci/common/proto/realms"
	"go.chromium.org/luci/server/auth/authdb"
	"go.chromium.org/luci/server/auth/realms"
	"go.chromium.org/luci/server/auth/service/protocol"
)

const fakeAuthServiceURL = "https://auth.example.com"

var predefinedCIPDRoles = func() map[string][]string {
	reader := []string{
		"cipd.packages.diagnoseACL",
		"cipd.packages.listInstances",
		"cipd.packages.listRefs",
		"cipd.packages.readInstanceData",
		"cipd.packages.readInstanceInfo",
		"cipd.packages.readInstanceMetadata",
		"cipd.packages.readInstanceProcessors",
		"cipd.packages.readInstanceTags",
		"cipd.packages.resolveVersion",
	}
	writer := append(slices.Clone(reader),
		"cipd.packages.detachRef",
		"cipd.packages.writeInstance",
		"cipd.packages.writeInstanceMetadata",
		"cipd.packages.writeInstanceTag",
		"cipd.packages.writeRef",
	)
	owner := append(slices.Clone(writer),
		"cipd.packages.detachInstanceMetadata",
		"cipd.packages.detachInstanceTag",
		"cipd.packages.hide",
		"cipd.packages.readLegacyRoles",
	)
	return map[string][]string{
		"role/cipd.reader": reader,
		"role/cipd.writer": writer,
		"role/cipd.owner":  owner,
	}
}()

// buildSnapshotDB compiles groups.json and per-project realms.cfg definitions
// into a validated authdb.SnapshotDB.
func buildSnapshotDB(groups map[string][]string, projectRealms map[string]*realmsconf.RealmsCfg, users stringset.Set, authServiceURL string) (*authdb.SnapshotDB, error) {
	registered := realms.RegisteredPermissions()
	knownPerms := stringset.New(len(registered))
	for p := range registered {
		knownPerms.Add(p.Name())
	}
	sortedPermNames := knownPerms.ToSortedSlice()
	permIndex := make(map[string]uint32, len(sortedPermNames))
	protoPerms := make([]*protocol.Permission, len(sortedPermNames))
	for i, name := range sortedPermNames {
		permIndex[name] = uint32(i)
		protoPerms[i] = &protocol.Permission{Name: name}
	}

	var protoConds []*protocol.Condition
	condIndex := make(map[string]uint32)
	internCondition := func(c *realmsconf.Condition) (uint32, error) {
		r := c.GetRestrict()
		if r == nil || r.Attribute == "" {
			return 0, errors.New("unsupported or empty condition in realms.cfg")
		}
		vals := stringset.NewFromSlice(r.Values...).ToSortedSlice()
		key := r.Attribute + "\x00" + strings.Join(vals, "\x00")
		if idx, ok := condIndex[key]; ok {
			return idx, nil
		}
		idx := uint32(len(protoConds))
		protoConds = append(protoConds, &protocol.Condition{
			Op: &protocol.Condition_Restrict{
				Restrict: &protocol.Condition_AttributeRestriction{
					Attribute: r.Attribute,
					Values:    vals,
				},
			},
		})
		condIndex[key] = idx
		return idx, nil
	}

	var protoRealms []*protocol.Realm
	for _, proj := range slices.Sorted(maps.Keys(projectRealms)) {
		cfg := projectRealms[proj]
		roles, err := resolveProjectRoles(cfg, knownPerms)
		if err != nil {
			return nil, errors.Fmt("project %q: %w", proj, err)
		}

		byName := make(map[string]*realmsconf.Realm, len(cfg.GetRealms())+1)
		for _, r := range cfg.GetRealms() {
			if _, dup := byName[r.Name]; dup {
				return nil, errors.Fmt("project %q: duplicate realm %q", proj, r.Name)
			}
			byName[r.Name] = r
		}
		if _, hasRoot := byName[realms.RootRealm]; !hasRoot {
			byName[realms.RootRealm] = &realmsconf.Realm{Name: realms.RootRealm}
		}

		// Collect inherited bindings per realm with cycle detection.
		resolvedBindings := make(map[string][]*realmsconf.Binding, len(byName))
		visiting := make(map[string]bool, len(byName))
		var collectRealm func(name string) ([]*realmsconf.Binding, error)
		collectRealm = func(name string) ([]*realmsconf.Binding, error) {
			if b, ok := resolvedBindings[name]; ok {
				return b, nil
			}
			r, ok := byName[name]
			if !ok {
				return nil, errors.Fmt("unknown extended realm %q", name)
			}
			if visiting[name] {
				return nil, errors.Fmt("cycle in realm extends involving %q", name)
			}
			visiting[name] = true

			var parents []string
			if name != realms.RootRealm {
				parents = append(parents, realms.RootRealm)
			}
			for _, ext := range r.GetExtends() {
				if ext != realms.RootRealm {
					parents = append(parents, ext)
				}
			}

			var out []*realmsconf.Binding
			for _, p := range parents {
				pb, err := collectRealm(p)
				if err != nil {
					return nil, err
				}
				out = append(out, pb...)
			}
			out = append(out, r.GetBindings()...)

			delete(visiting, name)
			resolvedBindings[name] = out
			return out, nil
		}

		for _, rName := range slices.Sorted(maps.Keys(byName)) {
			rawBindings, err := collectRealm(rName)
			if err != nil {
				return nil, errors.Fmt("project %q realm %q: %w", proj, rName, err)
			}

			var compiled []*protocol.Binding
			for _, b := range rawBindings {
				rolePerms, ok := roles[b.Role]
				if !ok {
					return nil, errors.Fmt("project %q realm %q: unknown role %q", proj, rName, b.Role)
				}
				if len(rolePerms) == 0 || len(b.Principals) == 0 {
					continue
				}

				pIdxs := make([]uint32, 0, len(rolePerms))
				for _, pName := range rolePerms {
					pIdxs = append(pIdxs, permIndex[pName])
				}
				slices.Sort(pIdxs)

				var cIdxs []uint32
				if len(b.Conditions) > 0 {
					seenConds := make(map[uint32]struct{}, len(b.Conditions))
					for _, c := range b.Conditions {
						cIdx, err := internCondition(c)
						if err != nil {
							return nil, errors.Fmt("project %q realm %q: %w", proj, rName, err)
						}
						seenConds[cIdx] = struct{}{}
					}
					cIdxs = slices.Sorted(maps.Keys(seenConds))
				}

				principals := stringset.NewFromSlice(b.Principals...).ToSortedSlice()
				for _, pr := range principals {
					recordUserPrincipal(users, pr)
				}

				compiled = append(compiled, &protocol.Binding{
					Permissions: pIdxs,
					Conditions:  cIdxs,
					Principals:  principals,
				})
			}

			protoRealms = append(protoRealms, &protocol.Realm{
				Name:     realms.Join(proj, rName),
				Bindings: compiled,
			})
		}
	}

	protoGroups := make([]*protocol.AuthGroup, 0, len(groups))
	for _, gName := range slices.Sorted(maps.Keys(groups)) {
		var members, globs, nested []string
		for _, entry := range groups[gName] {
			switch {
			case strings.HasPrefix(entry, "group:"):
				nested = append(nested, strings.TrimPrefix(entry, "group:"))
			case strings.Contains(entry, "*"):
				globs = append(globs, entry)
			default:
				if !strings.Contains(entry, ":") && strings.Contains(entry, "@") {
					entry = "user:" + entry
				}
				recordUserPrincipal(users, entry)
				members = append(members, entry)
			}
		}
		slices.Sort(members)
		slices.Sort(globs)
		slices.Sort(nested)
		protoGroups = append(protoGroups, &protocol.AuthGroup{
			Name:    gName,
			Members: members,
			Globs:   globs,
			Nested:  nested,
		})
	}

	db, err := authdb.NewSnapshotDB(&protocol.AuthDB{
		Groups: protoGroups,
		Realms: &protocol.Realms{
			ApiVersion:  1,
			Permissions: protoPerms,
			Conditions:  protoConds,
			Realms:      protoRealms,
		},
	}, authServiceURL, 1, true)
	if err != nil {
		return nil, errors.Fmt("building SnapshotDB: %w", err)
	}
	return db, nil
}

func resolveProjectRoles(cfg *realmsconf.RealmsCfg, knownPerms stringset.Set) (map[string][]string, error) {
	customByName := make(map[string]*realmsconf.CustomRole, len(cfg.GetCustomRoles()))
	for _, cr := range cfg.GetCustomRoles() {
		if _, dup := customByName[cr.Name]; dup {
			return nil, errors.Fmt("duplicate custom role %q", cr.Name)
		}
		customByName[cr.Name] = cr
	}

	resolved := make(map[string][]string, len(predefinedCIPDRoles)+len(customByName))
	for k, v := range predefinedCIPDRoles {
		for _, p := range v {
			if !knownPerms.Has(p) {
				return nil, errors.Fmt("predefined role %q references unregistered permission %q", k, p)
			}
		}
		resolved[k] = slices.Clone(v)
	}

	visiting := make(map[string]bool, len(customByName))
	var resolve func(name string) ([]string, error)
	resolve = func(name string) ([]string, error) {
		if perms, ok := resolved[name]; ok {
			return perms, nil
		}
		cr, ok := customByName[name]
		if !ok {
			return nil, errors.Fmt("unknown role %q", name)
		}
		if visiting[name] {
			return nil, errors.Fmt("cycle in custom role extends involving %q", name)
		}
		visiting[name] = true

		set := stringset.New(len(cr.Permissions))
		for _, p := range cr.Permissions {
			if !knownPerms.Has(p) {
				return nil, errors.Fmt("custom role %q references unknown permission %q", name, p)
			}
			set.Add(p)
		}
		for _, ext := range cr.Extends {
			extPerms, err := resolve(ext)
			if err != nil {
				return nil, err
			}
			set.AddAll(extPerms)
		}

		delete(visiting, name)
		out := set.ToSortedSlice()
		resolved[name] = out
		return out, nil
	}

	for name := range customByName {
		if _, err := resolve(name); err != nil {
			return nil, err
		}
	}
	return resolved, nil
}

func recordUserPrincipal(users stringset.Set, principal string) {
	if email, ok := strings.CutPrefix(principal, "user:"); ok && email != "" {
		users.Add(email)
	}
}
