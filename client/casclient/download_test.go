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
	"github.com/google/go-cmp/cmp"
)

func TestTrimDangerousSymlinks(t *testing.T) {
	t.Parallel()

	// Just get a plausible looking path for the current platform.
	root := t.TempDir()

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
				{"a", "zzz"},            // sibling
				{"b", "zzz/zzz"},        // child
				{"c", "."},              // the root itself
				{"deeper/a", "zzz"},     // sibling
				{"deeper/b", "zzz/zzz"}, // child
				{"deeper/c", "."},       // "deeper" directory
				{"deeper/d", ".."},      // the root
				{"deeper/e", "../zzz"},  // elsewhere under the root
			},
		},
		{
			name: "rel_symlinks_not_ok",
			in: []symlink{
				{"a", ".."},           // outside the root
				{"b", "../zzz"},       // sibling of the root
				{"deeper/a", "../.."}, // outside the root
			},
			trimmed: []string{"a", "b", "deeper/a"},
		},
		{
			name: "abs_symlinks_not_ok",
			in: []symlink{
				{"a", "/zzz"},
				{"b", "\\\\zzz\\zzz"},
				{"a/b/c", "/d/e/f"},
			},
			trimmed: []string{"a", "b", "a/b/c"},
		},
	}

	for _, cs := range cases {
		t.Run(cs.name, func(t *testing.T) {
			out := map[string]*client.TreeOutput{}
			for _, symlink := range cs.in {
				out[symlink.path] = &client.TreeOutput{
					Path:          symlink.path,
					SymlinkTarget: symlink.target,
				}
			}
			trimDangerousSymlinks(t.Context(), root, out)
			var trimmed []string
			for _, symlink := range cs.in {
				if out[symlink.path] == nil {
					trimmed = append(trimmed, symlink.path)
				}
			}
			if diff := cmp.Diff(cs.trimmed, trimmed); diff != "" {
				t.Errorf("Unexpected trimmed (-want, +got): %s", diff)
			}
		})
	}
}
