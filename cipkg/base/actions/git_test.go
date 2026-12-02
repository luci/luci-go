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

package actions

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/filemode"
	"github.com/go-git/go-git/v6/plumbing/format/index"
	"github.com/go-git/go-git/v6/plumbing/object"

	"go.chromium.org/luci/common/system/environ"
	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/cipkg/core"
	"go.chromium.org/luci/cipkg/testutils"
)

func TestProcessGit(t *testing.T) {
	ftt.Run("Test action processor for git", t, func(t *ftt.Test) {
		ctx := context.Background()
		ap := NewActionProcessor()
		pm := testutils.NewMockPackageManage("")

		gitSpec := &core.ActionGitFetch{
			Url:    "https://host.not.exist/repo",
			Commit: "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
		}

		pkg, err := ap.Process(ctx, "", pm, &core.Action{
			Name: "git",
			Spec: &core.Action_Git{Git: gitSpec},
		})
		assert.Loosely(t, err, should.BeNil)

		checkReexecArg(t, pkg.Derivation.Args, gitSpec)

		t.Run("forwards proxy and TLS env without leaking unrelated host env or changing DerivationID", func(t *ftt.Test) {
			envCtx := environ.New([]string{
				"https_proxy=http://127.0.0.1:8443",
				"NO_PROXY=localhost",
				"SSL_CERT_DIR=/etc/ssl/certs",
				"UNRELATED_HOST_ENV=should-not-leak",
			}).SetInCtx(ctx)

			proxiedPkg, err := ap.Process(envCtx, "", pm, &core.Action{
				Name: "git",
				Spec: &core.Action_Git{Git: gitSpec},
			})
			assert.NoErr(t, err)
			assert.That(t, proxiedPkg.DerivationID, should.Equal(pkg.DerivationID))

			drvEnv := environ.New(proxiedPkg.Derivation.Env)
			assert.That(t, drvEnv.Get("https_proxy"), should.Equal("http://127.0.0.1:8443"))
			assert.That(t, drvEnv.Get("NO_PROXY"), should.Equal("localhost"))
			assert.That(t, drvEnv.Get("SSL_CERT_DIR"), should.Equal("/etc/ssl/certs"))
			assert.That(t, drvEnv.Get("UNRELATED_HOST_ENV"), should.Equal(""))
			assert.That(t, drvEnv.Get(envCipkgExec), should.Equal("1"))
		})
	})
}

