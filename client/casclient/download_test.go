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

package casclient

import (
	"testing"

	"github.com/bazelbuild/remote-apis-sdks/go/pkg/client"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestTrimDangerousSymlinks(t *testing.T) {
	t.Parallel()

	type symlink struct {
		path   string
		target string
	}

	cases := []struct {
		name    string
		in      []symlink
		trimmed []string
	}{
		{
			name: "no_symlinks",
			in: []symlink{
				{"a", ""},
				{"a/b/c", ""},
			},
		},
		{
			name: "rel_symlinks_ok",
			in: []symlink{
				{"a", "zzz"},                         // sibling
				{"b", "zzz/zzz"},                     // child
				{"c", "."},                           // the root itself
				{"d", "./zzz"},                       // leading dot
				{"e", "zzz/./yyy"},                   // interior dot
				{"deeper/a", "zzz"},                  // sibling
				{"deeper/b", "zzz/zzz"},              // child
				{"deeper/c", "."},                    // "deeper" directory
				{"deeper/d", ".."},                   // the root
				{"deeper/e", "../zzz"},               // elsewhere under the root
				{"deeper/f", "./.."},                 // dot before leading ..
				{"a/b/c", "../.."},                   // the root from depth 2
				{"a/b/d", ".././../zzz"},             // dots interspersed in leading ..
				{"a/b/e", "..//../zzz"},              // redundant slashes in leading ..
				{"a/b/chain_root", "../.."},          // chained symlink part 1: points to root
				{"chain_leaf", "a/b/chain_root/zzz"}, // chained symlink part 2: stays under root
			},
		},
		{
			name: "rel_symlinks_not_ok",
			in: []symlink{
				{"a", ".."},             // outside the root
				{"b", "../zzz"},         // sibling of the root
				{"c", "./.."},           // dot before escaping ..
				{"deeper/a", "../.."},   // outside the root
				{"deeper/b", ".././.."}, // outside the root with dot
				{"a/b/c", "../../.."},   // outside the root from depth 2
			},
			trimmed: []string{"a", "b", "c", "deeper/a", "deeper/b", "a/b/c"},
		},
		{
			name: "chained_symlinks_not_ok",
			in: []symlink{
				{"a", "s1/.."},                  // single .. after component
				{"b", "s1/../zzz"},              // .. after component then child
				{"c", "s1/../../../etc/passwd"}, // multiple .. after component
				{"d", "s1/./.."},                // dot between component and ..
				{"e", "s1//.."},                 // empty segment between component and ..
				{"deeper/a", "s1/.."},           // still forbidden even when lexically under root
				{"deeper/b", "../s1/.."},        // leading .. followed by component then ..
				{"a/b/c", "s1/s2/../../.."},     // deeper chain attempt
				{"a/b/d", "s1/s2/../zzz"},       // interior .. even if lexically deep
			},
			trimmed: []string{"a", "b", "c", "d", "e", "deeper/a", "deeper/b", "a/b/c", "a/b/d"},
		},
		{
			name: "backslash_symlinks_not_ok",
			in: []symlink{
				{"a", "zzz\\yyy"},              // backslash in relative path
				{"b", "\\\\zzz\\zzz"},          // UNC path
				{"c", "\\zzz"},                 // root-relative backslash path
				{"d", "..\\zzz"},               // backslash parent traversal
				{"e", "s1\\..\\zzz"},           // backslash chained traversal
				{"deeper/a", ".\\./../secret"}, // POSIX filename ".\." + ".." bypass
				{"deeper/b", ".\\.."},          // POSIX filename ".\.."
			},
			trimmed: []string{"a", "b", "c", "d", "e", "deeper/a", "deeper/b"},
		},
		{
			name: "abs_symlinks_not_ok",
			in: []symlink{
				{"a", "/zzz"},
				{"a/b/c", "/d/e/f"},
			},
			trimmed: []string{"a", "a/b/c"},
		},
		{
			name: "bad_symlink_paths",
			in: []symlink{
				{".", "zzz"},
				{"..", "zzz"},
				{"../a", "zzz"},
				{"/a", "zzz"},
				{"\\a", "zzz"},
			},
			trimmed: []string{".", "..", "../a", "/a", "\\a"},
		},
	}

	for _, cs := range cases {
		t.Run(cs.name, func(t *testing.T) {
			t.Parallel()
			out := map[string]*client.TreeOutput{}
			for _, symlink := range cs.in {
				out[symlink.path] = &client.TreeOutput{
					Path:          symlink.path,
					SymlinkTarget: symlink.target,
				}
			}
			trimDangerousSymlinks(t.Context(), out)
			var trimmed []string
			for _, symlink := range cs.in {
				if out[symlink.path] == nil {
					trimmed = append(trimmed, symlink.path)
				}
			}
			assert.That(t, trimmed, should.Match(cs.trimmed))
		})
	}
}
