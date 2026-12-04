// Copyright 2023 The LUCI Authors.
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

package acl

import (
	"context"
	"testing"

	"google.golang.org/protobuf/proto"

	"go.chromium.org/luci/auth/identity"
	cfgcommonpb "go.chromium.org/luci/common/proto/config"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/config"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/auth/realms"

	"go.chromium.org/luci/config_service/internal/common"
	"go.chromium.org/luci/config_service/testutil"
)

func TestConfigSet(t *testing.T) {
	t.Parallel()

	const requester = identity.Identity("user:requester@example.com")
	var projectConfigSet = config.MustProjectSet("example-project")
	var serviceConfigSet = config.MustServiceSet("my-service")
	const projectAccessGroup = "project-access-group"
	const projectValidationGroup = "project-validate-group"
	const projectReimportGroup = "project-reimport-group"
	const serviceAccessGroup = "service-access-group"
	const serviceValidationGroup = "service-validate-group"
	const serviceReimportGroup = "service-reimport-group"

	setup := func(t *testing.T) (context.Context, *authtest.FakeDB) {
		t.Helper()
		ctx := testutil.SetupContext()
		fakeAuthDB := authtest.NewFakeDB()
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: requester,
			FakeDB:   fakeAuthDB,
		})
		testutil.InjectSelfConfigs(ctx, t, map[string]proto.Message{
			common.ACLRegistryFilePath: &cfgcommonpb.AclCfg{
				ProjectAccessGroup:     projectAccessGroup,
				ProjectValidationGroup: projectValidationGroup,
				ProjectReimportGroup:   projectReimportGroup,
				ServiceAccessGroup:     serviceAccessGroup,
				ServiceValidationGroup: serviceValidationGroup,
				ServiceReimportGroup:   serviceReimportGroup,
			},
		})
		return ctx, fakeAuthDB
	}

	t.Run("CanReadConfigSet", func(t *testing.T) {
		t.Run("Project", func(t *testing.T) {
			t.Run("Denied", func(t *testing.T) {
				ctx, _ := setup(t)
				allowed, err := CanReadConfigSet(ctx, projectConfigSet)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, allowed, should.BeFalse)
			})
			t.Run("Allowed", func(t *testing.T) {
				ctx, fakeAuthDB := setup(t)
				fakeAuthDB.AddMocks(authtest.MockMembership(requester, projectAccessGroup))
				allowed, err := CanReadConfigSet(ctx, projectConfigSet)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, allowed, should.BeTrue)
			})
		})
		t.Run("Service", func(t *testing.T) {
			t.Run("Denied", func(t *testing.T) {
				ctx, _ := setup(t)
				allowed, err := CanReadConfigSet(ctx, serviceConfigSet)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, allowed, should.BeFalse)
			})
			t.Run("Allowed", func(t *testing.T) {
				ctx, fakeAuthDB := setup(t)
				fakeAuthDB.AddMocks(authtest.MockMembership(requester, serviceAccessGroup))
				allowed, err := CanReadConfigSet(ctx, serviceConfigSet)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, allowed, should.BeTrue)
			})
		})
	})

	t.Run("CanReadConfigSets", func(t *testing.T) {
		ctx, fakeAuthDB := setup(t)
		fakeAuthDB.AddMocks(
			authtest.MockPermission(requester, realms.Join(projectConfigSet.Project(), realms.RootRealm), ReadPermission),
			authtest.MockMembership(requester, serviceAccessGroup),
		)
		result, err := CanReadConfigSets(ctx, []config.Set{projectConfigSet, serviceConfigSet, config.MustServiceSet("another-service"), config.MustProjectSet("another-project")})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, result, should.Match([]bool{true, true, true, false}))
	})

	t.Run("CanValidateConfigSet", func(t *testing.T) {
		setupWithRead := func(t *testing.T) (context.Context, *authtest.FakeDB) {
			t.Helper()
			ctx, fakeAuthDB := setup(t)
			fakeAuthDB.AddMocks( // allow read access
				authtest.MockMembership(requester, projectAccessGroup),
				authtest.MockMembership(requester, serviceAccessGroup),
			)
			return ctx, fakeAuthDB
		}
		t.Run("Project", func(t *testing.T) {
			t.Run("Denied", func(t *testing.T) {
				ctx, _ := setupWithRead(t)
				allowed, err := CanValidateConfigSet(ctx, projectConfigSet)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, allowed, should.BeFalse)
			})
			t.Run("Allowed", func(t *testing.T) {
				ctx, fakeAuthDB := setupWithRead(t)
				fakeAuthDB.AddMocks(authtest.MockMembership(requester, projectValidationGroup))
				allowed, err := CanValidateConfigSet(ctx, projectConfigSet)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, allowed, should.BeTrue)
			})
		})
		t.Run("Service", func(t *testing.T) {
			t.Run("Denied", func(t *testing.T) {
				ctx, _ := setupWithRead(t)
				allowed, err := CanValidateConfigSet(ctx, serviceConfigSet)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, allowed, should.BeFalse)
			})
			t.Run("Allowed", func(t *testing.T) {
				ctx, fakeAuthDB := setupWithRead(t)
				fakeAuthDB.AddMocks(authtest.MockMembership(requester, serviceValidationGroup))
				allowed, err := CanValidateConfigSet(ctx, serviceConfigSet)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, allowed, should.BeTrue)
			})
		})
	})

	t.Run("CanReimportProject", func(t *testing.T) {
		setupWithRead := func(t *testing.T) (context.Context, *authtest.FakeDB) {
			t.Helper()
			ctx, fakeAuthDB := setup(t)
			fakeAuthDB.AddMocks( // allow read access
				authtest.MockMembership(requester, projectAccessGroup),
				authtest.MockMembership(requester, serviceAccessGroup),
			)
			return ctx, fakeAuthDB
		}
		t.Run("Project", func(t *testing.T) {
			t.Run("Denied", func(t *testing.T) {
				ctx, _ := setupWithRead(t)
				allowed, err := CanReimportConfigSet(ctx, projectConfigSet)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, allowed, should.BeFalse)
			})
			t.Run("Allowed", func(t *testing.T) {
				ctx, fakeAuthDB := setupWithRead(t)
				fakeAuthDB.AddMocks(authtest.MockMembership(requester, projectReimportGroup))
				allowed, err := CanReimportConfigSet(ctx, projectConfigSet)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, allowed, should.BeTrue)
			})
		})
		t.Run("Service", func(t *testing.T) {
			t.Run("Denied", func(t *testing.T) {
				ctx, _ := setupWithRead(t)
				allowed, err := CanReimportConfigSet(ctx, serviceConfigSet)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, allowed, should.BeFalse)
			})
			t.Run("Allowed", func(t *testing.T) {
				ctx, fakeAuthDB := setupWithRead(t)
				fakeAuthDB.AddMocks(authtest.MockMembership(requester, serviceReimportGroup))
				allowed, err := CanReimportConfigSet(ctx, serviceConfigSet)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, allowed, should.BeTrue)
			})
		})
	})
}
