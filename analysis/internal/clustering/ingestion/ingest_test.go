// Copyright 2022 The LUCI Authors.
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

package ingestion

import (
	"encoding/hex"
	"fmt"
	"sort"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"
	"go.chromium.org/luci/server/caching"

	"go.chromium.org/luci/analysis/internal/analysis"
	"go.chromium.org/luci/analysis/internal/analysis/clusteredfailures"
	"go.chromium.org/luci/analysis/internal/clustering"
	"go.chromium.org/luci/analysis/internal/clustering/algorithms"
	"go.chromium.org/luci/analysis/internal/clustering/algorithms/failurereason"
	"go.chromium.org/luci/analysis/internal/clustering/algorithms/rulesalgorithm"
	"go.chromium.org/luci/analysis/internal/clustering/algorithms/testname"
	"go.chromium.org/luci/analysis/internal/clustering/chunkstore"
	clusteringpb "go.chromium.org/luci/analysis/internal/clustering/proto"
	"go.chromium.org/luci/analysis/internal/clustering/rules"
	"go.chromium.org/luci/analysis/internal/config"
	"go.chromium.org/luci/analysis/internal/config/compiledcfg"
	"go.chromium.org/luci/analysis/internal/testutil"
	"go.chromium.org/luci/analysis/pbutil"
	bqpb "go.chromium.org/luci/analysis/proto/bq"
	configpb "go.chromium.org/luci/analysis/proto/config"
	pb "go.chromium.org/luci/analysis/proto/v1"
)

