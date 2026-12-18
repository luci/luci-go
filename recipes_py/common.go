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
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"

	"go.chromium.org/luci/common/exec"

	recipepb "go.chromium.org/luci/recipes_py/proto"
)

var cfgPathSegments = []string{"infra", "config", "recipes.cfg"}

// Repo represents a recipe repo.
//
// It is a folder on disk which contains all of the requirements of a recipe
// repo:
//   - an infra/config/recipes.cfg file
//   - a `recipes` and/or `recipe_modules` folder
//   - a recipes.py script
//
// Callers should call Close when done with the Repo to release its os.Root.
type Repo struct {
	// Root confines filesystem operations to the repo root directory.
	Root *os.Root
	// Spec is the config in infra/config/recipes.cfg file
	Spec *recipepb.RepoSpec
}

// Close closes the underlying os.Root handle.
func (r *Repo) Close() error {
	if r.Root != nil {
		return r.Root.Close()
	}
	return nil
}

// Name is a shorthand to get the recipe repo name.
func (r *Repo) Name() string {
	return r.Spec.GetRepoName()
}

// CfgPathRel returns the relative path from the repo root to recipes.cfg.
func (r *Repo) CfgPathRel() string {
	return filepath.Join(cfgPathSegments...)
}

// RecipesRootPathRel returns the relative path from the repo root to the base
// where all recipes are found ("recipes" and "recipe_modules"). Returns empty
// string if the recipes root is the repo root.
func (r *Repo) RecipesRootPathRel() string {
	if r.Spec.GetRecipesPath() == "" {
		return ""
	}
	return filepath.FromSlash(r.Spec.GetRecipesPath())
}

// validateRecipesPath ensures recipes_path is a relative slash-separated path
// without "." or ".." segments, matching recipe_engine's SimpleRecipesCfg so
// lexical path operations on os.Root.Name() cannot diverge from symlink
// resolution inside the root.
func validateRecipesPath(rp string) error {
	if rp == "" {
		return nil
	}
	if strings.ContainsRune(rp, '\\') || strings.HasPrefix(rp, "/") || filepath.VolumeName(filepath.FromSlash(rp)) != "" {
		return fmt.Errorf("invalid recipes_path %q: must be a relative slash-separated path", rp)
	}
	for _, seg := range strings.Split(rp, "/") {
		if seg == "." || seg == ".." {
			return fmt.Errorf("invalid recipes_path %q: must not contain '.' or '..'", rp)
		}
	}
	return nil
}

// RecipesRoot returns an *os.Root confined to the base where all recipes are
// found in the repo ("recipes" and "recipe_modules").
//
// Callers must close the returned *os.Root.
func (r *Repo) RecipesRoot() (*os.Root, error) {
	if err := validateRecipesPath(r.Spec.GetRecipesPath()); err != nil {
		return nil, err
	}
	rel := r.RecipesRootPathRel()
	if rel == "" {
		rel = "."
	}
	return r.Root.OpenRoot(rel)
}

// RecipeDeps returns an *os.Root confined to the `.recipe_deps` directory.
//
// Callers must close the returned *os.Root.
func (r *Repo) RecipeDeps() (*os.Root, error) {
	recipesRoot, err := r.RecipesRoot()
	if err != nil {
		return nil, err
	}
	defer recipesRoot.Close()
	return recipesRoot.OpenRoot(".recipe_deps")
}

// ensureDepsRoot ensures `.recipe_deps` is populated and returns an *os.Root
// confined to it.
//
// Invoke `recipes.py fetch` if `.recipe_deps` doesn't exist.
func (r *Repo) ensureDepsRoot(ctx context.Context) (*os.Root, error) {
	switch depsRoot, err := r.RecipeDeps(); {
	case errors.Is(err, fs.ErrNotExist):
		// Verify recipes_path and recipes.py stay within r.Root before running recipes.py.
		recipesRoot, rpErr := r.RecipesRoot()
		if rpErr != nil {
			return nil, rpErr
		}
		info, statErr := recipesRoot.Stat("recipes.py")
		recipesDir := recipesRoot.Name()
		recipesRoot.Close()
		if statErr != nil {
			return nil, fmt.Errorf("failed to stat recipes.py: %w", statErr)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("refusing to execute non-regular recipes.py (mode %s)", info.Mode())
		}
		cmd := exec.CommandContext(ctx, filepath.Join(recipesDir, "recipes.py"), "fetch")
		if err := cmd.Run(); err != nil {
			return nil, fmt.Errorf("failed to run `recipes.py fetch`: %w", err)
		}
		return r.RecipeDeps()
	case err != nil:
		return nil, err
	default:
		return depsRoot, nil
	}
}

// repoFromRoot constructs a Repo from an already-opened *os.Root, reading
// recipes.cfg through root. On success, the returned Repo takes ownership of
// root; on error, root is closed.
func repoFromRoot(root *os.Root) (*Repo, error) {
	cfgRel := filepath.Join(cfgPathSegments...)
	cfgContent, err := root.ReadFile(cfgRel)
	if err != nil {
		root.Close()
		return nil, fmt.Errorf("failed to read recipes.cfg at %q: %w", filepath.Join(root.Name(), cfgRel), err)
	}
	repo := &Repo{
		Root: root,
		Spec: &recipepb.RepoSpec{},
	}
	if err := protojson.Unmarshal(cfgContent, repo.Spec); err != nil {
		root.Close()
		return nil, fmt.Errorf("failed to parse recipes.cfg: %w", err)
	}
	return repo, nil
}

// RepoFromPath creates a recipe Repo instance from a trusted local path.
func RepoFromPath(path string) (*Repo, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("failed to convert repo path %q to absolute path: %w", path, err)
	}
	root, err := os.OpenRoot(absPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open repo root %q: %w", absPath, err)
	}
	return repoFromRoot(root)
}
