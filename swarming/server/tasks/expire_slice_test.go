// Copyright 2025 The LUCI Authors.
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
	"testing"
	"time"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/common/tsmon"
	"go.chromium.org/luci/common/tsmon/distribution"
	"go.chromium.org/luci/common/tsmon/store"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"

	apipb "go.chromium.org/luci/swarming/proto/api_v2"
	configpb "go.chromium.org/luci/swarming/proto/config"
	"go.chromium.org/luci/swarming/server/cfg"
	"go.chromium.org/luci/swarming/server/cfg/cfgtest"
	"go.chromium.org/luci/swarming/server/metrics"
	"go.chromium.org/luci/swarming/server/model"
	"go.chromium.org/luci/swarming/server/tqtasks"
)

func TestExpireSliceTxn(t *testing.T) {
	t.Parallel()

	var (
		testTime   = time.Date(2025, time.February, 3, 4, 5, 0, 0, time.UTC)
		createTime = testTime.Add(-21 * time.Minute)
	)

	type fixture struct {
		ctx            context.Context
		tqt            *tqtasks.TestingState
		globalStore    store.Store
		cfg            *cfg.Config
		taskID         string
		reqKey         *datastore.Key
		req            *model.TaskRequest
		createEntities func(sliceIdx int, reapable bool) (*model.TaskResultSummary, *model.TaskToRun)
		run            func(ctx context.Context, op *ExpireSliceOp) (outcome *ExpireSliceTxnOutcome, err error)
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx := memory.Use(context.Background())
		ctx, _ = testclock.UseTime(ctx, testTime)
		ctx, tqt := tqtasks.TestingContext(ctx)
		ctx, _ = tsmon.WithDummyInMemory(ctx)
		globalStore := tsmon.Store(ctx)

		mgr := NewManager(tqt.Tasks, "swarming-proj", "cur-version", nil, false).(*managerImpl)

		mockCfg := &cfgtest.MockedConfigs{
			Settings: &configpb.SettingsCfg{},
			Pools: &configpb.PoolsCfg{
				Pool: []*configpb.Pool{
					{
						Name:  []string{"pool"},
						Realm: "project:realm",
						RbeMigration: &configpb.Pool_RBEMigration{
							RbeInstance: "rbe-instance",
							BotModeAllocation: []*configpb.Pool_RBEMigration_BotModeAllocation{
								{Mode: configpb.Pool_RBEMigration_BotModeAllocation_RBE, Percent: 100},
							},
						},
					},
				},
			},
		}
		p := cfgtest.MockConfigs(ctx, mockCfg)
		cachedCfg := p.Cached(ctx)

		taskID := "65aba3a3e6b99310"
		reqKey, err := model.TaskIDToRequestKey(ctx, taskID)
		assert.NoErr(t, err)

		req := &model.TaskRequest{
			Key:     reqKey,
			Created: createTime,
			Name:    "task-name",
			Tags:    []string{"pool:pool", "spec_name:spec"},
			TaskSlices: []model.TaskSlice{
				{ // Slice 0
					Properties: model.TaskProperties{
						Dimensions: model.TaskDimensions{"pool": {"pool"}},
					},
					ExpirationSecs: 600,
				},
				{ // Slice 1
					Properties: model.TaskProperties{
						Dimensions: model.TaskDimensions{"pool": {"pool"}},
					},
					ExpirationSecs: 600,
				},
			},
			Expiration:  createTime.Add(1200 * time.Second),
			RBEInstance: "rbe-instance",
			PubSubTopic: "pubsub-topic",
		}
		assert.NoErr(t, datastore.Put(ctx, req))

		createEntities := func(sliceIdx int, reapable bool) (*model.TaskResultSummary, *model.TaskToRun) {
			t.Helper()
			trs := &model.TaskResultSummary{
				Key:     model.TaskResultSummaryKey(ctx, reqKey),
				Created: createTime,
				Tags:    req.Tags,
				TaskResultCommon: model.TaskResultCommon{
					State:          apipb.TaskState_PENDING,
					Modified:       createTime,
					ServerVersions: []string{"prev-version"},
				},
				RequestPriority: 20,
			}

			ttrKey, err := model.TaskRequestToToRunKey(ctx, req, sliceIdx)
			assert.NoErr(t, err)
			ttr := &model.TaskToRun{
				Key:            ttrKey,
				Created:        createTime.Add(time.Duration(sliceIdx) * 10 * time.Minute),
				Dimensions:     req.TaskSlices[sliceIdx].Properties.Dimensions,
				RBEReservation: model.NewReservationID("swarming-proj", reqKey, sliceIdx, 0),
			}
			if reapable {
				exp := createTime.Add(time.Duration(req.TaskSlices[sliceIdx].ExpirationSecs) * time.Second)
				if sliceIdx > 0 {
					exp = createTime.Add(time.Duration(req.TaskSlices[0].ExpirationSecs+req.TaskSlices[1].ExpirationSecs) * time.Second)
				}
				ttr.Expiration.Set(exp)
			}

			trs.ActivateTaskToRun(ttr)
			assert.NoErr(t, datastore.Put(ctx, trs, ttr))
			return trs, ttr
		}

		run := func(ctx context.Context, op *ExpireSliceOp) (outcome *ExpireSliceTxnOutcome, err error) {
			err = datastore.RunInTransaction(ctx, func(ctx context.Context) (err error) {
				outcome, err = mgr.ExpireSliceTxn(ctx, op)
				return
			}, nil)
			return
		}

		return &fixture{
			ctx:            ctx,
			tqt:            tqt,
			globalStore:    globalStore,
			cfg:            cachedCfg,
			taskID:         taskID,
			reqKey:         reqKey,
			req:            req,
			createEntities: createEntities,
			run:            run,
		}
	}

	t.Run("Task Not Found", func(t *testing.T) {
		f := setup(t)
		op := &ExpireSliceOp{
			Request:  f.req,
			ToRunKey: model.TaskToRunKey(f.ctx, f.reqKey, 0, model.TaskToRunID(0)),
			Reason:   Expired,
			Config:   f.cfg,
		}
		out, err := f.run(f.ctx, op)
		assert.NoErr(t, err)
		assert.That(t, out, should.Match(&ExpireSliceTxnOutcome{}))
	})

	t.Run("Slice Already Consumed", func(t *testing.T) {
		f := setup(t)
		_, ttr := f.createEntities(0, false)
		op := &ExpireSliceOp{
			Request:  f.req,
			ToRunKey: ttr.Key,
			Reason:   Expired,
			Config:   f.cfg,
		}
		out, err := f.run(f.ctx, op)
		assert.NoErr(t, err)
		assert.That(t, out, should.Match(&ExpireSliceTxnOutcome{}))

		loadedTRS := &model.TaskResultSummary{Key: model.TaskResultSummaryKey(f.ctx, f.reqKey)}
		loadedTTR := &model.TaskToRun{Key: ttr.Key}
		assert.NoErr(t, datastore.Get(f.ctx, loadedTRS, loadedTTR))
		assert.That(t, loadedTRS.Modified, should.Match(createTime))
		assert.That(t, loadedTTR.IsReapable(), should.BeFalse)
	})

	t.Run("Expire Last Slice - Expired", func(t *testing.T) {
		f := setup(t)
		trs, ttr := f.createEntities(1, true)
		op := &ExpireSliceOp{
			Request:  f.req,
			ToRunKey: ttr.Key,
			Reason:   Expired,
			Config:   f.cfg,
		}
		out, err := f.run(f.ctx, op)
		assert.NoErr(t, err)
		assert.That(t, out, should.Match(&ExpireSliceTxnOutcome{
			Expired:   true,
			Completed: true,
		}))

		loadedTRS := &model.TaskResultSummary{Key: trs.Key}
		loadedTTR := &model.TaskToRun{Key: ttr.Key}
		assert.NoErr(t, datastore.Get(f.ctx, loadedTRS, loadedTTR))

		assert.That(t, loadedTRS.State, should.Equal(apipb.TaskState_EXPIRED))
		assert.That(t, loadedTRS.Modified, should.Match(testTime))
		assert.That(t, loadedTRS.Completed.Get(), should.Match(testTime))
		assert.That(t, loadedTRS.Abandoned.Get(), should.Match(testTime))
		assert.That(t, loadedTRS.InternalFailure, should.BeFalse)
		assert.That(t, loadedTRS.ExpirationDelay.Get(), should.Equal(time.Minute.Seconds()))
		assert.That(t, loadedTRS.SliceExpiration.IsSet(), should.BeFalse)
		assert.That(t, loadedTRS.ServerVersions, should.Match([]string{"cur-version", "prev-version"}))

		assert.That(t, loadedTTR.IsReapable(), should.BeFalse)
		assert.That(t, loadedTTR.ExpirationDelay.Get(), should.Equal(time.Minute.Seconds()))

		assert.That(t, f.tqt.Pending(f.tqt.PubSubNotify), should.Match([]string{f.taskID}))
		assert.That(t, f.tqt.Pending(f.tqt.FinalizeTask), should.Match([]string{f.taskID}))

		val := f.globalStore.Get(f.ctx, metrics.JobsCompleted, []any{"spec", "", "", "pool", "none", "success", "Expired"})
		assert.Loosely(t, val, should.Equal(1))

		val = f.globalStore.Get(f.ctx, metrics.TasksExpired, []any{"spec", "", "", "pool", "none", 20})
		assert.Loosely(t, val, should.Equal(1))

		sliceExp := f.globalStore.Get(f.ctx, metrics.TaskSliceExpirationDelay, []any{"", "none", 1, "expired"})
		assert.Loosely(t, sliceExp.(*distribution.Distribution).Sum(), should.Equal(time.Minute.Seconds()))

		taskExp := f.globalStore.Get(f.ctx, metrics.TaskExpirationDelay, []any{"", "none"})
		assert.Loosely(t, taskExp.(*distribution.Distribution).Sum(), should.Equal(time.Minute.Seconds()))
	})

	t.Run("Expire Last Slice - NoResource", func(t *testing.T) {
		f := setup(t)
		trs, ttr := f.createEntities(1, true)
		op := &ExpireSliceOp{
			Request:  f.req,
			ToRunKey: ttr.Key,
			Reason:   NoResource,
			Config:   f.cfg,
		}
		out, err := f.run(f.ctx, op)
		assert.NoErr(t, err)
		assert.That(t, out, should.Match(&ExpireSliceTxnOutcome{
			Expired:   true,
			Completed: true,
		}))

		loadedTRS := &model.TaskResultSummary{Key: trs.Key}
		loadedTTR := &model.TaskToRun{Key: ttr.Key}
		assert.NoErr(t, datastore.Get(f.ctx, loadedTRS, loadedTTR))

		assert.That(t, loadedTRS.State, should.Equal(apipb.TaskState_NO_RESOURCE))
		assert.That(t, loadedTRS.Modified, should.Match(testTime))
		assert.That(t, loadedTRS.Completed.Get(), should.Match(testTime))
		assert.That(t, loadedTRS.Abandoned.Get(), should.Match(testTime))
		assert.That(t, loadedTRS.InternalFailure, should.BeFalse)
		assert.That(t, loadedTRS.ExpirationDelay.IsSet(), should.BeFalse)
		assert.That(t, loadedTRS.SliceExpiration.IsSet(), should.BeFalse)

		assert.That(t, loadedTTR.IsReapable(), should.BeFalse)
		assert.That(t, loadedTTR.ExpirationDelay.IsSet(), should.BeFalse)

		val := f.globalStore.Get(f.ctx, metrics.JobsCompleted, []any{"spec", "", "", "pool", "none", "success", "No resource available"})
		assert.Loosely(t, val, should.Equal(1))

		// NoResource task is not reported to metrics.TasksExpired.
		val = f.globalStore.Get(f.ctx, metrics.TasksExpired, []any{"spec", "", "", "pool", "none", 20})
		assert.Loosely(t, val, should.BeNil)

		sliceExp := f.globalStore.Get(f.ctx, metrics.TaskSliceExpirationDelay, []any{"", "none", 1, "expired"})
		assert.That(t, sliceExp, should.BeNil)

		taskExp := f.globalStore.Get(f.ctx, metrics.TaskExpirationDelay, []any{"", "none"})
		assert.That(t, taskExp, should.BeNil)
	})

	t.Run("Expire Last Slice - BotInternalError", func(t *testing.T) {
		f := setup(t)
		trs, ttr := f.createEntities(1, true)
		culpritBot := "culprit-bot-1"
		op := &ExpireSliceOp{
			Request:      f.req,
			ToRunKey:     ttr.Key,
			Reason:       BotInternalError,
			CulpritBotID: culpritBot,
			Config:       f.cfg,
		}
		out, err := f.run(f.ctx, op)
		assert.NoErr(t, err)
		assert.That(t, out, should.Match(&ExpireSliceTxnOutcome{
			Expired:   true,
			Completed: true,
		}))

		loadedTRS := &model.TaskResultSummary{Key: trs.Key}
		loadedTTR := &model.TaskToRun{Key: ttr.Key}
		assert.NoErr(t, datastore.Get(f.ctx, loadedTRS, loadedTTR))

		assert.That(t, loadedTRS.State, should.Equal(apipb.TaskState_BOT_DIED))
		assert.That(t, loadedTRS.Modified, should.Match(testTime))
		assert.That(t, loadedTRS.Completed.Get(), should.Match(testTime))
		assert.That(t, loadedTRS.Abandoned.Get(), should.Match(testTime))
		assert.That(t, loadedTRS.InternalFailure, should.BeTrue)
		assert.That(t, loadedTRS.BotID.Get(), should.Equal(culpritBot))
		assert.That(t, loadedTRS.ExpirationDelay.IsSet(), should.BeFalse)
		assert.That(t, loadedTRS.SliceExpiration.IsSet(), should.BeFalse)

		assert.That(t, loadedTTR.IsReapable(), should.BeFalse)
		assert.That(t, loadedTTR.ExpirationDelay.IsSet(), should.BeFalse)

		val := f.globalStore.Get(f.ctx, metrics.JobsCompleted, []any{"spec", "", "", "pool", "none", "infra_failure", "Bot died"})
		assert.Loosely(t, val, should.Equal(1))
	})

	t.Run("Expire Last Slice - InvalidArgument", func(t *testing.T) {
		f := setup(t)
		now := createTime.Add(5 * time.Minute)
		ctx, _ := testclock.UseTime(f.ctx, now)
		trs, ttr := f.createEntities(1, true)
		op := &ExpireSliceOp{
			Request:  f.req,
			ToRunKey: ttr.Key,
			Reason:   Expired,
			Config:   f.cfg,
		}
		out, err := f.run(ctx, op)
		assert.NoErr(t, err)
		assert.That(t, out, should.Match(&ExpireSliceTxnOutcome{
			Expired:   true,
			Completed: true,
		}))

		loadedTRS := &model.TaskResultSummary{Key: trs.Key}
		loadedTTR := &model.TaskToRun{Key: ttr.Key}
		assert.NoErr(t, datastore.Get(ctx, loadedTRS, loadedTTR))

		assert.That(t, loadedTRS.State, should.Equal(apipb.TaskState_EXPIRED))
		assert.That(t, loadedTRS.Modified, should.Match(now))
		assert.That(t, loadedTRS.Completed.Get(), should.Match(now))
		assert.That(t, loadedTRS.Abandoned.Get(), should.Match(now))
		assert.That(t, loadedTRS.InternalFailure, should.BeFalse)

		// The task is not really expired.
		assert.That(t, loadedTRS.ExpirationDelay.Get(), should.Equal(0.0))
		assert.That(t, loadedTRS.SliceExpiration.IsSet(), should.BeFalse)
		assert.That(t, loadedTRS.ServerVersions, should.Match([]string{"cur-version", "prev-version"}))

		assert.That(t, loadedTTR.IsReapable(), should.BeFalse)
		// The slice is not really expired.
		assert.That(t, loadedTTR.ExpirationDelay.Get(), should.Equal(0.0))

		val := f.globalStore.Get(ctx, metrics.JobsCompleted, []any{"spec", "", "", "pool", "none", "success", "Expired"})
		assert.Loosely(t, val, should.Equal(1))
	})

	t.Run("Expire Intermediate Slice", func(t *testing.T) {
		f := setup(t)
		trs, ttr := f.createEntities(0, true)
		op := &ExpireSliceOp{
			Request:  f.req,
			ToRunKey: ttr.Key,
			Reason:   Expired,
			Config:   f.cfg,
		}
		out, err := f.run(f.ctx, op)
		assert.NoErr(t, err)
		assert.That(t, out, should.Match(&ExpireSliceTxnOutcome{
			Expired: true,
		}))

		loadedTRS := &model.TaskResultSummary{Key: trs.Key}
		loadedTTR := &model.TaskToRun{Key: ttr.Key}
		nextTTRKey, _ := model.TaskRequestToToRunKey(f.ctx, f.req, 1)
		nextTTR := &model.TaskToRun{Key: nextTTRKey}
		assert.NoErr(t, datastore.Get(f.ctx, loadedTRS, loadedTTR, nextTTR))

		assert.That(t, loadedTRS.State, should.Equal(apipb.TaskState_PENDING)) // Still pending
		assert.That(t, loadedTRS.Modified, should.Match(testTime))
		assert.That(t, loadedTRS.CurrentTaskSlice, should.Equal(int64(1)))                            // Moved to next slice
		assert.That(t, loadedTRS.SliceExpiration.Get(), should.Match(createTime.Add(20*time.Minute))) // slice 1 expiry time
		assert.That(t, loadedTRS.Completed.IsSet(), should.BeFalse)
		assert.That(t, loadedTRS.Abandoned.IsSet(), should.BeFalse)
		assert.That(t, loadedTRS.ServerVersions, should.Match([]string{"cur-version", "prev-version"}))

		assert.That(t, loadedTTR.IsReapable(), should.BeFalse) // First slice consumed
		assert.That(t, loadedTTR.ExpirationDelay.Get(), should.Equal(11*time.Minute.Seconds()))

		assert.That(t, nextTTR.IsReapable(), should.BeTrue) // Next slice created and reapable
		assert.That(t, nextTTR.TaskSliceIndex(), should.Equal(1))
		assert.That(t, nextTTR.RBEReservation, should.Equal(model.NewReservationID("swarming-proj", f.reqKey, 1, 0)))

		// Check TQ tasks
		assert.That(t, f.tqt.Pending(f.tqt.EnqueueRBE), should.Match([]string{
			"rbe-instance/" + nextTTR.RBEReservation,
		}))
		assert.Loosely(t, f.tqt.Pending(f.tqt.PubSubNotify), should.HaveLength(0)) // No notification for intermediate slice expiry
		assert.Loosely(t, f.tqt.Pending(f.tqt.FinalizeTask), should.HaveLength(0))

		// Check metrics (should not report completion and task expiration)
		val := f.globalStore.Get(f.ctx, metrics.JobsCompleted, []any{"spec", "", "", "pool", "rbe-instance", "infra_failure", "Expired"})
		assert.Loosely(t, val, should.BeNil)

		val = f.globalStore.Get(f.ctx, metrics.TasksExpired, []any{"spec", "", "", "pool", "none", 20})
		assert.Loosely(t, val, should.BeNil)

		sliceExp := f.globalStore.Get(f.ctx, metrics.TaskSliceExpirationDelay, []any{"", "none", 0, "expired"})
		assert.Loosely(t, sliceExp.(*distribution.Distribution).Sum(), should.Equal(11*time.Minute.Seconds()))

		taskExp := f.globalStore.Get(f.ctx, metrics.TaskExpirationDelay, []any{"", "none"})
		assert.That(t, taskExp, should.BeNil)
	})
}
