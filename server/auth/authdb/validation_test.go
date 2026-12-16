// Copyright 2015 The LUCI Authors.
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

package authdb

import (
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/server/auth/authdb/internal/realmset"
	"go.chromium.org/luci/server/auth/service/protocol"
)

func TestValidation(t *testing.T) {
	t.Parallel()

	validate := func(db *protocol.AuthDB) error {
		_, err := NewSnapshotDB(db, "", 0, true)
		return err
	}

	t.Run("Works", func(t *testing.T) {
		assert.Loosely(t, validate(&protocol.AuthDB{}), should.BeNil)
		assert.Loosely(t, validate(&protocol.AuthDB{
			Groups: []*protocol.AuthGroup{
				{Name: "group"},
			},
			IpWhitelists: []*protocol.AuthIPWhitelist{
				{Name: "IP allowlist"},
			},
		}), should.BeNil)
	})

	t.Run("Bad group", func(t *testing.T) {
		assert.Loosely(t, validate(&protocol.AuthDB{
			Groups: []*protocol.AuthGroup{
				{
					Name:    "group",
					Members: []string{"bad identity"},
				},
			},
		}), should.ErrLike("invalid identity"))
	})

	t.Run("Bad IP allowlist", func(t *testing.T) {
		assert.Loosely(t, validate(&protocol.AuthDB{
			IpWhitelists: []*protocol.AuthIPWhitelist{
				{
					Name:    "IP allowlist",
					Subnets: []string{"not a subnet"},
				},
			},
		}), should.ErrLike("bad IP allowlist"))
	})

	t.Run("Bad SecurityConfig", func(t *testing.T) {
		assert.Loosely(t, validate(&protocol.AuthDB{
			SecurityConfig: []byte("not a serialized proto"),
		}), should.ErrLike("failed to deserialize SecurityConfig"))
	})
}

func TestValidateAuthGroup(t *testing.T) {
	t.Parallel()

	t.Run("validateAuthGroup works", func(t *testing.T) {
		groups := map[string]*protocol.AuthGroup{
			"group1": {
				Name:    "group1",
				Members: []string{"user:abc@example.com"},
				Globs:   []string{"service:*"},
				Nested:  []string{"group2"},
			},
			"group2": {
				Name: "group2",
			},
		}
		assert.Loosely(t, validateAuthGroup("group1", groups), should.BeNil)
	})

	t.Run("validateAuthGroup bad identity", func(t *testing.T) {
		groups := map[string]*protocol.AuthGroup{
			"group1": {
				Name:    "group1",
				Members: []string{"blah"},
			},
		}
		assert.Loosely(t, validateAuthGroup("group1", groups), should.ErrLike("invalid identity"))
	})

	t.Run("validateAuthGroup bad glob", func(t *testing.T) {
		groups := map[string]*protocol.AuthGroup{
			"group1": {
				Name:  "group1",
				Globs: []string{"blah"},
			},
		}
		assert.Loosely(t, validateAuthGroup("group1", groups), should.ErrLike("invalid glob"))
	})

	t.Run("validateAuthGroup missing nested group", func(t *testing.T) {
		groups := map[string]*protocol.AuthGroup{
			"group1": {
				Name:   "group1",
				Nested: []string{"missing"},
			},
		}
		assert.Loosely(t, validateAuthGroup("group1", groups), should.ErrLike("unknown nested group"))
	})

	t.Run("validateAuthGroup dependency cycle", func(t *testing.T) {
		groups := map[string]*protocol.AuthGroup{
			"group1": {
				Name:   "group1",
				Nested: []string{"group1"},
			},
		}
		assert.Loosely(t, validateAuthGroup("group1", groups), should.ErrLike("dependency cycle found"))
	})
}

type groupGraph map[string][]string

