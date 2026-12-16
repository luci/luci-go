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

package auth

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/server/caching"
	"go.chromium.org/luci/server/caching/cachingtest"
)

const testScope = "https://example.com/scopes/user.email"

type tokenInfo struct {
	Audience      string `json:"aud"`
	Email         string `json:"email"`
	EmailVerified string `json:"email_verified"`
	Error         string `json:"error_description"`
	ExpiresIn     string `json:"expires_in"`
	Scope         string `json:"scope"`
}

func TestGoogleOAuth2Method(t *testing.T) {
	t.Parallel()

	goodUser := &User{
		Identity: "user:abc@example.com",
		Email:    "abc@example.com",
		ClientID: "client_id",
		Extra: &GoogleOAuth2Info{
			Scopes: []string{testScope, "other", "stuff"},
		},
	}

	type testEnv struct {
		ctx    context.Context
		tc     testclock.TestClock
		checks int
		info   tokenInfo
		status int
		call   func(header string) (*User, error)
	}

	setup := func(t *testing.T) *testEnv {
		t.Helper()
		ctx := caching.WithEmptyProcessCache(context.Background())
		ctx = cachingtest.WithGlobalCache(ctx, map[string]caching.BlobCache{
			oauthValidationCache.Parameters().GlobalNamespace: cachingtest.NewBlobCache(),
		})
		ctx, tc := testclock.UseTime(ctx, testclock.TestRecentTimeUTC)

		tc.SetTimerCallback(func(d time.Duration, t clock.Timer) {
			if testclock.HasTags(t, "oauth-tokeninfo-retry") {
				tc.Add(d)
			}
		})

		env := &testEnv{
			ctx: ctx,
			tc:  tc,
			info: tokenInfo{
				Audience:      "client_id",
				Email:         "abc@example.com",
				EmailVerified: "true",
				ExpiresIn:     "3600",
				Scope:         testScope + " other stuff",
			},
			status: http.StatusOK,
		}

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			env.checks++
			w.WriteHeader(env.status)
			assert.Loosely(t, json.NewEncoder(w).Encode(&env.info), should.BeNil)
		}))
		t.Cleanup(ts.Close)

		env.ctx = ModifyConfig(env.ctx, func(cfg Config) Config {
			cfg.AnonymousTransport = func(context.Context) http.RoundTripper {
				return http.DefaultTransport
			}
			return cfg
		})

		env.call = func(header string) (*User, error) {
			m := GoogleOAuth2Method{
				Scopes:            []string{testScope},
				tokenInfoEndpoint: ts.URL,
			}
			req := makeRequest()
			req.FakeHeader.Set("Authorization", header)
			u, _, err := m.Authenticate(env.ctx, req)
			return u, err
		}

		return env
	}

	t.Run("Works with end users", func(t *testing.T) {
		env := setup(t)
		u, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, u, should.Resemble(goodUser))
	})

	t.Run("Works with service accounts", func(t *testing.T) {
		env := setup(t)
		env.info.Email = "something@example.gserviceaccount.com"
		env.info.Audience = "ignored"
		u, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, u, should.Resemble(&User{
			Identity: "user:something@example.gserviceaccount.com",
			Email:    "something@example.gserviceaccount.com",
			Extra: &GoogleOAuth2Info{
				Scopes: []string{testScope, "other", "stuff"},
			},
		}))
	})

	t.Run("Valid tokens are cached", func(t *testing.T) {
		env := setup(t)
		u, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, u, should.Resemble(goodUser))
		assert.Loosely(t, env.checks, should.Equal(1))

		// Hit the process cache.
		u, err = env.call("Bearer access_token")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, u, should.Resemble(goodUser))

		// Hit the global cache by clearing the local one.
		env.ctx = caching.WithEmptyProcessCache(env.ctx)
		u, err = env.call("Bearer access_token")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, u, should.Resemble(goodUser))

		// No new calls to the token endpoints.
		assert.Loosely(t, env.checks, should.Equal(1))

		// Advance time until the token expires, but the validation outcome is
		// still cached.
		env.tc.Add(time.Hour + time.Second)
		env.status = http.StatusBadRequest

		// Correctly identified as expired, no new calls to the token endpoint.
		_, err = env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))
		assert.Loosely(t, env.checks, should.Equal(1))

		// Advance time a bit more until the token is evicted from the cache.
		env.tc.Add(15 * time.Minute)

		// Correctly identified as expired, via a call to the token endpoint.
		_, err = env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))
		assert.Loosely(t, env.checks, should.Equal(2))
	})

	t.Run("Bad tokens are cached", func(t *testing.T) {
		env := setup(t)
		env.status = http.StatusBadRequest

		_, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))
		assert.Loosely(t, env.checks, should.Equal(1))

		// Hit the process cache.
		_, err = env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))

		// Hit the global cache by clearing the local one.
		env.ctx = caching.WithEmptyProcessCache(env.ctx)
		_, err = env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))

		// Advance time a little bit, the outcome is still cached.
		env.tc.Add(5 * time.Minute)
		_, err = env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))
		assert.Loosely(t, env.checks, should.Equal(1))

		// Advance time until the cache entry expire, the token is rechecked.
		env.tc.Add(15 * time.Minute)
		_, err = env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))
		assert.Loosely(t, env.checks, should.Equal(2))
	})

	t.Run("Bad header", func(t *testing.T) {
		env := setup(t)
		_, err := env.call("broken")
		assert.Loosely(t, err, should.ErrLike("oauth: bad Authorization header"))
	})

	t.Run("HTTP 500", func(t *testing.T) {
		env := setup(t)
		env.status = http.StatusInternalServerError
		_, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.ErrLike("transient error"))
	})

	t.Run("Error response", func(t *testing.T) {
		env := setup(t)
		env.status = http.StatusBadRequest
		env.info.Error = "OMG, error"
		_, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))
	})

	t.Run("No email", func(t *testing.T) {
		env := setup(t)
		env.info.Email = ""
		_, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))
	})

	t.Run("Email not verified", func(t *testing.T) {
		env := setup(t)
		env.info.EmailVerified = "false"
		_, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))
	})

	t.Run("Bad expires_in", func(t *testing.T) {
		env := setup(t)
		env.info.ExpiresIn = "not a number"
		_, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.ErrLike("transient error")) // see the comment in GetTokenInfo
	})

	t.Run("Zero expires_in", func(t *testing.T) {
		env := setup(t)
		env.info.ExpiresIn = "0"
		_, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))
	})

	t.Run("No audience", func(t *testing.T) {
		env := setup(t)
		env.info.Audience = ""
		_, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))
	})

	t.Run("No scope", func(t *testing.T) {
		env := setup(t)
		env.info.Scope = ""
		_, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))
	})

	t.Run("Bad email", func(t *testing.T) {
		env := setup(t)
		env.info.Email = "@@@@"
		_, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))
	})

	t.Run("Missing required scope", func(t *testing.T) {
		env := setup(t)
		env.info.Scope = "some other scopes"
		_, err := env.call("Bearer access_token")
		assert.Loosely(t, err, should.Equal(ErrBadOAuthToken))
	})
}

func TestGetUserCredentials(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	m := GoogleOAuth2Method{}

	call := func(hdr string) (*oauth2.Token, error) {
		req := makeRequest()
		req.FakeHeader.Set("Authorization", hdr)
		return m.GetUserCredentials(ctx, req)
	}

	t.Run("Works", func(t *testing.T) {
		tok, err := call("Bearer abc.def")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, tok, should.Resemble(&oauth2.Token{
			AccessToken: "abc.def",
			TokenType:   "Bearer",
		}))
	})

	t.Run("Normalizes header", func(t *testing.T) {
		tok, err := call("  bearer    abc.def")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, tok, should.Resemble(&oauth2.Token{
			AccessToken: "abc.def",
			TokenType:   "Bearer",
		}))
	})

	t.Run("Bad headers", func(t *testing.T) {
		_, err := call("")
		assert.Loosely(t, err, should.Equal(ErrBadAuthorizationHeader))
		_, err = call("abc.def")
		assert.Loosely(t, err, should.Equal(ErrBadAuthorizationHeader))
		_, err = call("Basic abc.def")
		assert.Loosely(t, err, should.Equal(ErrBadAuthorizationHeader))
	})
}
