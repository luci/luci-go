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

package swarming

import (
	"context"
	"fmt"
	"math/rand"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/data/rand/mathrand"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	swarmingpb "go.chromium.org/luci/swarming/proto/api_v2"
)

func TestGetOne(t *testing.T) {
	t.Parallel()

	const doneTaskID = "done"
	const doneLaterID = "later"
	const doneNever = "never"
	const fatalTaskID = "fatal"

	client := clientMock{
		taskResultMock: func(ctx context.Context, taskID string, fields *TaskResultFields) (*swarmingpb.TaskResultResponse, error) {
			state := swarmingpb.TaskState_PENDING
			switch {
			case taskID == doneTaskID:
				state = swarmingpb.TaskState_COMPLETED
			case taskID == doneLaterID && clock.Since(ctx, testclock.TestRecentTimeUTC) > time.Hour:
				state = swarmingpb.TaskState_COMPLETED
			case taskID == fatalTaskID:
				return nil, status.Errorf(codes.PermissionDenied, "boo")
			}
			return &swarmingpb.TaskResultResponse{
				TaskId: taskID,
				State:  state,
			}, nil
		},
	}

	setup := func(t *testing.T) (context.Context, *int) {
		t.Helper()
		sleeps := 0
		contextTimeout := 2 * time.Hour
		ctx := mockContext(&sleeps, &contextTimeout, nil)
		return ctx, &sleeps
	}

	t.Run("Already done task: Wait", func(t *testing.T) {
		ctx, sleeps := setup(t)
		res, err := GetOne(ctx, client, doneTaskID, nil, WaitAll)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.State, should.Equal(swarmingpb.TaskState_COMPLETED))
		assert.Loosely(t, *sleeps, should.BeZero)
	})

	t.Run("Already done task: Poll", func(t *testing.T) {
		ctx, sleeps := setup(t)
		res, err := GetOne(ctx, client, doneTaskID, nil, NoWait)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.State, should.Equal(swarmingpb.TaskState_COMPLETED))
		assert.Loosely(t, *sleeps, should.BeZero)
	})

	t.Run("Pending task: Wait", func(t *testing.T) {
		ctx, sleeps := setup(t)
		res, err := GetOne(ctx, client, doneLaterID, nil, WaitAll)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.State, should.Equal(swarmingpb.TaskState_COMPLETED))
		assert.Loosely(t, *sleeps, should.Equal(254)) // ~= 1h / 15s sans ramp up and random
	})

	t.Run("Pending task: Poll", func(t *testing.T) {
		ctx, sleeps := setup(t)
		res, err := GetOne(ctx, client, doneLaterID, nil, NoWait)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.State, should.Equal(swarmingpb.TaskState_PENDING))
		assert.Loosely(t, *sleeps, should.BeZero)
	})

	t.Run("Context canceled while waiting", func(t *testing.T) {
		ctx, sleeps := setup(t)
		res, err := GetOne(ctx, client, doneNever, nil, WaitAll)
		assert.Loosely(t, err, should.Equal(context.Canceled))
		assert.Loosely(t, res.State, should.Equal(swarmingpb.TaskState_PENDING))
		assert.Loosely(t, *sleeps, should.Equal(459)) // ~= 2h / 15s sans ramp up and random
	})

	t.Run("Fatal RPC failure", func(t *testing.T) {
		ctx, sleeps := setup(t)
		res, err := GetOne(ctx, client, fatalTaskID, nil, WaitAll)
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, res, should.BeNil)
		assert.Loosely(t, *sleeps, should.BeZero)
	})
}

