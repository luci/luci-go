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
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"text/template"

	"github.com/bmatcuk/doublestar"
	"github.com/go-git/go-git/v6/plumbing/format/gitattributes"
	"github.com/go-git/go-git/v6/plumbing/format/gitignore"
	"golang.org/x/sync/errgroup"

	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/system/filesystem"
)

// Bundle creates a hermetically runnable recipe bundle.
//
// This is done by packaging the repo and all dependency repos into a folder
// and then generating an entrypoint script with `-O` override flags to this
// folder.
// Optionally provides dep repos with local override paths to pick up the repo
// from local override instead of repos checked out to .recipe_deps directory
// during the recipe bootstrap process.
//
// The general principle is that the input to bundle is:
//   - a fully bootstrapped recipe repo. All dependency repos specified in
//     recipes.cfg are checked out to .recipe_deps directory under the recipe
//     root dir.
//   - files tagged with the `recipes` gitattribute value (see
//     `git help gitattributes`).
//
// and the output is a runnable folder at `dest` for the named repo.
//
// # Included files
//
// By default, bundle will include all recipes/ and recipe_modules/ files in
// your repo, plus the `recipes.cfg` file, and excluding all json expectation
// files. Recipe bundle also uses the standard `gitattributes` mechanism for
// tagging files within the repo, and will also include these files when
// generating the bundle. In particular, it looks for files tagged with the
// string `recipes`. As an example, you could put this in a `.gitattributes`
// file in your repo:
//
//	*.py       recipes
//	*_test.py -recipes
//
// That would include all .py files, but exclude all _test.py files. See the
// page `git help gitattributes` for more information on how gitattributes work.
//
// The recipe repo to bundle may or may not be a git repo. In either case,
// bundling walks the filesystem and respects `.gitignore` and `.gitattributes`
// files (it does not consult the git index, so non-ignored untracked files
// matching the inclusion rules will be included in the bundle).
func Bundle(ctx context.Context, repoPath string, dest string, overrides map[string]string) error {
	switch {
	case repoPath == "":
		return errors.New("recipes_py.Bundle: repoPath is required")
	case dest == "":
		return errors.New("recipes_py.Bundle: destination is required")
	}

	mainRepo, err := RepoFromPath(repoPath)
	if err != nil {
		return err
	}
	defer mainRepo.Close()
	if err := validateRepoName(mainRepo.Name()); err != nil {
		return fmt.Errorf("invalid repo name %q: %w", mainRepo.Name(), err)
	}

	depsRoot, err := mainRepo.ensureDepsRoot(ctx)
	if err != nil {
		return err
	}
	defer depsRoot.Close()

	depRepos, err := calculateDepRepos(mainRepo, depsRoot, overrides)
	if err != nil {
		return err
	}
	defer func() {
		for _, r := range depRepos {
			r.Close()
		}
	}()

	if dest, err = prepareDestDir(ctx, dest); err != nil {
		return err
	}
	destRoot, err := os.OpenRoot(dest)
	if err != nil {
		return fmt.Errorf("failed to open destination root %q: %w", dest, err)
	}
	defer destRoot.Close()

	protosRoot, err := depsRoot.OpenRoot(filepath.Join("_pb3", "PB"))
	if err != nil {
		return fmt.Errorf("failed to open _pb3/PB root: %w", err)
	}
	defer protosRoot.Close()

	copyCh := make(chan copyItem, 100)
	eg, ectx := errgroup.WithContext(ctx)
	startCopyWorkers(ectx, copyCh, eg)
	var wg sync.WaitGroup
	for _, repo := range append([]*Repo{mainRepo}, depRepos...) {
		wg.Add(1)
		eg.Go(func() error {
			defer wg.Done()
			return exportRepo(ectx, repo, destRoot, copyCh)
		})
	}
	wg.Add(1)
	eg.Go(func() error {
		defer wg.Done()
		return exportProtos(ectx, protosRoot, destRoot, copyCh)
	})
	// Close the channel after sending all copy items to the channel
	wg.Wait()
	close(copyCh)
	// Now wait for completion of all copy workers.
	if err := eg.Wait(); err != nil {
		return err
	}
	return prepareScripts(mainRepo, depRepos, destRoot)
}

