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

package testaggregations

import (
	"time"

	"cloud.google.com/go/spanner"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/resultdb/internal/rootinvocations"
	"go.chromium.org/luci/resultdb/internal/testexonerationsv2"
	"go.chromium.org/luci/resultdb/internal/testresultsv2"
	"go.chromium.org/luci/resultdb/internal/workunits"
	"go.chromium.org/luci/resultdb/pbutil"
	pb "go.chromium.org/luci/resultdb/proto/v1"
)

// Start and end times of the test results created by CreateTestData.
var (
	// The start and end time of test results, unless otherwise specified.
	baseStartTime = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	baseEndTime   = baseStartTime.Add(1000 * time.Nanosecond)
	// The start time of the earliest test result (the first result of flaky_test).
	earliestStartTime = baseStartTime.Add(-time.Minute)
	// The end time of the latest test result (failed_test).
	latestEndTime = baseStartTime.Add(time.Minute + 2*time.Second)
)

// CreateTestData creates test data used for testing test aggregations.
func CreateTestData(rootInvID rootinvocations.ID) []*spanner.Mutation {
	moduleID := func(id, scheme string) *pb.ModuleIdentifier {
		return &pb.ModuleIdentifier{
			ModuleName:    id,
			ModuleVariant: pbutil.Variant("key", "value"),
			ModuleScheme:  scheme,
		}
	}

	// Prepare work units.
	workUnits := []*workunits.WorkUnitRow{
		// M1: Should be marked succeeded since at least one attempt in the only shard succeeded.
		// This is despite an earlier skip, cancellation, and a pending and running attempt.
		workunits.NewBuilder(rootInvID, "wu-m1-a1").WithModuleID(moduleID("m1", "junit")).WithState(pb.WorkUnit_SUCCEEDED).Build(),
		workunits.NewBuilder(rootInvID, "wu-m1-a2").WithModuleID(moduleID("m1", "junit")).WithState(pb.WorkUnit_SKIPPED).Build(),
		workunits.NewBuilder(rootInvID, "wu-m1-a3").WithModuleID(moduleID("m1", "junit")).WithState(pb.WorkUnit_CANCELLED).Build(),
		workunits.NewBuilder(rootInvID, "wu-m1-a4").WithModuleID(moduleID("m1", "junit")).WithState(pb.WorkUnit_PENDING).Build(),
		workunits.NewBuilder(rootInvID, "wu-m1-a5").WithModuleID(moduleID("m1", "junit")).WithState(pb.WorkUnit_RUNNING).Build(),
		// M2: Should be marked running since a retry is in progress.
		workunits.NewBuilder(rootInvID, "wu-m2-a1").WithModuleID(moduleID("m2", "noconfig")).WithState(pb.WorkUnit_FAILED).Build(),
		workunits.NewBuilder(rootInvID, "wu-m2-a2").WithModuleID(moduleID("m2", "noconfig")).WithState(pb.WorkUnit_RUNNING).Build(),
		// M3: Should be marked failed since one shard failed. This is despite one succeeding,
		// another still being in progress, one being cancelled, one being pending, and one
		// being skipped.
		workunits.NewBuilder(rootInvID, "wu-m3-s1").WithModuleID(moduleID("m3", "flat")).WithModuleShardKey("s1").WithState(pb.WorkUnit_FAILED).WithRealm("testdata:m3-s1").Build(),
		workunits.NewBuilder(rootInvID, "wu-m3-s2").WithModuleID(moduleID("m3", "flat")).WithModuleShardKey("s2").WithState(pb.WorkUnit_RUNNING).WithRealm("testdata:m3-s2").Build(),
		workunits.NewBuilder(rootInvID, "wu-m3-s3").WithModuleID(moduleID("m3", "flat")).WithModuleShardKey("s3").WithState(pb.WorkUnit_SKIPPED).WithRealm("testdata:m3-s3").Build(),
		workunits.NewBuilder(rootInvID, "wu-m3-s4").WithModuleID(moduleID("m3", "flat")).WithModuleShardKey("s4").WithState(pb.WorkUnit_SUCCEEDED).WithRealm("testdata:m3-s4").Build(),
		workunits.NewBuilder(rootInvID, "wu-m3-s5").WithModuleID(moduleID("m3", "flat")).WithModuleShardKey("s5").WithState(pb.WorkUnit_CANCELLED).WithRealm("testdata:m3-s5").Build(),
		workunits.NewBuilder(rootInvID, "wu-m3-s6").WithModuleID(moduleID("m3", "flat")).WithModuleShardKey("s6").WithState(pb.WorkUnit_PENDING).WithRealm("testdata:m3-s6").Build(),
		// M4: Should be marked pending, despite an earlier failure.
		workunits.NewBuilder(rootInvID, "wu-m4-a1").WithModuleID(moduleID("m4", "junit")).WithState(pb.WorkUnit_PENDING).Build(),
		workunits.NewBuilder(rootInvID, "wu-m4-a2").WithModuleID(moduleID("m4", "junit")).WithState(pb.WorkUnit_FAILED).Build(),
		// M5: Should be marked skipped.
		workunits.NewBuilder(rootInvID, "wu-m5").WithModuleID(moduleID("m5", "junit")).WithState(pb.WorkUnit_SKIPPED).Build(),
		// M6: Should be marked cancelled, despite another shard succeeding.
		workunits.NewBuilder(rootInvID, "wu-m6-s1").WithModuleID(moduleID("m6", "junit")).WithModuleShardKey("s1").WithState(pb.WorkUnit_CANCELLED).Build(),
		workunits.NewBuilder(rootInvID, "wu-m6-s2").WithModuleID(moduleID("m6", "junit")).WithModuleShardKey("s2").WithState(pb.WorkUnit_SUCCEEDED).Build(),
		// M7: Should be marked flaky since there was a success and failure.
		workunits.NewBuilder(rootInvID, "wu-m7-a1").WithModuleID(moduleID("m7", "junit")).WithState(pb.WorkUnit_FAILED).Build(),
		workunits.NewBuilder(rootInvID, "wu-m7-a2").WithModuleID(moduleID("m7", "junit")).WithState(pb.WorkUnit_SUCCEEDED).Build(),
	}

	// Prepare test results.

	// Pick a few shards. In reality each test may be in a different shard.
	shard := rootinvocations.ShardID{RootInvocationID: rootInvID, ShardIndex: 5}
	shard2 := rootinvocations.ShardID{RootInvocationID: rootInvID, ShardIndex: 11}
	baseBuilder := func() *testresultsv2.Builder {
		return testresultsv2.NewBuilder().WithRootInvocationShardID(shard).
			WithModuleName("m1").WithModuleScheme("junit").WithModuleVariant(pbutil.Variant("key", "value")).WithCoarseName("c1").WithFineName("f1").WithCaseName("t1").WithTags(pbutil.StringPairs("mytag", "myvalue")).
			WithStartTime(baseStartTime).WithRunDurationNanos(1000)
	}
	baseExonerationBuilder := func() *testexonerationsv2.Builder {
		return testexonerationsv2.NewBuilder().WithRootInvocationShardID(shard).
			WithModuleName("m1").WithModuleScheme("junit").WithModuleVariant(pbutil.Variant("key", "value")).WithCoarseName("c1").WithFineName("f1").WithCaseName("t1")
	}

	// The skipped test has no start time, so it should not contribute to the
	// start or end time of any aggregation.
	skipped := baseBuilder().WithCoarseName("c2").WithCaseName("skipped_test").WithStatusV2(pb.TestResult_SKIPPED).Build()
	skipped.StartTime = spanner.NullTime{}

	// The execution errored test has a start time but no duration, so its
	// aggregations have a start time but no end time.
	executionErrored := baseBuilder().WithModuleName("m2").WithModuleScheme("noconfig").WithCaseName("execution_errored_test").WithStatusV2(pb.TestResult_EXECUTION_ERRORED).Build()
	executionErrored.RunDurationNanos = spanner.NullInt64{}

	// Scenario 1: Passed, Failed, Exonerated, Flaky, Skipped, Error, Precluded
	results := []*testresultsv2.TestResultRow{
		// Passed
		baseBuilder().WithCaseName("passed_test").WithStatusV2(pb.TestResult_PASSED).Build(),
		// Failed
		baseBuilder().WithCaseName("failed_test").WithStatusV2(pb.TestResult_FAILED).WithStartTime(baseStartTime.Add(time.Minute)).WithRunDurationNanos(2 * time.Second.Nanoseconds()).Build(),
		// Exonerated, without a failure reason.
		baseBuilder().WithFineName("f2").WithCaseName("exonerated_test").WithStatusV2(pb.TestResult_FAILED).WithFailureReason(nil).Build(),
		// Flaky (in another shard)
		baseBuilder().WithRootInvocationShardID(shard2).WithFineName("f3").WithCaseName("flaky_test").WithResultID("fr1").WithStatusV2(pb.TestResult_PASSED).WithStartTime(earliestStartTime).Build(),
		baseBuilder().WithRootInvocationShardID(shard2).WithFineName("f3").WithCaseName("flaky_test").WithResultID("fr2").WithStatusV2(pb.TestResult_FAILED).Build(),
		// Skipped attempts of the flaky test, one without a skipped reason.
		baseBuilder().WithRootInvocationShardID(shard2).WithFineName("f3").WithCaseName("flaky_test").WithResultID("fr3").WithStatusV2(pb.TestResult_SKIPPED).WithSkippedReason(nil).Build(),
		baseBuilder().WithRootInvocationShardID(shard2).WithFineName("f3").WithCaseName("flaky_test").WithResultID("fr4").WithStatusV2(pb.TestResult_SKIPPED).Build(),
		// Skipped
		skipped,
		// Execution Errored
		executionErrored,
		// Precluded
		baseBuilder().WithModuleName("m3").WithModuleScheme("flat").WithCoarseName("").WithFineName("").WithCaseName("precluded_test").WithStatusV2(pb.TestResult_PRECLUDED).WithRealm("testdata:m3-s2").Build(),
	}
	exonerations := []*testexonerationsv2.TestExonerationRow{
		// Exonerate one of the failed tests
		baseExonerationBuilder().WithFineName("f2").WithCaseName("exonerated_test").Build(),
	}

	// Prepare mutations.
	var ms []*spanner.Mutation
	for _, r := range workUnits {
		ms = append(ms, workunits.InsertForTesting(r)...)
	}
	for _, r := range results {
		ms = append(ms, testresultsv2.InsertForTesting(r)...)
	}
	for _, e := range exonerations {
		ms = append(ms, testexonerationsv2.InsertForTesting(e))
	}
	return ms
}

