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

package application

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/system/environ"

	"go.chromium.org/luci/vpython/common"
	"go.chromium.org/luci/vpython/standard"
)

// SyncLockfile ensures the attached <specPath>.uv.lock file is synchronized
// with the spec source and exports the frozen dependencies to the runtime.
//
// Deprecated: Prefer (*Application).SyncLockfile with Application.RuntimePins.
func SyncLockfile(ctx context.Context, specPath, uvBin, pythonBin string, isBot bool, spec *standard.ProjectSpec) error {
	return syncLockfile(ctx, specPath, uvBin, pythonBin, isBot, spec, nil, loadDefaultVpythonRoot())
}

// SyncLockfile ensures the attached <specPath>.uv.lock file is synchronized
// with the spec source using a.RuntimePins and exports the frozen dependencies
// to the runtime.
func (a *Application) SyncLockfile(ctx context.Context, specPath, uvBin, pythonBin string, isBot bool, spec *standard.ProjectSpec) error {
	return syncLockfile(ctx, specPath, uvBin, pythonBin, isBot, spec, a.RuntimePins, a.VpythonRoot)
}

func syncLockfile(ctx context.Context, specPath, uvBin, pythonBin string, isBot bool, spec *standard.ProjectSpec, pins *standard.RuntimePins, vpythonRoot string) error {
	lockPath := specPath + ".uv.lock"

	_, err := os.Stat(specPath)
	if err != nil {
		return errors.Fmt("failed to stat spec source: %w", err)
	}

	if len(spec.Dependencies) == 0 {
		return nil
	}

	var missingDeps []string
	lockData, readErr := os.ReadFile(lockPath)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return readErr
	}

	// Fast synchronization check: ensure every package requested in the spec is
	// pinned in the lockfile to a version satisfying the spec's specifiers.
	locked := lockedVersions(lockData)
	for _, dep := range spec.Dependencies {
		baseName := extractBaseName(dep)
		versions, ok := locked[baseName]
		if !ok {
			missingDeps = append(missingDeps, baseName)
		} else if !lockSatisfies(requirementSpecifiers(dep), versions) {
			missingDeps = append(missingDeps, strings.TrimSpace(dep))
		}
	}

	if len(missingDeps) > 0 {
		reason := fmt.Sprintf("missing or out-of-sync dependencies: %s", strings.Join(missingDeps, ", "))

		if isBot {
			if readErr != nil && errors.Is(readErr, os.ErrNotExist) {
				return errors.Fmt("locked environment file %s is missing in project CWD! Bots must strictly execute locked dependencies.", filepath.Base(lockPath))
			}
			return errors.Fmt("locked environment file %s is out-of-sync with spec source in project CWD (%s). Developers must run 'vpython3' locally to synchronize and commit their lockfile changes.", filepath.Base(lockPath), reason)
		}

		var err error
		lockData, err = updateLockfile(ctx, specPath, lockPath, uvBin, pythonBin, spec, reason, pins, vpythonRoot)
		if err != nil {
			return err
		}
	}

	var frozenDeps []string
	scanner := bufio.NewScanner(bytes.NewReader(lockData))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") {
			continue
		}
		line = strings.TrimSuffix(line, "\\")
		line = strings.TrimSpace(line)
		if line != "" {
			frozenDeps = append(frozenDeps, line)
		}
	}

	spec.Dependencies = frozenDeps
	logging.Infof(ctx, "Successfully resolved %d frozen dependencies (with markers) from %s!", len(frozenDeps), filepath.Base(lockPath))
	return nil
}

// DefaultSupportedPythonVersions lists the CPython major.minor versions supported by vpython3.
var DefaultSupportedPythonVersions = []string{"3.8", "3.11", "3.14"}

