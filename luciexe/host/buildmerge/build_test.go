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

package buildmerge

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/golang/protobuf/ptypes"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	bbpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestSetErrorOnBuild(t *testing.T) {
	t.Parallel()

	t.Run(`basic`, func(t *testing.T) {
		build := &bbpb.Build{
			Output: &bbpb.Build_Output{},
		}
		setErrorOnBuild(build, errors.New("hi"))
		assert.Loosely(t, build, should.Match(&bbpb.Build{
			SummaryMarkdown: "\n\nError in build protocol: hi",
			Status:          bbpb.Status_INFRA_FAILURE,
			Output: &bbpb.Build_Output{
				Status:          bbpb.Status_INFRA_FAILURE,
				SummaryMarkdown: "\n\nError in build protocol: hi",
			},
		}))
	})

	t.Run(`truncated message`, func(t *testing.T) {
		build := &bbpb.Build{
			SummaryMarkdown: strings.Repeat("16 test pattern\n", 256),
			Output:          &bbpb.Build_Output{},
		}
		setErrorOnBuild(build, errors.New("hi"))
		assert.Loosely(t, build.SummaryMarkdown, should.HaveLength(4096))
		assert.Loosely(t, build.SummaryMarkdown, should.HaveSuffix("...\n\nError in build protocol: hi"))
		assert.Loosely(t, build.Output.SummaryMarkdown, should.Equal(build.SummaryMarkdown))
		build.SummaryMarkdown = ""
		build.Output.SummaryMarkdown = ""
		assert.Loosely(t, build, should.Match(&bbpb.Build{
			Status: bbpb.Status_INFRA_FAILURE,
			Output: &bbpb.Build_Output{
				Status: bbpb.Status_INFRA_FAILURE,
			},
		}))
	})

	t.Run(`truncated multi-byte UTF-8 message`, func(t *testing.T) {
		build := &bbpb.Build{
			// addon is 29 bytes so cut lands at 4064; prefix with "x" so each 2-byte
			// "é" starts at an odd offset and cut=4064 lands mid-rune.
			SummaryMarkdown: "x" + strings.Repeat("é", 2048),
			Output:          &bbpb.Build_Output{},
		}
		setErrorOnBuild(build, errors.New("hi"))
		assert.Loosely(t, utf8.ValidString(build.SummaryMarkdown), should.BeTrue)
		assert.Loosely(t, build.SummaryMarkdown, should.HaveLength(4095))
		assert.Loosely(t, build.SummaryMarkdown, should.HaveSuffix("...\n\nError in build protocol: hi"))
		assert.Loosely(t, build.Output.SummaryMarkdown, should.Equal(build.SummaryMarkdown))
		_, err := proto.Marshal(build)
		assert.NoErr(t, err)
		_, err = protojson.Marshal(build)
		assert.NoErr(t, err)
	})

	t.Run(`very long error is bounded and valid UTF-8`, func(t *testing.T) {
		build := &bbpb.Build{
			SummaryMarkdown: "short",
			Output:          &bbpb.Build_Output{},
		}
		setErrorOnBuild(build, errors.New(strings.Repeat("é", 3000)))
		assert.Loosely(t, utf8.ValidString(build.SummaryMarkdown), should.BeTrue)
		assert.Loosely(t, len(build.SummaryMarkdown), should.BeLessThanOrEqual(4096))
		assert.Loosely(t, build.SummaryMarkdown, should.HavePrefix("...\n\nError in build protocol: "))
		assert.Loosely(t, build.SummaryMarkdown, should.HaveSuffix("..."))
		assert.Loosely(t, build.Output.SummaryMarkdown, should.Equal(build.SummaryMarkdown))
	})

	t.Run(`very long error on empty summary has no leading ellipsis`, func(t *testing.T) {
		build := &bbpb.Build{
			Output: &bbpb.Build_Output{},
		}
		setErrorOnBuild(build, errors.New(strings.Repeat("e", 5000)))
		assert.Loosely(t, utf8.ValidString(build.SummaryMarkdown), should.BeTrue)
		assert.Loosely(t, len(build.SummaryMarkdown), should.BeLessThanOrEqual(4096))
		assert.Loosely(t, build.SummaryMarkdown, should.HavePrefix("\n\nError in build protocol: "))
		assert.Loosely(t, build.SummaryMarkdown, should.HaveSuffix("..."))
	})

	t.Run(`sanitizes invalid UTF-8 in summary and error`, func(t *testing.T) {
		build := &bbpb.Build{
			SummaryMarkdown: "bad\xffsummary",
			Output:          &bbpb.Build_Output{},
		}
		setErrorOnBuild(build, errors.New("bad\xfeerr"))
		assert.Loosely(t, utf8.ValidString(build.SummaryMarkdown), should.BeTrue)
		assert.Loosely(t, build.SummaryMarkdown, should.Equal("bad\uFFFDsummary\n\nError in build protocol: bad\uFFFDerr"))
	})
}

