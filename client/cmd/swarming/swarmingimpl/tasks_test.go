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

package swarmingimpl

import (
	"context"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/swarming/client/swarming/swarmingtest"
	swarmingpb "go.chromium.org/luci/swarming/proto/api_v2"
)

func TestTasksParse(t *testing.T) {
	t.Parallel()

	expectErr := func(t *testing.T, argv []string, errLike string) {
		t.Helper()
		_, code, _, stderr := SubcommandTest(
			context.Background(),
			CmdTasks,
			append([]string{"-server", "example.com"}, argv...),
			nil, nil,
		)
		assert.Loosely(t, code, should.Equal(1))
		assert.Loosely(t, stderr, should.ContainSubstring(errLike))
	}

	t.Run(`Make sure that Parse fails with zero -limit.`, func(t *testing.T) {
		expectErr(t, []string{"-limit", "0"}, "must be positive")
		expectErr(t, []string{"-limit", "-1"}, "must be positive")
	})

	t.Run(`Make sure that Parse requires positive -start with -count.`, func(t *testing.T) {
		expectErr(t, []string{"-count"}, "provide -start")
		expectErr(t, []string{"-count", "-start", "0"}, "provide -start")
		expectErr(t, []string{"-count", "-start", "-1"}, "provide -start")
	})

	t.Run(`Make sure that Parse forbids -field or -limit to be used with -count.`, func(t *testing.T) {
		expectErr(t, []string{"-count", "-start", "1337", "-field", "items/task_id"}, "-field cannot")
		expectErr(t, []string{"-count", "-start", "1337", "-limit", "100"}, "-limit cannot")
	})
}

func TestTasksOutput(t *testing.T) {
	t.Parallel()

	newService := func(t *testing.T) *swarmingtest.Client {
		return &swarmingtest.Client{
			ListTasksMock: func(ctx context.Context, i int32, f float64, sq swarmingpb.StateQuery, s []string) ([]*swarmingpb.TaskResultResponse, error) {
				assert.Loosely(t, s, should.Match([]string{"t:1", "t:2"}))
				assert.Loosely(t, swarmingpb.StateQuery_QUERY_PENDING, should.Equal(sq))
				return []*swarmingpb.TaskResultResponse{
					{TaskId: "task1"},
					{TaskId: "task2"},
				}, nil
			},
			CountTasksMock: func(ctx context.Context, f float64, sq swarmingpb.StateQuery, s []string) (*swarmingpb.TasksCount, error) {
				return &swarmingpb.TasksCount{
					Count: 123,
				}, nil
			},
		}
	}

	t.Run(`Listing tasks`, func(t *testing.T) {
		_, code, stdout, _ := SubcommandTest(
			context.Background(),
			CmdTasks,
			[]string{"-server", "example.com", "-state", "pending", "-tag", "t:1", "-tag", "t:2"},
			nil, newService(t),
		)
		assert.Loosely(t, code, should.BeZero)
		assert.Loosely(t, stdout, should.Equal(`[
 {
  "task_id": "task1"
 },
 {
  "task_id": "task2"
 }
]
`))
	})

	t.Run(`Counting tasks`, func(t *testing.T) {
		_, code, stdout, _ := SubcommandTest(
			context.Background(),
			CmdTasks,
			[]string{"-server", "example.com", "-count", "-start", "12345"},
			nil, newService(t),
		)
		assert.Loosely(t, code, should.BeZero)
		assert.Loosely(t, stdout, should.Equal(`{
 "count": 123
}
`))
	})
}
