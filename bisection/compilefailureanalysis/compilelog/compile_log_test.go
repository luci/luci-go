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

package compilelog

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/golang/mock/gomock"

	bbpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"

	"go.chromium.org/luci/bisection/internal/buildbucket"
	"go.chromium.org/luci/bisection/internal/logdog"
	"go.chromium.org/luci/bisection/model"
)

func TestGetCompileLogs(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) context.Context {
		t.Helper()
		c := memory.Use(context.Background())

		// Setup mock
		ctl := gomock.NewController(t)
		t.Cleanup(ctl.Finish)
		mc := buildbucket.NewMockedClient(c, ctl)
		c = mc.Ctx
		c = logdog.MockClientContext(c, map[string]string{
			"https://logs.chromium.org/logs/ninja_log":       "ninja_log",
			"https://logs.chromium.org/logs/stdout_log":      "stdout_log",
			"https://logs.chromium.org/logs/failure_summary": "failure_summary_log",
		})
		res := &bbpb.Build{
			Steps: []*bbpb.Step{
				{
					// This step should be skipped because it's successful
					Name:   "generate_build_files",
					Status: bbpb.Status_SUCCESS,
					Logs: []*bbpb.Log{
						{
							Name:    "stdout",
							ViewUrl: "https://logs.chromium.org/logs/generate_stdout",
						},
					},
				},
				{
					// This step should be processed because it failed
					Name:   "compile",
					Status: bbpb.Status_FAILURE,
					Logs: []*bbpb.Log{
						{
							Name:    "json.output[failure_summary]",
							ViewUrl: "https://logs.chromium.org/logs/failure_summary",
						},
						{
							Name:    "json.output[ninja_info]",
							ViewUrl: "https://logs.chromium.org/logs/ninja_log",
						},
						{
							Name:    "stdout",
							ViewUrl: "https://logs.chromium.org/logs/stdout_log",
						},
					},
				},
			},
		}
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(res, nil).AnyTimes()
		return c
	}

	t.Run("GetCompileLog", func(t *testing.T) {
		c := setup(t)
		ninjaLogJson := map[string]any{
			"failures": []any{
				map[string]any{
					"dependencies": []string{"d1", "d2"},
					"output":       "/opt/s/w/ir/cache/goma/client/gomacc blah blah...",
					"output_nodes": []string{"n1", "n2"},
					"rule":         "CXX",
				},
			},
		}
		ninjaLogStr, err := json.Marshal(ninjaLogJson)
		assert.Loosely(t, err, should.BeNil)

		c = logdog.MockClientContext(c, map[string]string{
			"https://logs.chromium.org/logs/failure_summary": "failure_summary_log",
			"https://logs.chromium.org/logs/ninja_log":       string(ninjaLogStr),
			"https://logs.chromium.org/logs/stdout_log":      "stdout_log",
		})
		logs, err := GetCompileLogs(c, 12345)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, *logs, should.Match(model.CompileLogs{
			FailureSummaryLog: "failure_summary_log",
			NinjaLog: &model.NinjaLog{
				Failures: []*model.NinjaLogFailure{
					{
						Dependencies: []string{"d1", "d2"},
						Output:       "/opt/s/w/ir/cache/goma/client/gomacc blah blah...",
						OutputNodes:  []string{"n1", "n2"},
						Rule:         "CXX",
					},
				},
			},
			StdOutLog: "stdout_log",
		}))
	})
	t.Run("GetCompileLog failed", func(t *testing.T) {
		c := setup(t)
		c = logdog.MockClientContext(c, map[string]string{})
		_, err := GetCompileLogs(c, 12345)
		assert.Loosely(t, err, should.NotBeNil)
	})
}

func TestGetFailedTargets(t *testing.T) {
	t.Parallel()

	t.Run("No Ninja log", func(t *testing.T) {
		compileLogs := &model.CompileLogs{}
		assert.Loosely(t, GetFailedTargets(compileLogs), should.Match([]string{}))
	})

	t.Run("Have Ninja log", func(t *testing.T) {
		compileLogs := &model.CompileLogs{
			NinjaLog: &model.NinjaLog{
				Failures: []*model.NinjaLogFailure{
					{
						OutputNodes: []string{"node1", "node2"},
					},
					{
						OutputNodes: []string{"node3", "node4"},
					},
				},
			},
		}
		assert.Loosely(t, GetFailedTargets(compileLogs), should.Match([]string{"node1", "node2", "node3", "node4"}))
	})
}
