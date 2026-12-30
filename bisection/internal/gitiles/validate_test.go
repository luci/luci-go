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

package gitiles

import (
	"net/http"
	"strings"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
)

func TestGitilesValidation(t *testing.T) {
	t.Parallel()

	t.Run("ValidateHost", func(t *testing.T) {
		t.Parallel()
		assert.NoErr(t, ValidateHost("example.googlesource.com"))
		assert.NoErr(t, ValidateHost("EXAMPLE.GOOGLESOURCE.COM"))
		assert.ErrIsLike(t, ValidateHost("attacker.example.com"), "unsupported gitiles host")
		assert.ErrIsLike(t, ValidateHost("s\u212aia.googlesource.com"), "unsupported gitiles host")
		assert.ErrIsLike(t, ValidateHost(" example.googlesource.com "), "unsupported gitiles host")
		assert.ErrIsLike(t, ValidateHost(strings.Repeat("a", 240)+".googlesource.com"), "unsupported gitiles host")
	})

	t.Run("ValidateProject and ValidateRepoURL", func(t *testing.T) {
		t.Parallel()
		assert.NoErr(t, ValidateProject("example/repo"))
		assert.ErrIsLike(t, ValidateProject("example/../secret"), "invalid path segment")
		assert.ErrIsLike(t, ValidateProject("/example/repo"), "invalid path segment")

		assert.NoErr(t, ValidateRepoURL("https://example.googlesource.com/example/repo"))
		assert.ErrIsLike(t, ValidateRepoURL("https://attacker.example.com/example/repo"), "unsupported gitiles host")
		assert.ErrIsLike(t, ValidateRepoURL("https://example.googlesource.com:/example/repo"), "invalid gitiles repo URL")
		assert.ErrIsLike(t, ValidateRepoURL("https://example.googlesource.com/example/repo?x=1"), "invalid gitiles repo URL")
	})

	t.Run("ValidateRef", func(t *testing.T) {
		t.Parallel()
		assert.NoErr(t, ValidateRef("refs/heads/main"))
		assert.NoErr(t, ValidateRef("refs/branch-heads/1000"))
		assert.NoErr(t, ValidateRef("refs/heads/releases/v1.0"))
		assert.NoErr(t, ValidateRef("refs/heads/foo.lockbar"))
		assert.NoErr(t, ValidateRef("refs/tags/v1.0.0"))
		assert.NoErr(t, ValidateRef("refs/changes/45/12345/1"))

		assert.ErrIsLike(t, ValidateRef(""), "invalid gitiles ref")
		assert.ErrIsLike(t, ValidateRef("heads/main"), "invalid gitiles ref")
		assert.ErrIsLike(t, ValidateRef("refs/"), "invalid gitiles ref")
		assert.ErrIsLike(t, ValidateRef("refs/heads/"), "invalid gitiles ref")
		assert.ErrIsLike(t, ValidateRef("refs/heads/main\u2028refs/changes/1/2/3"), "invalid gitiles ref")
		assert.ErrIsLike(t, ValidateRef("refs/heads/main\u2029foo"), "invalid gitiles ref")
		assert.ErrIsLike(t, ValidateRef("refs/heads/-flag"), "invalid gitiles ref")
		assert.ErrIsLike(t, ValidateRef("refs/heads/foo.lock"), "invalid gitiles ref")
		assert.ErrIsLike(t, ValidateRef("refs/heads/foo.lock/bar"), "invalid gitiles ref")
		assert.ErrIsLike(t, ValidateRef("refs/heads/.hidden"), "invalid gitiles ref")
		assert.ErrIsLike(t, ValidateRef("refs/heads/main."), "invalid gitiles ref")
		assert.ErrIsLike(t, ValidateRef("refs/heads/a|b"), "invalid gitiles ref")
		assert.ErrIsLike(t, ValidateRef("refs/heads/a;b"), "invalid gitiles ref")
		assert.ErrIsLike(t, ValidateRef("refs/heads/a(b)"), "invalid gitiles ref")
	})

	t.Run("ValidateCommitID and ValidateRevision", func(t *testing.T) {
		t.Parallel()
		assert.NoErr(t, ValidateCommitID("abc123"))
		assert.NoErr(t, ValidateCommitID(strings.Repeat("a", 255)))
		assert.ErrIsLike(t, ValidateCommitID(strings.Repeat("a", 256)), "invalid gitiles commit ID")
		assert.ErrIsLike(t, ValidateCommitID("--upload-pack=x"), "invalid gitiles commit ID")
		assert.ErrIsLike(t, ValidateCommitID(".hidden"), "invalid gitiles commit ID")
		assert.ErrIsLike(t, ValidateCommitID("abc123."), "invalid gitiles commit ID")

		assert.NoErr(t, ValidateRevision("rev1^1"))
		assert.NoErr(t, ValidateRevision("rev1~2"))
		assert.ErrIsLike(t, ValidateRevision("rev1..rev2"), "invalid gitiles revision")
		assert.ErrIsLike(t, ValidateRevision("rev1."), "invalid gitiles revision")
		assert.ErrIsLike(t, ValidateRevision("-flag"), "invalid gitiles revision")
	})

	t.Run("validateGitilesPath", func(t *testing.T) {
		t.Parallel()
		assert.NoErr(t, validateGitilesPath("", true))
		assert.NoErr(t, validateGitilesPath("dir/a..b/file.txt", false))
		assert.NoErr(t, validateGitilesPath("dir/.hidden", false))
		assert.ErrIsLike(t, validateGitilesPath("", false), "invalid gitiles path")
		assert.ErrIsLike(t, validateGitilesPath("dir/.", false), "invalid gitiles path")
		assert.ErrIsLike(t, validateGitilesPath("dir/..", false), "invalid gitiles path")
	})

	t.Run("validateRequestURL allows +log ranges and blocks traversal or bad hosts", func(t *testing.T) {
		t.Parallel()
		assert.NoErr(t, validateRequestURL("https://example.googlesource.com/example/repo/+log/rev1..rev2"))
		assert.NoErr(t, validateRequestURL("https://example.googlesource.com/example/repo/+log/rev1^1..rev2"))
		_, err := http.NewRequest("GET", "https://example.googlesource.com/example/repo/+log/rev1^1..rev2", nil)
		assert.NoErr(t, err)
		assert.NoErr(t, validateRequestURL("https://example.googlesource.com/example/repo/+log/rev1~2..rev1^"))
		assert.NoErr(t, validateRequestURL("https://example.googlesource.com/example/repo/+refs/heads/main"))
		assert.NoErr(t, validateRequestURL("https://example.googlesource.com/example/repo/+log/refs/heads/main..abc123"))
		assert.NoErr(t, validateRequestURL("https://example.googlesource.com/example/repo/+/rev1/dir/file.txt"))

		assert.ErrIsLike(t, validateRequestURL("http://example.googlesource.com/example/repo/+log/rev1..rev2"), "invalid gitiles URL")
		assert.ErrIsLike(t, validateRequestURL("https://attacker.example.com/example/repo/+log/rev1..rev2"), "unsupported gitiles host")
		assert.ErrIsLike(t, validateRequestURL("https://example.googlesource.com:8443/example/repo/+log/rev1..rev2"), "invalid gitiles URL")
		assert.ErrIsLike(t, validateRequestURL("https://example.googlesource.com:/example/repo/+log/rev1..rev2"), "invalid gitiles URL")
		assert.ErrIsLike(t, validateRequestURL("https://example.googlesource.com/example/repo/+log/rev1..rev2?x=1"), "invalid gitiles URL")
		assert.ErrIsLike(t, validateRequestURL("https://example.googlesource.com/example/repo/+log/rev1..rev2#"), "invalid gitiles URL")
		assert.ErrIsLike(t, validateRequestURL("https://example.googlesource.com/example/%2e%2e/secret"), "invalid gitiles URL")
		assert.ErrIsLike(t, validateRequestURL("https://example.googlesource.com/example/repo%2fsecret"), "invalid gitiles URL")
		assert.ErrIsLike(t, validateRequestURL("https://example.googlesource.com/example/../secret/+log/rev1..rev2"), "invalid gitiles path")
		assert.ErrIsLike(t, validateRequestURL("https://example.googlesource.com/example/./repo/+log/rev1..rev2"), "invalid gitiles path")
		assert.ErrIsLike(t, validateRequestURL("https://example.googlesource.com/example/repo\\secret"), "invalid gitiles URL")
	})
}
