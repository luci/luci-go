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
	"fmt"
	"math"
	"strings"

	"google.golang.org/protobuf/proto"

	buildbucketpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server"
	"go.chromium.org/luci/server/tq"

	"go.chromium.org/luci/bisection/internal/config"
	"go.chromium.org/luci/bisection/internal/gitiles"
	"go.chromium.org/luci/bisection/internal/lucianalysis"
	"go.chromium.org/luci/bisection/model"
	configpb "go.chromium.org/luci/bisection/proto/config"
	pb "go.chromium.org/luci/bisection/proto/v1"
	"go.chromium.org/luci/bisection/rerun"
	tpb "go.chromium.org/luci/bisection/task/proto"
	"go.chromium.org/luci/bisection/testfailureanalysis/bisection"
	"go.chromium.org/luci/bisection/util"
	"go.chromium.org/luci/bisection/util/datastoreutil"
	"go.chromium.org/luci/bisection/util/loggingutil"
)

const (
	taskClass = "test-failure-detection"
	queue     = "test-failure-detection"
)

var taskClassRef = tq.RegisterTaskClass(tq.TaskClass{
	ID:        taskClass,
	Prototype: (*tpb.TestFailureDetectionTask)(nil),
	Queue:     queue,
	Kind:      tq.NonTransactional,
})

// RegisterTaskClass registers the task class for tq dispatcher.
func RegisterTaskClass(srv *server.Server, luciAnalysisProjectFunc func(luciProject string) string) error {
	ctx := srv.Context
	ac, err := lucianalysis.NewClient(ctx, srv.Options.CloudProject, luciAnalysisProjectFunc)
	if err != nil {
		return err
	}
	srv.RegisterCleanup(func(context.Context) {
		ac.Close()
	})
	handler := func(c context.Context, payload proto.Message) error {
		task := payload.(*tpb.TestFailureDetectionTask)
		logging.Infof(c, "Processing test failure detection task %v", task)
		err := Run(ctx, ac, task)
		if err != nil {
			err = errors.Fmt("run detection: %w", err)
			logging.Errorf(ctx, err.Error())
			// If the error is transient, return err to retry.
			if transient.Tag.In(err) {
				return err
			}
			return nil
		}
		return nil
	}
	taskClassRef.AttachHandler(handler)
	return nil
}

// Schedule enqueues a task to find test failures to bisect.
func Schedule(ctx context.Context, task *tpb.TestFailureDetectionTask) error {
	return tq.AddTask(ctx, &tq.Task{Payload: task})
}

type analysisClient interface {
	ReadTestFailures(ctx context.Context, task *tpb.TestFailureDetectionTask, filter *configpb.FailureIngestionFilter) ([]*lucianalysis.BuilderRegressionGroup, error)
	ReadFailure(ctx context.Context, project string, keys []lucianalysis.TestVerdictKey) (map[lucianalysis.TestVerdictKey]*lucianalysis.TestFailure, error)
	ReadBuildInfo(ctx context.Context, tf *model.TestFailure) (lucianalysis.BuildInfo, error)
}

