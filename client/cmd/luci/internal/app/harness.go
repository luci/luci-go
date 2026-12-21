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

package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/maruel/subcommands"

	"go.chromium.org/luci/client/cmd/luci/base"
	"go.chromium.org/luci/common/cli"
)

// ExplicitFlags records which command-line flags were explicitly supplied by
// the caller, distinguishing explicit defaults (such as -limit=0) from omitted
// flags.
type ExplicitFlags map[string]bool

// CollectExplicitFlags inspects fs after parsing and returns the set of flags
// explicitly provided on the command line.
func CollectExplicitFlags(fs *flag.FlagSet) ExplicitFlags {
	if fs == nil {
		return nil
	}
	set := make(ExplicitFlags)
	fs.Visit(func(f *flag.Flag) {
		set[f.Name] = true
	})
	return set
}

// Has reports whether flag name was explicitly provided on the command line.
func (f ExplicitFlags) Has(name string) bool {
	return f[name]
}

// Any reports whether any of names was explicitly provided on the command line.
func (f ExplicitFlags) Any(names ...string) bool {
	for _, name := range names {
		if f[name] {
			return true
		}
	}
	return false
}

// ExitError wraps an error with a specific process exit code (such as 2 for
// usage errors).
type ExitError struct {
	Code int
	Err  error
}

// Error returns the underlying error message.
func (e *ExitError) Error() string {
	if e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

// Unwrap returns the wrapped error for errors.Is and errors.As.
func (e *ExitError) Unwrap() error {
	return e.Err
}

// ErrorAdvisor emits actionable follow-up guidance to errOut when a command
// returns a fatal error.
type ErrorAdvisor func(err error, errOut io.Writer)

// CommandConfig configures shared execution boilerplate for RunCommand.
//
// Hosts and Debug accept pointers to the command's flag-bound fields so
// trailing flags parsed by base.ParsePositionalTarget (for example,
// "luci verdict get I123 -debug -host=...") are visible when Session is built.
type CommandConfig struct {
	App          subcommands.Application
	Flags        *flag.FlagSet
	Auth         *base.AuthFlags
	Hosts        *HostConfig
	Args         []string
	Debug        *bool
	ParseTarget  bool
	ErrorAdvisor ErrorAdvisor
	// Session overrides default Session creation when non-nil (intended for unit tests).
	Session *Session
}

// CommandFunc executes a command using the prepared Session, optional
// positional target, and explicit flag set.
//
// Returning nil signals success (including enriched empty states written to
// s.Out) and exits with code 0. Returning a non-nil error routes the error and
// any ErrorAdvisor output strictly to s.Err (never polluting s.Out, even under
// -json) and exits non-zero.
type CommandFunc func(ctx context.Context, s *Session, target string, flags ExplicitFlags) error

// RunCommand executes fn with standardized help-flag handling, positional
// target parsing, explicit flag tracking, auth flag parsing, Session setup,
// and strict stdout/stderr error separation.
func RunCommand(cfg CommandConfig, fn CommandFunc) int {
	out, errOut := resolveStreams(cfg.App, cfg.Session)

	if base.HasHelpFlag(cfg.Args) {
		if cfg.Flags != nil {
			if cfg.Flags.Output() == os.Stderr {
				cfg.Flags.SetOutput(errOut)
			}
			if cfg.Flags.Usage != nil {
				cfg.Flags.Usage()
			} else {
				if name := cfg.Flags.Name(); name != "" {
					fmt.Fprintf(cfg.Flags.Output(), "Usage of %s:\n", name)
				}
				cfg.Flags.PrintDefaults()
			}
		}
		return 0
	}

	var target string
	if cfg.ParseTarget {
		var err error
		target, err = base.ParsePositionalTarget(cfg.Flags, cfg.Args)
		if err != nil {
			fmt.Fprintf(errOut, "Error: %v\n", err)
			return 2
		}
	} else if len(cfg.Args) > 0 {
		fmt.Fprintln(errOut, "Error: unexpected positional arguments")
		return 2
	}

	flags := CollectExplicitFlags(cfg.Flags)

	if cfg.Auth != nil && cfg.Auth.ParsedOpts == nil {
		if err := cfg.Auth.Parse(); err != nil {
			fmt.Fprintf(errOut, "Error: %v\n", err)
			return 1
		}
	}

	var hosts HostConfig
	if cfg.Hosts != nil {
		hosts = *cfg.Hosts
	}
	debug := cfg.Debug != nil && *cfg.Debug

	sess := cfg.Session
	if sess == nil {
		sess = NewSession(cfg.Auth, hosts, out, errOut)
		sess.Debug = debug
	} else {
		if sess.Out == nil {
			sess.Out = out
		}
		if sess.Err == nil {
			sess.Err = errOut
		}
		if sess.Cache == nil {
			sess.Cache = NewCache()
		}
		if debug {
			sess.Debug = true
		}
	}

	ctx := cli.GetContext(cfg.App, nil, nil)
	if err := fn(ctx, sess, target, flags); err != nil {
		code := 1
		var exitErr *ExitError
		if errors.As(err, &exitErr) && exitErr.Code != 0 {
			code = exitErr.Code
		}
		if msg := err.Error(); msg != "" {
			fmt.Fprintf(sess.Err, "Error: %s\n", msg)
		}
		if cfg.ErrorAdvisor != nil {
			cfg.ErrorAdvisor(err, sess.Err)
		}
		return code
	}
	return 0
}

func resolveStreams(a subcommands.Application, sess *Session) (out, errOut io.Writer) {
	if sess != nil {
		out = sess.Out
		errOut = sess.Err
	}
	if a != nil {
		if out == nil {
			out = a.GetOut()
		}
		if errOut == nil {
			errOut = a.GetErr()
		}
	}
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	return out, errOut
}