func SetAllVerdictsMatching(input []*pb.TestAggregation) {
	for i := range input {
		input[i].MatchedVerdictCounts = proto.Clone(input[i].TotalVerdictCounts).(*pb.TestAggregation_VerdictCounts)
	}
}

func ClearAllVerdictsMatching(input []*pb.TestAggregation) {
	for i := range input {
		input[i].MatchedVerdictCounts = &pb.TestAggregation_VerdictCounts{}
	}
}

func ClearAllModulesMatching(input []*pb.TestAggregation) {
	for i := range input {
		input[i].MatchedModule = false
	}
}

func SetAllModulesMatching(input []*pb.TestAggregation) {
	for i := range input {
		input[i].MatchedModule = true
	}
}

func ExpectedRootInvocationAggregation() []*pb.TestAggregation {
	inv := &pb.TestAggregation{
		Id: &pb.TestIdentifierPrefix{
			Level: pb.AggregationLevel_INVOCATION,
			Id:    &pb.TestIdentifier{},
		},
		NextFinerLevel: pb.AggregationLevel_MODULE,
		TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
			Failed:               1,
			Flaky:                1,
			Passed:               1,
			Skipped:              1,
			ExecutionErrored:     1,
			Precluded:            1,
			Exonerated:           1,
			FailedBase:           2,
			FlakyBase:            1,
			PassedBase:           1,
			SkippedBase:          1,
			ExecutionErroredBase: 1,
			PrecludedBase:        1,
		},
		StartTime: timestamppb.New(earliestStartTime),
		EndTime:   timestamppb.New(latestEndTime),
		SkippedResultCounts: []*pb.TestAggregation_SkippedReasonCount{
			{Kind: pb.SkippedReason_KIND_UNSPECIFIED, Count: 1},
			{Kind: pb.SkippedReason_DISABLED_AT_DECLARATION, Count: 2},
		},
		FailureResultCounts: []*pb.TestAggregation_FailureReasonCount{
			{Kind: pb.FailureReason_KIND_UNSPECIFIED, Count: 1},
			{Kind: pb.FailureReason_CRASH, Count: 2},
		},
		ModuleStatusCounts: &pb.TestAggregation_ModuleStatusCounts{
			Failed:    1,
			Flaky:     1,
			Running:   1,
			Pending:   1,
			Cancelled: 1,
			Succeeded: 1,
			Skipped:   1,
		},
	}
	result := []*pb.TestAggregation{inv}
	SetAllVerdictsMatching(result)
	return result
}

