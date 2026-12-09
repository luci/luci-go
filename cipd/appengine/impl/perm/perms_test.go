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
	"slices"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/server/auth/realms"

	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/appengine/impl/prefixcfg"
)

func TestRegisteredPermissionsInvariants(t *testing.T) {
	t.Parallel()

	sentinelGG := &prefixcfg.GlobalGroups{
		AclViewerGroup:      "acl_viewer",
		ReaderGroup:         "reader",
		CleanerGroup:        "cleaner",
		PackageDeleterGroup: "package_deleter",
		WriterGroup:         "writer",
	}

	assert.That(t, len(AllPermissions), should.Equal(19))
	seen := make(map[realms.Permission]struct{}, len(AllPermissions))
	byGroup := map[string][]string{}
	for g := range AllPermissions {
		seen[g.Perm()] = struct{}{}

		core, ok := g.(*corePermission)
		if !ok {
			t.Fatalf("unexpected Grantable type %T", g)
		}
		assert.Loosely(t, core, should.NotBeNil)
		assert.That(t, core.group, should.NotEqual(GroupUnspecified))
		assert.That(t, core.description, should.NotEqual(""))

		grp := core.group.lookup(sentinelGG)
		assert.That(t, grp, should.NotEqual(""))
		byGroup[grp] = append(byGroup[grp], core.perm.Name())

		if core.isWrite && core.role != repopb.Role_ROLE_UNSPECIFIED {
			assert.Loosely(t, core.role, should.BeGreaterThanOrEqual(repopb.Role_WRITER))
		}
	}
	assert.That(t, len(seen), should.Equal(len(AllPermissions)))

	for k := range byGroup {
		slices.Sort(byGroup[k])
	}
	assert.That(t, byGroup, should.Match(map[string][]string{
		"acl_viewer": {
			"cipd.packages.diagnoseACL",
			"cipd.packages.readLegacyRoles",
		},
		"reader": {
			"cipd.packages.listInstances",
			"cipd.packages.listRefs",
			"cipd.packages.readInstanceData",
			"cipd.packages.readInstanceInfo",
			"cipd.packages.readInstanceMetadata",
			"cipd.packages.readInstanceProcessors",
			"cipd.packages.readInstanceTags",
			"cipd.packages.resolveVersion",
		},
		"cleaner": {
			"cipd.packages.detachInstanceMetadata",
			"cipd.packages.detachInstanceTag",
			"cipd.packages.detachRef",
			"cipd.packages.hide",
		},
		"package_deleter": {
			"cipd.packages.delete",
		},
		"writer": {
			"cipd.packages.writeInstance",
			"cipd.packages.writeInstanceMetadata",
			"cipd.packages.writeInstanceTag",
			"cipd.packages.writeRef",
		},
	}))
}

func TestAllPermissionsCheckable(t *testing.T) {
	t.Parallel()

	allCheckable := AllPermissionsSet()
	assert.That(t, len(allCheckable), should.Equal(len(AllPermissions)))
	for g := range AllPermissions {
		assert.That(t, g.String(), should.Equal(g.Perm().Name()))
		gPerms := g.Perms()
		assert.That(t, len(gPerms), should.Equal(1))
		for p := range gPerms {
			assert.That(t, allCheckable.Has(p), should.BeTrue)
		}
	}
	assert.That(t, allCheckable.Has(WriteRef.Unconditional()), should.BeTrue)
	assert.That(t, allCheckable.Has(WriteRef.Bind("v1")), should.BeFalse)
}

func TestGroupsPartitionAllPermissions(t *testing.T) {
	t.Parallel()

	groups := AllGroups()
	assert.That(t, groups, should.Match([]Group{
		GroupACLViewer,
		GroupReader,
		GroupCleaner,
		GroupPackageDeleter,
		GroupWriter,
	}))

	var labels []string
	var total int
	for _, g := range groups {
		labels = append(labels, g.Label())
		perms := g.Permissions()
		assert.That(t, len(perms), should.BeGreaterThan(0))
		var names []string
		for _, p := range perms {
			assert.That(t, p.Group(), should.Equal(g))
			assert.That(t, p.Perm().Name(), should.NotEqual(""))
			assert.That(t, p.Description(), should.NotEqual(""))
			names = append(names, p.Perm().Name())
		}
		assert.That(t, slices.IsSorted(names), should.BeTrue)
		total += len(perms)
	}
	assert.That(t, labels, should.Match([]string{
		"ACL Viewer",
		"Reader",
		"Cleaner",
		"Package Deleter",
		"Writer",
	}))
	assert.That(t, total, should.Equal(len(AllPermissions)))
}