// Run finds and group test failures to send to bisector.
func Run(ctx context.Context, client analysisClient, task *tpb.TestFailureDetectionTask) error {
	ctx = loggingutil.SetProject(ctx, task.Project)
	logging.Infof(ctx, "Run test failure detection")
	// Checks if test failure detection is enabled.
	enabled, err := isEnabled(ctx, task.Project)
	if err != nil {
		return errors.Fmt("is enabled: %w", err)
	}
	if !enabled {
		logging.Infof(ctx, "Dectection is not enabled")
		return nil
	}
	filter, err := getFailureIngestionFilter(ctx, task.Project)
	if err != nil {
		return errors.Fmt("get excluded buckets: %w", err)
	}
	groups, err := client.ReadTestFailures(ctx, task, filter)
	if err != nil {
		return errors.Fmt("read test failures: %w", err)
	}
	logging.Infof(ctx, "There are %d groups from LUCI Analysis query", len(groups))
	bundles := []*model.TestFailureBundle{}
	skippedBundleLogLines := []string{}
	for _, g := range groups {
		if g.Ref == nil || g.Ref.Gitiles == nil ||
			!g.Ref.Gitiles.Host.Valid || !g.Ref.Gitiles.Project.Valid || !g.Ref.Gitiles.Ref.Valid {
			logging.Warningf(ctx, "Skipping test failure group for project %q: missing Gitiles ref", task.Project)
			continue
		}
		gitilesRef := g.Ref.Gitiles
		if err := config.ValidateGitilesRef(task.Project, gitilesRef.Host.String(), gitilesRef.Project.String(), gitilesRef.Ref.String()); err != nil {
			logging.Warningf(ctx, "Skipping test failure group for project %q with invalid Gitiles ref (%q, %q, %q): %v",
				task.Project, gitilesRef.Host.String(), gitilesRef.Project.String(), gitilesRef.Ref.String(), err)
			continue
		}
		bundle, err := newTestFailureBundle(task.Project, g)
		if err != nil {
			return errors.Fmt("new test failure bundle: %w", err)
		}
		// Use the redundancy score of the primary test failure as
		// the redundancy score of this test failure bundle.
		rs, err := redundancyScore(ctx, bundle.Primary())
		if err != nil {
			return errors.Fmt("calculate redundancy score: %w", err)
		}
		if rs == 1 {
			// Test failures in this bundle are completely redundant.
			// This bundle should be skipped.
			line := fmt.Sprintf("primary test %s(%s)", bundle.Primary().TestID, bundle.Primary().VariantHash)
			skippedBundleLogLines = append(skippedBundleLogLines, line)
			continue
		}
		bundle.Primary().RedundancyScore = rs
		bundles = append(bundles, bundle)
	}
	logging.Infof(ctx, fmt.Sprintf("skip completely redundant bundles\n%s", strings.Join(skippedBundleLogLines, "\n")))
	logging.Infof(ctx, "There are %d bundles after redundancy filter", len(bundles))
	if len(bundles) == 0 {
		logging.Infof(ctx, "Cannot find new test failures to bisect for project %s", task.Project)
		return nil
	}
	bestBundle := First(ctx, bundles)
	logging.Infof(ctx, "Selected test failure bundle with primary failure ID %s, variantHash %s, refHash %s",
		bestBundle.Primary().TestID, bestBundle.Primary().VariantHash, bestBundle.Primary().RefHash)

	// Populate failure messages for the selected bundle only (for LLM analysis)
	allTestFailures := bestBundle.All()
	keys := make([]lucianalysis.TestVerdictKey, len(allTestFailures))
	for i, tf := range allTestFailures {
		keys[i] = lucianalysis.TestVerdictKey{
			TestID:      tf.TestID,
			VariantHash: tf.VariantHash,
			RefHash:     tf.RefHash,
		}
	}
	failureMessages, err := client.ReadFailure(ctx, task.Project, keys)
	if err != nil {
		// Log the error but don't fail - failure messages are supplemental
		logging.Warningf(ctx, "Failed to read failure messages for selected bundle: %v", err)
	} else {
		// Populate the fields in each TestFailure
		for _, tf := range allTestFailures {
			key := lucianalysis.TestVerdictKey{
				TestID:      tf.TestID,
				VariantHash: tf.VariantHash,
				RefHash:     tf.RefHash,
			}
			if failureMsg, ok := failureMessages[key]; ok {
				tf.SummaryHTML = failureMsg.SummaryHTML.String()
				tf.FailureKind = failureMsg.FailureKind.String()
				tf.PrimaryErrorMessage = failureMsg.PrimaryErrorMessage.String()
				tf.FirstErrorTrace = failureMsg.FirstErrorTrace.String()
				tf.InvocationID = failureMsg.InvocationID.String()
				tf.ResultID = failureMsg.ResultID.String()
			}
		}
	}

	testFailureAnalysis, err := prepareFailureAnalysis(ctx, client, bestBundle)
	if err != nil {
		if transient.Tag.In(err) {
			return errors.Fmt("prepare failure analysis: %w", err)
		}
		// If there is a failure in preparing, in particular, in reading build info,
		// we should store the analysis, so subsequent runs will not consider this
		// test failure again.
		testFailureAnalysis = &model.TestFailureAnalysis{
			Project:          bestBundle.Primary().Project,
			CreateTime:       clock.Now(ctx),
			Status:           pb.AnalysisStatus_INSUFFICENTDATA,
			RunStatus:        pb.AnalysisRunStatus_ENDED,
			EndTime:          clock.Now(ctx),
			SheriffRotations: bestBundle.Metadata.SheriffRotations,
		}
		e := saveTestFailuresAndAnalysis(ctx, bestBundle, testFailureAnalysis, false)
		if e != nil {
			// Just log.
			logging.Errorf(ctx, "save test failure and analysis when insufficient data %v", e.Error())
		}
		return errors.Fmt("prepare failure analysis: %w", err)
	}
	if err := saveTestFailuresAndAnalysis(ctx, bestBundle, testFailureAnalysis, true); err != nil {
		return errors.Fmt("save test failure and analysis: %w", err)
	}
	return nil
}