func ExpectedModuleAggregationsIDOrder() []*pb.TestAggregation {
	result := []*pb.TestAggregation{
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_MODULE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m1",
					ModuleScheme:      "junit",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
				},
			},
			TestIdPrefix:   ":m1!junit",
			NextFinerLevel: pb.AggregationLevel_COARSE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
				Failed:      1,
				Flaky:       1,
				Passed:      1,
				Skipped:     1,
				Exonerated:  1,
				FailedBase:  2,
				FlakyBase:   1,
				PassedBase:  1,
				SkippedBase: 1,
			},
			ModuleStatus:  pb.TestAggregation_SUCCEEDED,
			MatchedModule: true,
			StartTime:     timestamppb.New(earliestStartTime),
			EndTime:       timestamppb.New(latestEndTime),
			SkippedResultCounts: []*pb.TestAggregation_SkippedReasonCount{
				{Kind: pb.SkippedReason_KIND_UNSPECIFIED, Count: 1},
				{Kind: pb.SkippedReason_DISABLED_AT_DECLARATION, Count: 2},
			},
			FailureResultCounts: []*pb.TestAggregation_FailureReasonCount{
				{Kind: pb.FailureReason_KIND_UNSPECIFIED, Count: 1},
				{Kind: pb.FailureReason_CRASH, Count: 2},
			},
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_MODULE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m2",
					ModuleScheme:      "noconfig",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
				},
			},
			TestIdPrefix:   ":m2!noconfig",
			NextFinerLevel: pb.AggregationLevel_COARSE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
				ExecutionErrored:     1,
				ExecutionErroredBase: 1,
			},
			ModuleStatus:  pb.TestAggregation_RUNNING,
			MatchedModule: true,
			StartTime:     timestamppb.New(baseStartTime),
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_MODULE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m3",
					ModuleScheme:      "flat",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
				},
			},
			TestIdPrefix:   ":m3!flat",
			NextFinerLevel: pb.AggregationLevel_CASE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
				Precluded:     1,
				PrecludedBase: 1,
			},
			ModuleStatus:  pb.TestAggregation_FAILED,
			MatchedModule: true,
			StartTime:     timestamppb.New(baseStartTime),
			EndTime:       timestamppb.New(baseEndTime),
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_MODULE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m4",
					ModuleScheme:      "junit",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
				},
			},
			TestIdPrefix:       ":m4!junit",
			NextFinerLevel:     pb.AggregationLevel_COARSE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{},
			ModuleStatus:       pb.TestAggregation_PENDING,
			MatchedModule:      true,
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_MODULE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m5",
					ModuleScheme:      "junit",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
				},
			},
			TestIdPrefix:       ":m5!junit",
			NextFinerLevel:     pb.AggregationLevel_COARSE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{},
			ModuleStatus:       pb.TestAggregation_SKIPPED,
			MatchedModule:      true,
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_MODULE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m6",
					ModuleScheme:      "junit",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
				},
			},
			TestIdPrefix:       ":m6!junit",
			NextFinerLevel:     pb.AggregationLevel_COARSE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{},
			ModuleStatus:       pb.TestAggregation_CANCELLED,
			MatchedModule:      true,
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_MODULE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m7",
					ModuleScheme:      "junit",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
				},
			},
			TestIdPrefix:       ":m7!junit",
			NextFinerLevel:     pb.AggregationLevel_COARSE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{},
			ModuleStatus:       pb.TestAggregation_FLAKY,
			MatchedModule:      true,
		},
	}
	SetAllVerdictsMatching(result)
	return result
}

