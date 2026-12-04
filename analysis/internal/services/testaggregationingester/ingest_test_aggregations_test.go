// Copyright 2026 The LUCI Authors.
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

package testaggregationingester

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"
	"go.chromium.org/luci/server/span"
	"go.chromium.org/luci/server/tq"
	"go.chromium.org/luci/server/tq/tqtesting"

	"go.chromium.org/luci/analysis/internal/checkpoints"
	"go.chromium.org/luci/analysis/internal/config"
	"go.chromium.org/luci/analysis/internal/resultdb"
	"go.chromium.org/luci/analysis/internal/tasks/taskspb"
	"go.chromium.org/luci/analysis/internal/testaggregations"
	"go.chromium.org/luci/analysis/internal/testutil"
	bqpb "go.chromium.org/luci/analysis/proto/bq"
	configpb "go.chromium.org/luci/analysis/proto/config"
)

// Constants for test data.
const (
	testProject          = "android"
	testResultDBHost     = "test-resultdb-host"
	testRootInvocationID = "build-123"
	testRootInvocation   = "rootInvocations/" + testRootInvocationID
	testRealm            = testProject + ":ci"
)

func TestSchedule(t *testing.T) {
	ftt.Run(`TestSchedule`, t, func(t *ftt.Test) {
		ctx := testutil.IntegrationTestContext(t)
		ctx, skdr := tq.TestingContext(ctx, nil)

		task := &taskspb.IngestTestAggregations{
			RootInvocation:   testRootInvocation,
			Realm:            testRealm,
			ResultdbHost:     testResultDBHost,
			AggregationLevel: rdbpb.AggregationLevel_MODULE,
			PageToken:        "initial-token",
			TaskIndex:        1,
		}
		expected := proto.Clone(task).(*taskspb.IngestTestAggregations)

		err := Schedule(ctx, task)
		assert.Loosely(t, err, should.BeNil)

		// Verify that one task was scheduled.
		scheduledTasks := skdr.Tasks().Payloads()
		assert.Loosely(t, scheduledTasks, should.HaveLength(1))

		// Verify the scheduled task matches the expected payload.
		actualTaskPayload, ok := scheduledTasks[0].(*taskspb.IngestTestAggregations)
		assert.Loosely(t, ok, should.BeTrue)
		assert.Loosely(t, actualTaskPayload, should.Match(expected))
	})
}

