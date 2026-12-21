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
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/maruel/subcommands"

	"go.chromium.org/luci/auth"
	"go.chromium.org/luci/client/cmd/luci/base"
	"go.chromium.org/luci/common/cli"
	gerritpb "go.chromium.org/luci/common/proto/gerrit"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"
)

type stubApp struct {
	*cli.Application
	out io.Writer
	err io.Writer
}

func (a *stubApp) GetOut() io.Writer { return a.out }
func (a *stubApp) GetErr() io.Writer { return a.err }

func newStubApp(t *testing.T, out, errOut io.Writer) subcommands.Application {
	t.Helper()
	ctx := t.Context()
	return &stubApp{
		Application: &cli.Application{
			Name: "luci",
			Context: func(context.Context) context.Context {
				return ctx
			},
		},
		out: out,
		err: errOut,
	}
}

func TestCacheSingleflightDeduplicatesConcurrentFetches(t *testing.T) {
	t.Parallel()

	cache := NewCache()
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})

	const workers = 8
	var wg sync.WaitGroup
	results := make([]string, workers)
	errs := make([]error, workers)

	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			wu, err := cache.WorkUnit(t.Context(), "rootInvocations/inv-1/workUnits/root", func(context.Context) (*rdbpb.WorkUnit, error) {
				if calls.Add(1) == 1 {
					close(started)
				}
				<-release
				return &rdbpb.WorkUnit{Name: "rootInvocations/inv-1/workUnits/root"}, nil
			})
			errs[idx] = err
			results[idx] = wu.GetName()
		}(i)
	}

	<-started
	close(release)
	wg.Wait()

	if got := calls.Load(); got != 1 {
		t.Errorf("concurrent Cache.WorkUnit calls = %d, want 1", got)
	}
	for i := range workers {
		if errs[i] != nil {
			t.Errorf("worker %d returned unexpected error: %v", i, errs[i])
		}
		if results[i] != "rootInvocations/inv-1/workUnits/root" {
			t.Errorf("worker %d got %q, want %q", i, results[i], "rootInvocations/inv-1/workUnits/root")
		}
	}

	// Subsequent call hits the warm cache without invoking fetch.
	wu, err := cache.WorkUnit(t.Context(), "rootInvocations/inv-1/workUnits/root", func(context.Context) (*rdbpb.WorkUnit, error) {
		calls.Add(1)
		return nil, errors.New("should not be called")
	})
	if err != nil {
		t.Fatalf("warm Cache.WorkUnit failed: %v", err)
	}
	if wu.GetName() != "rootInvocations/inv-1/workUnits/root" {
		t.Errorf("warm Cache.WorkUnit = %q, want %q", wu.GetName(), "rootInvocations/inv-1/workUnits/root")
	}
	if got := calls.Load(); got != 1 {
		t.Errorf("total fetch calls after warm hit = %d, want 1", got)
	}
}

func TestCacheDoesNotCacheErrors(t *testing.T) {
	t.Parallel()

	cache := NewCache()
	wantErr := errors.New("transient unavailable")

	if _, err := cache.RootInvocation(t.Context(), "rootInvocations/inv-1", func(context.Context) (*rdbpb.RootInvocation, error) {
		return nil, wantErr
	}); !errors.Is(err, wantErr) {
		t.Fatalf("first Cache.RootInvocation err = %v, want %v", err, wantErr)
	}

	inv, err := cache.RootInvocation(t.Context(), "rootInvocations/inv-1", func(context.Context) (*rdbpb.RootInvocation, error) {
		return &rdbpb.RootInvocation{Name: "rootInvocations/inv-1"}, nil
	})
	if err != nil {
		t.Fatalf("retry Cache.RootInvocation failed: %v", err)
	}
	if inv.GetName() != "rootInvocations/inv-1" {
		t.Errorf("retry Cache.RootInvocation = %q, want %q", inv.GetName(), "rootInvocations/inv-1")
	}
}

