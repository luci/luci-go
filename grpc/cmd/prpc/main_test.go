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

package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/maruel/subcommands"

	"go.chromium.org/luci/auth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/grpc/prpc"
)

func TestPRPCClientAnonymous(t *testing.T) {
	t.Parallel()

	t.Run("omits credentials even when default auth options are present", func(t *testing.T) {
		t.Parallel()

		var gotAuthHeader string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuthHeader = r.Header.Get("Authorization")
			w.Header().Set("Content-Type", prpc.ContentTypeJSON)
			w.Header().Set(prpc.HeaderGRPCCode, "0")
			_, _ = w.Write([]byte(")]}'\n{}\n"))
		}))
		defer srv.Close()

		var r cmdRun
		// Use a non-existent secrets dir / bogus service account default to verify
		// -anonymous skips authenticator initialization completely.
		r.registerBaseFlags(auth.Options{
			ServiceAccountJSONPath: "/nonexistent/sa.json",
		})
		assert.NoErr(t, r.Flags.Parse([]string{"-anonymous"}))
		assert.NoErr(t, r.checkFlags([]string{"example.com", "pkg.Service.Ping"}, 2, -1, nil))

		host := strings.TrimPrefix(srv.URL, "http://")
		client, err := r.prpcClient(t.Context(), host)
		assert.NoErr(t, err)
		assert.Loosely(t, client.Options.PerRPCCredentials, should.BeNil)
		assert.That(t, client.Options.Insecure, should.BeTrue)

		var out bytes.Buffer
		_, err = call(t.Context(), client, &request{
			service: "pkg.Service",
			method:  "Ping",
			message: strings.NewReader("{}"),
			format:  formatFlagJSONPB,
		}, &out)
		assert.NoErr(t, err)
		assert.That(t, gotAuthHeader, should.Equal(""))
	})

	t.Run("rejects conflicting authentication flags", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name string
			args []string
			want string
		}{
			{
				name: "service-account-json",
				args: []string{"-anonymous", "-service-account-json", "/tmp/sa.json"},
				want: "-anonymous cannot be used with -service-account-json",
			},
			{
				name: "use-id-token",
				args: []string{"-anonymous", "-use-id-token"},
				want: "-anonymous cannot be used with -use-id-token",
			},
			{
				name: "audience",
				args: []string{"-anonymous", "-audience", "https://example.com"},
				want: "-anonymous cannot be used with -audience",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				var r cmdRun
				r.registerBaseFlags(auth.Options{})
				assert.NoErr(t, r.Flags.Parse(tc.args))

				err := r.checkFlags([]string{"example.com"}, 1, 2, nil)
				assert.ErrIsLike(t, err, tc.want)
			})
		}
	})

	t.Run("rejects invalid positional arg counts", func(t *testing.T) {
		t.Parallel()

		var r cmdRun
		r.registerBaseFlags(auth.Options{})
		assert.NoErr(t, r.Flags.Parse(nil))

		assert.ErrIsLike(t, r.checkFlags(nil, 2, -1, nil), "expected at least 2 positional arguments, got 0")
		assert.ErrIsLike(t, r.checkFlags([]string{"a", "b", "c"}, 1, 2, nil), "expected 1 to 2 positional arguments, got 3")
		assert.ErrIsLike(t, r.checkFlags([]string{"a"}, 2, 2, nil), "expected 2 positional arguments, got 1")
	})

	t.Run("subcommands exit non-zero via validateFlags on invalid flags or args", func(t *testing.T) {
		t.Parallel()

		assert.That(t, ecInvalidCommandLine, should.NotEqual(0))

		app := getApplication(auth.Options{})
		assert.That(t, subcommands.Run(app, []string{"call", "-anonymous", "-use-id-token", "example.com", "pkg.Svc.Method"}), should.Equal(ecInvalidCommandLine))
		assert.That(t, subcommands.Run(app, []string{"call", "example.com", "badtarget"}), should.Equal(ecInvalidCommandLine))
		assert.That(t, subcommands.Run(app, []string{"call"}), should.Equal(ecInvalidCommandLine))
		assert.That(t, subcommands.Run(app, []string{"show", "-anonymous", "-audience", "https://example.com", "example.com"}), should.Equal(ecInvalidCommandLine))
		assert.That(t, subcommands.Run(app, []string{"show", "a", "b", "c"}), should.Equal(ecInvalidCommandLine))
	})
}
