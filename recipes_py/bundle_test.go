// Copyright 2024 The LUCI Authors.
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

package recipespy

import (
	"context"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"google.golang.org/protobuf/encoding/protojson"

	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/system/filesystem"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/comparison"
	"go.chromium.org/luci/common/testing/truth/should"

	recipepb "go.chromium.org/luci/recipes_py/proto"
)

func TestBundle(t *testing.T) {
	t.Parallel()

	repoDir := setupExampleRepo(t)
	t.Run("comprehensive", func(t *testing.T) {
		dest := t.TempDir()
		assert.NoErr(t, Bundle(context.Background(), repoDir, dest, nil))
		assertEqualTree(t, filepath.Join("testdata", "expected_bundle"), dest)
	})

	t.Run("local override", func(t *testing.T) {
		overrideRepo, dest := t.TempDir(), t.TempDir()
		writeRepoSpec(t, overrideRepo, &recipepb.RepoSpec{
			ApiVersion: 2,
			RepoName:   "dep_repo",
		})

		assert.NoErr(t, os.MkdirAll(filepath.Join(overrideRepo, "recipes"), 0755))
		assert.NoErr(t, os.WriteFile(filepath.Join(overrideRepo, "recipes", "hi.py"), []byte("print('hi')"), 0644))
		assert.NoErr(t, Bundle(context.Background(), repoDir, dest, map[string]string{
			"dep_repo": overrideRepo,
		}))
		assertEqualTree(t, overrideRepo, filepath.Join(dest, "dep_repo"))
	})

	t.Run("repo path not provided", func(t *testing.T) {
		assert.That(t, Bundle(context.Background(), "", "whatever", nil), should.ErrLike("repoPath is required"))
	})
	t.Run("dest not provided", func(t *testing.T) {
		assert.That(t, Bundle(context.Background(), repoDir, "", nil), should.ErrLike("destination is required"))
	})
	t.Run("empty dest", func(t *testing.T) {
		dest := t.TempDir()
		f, err := os.Create(filepath.Join(dest, "foo"))
		assert.NoErr(t, err)
		defer func() { _ = f.Close() }()
		assert.That(t, Bundle(context.Background(), repoDir, dest, nil), should.ErrLike("exists but the directory is not empty"))
	})
	t.Run("unused override", func(t *testing.T) {
		assert.That(t, Bundle(context.Background(), repoDir, t.TempDir(), map[string]string{
			"unknown_dep": t.TempDir(),
		}), should.ErrLike("overrides unknown_dep provided but not used"))
	})
	t.Run("preserves executable mode", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX file mode test")
		}
		execRepo := setupExampleRepo(t)
		srcScript := filepath.Join(execRepo, "recipes", "recipes", "exec.py")
		assert.NoErr(t, os.WriteFile(srcScript, []byte("#!/usr/bin/env python3\n"), 0755))
		assert.NoErr(t, os.Chmod(srcScript, 0755))

		// Create a probe file with 0755 so the expected mode accounts for umask.
		probePath := filepath.Join(t.TempDir(), "probe")
		assert.NoErr(t, os.WriteFile(probePath, nil, 0755))
		probeInfo, err := os.Stat(probePath)
		assert.NoErr(t, err)

		dest := t.TempDir()
		assert.NoErr(t, Bundle(t.Context(), execRepo, dest, nil))
		dstInfo, err := os.Stat(filepath.Join(dest, "example_repo", "recipes", "recipes", "exec.py"))
		assert.NoErr(t, err)
		assert.That(t, dstInfo.Mode().Perm(), should.Equal(probeInfo.Mode().Perm()))
	})
}

func writeRepoSpec(t *testing.T, repoDir string, spec *recipepb.RepoSpec) {
	t.Helper()
	cfgPath := filepath.Join(repoDir, filepath.Join(cfgPathSegments...))
	assert.NoErr(t, os.MkdirAll(filepath.Dir(cfgPath), 0755), truth.LineContext())
	cfg, err := protojson.Marshal(spec)
	assert.NoErr(t, err, truth.LineContext())
	assert.NoErr(t, os.WriteFile(cfgPath, cfg, 0644), truth.LineContext())
}