func TestIngest(t *testing.T) {
	type testEnv struct {
		opts          *Options
		ruleOnReason  *rules.Entry
		ruleOnTestID  *rules.Entry
		cfg           *compiledcfg.ProjectConfig
		testIngestion func(t *testing.T, input []TestVerdict, expectedCFs []*bqpb.ClusteredFailureRow)
		chunkCount    func() int
	}
	setup := func(t *testing.T) *testEnv {
		t.Helper()
		ctx := testutil.IntegrationTestContext(t)
		ctx = caching.WithEmptyProcessCache(ctx) // For rules cache.
		ctx = memory.Use(ctx)                    // For project config in datastore.

		chunkStore := chunkstore.NewFakeClient()
		clusteredFailures := clusteredfailures.NewFakeClient()
		analysis := analysis.NewClusteringHandler(clusteredFailures)
		ingestor := New(chunkStore, analysis)

		opts := Options{
			TaskIndex:     1,
			Project:       "chromium",
			PartitionTime: time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC),
			Realm:         "chromium:ci",
			InvocationID:  "build-123456790123456",
			PresubmitRun: &PresubmitRun{
				ID:     &pb.PresubmitRunId{System: "luci-cv", Id: "cq-run-123"},
				Owner:  "automation",
				Mode:   pb.PresubmitRunMode_FULL_RUN,
				Status: pb.PresubmitRunStatus_PRESUBMIT_RUN_STATUS_FAILED,
			},
			BuildStatus:            pb.BuildStatus_BUILD_STATUS_FAILURE,
			BuildCritical:          true,
			BuildGardenerRotations: []string{"gardener-rotation1", "gardener-rotation2"},
		}
		testIngestion := func(t *testing.T, input []TestVerdict, expectedCFs []*bqpb.ClusteredFailureRow) {
			t.Helper()
			err := ingestor.Ingest(ctx, opts, input)
			assert.Loosely(t, err, should.BeNil)

			insertions := clusteredFailures.Insertions
			assert.Loosely(t, len(insertions), should.Equal(len(expectedCFs)))

			// Sort both actuals and expectations by key so that we compare corresponding rows.
			sortClusteredFailures(insertions)
			sortClusteredFailures(expectedCFs)
			for i, exp := range expectedCFs {
				actual := insertions[i]
				assert.Loosely(t, actual, should.NotBeNil)

				// Chunk ID and index is assigned by ingestion.
				copyExp := proto.Clone(exp).(*bqpb.ClusteredFailureRow)
				assert.Loosely(t, actual.ChunkId, should.NotBeEmpty)
				assert.Loosely(t, actual.ChunkIndex, should.BeGreaterThanOrEqual(1))
				copyExp.ChunkId = actual.ChunkId
				copyExp.ChunkIndex = actual.ChunkIndex

				// LastUpdated time is assigned by Spanner.
				assert.Loosely(t, actual.LastUpdated, should.NotBeZero)
				copyExp.LastUpdated = actual.LastUpdated

				assert.Loosely(t, actual, should.Match(copyExp))
			}
		}

		// These rules are used to match failures in this test.
		ruleOnReason := rules.NewRule(100).WithProject(opts.Project).WithRuleDefinition(`reason LIKE "Failure reason%"`).Build()
		ruleOnTestID := rules.NewRule(101).WithProject(opts.Project).WithRuleDefinition(`test LIKE "%NeedleTest%"`).Build()
		err := rules.SetForTesting(ctx, t, []*rules.Entry{
			ruleOnReason,
			ruleOnTestID,
		})
		assert.Loosely(t, err, should.BeNil)

		// Setup clustering configuration
		projectCfg := &configpb.ProjectConfig{
			Clustering:  algorithms.TestClusteringConfig(),
			LastUpdated: timestamppb.New(time.Date(2020, time.January, 5, 0, 0, 0, 1, time.UTC)),
		}
		projectCfgs := map[string]*configpb.ProjectConfig{
			"chromium": projectCfg,
		}
		assert.Loosely(t, config.SetTestProjectConfig(ctx, projectCfgs), should.BeNil)

		cfg, err := compiledcfg.NewConfig(projectCfg)
		assert.Loosely(t, err, should.BeNil)

		return &testEnv{
			opts:          &opts,
			ruleOnReason:  ruleOnReason,
			ruleOnTestID:  ruleOnTestID,
			cfg:           cfg,
			testIngestion: testIngestion,
			chunkCount:    func() int { return len(chunkStore.Contents) },
		}
	}

	t.Run(`Ingest one failure`, func(t *testing.T) {
		const uniqifier = 1
		const testRunCount = 1
		const resultsPerTestRun = 1
		const testRunNum = 0
		const resultNum = 0

		type oneFailureEnv struct {
			*testEnv
			tv          TestVerdict
			tvs         []TestVerdict
			regexpCF    *bqpb.ClusteredFailureRow
			testnameCF  *bqpb.ClusteredFailureRow
			ruleCF      *bqpb.ClusteredFailureRow
			expectedCFs []*bqpb.ClusteredFailureRow
		}
		setupOneFailure := func(t *testing.T) *oneFailureEnv {
			t.Helper()
			env := setup(t)
			tv := newTestVerdict(uniqifier, testRunCount, resultsPerTestRun, nil)
			tvs := []TestVerdict{tv}

			// Expect the test result to be clustered by both reason and test name.
			regexpCF := expectedClusteredFailure(uniqifier, testRunCount, testRunNum, resultsPerTestRun, resultNum)
			setRegexpClustered(env.cfg, regexpCF)
			testnameCF := expectedClusteredFailure(uniqifier, testRunCount, testRunNum, resultsPerTestRun, resultNum)
			setTestNameClustered(env.cfg, testnameCF)
			ruleCF := expectedClusteredFailure(uniqifier, testRunCount, testRunNum, resultsPerTestRun, resultNum)
			setRuleClustered(ruleCF, env.ruleOnReason)
			expectedCFs := []*bqpb.ClusteredFailureRow{regexpCF, testnameCF, ruleCF}

			return &oneFailureEnv{
				testEnv:     env,
				tv:          tv,
				tvs:         tvs,
				regexpCF:    regexpCF,
				testnameCF:  testnameCF,
				ruleCF:      ruleCF,
				expectedCFs: expectedCFs,
			}
		}

		t.Run(`Unexpected failure`, func(t *testing.T) {
			e := setupOneFailure(t)
			e.tv.Verdict.Results[0].Result.Status = rdbpb.TestStatus_FAIL
			e.tv.Verdict.Results[0].Result.Expected = false

			e.testIngestion(t, e.tvs, e.expectedCFs)
			assert.Loosely(t, e.chunkCount(), should.Equal(1))
		})
		t.Run(`Expected failure`, func(t *testing.T) {
			e := setupOneFailure(t)
			e.tv.Verdict.Results[0].Result.Status = rdbpb.TestStatus_FAIL
			e.tv.Verdict.Results[0].Result.Expected = true

			// Expect no test results ingested for an expected
			// failure.
			e.expectedCFs = nil

			e.testIngestion(t, e.tvs, e.expectedCFs)
			assert.Loosely(t, e.chunkCount(), should.BeZero)
		})
		t.Run(`Unexpected pass`, func(t *testing.T) {
			e := setupOneFailure(t)
			e.tv.Verdict.Results[0].Result.Status = rdbpb.TestStatus_PASS
			e.tv.Verdict.Results[0].Result.Expected = false

			// Expect no test results ingested for a passed test
			// (even if unexpected).
			e.expectedCFs = nil
			e.testIngestion(t, e.tvs, e.expectedCFs)
			assert.Loosely(t, e.chunkCount(), should.BeZero)
		})
		t.Run(`Unexpected skip`, func(t *testing.T) {
			e := setupOneFailure(t)
			e.tv.Verdict.Results[0].Result.Status = rdbpb.TestStatus_SKIP
			e.tv.Verdict.Results[0].Result.Expected = false

			// Expect no test results ingested for a skipped test
			// (even if unexpected).
			e.expectedCFs = nil

			e.testIngestion(t, e.tvs, e.expectedCFs)
			assert.Loosely(t, e.chunkCount(), should.BeZero)
		})
		t.Run(`Failure with no tags`, func(t *testing.T) {
			e := setupOneFailure(t)
			// Tests are allowed to have no tags.
			e.tv.Verdict.Results[0].Result.Tags = nil

			for _, cf := range e.expectedCFs {
				cf.Tags = nil
				cf.BugTrackingComponent = nil
			}

			e.testIngestion(t, e.tvs, e.expectedCFs)
			assert.Loosely(t, e.chunkCount(), should.Equal(1))
		})
		t.Run(`Failure without variant`, func(t *testing.T) {
			e := setupOneFailure(t)
			// Tests are allowed to have no variant.
			e.tv.Verdict.Variant = nil
			e.tv.Verdict.Results[0].Result.Variant = nil

			for _, cf := range e.expectedCFs {
				cf.Variant = nil
				cf.TestIdStructured.ModuleVariant = `{}`
				cf.TestIdStructured.ModuleVariantHash = pbutil.VariantHash(pbutil.Variant()) // hash of the empty variant.
			}

			e.testIngestion(t, e.tvs, e.expectedCFs)
			assert.Loosely(t, e.chunkCount(), should.Equal(1))
		})
		t.Run(`Failure without failure reason`, func(t *testing.T) {
			e := setupOneFailure(t)
			// Failures may not have a failure reason.
			e.tv.Verdict.Results[0].Result.FailureReason = nil
			e.testnameCF.FailureReason = nil

			// As the test result does not match any rules, the
			// test result is included in the suggested cluster
			// with high priority.
			e.testnameCF.IsIncludedWithHighPriority = true
			e.expectedCFs = []*bqpb.ClusteredFailureRow{e.testnameCF}

			e.testIngestion(t, e.tvs, e.expectedCFs)
			assert.Loosely(t, e.chunkCount(), should.Equal(1))
		})
		t.Run(`Failure without presubmit run`, func(t *testing.T) {
			e := setupOneFailure(t)
			e.opts.PresubmitRun = nil
			for _, cf := range e.expectedCFs {
				cf.PresubmitRunId = nil
				cf.PresubmitRunMode = ""
				cf.PresubmitRunOwner = ""
				cf.PresubmitRunStatus = ""
				cf.BuildCritical = false
			}

			e.testIngestion(t, e.tvs, e.expectedCFs)
			assert.Loosely(t, e.chunkCount(), should.Equal(1))
		})
		t.Run(`Failure with multiple exoneration`, func(t *testing.T) {
			e := setupOneFailure(t)
			e.tv.Verdict.Exonerations = []*rdbpb.TestExoneration{
				{
					Name:            fmt.Sprintf("invocations/testrun-mytestrun/tests/test-name-%v/exonerations/exon-1", uniqifier),
					TestId:          e.tv.Verdict.TestId,
					Variant:         proto.Clone(e.tv.Verdict.Variant).(*rdbpb.Variant),
					VariantHash:     "hash",
					ExonerationId:   "exon-1",
					ExplanationHtml: "<p>Some description</p>",
					Reason:          rdbpb.ExonerationReason_OCCURS_ON_MAINLINE,
				},
				{
					Name:            fmt.Sprintf("invocations/testrun-mytestrun/tests/test-name-%v/exonerations/exon-1", uniqifier),
					TestId:          e.tv.Verdict.TestId,
					Variant:         proto.Clone(e.tv.Verdict.Variant).(*rdbpb.Variant),
					VariantHash:     "hash",
					ExonerationId:   "exon-1",
					ExplanationHtml: "<p>Some description</p>",
					Reason:          rdbpb.ExonerationReason_OCCURS_ON_OTHER_CLS,
				},
			}

			for _, cf := range e.expectedCFs {
				cf.Exonerations = []*bqpb.ClusteredFailureRow_TestExoneration{
					{
						Reason: pb.ExonerationReason_OCCURS_ON_MAINLINE,
					}, {
						Reason: pb.ExonerationReason_OCCURS_ON_OTHER_CLS,
					},
				}
			}

			e.testIngestion(t, e.tvs, e.expectedCFs)
			assert.Loosely(t, e.chunkCount(), should.Equal(1))
		})
		t.Run(`Failure with only suggested clusters`, func(t *testing.T) {
			e := setupOneFailure(t)
			reason := &pb.FailureReason{
				PrimaryErrorMessage: "Should not match rule",
			}
			e.tv.Verdict.Results[0].Result.FailureReason = &rdbpb.FailureReason{
				PrimaryErrorMessage: "Should not match rule",
			}
			e.testnameCF.FailureReason = reason
			e.regexpCF.FailureReason = reason

			// Recompute the cluster ID to reflect the different
			// failure reason.
			setRegexpClustered(e.cfg, e.regexpCF)

			// As the test result does not match any rules, the
			// test result should be included in the suggested clusters
			// with high priority.
			e.testnameCF.IsIncludedWithHighPriority = true
			e.regexpCF.IsIncludedWithHighPriority = true
			e.expectedCFs = []*bqpb.ClusteredFailureRow{e.testnameCF, e.regexpCF}

			e.testIngestion(t, e.tvs, e.expectedCFs)
			assert.Loosely(t, e.chunkCount(), should.Equal(1))
		})
		t.Run(`Failure without test metadata`, func(t *testing.T) {
			e := setupOneFailure(t)
			// Confirm nothing blows up due to assuming this is always set.
			e.tv.Verdict.TestMetadata = nil

			e.testIngestion(t, e.tvs, e.expectedCFs)
			assert.Loosely(t, e.chunkCount(), should.Equal(1))
		})
		t.Run(`Failure with prior test ID`, func(t *testing.T) {
			e := setupOneFailure(t)
			// Test setting the previous test ID triggers matching an additional rule.
			e.tv.Verdict.TestMetadata.PreviousTestId = "MyNeedleTest"

			additionalRuleCF := expectedClusteredFailure(uniqifier, testRunCount, testRunNum, resultsPerTestRun, resultNum)
			setRuleClustered(additionalRuleCF, e.ruleOnTestID)
			e.expectedCFs = append(e.expectedCFs, additionalRuleCF)

			for _, cf := range e.expectedCFs {
				cf.PreviousTestId = "MyNeedleTest"
			}
			e.testIngestion(t, e.tvs, e.expectedCFs)
			assert.Loosely(t, e.chunkCount(), should.Equal(1))
		})
		t.Run(`Failure with bug component metadata`, func(t *testing.T) {
			t.Run(`With monorail bug system`, func(t *testing.T) {
				e := setupOneFailure(t)
				e.tv.Verdict.TestMetadata.BugComponent = &rdbpb.BugComponent{
					System: &rdbpb.BugComponent_Monorail{
						Monorail: &rdbpb.MonorailComponent{
							Project: "chromium",
							Value:   "Blink>Component",
						},
					},
				}
				for _, cf := range e.expectedCFs {
					cf.BugTrackingComponent.System = "monorail"
					cf.BugTrackingComponent.Component = "Blink>Component"
				}
				e.testIngestion(t, e.tvs, e.expectedCFs)
				assert.Loosely(t, e.chunkCount(), should.Equal(1))
			})
			t.Run(`With Buganizer bug system`, func(t *testing.T) {
				e := setupOneFailure(t)
				e.tv.Verdict.TestMetadata.BugComponent = &rdbpb.BugComponent{
					System: &rdbpb.BugComponent_IssueTracker{
						IssueTracker: &rdbpb.IssueTrackerComponent{
							ComponentId: 12345,
						},
					},
				}
				for _, cf := range e.expectedCFs {
					cf.BugTrackingComponent.System = "buganizer"
					cf.BugTrackingComponent.Component = "12345"
				}
				e.testIngestion(t, e.tvs, e.expectedCFs)
				assert.Loosely(t, e.chunkCount(), should.Equal(1))
			})
			t.Run(`No BugComponent metadata, but public_buganizer_component tag present`, func(t *testing.T) {
				e := setupOneFailure(t)
				e.tv.Verdict.TestMetadata.BugComponent = nil

				for _, result := range e.tv.Verdict.Results {
					result.Result.Tags = []*rdbpb.StringPair{
						{
							Key:   "public_buganizer_component",
							Value: "654321",
						},
					}
				}
				for _, cf := range e.expectedCFs {
					cf.BugTrackingComponent.System = "buganizer"
					cf.BugTrackingComponent.Component = "654321"
					cf.Tags = []*pb.StringPair{
						{
							Key:   "public_buganizer_component",
							Value: "654321",
						},
					}
				}
				e.testIngestion(t, e.tvs, e.expectedCFs)
				assert.Loosely(t, e.chunkCount(), should.Equal(1))
			})
			t.Run(`No BugComponent metadata, both public_buganizer_component and monorail_component present`, func(t *testing.T) {
				setupBothTags := func(t *testing.T) *oneFailureEnv {
					t.Helper()
					e := setupOneFailure(t)
					e.tv.Verdict.TestMetadata.BugComponent = nil

					for _, result := range e.tv.Verdict.Results {
						result.Result.Tags = []*rdbpb.StringPair{
							{
								Key:   "monorail_component",
								Value: "Component>MyComponent",
							},
							{
								Key:   "public_buganizer_component",
								Value: "654321",
							},
						}
					}
					for _, cf := range e.expectedCFs {
						cf.Tags = []*pb.StringPair{
							{
								Key:   "monorail_component",
								Value: "Component>MyComponent",
							},
							{
								Key:   "public_buganizer_component",
								Value: "654321",
							},
						}
					}
					return e
				}

				t.Run("With monorail as preferred system", func(t *testing.T) {
					e := setupBothTags(t)
					e.opts.PreferBuganizerComponents = false

					for _, cf := range e.expectedCFs {
						cf.BugTrackingComponent.System = "monorail"
						cf.BugTrackingComponent.Component = "Component>MyComponent"
					}
					e.testIngestion(t, e.tvs, e.expectedCFs)
					assert.Loosely(t, e.chunkCount(), should.Equal(1))
				})
				t.Run("With buganizer as preferred system", func(t *testing.T) {
					e := setupBothTags(t)
					e.opts.PreferBuganizerComponents = true

					for _, cf := range e.expectedCFs {
						cf.BugTrackingComponent.System = "buganizer"
						cf.BugTrackingComponent.Component = "654321"
					}
					e.testIngestion(t, e.tvs, e.expectedCFs)
					assert.Loosely(t, e.chunkCount(), should.Equal(1))
				})
			})
		})
		t.Run(`Failure with no sources`, func(t *testing.T) {
			e := setupOneFailure(t)
			e.tv.Sources = nil
			for _, cf := range e.expectedCFs {
				cf.Sources = nil
				cf.SourceRef = nil
				cf.SourceRefHash = "<fix me>"
			}
			// No sources also means no test variant branch analysis.
			e.tv.TestVariantBranch = nil
		})
	})
	t.Run(`Ingest multiple failures`, func(t *testing.T) {
		e := setup(t)
		const uniqifier = 1
		const testRunsPerVariant = 2
		const resultsPerTestRun = 2
		tv := newTestVerdict(uniqifier, testRunsPerVariant, resultsPerTestRun, nil)
		tvs := []TestVerdict{tv}

		// Setup a scenario as follows:
		// - A test was run four times in total, consisting of two test
		//   runs with two tries each.
		// - The test failed on all tries.
		var expectedCFs []*bqpb.ClusteredFailureRow
		var expectedCFsByTestRun [][]*bqpb.ClusteredFailureRow
		for tr := range testRunsPerVariant {
			var testRunExp []*bqpb.ClusteredFailureRow
			for j := range resultsPerTestRun {
				regexpCF := expectedClusteredFailure(uniqifier, testRunsPerVariant, tr, resultsPerTestRun, j)
				setRegexpClustered(e.cfg, regexpCF)
				testnameCF := expectedClusteredFailure(uniqifier, testRunsPerVariant, tr, resultsPerTestRun, j)
				setTestNameClustered(e.cfg, testnameCF)
				ruleCF := expectedClusteredFailure(uniqifier, testRunsPerVariant, tr, resultsPerTestRun, j)
				setRuleClustered(ruleCF, e.ruleOnReason)
				testRunExp = append(testRunExp, regexpCF, testnameCF, ruleCF)
			}
			expectedCFsByTestRun = append(expectedCFsByTestRun, testRunExp)
			expectedCFs = append(expectedCFs, testRunExp...)
		}

		// Expectation: all test results show both the test run and
		// invocation blocked by failures.
		for _, exp := range expectedCFs {
			exp.IsIngestedInvocationBlocked = true
			exp.IsTestRunBlocked = true
		}

		t.Run(`Some test runs blocked and presubmit run not blocked`, func(t *testing.T) {
			// Let the last retry of the last test run pass.
			tv.Verdict.Results[testRunsPerVariant*resultsPerTestRun-1].Result.Status = rdbpb.TestStatus_PASS
			// Drop the expected clustered failures for the last test result.
			expectedCFs = expectedCFs[0 : (testRunsPerVariant*resultsPerTestRun-1)*3]

			// First test run should be blocked.
			for _, exp := range expectedCFsByTestRun[0] {
				exp.IsIngestedInvocationBlocked = false
				exp.IsTestRunBlocked = true
			}
			// Last test run should not be blocked.
			for _, exp := range expectedCFsByTestRun[testRunsPerVariant-1] {
				exp.IsIngestedInvocationBlocked = false
				exp.IsTestRunBlocked = false
			}
			e.testIngestion(t, tvs, expectedCFs)
			assert.Loosely(t, e.chunkCount(), should.Equal(1))
		})
	})
	t.Run(`Ingest many failures`, func(t *testing.T) {
		e := setup(t)
		var tvs []TestVerdict
		var expectedCFs []*bqpb.ClusteredFailureRow

		const variantCount = 20
		const testRunsPerVariant = 10
		const resultsPerTestRun = 10
		for uniqifier := range variantCount {
			tv := newTestVerdict(uniqifier, testRunsPerVariant, resultsPerTestRun, nil)
			tvs = append(tvs, tv)
			for tr := range testRunsPerVariant {
				for j := range resultsPerTestRun {
					regexpCF := expectedClusteredFailure(uniqifier, testRunsPerVariant, tr, resultsPerTestRun, j)
					setRegexpClustered(e.cfg, regexpCF)
					testnameCF := expectedClusteredFailure(uniqifier, testRunsPerVariant, tr, resultsPerTestRun, j)
					setTestNameClustered(e.cfg, testnameCF)
					ruleCF := expectedClusteredFailure(uniqifier, testRunsPerVariant, tr, resultsPerTestRun, j)
					setRuleClustered(ruleCF, e.ruleOnReason)
					expectedCFs = append(expectedCFs, regexpCF, testnameCF, ruleCF)
				}
			}
		}
		// Verify more than one chunk is ingested.
		e.testIngestion(t, tvs, expectedCFs)
		assert.Loosely(t, e.chunkCount(), should.BeGreaterThan(1))
	})
}