func newTestFailureBundle(project string, group *lucianalysis.BuilderRegressionGroup) (*model.TestFailureBundle, error) {
	testFailures := make([]*model.TestFailure, len(group.TestVariants))
	for i, tv := range group.TestVariants {
		variant, err := util.VariantPB(tv.Variant.String())
		if err != nil {
			return nil, err
		}
		testFailures[i] = &model.TestFailure{
			ID:          0,
			Project:     project,
			TestID:      tv.TestID.String(),
			VariantHash: tv.VariantHash.String(),
			Variant:     variant,
			RefHash:     group.RefHash.String(),
			Bucket:      group.Bucket.String(),
			Builder:     group.Builder.String(),
			Ref: &pb.SourceRef{System: &pb.SourceRef_Gitiles{
				Gitiles: &pb.GitilesRef{
					Host:    group.Ref.Gitiles.Host.String(),
					Project: group.Ref.Gitiles.Project.String(),
					Ref:     group.Ref.Gitiles.Ref.String(),
				},
			}},
			RegressionStartPosition:  group.RegressionStartPosition.Int64,
			RegressionEndPosition:    group.RegressionEndPosition.Int64,
			StartPositionFailureRate: tv.StartPositionUnexpectedResultRate,
			EndPositionFailureRate:   tv.EndPositionUnexpectedResultRate,
			IsPrimary:                i == 0,
			IsDiverged:               false,
			AnalysisKey:              nil,
			RedundancyScore:          0,
			StartHour:                group.StartHour.Timestamp.UTC(),
			EndHour:                  group.EndHour.Timestamp.UTC(),
			// Failure information fields will be populated later after bundle selection
		}
	}
	bundle := &model.TestFailureBundle{}
	err := bundle.Add(testFailures)
	if err != nil {
		return nil, err
	}
	sheriffRotations := []string{}
	for _, r := range group.SheriffRotations {
		if r.String() != "" {
			sheriffRotations = append(sheriffRotations, r.String())
		}
	}
	bundle.Metadata = &model.BundleMetaData{
		SheriffRotations: sheriffRotations,
	}
	return bundle, nil
}

// RedundancyScore returns a floating point number between 0 and 1 inclusive.
func redundancyScore(c context.Context, tf *model.TestFailure) (float64, error) {
	sameTestVariant, err := datastoreutil.GetTestFailures(c, tf.Project, tf.TestID, tf.RefHash, tf.VariantHash)
	if err != nil {
		return 0, errors.Fmt("get test failures of same test variant: %w", err)
	}
	for _, a := range sameTestVariant {
		if numberOfOverlapCommit(tf.RegressionStartPosition, tf.RegressionEndPosition,
			a.RegressionStartPosition, a.RegressionEndPosition) > 0 {
			return 1, nil
		}
	}
	maxOverlap := float64(0)
	sameTest, err := datastoreutil.GetTestFailures(c, tf.Project, tf.TestID, tf.RefHash, "")
	if err != nil {
		return 0, errors.Fmt("get test failures of same test: %w", err)
	}
	for _, t := range sameTest {
		overlap := regressionRangeOverlap(tf.RegressionStartPosition, tf.RegressionEndPosition,
			t.RegressionStartPosition, t.RegressionEndPosition)
		maxOverlap = math.Max(maxOverlap, overlap)
	}
	if maxOverlap < 0 || maxOverlap > 1 {
		return 0, errors.New("maxOverlap must between 0 to 1 inclusive. this suggests something wrong with the implementation")
	}
	return maxOverlap, nil
}

func numberOfOverlapCommit(rl1, ru1, rl2, ru2 int64) float64 {
	return math.Min(float64(ru1), float64(ru2)) - math.Max(float64(rl1), float64(rl2)) + 1
}

func regressionRangeOverlap(rl1, ru1, rl2, ru2 int64) float64 {
	return math.Max(0, numberOfOverlapCommit(rl1, ru1, rl2, ru2)) / float64(ru1-rl1+ru2-rl2+2)
}