// compileLockfile invokes `uv pip compile` to resolve universal dependencies
// bounded to the target Python version from spec.RequiresPython, and writes
// the resulting lockfile to lockPath.
func compileLockfile(ctx context.Context, specPath, lockPath, uvBin, pythonBin string, spec *standard.ProjectSpec, pins *standard.RuntimePins, vpythonRoot string) ([]byte, error) {
	defaultVer := standard.DefaultPythonVersion
	tracks := DefaultSupportedPythonVersions
	if pins != nil {
		defaultVer = pins.DefaultPythonTrack()
		tracks = pins.SupportedPythonTracks()
	}
	targetVer, err := standard.ResolveTargetVersion(spec.RequiresPython, defaultVer, tracks)
	if err != nil {
		return nil, errors.Fmt("failed to resolve compatible Python interpreter for constraint %q: %w", spec.RequiresPython, err)
	}
	if track, _, _, ok := standard.ParseChromiumBuildForTracks(targetVer, tracks); ok {
		targetVer = track
	}
	if uvBin == "" {
		if uvBin, err = resolveUpgradeUVBin(ctx, pins, vpythonRoot); err != nil {
			return nil, err
		}
	}
	if pythonBin == "" {
		pythonBin = resolveUpgradePythonBin(ctx, targetVer, pins, vpythonRoot)
	}

	// Create an isolated temporary project with [tool.uv] environments bounded to
	// targetVer. Without this, `uv pip compile --universal --python-version X.Y`
	// treats X.Y only as a lower bound (>=X.Y) with no upper bound, attempting to
	// resolve wheels for future Python versions (e.g., cp313, >=3.14) that may not
	// exist in the wheelhouse mirror.
	tmpProjDir, err := os.MkdirTemp("", "vpython-uv-proj-*")
	if err != nil {
		return nil, errors.Fmt("failed to create temporary uv project directory: %w", err)
	}
	defer os.RemoveAll(tmpProjDir)

	pyprojectContent := fmt.Sprintf(
		"[project]\nname = \"vpython-env\"\nversion = \"0.0.0\"\nrequires-python = \"==%s.*\"\n\n[tool.uv]\nenvironments = [\"python_version == '%s'\"]\n",
		targetVer, targetVer,
	)
	if err := os.WriteFile(filepath.Join(tmpProjDir, "pyproject.toml"), []byte(pyprojectContent), 0644); err != nil {
		return nil, errors.Fmt("failed to write temporary pyproject.toml: %w", err)
	}

	var reqs bytes.Buffer
	for _, dep := range spec.Dependencies {
		reqs.WriteString(dep)
		reqs.WriteByte('\n')
	}

	args := []string{
		"pip", "compile", "-",
		"--universal",
		"--generate-hashes",
		"--no-header",
		"--python-version", targetVer,
		"--project", tmpProjDir,
	}
	if pythonBin != "" {
		args = append(args, "--python", pythonBin)
	}
	cmdLock := exec.CommandContext(ctx, uvBin, args...)
	cmdLock.Dir = filepath.Dir(specPath)
	cmdLock.Stdin = &reqs

	arURL := os.Getenv(common.EnvVpythonArUrl)
	if arURL == "" {
		arURL = common.DefaultARURL
	}
	env := environ.System()
	env.Set("UV_PYTHON_DOWNLOADS", "never")
	env.Set("UV_NO_WORKSPACE", "1")
	// Ignore user, project, and system uv configuration files (e.g.
	// ~/.config/uv/uv.toml) so custom index-url or keyring settings on a
	// developer workstation do not leak into lockfile compilation.
	env.Set("UV_NO_CONFIG", "1")
	if pythonBin != "" {
		env.Set("UV_PYTHON", pythonBin)
	} else {
		env.Remove("UV_PYTHON")
	}
	if arURL != "" {
		env.Set("UV_DEFAULT_INDEX", arURL)
	}
	cmdLock.Env = env.Sorted()

	var stdout, stderr bytes.Buffer
	cmdLock.Stdout = &stdout
	cmdLock.Stderr = &stderr

	if err := cmdLock.Run(); err != nil {
		return nil, errors.Fmt("failed to compile lockfile %s: %s\nOutput:\n%s", filepath.Base(lockPath), err, stderr.String())
	}

	if err := os.WriteFile(lockPath, stdout.Bytes(), 0644); err != nil {
		return nil, errors.Fmt("failed to write lockfile %s: %w", filepath.Base(lockPath), err)
	}

	return stdout.Bytes(), nil
}

func updateLockfile(ctx context.Context, specPath, lockPath, uvBin, pythonBin string, spec *standard.ProjectSpec, reason string, pins *standard.RuntimePins, vpythonRoot string) ([]byte, error) {
	// Developer mode: synchronize the attached lockfile locally via stdin.
	logging.Infof(ctx, "%s is missing or out-of-sync (%s). Synchronizing via uv pip compile...", filepath.Base(lockPath), reason)

	lockData, err := compileLockfile(ctx, specPath, lockPath, uvBin, pythonBin, spec, pins, vpythonRoot)
	if err != nil {
		return nil, err
	}

	logging.Infof(ctx, "Successfully synchronized lockfile %s!", filepath.Base(lockPath))

	return lockData, nil
}

// extractBaseName extracts the base package name from a PEP 508 dependency string.
func extractBaseName(dep string) string {
	dep = strings.TrimSpace(dep)
	idx := strings.IndexAny(dep, " \t[(!=<>~;@")
	if idx != -1 {
		dep = dep[:idx]
	}
	return normalizeBaseName(dep)
}

// normalizeBaseName normalizes a Python package name for comparison.
func normalizeBaseName(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return r == '-' || r == '_' || r == '.'
	}), "-")
}

// requirementSpecifiers returns the comma-separated version specifiers of a
// PEP 508 dependency string, e.g. "==1.0,!=1.1" for "foo[bar] (==1.0, !=1.1)".
func requirementSpecifiers(dep string) string {
	dep, _, _ = strings.Cut(dep, ";")
	if strings.Contains(dep, "@") {
		return ""
	}
	idx := strings.IndexAny(dep, "!=<>~")
	if idx == -1 {
		return ""
	}
	return strings.TrimSpace(strings.TrimRight(dep[idx:], ") \t"))
}

// lockedVersions extracts the pinned versions of a `uv pip compile` lockfile,
// keyed by normalized package name.
func lockedVersions(lockData []byte) map[string][]string {
	locked := make(map[string][]string)
	for line := range strings.Lines(string(lockData)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "-") {
			continue
		}
		first, _, _ := strings.Cut(strings.Fields(line)[0], ";")
		first = strings.TrimSuffix(first, "\\")
		name := extractBaseName(first)
		if _, version, ok := strings.Cut(first, "=="); ok {
			locked[name] = append(locked[name], version)
		} else if _, ok := locked[name]; !ok {
			locked[name] = nil
		}
	}
	return locked
}

// lockSatisfies reports whether any locked version satisfies specifiers.
//
// vpython lockfiles are universal, so a package may be pinned once per
// environment marker branch; any matching pin counts. Specifiers or versions
// that cannot be evaluated are treated as satisfied so that unusual
// requirements never force a lockfile regeneration on their own.
func lockSatisfies(specifiers string, versions []string) bool {
	if specifiers == "" {
		return true
	}
	for _, version := range versions {
		ok, err := standard.RequirementSatisfied(specifiers, version)
		if err != nil || ok {
			return true
		}
	}
	return false
}