func setTestNameClustered(cfg *compiledcfg.ProjectConfig, e *bqpb.ClusteredFailureRow) {
	e.ClusterAlgorithm = testname.AlgorithmName
	e.ClusterId = hex.EncodeToString((&testname.Algorithm{}).Cluster(cfg, &clustering.Failure{
		TestID: e.TestId,
	}))
}

func setRegexpClustered(cfg *compiledcfg.ProjectConfig, e *bqpb.ClusteredFailureRow) {
	e.ClusterAlgorithm = failurereason.AlgorithmName
	e.ClusterId = hex.EncodeToString((&failurereason.Algorithm{}).Cluster(cfg, &clustering.Failure{
		Reason: &pb.FailureReason{PrimaryErrorMessage: e.FailureReason.PrimaryErrorMessage},
	}))
}

func setRuleClustered(e *bqpb.ClusteredFailureRow, rule *rules.Entry) {
	e.ClusterAlgorithm = rulesalgorithm.AlgorithmName
	e.ClusterId = rule.RuleID
	e.IsIncludedWithHighPriority = true
}

func sortClusteredFailures(cfs []*bqpb.ClusteredFailureRow) {
	sort.Slice(cfs, func(i, j int) bool {
		return clusteredFailureKey(cfs[i]) < clusteredFailureKey(cfs[j])
	})
}