// validRepoName restricts repo and dep names to safe single path segments
// that cannot inject shell/batch syntax into generated entrypoint scripts.
var validRepoName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*$`)

func validateRepoName(name string) error {
	if !validRepoName.MatchString(name) {
		return fmt.Errorf("must match %s", validRepoName.String())
	}
	// Windows strips trailing dots during Win32 path normalization, which could
	// break generated .bat scripts or collide with reserved/existing names.
	if strings.HasSuffix(name, ".") {
		return errors.New("must not end with '.'")
	}
	// Reject top-level entries reserved by exportProtos and prepareScripts.
	switch strings.ToLower(name) {
	case "_pb3", "recipes", "recipes.bat", "luciexe", "luciexe.bat":
		return errors.New("reserved bundle entry name")
	}
	return nil
}

// calculateDepRepos creates the dep Repos from depsRoot (.recipe_deps) or
// the caller-provided overrides.
//
// Returns are sorted by the repo name.
// Returns error if the provided overridden dep is not the dep of the main
// repo.
func calculateDepRepos(main *Repo, depsRoot *os.Root, overrides map[string]string) ([]*Repo, error) {
	repos := make([]*Repo, 0, len(main.Spec.GetDeps()))
	ok := false
	defer func() {
		if !ok {
			for _, r := range repos {
				r.Close()
			}
		}
	}()
	unusedOverrides := stringset.New(len(overrides))
	for dep := range overrides {
		unusedOverrides.Add(dep)
	}
	seenNames := stringset.NewFromSlice(strings.ToLower(main.Name()))
	for dep := range main.Spec.GetDeps() {
		if err := validateRepoName(dep); err != nil {
			return nil, fmt.Errorf("invalid dep name %q: %w", dep, err)
		}
		var repo *Repo
		var err error
		if depRepoPath, overridden := overrides[dep]; overridden {
			unusedOverrides.Del(dep)
			repo, err = RepoFromPath(depRepoPath)
			if err != nil {
				return nil, err
			}
		} else {
			depRoot, err := depsRoot.OpenRoot(dep)
			if err != nil {
				return nil, fmt.Errorf("failed to open dep %q root: %w", dep, err)
			}
			repo, err = repoFromRoot(depRoot)
			if err != nil {
				return nil, err
			}
		}
		repos = append(repos, repo)
		if err := validateRepoName(repo.Name()); err != nil {
			return nil, fmt.Errorf("invalid repo name %q for dep %q: %w", repo.Name(), dep, err)
		}
		if !seenNames.Add(strings.ToLower(repo.Name())) {
			return nil, fmt.Errorf("duplicate repo name %q", repo.Name())
		}
	}
	if unusedOverrides.Len() > 0 {
		return nil, fmt.Errorf("overrides %s provided but not used", strings.Join(unusedOverrides.ToSortedSlice(), ", "))
	}
	slices.SortFunc(repos, func(left, right *Repo) int {
		return strings.Compare(left.Name(), right.Name())
	})
	ok = true
	return repos, nil
}

// prepareDestDir creates the destination dir if it doesn't exists.
//
// It will error if
//   - dest exists but it is not a dir
//   - dest exists and it is a dir but it is not empty
//
// Returns the absolute path to the destination dir.
func prepareDestDir(ctx context.Context, dest string) (string, error) {
	logging.Infof(ctx, "preparing destination directory %q", dest)
	ret, err := filepath.Abs(dest)
	if err != nil {
		return "", fmt.Errorf("failed to convert dest path %q to absolute path: %w", dest, err)
	}

	switch empty, err := filesystem.IsEmptyDir(ret); {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.MkdirAll(ret, fs.ModePerm); err != nil {
			return "", fmt.Errorf("failed to create dir %q: %w", ret, err)
		}
	case err != nil:
		return "", err
	case !empty:
		return "", fmt.Errorf("dest path %q exists but the directory is not empty", dest)
	}
	return ret, nil
}

// copyItem specifies the file to copy from srcRoot to destRoot.
type copyItem struct {
	srcRoot  *os.Root
	srcRel   string
	destRoot *os.Root
	destRel  string
}

func copyFile(item copyItem) (err error) {
	// Stat before Open so FIFOs do not block and device nodes are not opened;
	// re-stat the opened file descriptor below to guard against TOCTOU swaps.
	info, err := item.srcRoot.Stat(item.srcRel)
	if err != nil {
		return fmt.Errorf("failed to stat file %q: %w", item.srcRel, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to bundle non-regular file %q (mode %s)", item.srcRel, info.Mode())
	}

	src, err := item.srcRoot.Open(item.srcRel)
	if err != nil {
		return fmt.Errorf("failed to open file %q: %w", item.srcRel, err)
	}
	defer src.Close()

	info, err = src.Stat()
	if err != nil {
		return fmt.Errorf("failed to stat file %q: %w", item.srcRel, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("refusing to bundle non-regular file %q (mode %s)", item.srcRel, info.Mode())
	}

	dst, err := item.destRoot.OpenFile(item.destRel, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return fmt.Errorf("failed to create file %q: %w", item.destRel, err)
	}
	defer func() {
		if cerr := dst.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("failed to close file %q: %w", item.destRel, cerr)
		}
	}()
	if _, err := io.Copy(dst, src); err != nil {
		return fmt.Errorf("failed to copy %q to %q: %w", item.srcRel, item.destRel, err)
	}
	return nil
}

// startCopyWorkers starts N goroutines that listens to the channels and perform
// copy operation once a copy item is received.
//
// N is equal to the number of cores.
func startCopyWorkers(ctx context.Context, copyCh <-chan copyItem, eg *errgroup.Group) {
	for range runtime.NumCPU() {
		eg.Go(func() error {
			for {
				select {
				case item, ok := <-copyCh:
					if !ok {
						return nil
					}
					if err := copyFile(item); err != nil {
						return err
					}
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		})
	}
}

// exportRepo sends all files to copy for the given repo to copyCh.
func exportRepo(ctx context.Context, repo *Repo, destRoot *os.Root, copyCh chan<- copyItem) error {
	logging.Infof(ctx, "bundling repo %q to %s", repo.Name(), filepath.Join(destRoot.Name(), repo.Name()))
	createdDir := stringset.New(20)
	var ignorePatterns []gitignore.Pattern
	bi := mkBundleInclusion(repo)

	// Perform a filesystem walk from the root of the repo and do
	// 1. Constantly updating gitignores and gitattributes as we come across them.
	// 2. Skip walking the whole directory if the directory is ignored
	// 3. Skip bundling a file if the file is marked ignored in gitignore.
	// 4. Consult `BundleInclusion` on whether a file should be bundled
	// 5. If yes, prepare the directory in the bundle destination and send
	//    the files to bundle to the `copyCh`.
	return fs.WalkDir(repo.Root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case ctx.Err() != nil:
			return ctx.Err() // stop walking if the context is cancelled.
		}
		var pathSegs []string
		if p != "." {
			pathSegs = strings.Split(p, "/")
		}
		if d.IsDir() {
			ps, err := readIgnoreFile(repo.Root, filepath.FromSlash(path.Join(p, ".gitignore")), pathSegs)
			if err != nil {
				return err
			}
			ignorePatterns = append(ignorePatterns, ps...)
			attrs, err := readAttrFile(repo.Root, filepath.FromSlash(path.Join(p, ".gitattributes")), pathSegs)
			if err != nil {
				return err
			}
			bi.gitAttrs = append(bi.gitAttrs, attrs...)
		}
		switch ignored := gitignore.NewMatcher(ignorePatterns).Match(pathSegs, d.IsDir()); {
		case ignored && d.IsDir():
			return fs.SkipDir // not bundling anything in this dir
		case ignored:
			return nil
		case d.IsDir():
			return nil
		}

		switch shouldInclude, err := bi.shouldInclude(p); {
		case err != nil:
			return err
		case shouldInclude:
			logging.Debugf(ctx, "will bundle file %q in repo %q", p, repo.Name())
			fp := filepath.FromSlash(p)
			destRel := filepath.Join(repo.Name(), fp)
			if destDir := filepath.Dir(destRel); !createdDir.Has(destDir) {
				if err := destRoot.MkdirAll(destDir, 0755); err != nil {
					return fmt.Errorf("failed to create dir: %w", err)
				}
				createdDir.Add(destDir)
			}
			ci := copyItem{
				srcRoot:  repo.Root,
				srcRel:   fp,
				destRoot: destRoot,
				destRel:  destRel,
			}
			select {
			case copyCh <- ci:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
}

func readIgnoreFile(srcRoot *os.Root, file string, pathPrefix []string) ([]gitignore.Pattern, error) {
	f, err := srcRoot.Open(file)
	switch {
	case errors.Is(err, fs.ErrNotExist): // okay
		return nil, nil
	case err != nil:
		return nil, err
	}
	defer f.Close()
	var ret []gitignore.Pattern
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		if s := scanner.Text(); !strings.HasPrefix(s, "#") && len(strings.TrimSpace(s)) > 0 {
			ret = append(ret, gitignore.ParsePattern(s, pathPrefix))
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return ret, nil
}

const recipesAttrName = "recipes"

func readAttrFile(srcRoot *os.Root, file string, pathPrefix []string) ([]gitattributes.MatchAttribute, error) {
	f, err := srcRoot.Open(file)
	switch {
	case errors.Is(err, fs.ErrNotExist): // okay
		return nil, nil
	case err != nil:
		return nil, err
	}
	defer f.Close()
	gitAttrs, err := gitattributes.ReadAttributes(f, pathPrefix, true)
	if err != nil {
		return nil, err
	}
	// only keep gitattributes for recipe.
	var ret []gitattributes.MatchAttribute
	for _, ma := range gitAttrs {
		for _, attr := range ma.Attributes {
			if attr.Name() == recipesAttrName {
				ret = append(ret, ma)
			}
		}
	}
	return ret, nil
}

// exportProtos sends all the proto files to copy to copyCh.
func exportProtos(ctx context.Context, protosRoot, destRoot *os.Root, copyCh chan<- copyItem) error {
	createdDir := stringset.New(20)
	return fs.WalkDir(protosRoot.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case ctx.Err() != nil:
			return ctx.Err() // stop walking if the context is cancelled.
		case d.IsDir():
		case path.Ext(p) == ".pyc":
		default:
			fp := filepath.FromSlash(p)
			destRel := filepath.Join("_pb3", "PB", fp)
			if dir := filepath.Dir(destRel); !createdDir.Has(dir) {
				if err := destRoot.MkdirAll(dir, 0755); err != nil {
					return fmt.Errorf("failed to create dir: %w", err)
				}
				createdDir.Add(dir)
			}
			ci := copyItem{
				srcRoot:  protosRoot,
				srcRel:   fp,
				destRoot: destRoot,
				destRel:  destRel,
			}
			select {
			case copyCh <- ci:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
}

var shellScriptTemplate = template.Must(template.New("shell").
	Funcs(template.FuncMap{
		"toSlash": filepath.ToSlash,
	}).
	Parse(`#!/usr/bin/env bash
