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

// Package testfailuredetection analyses recent test failures with
// the changepoint analysis from LUCI analysis, and select test failures to bisect.
package testfailuredetection

import (
	"context"
	"errors"
	"testing"
	"time"

	"cloud.google.com/go/bigquery"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/filter/txndefer"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/tq"
	"go.chromium.org/luci/server/tq/tqtesting"

	"go.chromium.org/luci/bisection/internal/config"
	"go.chromium.org/luci/bisection/internal/gitiles"
	"go.chromium.org/luci/bisection/internal/lucianalysis"
	"go.chromium.org/luci/bisection/model"
	configpb "go.chromium.org/luci/bisection/proto/config"
	pb "go.chromium.org/luci/bisection/proto/v1"
	"go.chromium.org/luci/bisection/rerun"
	tpb "go.chromium.org/luci/bisection/task/proto"
	"go.chromium.org/luci/bisection/util/datastoreutil"
)

func TestRedundancyScore(t *testing.T) {
	t.Parallel()

	t.Run("Same test variant exist", func(t *testing.T) {
		t.Run("no overlap regression range", func(t *testing.T) {
			ctx := memory.Use(context.Background())
			// Existing test failure.
			failureInDB := fakeTestFailure(102, "testID", "testvarianthash")
			failureInDB.RegressionStartPosition = 101
			failureInDB.RegressionEndPosition = 102
			assert.Loosely(t, datastore.Put(ctx, failureInDB), should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()
			// New test failure.
			failure := fakeTestFailure(101, "testID", "testvarianthash")
			failure.RegressionStartPosition = 1
			failure.RegressionEndPosition = 100

			score, err := redundancyScore(ctx, failure)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, score, should.BeZero)
		})
		t.Run("overlap regression range", func(t *testing.T) {
			ctx := memory.Use(context.Background())
			// Existing test failure.
			failureInDB := fakeTestFailure(102, "testID", "testvarianthash")
			failureInDB.RegressionStartPosition = 100
			failureInDB.RegressionEndPosition = 1000
			assert.Loosely(t, datastore.Put(ctx, failureInDB), should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()
			// New test failure.
			failure := fakeTestFailure(101, "testID", "testvarianthash")
			failure.RegressionStartPosition = 1
			failure.RegressionEndPosition = 100

			score, err := redundancyScore(ctx, failure)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, score, should.Equal(1.0))
		})
	})

	t.Run("Same test exist, same test variant not exist", func(t *testing.T) {
		t.Run("no overlap regression range", func(t *testing.T) {
			ctx := memory.Use(context.Background())
			// Existing test failure.
			failureInDB := fakeTestFailure(102, "testID", "othervarianthash")
			failureInDB.RegressionStartPosition = 101
			failureInDB.RegressionEndPosition = 102
			assert.Loosely(t, datastore.Put(ctx, failureInDB), should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()
			// New test failure.
			failure := fakeTestFailure(101, "testID", "testvarianthash")
			failure.RegressionStartPosition = 1
			failure.RegressionEndPosition = 100

			score, err := redundancyScore(ctx, failure)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, score, should.BeZero)
		})
		t.Run("overlap regression range", func(t *testing.T) {
			ctx := memory.Use(context.Background())
			// Existing test failure.
			failureInDB := fakeTestFailure(102, "testID", "othervarianthash")
			failureInDB.RegressionStartPosition = 100
			failureInDB.RegressionEndPosition = 102
			assert.Loosely(t, datastore.Put(ctx, failureInDB), should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()
			// New test failure.
			failure := fakeTestFailure(101, "testID", "testvarianthash")
			failure.RegressionStartPosition = 1
			failure.RegressionEndPosition = 100

			score, err := redundancyScore(ctx, failure)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, score, should.Equal(float64(1)/103))
		})
	})

	t.Run("No test failure with same test or test variant exists", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		// Existing test failure.
		failureInDB := fakeTestFailure(102, "othertestID", "varianthash")
		failureInDB.RegressionStartPosition = 1
		failureInDB.RegressionEndPosition = 100
		assert.Loosely(t, datastore.Put(ctx, failureInDB), should.BeNil)
		datastore.GetTestable(ctx).CatchupIndexes()
		// New test failure.
		failure := fakeTestFailure(101, "testID", "testvarianthash")
		failure.RegressionStartPosition = 1
		failure.RegressionEndPosition = 100

		score, err := redundancyScore(ctx, failure)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, score, should.BeZero)
	})
}