func TestGetMany(t *testing.T) {
	t.Parallel()

	type stateOrErr struct {
		state swarmingpb.TaskState
		err   codes.Code
	}

	type testEnv struct {
		ctx          context.Context
		sleeps       int
		onSleep      func()
		mockedState  map[string]swarmingpb.TaskState
		mockedErr    map[string]codes.Code
		mockedRPCErr codes.Code
		call         func(ctx context.Context, taskIDs []string, mode WaitMode) map[string]stateOrErr
	}

	setup := func(t *testing.T) *testEnv {
		t.Helper()
		env := &testEnv{
			onSleep:      func() {},
			mockedState:  map[string]swarmingpb.TaskState{},
			mockedErr:    map[string]codes.Code{},
			mockedRPCErr: codes.OK,
		}
		contextTimeout := 2 * time.Hour
		env.ctx = mockContext(&env.sleeps, &contextTimeout, func() { env.onSleep() })

		client := clientMock{
			taskResultsMock: func(ctx context.Context, taskIDs []string, fields *TaskResultFields) ([]ResultOrErr, error) {
				if env.mockedRPCErr != codes.OK {
					return nil, status.Errorf(env.mockedRPCErr, "RPC error")
				}
				out := make([]ResultOrErr, len(taskIDs))
				for i, taskID := range taskIDs {
					if code, ok := env.mockedErr[taskID]; ok {
						out[i] = ResultOrErr{Err: status.Errorf(code, "some error")}
					} else if state, ok := env.mockedState[taskID]; ok {
						out[i] = ResultOrErr{
							Result: &swarmingpb.TaskResultResponse{
								TaskId: taskID,
								State:  state,
							},
						}
					} else {
						panic(fmt.Sprintf("unexpected task %q", taskID))
					}
				}
				return out, nil
			},
		}

		env.call = func(ctx context.Context, taskIDs []string, mode WaitMode) map[string]stateOrErr {
			t.Helper()
			out := map[string]stateOrErr{}
			GetMany(ctx, client, taskIDs, nil, mode, func(taskID string, res *swarmingpb.TaskResultResponse, err error) {
				if _, ok := out[taskID]; ok {
					panic(fmt.Sprintf("task %q reported twice", taskID))
				}
				s := stateOrErr{}
				if err != nil {
					if err == context.Canceled || err == context.DeadlineExceeded {
						s.err = codes.DeadlineExceeded
					} else {
						s.err = status.Code(err)
					}
				}
				if res != nil {
					s.state = res.State
				}
				out[taskID] = s
			})
			assert.Loosely(t, len(out), should.Equal(len(taskIDs)))
			return out
		}

		return env
	}

	t.Run("NoWait: no RPC errors", func(t *testing.T) {
		env := setup(t)
		env.mockedState["done"] = swarmingpb.TaskState_COMPLETED
		env.mockedState["pending"] = swarmingpb.TaskState_PENDING
		env.mockedErr["missing"] = codes.NotFound
		out := env.call(env.ctx, []string{"done", "pending", "missing"}, NoWait)
		assert.Loosely(t, out, should.Resemble(map[string]stateOrErr{
			"done":    {state: swarmingpb.TaskState_COMPLETED},
			"pending": {state: swarmingpb.TaskState_PENDING},
			"missing": {err: codes.NotFound},
		}))
	})

	t.Run("NoWait: fatal RPC error", func(t *testing.T) {
		env := setup(t)
		env.mockedRPCErr = codes.PermissionDenied
		out := env.call(env.ctx, []string{"t1", "t2"}, NoWait)
		assert.Loosely(t, out, should.Resemble(map[string]stateOrErr{
			"t1": {err: codes.PermissionDenied},
			"t2": {err: codes.PermissionDenied},
		}))
	})

	t.Run("NoWait: transient RPC errors", func(t *testing.T) {
		env := setup(t)
		env.mockedState["done"] = swarmingpb.TaskState_COMPLETED
		env.mockedState["pending"] = swarmingpb.TaskState_PENDING

		env.mockedRPCErr = codes.Internal
		env.onSleep = func() {
			if env.sleeps > 5 {
				env.mockedRPCErr = codes.OK
			}
		}

		out := env.call(env.ctx, []string{"done", "pending"}, NoWait)
		assert.Loosely(t, out, should.Resemble(map[string]stateOrErr{
			"done":    {state: swarmingpb.TaskState_COMPLETED},
			"pending": {state: swarmingpb.TaskState_PENDING},
		}))
		assert.Loosely(t, env.sleeps, should.Equal(6))
	})

	t.Run("WaitAll: no RPC errors", func(t *testing.T) {
		env := setup(t)
		env.mockedState["t1"] = swarmingpb.TaskState_COMPLETED
		env.mockedState["t2"] = swarmingpb.TaskState_PENDING
		env.mockedState["t3"] = swarmingpb.TaskState_PENDING
		env.mockedState["t4"] = swarmingpb.TaskState_PENDING

		env.onSleep = func() {
			switch env.sleeps {
			case 2:
				env.mockedErr["t2"] = codes.NotFound
			case 3:
				env.mockedState["t3"] = swarmingpb.TaskState_COMPLETED
			case 4:
				env.mockedState["t4"] = swarmingpb.TaskState_COMPLETED
			}
		}

		out := env.call(env.ctx, []string{"t1", "t2", "t3", "t4"}, WaitAll)
		assert.Loosely(t, out, should.Resemble(map[string]stateOrErr{
			"t1": {state: swarmingpb.TaskState_COMPLETED},
			"t2": {state: swarmingpb.TaskState_PENDING, err: codes.NotFound},
			"t3": {state: swarmingpb.TaskState_COMPLETED},
			"t4": {state: swarmingpb.TaskState_COMPLETED},
		}))
		assert.Loosely(t, env.sleeps, should.Equal(4))
	})

	t.Run("WaitAll: fatal RPC error", func(t *testing.T) {
		env := setup(t)
		env.mockedState["t1"] = swarmingpb.TaskState_COMPLETED
		env.mockedState["t2"] = swarmingpb.TaskState_PENDING
		env.mockedState["t3"] = swarmingpb.TaskState_PENDING
		env.mockedState["t4"] = swarmingpb.TaskState_PENDING

		env.onSleep = func() {
			switch env.sleeps {
			case 2:
				env.mockedState["t4"] = swarmingpb.TaskState_COMPLETED
			case 3:
				env.mockedRPCErr = codes.PermissionDenied
			}
		}

		out := env.call(env.ctx, []string{"t1", "t2", "t3", "t4"}, WaitAll)
		assert.Loosely(t, out, should.Resemble(map[string]stateOrErr{
			"t1": {state: swarmingpb.TaskState_COMPLETED},
			"t2": {state: swarmingpb.TaskState_PENDING, err: codes.PermissionDenied},
			"t3": {state: swarmingpb.TaskState_PENDING, err: codes.PermissionDenied},
			"t4": {state: swarmingpb.TaskState_COMPLETED},
		}))
		assert.Loosely(t, env.sleeps, should.Equal(3))
	})

	t.Run("WaitAll: transient RPC errors", func(t *testing.T) {
		env := setup(t)
		env.mockedState["t1"] = swarmingpb.TaskState_COMPLETED
		env.mockedState["t2"] = swarmingpb.TaskState_PENDING
		env.mockedState["t3"] = swarmingpb.TaskState_PENDING
		env.mockedState["t4"] = swarmingpb.TaskState_PENDING

		env.onSleep = func() {
			switch env.sleeps {
			case 5:
				env.mockedRPCErr = codes.Internal
			case 8:
				env.mockedRPCErr = codes.OK
			case 10:
				env.mockedErr["t2"] = codes.NotFound
			case 11:
				env.mockedState["t3"] = swarmingpb.TaskState_COMPLETED
			case 12:
				env.mockedState["t4"] = swarmingpb.TaskState_COMPLETED
			}
		}

		out := env.call(env.ctx, []string{"t1", "t2", "t3", "t4"}, WaitAll)
		assert.Loosely(t, out, should.Resemble(map[string]stateOrErr{
			"t1": {state: swarmingpb.TaskState_COMPLETED},
			"t2": {state: swarmingpb.TaskState_PENDING, err: codes.NotFound},
			"t3": {state: swarmingpb.TaskState_COMPLETED},
			"t4": {state: swarmingpb.TaskState_COMPLETED},
		}))
		assert.Loosely(t, env.sleeps, should.Equal(12))
	})

	t.Run("WaitAll: context deadline", func(t *testing.T) {
		env := setup(t)
		env.mockedState["t1"] = swarmingpb.TaskState_COMPLETED
		env.mockedState["t2"] = swarmingpb.TaskState_PENDING

		out := env.call(env.ctx, []string{"t1", "t2"}, WaitAll)
		assert.Loosely(t, out, should.Resemble(map[string]stateOrErr{
			"t1": {state: swarmingpb.TaskState_COMPLETED},
			"t2": {state: swarmingpb.TaskState_PENDING, err: codes.DeadlineExceeded},
		}))
		assert.Loosely(t, env.sleeps, should.Equal(459))
	})

	t.Run("WaitAny: no RPC errors, no waiting", func(t *testing.T) {
		env := setup(t)
		env.mockedState["t1"] = swarmingpb.TaskState_COMPLETED
		env.mockedState["t2"] = swarmingpb.TaskState_PENDING

		out := env.call(env.ctx, []string{"t1", "t2"}, WaitAny)
		assert.Loosely(t, out, should.Resemble(map[string]stateOrErr{
			"t1": {state: swarmingpb.TaskState_COMPLETED},
			"t2": {state: swarmingpb.TaskState_PENDING},
		}))
		assert.Loosely(t, env.sleeps, should.BeZero)
	})

	t.Run("WaitAny: no RPC errors, waiting", func(t *testing.T) {
		env := setup(t)
		env.mockedState["t1"] = swarmingpb.TaskState_PENDING
		env.mockedState["t2"] = swarmingpb.TaskState_PENDING
		env.mockedState["t3"] = swarmingpb.TaskState_PENDING
		env.mockedState["t4"] = swarmingpb.TaskState_PENDING

		env.onSleep = func() {
			switch env.sleeps {
			case 5:
				env.mockedErr["t2"] = codes.NotFound
			case 6:
				env.mockedState["t1"] = swarmingpb.TaskState_COMPLETED
				env.mockedState["t4"] = swarmingpb.TaskState_COMPLETED
			}
		}

		out := env.call(env.ctx, []string{"t1", "t2", "t3", "t4"}, WaitAny)
		assert.Loosely(t, out, should.Resemble(map[string]stateOrErr{
			"t1": {state: swarmingpb.TaskState_COMPLETED},
			"t2": {state: swarmingpb.TaskState_PENDING, err: codes.NotFound},
			"t3": {state: swarmingpb.TaskState_PENDING},
			"t4": {state: swarmingpb.TaskState_COMPLETED},
		}))
		assert.Loosely(t, env.sleeps, should.Equal(6))
	})

	t.Run("WaitAny: fatal RPC error", func(t *testing.T) {
		env := setup(t)
		env.mockedState["t1"] = swarmingpb.TaskState_PENDING
		env.mockedState["t2"] = swarmingpb.TaskState_PENDING
		env.mockedState["t3"] = swarmingpb.TaskState_PENDING
		env.mockedState["t4"] = swarmingpb.TaskState_PENDING

		env.onSleep = func() {
			switch env.sleeps {
			case 5:
				env.mockedErr["t2"] = codes.NotFound
			case 6:
				env.mockedRPCErr = codes.PermissionDenied
			}
		}

		out := env.call(env.ctx, []string{"t1", "t2", "t3", "t4"}, WaitAny)
		assert.Loosely(t, out, should.Resemble(map[string]stateOrErr{
			"t1": {state: swarmingpb.TaskState_PENDING, err: codes.PermissionDenied},
			"t2": {state: swarmingpb.TaskState_PENDING, err: codes.NotFound},
			"t3": {state: swarmingpb.TaskState_PENDING, err: codes.PermissionDenied},
			"t4": {state: swarmingpb.TaskState_PENDING, err: codes.PermissionDenied},
		}))
		assert.Loosely(t, env.sleeps, should.Equal(6))
	})

	t.Run("WaitAny: transient RPC errors", func(t *testing.T) {
		env := setup(t)
		env.mockedState["t1"] = swarmingpb.TaskState_PENDING
		env.mockedState["t2"] = swarmingpb.TaskState_PENDING

		env.mockedRPCErr = codes.Internal

		env.onSleep = func() {
			switch env.sleeps {
			case 5:
				env.mockedRPCErr = codes.OK
			case 10:
				env.mockedState["t2"] = swarmingpb.TaskState_COMPLETED
			}
		}

		out := env.call(env.ctx, []string{"t1", "t2"}, WaitAny)
		assert.Loosely(t, out, should.Resemble(map[string]stateOrErr{
			"t1": {state: swarmingpb.TaskState_PENDING},
			"t2": {state: swarmingpb.TaskState_COMPLETED},
		}))
		assert.Loosely(t, env.sleeps, should.Equal(10))
	})

	t.Run("WaitAny: context deadline", func(t *testing.T) {
		env := setup(t)
		env.mockedState["t1"] = swarmingpb.TaskState_PENDING
		env.mockedState["t2"] = swarmingpb.TaskState_PENDING

		out := env.call(env.ctx, []string{"t1", "t2"}, WaitAny)
		assert.Loosely(t, out, should.Resemble(map[string]stateOrErr{
			"t1": {state: swarmingpb.TaskState_PENDING, err: codes.DeadlineExceeded},
			"t2": {state: swarmingpb.TaskState_PENDING, err: codes.DeadlineExceeded},
		}))
		assert.Loosely(t, env.sleeps, should.Equal(459))
	})
}

