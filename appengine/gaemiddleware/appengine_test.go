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

package gaemiddleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.chromium.org/luci/appengine/gaetesting"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/check"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/server/router"
)

func init() {
	// disable this so that we can actually check the logic in these middlewares
	devAppserverBypassFn = func(context.Context) bool { return false }
}

func TestRequireCron(t *testing.T) {
	t.Parallel()

	setup := func() (*bool, router.Handler) {
		hit := false
		f := func(c *router.Context) {
			hit = true
			c.Writer.Write([]byte("ok"))
		}
		return &hit, f
	}

	t.Run("from non-cron fails", func(t *testing.T) {
		hit, f := setup()
		rec := httptest.NewRecorder()
		c := &router.Context{
			Writer:  rec,
			Request: (&http.Request{}).WithContext(gaetesting.TestingContext()),
		}
		router.RunMiddleware(c, router.NewMiddlewareChain(RequireCron), f)
		assert.That(t, *hit, should.BeFalse)
		assert.That(t, rec.Body.String(), should.Equal("error: must be run from cron\n"))
		assert.That(t, rec.Code, should.Equal(http.StatusForbidden))
	})

	t.Run("from non-cron with magical IP fails", func(t *testing.T) {
		hit, f := setup()
		rec := httptest.NewRecorder()
		c := &router.Context{
			Writer: rec,
			Request: (&http.Request{
				RemoteAddr: "0.1.0.1",
			}).WithContext(gaetesting.TestingContext()),
		}
		router.RunMiddleware(c, router.NewMiddlewareChain(RequireCron), f)
		assert.That(t, *hit, should.BeFalse)
		assert.That(t, rec.Body.String(), should.Equal("error: must be run from cron\n"))
		assert.That(t, rec.Code, should.Equal(http.StatusForbidden))
	})

	t.Run("from cron succeeds", func(t *testing.T) {
		for _, ip := range []string{"0.1.0.1", "0.1.0.2:123"} {
			hit, f := setup()
			rec := httptest.NewRecorder()
			c := &router.Context{
				Writer: rec,
				Request: (&http.Request{
					Header: http.Header{
						http.CanonicalHeaderKey("x-appengine-cron"): []string{"true"},
					},
					RemoteAddr: ip,
				}).WithContext(gaetesting.TestingContext()),
			}
			router.RunMiddleware(c, router.NewMiddlewareChain(RequireCron), f)
			assert.That(t, *hit, should.BeTrue, truth.Explain("ip=%q", ip))
			assert.That(t, rec.Body.String(), should.Equal("ok"), truth.Explain("ip=%q", ip))
			assert.That(t, rec.Code, should.Equal(http.StatusOK), truth.Explain("ip=%q", ip))
		}
	})

	t.Run("from wrong IP fails", func(t *testing.T) {
		hit, f := setup()
		rec := httptest.NewRecorder()
		c := &router.Context{
			Writer: rec,
			Request: (&http.Request{
				Header: http.Header{
					http.CanonicalHeaderKey("x-appengine-cron"): []string{"true"},
				},
				RemoteAddr: "127.0.0.1",
			}).WithContext(gaetesting.TestingContext()),
		}
		router.RunMiddleware(c, router.NewMiddlewareChain(RequireCron), f)
		assert.That(t, *hit, should.BeFalse)
		assert.That(t, rec.Body.String(), should.Equal("error: must be run from cron\n"))
		assert.That(t, rec.Code, should.Equal(http.StatusForbidden))
	})
}