func TestCachePutAncestorsPopulatesWorkUnits(t *testing.T) {
	t.Parallel()

	cache := NewCache()
	ancestors := []*rdbpb.WorkUnit{
		nil,
		{Name: "rootInvocations/inv-1/workUnits/parent"},
		{Name: "rootInvocations/inv-1/workUnits/root"},
	}
	cache.PutAncestors("rootInvocations/inv-1/workUnits/child", ancestors)

	gotAnc, err := cache.Ancestors(t.Context(), "rootInvocations/inv-1/workUnits/child", func(context.Context) ([]*rdbpb.WorkUnit, error) {
		return nil, errors.New("unexpected fetch")
	})
	if err != nil {
		t.Fatalf("Cache.Ancestors failed: %v", err)
	}
	if len(gotAnc) != 3 {
		t.Fatalf("len(Cache.Ancestors) = %d, want 3", len(gotAnc))
	}

	gotParent, err := cache.WorkUnit(t.Context(), "rootInvocations/inv-1/workUnits/parent", func(context.Context) (*rdbpb.WorkUnit, error) {
		return nil, errors.New("unexpected fetch")
	})
	if err != nil {
		t.Fatalf("Cache.WorkUnit(parent) failed: %v", err)
	}
	if gotParent.GetName() != "rootInvocations/inv-1/workUnits/parent" {
		t.Errorf("Cache.WorkUnit(parent) = %q, want %q", gotParent.GetName(), "rootInvocations/inv-1/workUnits/parent")
	}
}

func TestCacheSchemeAndLegacyInvocation(t *testing.T) {
	t.Parallel()

	cache := NewCache()
	cache.PutScheme("schemes/junit", &rdbpb.Scheme{Id: "junit"})
	cache.PutLegacyInvocation("invocations/build-123", &rdbpb.Invocation{Name: "invocations/build-123"})

	sc, err := cache.Scheme(t.Context(), "schemes/junit", func(context.Context) (*rdbpb.Scheme, error) {
		return nil, errors.New("unexpected fetch")
	})
	if err != nil || sc.GetId() != "junit" {
		t.Errorf("Cache.Scheme = (%q, %v), want (%q, nil)", sc.GetId(), err, "junit")
	}

	inv, err := cache.LegacyInvocation(t.Context(), "invocations/build-123", func(context.Context) (*rdbpb.Invocation, error) {
		return nil, errors.New("unexpected fetch")
	})
	if err != nil || inv.GetName() != "invocations/build-123" {
		t.Errorf("Cache.LegacyInvocation = (%q, %v), want (%q, nil)", inv.GetName(), err, "invocations/build-123")
	}
}

func TestSessionInjectedClientsAndTrace(t *testing.T) {
	t.Parallel()

	var out, errOut bytes.Buffer
	sess := NewSession(nil, HostConfig{}, &out, &errOut)

	httpClient := &http.Client{}
	antsClient := &http.Client{}
	var fakeRDB rdbpb.ResultDBClient = struct{ rdbpb.ResultDBClient }{}
	var fakeGerrit gerritpb.GerritClient = struct{ gerritpb.GerritClient }{}

	sess.SetHTTP(httpClient)
	sess.SetAntsHTTP(antsClient)
	sess.SetResultDB(fakeRDB)
	sess.SetGerrit("chromium-review.googlesource.com", fakeGerrit)

	gotHTTP, err := sess.HTTP(t.Context())
	if err != nil || gotHTTP != httpClient {
		t.Errorf("Session.HTTP() = (%p, %v), want (%p, nil)", gotHTTP, err, httpClient)
	}
	gotAnts, err := sess.AntsHTTP(t.Context())
	if err != nil || gotAnts != antsClient {
		t.Errorf("Session.AntsHTTP() = (%p, %v), want (%p, nil)", gotAnts, err, antsClient)
	}
	gotRDB, err := sess.ResultDB(t.Context())
	if err != nil || gotRDB != fakeRDB {
		t.Errorf("Session.ResultDB() = (%v, %v), want injected fake", gotRDB, err)
	}
	gotGerrit, err := sess.Gerrit(t.Context(), "chromium-review.googlesource.com")
	if err != nil || gotGerrit != fakeGerrit {
		t.Errorf("Session.Gerrit() = (%v, %v), want injected fake", gotGerrit, err)
	}

	// Tracef is silent when Debug is false and writes to Err when Debug is true.
	sess.Tracef("[rules] hidden")
	if errOut.Len() != 0 {
		t.Errorf("Session.Tracef with Debug=false wrote %q, want empty", errOut.String())
	}
	sess.Debug = true
	sess.Tracef("[rules] wave 1: matched=[test]")
	if got := errOut.String(); got != "[rules] wave 1: matched=[test]\n" {
		t.Errorf("Session.Tracef with Debug=true wrote %q, want %q", got, "[rules] wave 1: matched=[test]\n")
	}
	if out.Len() != 0 {
		t.Errorf("Session.Tracef polluted stdout with %q", out.String())
	}
}