func mockContext(sleeps *int, timeout *time.Duration, cb func()) context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	ctx = mathrand.Set(ctx, rand.New(rand.NewSource(0)))

	ctx, clk := testclock.UseTime(ctx, testclock.TestRecentTimeUTC)
	clk.SetTimerCallback(func(d time.Duration, t clock.Timer) {
		if clk.Now().Sub(testclock.TestRecentTimeUTC) > *timeout {
			cancel()
		} else {
			if sleeps != nil {
				*sleeps += 1
			}
			if cb != nil {
				cb()
			}
			clk.Add(d)
		}
	})

	return ctx
}

// Unfortunately we can't use swarmingtest.Client here due to module import
// cycles, so set up a separate more targeted mock.
type clientMock struct {
	Client // to "implement" all other methods by panicing with nil dereference

	taskResultMock  func(ctx context.Context, taskID string, fields *TaskResultFields) (*swarmingpb.TaskResultResponse, error)
	taskResultsMock func(ctx context.Context, taskIDs []string, fields *TaskResultFields) ([]ResultOrErr, error)
}

func (m clientMock) TaskResult(ctx context.Context, taskID string, fields *TaskResultFields) (*swarmingpb.TaskResultResponse, error) {
	return m.taskResultMock(ctx, taskID, fields)
}

func (m clientMock) TaskResults(ctx context.Context, taskIDs []string, fields *TaskResultFields) ([]ResultOrErr, error) {
	return m.taskResultsMock(ctx, taskIDs, fields)
}
