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
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/client/cmd/luci/base"
	"go.chromium.org/luci/client/cmd/luci/format"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	logdog "go.chromium.org/luci/logdog/api/endpoints/coordinator/logs/v1"
	"go.chromium.org/luci/logdog/api/logpb"
)

type mockLogsClient struct {
	logdog.LogsClient
	get  func(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error)
	tail func(ctx context.Context, in *logdog.TailRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error)
}

func (m *mockLogsClient) Get(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
	if m.get != nil {
		return m.get(ctx, in, opts...)
	}
	return nil, status.Errorf(codes.Unimplemented, "not implemented")
}

func (m *mockLogsClient) Tail(ctx context.Context, in *logdog.TailRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
	if m.tail != nil {
		return m.tail(ctx, in, opts...)
	}
	return nil, status.Errorf(codes.Unimplemented, "not implemented")
}

func makeTextEntry(streamIdx uint64, lines ...string) *logpb.LogEntry {
	pbLines := make([]*logpb.Text_Line, len(lines))
	for i, l := range lines {
		pbLines[i] = &logpb.Text_Line{
			Value:     []byte(l),
			Delimiter: "\n",
		}
	}
	return &logpb.LogEntry{
		StreamIndex: streamIdx,
		Content: &logpb.LogEntry_Text{
			Text: &logpb.Text{
				Lines: pbLines,
			},
		},
	}
}

func TestResolveTargetLog(t *testing.T) {
	t.Parallel()

	b := &pb.Build{
		Id: 8738491827364512345,
		Output: &pb.Build_Output{
			Logs: []*pb.Log{
				{Name: "stdout", Url: "logdog://logs.chromium.org/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/stdout"},
			},
		},
		Steps: []*pb.Step{
			{
				Name:   "compile",
				Status: pb.Status_FAILURE,
				Logs: []*pb.Log{
					{Name: "stdout", Url: "logdog://logs.chromium.org/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/stdout"},
					{Name: "ninja_log", Url: "logdog://logs.chromium.org/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/ninja_log"},
				},
			},
			{
				Name:   "test|browser_tests|only_summary",
				Status: pb.Status_FAILURE,
				Logs: []*pb.Log{
					{Name: "failure_summary", Url: "logdog://logs.chromium.org/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/test/summary"},
					{Name: "step_metadata", Url: "logdog://logs.chromium.org/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/test/meta"},
				},
			},
			{
				Name:   "suiteA|ambiguous_leaf",
				Status: pb.Status_FAILURE,
				Logs:   []*pb.Log{{Name: "stdout", Url: "logdog://logs.chromium.org/chromium/a/+/stdout"}},
			},
			{
				Name:   "suiteB|ambiguous_leaf",
				Status: pb.Status_FAILURE,
				Logs:   []*pb.Log{{Name: "stdout", Url: "logdog://logs.chromium.org/chromium/b/+/stdout"}},
			},
			{
				Name:   "no_logs_step",
				Status: pb.Status_SUCCESS,
			},
			{
				Name:   "compile_with_raw_summary",
				Status: pb.Status_FAILURE,
				Logs: []*pb.Log{
					{Name: "$debug", Url: "logdog://logs.chromium.org/chromium/c/+/u/compile/l_debug"},
					{Name: "stdout", Url: "logdog://logs.chromium.org/chromium/c/+/u/compile/stdout"},
					{Name: "raw_io.output_text[failure_summary]", Url: "logdog://logs.chromium.org/chromium/c/+/u/compile/raw_io.output_text_failure_summary_"},
				},
			},
			{
				Name:   "compile_both_summaries",
				Status: pb.Status_FAILURE,
				Logs: []*pb.Log{
					{Name: "stdout", Url: "logdog://logs.chromium.org/chromium/d/+/u/compile/stdout"},
					{Name: "raw_io.output_text[failure_summary]", Url: "logdog://logs.chromium.org/chromium/d/+/u/compile/raw_io.output_text_failure_summary_"},
					{Name: "failure_summary", Url: "logdog://logs.chromium.org/chromium/d/+/u/compile/failure_summary"},
				},
			},
			{
				Name:   "merge_step",
				Status: pb.Status_FAILURE,
				Logs: []*pb.Log{
					{Name: "raw_io.output[Merge script log]", Url: "logdog://logs.chromium.org/chromium/e/+/u/merge/raw_io.output_Merge_script_log_"},
				},
			},
			{
				Name:   "ambiguous_raw_io",
				Status: pb.Status_FAILURE,
				Logs: []*pb.Log{
					{Name: "raw_io.output_text[summary]", Url: "logdog://logs.chromium.org/chromium/f/+/u/a/t"},
					{Name: "raw_io.output[summary]", Url: "logdog://logs.chromium.org/chromium/f/+/u/a/o"},
				},
			},
			{
				Name:   "compile_with_raw_output",
				Status: pb.Status_FAILURE,
				Logs: []*pb.Log{
					{Name: "stdout", Url: "logdog://logs.chromium.org/chromium/g/+/u/compile/stdout"},
					{Name: "raw_io.output[failure_summary]", Url: "logdog://logs.chromium.org/chromium/g/+/u/compile/raw_io.output_failure_summary_"},
				},
			},
		},
	}

	t.Run(`Exact step match and default stdout log`, func(t *testing.T) {
		l, err := resolveTargetLog(b, "compile", "")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, l.Name, should.Equal("stdout"))
	})

	t.Run(`Default log selection prefers failure_summary and raw_io failure_summary wrappers over stdout`, func(t *testing.T) {
		l, err := resolveTargetLog(b, "compile_with_raw_summary", "")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, l.Name, should.Equal("raw_io.output_text[failure_summary]"))

		l2, err := resolveTargetLog(b, "compile_both_summaries", "")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, l2.Name, should.Equal("failure_summary"))

		l3, err := resolveTargetLog(b, "compile_with_raw_output", "")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, l3.Name, should.Equal("raw_io.output[failure_summary]"))
	})

	t.Run(`Explicit -log resolves raw_io wrapper unambiguously`, func(t *testing.T) {
		l, err := resolveTargetLog(b, "compile_with_raw_summary", "failure_summary")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, l.Name, should.Equal("raw_io.output_text[failure_summary]"))

		l2, err := resolveTargetLog(b, "merge_step", "Merge script log")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, l2.Name, should.Equal("raw_io.output[Merge script log]"))

		_, err = resolveTargetLog(b, "ambiguous_raw_io", "summary")
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring(`log "summary" not found`))

		_, err = resolveTargetLog(b, "ambiguous_raw_io", "")
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring(`no default log ("failure_summary" or "stdout") found`))
	})

	t.Run(`Exact step match and explicit log`, func(t *testing.T) {
		l, err := resolveTargetLog(b, "compile", "ninja_log")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, l.Name, should.Equal("ninja_log"))
	})

	t.Run(`Unique leaf step name fallback and failure_summary default`, func(t *testing.T) {
		l, err := resolveTargetLog(b, "only_summary", "")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, l.Name, should.Equal("failure_summary"))
	})

	t.Run(`Ambiguous leaf step name returns error listing candidates`, func(t *testing.T) {
		_, err := resolveTargetLog(b, "ambiguous_leaf", "")
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring("ambiguous"))
		assert.Loosely(t, err.Error(), should.ContainSubstring("suiteA|ambiguous_leaf"))
		assert.Loosely(t, err.Error(), should.ContainSubstring("suiteB|ambiguous_leaf"))
	})

	t.Run(`Step not found returns error with available steps`, func(t *testing.T) {
		_, err := resolveTargetLog(b, "nonexistent", "")
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring(`step "nonexistent" not found`))
		assert.Loosely(t, err.Error(), should.ContainSubstring("compile (FAILURE)"))
	})

	t.Run(`Step with no logs returns error`, func(t *testing.T) {
		_, err := resolveTargetLog(b, "no_logs_step", "")
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring(`has no logs`))
	})

	t.Run(`Log not found in step returns error with available logs`, func(t *testing.T) {
		_, err := resolveTargetLog(b, "compile", "missing_log")
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring(`log "missing_log" not found`))
		assert.Loosely(t, err.Error(), should.ContainSubstring("ninja_log"))
	})

	t.Run(`Build-level log when step is omitted`, func(t *testing.T) {
		l, err := resolveTargetLog(b, "", "stdout")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, l.Url, should.Equal("logdog://logs.chromium.org/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/stdout"))
	})

	t.Run(`LogDog-sanitized step and log name fallback`, func(t *testing.T) {
		l, err := resolveTargetLog(b, "test", "summary")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, l.Name, should.Equal("failure_summary"))
	})
}