func TestFailureDetection(t *testing.T) {
	t.Parallel()

	t.Run("Have bisection task to send", func(t *testing.T) {
		setup := func(t *testing.T) (context.Context, *fakeLUCIAnalysisClient, func(*lucianalysis.BuilderRegressionGroup, float64)) {
			t.Helper()
			ctx, skdr := setupTestingContext(t)
			analysisClient := &fakeLUCIAnalysisClient{
				testFailuresByProject: map[string][]*lucianalysis.BuilderRegressionGroup{},
				buildInfoByProject: map[string]lucianalysis.BuildInfo{
					"chromium": {
						BuildID:         1,
						StartCommitHash: "startCommitHash",
						EndCommitHash:   "endCommitHash",
					},
				},
				failureByProject: map[string]map[lucianalysis.TestVerdictKey]*lucianalysis.TestFailure{
					"chromium": {
						// Failure info for primary test variant (testID, varianthash3)
						{TestID: "testID", VariantHash: "varianthash3", RefHash: "testRefHash"}: {
							TestID:              bqString("testID"),
							VariantHash:         bqString("varianthash3"),
							SummaryHTML:         bqString("<p>Test failed</p>"),
							FailureKind:         bqString("ORDINARY"),
							PrimaryErrorMessage: bqString("assertion failed: expected true"),
							FirstErrorTrace:     bqString("at test.go:42\nat main.go:10"),
						},
					},
				},
			}
			task := &tpb.TestFailureDetectionTask{
				Project: "chromium",
			}
			verify := func(selectedGroup *lucianalysis.BuilderRegressionGroup, redundancyScore float64) {
				t.Helper()
				err := Run(ctx, analysisClient, task)
				assert.Loosely(t, err, should.BeNil)
				datastore.GetTestable(ctx).CatchupIndexes()
				assert.Loosely(t, len(skdr.Tasks().Payloads()), should.Equal(1))
				resultsTask := skdr.Tasks().Payloads()[0].(*tpb.TestFailureBisectionTask)
				analysisID := resultsTask.AnalysisId
				// Verify TestFailures are saved.
				var primaryFailureKey *datastore.Key
				for i, tv := range selectedGroup.TestVariants {
					testFailureDB, err := datastoreutil.GetTestFailures(ctx, "chromium", tv.TestID.String(), selectedGroup.RefHash.String(), tv.VariantHash.String())
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, testFailureDB, should.HaveLength(1))
					if i == 0 {
						primaryFailureKey = datastore.KeyForObj(ctx, testFailureDB[0])
						assert.Loosely(t, testFailureDB[0].IsPrimary, should.Equal(true))
						assert.Loosely(t, testFailureDB[0].RedundancyScore, should.Equal(redundancyScore))
						// Verify failure info is populated for the primary test variant.
						assert.Loosely(t, testFailureDB[0].SummaryHTML, should.Equal("<p>Test failed</p>"))
						assert.Loosely(t, testFailureDB[0].FailureKind, should.Equal("ORDINARY"))
						assert.Loosely(t, testFailureDB[0].PrimaryErrorMessage, should.Equal("assertion failed: expected true"))
						assert.Loosely(t, testFailureDB[0].FirstErrorTrace, should.Equal("at test.go:42\nat main.go:10"))
					} else {
						assert.Loosely(t, testFailureDB[0].IsPrimary, should.Equal(false))
					}
					assert.Loosely(t, testFailureDB[0].RegressionStartPosition, should.Equal(selectedGroup.RegressionStartPosition.Int64))
					assert.Loosely(t, testFailureDB[0].RegressionEndPosition, should.Equal(selectedGroup.RegressionEndPosition.Int64))
					assert.Loosely(t, testFailureDB[0].AnalysisKey, should.Match(datastore.NewKey(ctx, "TestFailureAnalysis", "", analysisID, nil)))
				}
				// Verify TestFailureAnalysis is saved.
				analysis, err := datastoreutil.GetTestFailureAnalysis(ctx, resultsTask.AnalysisId)
				assert.Loosely(t, err, should.BeNil)
				expected := &model.TestFailureAnalysis{
					ID:               resultsTask.AnalysisId,
					Project:          "chromium",
					Bucket:           "bucket",
					Builder:          "builder",
					TestFailure:      primaryFailureKey,
					CreateTime:       clock.Now(ctx),
					Status:           pb.AnalysisStatus_CREATED,
					Priority:         rerun.PriorityTestFailure,
					StartCommitHash:  "startCommitHash",
					EndCommitHash:    "endCommitHash",
					FailedBuildID:    1,
					SheriffRotations: []string{"chromium"},
				}
				assert.Loosely(t, analysis, should.Match(expected))
			}
			return ctx, analysisClient, verify
		}

		t.Run("send the most recent test failure", func(t *testing.T) {
			ctx, analysisClient, verify := setup(t)
			selectedGroup := fakeBuilderRegressionGroup("testID", "varianthash3", 200, 201, time.Unix(3600*24*100, 0))
			analysisClient.testFailuresByProject["chromium"] = []*lucianalysis.BuilderRegressionGroup{
				fakeBuilderRegressionGroup("testID", "varianthash", 100, 101, time.Unix(3600*24*99, 0)),
				selectedGroup,
				fakeBuilderRegressionGroup("testID", "varianthash2", 99, 101, time.Unix(3600*24*99, 0)),
			}
			// Existing test failure.
			failureInDB := fakeTestFailure(101, "testID", "varianthash4")
			failureInDB.Project = "chromium"
			failureInDB.RegressionStartPosition = 201
			failureInDB.RegressionEndPosition = 202
			assert.Loosely(t, datastore.Put(ctx, failureInDB), should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()

			verify(selectedGroup, 0.25)
		})

		t.Run("send the least redundant test failure when recency is the same", func(t *testing.T) {
			ctx, analysisClient, verify := setup(t)
			selectedGroup := fakeBuilderRegressionGroup("testID", "varianthash3", 200, 201, time.Unix(3600*24*100, 0))
			analysisClient.testFailuresByProject["chromium"] = []*lucianalysis.BuilderRegressionGroup{
				fakeBuilderRegressionGroup("testID", "varianthash", 100, 101, time.Unix(3600*24*100, 0)),
				selectedGroup,
				fakeBuilderRegressionGroup("testID", "varianthash2", 99, 101, time.Unix(3600*24*100, 0)),
			}
			// Existing test failure.
			failureInDB := fakeTestFailure(101, "testID", "varianthash4")
			failureInDB.Project = "chromium"
			failureInDB.RegressionStartPosition = 99
			failureInDB.RegressionEndPosition = 101
			assert.Loosely(t, datastore.Put(ctx, failureInDB), should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()

			verify(selectedGroup, 0)
		})
	})

	t.Run("No bisection task to send", func(t *testing.T) {
		setup := func(t *testing.T) (context.Context, *tqtesting.Scheduler, *fakeLUCIAnalysisClient, *tpb.TestFailureDetectionTask) {
			t.Helper()
			ctx, skdr := setupTestingContext(t)
			analysisClient := &fakeLUCIAnalysisClient{
				testFailuresByProject: map[string][]*lucianalysis.BuilderRegressionGroup{},
				buildInfoByProject: map[string]lucianalysis.BuildInfo{
					"chromium": {
						BuildID:         1,
						StartCommitHash: "startCommitHash",
						EndCommitHash:   "endCommitHash",
					},
				},
			}
			task := &tpb.TestFailureDetectionTask{
				Project: "chromium",
			}
			return ctx, skdr, analysisClient, task
		}

		t.Run("no builder regression group", func(t *testing.T) {
			ctx, skdr, analysisClient, task := setup(t)
			err := Run(ctx, analysisClient, task)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, len(skdr.Tasks().Payloads()), should.BeZero)
		})

		t.Run("all groups are redundant", func(t *testing.T) {
			ctx, skdr, analysisClient, task := setup(t)
			analysisClient.testFailuresByProject["chromium"] = []*lucianalysis.BuilderRegressionGroup{
				fakeBuilderRegressionGroup("testID", "varianthash", 99, 100, time.Unix(0, 0)),
			}
			// Existing test failure.
			failureInDB := fakeTestFailure(101, "testID", "varianthash")
			failureInDB.Project = "chromium"
			failureInDB.RegressionStartPosition = 100
			failureInDB.RegressionEndPosition = 102
			assert.Loosely(t, datastore.Put(ctx, failureInDB), should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()

			err := Run(ctx, analysisClient, task)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, len(skdr.Tasks().Payloads()), should.BeZero)
		})

		t.Run("skips groups with unallowed gitiles host, project, or ref", func(t *testing.T) {
			t.Parallel()
			ctx, skdr, analysisClient, task := setup(t)

			badRefGroup := fakeBuilderRegressionGroup("testIDBadRef", "v1", 99, 100, time.Unix(3600*24*100, 0))
			badRefGroup.Ref.Gitiles.Ref = bqString("refs/changes/45/12345/1")

			badHostGroup := fakeBuilderRegressionGroup("testIDBadHost", "v2", 99, 100, time.Unix(3600*24*100, 0))
			badHostGroup.Ref.Gitiles.Host = bqString("attacker.example.com")

			badProjectGroup := fakeBuilderRegressionGroup("testIDBadProj", "v3", 99, 100, time.Unix(3600*24*100, 0))
			badProjectGroup.Ref.Gitiles.Project = bqString("unallowed/repo")

			nilRefGroup := fakeBuilderRegressionGroup("testIDNilRef", "v5", 99, 100, time.Unix(3600*24*100, 0))
			nilRefGroup.Ref = nil

			nilGitilesGroup := fakeBuilderRegressionGroup("testIDNilGitiles", "v6", 99, 100, time.Unix(3600*24*100, 0))
			nilGitilesGroup.Ref = &lucianalysis.Ref{}

			nullFieldGroup := fakeBuilderRegressionGroup("testIDNullField", "v7", 99, 100, time.Unix(3600*24*100, 0))
			nullFieldGroup.Ref.Gitiles.Ref = bigquery.NullString{Valid: false}

			analysisClient.testFailuresByProject["chromium"] = []*lucianalysis.BuilderRegressionGroup{
				badRefGroup,
				badHostGroup,
				badProjectGroup,
				nilRefGroup,
				nilGitilesGroup,
				nullFieldGroup,
			}

			err := Run(ctx, analysisClient, task)
			assert.NoErr(t, err)
			assert.That(t, len(skdr.Tasks().Payloads()), should.Equal(0))

			validGroup := fakeBuilderRegressionGroup("testIDValid", "v4", 99, 100, time.Unix(3600*24*99, 0))
			analysisClient.testFailuresByProject["chromium"] = []*lucianalysis.BuilderRegressionGroup{
				badRefGroup,
				validGroup,
			}
			err = Run(ctx, analysisClient, task)
			assert.NoErr(t, err)
			assert.That(t, len(skdr.Tasks().Payloads()), should.Equal(1))
		})

		t.Run("rejects malformed commit hashes from build info", func(t *testing.T) {
			t.Parallel()
			ctx, skdr, analysisClient, task := setup(t)
			analysisClient.testFailuresByProject["chromium"] = []*lucianalysis.BuilderRegressionGroup{
				fakeBuilderRegressionGroup("testIDBadCommit", "v1", 99, 100, time.Unix(3600*24*100, 0)),
			}
			analysisClient.buildInfoByProject["chromium"] = lucianalysis.BuildInfo{
				BuildID:         123,
				StartCommitHash: "validstart",
				EndCommitHash:   "bad..commit",
			}

			err := Run(ctx, analysisClient, task)
			assert.ErrIsLike(t, err, "invalid end commit hash")
			assert.That(t, len(skdr.Tasks().Payloads()), should.Equal(0))
		})

		t.Run("rejects commit not reachable from ref", func(t *testing.T) {
			t.Parallel()
			const tipOID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			ctx, skdr, analysisClient, task := setup(t)
			ctx = gitiles.MockedGitilesClientContext(ctx, map[string]string{
				"https://chromium.googlesource.com/chromium/src/+refs/heads/main":               tipOID + " refs/heads/main\n",
				"https://chromium.googlesource.com/chromium/src/+log/" + tipOID + "..start123":  ")]}'\n{\"log\":[]}",
				"https://chromium.googlesource.com/chromium/src/+log/" + tipOID + "..badstart":  ")]}'\n{\"log\":[{\"commit\":\"badstart\"}]}",
				"https://chromium.googlesource.com/chromium/src/+log/" + tipOID + "..unmerged1": ")]}'\n{\"log\":[{\"commit\":\"unmerged1\"}]}",
			})
			analysisClient.testFailuresByProject["chromium"] = []*lucianalysis.BuilderRegressionGroup{
				fakeBuilderRegressionGroup("testIDUnmergedEnd", "v1", 99, 100, time.Unix(3600*24*100, 0)),
			}
			analysisClient.buildInfoByProject["chromium"] = lucianalysis.BuildInfo{
				BuildID:         123,
				StartCommitHash: "start123",
				EndCommitHash:   "unmerged1",
			}

			err := Run(ctx, analysisClient, task)
			assert.ErrIsLike(t, err, "verify end commit in ref")
			assert.ErrIsLike(t, err, "not reachable from ref")
			assert.That(t, len(skdr.Tasks().Payloads()), should.Equal(0))

			analysisClient.testFailuresByProject["chromium"] = []*lucianalysis.BuilderRegressionGroup{
				fakeBuilderRegressionGroup("testIDUnmergedStart", "v1", 99, 100, time.Unix(3600*24*100, 0)),
			}
			analysisClient.buildInfoByProject["chromium"] = lucianalysis.BuildInfo{
				BuildID:         124,
				StartCommitHash: "badstart",
				EndCommitHash:   "unmerged1",
			}
			err = Run(ctx, analysisClient, task)
			assert.ErrIsLike(t, err, "verify start commit in ref")
			assert.ErrIsLike(t, err, "not reachable from ref")
			assert.That(t, len(skdr.Tasks().Payloads()), should.Equal(0))
		})

		t.Run("transient gitiles error does not save insufficient data", func(t *testing.T) {
			ctx, skdr, analysisClient, task := setup(t)
			tc := clock.Get(ctx).(testclock.TestClock)
			tc.SetTimerCallback(func(d time.Duration, _ clock.Timer) {
				tc.Add(d)
			})
			transientCtx := context.WithValue(ctx, gitiles.MockedGitilesClientKey, &gitiles.MockedGitilesClient{
				Errors: map[string]error{
					"https://chromium.googlesource.com/chromium/src/+refs/heads/main": transient.Tag.Apply(errors.New("Bad response code: 503")),
				},
			})
			analysisClient.testFailuresByProject["chromium"] = []*lucianalysis.BuilderRegressionGroup{
				fakeBuilderRegressionGroup("testIDTransientGitiles", "v1", 99, 100, time.Unix(3600*24*100, 0)),
			}

			err := Run(transientCtx, analysisClient, task)
			assert.ErrIsLike(t, err, "verify start commit in ref")
			assert.That(t, transient.Tag.In(err), should.BeTrue)
			assert.That(t, len(skdr.Tasks().Payloads()), should.Equal(0))

			analyses, err := datastore.RunQuery[*model.TestFailureAnalysis](ctx, datastore.NewQuery("TestFailureAnalysis")).AsSlice()
			assert.NoErr(t, err)
			assert.That(t, len(analyses), should.Equal(0))
			tfs, err := datastore.RunQuery[*model.TestFailure](ctx, datastore.NewQuery("TestFailure")).AsSlice()
			assert.NoErr(t, err)
			assert.That(t, len(tfs), should.Equal(0))

			// A subsequent retry once Gitiles recovers should process the regression.
			assert.NoErr(t, Run(ctx, analysisClient, task))
			analyses, err = datastore.RunQuery[*model.TestFailureAnalysis](ctx, datastore.NewQuery("TestFailureAnalysis")).AsSlice()
			assert.NoErr(t, err)
			assert.That(t, len(analyses), should.Equal(1))
			assert.That(t, analyses[0].Status, should.Equal(pb.AnalysisStatus_CREATED))
			assert.That(t, len(skdr.Tasks().Payloads()), should.Equal(1))
		})

		t.Run("insufficient data", func(t *testing.T) {
			ctx, skdr, analysisClient, task := setup(t)
			analysisClient.testFailuresByProject["chromium"] = []*lucianalysis.BuilderRegressionGroup{
				fakeBuilderRegressionGroup(insufficientDataTestID, "varianthash", 99, 100, time.Unix(1689343797, 0)),
			}

			err := Run(ctx, analysisClient, task)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, len(skdr.Tasks().Payloads()), should.BeZero)
			// Check test analysis is saved.
			q := datastore.NewQuery("TestFailureAnalysis")
			analyses, err := datastore.RunQuery[*model.TestFailureAnalysis](ctx, q).AsSlice()
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, len(analyses), should.Equal(1))

			q = datastore.NewQuery("TestFailure").Eq("test_id", insufficientDataTestID)
			tfs, err := datastore.RunQuery[*model.TestFailure](ctx, q).AsSlice()
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, len(tfs), should.Equal(1))

			assert.Loosely(t, analyses[0], should.Match(&model.TestFailureAnalysis{
				ID:               analyses[0].ID,
				Project:          "chromium",
				CreateTime:       time.Unix(10000, 0).UTC(),
				Status:           pb.AnalysisStatus_INSUFFICENTDATA,
				RunStatus:        pb.AnalysisRunStatus_ENDED,
				EndTime:          time.Unix(10000, 0).UTC(),
				TestFailure:      datastore.KeyForObj(ctx, tfs[0]),
				SheriffRotations: []string{"chromium"},
			}))

			assert.Loosely(t, tfs[0], should.Match(&model.TestFailure{
				ID:          tfs[0].ID,
				Project:     "chromium",
				TestID:      insufficientDataTestID,
				VariantHash: "varianthash",
				Variant: &pb.Variant{
					Def: map[string]string{
						"builder": "testbuilder",
					},
				},
				RefHash: "testRefHash",
				Bucket:  "bucket",
				Builder: "builder",
				Ref: &pb.SourceRef{
					System: &pb.SourceRef_Gitiles{
						Gitiles: &pb.GitilesRef{
							Host:    "chromium.googlesource.com",
							Project: "chromium/src",
							Ref:     "refs/heads/main",
						},
					},
				},
				IsPrimary:               true,
				AnalysisKey:             datastore.KeyForObj(ctx, analyses[0]),
				RegressionStartPosition: 99,
				RegressionEndPosition:   100,
				EndPositionFailureRate:  1,
				StartHour:               time.Unix(1689343797, 0).UTC(),
				EndHour:                 time.Unix(1689343798, 0).UTC(),
				// Failure message fields - empty because no failure data is set up for this test ID
				SummaryHTML:         "",
				FailureKind:         "",
				PrimaryErrorMessage: "",
				FirstErrorTrace:     "",
			}))
		})
	})
}

