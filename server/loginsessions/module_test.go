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

package loginsessions

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/auth/loginsessionspb"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/logging/gologger"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"

	"go.chromium.org/luci/server/loginsessions/internal"
	"go.chromium.org/luci/server/loginsessions/internal/statepb"
	"go.chromium.org/luci/server/router"
	"go.chromium.org/luci/server/secrets"
)

const mockedAuthorizationEndpoint = "http://localhost/authorization"

func TestModule(t *testing.T) {
	t.Parallel()

	now := testclock.TestRecentTimeUTC.Round(time.Millisecond)

	timestampFromNow := func(d time.Duration) *timestamppb.Timestamp {
		return timestamppb.New(now.Add(d))
	}

	// Union of all template args ever passed to templates.
	type templateArgs struct {
		Template            string
		Session             *statepb.LoginSession
		OAuthClient         *internal.OAuthClient
		OAuthState          string
		OAuthRedirectParams map[string]string
		BadCode             bool
		Error               string
	}

	createSessionReq := func() *loginsessionspb.CreateLoginSessionRequest {
		return &loginsessionspb.CreateLoginSessionRequest{
			OauthClientId:          "allowed-client-id",
			OauthScopes:            []string{"scope-0", "scope-1"},
			OauthS256CodeChallenge: "code-challenge",
			ExecutableName:         "executable",
			ClientHostname:         "hostname",
		}
	}

	type testEnv struct {
		ctx     context.Context
		tc      testclock.TestClock
		mod     *loginSessionsModule
		srv     *httptest.Server
		jar     *cookiejar.Jar
		web     *http.Client
		webGET  func(url string) templateArgs
		webPOST func(url string, vals url.Values) templateArgs
	}

	setup := func(t *testing.T) *testEnv {
		t.Helper()
		ctx, tc := testclock.UseTime(context.Background(), now)
		ctx = gologger.StdConfig.Use(ctx)
		ctx = secrets.GeneratePrimaryTinkAEADForTest(ctx)

		opts := &ModuleOptions{
			RootURL: "", // set below after we get httptest server
		}
		mod := &loginSessionsModule{
			opts: opts,
			srv: &loginSessionsServer{
				opts:  opts,
				store: &internal.MemorySessionStore{},
				provider: func(_ context.Context, id string) (*internal.OAuthClient, error) {
					if id == "allowed-client-id" {
						return &internal.OAuthClient{
							AuthorizationEndpoint: mockedAuthorizationEndpoint,
						}, nil
					}
					return nil, nil
				},
			},
			insecureCookie: true,
		}

		handler := router.New()
		handler.Use(router.MiddlewareChain{
			func(rc *router.Context, next router.Handler) {
				rc.Request = rc.Request.WithContext(ctx)
				next(rc)
			},
		})
		mod.installRoutes(handler)
		srv := httptest.NewServer(handler)
		t.Cleanup(srv.Close)

		opts.RootURL = srv.URL

		jar, err := cookiejar.New(nil)
		assert.Loosely(t, err, should.BeNil)
		web := &http.Client{Jar: jar}

		parseWebResponse := func(resp *http.Response, err error) templateArgs {
			t.Helper()
			assert.Loosely(t, err, should.BeNil)
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			assert.Loosely(t, err, should.BeNil)
			var args templateArgs
			assert.Loosely(t, json.Unmarshal(body, &args), should.BeNil)
			return args
		}

		return &testEnv{
			ctx: ctx,
			tc:  tc,
			mod: mod,
			srv: srv,
			jar: jar,
			web: web,
			webGET: func(url string) templateArgs {
				t.Helper()
				return parseWebResponse(web.Get(url))
			},
			webPOST: func(url string, vals url.Values) templateArgs {
				t.Helper()
				return parseWebResponse(web.PostForm(url, vals))
			},
		}
	}

	t.Run("CreateLoginSession + GetLoginSession", func(t *testing.T) {
		env := setup(t)
		session, err := env.mod.srv.CreateLoginSession(env.ctx, createSessionReq())
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, session, should.Match(&loginsessionspb.LoginSession{
			Id:                      session.Id,
			Password:                session.Password,
			State:                   loginsessionspb.LoginSession_PENDING,
			Created:                 timestampFromNow(0),
			Expiry:                  timestampFromNow(sessionExpiry),
			LoginFlowUrl:            fmt.Sprintf("%s/cli/login/%s", env.srv.URL, session.Id),
			PollInterval:            durationpb.New(time.Second),
			ConfirmationCode:        session.ConfirmationCode,
			ConfirmationCodeExpiry:  durationpb.New(confirmationCodeExpiryMax),
			ConfirmationCodeRefresh: durationpb.New(confirmationCodeExpiryRefresh),
		}))

		pwd := session.Password
		session.Password = nil

		got, err := env.mod.srv.GetLoginSession(env.ctx, &loginsessionspb.GetLoginSessionRequest{
			LoginSessionId:       session.Id,
			LoginSessionPassword: pwd,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, got, should.Match(session))

		// Later the confirmation code gets stale and a new one is generated.
		env.tc.Set(now.Add(confirmationCodeExpiryRefresh + time.Second))
		got1, err := env.mod.srv.GetLoginSession(env.ctx, &loginsessionspb.GetLoginSessionRequest{
			LoginSessionId:       session.Id,
			LoginSessionPassword: pwd,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, got1.ConfirmationCode, should.NotEqual(session.ConfirmationCode))

		// Have two codes in the store right now.
		stored, err := env.mod.srv.store.Get(env.ctx, session.Id)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, stored.ConfirmationCodes, should.HaveLength(2))

		// Later the expired code is kicked out of the storage.
		env.tc.Set(now.Add(confirmationCodeExpiryMax + time.Second))
		got2, err := env.mod.srv.GetLoginSession(env.ctx, &loginsessionspb.GetLoginSessionRequest{
			LoginSessionId:       session.Id,
			LoginSessionPassword: pwd,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, got2.ConfirmationCode, should.Equal(got1.ConfirmationCode))

		// Have only one code now.
		stored, err = env.mod.srv.store.Get(env.ctx, session.Id)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, stored.ConfirmationCodes, should.HaveLength(1))

		// Later the session itself expires.
		env.tc.Set(now.Add(sessionExpiry + time.Second))
		exp, err := env.mod.srv.GetLoginSession(env.ctx, &loginsessionspb.GetLoginSessionRequest{
			LoginSessionId:       session.Id,
			LoginSessionPassword: pwd,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, exp, should.Match(&loginsessionspb.LoginSession{
			Id:           session.Id,
			State:        loginsessionspb.LoginSession_EXPIRED,
			Created:      timestampFromNow(0),
			Expiry:       timestampFromNow(sessionExpiry),
			Completed:    timestampFromNow(sessionExpiry + time.Second),
			LoginFlowUrl: fmt.Sprintf("%s/cli/login/%s", env.srv.URL, session.Id),
		}))

		// And this is the final stage.
		env.tc.Set(now.Add(sessionExpiry + time.Hour))
		exp2, err := env.mod.srv.GetLoginSession(env.ctx, &loginsessionspb.GetLoginSessionRequest{
			LoginSessionId:       session.Id,
			LoginSessionPassword: pwd,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, exp2, should.Match(exp))
	})

	t.Run("CreateLoginSession validation", func(t *testing.T) {
		t.Run("Browser headers", func(t *testing.T) {
			env := setup(t)
			ctx := metadata.NewIncomingContext(env.ctx, metadata.Pairs("sec-fetch-site", "none"))
			_, err := env.mod.srv.CreateLoginSession(ctx, createSessionReq())
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		})
		t.Run("Missing OAuth client ID", func(t *testing.T) {
			env := setup(t)
			req := createSessionReq()
			req.OauthClientId = ""
			_, err := env.mod.srv.CreateLoginSession(env.ctx, req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})
		t.Run("Missing OAuth scopes", func(t *testing.T) {
			env := setup(t)
			req := createSessionReq()
			req.OauthScopes = nil
			_, err := env.mod.srv.CreateLoginSession(env.ctx, req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})
		t.Run("Missing OAuth challenge", func(t *testing.T) {
			env := setup(t)
			req := createSessionReq()
			req.OauthS256CodeChallenge = ""
			_, err := env.mod.srv.CreateLoginSession(env.ctx, req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})
		t.Run("Unknown OAuth client", func(t *testing.T) {
			env := setup(t)
			req := createSessionReq()
			req.OauthClientId = "unknown"
			_, err := env.mod.srv.CreateLoginSession(env.ctx, req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		})
	})

	t.Run("GetLoginSession validation", func(t *testing.T) {
		setupSession := func(t *testing.T) (*testEnv, *loginsessionspb.LoginSession) {
			t.Helper()
			env := setup(t)
			session, err := env.mod.srv.CreateLoginSession(env.ctx, createSessionReq())
			assert.Loosely(t, err, should.BeNil)
			return env, session
		}

		t.Run("Browser headers", func(t *testing.T) {
			env, session := setupSession(t)
			ctx := metadata.NewIncomingContext(env.ctx, metadata.Pairs("sec-fetch-site", "none"))
			_, err := env.mod.srv.GetLoginSession(ctx, &loginsessionspb.GetLoginSessionRequest{
				LoginSessionId:       session.Id,
				LoginSessionPassword: session.Password,
			})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		})
		t.Run("Missing ID", func(t *testing.T) {
			env, session := setupSession(t)
			_, err := env.mod.srv.GetLoginSession(env.ctx, &loginsessionspb.GetLoginSessionRequest{
				LoginSessionPassword: session.Password,
			})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})
		t.Run("Missing password", func(t *testing.T) {
			env, session := setupSession(t)
			_, err := env.mod.srv.GetLoginSession(env.ctx, &loginsessionspb.GetLoginSessionRequest{
				LoginSessionId: session.Id,
			})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})
		t.Run("Missing session", func(t *testing.T) {
			env, session := setupSession(t)
			_, err := env.mod.srv.GetLoginSession(env.ctx, &loginsessionspb.GetLoginSessionRequest{
				LoginSessionId:       "missing",
				LoginSessionPassword: session.Password,
			})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.NotFound))
		})
		t.Run("Wrong password", func(t *testing.T) {
			env, session := setupSession(t)
			_, err := env.mod.srv.GetLoginSession(env.ctx, &loginsessionspb.GetLoginSessionRequest{
				LoginSessionId:       session.Id,
				LoginSessionPassword: []byte("wrong"),
			})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.NotFound))
		})
	})

	t.Run("Full successful flow", func(t *testing.T) {
		env := setup(t)
		// The CLI tool starts a new login session.
		sessionReq := createSessionReq()
		session, err := env.mod.srv.CreateLoginSession(env.ctx, sessionReq)
		assert.Loosely(t, err, should.BeNil)

		// The user opens the web page with the session and gets the cookie and
		// the authorization endpoint redirect parameters.
		tmpl := env.webGET(session.LoginFlowUrl)
		assert.Loosely(t, tmpl.Error, should.BeEmpty)
		assert.Loosely(t, tmpl.Template, should.Equal("pages/start.html"))
		assert.Loosely(t, tmpl.OAuthState, should.NotBeEmpty)
		assert.Loosely(t, tmpl.OAuthRedirectParams, should.Match(map[string]string{
			"access_type":           "offline",
			"client_id":             sessionReq.OauthClientId,
			"code_challenge":        sessionReq.OauthS256CodeChallenge,
			"code_challenge_method": "S256",
			"nonce":                 session.Id,
			"prompt":                "consent",
			"redirect_uri":          env.srv.URL + "/cli/confirm",
			"response_type":         "code",
			"scope":                 strings.Join(sessionReq.OauthScopes, " "),
			"state":                 tmpl.OAuthState,
		}))

		// The user goes through the login flow and ends up back with a code.
		// This renders a page asking for the confirmation code.
		confirmURL := env.srv.URL + "/cli/confirm?" + (url.Values{
			"code":  {"authorization-code"},
			"state": {tmpl.OAuthState},
		}).Encode()
		tmpl = env.webGET(confirmURL)
		assert.Loosely(t, tmpl.Error, should.BeEmpty)
		assert.Loosely(t, tmpl.Template, should.Equal("pages/confirm.html"))
		assert.Loosely(t, tmpl.OAuthState, should.NotBeEmpty)

		// A correct confirmation code is entered and accepted.
		tmpl = env.webPOST(confirmURL, url.Values{
			"confirmation_code": {session.ConfirmationCode},
		})
		assert.Loosely(t, tmpl.Error, should.BeEmpty)
		assert.Loosely(t, tmpl.Template, should.Equal("pages/success.html"))

		// The session is completed and the code is returned to the CLI.
		session, err = env.mod.srv.GetLoginSession(env.ctx, &loginsessionspb.GetLoginSessionRequest{
			LoginSessionId:       session.Id,
			LoginSessionPassword: session.Password,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, session, should.Match(&loginsessionspb.LoginSession{
			Id:                     session.Id,
			State:                  loginsessionspb.LoginSession_SUCCEEDED,
			Created:                timestampFromNow(0),
			Expiry:                 timestampFromNow(sessionExpiry),
			Completed:              timestampFromNow(0),
			LoginFlowUrl:           fmt.Sprintf("%s/cli/login/%s", env.srv.URL, session.Id),
			OauthAuthorizationCode: "authorization-code",
			OauthRedirectUrl:       env.srv.URL + "/cli/confirm",
		}))

		// Visiting the session page again shows it is gone.
		tmpl = env.webGET(session.LoginFlowUrl)
		assert.Loosely(t, tmpl.Error, should.ContainSubstring("No such login session"))
	})

	t.Run("Session page errors", func(t *testing.T) {
		setupSession := func(t *testing.T) (*testEnv, *loginsessionspb.LoginSession) {
			t.Helper()
			env := setup(t)
			session, err := env.mod.srv.CreateLoginSession(env.ctx, createSessionReq())
			assert.Loosely(t, err, should.BeNil)
			return env, session
		}

		t.Run("Wrong session ID", func(t *testing.T) {
			env, session := setupSession(t)
			// Opening a non-existent session page is an error.
			tmpl := env.webGET(session.LoginFlowUrl + "extra")
			assert.Loosely(t, tmpl.Error, should.ContainSubstring("No such login session"))
		})

		t.Run("Expired session", func(t *testing.T) {
			env, session := setupSession(t)
			// Opening an old session is an error.
			env.tc.Add(sessionExpiry + time.Second)
			tmpl := env.webGET(session.LoginFlowUrl)
			assert.Loosely(t, tmpl.Error, should.ContainSubstring("No such login session"))
		})
	})

	t.Run("Redirect page errors", func(t *testing.T) {
		setupRedirect := func(t *testing.T) (*testEnv, *loginsessionspb.LoginSession, templateArgs, func(loginsessionspb.LoginSession_State, string)) {
			t.Helper()
			env := setup(t)
			// Create the session and get the session cookie.
			session, err := env.mod.srv.CreateLoginSession(env.ctx, createSessionReq())
			assert.Loosely(t, err, should.BeNil)
			tmpl := env.webGET(session.LoginFlowUrl)
			assert.Loosely(t, tmpl.OAuthState, should.NotBeEmpty)

			checkSessionState := func(state loginsessionspb.LoginSession_State, msg string) {
				t.Helper()
				session, err := env.mod.srv.GetLoginSession(env.ctx, &loginsessionspb.GetLoginSessionRequest{
					LoginSessionId:       session.Id,
					LoginSessionPassword: session.Password,
				})
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, session.State, should.Equal(state))
				assert.Loosely(t, session.OauthError, should.Equal(msg))
			}

			return env, session, tmpl, checkSessionState
		}

		t.Run("OK", func(t *testing.T) {
			env, session, tmpl, checkSessionState := setupRedirect(t)
			// Just double check the test setup is correct.
			confirmURL := env.srv.URL + "/cli/confirm?" + (url.Values{
				"state": {tmpl.OAuthState},
				"code":  {"authorization-code"},
			}).Encode()
			env.webPOST(confirmURL, url.Values{
				"confirmation_code": {session.ConfirmationCode},
			})
			checkSessionState(loginsessionspb.LoginSession_SUCCEEDED, "")
		})

		t.Run("No OAuth code or error", func(t *testing.T) {
			env, _, tmpl, checkSessionState := setupRedirect(t)
			confirmURL := env.srv.URL + "/cli/confirm?" + (url.Values{
				"state": {tmpl.OAuthState},
			}).Encode()
			tmpl = env.webGET(confirmURL)
			assert.Loosely(t, tmpl.Error, should.ContainSubstring("The authorization provider returned error code: unknown"))
			checkSessionState(loginsessionspb.LoginSession_FAILED, "unknown")
		})

		t.Run("OAuth error", func(t *testing.T) {
			env, _, tmpl, checkSessionState := setupRedirect(t)
			confirmURL := env.srv.URL + "/cli/confirm?" + (url.Values{
				"state": {tmpl.OAuthState},
				"error": {"boom"},
			}).Encode()
			tmpl = env.webGET(confirmURL)
			assert.Loosely(t, tmpl.Error, should.ContainSubstring("The authorization provider returned error code: boom"))
			checkSessionState(loginsessionspb.LoginSession_FAILED, "boom")
		})

		t.Run("No state", func(t *testing.T) {
			env, _, _, checkSessionState := setupRedirect(t)
			confirmURL := env.srv.URL + "/cli/confirm?" + (url.Values{
				"error": {"boom"},
			}).Encode()
			tmpl := env.webGET(confirmURL)
			assert.Loosely(t, tmpl.Error, should.ContainSubstring("The authorization provider returned error code: boom"))
			checkSessionState(loginsessionspb.LoginSession_PENDING, "")
		})

		t.Run("Bad state", func(t *testing.T) {
			env, _, tmpl, checkSessionState := setupRedirect(t)
			confirmURL := env.srv.URL + "/cli/confirm?" + (url.Values{
				"state": {tmpl.OAuthState[:20]},
				"code":  {"authorization-code"},
			}).Encode()
			tmpl = env.webGET(confirmURL)
			assert.Loosely(t, tmpl.Error, should.ContainSubstring("Internal server error"))
			checkSessionState(loginsessionspb.LoginSession_PENDING, "")
		})

		t.Run("Expired session", func(t *testing.T) {
			env, _, tmpl, checkSessionState := setupRedirect(t)
			env.tc.Add(sessionExpiry + time.Second)
			confirmURL := env.srv.URL + "/cli/confirm?" + (url.Values{
				"state": {tmpl.OAuthState},
				"code":  {"authorization-code"},
			}).Encode()
			tmpl = env.webGET(confirmURL)
			assert.Loosely(t, tmpl.Error, should.ContainSubstring("finished or expired"))
			checkSessionState(loginsessionspb.LoginSession_EXPIRED, "")
		})

		t.Run("Missing login cookie", func(t *testing.T) {
			env, _, tmpl, checkSessionState := setupRedirect(t)
			emptyJar, err := cookiejar.New(nil)
			assert.Loosely(t, err, should.BeNil)
			env.web.Jar = emptyJar
			confirmURL := env.srv.URL + "/cli/confirm?" + (url.Values{
				"state": {tmpl.OAuthState},
				"code":  {"authorization-code"},
			}).Encode()
			tmpl = env.webGET(confirmURL)
			assert.Loosely(t, tmpl.Error, should.ContainSubstring("finished or expired"))
			checkSessionState(loginsessionspb.LoginSession_PENDING, "")
		})

		t.Run("Wrong login cookie", func(t *testing.T) {
			env, session, tmpl, checkSessionState := setupRedirect(t)
			u, err := url.Parse(env.srv.URL + "/cli/session")
			assert.Loosely(t, err, should.BeNil)
			env.jar.SetCookies(u, []*http.Cookie{
				{
					Name:     env.mod.loginCookieName(session.Id),
					Value:    base64.RawURLEncoding.EncodeToString([]byte("wrong")),
					Path:     "/cli/",
					MaxAge:   100000,
					HttpOnly: true,
				},
			})
			confirmURL := env.srv.URL + "/cli/confirm?" + (url.Values{
				"state": {tmpl.OAuthState},
				"code":  {"authorization-code"},
			}).Encode()
			tmpl = env.webGET(confirmURL)
			assert.Loosely(t, tmpl.Error, should.ContainSubstring("finished or expired"))
			checkSessionState(loginsessionspb.LoginSession_PENDING, "")
		})

		t.Run("Wrong confirmation code", func(t *testing.T) {
			setupConfirm := func(t *testing.T) (*testEnv, *loginsessionspb.LoginSession, string, func(loginsessionspb.LoginSession_State, string)) {
				t.Helper()
				env, session, tmpl, checkSessionState := setupRedirect(t)
				confirmURL := env.srv.URL + "/cli/confirm?" + (url.Values{
					"state": {tmpl.OAuthState},
					"code":  {"authorization-code"},
				}).Encode()
				return env, session, confirmURL, checkSessionState
			}

			t.Run("Empty", func(t *testing.T) {
				env, _, confirmURL, checkSessionState := setupConfirm(t)
				tmpl := env.webPOST(confirmURL, url.Values{
					"confirmation_code": {""},
				})
				assert.Loosely(t, tmpl.BadCode, should.BeTrue)
				checkSessionState(loginsessionspb.LoginSession_PENDING, "")
			})

			t.Run("Wrong", func(t *testing.T) {
				env, _, confirmURL, checkSessionState := setupConfirm(t)
				tmpl := env.webPOST(confirmURL, url.Values{
					"confirmation_code": {"wrong"},
				})
				assert.Loosely(t, tmpl.BadCode, should.BeTrue)
				checkSessionState(loginsessionspb.LoginSession_PENDING, "")
			})

			t.Run("Stale, but still valid", func(t *testing.T) {
				env, session, confirmURL, checkSessionState := setupConfirm(t)
				env.tc.Add(confirmationCodeExpiryRefresh + time.Second)
				env.webPOST(confirmURL, url.Values{
					"confirmation_code": {session.ConfirmationCode},
				})
				checkSessionState(loginsessionspb.LoginSession_SUCCEEDED, "")
			})

			t.Run("Expired", func(t *testing.T) {
				env, session, confirmURL, checkSessionState := setupConfirm(t)
				env.tc.Add(confirmationCodeExpiryMax + time.Second)
				tmpl := env.webPOST(confirmURL, url.Values{
					"confirmation_code": {session.ConfirmationCode},
				})
				assert.Loosely(t, tmpl.BadCode, should.BeTrue)
				checkSessionState(loginsessionspb.LoginSession_PENDING, "")
			})
		})
	})

	t.Run("Session cancellation", func(t *testing.T) {
		env := setup(t)
		// Create the session and get the session cookie.
		session, err := env.mod.srv.CreateLoginSession(env.ctx, createSessionReq())
		assert.Loosely(t, err, should.BeNil)
		tmpl := env.webGET(session.LoginFlowUrl)
		assert.Loosely(t, tmpl.OAuthState, should.NotBeEmpty)

		// Cancel it.
		tmpl = env.webPOST(env.srv.URL+"/cli/cancel", url.Values{
			"state": {tmpl.OAuthState},
		})
		assert.Loosely(t, tmpl.Template, should.Equal("pages/canceled.html"))

		// Verify it is indeed canceled.
		session, err = env.mod.srv.GetLoginSession(env.ctx, &loginsessionspb.GetLoginSessionRequest{
			LoginSessionId:       session.Id,
			LoginSessionPassword: session.Password,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, session.State, should.Equal(loginsessionspb.LoginSession_CANCELED))
	})
}
