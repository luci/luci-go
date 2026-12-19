// Copyright 2019 The LUCI Authors.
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

package protoutil

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	pb "go.chromium.org/luci/buildbucket/proto"
)

func TestTimestamps(t *testing.T) {
	t.Parallel()

	build := &pb.Build{
		CreateTime: &timestamppb.Timestamp{Seconds: 1000},
		StartTime:  &timestamppb.Timestamp{Seconds: 1010},
		EndTime:    &timestamppb.Timestamp{Seconds: 1030},
	}
	dur, ok := SchedulingDuration(build)
	assert.Loosely(t, ok, should.BeTrue)
	assert.Loosely(t, dur, should.Equal(10*time.Second))

	dur, ok = RunDuration(build)
	assert.Loosely(t, ok, should.BeTrue)
	assert.Loosely(t, dur, should.Equal(20*time.Second))
}

func TestSetStatus(t *testing.T) {
	t.Parallel()

	now := testclock.TestRecentTimeUTC

	t.Run("STARTED", func(t *testing.T) {
		build := &pb.Build{}
		SetStatus(now, build, pb.Status_STARTED)
		assert.Loosely(t, build, should.Match(&pb.Build{
			Status:     pb.Status_STARTED,
			StartTime:  timestamppb.New(now),
			UpdateTime: timestamppb.New(now),
		}))

		t.Run("no-op", func(t *testing.T) {
			SetStatus(now.Add(time.Minute), build, pb.Status_STARTED)
			assert.Loosely(t, build, should.Match(&pb.Build{
				Status:     pb.Status_STARTED,
				StartTime:  timestamppb.New(now),
				UpdateTime: timestamppb.New(now),
			}))
		})
	})

	t.Run("CANCELED", func(t *testing.T) {
		build := &pb.Build{}
		SetStatus(now, build, pb.Status_CANCELED)
		assert.Loosely(t, build, should.Match(&pb.Build{
			Status:     pb.Status_CANCELED,
			UpdateTime: timestamppb.New(now),
			EndTime:    timestamppb.New(now),
		}))
	})
}

func TestExePayloadPath(t *testing.T) {
	t.Parallel()

	t.Run("from agent.purposes", func(t *testing.T) {
		b := &pb.Build{
			Infra: &pb.BuildInfra{
				Buildbucket: &pb.BuildInfra_Buildbucket{
					Agent: &pb.BuildInfra_Buildbucket_Agent{
						Purposes: map[string]pb.BuildInfra_Buildbucket_Agent_Purpose{
							"kitchen-checkout": pb.BuildInfra_Buildbucket_Agent_PURPOSE_EXE_PAYLOAD,
						},
					},
				},
			},
		}
		assert.Loosely(t, ExePayloadPath(b), should.Equal("kitchen-checkout"))
	})

	t.Run("from bbagent", func(t *testing.T) {
		b := &pb.Build{
			Infra: &pb.BuildInfra{
				Bbagent: &pb.BuildInfra_BBAgent{
					CacheDir:    "cache",
					PayloadPath: "kitchen-checkout",
				},
			},
		}
		assert.Loosely(t, ExePayloadPath(b), should.Equal("kitchen-checkout"))
	})
}