func TestTestAggregationIngesterRun(t *testing.T) {
	ftt.Run(`TestTestAggregationIngesterRun`, t, func(t *ftt.Test) {
		ctx := testutil.IntegrationTestContext(t)
		ctx, _ = testclock.UseTime(ctx, testclock.TestRecentTimeLocal)
		ctx, skdr := tq.TestingContext(ctx, nil)
		ctx = memory.Use(ctx)

		// Mock the test aggregations exporter.
		fakeInsertClient := testaggregations.NewFakeClient()
		ingester := &testAggregationIngester{
			exporter: testaggregations.NewExporter(fakeInsertClient),
		}

		basePayload := &taskspb.IngestTestAggregations{
			RootInvocation:   testRootInvocation,
			Realm:            testRealm,
			ResultdbHost:     testResultDBHost,
			AggregationLevel: rdbpb.AggregationLevel_MODULE,
			PageToken:        "initial-page-token",
			TaskIndex:        1,
		}

		t.Run(`Valid payload`, func(t *ftt.Test) {
			ctl := gomock.NewController(t)
			defer ctl.Finish()
			// Mock the ResultDB client.
			mrc := resultdb.NewMockedClient(ctx, ctl)
			ctx = mrc.Ctx

			rootInvCreateTime := timestamppb.New(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
			rootInvProperties, err := structpb.NewStruct(map[string]any{"trigger": "BUILD"})
			assert.Loosely(t, err, should.BeNil)
			setupGetRootInvocationMock := func() {
				invReq := &rdbpb.GetRootInvocationRequest{
					Name: testRootInvocation,
				}
				invRes := &rdbpb.RootInvocation{
					Name:             testRootInvocation,
					RootInvocationId: testRootInvocationID,
					Realm:            testRealm,
					State:            rdbpb.RootInvocation_SUCCEEDED,
					CreateTime:       rootInvCreateTime,
					Definition: &rdbpb.RootInvocationDefinition{
						System: "atp",
						Name:   "test-definition",
						Properties: &rdbpb.RootInvocationDefinition_Properties{
							Def: map[string]string{"run_target": "test-run-target"},
						},
						PropertiesHash: "hash",
					},
					PrimaryBuild: &rdbpb.BuildDescriptor{
						Definition: &rdbpb.BuildDescriptor_AndroidBuild{
							AndroidBuild: &rdbpb.AndroidBuildDescriptor{
								DataRealm:   "prod",
								Branch:      "git_main",
								BuildTarget: "test-target",
								BuildId:     "123",
							},
						},
					},
					Properties: rootInvProperties,
				}
				mrc.GetRootInvocation(invReq, invRes)
			}

			moduleAggregation := &rdbpb.TestAggregation{
				Id: &rdbpb.TestIdentifierPrefix{
					Level: rdbpb.AggregationLevel_MODULE,
					Id: &rdbpb.TestIdentifier{
						ModuleName:        "test-module",
						ModuleScheme:      "junit",
						ModuleVariant:     &rdbpb.Variant{Def: map[string]string{"module_abi": "arm64"}},
						ModuleVariantHash: "variant-hash",
					},
				},
				TestIdPrefix: ":test-module!junit",
				TotalVerdictCounts: &rdbpb.TestAggregation_VerdictCounts{
					Passed:  2,
					Skipped: 1,
				},
				StartTime: timestamppb.New(time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)),
				EndTime:   timestamppb.New(time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC)),
				SkippedResultCounts: []*rdbpb.TestAggregation_SkippedReasonCount{
					{Kind: rdbpb.SkippedReason_DEMOTED, Count: 1},
				},
			}
			expectedRows := []*bqpb.TestAggregationRow{
				{
					Project:          testProject,
					AggregationLevel: rdbpb.AggregationLevel_MODULE,
					DefinitionName:   "test-definition",
					TestIdPrefix:     ":test-module!junit",
					PartitionTime:    rootInvCreateTime,
					RootInvocationId: testRootInvocationID,
					RootInvocationDefinition: &bqpb.RootInvocationDefinition{
						System:         "atp",
						Name:           "test-definition",
						Properties:     `{"run_target":"test-run-target"}`,
						PropertiesHash: "hash",
					},
					RootInvocationState:      rdbpb.RootInvocation_SUCCEEDED,
					RootInvocationProperties: `{"trigger":"BUILD"}`,
					TestIdStructured: &bqpb.TestIdentifier{
						ModuleName:        "test-module",
						ModuleScheme:      "junit",
						ModuleVariant:     `{"module_abi":"arm64"}`,
						ModuleVariantHash: "variant-hash",
					},
					TotalVerdictCounts: &rdbpb.TestAggregation_VerdictCounts{
						Passed:  2,
						Skipped: 1,
					},
					StartTime: timestamppb.New(time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)),
					EndTime:   timestamppb.New(time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC)),
					PrimaryBuild: &bqpb.BuildDescriptor{
						Definition: &bqpb.BuildDescriptor_AndroidBuild{
							AndroidBuild: &bqpb.AndroidBuildDescriptor{
								DataRealm:   "prod",
								Branch:      "git_main",
								BuildTarget: "test-target",
								BuildId:     "123",
							},
						},
					},
					SkippedResultCounts: []*rdbpb.TestAggregation_SkippedReasonCount{
						{Kind: rdbpb.SkippedReason_DEMOTED, Count: 1},
					},
					InsertTime: timestamppb.New(testclock.TestRecentTimeLocal),
				},
			}

			setupQueryTestAggregationsMock := func(task *taskspb.IngestTestAggregations, nextPageToken string) {
				req := &rdbpb.QueryTestAggregationsRequest{
					Parent: testRootInvocation,
					Predicate: &rdbpb.TestAggregationPredicate{
						AggregationLevel: task.AggregationLevel,
					},
					PageSize:  10000,
					PageToken: task.PageToken,
				}
				res := &rdbpb.QueryTestAggregationsResponse{
					Aggregations:  []*rdbpb.TestAggregation{moduleAggregation},
					NextPageToken: nextPageToken,
				}
				mrc.QueryTestAggregations(req, res)
			}

			continuationCheckpoint := checkpoints.Checkpoint{
				Key: checkpoints.Key{
					Project:    testProject,
					ResourceID: fmt.Sprintf("%s/%s", testResultDBHost, testRootInvocationID),
					ProcessID:  "test-aggregation-ingestion/schedule-continuation",
					Uniquifier: fmt.Sprintf("%v", basePayload.TaskIndex),
				},
				ExpiryTime: time.Now().Add(checkpointTTL),
			}
			exportCheckpoint := checkpoints.Checkpoint{
				Key: checkpoints.Key{
					Project:    testProject,
					ResourceID: fmt.Sprintf("%s/%s", testResultDBHost, testRootInvocationID),
					ProcessID:  "test-aggregation-ingestion/export-test-aggregations",
					Uniquifier: fmt.Sprintf("%v", basePayload.TaskIndex),
				},
				ExpiryTime: time.Now().Add(checkpointTTL),
			}

			// Set up service config.
			cfg := &configpb.Config{
				Ingestion: &configpb.Ingestion{
					ProjectAllowlistEnabled: true,
					ProjectAllowlist:        []string{testProject},
				},
			}
			err = config.SetTestConfig(ctx, cfg)
			assert.Loosely(t, err, should.BeNil)

			t.Run(`with next page`, func(t *ftt.Test) {
				setupGetRootInvocationMock()
				setupQueryTestAggregationsMock(basePayload, "continuation-token")

				err := ingester.run(ctx, basePayload)
				assert.Loosely(t, err, should.BeNil)

				// A continuation task for the next page of the same level
				// should be scheduled.
				expectedContinuationPayload := proto.Clone(basePayload).(*taskspb.IngestTestAggregations)
				expectedContinuationPayload.PageToken = "continuation-token"
				expectedContinuationPayload.TaskIndex = basePayload.TaskIndex + 1
				verifyScheduledTask(t, skdr, expectedContinuationPayload)

				// Checkpoints should be created.
				verifyCheckpoints(ctx, t, []checkpoints.Checkpoint{continuationCheckpoint, exportCheckpoint})
				// Check exported test aggregations.
				assert.Loosely(t, fakeInsertClient.Insertions, should.Match(expectedRows))
			})

			t.Run(`last page of level`, func(t *ftt.Test) {
				setupGetRootInvocationMock()
				setupQueryTestAggregationsMock(basePayload, "")

				err := ingester.run(ctx, basePayload)
				assert.Loosely(t, err, should.BeNil)

				// A continuation task for the first page of the next level
				// should be scheduled.
				expectedContinuationPayload := proto.Clone(basePayload).(*taskspb.IngestTestAggregations)
				expectedContinuationPayload.AggregationLevel = rdbpb.AggregationLevel_COARSE
				expectedContinuationPayload.PageToken = ""
				expectedContinuationPayload.TaskIndex = basePayload.TaskIndex + 1
				verifyScheduledTask(t, skdr, expectedContinuationPayload)

				// Checkpoints should be created.
				verifyCheckpoints(ctx, t, []checkpoints.Checkpoint{continuationCheckpoint, exportCheckpoint})
				// Check exported test aggregations.
				assert.Loosely(t, fakeInsertClient.Insertions, should.Match(expectedRows))
			})

			t.Run(`invocation level`, func(t *ftt.Test) {
				payload := proto.Clone(basePayload).(*taskspb.IngestTestAggregations)
				payload.AggregationLevel = rdbpb.AggregationLevel_INVOCATION
				payload.PageToken = ""
				invocationAggregation := &rdbpb.TestAggregation{
					Id: &rdbpb.TestIdentifierPrefix{
						Level: rdbpb.AggregationLevel_INVOCATION,
						Id:    &rdbpb.TestIdentifier{},
					},
					TotalVerdictCounts: &rdbpb.TestAggregation_VerdictCounts{
						Passed:  2,
						Failed:  1,
						Skipped: 1,
					},
					StartTime: timestamppb.New(time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)),
					EndTime:   timestamppb.New(time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)),
					SkippedResultCounts: []*rdbpb.TestAggregation_SkippedReasonCount{
						{Kind: rdbpb.SkippedReason_DEMOTED, Count: 1},
					},
					FailureResultCounts: []*rdbpb.TestAggregation_FailureReasonCount{
						{Kind: rdbpb.FailureReason_CRASH, Count: 1},
					},
				}
				expectedRow := proto.Clone(expectedRows[0]).(*bqpb.TestAggregationRow)
				expectedRow.AggregationLevel = rdbpb.AggregationLevel_INVOCATION
				expectedRow.TestIdPrefix = ""
				expectedRow.TestIdStructured = nil
				expectedRow.TotalVerdictCounts = invocationAggregation.TotalVerdictCounts
				expectedRow.EndTime = invocationAggregation.EndTime
				expectedRow.FailureResultCounts = invocationAggregation.FailureResultCounts

				setupGetRootInvocationMock()
				req := &rdbpb.QueryTestAggregationsRequest{
					Parent: testRootInvocation,
					Predicate: &rdbpb.TestAggregationPredicate{
						AggregationLevel: rdbpb.AggregationLevel_INVOCATION,
					},
					PageSize: 10000,
				}
				res := &rdbpb.QueryTestAggregationsResponse{
					Aggregations: []*rdbpb.TestAggregation{invocationAggregation},
				}
				mrc.QueryTestAggregations(req, res)

				err := ingester.run(ctx, payload)
				assert.Loosely(t, err, should.BeNil)

				// A continuation task for the first page of the module level
				// should be scheduled.
				expectedContinuationPayload := proto.Clone(payload).(*taskspb.IngestTestAggregations)
				expectedContinuationPayload.AggregationLevel = rdbpb.AggregationLevel_MODULE
				expectedContinuationPayload.TaskIndex = payload.TaskIndex + 1
				verifyScheduledTask(t, skdr, expectedContinuationPayload)

				// Checkpoints should be created.
				verifyCheckpoints(ctx, t, []checkpoints.Checkpoint{continuationCheckpoint, exportCheckpoint})
				// Check exported test aggregations.
				assert.Loosely(t, fakeInsertClient.Insertions, should.Match([]*bqpb.TestAggregationRow{expectedRow}))
			})

			t.Run(`last page of coarse level`, func(t *ftt.Test) {
				payload := proto.Clone(basePayload).(*taskspb.IngestTestAggregations)
				payload.AggregationLevel = rdbpb.AggregationLevel_COARSE
				setupGetRootInvocationMock()
				setupQueryTestAggregationsMock(payload, "")

				err := ingester.run(ctx, payload)
				assert.Loosely(t, err, should.BeNil)

				// A continuation task for the first page of the fine level
				// should be scheduled.
				expectedContinuationPayload := proto.Clone(payload).(*taskspb.IngestTestAggregations)
				expectedContinuationPayload.AggregationLevel = rdbpb.AggregationLevel_FINE
				expectedContinuationPayload.PageToken = ""
				expectedContinuationPayload.TaskIndex = payload.TaskIndex + 1
				verifyScheduledTask(t, skdr, expectedContinuationPayload)

				// Checkpoints should be created.
				verifyCheckpoints(ctx, t, []checkpoints.Checkpoint{continuationCheckpoint, exportCheckpoint})
				// Check exported test aggregations.
				assert.Loosely(t, fakeInsertClient.Insertions, should.Match(expectedRows))
			})

			t.Run(`last page of last level`, func(t *ftt.Test) {
				payload := proto.Clone(basePayload).(*taskspb.IngestTestAggregations)
				payload.AggregationLevel = rdbpb.AggregationLevel_FINE
				setupGetRootInvocationMock()
				setupQueryTestAggregationsMock(payload, "")

				err := ingester.run(ctx, payload)
				assert.Loosely(t, err, should.BeNil)
				// No continuation task should be scheduled.
				assert.Loosely(t, skdr.Tasks().Payloads(), should.BeEmpty)
				// Only the export checkpoint should be created.
				verifyCheckpoints(ctx, t, []checkpoints.Checkpoint{exportCheckpoint})
				// Check exported test aggregations.
				assert.Loosely(t, fakeInsertClient.Insertions, should.Match(expectedRows))
			})

			t.Run(`empty page`, func(t *ftt.Test) {
				req := &rdbpb.QueryTestAggregationsRequest{
					Parent: testRootInvocation,
					Predicate: &rdbpb.TestAggregationPredicate{
						AggregationLevel: rdbpb.AggregationLevel_MODULE,
					},
					PageSize:  10000,
					PageToken: basePayload.PageToken,
				}
				mrc.QueryTestAggregations(req, &rdbpb.QueryTestAggregationsResponse{})

				err := ingester.run(ctx, basePayload)
				assert.Loosely(t, err, should.BeNil)

				// A continuation task for the first page of the next level
				// should still be scheduled.
				expectedContinuationPayload := proto.Clone(basePayload).(*taskspb.IngestTestAggregations)
				expectedContinuationPayload.AggregationLevel = rdbpb.AggregationLevel_COARSE
				expectedContinuationPayload.PageToken = ""
				expectedContinuationPayload.TaskIndex = basePayload.TaskIndex + 1
				verifyScheduledTask(t, skdr, expectedContinuationPayload)

				// Only the continuation checkpoint should be created.
				verifyCheckpoints(ctx, t, []checkpoints.Checkpoint{continuationCheckpoint})
				// Nothing should be exported.
				assert.Loosely(t, fakeInsertClient.Insertions, should.BeEmpty)
			})

			t.Run(`masked root invocation`, func(t *ftt.Test) {
				invReq := &rdbpb.GetRootInvocationRequest{
					Name: testRootInvocation,
				}
				invRes := &rdbpb.RootInvocation{
					Name:             testRootInvocation,
					RootInvocationId: testRootInvocationID,
					Realm:            testRealm,
					IsMasked:         true,
				}
				mrc.GetRootInvocation(invReq, invRes)
				setupQueryTestAggregationsMock(basePayload, "continuation-token")

				err := ingester.run(ctx, basePayload)
				assert.Loosely(t, err, should.BeNil)

				// A continuation task should still be scheduled.
				expectedContinuationPayload := proto.Clone(basePayload).(*taskspb.IngestTestAggregations)
				expectedContinuationPayload.PageToken = "continuation-token"
				expectedContinuationPayload.TaskIndex = basePayload.TaskIndex + 1
				verifyScheduledTask(t, skdr, expectedContinuationPayload)

				// Only the continuation checkpoint should be created.
				verifyCheckpoints(ctx, t, []checkpoints.Checkpoint{continuationCheckpoint})
				// Nothing should be exported.
				assert.Loosely(t, fakeInsertClient.Insertions, should.BeEmpty)
			})

			t.Run(`Retry Task After Continuation Task Already Created`, func(t *ftt.Test) {
				setupGetRootInvocationMock()
				setupQueryTestAggregationsMock(basePayload, "continuation-token")

				// Pre-populate a checkpoint, simulating a previous (failed) attempt
				// that successfully scheduled the continuation task.
				err := checkpoints.SetForTesting(ctx, t, continuationCheckpoint)
				assert.Loosely(t, err, should.BeNil)

				err = ingester.run(ctx, basePayload)
				assert.Loosely(t, err, should.BeNil)
				// No new continuation task should be scheduled because the checkpoint exists.
				assert.Loosely(t, skdr.Tasks().Payloads(), should.BeEmpty)
				// The checkpoint should still exist and the export checkpoint should be created.
				verifyCheckpoints(ctx, t, []checkpoints.Checkpoint{continuationCheckpoint, exportCheckpoint})
				// Check exported test aggregations.
				assert.Loosely(t, fakeInsertClient.Insertions, should.Match(expectedRows))
			})

			t.Run(`Retry Task After Export Already Done`, func(t *ftt.Test) {
				setupQueryTestAggregationsMock(basePayload, "continuation-token")

				// Pre-populate checkpoints, simulating a previous (failed) attempt
				// that successfully scheduled the continuation task and
				// exported the test aggregations.
				err := checkpoints.SetForTesting(ctx, t, continuationCheckpoint, exportCheckpoint)
				assert.Loosely(t, err, should.BeNil)

				err = ingester.run(ctx, basePayload)
				assert.Loosely(t, err, should.BeNil)
				// No new continuation task should be scheduled because the checkpoint exists.
				assert.Loosely(t, skdr.Tasks().Payloads(), should.BeEmpty)
				// The checkpoints should still exist.
				verifyCheckpoints(ctx, t, []checkpoints.Checkpoint{continuationCheckpoint, exportCheckpoint})
				// The test aggregations should not be exported again.
				assert.Loosely(t, fakeInsertClient.Insertions, should.BeEmpty)
			})

			t.Run(`Project not allowlisted for ingestion`, func(t *ftt.Test) {
				cfg.Ingestion = &configpb.Ingestion{
					ProjectAllowlistEnabled: true,
					ProjectAllowlist:        []string{"other"},
				}
				err := config.SetTestConfig(ctx, cfg)
				assert.Loosely(t, err, should.BeNil)

				err = ingester.run(ctx, basePayload)
				assert.Loosely(t, err, should.BeNil)
			})

			t.Run(`Root invocation not found`, func(t *ftt.Test) {
				mrc.Client.EXPECT().QueryTestAggregations(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.NotFound, "not found"))

				err := ingester.run(ctx, basePayload)
				assert.Loosely(t, err, should.BeNil)
				// No continuation task should be scheduled.
				assert.Loosely(t, skdr.Tasks().Payloads(), should.BeEmpty)
				// No checkpoints should be created.
				verifyCheckpoints(ctx, t, []checkpoints.Checkpoint{})
			})

			t.Run(`Query test aggregations permission denied`, func(t *ftt.Test) {
				mrc.Client.EXPECT().QueryTestAggregations(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.PermissionDenied, "permission denied"))

				err := ingester.run(ctx, basePayload)
				assert.Loosely(t, tq.Fatal.In(err), should.BeTrue)
				// No continuation task should be scheduled.
				assert.Loosely(t, skdr.Tasks().Payloads(), should.BeEmpty)
			})

			t.Run(`Query test aggregations transient error`, func(t *ftt.Test) {
				mrc.Client.EXPECT().QueryTestAggregations(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Unavailable, "unavailable"))

				err := ingester.run(ctx, basePayload)
				assert.Loosely(t, transient.Tag.In(err), should.BeTrue)
				// No continuation task should be scheduled.
				assert.Loosely(t, skdr.Tasks().Payloads(), should.BeEmpty)
			})
		})

		t.Run(`Invalid payload`, func(t *ftt.Test) {
			t.Run(`ResultDB host missing`, func(t *ftt.Test) {
				payload := proto.Clone(basePayload).(*taskspb.IngestTestAggregations)
				payload.ResultdbHost = ""

				err := ingester.run(ctx, payload)
				assert.Loosely(t, err, should.ErrLike("validate payload: resultdb host is required"))
			})

			t.Run(`TaskIndex is zero`, func(t *ftt.Test) {
				payload := proto.Clone(basePayload).(*taskspb.IngestTestAggregations)
				payload.TaskIndex = 0

				err := ingester.run(ctx, payload)
				assert.Loosely(t, err, should.ErrLike("validate payload: task index must be positive"))
			})

			t.Run(`RootInvocation missing`, func(t *ftt.Test) {
				payload := proto.Clone(basePayload).(*taskspb.IngestTestAggregations)
				payload.RootInvocation = ""

				err := ingester.run(ctx, payload)
				assert.Loosely(t, err, should.ErrLike("validate payload: root invocation name"))
			})

			t.Run(`Realm missing`, func(t *ftt.Test) {
				payload := proto.Clone(basePayload).(*taskspb.IngestTestAggregations)
				payload.Realm = ""

				err := ingester.run(ctx, payload)
				assert.Loosely(t, err, should.ErrLike("validate payload: realm"))
			})

			t.Run(`AggregationLevel unspecified`, func(t *ftt.Test) {
				payload := proto.Clone(basePayload).(*taskspb.IngestTestAggregations)
				payload.AggregationLevel = rdbpb.AggregationLevel_AGGREGATION_LEVEL_UNSPECIFIED

				err := ingester.run(ctx, payload)
				assert.Loosely(t, err, should.ErrLike("validate payload: aggregation level AGGREGATION_LEVEL_UNSPECIFIED is not supported"))
			})

			t.Run(`AggregationLevel CASE`, func(t *ftt.Test) {
				payload := proto.Clone(basePayload).(*taskspb.IngestTestAggregations)
				payload.AggregationLevel = rdbpb.AggregationLevel_CASE

				err := ingester.run(ctx, payload)
				assert.Loosely(t, err, should.ErrLike("validate payload: aggregation level CASE is not supported"))
				assert.Loosely(t, tq.Fatal.In(err), should.BeTrue)
			})
		})
	})
}