func setupExampleRepo(t *testing.T) string {
	t.Helper()
	repoDir := t.TempDir()
	assert.NoErr(t, os.CopyFS(repoDir, os.DirFS(filepath.Join("testdata", "example_repo"))), truth.LineContext())
	assert.NoErr(t, filesystem.Copy(
		filepath.Join(repoDir, "recipes", ".gitignore"),
		filepath.Join(repoDir, "recipes", ".gitignore.tmpl"),
		0640), truth.LineContext())
	return repoDir
}

func TestBundlePathTraversal(t *testing.T) {
	t.Parallel()

	t.Run("rejects escaping recipes_path in recipes.cfg", func(t *testing.T) {
		t.Parallel()
		repoDir := setupExampleRepo(t)
		writeRepoSpec(t, repoDir, &recipepb.RepoSpec{
			ApiVersion:  2,
			RepoName:    "example_repo",
			RecipesPath: "../outside",
		})

		err := Bundle(t.Context(), repoDir, t.TempDir(), nil)
		assert.ErrIsLike(t, err, "invalid recipes_path")
	})

	t.Run("rejects invalid repo_name in recipes.cfg", func(t *testing.T) {
		t.Parallel()
		badNames := []string{
			"", ".", "..", "../evil", "a/b", `a\b`, "foo/../bar",
			"-flag", ".hidden", "foo.", "recipes.", "_pb3", "_PB3",
			"recipes", "recipes.bat", "luciexe", "luciexe.bat",
			"foo bar", "foo;bar", "$(id)", "foo\nbar",
		}
		for _, repoName := range badNames {
			t.Run(repoName, func(t *testing.T) {
				t.Parallel()
				repoDir := setupExampleRepo(t)
				writeRepoSpec(t, repoDir, &recipepb.RepoSpec{
					ApiVersion:  2,
					RepoName:    repoName,
					RecipesPath: "recipes",
					Deps: map[string]*recipepb.DepSpec{
						"dep_repo": {},
					},
				})

				err := Bundle(t.Context(), repoDir, t.TempDir(), nil)
				assert.ErrIsLike(t, err, "invalid repo name")
			})
		}
	})

	t.Run("rejects invalid repo_name when all files ignored", func(t *testing.T) {
		t.Parallel()
		repoDir := setupExampleRepo(t)
		writeRepoSpec(t, repoDir, &recipepb.RepoSpec{
			ApiVersion:  2,
			RepoName:    "../evil",
			RecipesPath: "recipes",
			Deps: map[string]*recipepb.DepSpec{
				"dep_repo": {},
			},
		})
		assert.NoErr(t, os.WriteFile(filepath.Join(repoDir, ".gitignore"), []byte("*\n"), 0644))

		err := Bundle(t.Context(), repoDir, t.TempDir(), nil)
		assert.ErrIsLike(t, err, "invalid repo name")
	})

	t.Run("rejects invalid dep name in recipes.cfg", func(t *testing.T) {
		t.Parallel()
		for _, depName := range []string{"", ".", "..", "../evil", "a/b", `a\b`, "recipes.", "_pb3", "foo;bar"} {
			t.Run(depName, func(t *testing.T) {
				t.Parallel()
				repoDir := setupExampleRepo(t)
				writeRepoSpec(t, repoDir, &recipepb.RepoSpec{
					ApiVersion:  2,
					RepoName:    "example_repo",
					RecipesPath: "recipes",
					Deps: map[string]*recipepb.DepSpec{
						depName: {},
					},
				})

				err := Bundle(t.Context(), repoDir, t.TempDir(), nil)
				assert.ErrIsLike(t, err, "invalid dep name")
			})
		}
	})

	t.Run("rejects invalid dep repo_name", func(t *testing.T) {
		t.Parallel()
		repoDir := setupExampleRepo(t)
		writeRepoSpec(t, filepath.Join(repoDir, "recipes", ".recipe_deps", "dep_repo"), &recipepb.RepoSpec{
			ApiVersion: 2,
			RepoName:   "../evil",
		})

		err := Bundle(t.Context(), repoDir, t.TempDir(), nil)
		assert.ErrIsLike(t, err, "invalid repo name")
	})

	t.Run("rejects duplicate repo_name", func(t *testing.T) {
		t.Parallel()
		repoDir := setupExampleRepo(t)
		writeRepoSpec(t, filepath.Join(repoDir, "recipes", ".recipe_deps", "dep_repo"), &recipepb.RepoSpec{
			ApiVersion: 2,
			RepoName:   "EXAMPLE_REPO",
		})

		err := Bundle(t.Context(), repoDir, t.TempDir(), nil)
		assert.ErrIsLike(t, err, "duplicate repo name")
	})
}