func TestMergeSummary(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		build    *pb.Build
		expected string
	}{
		{
			name: "No cancel message",
			build: &pb.Build{
				SummaryMarkdown: "summary",
			},
			expected: "summary",
		},
		{
			name: "No summary message",
			build: &pb.Build{
				CancellationMarkdown: "cancellation",
			},
			expected: "cancellation",
		},
		{
			name: "Summary and cancel message",
			build: &pb.Build{
				SummaryMarkdown:      "summary",
				CancellationMarkdown: "cancellation",
			},
			expected: "summary\ncancellation",
		},
		{
			name: "Summary and task message",
			build: &pb.Build{
				SummaryMarkdown: "summary",
				Infra: &pb.BuildInfra{
					Backend: &pb.BuildInfra_Backend{
						Task: &pb.Task{
							SummaryMarkdown: "bot_died",
						},
					},
				},
			},
			expected: "summary\nbot_died",
		},
		{
			name:     "Neither summary nor CancelMessage",
			build:    &pb.Build{},
			expected: "",
		},
		{
			name: "merged summary too long",
			build: &pb.Build{
				SummaryMarkdown: strings.Repeat("l", SummaryMarkdownMaxLength+1),
			},
			expected: strings.Repeat("l", SummaryMarkdownMaxLength-3) + "...",
		},
		{
			name: "merged summary splits 2-byte UTF-8 rune",
			build: &pb.Build{
				// 2000 * 2 = 4000 bytes; joined with "\ny" exceeds limit and byte 3997
				// lands inside a 2-byte rune ("é" = 0xc3 0xa9).
				SummaryMarkdown: strings.Repeat("é", SummaryMarkdownMaxLength/2),
				Output: &pb.Build_Output{
					SummaryMarkdown: "y",
				},
			},
			expected: strings.Repeat("é", (SummaryMarkdownMaxLength-3)/2) + "...",
		},
		{
			name: "merged summary splits 3-byte UTF-8 rune",
			build: &pb.Build{
				// "中" is 3 bytes; prefix "aa" shifts byte 3997 to offset +2 inside a rune.
				SummaryMarkdown: "aa" + strings.Repeat("中", SummaryMarkdownMaxLength/3),
				Output: &pb.Build_Output{
					SummaryMarkdown: "y",
				},
			},
			expected: "aa" + strings.Repeat("中", (SummaryMarkdownMaxLength-5)/3) + "...",
		},
		{
			name: "merged summary splits 4-byte UTF-8 rune",
			build: &pb.Build{
				// "😀" is 4 bytes; prefix "aa" shifts byte 3997 to offset +3 inside a rune.
				SummaryMarkdown:      "aa" + strings.Repeat("😀", SummaryMarkdownMaxLength/4),
				CancellationMarkdown: "cancel",
			},
			expected: "aa" + strings.Repeat("😀", (SummaryMarkdownMaxLength-5)/4) + "...",
		},
		{
			name: "merged summary lands exactly on rune start",
			build: &pb.Build{
				// "a" + 1333 * 3 = 4000 bytes; joined with "\ny" exceeds limit and byte
				// 3997 (1 + 1332*3) is the start of the next rune.
				SummaryMarkdown: "a" + strings.Repeat("中", SummaryMarkdownMaxLength/3),
				Output: &pb.Build_Output{
					SummaryMarkdown: "y",
				},
			},
			expected: "a" + strings.Repeat("中", (SummaryMarkdownMaxLength-4)/3) + "...",
		},
		{
			name: "merged summary sanitizes invalid UTF-8",
			build: &pb.Build{
				SummaryMarkdown: "bad\xffutf8",
			},
			expected: "bad\uFFFDutf8",
		},
		{
			name: "merged summary sanitizes invalid UTF-8 expanding past limit",
			build: &pb.Build{
				// 3996 + 1 + 2 = 3999 bytes raw; "\xff" expands to 3-byte "\uFFFD" -> 4001 bytes.
				SummaryMarkdown: strings.Repeat("a", SummaryMarkdownMaxLength-4) + "\xffbb",
			},
			expected: strings.Repeat("a", SummaryMarkdownMaxLength-4) + "...",
		},
		{
			name: "Summary duplication",
			build: &pb.Build{
				SummaryMarkdown: "summary",
				Output: &pb.Build_Output{
					SummaryMarkdown: "summary",
				},
				CancellationMarkdown: "cancellation",
			},
			expected: "summary\ncancellation",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MergeSummary(tc.build)
			assert.Loosely(t, got, should.Equal(tc.expected))
			assert.Loosely(t, len(got), should.BeLessThanOrEqual(SummaryMarkdownMaxLength))
			assert.Loosely(t, utf8.ValidString(got), should.BeTrue)
			b := &pb.Build{SummaryMarkdown: got}
			_, err := proto.Marshal(b)
			assert.NoErr(t, err)
			_, err = protojson.Marshal(b)
			assert.NoErr(t, err)
		})
	}
}