func TestCollectExplicitFlags(t *testing.T) {
	t.Parallel()

	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	var limit int
	var all bool
	fs.IntVar(&limit, "limit", 0, "limit")
	fs.BoolVar(&all, "all", false, "all")

	// Passing -limit=0 explicitly sets "limit" even though 0 is the default value.
	if err := fs.Parse([]string{"-limit=0"}); err != nil {
		t.Fatalf("fs.Parse failed: %v", err)
	}
	got := CollectExplicitFlags(fs)
	if !got.Has("limit") {
		t.Errorf("ExplicitFlags.Has(\"limit\") = false, want true")
	}
	if got.Has("all") {
		t.Errorf("ExplicitFlags.Has(\"all\") = true, want false")
	}
	if !got.Any("all", "limit") {
		t.Errorf("ExplicitFlags.Any(\"all\", \"limit\") = false, want true")
	}
}

func TestRunCommandTargetParsingAndEnrichedSuccess(t *testing.T) {
	t.Parallel()

	var out, errOut bytes.Buffer
	fs := flag.NewFlagSet("verdict-list", flag.ContinueOnError)
	var limit int
	fs.IntVar(&limit, "limit", 50, "max verdicts")

	var gotTarget string
	var gotExplicit bool
	code := RunCommand(CommandConfig{
		App:         newStubApp(t, &out, &errOut),
		Flags:       fs,
		Args:        []string{"I14600010609614895", "-limit=10"},
		ParseTarget: true,
	}, func(_ context.Context, s *Session, target string, flags ExplicitFlags) error {
		gotTarget = target
		gotExplicit = flags.Has("limit")
		fmt.Fprintln(s.Out, "Notice: 0 verdicts found")
		return nil
	})

	if code != 0 {
		t.Errorf("RunCommand() exit code = %d, want 0 (stderr=%q)", code, errOut.String())
	}
	if gotTarget != "I14600010609614895" {
		t.Errorf("RunCommand() target = %q, want %q", gotTarget, "I14600010609614895")
	}
	if !gotExplicit || limit != 10 {
		t.Errorf("RunCommand() limit = (%d, explicit=%v), want (10, true)", limit, gotExplicit)
	}
	if diff := cmp.Diff("Notice: 0 verdicts found\n", out.String()); diff != "" {
		t.Errorf("RunCommand() stdout diff (-want +got):\n%s", diff)
	}
	if errOut.Len() != 0 {
		t.Errorf("RunCommand() stderr = %q, want empty", errOut.String())
	}
}

func TestRunCommandFatalErrorIsolatesStdoutAndInvokesAdvisor(t *testing.T) {
	t.Parallel()

	var out, errOut bytes.Buffer
	sentinel := errors.New("permission denied")

	code := RunCommand(CommandConfig{
		App: newStubApp(t, &out, &errOut),
		ErrorAdvisor: func(err error, w io.Writer) {
			if errors.Is(err, sentinel) {
				fmt.Fprintln(w, "Hint: check MDB group membership")
			}
		},
	}, func(_ context.Context, _ *Session, _ string, _ ExplicitFlags) error {
		return &ExitError{Code: 2, Err: sentinel}
	})

	if code != 2 {
		t.Errorf("RunCommand() exit code = %d, want 2", code)
	}
	if out.Len() != 0 {
		t.Errorf("RunCommand() fatal error polluted stdout with %q", out.String())
	}
	if !strings.Contains(errOut.String(), "Error: permission denied") {
		t.Errorf("RunCommand() stderr = %q, want error line", errOut.String())
	}
	if !strings.Contains(errOut.String(), "Hint: check MDB group membership") {
		t.Errorf("RunCommand() stderr = %q, want advisor hint", errOut.String())
	}
}

func TestCacheAncestorsFetchPopulatesWorkUnits(t *testing.T) {
	t.Parallel()

	cache := NewCache()
	_, err := cache.Ancestors(t.Context(), "rootInvocations/inv-1/workUnits/child", func(context.Context) ([]*rdbpb.WorkUnit, error) {
		return []*rdbpb.WorkUnit{
			{Name: "rootInvocations/inv-1/workUnits/parent"},
			{Name: "rootInvocations/inv-1/workUnits/root"},
		}, nil
	})
	if err != nil {
		t.Fatalf("Cache.Ancestors() failed: %v", err)
	}

	gotParent, err := cache.WorkUnit(t.Context(), "rootInvocations/inv-1/workUnits/parent", func(context.Context) (*rdbpb.WorkUnit, error) {
		return nil, errors.New("unexpected fetch after Ancestors()")
	})
	if err != nil {
		t.Fatalf("Cache.WorkUnit(parent) failed: %v", err)
	}
	if gotParent.GetName() != "rootInvocations/inv-1/workUnits/parent" {
		t.Errorf("Cache.WorkUnit(parent) = %q, want %q", gotParent.GetName(), "rootInvocations/inv-1/workUnits/parent")
	}
}

