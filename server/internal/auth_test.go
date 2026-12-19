// Copyright 2026 The LUCI Authors.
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
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/check"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/auth/openid"
	"go.chromium.org/luci/server/auth/signing/signingtest"
	"go.chromium.org/luci/server/caching"
	"go.chromium.org/luci/server/router"
)

func TestCheckMagicalIP(t *testing.T) {
	t.Parallel()

	cases := []struct {
		ip   net.IP
		want bool
	}{
		{net.IPv4(0, 1, 0, 1), true},
		{net.IPv4(0, 1, 0, 2), true},
		{net.ParseIP("::ffff:0.1.0.1"), true},
		{net.ParseIP("::ffff:0.1.0.2"), true},
		{nil, false},
		{net.IP{}, false},
		{net.IPv4zero, false},
		{net.IPv4(0, 1, 0, 0), false},
		{net.IPv4(0, 1, 0, 3), false},
		{net.IPv4(127, 0, 0, 1), false},
		{net.IPv6loopback, false},
	}

	for _, tc := range cases {
		ctx := auth.WithState(context.Background(), &authtest.FakeState{
			PeerIPOverride: tc.ip,
		})
		err := checkMagicalIP(ctx)
		if tc.want {
			check.NoErr(t, err, truth.Explain("PeerIP=%v", tc.ip))
		} else {
			check.ErrIsLike(t, err, "is not magical enough", truth.Explain("PeerIP=%v", tc.ip))
		}
	}
}

func TestCheckContainsIdent(t *testing.T) {
	t.Parallel()

	callers := []string{"a@example.com", "b@example.com"}

	check.That(t, checkContainsIdent(callers, identity.Identity("user:a@example.com")), should.BeTrue)
	check.That(t, checkContainsIdent(callers, identity.Identity("user:b@example.com")), should.BeTrue)
	check.That(t, checkContainsIdent(callers, identity.Identity("user:c@example.com")), should.BeFalse)
	check.That(t, checkContainsIdent(callers, identity.AnonymousIdentity), should.BeFalse)
	check.That(t, checkContainsIdent(callers, identity.Identity("bot:a@example.com")), should.BeFalse)
	check.That(t, checkContainsIdent(nil, identity.Identity("user:a@example.com")), should.BeFalse)
}

