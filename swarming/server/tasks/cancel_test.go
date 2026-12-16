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

package tasks

import (
	"context"
	"sort"
	"testing"
	"time"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/common/tsmon"
	"go.chromium.org/luci/common/tsmon/distribution"
	"go.chromium.org/luci/common/tsmon/store"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"

	apipb "go.chromium.org/luci/swarming/proto/api_v2"
	"go.chromium.org/luci/swarming/server/metrics"
	"go.chromium.org/luci/swarming/server/model"
	"go.chromium.org/luci/swarming/server/tasks/taskspb"
	"go.chromium.org/luci/swarming/server/tqtasks"
)

func generateEntities(ctx context.Context, reqKey *datastore.Key, state apipb.TaskState, now time.Time) (*model.TaskRequest, *model.TaskResultSummary) {
	tr := &model.TaskRequest{
		Key: reqKey,
		TaskSlices: []model.TaskSlice{
			{
				Properties: model.TaskProperties{
					Dimensions: model.TaskDimensions{
						"d1": {"v1", "v2"},
					},
				},
			},
		},
		PubSubTopic: "pubsub-topic",
		RBEInstance: "rbe-instance",
	}

	trs := &model.TaskResultSummary{
		Key: model.TaskResultSummaryKey(ctx, reqKey),
		TaskResultCommon: model.TaskResultCommon{
			Modified: now.Add(-time.Minute),
			State:    state,
		},
		Created: now.Add(-2 * time.Hour),
		Tags:    []string{"spec_name:spec_name", "pool:test_pool", "device_type:wobblyeye"},
	}
	return tr, trs
}

