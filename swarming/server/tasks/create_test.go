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
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/data/rand/cryptorand"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/common/tsmon"
	"go.chromium.org/luci/common/tsmon/store"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"

	apipb "go.chromium.org/luci/swarming/proto/api_v2"
	configpb "go.chromium.org/luci/swarming/proto/config"
	"go.chromium.org/luci/swarming/server/cfg"
	"go.chromium.org/luci/swarming/server/cfg/cfgtest"
	"go.chromium.org/luci/swarming/server/metrics"
	"go.chromium.org/luci/swarming/server/model"
	"go.chromium.org/luci/swarming/server/resultdb"
	"go.chromium.org/luci/swarming/server/tqtasks"
)

func TestCreation(t *testing.T) {
	t.Parallel()

	var testTime = time.Date(2044, time.February, 3, 4, 5, 0, 0, time.UTC)

	type fixture struct {
		ctx         context.Context
		globalStore store.Store
		tqt         *tqtasks.TestingState
		mgr         *managerImpl
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx := memory.Use(context.Background())
		datastore.GetTestable(ctx).AutoIndex(true)
		datastore.GetTestable(ctx).Consistent(true)
		ctx, _ = testclock.UseTime(ctx, testTime)
		ctx = cryptorand.MockForTest(ctx, 0)
		ctx, _ = tsmon.WithDummyInMemory(ctx)
		globalStore := tsmon.Store(ctx)

		ctx, tqt := tqtasks.TestingContext(ctx)
		mgr := NewManager(tqt.Tasks, "swarming", "v2", nil, false).(*managerImpl)

		return &fixture{
			ctx:         ctx,
			globalStore: globalStore,
			tqt:         tqt,
			mgr:         mgr,
		}
	}

	t.Run("duplicate_with_request_id", func(t *testing.T) {
		t.Run("error_fetching_result", func(t *testing.T) {
			f := setup(t)
			tri := &model.TaskRequestID{
				Key:    model.TaskRequestIDKey(f.ctx, "bad_task_id"),
				TaskID: "not_a_task_id",
			}
			assert.NoErr(t, datastore.Put(f.ctx, tri))

			_, err := f.mgr.CreateTask(f.ctx, &CreationOp{
				RequestID: "bad_task_id",
			})
			assert.That(t, err, should.ErrLike("unexpectedly invalid task_id not_a_task_id"))
		})
		t.Run("missing_entity", func(t *testing.T) {
			f := setup(t)
			id := "65aba3a3e6b99310"
			reqKey, err := model.TaskIDToRequestKey(f.ctx, id)
			assert.NoErr(t, err)
			tr := &model.TaskRequest{
				Key: reqKey,
			}
			tri := &model.TaskRequestID{
				Key:    model.TaskRequestIDKey(f.ctx, "exist"),
				TaskID: id,
			}
			assert.NoErr(t, datastore.Put(f.ctx, tr, tri))

			_, err = f.mgr.CreateTask(f.ctx, &CreationOp{
				RequestID: "exist",
			})
			assert.That(t, err, should.ErrLike("no such task"))
		})
		t.Run("found_duplicate", func(t *testing.T) {
			f := setup(t)
			id := "65aba3a3e6b99310"
			reqKey, err := model.TaskIDToRequestKey(f.ctx, id)
			assert.NoErr(t, err)
			tr := &model.TaskRequest{
				Key: reqKey,
			}
			trs := &model.TaskResultSummary{
				Key: model.TaskResultSummaryKey(f.ctx, reqKey),
				TaskResultCommon: model.TaskResultCommon{
					State: apipb.TaskState_COMPLETED,
				},
			}
			tri := &model.TaskRequestID{
				Key:    model.TaskRequestIDKey(f.ctx, "exist"),
				TaskID: id,
			}
			assert.NoErr(t, datastore.Put(f.ctx, tr, trs, tri))

			res, err := f.mgr.CreateTask(f.ctx, &CreationOp{
				RequestID: "exist",
			})
			assert.NoErr(t, err)
			assert.Loosely(t, res, should.NotBeNil)
			assert.That(t, res.Result.ToProto(), should.Match(trs.ToProto()))
		})
		t.Run("found_duplicate_for_build_task", func(t *testing.T) {
			f := setup(t)
			id := "65aba3a3e6b99310"
			reqKey, err := model.TaskIDToRequestKey(f.ctx, id)
			assert.NoErr(t, err)
			tr := &model.TaskRequest{
				Key: reqKey,
			}
			trs := &model.TaskResultSummary{
				Key: model.TaskResultSummaryKey(f.ctx, reqKey),
				TaskResultCommon: model.TaskResultCommon{
					State: apipb.TaskState_COMPLETED,
				},
			}
			bt := &model.BuildTask{
				Key:      model.BuildTaskKey(f.ctx, reqKey),
				UpdateID: int64(3),
			}
			tri := &model.TaskRequestID{
				Key:    model.TaskRequestIDKey(f.ctx, "exist"),
				TaskID: id,
			}
			assert.NoErr(t, datastore.Put(f.ctx, tr, trs, bt, tri))

			res, err := f.mgr.CreateTask(f.ctx, &CreationOp{
				RequestID: "exist",
				BuildTask: &model.BuildTask{},
			})
			assert.NoErr(t, err)
			assert.Loosely(t, res, should.NotBeNil)
			assert.That(t, res.Result.ToProto(), should.Match(trs.ToProto()))
			assert.That(t, res.BuildTask.UpdateID, should.Equal(int64(3)))
		})
	})

	t.Run("duplicate_with_properties_hash", func(t *testing.T) {
		setupPropHash := func(t *testing.T) (*fixture, *cfg.Config) {
			t.Helper()
			f := setup(t)
			f.ctx, _ = testclock.UseTime(f.ctx, testTime)

			mockCfg := &cfgtest.MockedConfigs{
				Settings: &configpb.SettingsCfg{
					ReusableTaskAgeSecs: 3600,
					Resultdb: &configpb.ResultDBSettings{
						Server: "https://rdbhost.example.com",
					},
				},
				Pools: &configpb.PoolsCfg{
					Pool: []*configpb.Pool{
						{
							Name:  []string{"pool"},
							Realm: "project:realm",
						},
					},
				},
			}
			p := cfgtest.MockConfigs(f.ctx, mockCfg)
			return f, p.Cached(f.ctx)
		}

		t.Run("found_duplicate", func(t *testing.T) {
			f, cfg := setupPropHash(t)
			now := testTime
			hash, err := hex.DecodeString("d4a3d498ade525d956d71b2356117647741e5618c31763a7d4323e46df9d5390")
			assert.NoErr(t, err)

			id := "65aba3a3e6b99310"
			reqKey, err := model.TaskIDToRequestKey(f.ctx, id)
			assert.NoErr(t, err)
			tr := &model.TaskRequest{
				Key: reqKey,
			}
			trs := &model.TaskResultSummary{
				Key: model.TaskResultSummaryKey(f.ctx, reqKey),
				TaskResultCommon: model.TaskResultCommon{
					State: apipb.TaskState_COMPLETED,
					ServerVersions: []string{
						"v1",
					},
					ResultDBInfo: model.ResultDBInfo{
						Hostname:   "resultdb.example.com",
						Invocation: "invocations/task-65aba3a3e6b99310",
					},
					DurationSecs: datastore.NewUnindexedOptional(500.00),
				},
				PropertiesHash: datastore.NewIndexedOptional(hash),
				Created:        now.Add(-30 * time.Minute),
				CostUSD:        10.0,
				TryNumber:      datastore.NewIndexedNullable(int64(1)),
			}
			secrets := &model.SecretBytes{
				Key:         model.SecretBytesKey(f.ctx, reqKey),
				SecretBytes: []byte("secret"),
			}
			assert.NoErr(t, datastore.Put(f.ctx, tr, trs, secrets))

			res, err := f.mgr.CreateTask(f.ctx, &CreationOp{
				Request: &model.TaskRequest{
					TaskSlices: []model.TaskSlice{
						{
							Properties: model.TaskProperties{
								HasSecretBytes: true,
							},
						},
						{
							Properties: model.TaskProperties{
								Idempotent:     true,
								HasSecretBytes: true,
							},
						},
					},
					PubSubTopic: "pubsub-topic",
					Tags: []string{
						"project:project",
						"subproject:subproject",
						"pool:pool",
						"rbe:rbe-instance",
						"spec_name:spec",
					},
				},
				SecretBytes: &model.SecretBytes{
					SecretBytes: []byte("secret"),
				},
				Config: cfg,
			})

			assert.NoErr(t, err)
			trs = res.Result
			assert.That(t, trs.State, should.Equal(apipb.TaskState_COMPLETED))
			assert.That(t, trs.ResultDBInfo, should.Match(trs.ResultDBInfo))
			assert.That(t, trs.CurrentTaskSlice, should.Equal(int64(1)))
			assert.That(t, trs.TryNumber.Get(), should.Equal(datastore.NewIndexedNullable(int64(0)).Get()))
			assert.That(t, trs.CostSavedUSD, should.Equal(10.0))
			assert.That(t, trs.CostUSD, should.Equal(0.0))
			assert.That(t, trs.ServerVersions, should.Match([]string{"v1", "v2"}))
			assert.That(t, trs.PropertiesHash.Get(), should.Match(datastore.Optional[[]byte, datastore.Indexed]{}.Get()))
			assert.That(t, trs.DedupedFrom, should.Equal("65aba3a3e6b99311"))
			assert.That(t, trs.DurationSecs.Get(), should.Equal(500.00))

			newSecret := &model.SecretBytes{
				Key: model.SecretBytesKey(f.ctx, trs.TaskRequestKey()),
			}
			err = datastore.Get(f.ctx, newSecret)
			assert.That(t, err, should.ErrLike(datastore.ErrNoSuchEntity))
			assert.That(t, f.tqt.Pending(f.tqt.PubSubNotify), should.Match([]string{
				"fa798ce1e012fa10",
			}))

			val := f.globalStore.Get(f.ctx, metrics.JobsRequested, []any{"spec", "project", "subproject", "pool", "rbe-instance", true})
			assert.Loosely(t, val, should.Equal(1))
		})

		t.Run("found_duplicate_too_old", func(t *testing.T) {
			f, cfg := setupPropHash(t)
			now := testTime
			hash, err := hex.DecodeString("d2140bb8e09568358051857a22fb59c7f31ca1170be12ec407e3a3501d738516")
			assert.NoErr(t, err)

			id := "65aba3a3e6b99310"
			reqKey, err := model.TaskIDToRequestKey(f.ctx, id)
			assert.NoErr(t, err)
			tr := &model.TaskRequest{
				Key: reqKey,
			}
			trs := &model.TaskResultSummary{
				Key: model.TaskResultSummaryKey(f.ctx, reqKey),
				TaskResultCommon: model.TaskResultCommon{
					State: apipb.TaskState_COMPLETED,
				},
				PropertiesHash: datastore.NewIndexedOptional(hash),
				Created:        now.Add(-10 * time.Hour),
			}
			assert.NoErr(t, datastore.Put(f.ctx, tr, trs))
			inv := &rdbpb.Invocation{
				Name: "invocations/task-example.appspot.com-65aba3a3e6b99311",
			}
			f.mgr.rdb = resultdb.NewMockRecorderClientFactory(nil, inv, nil, "token for 65aba3a3e6b99311")

			res, err := f.mgr.CreateTask(f.ctx, &CreationOp{
				Request: &model.TaskRequest{
					TaskSlices: []model.TaskSlice{
						{
							Properties: model.TaskProperties{
								Idempotent: true,
								Dimensions: model.TaskDimensions{
									"pool": {"pool"},
								},
							},
						},
					},
					RBEInstance: "rbe-instance",
					Tags: []string{
						"buildername:builder",
					},
				},
				Config: cfg,
			})

			assert.NoErr(t, err)
			trs = res.Result
			assert.That(t, trs.State, should.Equal(apipb.TaskState_PENDING))
			assert.That(t, f.tqt.Pending(f.tqt.EnqueueRBE), should.Match([]string{
				"rbe-instance/swarming-fa798ce1e012fa10-0-0",
			}))
			// No PubSub notification.
			assert.Loosely(t, f.tqt.Pending(f.tqt.PubSubNotify), should.HaveLength(0))
			val := f.globalStore.Get(f.ctx, metrics.JobsRequested, []any{"builder", "", "", "", "none", false})
			assert.Loosely(t, val, should.Equal(1))
		})
	})

	t.Run("id_collision", func(t *testing.T) {
		f := setup(t)
		ctx := cryptorand.MockForTestWithIOReader(f.ctx, &oneValue{v: "same_id"})
		key := model.NewTaskRequestKey(ctx)
		tr1 := &model.TaskRequest{
			Key: key,
		}
		assert.NoErr(t, datastore.Put(ctx, tr1))

		_, err := f.mgr.CreateTask(ctx, &CreationOp{
			Request: &model.TaskRequest{
				TaskSlices: []model.TaskSlice{
					{
						Properties: model.TaskProperties{
							Dimensions: model.TaskDimensions{
								"pool": {"pool"},
							},
						},
					},
				},
			},
		})
		assert.That(t, err, should.ErrLike(ErrAlreadyExists))
	})

	t.Run("resultdb_enabled", func(t *testing.T) {
		taskRunID := "fa798ce1e012fa11"
		invocationID := "task-example.appspot.com-fa798ce1e012fa11"
		realm := "project:realm"
		deadline := testTime.Add(3600 * time.Second)

		createTask := func(f *fixture, cfg *cfg.Config, mcf resultdb.RecorderFactory) (*CreatedTask, error) {
			f.mgr.rdb = mcf
			return f.mgr.CreateTask(f.ctx, &CreationOp{
				Request: &model.TaskRequest{
					TaskSlices: []model.TaskSlice{
						{
							Properties: model.TaskProperties{
								Dimensions: model.TaskDimensions{
									"pool": {"pool"},
								},
								ExecutionTimeoutSecs: 2400,
								GracePeriodSecs:      600,
							},
							ExpirationSecs: 600,
						},
					},
					ResultDB: model.ResultDBConfig{
						Enable: true,
					},
					Realm:   realm,
					Created: testTime,
				},
				Config: cfg,
			})
		}

		req := &rdbpb.CreateInvocationRequest{
			InvocationId: invocationID,
			Invocation: &rdbpb.Invocation{
				ProducerResource: fmt.Sprintf("//example.appspot.com/tasks/%s", taskRunID),
				Realm:            realm,
				Deadline:         timestamppb.New(deadline),
			},
		}

		t.Run("resultdb_not_configured", func(t *testing.T) {
			f := setup(t)
			mockCfg := &cfgtest.MockedConfigs{
				Settings: &configpb.SettingsCfg{},
			}
			p := cfgtest.MockConfigs(f.ctx, mockCfg)
			cfg := p.Cached(f.ctx)
			mcf := resultdb.NewMockRecorderClientFactory(nil, nil, nil, "")
			_, err := createTask(f, cfg, mcf)
			assert.That(t, err, should.ErrLike("ResultDB integration is not configured"))
			assert.That(t, err, grpccode.ShouldBe(codes.FailedPrecondition))
		})

		t.Run("resultdb_configured", func(t *testing.T) {
			setupRDB := func(t *testing.T) (*fixture, *cfg.Config) {
				t.Helper()
				f := setup(t)
				mockCfg := &cfgtest.MockedConfigs{
					Settings: &configpb.SettingsCfg{
						Resultdb: &configpb.ResultDBSettings{
							Server: "https://rdbhost.example.com",
						},
					},
					Pools: &configpb.PoolsCfg{
						Pool: []*configpb.Pool{
							{
								Name:  []string{"pool"},
								Realm: "project:realm",
							},
						},
					},
				}
				p := cfgtest.MockConfigs(f.ctx, mockCfg)
				return f, p.Cached(f.ctx)
			}

			t.Run("failed", func(t *testing.T) {
				f, cfg := setupRDB(t)
				mcf := resultdb.NewMockRecorderClientFactory(req, nil,
					status.Errorf(codes.PermissionDenied, "boom"), "")
				_, err := createTask(f, cfg, mcf)
				assert.That(t, err, should.ErrLike("error creating ResultDB invocation"))
			})

			t.Run("already_exists", func(t *testing.T) {
				f, cfg := setupRDB(t)
				mcf := resultdb.NewMockRecorderClientFactory(req, nil,
					status.Errorf(codes.AlreadyExists, "invocation already exists"), "")
				_, err := createTask(f, cfg, mcf)
				assert.That(t, err, should.ErrLike(ErrAlreadyExists))
			})

			t.Run("OK", func(t *testing.T) {
				f, cfg := setupRDB(t)
				token := "token for fa798ce1e012fa11"
				inv := &rdbpb.Invocation{
					Name: "invocations/" + invocationID,
				}
				mcf := resultdb.NewMockRecorderClientFactory(req, inv,
					nil, token)
				res, err := createTask(f, cfg, mcf)
				assert.NoErr(t, err)
				trs := res.Result
				assert.Loosely(t, trs, should.NotBeNil)
				assert.That(t, trs.ResultDBInfo.Hostname, should.Equal("https://rdbhost.example.com"))
				assert.That(t, trs.ResultDBInfo.Invocation, should.Equal(inv.Name))
			})
		})
	})

	t.Run("OK", func(t *testing.T) {
		f := setup(t)
		mockCfg := &cfgtest.MockedConfigs{
			Settings: &configpb.SettingsCfg{
				Resultdb: &configpb.ResultDBSettings{
					Server: "https://rdbhost.example.com",
				},
			},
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
							EffectiveBotIdDimension: "dut_id",
						},
					},
				},
			},
		}
		p := cfgtest.MockConfigs(f.ctx, mockCfg)
		cfg := p.Cached(f.ctx)
		now := testTime
		newTR := &model.TaskRequest{
			Created: now,
			TaskSlices: []model.TaskSlice{
				{
					ExpirationSecs: 300,
					Properties: model.TaskProperties{
						Dimensions: model.TaskDimensions{
							"pool": {"pool"},
						},
					},
				},
			},
			RBEInstance: "rbe-instance",
			PubSubTopic: "pubsub-topic",
		}
		res, err := f.mgr.CreateTask(f.ctx, &CreationOp{
			Request: newTR,
			BuildTask: &model.BuildTask{
				BuildID:          "12345",
				BuildbucketHost:  "bb.example.com",
				LatestTaskStatus: apipb.TaskState_PENDING,
				PubSubTopic:      "topic",
				UpdateID:         now.UnixNano(),
			},
			Config: cfg,
		})
		assert.NoErr(t, err)
		trs := res.Result
		assert.Loosely(t, trs, should.NotBeNil)
		assert.That(
			t, model.RequestKeyToTaskID(trs.TaskRequestKey(), model.AsRequest),
			should.Equal("fa798ce1e012fa10"))

		updatedTR := res.Request
		updatedTRProto := updatedTR.ToProto()
		assert.That(t, updatedTRProto.TaskId, should.Equal(trs.ToProto().TaskId))
		// To confirm only TaskID is populated during creation.
		newTRProto := newTR.ToProto()
		assert.That(t, newTRProto.TaskId, should.Equal(""))
		newTRProto.TaskId = updatedTRProto.TaskId
		assert.That(t, updatedTRProto, should.Match(newTRProto))
		bt := res.BuildTask
		assert.That(t, bt.BuildID, should.Equal("12345"))
		assert.That(t, bt.Key, should.Match(model.BuildTaskKey(f.ctx, trs.TaskRequestKey())))

		tr := &model.TaskRequest{
			Key: trs.TaskRequestKey(),
		}
		assert.NoErr(t, datastore.Get(f.ctx, tr))
		assert.That(t, updatedTRProto, should.Match(tr.ToProto()))

		ttrKey, err := model.TaskRequestToToRunKey(f.ctx, tr, 0)
		assert.NoErr(t, err)
		ttr := &model.TaskToRun{
			Key: ttrKey,
		}
		assert.NoErr(t, datastore.Get(f.ctx, ttr))
		assert.That(t, ttr.TaskSliceIndex(), should.Equal(0))
		assert.That(t, f.tqt.Pending(f.tqt.EnqueueRBE), should.Match([]string{
			"rbe-instance/swarming-fa798ce1e012fa10-0-0",
		}))

		assert.That(t, ttr.Expiration.Get(), should.Match(now.Add(5*time.Minute)))
		assert.That(t, trs.SliceExpiration.Get(), should.Match(ttr.Expiration.Get()))
	})

	t.Run("OK_termination_task", func(t *testing.T) {
		f := setup(t)
		mockCfg := &cfgtest.MockedConfigs{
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
							EffectiveBotIdDimension: "dut_id",
						},
					},
				},
			},
			Bots: &configpb.BotsCfg{
				TrustedDimensions: []string{"pool"},
				BotGroup: []*configpb.BotGroup{
					{
						BotId: []string{"bot-0"},
						Auth: []*configpb.BotAuth{
							{RequireLuciMachineToken: new(configpb.BotAuth_LuciMachineToken)},
						},
						Dimensions: []string{
							"pool:pool",
						},
					},
				},
			},
		}
		p := cfgtest.MockConfigs(f.ctx, mockCfg)
		cfg := p.Cached(f.ctx)
		now := time.Date(2044, time.February, 3, 4, 5, 0, 0, time.UTC)
		newTR := &model.TaskRequest{
			Created:     now,
			Name:        "Terminate bot-0",
			Priority:    0,
			Expiration:  now.Add(5 * 24 * time.Hour),
			RBEInstance: "rbe-instance",
			ManualTags: []string{
				"swarming.terminate:1",
				"rbe:rbe-instance",
			},
			TaskSlices: []model.TaskSlice{
				{
					ExpirationSecs: 5 * 24 * 60 * 60,
					Properties: model.TaskProperties{
						Dimensions: model.TaskDimensions{
							"id": []string{"bot-0"},
						},
					},
				},
			},
			Tags: []string{
				"id:bot-0",
				"rbe:rbe-instance",
				"swarming.terminate:1",
			},
		}
		res, err := f.mgr.CreateTask(f.ctx, &CreationOp{
			Request: newTR,
			Config:  cfg,
		})
		assert.NoErr(t, err)
		trs := res.Result
		assert.Loosely(t, trs, should.NotBeNil)
		assert.That(
			t, model.RequestKeyToTaskID(trs.TaskRequestKey(), model.AsRequest),
			should.Equal("fa798ce1e012fa10"))
		assert.That(t, trs.Tags, should.Match([]string{
			"id:bot-0",
			"rbe:rbe-instance",
			"swarming.terminate:1",
		}))

		updatedTR := res.Request
		updatedTRProto := updatedTR.ToProto()
		assert.That(t, updatedTRProto.TaskId, should.Equal(trs.ToProto().TaskId))

		tr := &model.TaskRequest{
			Key: trs.TaskRequestKey(),
		}

		assert.NoErr(t, datastore.Get(f.ctx, tr))
		assert.That(t, updatedTRProto, should.Match(tr.ToProto()))
		assert.That(t, tr.IsTerminate(), should.BeTrue)

		ttrKey, err := model.TaskRequestToToRunKey(f.ctx, tr, 0)
		assert.NoErr(t, err)
		ttr := &model.TaskToRun{
			Key: ttrKey,
		}
		assert.NoErr(t, datastore.Get(f.ctx, ttr))
		assert.That(t, ttr.TaskSliceIndex(), should.Equal(0))
		assert.That(t, f.tqt.Pending(f.tqt.EnqueueRBE), should.Match([]string{
			"rbe-instance/swarming-fa798ce1e012fa10-0-0",
		}))
	})
}

type oneValue struct {
	v string
}

func (o *oneValue) Read(p []byte) (n int, err error) {
	for i := range p {
		p[i] = byte(o.v[i])
	}
	return len(p), nil
}