const insufficientDataTestID = "insufficientDataTestID"

type fakeLUCIAnalysisClient struct {
	testFailuresByProject map[string][]*lucianalysis.BuilderRegressionGroup
	buildInfoByProject    map[string]lucianalysis.BuildInfo
	failureByProject      map[string]map[lucianalysis.TestVerdictKey]*lucianalysis.TestFailure
}

func (f *fakeLUCIAnalysisClient) ReadTestFailures(ctx context.Context, task *tpb.TestFailureDetectionTask, filter *configpb.FailureIngestionFilter) ([]*lucianalysis.BuilderRegressionGroup, error) {
	return f.testFailuresByProject[task.Project], nil
}

func (f *fakeLUCIAnalysisClient) ReadFailure(ctx context.Context, project string, keys []lucianalysis.TestVerdictKey) (map[lucianalysis.TestVerdictKey]*lucianalysis.TestFailure, error) {
	if f.failureByProject == nil {
		return map[lucianalysis.TestVerdictKey]*lucianalysis.TestFailure{}, nil
	}
	projectFailures := f.failureByProject[project]
	if projectFailures == nil {
		return map[lucianalysis.TestVerdictKey]*lucianalysis.TestFailure{}, nil
	}
	result := map[lucianalysis.TestVerdictKey]*lucianalysis.TestFailure{}
	for _, key := range keys {
		if failure, ok := projectFailures[key]; ok {
			result[key] = failure
		}
	}
	return result, nil
}