export PYTHONPATH=${BASH_SOURCE[0]%/*}/recipe_engine
exec vpython3 -u ${BASH_SOURCE[0]%/*}/recipe_engine/recipe_engine/main.py \
 --package ${BASH_SOURCE[0]%/*}/{{.MainRepo.Name}}/{{toSlash .MainRepo.CfgPathRel}} \
 --proto-override ${BASH_SOURCE[0]%/*}/_pb3 \{{range .DepRepos}}
 -O {{.Name}}=${BASH_SOURCE[0]%/*}/{{.Name}} \{{end}}
 {{.Command}}
`))

var batScriptTemplate = template.Must(template.New("bat").
	Funcs(template.FuncMap{
		"toBackwardSlash": func(path string) string {
			return strings.ReplaceAll(path, string(filepath.Separator), `\`)
		},
	}).
	Parse(`@echo off
set PYTHONPATH="%~dp0\recipe_engine"
call vpython3.bat -u "%~dp0\recipe_engine\recipe_engine\main.py" ^
 --package "%~dp0\{{.MainRepo.Name}}\{{toBackwardSlash .MainRepo.CfgPathRel}}" ^
 --proto-override "%~dp0\_pb3" ^{{range .DepRepos}}
 -O {{.Name}}=%~dp0\{{.Name}} ^{{end}}
 {{.Command}}
`))

// prepareScripts creates entrypoint scripts for various platforms.
func prepareScripts(main *Repo, deps []*Repo, destRoot *os.Root) error {
	type Script struct {
		Name     string
		tmpl     *template.Template
		Command  string
		MainRepo *Repo
		DepRepos []*Repo
		perm     fs.FileMode
	}
	for _, script := range []Script{
		{"recipes", shellScriptTemplate, `"$@"`, main, deps, 0744},
		{"recipes.bat", batScriptTemplate, `%*`, main, deps, 0644},
		{"luciexe", shellScriptTemplate, `luciexe "$@"`, main, deps, 0744},
		{"luciexe.bat", batScriptTemplate, `luciexe %*`, main, deps, 0644},
	} {
		f, err := destRoot.OpenFile(script.Name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, script.perm)
		if err != nil {
			return fmt.Errorf("failed to create script %q: %w", script.Name, err)
		}
		execErr := script.tmpl.Execute(f, script)
		closeErr := f.Close()
		if execErr != nil {
			return fmt.Errorf("failed to write script %q: %w", script.Name, execErr)
		}
		if closeErr != nil {
			return fmt.Errorf("failed to close script %q: %w", script.Name, closeErr)
		}
	}
	return nil
}

// bundleInclusion helps decide whether a file in recipe should be included in
// in the final bundle.
type bundleInclusion struct {
	gitAttrs []gitattributes.MatchAttribute
	cfgPath  string
	patterns []string
}

func mkBundleInclusion(repo *Repo) *bundleInclusion {
	recipeRootPath := repo.RecipesRootPathRel()
	return &bundleInclusion{
		cfgPath: filepath.ToSlash(repo.CfgPathRel()),
		patterns: []string{
			// all the recipes stuff
			path.Join(recipeRootPath, "recipes", "**", "*"),
			// all the recipe_modules stuff
			path.Join(recipeRootPath, "recipe_modules", "**", "*"),
			// all the protos in recipe_proto
			path.Join(recipeRootPath, "recipe_proto", "**", "*.proto"),
		},
	}
}

// p is expected to be slash path.
func (bi *bundleInclusion) shouldInclude(p string) (bool, error) {
	// exclude all the json expectations
	if path.Ext(p) == ".json" && strings.HasSuffix(path.Dir(p), ".expected") {
		return false, nil
	}
	if p == bi.cfgPath {
		return true, nil // always keep recipes.cfg
	}
	match, _ := gitattributes.NewMatcher(bi.gitAttrs).Match(strings.Split(p, "/"), []string{recipesAttrName})
	switch attr, ok := match[recipesAttrName]; {
	case !ok:
	case attr.IsSet():
		return true, nil
	case attr.IsUnset():
		return false, nil
	}

	for _, pat := range bi.patterns {
		switch matched, err := doublestar.Match(pat, p); {
		case err != nil:
			return false, err
		case matched:
			return true, nil
		}
	}
	return false, nil
}