func TestBundleSymlinkValidation(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("symlink tests require POSIX symlinks")
	}

	outsideFile := filepath.Join(t.TempDir(), "secret.txt")
	assert.NoErr(t, os.WriteFile(outsideFile, []byte("top-secret"), 0644))

	t.Run("allows relative in-repo symlink", func(t *testing.T) {
		t.Parallel()
		repoDir := setupExampleRepo(t)
		assert.NoErr(t, os.MkdirAll(filepath.Join(repoDir, "shared"), 0755))
		assert.NoErr(t, os.WriteFile(filepath.Join(repoDir, "shared", "target.proto"), []byte("syntax = \"proto3\";\n"), 0644))
		assert.NoErr(t, os.Symlink(
			filepath.Join("..", "..", "..", "shared", "target.proto"),
			filepath.Join(repoDir, "recipes", "recipe_proto", "example", "linked.proto"),
		))

		dest := t.TempDir()
		assert.NoErr(t, Bundle(t.Context(), repoDir, dest, nil))

		linkedDst := filepath.Join(dest, "example_repo", "recipes", "recipe_proto", "example", "linked.proto")
		info, err := os.Lstat(linkedDst)
		assert.NoErr(t, err)
		assert.That(t, info.Mode().IsRegular(), should.BeTrue)
		data, err := os.ReadFile(linkedDst)
		assert.NoErr(t, err)
		assert.That(t, string(data), should.Equal("syntax = \"proto3\";\n"))
	})

	t.Run("rejects escaping file symlink", func(t *testing.T) {
		t.Parallel()
		repoDir := setupExampleRepo(t)
		linkPath := filepath.Join(repoDir, "recipes", "recipes", "escape.py")
		assert.NoErr(t, os.Symlink(outsideFile, linkPath))

		err := Bundle(t.Context(), repoDir, t.TempDir(), nil)
		assert.ErrIsLike(t, err, "escapes from parent")
	})

	t.Run("rejects directory symlink", func(t *testing.T) {
		t.Parallel()
		repoDir := setupExampleRepo(t)
		linkPath := filepath.Join(repoDir, "recipes", "recipes", "dirlink")
		assert.NoErr(t, os.Symlink(filepath.Join("..", "recipe_modules"), linkPath))

		err := Bundle(t.Context(), repoDir, t.TempDir(), nil)
		assert.ErrIsLike(t, err, "non-regular file")
	})

	t.Run("rejects escaping symlink in protos", func(t *testing.T) {
		t.Parallel()
		repoDir := setupExampleRepo(t)
		protoLink := filepath.Join(repoDir, "recipes", ".recipe_deps", "_pb3", "PB", "example", "evil.py")
		assert.NoErr(t, os.Symlink(outsideFile, protoLink))

		err := Bundle(t.Context(), repoDir, t.TempDir(), nil)
		assert.ErrIsLike(t, err, "escapes from parent")
	})

	for _, tc := range []struct {
		name string
		rel  string
	}{
		{"PB", filepath.Join("recipes", ".recipe_deps", "_pb3", "PB")},
		{".recipe_deps", filepath.Join("recipes", ".recipe_deps")},
		{"dep repo in .recipe_deps", filepath.Join("recipes", ".recipe_deps", "dep_repo")},
		{"recipes_path", "recipes"},
		{"recipes.cfg", filepath.Join("infra", "config", "recipes.cfg")},
	} {
		t.Run("rejects escaping "+tc.name+" symlink", func(t *testing.T) {
			t.Parallel()
			repoDir := setupExampleRepo(t)
			target := filepath.Join(repoDir, tc.rel)
			outside := filepath.Join(t.TempDir(), filepath.Base(target))
			assert.NoErr(t, os.Rename(target, outside))
			assert.NoErr(t, os.Symlink(outside, target))

			err := Bundle(t.Context(), repoDir, t.TempDir(), nil)
			assert.ErrIsLike(t, err, "escapes from parent")
		})
	}

	for _, rel := range []string{
		filepath.Join("recipes", ".gitignore"),
		filepath.Join("recipes", ".gitattributes"),
	} {
		t.Run("rejects escaping "+filepath.Base(rel)+" symlink", func(t *testing.T) {
			t.Parallel()
			repoDir := setupExampleRepo(t)
			target := filepath.Join(repoDir, rel)
			assert.NoErr(t, os.RemoveAll(target))
			assert.NoErr(t, os.Symlink(outsideFile, target))

			err := Bundle(t.Context(), repoDir, t.TempDir(), nil)
			assert.ErrIsLike(t, err, "escapes from parent")
		})
	}
}

