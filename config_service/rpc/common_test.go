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

package rpc

import (
	"strings"
	"testing"
	"unicode/utf8"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestTruncateForErr(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "shorter than limit",
			in:   "abc",
			want: "abc",
		},
		{
			name: "exact limit",
			in:   strings.Repeat("a", maxErrValueLen),
			want: strings.Repeat("a", maxErrValueLen),
		},
		{
			name: "ascii over limit",
			in:   strings.Repeat("a", maxErrValueLen+1),
			want: strings.Repeat("a", maxErrValueLen) + "...",
		},
		{
			name: "multibyte utf8 rune boundary",
			in:   strings.Repeat("a", maxErrValueLen-1) + "éx",
			want: strings.Repeat("a", maxErrValueLen-1) + "...",
		},
		{
			name: "invalid utf8 continuation bytes",
			in:   strings.Repeat("\x80", maxErrValueLen+5),
			want: "...",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := truncateForErr(tc.in)
			assert.That(t, got, should.Equal(tc.want))
			if utf8.ValidString(tc.in) {
				assert.That(t, utf8.ValidString(got), should.BeTrue)
			}
		})
	}
}

func TestIsValidSHA256(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   string
		want bool
	}{
		{name: "lowercase hex", in: emptySHA256, want: true},
		{name: "uppercase hex", in: strings.ToUpper(emptySHA256), want: true},
		{name: "mixed case hex", in: "0123456789abcdefABCDEF" + strings.Repeat("0", 42), want: true},
		{name: "empty", in: "", want: false},
		{name: "too short", in: emptySHA256[:63], want: false},
		{name: "too long", in: emptySHA256 + "0", want: false},
		{name: "non-hex", in: strings.Repeat("g", 64), want: false},
		{name: "oversized", in: strings.Repeat("a", 5000), want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.That(t, isValidSHA256(tc.in), should.Equal(tc.want))
		})
	}
}
