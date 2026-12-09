// Copyright 2023 The LUCI Authors.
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

func TestRequestShowParse(t *testing.T) {
	t.Parallel()

	expectErr := func(t *testing.T, argv []string, errLike string) {
		t.Helper()
		_, code, _, stderr := SubcommandTest(
			context.Background(),
			CmdRequestShow,
			append([]string{"-server", "example.com"}, argv...),
			nil, nil,
		)
		assert.Loosely(t, code, should.Equal(1))
		assert.Loosely(t, stderr, should.ContainSubstring(errLike))
	}

	t.Run(`Need an arg`, func(t *testing.T) {
		expectErr(t, nil, "expecting exactly 1 argument")
	})

	t.Run(`At most one arg`, func(t *testing.T) {
		expectErr(t, []string{"aaaa", "bbbb"}, "expecting exactly 1 argument")
	})
}

func TestRequestShow(t *testing.T) {
	t.Parallel()

	service := &swarmingtest.Client{
		TaskRequestMock: func(ctx context.Context, s string) (*swarmingpb.TaskRequestResponse, error) {
			assert.Loosely(t, s, should.Equal("aaaa"))
			return &swarmingpb.TaskRequestResponse{
				TaskId:       "aaaa",
				ParentTaskId: "bbbb",
			}, nil
		},
	}

	_, code, stdout, _ := SubcommandTest(
		context.Background(),
		CmdRequestShow,
		[]string{"-server", "example.com", "aaaa"},
		nil, service,
	)
	assert.Loosely(t, code, should.BeZero)
	assert.Loosely(t, stdout, should.Equal(`{
 "task_id": "aaaa",
 "parent_task_id": "bbbb"
}
`))
}