func TestProcessFinalBuild(t *testing.T) {
	t.Parallel()
	now, err := ptypes.TimestampProto(testclock.TestRecentTimeLocal)
	assert.Loosely(t, err, should.BeNil)

	t.Run(`empty`, func(t *testing.T) {
		build := &bbpb.Build{
			Output: &bbpb.Build_Output{},
		}
		processFinalBuild(now, build)
		assert.Loosely(t, build, should.Match(&bbpb.Build{
			SummaryMarkdown: ("\n\nError in build protocol: " +
				"Expected a terminal build status, got STATUS_UNSPECIFIED, while top level status is STATUS_UNSPECIFIED."),
			UpdateTime: now,
			EndTime:    now,
			Status:     bbpb.Status_INFRA_FAILURE,
			Output: &bbpb.Build_Output{
				Status: bbpb.Status_INFRA_FAILURE,
				SummaryMarkdown: ("\n\nError in build protocol: " +
					"Expected a terminal build status, got STATUS_UNSPECIFIED, while top level status is STATUS_UNSPECIFIED."),
			},
		}))
	})

	t.Run(`success`, func(t *testing.T) {
		build := &bbpb.Build{
			Status: bbpb.Status_SUCCESS,
			Steps: []*bbpb.Step{
				{Status: bbpb.Status_SUCCESS},
			},
			Output: &bbpb.Build_Output{
				Status: bbpb.Status_SUCCESS,
			},
		}
		processFinalBuild(now, build)
		assert.Loosely(t, build, should.Match(&bbpb.Build{
			UpdateTime: now,
			EndTime:    now,
			Status:     bbpb.Status_SUCCESS,
			Steps: []*bbpb.Step{
				{Status: bbpb.Status_SUCCESS, EndTime: now},
			},
			Output: &bbpb.Build_Output{
				Status: bbpb.Status_SUCCESS,
			},
		}))
	})

	t.Run(`incomplete step`, func(t *testing.T) {
		build := &bbpb.Build{
			Status: bbpb.Status_SUCCESS,
			Steps: []*bbpb.Step{
				{Status: bbpb.Status_SUCCESS},
				{SummaryMarkdown: "hi"},
			},
			Output: &bbpb.Build_Output{
				Status: bbpb.Status_SUCCESS,
			},
		}
		processFinalBuild(now, build)
		assert.Loosely(t, build, should.Match(&bbpb.Build{
			UpdateTime: now,
			EndTime:    now,
			Status:     bbpb.Status_SUCCESS,
			Steps: []*bbpb.Step{
				{Status: bbpb.Status_SUCCESS, EndTime: now},
				{
					Status:          bbpb.Status_CANCELED,
					EndTime:         now,
					SummaryMarkdown: "hi\nstep was never finalized; did the build crash?",
				},
			},
			Output: &bbpb.Build_Output{
				Status: bbpb.Status_SUCCESS,
			},
		}))
	})
}