func TestRequireTQ(t *testing.T) {
	t.Parallel()

	setup := func() (*bool, router.Handler) {
		hit := false
		f := func(c *router.Context) {
			hit = true
			c.Writer.Write([]byte("ok"))
		}
		return &hit, f
	}

	t.Run("from non-tq fails (wat)", func(t *testing.T) {
		hit, f := setup()
		rec := httptest.NewRecorder()
		c := &router.Context{
			Writer:  rec,
			Request: (&http.Request{}).WithContext(gaetesting.TestingContext()),
		}
		router.RunMiddleware(c, router.NewMiddlewareChain(RequireTaskQueue("wat")), f)
		assert.Loosely(t, *hit, should.BeFalse)
		assert.Loosely(t, rec.Body.String(), should.Equal("error: must be run from the correct taskqueue\n"))
		assert.Loosely(t, rec.Code, should.Equal(http.StatusForbidden))
	})

	t.Run("from non-tq fails", func(t *testing.T) {
		hit, f := setup()
		rec := httptest.NewRecorder()
		c := &router.Context{
			Writer:  rec,
			Request: (&http.Request{}).WithContext(gaetesting.TestingContext()),
		}
		router.RunMiddleware(c, router.NewMiddlewareChain(RequireTaskQueue("")), f)
		assert.Loosely(t, *hit, should.BeFalse)
		assert.Loosely(t, rec.Body.String(), should.Equal("error: must be run from the correct taskqueue\n"))
		assert.Loosely(t, rec.Code, should.Equal(http.StatusForbidden))
	})

	t.Run("from non-tq with magical IP fails", func(t *testing.T) {
		hit, f := setup()
		rec := httptest.NewRecorder()
		c := &router.Context{
			Writer: rec,
			Request: (&http.Request{
				RemoteAddr: "0.1.0.1",
			}).WithContext(gaetesting.TestingContext()),
		}
		router.RunMiddleware(c, router.NewMiddlewareChain(RequireTaskQueue("")), f)
		assert.That(t, *hit, should.BeFalse)
		assert.That(t, rec.Body.String(), should.Equal("error: must be run from the correct taskqueue\n"))
		assert.That(t, rec.Code, should.Equal(http.StatusForbidden))
	})

	t.Run("from wrong tq fails (wat)", func(t *testing.T) {
		hit, f := setup()
		rec := httptest.NewRecorder()
		c := &router.Context{
			Writer: rec,
			Request: (&http.Request{
				Header: http.Header{
					http.CanonicalHeaderKey("x-appengine-queuename"): []string{"else"},
				},
				RemoteAddr: "0.1.0.1",
			}).WithContext(gaetesting.TestingContext()),
		}
		router.RunMiddleware(c, router.NewMiddlewareChain(RequireTaskQueue("wat")), f)
		assert.Loosely(t, *hit, should.BeFalse)
		assert.Loosely(t, rec.Body.String(), should.Equal("error: must be run from the correct taskqueue\n"))
		assert.Loosely(t, rec.Code, should.Equal(http.StatusForbidden))
	})

	t.Run("from right tq succeeds (wat)", func(t *testing.T) {
		hit, f := setup()
		rec := httptest.NewRecorder()
		c := &router.Context{
			Writer: rec,
			Request: (&http.Request{
				Header: http.Header{
					http.CanonicalHeaderKey("x-appengine-queuename"): []string{"wat"},
				},
				RemoteAddr: "0.1.0.2:123",
			}).WithContext(gaetesting.TestingContext()),
		}
		router.RunMiddleware(c, router.NewMiddlewareChain(RequireTaskQueue("wat")), f)
		assert.Loosely(t, *hit, should.BeTrue)
		assert.Loosely(t, rec.Body.String(), should.Equal("ok"))
		assert.Loosely(t, rec.Code, should.Equal(http.StatusOK))
	})

	t.Run("from any tq succeeds", func(t *testing.T) {
		hit, f := setup()
		rec := httptest.NewRecorder()
		c := &router.Context{
			Writer: rec,
			Request: (&http.Request{
				Header: http.Header{
					http.CanonicalHeaderKey("x-appengine-queuename"): []string{"wat"},
				},
				RemoteAddr: "0.1.0.1",
			}).WithContext(gaetesting.TestingContext()),
		}
		router.RunMiddleware(c, router.NewMiddlewareChain(RequireTaskQueue("")), f)
		assert.That(t, *hit, should.BeTrue)
		assert.That(t, rec.Body.String(), should.Equal("ok"))
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
	})

	t.Run("from wrong IP fails", func(t *testing.T) {
		hit, f := setup()
		rec := httptest.NewRecorder()
		c := &router.Context{
			Writer: rec,
			Request: (&http.Request{
				Header: http.Header{
					http.CanonicalHeaderKey("x-appengine-queuename"): []string{"wat"},
				},
				RemoteAddr: "127.0.0.1",
			}).WithContext(gaetesting.TestingContext()),
		}
		router.RunMiddleware(c, router.NewMiddlewareChain(RequireTaskQueue("")), f)
		assert.That(t, *hit, should.BeFalse)
		assert.That(t, rec.Body.String(), should.Equal("error: must be run from the correct taskqueue\n"))
		assert.That(t, rec.Code, should.Equal(http.StatusForbidden))
	})
}

func TestCameFromMagicalIP(t *testing.T) {
	t.Parallel()

	cases := []struct {
		remoteAddr string
		want       bool
	}{
		{"0.1.0.1", true},
		{"0.1.0.2", true},
		{"0.1.0.1:80", true},
		{"0.1.0.2:443", true},
		{"", false},
		{"0.1.0.0", false},
		{"0.1.0.3", false},
		{"127.0.0.1", false},
		{"127.0.0.1:8080", false},
		{"::1", false},
		{"[::1]:8080", false},
		{"not-an-ip", false},
	}

	for _, tc := range cases {
		req := &http.Request{RemoteAddr: tc.remoteAddr}
		check.That(t, cameFromMagicalIP(req), should.Equal(tc.want),
			truth.Explain("RemoteAddr=%q", tc.remoteAddr))
	}
}