func ExpectedModuleAggregationsUIOrder() []*pb.TestAggregation {
	result := ExpectedModuleAggregationsIDOrder()
	// Cancelled sorts before pending and skipped.
	result[3], result[4], result[5] = result[5], result[3], result[4]
	return result
}

func ExpectedCoarseAggregationsIDOrder() []*pb.TestAggregation {
	result := []*pb.TestAggregation{
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_COARSE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m1",
					ModuleScheme:      "junit",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
					CoarseName:        "c1",
				},
			},
			TestIdPrefix:   ":m1!junit:c1",
			NextFinerLevel: pb.AggregationLevel_FINE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
				Failed:     1,
				Flaky:      1,
				Passed:     1,
				Exonerated: 1,
				FailedBase: 2,
				FlakyBase:  1,
				PassedBase: 1,
			},
			StartTime: timestamppb.New(earliestStartTime),
			EndTime:   timestamppb.New(latestEndTime),
			SkippedResultCounts: []*pb.TestAggregation_SkippedReasonCount{
				{Kind: pb.SkippedReason_KIND_UNSPECIFIED, Count: 1},
				{Kind: pb.SkippedReason_DISABLED_AT_DECLARATION, Count: 1},
			},
			FailureResultCounts: []*pb.TestAggregation_FailureReasonCount{
				{Kind: pb.FailureReason_KIND_UNSPECIFIED, Count: 1},
				{Kind: pb.FailureReason_CRASH, Count: 2},
			},
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_COARSE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m1",
					ModuleScheme:      "junit",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
					CoarseName:        "c2",
				},
			},
			TestIdPrefix:   ":m1!junit:c2",
			NextFinerLevel: pb.AggregationLevel_FINE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
				Skipped:     1,
				SkippedBase: 1,
			},
			SkippedResultCounts: []*pb.TestAggregation_SkippedReasonCount{
				{Kind: pb.SkippedReason_DISABLED_AT_DECLARATION, Count: 1},
			},
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_COARSE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m2",
					ModuleScheme:      "noconfig",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
					CoarseName:        "c1",
				},
			},
			TestIdPrefix:   ":m2!noconfig:c1",
			NextFinerLevel: pb.AggregationLevel_FINE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
				ExecutionErrored:     1,
				ExecutionErroredBase: 1,
			},
			StartTime: timestamppb.New(baseStartTime),
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_COARSE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m3",
					ModuleScheme:      "flat",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
					CoarseName:        "",
				},
			},
			TestIdPrefix:   ":m3!flat:",
			NextFinerLevel: pb.AggregationLevel_CASE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
				Precluded:     1,
				PrecludedBase: 1,
			},
			StartTime: timestamppb.New(baseStartTime),
			EndTime:   timestamppb.New(baseEndTime),
		},
	}
	SetAllVerdictsMatching(result)
	return result
}

