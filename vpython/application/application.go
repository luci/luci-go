// Copyright 2022 The LUCI Authors.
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

// Package application contains the base framework to build `vpython` binaries
// for different python versions or bundles.
package application

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"go.chromium.org/luci/cipd/client/cipd"
	"go.chromium.org/luci/cipkg/base/actions"
	"go.chromium.org/luci/cipkg/base/generators"
	"go.chromium.org/luci/cipkg/base/workflow"
	"go.chromium.org/luci/cipkg/core"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/logging/gologger"
	"go.chromium.org/luci/common/system/environ"
	"go.chromium.org/luci/common/system/filesystem"

	vpythonAPI "go.chromium.org/luci/vpython/api/vpython"
	"go.chromium.org/luci/vpython/common"
	"go.chromium.org/luci/vpython/python"
	"go.chromium.org/luci/vpython/spec"
	"go.chromium.org/luci/vpython/standard"
)

const (
	// VirtualEnvRootENV is an environment variable that, if set, will be used
	// as the default VirtualEnv root.
	//
	// This value overrides the default (~/.vpython-root), but can be overridden
	// by the "-vpython-root" flag.
	//
	// Like "-vpython-root", if this value is present but empty, a tempdir will be
	// used for the VirtualEnv root.
	VirtualEnvRootENV = "VPYTHON_VIRTUALENV_ROOT"

	// DefaultSpecENV is an environment variable that, if set, will be used as the
	// default VirtualEnv spec file if none is provided or found through probing.
	DefaultSpecENV = "VPYTHON_DEFAULT_SPEC"

	// LogTraceENV is an environment variable that, if set, will set the default
	// log level to Debug.
	//
	// This is useful when debugging scripts that invoke "vpython" internally,
	// where adding the "-vpython-log-level" flag is not straightforward. The
	// flag is preferred when possible.
	LogTraceENV = "VPYTHON_LOG_TRACE"

	// BypassENV is an environment variable that is used to detect if we shouldn't
	// do any vpython stuff at all, but should instead directly invoke the next
	// `python` on PATH.
	BypassENV = "VPYTHON_BYPASS"

	// InterpreterENV is an environment variable that override the default
	// searching behaviour for the bundled interpreter. It should only be used
	// for testing and debugging purpose.
	InterpreterENV = "VPYTHON_INTERPRETER"

	// BypassSentinel must be the BypassENV value (verbatim) in order to trigger
	// vpython bypass.
	BypassSentinel = "manually managed python not supported by chrome operations"
)

// defaultVpythonRoot stores the active VpythonRoot directory configured by
// Application.ParseArgs so package-level lockfile compilation and spec upgrade
// helpers can materialize on-demand CIPD tools into the same cipkg store.
var defaultVpythonRoot atomic.Value

// Application contains the basic configuration for the application framework.
type Application struct {
	// PruneThreshold, if > 0, is the maximum age of a VirtualEnv before it
	// becomes candidate for pruning. If <= 0, no pruning will be performed.
	PruneThreshold time.Duration

	// MaxPrunesPerSweep, if > 0, is the maximum number of VirtualEnv that should
	// be pruned passively. If <= 0, no limit will be applied.
	MaxPrunesPerSweep int

	// Bypass, if true, instructs vpython to completely bypass VirtualEnv
	// bootstrapping and execute with the local system interpreter.
	Bypass bool

	// LocalVenv, if true, instructs vpython to create a local .venv symlink in the project directory.
	LocalVenv bool

	// KeepLegacySpec, if true, preserves legacy spec files (.vpython / .vpython3) after successful upgrade conversion.
	KeepLegacySpec bool

	// Loglevel is used to configure the default logger set in the context.
	LogLevel logging.Level

	// Help, if true, displays the usage from both vpython and python
	Help  bool
	Usage string

	// Path to environment specification file to load. Default probes for one.
	SpecPath string

	// Path to default specification file to load if no specification is found.
	DefaultSpecPath string

	// Pattern of default specification file. If empty, uses .vpython3.
	DefaultSpecPattern string

	// Path to virtual environment root directory.
	// If explicitly set to empty string, a temporary directory will be used and
	// cleaned up on completion.
	VpythonRoot string

	// Path to cipd cache directory.
	CIPDCacheDir string

	// Tool mode, if it's not empty, vpython will execute the tool instead of
	// python.
	ToolMode string

	// WorkDir is the Python working directory. If empty, the current working
	// directory will be used.
	WorkDir string

	// InterpreterPath is the path to the python interpreter cipd package. If
	// empty, uses the bundled python from paths relative to the vpython binary.
	InterpreterPath string

	Environments []string
	Arguments    []string

	// ToolArgs holds the raw remainder arguments when running in ToolMode.
	ToolArgs []string

	VpythonSpec       *vpythonAPI.Spec
	PythonCommandLine *python.CommandLine
	PythonExecutable  string

	// RuntimePins configures the default CPython, uv, and virtualenv CIPD pins
	// used by Application.SyncLockfile and Application.UpgradeSpecs. If nil,
	// legacy hardcoded defaults in standard and application are used.
	RuntimePins *standard.RuntimePins

	// Testing mock functions.
	// os.UserCacheDir
	userCacheDir func() (string, error)
	// os.Getuid
	getuid func() int
	// close() is usually unnecessary since resources will be released after
	// process exited. However we need to release them manually in the tests.
	close func()
}