func (f *fakeLUCIAnalysisClient) ReadBuildInfo(ctx context.Context, tf *model.TestFailure) (lucianalysis.BuildInfo, error) {
	if tf.TestID == insufficientDataTestID {
		return lucianalysis.BuildInfo{}, errors.New("Insufficient data")
	}
	return f.buildInfoByProject[tf.Project], nil
}

func fakeBuilderRegressionGroup(primaryTestID, primaryVariantHash string, start, end int64, startHour time.Time) *lucianalysis.BuilderRegressionGroup {
	return &lucianalysis.BuilderRegressionGroup{
		Bucket:  bqString("bucket"),
		Builder: bqString("builder"),
		RefHash: bqString("testRefHash"),
		Ref: &lucianalysis.Ref{
			Gitiles: &lucianalysis.Gitiles{
				Host:    bqString("chromium.googlesource.com"),
				Project: bqString("chromium/src"),
				Ref:     bqString("refs/heads/main"),
			},
		},
		RegressionStartPosition: bigquery.NullInt64{Int64: start, Valid: true},
		RegressionEndPosition:   bigquery.NullInt64{Int64: end, Valid: true},
		TestVariants: []*lucianalysis.TestVariant{
			{TestID: bqString(primaryTestID), VariantHash: bqString(primaryVariantHash), Variant: bigquery.NullJSON{JSONVal: `{"builder":"testbuilder"}`, Valid: true}, StartPositionUnexpectedResultRate: 0, EndPositionUnexpectedResultRate: 1},
			{TestID: bqString(primaryTestID + "1"), VariantHash: bqString(primaryVariantHash), Variant: bigquery.NullJSON{JSONVal: `{"builder":"testbuilder"}`, Valid: true}, StartPositionUnexpectedResultRate: 0, EndPositionUnexpectedResultRate: 1},
			{TestID: bqString(primaryTestID + "2"), VariantHash: bqString(primaryVariantHash), Variant: bigquery.NullJSON{JSONVal: `{"builder":"testbuilder"}`, Valid: true}, StartPositionUnexpectedResultRate: 0, EndPositionUnexpectedResultRate: 1},
		},
		StartHour: bigquery.NullTimestamp{Timestamp: startHour, Valid: true},
		EndHour:   bigquery.NullTimestamp{Timestamp: time.Unix(1689343798, 0), Valid: true},
		SheriffRotations: []bigquery.NullString{
			{
				StringVal: "chromium",
				Valid:     true,
			},
		},
	}
}