func TestBuildLogRun(t *testing.T) {
	t.Parallel()

	newMockBB := func(t *testing.T) *mockBuildsClient {
		t.Helper()
		sampleBuild := &pb.Build{
			Id: 8738491827364512345,
			Infra: &pb.BuildInfra{
				Logdog: &pb.BuildInfra_LogDog{
					Hostname: "logs.chromium.org",
				},
			},
			Steps: []*pb.Step{
				{
					Name:   "compile",
					Status: pb.Status_FAILURE,
					Logs: []*pb.Log{
						{
							Name: "stdout",
							Url:  "logdog://logs.chromium.org/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/stdout",
						},
					},
				},
			},
		}

		return &mockBuildsClient{
			getBuild: func(ctx context.Context, in *pb.GetBuildRequest, opts ...grpc.CallOption) (*pb.Build, error) {
				assert.Loosely(t, in.Id, should.Equal(int64(8738491827364512345)))
				return sampleBuild, nil
			},
		}
	}

	t.Run(`Validation errors`, func(t *testing.T) {
		t.Run(`Missing -buildid returns 1`, func(t *testing.T) {
			cmd := LogGetCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*buildLogRun)
			assert.Loosely(t, run.Flags.Parse([]string{"-step", "compile"}), should.BeNil)
			assert.Loosely(t, run.Run(nil, run.Flags.Args(), nil), should.Equal(1))
		})

		t.Run(`Missing -step and -log returns 1`, func(t *testing.T) {
			cmd := LogGetCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*buildLogRun)
			assert.Loosely(t, run.Flags.Parse([]string{"-buildid", "8738491827364512345"}), should.BeNil)
			assert.Loosely(t, run.Run(nil, run.Flags.Args(), nil), should.Equal(1))
		})

		t.Run(`Too many positional arguments return 1`, func(t *testing.T) {
			cmd := LogGetCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*buildLogRun)
			assert.Loosely(t, run.Flags.Parse([]string{"https://ci.chromium.org/ui/b/8738491827364512345", "extra"}), should.BeNil)
			assert.Loosely(t, run.Run(nil, run.Flags.Args(), nil), should.Equal(1))
		})

		t.Run(`Negative line count returns 1`, func(t *testing.T) {
			cmd := LogTailCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*buildLogRun)
			assert.Loosely(t, run.Flags.Parse([]string{"-buildid", "8738491827364512345", "-step", "compile", "-n", "-5"}), should.BeNil)
			assert.Loosely(t, run.Run(nil, run.Flags.Args(), nil), should.Equal(1))
		})
	})

	t.Run(`List logs for build and specific step`, func(t *testing.T) {
		mockBB := newMockBB(t)
		var out bytes.Buffer
		cmd := LogListCmd(base.NewAuthFlags())
		run := cmd.CommandRun().(*buildLogListRun)
		run.buildsClient = mockBB
		run.out = &out

		assert.Loosely(t, run.Flags.Parse([]string{"-buildid", "8738491827364512345"}), should.BeNil)
		assert.Loosely(t, run.Run(nil, run.Flags.Args(), nil), should.Equal(0))
		assert.Loosely(t, out.String(), should.ContainSubstring("compile (FAILURE): stdout"))

		out.Reset()
		run2 := cmd.CommandRun().(*buildLogListRun)
		run2.buildsClient = mockBB
		run2.out = &out
		assert.Loosely(t, run2.Flags.Parse([]string{"-buildid", "8738491827364512345", "-step", "compile"}), should.BeNil)
		assert.Loosely(t, run2.Run(nil, run2.Flags.Args(), nil), should.Equal(0))
		assert.Loosely(t, out.String(), should.ContainSubstring("Step: compile (FAILURE)"))
		assert.Loosely(t, out.String(), should.ContainSubstring("stdout"))
	})

	t.Run(`Full log fetch across multiple LogEntries`, func(t *testing.T) {
		mockBB := newMockBB(t)
		mockLD := &mockLogsClient{
			get: func(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				assert.Loosely(t, in.Project, should.Equal("chromium"))
				assert.Loosely(t, in.Path, should.Equal("buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/stdout"))
				switch in.Index {
				case 0:
					return &logdog.GetResponse{
						State: &logdog.LogStreamState{TerminalIndex: 1},
						Desc:  &logpb.LogStreamDescriptor{StreamType: logpb.StreamType_TEXT},
						Logs: []*logpb.LogEntry{
							makeTextEntry(0, "line 1", "line 2"),
						},
					}, nil
				case 1:
					return &logdog.GetResponse{
						State: &logdog.LogStreamState{TerminalIndex: 1},
						Logs: []*logpb.LogEntry{
							makeTextEntry(1, "line 3", "line 4"),
						},
					}, nil
				default:
					return &logdog.GetResponse{}, nil
				}
			},
		}

		var out bytes.Buffer
		cmd := LogGetCmd(base.NewAuthFlags())
		run := cmd.CommandRun().(*buildLogRun)
		run.buildsClient = mockBB
		run.logsClient = mockLD
		run.out = &out

		assert.Loosely(t, run.Flags.Parse([]string{"-buildid", "8738491827364512345", "-step", "compile"}), should.BeNil)
		ret := run.Run(nil, run.Flags.Args(), nil)
		assert.Loosely(t, ret, should.Equal(0))
		assert.Loosely(t, out.String(), should.Equal("line 1\nline 2\nline 3\nline 4\n"))
	})

	t.Run(`Head log fetch stops early once requested lines are satisfied`, func(t *testing.T) {
		mockBB := newMockBB(t)
		getCalls := 0
		mockLD := &mockLogsClient{
			get: func(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				getCalls++
				return &logdog.GetResponse{
					State: &logdog.LogStreamState{TerminalIndex: 100},
					Desc:  &logpb.LogStreamDescriptor{StreamType: logpb.StreamType_TEXT},
					Logs: []*logpb.LogEntry{
						makeTextEntry(0, "line 1", "line 2", "line 3", "line 4"),
					},
				}, nil
			},
		}

		var out bytes.Buffer
		cmd := LogHeadCmd(base.NewAuthFlags())
		run := cmd.CommandRun().(*buildLogRun)
		run.buildsClient = mockBB
		run.logsClient = mockLD
		run.out = &out

		assert.Loosely(t, run.Flags.Parse([]string{"-buildid", "8738491827364512345", "-step", "compile", "-n", "2"}), should.BeNil)
		ret := run.Run(nil, run.Flags.Args(), nil)
		assert.Loosely(t, ret, should.Equal(0))
		assert.Loosely(t, getCalls, should.Equal(1))
		assert.Loosely(t, out.String(), should.Equal("line 1\nline 2\n"))
	})

	t.Run(`Head and tail with -c alone ignore default 10-line limit`, func(t *testing.T) {
		mockBB := newMockBB(t)
		twelveLines := []string{"L01", "L02", "L03", "L04", "L05", "L06", "L07", "L08", "L09", "L10", "L11", "L12"}
		mockLD := &mockLogsClient{
			get: func(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				return &logdog.GetResponse{
					State: &logdog.LogStreamState{TerminalIndex: 0},
					Desc:  &logpb.LogStreamDescriptor{StreamType: logpb.StreamType_TEXT},
					Logs: []*logpb.LogEntry{
						makeTextEntry(0, twelveLines...),
					},
				}, nil
			},
			tail: func(ctx context.Context, in *logdog.TailRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				return &logdog.GetResponse{
					State: &logdog.LogStreamState{TerminalIndex: 0},
					Desc:  &logpb.LogStreamDescriptor{StreamType: logpb.StreamType_TEXT},
					Logs: []*logpb.LogEntry{
						makeTextEntry(0, twelveLines...),
					},
				}, nil
			},
		}

		// Each line is 4 bytes ("Lxx\n"), so 12 lines = 48 bytes.
		var headOut bytes.Buffer
		headCmd := LogHeadCmd(base.NewAuthFlags())
		headRun := headCmd.CommandRun().(*buildLogRun)
		headRun.buildsClient = mockBB
		headRun.logsClient = mockLD
		headRun.out = &headOut
		assert.Loosely(t, headRun.Flags.Parse([]string{"-buildid", "8738491827364512345", "-step", "compile", "-c", "44"}), should.BeNil)
		assert.Loosely(t, headRun.Run(nil, headRun.Flags.Args(), nil), should.Equal(0))
		assert.Loosely(t, headOut.Len(), should.Equal(44))
		assert.Loosely(t, headOut.String(), should.ContainSubstring("L11\n"))

		var tailOut bytes.Buffer
		tailCmd := LogTailCmd(base.NewAuthFlags())
		tailRun := tailCmd.CommandRun().(*buildLogRun)
		tailRun.buildsClient = mockBB
		tailRun.logsClient = mockLD
		tailRun.out = &tailOut
		assert.Loosely(t, tailRun.Flags.Parse([]string{"-buildid", "8738491827364512345", "-step", "compile", "-c", "44"}), should.BeNil)
		assert.Loosely(t, tailRun.Run(nil, tailRun.Flags.Args(), nil), should.Equal(0))
		assert.Loosely(t, tailOut.Len(), should.Equal(44))
		assert.Loosely(t, tailOut.String(), should.ContainSubstring("L02\n"))
		assert.Loosely(t, tailOut.String(), should.ContainSubstring("L12\n"))
	})

	t.Run(`Tail log fetch satisfied in single Tail RPC`, func(t *testing.T) {
		mockBB := newMockBB(t)
		getCalled := false
		mockLD := &mockLogsClient{
			tail: func(ctx context.Context, in *logdog.TailRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				return &logdog.GetResponse{
					State: &logdog.LogStreamState{TerminalIndex: 50},
					Desc:  &logpb.LogStreamDescriptor{StreamType: logpb.StreamType_TEXT},
					Logs: []*logpb.LogEntry{
						makeTextEntry(50, "line 48", "line 49", "line 50", "line 51"),
					},
				}, nil
			},
			get: func(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				getCalled = true
				return &logdog.GetResponse{}, nil
			},
		}

		var out bytes.Buffer
		cmd := LogTailCmd(base.NewAuthFlags())
		run := cmd.CommandRun().(*buildLogRun)
		run.buildsClient = mockBB
		run.logsClient = mockLD
		run.out = &out

		assert.Loosely(t, run.Flags.Parse([]string{"-buildid", "8738491827364512345", "-step", "compile", "-n", "2"}), should.BeNil)
		ret := run.Run(nil, run.Flags.Args(), nil)
		assert.Loosely(t, ret, should.Equal(0))
		assert.Loosely(t, getCalled, should.BeFalse)
		assert.Loosely(t, out.String(), should.Equal("line 50\nline 51\n"))
	})

	t.Run(`Tail log fetch walks backwards via Get when Tail entry has fewer lines`, func(t *testing.T) {
		mockBB := newMockBB(t)
		mockLD := &mockLogsClient{
			tail: func(ctx context.Context, in *logdog.TailRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				return &logdog.GetResponse{
					State: &logdog.LogStreamState{TerminalIndex: 2},
					Desc:  &logpb.LogStreamDescriptor{StreamType: logpb.StreamType_TEXT},
					Logs: []*logpb.LogEntry{
						makeTextEntry(2, "line 5"),
					},
				}, nil
			},
			get: func(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				assert.Loosely(t, in.Index, should.Equal(int64(0)))
				assert.Loosely(t, in.LogCount, should.Equal(int32(2)))
				return &logdog.GetResponse{
					Logs: []*logpb.LogEntry{
						makeTextEntry(0, "line 1", "line 2"),
						makeTextEntry(1, "line 3", "line 4"),
					},
				}, nil
			},
		}

		var out bytes.Buffer
		cmd := LogTailCmd(base.NewAuthFlags())
		run := cmd.CommandRun().(*buildLogRun)
		run.buildsClient = mockBB
		run.logsClient = mockLD
		run.out = &out

		assert.Loosely(t, run.Flags.Parse([]string{"-buildid", "8738491827364512345", "-step", "compile", "-n", "3"}), should.BeNil)
		ret := run.Run(nil, run.Flags.Args(), nil)
		assert.Loosely(t, ret, should.Equal(0))
		assert.Loosely(t, out.String(), should.Equal("line 3\nline 4\nline 5\n"))
	})

	t.Run(`Save log output to file with -o`, func(t *testing.T) {
		mockBB := newMockBB(t)
		mockLD := &mockLogsClient{
			get: func(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				return &logdog.GetResponse{
					State: &logdog.LogStreamState{TerminalIndex: 0},
					Desc:  &logpb.LogStreamDescriptor{StreamType: logpb.StreamType_TEXT},
					Logs: []*logpb.LogEntry{
						makeTextEntry(0, "saved line 1", "saved line 2"),
					},
				}, nil
			},
		}

		tmpFile := filepath.Join(t.TempDir(), "compile.log")
		cmd := LogGetCmd(base.NewAuthFlags())
		run := cmd.CommandRun().(*buildLogRun)
		run.buildsClient = mockBB
		run.logsClient = mockLD

		assert.Loosely(t, run.Flags.Parse([]string{"-buildid", "8738491827364512345", "-step", "compile", "-o", tmpFile}), should.BeNil)
		ret := run.Run(nil, run.Flags.Args(), nil)
		assert.Loosely(t, ret, should.Equal(0))

		content, err := os.ReadFile(tmpFile)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, string(content), should.Equal("saved line 1\nsaved line 2\n"))

		tmpFile2 := filepath.Join(t.TempDir(), "compile_out.log")
		cmd2 := LogGetCmd(base.NewAuthFlags())
		run2 := cmd2.CommandRun().(*buildLogRun)
		run2.buildsClient = mockBB
		run2.logsClient = mockLD
		assert.Loosely(t, run2.Flags.Parse([]string{"-build-id", "8738491827364512345", "-step", "compile", "-out", tmpFile2}), should.BeNil)
		assert.Loosely(t, run2.Run(nil, run2.Flags.Args(), nil), should.Equal(0))
		content2, err := os.ReadFile(tmpFile2)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, string(content2), should.Equal("saved line 1\nsaved line 2\n"))
	})

	t.Run(`Flag aliases -lines, -bytes, and -build-id on head, tail, and list`, func(t *testing.T) {
		headCmd := LogHeadCmd(base.NewAuthFlags())
		headRun := headCmd.CommandRun().(*buildLogRun)
		assert.Loosely(t, headRun.Flags.Parse([]string{"-build-id", "8738491827364512345", "-lines", "15", "-bytes", "256", "-out", "h.log"}), should.BeNil)
		assert.Loosely(t, headRun.id, should.Equal(int64(8738491827364512345)))
		assert.Loosely(t, headRun.lines, should.Equal(15))
		assert.Loosely(t, headRun.maxBytes, should.Equal(int64(256)))
		assert.Loosely(t, headRun.outputFile, should.Equal("h.log"))

		tailCmd := LogTailCmd(base.NewAuthFlags())
		tailRun := tailCmd.CommandRun().(*buildLogRun)
		assert.Loosely(t, tailRun.Flags.Parse([]string{"-build-id", "8738491827364512345", "-lines", "20", "-bytes", "512", "-out", "t.log"}), should.BeNil)
		assert.Loosely(t, tailRun.id, should.Equal(int64(8738491827364512345)))
		assert.Loosely(t, tailRun.lines, should.Equal(20))
		assert.Loosely(t, tailRun.maxBytes, should.Equal(int64(512)))
		assert.Loosely(t, tailRun.outputFile, should.Equal("t.log"))

		listCmd := LogListCmd(base.NewAuthFlags())
		listRun := listCmd.CommandRun().(*buildLogListRun)
		assert.Loosely(t, listRun.Flags.Parse([]string{"-build-id", "8738491827364512345"}), should.BeNil)
		assert.Loosely(t, listRun.id, should.Equal(int64(8738491827364512345)))
	})

	t.Run(`Datagram stream returns error`, func(t *testing.T) {
		mockBB := newMockBB(t)
		mockLD := &mockLogsClient{
			get: func(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				return &logdog.GetResponse{
					State: &logdog.LogStreamState{TerminalIndex: 0},
					Desc:  &logpb.LogStreamDescriptor{StreamType: logpb.StreamType_DATAGRAM},
				}, nil
			},
		}

		cmd := LogGetCmd(base.NewAuthFlags())
		run := cmd.CommandRun().(*buildLogRun)
		run.buildsClient = mockBB
		run.logsClient = mockLD

		assert.Loosely(t, run.Flags.Parse([]string{"-buildid", "8738491827364512345", "-step", "compile"}), should.BeNil)
		ret := run.Run(nil, run.Flags.Args(), nil)
		assert.Loosely(t, ret, should.Equal(1))
	})

	t.Run(`Positional target URLs for list, get, head, and tail`, func(t *testing.T) {
		mockBB := newMockBB(t)
		mockLD := &mockLogsClient{
			get: func(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				return &logdog.GetResponse{
					State: &logdog.LogStreamState{TerminalIndex: 0},
					Desc:  &logpb.LogStreamDescriptor{StreamType: logpb.StreamType_TEXT},
					Logs: []*logpb.LogEntry{
						makeTextEntry(0, "line 1", "line 2"),
					},
				}, nil
			},
			tail: func(ctx context.Context, in *logdog.TailRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				return &logdog.GetResponse{
					State: &logdog.LogStreamState{TerminalIndex: 0},
					Desc:  &logpb.LogStreamDescriptor{StreamType: logpb.StreamType_TEXT},
					Logs: []*logpb.LogEntry{
						makeTextEntry(0, "line 1", "line 2"),
					},
				}, nil
			},
		}

		logDogURL := "https://logs.chromium.org/logs/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/stdout"

		// 1. build log list with build URL
		var listOut bytes.Buffer
		listCmd := LogListCmd(base.NewAuthFlags())
		listRun := listCmd.CommandRun().(*buildLogListRun)
		listRun.buildsClient = mockBB
		listRun.out = &listOut
		assert.Loosely(t, listRun.Flags.Parse([]string{"https://ci.chromium.org/ui/b/8738491827364512345"}), should.BeNil)
		assert.Loosely(t, listRun.Run(nil, listRun.Flags.Args(), nil), should.Equal(0))
		assert.Loosely(t, listOut.String(), should.ContainSubstring("Build ID:          8738491827364512345"))
		assert.Loosely(t, listOut.String(), should.ContainSubstring("compile (FAILURE): stdout"))

		// 2. build log get with LogDog URL
		var getOut bytes.Buffer
		getCmd := LogGetCmd(base.NewAuthFlags())
		getRun := getCmd.CommandRun().(*buildLogRun)
		getRun.buildsClient = mockBB
		getRun.logsClient = mockLD
		getRun.out = &getOut
		assert.Loosely(t, getRun.Flags.Parse([]string{logDogURL}), should.BeNil)
		assert.Loosely(t, getRun.Run(nil, getRun.Flags.Args(), nil), should.Equal(0))
		assert.Loosely(t, getOut.String(), should.ContainSubstring("Build ID:          8738491827364512345"))
		assert.Loosely(t, getOut.String(), should.ContainSubstring("Step Name:         compile"))
		assert.Loosely(t, getOut.String(), should.ContainSubstring("Log Name:          stdout"))
		assert.Loosely(t, getOut.String(), should.ContainSubstring("line 1\nline 2\n"))

		// 3. build log head with LogDog URL and trailing -n flag
		var headOut bytes.Buffer
		headCmd := LogHeadCmd(base.NewAuthFlags())
		headRun := headCmd.CommandRun().(*buildLogRun)
		headRun.buildsClient = mockBB
		headRun.logsClient = mockLD
		headRun.out = &headOut
		assert.Loosely(t, headRun.Flags.Parse([]string{logDogURL, "-n", "1"}), should.BeNil)
		assert.Loosely(t, headRun.Run(nil, headRun.Flags.Args(), nil), should.Equal(0))
		assert.Loosely(t, headOut.String(), should.ContainSubstring("Build ID:          8738491827364512345"))
		assert.Loosely(t, headOut.String(), should.ContainSubstring("line 1\n"))

		// 4. build log tail with LogDog URL and trailing -n flag
		var tailOut bytes.Buffer
		tailCmd := LogTailCmd(base.NewAuthFlags())
		tailRun := tailCmd.CommandRun().(*buildLogRun)
		tailRun.buildsClient = mockBB
		tailRun.logsClient = mockLD
		tailRun.out = &tailOut
		assert.Loosely(t, tailRun.Flags.Parse([]string{logDogURL, "-n", "1"}), should.BeNil)
		assert.Loosely(t, tailRun.Run(nil, tailRun.Flags.Args(), nil), should.Equal(0))
		assert.Loosely(t, tailOut.String(), should.ContainSubstring("Build ID:          8738491827364512345"))
		assert.Loosely(t, tailOut.String(), should.ContainSubstring("line 2\n"))
	})

	t.Run(`build log get enforces default 9.5 KB cap with bounded ByteCount, UTF-8 safety, and overrides`, func(t *testing.T) {
		multiStepBuild := &pb.Build{
			Id: 8738491827364512345,
			Infra: &pb.BuildInfra{
				Logdog: &pb.BuildInfra_LogDog{
					Hostname: "logs.chromium.org",
				},
			},
			Output: &pb.Build_Output{
				Logs: []*pb.Log{
					{
						Name: "stdout",
						Url:  "logdog://logs.chromium.org/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/build_stdout",
					},
				},
			},
			Steps: []*pb.Step{
				{
					Name:   "compile",
					Status: pb.Status_FAILURE,
					Logs: []*pb.Log{
						{
							Name: "raw_io.output_text[failure_summary]",
							Url:  "logdog://logs.chromium.org/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/raw_io.output_text_failure_summary_",
						},
					},
				},
			},
		}
		multiStepBB := &mockBuildsClient{
			getBuild: func(ctx context.Context, in *pb.GetBuildRequest, opts ...grpc.CallOption) (*pb.Build, error) {
				return multiStepBuild, nil
			},
		}

		// 50 pages (~59 KB total) of realistic compiler output containing 3-byte UTF-8 curly quotes (‘ and ’).
		makeLargeLogsClient := func(chunkStr string, totalPages int64, seenByteCounts *[]int32) *mockLogsClient {
			return &mockLogsClient{
				get: func(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
					if seenByteCounts != nil {
						*seenByteCounts = append(*seenByteCounts, in.ByteCount)
					}
					if in.Index >= totalPages {
						return &logdog.GetResponse{}, nil
					}
					resp := &logdog.GetResponse{
						Logs: []*logpb.LogEntry{
							{
								StreamIndex: uint64(in.Index),
								Content: &logpb.LogEntry_Text{
									Text: &logpb.Text{
										Lines: []*logpb.Text_Line{
											{Value: []byte(chunkStr), Delimiter: ""},
										},
									},
								},
							},
						},
					}
					if in.Index == 0 {
						resp.State = &logdog.LogStreamState{TerminalIndex: totalPages - 1}
						resp.Desc = &logpb.LogStreamDescriptor{StreamType: logpb.StreamType_TEXT}
					}
					return resp, nil
				},
			}
		}

		runGet := func(t *testing.T, logsClient logdog.LogsClient, args ...string) []byte {
			t.Helper()
			var out bytes.Buffer
			cmd := LogGetCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*buildLogRun)
			run.buildsClient = multiStepBB
			run.logsClient = logsClient
			run.out = &out
			assert.Loosely(t, run.Flags.Parse(args), should.BeNil)
			assert.Loosely(t, run.Run(nil, run.Flags.Args(), nil), should.Equal(0))
			return out.Bytes()
		}

		compileChunk := strings.Repeat("document_loader.cc:123:5: error: ‘DEFINE_WEAK_IDENTIFIER’ was not declared\n", 15)

		t.Run(`Default stdout caps at 9,500 B, stops early with bounded ByteCount, preserves UTF-8, and prints tail hint`, func(t *testing.T) {
			var byteCounts []int32
			got := string(runGet(t, makeLargeLogsClient(compileChunk, 50, &byteCounts), "-buildid", "8738491827364512345", "-step", "compile"))
			assert.Loosely(t, len(got) <= format.DefaultMaxOutputBytes, should.BeTrue)
			assert.Loosely(t, utf8.ValidString(got), should.BeTrue)
			assert.Loosely(t, got, should.ContainSubstring("output capped at 9.5 KB; pass -o <file> to save the full log, -c <bytes> to adjust limit, or run: luci build log tail -buildid 8738491827364512345 -step compile -log 'raw_io.output_text[failure_summary]' -n 100"))
			// Early termination: <= 10 pages (~10 KB) instead of 50 pages.
			assert.Loosely(t, len(byteCounts) <= 10, should.BeTrue)
			for _, bc := range byteCounts {
				assert.Loosely(t, bc > 0 && bc <= int32((format.DefaultMaxOutputBytes+1)*2), should.BeTrue)
			}

			// Build-level log omits -step from tail hint.
			gotBuild := string(runGet(t, makeLargeLogsClient(compileChunk, 50, nil), "-buildid", "8738491827364512345", "-log", "stdout"))
			assert.Loosely(t, len(gotBuild) <= format.DefaultMaxOutputBytes, should.BeTrue)
			assert.Loosely(t, gotBuild, should.ContainSubstring("luci build log tail -buildid 8738491827364512345 -log stdout -n 100"))
			assert.Loosely(t, gotBuild, should.NotContainSubstring(" -step "))
		})

		t.Run(`Positional LogDog URL counts derived IDs in 9,500 B budget and only appends footer past exact limit`, func(t *testing.T) {
			logDogURL := "https://logs.chromium.org/logs/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/raw_io.output_text_failure_summary_"

			probe := runGet(t, makeLargeLogsClient("x", 1, nil), logDogURL)
			remaining := format.DefaultMaxOutputBytes - (len(probe) - 1)

			exactOut := string(runGet(t, makeLargeLogsClient(strings.Repeat("b", remaining), 1, nil), logDogURL))
			assert.Loosely(t, len(exactOut), should.Equal(format.DefaultMaxOutputBytes))
			assert.Loosely(t, exactOut, should.NotContainSubstring("output capped at 9.5 KB"))

			overOut := string(runGet(t, makeLargeLogsClient(strings.Repeat("b", remaining+1), 1, nil), logDogURL))
			assert.Loosely(t, len(overOut) <= format.DefaultMaxOutputBytes, should.BeTrue)
			assert.Loosely(t, utf8.ValidString(overOut), should.BeTrue)
			assert.Loosely(t, overOut, should.ContainSubstring("Build ID:          8738491827364512345"))
			assert.Loosely(t, overOut, should.ContainSubstring("Step Name:         compile"))
			assert.Loosely(t, overOut, should.ContainSubstring("Log Name:          raw_io.output_text[failure_summary]"))
			assert.Loosely(t, overOut, should.ContainSubstring("output capped at 9.5 KB"))
		})

		t.Run(`StreamType_BINARY and non-UTF-8 text logs preserve raw bytes under -c and default 9.5 KB cap`, func(t *testing.T) {
			raw1k := bytes.Repeat([]byte{0x80}, 1000)
			raw12k := bytes.Repeat([]byte{0x80}, 12000)
			makeRawClient := func(streamType logpb.StreamType, payload []byte) *mockLogsClient {
				entry := &logpb.LogEntry{StreamIndex: 0}
				if streamType == logpb.StreamType_BINARY {
					entry.Content = &logpb.LogEntry_Binary{Binary: &logpb.Binary{Data: payload}}
				} else {
					entry.Content = &logpb.LogEntry_Text{Text: &logpb.Text{Lines: []*logpb.Text_Line{{Value: payload, Delimiter: ""}}}}
				}
				return &mockLogsClient{
					get: func(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
						if in.Index == 0 {
							return &logdog.GetResponse{
								State: &logdog.LogStreamState{TerminalIndex: 0},
								Desc:  &logpb.LogStreamDescriptor{StreamType: streamType},
								Logs:  []*logpb.LogEntry{entry},
							}, nil
						}
						return &logdog.GetResponse{}, nil
					},
				}
			}

			gotExplicit := runGet(t, makeRawClient(logpb.StreamType_BINARY, raw1k), "-buildid", "8738491827364512345", "-step", "compile", "-c", "500")
			assert.Loosely(t, gotExplicit, should.Match(bytes.Repeat([]byte{0x80}, 500)))

			for _, st := range []logpb.StreamType{logpb.StreamType_BINARY, logpb.StreamType_TEXT} {
				gotDefault := runGet(t, makeRawClient(st, raw12k), "-buildid", "8738491827364512345", "-step", "compile")
				assert.Loosely(t, len(gotDefault), should.Equal(format.DefaultMaxOutputBytes))
				assert.Loosely(t, bytes.HasPrefix(gotDefault, bytes.Repeat([]byte{0x80}, 9000)), should.BeTrue)
				assert.Loosely(t, string(gotDefault), should.ContainSubstring("output capped at 9.5 KB"))
			}
		})

		t.Run(`Overrides -o, -c <bytes>, and -c 0 bypass the default 9.5 KB cap`, func(t *testing.T) {
			chunk1000 := strings.Repeat("x", 1000)

			// 1. -o saves full 50,000 bytes without truncation notice
			tmpFile := filepath.Join(t.TempDir(), "full.log")
			runGet(t, makeLargeLogsClient(chunk1000, 50, nil), "-buildid", "8738491827364512345", "-step", "compile", "-o", tmpFile)
			content, err := os.ReadFile(tmpFile)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, len(content), should.Equal(50000))

			// 2. -c 20000 outputs exact 20,000 bytes with bounded ByteCount and no truncation notice
			var byteCounts20k []int32
			got20k := runGet(t, makeLargeLogsClient(chunk1000, 50, &byteCounts20k), "-buildid", "8738491827364512345", "-step", "compile", "-c", "20000")
			assert.Loosely(t, len(got20k), should.Equal(20000))
			assert.Loosely(t, len(byteCounts20k), should.Equal(20))
			for _, bc := range byteCounts20k {
				assert.Loosely(t, bc > 0 && bc <= 40000, should.BeTrue)
			}

			// 3. -c 0 explicitly streams full 50,000 bytes to stdout
			gotZero := runGet(t, makeLargeLogsClient(chunk1000, 50, nil), "-buildid", "8738491827364512345", "-step", "compile", "-c", "0")
			assert.Loosely(t, len(gotZero), should.Equal(50000))
		})
	})

	t.Run(`build log get/head/tail supports standalone LogDog stream URLs without Buildbucket`, func(t *testing.T) {
		standaloneURL := "https://luci-logdog.appspot.com/logs/myproj/swarming/logcats/7c0ffa000b584a10/+/device_logcat?format=raw"
		wantProject := "myproj"
		wantPath := "swarming/logcats/7c0ffa000b584a10/+/device_logcat"

		logcatResp := &logdog.GetResponse{
			State: &logdog.LogStreamState{TerminalIndex: 0},
			Desc:  &logpb.LogStreamDescriptor{StreamType: logpb.StreamType_TEXT},
			Logs: []*logpb.LogEntry{
				{
					StreamIndex: 0,
					Content: &logpb.LogEntry_Text{
						Text: &logpb.Text{
							Lines: []*logpb.Text_Line{
								{Value: []byte("logcat line 1"), Delimiter: "\n"},
								{Value: []byte("logcat line 2"), Delimiter: "\n"},
								{Value: []byte("logcat line 3"), Delimiter: "\n"},
							},
						},
					},
				},
			},
		}

		var getCalled, tailCalled bool
		mockLD := &mockLogsClient{
			get: func(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				getCalled = true
				assert.Loosely(t, in.Project, should.Equal(wantProject))
				assert.Loosely(t, in.Path, should.Equal(wantPath))
				if in.Index == 0 {
					return logcatResp, nil
				}
				return &logdog.GetResponse{}, nil
			},
			tail: func(ctx context.Context, in *logdog.TailRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				tailCalled = true
				assert.Loosely(t, in.Project, should.Equal(wantProject))
				assert.Loosely(t, in.Path, should.Equal(wantPath))
				return logcatResp, nil
			},
		}

		// 1. get (buildsClient is nil — must not call Buildbucket)
		var getOut bytes.Buffer
		getRun := LogGetCmd(base.NewAuthFlags()).CommandRun().(*buildLogRun)
		getRun.logsClient = mockLD
		getRun.out = &getOut
		assert.Loosely(t, getRun.Flags.Parse([]string{standaloneURL}), should.BeNil)
		assert.Loosely(t, getRun.Run(nil, getRun.Flags.Args(), nil), should.Equal(0))
		assert.Loosely(t, getCalled, should.BeTrue)
		assert.Loosely(t, getOut.String(), should.ContainSubstring("LogDog URL:        logdog://luci-logdog.appspot.com/myproj/swarming/logcats/7c0ffa000b584a10/+/device_logcat"))
		assert.Loosely(t, getOut.String(), should.ContainSubstring("logcat line 1\nlogcat line 2\nlogcat line 3\n"))

		// 2. head -n 1
		var headOut bytes.Buffer
		headRun := LogHeadCmd(base.NewAuthFlags()).CommandRun().(*buildLogRun)
		headRun.logsClient = mockLD
		headRun.out = &headOut
		assert.Loosely(t, headRun.Flags.Parse([]string{standaloneURL, "-n", "1"}), should.BeNil)
		assert.Loosely(t, headRun.Run(nil, headRun.Flags.Args(), nil), should.Equal(0))
		assert.Loosely(t, headOut.String(), should.ContainSubstring("logcat line 1\n"))
		assert.Loosely(t, headOut.String(), should.NotContainSubstring("logcat line 2"))

		// 3. tail -n 1
		var tailOut bytes.Buffer
		tailRun := LogTailCmd(base.NewAuthFlags()).CommandRun().(*buildLogRun)
		tailRun.logsClient = mockLD
		tailRun.out = &tailOut
		assert.Loosely(t, tailRun.Flags.Parse([]string{standaloneURL, "-n", "1"}), should.BeNil)
		assert.Loosely(t, tailRun.Run(nil, tailRun.Flags.Args(), nil), should.Equal(0))
		assert.Loosely(t, tailCalled, should.BeTrue)
		assert.Loosely(t, tailOut.String(), should.ContainSubstring("logcat line 3\n"))
		assert.Loosely(t, tailOut.String(), should.NotContainSubstring("logcat line 2"))

		// 4. get default 9.5 KB cap emits standalone URL in tail hint (not -buildid 0)
		largeLD := &mockLogsClient{
			get: func(ctx context.Context, in *logdog.GetRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
				if in.Index == 0 {
					return &logdog.GetResponse{
						State: &logdog.LogStreamState{TerminalIndex: 0},
						Desc:  &logpb.LogStreamDescriptor{StreamType: logpb.StreamType_TEXT},
						Logs: []*logpb.LogEntry{
							{
								StreamIndex: 0,
								Content: &logpb.LogEntry_Text{
									Text: &logpb.Text{
										Lines: []*logpb.Text_Line{{Value: []byte(strings.Repeat("a", 12000)), Delimiter: ""}},
									},
								},
							},
						},
					}, nil
				}
				return &logdog.GetResponse{}, nil
			},
		}
		var capOut bytes.Buffer
		capRun := LogGetCmd(base.NewAuthFlags()).CommandRun().(*buildLogRun)
		capRun.logsClient = largeLD
		capRun.out = &capOut
		assert.Loosely(t, capRun.Flags.Parse([]string{standaloneURL}), should.BeNil)
		assert.Loosely(t, capRun.Run(nil, capRun.Flags.Args(), nil), should.Equal(0))
		assert.Loosely(t, capOut.Len() <= format.DefaultMaxOutputBytes, should.BeTrue)
		assert.Loosely(t, capOut.String(), should.ContainSubstring("luci build log tail logdog://luci-logdog.appspot.com/myproj/swarming/logcats/7c0ffa000b584a10/+/device_logcat -n 100"))
		assert.Loosely(t, capOut.String(), should.NotContainSubstring("-buildid 0"))

		// 5. get with -o saves full standalone log, and -c limits bytes
		tmpFile := filepath.Join(t.TempDir(), "standalone.log")
		outRun := LogGetCmd(base.NewAuthFlags()).CommandRun().(*buildLogRun)
		outRun.logsClient = largeLD
		outRun.out = &bytes.Buffer{}
		assert.Loosely(t, outRun.Flags.Parse([]string{"-o", tmpFile, standaloneURL}), should.BeNil)
		assert.Loosely(t, outRun.Run(nil, outRun.Flags.Args(), nil), should.Equal(0))
		saved, err := os.ReadFile(tmpFile)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(saved), should.Equal(12000))

		var bytesOut bytes.Buffer
		bytesRun := LogGetCmd(base.NewAuthFlags()).CommandRun().(*buildLogRun)
		bytesRun.logsClient = largeLD
		bytesRun.out = &bytesOut
		assert.Loosely(t, bytesRun.Flags.Parse([]string{"-c", "100", standaloneURL}), should.BeNil)
		assert.Loosely(t, bytesRun.Run(nil, bytesRun.Flags.Args(), nil), should.Equal(0))
		assert.Loosely(t, bytesOut.String(), should.ContainSubstring(strings.Repeat("a", 100)))
		assert.Loosely(t, bytesOut.String(), should.NotContainSubstring("output capped at 9.5 KB"))
	})

	t.Run(`Rejects Log.url host not matching infra.logdog.hostname`, func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			buildHost  string
			logURL     string
			wantCode   int
			wantCalled bool
		}{
			{
				name:       "untrusted host",
				buildHost:  "logs.chromium.org",
				logURL:     "logdog://attacker.example/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/stdout",
				wantCode:   1,
				wantCalled: false,
			},
			{
				name:       "different trusted host",
				buildHost:  "luci-logdog-dev.appspot.com",
				logURL:     "logdog://logs.chromium.org/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/stdout",
				wantCode:   1,
				wantCalled: false,
			},
			{
				name:       "missing infra.logdog.hostname",
				buildHost:  "",
				logURL:     "logdog://logs.chromium.org/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/stdout",
				wantCode:   1,
				wantCalled: false,
			},
			{
				name:       "case-insensitive match",
				buildHost:  "logs.chromium.org",
				logURL:     "logdog://LOGS.CHROMIUM.ORG/chromium/buildbucket/cr-buildbucket/8738491827364512345/+/u/compile/stdout",
				wantCode:   0,
				wantCalled: true,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var sawMaskPaths []string
				bb := &mockBuildsClient{
					getBuild: func(ctx context.Context, in *pb.GetBuildRequest, opts ...grpc.CallOption) (*pb.Build, error) {
						sawMaskPaths = in.GetMask().GetFields().GetPaths()
						return &pb.Build{
							Id: 8738491827364512345,
							Infra: &pb.BuildInfra{
								Logdog: &pb.BuildInfra_LogDog{
									Hostname: tc.buildHost,
								},
							},
							Steps: []*pb.Step{
								{
									Name:   "compile",
									Status: pb.Status_FAILURE,
									Logs: []*pb.Log{
										{
											Name: "stdout",
											Url:  tc.logURL,
										},
									},
								},
							},
						}, nil
					},
				}
				logsCalled := false
				ld := &mockLogsClient{
					tail: func(ctx context.Context, in *logdog.TailRequest, opts ...grpc.CallOption) (*logdog.GetResponse, error) {
						logsCalled = true
						return &logdog.GetResponse{
							Logs: []*logpb.LogEntry{makeTextEntry(0, "ok")},
						}, nil
					},
				}
				var out bytes.Buffer
				run := LogTailCmd(base.NewAuthFlags()).CommandRun().(*buildLogRun)
				run.buildsClient = bb
				run.logsClient = ld
				run.out = &out
				assert.Loosely(t, run.Flags.Parse([]string{"-buildid", "8738491827364512345", "-step", "compile", "-log", "stdout"}), should.BeNil)
				assert.Loosely(t, run.Run(nil, run.Flags.Args(), nil), should.Equal(tc.wantCode))
				assert.Loosely(t, sawMaskPaths, should.Contain("infra.logdog.hostname"))
				assert.Loosely(t, logsCalled, should.Equal(tc.wantCalled))
			})
		}
	})
}