func TestCloudAuthMiddleware(t *testing.T) {
	t.Parallel()

	const (
		fakeHost     = "service.example.com"
		fakeIssuer   = "https://issuer.example.com"
		fakeJWKSURL  = "https://issuer.example.com/jwks"
		signingKeyID = "test-key"
		allowedSA    = "allowed@example.gserviceaccount.com"
		otherSA      = "other@example.gserviceaccount.com"
		magicHeader  = "X-Appengine-Cron"
	)

	signer := signingtest.NewSigner(nil)
	jwksBlob, err := json.Marshal(testJWKS(signingKeyID, &signer.KeyForTest().PublicKey))
	assert.NoErr(t, err)
	discoveryBlob, err := json.Marshal(&openid.DiscoveryDoc{
		Issuer:  fakeIssuer,
		JwksURI: fakeJWKSURL,
	})
	assert.NoErr(t, err)

	fakeTransport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body []byte
		switch r.URL.String() {
		case openid.GoogleDiscoveryURL:
			body = discoveryBlob
		case fakeJWKSURL:
			body = jwksBlob
		default:
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Body:       io.NopCloser(bytes.NewReader(nil)),
				Header:     make(http.Header),
			}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(bytes.NewReader(body)),
			Header:     http.Header{"Content-Type": []string{"application/json"}},
		}, nil
	})

	newCtx := func() context.Context {
		ctx := context.Background()
		ctx = caching.WithEmptyProcessCache(ctx)
		ctx, _ = testclock.UseTime(ctx, time.Unix(1700000000, 0))
		ctx = authtest.MockAuthConfig(ctx)
		ctx = auth.ModifyConfig(ctx, func(cfg auth.Config) auth.Config {
			cfg.AnonymousTransport = func(context.Context) http.RoundTripper {
				return fakeTransport
			}
			return cfg
		})
		return ctx
	}

	mintToken := func(ctx context.Context, email, aud string) string {
		now := clock.Now(ctx)
		return testIDToken(ctx, &openid.IDToken{
			Iss:           fakeIssuer,
			EmailVerified: true,
			Sub:           "sub-" + email,
			Email:         email,
			Aud:           aud,
			Iat:           now.Unix(),
			Exp:           now.Add(time.Hour).Unix(),
		}, signingKeyID, signer)
	}

	type callResult struct {
		code       int
		body       string
		nextCalled bool
		rejected   bool
	}

	run := func(callers []string, header string, withRejected bool, req *http.Request) callResult {
		var res callResult
		var rejFn func(*router.Context)
		if withRejected {
			rejFn = func(*router.Context) {
				res.rejected = true
			}
		}

		mw := CloudAuthMiddleware(callers, header, rejFn)
		rec := httptest.NewRecorder()
		c := &router.Context{
			Writer:  rec,
			Request: req,
		}
		router.RunMiddleware(c, mw, func(c *router.Context) {
			res.nextCalled = true
			c.Writer.WriteHeader(http.StatusOK)
			_, _ = c.Writer.Write([]byte("OK"))
		})
		res.code = rec.Code
		res.body = rec.Body.String()
		return res
	}

	newReq := func(ctx context.Context, remoteAddr string, headers http.Header) *http.Request {
		req := httptest.NewRequest(http.MethodPost, "https://"+fakeHost+"/internal/task", nil).WithContext(ctx)
		req.RemoteAddr = remoteAddr
		for k, vals := range headers {
			for _, v := range vals {
				req.Header.Add(k, v)
			}
		}
		return req
	}

	t.Run("header auth from magical IPs succeeds", func(t *testing.T) {
		t.Parallel()
		for _, ip := range []string{"0.1.0.1", "0.1.0.2", "0.1.0.1:80", "0.1.0.2:443"} {
			ctx := newCtx()
			req := newReq(ctx, ip, http.Header{magicHeader: {"true"}})
			res := run([]string{allowedSA}, magicHeader, true, req)
			check.That(t, res.code, should.Equal(http.StatusOK), truth.Explain("ip=%q", ip))
			check.That(t, res.body, should.Equal("OK"), truth.Explain("ip=%q", ip))
			check.That(t, res.nextCalled, should.BeTrue, truth.Explain("ip=%q", ip))
			check.That(t, res.rejected, should.BeFalse, truth.Explain("ip=%q", ip))
		}
	})

	t.Run("header auth from non-magical IP fails", func(t *testing.T) {
		t.Parallel()
		for _, ip := range []string{"", "127.0.0.1", "127.0.0.1:1234", "0.1.0.3", "[::1]:80"} {
			ctx := newCtx()
			req := newReq(ctx, ip, http.Header{magicHeader: {"true"}})
			res := run([]string{allowedSA}, magicHeader, true, req)
			check.That(t, res.code, should.Equal(http.StatusForbidden), truth.Explain("ip=%q", ip))
			check.That(t, res.body, should.Equal("Not authorized to send header \"X-Appengine-Cron\"\n"), truth.Explain("ip=%q", ip))
			check.That(t, res.nextCalled, should.BeFalse, truth.Explain("ip=%q", ip))
			check.That(t, res.rejected, should.BeTrue, truth.Explain("ip=%q", ip))
		}
	})

	t.Run("header auth from non-magical IP fails even with valid OIDC token", func(t *testing.T) {
		t.Parallel()
		ctx := newCtx()
		tok := mintToken(ctx, allowedSA, "https://"+fakeHost)
		req := newReq(ctx, "127.0.0.1:1234", http.Header{
			magicHeader:     {"true"},
			"Authorization": {"Bearer " + tok},
		})
		res := run([]string{allowedSA}, magicHeader, true, req)
		check.That(t, res.code, should.Equal(http.StatusForbidden))
		check.That(t, res.body, should.Equal("Not authorized to send header \"X-Appengine-Cron\"\n"))
		check.That(t, res.nextCalled, should.BeFalse)
		check.That(t, res.rejected, should.BeTrue)
	})

	t.Run("header ignored when header auth disabled", func(t *testing.T) {
		t.Parallel()
		ctx := newCtx()
		req := newReq(ctx, "0.1.0.1", http.Header{magicHeader: {"true"}})
		res := run([]string{allowedSA}, "", true, req)
		check.That(t, res.code, should.Equal(http.StatusForbidden))
		check.That(t, res.body, should.Equal("Authentication required\n"))
		check.That(t, res.nextCalled, should.BeFalse)
		check.That(t, res.rejected, should.BeTrue)
	})

	t.Run("header auth with nil rejected callback does not panic", func(t *testing.T) {
		t.Parallel()
		ctx := newCtx()
		req := newReq(ctx, "127.0.0.1", http.Header{magicHeader: {"true"}})
		res := run([]string{allowedSA}, magicHeader, false, req)
		check.That(t, res.code, should.Equal(http.StatusForbidden))
		check.That(t, res.nextCalled, should.BeFalse)
	})

	t.Run("OIDC auth with authorized caller succeeds", func(t *testing.T) {
		t.Parallel()
		ctx := newCtx()
		tok := mintToken(ctx, allowedSA, "https://"+fakeHost)
		req := newReq(ctx, "192.0.2.1:1234", http.Header{
			"Authorization": {"Bearer " + tok},
		})
		res := run([]string{allowedSA}, magicHeader, true, req)
		check.That(t, res.code, should.Equal(http.StatusOK))
		check.That(t, res.body, should.Equal("OK"))
		check.That(t, res.nextCalled, should.BeTrue)
		check.That(t, res.rejected, should.BeFalse)
	})

	t.Run("OIDC auth with unauthorized caller fails", func(t *testing.T) {
		t.Parallel()
		ctx := newCtx()
		tok := mintToken(ctx, otherSA, "https://"+fakeHost)
		req := newReq(ctx, "192.0.2.1:1234", http.Header{
			"Authorization": {"Bearer " + tok},
		})
		res := run([]string{allowedSA}, magicHeader, true, req)
		check.That(t, res.code, should.Equal(http.StatusForbidden))
		check.That(t, res.body, should.Equal("Caller \"user:"+otherSA+"\" is not authorized\n"))
		check.That(t, res.nextCalled, should.BeFalse)
		check.That(t, res.rejected, should.BeTrue)
	})

	t.Run("OIDC auth with wrong audience fails", func(t *testing.T) {
		t.Parallel()
		ctx := newCtx()
		tok := mintToken(ctx, allowedSA, "https://wrong-host.example.com")
		req := newReq(ctx, "192.0.2.1:1234", http.Header{
			"Authorization": {"Bearer " + tok},
		})
		res := run([]string{allowedSA}, magicHeader, true, req)
		check.That(t, res.code, should.Equal(http.StatusForbidden))
		check.That(t, res.nextCalled, should.BeFalse)
	})

	t.Run("OIDC auth with malformed token fails", func(t *testing.T) {
		t.Parallel()
		ctx := newCtx()
		req := newReq(ctx, "192.0.2.1:1234", http.Header{
			"Authorization": {"Bearer not-a-jwt"},
		})
		res := run([]string{allowedSA}, magicHeader, true, req)
		check.That(t, res.code, should.Equal(http.StatusUnauthorized))
		check.That(t, res.nextCalled, should.BeFalse)
	})

	t.Run("no credentials fails with and without header configured", func(t *testing.T) {
		t.Parallel()
		for _, hdr := range []string{"", magicHeader} {
			ctx := newCtx()
			req := newReq(ctx, "0.1.0.1", nil)
			res := run([]string{allowedSA}, hdr, true, req)
			check.That(t, res.code, should.Equal(http.StatusForbidden), truth.Explain("header=%q", hdr))
			check.That(t, res.body, should.Equal("Authentication required\n"), truth.Explain("header=%q", hdr))
			check.That(t, res.nextCalled, should.BeFalse, truth.Explain("header=%q", hdr))
			check.That(t, res.rejected, should.BeTrue, truth.Explain("header=%q", hdr))
		}
	})

	t.Run("no credentials with nil rejected callback does not panic", func(t *testing.T) {
		t.Parallel()
		ctx := newCtx()
		req := newReq(ctx, "0.1.0.1", nil)
		res := run([]string{allowedSA}, magicHeader, false, req)
		check.That(t, res.code, should.Equal(http.StatusForbidden))
		check.That(t, res.nextCalled, should.BeFalse)
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func testJWKS(keyID string, pubKey *rsa.PublicKey) *openid.JSONWebKeySetStruct {
	exp := make([]byte, 4)
	binary.BigEndian.PutUint32(exp, uint32(pubKey.E))
	return &openid.JSONWebKeySetStruct{
		Keys: []openid.JSONWebKeyStruct{
			{
				Kty: "RSA",
				Alg: "RS256",
				Use: "sig",
				Kid: keyID,
				N:   base64.RawURLEncoding.EncodeToString(pubKey.N.Bytes()),
				E:   base64.RawURLEncoding.EncodeToString(exp),
			},
		},
	}
}

func testIDToken(ctx context.Context, tok *openid.IDToken, keyID string, signer *signingtest.Signer) string {
	body, err := json.Marshal(tok)
	if err != nil {
		panic(err)
	}
	b64hdr := base64.RawURLEncoding.EncodeToString(
		fmt.Appendf(nil, `{"alg":"RS256","kid":%q}`, keyID),
	)
	b64bdy := base64.RawURLEncoding.EncodeToString(body)
	_, sig, err := signer.SignBytes(ctx, []byte(b64hdr+"."+b64bdy))
	if err != nil {
		panic(err)
	}
	return b64hdr + "." + b64bdy + "." + base64.RawURLEncoding.EncodeToString(sig)
}