func clusteredFailureKey(cf *bqpb.ClusteredFailureRow) string {
	return fmt.Sprintf("%q/%q/%q/%q", cf.ClusterAlgorithm, cf.ClusterId, cf.TestResultSystem, cf.TestResultId)
}

func newTestVerdict(uniqifier, testRunCount, resultsPerTestRun int, bugComponent *rdbpb.BugComponent) TestVerdict {
	testID := fmt.Sprintf(":module!scheme:coarse:fine#case%v", uniqifier)
	variant := &rdbpb.Variant{
		Def: map[string]string{
			"k1": "v1",
		},
	}
	rdbVerdict := &rdbpb.TestVariant{
		TestId:       testID,
		Variant:      variant,
		VariantHash:  "hash",
		Status:       rdbpb.TestVariantStatus_UNEXPECTED,
		Exonerations: nil,
		TestMetadata: &rdbpb.TestMetadata{
			BugComponent: bugComponent,
		},
	}
	for i := range testRunCount {
		for j := range resultsPerTestRun {
			tr := newTestResult(uniqifier, i, j)
			// Test ID, Variant, VariantHash are not populated on the test
			// results of a Test Variant as it is present on the parent record.
			tr.TestId = ""
			tr.Variant = nil
			tr.VariantHash = ""
			rdbVerdict.Results = append(rdbVerdict.Results, &rdbpb.TestResultBundle{Result: tr})
		}
	}
	return TestVerdict{
		Verdict: rdbVerdict,
		Sources: testSources(),
		TestVariantBranch: &clusteringpb.TestVariantBranch{
			FlakyVerdicts_24H:      111,
			UnexpectedVerdicts_24H: 222,
			TotalVerdicts_24H:      555,
		},
	}
}

