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

	"github.com/google/go-cmp/cmp"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/registry"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"

	apipb "go.chromium.org/luci/swarming/proto/api_v2"
	"go.chromium.org/luci/swarming/server/model"
	"go.chromium.org/luci/swarming/server/tqtasks"
)

func init() {
	registry.RegisterCmpOption(cmp.AllowUnexported(
		datastore.Nullable[int64, datastore.Indexed]{},
		datastore.Nullable[string, datastore.Indexed]{},
		datastore.Nullable[time.Time, datastore.Indexed]{},
		datastore.Optional[[]byte, datastore.Indexed]{},
		datastore.Optional[float64, datastore.Unindexed]{},
		datastore.Optional[int64, datastore.Indexed]{},
		datastore.Optional[int64, datastore.Unindexed]{},
		datastore.Optional[string, datastore.Unindexed]{},
		datastore.Optional[time.Time, datastore.Indexed]{},
		datastore.Optional[time.Time, datastore.Unindexed]{},
	))
}

func TestClaimOp(t *testing.T) {
	t.Parallel()

	var (
		testTime   = time.Date(2044, time.February, 3, 4, 5, 0, 0, time.UTC)
		beforeTime = testTime.Add(-time.Hour)
		createTime = testTime.Add(-20 * time.Minute)
	)

	type fixture struct {
		ctx       context.Context
		tqt       *tqtasks.TestingState
		taskID    string
		reqKey    *datastore.Key
		dims      model.TaskDimensions
		trs       *model.TaskResultSummary
		claimOp   *ClaimOp
		createTTR func(claimID *string, claimedAt time.Time) *datastore.Key
		run       func(ttrKey *datastore.Key) *ClaimOpOutcome
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx := memory.Use(context.Background())
		ctx, _ = testclock.UseTime(ctx, testTime)
		ctx, tqt := tqtasks.TestingContext(ctx)

		mgr := NewManager(tqt.Tasks, "swarming-proj", "cur-version", nil, false)

		taskID := "65aba3a3e6b99310"
		reqKey, err := model.TaskIDToRequestKey(ctx, taskID)
		assert.NoErr(t, err)

		dims := model.TaskDimensions{"pool": {"some-pool"}, "os": {"Linux"}}

		req := &model.TaskRequest{
			Key:                  reqKey,
			Created:              createTime,
			Tags:                 []string{"k1:v1", "k2:v2"},
			Name:                 "task-name",
			User:                 "some-user",
			PubSubTopic:          "pubsub-topic",
			HasBuildTask:         true,
			BotPingToleranceSecs: 120,
			TaskSlices: []model.TaskSlice{
				{
					Properties: model.TaskProperties{Dimensions: dims},
				},
				{
					Properties: model.TaskProperties{Dimensions: dims},
				},
			},
		}
		trs := &model.TaskResultSummary{
			Key:             model.TaskResultSummaryKey(ctx, reqKey),
			Created:         createTime,
			Tags:            req.Tags,
			SliceExpiration: datastore.NewUnindexedOptional(testTime.Add(time.Hour)),
			TaskResultCommon: model.TaskResultCommon{
				State:          apipb.TaskState_PENDING,
				Modified:       createTime,
				ServerVersions: []string{"prev-version"},
				ResultDBInfo: model.ResultDBInfo{
					Hostname:   "hostname",
					Invocation: "inv",
				},
			},
		}
		assert.NoErr(t, datastore.Put(ctx, req, trs))

		createTTR := func(claimID *string, claimedAt time.Time) *datastore.Key {
			t.Helper()
			var exp datastore.Optional[time.Time, datastore.Unindexed]
			var clID datastore.Optional[string, datastore.Unindexed]
			var clAt datastore.Optional[time.Time, datastore.Unindexed]
			if claimID == nil {
				exp.Set(testTime.Add(time.Hour))
			} else {
				clID.Set(*claimID)
				clAt.Set(claimedAt)
			}
			ttr := &model.TaskToRun{
				Key:        model.TaskToRunKey(ctx, reqKey, 1, model.TaskToRunID(1)),
				Created:    createTime,
				Dimensions: dims,
				Expiration: exp,
				ClaimID:    clID,
				ClaimedAt:  clAt,
			}
			assert.NoErr(t, datastore.Put(ctx, ttr))
			return ttr.Key
		}

		claimOp := &ClaimOp{
			Request: req,
			ClaimID: "bot:claim-id",
			BotDimensions: map[string][]string{
				"id":   {"bot-id"},
				"pool": {"some-pool"},
				"os":   {"Linux", "Ubuntu"},
			},
			BotVersion:          "bot-version",
			BotLogsCloudProject: "bot-logs",
			BotIdleSince:        testTime.Add(-time.Hour),
			BotOwners:           []string{"owner-1", "owner-2"},
		}

		run := func(ttrKey *datastore.Key) *ClaimOpOutcome {
			t.Helper()
			var outcome *ClaimOpOutcome
			err := datastore.RunInTransaction(ctx, func(ctx context.Context) error {
				op := *claimOp
				op.TaskToRunKey = ttrKey
				var err error
				outcome, err = mgr.ClaimTxn(ctx, &op)
				return err
			}, nil)
			assert.NoErr(t, err)
			return outcome
		}

		return &fixture{
			ctx:       ctx,
			tqt:       tqt,
			taskID:    taskID,
			reqKey:    reqKey,
			dims:      dims,
			trs:       trs,
			claimOp:   claimOp,
			createTTR: createTTR,
			run:       run,
		}
	}

	t.Run("Success", func(t *testing.T) {
		f := setup(t)
		ttrKey := f.createTTR(nil, time.Time{})
		outcome := f.run(ttrKey)
		assert.That(t, outcome.Claimed, should.BeTrue)
		assert.That(t, outcome.ClaimedAt, should.Match(testTime))
		assert.That(t, f.tqt.Pending(f.tqt.PubSubNotify), should.Match([]string{f.taskID}))
		assert.That(t, f.tqt.Pending(f.tqt.BuildbucketNotify), should.Match([]string{f.taskID}))

		trr := &model.TaskRunResult{Key: model.TaskRunResultKey(f.ctx, f.reqKey)}
		assert.NoErr(t, datastore.Get(f.ctx, trr))
		assert.That(t, trr, should.Match(&model.TaskRunResult{
			Key:            trr.Key,
			RequestCreated: createTime,
			RequestTags:    []string{"k1:v1", "k2:v2"},
			RequestName:    "task-name",
			RequestUser:    "some-user",
			BotID:          "bot-id",
			DeadAfter:      datastore.NewUnindexedOptional(testTime.Add(120 * time.Second)),
			TaskResultCommon: model.TaskResultCommon{
				State:               apipb.TaskState_RUNNING,
				Modified:            testTime,
				BotVersion:          f.claimOp.BotVersion,
				BotDimensions:       f.claimOp.BotDimensions,
				BotIdleSince:        datastore.NewUnindexedOptional(f.claimOp.BotIdleSince),
				BotLogsCloudProject: f.claimOp.BotLogsCloudProject,
				BotOwners:           []string{"owner-1", "owner-2"},
				ServerVersions:      []string{"cur-version"},
				CurrentTaskSlice:    1,
				Started:             datastore.NewIndexedNullable(testTime),
				ResultDBInfo: model.ResultDBInfo{
					Hostname:   "hostname",
					Invocation: "inv",
				},
			},
		}))

		updatedTRS := &model.TaskResultSummary{Key: f.trs.Key}
		assert.NoErr(t, datastore.Get(f.ctx, updatedTRS))
		assert.That(t, updatedTRS, should.Match(&model.TaskResultSummary{
			Key:       updatedTRS.Key,
			Created:   f.trs.Created,
			Tags:      f.trs.Tags,
			BotID:     datastore.NewUnindexedOptional("bot-id"),
			TryNumber: datastore.NewIndexedNullable(int64(1)),
			TaskResultCommon: model.TaskResultCommon{
				State:               apipb.TaskState_RUNNING,
				Modified:            testTime,
				BotVersion:          f.claimOp.BotVersion,
				BotDimensions:       f.claimOp.BotDimensions,
				BotIdleSince:        datastore.NewUnindexedOptional(f.claimOp.BotIdleSince),
				BotLogsCloudProject: f.claimOp.BotLogsCloudProject,
				BotOwners:           []string{"owner-1", "owner-2"},
				ServerVersions:      []string{"cur-version", "prev-version"},
				CurrentTaskSlice:    1,
				Started:             datastore.NewIndexedNullable(testTime),
				ResultDBInfo: model.ResultDBInfo{
					Hostname:   "hostname",
					Invocation: "inv",
				},
			},
		}))

		updatedTTR := &model.TaskToRun{Key: ttrKey}
		assert.NoErr(t, datastore.Get(f.ctx, updatedTTR))
		assert.That(t, updatedTTR, should.Match(&model.TaskToRun{
			Key:        ttrKey,
			Created:    createTime,
			Dimensions: f.dims,
			ClaimID:    datastore.NewUnindexedOptional("bot:claim-id"),
			ClaimedAt:  datastore.NewUnindexedOptional(testTime),
		}))
	})

	t.Run("Missing task", func(t *testing.T) {
		f := setup(t)
		// Note: skip calling createTTR, we want it missing.
		outcome := f.run(model.TaskToRunKey(f.ctx, f.reqKey, 1, model.TaskToRunID(1)))
		assert.That(t, outcome.Claimed, should.BeFalse)
		assert.That(t, outcome.ClaimedAt, should.Match(time.Time{}))
		assert.That(t, outcome.Unavailable, should.Equal("No such task"))
		assert.That(t, f.tqt.Pending(f.tqt.PubSubNotify), should.Match([]string(nil)))
		assert.That(t, f.tqt.Pending(f.tqt.BuildbucketNotify), should.Match([]string(nil)))
	})

	t.Run("Expired TTR", func(t *testing.T) {
		f := setup(t)
		emptyClaimID := ""
		outcome := f.run(f.createTTR(&emptyClaimID, beforeTime))
		assert.That(t, outcome.Claimed, should.BeFalse)
		assert.That(t, outcome.ClaimedAt, should.Match(time.Time{}))
		assert.That(t, outcome.Unavailable, should.Equal("The task slice has expired or was cancelled"))
		assert.That(t, f.tqt.Pending(f.tqt.PubSubNotify), should.Match([]string(nil)))
		assert.That(t, f.tqt.Pending(f.tqt.BuildbucketNotify), should.Match([]string(nil)))
	})

	t.Run("Already claimed by us", func(t *testing.T) {
		f := setup(t)
		existingClaimID := "bot:claim-id"
		outcome := f.run(f.createTTR(&existingClaimID, beforeTime))
		assert.That(t, outcome.Claimed, should.BeFalse)
		assert.That(t, outcome.ClaimedAt, should.Match(beforeTime))
		assert.That(t, outcome.Unavailable, should.Equal(""))
		assert.That(t, f.tqt.Pending(f.tqt.PubSubNotify), should.Match([]string(nil)))
		assert.That(t, f.tqt.Pending(f.tqt.BuildbucketNotify), should.Match([]string(nil)))
	})

	t.Run("Already claimed by someone else", func(t *testing.T) {
		f := setup(t)
		existingClaimID := "bot:another-claim-id"
		outcome := f.run(f.createTTR(&existingClaimID, beforeTime))
		assert.That(t, outcome.Claimed, should.BeFalse)
		assert.That(t, outcome.ClaimedAt, should.Match(time.Time{}))
		assert.That(t, outcome.Unavailable, should.Equal(`Already claimed by "bot:another-claim-id"`))
		assert.That(t, f.tqt.Pending(f.tqt.PubSubNotify), should.Match([]string(nil)))
		assert.That(t, f.tqt.Pending(f.tqt.BuildbucketNotify), should.Match([]string(nil)))
	})
}
