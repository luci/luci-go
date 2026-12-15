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

package rbe

import (
	"context"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/tq"

	"go.chromium.org/luci/swarming/internal/remoteworkers"
	internalspb "go.chromium.org/luci/swarming/proto/internals"
	"go.chromium.org/luci/swarming/server/cfg"
	"go.chromium.org/luci/swarming/server/cfg/cfgtest"
	"go.chromium.org/luci/swarming/server/model"
	"go.chromium.org/luci/swarming/server/tasks"
)

func TestReservationServer(t *testing.T) {
	t.Parallel()

	const rbeInstance = "projects/x/instances/y"
	const rbeReservation = "reservation-id"
	const taskID = "60b2ed0a43023110"

	type testEnv struct {
		ctx               context.Context
		rbe               *mockedReservationClient
		srv               *ReservationServer
		expirationTimeout time.Duration
		executionTimeout  time.Duration
		expiry            time.Time
		enqueueTask       *internalspb.EnqueueRBETask
		taskReq           *model.TaskRequest
		taskToRun         *model.TaskToRun
	}

	setup := func(t *testing.T) *testEnv {
		t.Helper()
		ctx := memory.Use(context.Background())
		ctx, _ = testclock.UseTime(ctx, testclock.TestRecentTimeUTC)
		config := cfgtest.NewMockedConfigs()
		poolCfg := config.MockPool("some-pool", "project:realm")
		poolCfg.InformationalDimensionRe = []string{"label-*"}
		p := cfgtest.MockConfigs(ctx, config)
		rbe := &mockedReservationClient{
			newState: remoteworkers.ReservationState_RESERVATION_PENDING,
		}
		srv := &ReservationServer{
			rbe:           rbe,
			serverProject: "cloud-proj",
			serverVersion: "go-version",
			cfg:           p,
		}

		expirationTimeout := time.Hour
		executionTimeout := 10 * time.Minute
		expiry := clock.Now(ctx).Add(expirationTimeout).UTC()

		enqueueTask := &internalspb.EnqueueRBETask{
			Payload: &internalspb.TaskPayload{
				ReservationId:  rbeReservation,
				TaskId:         taskID,
				TaskToRunShard: 14,
				TaskToRunId:    1,
				DebugInfo: &internalspb.TaskPayload_DebugInfo{
					PySwarmingVersion: "py-version",
				},
			},
			RbeInstance:      rbeInstance,
			Expiry:           timestamppb.New(expiry),
			ExecutionTimeout: durationpb.New(executionTimeout),
			RequestedBotId:   "some-bot-id",
			Constraints: []*internalspb.EnqueueRBETask_Constraint{
				{Key: "key1", AllowedValues: []string{"v1", "v2"}},
				{Key: "key2", AllowedValues: []string{"v3"}},
			},
			Priority:        123,
			WaitForCapacity: true,
		}

		taskReqKey, err := model.TaskIDToRequestKey(ctx, taskID)
		assert.NoErr(t, err)

		taskReq := &model.TaskRequest{
			Key:        taskReqKey,
			TaskSlices: make([]model.TaskSlice, 2), // empty, its fine for this test
		}
		assert.NoErr(t, datastore.Put(ctx, taskReq))

		taskToRun := &model.TaskToRun{
			Key: model.TaskToRunKey(ctx, taskReqKey,
				enqueueTask.Payload.TaskToRunShard,
				enqueueTask.Payload.TaskToRunId,
			),
			Expiration: datastore.NewUnindexedOptional(expiry),
		}
		assert.NoErr(t, datastore.Put(ctx, taskToRun))

		return &testEnv{
			ctx:               ctx,
			rbe:               rbe,
			srv:               srv,
			expirationTimeout: expirationTimeout,
			executionTimeout:  executionTimeout,
			expiry:            expiry,
			enqueueTask:       enqueueTask,
			taskReq:           taskReq,
			taskToRun:         taskToRun,
		}
	}

	t.Run("handleEnqueueRBETask ok", func(t *testing.T) {
		env := setup(t)
		err := env.srv.handleEnqueueRBETask(env.ctx, env.enqueueTask)
		assert.NoErr(t, err)

		expectedPayload, _ := anypb.New(&internalspb.TaskPayload{
			ReservationId:  rbeReservation,
			TaskId:         "60b2ed0a43023110",
			TaskToRunShard: 14,
			TaskToRunId:    1,
			DebugInfo: &internalspb.TaskPayload_DebugInfo{
				PySwarmingVersion: "py-version",
				GoSwarmingVersion: "go-version",
			},
		})

		assert.Loosely(t, env.rbe.reservation, should.Match(&remoteworkers.Reservation{
			Name:    fmt.Sprintf("%s/reservations/%s", rbeInstance, rbeReservation),
			State:   remoteworkers.ReservationState_RESERVATION_PENDING,
			Payload: expectedPayload,
			Constraints: []*remoteworkers.Constraint{
				{Key: "label:key1", AllowedValues: []string{"v1", "v2"}},
				{Key: "label:key2", AllowedValues: []string{"v3"}},
			},
			ExpireTime:       timestamppb.New(env.expiry.Add(env.executionTimeout)),
			QueuingTimeout:   durationpb.New(env.expirationTimeout),
			ExecutionTimeout: durationpb.New(env.executionTimeout),
			Priority:         123,
			RequestedBotId:   "some-bot-id",
			MatchTimeout:     durationpb.New(env.expirationTimeout),
		}))
	})

	t.Run("handleEnqueueRBETask TaskToRun is gone", func(t *testing.T) {
		env := setup(t)
		assert.NoErr(t, datastore.Delete(env.ctx, datastore.KeyForObj(env.ctx, env.taskToRun)))

		err := env.srv.handleEnqueueRBETask(env.ctx, env.enqueueTask)
		assert.NoErr(t, err)

		// Didn't call RBE.
		assert.Loosely(t, env.rbe.reservation, should.BeNil)
	})

	t.Run("handleEnqueueRBETask TaskToRun is claimed", func(t *testing.T) {
		env := setup(t)
		env.taskToRun.Expiration.Unset()
		assert.NoErr(t, datastore.Put(env.ctx, env.taskToRun))

		err := env.srv.handleEnqueueRBETask(env.ctx, env.enqueueTask)
		assert.NoErr(t, err)

		// Didn't call RBE.
		assert.Loosely(t, env.rbe.reservation, should.BeNil)
	})

	t.Run("handleEnqueueRBETask transient err", func(t *testing.T) {
		env := setup(t)
		env.rbe.errCreate = status.Errorf(codes.Internal, "boom")
		err := env.srv.handleEnqueueRBETask(env.ctx, env.enqueueTask)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, transient.Tag.In(err), should.BeTrue)
	})

	t.Run("handleEnqueueRBETask already exists", func(t *testing.T) {
		env := setup(t)
		env.rbe.errCreate = status.Errorf(codes.AlreadyExists, "boom")
		err := env.srv.handleEnqueueRBETask(env.ctx, env.enqueueTask)
		assert.NoErr(t, err)
	})

	t.Run("handleEnqueueRBETask fatal error", func(t *testing.T) {
		t.Run("expected error, report ok", func(t *testing.T) {
			env := setup(t)
			env.rbe.errCreate = status.Errorf(codes.FailedPrecondition, "boom")
			env.srv.tasksManager = &tasks.MockedManager{
				ExpireSliceTxnMock: func(ctx context.Context, op *tasks.ExpireSliceOp) (*tasks.ExpireSliceTxnOutcome, error) {
					assert.That(t, op.Reason, should.Equal(tasks.NoResource))
					return &tasks.ExpireSliceTxnOutcome{Expired: true}, nil
				},
			}
			err := env.srv.handleEnqueueRBETask(env.ctx, env.enqueueTask)
			assert.That(t, tq.Ignore.In(err), should.BeTrue)
		})

		t.Run("unexpected error, report ok", func(t *testing.T) {
			env := setup(t)
			env.rbe.errCreate = status.Errorf(codes.PermissionDenied, "boom")
			env.srv.tasksManager = &tasks.MockedManager{
				ExpireSliceTxnMock: func(ctx context.Context, op *tasks.ExpireSliceOp) (*tasks.ExpireSliceTxnOutcome, error) {
					assert.That(t, op.Reason, should.Equal(tasks.PermissionDenied))
					return &tasks.ExpireSliceTxnOutcome{Expired: true}, nil
				},
			}
			err := env.srv.handleEnqueueRBETask(env.ctx, env.enqueueTask)
			assert.That(t, tq.Fatal.In(err), should.BeTrue)
		})

		t.Run("expected, report failed", func(t *testing.T) {
			env := setup(t)
			env.rbe.errCreate = status.Errorf(codes.FailedPrecondition, "boom")
			env.srv.tasksManager = &tasks.MockedManager{
				ExpireSliceTxnMock: func(ctx context.Context, op *tasks.ExpireSliceOp) (*tasks.ExpireSliceTxnOutcome, error) {
					return nil, fmt.Errorf("datastore error")
				},
			}
			err := env.srv.handleEnqueueRBETask(env.ctx, env.enqueueTask)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, tq.Ignore.In(err), should.BeFalse)
			assert.Loosely(t, tq.Fatal.In(err), should.BeFalse)
		})
	})

	t.Run("handleCancelRBETask ok", func(t *testing.T) {
		env := setup(t)
		err := env.srv.handleCancelRBETask(env.ctx, &internalspb.CancelRBETask{
			RbeInstance:   rbeInstance,
			ReservationId: rbeReservation,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, env.rbe.lastCancel, should.Match(&remoteworkers.CancelReservationRequest{
			Name:   fmt.Sprintf("%s/reservations/%s", rbeInstance, rbeReservation),
			Intent: remoteworkers.CancelReservationIntent_ANY,
		}))
	})

	t.Run("handleCancelRBETask not found", func(t *testing.T) {
		env := setup(t)
		env.rbe.errCancel = status.Errorf(codes.NotFound, "boo")
		err := env.srv.handleCancelRBETask(env.ctx, &internalspb.CancelRBETask{
			RbeInstance:   rbeInstance,
			ReservationId: rbeReservation,
		})
		assert.Loosely(t, tq.Ignore.In(err), should.BeTrue)
	})

	t.Run("handleCancelRBETask internal", func(t *testing.T) {
		env := setup(t)
		env.rbe.errCancel = status.Errorf(codes.Internal, "boo")
		err := env.srv.handleCancelRBETask(env.ctx, &internalspb.CancelRBETask{
			RbeInstance:   rbeInstance,
			ReservationId: rbeReservation,
		})
		assert.Loosely(t, transient.Tag.In(err), should.BeTrue)
	})

	t.Run("ExpireSliceBasedOnReservation", func(t *testing.T) {
		const (
			reservationName = "projects/.../instances/.../reservations/..."
			taskSliceIndex  = 1
		)

		type expireEnv struct {
			enqueueNewErr            error
			reservationID            func(retryCount int) string
			prepReapableTaskToRun    func(retryCount int)
			prepClaimedTaskToRun     func()
			expireBasedOnReservation func(state remoteworkers.ReservationState, reservationID string, statusErr error, result *internalspb.TaskResult) error
			expectNoExpireSlice      func()
			expectExpireSlice        func(r tasks.ExpireReason, details string)
			expectResubmit           func(reservationID string)
		}

		setupExpire := func(t *testing.T) *expireEnv {
			t.Helper()
			base := setup(t)
			ctx := base.ctx
			rbe := base.rbe
			srv := base.srv
			taskReq := base.taskReq

			// Get the matching parameters of TaskToRun, they are derived from task ID
			// and the slice index.
			ttrKey, _ := model.TaskRequestToToRunKey(ctx, taskReq, taskSliceIndex)
			taskToRunID := ttrKey.IntID()
			taskToRunShard := (&model.TaskToRun{Key: ttrKey}).MustShardIndex()

			var expireSliceReason tasks.ExpireReason
			srv.tasksManager = &tasks.MockedManager{
				ExpireSliceTxnMock: func(ctx context.Context, op *tasks.ExpireSliceOp) (*tasks.ExpireSliceTxnOutcome, error) {
					assert.That(t, model.RequestKeyToTaskID(op.Request.Key, model.AsRequest), should.Equal(taskID))
					assert.That(t, op.ToRunKey, should.Match(model.TaskToRunKey(ctx, op.Request.Key, taskToRunShard, taskToRunID)))
					assert.That(t, op.Reason, should.NotEqual(tasks.ReasonUnspecified))
					expireSliceReason = op.Reason
					return &tasks.ExpireSliceTxnOutcome{Expired: true}, nil
				},
			}

			e := &expireEnv{}
			var resubmittedTTR []*model.TaskToRun
			srv.enqueueNew = func(_ context.Context, _ *tq.Dispatcher, tr *model.TaskRequest, ttr *model.TaskToRun, _ *cfg.Config) error {
				assert.That(t, tr.Key.Equal(ttr.Key.Parent()), should.BeTrue)
				if e.enqueueNewErr != nil {
					return e.enqueueNewErr
				}
				resubmittedTTR = append(resubmittedTTR, ttr)
				return nil
			}

			e.reservationID = func(retryCount int) string {
				return fmt.Sprintf("%s-%s-%d-%d", srv.serverProject, taskID, taskSliceIndex, retryCount)
			}

			prepTaskToRun := func(reapable bool, retryCount int) {
				t.Helper()
				var exp datastore.Optional[time.Time, datastore.Unindexed]
				if reapable {
					exp.Set(testclock.TestRecentTimeUTC.Add(time.Hour))
				}
				taskReqKey, _ := model.TaskIDToRequestKey(ctx, taskID)
				assert.NoErr(t, datastore.Put(ctx, &model.TaskToRun{
					Key:            model.TaskToRunKey(ctx, taskReqKey, taskToRunShard, taskToRunID),
					Expiration:     exp,
					RetryCount:     int64(retryCount),
					RBEReservation: e.reservationID(retryCount),
				}))
			}

			e.prepReapableTaskToRun = func(retryCount int) {
				t.Helper()
				prepTaskToRun(true, retryCount)
			}
			e.prepClaimedTaskToRun = func() {
				t.Helper()
				prepTaskToRun(false, 0)
			}

			e.expireBasedOnReservation = func(state remoteworkers.ReservationState, reservationID string, statusErr error, result *internalspb.TaskResult) error {
				rbe.reservation = &remoteworkers.Reservation{
					Name:   reservationName,
					State:  state,
					Status: status.Convert(statusErr).Proto(),
				}

				taskPayload := &internalspb.TaskPayload{
					ReservationId:  reservationID,
					TaskId:         taskID,
					SliceIndex:     taskSliceIndex,
					TaskToRunShard: taskToRunShard,
					TaskToRunId:    taskToRunID,
				}

				if result != nil {
					rbe.reservation.Result, _ = anypb.New(result)
				}
				rbe.reservation.Payload, _ = anypb.New(taskPayload)
				expireSliceReason = tasks.ReasonUnspecified
				return srv.expireSliceBasedOnReservation(ctx, reservationName)
			}

			e.expectNoExpireSlice = func() {
				t.Helper()
				assert.Loosely(t, expireSliceReason, should.Equal(tasks.ReasonUnspecified))
			}

			expectNoResubmit := func() {
				t.Helper()
				assert.Loosely(t, resubmittedTTR, should.HaveLength(0))
			}

			e.expectExpireSlice = func(r tasks.ExpireReason, details string) {
				t.Helper()
				expectNoResubmit()
				assert.Loosely(t, expireSliceReason, should.Equal(r))
			}

			e.expectResubmit = func(reservationID string) {
				t.Helper()
				e.expectNoExpireSlice()
				assert.Loosely(t, resubmittedTTR, should.HaveLength(1))
				assert.That(t, resubmittedTTR[0].RBEReservation, should.Equal(reservationID))
				resubmittedTTR = nil
			}

			return e
		}

		t.Run("Still pending", func(t *testing.T) {
			e := setupExpire(t)
			e.prepReapableTaskToRun(0)
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_PENDING,
				e.reservationID(0),
				nil,
				nil,
			))
			e.expectNoExpireSlice()
		})

		t.Run("Successful", func(t *testing.T) {
			e := setupExpire(t)
			e.prepClaimedTaskToRun()
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0),
				nil,
				&internalspb.TaskResult{},
			))
			e.expectNoExpireSlice()
		})

		t.Run("Canceled #1", func(t *testing.T) {
			e := setupExpire(t)
			e.prepClaimedTaskToRun()
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0),
				status.Errorf(codes.Canceled, "canceled"),
				nil,
			))
			e.expectNoExpireSlice()
		})

		t.Run("Canceled #2", func(t *testing.T) {
			e := setupExpire(t)
			e.prepClaimedTaskToRun()
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_CANCELLED,
				e.reservationID(0),
				nil,
				nil,
			))
			e.expectNoExpireSlice()
		})

		t.Run("Expired", func(t *testing.T) {
			e := setupExpire(t)
			e.prepReapableTaskToRun(0)
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0),
				status.Errorf(codes.DeadlineExceeded, "deadline"),
				nil,
			))
			e.expectExpireSlice(tasks.Expired, "deadline")
		})

		t.Run("No resources", func(t *testing.T) {
			e := setupExpire(t)
			e.prepReapableTaskToRun(0)
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0),
				status.Errorf(codes.FailedPrecondition, "no bots"),
				nil,
			))
			e.expectExpireSlice(tasks.NoResource, "no bots")
		})

		t.Run("Bot internal error, first attempt", func(t *testing.T) {
			e := setupExpire(t)
			e.prepReapableTaskToRun(0)
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0),
				status.Errorf(codes.DeadlineExceeded, "ignored"),
				&internalspb.TaskResult{
					BotInternalError: "boom",
				},
			))
			e.expectResubmit(e.reservationID(1))
		})

		t.Run("Bot internal error, last attempt", func(t *testing.T) {
			e := setupExpire(t)
			e.prepReapableTaskToRun(maxReservationRetryCount)
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(maxReservationRetryCount),
				status.Errorf(codes.DeadlineExceeded, "ignored"),
				&internalspb.TaskResult{BotInternalError: "boom"},
			))
			e.expectExpireSlice(tasks.BotInternalError, "boom")
		})

		t.Run("Aborted before claimed, first attempt", func(t *testing.T) {
			e := setupExpire(t)
			e.prepReapableTaskToRun(0)
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0),
				status.Errorf(codes.Aborted, "bot died"),
				nil,
			))
			e.expectResubmit(e.reservationID(1))
		})

		t.Run("Aborted before claimed, last attempt", func(t *testing.T) {
			e := setupExpire(t)
			e.prepReapableTaskToRun(maxReservationRetryCount)
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(maxReservationRetryCount),
				status.Errorf(codes.Aborted, "bot died"),
				nil,
			))
			e.expectExpireSlice(tasks.BotInternalError, "bot died")
		})

		t.Run("Unexpectedly successful reservations, first attempt", func(t *testing.T) {
			e := setupExpire(t)
			e.prepReapableTaskToRun(0)
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0),
				nil,
				nil,
			))
			e.expectResubmit(e.reservationID(1))
		})

		t.Run("Unexpectedly successful reservations, last attempt", func(t *testing.T) {
			e := setupExpire(t)
			e.prepReapableTaskToRun(maxReservationRetryCount)
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(maxReservationRetryCount),
				nil,
				nil,
			))
			e.expectExpireSlice(tasks.BotInternalError, "unexpectedly finished")
		})

		t.Run("Unexpectedly canceled reservations", func(t *testing.T) {
			e := setupExpire(t)
			e.prepReapableTaskToRun(0)
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0),
				status.Errorf(codes.Canceled, "ignored"),
				nil,
			))
			e.expectNoExpireSlice()
		})

		t.Run("Skips already claimed TaskToRun", func(t *testing.T) {
			e := setupExpire(t)
			e.prepClaimedTaskToRun()
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0),
				status.Errorf(codes.FailedPrecondition, "no bots"),
				nil,
			))
			e.expectNoExpireSlice()
		})

		t.Run("Skips missing TaskToRun", func(t *testing.T) {
			e := setupExpire(t)
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0),
				status.Errorf(codes.FailedPrecondition, "no bots"),
				nil,
			))
			e.expectNoExpireSlice()
		})

		t.Run("Skips stale notification", func(t *testing.T) {
			e := setupExpire(t)
			e.prepReapableTaskToRun(1)
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0), // stale attempt
				status.Errorf(codes.DeadlineExceeded, "deadline"),
				nil,
			))
			e.expectNoExpireSlice()
		})

		t.Run("No longer valid reservation", func(t *testing.T) {
			e := setupExpire(t)
			e.prepReapableTaskToRun(0)
			e.enqueueNewErr = errors.Fmt("boom: %w", ErrBadReservation)
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0),
				status.Errorf(codes.DeadlineExceeded, "ignored"),
				&internalspb.TaskResult{
					BotInternalError: "boom",
				},
			))
			e.expectExpireSlice(tasks.Expired, "boom: the reservation cannot be submitted")
		})

		t.Run("Transient resubmit error", func(t *testing.T) {
			e := setupExpire(t)
			e.prepReapableTaskToRun(0)

			// First attempt.
			e.enqueueNewErr = errors.New("boom")
			err := e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0),
				status.Errorf(codes.DeadlineExceeded, "ignored"),
				&internalspb.TaskResult{
					BotInternalError: "boom",
				},
			)
			assert.That(t, transient.Tag.In(err), should.BeTrue)

			// Retry succeeds.
			e.enqueueNewErr = nil
			assert.NoErr(t, e.expireBasedOnReservation(
				remoteworkers.ReservationState_RESERVATION_COMPLETED,
				e.reservationID(0),
				status.Errorf(codes.DeadlineExceeded, "ignored"),
				&internalspb.TaskResult{
					BotInternalError: "boom",
				},
			))

			e.expectResubmit(e.reservationID(1))
		})
	})
}