func newTestResult(uniqifier, testRunNum, resultNum int) *rdbpb.TestResult {
	return newFakeTestResult(uniqifier, testRunNum, resultNum)
}

func newFakeTestResult(uniqifier, testRunNum, resultNum int) *rdbpb.TestResult {
	resultID := fmt.Sprintf("result-%v-%v", testRunNum, resultNum)
	return &rdbpb.TestResult{
		Name:        fmt.Sprintf("invocations/testrun-%v/tests/test-name-%v/results/%s", testRunNum, uniqifier, resultID),
		ResultId:    resultID,
		Expected:    false,
		Status:      rdbpb.TestStatus_CRASH,
		SummaryHtml: "<p>Some SummaryHTML</p>",
		StartTime:   timestamppb.New(time.Date(2022, time.February, 12, 0, 0, 0, 0, time.UTC)),
		Duration:    durationpb.New(time.Second * 10),
		Tags: []*rdbpb.StringPair{
			{
				Key:   "monorail_component",
				Value: "Component>MyComponent",
			},
		},
		FailureReason: &rdbpb.FailureReason{
			PrimaryErrorMessage: "Failure reason.",
		},
	}
}

func testSources() *pb.Sources {
	result := &pb.Sources{
		BaseSources: &pb.Sources_GitilesCommit{
			GitilesCommit: &pb.GitilesCommit{
				Host:       "chromium.googlesource.com",
				Project:    "infra/infra",
				Ref:        "refs/heads/main",
				CommitHash: "1234567890abcdefabcd1234567890abcdefabcd",
				Position:   12345,
			},
		},
		IsDirty: true,
		Changelists: []*pb.GerritChange{
			{
				Host:     "chromium-review.googlesource.com",
				Project:  "myproject",
				Change:   87654,
				Patchset: 321,
			},
		},
	}
	return result
}

