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

package build

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/maruel/subcommands"
	"google.golang.org/genproto/protobuf/field_mask"

	pb "go.chromium.org/luci/buildbucket/proto"
	grpcpb "go.chromium.org/luci/buildbucket/proto/grpcpb"
	"go.chromium.org/luci/client/cmd/luci/base"
	"go.chromium.org/luci/client/cmd/luci/format"
	"go.chromium.org/luci/client/cmd/luci/ids"
	"go.chromium.org/luci/common/cli"
	"go.chromium.org/luci/hardcoded/chromeinfra"
	logdog "go.chromium.org/luci/logdog/api/endpoints/coordinator/logs/v1"
	"go.chromium.org/luci/logdog/common/types"
)

// LogCmd returns the subcommand for `luci build log`.
func LogCmd(af *base.AuthFlags) *subcommands.Command {
	return &subcommands.Command{
		UsageLine: "log <subcommand>",
		ShortDesc: "Manage build step logs",
		LongDesc: "Manage Buildbucket step logs and standalone LogDog streams.\n\n" +
			"Available subcommands:\n" +
			"  list      List logs for a build or build step\n" +
			"  get       Download or print content of a step or LogDog stream log (default stdout capped at 9.5 KB)\n" +
			"  head      Print first N lines/bytes of a step or LogDog stream log\n" +
			"  tail      Print last N lines/bytes of a step or LogDog stream log",
		CommandRun: func() subcommands.CommandRun {
			return &logParentRun{af: af}
		},
	}
}

type logParentRun struct {
	subcommands.CommandRunBase
	af *base.AuthFlags
}

func (r *logParentRun) Run(a subcommands.Application, args []string, env subcommands.Env) int {
	return base.RunSubcommandApp(a, "luci build log", "Build step log management", []*subcommands.Command{
		LogListCmd(r.af),
		LogGetCmd(r.af),
		LogHeadCmd(r.af),
		LogTailCmd(r.af),
		subcommands.CmdHelp,
	}, args)
}

