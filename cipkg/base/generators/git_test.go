// Copyright 2026 The LUCI Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

//go:build !aix || !ppc64

package generators

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/cipkg/testutils"
)

func TestFetchGit(t *testing.T) {
	ctx := context.Background()

	setup := func(t *testing.T) (repoURL, commit, dir string) {
		t.Helper()
		repoURL, commit = testutils.InitGitRepo(t)
		dir = filepath.FromSlash(strings.TrimPrefix(repoURL, "file://"))
		return repoURL, commit, dir
	}

	t.Run("Generate with commit hash", func(t *testing.T) {
		repoURL, commit, _ := setup(t)
		g := &FetchGit{
			Name:   "git-commit",
			URL:    repoURL,
			Commit: commit,
		}
		a, err := g.Generate(ctx, Platforms{})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, a.Name, should.Equal("git-commit"))
		assert.Loosely(t, a.GetGit().Commit, should.Equal(commit))
		assert.Loosely(t, a.GetGit().Url, should.Equal(repoURL))
	})

	t.Run("Resolve ref", func(t *testing.T) {
		t.Run("tag", func(t *testing.T) {
			repoURL, commit, dir := setup(t)
			tagName := "v1.0"
			repo, err := git.PlainOpen(dir)
			assert.Loosely(t, err, should.BeNil)
			_, err = repo.CreateTag(tagName, plumbing.NewHash(commit), nil)
			assert.Loosely(t, err, should.BeNil)

			hash, err := ResolveRef(ctx, repoURL, tagName)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, hash.String(), should.Equal(commit))
		})

		t.Run("full ref", func(t *testing.T) {
			repoURL, commit, _ := setup(t)
			hash, err := ResolveRef(ctx, repoURL, "refs/heads/master")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, hash.String(), should.Equal(commit))
		})

		t.Run("via http_proxy", func(t *testing.T) {
			proxyURL, proxiedRepoURL, proxiedCommit, proxyHits := testutils.InitGitHTTPProxy(t)

			exe, err := os.Executable()
			assert.NoErr(t, err)
			cmd := exec.CommandContext(ctx, exe, "-test.run=^TestResolveRefProxyHelper$")
			cmd.Env = []string{
				"PATH=" + os.Getenv("PATH"),
				"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
				"TMPDIR=" + t.TempDir(),
				"http_proxy=" + proxyURL,
				"_CIPKG_TEST_RESOLVE_URL=" + proxiedRepoURL,
				"_CIPKG_TEST_RESOLVE_REF=refs/heads/master",
			}
			out, err := cmd.CombinedOutput()
			assert.NoErr(t, err)
			assert.That(t, proxyHits.Load() > 0, should.BeTrue)
			assert.That(t, strings.TrimSpace(string(out)), should.ContainSubstring("RESOLVED="+proxiedCommit))
		})
	})
}

func TestResolveRefProxyHelper(t *testing.T) {
	repoURL := os.Getenv("_CIPKG_TEST_RESOLVE_URL")
	if repoURL == "" {
		return
	}
	hash, err := ResolveRef(context.Background(), repoURL, os.Getenv("_CIPKG_TEST_RESOLVE_REF"))
	assert.NoErr(t, err)
	fmt.Printf("RESOLVED=%s\n", hash.String())
}