func expectedClusteredFailure(uniqifier, testRunCount, testRunNum, resultsPerTestRun, resultNum int) *bqpb.ClusteredFailureRow {
	resultID := fmt.Sprintf("result-%v-%v", testRunNum, resultNum)
	return &bqpb.ClusteredFailureRow{
		ClusterAlgorithm:           "", // Determined by clustering algorithm.
		ClusterId:                  "", // Determined by clustering algorithm.
		TestResultSystem:           "resultdb",
		TestResultId:               fmt.Sprintf("invocations/testrun-%v/tests/test-name-%v/results/%s", testRunNum, uniqifier, resultID),
		LastUpdated:                nil, // Only known at runtime, Spanner commit timestamp.
		Project:                    "chromium",
		PartitionTime:              timestamppb.New(time.Date(2020, time.January, 1, 0, 0, 0, 0, time.UTC)),
		IsIncluded:                 true,
		IsIncludedWithHighPriority: false,

		ChunkId:    "",
		ChunkIndex: 0, // To be set by caller as needed.

		Realm: "chromium:ci",
		TestIdStructured: &bqpb.TestIdentifier{
			ModuleName:        "module",
			ModuleScheme:      "scheme",
			ModuleVariant:     `{"k1":"v1"}`,
			ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("k1", "v1")),
			CoarseName:        "coarse",
			FineName:          "fine",
			CaseName:          fmt.Sprintf("case%v", uniqifier),
		},
		TestId: fmt.Sprintf(":module!scheme:coarse:fine#case%v", uniqifier),
		Tags: []*pb.StringPair{
			{
				Key:   "monorail_component",
				Value: "Component>MyComponent",
			},
		},
		Variant: []*pb.StringPair{
			{
				Key:   "k1",
				Value: "v1",
			},
		},
		VariantHash:   "hash",
		FailureReason: &pb.FailureReason{PrimaryErrorMessage: "Failure reason."},
		BugTrackingComponent: &pb.BugTrackingComponent{
			System:    "monorail",
			Component: "Component>MyComponent",
		},
		StartTime:    timestamppb.New(time.Date(2022, time.February, 12, 0, 0, 0, 0, time.UTC)),
		Duration:     10.0,
		Exonerations: nil,

		PresubmitRunId:                &pb.PresubmitRunId{System: "luci-cv", Id: "cq-run-123"},
		PresubmitRunOwner:             "automation",
		PresubmitRunMode:              "FULL_RUN", // pb.PresubmitRunMode_FULL_RUN
		PresubmitRunStatus:            "FAILED",   // pb.PresubmitRunStatus_PRESUBMIT_RUN_STATUS_FAILED,
		BuildStatus:                   "FAILURE",  // pb.BuildStatus_BUILD_STATUS_FAILURE
		BuildCritical:                 true,
		IngestedInvocationId:          "build-123456790123456",
		IngestedInvocationResultIndex: int64(testRunNum*resultsPerTestRun + resultNum),
		IngestedInvocationResultCount: int64(testRunCount * resultsPerTestRun),
		IsIngestedInvocationBlocked:   true,
		TestRunId:                     fmt.Sprintf("testrun-%v", testRunNum),
		TestRunResultIndex:            int64(resultNum),
		TestRunResultCount:            int64(resultsPerTestRun),
		IsTestRunBlocked:              true,

		SourceRefHash: `923c0d1af67f8ef8`,
		SourceRef: &pb.SourceRef{
			System: &pb.SourceRef_Gitiles{
				Gitiles: &pb.GitilesRef{
					Host:    "chromium.googlesource.com",
					Project: "infra/infra",
					Ref:     "refs/heads/main",
				},
			},
		},
		Sources:                testSources(),
		BuildGardenerRotations: []string{"gardener-rotation1", "gardener-rotation2"},
		TestVariantBranch: &bqpb.ClusteredFailureRow_TestVariantBranch{
			FlakyVerdicts_24H:      111,
			UnexpectedVerdicts_24H: 222,
			TotalVerdicts_24H:      555,
		},
	}
}