func newBuildLogFetchCmd(af *base.AuthFlags, mode string) *subcommands.Command {
	var usage, shortDesc, longDesc string
	switch mode {
	case "head":
		usage = "head [-buildid <build_id>] [-step <step_name>] [-log <log_name>] [-n <lines>] [-c <bytes>] [-o <file>] [<target>]"
		shortDesc = "Print the first N lines of a build step or LogDog stream log"
		longDesc = "Print the first N lines (default 10) of a Buildbucket step log or standalone LogDog stream.\n" +
			"If -log is omitted, defaults to 'failure_summary', 'raw_io.output_text[failure_summary]', 'stdout', or the single log if only one exists.\n\n" +
			"Examples:\n" +
			"  $ luci build log head https://logs.chromium.org/logs/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/stdout -n 50\n" +
			"  $ luci build log head -buildid 8738491827364512345 -step compile -n 50\n" +
			"  $ luci build log head -buildid 8738491827364512345 -step compile -log \"raw_io.output_text[failure_summary]\""
	case "tail":
		usage = "tail [-buildid <build_id>] [-step <step_name>] [-log <log_name>] [-n <lines>] [-c <bytes>] [-o <file>] [<target>]"
		shortDesc = "Print the last N lines of a build step or LogDog stream log"
		longDesc = "Print the last N lines (default 10) of a Buildbucket step log or standalone LogDog stream.\n" +
			"If -log is omitted, defaults to 'failure_summary', 'raw_io.output_text[failure_summary]', 'stdout', or the single log if only one exists.\n\n" +
			"Examples:\n" +
			"  $ luci build log tail https://logs.chromium.org/logs/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/stdout -n 50\n" +
			"  $ luci build log tail -buildid 8738491827364512345 -step compile -n 50\n" +
			"  $ luci build log tail -buildid 8738491827364512345 -step compile -log \"raw_io.output_text[failure_summary]\""
	default:
		usage = "get [-buildid <build_id>] [-step <step_name>] [-log <log_name>] [-c <bytes>] [-o <file>] [<target>]"
		shortDesc = "Download or print content of a build step or LogDog stream log"
		longDesc = "Fetch or save the content of a Buildbucket step log or standalone LogDog stream.\n" +
			"By default, stdout output is capped at 9.5 KB (pass -o <file> to save the full log, -c <bytes> to adjust limit, or -c 0 for unlimited stdout).\n" +
			"If -log is omitted, defaults to 'failure_summary', 'raw_io.output_text[failure_summary]', 'stdout', or the single log if only one exists.\n\n" +
			"Examples:\n" +
			"  $ luci build log get https://logs.chromium.org/logs/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/raw_io.output_text_failure_summary_\n" +
			"  $ luci build log get -buildid 8738491827364512345 -step compile -log \"raw_io.output_text[failure_summary]\"\n" +
			"  $ luci build log get -buildid 8738491827364512345 -step \"test|browser_tests\" -log stdout -o /tmp/step.log"
	}

	return &subcommands.Command{
		UsageLine: usage,
		ShortDesc: shortDesc,
		LongDesc:  longDesc,
		CommandRun: func() subcommands.CommandRun {
			r := &buildLogRun{af: af, mode: mode}
			if r.af != nil {
				r.af.Register(&r.Flags)
			}
			r.Flags.StringVar(&r.host, "host", chromeinfra.BuildbucketHost, "Buildbucket host")
			r.Flags.Int64Var(&r.id, "buildid", 0, "Build ID (e.g. 8738491827364512345)")
			r.Flags.Int64Var(&r.id, "build-id", 0, "Alias for -buildid")
			r.Flags.Int64Var(&r.id, "id", 0, "Alias for -buildid")
			r.Flags.StringVar(&r.step, "step", "", "Build step name (e.g. 'compile' or 'test|browser_tests')")
			r.Flags.StringVar(&r.logName, "log", "", "Step log name (defaults to 'failure_summary', 'raw_io.output_text[failure_summary]', or 'stdout')")
			if mode == "head" || mode == "tail" {
				r.Flags.IntVar(&r.lines, "n", 10, "Number of lines to fetch (default 10)")
				r.Flags.IntVar(&r.lines, "lines", 10, "Alias for -n")
			}
			maxBytesDesc := "Maximum number of bytes to fetch"
			if mode == "get" {
				maxBytesDesc = "Maximum number of bytes to fetch (defaults to 9.5 KB on stdout when -o is omitted; 0 for unlimited)"
			}
			r.Flags.Int64Var(&r.maxBytes, "c", 0, maxBytesDesc)
			r.Flags.Int64Var(&r.maxBytes, "bytes", 0, "Alias for -c")
			r.Flags.StringVar(&r.outputFile, "o", "", "Optional file path to save the log content to")
			r.Flags.StringVar(&r.outputFile, "out", "", "Alias for -o")
			r.Flags.StringVar(&r.outputFile, "output", "", "Alias for -o")
			return r
		},
	}
}

type buildLogRun struct {
	subcommands.CommandRunBase
	af           *base.AuthFlags
	buildsClient grpcpb.BuildsClient
	logsClient   logdog.LogsClient
	out          io.Writer
	mode         string

	host       string
	id         int64
	step       string
	logName    string
	logdogURL  string
	lines      int
	maxBytes   int64
	outputFile string
}

func (r *buildLogRun) hasExplicitBytesFlag() bool {
	if r.maxBytes > 0 {
		return true
	}
	explicit := false
	r.Flags.Visit(func(f *flag.Flag) {
		if f.Name == "c" || f.Name == "bytes" {
			explicit = true
		}
	})
	return explicit
}