func TestCancel(t *testing.T) {
	t.Parallel()

	type fixture struct {
		ctx         context.Context
		now         time.Time
		globalStore store.Store
		tqt         *tqtasks.TestingState
		tID         string
		reqKey      *datastore.Key
		tr          *model.TaskRequest
		trs         *model.TaskResultSummary
		run         func(op *CancelOp) (*CancelOpOutcome, error)
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx := memory.Use(context.Background())
		now := time.Date(2024, time.January, 1, 2, 3, 4, 0, time.UTC)
		ctx, _ = testclock.UseTime(ctx, now)
		ctx, _ = tsmon.WithDummyInMemory(ctx)
		globalStore := tsmon.Store(ctx)

		ctx, tqt := tqtasks.TestingContext(ctx)
		mgr := NewManager(tqt.Tasks, "swarming-proj", "cur-version", nil, false)

		tID := "65aba3a3e6b99310"
		reqKey, err := model.TaskIDToRequestKey(ctx, tID)
		assert.NoErr(t, err)
		tr, trs := generateEntities(ctx, reqKey, apipb.TaskState_PENDING, now)
		assert.NoErr(t, datastore.Put(ctx, tr))

		run := func(op *CancelOp) (*CancelOpOutcome, error) {
			var outcome *CancelOpOutcome
			err := datastore.RunInTransaction(ctx, func(ctx context.Context) (err error) {
				outcome, err = mgr.CancelTxn(ctx, op)
				return
			}, nil)
			return outcome, err
		}

		return &fixture{
			ctx:         ctx,
			now:         now,
			globalStore: globalStore,
			tqt:         tqt,
			tID:         tID,
			reqKey:      reqKey,
			tr:          tr,
			trs:         trs,
			run:         run,
		}
	}

	t.Run("failed to get some entity", func(t *testing.T) {
		f := setup(t)
		_, err := f.run(&CancelOp{Request: f.tr})
		assert.Loosely(t, err, should.ErrLike("missing TaskResultSummary for task 65aba3a3e6b99310"))
	})

	t.Run("cancel ended task", func(t *testing.T) {
		f := setup(t)
		f.trs.State = apipb.TaskState_COMPLETED
		assert.NoErr(t, datastore.Put(f.ctx, f.trs))
		outcome, err := f.run(&CancelOp{Request: f.tr})
		assert.NoErr(t, err)
		assert.That(t, outcome, should.Match(&CancelOpOutcome{
			Canceled:   false,
			WasRunning: false,
		}))
	})

	t.Run("cancel pending task", func(t *testing.T) {
		f := setup(t)
		f.trs.State = apipb.TaskState_PENDING
		toRunKey, err := model.TaskRequestToToRunKey(f.ctx, f.tr, 0)
		assert.NoErr(t, err)
		ttr := &model.TaskToRun{
			Key:            toRunKey,
			Expiration:     datastore.NewUnindexedOptional(f.now.Add(time.Hour)),
			RBEReservation: "reservation",
		}
		assert.NoErr(t, datastore.Put(f.ctx, f.trs, ttr))
		outcome, err := f.run(&CancelOp{Request: f.tr})
		assert.NoErr(t, err)
		assert.That(t, outcome, should.Match(&CancelOpOutcome{
			Canceled:   true,
			WasRunning: false,
		}))

		assert.NoErr(t, datastore.Get(f.ctx, f.trs, ttr))
		assert.Loosely(t, f.trs.Abandoned.Get(), should.Match(f.now))
		assert.Loosely(t, f.trs.Modified, should.Match(f.now))
		assert.Loosely(t, f.trs.State, should.Equal(apipb.TaskState_CANCELED))
		assert.Loosely(t, f.trs.SliceExpiration.IsSet(), should.BeFalse)
		assert.Loosely(t, ttr.IsReapable(), should.BeFalse)
		assert.Loosely(t, f.tqt.Pending(f.tqt.CancelRBE), should.Match([]string{"rbe-instance/reservation"}))
		assert.Loosely(t, f.tqt.Pending(f.tqt.PubSubNotify), should.Match([]string{"65aba3a3e6b99310"}))
		assert.Loosely(t, f.tqt.Pending(f.tqt.FinalizeTask), should.Match([]string{"65aba3a3e6b99310"}))
		val := f.globalStore.Get(f.ctx, metrics.TaskStatusChangeSchedulerLatency, []any{"test_pool", "spec_name", "User canceled", "wobblyeye"})
		assert.Loosely(t, val.(*distribution.Distribution).Sum(), should.Equal(float64(2*time.Hour.Milliseconds())))
		val = f.globalStore.Get(f.ctx, metrics.JobsCompleted, []any{"spec_name", "", "", "test_pool", "none", "success", "User canceled"})
		assert.Loosely(t, val, should.Equal(1))
		// Canceled task doesn't have duration.
		val = f.globalStore.Get(f.ctx, metrics.JobsDuration, []any{"spec_name", "", "", "test_pool", "none", "success"})
		assert.That(t, val, should.BeNil)
	})

	t.Run("cancel running task", func(t *testing.T) {
		setupRunning := func(t *testing.T) *fixture {
			t.Helper()
			f := setup(t)
			f.trs.State = apipb.TaskState_RUNNING
			assert.NoErr(t, datastore.Put(f.ctx, f.trs))
			return f
		}

		t.Run("don't kill running", func(t *testing.T) {
			f := setupRunning(t)
			outcome, err := f.run(&CancelOp{Request: f.tr})
			assert.NoErr(t, err)
			assert.That(t, outcome, should.Match(&CancelOpOutcome{
				Canceled:   false,
				WasRunning: true,
			}))
		})

		t.Run("wrong bot id", func(t *testing.T) {
			f := setupRunning(t)
			outcome, err := f.run(&CancelOp{Request: f.tr, BotID: "bot"})
			assert.NoErr(t, err)
			assert.That(t, outcome, should.Match(&CancelOpOutcome{
				Canceled:   false,
				WasRunning: true,
			}))
			assert.NoErr(t, datastore.Get(f.ctx, f.trs))
			assert.Loosely(t, f.trs.Modified, should.Match(f.now.Add(-time.Minute)))
		})

		t.Run("kill running", func(t *testing.T) {
			f := setupRunning(t)
			trr := &model.TaskRunResult{
				TaskResultCommon: model.TaskResultCommon{
					State: apipb.TaskState_RUNNING,
				},
				Key: model.TaskRunResultKey(f.ctx, f.reqKey),
			}
			assert.NoErr(t, datastore.Put(f.ctx, trr))

			outcome, err := f.run(&CancelOp{Request: f.tr, KillRunning: true})
			assert.NoErr(t, err)
			assert.That(t, outcome, should.Match(&CancelOpOutcome{
				Canceled:   true,
				WasRunning: true,
			}))

			assert.NoErr(t, datastore.Get(f.ctx, trr, f.trs))
			assert.Loosely(t, f.trs.Abandoned.Get(), should.Match(trr.Abandoned.Get()))
			assert.Loosely(t, f.trs.Abandoned.Get(), should.Match(f.now))
			assert.Loosely(t, f.trs.Modified, should.Match(trr.Modified))
			assert.Loosely(t, f.trs.Modified, should.Match(f.now))
			assert.Loosely(t, trr.Killing, should.BeTrue)
			assert.Loosely(t, f.trs.State, should.Equal(apipb.TaskState_RUNNING))
			assert.Loosely(t, f.tqt.Pending(f.tqt.CancelChildren), should.Match([]string{f.tID}))
		})

		t.Run("kill running does nothing if the task has started cancellation", func(t *testing.T) {
			f := setupRunning(t)
			previousModified := f.now.Add(-time.Minute)
			trr := &model.TaskRunResult{
				TaskResultCommon: model.TaskResultCommon{
					State:    apipb.TaskState_RUNNING,
					Modified: previousModified,
				},
				Key:     model.TaskRunResultKey(f.ctx, f.reqKey),
				Killing: true,
			}
			f.trs.Modified = previousModified
			assert.NoErr(t, datastore.Put(f.ctx, trr, f.trs))

			outcome, err := f.run(&CancelOp{Request: f.tr, KillRunning: true})
			assert.NoErr(t, err)
			assert.That(t, outcome, should.Match(&CancelOpOutcome{
				Canceled:   false,
				WasRunning: true,
			}))

			assert.NoErr(t, datastore.Get(f.ctx, trr, f.trs))
			assert.Loosely(t, f.trs.Modified, should.Match(trr.Modified))
			assert.Loosely(t, f.trs.Modified, should.Match(previousModified))
		})
	})
}

