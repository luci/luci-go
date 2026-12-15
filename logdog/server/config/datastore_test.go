// Copyright 2020 The LUCI Authors.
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

package config

import (
	"context"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/config"
	"go.chromium.org/luci/config/cfgclient"
	cfgmem "go.chromium.org/luci/config/impl/memory"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"

	"go.chromium.org/luci/logdog/api/config/svcconfig"
)

func TestSync(t *testing.T) {
	t.Parallel()

	type syncFixture struct {
		configs    map[config.Set]cfgmem.Files
		sync       func(expectedErr string)
		serviceCfg func() (string, error)
		projectCfg func(proj string) (string, error)
	}

	setup := func(t *testing.T) *syncFixture {
		t.Helper()
		configs := map[config.Set]cfgmem.Files{
			"services/${appid}": {
				"services.cfg": `coordinator { admin_auth_group: "a" }`,
			},
			"projects/proj1": {
				"${appid}.cfg": `archive_gs_bucket: "a"`,
			},
		}

		ctx := context.Background()
		ctx = memory.Use(ctx)
		ctx = cfgclient.Use(ctx, cfgmem.New(configs))

		fx := &syncFixture{
			configs: configs,
			sync: func(expectedErr string) {
				t.Helper()
				if expectedErr == "" {
					assert.Loosely(t, Sync(ctx), should.BeNil)
				} else {
					assert.Loosely(t, Sync(ctx), should.ErrLike(expectedErr))
				}
				datastore.GetTestable(ctx).CatchupIndexes()
			},
			serviceCfg: func() (string, error) {
				var cfg svcconfig.Config
				err := fromDatastore(ctx, serviceConfigKind, serviceConfigPath, &cfg)
				return cfg.Coordinator.AdminAuthGroup, err
			},
			projectCfg: func(proj string) (string, error) {
				var cfg svcconfig.ProjectConfig
				err := fromDatastore(ctx, projectConfigKind, proj, &cfg)
				return cfg.ArchiveGsBucket, err
			},
		}

		fx.sync("")

		svc, err := fx.serviceCfg()
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, svc, should.Equal("a"))

		prj, err := fx.projectCfg("proj1")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, prj, should.Equal("a"))

		return fx
	}

	t.Run("No changes", func(t *testing.T) {
		fx := setup(t)
		fx.sync("")

		svc, err := fx.serviceCfg()
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, svc, should.Equal("a"))

		prj, err := fx.projectCfg("proj1")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, prj, should.Equal("a"))
	})

	t.Run("Service config change", func(t *testing.T) {
		fx := setup(t)
		fx.configs["services/${appid}"]["services.cfg"] = `coordinator { admin_auth_group: "b" }`

		fx.sync("")

		svc, err := fx.serviceCfg()
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, svc, should.Equal("b"))
	})

	t.Run("Broken service config", func(t *testing.T) {
		fx := setup(t)
		fx.configs["services/${appid}"]["services.cfg"] = `wat`

		fx.sync("bad service config")

		svc, err := fx.serviceCfg()
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, svc, should.Equal("a")) // unchanged
	})

	t.Run("Project config change", func(t *testing.T) {
		fx := setup(t)
		fx.configs["projects/proj1"]["${appid}.cfg"] = `archive_gs_bucket: "b"`

		fx.sync("")

		prj, err := fx.projectCfg("proj1")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, prj, should.Equal("b"))
	})

	t.Run("Broken project config", func(t *testing.T) {
		fx := setup(t)
		fx.configs["projects/proj1"]["${appid}.cfg"] = `wat`

		fx.sync("bad project config")

		prj, err := fx.projectCfg("proj1")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, prj, should.Equal("a")) // unchanged
	})

	t.Run("New project", func(t *testing.T) {
		fx := setup(t)
		fx.configs["projects/proj2"] = cfgmem.Files{
			"${appid}.cfg": `archive_gs_bucket: "new"`,
		}

		fx.sync("")

		prj1, err := fx.projectCfg("proj1")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, prj1, should.Equal("a")) // still there

		prj2, err := fx.projectCfg("proj2")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, prj2, should.Equal("new"))
	})

	t.Run("Removed project", func(t *testing.T) {
		fx := setup(t)
		delete(fx.configs, "projects/proj1")

		fx.sync("")

		_, err := fx.projectCfg("proj1")
		assert.Loosely(t, err, should.Equal(datastore.ErrNoSuchEntity))
	})

	t.Run("Broken project doesn't block updated", func(t *testing.T) {
		fx := setup(t)
		fx.configs["projects/proj1"]["${appid}.cfg"] = `wat`
		fx.configs["projects/proj2"] = cfgmem.Files{
			"${appid}.cfg": `archive_gs_bucket: "new"`,
		}

		fx.sync("bad project config")

		prj1, err := fx.projectCfg("proj1")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, prj1, should.Equal("a")) // unchanged

		prj2, err := fx.projectCfg("proj2")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, prj2, should.Equal("new"))

		delete(fx.configs, "projects/proj2")

		fx.sync("bad project config")

		prj1, err = fx.projectCfg("proj1")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, prj1, should.Equal("a")) // still unchanged

		_, err = fx.projectCfg("proj2")
		assert.Loosely(t, err, should.Equal(datastore.ErrNoSuchEntity))
	})
}