func assertEqualTree(t *testing.T, expected, actual string) {
	t.Helper()
	pathsMissingInExpected := make(stringset.Set)
	actualFS := os.DirFS(actual)
	err := fs.WalkDir(actualFS, ".", func(p string, d fs.DirEntry, err error) error {
		assert.NoErr(t, err)
		pathsMissingInExpected.Add(p)
		return nil
	})
	assert.NoErr(t, err)

	expectedFS := os.DirFS(expected)
	err = fs.WalkDir(expectedFS, ".", func(p string, d fs.DirEntry, err error) error {
		assert.NoErr(t, err)
		assert.Loosely(t, pathsMissingInExpected, should.ContainKey(p))
		pathsMissingInExpected.Del(p)

		switch actualFile := filepath.Join(actual, filepath.FromSlash(p)); {
		case d.IsDir():
			info, err := os.Stat(actualFile)
			assert.NoErr(t, err)
			assert.That(t, info.IsDir(), should.BeTrue)
		default:
			assert.That(t, d.Type().IsRegular(), should.BeTrue)
			actualFile, err := actualFS.Open(p)
			assert.NoErr(t, err)
			defer func() { _ = actualFile.Close() }()
			actualInfo, err := actualFile.Stat()
			assert.NoErr(t, err)
			assert.That(t, actualInfo.Mode().IsRegular(), should.BeTrue)
			expectedFile, err := expectedFS.Open(p)
			assert.NoErr(t, err)
			defer func() { _ = expectedFile.Close() }()
			expectedContent, err := io.ReadAll(expectedFile)
			assert.NoErr(t, err)
			actualContent, err := io.ReadAll(actualFile)
			assert.NoErr(t, err)
			assert.That(t, string(actualContent), should.Equal(string(expectedContent)))
		}
		return nil
	})
	assert.NoErr(t, err)
	assert.Loosely(t, pathsMissingInExpected,
		comparison.Func[any](should.BeEmpty), truth.LineContext())
}

func BenchmarkBundlingBuildRepo(b *testing.B) {
	tmpDir := b.TempDir()
	checkout := filepath.Join(tmpDir, "checkout")
	_, err := git.PlainClone(checkout, &git.CloneOptions{
		URL:           "https://chromium.googlesource.com/chromium/tools/build",
		ReferenceName: plumbing.ReferenceName("refs/heads/main"),
		SingleBranch:  true,
		Depth:         1,
	})
	assert.NoErr(b, err)

	// this will download all the dependencies.
	cmd := exec.Command(filepath.Join("recipes", "recipes.py"), "fetch")
	cmd.Dir = checkout
	assert.NoErr(b, cmd.Run())
	b.ResetTimer()
	for range b.N {
		bundleDir, err := os.MkdirTemp(tmpDir, "bundle_*")
		assert.NoErr(b, err)
		assert.NoErr(b, Bundle(context.Background(), checkout, bundleDir, nil))
	}
}