func TestUpdateStepFromBuild(t *testing.T) {
	now, err := ptypes.TimestampProto(testclock.TestRecentTimeLocal)
	assert.Loosely(t, err, should.BeNil)

	t.Run(`basic`, func(t *testing.T) {
		step := &bbpb.Step{
			Logs: []*bbpb.Log{{Name: "something"}},
		}
		build := &bbpb.Build{
			SummaryMarkdown: "hi",
			Status:          bbpb.Status_FAILURE,
			EndTime:         now,
			Output: &bbpb.Build_Output{
				Logs:   []*bbpb.Log{{Name: "other"}},
				Status: bbpb.Status_FAILURE,
			},
		}
		updateStepFromBuild(step, build)
		assert.Loosely(t, step, should.Match(&bbpb.Step{
			SummaryMarkdown: "hi",
			Status:          bbpb.Status_FAILURE,
			EndTime:         now,
			Logs: []*bbpb.Log{
				{Name: "something"},
				{Name: "other"},
			},
		}))
	})
	t.Run(`step status terminal`, func(t *testing.T) {
		step := &bbpb.Step{
			Status:          bbpb.Status_INFRA_FAILURE,
			SummaryMarkdown: "hi step",
			EndTime:         now,
			Logs:            []*bbpb.Log{{Name: "step something"}},
		}
		build := &bbpb.Build{
			SummaryMarkdown: "hi sub build",
			Status:          bbpb.Status_FAILURE,
			Output: &bbpb.Build_Output{
				Logs:   []*bbpb.Log{{Name: "build other"}},
				Status: bbpb.Status_FAILURE,
			},
		}
		updateStepFromBuild(step, build)
		assert.Loosely(t, step, should.Match(&bbpb.Step{
			SummaryMarkdown: "hi step",
			Status:          bbpb.Status_INFRA_FAILURE,
			EndTime:         now,
			Logs: []*bbpb.Log{
				{Name: "step something"},
			},
		}))
	})
}

func TestUpdateBaseFromUserbuild(t *testing.T) {
	now, err := ptypes.TimestampProto(testclock.TestRecentTimeLocal)
	assert.Loosely(t, err, should.BeNil)

	t.Run(`basic`, func(t *testing.T) {
		base := &bbpb.Build{
			Steps: []*bbpb.Step{{Name: "sup"}},
		}
		build := &bbpb.Build{
			SummaryMarkdown: "hi",
			Status:          bbpb.Status_CANCELED,
			StatusDetails: &bbpb.StatusDetails{
				Timeout: &bbpb.StatusDetails_Timeout{},
			},
			UpdateTime: now,
			EndTime:    now,
			Tags: []*bbpb.StringPair{
				{Key: "hi", Value: "there"},
			},
			Output: &bbpb.Build_Output{
				Logs:   []*bbpb.Log{{Name: "other"}},
				Status: bbpb.Status_CANCELED,
				StatusDetails: &bbpb.StatusDetails{
					Timeout: &bbpb.StatusDetails_Timeout{},
				},
			},
		}
		buildClone := proto.Clone(build).(*bbpb.Build)
		buildClone.Steps = append(buildClone.Steps, &bbpb.Step{Name: "sup"})
		updateBaseFromUserBuild(base, build)
		assert.Loosely(t, base, should.Match(buildClone))
	})

	t.Run(`nil build`, func(t *testing.T) {
		base := &bbpb.Build{
			Steps:           []*bbpb.Step{{Name: "sup"}},
			SummaryMarkdown: "hi",
		}
		baseClone := proto.Clone(base).(*bbpb.Build)
		updateBaseFromUserBuild(base, nil)
		assert.Loosely(t, base, should.Match(baseClone))
	})

	t.Run(`output is merged`, func(t *testing.T) {
		base := &bbpb.Build{
			Output: &bbpb.Build_Output{
				Logs: []*bbpb.Log{
					{Name: "hello"},
				},
			},
		}
		updateBaseFromUserBuild(base, &bbpb.Build{
			Output: &bbpb.Build_Output{
				Logs: []*bbpb.Log{
					{Name: "world"},
				},
			},
		})
		assert.Loosely(t, base, should.Match(&bbpb.Build{
			Output: &bbpb.Build_Output{
				Logs: []*bbpb.Log{
					{Name: "hello"},
					{Name: "world"},
				},
			},
		}))
	})
}