func (r *buildLogRun) Run(a subcommands.Application, args []string, env subcommands.Env) int {
	if base.HasHelpFlag(args) {
		r.Flags.Usage()
		return 0
	}

	target, err := base.ParsePositionalTarget(&r.Flags, args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err)
		return 1
	}

	ctx := cli.GetContext(a, r, env)
	extracted, err := ids.ExtractWithAuth(ctx, r.af, nil, r.buildsClient, target, ids.TargetBindings{
		BuildIDInt64: &r.id,
		StepName:     &r.step,
		LogName:      &r.logName,
		LogDogURL:    &r.logdogURL,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to extract IDs from %q: %s\n", target, err)
		return 1
	}

	standalone := r.id <= 0 && r.logdogURL != ""
	if !standalone && r.id <= 0 {
		ids.PrintMissingFlagsError(os.Stderr, extracted, "flag -buildid or a positional target is required")
		return 1
	}

	if !standalone && r.step == "" && r.logName == "" {
		if extracted != nil && !extracted.IsEmpty() {
			ids.PrintMissingFlagsError(os.Stderr, extracted, "flag -step (or a positional LogDog step log URL) is required")
		} else {
			fmt.Fprintf(os.Stderr, "flag -step is required (run 'luci build get -buildid %d' to see steps and logs)\n", r.id)
		}
		return 1
	}

	if r.lines < 0 || r.maxBytes < 0 {
		fmt.Fprintf(os.Stderr, "-n and -c/-bytes must be non-negative\n")
		return 1
	}

	if (r.mode == "head" || r.mode == "tail") && r.lines <= 0 && r.maxBytes <= 0 {
		fmt.Fprintf(os.Stderr, "-n or -c/-bytes must be positive\n")
		return 1
	}

	if r.maxBytes > 0 {
		r.lines = 0
	}

	addr, logDisplayName, ok := r.resolveStreamAddr(ctx, standalone)
	if !ok {
		return 1
	}

	logsClient, ok := r.ensureLogsClient(ctx, addr.Host)
	if !ok {
		return 1
	}

	stdoutOut := r.out
	if stdoutOut == nil {
		stdoutOut = os.Stdout
	}

	if extracted != nil && extracted.LogName == "" {
		extracted.LogName = logDisplayName
	}

	if r.mode == "get" && !r.hasExplicitBytesFlag() && r.outputFile == "" {
		return r.runCappedGet(ctx, logsClient, addr, logDisplayName, standalone, extracted, stdoutOut)
	}

	out := stdoutOut
	if r.outputFile != "" {
		f, err := os.Create(r.outputFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "failed to create output file %q: %s\n", r.outputFile, err)
			return 1
		}
		defer f.Close()
		out = f
	}

	ids.PrintDerivedIDs(stdoutOut, extracted)

	var fetchErr error
	switch r.mode {
	case "tail":
		fetchErr = FetchLogDogTail(ctx, logsClient, addr.Project, addr.Path, r.lines, r.maxBytes, out)
	case "head":
		fetchErr = FetchLogDogHead(ctx, logsClient, addr.Project, addr.Path, r.lines, r.maxBytes, out)
	default:
		fetchErr = FetchLogDogFull(ctx, logsClient, addr.Project, addr.Path, r.maxBytes, out)
	}

	if fetchErr != nil {
		fmt.Fprintf(os.Stderr, "failed to fetch log %q: %s\n", logDisplayName, fetchErr)
		return 1
	}

	if r.outputFile != "" {
		fmt.Fprintf(os.Stderr, "Saved log %q to %s\n", logDisplayName, r.outputFile)
	}
	return 0
}

