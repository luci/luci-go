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

package openid

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/auth/signing/signingtest"
	"go.chromium.org/luci/server/caching"
)

func TestGoogleIDTokenAuthMethod(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	ctx = caching.WithEmptyProcessCache(ctx)
	ctx = authtest.MockAuthConfig(ctx)
	ctx, _ = testclock.UseTime(ctx, time.Unix(1442540000, 0))

	provider := &fakeIdentityProvider{
		Signer:       signingtest.NewSigner(nil),
		SigningKeyID: "signing-key",
		Issuer:       "https://issuer.example.com",
	}
	provider.start()
	defer provider.stop()

	const fakeHost = "fake-host.example.com"

	setup := func(t *testing.T) (*GoogleIDTokenAuthMethod, func(fakeHost, authHeader string) (*auth.User, error)) {
		t.Helper()
		method := &GoogleIDTokenAuthMethod{
			Audience:      []string{"aud1", "aud2"},
			AudienceCheck: AudienceMatchesHost,
			discoveryURL:  provider.discoveryURL,
		}
		call := func(fakeHost, authHeader string) (*auth.User, error) {
			req := authtest.NewFakeRequestMetadata()
			req.FakeHost = fakeHost
			req.FakeHeader.Set("Authorization", authHeader)
			u, _, err := method.Authenticate(ctx, req)
			return u, err
		}
		return method, call
	}

	t.Run("Skipped if no header", func(t *testing.T) {
		_, call := setup(t)
		user, err := call(fakeHost, "")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, user, should.BeNil)
	})

	t.Run("Skipped if not Bearer", func(t *testing.T) {
		_, call := setup(t)
		user, err := call(fakeHost, "OAuth zzz")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, user, should.BeNil)
	})

	t.Run("Not JWT token and SkipNonJWT == false", func(t *testing.T) {
		_, call := setup(t)
		user, err := call(fakeHost, "Bearer "+"im-not-a-jwt")
		assert.Loosely(t, err, should.ErrLike("bad ID token: bad JWT"))
		assert.Loosely(t, user, should.BeNil)
	})

	t.Run("Not JWT token and SkipNonJWT == true", func(t *testing.T) {
		method, call := setup(t)
		method.SkipNonJWT = true

		user, err := call(fakeHost, "Bearer "+"im-not-a-jwt")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, user, should.BeNil)
	})

	t.Run("Credential forwarding", func(t *testing.T) {
		t.Run("Works with bearer token", func(t *testing.T) {
			method, _ := setup(t)
			req := authtest.NewFakeRequestMetadata()
			req.FakeHost = fakeHost
			req.FakeHeader.Set("Authorization", "Bearer some_token")

			creds, err := method.GetUserCredentials(ctx, req)

			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, creds, should.Resemble(&oauth2.Token{AccessToken: "some_token", TokenType: "Bearer"}))
		})

		t.Run("Doesn't work with non-bearer tokens", func(t *testing.T) {
			method, _ := setup(t)
			req := authtest.NewFakeRequestMetadata()
			req.FakeHost = fakeHost
			req.FakeHeader.Set("Authorization", "some_token")

			_, err := method.GetUserCredentials(ctx, req)

			assert.Loosely(t, err, should.NotBeNil)
		})
	})

	t.Run("Regular user", func(t *testing.T) {
		t.Run("Happy path", func(t *testing.T) {
			_, call := setup(t)
			original := IDToken{
				Iss:           provider.Issuer,
				EmailVerified: true,
				Sub:           "some-sub",
				Email:         "user@example.com",
				Name:          "Some Dude",
				Picture:       "https://picture/url/s64/photo.jpg",
				Aud:           "some-client-id",
				Iat:           clock.Now(ctx).Unix(),
				Exp:           clock.Now(ctx).Add(time.Hour).Unix(),
			}
			token := provider.mintIDToken(ctx, original)
			user, err := call(fakeHost, "Bearer "+token)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, user, should.Resemble(&auth.User{
				Identity: "user:user@example.com",
				Email:    "user@example.com",
				Name:     "Some Dude",
				Picture:  "https://picture/url/s64/photo.jpg",
				ClientID: "some-client-id",
				Extra: &OpenIDTokenInfo{
					JWT:      token,
					Verified: &original,
				},
			}))
		})

		t.Run("Expired token", func(t *testing.T) {
			_, call := setup(t)
			_, err := call(fakeHost, "Bearer "+provider.mintIDToken(ctx, IDToken{
				Iss:           provider.Issuer,
				EmailVerified: true,
				Sub:           "some-sub",
				Email:         "user@example.com",
				Name:          "Some Dude",
				Picture:       "https://picture/url/s64/photo.jpg",
				Aud:           "some-client-id",
				Iat:           clock.Now(ctx).Add(-2 * time.Hour).Unix(),
				Exp:           clock.Now(ctx).Add(-1 * time.Hour).Unix(),
			}))
			assert.Loosely(t, err, should.ErrLike("bad ID token: expired"))
		})

		t.Run("Credentials are forwarded", func(t *testing.T) {
			method, _ := setup(t)
			req := authtest.NewFakeRequestMetadata()
			req.FakeHost = fakeHost
			req.FakeHeader.Set("Authorization", "Bearer some_token")

			creds, err := method.GetUserCredentials(ctx, req)

			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, creds, should.Resemble(&oauth2.Token{AccessToken: "some_token", TokenType: "Bearer"}))
		})
	})

	t.Run("Service account", func(t *testing.T) {
		t.Run("Happy path using Audience field", func(t *testing.T) {
			_, call := setup(t)
			user, err := call(fakeHost, "Bearer "+provider.mintIDToken(ctx, IDToken{
				Iss:           provider.Issuer,
				EmailVerified: true,
				Sub:           "some-sub",
				Email:         "example@example.gserviceaccount.com",
				Aud:           "aud2",
				Iat:           clock.Now(ctx).Unix(),
				Exp:           clock.Now(ctx).Add(time.Hour).Unix(),
			}))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, user, should.Resemble(&auth.User{
				Identity: "user:example@example.gserviceaccount.com",
				Email:    "example@example.gserviceaccount.com",
				Extra:    user.Extra,
			}))
		})

		t.Run("Happy path using AudienceCheck field", func(t *testing.T) {
			_, call := setup(t)
			cases := []struct {
				host string
				aud  string
			}{
				{fakeHost, "https://" + fakeHost},
				{"FAKE-host.example.com", "https://fake-host.EXAMPLE.com"},
				{fakeHost, "https://" + fakeHost + "/blah"},
				{fakeHost + ":443", "https://" + fakeHost},
				{fakeHost, "https://" + fakeHost + ":443"},
				{fakeHost + ":443", "https://" + fakeHost + ":443"},
				{fakeHost + ":8888", "https://" + fakeHost + ":8888"},
			}
			for _, cs := range cases {
				user, err := call(cs.host, "Bearer "+provider.mintIDToken(ctx, IDToken{
					Iss:           provider.Issuer,
					EmailVerified: true,
					Sub:           "some-sub",
					Email:         "example@example.gserviceaccount.com",
					Aud:           cs.aud,
					Iat:           clock.Now(ctx).Unix(),
					Exp:           clock.Now(ctx).Add(time.Hour).Unix(),
				}))
				assert.Loosely(t, err, should.BeNil,
					truth.Explain("host:%s aud:%s", cs.host, cs.aud),
				)
				assert.Loosely(t, user, should.Resemble(&auth.User{
					Identity: "user:example@example.gserviceaccount.com",
					Email:    "example@example.gserviceaccount.com",
					Extra:    user.Extra,
				}))
			}
		})

		t.Run("Mismatched aud in AudienceCheck", func(t *testing.T) {
			_, call := setup(t)
			cases := []struct {
				host string
				aud  string
			}{
				{fakeHost, "what-is-this"},
				{fakeHost, "/abc"},
				{fakeHost, "https://../"},
				{fakeHost, "://" + fakeHost},
				{fakeHost, fakeHost},
				{fakeHost, fakeHost + "/blah"},
				{fakeHost, "https://" + fakeHost + ":8888"},
			}
			for _, cs := range cases {
				_, err := call(cs.host, "Bearer "+provider.mintIDToken(ctx, IDToken{
					Iss:           provider.Issuer,
					EmailVerified: true,
					Sub:           "some-sub",
					Email:         "example@example.gserviceaccount.com",
					Aud:           cs.aud,
					Iat:           clock.Now(ctx).Unix(),
					Exp:           clock.Now(ctx).Add(time.Hour).Unix(),
				}))
				assert.Loosely(t, err, should.Equal(auth.ErrBadAudience),
					truth.Explain("host:%s aud:%s", cs.host, cs.aud),
				)
			}
		})

		t.Run("Happy path using OAuth2 client ID", func(t *testing.T) {
			_, call := setup(t)
			user, err := call(fakeHost, "Bearer "+provider.mintIDToken(ctx, IDToken{
				Iss:           provider.Issuer,
				EmailVerified: true,
				Sub:           "some-sub",
				Email:         "example@example.gserviceaccount.com",
				Aud:           "blah.apps.googleusercontent.com",
				Iat:           clock.Now(ctx).Unix(),
				Exp:           clock.Now(ctx).Add(time.Hour).Unix(),
			}))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, user, should.Resemble(&auth.User{
				Identity: "user:example@example.gserviceaccount.com",
				Email:    "example@example.gserviceaccount.com",
				ClientID: "blah.apps.googleusercontent.com",
				Extra:    user.Extra,
			}))
		})

		t.Run("Unknown audience", func(t *testing.T) {
			_, call := setup(t)
			_, err := call(fakeHost, "Bearer "+provider.mintIDToken(ctx, IDToken{
				Iss:           provider.Issuer,
				EmailVerified: true,
				Sub:           "some-sub",
				Email:         "example@example.gserviceaccount.com",
				Aud:           "what is this",
				Iat:           clock.Now(ctx).Unix(),
				Exp:           clock.Now(ctx).Add(time.Hour).Unix(),
			}))
			assert.Loosely(t, err, should.Equal(auth.ErrBadAudience))
		})
	})
}

type fakeIdentityProvider struct {
	Signer       *signingtest.Signer
	SigningKeyID string
	Issuer       string

	ts           *httptest.Server
	discoveryURL string
}

func (f *fakeIdentityProvider) start() {
	jwks := jwksForTest(f.SigningKeyID, &f.Signer.KeyForTest().PublicKey)

	// Serve the fake discovery document and singing keys.
	f.ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/discovery":
			w.Write([]byte(fmt.Sprintf(`{
					"issuer": "%s",
					"jwks_uri": "%s/jwks"
				}`, f.Issuer, f.ts.URL)))
		case "/jwks":
			json.NewEncoder(w).Encode(jwks)
		default:
			http.Error(w, "Not found", http.StatusNotFound)
		}
	}))

	f.discoveryURL = f.ts.URL + "/discovery"
}

func (f *fakeIdentityProvider) stop() {
	f.ts.Close()
}

func (f *fakeIdentityProvider) mintIDToken(ctx context.Context, tok IDToken) string {
	return idTokenForTest(ctx, &tok, f.SigningKeyID, f.Signer)
}
