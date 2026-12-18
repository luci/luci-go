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
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"go.chromium.org/luci/common/exec/execmock"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	recipepb "go.chromium.org/luci/recipes_py/proto"
)

func TestMain(m *testing.M) {
	execmock.Intercept(execmock.Strict)
	os.Exit(m.Run())
}

type recipesFetchInput struct {
	DepsDir       string
	SymlinkTarget string
	ExitCode      int
}

var mockRecipesFetch = execmock.Register(func(in recipesFetchInput) (struct{}, int, error) {
	if in.ExitCode != 0 {
		return struct{}{}, in.ExitCode, nil
	}
	if in.SymlinkTarget != "" {
		if err := os.Symlink(in.SymlinkTarget, in.DepsDir); err != nil {
			return struct{}{}, 1, err
		}
		return struct{}{}, 0, nil
	}
	if in.DepsDir != "" {
		if err := os.MkdirAll(in.DepsDir, 0755); err != nil {
			return struct{}{}, 1, err
		}
	}
	return struct{}{}, 0, nil
})

func TestRepoFromPath(t *testing.T) {
	t.Run("happy case", func(t *testing.T) {
		t.Parallel()
		repoDir := t.TempDir()
		writeRepoSpec(t, repoDir, &recipepb.RepoSpec{
			ApiVersion:  2,
			RepoName:    "example",
			RecipesPath: "recipes",
		})

		assert.NoErr(t, os.MkdirAll(filepath.Join(repoDir, "recipes", ".recipe_deps"), 0755))

		repo, err := RepoFromPath(repoDir)
		assert.NoErr(t, err)
		t.Cleanup(func() { assert.NoErr(t, repo.Close()) })
		absRepoDir, err := filepath.Abs(repoDir)
		assert.NoErr(t, err)
		assert.That(t, filepath.Clean(repo.Root.Name()), should.Equal(absRepoDir))
		assert.That(t, repo.Spec, should.Match(&recipepb.RepoSpec{
			ApiVersion:  2,
			RepoName:    "example",
			RecipesPath: "recipes",
		}))

		recipesRoot, err := repo.RecipesRoot()
		assert.NoErr(t, err)
		t.Cleanup(func() { assert.NoErr(t, recipesRoot.Close()) })
		assert.That(t, filepath.Clean(recipesRoot.Name()), should.Equal(filepath.Join(absRepoDir, "recipes")))

		depsRoot, err := repo.RecipeDeps()
		assert.NoErr(t, err)
		t.Cleanup(func() { assert.NoErr(t, depsRoot.Close()) })
		assert.That(t, filepath.Clean(depsRoot.Name()), should.Equal(filepath.Join(absRepoDir, "recipes", ".recipe_deps")))
	})

	t.Run("empty recipes_path", func(t *testing.T) {
		t.Parallel()
		repoDir := t.TempDir()
		writeRepoSpec(t, repoDir, &recipepb.RepoSpec{
			ApiVersion: 2,
			RepoName:   "root_repo",
		})
		assert.NoErr(t, os.MkdirAll(filepath.Join(repoDir, ".recipe_deps"), 0755))

		repo, err := RepoFromPath(repoDir)
		assert.NoErr(t, err)
		t.Cleanup(func() { assert.NoErr(t, repo.Close()) })
		absRepoDir, err := filepath.Abs(repoDir)
		assert.NoErr(t, err)

		recipesRoot, err := repo.RecipesRoot()
		assert.NoErr(t, err)
		t.Cleanup(func() { assert.NoErr(t, recipesRoot.Close()) })
		assert.That(t, filepath.Clean(recipesRoot.Name()), should.Equal(absRepoDir))

		depsRoot, err := repo.RecipeDeps()
		assert.NoErr(t, err)
		t.Cleanup(func() { assert.NoErr(t, depsRoot.Close()) })
		assert.That(t, filepath.Clean(depsRoot.Name()), should.Equal(filepath.Join(absRepoDir, ".recipe_deps")))
	})

	t.Run("invalid recipes_path", func(t *testing.T) {
		t.Parallel()
		for _, rp := range []string{"../outside", ".", "recipes/../recipes", "recipes/.", "/abs", `a\b`} {
			t.Run(rp, func(t *testing.T) {
				t.Parallel()
				repoDir := t.TempDir()
				writeRepoSpec(t, repoDir, &recipepb.RepoSpec{
					ApiVersion:  2,
					RepoName:    "escape_repo",
					RecipesPath: rp,
				})

				repo, err := RepoFromPath(repoDir)
				assert.NoErr(t, err)
				t.Cleanup(func() { assert.NoErr(t, repo.Close()) })

				recipesRoot, err := repo.RecipesRoot()
				assert.ErrIsLike(t, err, "invalid recipes_path")
				assert.Loosely(t, recipesRoot, should.BeNil)

				depsRoot, err := repo.RecipeDeps()
				assert.ErrIsLike(t, err, "invalid recipes_path")
				assert.Loosely(t, depsRoot, should.BeNil)
			})
		}
	})

	t.Run("escaping recipes.cfg symlink", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("symlink test requires POSIX symlinks")
		}
		repoDir := t.TempDir()
		outsideCfg := filepath.Join(t.TempDir(), "recipes.cfg")
		assert.NoErr(t, os.WriteFile(outsideCfg, []byte(`{"api_version": 2, "repo_name": "x"}`), 0644))
		cfgPath := filepath.Join(repoDir, filepath.Join(cfgPathSegments...))
		assert.NoErr(t, os.MkdirAll(filepath.Dir(cfgPath), 0755))
		assert.NoErr(t, os.Symlink(outsideCfg, cfgPath))

		repo, err := RepoFromPath(repoDir)
		assert.ErrIsLike(t, err, "escapes from parent")
		assert.Loosely(t, repo, should.BeNil)
	})

	t.Run("missing recipes.cfg", func(t *testing.T) {
		t.Parallel()
		repoDir := t.TempDir()
		repo, err := RepoFromPath(repoDir)
		assert.That(t, err, should.ErrLike("failed to read recipes.cfg"))
		assert.Loosely(t, repo, should.BeNil)
	})

	t.Run("missing recipe repo", func(t *testing.T) {
		t.Parallel()
		repoDir := t.TempDir()
		assert.NoErr(t, os.Remove(repoDir))
		repo, err := RepoFromPath(repoDir)
		assert.That(t, err, should.ErrLike("failed to open repo root"))
		assert.Loosely(t, repo, should.BeNil)
	})
}

