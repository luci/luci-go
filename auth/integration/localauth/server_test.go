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

package localauth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/lucictx"
)

type callbackGen struct {
	email string
	cb    func(context.Context, []string, time.Duration) (*oauth2.Token, error)
}

func (g *callbackGen) GenerateOAuthToken(ctx context.Context, scopes []string, lifetime time.Duration) (*oauth2.Token, error) {
	return g.cb(ctx, scopes, lifetime)
}

func (g *callbackGen) GenerateIDToken(ctx context.Context, audience string, lifetime time.Duration) (*oauth2.Token, error) {
	return g.cb(ctx, []string{"audience:" + audience}, lifetime)
}

func (g *callbackGen) GetEmail() (string, error) {
	return g.email, nil
}

func makeGenerator(email string, cb func(context.Context, []string, time.Duration) (*oauth2.Token, error)) TokenGenerator {
	return &callbackGen{email, cb}
}

func TestProtocol(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	ctx, _ = testclock.UseTime(ctx, testclock.TestRecentTimeUTC)

	type fixture struct {
		p                *lucictx.LocalAuth
		requests         chan []string
		responses        chan any
		goodOAuthRequest func() *http.Request
		goodIDTokRequest func() *http.Request
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()
		// Use channels to pass mocked requests/responses back and forth.
		requests := make(chan []string, 10000)
		responses := make(chan any, 1)

		testGen := func(ctx context.Context, scopes []string, lifetime time.Duration) (*oauth2.Token, error) {
			requests <- scopes
			var resp any
			select {
			case resp = <-responses:
			default:
				t.Log("Unexpected token request")
				return nil, fmt.Errorf("Unexpected request")
			}
			switch resp := resp.(type) {
			case error:
				return nil, resp
			case *oauth2.Token:
				return resp, nil
			default:
				panic("unknown response")
			}
		}

		s := Server{
			TokenGenerators: map[string]TokenGenerator{
				"acc_id":     makeGenerator("some@example.com", testGen),
				"another_id": makeGenerator("another@example.com", testGen),
			},
			DefaultAccountID: "acc_id",
		}
		p, err := s.Start(ctx)
		assert.Loosely(t, err, should.BeNil)
		t.Cleanup(func() { s.Stop(ctx) })

		assert.Loosely(t, p.Accounts[0], should.Match(&lucictx.LocalAuthAccount{
			Id: "acc_id", Email: "some@example.com",
		}))
		assert.Loosely(t, p.Accounts[1], should.Match(&lucictx.LocalAuthAccount{
			Id: "another_id", Email: "another@example.com",
		}))
		assert.Loosely(t, p.DefaultAccountId, should.Equal("acc_id"))

		goodOAuthRequest := func() *http.Request {
			return prepReq(p, "/rpc/LuciLocalAuthService.GetOAuthToken", map[string]any{
				"scopes":     []string{"B", "A"},
				"secret":     p.Secret,
				"account_id": "acc_id",
			})
		}

		goodIDTokRequest := func() *http.Request {
			return prepReq(p, "/rpc/LuciLocalAuthService.GetIDToken", map[string]any{
				"audience":   "A",
				"secret":     p.Secret,
				"account_id": "acc_id",
			})
		}

		return &fixture{
			p:                p,
			requests:         requests,
			responses:        responses,
			goodOAuthRequest: goodOAuthRequest,
			goodIDTokRequest: goodIDTokRequest,
		}
	}

	t.Run("Access tokens happy path", func(t *testing.T) {
		f := setup(t)
		f.responses <- &oauth2.Token{
			AccessToken: "tok1",
			Expiry:      clock.Now(ctx).Add(30 * time.Minute),
		}
		assert.Loosely(t, call(f.goodOAuthRequest()), should.Equal(`HTTP 200 (json): {"access_token":"tok1","expiry":1454474106}`))
		assert.Loosely(t, <-f.requests, should.Match([]string{"A", "B"}))

		// application/json is also the default.
		req := f.goodOAuthRequest()
		req.Header.Del("Content-Type")
		f.responses <- &oauth2.Token{
			AccessToken: "tok2",
			Expiry:      clock.Now(ctx).Add(30 * time.Minute),
		}
		assert.Loosely(t, call(req), should.Equal(`HTTP 200 (json): {"access_token":"tok2","expiry":1454474106}`))
		assert.Loosely(t, <-f.requests, should.Match([]string{"A", "B"}))
	})

	t.Run("ID tokens happy path", func(t *testing.T) {
		f := setup(t)
		f.responses <- &oauth2.Token{
			AccessToken: "tok1",
			Expiry:      clock.Now(ctx).Add(30 * time.Minute),
		}
		assert.Loosely(t, call(f.goodIDTokRequest()), should.Equal(`HTTP 200 (json): {"id_token":"tok1","expiry":1454474106}`))
		assert.Loosely(t, <-f.requests, should.Match([]string{"audience:A"}))

		// application/json is also the default.
		req := f.goodIDTokRequest()
		req.Header.Del("Content-Type")
		f.responses <- &oauth2.Token{
			AccessToken: "tok2",
			Expiry:      clock.Now(ctx).Add(30 * time.Minute),
		}
		assert.Loosely(t, call(req), should.Equal(`HTTP 200 (json): {"id_token":"tok2","expiry":1454474106}`))
		assert.Loosely(t, <-f.requests, should.Match([]string{"audience:A"}))
	})

	t.Run("Panic in token generator", func(t *testing.T) {
		f := setup(t)
		f.responses <- "omg, panic"
		assert.Loosely(t, call(f.goodOAuthRequest()), should.Equal(`HTTP 500: Internal Server Error. See logs.`))
	})

	t.Run("Not POST", func(t *testing.T) {
		f := setup(t)
		req := f.goodOAuthRequest()
		req.Method = "PUT"
		assert.Loosely(t, call(req), should.Equal(`HTTP 405: Expecting POST`))
	})

	t.Run("Bad URI", func(t *testing.T) {
		f := setup(t)
		req := f.goodOAuthRequest()
		req.URL.Path = "/zzz"
		assert.Loosely(t, call(req), should.Equal(`HTTP 404: Expecting /rpc/LuciLocalAuthService.<method>`))
	})

	t.Run("Bad content type", func(t *testing.T) {
		f := setup(t)
		req := f.goodOAuthRequest()
		req.Header.Set("Content-Type", "bzzzz")
		assert.Loosely(t, call(req), should.Equal(`HTTP 400: Expecting 'application/json' Content-Type`))
	})

	t.Run("Broken json", func(t *testing.T) {
		f := setup(t)
		req := f.goodOAuthRequest()

		body := `not a json`
		req.Body = io.NopCloser(bytes.NewBufferString(body))
		req.ContentLength = int64(len(body))

		assert.Loosely(t, call(req), should.Equal(`HTTP 400: Not JSON body - invalid character 'o' in literal null (expecting 'u')`))
	})

	t.Run("Huge request", func(t *testing.T) {
		f := setup(t)
		req := f.goodOAuthRequest()

		body := strings.Repeat("z", 64*1024+1)
		req.Body = io.NopCloser(bytes.NewBufferString(body))
		req.ContentLength = int64(len(body))

		assert.Loosely(t, call(req), should.Equal(`HTTP 400: Expecting 'Content-Length' header, <64Kb`))
	})

	t.Run("Unknown RPC method", func(t *testing.T) {
		f := setup(t)
		req := prepReq(f.p, "/rpc/LuciLocalAuthService.UnknownMethod", map[string]any{})
		assert.Loosely(t, call(req), should.Equal(`HTTP 404: Unknown RPC method "UnknownMethod"`))
	})

	t.Run("No scopes", func(t *testing.T) {
		f := setup(t)
		req := prepReq(f.p, "/rpc/LuciLocalAuthService.GetOAuthToken", map[string]any{
			"secret":     f.p.Secret,
			"account_id": "acc_id",
		})
		assert.Loosely(t, call(req), should.Equal(`HTTP 400: Bad request: field "scopes" is required.`))
	})

	t.Run("No audience", func(t *testing.T) {
		f := setup(t)
		req := prepReq(f.p, "/rpc/LuciLocalAuthService.GetIDToken", map[string]any{
			"secret":     f.p.Secret,
			"account_id": "acc_id",
		})
		assert.Loosely(t, call(req), should.Equal(`HTTP 400: Bad request: field "audience" is required.`))
	})

	t.Run("No secret", func(t *testing.T) {
		f := setup(t)
		req := prepReq(f.p, "/rpc/LuciLocalAuthService.GetOAuthToken", map[string]any{
			"scopes":     []string{"B", "A"},
			"account_id": "acc_id",
		})
		assert.Loosely(t, call(req), should.Equal(`HTTP 400: Bad request: field "secret" is required.`))
	})

	t.Run("Bad secret", func(t *testing.T) {
		f := setup(t)
		req := prepReq(f.p, "/rpc/LuciLocalAuthService.GetOAuthToken", map[string]any{
			"scopes":     []string{"B", "A"},
			"secret":     []byte{0, 1, 2, 3},
			"account_id": "acc_id",
		})
		assert.Loosely(t, call(req), should.Equal(`HTTP 403: Invalid secret.`))
	})

	t.Run("No account ID", func(t *testing.T) {
		f := setup(t)
		req := prepReq(f.p, "/rpc/LuciLocalAuthService.GetOAuthToken", map[string]any{
			"scopes": []string{"B", "A"},
			"secret": f.p.Secret,
		})
		assert.Loosely(t, call(req), should.Equal(`HTTP 400: Bad request: field "account_id" is required.`))
	})

	t.Run("Unknown account ID", func(t *testing.T) {
		f := setup(t)
		req := prepReq(f.p, "/rpc/LuciLocalAuthService.GetOAuthToken", map[string]any{
			"scopes":     []string{"B", "A"},
			"secret":     f.p.Secret,
			"account_id": "unknown_acc_id",
		})
		assert.Loosely(t, call(req), should.Equal(`HTTP 404: Unrecognized account ID "unknown_acc_id".`))
	})

	t.Run("Token generator returns fatal error", func(t *testing.T) {
		f := setup(t)
		f.responses <- fmt.Errorf("fatal!!111")
		assert.Loosely(t, call(f.goodOAuthRequest()), should.Equal(`HTTP 200 (json): {"error_code":-1,"error_message":"fatal!!111"}`))
	})

	t.Run("Token generator returns ErrorWithCode", func(t *testing.T) {
		f := setup(t)
		f.responses <- errWithCode{
			error: fmt.Errorf("with code"),
			code:  123,
		}
		assert.Loosely(t, call(f.goodOAuthRequest()), should.Equal(`HTTP 200 (json): {"error_code":123,"error_message":"with code"}`))
	})

	t.Run("Token generator returns transient error", func(t *testing.T) {
		f := setup(t)
		f.responses <- errors.New("transient", transient.Tag)
		assert.Loosely(t, call(f.goodOAuthRequest()), should.Equal(`HTTP 500: Transient error - transient`))
	})
}

type errWithCode struct {
	error
	code int
}

func (e errWithCode) Code() int {
	return e.code
}

func prepReq(p *lucictx.LocalAuth, uri string, body any) *http.Request {
	var reader io.Reader
	isJSON := false
	if body != nil {
		blob, ok := body.([]byte)
		if !ok {
			var err error
			blob, err = json.Marshal(body)
			if err != nil {
				panic(err)
			}
			isJSON = true
		}
		reader = bytes.NewReader(blob)
	}
	req, err := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d%s", p.RpcPort, uri), reader)
	if err != nil {
		panic(err)
	}
	if isJSON {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func call(req *http.Request) any {
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		panic(err)
	}
	defer resp.Body.Close()

	blob, err := io.ReadAll(resp.Body)
	if err != nil {
		panic(err)
	}

	tp := ""
	if resp.Header.Get("Content-Type") == "application/json; charset=utf-8" {
		tp = " (json)"
	}

	return fmt.Sprintf("HTTP %d%s: %s", resp.StatusCode, tp, strings.TrimSpace(string(blob)))
}
