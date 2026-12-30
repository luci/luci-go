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

package updatetestrerun

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	bbpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/proto"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/tq"

	"go.chromium.org/luci/bisection/culpritverification"
	"go.chromium.org/luci/bisection/hosts"
	"go.chromium.org/luci/bisection/internal/buildbucket"
	"go.chromium.org/luci/bisection/internal/config"
	"go.chromium.org/luci/bisection/model"
	configpb "go.chromium.org/luci/bisection/proto/config"
	pb "go.chromium.org/luci/bisection/proto/v1"
	tpb "go.chromium.org/luci/bisection/task/proto"
	"go.chromium.org/luci/bisection/util/testutil"
)

func TestUpdate(t *testing.T) {
	t.Parallel()

	t.Run("Invalid request", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		req := &pb.UpdateTestAnalysisProgressRequest{}
		err := Update(ctx, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))

		req.Bbid = 888
		err = Update(ctx, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))

		req.Bbid = 0
		req.BotId = ""
		err = Update(ctx, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
	})

	t.Run("Update", func(t *testing.T) {
		setup := func(t *testing.T) (context.Context, *model.TestFailureAnalysis) {
			t.Helper()
			ctx := memory.Use(context.Background())
			// We need this because without this, updates on TestSingleRerun status
			// will not be reflected in subsequent queries, due to the eventual
			// consistency.
			// LUCI Bisection is running on Firestore on Datastore mode in dev and prod,
			// which uses strong consistency, so this should reflect the real world.
			datastore.GetTestable(ctx).Consistent(true)
			testutil.UpdateIndices(ctx)

			cl := testclock.New(testclock.TestTimeUTC)
			cl.Set(time.Unix(10000, 0).UTC())
			ctx = clock.Set(ctx, cl)

			ctx = hosts.UseHosts(ctx, hosts.ModuleOptions{
				APIHost: "test-bisection-host",
			})

			ctl := gomock.NewController(t)
			t.Cleanup(ctl.Finish)
			mc := buildbucket.NewMockedClient(ctx, ctl)
			ctx = mc.Ctx
			mockBuildBucket(mc, false)

			tfa := testutil.CreateTestFailureAnalysis(ctx, t, &testutil.TestFailureAnalysisCreationOption{
				ID: 100,
			})
			return ctx, tfa
		}

		t.Run("No rerun", func(t *testing.T) {
			ctx, _ := setup(t)
			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:  800,
				BotId: "bot",
			}
			err := Update(ctx, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.NotFound))
		})

		t.Run("Rerun ended", func(t *testing.T) {
			ctx, _ := setup(t)
			// When a rerun has already ended (e.g., canceled due to culprit found),
			// the update should be skipped gracefully instead of returning an error.
			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:  801,
				BotId: "bot",
			}
			testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:     801,
				Status: pb.RerunStatus_RERUN_STATUS_FAILED,
			})
			err := Update(ctx, req)
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run("Invalid rerun type", func(t *testing.T) {
			ctx, tfa := setup(t)
			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:  802,
				BotId: "bot",
			}
			testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          802,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.KeyForObj(ctx, tfa),
			})

			err := Update(ctx, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.Internal))
			assert.Loosely(t, err.Error(), should.ContainSubstring("invalid rerun type"))
		})

		t.Run("No analysis", func(t *testing.T) {
			ctx, _ := setup(t)
			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:  803,
				BotId: "bot",
			}
			testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          803,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.MakeKey(ctx, "TestFailureAnalysis", 1),
				Type:        model.RerunBuildType_CulpritVerification,
			})

			err := Update(ctx, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.Internal))
			assert.Loosely(t, err.Error(), should.ContainSubstring("get test failure analysis"))
		})

		t.Run("Tests did not run", func(t *testing.T) {
			ctx, _ := setup(t)
			tfa, _, rerun, _ := setupTestAnalysisForTesting(ctx, t, 1)
			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         8000,
				BotId:        "bot",
				RunSucceeded: false,
			}
			enableBisection(ctx, t, true, tfa.Project)

			err := Update(ctx, req)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()
			err = datastore.Get(ctx, rerun)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, rerun.ReportTime, should.Match(time.Unix(10000, 0).UTC()))
			assert.Loosely(t, rerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_INFRA_FAILED))
		})

		t.Run("No primary test failure", func(t *testing.T) {
			ctx, tfa := setup(t)
			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         805,
				BotId:        "bot",
				RunSucceeded: true,
			}
			nsa := testutil.CreateTestNthSectionAnalysis(ctx, t, &testutil.TestNthSectionAnalysisCreationOption{
				ParentAnalysisKey: datastore.KeyForObj(ctx, tfa),
			})
			rerun := testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          805,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.KeyForObj(ctx, tfa),
				Type:        model.RerunBuildType_NthSection,
			})
			err := Update(ctx, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.Internal))
			assert.Loosely(t, err.Error(), should.ContainSubstring("get primary test failure"))

			datastore.GetTestable(ctx).CatchupIndexes()
			err = datastore.Get(ctx, rerun)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, rerun.ReportTime, should.Match(time.Unix(10000, 0).UTC()))
			assert.Loosely(t, rerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_INFRA_FAILED))

			assert.Loosely(t, datastore.Get(ctx, nsa), should.BeNil)
			assert.Loosely(t, nsa.Status, should.Equal(pb.AnalysisStatus_ERROR))
			assert.Loosely(t, nsa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
			assert.That(t, nsa.EndTime, should.Match(time.Unix(10000, 0).UTC()))

			assert.Loosely(t, datastore.Get(ctx, tfa), should.BeNil)
			assert.Loosely(t, tfa.Status, should.Equal(pb.AnalysisStatus_ERROR))
			assert.Loosely(t, tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
			assert.That(t, tfa.EndTime, should.Match(time.Unix(10000, 0).UTC()))
		})

		t.Run("No result for primary failure", func(t *testing.T) {
			ctx, _ := setup(t)
			tfa := testutil.CreateTestFailureAnalysis(ctx, t, &testutil.TestFailureAnalysisCreationOption{
				ID:             106,
				TestFailureKey: datastore.MakeKey(ctx, "TestFailure", 1061),
			})
			nsa := testutil.CreateTestNthSectionAnalysis(ctx, t, &testutil.TestNthSectionAnalysisCreationOption{
				ParentAnalysisKey: datastore.KeyForObj(ctx, tfa),
			})

			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         806,
				BotId:        "bot",
				RunSucceeded: true,
			}
			rerun := testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          806,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.KeyForObj(ctx, tfa),
				Type:        model.RerunBuildType_NthSection,
			})

			// Set up test failures
			testutil.CreateTestFailure(ctx, t, &testutil.TestFailureCreationOption{
				ID:          1061,
				IsPrimary:   true,
				TestID:      "test1",
				VariantHash: "hash1",
				Analysis:    tfa,
			})
			testutil.CreateTestFailure(ctx, t, &testutil.TestFailureCreationOption{
				ID:          1062,
				TestID:      "test2",
				VariantHash: "hash2",
				Analysis:    tfa,
			})

			err := Update(ctx, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err.Error(), should.ContainSubstring("no result for primary failure"))
			datastore.GetTestable(ctx).CatchupIndexes()
			err = datastore.Get(ctx, rerun)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, rerun.ReportTime, should.Match(time.Unix(10000, 0).UTC()))
			assert.Loosely(t, rerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_INFRA_FAILED))

			assert.Loosely(t, datastore.Get(ctx, nsa), should.BeNil)
			assert.Loosely(t, nsa.Status, should.Equal(pb.AnalysisStatus_ERROR))
			assert.Loosely(t, nsa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
			assert.That(t, nsa.EndTime, should.Match(time.Unix(10000, 0).UTC()))

			assert.Loosely(t, datastore.Get(ctx, tfa), should.BeNil)
			assert.Loosely(t, tfa.Status, should.Equal(pb.AnalysisStatus_ERROR))
			assert.Loosely(t, tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
			assert.That(t, tfa.EndTime, should.Match(time.Unix(10000, 0).UTC()))
		})

		t.Run("Primary test failure skipped", func(t *testing.T) {
			ctx, _ := setup(t)
			tfa, tfs, rerun, nsa := setupTestAnalysisForTesting(ctx, t, 2)
			enableBisection(ctx, t, false, tfa.Project)

			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         8000,
				BotId:        "bot",
				RunSucceeded: true,
				Results: []*pb.TestResult{
					{
						TestId:      "test0",
						VariantHash: "hash0",
						IsExpected:  true,
						Status:      pb.TestResultStatus_SKIP,
					},
					{
						TestId:      "test1",
						VariantHash: "hash1",
						IsExpected:  true,
						Status:      pb.TestResultStatus_PASS,
					},
				},
			}
			err := Update(ctx, req)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()
			err = datastore.Get(ctx, rerun)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, rerun.ReportTime, should.Match(time.Unix(10000, 0).UTC()))
			assert.Loosely(t, rerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_TEST_SKIPPED))
			assert.Loosely(t, rerun.TestResults, should.Match(model.RerunTestResults{
				IsFinalized: true,
				Results: []model.RerunSingleTestResult{
					{
						TestFailureKey: datastore.KeyForObj(ctx, tfs[0]),
					},
					{
						TestFailureKey: datastore.KeyForObj(ctx, tfs[1]),
						ExpectedCount:  1,
					},
				},
			}))
			err = datastore.Get(ctx, tfs[1])
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, tfs[1].IsDiverged, should.BeFalse)
			// Check that a new rerun is not scheduled, because primary test was skipped.
			q := datastore.NewQuery("TestSingleRerun").Eq("nthsection_analysis_key", datastore.KeyForObj(ctx, nsa))
			reruns, err := datastore.RunQuery[*model.TestSingleRerun](ctx, q).AsSlice()
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, len(reruns), should.Equal(1))
		})

		t.Run("Primary test failure expected", func(t *testing.T) {
			ctx, _ := setup(t)
			tfa, tfs, rerun, nsa := setupTestAnalysisForTesting(ctx, t, 4)
			enableBisection(ctx, t, true, tfa.Project)

			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         8000,
				BotId:        "bot",
				RunSucceeded: true,
				Results: []*pb.TestResult{
					{
						TestId:      "test0",
						VariantHash: "hash0",
						IsExpected:  true,
						Status:      pb.TestResultStatus_PASS,
					},
					{
						TestId:      "test1",
						VariantHash: "hash1",
						IsExpected:  true,
						Status:      pb.TestResultStatus_PASS,
					},
					{
						TestId:      "test2",
						VariantHash: "hash2",
						IsExpected:  false,
						Status:      pb.TestResultStatus_FAIL,
					},
					{
						TestId:      "test3",
						VariantHash: "hash3",
						IsExpected:  false,
						Status:      pb.TestResultStatus_SKIP,
					},
				},
			}

			err := Update(ctx, req)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()
			err = datastore.Get(ctx, rerun)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, rerun.ReportTime, should.Match(time.Unix(10000, 0).UTC()))
			assert.Loosely(t, rerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_PASSED))
			assert.Loosely(t, rerun.TestResults, should.Match(model.RerunTestResults{
				IsFinalized: true,
				Results: []model.RerunSingleTestResult{
					{
						TestFailureKey: datastore.KeyForObj(ctx, tfs[0]),
						ExpectedCount:  1,
					},
					{
						TestFailureKey: datastore.KeyForObj(ctx, tfs[1]),
						ExpectedCount:  1,
					},
					{
						TestFailureKey:  datastore.KeyForObj(ctx, tfs[2]),
						UnexpectedCount: 1,
					},
					{
						TestFailureKey: datastore.KeyForObj(ctx, tfs[3]),
					},
				},
			}))
			err = datastore.Get(ctx, tfs[1])
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, tfs[1].IsDiverged, should.BeFalse)
			err = datastore.Get(ctx, tfs[2])
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, tfs[2].IsDiverged, should.BeTrue)
			err = datastore.Get(ctx, tfs[3])
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, tfs[3].IsDiverged, should.BeTrue)
			// Check that a new rerun is scheduled.
			q := datastore.NewQuery("TestSingleRerun").Eq("nthsection_analysis_key", datastore.KeyForObj(ctx, nsa))
			reruns, err := datastore.RunQuery[*model.TestSingleRerun](ctx, q).AsSlice()
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, len(reruns), should.Equal(2))
		})

		t.Run("Primary test failure unexpected", func(t *testing.T) {
			ctx, _ := setup(t)
			tfa, tfs, rerun, nsa := setupTestAnalysisForTesting(ctx, t, 4)
			enableBisection(ctx, t, true, tfa.Project)

			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         8000,
				BotId:        "bot",
				RunSucceeded: true,
				Results: []*pb.TestResult{
					{
						TestId:      "test0",
						VariantHash: "hash0",
						IsExpected:  false,
						Status:      pb.TestResultStatus_FAIL,
					},
					{
						TestId:      "test1",
						VariantHash: "hash1",
						IsExpected:  true,
						Status:      pb.TestResultStatus_PASS,
					},
					{
						TestId:      "test2",
						VariantHash: "hash2",
						IsExpected:  false,
						Status:      pb.TestResultStatus_FAIL,
					},
					{
						TestId:      "test3",
						VariantHash: "hash3",
						IsExpected:  false,
						Status:      pb.TestResultStatus_SKIP,
					},
				},
			}

			err := Update(ctx, req)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()
			err = datastore.Get(ctx, rerun)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, rerun.ReportTime, should.Match(time.Unix(10000, 0).UTC()))
			assert.Loosely(t, rerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_FAILED))
			assert.Loosely(t, rerun.TestResults, should.Match(model.RerunTestResults{
				IsFinalized: true,
				Results: []model.RerunSingleTestResult{
					{
						TestFailureKey:  datastore.KeyForObj(ctx, tfs[0]),
						UnexpectedCount: 1,
					},
					{
						TestFailureKey: datastore.KeyForObj(ctx, tfs[1]),
						ExpectedCount:  1,
					},
					{
						TestFailureKey:  datastore.KeyForObj(ctx, tfs[2]),
						UnexpectedCount: 1,
					},
					{
						TestFailureKey: datastore.KeyForObj(ctx, tfs[3]),
					},
				},
			}))
			err = datastore.Get(ctx, tfs[1])
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, tfs[1].IsDiverged, should.BeTrue)
			err = datastore.Get(ctx, tfs[2])
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, tfs[2].IsDiverged, should.BeFalse)
			err = datastore.Get(ctx, tfs[3])
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, tfs[3].IsDiverged, should.BeTrue)
			// Check that a new rerun is scheduled.
			q := datastore.NewQuery("TestSingleRerun").Eq("nthsection_analysis_key", datastore.KeyForObj(ctx, nsa))
			reruns, err := datastore.RunQuery[*model.TestSingleRerun](ctx, q).AsSlice()
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, len(reruns), should.Equal(2))
		})

		t.Run("Ended nthsection should not get updated", func(t *testing.T) {
			ctx, _ := setup(t)
			tfa, _, _, nsa := setupTestAnalysisForTesting(ctx, t, 1)
			enableBisection(ctx, t, true, tfa.Project)

			// Set nthsection to end.
			nsa.RunStatus = pb.AnalysisRunStatus_ENDED
			assert.Loosely(t, datastore.Put(ctx, nsa), should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()

			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         8000,
				BotId:        "bot",
				RunSucceeded: true,
				Results: []*pb.TestResult{
					{
						TestId:      "test0",
						VariantHash: "hash0",
						IsExpected:  false,
						Status:      pb.TestResultStatus_FAIL,
					},
				},
			}

			err := Update(ctx, req)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()

			// Check that a new rerun is not scheduled.
			q := datastore.NewQuery("TestSingleRerun").Eq("nthsection_analysis_key", datastore.KeyForObj(ctx, nsa))
			reruns, err := datastore.RunQuery[*model.TestSingleRerun](ctx, q).AsSlice()
			assert.Loosely(t, err, should.BeNil)
			// 1 because of the rerun created in setupTestAnalysisForTesting.
			assert.Loosely(t, len(reruns), should.Equal(1))

			// Check that no suspect is created.
			q = datastore.NewQuery("Suspect")
			suspects, err := datastore.RunQuery[*model.Suspect](ctx, q).AsSlice()
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, len(suspects), should.BeZero)
		})
	})

	t.Run("process culprit verification update", func(t *testing.T) {
		type culpritFixture struct {
			ctx          context.Context
			tfa          *model.TestFailureAnalysis
			suspect      *model.Suspect
			suspectRerun *model.TestSingleRerun
			parentRerun  *model.TestSingleRerun
			req          *pb.UpdateTestAnalysisProgressRequest
		}

		setup := func(t *testing.T) culpritFixture {
			t.Helper()
			ctx := memory.Use(context.Background())
			cl := testclock.New(testclock.TestTimeUTC)
			cl.Set(time.Unix(10000, 0).UTC())
			ctx = clock.Set(ctx, cl)
			// set up tfa, rerun, suspect
			tfa := testutil.CreateTestFailureAnalysis(ctx, t, &testutil.TestFailureAnalysisCreationOption{
				ID:             100,
				TestFailureKey: datastore.MakeKey(ctx, "TestFailure", 1000),
				Status:         pb.AnalysisStatus_SUSPECTFOUND,
				RunStatus:      pb.AnalysisRunStatus_STARTED,
			})
			testFailure := testutil.CreateTestFailure(ctx, t, &testutil.TestFailureCreationOption{
				ID:          1000,
				IsPrimary:   true,
				TestID:      "test0",
				VariantHash: "hash0",
				Analysis:    tfa,
			})
			suspect := testutil.CreateSuspect(ctx, t, nil)
			suspectRerun := testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          8000,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.KeyForObj(ctx, tfa),
				Type:        model.RerunBuildType_CulpritVerification,
				TestResult: model.RerunTestResults{
					Results: []model.RerunSingleTestResult{
						{TestFailureKey: datastore.KeyForObj(ctx, testFailure)},
					},
				},
				CulpritKey: datastore.KeyForObj(ctx, suspect),
			})
			parentRerun := testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          8001,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.KeyForObj(ctx, tfa),
				Type:        model.RerunBuildType_CulpritVerification,
				TestResult: model.RerunTestResults{
					Results: []model.RerunSingleTestResult{
						{TestFailureKey: datastore.KeyForObj(ctx, testFailure)},
					},
				},
				CulpritKey: datastore.KeyForObj(ctx, suspect),
			})
			suspect.SuspectRerunBuild = datastore.KeyForObj(ctx, suspectRerun)
			suspect.ParentRerunBuild = datastore.KeyForObj(ctx, parentRerun)
			assert.Loosely(t, datastore.Put(ctx, suspect), should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()

			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         8000,
				BotId:        "bot",
				RunSucceeded: true,
				Results: []*pb.TestResult{
					{
						TestId:      "test0",
						VariantHash: "hash0",
						IsExpected:  false,
						Status:      pb.TestResultStatus_FAIL,
					},
				},
			}
			return culpritFixture{
				ctx:          ctx,
				tfa:          tfa,
				suspect:      suspect,
				suspectRerun: suspectRerun,
				parentRerun:  parentRerun,
				req:          req,
			}
		}

		t.Run("suspect under verification", func(t *testing.T) {
			f := setup(t)
			err := Update(f.ctx, f.req)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(f.ctx).CatchupIndexes()
			assert.Loosely(t, datastore.Get(f.ctx, f.suspectRerun), should.BeNil)
			assert.Loosely(t, f.suspectRerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_FAILED))
			// Check suspect status.
			assert.Loosely(t, datastore.Get(f.ctx, f.suspect), should.BeNil)
			assert.Loosely(t, f.suspect.VerificationStatus, should.Equal(model.SuspectVerificationStatus_UnderVerification))
			// Check analysis - no update.
			assert.Loosely(t, datastore.Get(f.ctx, f.tfa), should.BeNil)
			assert.Loosely(t, f.tfa.Status, should.Equal(pb.AnalysisStatus_SUSPECTFOUND))
			assert.Loosely(t, f.tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_STARTED))
			assert.Loosely(t, f.tfa.VerifiedCulpritKey, should.BeNil)
		})

		t.Run("suspect verified", func(t *testing.T) {
			f := setup(t)
			// ParentSuspect finished running.
			f.parentRerun.Status = pb.RerunStatus_RERUN_STATUS_PASSED
			assert.Loosely(t, datastore.Put(f.ctx, f.parentRerun), should.BeNil)

			err := Update(f.ctx, f.req)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(f.ctx).CatchupIndexes()
			assert.Loosely(t, datastore.Get(f.ctx, f.suspectRerun), should.BeNil)
			assert.Loosely(t, f.suspectRerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_FAILED))
			// Check suspect status.
			assert.Loosely(t, datastore.Get(f.ctx, f.suspect), should.BeNil)
			assert.Loosely(t, f.suspect.VerificationStatus, should.Equal(model.SuspectVerificationStatus_ConfirmedCulprit))
			// Check analysis.
			assert.Loosely(t, datastore.Get(f.ctx, f.tfa), should.BeNil)
			assert.Loosely(t, f.tfa.Status, should.Equal(pb.AnalysisStatus_FOUND))
			assert.Loosely(t, f.tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
			assert.Loosely(t, f.tfa.VerifiedCulpritKey, should.Match(datastore.KeyForObj(f.ctx, f.suspect)))
		})

		t.Run("Late update does not overwrite terminal status", func(t *testing.T) {
			f := setup(t)
			// Set suspect status to Canceled
			f.suspect.VerificationStatus = model.SuspectVerificationStatus_Canceled
			assert.Loosely(t, datastore.Put(f.ctx, f.suspect), should.BeNil)
			datastore.GetTestable(f.ctx).CatchupIndexes()

			// Simulate another update
			err := Update(f.ctx, f.req)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(f.ctx).CatchupIndexes()

			// Verify status is still Canceled
			assert.Loosely(t, datastore.Get(f.ctx, f.suspect), should.BeNil)
			assert.Loosely(t, f.suspect.VerificationStatus, should.Equal(model.SuspectVerificationStatus_Canceled))
		})

		t.Run("suspect not verified", func(t *testing.T) {
			f := setup(t)
			// ParentSuspect finished running.
			f.parentRerun.Status = pb.RerunStatus_RERUN_STATUS_FAILED
			assert.Loosely(t, datastore.Put(f.ctx, f.parentRerun), should.BeNil)

			err := Update(f.ctx, f.req)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(f.ctx).CatchupIndexes()
			assert.Loosely(t, datastore.Get(f.ctx, f.suspectRerun), should.BeNil)
			assert.Loosely(t, f.suspectRerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_FAILED))
			// Check suspect status.
			assert.Loosely(t, datastore.Get(f.ctx, f.suspect), should.BeNil)
			assert.Loosely(t, f.suspect.VerificationStatus, should.Equal(model.SuspectVerificationStatus_Vindicated))
			// Check analysis.
			assert.Loosely(t, datastore.Get(f.ctx, f.tfa), should.BeNil)
			assert.Loosely(t, f.tfa.Status, should.Equal(pb.AnalysisStatus_SUSPECTFOUND))
			assert.Loosely(t, f.tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
			assert.Loosely(t, f.tfa.VerifiedCulpritKey, should.BeNil)
		})
	})

	t.Run("multiple suspects verification with in-progress reruns", func(t *testing.T) {
		type multiSuspectFixture struct {
			ctx           context.Context
			tfa           *model.TestFailureAnalysis
			suspect1      *model.Suspect
			suspectRerun1 *model.TestSingleRerun
			parentRerun1  *model.TestSingleRerun
			suspect2      *model.Suspect
			parentRerun2  *model.TestSingleRerun
		}

		setup := func(t *testing.T) multiSuspectFixture {
			t.Helper()
			ctx := memory.Use(context.Background())
			cl := testclock.New(testclock.TestTimeUTC)
			cl.Set(time.Unix(10000, 0).UTC())
			ctx = clock.Set(ctx, cl)

			// Create analysis with two suspects being verified simultaneously.
			tfa := testutil.CreateTestFailureAnalysis(ctx, t, &testutil.TestFailureAnalysisCreationOption{
				ID:             300,
				TestFailureKey: datastore.MakeKey(ctx, "TestFailure", 3000),
				Status:         pb.AnalysisStatus_SUSPECTFOUND,
				RunStatus:      pb.AnalysisRunStatus_STARTED,
			})
			testFailure := testutil.CreateTestFailure(ctx, t, &testutil.TestFailureCreationOption{
				ID:          3000,
				IsPrimary:   true,
				TestID:      "test0",
				VariantHash: "hash0",
				Analysis:    tfa,
			})

			// Create first suspect.
			suspect1 := testutil.CreateSuspect(ctx, t, nil)
			suspectRerun1 := testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          9000,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.KeyForObj(ctx, tfa),
				Type:        model.RerunBuildType_CulpritVerification,
				TestResult: model.RerunTestResults{
					Results: []model.RerunSingleTestResult{
						{TestFailureKey: datastore.KeyForObj(ctx, testFailure)},
					},
				},
				CulpritKey: datastore.KeyForObj(ctx, suspect1),
			})
			parentRerun1 := testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          9001,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.KeyForObj(ctx, tfa),
				Type:        model.RerunBuildType_CulpritVerification,
				TestResult: model.RerunTestResults{
					Results: []model.RerunSingleTestResult{
						{TestFailureKey: datastore.KeyForObj(ctx, testFailure)},
					},
				},
				CulpritKey: datastore.KeyForObj(ctx, suspect1),
			})
			suspect1.SuspectRerunBuild = datastore.KeyForObj(ctx, suspectRerun1)
			suspect1.ParentRerunBuild = datastore.KeyForObj(ctx, parentRerun1)
			assert.Loosely(t, datastore.Put(ctx, suspect1), should.BeNil)

			// Create second suspect.
			suspect2 := testutil.CreateSuspect(ctx, t, nil)
			suspectRerun2 := testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          9002,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.KeyForObj(ctx, tfa),
				Type:        model.RerunBuildType_CulpritVerification,
				TestResult: model.RerunTestResults{
					Results: []model.RerunSingleTestResult{
						{TestFailureKey: datastore.KeyForObj(ctx, testFailure)},
					},
				},
				CulpritKey: datastore.KeyForObj(ctx, suspect2),
			})
			parentRerun2 := testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          9003,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.KeyForObj(ctx, tfa),
				Type:        model.RerunBuildType_CulpritVerification,
				TestResult: model.RerunTestResults{
					Results: []model.RerunSingleTestResult{
						{TestFailureKey: datastore.KeyForObj(ctx, testFailure)},
					},
				},
				CulpritKey: datastore.KeyForObj(ctx, suspect2),
			})
			suspect2.SuspectRerunBuild = datastore.KeyForObj(ctx, suspectRerun2)
			suspect2.ParentRerunBuild = datastore.KeyForObj(ctx, parentRerun2)
			assert.Loosely(t, datastore.Put(ctx, suspect2), should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()

			return multiSuspectFixture{
				ctx:           ctx,
				tfa:           tfa,
				suspect1:      suspect1,
				suspectRerun1: suspectRerun1,
				parentRerun1:  parentRerun1,
				suspect2:      suspect2,
				parentRerun2:  parentRerun2,
			}
		}

		t.Run("first suspect rerun completes but parent still in progress", func(t *testing.T) {
			f := setup(t)
			// Complete only the first suspect's suspect rerun, leaving parent rerun in progress.
			// This means the suspect is still under verification.
			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         9000,
				BotId:        "bot",
				RunSucceeded: true,
				Results: []*pb.TestResult{
					{
						TestId:      "test0",
						VariantHash: "hash0",
						IsExpected:  false,
						Status:      pb.TestResultStatus_FAIL,
					},
				},
			}

			err := Update(f.ctx, req)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(f.ctx).CatchupIndexes()

			// First suspect's rerun is complete but parent is still in progress.
			assert.Loosely(t, datastore.Get(f.ctx, f.suspectRerun1), should.BeNil)
			assert.Loosely(t, f.suspectRerun1.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_FAILED))

			// Suspect should still be under verification.
			assert.Loosely(t, datastore.Get(f.ctx, f.suspect1), should.BeNil)
			assert.Loosely(t, f.suspect1.VerificationStatus, should.Equal(model.SuspectVerificationStatus_UnderVerification))

			// Analysis should remain STARTED with SUSPECTFOUND status.
			assert.Loosely(t, datastore.Get(f.ctx, f.tfa), should.BeNil)
			assert.Loosely(t, f.tfa.Status, should.Equal(pb.AnalysisStatus_SUSPECTFOUND))
			assert.Loosely(t, f.tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_STARTED))
			assert.Loosely(t, f.tfa.VerifiedCulpritKey, should.BeNil)
		})

		t.Run("both suspects confirmed - first one wins", func(t *testing.T) {
			f := setup(t)
			// Complete both suspects' parent reruns.
			f.parentRerun1.Status = pb.RerunStatus_RERUN_STATUS_PASSED
			assert.Loosely(t, datastore.Put(f.ctx, f.parentRerun1), should.BeNil)
			f.parentRerun2.Status = pb.RerunStatus_RERUN_STATUS_PASSED
			assert.Loosely(t, datastore.Put(f.ctx, f.parentRerun2), should.BeNil)
			datastore.GetTestable(f.ctx).CatchupIndexes()

			// Complete first suspect.
			req1 := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         9000,
				BotId:        "bot",
				RunSucceeded: true,
				Results: []*pb.TestResult{
					{
						TestId:      "test0",
						VariantHash: "hash0",
						IsExpected:  false,
						Status:      pb.TestResultStatus_FAIL,
					},
				},
			}
			err := Update(f.ctx, req1)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(f.ctx).CatchupIndexes()

			// Complete second suspect.
			req2 := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         9002,
				BotId:        "bot",
				RunSucceeded: true,
				Results: []*pb.TestResult{
					{
						TestId:      "test0",
						VariantHash: "hash0",
						IsExpected:  false,
						Status:      pb.TestResultStatus_FAIL,
					},
				},
			}
			err = Update(f.ctx, req2)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(f.ctx).CatchupIndexes()

			// Both suspects should be confirmed.
			assert.Loosely(t, datastore.Get(f.ctx, f.suspect1), should.BeNil)
			assert.Loosely(t, f.suspect1.VerificationStatus, should.Equal(model.SuspectVerificationStatus_ConfirmedCulprit))
			assert.Loosely(t, datastore.Get(f.ctx, f.suspect2), should.BeNil)
			assert.Loosely(t, f.suspect2.VerificationStatus, should.Equal(model.SuspectVerificationStatus_ConfirmedCulprit))

			// Analysis should be ENDED with FOUND status, and the first culprit wins.
			assert.Loosely(t, datastore.Get(f.ctx, f.tfa), should.BeNil)
			assert.Loosely(t, f.tfa.Status, should.Equal(pb.AnalysisStatus_FOUND))
			assert.Loosely(t, f.tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
			assert.Loosely(t, f.tfa.VerifiedCulpritKey, should.Match(datastore.KeyForObj(f.ctx, f.suspect1)))
			// EndTime should now be set.
			assert.That(t, f.tfa.EndTime, should.Match(time.Unix(10000, 0).UTC()))
		})
	})

	t.Run("multiple suspects all vindicated", func(t *testing.T) {
		type multiVindicatedFixture struct {
			ctx           context.Context
			tfa           *model.TestFailureAnalysis
			suspect1      *model.Suspect
			suspectRerun1 *model.TestSingleRerun
			parentRerun1  *model.TestSingleRerun
			suspect2      *model.Suspect
			parentRerun2  *model.TestSingleRerun
		}

		setup := func(t *testing.T) multiVindicatedFixture {
			t.Helper()
			ctx := memory.Use(context.Background())
			cl := testclock.New(testclock.TestTimeUTC)
			cl.Set(time.Unix(10000, 0).UTC())
			ctx = clock.Set(ctx, cl)

			// Create analysis with two suspects, both will be vindicated.
			tfa := testutil.CreateTestFailureAnalysis(ctx, t, &testutil.TestFailureAnalysisCreationOption{
				ID:             400,
				TestFailureKey: datastore.MakeKey(ctx, "TestFailure", 4000),
				Status:         pb.AnalysisStatus_SUSPECTFOUND,
				RunStatus:      pb.AnalysisRunStatus_STARTED,
			})
			testFailure := testutil.CreateTestFailure(ctx, t, &testutil.TestFailureCreationOption{
				ID:          4000,
				IsPrimary:   true,
				TestID:      "test0",
				VariantHash: "hash0",
				Analysis:    tfa,
			})

			// Create first suspect.
			suspect1 := testutil.CreateSuspect(ctx, t, nil)
			suspectRerun1 := testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          9100,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.KeyForObj(ctx, tfa),
				Type:        model.RerunBuildType_CulpritVerification,
				TestResult: model.RerunTestResults{
					Results: []model.RerunSingleTestResult{
						{TestFailureKey: datastore.KeyForObj(ctx, testFailure)},
					},
				},
				CulpritKey: datastore.KeyForObj(ctx, suspect1),
			})
			parentRerun1 := testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          9101,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.KeyForObj(ctx, tfa),
				Type:        model.RerunBuildType_CulpritVerification,
				TestResult: model.RerunTestResults{
					Results: []model.RerunSingleTestResult{
						{TestFailureKey: datastore.KeyForObj(ctx, testFailure)},
					},
				},
				CulpritKey: datastore.KeyForObj(ctx, suspect1),
			})
			suspect1.SuspectRerunBuild = datastore.KeyForObj(ctx, suspectRerun1)
			suspect1.ParentRerunBuild = datastore.KeyForObj(ctx, parentRerun1)
			assert.Loosely(t, datastore.Put(ctx, suspect1), should.BeNil)

			// Create second suspect.
			suspect2 := testutil.CreateSuspect(ctx, t, nil)
			suspectRerun2 := testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          9102,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.KeyForObj(ctx, tfa),
				Type:        model.RerunBuildType_CulpritVerification,
				TestResult: model.RerunTestResults{
					Results: []model.RerunSingleTestResult{
						{TestFailureKey: datastore.KeyForObj(ctx, testFailure)},
					},
				},
				CulpritKey: datastore.KeyForObj(ctx, suspect2),
			})
			parentRerun2 := testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
				ID:          9103,
				Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
				AnalysisKey: datastore.KeyForObj(ctx, tfa),
				Type:        model.RerunBuildType_CulpritVerification,
				TestResult: model.RerunTestResults{
					Results: []model.RerunSingleTestResult{
						{TestFailureKey: datastore.KeyForObj(ctx, testFailure)},
					},
				},
				CulpritKey: datastore.KeyForObj(ctx, suspect2),
			})
			suspect2.SuspectRerunBuild = datastore.KeyForObj(ctx, suspectRerun2)
			suspect2.ParentRerunBuild = datastore.KeyForObj(ctx, parentRerun2)
			assert.Loosely(t, datastore.Put(ctx, suspect2), should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()

			return multiVindicatedFixture{
				ctx:           ctx,
				tfa:           tfa,
				suspect1:      suspect1,
				suspectRerun1: suspectRerun1,
				parentRerun1:  parentRerun1,
				suspect2:      suspect2,
				parentRerun2:  parentRerun2,
			}
		}

		t.Run("first suspect rerun completes but parent still in progress", func(t *testing.T) {
			f := setup(t)
			// Complete only the first suspect's suspect rerun, leaving parent rerun in progress.
			req := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         9100,
				BotId:        "bot",
				RunSucceeded: true,
				Results: []*pb.TestResult{
					{
						TestId:      "test0",
						VariantHash: "hash0",
						IsExpected:  false,
						Status:      pb.TestResultStatus_FAIL,
					},
				},
			}

			err := Update(f.ctx, req)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(f.ctx).CatchupIndexes()

			// First suspect's rerun is complete but parent is still in progress.
			assert.Loosely(t, datastore.Get(f.ctx, f.suspectRerun1), should.BeNil)
			assert.Loosely(t, f.suspectRerun1.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_FAILED))

			// Suspect should still be under verification.
			assert.Loosely(t, datastore.Get(f.ctx, f.suspect1), should.BeNil)
			assert.Loosely(t, f.suspect1.VerificationStatus, should.Equal(model.SuspectVerificationStatus_UnderVerification))

			// Analysis should remain STARTED with SUSPECTFOUND status.
			assert.Loosely(t, datastore.Get(f.ctx, f.tfa), should.BeNil)
			assert.Loosely(t, f.tfa.Status, should.Equal(pb.AnalysisStatus_SUSPECTFOUND))
			assert.Loosely(t, f.tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_STARTED))
			assert.Loosely(t, f.tfa.VerifiedCulpritKey, should.BeNil)
		})

		t.Run("all suspects vindicated - analysis ends with SUSPECTFOUND", func(t *testing.T) {
			f := setup(t)
			// Complete both suspects' parent reruns with FAILED.
			f.parentRerun1.Status = pb.RerunStatus_RERUN_STATUS_FAILED
			assert.Loosely(t, datastore.Put(f.ctx, f.parentRerun1), should.BeNil)
			f.parentRerun2.Status = pb.RerunStatus_RERUN_STATUS_FAILED
			assert.Loosely(t, datastore.Put(f.ctx, f.parentRerun2), should.BeNil)
			datastore.GetTestable(f.ctx).CatchupIndexes()

			// Complete first suspect.
			req1 := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         9100,
				BotId:        "bot",
				RunSucceeded: true,
				Results: []*pb.TestResult{
					{
						TestId:      "test0",
						VariantHash: "hash0",
						IsExpected:  false,
						Status:      pb.TestResultStatus_FAIL,
					},
				},
			}
			err := Update(f.ctx, req1)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(f.ctx).CatchupIndexes()

			// Complete second suspect.
			req2 := &pb.UpdateTestAnalysisProgressRequest{
				Bbid:         9102,
				BotId:        "bot",
				RunSucceeded: true,
				Results: []*pb.TestResult{
					{
						TestId:      "test0",
						VariantHash: "hash0",
						IsExpected:  false,
						Status:      pb.TestResultStatus_FAIL,
					},
				},
			}
			err = Update(f.ctx, req2)
			assert.Loosely(t, err, should.BeNil)
			datastore.GetTestable(f.ctx).CatchupIndexes()

			// Both suspects should be vindicated.
			assert.Loosely(t, datastore.Get(f.ctx, f.suspect1), should.BeNil)
			assert.Loosely(t, f.suspect1.VerificationStatus, should.Equal(model.SuspectVerificationStatus_Vindicated))
			assert.Loosely(t, datastore.Get(f.ctx, f.suspect2), should.BeNil)
			assert.Loosely(t, f.suspect2.VerificationStatus, should.Equal(model.SuspectVerificationStatus_Vindicated))

			// Analysis should be ENDED with SUSPECTFOUND status since no culprit was confirmed.
			assert.Loosely(t, datastore.Get(f.ctx, f.tfa), should.BeNil)
			assert.Loosely(t, f.tfa.Status, should.Equal(pb.AnalysisStatus_SUSPECTFOUND))
			assert.Loosely(t, f.tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
			assert.Loosely(t, f.tfa.VerifiedCulpritKey, should.BeNil)
			// EndTime should be set.
			assert.That(t, f.tfa.EndTime, should.Match(time.Unix(10000, 0).UTC()))
		})
	})
}

