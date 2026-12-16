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

package internal

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func init() {
	RegisterClientFactory(func(ctx context.Context, scopes []string) (*http.Client, error) {
		return http.DefaultClient, nil
	})
}

func TestFetch(t *testing.T) {
	startServer := func(t *testing.T, status int, body string) string {
		t.Helper()
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			w.Write([]byte(body))
		}))
		t.Cleanup(ts.Close)
		return ts.URL
	}

	ctx := context.Background()

	t.Run("fetch works", func(t *testing.T) {
		var val struct {
			A string `json:"a"`
		}
		req := Request{
			Method: "GET",
			URL:    startServer(t, http.StatusOK, `{"a": "hello"}`),
			Out:    &val,
		}
		assert.Loosely(t, req.Do(ctx), should.BeNil)
		assert.Loosely(t, val.A, should.Equal("hello"))
	})

	t.Run("handles bad status code", func(t *testing.T) {
		var val struct{}
		req := Request{
			Method: "GET",
			URL:    startServer(t, http.StatusNotFound, ""),
			Out:    &val,
		}
		assert.Loosely(t, req.Do(ctx), should.ErrLike("HTTP code (404)"))
	})

	t.Run("handles bad body", func(t *testing.T) {
		var val struct{}
		req := Request{
			Method: "GET",
			URL:    startServer(t, http.StatusOK, "not json"),
			Out:    &val,
		}
		assert.Loosely(t, req.Do(ctx), should.ErrLike("can't deserialize JSON"))
	})

	t.Run("handles connection error", func(t *testing.T) {
		var val struct{}
		req := Request{
			Method: "GET",
			URL:    "http://localhost:12345678",
			Out:    &val,
		}
		assert.Loosely(t, req.Do(ctx), should.ErrLike("dial tcp"))
	})
}