type mockedReservationClient struct {
	lastCreate *remoteworkers.CreateReservationRequest
	lastGet    *remoteworkers.GetReservationRequest
	lastCancel *remoteworkers.CancelReservationRequest

	errCreate error
	errGet    error
	errCancel error

	newState    remoteworkers.ReservationState
	reservation *remoteworkers.Reservation
}

func (m *mockedReservationClient) CreateReservation(ctx context.Context, in *remoteworkers.CreateReservationRequest, opts ...grpc.CallOption) (*remoteworkers.Reservation, error) {
	m.lastCreate = in
	m.reservation = proto.Clone(in.Reservation).(*remoteworkers.Reservation)
	m.reservation.State = m.newState
	if m.errCreate != nil {
		return nil, m.errCreate
	}
	return m.reservation, nil
}

func (m *mockedReservationClient) GetReservation(ctx context.Context, in *remoteworkers.GetReservationRequest, opts ...grpc.CallOption) (*remoteworkers.Reservation, error) {
	m.lastGet = in
	if m.errGet != nil {
		return nil, m.errGet
	}
	return m.reservation, nil
}

func (m *mockedReservationClient) CancelReservation(ctx context.Context, in *remoteworkers.CancelReservationRequest, opts ...grpc.CallOption) (*remoteworkers.CancelReservationResponse, error) {
	m.lastCancel = in
	if m.errCancel != nil {
		return nil, m.errCancel
	}
	return &remoteworkers.CancelReservationResponse{}, nil
}
