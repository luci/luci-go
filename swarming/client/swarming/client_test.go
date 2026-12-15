// Copyright 2024 The LUCI Authors.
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

package swarming

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"

	swarmingpb "go.chromium.org/luci/swarming/proto/api_v2"
	swarminggrpcpb "go.chromium.org/luci/swarming/proto/api_v2/grpcpb"
)

func TestTaskResults(t *testing.T) {
	t.Parallel()

	genTasks := func(start, count int) (out []string) {
		for i := range count {
			out = append(out, fmt.Sprintf("task-%d", start+i))
		}
		return
	}

	getTaskIDs := func(res []ResultOrErr) (out []string) {
		for _, r := range res {
			if r.Err != nil {
				out = append(out, "error")
			} else {
				out = append(out, r.Result.TaskId)
			}
		}
		return
	}

	setup := func(t *testing.T) (context.Context, *mockedTasksClient, *swarmingServiceImpl, []string) {
		t.Helper()
		ctx := context.Background()
		mockedRPC := &mockedTasksClient{}
		impl := &swarmingServiceImpl{tasksClient: mockedRPC}
		taskIDs := genTasks(0, 1100) // 3 calls: 500 + 500 + 100
		return ctx, mockedRPC, impl, taskIDs
	}

	t.Run("OK", func(t *testing.T) {
		ctx, mockedRPC, impl, taskIDs := setup(t)
		res, err := impl.TaskResults(ctx, taskIDs, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, getTaskIDs(res), should.Match(taskIDs))

		// No overlaps between calls. Requested all tasks. Note that the order of
		// calls is non-deterministic due to use of goroutines.
		seen := stringset.New(0)
		assert.Loosely(t, mockedRPC.calls, should.HaveLength(3))
		for _, call := range mockedRPC.calls {
			assert.Loosely(t, len(call) == 500 || len(call) == 100, should.BeTrue)
			for _, taskID := range call {
				assert.Loosely(t, seen.Add(taskID), should.BeTrue)
			}
		}
		assert.Loosely(t, seen.Len(), should.Equal(1100))
	})

	t.Run("RPC error", func(t *testing.T) {
		ctx, mockedRPC, impl, taskIDs := setup(t)
		// Make one of RPCs fail. It should abort everything.
		mockedRPC.errs = []error{status.Errorf(codes.PermissionDenied, "boom")}
		res, err := impl.TaskResults(ctx, taskIDs, nil)
		assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.Loosely(t, res, should.BeNil)
	})
}

type mockedTasksClient struct {
	swarminggrpcpb.TasksClient

	m     sync.Mutex
	calls [][]string
	errs  []error
}

func (c *mockedTasksClient) BatchGetResult(ctx context.Context, in *swarmingpb.BatchGetResultRequest, opts ...grpc.CallOption) (*swarmingpb.BatchGetResultResponse, error) {
	c.m.Lock()
	c.calls = append(c.calls, in.TaskIds)
	var err error
	if len(c.errs) != 0 {
		err, c.errs = c.errs[0], c.errs[1:]
	}
	c.m.Unlock()

	if err != nil {
		return nil, err
	}

	out := make([]*swarmingpb.BatchGetResultResponse_ResultOrError, len(in.TaskIds))
	for i, taskID := range in.TaskIds {
		out[i] = &swarmingpb.BatchGetResultResponse_ResultOrError{
			TaskId: taskID,
			Outcome: &swarmingpb.BatchGetResultResponse_ResultOrError_Result{
				Result: &swarmingpb.TaskResultResponse{
					TaskId: taskID,
					State:  swarmingpb.TaskState_COMPLETED,
				},
			},
		}
	}

	return &swarmingpb.BatchGetResultResponse{Results: out}, nil
}