func prepareFailureAnalysis(ctx context.Context, client analysisClient, bundle *model.TestFailureBundle) (*model.TestFailureAnalysis, error) {
	tf := bundle.Primary()
	buildInfo, err := client.ReadBuildInfo(ctx, tf)
	if err != nil {
		return nil, errors.Fmt("read build info: %w", err)
	}
	if err := gitiles.ValidateCommitID(buildInfo.StartCommitHash); err != nil {
		return nil, errors.Fmt("invalid start commit hash: %w", err)
	}
	if err := gitiles.ValidateCommitID(buildInfo.EndCommitHash); err != nil {
		return nil, errors.Fmt("invalid end commit hash: %w", err)
	}
	gitilesRef := tf.Ref.GetGitiles()
	if gitilesRef == nil {
		return nil, errors.New("no gitiles info in primary failure")
	}
	// prepareFailureAnalysis runs only on the selected bundle, so checking
	// ancestry here avoids Gitiles RPCs for skipped or unselected groups.
	startCommit := &buildbucketpb.GitilesCommit{
		Host:    gitilesRef.Host,
		Project: gitilesRef.Project,
		Ref:     gitilesRef.Ref,
		Id:      buildInfo.StartCommitHash,
	}
	if err := gitiles.VerifyCommitInRef(ctx, startCommit); err != nil {
		return nil, errors.Fmt("verify start commit in ref: %w", err)
	}
	endCommit := &buildbucketpb.GitilesCommit{
		Host:    gitilesRef.Host,
		Project: gitilesRef.Project,
		Ref:     gitilesRef.Ref,
		Id:      buildInfo.EndCommitHash,
	}
	if err := gitiles.VerifyCommitInRef(ctx, endCommit); err != nil {
		return nil, errors.Fmt("verify end commit in ref: %w", err)
	}
	testFailureAnalysis := &model.TestFailureAnalysis{
		Project:          tf.Project,
		Bucket:           tf.Bucket,
		Builder:          tf.Builder,
		CreateTime:       clock.Now(ctx),
		Status:           pb.AnalysisStatus_CREATED,
		Priority:         rerun.PriorityTestFailure,
		StartCommitHash:  buildInfo.StartCommitHash,
		EndCommitHash:    buildInfo.EndCommitHash,
		FailedBuildID:    buildInfo.BuildID,
		SheriffRotations: bundle.Metadata.SheriffRotations,
	}
	return testFailureAnalysis, nil
}

// saveTestFailuresAndAnalysis saves the test failures and a test failures analysis into datastore.
// It also transactionally enqueue a task to bisector, if shouldTriggerBisection is set to true.
func saveTestFailuresAndAnalysis(ctx context.Context, bundle *model.TestFailureBundle, testFailureAnalysis *model.TestFailureAnalysis, shouldTriggerBisection bool) error {
	return datastore.RunInTransaction(ctx, func(ctx context.Context) error {
		if err := datastore.AllocateIDs(ctx, testFailureAnalysis); err != nil {
			return errors.Fmt("allocate datastore ID for test failure analysis: %w", err)
		}
		for _, testFailure := range bundle.All() {
			testFailure.AnalysisKey = datastore.KeyForObj(ctx, testFailureAnalysis)
		}
		// TODO(beining@): This will fail if the size of the bundle is greater than 499.
		// If this becomes a problem, we need to save TestFailures in batches.
		// https://cloud.google.com/datastore/docs/concepts/transactions#what_can_be_done_in_a_transaction
		if err := datastore.Put(ctx, bundle.All()); err != nil {
			return errors.Fmt("save test failures: %w", err)
		}
		testFailureAnalysis.TestFailure = datastore.KeyForObj(ctx, bundle.Primary())
		if err := datastore.Put(ctx, testFailureAnalysis); err != nil {
			return errors.Fmt("save test failure analysis: %w", err)
		}
		// Send task to bisector transactionally.
		if shouldTriggerBisection {
			if err := bisection.Schedule(ctx, testFailureAnalysis.ID); err != nil {
				return errors.Fmt("send task to bisector: %w", err)
			}
		}
		return nil
	}, nil)
}

func isEnabled(ctx context.Context, project string) (bool, error) {
	cfg, err := config.Project(ctx, project)
	if err != nil {
		return false, err
	}
	return cfg.TestAnalysisConfig.GetDetectorEnabled(), nil
}

func getFailureIngestionFilter(ctx context.Context, project string) (*configpb.FailureIngestionFilter, error) {
	cfg, err := config.Project(ctx, project)
	if err != nil {
		return nil, err
	}
	return cfg.TestAnalysisConfig.GetFailureIngestionFilter(), nil
}