func TestBotDimensions(t *testing.T) {
	t.Parallel()

	botDims := []*pb.StringPair{
		{
			Key:   "cpu",
			Value: "x86",
		},
		{
			Key:   "cpu",
			Value: "x86-64",
		},
		{
			Key:   "os",
			Value: "Linux",
		},
	}

	t.Run("build on swarming", func(t *testing.T) {
		b := &pb.Build{
			Infra: &pb.BuildInfra{
				Swarming: &pb.BuildInfra_Swarming{
					BotDimensions: botDims,
				},
			},
		}
		assert.Loosely(t, MustBotDimensions(b), should.Match(botDims))
	})

	t.Run("build on backend", func(t *testing.T) {
		b := &pb.Build{
			Infra: &pb.BuildInfra{
				Backend: &pb.BuildInfra_Backend{
					Task: &pb.Task{
						Details: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"bot_dimensions": {
									Kind: &structpb.Value_StructValue{
										StructValue: &structpb.Struct{
											Fields: map[string]*structpb.Value{
												"cpu": {
													Kind: &structpb.Value_ListValue{
														ListValue: &structpb.ListValue{
															Values: []*structpb.Value{
																{Kind: &structpb.Value_StringValue{StringValue: "x86"}},
																{Kind: &structpb.Value_StringValue{StringValue: "x86-64"}},
															},
														},
													},
												},
												"os": {
													Kind: &structpb.Value_ListValue{
														ListValue: &structpb.ListValue{
															Values: []*structpb.Value{
																{Kind: &structpb.Value_StringValue{StringValue: "Linux"}},
															},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		}
		assert.Loosely(t, MustBotDimensions(b), should.Match(botDims))
	})
}

func TestAddBotDimensionsToTaskDetails(t *testing.T) {
	t.Parallel()
	t.Run("with empty details", func(t *testing.T) {
		botDims := []*pb.StringPair{
			{
				Key:   "cpu",
				Value: "x86",
			},
			{
				Key:   "cpu",
				Value: "x86-64",
			},
			{
				Key:   "os",
				Value: "Linux",
			},
		}
		expected := &structpb.Struct{
			Fields: map[string]*structpb.Value{
				"bot_dimensions": {
					Kind: &structpb.Value_StructValue{
						StructValue: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"cpu": {
									Kind: &structpb.Value_ListValue{
										ListValue: &structpb.ListValue{
											Values: []*structpb.Value{
												{Kind: &structpb.Value_StringValue{StringValue: "x86"}},
												{Kind: &structpb.Value_StringValue{StringValue: "x86-64"}},
											},
										},
									},
								},
								"os": {
									Kind: &structpb.Value_ListValue{
										ListValue: &structpb.ListValue{
											Values: []*structpb.Value{
												{Kind: &structpb.Value_StringValue{StringValue: "Linux"}},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		}
		actual, err := AddBotDimensionsToTaskDetails(botDims, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, actual, should.Match(expected))
	})
	t.Run("with existing details", func(t *testing.T) {
		botDims := []*pb.StringPair{
			{
				Key:   "cpu",
				Value: "x86",
			},
			{
				Key:   "cpu",
				Value: "x86-64",
			},
			{
				Key:   "os",
				Value: "Linux",
			},
		}
		details := &structpb.Struct{
			Fields: map[string]*structpb.Value{
				"a": {
					Kind: &structpb.Value_StringValue{StringValue: "x86"},
				},
			},
		}
		expected := &structpb.Struct{
			Fields: map[string]*structpb.Value{
				"a": {
					Kind: &structpb.Value_StringValue{StringValue: "x86"},
				},
				"bot_dimensions": {
					Kind: &structpb.Value_StructValue{
						StructValue: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"cpu": {
									Kind: &structpb.Value_ListValue{
										ListValue: &structpb.ListValue{
											Values: []*structpb.Value{
												{Kind: &structpb.Value_StringValue{StringValue: "x86"}},
												{Kind: &structpb.Value_StringValue{StringValue: "x86-64"}},
											},
										},
									},
								},
								"os": {
									Kind: &structpb.Value_ListValue{
										ListValue: &structpb.ListValue{
											Values: []*structpb.Value{
												{Kind: &structpb.Value_StringValue{StringValue: "Linux"}},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		}
		actual, err := AddBotDimensionsToTaskDetails(botDims, details)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, actual, should.Match(expected))
	})
}