func TestCancelChildren(t *testing.T) {
	t.Parallel()

	type fixture struct {
		ctx     context.Context
		tqt     *tqtasks.TestingState
		mgr     *managerImpl
		pID     string
		pReqKey *datastore.Key
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx := memory.Use(context.Background())
		datastore.GetTestable(ctx).AutoIndex(true)
		datastore.GetTestable(ctx).Consistent(true)

		ctx, tqt := tqtasks.TestingContext(ctx)
		mgr := NewManager(tqt.Tasks, "swarming-proj", "cur-version", nil, false).(*managerImpl)

		pID := "65aba3a3e6b99310"
		pReqKey, err := model.TaskIDToRequestKey(ctx, pID)
		assert.NoErr(t, err)

		return &fixture{
			ctx:     ctx,
			tqt:     tqt,
			mgr:     mgr,
			pID:     pID,
			pReqKey: pReqKey,
		}
	}

	t.Run("task has no children", func(t *testing.T) {
		f := setup(t)
		assert.NoErr(t, f.mgr.queryToCancel(f.ctx, 300, f.pID))
		assert.Loosely(t, f.tqt.Pending(f.tqt.BatchCancel), should.HaveLength(0))
	})

	t.Run("task has no active children to cancel", func(t *testing.T) {
		f := setup(t)
		cID := "65aba3a3e6b99100"
		cReqKey, err := model.TaskIDToRequestKey(f.ctx, cID)
		assert.NoErr(t, err)
		childReq := &model.TaskRequest{
			Key:          cReqKey,
			ParentTaskID: datastore.NewIndexedNullable(model.RequestKeyToTaskID(f.pReqKey, model.AsRunResult)),
		}
		childRes := &model.TaskResultSummary{
			Key: model.TaskResultSummaryKey(f.ctx, cReqKey),
			TaskResultCommon: model.TaskResultCommon{
				State: apipb.TaskState_COMPLETED,
			},
		}
		assert.NoErr(t, datastore.Put(f.ctx, childReq, childRes))
		assert.NoErr(t, f.mgr.queryToCancel(f.ctx, 300, f.pID))
		assert.Loosely(t, f.tqt.Pending(f.tqt.BatchCancel), should.HaveLength(0))
	})

	t.Run("task has active children to cancel", func(t *testing.T) {
		setupChildren := func(t *testing.T) *fixture {
			t.Helper()
			f := setup(t)
			cIDs := []string{"65aba3a3e6b99100", "65aba3a3e6b99200", "65aba3a3e6b99300", "65aba3a3e6b99400"}
			for i, cID := range cIDs {
				cReqKey, _ := model.TaskIDToRequestKey(f.ctx, cID)
				childReq := &model.TaskRequest{
					Key:          cReqKey,
					ParentTaskID: datastore.NewIndexedNullable(model.RequestKeyToTaskID(f.pReqKey, model.AsRunResult)),
				}
				childRes := &model.TaskResultSummary{
					Key: model.TaskResultSummaryKey(f.ctx, cReqKey),
					TaskResultCommon: model.TaskResultCommon{
						State: apipb.TaskState_RUNNING,
					},
				}
				if i == 1 {
					childRes.State = apipb.TaskState_COMPLETED
				}
				assert.NoErr(t, datastore.Put(f.ctx, childReq, childRes))
			}
			return f
		}

		t.Run("one task for all children", func(t *testing.T) {
			f := setupChildren(t)
			assert.NoErr(t, f.mgr.queryToCancel(f.ctx, 300, f.pID))
			assert.Loosely(t, f.tqt.Pending(f.tqt.BatchCancel), should.Match([]string{
				`["65aba3a3e6b99100" "65aba3a3e6b99300" "65aba3a3e6b99400"], purpose: cancel children for 65aba3a3e6b99310 batch 0, retry # 0`,
			}))
		})

		t.Run("multiple tasks", func(t *testing.T) {
			f := setupChildren(t)
			assert.NoErr(t, f.mgr.queryToCancel(f.ctx, 2, f.pID))
			assert.Loosely(t, f.tqt.Pending(f.tqt.BatchCancel), should.Match([]string{
				`["65aba3a3e6b99300" "65aba3a3e6b99400"], purpose: cancel children for 65aba3a3e6b99310 batch 0, retry # 0`,
				`["65aba3a3e6b99100"], purpose: cancel children for 65aba3a3e6b99310 batch 1, retry # 0`,
			}))
		})
	})
}