func TestFindGroupCycle(t *testing.T) {
	t.Parallel()

	call := func(groups groupGraph) []string {
		asProto := make(map[string]*protocol.AuthGroup)
		for k, v := range groups {
			asProto[k] = &protocol.AuthGroup{
				Name:   k,
				Nested: v,
			}
		}
		return findGroupCycle("start", asProto)
	}

	t.Run("Empty", func(t *testing.T) {
		assert.Loosely(t, call(groupGraph{"start": nil}), should.BeEmpty)
	})

	t.Run("No cycles", func(t *testing.T) {
		assert.Loosely(t, call(groupGraph{
			"start": []string{"A"},
			"A":     []string{"B"},
			"B":     []string{"C"},
		}), should.BeEmpty)
	})

	t.Run("Self reference", func(t *testing.T) {
		assert.Loosely(t, call(groupGraph{
			"start": []string{"start"},
		}), should.Match([]string{"start"}))
	})

	t.Run("Simple cycle", func(t *testing.T) {
		assert.Loosely(t, call(groupGraph{
			"start": []string{"A"},
			"A":     []string{"start"},
		}), should.Match([]string{"start", "A"}))
	})

	t.Run("Long cycle", func(t *testing.T) {
		assert.Loosely(t, call(groupGraph{
			"start": []string{"A"},
			"A":     []string{"B"},
			"B":     []string{"C"},
			"C":     []string{"start"},
		}), should.Match([]string{"start", "A", "B", "C"}))
	})

	t.Run("Diamond no cycles", func(t *testing.T) {
		assert.Loosely(t, call(groupGraph{
			"start": []string{"A1", "A2"},
			"A1":    []string{"B"},
			"A2":    []string{"B"},
			"B":     nil,
		}), should.BeEmpty)
	})

	t.Run("Diamond with cycles", func(t *testing.T) {
		assert.Loosely(t, call(groupGraph{
			"start": []string{"A1", "A2"},
			"A1":    []string{"B"},
			"A2":    []string{"B"},
			"B":     []string{"start"},
		}), should.Match([]string{"start", "A1", "B"}))
	})
}

func TestValidateRealms(t *testing.T) {
	t.Parallel()

	validate := func(realms *protocol.Realms) error {
		_, err := NewSnapshotDB(&protocol.AuthDB{Realms: realms}, "", 0, true)
		return err
	}

	perm := &protocol.Permission{}
	cond := &protocol.Condition{}

	t.Run("Works", func(t *testing.T) {
		assert.Loosely(t, validate(&protocol.Realms{
			ApiVersion:  realmset.ExpectedAPIVersion,
			Conditions:  []*protocol.Condition{cond, cond},
			Permissions: []*protocol.Permission{perm, perm},
			Realms: []*protocol.Realm{
				{
					Bindings: []*protocol.Binding{
						{Permissions: []uint32{0}},
						{Conditions: []uint32{0}},
						{Permissions: []uint32{0, 1}, Conditions: []uint32{0, 1}},
					},
				},
			},
		}), should.BeNil)
	})

	t.Run("Out of bounds permission", func(t *testing.T) {
		assert.Loosely(t, validate(&protocol.Realms{
			ApiVersion:  realmset.ExpectedAPIVersion,
			Conditions:  []*protocol.Condition{cond, cond},
			Permissions: []*protocol.Permission{perm, perm},
			Realms: []*protocol.Realm{
				{
					Bindings: []*protocol.Binding{
						{Permissions: []uint32{2}},
					},
				},
			},
		}), should.ErrLike("referencing out-of-bounds permission"))
	})

	t.Run("Out of bounds condition", func(t *testing.T) {
		assert.Loosely(t, validate(&protocol.Realms{
			ApiVersion:  realmset.ExpectedAPIVersion,
			Conditions:  []*protocol.Condition{cond, cond},
			Permissions: []*protocol.Permission{perm, perm},
			Realms: []*protocol.Realm{
				{
					Bindings: []*protocol.Binding{
						{Conditions: []uint32{2}},
					},
				},
			},
		}), should.ErrLike("referencing out-of-bounds condition"))
	})
}