func TestRunCommandReadsTrailingHostAndDebugFlags(t *testing.T) {
	t.Parallel()

	var out, errOut bytes.Buffer
	fs := flag.NewFlagSet("verdict-get", flag.ContinueOnError)
	var hosts HostConfig
	var debug bool
	fs.StringVar(&hosts.ResultDB, "host", "", "ResultDB host")
	fs.BoolVar(&debug, "debug", false, "enable debug traces")

	var gotHost string
	var gotDebug bool
	code := RunCommand(CommandConfig{
		App:         newStubApp(t, &out, &errOut),
		Flags:       fs,
		Hosts:       &hosts,
		Debug:       &debug,
		Args:        []string{"I123", "-debug", "-host=staging.results.api.cr.dev"},
		ParseTarget: true,
	}, func(_ context.Context, s *Session, _ string, _ ExplicitFlags) error {
		gotHost = s.Hosts.ResultDB
		gotDebug = s.Debug
		s.Tracef("[rules] wave 1")
		return nil
	})

	if code != 0 {
		t.Fatalf("RunCommand() exit code = %d, want 0 (stderr=%q)", code, errOut.String())
	}
	if gotHost != "staging.results.api.cr.dev" {
		t.Errorf("Session.Hosts.ResultDB = %q, want %q", gotHost, "staging.results.api.cr.dev")
	}
	if !gotDebug {
		t.Errorf("Session.Debug = false, want true")
	}
	if !strings.Contains(errOut.String(), "[rules] wave 1") {
		t.Errorf("RunCommand() stderr = %q, want debug trace", errOut.String())
	}
}

func TestRunCommandRejectsUnexpectedArgsWhenParseTargetFalse(t *testing.T) {
	t.Parallel()

	var out, errOut bytes.Buffer
	called := false
	code := RunCommand(CommandConfig{
		App:         newStubApp(t, &out, &errOut),
		Args:        []string{"stray-arg"},
		ParseTarget: false,
	}, func(_ context.Context, _ *Session, _ string, _ ExplicitFlags) error {
		called = true
		return nil
	})

	if code != 2 {
		t.Errorf("RunCommand(ParseTarget=false, args) exit code = %d, want 2", code)
	}
	if called {
		t.Errorf("CommandFunc was called despite unexpected positional arguments")
	}
	if out.Len() != 0 {
		t.Errorf("RunCommand() stdout = %q, want empty", out.String())
	}
	if !strings.Contains(errOut.String(), "unexpected positional arguments") {
		t.Errorf("RunCommand() stderr = %q, want unexpected positional arguments error", errOut.String())
	}
}

func TestSessionAntsHTTPFailsFastWithoutParsedAuth(t *testing.T) {
	t.Parallel()

	if _, err := NewSession(nil, HostConfig{}, nil, nil).AntsHTTP(t.Context()); err == nil {
		t.Errorf("Session(Auth=nil).AntsHTTP() = nil error, want non-nil error")
	}
	if _, err := NewSession(base.NewAuthFlags(), HostConfig{}, nil, nil).AntsHTTP(t.Context()); err == nil {
		t.Errorf("Session(unparsed Auth).AntsHTTP() = nil error, want non-nil error")
	}
}

func TestSessionAntsBaseURLPrecedence(t *testing.T) {
	t.Setenv("ANTS_BASE_URL", "https://env.ants.example.com/")

	explicit := NewSession(nil, HostConfig{AntsBaseURL: "https://flag.ants.example.com/"}, nil, nil)
	if got := explicit.AntsBaseURL(); got != "https://flag.ants.example.com" {
		t.Errorf("AntsBaseURL() with explicit HostConfig = %q, want %q", got, "https://flag.ants.example.com")
	}

	fromEnv := NewSession(nil, HostConfig{}, nil, nil)
	if got := fromEnv.AntsBaseURL(); got != "https://env.ants.example.com" {
		t.Errorf("AntsBaseURL() with ANTS_BASE_URL set = %q, want %q", got, "https://env.ants.example.com")
	}

	t.Setenv("ANTS_BASE_URL", "")
	fromDefault := NewSession(nil, DefaultHostConfig(), nil, nil)
	if got := fromDefault.AntsBaseURL(); got != strings.TrimRight(base.DefaultAntsBaseURL, "/") {
		t.Errorf("AntsBaseURL() default = %q, want %q", got, strings.TrimRight(base.DefaultAntsBaseURL, "/"))
	}
}