func TestBatchCancellation(t *testing.T) {
	t.Parallel()

	type fixture struct {
		ctx     context.Context
		now     time.Time
		tqt     *tqtasks.TestingState
		mgr     *managerImpl
		tID1    string
		tID2    string
		reqKey2 *datastore.Key
		tr1     *model.TaskRequest
		trs1    *model.TaskResultSummary
		trs2    *model.TaskResultSummary
		ttr     *model.TaskToRun
		trr     *model.TaskRunResult
	}

	setupBase := func(t *testing.T) *fixture {
		t.Helper()

		ctx := memory.Use(context.Background())
		datastore.GetTestable(ctx).AutoIndex(true)
		datastore.GetTestable(ctx).Consistent(true)
		now := time.Date(2024, time.January, 1, 2, 3, 4, 0, time.UTC)
		ctx, _ = testclock.UseTime(ctx, now)
		ctx, _ = tsmon.WithDummyInMemory(ctx)

		ctx, tqt := tqtasks.TestingContext(ctx)
		mgr := NewManager(tqt.Tasks, "swarming-proj", "cur-version", nil, false).(*managerImpl)

		return &fixture{
			ctx:  ctx,
			now:  now,
			tqt:  tqt,
			mgr:  mgr,
			tID1: "65aba3a3e6b99100",
			tID2: "65aba3a3e6b99200",
		}
	}

	setupWithRequests := func(t *testing.T) *fixture {
		t.Helper()
		f := setupBase(t)
		reqKey1, _ := model.TaskIDToRequestKey(f.ctx, f.tID1)
		tr1, trs1 := generateEntities(f.ctx, reqKey1, apipb.TaskState_PENDING, f.now)
		reqKey2, _ := model.TaskIDToRequestKey(f.ctx, f.tID2)
		tr2, trs2 := generateEntities(f.ctx, reqKey2, apipb.TaskState_RUNNING, f.now)
		assert.NoErr(t, datastore.Put(f.ctx, tr1, tr2, trs1, trs2))
		f.reqKey2 = reqKey2
		f.tr1 = tr1
		f.trs1 = trs1
		f.trs2 = trs2
		return f
	}

	setupFull := func(t *testing.T) *fixture {
		t.Helper()
		f := setupWithRequests(t)
		toRunKey, err := model.TaskRequestToToRunKey(f.ctx, f.tr1, 0)
		assert.NoErr(t, err)
		ttr := &model.TaskToRun{
			Key:            toRunKey,
			Expiration:     datastore.NewUnindexedOptional(f.now.Add(time.Hour)),
			RBEReservation: "reservation",
		}
		trr := &model.TaskRunResult{
			TaskResultCommon: model.TaskResultCommon{
				State: apipb.TaskState_RUNNING,
			},
			Key: model.TaskRunResultKey(f.ctx, f.reqKey2),
		}
		assert.NoErr(t, datastore.Put(f.ctx, ttr, trr))
		f.ttr = ttr
		f.trr = trr
		return f
	}

	t.Run("no tasks to cancel", func(t *testing.T) {
		f := setupBase(t)
		err := f.mgr.runBatchCancellation(f.ctx, 10, &taskspb.BatchCancelTask{})
		assert.Loosely(t, err, should.ErrLike("no tasks specified for cancellation"))
		assert.Loosely(t, f.tqt.Pending(f.tqt.PubSubNotify), should.HaveLength(0))
	})

	t.Run("all fail for unknown tasks, no retry", func(t *testing.T) {
		f := setupWithRequests(t)
		assert.NoErr(t, f.mgr.runBatchCancellation(f.ctx, 10, &taskspb.BatchCancelTask{
			Tasks:       []string{f.tID1, f.tID2},
			KillRunning: true,
		}))
		// No new retry is enqueued.
		assert.Loosely(t, f.tqt.Pending(f.tqt.BatchCancel), should.HaveLength(0))
	})

	t.Run("all failures are retriable", func(t *testing.T) {
		f := setupFull(t)
		f.mgr.testingPostCancelTxn = func(tid string) error {
			return errors.New("boom")
		}
		assert.NoErr(t, f.mgr.runBatchCancellation(f.ctx, 10, &taskspb.BatchCancelTask{
			Tasks:       []string{f.tID1, f.tID2},
			KillRunning: true,
			Purpose:     "CancelTasks request",
		}))
		// A new task is enqueued to retry both tasks.
		assert.Loosely(t, f.tqt.Pending(f.tqt.BatchCancel), should.Match([]string{
			`["65aba3a3e6b99100" "65aba3a3e6b99200"], purpose: CancelTasks request, retry # 1`,
		}))
	})

	t.Run("partial fail", func(t *testing.T) {
		f := setupFull(t)
		f.mgr.testingPostCancelTxn = func(tid string) error {
			if tid == f.tID1 {
				return errors.New("boom")
			}
			return nil
		}
		assert.NoErr(t, f.mgr.runBatchCancellation(f.ctx, 10, &taskspb.BatchCancelTask{
			Tasks:       []string{f.tID1, f.tID2},
			KillRunning: true,
			Purpose:     "CancelTasks request",
		}))
		// A new task is enqueued to retry t1 only.
		assert.Loosely(t, f.tqt.Pending(f.tqt.BatchCancel), should.Match([]string{
			`["65aba3a3e6b99100"], purpose: CancelTasks request, retry # 1`,
		}))
		// t2 is fine.
		assert.Loosely(t, f.tqt.Pending(f.tqt.CancelChildren), should.Match([]string{
			f.tID2,
		}))
		assert.NoErr(t, datastore.Get(f.ctx, f.trr, f.trs2))
		assert.Loosely(t, f.trs2.Modified, should.Match(f.trr.Modified))
		assert.Loosely(t, f.trs2.Modified, should.Match(f.now))
		assert.Loosely(t, f.trr.Killing, should.BeTrue)
	})

	t.Run("give up after sufficient retries", func(t *testing.T) {
		f := setupFull(t)
		f.mgr.testingPostCancelTxn = func(tid string) error {
			if tid == f.tID1 {
				return errors.New("boom")
			}
			return nil
		}
		assert.NoErr(t, f.mgr.runBatchCancellation(f.ctx, 10, &taskspb.BatchCancelTask{
			Tasks:       []string{f.tID1},
			KillRunning: true,
			Retries:     maxBatchCancellationRetries,
		}))
		// No new retry is enqueued.
		assert.Loosely(t, f.tqt.Pending(f.tqt.BatchCancel), should.HaveLength(0))
	})

	t.Run("success", func(t *testing.T) {
		f := setupFull(t)
		assert.NoErr(t, f.mgr.runBatchCancellation(f.ctx, 10, &taskspb.BatchCancelTask{
			Tasks:       []string{f.tID1, f.tID2},
			KillRunning: true,
			Purpose:     "CancelTasks request",
		}))

		assert.Loosely(t, f.tqt.Pending(f.tqt.CancelRBE), should.Match([]string{
			"rbe-instance/reservation",
		}))

		res := f.tqt.Pending(f.tqt.PubSubNotify)
		sort.Strings(res)
		assert.Loosely(t, res, should.Match([]string{f.tID1, f.tID2}))
		assert.Loosely(t, f.tqt.Pending(f.tqt.CancelChildren), should.Match([]string{
			f.tID2,
		}))

		assert.NoErr(t, datastore.Get(f.ctx, f.ttr, f.trr, f.trs1, f.trs2))
		assert.Loosely(t, f.trs1.Modified, should.Match(f.now))
		assert.Loosely(t, f.trs1.State, should.Equal(apipb.TaskState_CANCELED))
		assert.Loosely(t, f.ttr.IsReapable(), should.BeFalse)
		assert.Loosely(t, f.trs2.Modified, should.Match(f.trr.Modified))
		assert.Loosely(t, f.trs2.Modified, should.Match(f.now))
		assert.Loosely(t, f.trr.Killing, should.BeTrue)
	})
}
