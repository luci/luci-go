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

package cfgcache

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"google.golang.org/protobuf/types/known/durationpb"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/config/cfgclient"
	cfgmem "go.chromium.org/luci/config/impl/memory"
	"go.chromium.org/luci/config/validation"

	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authdb"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/cfgcache/memstore"
	cfgcachepb "go.chromium.org/luci/server/cfgcache/proto"
	"go.chromium.org/luci/server/cron"
	"go.chromium.org/luci/server/module"
	"go.chromium.org/luci/server/secrets"
	"go.chromium.org/luci/server/secrets/testsecrets"
)

func TestStatusPageConfigServiceLinks(t *testing.T) {
	t.Parallel()

	render := func(t *testing.T, svcURL url.URL) string {
		t.Helper()
		ctx, ts := TestingContext(t.Context())
		cfgmem.SetServiceURL(cfgclient.Client(ctx), &svcURL)
		ctx = secrets.Use(ctx, &testsecrets.Store{})
		db := authtest.NewFakeDB()
		ctx = auth.ModifyConfig(ctx, func(cfg auth.Config) auth.Config {
			cfg.DBProvider = func(context.Context) (authdb.DB, error) {
				return db, nil
			}
			return cfg
		})

		svcStore := &memstore.Store[*durationpb.Duration]{}
		projStore := &memstore.Store[*durationpb.Duration]{}

		(&PassthroughServicePipeline[*durationpb.Duration]{
			ID:    "1-svc",
			Store: svcStore,
			Files: []File{&SingleFile[*durationpb.Duration]{Path: "svc.cfg"}},
		}).Register(ts.Registry)
		(&PassthroughProjectPipeline[*durationpb.Duration]{
			ID:    "2-proj",
			Store: projStore,
			Files: []File{&SingleFile[*durationpb.Duration]{Path: "proj.cfg"}},
		}).Register(ts.Registry)

		opts := &ModuleOptions{
			Registry:          ts.Registry,
			Vars:              ts.Vars,
			Rules:             &validation.RuleSet{Vars: ts.Vars},
			CronDispatcher:    &cron.Dispatcher{},
			DisableValidation: true,
			DisableCron:       true,
			DisableInMemory:   true,
			StatusAdminGroup:  "admin-group",
		}
		host := &fakeModuleHost{}
		_, err := NewModule(opts).Initialize(ctx, host, module.HostOptions{Prod: false})
		assert.NoErr(t, err)

		assert.NoErr(t, svcStore.Put(ctx, "1-svc", "services/my-app", &cfgcachepb.Meta{InputHash: "h1"}, &durationpb.Duration{Seconds: 1}))
		assert.NoErr(t, projStore.Put(ctx, "2-proj", "projects/my-proj", &cfgcachepb.Meta{InputHash: "h2"}, &durationpb.Duration{Seconds: 2}))

		req := httptest.NewRequest(http.MethodGet, StatusPagePath, nil).WithContext(ctx)
		rec := httptest.NewRecorder()
		host.Routes().ServeHTTP(rec, req)
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		return rec.Body.String()
	}

	t.Run("renders links when ServiceURL is https", func(t *testing.T) {
		t.Parallel()
		body := render(t, url.URL{Scheme: "https", Host: "config.luci.app"})
		assert.That(t, body, should.ContainSubstring(`<a class="mono cfg-link" href="https://config.luci.app/config_set/services/my-app" target="_blank" rel="noopener">services/my-app</a>`))
		assert.That(t, body, should.ContainSubstring(`<a class="cfg-link" href="https://config.luci.app/config_set/services/my-app" target="_blank" rel="noopener">services/my-app</a>`))
		assert.That(t, body, should.ContainSubstring(`<a class="cfg-link" href="https://config.luci.app/config_set/projects/my-proj" target="_blank" rel="noopener">projects/my-proj</a>`))
	})

	t.Run("omits links when ServiceURL is empty", func(t *testing.T) {
		t.Parallel()
		body := render(t, url.URL{})
		assert.That(t, body, should.NotContainSubstring(`/config_set/`))
		assert.That(t, body, should.ContainSubstring(`<td>services/my-app</td>`))
		assert.That(t, body, should.ContainSubstring(`<td>projects/my-proj</td>`))
	})

	t.Run("omits links when ServiceURL is file scheme", func(t *testing.T) {
		t.Parallel()
		body := render(t, url.URL{Scheme: "file", Path: "/tmp/configs"})
		assert.That(t, body, should.NotContainSubstring(`file:`))
		assert.That(t, body, should.NotContainSubstring(`/config_set/`))
		assert.That(t, body, should.ContainSubstring(`<td>projects/my-proj</td>`))
	})
}
