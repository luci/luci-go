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

package serviceaccounts

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/appengine/gaetesting"
	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/auth/realms"
	"go.chromium.org/luci/server/auth/signing"
	"go.chromium.org/luci/server/auth/signing/signingtest"

	"go.chromium.org/luci/tokenserver/api/minter/v1"
	"go.chromium.org/luci/tokenserver/appengine/impl/utils/projectidentity"
)

const (
	testAppID         = "unit-tests"
	testAppVer        = "mocked-ver"
	testServiceVer    = testAppID + "/" + testAppVer
	testCaller        = identity.Identity("project:something")
	testPeer          = identity.Identity("user:service@example.com")
	testPeerIP        = "127.10.10.10"
	testAccount       = identity.Identity("user:sa@example.com")
	testProject       = "test-proj"
	testRealm         = testProject + ":test-realm"
	testProjectScoped = "test-proj-scoped"
	testRealmScoped   = testProjectScoped + ":test-realm"
	testInternalRealm = realms.InternalProject + ":test-realm"
)

var testRequestID = trace.TraceID{1, 2, 3, 4, 5}

func TestMintServiceAccountToken(t *testing.T) {
	type testFixture struct {
		ctx                 context.Context
		mapping             *Mapping
		lastAccessTokenCall auth.MintAccessTokenParams
		lastIDTokenCall     auth.MintIDTokenParams
		loggedTok           *MintedTokenInfo
		rpc                 MintServiceAccountTokenRPC
	}

	setup := func(t *testing.T) *testFixture {
		t.Helper()
		ctx := gaetesting.TestingContext()
		ctx = trace.ContextWithSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{
			TraceID: testRequestID,
		}))
		ctx = logging.SetLevel(ctx, logging.Debug) // coverage for logRequest
		ctx, _ = testclock.UseTime(ctx, testclock.TestRecentTimeUTC)

		// Will be changed on per test case basis.
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity:             testCaller,
			PeerIdentityOverride: testPeer,
			PeerIPOverride:       net.ParseIP(testPeerIP),
			FakeDB: authtest.NewFakeDB(
				authtest.MockPermission(testCaller, testRealm, permMintToken),
				authtest.MockPermission(testAccount, testRealm, permExistInRealm),
				authtest.MockPermission(testCaller, testRealmScoped, permMintToken),
				authtest.MockPermission(testAccount, testRealmScoped, permExistInRealm),
				authtest.MockPermission(testCaller, testInternalRealm, permMintToken),
				authtest.MockPermission(testAccount, testInternalRealm, permExistInRealm),
			),
		})
		mapping, _ := loadMapping(ctx, fmt.Sprintf(`
			mapping {
				project: "%s"
				service_account: "%s"
			}

			use_project_scoped_account: "%s"
			use_project_scoped_account: "%s"
		`, testProject, testAccount.Email(), testProjectScoped, realms.InternalProject))

		err := projectidentity.ProjectIdentities(ctx).Update(ctx, &projectidentity.ProjectIdentity{
			Project: testProjectScoped,
			Email:   "scoped@example.com",
		})
		if err != nil {
			panic(err)
		}

		f := &testFixture{
			ctx:     ctx,
			mapping: mapping,
		}
		f.rpc = MintServiceAccountTokenRPC{
			Signer: signingtest.NewSigner(&signing.ServiceInfo{
				AppID:      testAppID,
				AppVersion: testAppVer,
			}),
			Mapping: func(context.Context) (*Mapping, error) {
				return f.mapping, nil
			},
			ProjectIdentities: projectidentity.ProjectIdentities,
			MintAccessToken: func(ctx context.Context, params auth.MintAccessTokenParams) (*auth.Token, error) {
				f.lastAccessTokenCall = params
				return &auth.Token{
					Token:  "access-token-for-" + params.ServiceAccount,
					Expiry: clock.Now(ctx).Add(time.Hour).Truncate(time.Second),
				}, nil
			},
			MintIDToken: func(ctx context.Context, params auth.MintIDTokenParams) (*auth.Token, error) {
				f.lastIDTokenCall = params
				return &auth.Token{
					Token:  "id-token-for-" + params.ServiceAccount,
					Expiry: clock.Now(ctx).Add(time.Hour).Truncate(time.Second),
				}, nil
			},
			LogToken: func(ctx context.Context, info *MintedTokenInfo) error {
				f.loggedTok = info
				return nil
			},
		}
		return f
	}

	t.Run("Happy path", func(t *testing.T) {
		t.Run("Access token", func(t *testing.T) {
			f := setup(t)
			req := &minter.MintServiceAccountTokenRequest{
				TokenKind:      minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ACCESS_TOKEN,
				ServiceAccount: testAccount.Email(),
				Realm:          testRealm,
				OauthScope:     []string{"scope-z", "scope-a", "scope-a"},
				AuditTags:      []string{"k:v1", "k:v2"},
			}
			resp, err := f.rpc.MintServiceAccountToken(f.ctx, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp, should.Match(&minter.MintServiceAccountTokenResponse{
				Token:          "access-token-for-" + testAccount.Email(),
				Expiry:         timestamppb.New(testclock.TestRecentTimeUTC.Add(time.Hour).Truncate(time.Second)),
				ServiceVersion: testServiceVer,
			}))

			assert.Loosely(t, f.lastAccessTokenCall, should.Match(auth.MintAccessTokenParams{
				ServiceAccount: testAccount.Email(),
				Scopes:         []string{"scope-a", "scope-z"},
				MinTTL:         5 * time.Minute,
			}))

			// We can't use ShouldResemble here because it contains proto messages.
			// Compare field-by-field instead.
			assert.Loosely(t, f.loggedTok.Request, should.Equal(req))
			assert.Loosely(t, f.loggedTok.Response, should.Equal(resp))
			assert.Loosely(t, f.loggedTok.RequestedAt, should.Match(clock.Now(f.ctx)))
			assert.Loosely(t, f.loggedTok.OAuthScopes, should.Match([]string{"scope-a", "scope-z"}))
			assert.Loosely(t, f.loggedTok.RequestIdentity, should.Equal(testCaller))
			assert.Loosely(t, f.loggedTok.PeerIdentity, should.Equal(testPeer))
			assert.Loosely(t, f.loggedTok.ConfigRev, should.Equal("fake-revision"))
			assert.Loosely(t, f.loggedTok.PeerIP.String(), should.Equal(testPeerIP))
			assert.Loosely(t, f.loggedTok.RequestID, should.Equal(testRequestID.String()))
			assert.Loosely(t, f.loggedTok.AuthDBRev, should.BeZero) // FakeDB is always 0
		})

		t.Run("ID token", func(t *testing.T) {
			f := setup(t)
			req := &minter.MintServiceAccountTokenRequest{
				TokenKind:       minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ID_TOKEN,
				ServiceAccount:  testAccount.Email(),
				Realm:           testRealm,
				IdTokenAudience: "test-audience",
				AuditTags:       []string{"k:v1", "k:v2"},
			}
			resp, err := f.rpc.MintServiceAccountToken(f.ctx, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp, should.Match(&minter.MintServiceAccountTokenResponse{
				Token:          "id-token-for-" + testAccount.Email(),
				Expiry:         timestamppb.New(testclock.TestRecentTimeUTC.Add(time.Hour).Truncate(time.Second)),
				ServiceVersion: testServiceVer,
			}))

			assert.Loosely(t, f.lastIDTokenCall, should.Match(auth.MintIDTokenParams{
				ServiceAccount: testAccount.Email(),
				Audience:       "test-audience",
				MinTTL:         5 * time.Minute,
			}))
		})

		t.Run("Delegation through project-scoped account", func(t *testing.T) {
			f := setup(t)
			req := &minter.MintServiceAccountTokenRequest{
				TokenKind:       minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ID_TOKEN,
				ServiceAccount:  testAccount.Email(),
				Realm:           testRealmScoped,
				IdTokenAudience: "test-audience",
				AuditTags:       []string{"k:v1", "k:v2"},
			}
			resp, err := f.rpc.MintServiceAccountToken(f.ctx, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp, should.Match(&minter.MintServiceAccountTokenResponse{
				Token:          "id-token-for-" + testAccount.Email(),
				Expiry:         timestamppb.New(testclock.TestRecentTimeUTC.Add(time.Hour).Truncate(time.Second)),
				ServiceVersion: testServiceVer,
			}))

			assert.Loosely(t, f.lastIDTokenCall, should.Match(auth.MintIDTokenParams{
				ServiceAccount: testAccount.Email(),
				Audience:       "test-audience",
				Delegates:      []string{"scoped@example.com"},
				MinTTL:         5 * time.Minute,
			}))
		})

		t.Run("Delegation through project-scoped account in @internal", func(t *testing.T) {
			f := setup(t)
			req := &minter.MintServiceAccountTokenRequest{
				TokenKind:       minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ID_TOKEN,
				ServiceAccount:  testAccount.Email(),
				Realm:           testInternalRealm,
				IdTokenAudience: "test-audience",
				AuditTags:       []string{"k:v1", "k:v2"},
			}
			resp, err := f.rpc.MintServiceAccountToken(f.ctx, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp, should.Match(&minter.MintServiceAccountTokenResponse{
				Token:          "id-token-for-" + testAccount.Email(),
				Expiry:         timestamppb.New(testclock.TestRecentTimeUTC.Add(time.Hour).Truncate(time.Second)),
				ServiceVersion: testServiceVer,
			}))

			assert.Loosely(t, f.lastIDTokenCall, should.Match(auth.MintIDTokenParams{
				ServiceAccount: testAccount.Email(),
				Audience:       "test-audience",
				MinTTL:         5 * time.Minute,
			}))
		})
	})

	t.Run("Request validation", func(t *testing.T) {
		call := func(t *testing.T, f *testFixture, req *minter.MintServiceAccountTokenRequest) error {
			t.Helper()
			resp, err := f.rpc.MintServiceAccountToken(f.ctx, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, resp, should.BeNil)
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			return err
		}

		t.Run("Bad token kind", func(t *testing.T) {
			f := setup(t)
			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind: 0,
			}), should.ErrLike("token_kind is required"))

			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind: 1234,
			}), should.ErrLike("unrecognized token_kind"))
		})

		t.Run("Bad service account", func(t *testing.T) {
			f := setup(t)
			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind: minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ACCESS_TOKEN,
			}), should.ErrLike("service_account is required"))

			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind:      minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ACCESS_TOKEN,
				ServiceAccount: "bad email",
			}), should.ErrLike("bad service_account"))
		})

		t.Run("Bad realm", func(t *testing.T) {
			f := setup(t)
			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind:      minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ACCESS_TOKEN,
				ServiceAccount: testAccount.Email(),
			}), should.ErrLike("realm is required"))

			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind:      minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ACCESS_TOKEN,
				ServiceAccount: testAccount.Email(),
				Realm:          "not-global",
			}), should.ErrLike("bad realm"))
		})

		t.Run("Bad access token request", func(t *testing.T) {
			f := setup(t)
			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind:      minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ACCESS_TOKEN,
				ServiceAccount: testAccount.Email(),
				Realm:          testRealm,
			}), should.ErrLike("oauth_scope is required"))

			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind:      minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ACCESS_TOKEN,
				ServiceAccount: testAccount.Email(),
				Realm:          testRealm,
				OauthScope:     []string{"zzz", ""},
			}), should.ErrLike("bad oauth_scope: got an empty string"))

			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind:       minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ACCESS_TOKEN,
				ServiceAccount:  testAccount.Email(),
				Realm:           testRealm,
				OauthScope:      []string{"zzz"},
				IdTokenAudience: "aud",
			}), should.ErrLike("id_token_audience must not be used"))
		})

		t.Run("Bad ID token request", func(t *testing.T) {
			f := setup(t)
			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind:      minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ID_TOKEN,
				ServiceAccount: testAccount.Email(),
				Realm:          testRealm,
			}), should.ErrLike("id_token_audience is required"))

			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind:       minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ID_TOKEN,
				ServiceAccount:  testAccount.Email(),
				Realm:           testRealm,
				OauthScope:      []string{"zzz"},
				IdTokenAudience: "aud",
			}), should.ErrLike("oauth_scope must not be used"))
		})

		t.Run("Bad min_validity_duration", func(t *testing.T) {
			f := setup(t)
			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind:           minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ACCESS_TOKEN,
				ServiceAccount:      testAccount.Email(),
				Realm:               testRealm,
				OauthScope:          []string{"zzz"},
				MinValidityDuration: -1,
			}), should.ErrLike("must be positive"))

			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind:           minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ACCESS_TOKEN,
				ServiceAccount:      testAccount.Email(),
				Realm:               testRealm,
				OauthScope:          []string{"zzz"},
				MinValidityDuration: 3601,
			}), should.ErrLike("must be not greater than 3600"))
		})

		t.Run("Bad audit_tags", func(t *testing.T) {
			f := setup(t)
			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind:      minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ACCESS_TOKEN,
				ServiceAccount: testAccount.Email(),
				Realm:          testRealm,
				OauthScope:     []string{"zzz"},
				AuditTags:      []string{"not kv"},
			}), should.ErrLike("bad audit_tags"))
		})

		t.Run("Missing project-scoped identity", func(t *testing.T) {
			f := setup(t)
			assert.Loosely(t, projectidentity.ProjectIdentities(f.ctx).Delete(f.ctx, testProjectScoped), should.BeNil)
			assert.Loosely(t, call(t, f, &minter.MintServiceAccountTokenRequest{
				TokenKind:      minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ACCESS_TOKEN,
				ServiceAccount: testAccount.Email(),
				Realm:          testRealmScoped,
				OauthScope:     []string{"zzz"},
			}), should.ErrLike("project-scoped account for project test-proj-scoped is not configured"))
		})
	})

	t.Run("ACL checks", func(t *testing.T) {
		call := func(t *testing.T, f *testFixture, ctx context.Context) error {
			t.Helper()
			resp, err := f.rpc.MintServiceAccountToken(ctx, &minter.MintServiceAccountTokenRequest{
				TokenKind:      minter.ServiceAccountTokenKind_SERVICE_ACCOUNT_TOKEN_ACCESS_TOKEN,
				ServiceAccount: testAccount.Email(),
				Realm:          testRealm,
				OauthScope:     []string{"scope"},
			})
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, resp, should.BeNil)
			assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
			return err
		}

		t.Run("No mint permission", func(t *testing.T) {
			f := setup(t)
			ctx := auth.WithState(f.ctx, &authtest.FakeState{
				Identity: testCaller,
				FakeDB: authtest.NewFakeDB(
					// Note: no perm permMintToken here.
					authtest.MockPermission(testAccount, testRealm, permExistInRealm),
				),
			})
			assert.Loosely(t, call(t, f, ctx), should.ErrLike("unknown realm or no permission to use service accounts there"))
		})

		t.Run("No existInRealm permission", func(t *testing.T) {
			f := setup(t)
			ctx := auth.WithState(f.ctx, &authtest.FakeState{
				Identity: testCaller,
				FakeDB: authtest.NewFakeDB(
					authtest.MockPermission(testCaller, testRealm, permMintToken),
					// Note: no perm permExistInRealm here.
				),
			})
			assert.Loosely(t, call(t, f, ctx), should.ErrLike("is not in the realm"))
		})

		t.Run("Not in the mapping", func(t *testing.T) {
			f := setup(t)
			f.mapping, _ = loadMapping(f.ctx, fmt.Sprintf(`mapping {}`))
			assert.Loosely(t, call(t, f, f.ctx), should.ErrLike("is not allowed to be used"))
		})
	})
}
