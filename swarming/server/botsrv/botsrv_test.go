// Copyright 2022 The LUCI Authors.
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

package botsrv

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/router"
	"go.chromium.org/luci/server/secrets"
	"go.chromium.org/luci/tokenserver/auth/machine"

	configpb "go.chromium.org/luci/swarming/proto/config"
	internalspb "go.chromium.org/luci/swarming/proto/internals"
	"go.chromium.org/luci/swarming/server/botsession"
	"go.chromium.org/luci/swarming/server/cfg/cfgtest"
	"go.chromium.org/luci/swarming/server/hmactoken"
)

type testRequest struct {
	Session []byte
}

func (r *testRequest) ExtractSession() []byte   { return r.Session }
func (r *testRequest) ExtractDebugRequest() any { return r }

func TestBotHandler(t *testing.T) {
	t.Parallel()

	now := time.Date(2044, time.April, 4, 4, 4, 4, 4, time.UTC)

	goodDims := []string{
		"id:good-bot",
		"pool:some-pool",
		"os:Linux",
	}

	goodBotAuth := &configpb.BotAuth{
		RequireLuciMachineToken: new(configpb.BotAuth_LuciMachineToken),
	}

	makeSession := func(botID, sessionID string, ba *configpb.BotAuth) *internalspb.Session {
		return &internalspb.Session{
			BotId:     botID,
			SessionId: sessionID,
			Expiry:    timestamppb.New(now.Add(5 * time.Minute)),
			BotConfig: &internalspb.BotConfig{
				Expiry:  timestamppb.New(now.Add(5 * time.Minute)),
				BotAuth: []*configpb.BotAuth{ba},
			},
			LastSeenConfig: timestamppb.New(now),
		}
	}

	type testEnv struct {
		srv             *Server
		callRaw         func(uri string, body []byte, ct string, mockedResp Response, mockedErr error) (b *testRequest, req *Request, status int, resp string)
		call            func(uri string, body testRequest, mockedResp Response, mockedErr error) (b *testRequest, req *Request, status int, resp string)
		genSessionToken func(s *internalspb.Session) []byte
	}

	setup := func(t *testing.T) *testEnv {
		t.Helper()
		ctx := memory.Use(context.Background())
		ctx, _ = testclock.UseTime(ctx, now)

		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: "bot:ignored",
			UserExtra: &machine.MachineTokenInfo{
				FQDN: "good-bot.fqdn",
			},
		})

		srv := &Server{
			router: router.New(),
			hmacSecret: hmactoken.NewStaticSecret(secrets.Secret{
				Active:  []byte("secret"),
				Passive: [][]byte{[]byte("also-secret")},
			}),
			cfg: cfgtest.MockConfigs(ctx, cfgtest.NewMockedConfigs()),
			knownBots: func(ctx context.Context, botID string) (*KnownBotInfo, error) {
				if botID == "good-bot" {
					return &KnownBotInfo{
						SessionID:  "good-session-id",
						Dimensions: goodDims,
					}, nil
				}
				return nil, nil
			},
		}

		var lastBody *testRequest
		var lastRequest *Request
		var nextResponse Response
		var nextError error
		JSON(srv, "/with-session", func(_ context.Context, body *testRequest, r *Request) (Response, error) {
			lastBody = body
			lastRequest = r
			return nextResponse, nextError
		})
		NoSessionJSON(srv, "/no-session", func(_ context.Context, body *testRequest, r *Request) (Response, error) {
			lastBody = body
			lastRequest = r
			return nextResponse, nextError
		})

		callRaw := func(uri string, body []byte, ct string, mockedResp Response, mockedErr error) (b *testRequest, req *Request, status int, resp string) {
			t.Helper()
			lastRequest = nil
			nextResponse = mockedResp
			nextError = mockedErr
			rq := httptest.NewRequest("POST", uri, bytes.NewReader(body)).WithContext(ctx)
			if ct != "" {
				rq.Header.Set("Content-Type", ct)
			}
			rw := httptest.NewRecorder()
			srv.router.ServeHTTP(rw, rq)
			res := rw.Result()
			if res.StatusCode == http.StatusOK {
				assert.Loosely(t, res.Header.Get("Content-Type"), should.Equal("application/json; charset=utf-8"))
			}
			respBody, _ := io.ReadAll(res.Body)
			return lastBody, lastRequest, res.StatusCode, string(respBody)
		}

		call := func(uri string, body testRequest, mockedResp Response, mockedErr error) (b *testRequest, req *Request, status int, resp string) {
			t.Helper()
			blob, err := json.Marshal(&body)
			assert.NoErr(t, err)
			return callRaw(uri, blob, "application/json; charset=utf-8", mockedResp, mockedErr)
		}

		genSessionToken := func(s *internalspb.Session) []byte {
			tok, err := botsession.Marshal(s, srv.hmacSecret)
			if err != nil {
				panic(err)
			}
			return tok
		}

		return &testEnv{
			srv:             srv,
			callRaw:         callRaw,
			call:            call,
			genSessionToken: genSessionToken,
		}
	}

	t.Run("Happy path", func(t *testing.T) {
		t.Run("With session", func(t *testing.T) {
			env := setup(t)
			session := makeSession("good-bot", "sid", goodBotAuth)
			req := testRequest{
				Session: env.genSessionToken(session),
			}

			body, seenReq, status, resp := env.call("/with-session", req, "some-response", nil)
			assert.Loosely(t, status, should.Equal(http.StatusOK))
			assert.Loosely(t, resp, should.Equal("\"some-response\"\n"))
			assert.Loosely(t, body, should.Match(&req))
			assert.Loosely(t, seenReq.Session, should.Match(session))
			assert.Loosely(t, seenReq.Dimensions, should.Match(goodDims))
		})

		t.Run("No session", func(t *testing.T) {
			env := setup(t)
			req := testRequest{
				Session: []byte("ignored"),
			}
			body, seenReq, status, resp := env.call("/no-session", req, "some-response", nil)
			assert.Loosely(t, status, should.Equal(http.StatusOK))
			assert.Loosely(t, resp, should.Equal("\"some-response\"\n"))
			assert.Loosely(t, body, should.Match(&req))
			assert.Loosely(t, seenReq.Session, should.BeNil)
			assert.Loosely(t, seenReq.Dimensions, should.BeNil)
		})
	})

	t.Run("Bad Content-Type", func(t *testing.T) {
		env := setup(t)
		for _, uri := range []string{"/with-session", "/no-session"} {
			_, seenReq, status, resp := env.callRaw(uri, []byte("ignored"), "application/x-www-form-urlencoded", nil, nil)
			assert.Loosely(t, seenReq, should.BeNil)
			assert.Loosely(t, status, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, resp, should.ContainSubstring("bad content type"))
		}
	})

	t.Run("Not JSON", func(t *testing.T) {
		env := setup(t)
		for _, uri := range []string{"/with-session", "/no-session"} {
			_, seenReq, status, resp := env.callRaw(uri, []byte("what is this"), "application/json; charset=utf-8", nil, nil)
			assert.Loosely(t, seenReq, should.BeNil)
			assert.Loosely(t, status, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, resp, should.ContainSubstring("failed to deserialized"))
		}
	})

	t.Run("No session token", func(t *testing.T) {
		env := setup(t)
		req := testRequest{}

		_, seenReq, status, resp := env.call("/with-session", req, "some-response", nil)
		assert.Loosely(t, seenReq, should.BeNil)
		assert.Loosely(t, status, should.Equal(http.StatusUnauthorized))
		assert.Loosely(t, resp, should.ContainSubstring("no session token"))
	})

	t.Run("Malformed session token", func(t *testing.T) {
		env := setup(t)
		req := testRequest{
			Session: []byte("not-a-token"),
		}

		_, seenReq, status, resp := env.call("/with-session", req, "some-response", nil)
		assert.Loosely(t, seenReq, should.BeNil)
		assert.Loosely(t, status, should.Equal(http.StatusUnauthorized))
		assert.Loosely(t, resp, should.ContainSubstring("failed to verify or deserialize session token"))
	})

	t.Run("Broken session proto", func(t *testing.T) {
		env := setup(t)
		session := makeSession("good-bot", "sid", goodBotAuth)
		session.BotConfig = nil

		req := testRequest{
			Session: env.genSessionToken(session),
		}

		_, seenReq, status, resp := env.call("/with-session", req, "some-response", nil)
		assert.Loosely(t, seenReq, should.BeNil)
		assert.Loosely(t, status, should.Equal(http.StatusInternalServerError))
		assert.Loosely(t, resp, should.ContainSubstring("session proto is broken: no bot_config"))
	})

	t.Run("Expired session token", func(t *testing.T) {
		env := setup(t)
		session := makeSession("good-bot", "sid", goodBotAuth)
		session.Expiry = timestamppb.New(now.Add(-5 * time.Minute))

		req := testRequest{
			Session: env.genSessionToken(session),
		}

		_, seenReq, status, resp := env.call("/with-session", req, "some-response", nil)
		assert.Loosely(t, seenReq, should.BeNil)
		assert.Loosely(t, status, should.Equal(http.StatusUnauthorized))
		assert.Loosely(t, resp, should.ContainSubstring("session token has expired 5m0s ago"))
	})

	t.Run("Expired session config", func(t *testing.T) {
		env := setup(t)
		session := makeSession("good-bot", "sid", goodBotAuth)
		session.BotConfig.Expiry = timestamppb.New(now.Add(-5 * time.Minute))

		req := testRequest{
			Session: env.genSessionToken(session),
		}

		_, seenReq, status, resp := env.call("/with-session", req, "some-response", nil)
		assert.Loosely(t, seenReq, should.BeNil)
		assert.Loosely(t, status, should.Equal(http.StatusUnauthorized))
		assert.Loosely(t, resp, should.ContainSubstring("session config has expired 5m0s ago"))
	})

	t.Run("Unauthorized bot", func(t *testing.T) {
		env := setup(t)
		session := makeSession("good-bot", "sid", &configpb.BotAuth{
			RequireServiceAccount: []string{"something-else@example.com"},
		})

		req := testRequest{
			Session: env.genSessionToken(session),
		}

		_, seenReq, status, resp := env.call("/with-session", req, "some-response", nil)
		assert.Loosely(t, seenReq, should.BeNil)
		assert.Loosely(t, status, should.Equal(http.StatusUnauthorized))
		assert.Loosely(t, resp, should.ContainSubstring("bad bot credentials"))
	})

	t.Run("Unknown bot", func(t *testing.T) {
		env := setup(t)
		session := makeSession("good-bot", "sid", goodBotAuth)
		env.srv.knownBots = func(ctx context.Context, botID string) (*KnownBotInfo, error) {
			return nil, nil // all bots are unknown
		}

		req := testRequest{
			Session: env.genSessionToken(session),
		}

		_, seenReq, status, resp := env.call("/with-session", req, "some-response", nil)
		assert.Loosely(t, seenReq, should.BeNil)
		assert.Loosely(t, status, should.Equal(http.StatusForbidden))
		assert.Loosely(t, resp, should.ContainSubstring("is not a registered bot"))
	})

	t.Run("Bad bot dimensions in datastore", func(t *testing.T) {
		env := setup(t)
		session := makeSession("good-bot", "sid", goodBotAuth)
		env.srv.knownBots = func(ctx context.Context, botID string) (*KnownBotInfo, error) {
			return &KnownBotInfo{
				SessionID:  "sid",
				Dimensions: []string{"id:wrong-id"},
			}, nil
		}

		req := testRequest{
			Session: env.genSessionToken(session),
		}

		_, seenReq, status, resp := env.call("/with-session", req, "some-response", nil)
		assert.Loosely(t, seenReq, should.BeNil)
		assert.Loosely(t, status, should.Equal(http.StatusInternalServerError))
		assert.Loosely(t, resp, should.ContainSubstring("wrong stored \"id\" dimension"))
	})
}

func TestBotDimensions(t *testing.T) {
	t.Parallel()

	dims := BotDimensions{
		"k1:v1",
		"k1:v2",
		"k2:v3",
		"broken",
	}

	assert.That(t, dims.DimensionValues("k1"), should.Match([]string{"v1", "v2"}))
	assert.That(t, dims.DimensionValues("??"), should.Match([]string(nil)))
	assert.That(t, dims.ToMap(), should.Match(map[string][]string{
		"k1": {"v1", "v2"},
		"k2": {"v3"},
	}))
}
