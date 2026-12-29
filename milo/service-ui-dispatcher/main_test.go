// Copyright 2025 The LUCI Authors.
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
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/server/router"
)

func TestParseDemoHost(t *testing.T) {
	t.Parallel()

	t.Run("matches CL-only demo subdomain", func(t *testing.T) {
		demo, ok := parseDemoHost("c8509444-dot-luci-milo-dev.appspot.com")
		assert.Loosely(t, ok, should.BeTrue)
		assert.Loosely(t, demo.ChangeID, should.Equal("8509444"))
		assert.Loosely(t, demo.Patchset, should.BeEmpty)
		assert.Loosely(t, demo.VersionID(), should.Equal("c8509444"))
		assert.Loosely(t, demo.Host(), should.Equal("c8509444-dot-luci-milo-dev.appspot.com"))
		assert.Loosely(t, demo.GCSPrefix(), should.Equal("c8509444/latest"))
	})

	t.Run("matches patchset-pinned demo subdomain", func(t *testing.T) {
		demo, ok := parseDemoHost("c8509444-p3-dot-luci-milo-dev.appspot.com:443")
		assert.Loosely(t, ok, should.BeTrue)
		assert.Loosely(t, demo.ChangeID, should.Equal("8509444"))
		assert.Loosely(t, demo.Patchset, should.Equal("3"))
		assert.Loosely(t, demo.VersionID(), should.Equal("c8509444-p3"))
		assert.Loosely(t, demo.Host(), should.Equal("c8509444-p3-dot-luci-milo-dev.appspot.com"))
		assert.Loosely(t, demo.GCSPrefix(), should.Equal("c8509444-p3"))
	})

	t.Run("matches allowlisted oauth-demo subdomain", func(t *testing.T) {
		demo, ok := parseDemoHost("OAUTH-DEMO-dot-luci-milo-dev.appspot.com:443")
		assert.Loosely(t, ok, should.BeTrue)
		assert.Loosely(t, demo.Slot, should.Equal("oauth-demo"))
		assert.Loosely(t, demo.ChangeID, should.BeEmpty)
		assert.Loosely(t, demo.Patchset, should.BeEmpty)
		assert.Loosely(t, demo.Valid(), should.BeTrue)
		assert.Loosely(t, demo.VersionID(), should.Equal("oauth-demo"))
		assert.Loosely(t, demo.Host(), should.Equal("oauth-demo-dot-luci-milo-dev.appspot.com"))
		assert.Loosely(t, demo.GCSPrefix(), should.Equal("oauth-demo/latest"))
	})

	t.Run("rejects default, non-demo, unallowlisted slot, prod, or arbitrary-port hosts", func(t *testing.T) {
		_, ok := parseDemoHost("luci-milo-dev.appspot.com")
		assert.Loosely(t, ok, should.BeFalse)

		_, ok = parseDemoHost("21426-d228720-dot-luci-milo-dev.appspot.com")
		assert.Loosely(t, ok, should.BeFalse)

		_, ok = parseDemoHost("c8509444-dot-luci-milo-dev.appspot.com:9999")
		assert.Loosely(t, ok, should.BeFalse)

		_, ok = parseDemoHost("oauth-demo-dot-luci-milo-dev.appspot.com:9999")
		assert.Loosely(t, ok, should.BeFalse)

		_, ok = parseDemoHost("oauth-demo-dot-luci-milo.appspot.com")
		assert.Loosely(t, ok, should.BeFalse)

		_, ok = parseDemoHost("other-demo-dot-luci-milo-dev.appspot.com")
		assert.Loosely(t, ok, should.BeFalse)

		assert.Loosely(t, demoTarget{Slot: "../other"}.Valid(), should.BeFalse)
		assert.Loosely(t, demoTarget{Slot: "oauth-demo", ChangeID: "8509444"}.Valid(), should.BeFalse)
	})

	t.Run("validates GCS ui_version.js boundaries for oauth-demo and CL targets", func(t *testing.T) {
		slotDemo := demoTarget{Slot: "oauth-demo"}
		assert.Loosely(t, isAllowedGCSVersionJS("\tself.UI_VERSION = 'oauth-demo';\n", slotDemo), should.BeTrue)
		assert.Loosely(t, isAllowedGCSVersionJS("\tself.UI_VERSION = 'oauth-demo-c8833140';\n", slotDemo), should.BeTrue)
		assert.Loosely(t, isAllowedGCSVersionJS("\tself.UI_VERSION = 'c8833140';\n", slotDemo), should.BeTrue)
		assert.Loosely(t, isAllowedGCSVersionJS("\tself.UI_VERSION = 'c8833140-p2';\n", slotDemo), should.BeTrue)

		// Reject main push-on-green versions, trailing code on the UI_VERSION line,
		// and duplicate UI_VERSION declarations.
		assert.Loosely(t, isAllowedGCSVersionJS("\tself.UI_VERSION = '21426-d228720';\n", slotDemo), should.BeFalse)
		assert.Loosely(t, isAllowedGCSVersionJS("\tself.UI_VERSION = 'c8833140'; evil();\n", slotDemo), should.BeFalse)
		assert.Loosely(t, isAllowedGCSVersionJS("\tself.UI_VERSION = 'oauth-demo'; evil();\n", slotDemo), should.BeFalse)
		assert.Loosely(t, isAllowedGCSVersionJS("\tself.UI_VERSION = 'oauth-demo';\n\tself.UI_VERSION = 'c8833140';\n", slotDemo), should.BeFalse)

		// Non-slot CL targets still reject mismatched CL versions and trailing code.
		assert.Loosely(t, isAllowedGCSVersionJS("\tself.UI_VERSION = 'c9999999';\n", demoTarget{ChangeID: "8509444"}), should.BeFalse)
		assert.Loosely(t, isAllowedGCSVersionJS("\tself.UI_VERSION = 'c8509444'; evil();\n", demoTarget{ChangeID: "8509444"}), should.BeFalse)
	})

	t.Run("resolves default demo GCS bucket only for luci-milo-dev and rejects dev bucket on luci-milo", func(t *testing.T) {
		assert.Loosely(t, resolveDemoGCSBucket("", "luci-milo-dev"), should.Equal(defaultDevDemoGCSBucket))
		assert.Loosely(t, resolveDemoGCSBucket("", "luci-milo"), should.BeEmpty)
		assert.Loosely(t, resolveDemoGCSBucket("", ""), should.BeEmpty)
		assert.Loosely(t, resolveDemoGCSBucket(defaultDevDemoGCSBucket, "luci-milo"), should.BeEmpty)
		assert.Loosely(t, resolveDemoGCSBucket("custom-demo-bucket", "luci-milo-dev"), should.Equal("custom-demo-bucket"))
		assert.Loosely(t, resolveDemoGCSBucket("custom-demo-bucket", "luci-milo"), should.Equal("custom-demo-bucket"))
	})
}

