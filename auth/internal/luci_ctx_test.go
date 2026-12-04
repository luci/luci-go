// Copyright 2017 The LUCI Authors.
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

package internal

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"go.chromium.org/luci/auth/integration/localauth/rpcs"
	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/lucictx"
)

func TestLUCIContextProvider(t *testing.T) {
	t.Parallel()

	// Clear any existing LUCI_CONTEXT["local_auth"], it may be present if the
	// test runs on a LUCI bot.
	baseCtx := lucictx.Set(context.Background(), "local_auth", nil)

	t.Run("Requires local_auth", func(t *testing.T) {
		_, err := NewLUCIContextTokenProvider(baseCtx, []string{"A"}, "", http.DefaultTransport)
		assert.Loosely(t, err, should.ErrLike(`no "local_auth" in LUCI_CONTEXT`))
	})

	t.Run("Requires default_account_id", func(t *testing.T) {
		ctx := lucictx.SetLocalAuth(baseCtx, &lucictx.LocalAuth{
			Accounts: []*lucictx.LocalAuthAccount{{Id: "zzz"}},
		})
		_, err := NewLUCIContextTokenProvider(ctx, []string{"A"}, "", http.DefaultTransport)
		assert.Loosely(t, err, should.ErrLike(`no "default_account_id"`))
	})

	t.Run("With mock server", func(t *testing.T) {
		setupServer := func(t *testing.T) (context.Context, chan any, chan any) {
			t.Helper()
			requests := make(chan any, 10000)
			responses := make(chan any, 1)
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Loosely(t, r.Method, should.Equal("POST"))
				assert.Loosely(t, r.Header.Get("Content-Type"), should.Equal("application/json"))

				switch r.RequestURI {
				case "/rpc/LuciLocalAuthService.GetOAuthToken":
					req := rpcs.GetOAuthTokenRequest{}
					assert.Loosely(t, json.NewDecoder(r.Body).Decode(&req), should.BeNil)
					requests <- req
				case "/rpc/LuciLocalAuthService.GetIDToken":
					req := rpcs.GetIDTokenRequest{}
					assert.Loosely(t, json.NewDecoder(r.Body).Decode(&req), should.BeNil)
					requests <- req
				default:
					http.Error(w, "Unknown method", 404)
				}

				var resp any
				select {
				case resp = <-responses:
				default:
					panic("Unexpected request")
				}

				switch resp := resp.(type) {
				case rpcs.GetOAuthTokenResponse:
					w.WriteHeader(200)
					assert.Loosely(t, json.NewEncoder(w).Encode(resp), should.BeNil)
				case rpcs.GetIDTokenResponse:
					w.WriteHeader(200)
					assert.Loosely(t, json.NewEncoder(w).Encode(resp), should.BeNil)
				case int:
					http.Error(w, http.StatusText(resp), resp)
				default:
					panic("unexpected response type")
				}
			}))
			t.Cleanup(ts.Close)

			ctx := lucictx.SetLocalAuth(baseCtx, &lucictx.LocalAuth{
				RpcPort: uint32(ts.Listener.Addr().(*net.TCPAddr).Port),
				Secret:  []byte("zekret"),
				Accounts: []*lucictx.LocalAuthAccount{
					{Id: "acc_id", Email: "some-acc-email@example.com"},
				},
				DefaultAccountId: "acc_id",
			})
			return ctx, requests, responses
		}

		t.Run("Access tokens", func(t *testing.T) {
			setup := func(t *testing.T) (context.Context, TokenProvider, chan any, chan any) {
				t.Helper()
				ctx, requests, responses := setupServer(t)
				p, err := NewLUCIContextTokenProvider(ctx, []string{"B", "A"}, "", http.DefaultTransport)
				assert.Loosely(t, err, should.BeNil)
				return ctx, p, requests, responses
			}

			t.Run("Happy path", func(t *testing.T) {
				ctx, p, requests, responses := setup(t)
				responses <- rpcs.GetOAuthTokenResponse{
					AccessToken: "zzz",
					Expiry:      1487456796,
				}

				tok, err := p.MintToken(ctx, nil)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, tok, should.Resemble(&Token{
					Token: oauth2.Token{
						AccessToken: "zzz",
						TokenType:   "Bearer",
						Expiry:      time.Unix(1487456796, 0).UTC(),
					},
					IDToken: NoIDToken,
					Email:   "some-acc-email@example.com",
				}))

				assert.Loosely(t, <-requests, should.Resemble(rpcs.GetOAuthTokenRequest{
					BaseRequest: rpcs.BaseRequest{
						Secret:    []byte("zekret"),
						AccountID: "acc_id",
					},
					Scopes: []string{"B", "A"},
				}))
			})

			t.Run("HTTP 500", func(t *testing.T) {
				ctx, p, _, responses := setup(t)
				responses <- 500
				tok, err := p.MintToken(ctx, nil)
				assert.Loosely(t, tok, should.BeNil)
				assert.Loosely(t, err, should.ErrLike(`local auth - HTTP 500`))
				assert.Loosely(t, transient.Tag.In(err), should.BeTrue)
			})

			t.Run("HTTP 403", func(t *testing.T) {
				ctx, p, _, responses := setup(t)
				responses <- 403
				tok, err := p.MintToken(ctx, nil)
				assert.Loosely(t, tok, should.BeNil)
				assert.Loosely(t, err, should.ErrLike(`local auth - HTTP 403`))
				assert.Loosely(t, transient.Tag.In(err), should.BeFalse)
			})

			t.Run("RPC level error", func(t *testing.T) {
				ctx, p, _, responses := setup(t)
				responses <- rpcs.GetOAuthTokenResponse{
					BaseResponse: rpcs.BaseResponse{
						ErrorCode:    123,
						ErrorMessage: "omg, error",
					},
				}
				tok, err := p.MintToken(ctx, nil)
				assert.Loosely(t, tok, should.BeNil)
				assert.Loosely(t, err, should.ErrLike(`local auth - RPC code 123: omg, error`))
				assert.Loosely(t, transient.Tag.In(err), should.BeFalse)
			})
		})

		t.Run("ID tokens", func(t *testing.T) {
			t.Run("Happy path", func(t *testing.T) {
				ctx, requests, responses := setupServer(t)
				p, err := NewLUCIContextTokenProvider(ctx, []string{"audience:test-aud"}, "test-aud", http.DefaultTransport)
				assert.Loosely(t, err, should.BeNil)

				responses <- rpcs.GetIDTokenResponse{
					IDToken: "zzz",
					Expiry:  1487456796,
				}

				tok, err := p.MintToken(ctx, nil)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, tok, should.Resemble(&Token{
					Token: oauth2.Token{
						AccessToken: NoAccessToken,
						TokenType:   "Bearer",
						Expiry:      time.Unix(1487456796, 0).UTC(),
					},
					IDToken: "zzz",
					Email:   "some-acc-email@example.com",
				}))

				assert.Loosely(t, <-requests, should.Resemble(rpcs.GetIDTokenRequest{
					BaseRequest: rpcs.BaseRequest{
						Secret:    []byte("zekret"),
						AccountID: "acc_id",
					},
					Audience: "test-aud",
				}))
			})
		})
	})
}
