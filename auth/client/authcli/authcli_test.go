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

package authcli

import (
	"flag"
	"testing"

	"go.chromium.org/luci/auth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestRegisterAllowHostFlags(t *testing.T) {
	t.Parallel()

	t.Run("Extends non-empty default RestrictToHosts", func(t *testing.T) {
		t.Parallel()
		defaults := auth.Options{
			RestrictToHosts: []string{"default-b.example.com", "Default-A.Example.com"},
		}
		var fl Flags
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fl.Register(fs, defaults)
		fl.RegisterAllowHostFlags(fs)

		f := fs.Lookup("auth-allow-host")
		assert.Loosely(t, f, should.NotBeNil)
		assert.That(t, f.Usage, should.ContainSubstring("default-b.example.com, Default-A.Example.com"))

		err := fs.Parse([]string{
			"-auth-allow-host", "custom.example.com",
			"-auth-allow-host", "UPPER.Example.COM",
			"-auth-allow-host", "[::1]",
		})
		assert.NoErr(t, err)
		assert.That(t, f.Value.String(), should.Equal("custom.example.com,UPPER.Example.COM,[::1]"))

		opts, err := fl.Options()
		assert.NoErr(t, err)
		assert.That(t, opts.RestrictToHosts, should.Match([]string{
			"default-b.example.com",
			"Default-A.Example.com",
			"custom.example.com",
			"UPPER.Example.COM",
			"[::1]",
		}))
		// Original defaults slice is not mutated.
		assert.That(t, defaults.RestrictToHosts, should.Match([]string{
			"default-b.example.com",
			"Default-A.Example.com",
		}))
	})

	t.Run("No flags leaves RestrictToHosts untouched", func(t *testing.T) {
		t.Parallel()
		defaults := auth.Options{
			RestrictToHosts: []string{"default.example.com"},
		}
		var fl Flags
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fl.Register(fs, defaults)
		fl.RegisterAllowHostFlags(fs)

		assert.NoErr(t, fs.Parse(nil))
		opts, err := fl.Options()
		assert.NoErr(t, err)
		assert.That(t, opts.RestrictToHosts, should.Match([]string{"default.example.com"}))
	})

	t.Run("Restricts when default RestrictToHosts is empty", func(t *testing.T) {
		t.Parallel()
		var fl Flags
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fl.Register(fs, auth.Options{})
		fl.RegisterAllowHostFlags(fs)

		f := fs.Lookup("auth-allow-host")
		assert.Loosely(t, f, should.NotBeNil)
		assert.That(t, f.Usage, should.ContainSubstring("If unset, any HTTPS host is allowed"))

		assert.NoErr(t, fs.Parse([]string{"-auth-allow-host", "only.example.com"}))
		opts, err := fl.Options()
		assert.NoErr(t, err)
		assert.That(t, opts.RestrictToHosts, should.Match([]string{"only.example.com"}))
	})

	t.Run("Empty default without flags leaves RestrictToHosts empty", func(t *testing.T) {
		t.Parallel()
		var fl Flags
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fl.Register(fs, auth.Options{})
		fl.RegisterAllowHostFlags(fs)

		assert.NoErr(t, fs.Parse(nil))
		opts, err := fl.Options()
		assert.NoErr(t, err)
		assert.Loosely(t, opts.RestrictToHosts, should.BeEmpty)
	})

	t.Run("Not registered by default", func(t *testing.T) {
		t.Parallel()
		var fl Flags
		fs := flag.NewFlagSet("test", flag.ContinueOnError)
		fl.Register(fs, auth.Options{RestrictToHosts: []string{"default.example.com"}})
		assert.Loosely(t, fs.Lookup("auth-allow-host"), should.BeNil)
	})

	t.Run("Invalid hostnames rejected", func(t *testing.T) {
		t.Parallel()
		badCases := []struct {
			name string
			val  string
			err  string
		}{
			{"empty", "", "non-empty hostname"},
			{"https scheme", "https://example.com", "without scheme"},
			{"http scheme", "http://example.com", "without scheme"},
			{"wildcard", "*.example.com", "wildcards are not supported"},
			{"port", "example.com:443", "without scheme, port, or path"},
			{"trailing colon", "example.com:", "without scheme, port, or path"},
			{"path", "example.com/path", "without scheme, port, or path"},
			{"trailing slash", "example.com/", "without scheme, port, or path"},
			{"userinfo", "user@example.com", "without scheme, port, or path"},
			{"query", "example.com?a=1", "without scheme, port, or path"},
			{"empty query", "example.com?", "without scheme, port, or path"},
			{"fragment", "example.com#frag", "without scheme, port, or path"},
			{"whitespace", "example.com foo", "invalid hostname"},
			{"empty brackets", "[]", "invalid hostname"},
		}
		for _, tc := range badCases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				var f allowHostsFlag
				err := f.Set(tc.val)
				assert.ErrIsLike(t, err, tc.err)
			})
		}
	})
}