func TestScheduleNewRerun(t *testing.T) {
	t.Parallel()
	culpritverification.RegisterTaskClass()

	setup := func(t *testing.T, withBotID bool) context.Context {
		t.Helper()
		ctx := memory.Use(context.Background())
		testutil.UpdateIndices(ctx)

		ctx = hosts.UseHosts(ctx, hosts.ModuleOptions{
			APIHost: "test-bisection-host",
		})

		cl := testclock.New(testclock.TestTimeUTC)
		cl.Set(time.Unix(10000, 0).UTC())
		ctx = clock.Set(ctx, cl)

		ctl := gomock.NewController(t)
		t.Cleanup(ctl.Finish)
		mc := buildbucket.NewMockedClient(ctx, ctl)
		ctx = mc.Ctx
		mockBuildBucket(mc, withBotID)
		return ctx
	}

	t.Run("Nth section found culprit", func(t *testing.T) {
		ctx := setup(t, false)
		ctx, skdr := tq.TestingContext(ctx, nil)
		tfa, _, rerun, nsa := setupTestAnalysisForTesting(ctx, t, 1)
		enableBisection(ctx, t, true, tfa.Project)
		// Commit 1 pass -> commit 0 is the culprit.
		rerun.LUCIBuild.GitilesCommit = &bbpb.GitilesCommit{
			Id:      "commit1",
			Host:    "chromium.googlesource.com",
			Project: "chromium/src",
			Ref:     "ref",
		}
		rerun.Status = pb.RerunStatus_RERUN_STATUS_PASSED
		assert.Loosely(t, datastore.Put(ctx, rerun), should.BeNil)
		datastore.GetTestable(ctx).CatchupIndexes()
		err := processNthSectionUpdate(ctx, rerun, tfa, &pb.UpdateTestAnalysisProgressRequest{})
		assert.Loosely(t, err, should.BeNil)
		datastore.GetTestable(ctx).CatchupIndexes()

		// Check suspect being stored.
		q := datastore.NewQuery("Suspect")
		suspects, err := datastore.RunQuery[*model.Suspect](ctx, q).AsSlice()
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(suspects), should.Equal(1))
		// Check the field individually because ShouldResembleProto does not work here.
		assert.Loosely(t, &suspects[0].GitilesCommit, should.Match(&bbpb.GitilesCommit{
			Id:      "commit0",
			Host:    "chromium.googlesource.com",
			Project: "chromium/src",
			Ref:     "refs/heads/main",
		}))
		assert.Loosely(t, suspects[0].ParentAnalysis, should.Match(datastore.KeyForObj(ctx, nsa)))
		assert.Loosely(t, suspects[0].Type, should.Equal(model.SuspectType_NthSection))
		assert.Loosely(t, suspects[0].AnalysisType, should.Equal(pb.AnalysisType_TEST_FAILURE_ANALYSIS))

		// Check nsa.
		assert.Loosely(t, datastore.Get(ctx, nsa), should.BeNil)
		assert.Loosely(t, nsa.Status, should.Equal(pb.AnalysisStatus_SUSPECTFOUND))
		assert.Loosely(t, nsa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
		assert.That(t, nsa.EndTime, should.Match(time.Unix(10000, 0).UTC()))
		assert.That(t, nsa.CulpritKey, should.Match(datastore.KeyForObj(ctx, suspects[0])))

		// Check tfa.
		assert.Loosely(t, datastore.Get(ctx, tfa), should.BeNil)
		assert.Loosely(t, tfa.Status, should.Equal(pb.AnalysisStatus_SUSPECTFOUND))
		assert.Loosely(t, tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_STARTED))

		// Culprit verification task scheduled.
		assert.Loosely(t, len(skdr.Tasks().Payloads()), should.Equal(1))
		resultsTask := skdr.Tasks().Payloads()[0].(*tpb.TestFailureCulpritVerificationTask)
		assert.Loosely(t, resultsTask, should.Match(&tpb.TestFailureCulpritVerificationTask{
			AnalysisId: tfa.ID,
			SuspectId:  suspects[0].Id,
			ParentKey:  datastore.KeyForObj(ctx, nsa).Encode(),
		}))
	})

	t.Run("Nth section not found", func(t *testing.T) {
		ctx := setup(t, false)
		tfa, _, rerun, nsa := setupTestAnalysisForTesting(ctx, t, 1)
		enableBisection(ctx, t, true, tfa.Project)
		// Commit 1 pass -> commit 0 is the culprit.
		rerun.LUCIBuild.GitilesCommit = &bbpb.GitilesCommit{
			Id:      "commit1",
			Host:    "chromium.googlesource.com",
			Project: "chromium/src",
			Ref:     "ref",
		}
		rerun.Status = pb.RerunStatus_RERUN_STATUS_TEST_SKIPPED
		assert.Loosely(t, datastore.Put(ctx, rerun), should.BeNil)
		datastore.GetTestable(ctx).CatchupIndexes()
		err := processNthSectionUpdate(ctx, rerun, tfa, &pb.UpdateTestAnalysisProgressRequest{})
		assert.Loosely(t, err, should.BeNil)
		datastore.GetTestable(ctx).CatchupIndexes()

		// Check nsa.
		assert.Loosely(t, datastore.Get(ctx, nsa), should.BeNil)
		assert.Loosely(t, nsa.Status, should.Equal(pb.AnalysisStatus_NOTFOUND))
		assert.Loosely(t, nsa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
		assert.That(t, nsa.EndTime, should.Match(time.Unix(10000, 0).UTC()))

		// Check tfa.
		assert.Loosely(t, datastore.Get(ctx, tfa), should.BeNil)
		assert.Loosely(t, tfa.Status, should.Equal(pb.AnalysisStatus_NOTFOUND))
		assert.Loosely(t, tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
		assert.That(t, tfa.EndTime, should.Match(time.Unix(10000, 0).UTC()))
	})

	t.Run("regression range conflicts", func(t *testing.T) {
		ctx := setup(t, false)
		tfa, _, rerun, nsa := setupTestAnalysisForTesting(ctx, t, 1)
		enableBisection(ctx, t, true, tfa.Project)
		// Commit 0 pass -> no culprit.
		rerun.LUCIBuild.GitilesCommit = &bbpb.GitilesCommit{
			Id:      "commit0",
			Host:    "chromium.googlesource.com",
			Project: "chromium/src",
			Ref:     "ref",
		}
		rerun.Status = pb.RerunStatus_RERUN_STATUS_PASSED
		assert.Loosely(t, datastore.Put(ctx, rerun), should.BeNil)
		datastore.GetTestable(ctx).CatchupIndexes()
		err := processNthSectionUpdate(ctx, rerun, tfa, &pb.UpdateTestAnalysisProgressRequest{})
		assert.Loosely(t, err, should.BeNil)
		datastore.GetTestable(ctx).CatchupIndexes()

		// Check nsa.
		assert.Loosely(t, datastore.Get(ctx, nsa), should.BeNil)
		assert.Loosely(t, nsa.Status, should.Equal(pb.AnalysisStatus_NOTFOUND))
		assert.Loosely(t, nsa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
		assert.That(t, nsa.EndTime, should.Match(time.Unix(10000, 0).UTC()))

		// Check tfa.
		assert.Loosely(t, datastore.Get(ctx, tfa), should.BeNil)
		assert.Loosely(t, tfa.Status, should.Equal(pb.AnalysisStatus_NOTFOUND))
		assert.Loosely(t, tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
		assert.That(t, tfa.EndTime, should.Match(time.Unix(10000, 0).UTC()))
	})

	t.Run("Nth section should schedule another run", func(t *testing.T) {
		ctx := setup(t, true)
		tfa, tfs, rerun, nsa := setupTestAnalysisForTesting(ctx, t, 1)
		enableBisection(ctx, t, true, tfa.Project)
		// Commit 1 pass -> commit 0 is the culprit.
		rerun.LUCIBuild.GitilesCommit = &bbpb.GitilesCommit{
			Id:      "commit2",
			Host:    "chromium.googlesource.com",
			Project: "chromium/src",
			Ref:     "ref",
		}
		rerun.Status = pb.RerunStatus_RERUN_STATUS_PASSED
		assert.Loosely(t, datastore.Put(ctx, rerun), should.BeNil)
		datastore.GetTestable(ctx).CatchupIndexes()
		req := &pb.UpdateTestAnalysisProgressRequest{
			BotId: "bot",
		}
		err := processNthSectionUpdate(ctx, rerun, tfa, req)
		assert.Loosely(t, err, should.BeNil)
		datastore.GetTestable(ctx).CatchupIndexes()

		// Check that a new rerun is scheduled.
		q := datastore.NewQuery("TestSingleRerun").Eq("nthsection_analysis_key", datastore.KeyForObj(ctx, nsa)).Eq("status", pb.RerunStatus_RERUN_STATUS_IN_PROGRESS)
		reruns, err := datastore.RunQuery[*model.TestSingleRerun](ctx, q).AsSlice()
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(reruns), should.Equal(1))
		assert.Loosely(t, reruns[0], should.Match(&model.TestSingleRerun{
			ID:                    reruns[0].ID,
			Type:                  model.RerunBuildType_NthSection,
			AnalysisKey:           datastore.KeyForObj(ctx, tfa),
			NthSectionAnalysisKey: datastore.KeyForObj(ctx, nsa),
			Status:                pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
			LUCIBuild: model.LUCIBuild{
				BuildID:     8765,
				Project:     "chromium",
				Bucket:      "findit",
				Builder:     "test-single-revision",
				BuildNumber: 10,
				Status:      bbpb.Status_SCHEDULED,
				GitilesCommit: &bbpb.GitilesCommit{
					Host:    "chromium.googlesource.com",
					Project: "chromium/src",
					Ref:     "refs/heads/main",
					Id:      "hash",
				},
				CreateTime: time.Unix(1000, 0),
			},
			Dimensions: &pb.Dimensions{
				Dimensions: []*pb.Dimension{
					{
						Key:   "key",
						Value: "val",
					},
				},
			},
			TestResults: model.RerunTestResults{
				Results: []model.RerunSingleTestResult{
					{
						TestFailureKey: datastore.KeyForObj(ctx, tfs[0]),
					},
				},
			},
		}))
	})
}

func setupTestAnalysisForTesting(ctx context.Context, t testing.TB, numTest int) (*model.TestFailureAnalysis, []*model.TestFailure, *model.TestSingleRerun, *model.TestNthSectionAnalysis) {
	t.Helper()
	tfa := testutil.CreateTestFailureAnalysis(ctx, t, &testutil.TestFailureAnalysisCreationOption{
		ID:             100,
		TestFailureKey: datastore.MakeKey(ctx, "TestFailure", 1000),
	})

	nsa := testutil.CreateTestNthSectionAnalysis(ctx, t, &testutil.TestNthSectionAnalysisCreationOption{
		ID:                200,
		ParentAnalysisKey: datastore.KeyForObj(ctx, tfa),
		BlameList:         testutil.CreateBlamelist(4),
	})

	// Set up test failures
	tfs := make([]*model.TestFailure, numTest)
	results := make([]model.RerunSingleTestResult, numTest)
	for i := range numTest {
		isPrimary := (i == 0)
		tfs[i] = testutil.CreateTestFailure(ctx, t, &testutil.TestFailureCreationOption{
			ID:          1000 + int64(i),
			IsPrimary:   isPrimary,
			TestID:      fmt.Sprintf("test%d", i),
			VariantHash: fmt.Sprintf("hash%d", i),
			Analysis:    tfa,
			Ref: &pb.SourceRef{
				System: &pb.SourceRef_Gitiles{
					Gitiles: &pb.GitilesRef{
						Host:    "chromium.googlesource.com",
						Project: "chromium/src",
						Ref:     "refs/heads/main",
					},
				},
			},
		})
		results[i] = model.RerunSingleTestResult{
			TestFailureKey: datastore.KeyForObj(ctx, tfs[i]),
		}
	}
	rerun := testutil.CreateTestSingleRerun(ctx, t, &testutil.TestSingleRerunCreationOption{
		ID:          8000,
		Status:      pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
		AnalysisKey: datastore.KeyForObj(ctx, tfa),
		Type:        model.RerunBuildType_NthSection,
		TestResult: model.RerunTestResults{
			Results: results,
		},
		NthSectionAnalysisKey: datastore.KeyForObj(ctx, nsa),
	})
	return tfa, tfs, rerun, nsa
}

func enableBisection(ctx context.Context, t testing.TB, enabled bool, project string) {
	t.Helper()
	projectCfg := config.CreatePlaceholderProjectConfig()
	projectCfg.TestAnalysisConfig.BisectorEnabled = enabled
	cfg := map[string]*configpb.ProjectConfig{project: projectCfg}
	assert.Loosely(t, config.SetTestProjectConfig(ctx, cfg), should.BeNil, truth.LineContext())
}

func mockBuildBucket(mc *buildbucket.MockedClient, withBotID bool) {
	bootstrapProperties := &structpb.Struct{
		Fields: map[string]*structpb.Value{
			"bs_key_1": structpb.NewStringValue("bs_val_1"),
		},
	}

	getBuildRes := &bbpb.Build{
		Builder: &bbpb.BuilderID{
			Project: "chromium",
			Bucket:  "ci",
			Builder: "linux-test",
		},
		Input: &bbpb.Build_Input{
			Properties: &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"builder_group":         structpb.NewStringValue("buildergroup1"),
					"$bootstrap/properties": structpb.NewStructValue(bootstrapProperties),
					"another_prop":          structpb.NewStringValue("another_val"),
				},
			},
		},
		Infra: &bbpb.BuildInfra{
			Swarming: &bbpb.BuildInfra_Swarming{
				TaskDimensions: []*bbpb.RequestedDimension{
					{
						Key:   "key",
						Value: "val",
					},
				},
			},
		},
	}

	scheduleBuildRes := &bbpb.Build{
		Id: 8765,
		Builder: &bbpb.BuilderID{
			Project: "chromium",
			Bucket:  "findit",
			Builder: "test-single-revision",
		},
		Number:     10,
		Status:     bbpb.Status_SCHEDULED,
		CreateTime: timestamppb.New(time.Unix(1000, 0)),
		Input: &bbpb.Build_Input{
			GitilesCommit: &bbpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Ref:     "refs/heads/main",
				Id:      "hash",
			},
		},
	}

	mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(getBuildRes, nil).AnyTimes()
	mc.BuildersClient.EXPECT().GetBuilder(gomock.Any(), gomock.Any(), gomock.Any()).Return(&bbpb.BuilderItem{
		Id: getBuildRes.Builder,
		Config: &bbpb.BuilderConfig{
			Properties: `{"builder_group":"buildergroup1","$bootstrap/properties":{"bs_key_1":"bs_val_1"},"another_prop":"another_val"}`,
		},
	}, nil).AnyTimes()
	if !withBotID {
		mc.Client.EXPECT().ScheduleBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(scheduleBuildRes, nil).AnyTimes()
	} else {
		mc.Client.EXPECT().ScheduleBuild(gomock.Any(), proto.MatcherEqual(&bbpb.ScheduleBuildRequest{
			Builder: &bbpb.BuilderID{
				Project: "chromium",
				Bucket:  "findit",
				Builder: "test-single-revision",
			},
			Dimensions: []*bbpb.RequestedDimension{
				{
					Key:   "id",
					Value: "bot",
				},
			},
			Tags: []*bbpb.StringPair{
				{
					Key:   "analyzed_build_id",
					Value: "8000",
				},
			},
			GitilesCommit: &bbpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Id:      "commit1",
				Ref:     "refs/heads/main",
			},
			Properties: &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"$bootstrap/properties": structpb.NewStructValue(bootstrapProperties),
					"analysis_id":           structpb.NewNumberValue(100),
					"bisection_host":        structpb.NewStringValue("test-bisection-host"),
					"builder_group":         structpb.NewStringValue("buildergroup1"),
					"target_builder": structpb.NewStructValue(&structpb.Struct{
						Fields: map[string]*structpb.Value{
							"builder": structpb.NewStringValue("linux-test"),
							"group":   structpb.NewStringValue("buildergroup1"),
						},
					}),
					"tests_to_run": structpb.NewListValue(&structpb.ListValue{
						Values: []*structpb.Value{
							structpb.NewStructValue(&structpb.Struct{
								Fields: map[string]*structpb.Value{
									"test_id":         structpb.NewStringValue("test0"),
									"test_name":       structpb.NewStringValue(""),
									"test_suite_name": structpb.NewStringValue(""),
									"variant_hash":    structpb.NewStringValue("hash0"),
								},
							}),
						},
					}),
				},
			},
		}), gomock.Any()).Return(scheduleBuildRes, nil).Times(1)
	}
}