func setupTestRepo(t *testing.T, recipesPath string) (string, *Repo) {
	t.Helper()
	repoDir := t.TempDir()
	writeRepoSpec(t, repoDir, &recipepb.RepoSpec{
		ApiVersion:  2,
		RepoName:    "example",
		RecipesPath: recipesPath,
	})
	repo, err := RepoFromPath(repoDir)
	assert.NoErr(t, err, truth.LineContext())
	t.Cleanup(func() { assert.NoErr(t, repo.Close()) })
	return repoDir, repo
}

func TestEnsureDepsRoot(t *testing.T) {
	t.Parallel()

	t.Run("fetches when .recipe_deps is missing", func(t *testing.T) {
		t.Parallel()
		repoDir, repo := setupTestRepo(t, "recipes")
		recipesDir := filepath.Join(repoDir, "recipes")
		assert.NoErr(t, os.MkdirAll(recipesDir, 0755))
		recipesPy := filepath.Join(recipesDir, "recipes.py")
		assert.NoErr(t, os.WriteFile(recipesPy, []byte("#!/usr/bin/env python3\n"), 0755))

		depsDir := filepath.Join(recipesDir, ".recipe_deps")
		ctx := execmock.Init(t.Context())
		uses := mockRecipesFetch.Mock(ctx, recipesFetchInput{DepsDir: depsDir})

		depsRoot, err := repo.ensureDepsRoot(ctx)
		assert.NoErr(t, err)
		t.Cleanup(func() { assert.NoErr(t, depsRoot.Close()) })

		absRepoDir, err := filepath.Abs(repoDir)
		assert.NoErr(t, err)
		assert.That(t, filepath.Clean(depsRoot.Name()), should.Equal(filepath.Join(absRepoDir, "recipes", ".recipe_deps")))
		snap := uses.Snapshot()
		assert.Loosely(t, snap, should.HaveLength(1))
		assert.That(t, snap[0].Args, should.Match([]string{filepath.Join(absRepoDir, "recipes", "recipes.py"), "fetch"}))
	})

	t.Run("missing recipes_path", func(t *testing.T) {
		t.Parallel()
		_, repo := setupTestRepo(t, "missing")

		ctx := execmock.Init(t.Context())
		uses := mockRecipesFetch.Mock(ctx, recipesFetchInput{})

		depsRoot, err := repo.ensureDepsRoot(ctx)
		assert.ErrIsLike(t, err, fs.ErrNotExist)
		assert.Loosely(t, depsRoot, should.BeNil)
		assert.Loosely(t, uses.Snapshot(), should.BeEmpty)
	})

	t.Run("non-regular recipes.py", func(t *testing.T) {
		t.Parallel()
		repoDir, repo := setupTestRepo(t, "recipes")
		assert.NoErr(t, os.MkdirAll(filepath.Join(repoDir, "recipes", "recipes.py"), 0755))

		ctx := execmock.Init(t.Context())
		uses := mockRecipesFetch.Mock(ctx, recipesFetchInput{})

		depsRoot, err := repo.ensureDepsRoot(ctx)
		assert.ErrIsLike(t, err, "non-regular recipes.py")
		assert.Loosely(t, depsRoot, should.BeNil)
		assert.Loosely(t, uses.Snapshot(), should.BeEmpty)
	})

	t.Run("failed fetch", func(t *testing.T) {
		t.Parallel()
		repoDir, repo := setupTestRepo(t, "recipes")
		recipesDir := filepath.Join(repoDir, "recipes")
		assert.NoErr(t, os.MkdirAll(recipesDir, 0755))
		assert.NoErr(t, os.WriteFile(filepath.Join(recipesDir, "recipes.py"), []byte(""), 0755))

		ctx := execmock.Init(t.Context())
		mockRecipesFetch.Mock(ctx, recipesFetchInput{ExitCode: 1})

		depsRoot, err := repo.ensureDepsRoot(ctx)
		assert.ErrIsLike(t, err, "failed to run `recipes.py fetch`")
		assert.Loosely(t, depsRoot, should.BeNil)
	})

	t.Run("escaping recipes.py symlink", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("symlink test requires POSIX symlinks")
		}
		repoDir, repo := setupTestRepo(t, "recipes")
		recipesDir := filepath.Join(repoDir, "recipes")
		assert.NoErr(t, os.MkdirAll(recipesDir, 0755))
		outsideScript := filepath.Join(t.TempDir(), "evil.py")
		assert.NoErr(t, os.WriteFile(outsideScript, []byte("#!/usr/bin/env python3\n"), 0755))
		assert.NoErr(t, os.Symlink(outsideScript, filepath.Join(recipesDir, "recipes.py")))

		ctx := execmock.Init(t.Context())
		uses := mockRecipesFetch.Mock(ctx, recipesFetchInput{})

		depsRoot, err := repo.ensureDepsRoot(ctx)
		assert.ErrIsLike(t, err, "escapes from parent")
		assert.Loosely(t, depsRoot, should.BeNil)
		assert.Loosely(t, uses.Snapshot(), should.BeEmpty)
	})

	t.Run("rejects escaping .recipe_deps symlink created by fetch", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("symlink test requires POSIX symlinks")
		}
		repoDir, repo := setupTestRepo(t, "recipes")
		recipesDir := filepath.Join(repoDir, "recipes")
		assert.NoErr(t, os.MkdirAll(recipesDir, 0755))
		assert.NoErr(t, os.WriteFile(filepath.Join(recipesDir, "recipes.py"), []byte(""), 0755))

		ctx := execmock.Init(t.Context())
		mockRecipesFetch.Mock(ctx, recipesFetchInput{
			DepsDir:       filepath.Join(recipesDir, ".recipe_deps"),
			SymlinkTarget: t.TempDir(),
		})

		depsRoot, err := repo.ensureDepsRoot(ctx)
		assert.ErrIsLike(t, err, "escapes from parent")
		assert.Loosely(t, depsRoot, should.BeNil)
	})

	t.Run("rejects dotdot after in-repo symlink in recipes_path", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" {
			t.Skip("symlink test requires POSIX symlinks")
		}
		repoDir, repo := setupTestRepo(t, "a/../../outside")
		assert.NoErr(t, os.MkdirAll(filepath.Join(repoDir, "sub", "dir"), 0755))
		assert.NoErr(t, os.MkdirAll(filepath.Join(repoDir, "outside"), 0755))
		assert.NoErr(t, os.Symlink(filepath.Join("sub", "dir"), filepath.Join(repoDir, "a")))

		ctx := execmock.Init(t.Context())
		uses := mockRecipesFetch.Mock(ctx, recipesFetchInput{})

		depsRoot, err := repo.ensureDepsRoot(ctx)
		assert.ErrIsLike(t, err, "invalid recipes_path")
		assert.Loosely(t, depsRoot, should.BeNil)
		assert.Loosely(t, uses.Snapshot(), should.BeEmpty)
	})
}