// Initialize logger first to make it available for all steps after.
func (a *Application) Initialize(ctx context.Context) context.Context {
	a.LogLevel = logging.Error
	if os.Getenv(LogTraceENV) != "" {
		a.LogLevel = logging.Debug
	}
	a.close = func() {}
	a.userCacheDir = os.UserCacheDir
	a.getuid = os.Getuid

	ctx = gologger.StdConfig.Use(ctx)
	return logging.SetLevel(ctx, a.LogLevel)
}

// SetLogLevel sets log level to the provided context.
func (a *Application) SetLogLevel(ctx context.Context) context.Context {
	return logging.SetLevel(ctx, a.LogLevel)
}

// ParseEnvs parses arguments from environment variables.
func (a *Application) ParseEnvs(ctx context.Context) (err error) {
	e := environ.New(a.Environments)

	// Determine our VirtualEnv base directory.
	if v, ok := e.Lookup(VirtualEnvRootENV); ok {
		a.VpythonRoot = v
	} else if a.VpythonRoot == "" {
		cdir, err := a.userCacheDir()
		if err != nil {
			logging.Infof(ctx, "failed to get user cache dir: %s", err)
		} else {
			// crbug.com/325535679: Append uid suffix for mitigation of mismatched
			// HOME environment variable.
			uid := a.getuid()
			if uid == -1 {
				uid = 0
			}
			a.VpythonRoot = filepath.Join(cdir, fmt.Sprintf("vpython-root.%d", uid))
		}
	}

	// Get default spec path
	a.DefaultSpecPath = e.Get(DefaultSpecENV)

	// Get interpreter path
	if p := e.Get(InterpreterENV); p != "" {
		p, err = filepath.Abs(p)
		if err != nil {
			return err
		}
		a.InterpreterPath = p
	}

	// Check if it's in bypass mode
	if e.Get(BypassENV) == BypassSentinel {
		a.Bypass = true
	}

	// Get CIPD cache directory
	a.CIPDCacheDir = e.Get(cipd.EnvCacheDir)

	return nil
}

