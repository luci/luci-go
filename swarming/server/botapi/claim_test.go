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

package botapi

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/registry"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/secrets"

	configpb "go.chromium.org/luci/swarming/proto/config"
	internalspb "go.chromium.org/luci/swarming/proto/internals"
	"go.chromium.org/luci/swarming/server/botinfo"
	"go.chromium.org/luci/swarming/server/botsession"
	"go.chromium.org/luci/swarming/server/botsrv"
	"go.chromium.org/luci/swarming/server/botstate"
	"go.chromium.org/luci/swarming/server/cfg/cfgtest"
	"go.chromium.org/luci/swarming/server/hmactoken"
	"go.chromium.org/luci/swarming/server/model"
	"go.chromium.org/luci/swarming/server/tasks"
)

func init() {
	registry.RegisterCmpOption(cmp.AllowUnexported(
		datastore.Nullable[string, datastore.Indexed]{},
	))
}

func TestClaim(t *testing.T) {
	t.Parallel()

	var (
		testTime   = time.Date(2044, time.February, 3, 4, 5, 0, 0, time.UTC)
		beforeTime = testTime.Add(-5 * time.Hour)
		idleSince  = testTime.Add(-time.Hour)
	)

	const (
		taskID   = "65aba3a3e6b99310"
		runID    = "65aba3a3e6b99311"
		ttrShard = int32(5)
	)
	ttrID := model.TaskToRunID(0)

	secret := hmactoken.NewStaticSecret(secrets.Secret{
		Active: []byte("secret"),
	})

	taskProps := model.TaskProperties{
		ExecutionTimeoutSecs: 3600,
		GracePeriodSecs:      300,
	}

	prepBotSrvReq := func() *botsrv.Request {
		return &botsrv.Request{
			Session: &internalspb.Session{
				BotId: "bot-id",
				BotConfig: &internalspb.BotConfig{
					LogsCloudProject: "logs-cloud-project",
				},
				SessionId:    "session-id",
				LastSyncTime: timestamppb.New(testTime),
			},
			Dimensions: []string{
				"id:bot-id",
				"pool:bot-pool",
			},
		}
	}

	sessionCfgExp := func(session []byte) time.Time {
		pb, err := botsession.Unmarshal(session, secret)
		if err != nil {
			panic(err)
		}
		return pb.BotConfig.Expiry.AsTime()
	}

	expectedCfgExp := func(claimedAt time.Time) time.Time {
		return claimedAt.Add(maxPossibleTaskRuntime(&taskProps))
	}

	type claimFixture struct {
		ctx      context.Context
		srv      *BotAPIServer
		prepTask func(dims model.TaskDimensions, claimID *string, claimedAt time.Time) (*model.TaskRequest, *model.TaskToRun)
		call     func(req *ClaimRequest) (*ClaimResponse, error)
	}

	setup := func(t *testing.T) *claimFixture {
		t.Helper()

		ctx := memory.Use(context.Background())
		ctx, _ = testclock.UseTime(ctx, testTime)

		reqKey, err := model.TaskIDToRequestKey(ctx, taskID)
		assert.NoErr(t, err)

		srv := &BotAPIServer{
			cfg:        cfgtest.MockConfigs(ctx, cfgtest.NewMockedConfigs()),
			hmacSecret: secret,
			version:    "server-ver",
		}

		prepTask := func(dims model.TaskDimensions, claimID *string, claimedAt time.Time) (*model.TaskRequest, *model.TaskToRun) {
			t.Helper()
			var claim datastore.Optional[string, datastore.Unindexed]
			var cldAt datastore.Optional[time.Time, datastore.Unindexed]
			var exp datastore.Optional[time.Time, datastore.Unindexed]
			if claimID != nil {
				claim.Set(*claimID)
				cldAt.Set(claimedAt)
			} else {
				exp.Set(testTime.Add(time.Hour))
			}
			props := taskProps
			props.Dimensions = dims
			req := &model.TaskRequest{
				Key:  reqKey,
				Name: "task-name",
				TaskSlices: []model.TaskSlice{
					{
						Properties: props,
					},
				},
			}
			ttr := &model.TaskToRun{
				Key:        model.TaskToRunKey(ctx, reqKey, ttrShard, ttrID),
				Dimensions: dims,
				Expiration: exp,
				ClaimID:    claim,
				ClaimedAt:  cldAt,
			}
			assert.NoErr(t, datastore.Put(ctx, req, ttr))
			return req, ttr
		}

		call := func(req *ClaimRequest) (*ClaimResponse, error) {
			ctx := auth.WithState(ctx, &authtest.FakeState{
				Identity: "bot:bot-id",
			})
			resp, err := srv.Claim(ctx, req, prepBotSrvReq())
			if err != nil {
				return nil, err
			}
			return resp.(*ClaimResponse), nil
		}

		return &claimFixture{
			ctx:      ctx,
			srv:      srv,
			prepTask: prepTask,
			call:     call,
		}
	}

	t.Run("Bad request", func(t *testing.T) {
		f := setup(t)
		calls := []ClaimRequest{
			{ClaimID: "", TaskID: taskID, TaskToRunID: ttrID},
			{ClaimID: "claim-id", TaskID: "", TaskToRunID: ttrID},
			{ClaimID: "claim-id", TaskID: taskID},
			{ClaimID: "claim-id", TaskID: "huh", TaskToRunID: ttrID},
		}
		for _, c := range calls {
			_, err := f.call(&c)
			assert.That(t, status.Code(err), should.Equal(codes.InvalidArgument))
		}
	})

	t.Run("No task", func(t *testing.T) {
		f := setup(t)
		resp, err := f.call(&ClaimRequest{
			ClaimID:     "claim-id",
			TaskID:      taskID,
			TaskToRunID: ttrID,
		})
		assert.NoErr(t, err)
		assert.That(t, resp, should.Match(&ClaimResponse{
			Cmd:    ClaimSkip,
			Reason: "No such task",
		}))
	})

	t.Run("Stale session config", func(t *testing.T) {
		f := setup(t)
		botSrvReq := prepBotSrvReq()
		botSrvReq.Session.LastSyncTime = timestamppb.New(testTime.Add(-time.Hour))
		_, err := f.srv.Claim(f.ctx, &ClaimRequest{
			ClaimID:     "claim-id",
			TaskID:      taskID,
			TaskToRunID: ttrID,
		}, botSrvReq)
		assert.That(t, status.Code(err), should.Equal(codes.FailedPrecondition))
	})

	t.Run("Ignores broken state", func(t *testing.T) {
		f := setup(t)
		_, err := f.call(&ClaimRequest{
			ClaimID:     "claim-id",
			TaskID:      taskID,
			TaskToRunID: ttrID,
			State:       botstate.Dict{JSON: []byte("broken")},
		})
		assert.NoErr(t, err)
	})

	t.Run("Dimensions mismatch", func(t *testing.T) {
		f := setup(t)
		f.prepTask(model.TaskDimensions{"pool": {"another-pool"}}, nil, time.Time{})
		resp, err := f.call(&ClaimRequest{
			ClaimID:        "new-claim-id",
			TaskID:         taskID,
			TaskToRunShard: ttrShard,
			TaskToRunID:    ttrID,
		})
		assert.NoErr(t, err)
		assert.That(t, resp, should.Match(&ClaimResponse{
			Cmd:    ClaimSkip,
			Reason: "Dimensions mismatch",
		}))
	})

	t.Run("Expired", func(t *testing.T) {
		f := setup(t)
		existingClaimID := "" // means the slice expired
		f.prepTask(model.TaskDimensions{"pool": {"bot-pool"}}, &existingClaimID, beforeTime)
		resp, err := f.call(&ClaimRequest{
			ClaimID:        "new-claim-id",
			TaskID:         taskID,
			TaskToRunShard: ttrShard,
			TaskToRunID:    ttrID,
		})
		assert.NoErr(t, err)
		assert.That(t, resp, should.Match(&ClaimResponse{
			Cmd:    ClaimSkip,
			Reason: "The task slice has expired or was cancelled",
		}))
	})

	t.Run("Claimed by someone else", func(t *testing.T) {
		f := setup(t)
		existingClaimID := "another-bot:new-claim-id"
		f.prepTask(model.TaskDimensions{"pool": {"bot-pool"}}, &existingClaimID, beforeTime)
		resp, err := f.call(&ClaimRequest{
			ClaimID:        "new-claim-id",
			TaskID:         taskID,
			TaskToRunShard: ttrShard,
			TaskToRunID:    ttrID,
		})
		assert.NoErr(t, err)
		assert.That(t, resp, should.Match(&ClaimResponse{
			Cmd:    ClaimSkip,
			Reason: `Already claimed by "another-bot:new-claim-id"`,
		}))
	})

	t.Run("Claimed by us already", func(t *testing.T) {
		f := setup(t)
		existingClaimID := "bot-id:new-claim-id"
		f.prepTask(model.TaskDimensions{"pool": {"bot-pool"}}, &existingClaimID, beforeTime)
		resp, err := f.call(&ClaimRequest{
			ClaimID:        "new-claim-id",
			TaskID:         taskID,
			TaskToRunShard: ttrShard,
			TaskToRunID:    ttrID,
		})
		assert.NoErr(t, err)
		// Note: detailed tests for this response are in TestClaimTaskResponse.
		assert.That(t, resp, should.Match(&ClaimResponse{
			Cmd:     ClaimRun,
			TaskID:  runID,
			Session: resp.Session,
			Manifest: &TaskManifest{
				TaskID:          runID,
				Dimensions:      model.TaskDimensions{"pool": {"bot-pool"}},
				GracePeriodSecs: taskProps.GracePeriodSecs,
				HardTimeoutSecs: taskProps.ExecutionTimeoutSecs,
				ServiceAccounts: TaskServiceAccounts{
					System: TaskServiceAccount{ServiceAccount: "none"},
					Task:   TaskServiceAccount{ServiceAccount: "none"},
				},
				BotID:              "bot-id",
				BotDimensions:      map[string][]string{"id": {"bot-id"}, "pool": {"bot-pool"}},
				BotAuthenticatedAs: "bot:bot-id",
			},
		}))
		assert.That(t, sessionCfgExp(resp.Session), should.Match(expectedCfgExp(beforeTime)))
	})

	t.Run("Claim txn OK", func(t *testing.T) {
		f := setup(t)
		var botInfoUpdate *botinfo.Update
		f.srv.submitUpdate = func(ctx context.Context, u *botinfo.Update) error {
			u.PanicIfInvalid(u.EventType, false)
			botInfoUpdate = u
			return datastore.RunInTransaction(ctx, func(ctx context.Context) error {
				res, err := u.Prepare(ctx, &model.BotInfo{
					Key: model.BotInfoKey(ctx, u.BotID),
					BotCommon: model.BotCommon{
						Version:   "bot-version",
						IdleSince: datastore.NewUnindexedOptional(idleSince),
					},
				})
				assert.NoErr(t, err)
				assert.That(t, res.Proceed, should.BeTrue)
				return nil
			}, nil)
		}

		var claimOp *tasks.ClaimOp
		f.srv.tasksManager = &tasks.MockedManager{
			ClaimTxnMock: func(ctx context.Context, op *tasks.ClaimOp) (*tasks.ClaimOpOutcome, error) {
				claimOp = op
				return &tasks.ClaimOpOutcome{
					Claimed:   true,
					ClaimedAt: testTime,
				}, nil
			},
		}

		req, ttr := f.prepTask(model.TaskDimensions{"pool": {"bot-pool"}}, nil, time.Time{})
		resp, err := f.call(&ClaimRequest{
			ClaimID:        "new-claim-id",
			TaskID:         taskID,
			TaskToRunShard: ttrShard,
			TaskToRunID:    ttrID,
			State:          botstate.Dict{JSON: []byte(`{"some": "state"}`)},
		})
		assert.NoErr(t, err)
		assert.That(t, resp, should.Match(&ClaimResponse{
			Cmd:      ClaimRun,
			TaskID:   runID,
			Session:  resp.Session,
			Manifest: resp.Manifest,
		}))
		assert.That(t, sessionCfgExp(resp.Session), should.Match(expectedCfgExp(testTime)))

		botInfoUpdate.TasksManager = nil // non-comparable
		assert.That(t, botInfoUpdate, should.Match(&botinfo.Update{
			BotID:         "bot-id",
			EventType:     model.BotEventTask,
			EventDedupKey: "new-claim-id",
			Prepare:       botInfoUpdate.Prepare,
			State:         &botstate.Dict{JSON: []byte(`{"some": "state"}`)},
			CallInfo: &botinfo.CallInfo{
				SessionID:       "session-id",
				ExternalIP:      "127.0.0.1",
				AuthenticatedAs: "bot:bot-id",
			},
			TaskInfo: &botinfo.TaskInfo{
				TaskID:    runID,
				TaskName:  "task-name",
				TaskFlags: 0,
			},
		}))

		assert.That(t, claimOp, should.Match(&tasks.ClaimOp{
			Request:             req,
			TaskToRunKey:        ttr.Key,
			ClaimID:             "bot-id:new-claim-id",
			BotDimensions:       model.BotDimensions{"id": {"bot-id"}, "pool": {"bot-pool"}},
			BotVersion:          "bot-version",
			BotLogsCloudProject: "logs-cloud-project",
			BotIdleSince:        idleSince,
		}))
	})

	t.Run("Claim txn unavailable", func(t *testing.T) {
		f := setup(t)
		f.srv.submitUpdate = func(ctx context.Context, u *botinfo.Update) error {
			u.PanicIfInvalid(u.EventType, false)
			return datastore.RunInTransaction(ctx, func(ctx context.Context) error {
				res, err := u.Prepare(ctx, &model.BotInfo{
					Key: model.BotInfoKey(ctx, u.BotID),
					BotCommon: model.BotCommon{
						Version:   "bot-version",
						IdleSince: datastore.NewUnindexedOptional(idleSince),
					},
				})
				assert.NoErr(t, err)
				assert.That(t, res.Proceed, should.BeFalse)
				return nil
			}, nil)
		}

		f.srv.tasksManager = &tasks.MockedManager{
			ClaimTxnMock: func(ctx context.Context, op *tasks.ClaimOp) (*tasks.ClaimOpOutcome, error) {
				return &tasks.ClaimOpOutcome{Unavailable: "unavailable"}, nil
			},
		}

		f.prepTask(model.TaskDimensions{"pool": {"bot-pool"}}, nil, time.Time{})
		resp, err := f.call(&ClaimRequest{
			ClaimID:        "new-claim-id",
			TaskID:         taskID,
			TaskToRunShard: ttrShard,
			TaskToRunID:    ttrID,
		})
		assert.NoErr(t, err)
		assert.That(t, resp, should.Match(&ClaimResponse{
			Cmd:    ClaimSkip,
			Reason: "unavailable",
		}))
	})

	t.Run("Claim txn already claimed", func(t *testing.T) {
		f := setup(t)
		f.srv.submitUpdate = func(ctx context.Context, u *botinfo.Update) error {
			u.PanicIfInvalid(u.EventType, false)
			return datastore.RunInTransaction(ctx, func(ctx context.Context) error {
				res, err := u.Prepare(ctx, &model.BotInfo{
					Key: model.BotInfoKey(ctx, u.BotID),
					BotCommon: model.BotCommon{
						Version:   "bot-version",
						IdleSince: datastore.NewUnindexedOptional(idleSince),
					},
				})
				assert.NoErr(t, err)
				assert.That(t, res.Proceed, should.BeFalse)
				return nil
			}, nil)
		}

		f.srv.tasksManager = &tasks.MockedManager{
			ClaimTxnMock: func(ctx context.Context, op *tasks.ClaimOp) (*tasks.ClaimOpOutcome, error) {
				return &tasks.ClaimOpOutcome{
					Claimed:   false,      // was already claimed by us
					ClaimedAt: beforeTime, // at this time
				}, nil
			},
		}

		f.prepTask(model.TaskDimensions{"pool": {"bot-pool"}}, nil, time.Time{})
		resp, err := f.call(&ClaimRequest{
			ClaimID:        "new-claim-id",
			TaskID:         taskID,
			TaskToRunShard: ttrShard,
			TaskToRunID:    ttrID,
		})
		assert.NoErr(t, err)
		assert.That(t, resp, should.Match(&ClaimResponse{
			Cmd:      ClaimRun,
			TaskID:   runID,
			Session:  resp.Session,
			Manifest: resp.Manifest,
		}))
		assert.That(t, sessionCfgExp(resp.Session), should.Match(expectedCfgExp(beforeTime)))
	})
}