func bqString(value string) bigquery.NullString {
	return bigquery.NullString{StringVal: value, Valid: true}
}

func fakeTestFailure(ID int64, testID, variantHash string) *model.TestFailure {
	return &model.TestFailure{
		ID:                       ID,
		Project:                  "testProject",
		TestID:                   testID,
		VariantHash:              variantHash,
		RefHash:                  "testRefHash",
		Bucket:                   "bucket",
		Builder:                  "builder",
		RegressionStartPosition:  0,
		RegressionEndPosition:    0,
		StartPositionFailureRate: 0,
		EndPositionFailureRate:   1,
		IsPrimary:                false,
		IsDiverged:               false,
		RedundancyScore:          0,
		StartHour:                time.Unix(1689343797, 0).UTC(),
		EndHour:                  time.Unix(1689343798, 0).UTC(),
	}
}

func setupTestingContext(t testing.TB) (context.Context, *tqtesting.Scheduler) {
	t.Helper()
	ctx := memory.Use(context.Background())
	cl := testclock.New(testclock.TestTimeUTC)
	cl.Set(time.Unix(10000, 0).UTC())
	ctx = clock.Set(ctx, cl)
	projectCfg := config.CreatePlaceholderProjectConfig()
	projectCfg.TestAnalysisConfig.DetectorEnabled = true

	projectCfg.TestAnalysisConfig.FailureIngestionFilter = &configpb.FailureIngestionFilter{
		ExcludedBuckets: []string{"try", "findit", "reviver"},
	}
	cfg := map[string]*configpb.ProjectConfig{"chromium": projectCfg}
	assert.Loosely(t, config.SetTestProjectConfig(ctx, cfg), should.BeNil, truth.LineContext())
	datastore.GetTestable(ctx).Consistent(true)
	ctx = gitiles.MockedGitilesClientContext(ctx, gitiles.MockBranchAncestry(
		"https://chromium.googlesource.com/chromium/src",
		"refs/heads/main",
		"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"startCommitHash",
		"endCommitHash",
	))
	return tq.TestingContext(txndefer.FilterRDS(ctx), nil)
}