func TestGCSStaticDemoServing(t *testing.T) {
	t.Parallel()

	type gcsDemoFixture struct {
		d                *dispatcher
		requestedPaths   []string
		redirectFollowed bool
	}

	setup := func(t *testing.T) *gcsDemoFixture {
		t.Helper()
		f := &gcsDemoFixture{}
		gcsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.requestedPaths = append(f.requestedPaths, r.URL.Path)
			switch r.URL.Path {
			case "/luci-milo-dev-ui-demos/c8509444-p2/ui/index.html":
				// Even if GCS metadata is misconfigured, dispatcher enforces text/html for index.html.
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				if r.Method != http.MethodHead {
					_, _ = w.Write([]byte("<!doctype html><title>Demo c8509444-p2</title>"))
				}
			case "/luci-milo-dev-ui-demos/c8509444/latest/ui/index.html":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				if r.Method != http.MethodHead {
					_, _ = w.Write([]byte("<!doctype html><title>Demo c8509444</title>"))
				}
			case "/luci-milo-dev-ui-demos/c8509444/latest/ui/ui_version.js":
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("\tself.UI_VERSION = 'c8509444';\n\tmaliciousPayload();\n\tself.UI_VERSION_TYPE = 'new-ui';\n\tself.UI_COMMIT_SHA = '6f86e190247751075b5778c4d51d3a7d3eab06f9';\n"))
			case "/luci-milo-dev-ui-demos/oauth-demo/latest/ui/index.html":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				if r.Method != http.MethodHead {
					_, _ = w.Write([]byte("<!doctype html><title>OAuth Demo Slot</title>"))
				}
			case "/luci-milo-dev-ui-demos/oauth-demo/latest/ui/ui_version.js":
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("\tself.UI_VERSION = 'c8833140';\n\tmaliciousPayload();\n\tself.UI_VERSION_TYPE = 'new-ui';\n\tself.UI_COMMIT_SHA = '4f43c0cd177d14af983af7275094546b5060f89f';\n"))
			case "/luci-milo-dev-ui-demos/oauth-demo/latest/ui/immutable/oauth-abc.js":
				w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("console.log('oauth demo bundle');"))
			case "/luci-milo-dev-ui-demos/c8509444-p2/ui/manifest.webmanifest":
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				if r.Method != http.MethodHead {
					_, _ = w.Write([]byte(`{"name":"LUCI UI"}`))
				}
			case "/luci-milo-dev-ui-demos/c8509444-p2/ui/immutable/index-abc.js":
				// Even if GCS returns text/html on a .js object, dispatcher derives text/javascript from extension.
				body := []byte("console.log('immutable bundle');")
				w.Header().Set("Content-Type", "text/html")
				w.Header().Set("ETag", `"etag-index-abc"`)
				w.Header().Set("Last-Modified", "Mon, 19 Oct 2026 00:00:00 GMT")
				w.Header().Set("Content-Length", "32")
				w.WriteHeader(http.StatusOK)
				if r.Method != http.MethodHead {
					_, _ = w.Write(body)
				}
			case "/luci-milo-dev-ui-demos/c8509444-p2/ui/immutable/oversized-asset.js":
				w.Header().Set("Content-Type", "text/javascript")
				w.Header().Set("Content-Length", "60000000")
				w.WriteHeader(http.StatusOK)
			case "/luci-milo-dev-ui-demos/c8509444-p2/ui/immutable/storage-error.js":
				w.WriteHeader(http.StatusInternalServerError)
			case "/luci-milo-dev-ui-demos/c8509444-p2/ui/immutable/logo-123.svg":
				w.Header().Set("Content-Type", "image/svg+xml")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("<svg></svg>"))
			case "/luci-milo-dev-ui-demos/c8509444-p2/ui/immutable/redirect-asset.js":
				http.Redirect(w, r, "/attacker-public-bucket/evil.html", http.StatusFound)
			case "/attacker-public-bucket/evil.html":
				f.redirectFollowed = true
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("<script>alert(1)</script>"))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(gcsServer.Close)

		f.d = &dispatcher{
			demoGCSBucket: "luci-milo-dev-ui-demos",
			gcsBaseURL:    gcsServer.URL,
			httpClient:    gcsServer.Client(),
		}
		return f
	}

	t.Run("serves synthesized /ui_version.js when GCS bundle exists", func(t *testing.T) {
		f := setup(t)
		req := httptest.NewRequest(http.MethodGet, "https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui_version.js", nil)
		req.Host = "c8509444-p2-dot-luci-milo-dev.appspot.com"
		rec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: rec, Request: req})

		assert.Loosely(t, rec.Code, should.Equal(http.StatusOK))
		assert.Loosely(t, rec.Header().Values("Content-Security-Policy"), should.Match([]string{"frame-ancestors 'self'"}))
		assert.Loosely(t, rec.Header().Values("X-Frame-Options"), should.Match([]string{"SAMEORIGIN"}))
		assert.Loosely(t, rec.Header().Values("X-Content-Type-Options"), should.Match([]string{"nosniff"}))
		assert.Loosely(t, rec.Header().Values("Cross-Origin-Opener-Policy"), should.Match([]string{"same-origin-allow-popups"}))
		assert.Loosely(t, rec.Body.String(), should.ContainSubstring("self.UI_VERSION = 'c8509444-p2';"))
	})

	t.Run("serves GCS /ui/ui_version.js with UI_COMMIT_SHA when present in bundle and strips extraneous statements", func(t *testing.T) {
		f := setup(t)
		req := httptest.NewRequest(http.MethodGet, "https://c8509444-dot-luci-milo-dev.appspot.com/ui_version.js", nil)
		req.Host = "c8509444-dot-luci-milo-dev.appspot.com"
		rec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: rec, Request: req})

		assert.Loosely(t, rec.Code, should.Equal(http.StatusOK))
		assert.Loosely(t, rec.Body.String(), should.ContainSubstring("self.UI_VERSION = 'c8509444';"))
		assert.Loosely(t, rec.Body.String(), should.ContainSubstring("self.UI_COMMIT_SHA = '6f86e190247751075b5778c4d51d3a7d3eab06f9';"))
		assert.Loosely(t, rec.Body.String(), should.NotContainSubstring("maliciousPayload"))
	})

	t.Run("handles HEAD requests on /ui_version.js and static assets without writing body bytes", func(t *testing.T) {
		f := setup(t)
		headVerReq := httptest.NewRequest(http.MethodHead, "https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui_version.js", nil)
		headVerReq.Host = "c8509444-p2-dot-luci-milo-dev.appspot.com"
		headVerRec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: headVerRec, Request: headVerReq})

		assert.Loosely(t, headVerRec.Code, should.Equal(http.StatusOK))
		assert.Loosely(t, headVerRec.Header().Get("Content-Type"), should.Equal("text/javascript; charset=utf-8"))
		assert.Loosely(t, headVerRec.Header().Get("Content-Length"), should.NotBeEmpty)
		assert.Loosely(t, headVerRec.Body.Len(), should.BeZero)

		headAssetReq := httptest.NewRequest(http.MethodHead, "https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/index-abc.js", nil)
		headAssetReq.Host = "c8509444-p2-dot-luci-milo-dev.appspot.com"
		headAssetRec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: headAssetRec, Request: headAssetReq})

		assert.Loosely(t, headAssetRec.Code, should.Equal(http.StatusOK))
		assert.Loosely(t, headAssetRec.Header().Get("Content-Type"), should.Equal("text/javascript; charset=utf-8"))
		assert.Loosely(t, headAssetRec.Header().Get("Content-Length"), should.Equal("32"))
		assert.Loosely(t, headAssetRec.Header().Get("ETag"), should.Equal(`"etag-index-abc"`))
		assert.Loosely(t, headAssetRec.Header().Get("Last-Modified"), should.Equal("Mon, 19 Oct 2026 00:00:00 GMT"))
		assert.Loosely(t, headAssetRec.Body.Len(), should.BeZero)
	})

	t.Run("serves /ui/manifest.webmanifest with sandboxed CSP and rejects oversized or 5xx upstream responses", func(t *testing.T) {
		f := setup(t)
		manifestReq := httptest.NewRequest(http.MethodGet, "https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/manifest.webmanifest", nil)
		manifestReq.Host = "c8509444-p2-dot-luci-milo-dev.appspot.com"
		manifestRec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: manifestRec, Request: manifestReq})

		assert.Loosely(t, manifestRec.Code, should.Equal(http.StatusOK))
		assert.Loosely(t, manifestRec.Header().Get("Content-Type"), should.Equal("application/manifest+json; charset=utf-8"))
		assert.Loosely(t, manifestRec.Header().Get("Content-Security-Policy"), should.ContainSubstring("sandbox"))

		oversizedReq := httptest.NewRequest(http.MethodGet, "https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/oversized-asset.js", nil)
		oversizedReq.Host = "c8509444-p2-dot-luci-milo-dev.appspot.com"
		oversizedRec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: oversizedRec, Request: oversizedReq})
		assert.Loosely(t, oversizedRec.Code, should.Equal(http.StatusBadGateway))
		assert.Loosely(t, oversizedRec.Header().Get("X-Content-Type-Options"), should.Equal("nosniff"))

		errReq := httptest.NewRequest(http.MethodGet, "https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/storage-error.js", nil)
		errReq.Host = "c8509444-p2-dot-luci-milo-dev.appspot.com"
		errRec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: errRec, Request: errReq})
		assert.Loosely(t, errRec.Code, should.Equal(http.StatusBadGateway))
		assert.Loosely(t, errRec.Header().Get("X-Content-Type-Options"), should.Equal("nosniff"))
	})

	t.Run("serves SPA index.html for deep /ui/* navigation routes including unencoded // in test IDs, encoded test IDs, and spaces", func(t *testing.T) {
		f := setup(t)
		spaRoutes := []string{
			"https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/",
			"https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/fleet/labs/devices",
			"https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/p/chromium/builders/ci/Linux%20Tests",
			"https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/labs/p/chromium/tests/ninja://chrome/test:browser_tests/MyTest.Case/variants",
			"https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/labs/p/chromium/tests/ninja%3A%2F%2Fchrome%2Ftest%3Abrowser_tests%2FMyTest.Case/variants",
		}
		for _, route := range spaRoutes {
			req := httptest.NewRequest(http.MethodGet, route, nil)
			req.Host = "c8509444-p2-dot-luci-milo-dev.appspot.com"
			rec := httptest.NewRecorder()
			f.d.dispatch(&router.Context{Writer: rec, Request: req})

			assert.Loosely(t, rec.Code, should.Equal(http.StatusOK))
			assert.Loosely(t, rec.Header().Get("Cache-Control"), should.Equal("no-cache"))
			assert.Loosely(t, rec.Header().Get("Content-Type"), should.Equal("text/html; charset=utf-8"))
			assert.Loosely(t, rec.Body.String(), should.ContainSubstring("Demo c8509444-p2"))
		}
	})

	t.Run("serves immutable assets with deterministic Content-Type and sandboxes SVG assets", func(t *testing.T) {
		f := setup(t)
		req := httptest.NewRequest(http.MethodGet, "https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/index-abc.js", nil)
		req.Host = "c8509444-p2-dot-luci-milo-dev.appspot.com"
		rec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: rec, Request: req})

		assert.Loosely(t, rec.Code, should.Equal(http.StatusOK))
		assert.Loosely(t, rec.Header().Get("Content-Type"), should.Equal("text/javascript; charset=utf-8"))
		assert.Loosely(t, rec.Header().Get("Cache-Control"), should.ContainSubstring("immutable"))
		assert.Loosely(t, rec.Header().Get("X-Content-Type-Options"), should.Equal("nosniff"))
		assert.Loosely(t, rec.Body.String(), should.ContainSubstring("immutable bundle"))

		svgReq := httptest.NewRequest(http.MethodGet, "https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/logo-123.svg", nil)
		svgReq.Host = "c8509444-p2-dot-luci-milo-dev.appspot.com"
		svgRec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: svgRec, Request: svgReq})

		assert.Loosely(t, svgRec.Code, should.Equal(http.StatusOK))
		assert.Loosely(t, svgRec.Header().Get("Content-Type"), should.Equal("image/svg+xml"))
		assert.Loosely(t, svgRec.Header().Get("Content-Security-Policy"), should.ContainSubstring("sandbox"))
	})

	t.Run("returns 404 directly without falling through to App Engine when an asset or root_sw.js is missing in an existing GCS bundle", func(t *testing.T) {
		f := setup(t)
		for _, missingPath := range []string{"/ui/immutable/missing-chunk.js", "/root_sw.js"} {
			req := httptest.NewRequest(http.MethodGet, "https://c8509444-p2-dot-luci-milo-dev.appspot.com"+missingPath, nil)
			req.Host = "c8509444-p2-dot-luci-milo-dev.appspot.com"
			rec := httptest.NewRecorder()
			f.d.dispatch(&router.Context{Writer: rec, Request: req})

			assert.Loosely(t, rec.Code, should.Equal(http.StatusNotFound))
		}
	})

	t.Run("rejects percent-encoded, dot-segment, and disallowed-extension static asset paths without calling GCS", func(t *testing.T) {
		f := setup(t)
		badTargets := []string{
			"https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/..%2f..%2f..%2f..%2f..%2fattacker-public-bucket/evil.html",
			"https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/%2e%2e/%2e%2e/attacker-public-bucket/evil.html",
			"https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/index-abc.js%3falt=media",
			"https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/index-abc.js%23fragment",
			"https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/sub%5cfile.js",
			"https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable//index-abc.js",
			"https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/evil.html",
			"https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/index%20abc.js",
		}
		for _, target := range badTargets {
			f.requestedPaths = nil
			req := httptest.NewRequest(http.MethodGet, target, nil)
			req.Host = "c8509444-p2-dot-luci-milo-dev.appspot.com"
			rec := httptest.NewRecorder()
			f.d.dispatch(&router.Context{Writer: rec, Request: req})

			assert.Loosely(t, rec.Code, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, f.requestedPaths, should.BeEmpty)
		}

		// Also verify unencoded ".." in URL.Path when RawPath is empty.
		f.requestedPaths = nil
		rawTraversalReq := httptest.NewRequest(http.MethodGet, "https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/index-abc.js", nil)
		rawTraversalReq.Host = "c8509444-p2-dot-luci-milo-dev.appspot.com"
		rawTraversalReq.URL.Path = "/ui/immutable/../../../../../attacker-public-bucket/evil.html"
		rawTraversalReq.URL.RawPath = ""
		rec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: rec, Request: rawTraversalReq})

		assert.Loosely(t, rec.Code, should.Equal(http.StatusBadRequest))
		assert.Loosely(t, f.requestedPaths, should.BeEmpty)
	})

	t.Run("serves allowlisted oauth-demo slot from GCS including promoted CL UI_COMMIT_SHA", func(t *testing.T) {
		f := setup(t)
		verReq := httptest.NewRequest(http.MethodGet, "https://oauth-demo-dot-luci-milo-dev.appspot.com/ui_version.js", nil)
		verReq.Host = "oauth-demo-dot-luci-milo-dev.appspot.com"
		verRec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: verRec, Request: verReq})

		assert.Loosely(t, verRec.Code, should.Equal(http.StatusOK))
		assert.Loosely(t, verRec.Body.String(), should.ContainSubstring("self.UI_VERSION = 'oauth-demo';"))
		assert.Loosely(t, verRec.Body.String(), should.ContainSubstring("self.UI_COMMIT_SHA = '4f43c0cd177d14af983af7275094546b5060f89f';"))
		assert.Loosely(t, verRec.Body.String(), should.NotContainSubstring("maliciousPayload"))

		pageReq := httptest.NewRequest(http.MethodGet, "https://oauth-demo-dot-luci-milo-dev.appspot.com/ui/fleet/p/chromeos/devices", nil)
		pageReq.Host = "oauth-demo-dot-luci-milo-dev.appspot.com"
		pageRec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: pageRec, Request: pageReq})

		assert.Loosely(t, pageRec.Code, should.Equal(http.StatusOK))
		assert.Loosely(t, pageRec.Header().Get("Content-Type"), should.Equal("text/html; charset=utf-8"))
		assert.Loosely(t, pageRec.Body.String(), should.ContainSubstring("OAuth Demo Slot"))

		assetReq := httptest.NewRequest(http.MethodGet, "https://oauth-demo-dot-luci-milo-dev.appspot.com/ui/immutable/oauth-abc.js", nil)
		assetReq.Host = "oauth-demo-dot-luci-milo-dev.appspot.com"
		assetRec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: assetRec, Request: assetReq})

		assert.Loosely(t, assetRec.Code, should.Equal(http.StatusOK))
		assert.Loosely(t, assetRec.Header().Get("Content-Type"), should.Equal("text/javascript; charset=utf-8"))
		assert.Loosely(t, assetRec.Body.String(), should.ContainSubstring("oauth demo bundle"))

		// If oauth-demo/latest/ui/ui_version.js carries a disallowed version (e.g. main build),
		// synthesize /ui_version.js without leaking its UI_COMMIT_SHA.
		badSlotServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/luci-milo-dev-ui-demos/oauth-demo/latest/ui/index.html":
				w.WriteHeader(http.StatusOK)
			case "/luci-milo-dev-ui-demos/oauth-demo/latest/ui/ui_version.js":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("\tself.UI_VERSION = '21426-d228720';\n\tself.UI_COMMIT_SHA = '4f43c0cd177d14af983af7275094546b5060f89f';\n"))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(badSlotServer.Close)
		badSlotDispatcher := &dispatcher{
			demoGCSBucket: "luci-milo-dev-ui-demos",
			gcsBaseURL:    badSlotServer.URL,
			httpClient:    badSlotServer.Client(),
		}
		badVerReq := httptest.NewRequest(http.MethodGet, "https://oauth-demo-dot-luci-milo-dev.appspot.com/ui_version.js", nil)
		badVerReq.Host = "oauth-demo-dot-luci-milo-dev.appspot.com"
		badVerRec := httptest.NewRecorder()
		badSlotDispatcher.dispatch(&router.Context{Writer: badVerRec, Request: badVerReq})
		assert.Loosely(t, badVerRec.Code, should.Equal(http.StatusOK))
		assert.Loosely(t, badVerRec.Body.String(), should.ContainSubstring("self.UI_VERSION = 'oauth-demo';"))
		assert.Loosely(t, badVerRec.Body.String(), should.NotContainSubstring("UI_COMMIT_SHA"))
	})

	t.Run("does not follow upstream GCS 3xx redirects", func(t *testing.T) {
		f := setup(t)
		f.redirectFollowed = false
		req := httptest.NewRequest(http.MethodGet, "https://c8509444-p2-dot-luci-milo-dev.appspot.com/ui/immutable/redirect-asset.js", nil)
		req.Host = "c8509444-p2-dot-luci-milo-dev.appspot.com"
		rec := httptest.NewRecorder()
		f.d.dispatch(&router.Context{Writer: rec, Request: req})

		assert.Loosely(t, rec.Code, should.Equal(http.StatusBadGateway))
		assert.Loosely(t, f.redirectFollowed, should.BeFalse)
		assert.Loosely(t, rec.Body.String(), should.NotContainSubstring("<script>"))
	})
}

