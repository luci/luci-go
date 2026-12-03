// Copyright 2025 The LUCI Authors.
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

package fileset

import (
	"os"
	"path/filepath"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestScanDirectory(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()

	touch := func(p string) {
		p = filepath.Join(tmp, filepath.FromSlash(p))
		assert.NoErr(t, os.MkdirAll(filepath.Dir(p), 0700))
		assert.NoErr(t, os.WriteFile(p, nil, 0600))
	}

	for _, f := range []string{
		"a-dev.cfg",
		"a.cfg",
		"sub/a-dev.cfg",
		"sub/a.cfg",
	} {
		touch(f)
	}

	cases := []struct {
		name     string
		dir      string
		patterns []string
		want     []string
		wantErr  string
	}{
		{
			name:     "Works",
			dir:      tmp,
			patterns: []string{"*.cfg", "sub/*", "!**/*-dev.cfg"},
			want:     []string{"a.cfg", "sub/a.cfg"},
		},
		{
			name:     "No negative",
			dir:      tmp,
			patterns: []string{"**/*.cfg"},
			want: []string{
				"a-dev.cfg",
				"a.cfg",
				"sub/a-dev.cfg",
				"sub/a.cfg",
			},
		},
		{
			name:     "No positive",
			dir:      tmp,
			patterns: []string{"!**/*.cfg"},
		},
		{
			name:     "Implied **/*",
			dir:      tmp,
			patterns: []string{"!**/*-dev.cfg"},
			want: []string{
				"a.cfg",
				"sub/a.cfg",
			},
		},
		{
			name:     "Missing directory",
			dir:      filepath.Join(tmp, "missing"),
			patterns: []string{"*.cfg"},
		},
		{
			name:     "Empty patterns",
			dir:      tmp,
			patterns: nil,
		},
		{
			name:     "Bad positive pattern",
			dir:      tmp,
			patterns: []string{"["},
			wantErr:  `bad pattern "["`,
		},
		{
			name:     "Bad negative pattern",
			dir:      tmp,
			patterns: []string{"*", "!["},
			wantErr:  `bad pattern "["`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			set, err := New(tc.patterns)
			assert.NoErr(t, err)
			files, err := ScanDirectory(tc.dir, set)
			if tc.wantErr != "" {
				assert.That(t, err, should.ErrLike(tc.wantErr))
				return
			}
			assert.NoErr(t, err)
			if len(tc.want) == 0 {
				assert.Loosely(t, files, should.BeEmpty)
			} else {
				assert.That(t, files, should.Match(tc.want))
			}
		})
	}
}
