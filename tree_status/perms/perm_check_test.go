// Copyright 2024 The LUCI Authors.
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

package perms

import (
	"context"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/server/auth/authtest"

	"go.chromium.org/luci/tree_status/internal/config"
	configpb "go.chromium.org/luci/tree_status/proto/config"
)

func TestHasAccess(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *configpb.Config) {
		t.Helper()
		ctx := memory.Use(context.Background())
		testConfig := config.TestConfig()
		err := config.SetConfig(ctx, testConfig)
		assert.Loosely(t, err, should.BeNil)

		// Fake the group that the user belongs to.
		ctx = authtest.MockAuthConfig(ctx)
		ctx = FakeAuth().SetInContext(ctx)
		return ctx, testConfig
	}

	t.Run("common", func(t *testing.T) {
		t.Run("tree not configured", func(t *testing.T) {
			ctx, _ := setup(t)
			allowed, message, err := hasAccess(ctx, "some-tree", "luci-tree-status-access", PermGetStatusLimited)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("tree has not been configured, see go/luci-guide-tree-status#creating-a-tree-and-setting-up-permissions for more information"))
		})
		t.Run("default acl anonymous should not have access", func(t *testing.T) {
			ctx, _ := setup(t)
			ctx = FakeAuth().Anonymous().SetInContext(ctx)
			allowed, message, err := hasAccess(ctx, "chromium", "luci-tree-status-access", PermGetStatusLimited)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("please log in for access"))
		})

		t.Run("default acl do not have access", func(t *testing.T) {
			ctx, _ := setup(t)
			ctx = FakeAuth().SetInContext(ctx)
			allowed, message, err := hasAccess(ctx, "chromium", "luci-tree-status-access", PermGetStatusLimited)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user is not a member of group \"luci-tree-status-access\""))
		})

		t.Run("default acl have access", func(t *testing.T) {
			ctx, _ := setup(t)
			ctx = FakeAuth().WithReadAccess().SetInContext(ctx)
			allowed, _, err := hasAccess(ctx, "chromium", "luci-tree-status-access", PermGetStatusLimited)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})

		t.Run("realm-based acl project not configured", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].Projects = []string{}
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			allowed, message, err := hasAccess(ctx, "chromium", "luci-tree-status-access", PermGetStatusLimited)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("projects in tree has not been configured"))
		})

		t.Run("realm-based permission denied", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			allowed, message, err := hasAccess(ctx, "chromium", "luci-tree-status-access", PermGetStatusLimited)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user does not have permission to perform this action"))
		})

		t.Run("realm-based permission allowed", func(t *testing.T) {
			ctx, testConfig := setup(t)
			ctx = FakeAuth().WithPermissionInRealm(PermGetStatusLimited, "chromium:@project").SetInContext(ctx)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			allowed, _, err := hasAccess(ctx, "chromium", "luci-tree-status-access", PermGetStatusLimited)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})

		t.Run("realm-based permission explicit subrealm denied", func(t *testing.T) {
			ctx, testConfig := setup(t)
			ctx = FakeAuth().WithPermissionInRealm(PermGetStatusLimited, "chromium:@project").SetInContext(ctx)
			testConfig.Trees[0].UseDefaultAcls = false
			testConfig.Trees[0].Subrealm = "subrealm"
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			allowed, message, err := hasAccess(ctx, "chromium", "luci-tree-status-access", PermGetStatusLimited)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user does not have permission to perform this action"))
		})

		t.Run("realm-based permission explicit subrealm allowed", func(t *testing.T) {
			ctx, testConfig := setup(t)
			ctx = FakeAuth().WithPermissionInRealm(PermGetStatusLimited, "chromium:subrealm").SetInContext(ctx)
			testConfig.Trees[0].UseDefaultAcls = false
			testConfig.Trees[0].Subrealm = "subrealm"
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			allowed, _, err := hasAccess(ctx, "chromium", "luci-tree-status-access", PermGetStatusLimited)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})
	})

	t.Run("has get status limited permission", func(t *testing.T) {
		t.Run("default acls, denied", func(t *testing.T) {
			ctx, _ := setup(t)
			allowed, message, err := HasGetStatusLimitedPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user is not a member of group \"luci-tree-status-access\""))
		})

		t.Run("default acls, allowed", func(t *testing.T) {
			ctx, _ := setup(t)
			ctx = FakeAuth().WithReadAccess().SetInContext(ctx)
			allowed, _, err := HasGetStatusLimitedPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})

		t.Run("realm-based acls, denied", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			allowed, message, err := HasGetStatusLimitedPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user does not have permission to perform this action"))
		})

		t.Run("realm-based acls, allowed", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			ctx = FakeAuth().WithPermissionInRealm(PermGetStatusLimited, "chromium:@project").SetInContext(ctx)
			allowed, _, err := HasGetStatusLimitedPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})
	})

	t.Run("has list status limited permission", func(t *testing.T) {
		t.Run("default acls, denied", func(t *testing.T) {
			ctx, _ := setup(t)
			allowed, message, err := HasListStatusLimitedPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user is not a member of group \"luci-tree-status-access\""))
		})

		t.Run("default acls, allowed", func(t *testing.T) {
			ctx, _ := setup(t)
			ctx = FakeAuth().WithReadAccess().SetInContext(ctx)
			allowed, _, err := HasListStatusLimitedPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})

		t.Run("realm-based acls, denied", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			allowed, message, err := HasListStatusLimitedPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user does not have permission to perform this action"))
		})

		t.Run("realm-based acls, allowed", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			ctx = FakeAuth().WithPermissionInRealm(PermListStatusLimited, "chromium:@project").SetInContext(ctx)
			allowed, _, err := HasListStatusLimitedPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})
	})

	t.Run("has get status permission", func(t *testing.T) {
		t.Run("default acls, denied", func(t *testing.T) {
			ctx, _ := setup(t)
			allowed, message, err := HasGetStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user is not a member of group \"luci-tree-status-audit-access\""))
		})

		t.Run("default acls, allowed", func(t *testing.T) {
			ctx, _ := setup(t)
			ctx = FakeAuth().WithAuditAccess().SetInContext(ctx)
			allowed, _, err := HasGetStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})

		t.Run("realm-based acls, denied", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			allowed, message, err := HasGetStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user does not have permission to perform this action"))
		})

		t.Run("realm-based acls, no audit access, denied", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			ctx = FakeAuth().WithPermissionInRealm(PermGetStatus, "chromium:@project").SetInContext(ctx)
			allowed, message, err := HasGetStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user is not a member of group \"luci-tree-status-audit-access\""))
		})

		t.Run("realm-based acls, allowed", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			ctx = FakeAuth().WithPermissionInRealm(PermGetStatus, "chromium:@project").WithAuditAccess().SetInContext(ctx)
			allowed, _, err := HasGetStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})
	})

	t.Run("has list status permission", func(t *testing.T) {
		t.Run("default acls, denied", func(t *testing.T) {
			ctx, _ := setup(t)
			allowed, message, err := HasListStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user is not a member of group \"luci-tree-status-audit-access\""))
		})

		t.Run("default acls, allowed", func(t *testing.T) {
			ctx, _ := setup(t)
			ctx = FakeAuth().WithAuditAccess().SetInContext(ctx)
			allowed, _, err := HasListStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})

		t.Run("realm-based acls, denied", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			allowed, message, err := HasListStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user does not have permission to perform this action"))
		})

		t.Run("realm-based acls, no audit access, denied", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			ctx = FakeAuth().WithPermissionInRealm(PermListStatus, "chromium:@project").SetInContext(ctx)
			allowed, message, err := HasListStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user is not a member of group \"luci-tree-status-audit-access\""))
		})

		t.Run("realm-based acls, allowed", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			ctx = FakeAuth().WithPermissionInRealm(PermListStatus, "chromium:@project").WithAuditAccess().SetInContext(ctx)
			allowed, _, err := HasListStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})
	})

	t.Run("has create status permission", func(t *testing.T) {
		t.Run("default acls, denied", func(t *testing.T) {
			ctx, _ := setup(t)
			allowed, message, err := HasCreateStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user is not a member of group \"luci-tree-status-writers\""))
		})

		t.Run("default acls, allowed", func(t *testing.T) {
			ctx, _ := setup(t)
			ctx = FakeAuth().WithWriteAccess().SetInContext(ctx)
			allowed, _, err := HasCreateStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})

		t.Run("realm-based acls, denied", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			allowed, message, err := HasCreateStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user does not have permission to perform this action"))
		})

		t.Run("realm-based acls, allowed", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			ctx = FakeAuth().WithPermissionInRealm(PermCreateStatus, "chromium:@project").SetInContext(ctx)
			allowed, _, err := HasCreateStatusPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})
	})

	t.Run("has query trees permission", func(t *testing.T) {
		t.Run("default acls, denied", func(t *testing.T) {
			ctx, _ := setup(t)
			allowed, message, err := HasQueryTreesPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user is not a member of group \"luci-tree-status-access\""))
		})

		t.Run("default acls, allowed", func(t *testing.T) {
			ctx, _ := setup(t)
			ctx = FakeAuth().WithReadAccess().SetInContext(ctx)
			allowed, _, err := HasQueryTreesPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})

		t.Run("realm-based acls, denied", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			allowed, message, err := HasQueryTreesPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user does not have permission to perform this action"))
		})

		t.Run("realm-based acls, allowed", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			ctx = FakeAuth().WithPermissionInRealm(PermListTree, "chromium:@project").SetInContext(ctx)
			allowed, _, err := HasQueryTreesPermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})
	})

	t.Run("has get tree permission", func(t *testing.T) {
		t.Run("default acls, denied", func(t *testing.T) {
			ctx, _ := setup(t)
			allowed, message, err := HasGetTreePermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user is not a member of group \"luci-tree-status-access\""))
		})

		t.Run("default acls, allowed", func(t *testing.T) {
			ctx, _ := setup(t)
			ctx = FakeAuth().WithReadAccess().SetInContext(ctx)
			allowed, _, err := HasGetTreePermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})

		t.Run("realm-based acls, denied", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			allowed, message, err := HasGetTreePermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeFalse)
			assert.That(t, message, should.Equal("user does not have permission to perform this action"))
		})

		t.Run("realm-based acls, allowed", func(t *testing.T) {
			ctx, testConfig := setup(t)
			testConfig.Trees[0].UseDefaultAcls = false
			err := config.SetConfig(ctx, testConfig)
			assert.Loosely(t, err, should.BeNil)
			ctx = FakeAuth().WithPermissionInRealm(PermGetTree, "chromium:@project").SetInContext(ctx)
			allowed, _, err := HasGetTreePermission(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, allowed, should.BeTrue)
		})
	})
}