// ParseArgs parses arguments from command line.
func (a *Application) ParseArgs(ctx context.Context) (err error) {
	var fs flag.FlagSet
	fs.BoolVar(&a.Help, "help", a.Help,
		"Display help for 'vpython' top-level arguments.")
	fs.BoolVar(&a.Help, "h", a.Help,
		"Display help for 'vpython' top-level arguments (same as -help).")

	fs.StringVar(&a.VpythonRoot, "vpython-root", a.VpythonRoot,
		"Path to virtual environment root directory. "+
			"If explicitly set to empty string, a temporary directory will be used and cleaned up "+
			"on completion.")
	fs.StringVar(&a.SpecPath, "vpython-spec", a.SpecPath,
		"Path to environment specification file to load. Default probes for one.")
	fs.StringVar(&a.ToolMode, "vpython-tool", a.ToolMode,
		"Tools for vpython command:\n"+
			"install: installs the configured virtual environment.\n"+
			"verify: verifies that a spec and its wheels are valid.\n"+
			"upgrade: converts legacy specs to standard vpython.toml / PEP 723 shebangs.")

	fs.Var(&a.LogLevel, "vpython-log-level",
		"The logging level. Valid options are: debug, info, warning, error.")

	fs.BoolVar(&a.LocalVenv, "vpython-local-venv", a.LocalVenv,
		"Create a local .venv symlink in the project directory (does nothing on Windows).")

	fs.BoolVar(&a.KeepLegacySpec, "vpython-keep-legacy", a.KeepLegacySpec,
		"Keep legacy spec files (.vpython / .vpython3) after successful upgrade conversion.")

	vpythonArgs, pythonArgs, err := extractFlagsForSet("vpython-", a.Arguments, &fs)
	if err != nil {
		return errors.Fmt("failed to extract flags: %w", err)
	}
	if err := fs.Parse(vpythonArgs); err != nil {
		return errors.Fmt("failed to parse flags: %w", err)
	}

	if a.VpythonRoot == "" {
		// Using temporary directory is only for a last resort and shouldn't be
		// considered as part of the normal workflow.
		// We won't be able to cleanup this temporary directory after execve.
		logging.Warningf(ctx, "fallback to temporary directory for vpython root")
		if uid := a.getuid(); uid != -1 {
			// This is a workaround to prevent vpython consuming all disk storage.
			// It's much easier to (unintentionally or intentionally) eliminate HOME
			// from environment which causing UserCacheDir() returns error on Linux.
			// By using a temp directory with a fixed name, at least root directories
			// won't blow up.
			a.VpythonRoot = filepath.Join(os.TempDir(), fmt.Sprintf("vpython-root_%d", uid))
		} else if a.VpythonRoot, err = os.MkdirTemp("", "vpython"); err != nil {
			return errors.Fmt("failed to create temporary vpython root: %w", err)
		}
	}
	if a.VpythonRoot, err = filepath.Abs(a.VpythonRoot); err != nil {
		return errors.Fmt("failed to get absolute vpython root path: %w", err)
	}
	defaultVpythonRoot.Store(a.VpythonRoot)

	// Set CIPD CacheDIR
	if a.CIPDCacheDir == "" {
		a.CIPDCacheDir = filepath.Join(a.VpythonRoot, "cipd")
	}
	if err := os.Setenv(cipd.EnvCacheDir, a.CIPDCacheDir); err != nil {
		return errors.Fmt("failed to set %s: %w", cipd.EnvCacheDir, err)
	}

	if a.ToolMode == "upgrade" {
		a.ToolArgs = pythonArgs
		return nil
	}

	if a.PythonCommandLine, err = python.ParseCommandLine(pythonArgs); err != nil {
		return errors.Fmt("failed to parse python commandline: %w", err)
	}

	if a.Help {
		var usage strings.Builder
		fmt.Fprintln(&usage, "Usage of vpython:")
		fs.SetOutput(&usage)
		fs.PrintDefaults()
		a.Usage = usage.String()

		a.PythonCommandLine = &python.CommandLine{
			Target: python.NoTarget{},
		}
		a.PythonCommandLine.AddSingleFlag("h")
	}
	return nil
}

// LoadSpec searches and load vpython spec from path or script.
func (a *Application) LoadSpec(ctx context.Context) error {
	// default spec
	if a.VpythonSpec == nil {
		a.VpythonSpec = &vpythonAPI.Spec{}
	}

	if a.SpecPath != "" {
		var sp vpythonAPI.Spec
		if err := spec.Load(a.SpecPath, &sp); err != nil {
			return err
		}
		a.VpythonSpec = sp.Clone()
		return nil
	}

	if a.DefaultSpecPath != "" {
		a.VpythonSpec = &vpythonAPI.Spec{}
		if err := spec.Load(a.DefaultSpecPath, a.VpythonSpec); err != nil {
			return errors.Fmt("failed to load default spec: %#v: %w", a.DefaultSpecPath, err)
		}
	}

	specPattern := a.DefaultSpecPattern
	if specPattern == "" {
		specPattern = ".vpython3"
	}

	specLoader := &spec.Loader{
		CommonFilesystemBarriers: []string{
			".gclient",
		},
		CommonSpecNames: []string{
			specPattern,
		},
		PartnerSuffix: specPattern,
	}

	workDir := a.WorkDir
	if workDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return errors.Fmt("failed to get working directory: %w", err)
		}
		workDir = wd
	}
	if err := filesystem.AbsPath(&workDir); err != nil {
		return errors.Fmt("failed to resolve absolute path of WorkDir: %w", err)
	}

	if spec, err := spec.ResolveSpec(ctx, specLoader, a.PythonCommandLine.Target, workDir); err != nil {
		return err
	} else if spec != nil {
		a.VpythonSpec = spec.Clone()
	}
	return nil
}

// BuildVENV builds the derivation for the venv and updates applications'
// PythonExecutable to the python binary in the venv.
// This is a legacy backward-compatible wrapper. Use BuildVENVWithPackage instead.
func (a *Application) BuildVENV(ctx context.Context, ap *actions.ActionProcessor, venv generators.Generator) error {
	_, err := a.BuildVENVWithPackage(ctx, ap, venv)
	return err
}

