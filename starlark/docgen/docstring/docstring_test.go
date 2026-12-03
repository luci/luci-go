// Copyright 2019 The LUCI Authors.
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

package docstring

import (
	"strings"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestParse(t *testing.T) {
	t.Parallel()

	out := Parse(`An ACL entry: assigns given role (or roles) to given individuals or groups.

  Specifying an empty ACL entry is allowed. It is ignored everywhere. Useful for
  things like:

      luci.project(...)


  Args:
    roles :   a single role (as acl.role) or a list of roles to assign,
        blah-blah multiline.

    groups: a single group name or a list of groups to assign the role to.
    stuff: line1
      line2
      line3
    users: a single user email or a list of emails to assign the role to.


    empty:


  Returns:
    acl.entry struct, consider it opaque.
    Multiline.

  Note:
    blah-blah.

  Empty:
`)

	assert.Loosely(t, out.Description, should.Match(strings.Join([]string{
		"An ACL entry: assigns given role (or roles) to given individuals or groups.",
		"",
		"Specifying an empty ACL entry is allowed. It is ignored everywhere. Useful for",
		"things like:",
		"",
		"    luci.project(...)",
	}, "\n")))

	assert.Loosely(t, out.Fields, should.Match([]FieldsBlock{
		{
			Title: "Args",
			Fields: []Field{
				{"roles", "a single role (as acl.role) or a list of roles to assign, blah-blah multiline."},
				{"groups", "a single group name or a list of groups to assign the role to."},
				{"stuff", "line1 line2 line3"},
				{"users", "a single user email or a list of emails to assign the role to."},
				{"empty", ""},
			},
		},
	}))

	assert.Loosely(t, out.Remarks, should.Match([]RemarkBlock{
		{"Returns", "acl.entry struct, consider it opaque.\nMultiline."},
		{"Note", "blah-blah."},
		{"Empty", ""},
	}))
}

func TestNormalizedLines(t *testing.T) {
	t.Parallel()

	t.Run("Empty", func(t *testing.T) {
		assert.Loosely(t, normalizedLines("  \n\n\t\t\n  "), should.HaveLength(0))
	})

	t.Run("One line and some space", func(t *testing.T) {
		assert.Loosely(t, normalizedLines("  \n\n  Blah   \n\t\t\n  \n"), should.Match([]string{"Blah"}))
	})

	t.Run("Deindents", func(t *testing.T) {
		assert.Loosely(t, normalizedLines(`First paragraph,
		perhaps multiline.

		Second paragraph.

			Deeper indentation.

		Third paragraph.
		`), should.Match(
			[]string{
				"First paragraph,",
				"perhaps multiline.",
				"",
				"Second paragraph.",
				"",
				"\tDeeper indentation.",
				"",
				"Third paragraph.",
			}))
	})
}

func TestDeindent(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		in   []string
		want []string
	}{
		{
			name: "Space only",
			in:   []string{"  ", " \t\t  \t", ""},
			want: []string{"", "", ""},
		},
		{
			name: "Nothing to deindent",
			in:   []string{"  ", "a  ", "b", "  "},
			want: []string{"", "a  ", "b", ""},
		},
		{
			name: "Deindention works",
			in:   []string{"   ", "", "  a", "  b", "    c"},
			want: []string{"", "", "a", "b", "  c"},
		},
		{
			name: "Works with tabs too",
			in:   []string{"\t\t", "", "\ta", "\tb", "\t\tc"},
			want: []string{"", "", "a", "b", "\tc"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Loosely(t, deindent(tc.in), should.Match(tc.want))
		})
	}
}