func TestFetchClaimDetails(t *testing.T) {
	t.Parallel()

	type fixture struct {
		ctx                  context.Context
		srv                  BotAPIServer
		botReq               botsrv.Request
		storeTaskRequest     func(slices []model.TaskSlice)
		storeSecretBytes     func(blob []byte)
		storedNamedCacheHint func(os, pool, cache string, val int64)
		ttr                  func(sliceIdx int) *model.TaskToRun
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx := memory.Use(context.Background())

		taskID := "65aba3a3e6b99310"
		reqKey, err := model.TaskIDToRequestKey(ctx, taskID)
		assert.NoErr(t, err)

		srv := BotAPIServer{
			cfg: cfgtest.MockConfigs(ctx, cfgtest.NewMockedConfigs()),
		}
		botReq := botsrv.Request{
			Session: &internalspb.Session{
				LastSeenConfig: timestamppb.New(time.Date(2023, time.January, 1, 2, 3, 4, 0, time.UTC)),
			},
		}

		storeTaskRequest := func(slices []model.TaskSlice) {
			t.Helper()
			assert.NoErr(t, datastore.Put(ctx, &model.TaskRequest{
				Key:        reqKey,
				TaskSlices: slices,
			}))
		}

		storeSecretBytes := func(blob []byte) {
			t.Helper()
			assert.NoErr(t, datastore.Put(ctx, &model.SecretBytes{
				Key:         model.SecretBytesKey(ctx, reqKey),
				SecretBytes: blob,
			}))
		}

		storedNamedCacheHint := func(os, pool, cache string, val int64) {
			t.Helper()
			assert.NoErr(t, datastore.Put(ctx, &model.NamedCacheStats{
				Key: model.NamedCacheStatsKey(ctx, pool, cache),
				OS: []model.PerOSEntry{
					{
						Name: os,
						Size: val,
					},
				},
			}))
		}

		ttr := func(sliceIdx int) *model.TaskToRun {
			return &model.TaskToRun{
				Key: model.TaskToRunKey(ctx, reqKey, 0, model.TaskToRunID(sliceIdx)),
			}
		}

		return &fixture{
			ctx:                  ctx,
			srv:                  srv,
			botReq:               botReq,
			storeTaskRequest:     storeTaskRequest,
			storeSecretBytes:     storeSecretBytes,
			storedNamedCacheHint: storedNamedCacheHint,
			ttr:                  ttr,
		}
	}

	t.Run("Missing task", func(t *testing.T) {
		f := setup(t)
		// Note: no TaskRequest in the datastore.
		d, err := f.srv.fetchClaimDetails(f.ctx, f.ttr(0), &f.botReq)
		assert.NoErr(t, err)
		assert.Loosely(t, d, should.BeNil)
	})

	t.Run("Termination task", func(t *testing.T) {
		f := setup(t)
		f.storeTaskRequest([]model.TaskSlice{
			{Properties: model.TaskProperties{
				Dimensions: map[string][]string{"id": {"bot"}},
			}},
		})
		d, err := f.srv.fetchClaimDetails(f.ctx, f.ttr(0), &f.botReq)
		assert.NoErr(t, err)
		assert.Loosely(t, d.req, should.NotBeNil)
	})

	t.Run("Missing slice", func(t *testing.T) {
		f := setup(t)
		f.storeTaskRequest([]model.TaskSlice{
			{Properties: model.TaskProperties{
				Command: []string{"boo"},
			}},
		})
		d, err := f.srv.fetchClaimDetails(f.ctx, f.ttr(1), &f.botReq)
		assert.NoErr(t, err)
		assert.Loosely(t, d, should.BeNil)
	})

	t.Run("OK minimal", func(t *testing.T) {
		f := setup(t)
		f.storeTaskRequest([]model.TaskSlice{
			{Properties: model.TaskProperties{
				Command: []string{"boo 1"},
				Dimensions: map[string][]string{
					"pool": {"test-pool"},
				},
			}},
			{Properties: model.TaskProperties{
				Command: []string{"boo 2"},
				Dimensions: map[string][]string{
					"pool": {"test-pool"},
				},
			}},
		})
		d, err := f.srv.fetchClaimDetails(f.ctx, f.ttr(1), &f.botReq)
		assert.NoErr(t, err)
		assert.Loosely(t, d.req, should.NotBeNil)
		assert.That(t, d.slice, should.Equal(1))
		assert.That(t, d.secret, should.Match([]byte(nil)))
		assert.That(t, d.caches, should.Match([]TaskCache(nil)))
		assert.Loosely(t, d.settings, should.NotBeNil)
	})

	t.Run("OK full", func(t *testing.T) {
		f := setup(t)
		f.botReq.Dimensions = botsrv.BotDimensions{
			"os:Linux",
			"pool:test-pool",
		}

		f.storeTaskRequest([]model.TaskSlice{
			{Properties: model.TaskProperties{
				Command: []string{"boo 1"},
				Dimensions: map[string][]string{
					"pool": {"test-pool"},
				},
			}},
			{Properties: model.TaskProperties{
				Command: []string{"boo 2"},
				Dimensions: map[string][]string{
					"pool": {"test-pool"},
				},
				Caches: []model.CacheEntry{
					{Name: "cache1", Path: "path1"},
					{Name: "cache2", Path: "path2"},
					{Name: "cache3", Path: "path3"},
				},
				HasSecretBytes: true,
			}},
		})
		f.storeSecretBytes([]byte("hi"))
		f.storedNamedCacheHint("Linux", "test-pool", "cache1", 123)
		f.storedNamedCacheHint("Linux", "test-pool", "cache2", 456)

		d, err := f.srv.fetchClaimDetails(f.ctx, f.ttr(1), &f.botReq)
		assert.NoErr(t, err)

		assert.That(t, d.secret, should.Match([]byte("hi")))
		assert.That(t, d.caches, should.Match([]TaskCache{
			{
				Name: "cache1",
				Path: "path1",
				Hint: "123",
			},
			{
				Name: "cache2",
				Path: "path2",
				Hint: "456",
			},
			{
				Name: "cache3",
				Path: "path3",
				Hint: "-1",
			},
		}))
	})

	t.Run("OK missing SecretBytes", func(t *testing.T) {
		f := setup(t)
		f.storeTaskRequest([]model.TaskSlice{
			{Properties: model.TaskProperties{
				Command: []string{"boo 1"},
				Dimensions: map[string][]string{
					"pool": {"test-pool"},
				},
				HasSecretBytes: true,
			}},
		})
		d, err := f.srv.fetchClaimDetails(f.ctx, f.ttr(0), &f.botReq)
		assert.NoErr(t, err)
		assert.That(t, d.secret, should.Match([]byte(nil)))
	})
}