func TestMissingDemoFallbackGuard(t *testing.T) {
	t.Parallel()

	demo := demoTarget{ChangeID: "8509444"}

	t.Run("returns explicit 404 when /ui_version.js soft-routes to default main version or prefix-colliding CL", func(t *testing.T) {
		d := &dispatcher{}
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("\tself.UI_VERSION = '21426-d228720';\n\tself.UI_VERSION_TYPE = 'new-ui';\n")),
		}
		err := d.guardMissingDemoFallback(context.Background(), resp, "https", "", demo, "/ui_version.js")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp.StatusCode, should.Equal(http.StatusNotFound))

		bodyBytes, err := io.ReadAll(resp.Body)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, string(bodyBytes), should.ContainSubstring("Demo version c8509444 is not deployed on luci-milo-dev."))
		assert.Loosely(t, string(bodyBytes), should.ContainSubstring("Deploy-Ui-Demo: true"))

		// Verify prefix collision (c850 vs c8509444) and patchset mismatch (c8509444-p3 vs c8509444-p2) are detected.
		assert.Loosely(t, isMismatchedUIVersionJS("\tself.UI_VERSION = 'c8509444';\n", demoTarget{ChangeID: "850"}), should.BeTrue)
		assert.Loosely(t, isMismatchedUIVersionJS("\tself.UI_VERSION = 'c8509444-p2';\n", demoTarget{ChangeID: "8509444", Patchset: "3"}), should.BeTrue)
	})

	t.Run("passes through matching c<CL> version response", func(t *testing.T) {
		d := &dispatcher{}
		originalBody := "\tself.UI_VERSION = 'c8509444-1a2b3c';\n\tself.UI_VERSION_TYPE = 'new-ui';\n"
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader(originalBody)),
		}
		err := d.guardMissingDemoFallback(context.Background(), resp, "https", "", demo, "/ui_version.js")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp.StatusCode, should.Equal(http.StatusOK))

		bodyBytes, err := io.ReadAll(resp.Body)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, string(bodyBytes), should.Equal(originalBody))
	})

	t.Run("returns explicit 404 when X-AppEngine-Default-Version-Fallback header is present", func(t *testing.T) {
		d := &dispatcher{}
		header := make(http.Header)
		header.Set("X-AppEngine-Default-Version-Fallback", "1")
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     header,
			Body:       io.NopCloser(strings.NewReader("<!doctype html>")),
		}
		err := d.guardMissingDemoFallback(context.Background(), resp, "https", "", demo, "/ui/fleet/labs/devices")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp.StatusCode, should.Equal(http.StatusNotFound))
	})

	t.Run("returns explicit 404 on /ui/* when upstream /new-ui/ui_version.js probe shows fallback to main", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/new-ui/ui_version.js" {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("\tself.UI_VERSION = '21426-d228720';\n\tself.UI_VERSION_TYPE = 'new-ui';\n"))
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<!doctype html><title>Default Main</title>"))
		}))
		defer upstream.Close()

		u, err := url.Parse(upstream.URL)
		assert.Loosely(t, err, should.BeNil)

		proxyDispatcher := &dispatcher{
			upstreamScheme: u.Scheme,
			upstreamHost:   u.Host,
			httpClient:     upstream.Client(),
		}
		req := httptest.NewRequest(http.MethodGet, "https://c8509444-dot-luci-milo-dev.appspot.com/ui/fleet/labs/devices", nil)
		req.Host = "c8509444-dot-luci-milo-dev.appspot.com"
		rec := httptest.NewRecorder()

		proxyDispatcher.dispatch(&router.Context{Writer: rec, Request: req})
		assert.Loosely(t, rec.Code, should.Equal(http.StatusNotFound))
		assert.Loosely(t, rec.Body.String(), should.ContainSubstring("Demo version c8509444 is not deployed on luci-milo-dev."))
	})

	t.Run("returns explicit 404 for undeployed oauth-demo slot when soft-routed to main", func(t *testing.T) {
		d := &dispatcher{}
		slotDemo := demoTarget{Slot: "oauth-demo"}
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Status:     "200 OK",
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("\tself.UI_VERSION = '21426-d228720';\n\tself.UI_VERSION_TYPE = 'new-ui';\n")),
		}
		err := d.guardMissingDemoFallback(context.Background(), resp, "https", "", slotDemo, "/ui_version.js")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp.StatusCode, should.Equal(http.StatusNotFound))

		bodyBytes, err := io.ReadAll(resp.Body)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, string(bodyBytes), should.ContainSubstring("Demo version oauth-demo is not deployed on luci-milo-dev."))
		assert.Loosely(t, string(bodyBytes), should.ContainSubstring("DEMO_SLOT=oauth-demo"))
	})

	t.Run("end-to-end reverse proxy preserves /old-ui rollback, security headers, and // in Chromium test IDs", func(t *testing.T) {
		var upstreamPath string
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upstreamPath = r.URL.Path
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok"))
		}))
		defer upstream.Close()

		u, err := url.Parse(upstream.URL)
		assert.Loosely(t, err, should.BeNil)

		proxyDispatcher := &dispatcher{
			upstreamScheme: u.Scheme,
			upstreamHost:   u.Host,
		}
		req := httptest.NewRequest(http.MethodGet, "http://"+u.Host+"/ui/labs/p/chromium/tests/ninja://chrome/test:browser_tests/MyTest.Case/variants", nil)
		req.Host = "luci-milo-dev.appspot.com"
		req.AddCookie(&http.Cookie{Name: "USER_INITIATED_ROLLBACK", Value: "true"})
		rec := httptest.NewRecorder()

		proxyDispatcher.dispatch(&router.Context{Writer: rec, Request: req})
		assert.Loosely(t, rec.Code, should.Equal(http.StatusOK))
		assert.Loosely(t, upstreamPath, should.Equal("/old-ui/ui/labs/p/chromium/tests/ninja://chrome/test:browser_tests/MyTest.Case/variants"))
		assert.Loosely(t, rec.Header().Values("Content-Security-Policy"), should.Match([]string{"frame-ancestors 'self'"}))
		assert.Loosely(t, rec.Header().Values("X-Frame-Options"), should.Match([]string{"SAMEORIGIN"}))
		assert.Loosely(t, rec.Header().Values("X-Content-Type-Options"), should.Match([]string{"nosniff"}))
		assert.Loosely(t, rec.Header().Values("Cross-Origin-Opener-Policy"), should.Match([]string{"same-origin-allow-popups"}))
	})
}

