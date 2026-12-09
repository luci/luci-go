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

package ui_test

import (
	"archive/zip"
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/server/cfgcache"

	"go.chromium.org/luci/cipd/appengine/ui/uitest"
)

func TestSharedTemplatesAndRouting(t *testing.T) {
	t.Parallel()

	env := uitest.MustNew(t)

	t.Run("Root and malformed routes", func(t *testing.T) {
		t.Parallel()

		rec := env.Get(t, "/")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		assert.That(t, rec.Body.String(), should.ContainSubstring("/p/public"))
		assert.That(t, rec.Body.String(), should.ContainSubstring("/p/infra"))
		assert.That(t, rec.Body.String(), should.NotContainSubstring("/p/chromium"))

		loggedInRoot := env.GetAs(t, "instances-only@example.com", "/")
		assert.That(t, loggedInRoot.Code, should.Equal(http.StatusOK))
		assert.That(t, loggedInRoot.Body.String(), should.ContainSubstring("/p/public"))
		assert.That(t, loggedInRoot.Body.String(), should.ContainSubstring("/p/infra"))
		assert.That(t, loggedInRoot.Body.String(), should.ContainSubstring("/p/chromium"))

		rec = env.Get(t, "/p/INVALID_PKG")
		assert.That(t, rec.Code, should.Equal(http.StatusBadRequest))
	})

	t.Run("Listing, instance, and CAS download routes render seeded package", func(t *testing.T) {
		t.Parallel()

		iid := env.InstanceID("public/sdk", "1")

		rec := env.Get(t, "/p/public/sdk")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring(iid))
		assert.That(t, body, should.ContainSubstring("by bot@example.com"))

		rec = env.Get(t, "/p/public/sdk/+/"+iid)
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body = rec.Body.String()
		assert.That(t, body, should.ContainSubstring("k:v"))
		assert.That(t, body, should.ContainSubstring("by bot@example.com"))
		assert.That(t, body, should.ContainSubstring("doc"))
		assert.That(t, body, should.ContainSubstring("/cas/"+iid+"/public-sdk.zip"))

		casRec := env.Get(t, "/cas/"+iid+"/public-sdk.zip")
		assert.That(t, casRec.Code, should.Equal(http.StatusOK))
		zr, err := zip.NewReader(bytes.NewReader(casRec.Body.Bytes()), int64(casRec.Body.Len()))
		assert.NoErr(t, err)
		var zipNames []string
		for _, f := range zr.File {
			zipNames = append(zipNames, f.Name)
		}
		assert.That(t, zipNames, should.Contain("sdk.txt"))
	})

	t.Run("Fakeuser query parameter switches user, sets cookie, and logs out", func(t *testing.T) {
		t.Parallel()

		// Set fakeuser on any route: authenticates immediately and sets cookie.
		rec := env.Get(t, "/p/public/sdk?fakeuser=diagnose@example.com")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		assert.That(t, rec.Body.String(), should.ContainSubstring("diagnose@example.com"))
		cookies := rec.Result().Cookies()
		assert.That(t, len(cookies), should.Equal(1))

		// Subsequent request without ?fakeuser= authenticates via the cookie.
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/p/chromium/ci/builder", nil)
		req.AddCookie(cookies[0])
		cookieRec := httptest.NewRecorder()
		env.Handler.ServeHTTP(cookieRec, req)
		assert.That(t, cookieRec.Code, should.Equal(http.StatusOK))
		assert.That(t, cookieRec.Body.String(), should.ContainSubstring("diagnose@example.com"))

		// Empty ?fakeuser= clears the logged-in user immediately.
		clearReq := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/p/public/sdk?fakeuser=", nil)
		clearReq.AddCookie(cookies[0])
		clearRec := httptest.NewRecorder()
		env.Handler.ServeHTTP(clearRec, clearReq)
		assert.That(t, clearRec.Code, should.Equal(http.StatusOK))
		assert.That(t, clearRec.Body.String(), should.NotContainSubstring("diagnose@example.com"))
		assert.That(t, clearRec.Body.String(), should.ContainSubstring(">Login<"))

		// Login selector lists preconfigured users.
		loginRec := env.Get(t, "/auth/login?r=/p/chromium")
		assert.That(t, loginRec.Code, should.Equal(http.StatusOK))
		assert.That(t, loginRec.Body.String(), should.ContainSubstring("diagnose@example.com"))
	})

	t.Run("Config endpoint serves testdata tree and config_set redirects", func(t *testing.T) {
		t.Parallel()

		rec := env.Get(t, "/_config")
		assert.That(t, rec.Code, should.Equal(http.StatusFound))
		assert.That(t, rec.Header().Get("Location"), should.Equal("/_config/"))

		rec = env.Get(t, "/_config/")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		assert.That(t, rec.Body.String(), should.ContainSubstring("prefixes.cfg"))
		assert.That(t, rec.Body.String(), should.ContainSubstring("projects/"))

		rec = env.Get(t, "/_config/config_set/projects/chromium")
		assert.That(t, rec.Code, should.Equal(http.StatusFound))
		assert.That(t, rec.Header().Get("Location"), should.Equal("/_config/projects/chromium/"))

		rec = env.Get(t, "/_config/projects/chromium/")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		assert.That(t, rec.Body.String(), should.ContainSubstring("cipd.cfg"))
		assert.That(t, rec.Body.String(), should.ContainSubstring("realms.cfg"))

		rec = env.Get(t, "/_config/config_set/projects/chromium?path=realms.cfg")
		assert.That(t, rec.Code, should.Equal(http.StatusFound))
		assert.That(t, rec.Header().Get("Location"), should.Equal("/_config/projects/chromium/realms.cfg"))

		rec = env.Get(t, "/_config/projects/chromium/realms.cfg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		assert.That(t, rec.Header().Get("Content-Type"), should.Equal("text/plain; charset=utf-8"))
		assert.That(t, rec.Body.String(), should.ContainSubstring(`name: "ci"`))

		rec = env.Get(t, "/_config/config_set/projects/unknown")
		assert.That(t, rec.Code, should.Equal(http.StatusNotFound))
	})

	t.Run("Cfgcache status page renders seeded pipelines", func(t *testing.T) {
		t.Parallel()

		rec := env.Get(t, cfgcache.StatusPagePath)
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("cipd-prefixes"))
		assert.That(t, body, should.ContainSubstring("cipd-project"))
		assert.That(t, body, should.ContainSubstring("svc-bootstrap"))
		assert.That(t, body, should.ContainSubstring("services/cipd-uidemo"))
		assert.That(t, body, should.ContainSubstring("projects/chromium"))
	})
}

func TestRefreshConfigsPreventsStaleness(t *testing.T) {
	t.Parallel()

	ctx, tc := testclock.UseTime(t.Context(), uitest.DefaultTestTime)
	env, err := uitest.New(ctx, &uitest.Options{})
	assert.NoErr(t, err)

	rec := env.Get(t, "/p/public/sdk")
	assert.That(t, rec.Code, should.Equal(http.StatusOK))

	// Past cfgcache's default 10-minute MaxMemoryStaleness, requests fail until refreshed.
	tc.Add(11 * time.Minute)
	rec = env.Get(t, "/p/public/sdk")
	assert.That(t, rec.Code, should.Equal(http.StatusInternalServerError))

	assert.NoErr(t, env.RefreshConfigs(ctx))
	rec = env.Get(t, "/p/public/sdk")
	assert.That(t, rec.Code, should.Equal(http.StatusOK))
}