func TestClaimTaskResponse(t *testing.T) {
	t.Parallel()

	var testTime = time.Date(2044, time.February, 3, 4, 5, 0, 0, time.UTC)

	ctx := memory.Use(context.Background())
	ctx, _ = testclock.UseTime(ctx, testTime)

	taskID := "65aba3a3e6b99310"
	runID := "65aba3a3e6b99311"
	reqKey, err := model.TaskIDToRequestKey(ctx, taskID)
	assert.NoErr(t, err)

	secret := hmactoken.NewStaticSecret(secrets.Secret{
		Active: []byte("secret"),
	})

	srv := BotAPIServer{
		project:    "server-proj",
		version:    "server-ver",
		hmacSecret: secret,
	}

	call := func(d *claimDetails) *ClaimResponse {
		ctx := auth.WithState(ctx, &authtest.FakeState{
			Identity: "bot:some-bot",
		})
		resp, err := srv.claimTask(ctx, d, &botsrv.Request{
			Session: &internalspb.Session{
				BotId:     "some-bot",
				SessionId: "session-id",
				BotConfig: &internalspb.BotConfig{
					SystemServiceAccount: "system@example.com",
					LogsCloudProject:     "logs-project",
				},
			},
			Dimensions: []string{
				"id:some-bot",
				"pool:some-pool",
				"os:Linux",
				"os:Ubuntu",
			},
		})
		assert.NoErr(t, err)
		return resp.(*ClaimResponse)
	}

	t.Run("Termination", func(t *testing.T) {
		resp := call(&claimDetails{
			req: &model.TaskRequest{
				Key: reqKey,
				TaskSlices: []model.TaskSlice{
					{Properties: model.TaskProperties{
						Dimensions: model.TaskDimensions{"id": {"bot"}},
					}},
				},
			},
		})
		assert.That(t, resp, should.Match(&ClaimResponse{
			Cmd:    ClaimTerminate,
			TaskID: runID,
		}))
	})

	t.Run("Minimal", func(t *testing.T) {
		claimedAt := testTime.Add(-2 * time.Hour)

		taskProps := model.TaskProperties{
			Dimensions:           model.TaskDimensions{"pool": {"some-pool"}},
			ExecutionTimeoutSecs: 120,
			GracePeriodSecs:      15,
		}

		resp := call(&claimDetails{
			req: &model.TaskRequest{
				Key: reqKey,
				TaskSlices: []model.TaskSlice{
					{Properties: model.TaskProperties{
						Dimensions: model.TaskDimensions{"skip": {"this"}},
					}},
					{Properties: taskProps},
				},
			},
			claimedAt: claimedAt,
			slice:     1,
		})
		assert.That(t, resp, should.Match(&ClaimResponse{
			Cmd:     ClaimRun,
			TaskID:  runID,
			Session: resp.Session,
			Manifest: &TaskManifest{
				TaskID:          runID,
				Dimensions:      taskProps.Dimensions,
				GracePeriodSecs: taskProps.GracePeriodSecs,
				HardTimeoutSecs: taskProps.ExecutionTimeoutSecs,
				ServiceAccounts: TaskServiceAccounts{
					System: TaskServiceAccount{ServiceAccount: "system@example.com"},
					Task:   TaskServiceAccount{ServiceAccount: "none"},
				},
				BotID: "some-bot",
				BotDimensions: map[string][]string{
					"id":   {"some-bot"},
					"os":   {"Linux", "Ubuntu"},
					"pool": {"some-pool"},
				},
				BotAuthenticatedAs: "bot:some-bot",
			},
		}))

		session, err := botsession.Unmarshal(resp.Session, secret)
		assert.NoErr(t, err)
		assert.That(t, session, should.Match(&internalspb.Session{
			BotId:     "some-bot",
			SessionId: "session-id",
			BotConfig: &internalspb.BotConfig{
				SystemServiceAccount: "system@example.com",
				LogsCloudProject:     "logs-project",
				Expiry:               timestamppb.New(claimedAt.Add(maxPossibleTaskRuntime(&taskProps))),
			},
			DebugInfo: &internalspb.DebugInfo{
				Created:         timestamppb.New(testTime),
				SwarmingVersion: "server-ver",
				RequestId:       "00000000000000000000000000000000",
			},
			Expiry: timestamppb.New(testTime.Add(botsession.Expiry)),
		}))
	})

	t.Run("Full", func(t *testing.T) {
		resp := call(&claimDetails{
			req: &model.TaskRequest{
				Key:                 reqKey,
				ResultDBUpdateToken: "update-token",
				Realm:               "some:realm",
				ServiceAccount:      "task@example.com",
				TaskSlices: []model.TaskSlice{
					{Properties: model.TaskProperties{
						Dimensions: model.TaskDimensions{"skip": {"this"}},
					}},
					{Properties: model.TaskProperties{
						Dimensions: model.TaskDimensions{
							"pool": {"some-pool"},
							"os":   {"Linux", "Ubuntu"},
						},
						ExecutionTimeoutSecs: 120,
						GracePeriodSecs:      15,
						IOTimeoutSecs:        20,
						Caches: []model.CacheEntry{
							{Name: "cache1", Path: "path1"},
							{Name: "cache2", Path: "path2"},
						},
						CIPDInput: model.CIPDInput{
							Server: "https://cipd.example.com",
							ClientPackage: model.CIPDPackage{
								PackageName: "client-pkg",
								Version:     "client-ver",
							},
							Packages: []model.CIPDPackage{
								{
									PackageName: "cipd/pkg1",
									Version:     "ver1",
									Path:        "path1",
								},
								{
									PackageName: "cipd/pkg2",
									Version:     "ver2",
									Path:        "path2",
								},
							},
						},
						Command:     []string{"echo", "hi"},
						Containment: model.Containment{ContainmentType: 1},
						Env:         model.Env{"A": "B"},
						EnvPrefixes: model.EnvPrefixes{"P": {"X", "Y"}},
						CASInputRoot: model.CASReference{
							CASInstance: "cas-instance",
							Digest: model.CASDigest{
								Hash:      "cas-hash",
								SizeBytes: 1234,
							},
						},
						Outputs:     []string{"o1", "o2"},
						RelativeCwd: "./dir",
					}},
				},
			},
			slice: 1,
			caches: []TaskCache{
				{Name: "cache1", Path: "path1", Hint: "123"},
				{Name: "cache2", Path: "path2", Hint: "456"},
			},
			secret: []byte("hi"),
			settings: &configpb.SettingsCfg{
				Resultdb: &configpb.ResultDBSettings{
					Server: "https://resultdb.example.com",
				},
			},
		})
		assert.That(t, resp, should.Match(&ClaimResponse{
			Cmd:     ClaimRun,
			TaskID:  runID,
			Session: resp.Session,
			Manifest: &TaskManifest{
				TaskID: runID,
				Caches: []TaskCache{
					{Name: "cache1", Path: "path1", Hint: "123"},
					{Name: "cache2", Path: "path2", Hint: "456"},
				},
				CIPDInput: &model.CIPDInput{
					Server:        "https://cipd.example.com",
					ClientPackage: model.CIPDPackage{PackageName: "client-pkg", Version: "client-ver"},
					Packages: []model.CIPDPackage{
						{PackageName: "cipd/pkg1", Version: "ver1", Path: "path1"},
						{PackageName: "cipd/pkg2", Version: "ver2", Path: "path2"},
					},
				},
				Command:     []string{"echo", "hi"},
				Containment: &model.Containment{ContainmentType: 1},
				Dimensions: model.TaskDimensions{
					"os":   {"Linux", "Ubuntu"},
					"pool": {"some-pool"},
				},
				Env:             model.Env{"A": "B"},
				EnvPrefixes:     model.EnvPrefixes{"P": {"X", "Y"}},
				GracePeriodSecs: 15,
				HardTimeoutSecs: 120,
				IOTimeoutSecs:   20,
				SecretBytes:     []byte("hi"),
				CASInputRoot: &model.CASReference{
					CASInstance: "cas-instance",
					Digest:      model.CASDigest{Hash: "cas-hash", SizeBytes: 1234},
				},
				Outputs:     []string{"o1", "o2"},
				Realm:       &TaskRealm{Name: "some:realm"},
				RelativeCwd: "./dir",
				ResultDB: &TaskResultDB{
					Hostname: "resultdb.example.com",
					CurrentInvocation: TaskInvocation{
						Name:        "invocations/task-server-proj.appspot.com-65aba3a3e6b99311",
						UpdateToken: "update-token",
					},
				},
				ServiceAccounts: TaskServiceAccounts{
					System: TaskServiceAccount{ServiceAccount: "system@example.com"},
					Task:   TaskServiceAccount{ServiceAccount: "task@example.com"},
				},
				BotID: "some-bot",
				BotDimensions: map[string][]string{
					"id":   {"some-bot"},
					"os":   {"Linux", "Ubuntu"},
					"pool": {"some-pool"},
				},
				BotAuthenticatedAs: "bot:some-bot",
			},
		}))
	})
}