func TestDispatchSecurityHeaders(t *testing.T) {
	t.Parallel()

	t.Run("proxied responses emit single security headers and override upstream duplicates", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("Cross-Origin-Opener-Policy", "unsafe-none")
			w.Header().Add("Cross-Origin-Opener-Policy", "unsafe-none")
			w.Header().Add("X-Frame-Options", "DENY")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("<!doctype html>"))
		}))
		defer upstream.Close()

		u, err := url.Parse(upstream.URL)
		assert.Loosely(t, err, should.BeNil)

		proxyDispatcher := &dispatcher{
			upstreamScheme: u.Scheme,
			upstreamHost:   u.Host,
			httpClient:     upstream.Client(),
		}
		req := httptest.NewRequest(http.MethodGet, "https://ci.chromium.org/ui/fleet/redirects/singledevice", nil)
		req.Host = "ci.chromium.org"
		rec := httptest.NewRecorder()

		proxyDispatcher.dispatch(&router.Context{Writer: rec, Request: req})
		assert.Loosely(t, rec.Code, should.Equal(http.StatusOK))
		assert.Loosely(t, rec.Header().Values("Content-Security-Policy"), should.Match([]string{"frame-ancestors 'self'"}))
		assert.Loosely(t, rec.Header().Values("X-Frame-Options"), should.Match([]string{"SAMEORIGIN"}))
		assert.Loosely(t, rec.Header().Values("X-Content-Type-Options"), should.Match([]string{"nosniff"}))
		assert.Loosely(t, rec.Header().Values("Cross-Origin-Opener-Policy"), should.Match([]string{"same-origin-allow-popups"}))
	})

	t.Run("invalid request host error still sets security headers", func(t *testing.T) {
		proxyDispatcher := &dispatcher{}
		req := httptest.NewRequest(http.MethodGet, "https://ci.chromium.org/ui/", nil)
		req.Host = "ci.chromium.org:9999"
		rec := httptest.NewRecorder()

		proxyDispatcher.dispatch(&router.Context{Writer: rec, Request: req})
		assert.Loosely(t, rec.Code, should.Equal(http.StatusBadRequest))
		assert.Loosely(t, rec.Header().Values("Content-Security-Policy"), should.Match([]string{"frame-ancestors 'self'"}))
		assert.Loosely(t, rec.Header().Values("X-Frame-Options"), should.Match([]string{"SAMEORIGIN"}))
		assert.Loosely(t, rec.Header().Values("X-Content-Type-Options"), should.Match([]string{"nosniff"}))
		assert.Loosely(t, rec.Header().Values("Cross-Origin-Opener-Policy"), should.Match([]string{"same-origin-allow-popups"}))
	})
}