func TestSessionSetHTTPSharedAcrossStandardPRPCClients(t *testing.T) {
	t.Parallel()

	sess := NewSession(nil, HostConfig{LogDog: "logs.chromium.org"}, nil, nil)
	sess.SetHTTP(&http.Client{})

	if rdb, err := sess.ResultDB(t.Context()); err != nil || rdb == nil {
		t.Errorf("Session.ResultDB() with SetHTTP = (%v, %v), want non-nil client", rdb, err)
	}
	if schemas, err := sess.Schemas(t.Context()); err != nil || schemas == nil {
		t.Errorf("Session.Schemas() with SetHTTP = (%v, %v), want non-nil client", schemas, err)
	}
	if builds, err := sess.Builds(t.Context()); err != nil || builds == nil {
		t.Errorf("Session.Builds() with SetHTTP = (%v, %v), want non-nil client", builds, err)
	}
	if analysis, err := sess.Analysis(t.Context()); err != nil || analysis == nil {
		t.Errorf("Session.Analysis() with SetHTTP = (%v, %v), want non-nil clients", analysis, err)
	}
	if notify, err := sess.Notify(t.Context()); err != nil || notify == nil {
		t.Errorf("Session.Notify() with SetHTTP = (%v, %v), want non-nil clients", notify, err)
	}
	if ld, err := sess.LogDog(t.Context(), ""); err != nil || ld == nil {
		t.Errorf("Session.LogDog() with SetHTTP = (%v, %v), want non-nil client", ld, err)
	}
}

func TestRunCommandHelpFlagPrintsUsageAndExitsZero(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		args        []string
		parseTarget bool
		customUsage bool
		nilFlags    bool
		wantStderr  string
	}{
		{
			name:        "default_usage_with_trailing_help_flag",
			args:        []string{"I123", "-h"},
			parseTarget: true,
			wantStderr:  "-limit",
		},
		{
			name:        "custom_usage_with_parse_target_false",
			args:        []string{"--help"},
			parseTarget: false,
			customUsage: true,
			wantStderr:  "custom command usage",
		},
		{
			name:        "nil_flagset_exits_zero",
			args:        []string{"-help"},
			parseTarget: false,
			nilFlags:    true,
			wantStderr:  "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var out, errOut bytes.Buffer
			var fs *flag.FlagSet
			if !tc.nilFlags {
				fs = flag.NewFlagSet("verdict-list", flag.ContinueOnError)
				fs.Int("limit", 50, "maximum verdicts to return")
				if tc.customUsage {
					fs.Usage = func() {
						fmt.Fprintln(fs.Output(), "custom command usage")
					}
				}
			}

			called := false
			code := RunCommand(CommandConfig{
				App:         newStubApp(t, &out, &errOut),
				Flags:       fs,
				Args:        tc.args,
				ParseTarget: tc.parseTarget,
			}, func(_ context.Context, _ *Session, _ string, _ ExplicitFlags) error {
				called = true
				return nil
			})

			if code != 0 {
				t.Errorf("RunCommand(args=%v) exit code = %d, want 0 (stderr=%q)", tc.args, code, errOut.String())
			}
			if called {
				t.Errorf("RunCommand(args=%v) invoked CommandFunc, want early help exit", tc.args)
			}
			if out.Len() != 0 {
				t.Errorf("RunCommand(args=%v) stdout = %q, want empty", tc.args, out.String())
			}
			if tc.wantStderr != "" && !strings.Contains(errOut.String(), tc.wantStderr) {
				t.Errorf("RunCommand(args=%v) stderr = %q, want substring %q", tc.args, errOut.String(), tc.wantStderr)
			}
		})
	}
}

func TestSessionClientInitRespectsCanceledContext(t *testing.T) {
	t.Parallel()

	af := base.NewAuthFlags()
	af.ParsedOpts = &auth.Options{}
	sess := NewSession(af, DefaultHostConfig(), nil, nil)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	if _, err := sess.HTTP(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Session.HTTP(canceled) err = %v, want %v", err, context.Canceled)
	}
	if _, err := sess.Gerrit(ctx, "chromium-review.googlesource.com"); !errors.Is(err, context.Canceled) {
		t.Errorf("Session.Gerrit(canceled) err = %v, want %v", err, context.Canceled)
	}
	if _, err := sess.AntsHTTP(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Session.AntsHTTP(canceled) err = %v, want %v", err, context.Canceled)
	}
}