// verifyScheduledTask is a helper to check if the correct IngestTestAggregations task was scheduled.
func verifyScheduledTask(t testing.TB, skdr *tqtesting.Scheduler, expectedPayload *taskspb.IngestTestAggregations) {
	t.Helper()
	count := 0
	for _, pl := range skdr.Tasks().Payloads() {
		if actualPayload, ok := pl.(*taskspb.IngestTestAggregations); ok {
			assert.Loosely(t, actualPayload, should.Match(expectedPayload), truth.LineContext())
			count++
		}
	}
	assert.Loosely(t, count, should.Equal(1), truth.LineContext())
}

// verifyCheckpoints is a helper to verify checkpoints.
func verifyCheckpoints(ctx context.Context, t testing.TB, expected []checkpoints.Checkpoint) {
	t.Helper()
	result, err := checkpoints.ReadAllForTesting(span.Single(ctx))
	assert.Loosely(t, err, should.BeNil, truth.LineContext())

	var wantKeys []checkpoints.Key
	var gotKeys []checkpoints.Key
	for _, c := range expected {
		wantKeys = append(wantKeys, c.Key)
	}
	for _, c := range result {
		gotKeys = append(gotKeys, c.Key)
	}
	checkpoints.SortKeys(gotKeys)
	checkpoints.SortKeys(wantKeys)

	assert.Loosely(t, gotKeys, should.Match(wantKeys), truth.LineContext())
}