func TestExecuteGit(t *testing.T) {
	ftt.Run("Test execute action git", t, func(t *ftt.Test) {
		ctx := context.Background()
		repo, commit := testutils.InitGitRepo(t)
		out := t.TempDir()

		t.Run("Test clone and checkout commit", func(t *ftt.Test) {
			a := &core.ActionGitFetch{
				Url:    repo,
				Commit: commit,
				Export: true,
			}

			err := ActionGitFetchExecutor(ctx, a, out)
			assert.Loosely(t, err, should.BeNil)

			// Verify the repo was cloned and checked out
			_, err = os.Stat(filepath.Join(out, "file"))
			assert.Loosely(t, err, should.BeNil)

			// Verify .git does not exist in out
			_, err = os.Stat(filepath.Join(out, ".git"))
			assert.Loosely(t, os.IsNotExist(err), should.BeTrue)
		})

		t.Run("Test not export", func(t *ftt.Test) {
			a := &core.ActionGitFetch{
				Url:    repo,
				Commit: commit,
				Export: false,
			}
			out2 := t.TempDir()

			err := ActionGitFetchExecutor(ctx, a, out2)
			assert.Loosely(t, err, should.BeNil)

			// Verify the repo was cloned and checked out
			_, err = os.Stat(filepath.Join(out2, "file"))
			assert.Loosely(t, err, should.BeNil)

			// Verify .git does exist in out
			_, err = os.Stat(filepath.Join(out2, ".git"))
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run("Test clone and checkout commit with submodule", func(t *ftt.Test) {
			subRepo, subCommit := testutils.InitGitRepoWithSubmodule(t)
			out3 := t.TempDir()

			a := &core.ActionGitFetch{
				Url:       subRepo,
				Commit:    subCommit,
				Export:    true,
				Recursive: true,
			}

			err := ActionGitFetchExecutor(ctx, a, out3)
			assert.Loosely(t, err, should.BeNil)

			// Verify the repo was cloned and checked out
			_, err = os.Stat(filepath.Join(out3, "file"))
			assert.Loosely(t, err, should.BeNil)

			// Verify submodule was cloned and checked out
			_, err = os.Stat(filepath.Join(out3, "sub", "subfile"))
			assert.Loosely(t, err, should.BeNil)

			// Verify .git does not exist in out
			_, err = os.Stat(filepath.Join(out3, ".git"))
			assert.Loosely(t, os.IsNotExist(err), should.BeTrue)

			// Verify submodule .git does not exist
			_, err = os.Stat(filepath.Join(out3, "sub", ".git"))
			assert.Loosely(t, os.IsNotExist(err), should.BeTrue)
		})

		t.Run("Test shallow fetch of tip and non-tip commits", func(t *ftt.Test) {
			srcDir := t.TempDir()
			srcRepo, err := git.PlainInit(srcDir, false)
			assert.NoErr(t, err)
			defer func() { _ = srcRepo.Close() }()
			wt, err := srcRepo.Worktree()
			assert.NoErr(t, err)

			author := &object.Signature{Name: "Test", Email: "test@example.com", When: time.Now()}
			assert.NoErr(t, os.WriteFile(filepath.Join(srcDir, "file"), []byte("v1"), 0644))
			_, err = wt.Add("file")
			assert.NoErr(t, err)
			commit1, err := wt.Commit("c1", &git.CommitOptions{Author: author})
			assert.NoErr(t, err)

			assert.NoErr(t, os.WriteFile(filepath.Join(srcDir, "file"), []byte("v2"), 0644))
			_, err = wt.Add("file")
			assert.NoErr(t, err)
			commit2, err := wt.Commit("c2", &git.CommitOptions{Author: author})
			assert.NoErr(t, err)

			repoURL := "file://" + filepath.ToSlash(srcDir)

			t.Run("tip commit is shallow", func(t *ftt.Test) {
				dst := t.TempDir()
				err := ActionGitFetchExecutor(ctx, &core.ActionGitFetch{
					Url:    repoURL,
					Commit: commit2.String(),
					Export: false,
				}, dst)
				assert.NoErr(t, err)

				b, err := os.ReadFile(filepath.Join(dst, "file"))
				assert.NoErr(t, err)
				assert.That(t, string(b), should.Equal("v2"))

				fetched, err := git.PlainOpen(dst)
				assert.NoErr(t, err)
				defer func() { _ = fetched.Close() }()

				shallows, err := fetched.Storer.Shallow()
				assert.NoErr(t, err)
				assert.That(t, shallows, should.Match([]plumbing.Hash{commit2}))
			})

			t.Run("non-tip commit", func(t *ftt.Test) {
				dst := t.TempDir()
				err := ActionGitFetchExecutor(ctx, &core.ActionGitFetch{
					Url:    repoURL,
					Commit: commit1.String(),
					Export: true,
				}, dst)
				assert.NoErr(t, err)

				b, err := os.ReadFile(filepath.Join(dst, "file"))
				assert.NoErr(t, err)
				assert.That(t, string(b), should.Equal("v1"))
			})
		})

		t.Run("Test export strips escaping relative symlinks", func(t *ftt.Test) {
			if runtime.GOOS == "windows" {
				t.Skip("symlinks require elevated privileges on Windows")
			}

			author := &object.Signature{Name: "Test", Email: "test@example.com", When: time.Now()}

			// Create submodule containing both an intra-superproject symlink and an escaping symlink.
			subDir := t.TempDir()
			subRepo, err := git.PlainInit(subDir, false)
			assert.NoErr(t, err)
			defer func() { _ = subRepo.Close() }()
			subWT, err := subRepo.Worktree()
			assert.NoErr(t, err)

			assert.NoErr(t, os.Symlink("../file", filepath.Join(subDir, "to_super")))
			_, err = subWT.Add("to_super")
			assert.NoErr(t, err)
			assert.NoErr(t, os.Symlink("../../outside", filepath.Join(subDir, "escaping")))
			_, err = subWT.Add("escaping")
			assert.NoErr(t, err)
			subCommit, err := subWT.Commit("sub commit", &git.CommitOptions{Author: author})
			assert.NoErr(t, err)

			// Create main repo with various symlinks and the submodule.
			srcDir := t.TempDir()
			srcRepo, err := git.PlainInit(srcDir, false)
			assert.NoErr(t, err)
			defer func() { _ = srcRepo.Close() }()
			wt, err := srcRepo.Worktree()
			assert.NoErr(t, err)

			for name, content := range map[string]string{
				"file":     "data",
				"..dotdot": "dots",
			} {
				assert.NoErr(t, os.WriteFile(filepath.Join(srcDir, name), []byte(content), 0644))
				_, err = wt.Add(name)
				assert.NoErr(t, err)
			}

			escapingSymlinks := map[string]string{
				".clang-format":     "../../build/soong/scripts/system-clang-format-2",
				"sub/.clang-format": "../../../build/soong/scripts/system-clang-format-2",
				"parent_link":       "..",
				"basename_escape":   "../contents/file",
			}
			keptSymlinks := map[string]string{
				"same_dir_link":     "file",
				"sub/sibling_link":  "../file",
				"sub/root_link":     "..",
				"dangling_internal": "does_not_exist",
				"dotdot_name_link":  "..dotdot",
				"abs_link":          "/usr/bin/env",
			}

			for _, links := range []map[string]string{escapingSymlinks, keptSymlinks} {
				for link, target := range links {
					full := filepath.Join(srcDir, filepath.FromSlash(link))
					assert.NoErr(t, os.MkdirAll(filepath.Dir(full), 0755))
					assert.NoErr(t, os.Symlink(target, full))
					_, err = wt.Add(link)
					assert.NoErr(t, err)
				}
			}

			subURL := "file://" + filepath.ToSlash(subDir)
			assert.NoErr(t, os.WriteFile(
				filepath.Join(srcDir, ".gitmodules"),
				fmt.Appendf(nil, "[submodule \"submod\"]\n\tpath = submod\n\turl = %s\n", subURL),
				0644,
			))
			_, err = wt.Add(".gitmodules")
			assert.NoErr(t, err)

			idx, err := srcRepo.Storer.Index()
			assert.NoErr(t, err)
			idx.Entries = append(idx.Entries, &index.Entry{
				Name: "submod",
				Hash: subCommit,
				Mode: filemode.Submodule,
			})
			slices.SortFunc(idx.Entries, func(a, b *index.Entry) int {
				return cmp.Compare(a.Name, b.Name)
			})
			assert.NoErr(t, srcRepo.Storer.SetIndex(idx))

			commit, err := wt.Commit("commit symlinks", &git.CommitOptions{Author: author})
			assert.NoErr(t, err)

			repoURL := "file://" + filepath.ToSlash(srcDir)

			t.Run("export true strips escaping relative symlinks", func(t *ftt.Test) {
				dst := filepath.Join(t.TempDir(), "contents")
				assert.NoErr(t, os.MkdirAll(dst, 0755))

				err := ActionGitFetchExecutor(ctx, &core.ActionGitFetch{
					Url:       repoURL,
					Commit:    commit.String(),
					Export:    true,
					Recursive: true,
				}, dst)
				assert.NoErr(t, err)

				for link := range escapingSymlinks {
					_, err := os.Lstat(filepath.Join(dst, filepath.FromSlash(link)))
					assert.That(t, os.IsNotExist(err), should.BeTrue)
				}
				_, err = os.Lstat(filepath.Join(dst, "submod", "escaping"))
				assert.That(t, os.IsNotExist(err), should.BeTrue)

				for link, expectedTarget := range keptSymlinks {
					got, err := os.Readlink(filepath.Join(dst, filepath.FromSlash(link)))
					assert.NoErr(t, err)
					assert.That(t, got, should.Equal(expectedTarget))
				}
				got, err := os.Readlink(filepath.Join(dst, "submod", "to_super"))
				assert.NoErr(t, err)
				assert.That(t, got, should.Equal("../file"))
			})

			t.Run("export false preserves all symlinks", func(t *ftt.Test) {
				dst := filepath.Join(t.TempDir(), "contents")
				assert.NoErr(t, os.MkdirAll(dst, 0755))

				err := ActionGitFetchExecutor(ctx, &core.ActionGitFetch{
					Url:       repoURL,
					Commit:    commit.String(),
					Export:    false,
					Recursive: true,
				}, dst)
				assert.NoErr(t, err)

				for link, expectedTarget := range escapingSymlinks {
					got, err := os.Readlink(filepath.Join(dst, filepath.FromSlash(link)))
					assert.NoErr(t, err)
					assert.That(t, got, should.Equal(expectedTarget))
				}
				got, err := os.Readlink(filepath.Join(dst, "submod", "escaping"))
				assert.NoErr(t, err)
				assert.That(t, got, should.Equal("../../outside"))
			})
		})
	})
}

func TestReexecGit(t *testing.T) {
	ftt.Run("Test re-execute action processor for git", t, func(t *ftt.Test) {
		ap := NewActionProcessor()
		pm := testutils.NewMockPackageManage("")
		ctx := context.Background()
		out := t.TempDir()

		t.Run("direct", func(t *ftt.Test) {
			repo, commit := testutils.InitGitRepo(t)
			pkg, err := ap.Process(ctx, "", pm, &core.Action{
				Name: "git",
				Spec: &core.Action_Git{Git: &core.ActionGitFetch{
					Url:    repo,
					Commit: commit,
					Export: true,
				}},
			})
			assert.Loosely(t, err, should.BeNil)

			runWithDrv(t, ctx, pkg.Derivation, out)

			// Verify the repo was cloned and checked out
			_, err = os.Stat(filepath.Join(out, "file"))
			assert.Loosely(t, err, should.BeNil)

			// Verify .git does not exist in out
			_, err = os.Stat(filepath.Join(out, ".git"))
			assert.Loosely(t, os.IsNotExist(err), should.BeTrue)
		})

		t.Run("via http_proxy with submodule", func(t *ftt.Test) {
			proxyURL, repoURL, commit, proxyHits := testutils.InitGitHTTPProxy(t)

			clearProxyEnv(t)
			t.Setenv("http_proxy", proxyURL)

			pkg, err := ap.Process(ctx, "", pm, &core.Action{
				Name: "git",
				Spec: &core.Action_Git{Git: &core.ActionGitFetch{
					Url:       repoURL,
					Commit:    commit,
					Export:    true,
					Recursive: true,
				}},
			})
			assert.NoErr(t, err)

			assert.NoErr(t, execDrv(t, ctx, pkg.Derivation, out))
			assert.That(t, proxyHits.Load() > 0, should.BeTrue)

			b, err := os.ReadFile(filepath.Join(out, "file"))
			assert.NoErr(t, err)
			assert.That(t, string(b), should.Equal("data"))

			subBytes, err := os.ReadFile(filepath.Join(out, "sub", "subfile"))
			assert.NoErr(t, err)
			assert.That(t, string(subBytes), should.Equal("subdata"))
		})
	})
}
