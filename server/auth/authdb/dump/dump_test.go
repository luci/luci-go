// Copyright 2019 The LUCI Authors.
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

package dump

import (
	"context"
	"crypto/sha512"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"google.golang.org/protobuf/proto"

	"go.chromium.org/luci/common/retry"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/server/auth/authdb"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/auth/service/protocol"
	"go.chromium.org/luci/server/auth/signing/signingtest"
)

func TestFetcher(t *testing.T) {
	t.Parallel()

	signer := signingtest.NewSigner(nil)

	type testEnv struct {
		ctx                context.Context
		serverAllowAccess  bool   // is caller allowed to access authdb?
		serverHasAccessNow bool   // does caller have access right now?
		serverDumpPath     string // where server dumps AuthDB
		serverSignerID     string // ID used to sign blob by the server
		serverSignature    []byte // if non-nil, mocked signature
		serverLatestRev    int64  // revision of the latest dump
		serverLatestVal    string // payload in the latest dump
		f                  Fetcher
	}

	setup := func(t *testing.T) *testEnv {
		t.Helper()

		env := &testEnv{
			ctx:                authtest.MockAuthConfig(context.Background()),
			serverAllowAccess:  true,
			serverHasAccessNow: false,
			serverDumpPath:     "bucket/prefix",
			serverSignerID:     "auth-service-id",
			serverSignature:    nil,
			serverLatestRev:    1234,
			serverLatestVal:    "latest",
		}

		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/auth_service/api/v1/authdb/subscription/authorization":
				if !env.serverAllowAccess {
					w.WriteHeader(403)
				} else {
					env.serverHasAccessNow = true
					w.Write([]byte(fmt.Sprintf(`{"gs":{"auth_db_gs_path":%q}}`, env.serverDumpPath)))
				}
			case "/bucket/prefix/latest.json":
				if !env.serverHasAccessNow {
					w.WriteHeader(403)
				} else {
					w.Write([]byte(fmt.Sprintf(`{"auth_db_rev": "%d"}`, env.serverLatestRev)))
				}
			case "/bucket/prefix/latest.db":
				if !env.serverHasAccessNow {
					w.WriteHeader(403)
				} else {
					w.Write(genSignedAuthDB(env.ctx, signer,
						env.serverSignerID, env.serverSignature, env.serverLatestRev, env.serverLatestVal))
				}
			default:
				assert.Loosely(t, r.URL, should.BeEmpty)
			}
		}))
		t.Cleanup(ts.Close)

		signingCerts, err := signer.Certificates(env.ctx)
		assert.Loosely(t, err, should.BeNil)

		env.f = Fetcher{
			StorageDumpPath:    "bucket/prefix",
			AuthServiceURL:     ts.URL,
			AuthServiceAccount: env.serverSignerID,
			OAuthScopes:        []string{"scope1", "scope2"},

			testRetryPolicy:   func() retry.Iterator { return &retry.Limited{Retries: 0} },
			testStorageURL:    ts.URL,
			testStorageClient: http.DefaultClient,
			testSigningCerts:  signingCerts,
		}

		return env
	}

	t.Run("Fetching works", func(t *testing.T) {
		setupFetched := func(t *testing.T) (*testEnv, *authdb.SnapshotDB) {
			t.Helper()
			env := setup(t)
			db, err := env.f.FetchAuthDB(env.ctx, nil)
			assert.Loosely(t, err, should.BeNil)
			assertAuthDB(t, db, env.serverLatestRev, env.serverLatestVal)
			return env, db
		}

		t.Run("Skips updating if nothing has changed", func(t *testing.T) {
			env, db := setupFetched(t)
			fetched, err := env.f.FetchAuthDB(env.ctx, db)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, fetched == db, should.BeTrue) // the exact same object
		})

		t.Run("Updates if the revision goes up", func(t *testing.T) {
			env, db := setupFetched(t)
			env.serverLatestRev++
			env.serverLatestVal = "newer"

			fetched, err := env.f.FetchAuthDB(env.ctx, db)
			assert.Loosely(t, err, should.BeNil)
			assertAuthDB(t, fetched, env.serverLatestRev, env.serverLatestVal)
		})

		t.Run("Refuses to update if the revision goes down", func(t *testing.T) {
			env, db := setupFetched(t)
			env.serverLatestRev--
			env.serverLatestVal = "older"

			fetched, err := env.f.FetchAuthDB(env.ctx, db)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, fetched == db, should.BeTrue) // the exact same object
		})
	})

	t.Run("Not authorized", func(t *testing.T) {
		env := setup(t)
		env.serverAllowAccess = false
		_, err := env.f.FetchAuthDB(env.ctx, nil)
		assert.Loosely(t, err, should.ErrLike("HTTP code (403)"))
	})

	t.Run("Wrong storage path", func(t *testing.T) {
		env := setup(t)
		env.serverDumpPath = "something/else"
		_, err := env.f.FetchAuthDB(env.ctx, nil)
		assert.Loosely(t, err, should.ErrLike("wrong configuration"))
	})

	t.Run("Unexpected signer", func(t *testing.T) {
		env := setup(t)
		env.serverSignerID = "someone-else"
		_, err := env.f.FetchAuthDB(env.ctx, nil)
		assert.Loosely(t, err, should.ErrLike("the snapshot is signed by"))
	})

	t.Run("Bad signature", func(t *testing.T) {
		env := setup(t)
		env.serverSignature = []byte("bad signature")
		_, err := env.f.FetchAuthDB(env.ctx, nil)
		assert.Loosely(t, err, should.ErrLike("failed to verify that AuthDB was signed"))
	})
}

// genSignedAuthDB generates and signs auth DB blob.
func genSignedAuthDB(ctx context.Context, signer *signingtest.Signer, signerID string, sig []byte, rev int64, data string) []byte {
	authDB, err := proto.Marshal(&protocol.ReplicationPushRequest{
		Revision: &protocol.AuthDBRevision{AuthDbRev: rev},
		// We abuse TokenServerUrl to pass some payload checked by assertAuthDB.
		AuthDb: &protocol.AuthDB{TokenServerUrl: data},
	})
	if err != nil {
		panic(err)
	}

	hash := sha512.Sum512(authDB)
	keyID, realSig, err := signer.SignBytes(ctx, hash[:])
	if err != nil {
		panic(err)
	}
	if sig == nil {
		sig = realSig
	}

	blob, err := proto.Marshal(&protocol.SignedAuthDB{
		AuthDbBlob:   authDB,
		SignerId:     signerID,
		SigningKeyId: keyID,
		Signature:    sig,
	})
	if err != nil {
		panic(err)
	}
	return blob
}

// assertAuthDB verifies 'db' was constructed from output of genSignedAuthDB.
func assertAuthDB(t testing.TB, db *authdb.SnapshotDB, rev int64, data string) {
	t.Helper()
	assert.Loosely(t, db.Rev, should.Equal(rev), truth.LineContext())
	d, _ := db.GetTokenServiceURL(nil)
	assert.Loosely(t, d, should.Equal(data), truth.LineContext())
}