func (r *buildLogRun) resolveStreamAddr(ctx context.Context, standalone bool) (*types.StreamAddr, string, bool) {
	if standalone {
		addr, err := types.ParseURL(r.logdogURL)
		if err != nil {
			fmt.Fprintf(os.Stderr, "invalid LogDog URL %q: %s\n", r.logdogURL, err)
			return nil, "", false
		}
		displayName := r.logName
		if displayName == "" {
			displayName = r.logdogURL
		}
		return addr, displayName, true
	}

	buildsClient, ok := ensureBuildsClient(ctx, r.af, r.host, r.buildsClient)
	if !ok {
		return nil, "", false
	}

	req := &pb.GetBuildRequest{
		Id: r.id,
		Mask: &pb.BuildMask{
			Fields: &field_mask.FieldMask{
				Paths: []string{"id", "steps", "output.logs", "infra.logdog.hostname"},
			},
		},
	}

	b, err := buildsClient.GetBuild(ctx, req)
	if err != nil {
		fmt.Fprintf(os.Stderr, "GetBuild RPC failed: %s\n", err)
		return nil, "", false
	}

	targetLog, err := resolveTargetLog(b, r.step, r.logName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err)
		return nil, "", false
	}

	if targetLog.Url == "" {
		fmt.Fprintf(os.Stderr, "log %q has an empty LogDog URL\n", targetLog.Name)
		return nil, "", false
	}

	addr, err := types.ParseURL(targetLog.Url)
	if err != nil {
		fmt.Fprintf(os.Stderr, "log %q has invalid LogDog URL %q: %s\n", targetLog.Name, targetLog.Url, err)
		return nil, "", false
	}

	buildHost := b.GetInfra().GetLogdog().GetHostname()
	if buildHost == "" {
		fmt.Fprintf(os.Stderr, "build %d does not have a logdog hostname\n", b.Id)
		return nil, "", false
	}
	if !strings.EqualFold(addr.Host, buildHost) {
		fmt.Fprintf(os.Stderr, "log %q has host %q which does not match build logdog host %q\n", targetLog.Name, addr.Host, buildHost)
		return nil, "", false
	}
	return addr, targetLog.Name, true
}

func (r *buildLogRun) ensureLogsClient(ctx context.Context, host string) (logdog.LogsClient, bool) {
	if r.logsClient != nil {
		return r.logsClient, true
	}
	if r.af == nil {
		fmt.Fprintf(os.Stderr, "auth flags not configured\n")
		return nil, false
	}
	if r.af.ParsedOpts == nil {
		if err := r.af.Parse(); err != nil {
			fmt.Fprintf(os.Stderr, "failed to parse auth flags: %s\n", err)
			return nil, false
		}
	}
	client, err := r.af.NewLogDogClient(ctx, host)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to create LogDog client for %s: %s\n", host, err)
		return nil, false
	}
	return client, true
}

func (r *buildLogRun) runCappedGet(ctx context.Context, logsClient logdog.LogsClient, addr *types.StreamAddr, logDisplayName string, standalone bool, extracted *ids.ExtractedIDs, stdoutOut io.Writer) int {
	var derivedBuf bytes.Buffer
	ids.PrintDerivedIDs(&derivedBuf, extracted)
	remaining := max(format.DefaultMaxOutputBytes-derivedBuf.Len(), 0)

	var logBuf bytes.Buffer
	if err := FetchLogDogFull(ctx, logsClient, addr.Project, addr.Path, int64(remaining)+1, &logBuf); err != nil {
		fmt.Fprintf(os.Stderr, "failed to fetch log %q: %s\n", logDisplayName, err)
		return 1
	}

	_, _ = stdoutOut.Write(derivedBuf.Bytes())
	if logBuf.Len() <= remaining {
		_, _ = stdoutOut.Write(logBuf.Bytes())
		return 0
	}

	var tailCmd string
	if standalone {
		tailCmd = fmt.Sprintf("luci build log tail %s -n 100", base.ShellQuoteIfNeeded(r.logdogURL))
	} else {
		tailCmd = fmt.Sprintf("luci build log tail -buildid %d", r.id)
		if r.step != "" {
			tailCmd += " -step " + base.ShellQuoteIfNeeded(r.step)
		}
		if logDisplayName != "" {
			tailCmd += " -log " + base.ShellQuoteIfNeeded(logDisplayName)
		}
		tailCmd += " -n 100"
	}
	footer := fmt.Sprintf("\n... (output capped at 9.5 KB; pass -o <file> to save the full log, -c <bytes> to adjust limit, or run: %s) ...\n", tailCmd)
	if len(footer) >= remaining {
		_, _ = io.WriteString(stdoutOut, format.TruncateUTF8Prefix(footer, remaining))
		return 0
	}
	_, _ = io.WriteString(stdoutOut, format.TruncateUTF8Prefix(logBuf.String(), remaining-len(footer))+footer)
	return 0
}
