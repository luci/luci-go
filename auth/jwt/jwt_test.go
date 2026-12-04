// Copyright 2021 The LUCI Authors.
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

package jwt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/server/auth/signing/signingtest"
)

func TestVerifyJWT(t *testing.T) {
	t.Parallel()

	type fakeBody struct {
		Field string
	}

	ctx := context.Background()
	signer := signingtest.NewSigner(nil)
	certs, _ := signer.Certificates(ctx)
	goodKeyID := signer.KeyNameForTest()

	prepareJWT := func(t testing.TB, alg, kid string, body fakeBody) string {
		t.Helper()
		bodyBlob, err := json.Marshal(&body)
		assert.Loosely(t, err, should.BeNil)
		b64hdr := base64.RawURLEncoding.EncodeToString([]byte(
			fmt.Sprintf(`{"alg": "%s","kid": "%s"}`, alg, kid),
		))
		b64bdy := base64.RawURLEncoding.EncodeToString(bodyBlob)
		_, sig, err := signer.SignBytes(ctx, []byte(b64hdr+"."+b64bdy))
		assert.Loosely(t, err, should.BeNil)
		return b64hdr + "." + b64bdy + "." + base64.RawURLEncoding.EncodeToString(sig)
	}

	verifyJWT := func(tok string) (body fakeBody, err error) {
		err = VerifyAndDecode(tok, &body, certs)
		return
	}

	t.Run("Happy path", func(t *testing.T) {
		body := fakeBody{"body"}
		verifiedBody, err := verifyJWT(prepareJWT(t, "RS256", goodKeyID, body))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, verifiedBody, should.Match(body))
	})

	t.Run("Malformed JWT", func(t *testing.T) {
		_, err := verifyJWT("wat")
		assert.Loosely(t, err, should.ErrLike("expected 3 components"))
		assert.Loosely(t, NotJWT.In(err), should.BeTrue)
	})

	t.Run("Bad header format (not b64)", func(t *testing.T) {
		_, err := verifyJWT("???.aaaa.aaaa")
		assert.Loosely(t, err, should.ErrLike("bad JWT header: not base64"))
		assert.Loosely(t, NotJWT.In(err), should.BeTrue)
	})

	t.Run("Bad header format (not json)", func(t *testing.T) {
		_, err := verifyJWT("aaaa.aaaa.aaaa")
		assert.Loosely(t, err, should.ErrLike("bad JWT header: can't deserialize JSON"))
		assert.Loosely(t, NotJWT.In(err), should.BeTrue)
	})

	t.Run("Bad algo", func(t *testing.T) {
		_, err := verifyJWT(prepareJWT(t, "bad-algo", goodKeyID, fakeBody{"body"}))
		assert.Loosely(t, err, should.ErrLike("only RS256 alg is supported"))
		assert.Loosely(t, NotJWT.In(err), should.BeFalse)
	})

	t.Run("Missing key ID", func(t *testing.T) {
		_, err := verifyJWT(prepareJWT(t, "RS256", "", fakeBody{"body"}))
		assert.Loosely(t, err, should.ErrLike("missing the signing key ID in the header"))
		assert.Loosely(t, NotJWT.In(err), should.BeFalse)
	})

	t.Run("Unknown key", func(t *testing.T) {
		_, err := verifyJWT(prepareJWT(t, "RS256", "unknown-key", fakeBody{"body"}))
		assert.Loosely(t, err, should.ErrLike("no such certificate"))
		assert.Loosely(t, NotJWT.In(err), should.BeFalse)
	})

	t.Run("Bad signature encoding", func(t *testing.T) {
		jwt := prepareJWT(t, "RS256", goodKeyID, fakeBody{"body"})
		_, err := verifyJWT(jwt + "???")
		assert.Loosely(t, err, should.ErrLike("can't base64 decode the signature"))
		assert.Loosely(t, NotJWT.In(err), should.BeFalse)
	})

	t.Run("Bad signature", func(t *testing.T) {
		jwt := prepareJWT(t, "RS256", goodKeyID, fakeBody{"body"})
		chunks := strings.Split(jwt, ".")
		chunks[2] = base64.RawURLEncoding.EncodeToString([]byte("not-a-valid-signature"))
		_, err := verifyJWT(strings.Join(chunks, "."))
		assert.Loosely(t, err, should.ErrLike("signature check error"))
		assert.Loosely(t, NotJWT.In(err), should.BeFalse)
	})

	t.Run("Bad body JSON", func(t *testing.T) {
		jwt := prepareJWT(t, "RS256", goodKeyID, fakeBody{"body"})
		var notAStruct int64
		err := VerifyAndDecode(jwt, &notAStruct, certs)
		assert.Loosely(t, err, should.ErrLike("bad body: can't deserialize JSON"))
	})
}