// buildPackage constructs and executes a cipkg derivation for gen inside
// filepath.Join(vpythonRoot, "store"), initializing default ActionProcessor and
// PackageExecutor instances when ap or pe are nil.
func buildPackage(ctx context.Context, vpythonRoot string, ap *actions.ActionProcessor, pe *workflow.PackageExecutor, gen generators.Generator) (actions.Package, *workflow.LocalPackageManager, error) {
	pm, err := workflow.NewLocalPackageManager(filepath.Join(vpythonRoot, "store"))
	if err != nil {
		return actions.Package{}, nil, errors.Fmt("failed to load storage: %w", err)
	}

	curPlat := generators.CurrentPlatform()
	plats := generators.Platforms{
		Build:  curPlat,
		Host:   curPlat,
		Target: curPlat,
	}
	if ap == nil {
		ap = actions.NewActionProcessor()
	}
	if pe == nil {
		pe = workflow.NewPackageExecutor("", workflow.PackageExecutorConfig{})
	}
	b := workflow.NewBuilder(plats, pm, ap)
	pkg, err := b.Build(ctx, pe, gen)
	if err != nil {
		return actions.Package{}, nil, errors.Fmt("failed to build package derivation: %w", err)
	}
	return pkg, pm, nil
}

// BuildVENVWithPackage builds the derivation for the venv, updates applications'
// PythonExecutable, and returns the full built actions.Package.
func (a *Application) BuildVENVWithPackage(ctx context.Context, ap *actions.ActionProcessor, venv generators.Generator) (actions.Package, error) {
	if a.CIPDCacheDir != "" {
		if err := os.Setenv(cipd.EnvCacheDir, a.CIPDCacheDir); err != nil {
			return actions.Package{}, errors.Fmt("failed to set %s: %w", cipd.EnvCacheDir, err)
		}
	}
	pe := workflow.NewPackageExecutor("", workflow.PackageExecutorConfig{
		ExecFn: func(ctx context.Context, cfg *workflow.ExecutionConfig, drv *core.Derivation) error {
			return workflow.Execute(ctx, cfg, python.WithPassthroughEnv(drv))
		},
		PostExecFn: func(ctx context.Context, pkg actions.Package, err error) error {
			if pkg.Derivation.Name == "python_venv" {
				// Surface bootstrap info (e.g. if we fetched from AR or fell back to CIPD).
				// During the build, stdout/stderr are captured by the package executor
				// to avoid race conditions, so we write to a file and read it here.
				if fb, readErr := os.ReadFile(filepath.Join(pkg.Handler.OutputDirectory(), ".vpython_bootstrap_info.txt")); readErr == nil {
					if s := strings.TrimSpace(string(fb)); s != "" {
						logging.Infof(ctx, "%s", s)
					}
				}
			}
			return err
		},
	})
	pkg, pm, err := buildPackage(ctx, a.VpythonRoot, ap, pe, venv)
	if err != nil {
		return actions.Package{}, err
	}
	workflow.MustIncRefRecursiveRuntime(pkg)
	a.close = func() {
		workflow.MustDecRefRecursiveRuntime(pkg)
	}

	// Prune used packages
	if a.PruneThreshold > 0 {
		pm.Prune(ctx, a.PruneThreshold, a.MaxPrunesPerSweep)
	}

	a.PythonExecutable = common.PythonVENV(pkg.Handler.OutputDirectory(), a.PythonExecutable)
	return pkg, nil
}

// ExecutePython executes the python with arguments. It uses execve on linux and
// simulates execve's behavior on windows.
func (a *Application) ExecutePython(ctx context.Context) error {
	if a.Bypass {
		var err error
		if a.PythonExecutable, err = exec.LookPath(a.PythonExecutable); err != nil {
			return errors.Fmt("failed to find python in path: %w", err)
		}
	}

	// The python and venv packages used here has been referenced after they are
	// built at the end BuildVENV(). workflow.LocalPackageManager uses fslock and
	// ensure CLOEXEC is cleared from fd so the the references can be kept after
	// execve.
	if err := cmdExec(ctx, a.GetExecCommand()); err != nil {
		return errors.Fmt("failed to execute python: %w", err)
	}
	return nil
}

// GetExecCommand returns the equivalent command when python is executed using
// ExecutePython.
func (a *Application) GetExecCommand() *exec.Cmd {
	env := environ.New(a.Environments)
	python.IsolateEnvironment(&env)

	// Prepend venv path in the path to make sure system python will not get
	// executed. Handle Windows case-insensitive environment keys.
	if a.PythonExecutable != "" {
		venvDir := filepath.Dir(a.PythonExecutable)
		var matchKey string
		var curPath string
		for k, v := range env.Map() {
			if strings.EqualFold(k, "PATH") {
				matchKey = k
				curPath = v
				break
			}
		}

		if matchKey != "" {
			env.Set(matchKey, strings.Join([]string{venvDir, curPath}, string(os.PathListSeparator)))
		} else {
			env.Set("PATH", venvDir)
		}
	}

	cl := a.PythonCommandLine.Clone()
	cl.AddSingleFlag("s")

	return &exec.Cmd{
		Path: a.PythonExecutable,
		Args: append([]string{a.PythonExecutable}, cl.BuildArgs()...),
		Env:  env.Sorted(),
		Dir:  a.WorkDir,
	}
}