func ExpectedCoarseAggregationsUIOrder() []*pb.TestAggregation {
	// Modules with failures sort first, then execution errored and precluded.
	result := ExpectedCoarseAggregationsIDOrder()
	result[1], result[2], result[3] = result[2], result[3], result[1]
	return result
}

func ExpectedFineAggregationsIDOrder() []*pb.TestAggregation {
	result := []*pb.TestAggregation{
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_FINE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m1",
					ModuleScheme:      "junit",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
					CoarseName:        "c1",
					FineName:          "f1",
				},
			},
			TestIdPrefix:   ":m1!junit:c1:f1",
			NextFinerLevel: pb.AggregationLevel_CASE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
				Failed:     1,
				Passed:     1,
				FailedBase: 1,
				PassedBase: 1,
			},
			StartTime: timestamppb.New(baseStartTime),
			EndTime:   timestamppb.New(latestEndTime),
			FailureResultCounts: []*pb.TestAggregation_FailureReasonCount{
				{Kind: pb.FailureReason_CRASH, Count: 1},
			},
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_FINE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m1",
					ModuleScheme:      "junit",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
					CoarseName:        "c1",
					FineName:          "f2",
				},
			},
			TestIdPrefix:   ":m1!junit:c1:f2",
			NextFinerLevel: pb.AggregationLevel_CASE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
				Exonerated: 1,
				FailedBase: 1,
			},
			StartTime: timestamppb.New(baseStartTime),
			EndTime:   timestamppb.New(baseEndTime),
			FailureResultCounts: []*pb.TestAggregation_FailureReasonCount{
				{Kind: pb.FailureReason_KIND_UNSPECIFIED, Count: 1},
			},
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_FINE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m1",
					ModuleScheme:      "junit",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
					CoarseName:        "c1",
					FineName:          "f3",
				},
			},
			TestIdPrefix:   ":m1!junit:c1:f3",
			NextFinerLevel: pb.AggregationLevel_CASE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
				Flaky:     1,
				FlakyBase: 1,
			},
			StartTime: timestamppb.New(earliestStartTime),
			EndTime:   timestamppb.New(baseEndTime),
			SkippedResultCounts: []*pb.TestAggregation_SkippedReasonCount{
				{Kind: pb.SkippedReason_KIND_UNSPECIFIED, Count: 1},
				{Kind: pb.SkippedReason_DISABLED_AT_DECLARATION, Count: 1},
			},
			FailureResultCounts: []*pb.TestAggregation_FailureReasonCount{
				{Kind: pb.FailureReason_CRASH, Count: 1},
			},
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_FINE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m1",
					ModuleScheme:      "junit",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
					CoarseName:        "c2",
					FineName:          "f1",
				},
			},
			TestIdPrefix:   ":m1!junit:c2:f1",
			NextFinerLevel: pb.AggregationLevel_CASE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
				Skipped:     1,
				SkippedBase: 1,
			},
			SkippedResultCounts: []*pb.TestAggregation_SkippedReasonCount{
				{Kind: pb.SkippedReason_DISABLED_AT_DECLARATION, Count: 1},
			},
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_FINE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m2",
					ModuleScheme:      "noconfig",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
					CoarseName:        "c1",
					FineName:          "f1",
				},
			},
			TestIdPrefix:   ":m2!noconfig:c1:f1",
			NextFinerLevel: pb.AggregationLevel_CASE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
				ExecutionErrored:     1,
				ExecutionErroredBase: 1,
			},
			StartTime: timestamppb.New(baseStartTime),
		},
		{
			Id: &pb.TestIdentifierPrefix{
				Level: pb.AggregationLevel_FINE,
				Id: &pb.TestIdentifier{
					ModuleName:        "m3",
					ModuleScheme:      "flat",
					ModuleVariant:     pbutil.Variant("key", "value"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("key", "value")),
					CoarseName:        "",
					FineName:          "",
				},
			},
			TestIdPrefix:   ":m3!flat::",
			NextFinerLevel: pb.AggregationLevel_CASE,
			TotalVerdictCounts: &pb.TestAggregation_VerdictCounts{
				Precluded:     1,
				PrecludedBase: 1,
			},
			StartTime: timestamppb.New(baseStartTime),
			EndTime:   timestamppb.New(baseEndTime),
		},
	}
	SetAllVerdictsMatching(result)
	return result
}

func ExpectedFineAggregationsUIOrder() []*pb.TestAggregation {
	result := ExpectedFineAggregationsIDOrder()
	// Modules with failures sort first, then execution errored and precluded,
	// then flaky, then exonerations.
	result[1], result[2], result[3], result[4], result[5] = result[4], result[5], result[2], result[1], result[3]
	return result
}