func TestUpdateBuildFromGlobalSubBuild(t *testing.T) {
	t.Run(`empty parent`, func(t *testing.T) {
		t.Run(`empty child`, func(t *testing.T) {
			base := &bbpb.Build{}
			sub := &bbpb.Build{}
			updateOutputProperties(base, sub, []string{""})
			assert.Loosely(t, base, should.Match(&bbpb.Build{}))
		})

		t.Run(`properties`, func(t *testing.T) {
			base := &bbpb.Build{}
			sub := &bbpb.Build{}
			s, err := structpb.NewStruct(map[string]any{
				"hello": "world",
				"this":  100,
			})
			assert.Loosely(t, err, should.BeNil)
			sub.Output = &bbpb.Build_Output{Properties: s}
			updateOutputProperties(base, sub, []string{""})
			m := base.Output.Properties.AsMap()
			assert.Loosely(t, m, should.Match(map[string]any{
				"hello": "world",
				"this":  100.0, // because JSON semantics
			}))
		})
	})

	t.Run(`populated parent`, func(t *testing.T) {
		setup := func(t *testing.T) (*bbpb.Build, *bbpb.Build, *structpb.Struct) {
			t.Helper()
			s, err := structpb.NewStruct(map[string]any{
				"hello": "world",
				"this":  100,
			})
			assert.Loosely(t, err, should.BeNil)
			base := &bbpb.Build{
				Output: &bbpb.Build_Output{
					Properties: s,
				},
			}
			sub := &bbpb.Build{}
			return base, sub, s
		}

		t.Run(`empty child`, func(t *testing.T) {
			base, sub, s := setup(t)
			updateOutputProperties(base, sub, []string{""})
			assert.Loosely(t, base, should.Match(&bbpb.Build{
				Output: &bbpb.Build_Output{
					Properties: s,
				},
			}))
		})

		t.Run(`properties`, func(t *testing.T) {
			base, sub, _ := setup(t)
			sSub, err := structpb.NewStruct(map[string]any{
				"newkey": "yes",
				"hello":  "replacement",
			})
			assert.Loosely(t, err, should.BeNil)
			sub.Output = &bbpb.Build_Output{Properties: sSub}
			updateOutputProperties(base, sub, []string{""})

			sNew, err := structpb.NewStruct(map[string]any{
				"hello":  "replacement",
				"this":   100,
				"newkey": "yes",
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, base, should.Match(&bbpb.Build{
				Output: &bbpb.Build_Output{
					Properties: sNew,
				},
			}))
		})
	})

	t.Run(`deep path`, func(t *testing.T) {
		base := &bbpb.Build{}
		sub := &bbpb.Build{}
		s, err := structpb.NewStruct(map[string]any{
			"hello": "world",
			"this":  100,
		})
		assert.Loosely(t, err, should.BeNil)
		base.Output = &bbpb.Build_Output{
			Properties: s,
		}
		sub.Output = &bbpb.Build_Output{
			Properties: proto.Clone(s).(*structpb.Struct),
		}

		sNew, err := structpb.NewStruct(map[string]any{
			"hello": "world",
			"this":  100,
			"a": map[string]any{
				"b": map[string]any{
					"c": map[string]any{
						"hello": "world",
						"this":  100,
					},
				},
			},
		})

		updateOutputProperties(base, sub, []string{"a", "b", "c"})
		assert.Loosely(t, base, should.Match(&bbpb.Build{
			Output: &bbpb.Build_Output{
				Properties: sNew,
			},
		}))
	})
}
