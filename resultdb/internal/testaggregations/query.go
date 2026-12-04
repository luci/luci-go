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
	"bytes"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"cloud.google.com/go/spanner"
	"google.golang.org/api/iterator"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/grpc/appstatus"
	"go.chromium.org/luci/server/span"

	"go.chromium.org/luci/resultdb/internal/config"
	"go.chromium.org/luci/resultdb/internal/pagination"
	"go.chromium.org/luci/resultdb/internal/permissions"
	"go.chromium.org/luci/resultdb/internal/rootinvocations"
	"go.chromium.org/luci/resultdb/internal/spanutil"
	"go.chromium.org/luci/resultdb/internal/testresultsv2"
	"go.chromium.org/luci/resultdb/pbutil"
	pb "go.chromium.org/luci/resultdb/proto/v1"
)

// SingleLevelQuery represents a query for a single level of test aggregations.
type SingleLevelQuery struct {
	// The root invocation.
	RootInvocationID rootinvocations.ID
	// The level of test aggregation to query.
	Level pb.AggregationLevel
	// The prefix of test identifiers to filter by. Optional.
	TestPrefixFilter *pb.TestIdentifierPrefix
	// An AIP-160 filter expression used to search for test results and modules. Optional.
	// See TestAggregationPredicate.contents_filter for details.
	//
	// For test results matching, see the filter implementation in `testresultsv2` package
	// for details.
	// For module matching, see module_filter.go in this package for details.
	//
	// The filter is validated against the test result filter schema. If features
	// are used from the test result filter schema which are not supported by the
	// module filter schema, it is assumed that the user is filtering to test results
	// and no modules will match directly.
	ContentsFilter string
	// A status filter to apply to the test verdicts and modules. Optional.
	StatusFilter *pb.TestAggregationPredicate_StatusFilter
	// The access the caller has to the root invocation.
	Access permissions.RootInvocationAccess
	// The number of test aggregations to return per page.
	PageSize int
	// Whether to use UI sort order, i.e. by ui_priority first, instead of by test ID.
	// This incurs a performance penalty, as results are not returned in table order.
	Order Ordering
}

// Fetch fetches a page of test aggregations.
func (q *SingleLevelQuery) Fetch(ctx context.Context, pageToken string) ([]*pb.TestAggregation, string, error) {
	var results []*pb.TestAggregation
	nextPageToken, err := q.Run(ctx, pageToken, func(ta *pb.TestAggregation) error {
		results = append(results, ta)
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	return results, nextPageToken, nil
}

// Run queries test aggregations for a given root invocation, calling the given row callback
// for each row. To stop iteration early, the callback should return iterator.Done.
func (q *SingleLevelQuery) Run(ctx context.Context, pageToken string, rowCallback func(*pb.TestAggregation) error) (string, error) {
	// Build SQL query based on level and prefix.
	st, separateTotals, err := q.buildQuery(pageToken)
	if err != nil {
		return "", err
	}
	cfg, err := config.Service(ctx)
	if err != nil {
		return "", err
	}

	// If you need to dump the query for debugging:
	// fmt.Printf("Query: %s\n", st.SQL)

	var lastResult *pb.TestAggregation
	var lastUIPriority int64
	var b spanutil.Buffer
	var rowsSeen int

	query := span.Query(ctx, st)
	err = query.Do(func(row *spanner.Row) error {
		prefix := &pb.TestIdentifierPrefix{
			Level: q.Level,
			Id:    &pb.TestIdentifier{},
		}
		// Preserve the original variant slice, to distinguish nil (masked) from empty.
		// b.FromSpanner treats both the same, in part because legacy writes prior to
		// the introduction of the TestResultsV2 and WorkUnits data model might do either.
		var variant []string
		var uiPriority int64
		var moduleStatus int64
		var moduleMatches bool
		var moduleStatusCounts moduleStatusCounts
		var startTime, endTime *timestamppb.Timestamp
		var reasonCounts resultReasonCounts
		var totalVerdictCounts verdictCounts
		// Counts of verdicts which match the test filter criteria.
		var matchedVerdictCounts verdictCounts
		var nextFinerLevel pb.AggregationLevel
		var columns []interface{}

		switch q.Level {
		case pb.AggregationLevel_INVOCATION:
			columns = columnsForModuleCounts(&moduleStatusCounts)
			columns = append(columns, &startTime, &endTime)
			columns = append(columns, columnsForReasonCounts(&reasonCounts)...)
			columns = append(columns, columnsForVerdictCounts(&matchedVerdictCounts)...)
			if separateTotals {
				columns = append(columns, columnsForVerdictCounts(&totalVerdictCounts)...)
			}
			err := b.FromSpanner(row, columns...)
			if err != nil {
				return err
			}
			nextFinerLevel = pb.AggregationLevel_MODULE
		case pb.AggregationLevel_MODULE:
			columns = []interface{}{
				&prefix.Id.ModuleName,
				&prefix.Id.ModuleScheme,
				&prefix.Id.ModuleVariantHash,
				&variant,
				&uiPriority,
				&moduleStatus,
				&moduleMatches,
				&startTime,
				&endTime,
			}
			columns = append(columns, columnsForReasonCounts(&reasonCounts)...)
			columns = append(columns, columnsForVerdictCounts(&matchedVerdictCounts)...)
			if separateTotals {
				columns = append(columns, columnsForVerdictCounts(&totalVerdictCounts)...)
			}
			err := b.FromSpanner(row, columns...)
			if err != nil {
				return err
			}
			nextFinerLevel = findNextFinerLevel(cfg, prefix.Id.ModuleScheme, q.Level)
		case pb.AggregationLevel_COARSE:
			columns = []interface{}{
				&prefix.Id.ModuleName,
				&prefix.Id.ModuleScheme,
				&prefix.Id.ModuleVariantHash,
				&prefix.Id.CoarseName,
				&variant,
				&uiPriority,
				&startTime,
				&endTime,
			}
			columns = append(columns, columnsForReasonCounts(&reasonCounts)...)
			columns = append(columns, columnsForVerdictCounts(&matchedVerdictCounts)...)
			if separateTotals {
				columns = append(columns, columnsForVerdictCounts(&totalVerdictCounts)...)
			}
			err := b.FromSpanner(row, columns...)
			if err != nil {
				return err
			}
			nextFinerLevel = findNextFinerLevel(cfg, prefix.Id.ModuleScheme, q.Level)
		case pb.AggregationLevel_FINE:
			columns = []interface{}{
				&prefix.Id.ModuleName,
				&prefix.Id.ModuleScheme,
				&prefix.Id.ModuleVariantHash,
				&prefix.Id.CoarseName,
				&prefix.Id.FineName,
				&variant,
				&uiPriority,
				&startTime,
				&endTime,
			}
			columns = append(columns, columnsForReasonCounts(&reasonCounts)...)
			columns = append(columns, columnsForVerdictCounts(&matchedVerdictCounts)...)
			if separateTotals {
				columns = append(columns, columnsForVerdictCounts(&totalVerdictCounts)...)
			}
			err := b.FromSpanner(row, columns...)
			if err != nil {
				return err
			}
			nextFinerLevel = pb.AggregationLevel_CASE
		default:
			return fmt.Errorf("unknown aggregation level: %v", q.Level)
		}

		if variant != nil {
			prefix.Id.ModuleVariant, err = pbutil.VariantFromStrings(variant)
			if err != nil {
				return err
			}
		}

		if !separateTotals {
			// If there is no search criteria, so all verdicts match.
			totalVerdictCounts = matchedVerdictCounts
		}

		agg := &pb.TestAggregation{
			Id:                   prefix,
			TestIdPrefix:         pbutil.EncodeTestIDPrefix(prefix),
			NextFinerLevel:       nextFinerLevel,
			TotalVerdictCounts:   toVerdictCountsProto(totalVerdictCounts),
			MatchedVerdictCounts: toVerdictCountsProto(matchedVerdictCounts),
			StartTime:            startTime,
			EndTime:              endTime,
		}
		agg.SkippedResultCounts, agg.FailureResultCounts = toReasonCountsProtos(reasonCounts)
		if q.Level == pb.AggregationLevel_MODULE {
			agg.MatchedModule = moduleMatches
			agg.ModuleStatus = pb.TestAggregation_ModuleStatus(moduleStatus)
		}
		if q.Level == pb.AggregationLevel_INVOCATION {
			agg.ModuleStatusCounts = &pb.TestAggregation_ModuleStatusCounts{
				Failed:    int32(moduleStatusCounts.Failed),
				Running:   int32(moduleStatusCounts.Running),
				Pending:   int32(moduleStatusCounts.Pending),
				Cancelled: int32(moduleStatusCounts.Cancelled),
				Flaky:     int32(moduleStatusCounts.Flaky),
				Succeeded: int32(moduleStatusCounts.Succeeded),
				Skipped:   int32(moduleStatusCounts.Skipped),
			}
		}
		lastResult = agg
		lastUIPriority = uiPriority
		if err := rowCallback(agg); err != nil {
			return err
		}
		rowsSeen++
		return nil
	})
	if err != nil && !errors.Is(err, iterator.Done) {
		return "", err
	}
	// We had fewer rows than the page size and we didn't stop iteration early.
	if rowsSeen < q.PageSize && err == nil {
		// There are no more groups to query.
		return "", nil
	}

	var nextPageToken string
	if lastResult != nil {
		nextPageToken = q.makePageToken(lastResult, lastUIPriority)
	} else {
		// If there are no more groups, the page token is empty to signal end of iteration.
		nextPageToken = ""
	}
	return nextPageToken, nil
}

// findNextFinerLevel finds the next finer aggregation level that would be
// useful to query for the given aggregation level and scheme.
// Because not all schemes use all levels of the test hierarchy, it makes sense
// to skip some levels, especially when drilling-down into aggregations on the
// UI.
func findNextFinerLevel(cfg *config.CompiledServiceConfig, scheme string, currentLevel pb.AggregationLevel) pb.AggregationLevel {
	// Try to lookup the config for the scheme.
	// Note that this may be nil if the scheme is no longer configured;
	// in that case we only want to go to the next finer level.
	schemeConfig := cfg.Schemes[scheme]

	// Go to the next finer level if we can.
	nextLevel := currentLevel
	if currentLevel <= pb.AggregationLevel_FINE {
		nextLevel++
	}
	// If the scheme is configured, and the coarse-level is not used by the scheme,
	// advance past it.
	if nextLevel == pb.AggregationLevel_COARSE && (schemeConfig != nil && schemeConfig.Coarse == nil) {
		nextLevel = pb.AggregationLevel_FINE
	}
	// If the scheme is configured, and the fine-level is not used by the scheme,
	// advance past it.
	if nextLevel == pb.AggregationLevel_FINE && (schemeConfig != nil && schemeConfig.Fine == nil) {
		nextLevel = pb.AggregationLevel_CASE
	}
	return nextLevel
}

func (q *SingleLevelQuery) buildQuery(pageToken string) (stmt spanner.Statement, returningSeparateTotals bool, err error) {
	params := map[string]any{
		"shards":        q.RootInvocationID.AllShardIDs(),
		"pageSize":      q.PageSize,
		"upgradeRealms": q.Access.Realms,
	}

	wherePrefixClause := "TRUE"
	if q.TestPrefixFilter != nil {
		if q.TestPrefixFilter.Level > q.Level {
			return spanner.Statement{}, false, errors.Fmt("prefix filter: got %v, but must be equal to or coarser than the queried aggregation level %v", q.TestPrefixFilter.Level, q.Level)
		}
		clause, err := testresultsv2.PrefixWhereClause(q.TestPrefixFilter, params)
		if err != nil {
			return spanner.Statement{}, false, errors.Fmt("test_prefix_filter: %w", err)
		}
		wherePrefixClause = "(" + clause + ")"
	}

	hasVerdictFilter := false
	testResultFilterClause := ""
	moduleFilterClause := "(TRUE)"
	if q.ContentsFilter != "" {
		clause, additionalParams, err := testresultsv2.WhereClause(q.ContentsFilter, "TR", "trsc_")
		if err != nil {
			return spanner.Statement{}, false, errors.Fmt("contains_test_result_filter: %w", err)
		}
		for _, p := range additionalParams {
			// All parameters should be prefixed by "ctrf" so should not conflict with existing parameters.
			params[p.Name] = p.Value
		}
		testResultFilterClause = "(" + clause + ")"
		hasVerdictFilter = true

		moduleClause, additionalParams, err := moduleWhereClause(q.ContentsFilter, "", "msc_")
		if err != nil {
			// Because the filter is valid for test results, it is considered valid, even if it does
			// not match the schema for a module filter. In this case, it just matches no modules.
			moduleFilterClause = "(FALSE)"
		} else {
			for _, p := range additionalParams {
				// All parameters should be prefixed by "ctrf" so should not conflict with existing parameters.
				params[p.Name] = p.Value
			}
			moduleFilterClause = "(" + moduleClause + ")"
		}
	}

	verdictStatusFilterClause := "TRUE"
	moduleStatusFilterClause := "TRUE"
	if q.StatusFilter != nil {
		var err error
		verdictStatusFilterClause, err = whereVerdictStatusClause(q.StatusFilter.VerdictEffectiveStatus, params)
		if err != nil {
			return spanner.Statement{}, false, errors.Fmt("status_filter: verdict_effective_status: %w", err)
		}
		hasVerdictFilter = true

		moduleStatusFilterClause, err = whereModuleStatusFilter(q.StatusFilter.ModuleStatus, params)
		if err != nil {
			return spanner.Statement{}, false, errors.Fmt("status_filter: module_status: %w", err)
		}
	}

	paginationClause := "TRUE"
	if pageToken != "" {
		clause, err := whereAfterPageToken(q.Level, q.Order, pageToken, params)
		if err != nil {
			return spanner.Statement{}, false, appstatus.Attachf(err, codes.InvalidArgument, "page_token: invalid page token")
		}
		paginationClause = "(" + clause + ")"
	}

	templateParams := templateParameters{
		AggregateColumns:          groupingColumns(q.Level),
		OrderByColumns:            orderByColumns(q.Order, q.Level),
		WherePrefixClause:         wherePrefixClause,
		TestResultFilterClause:    testResultFilterClause,
		ModuleFilterClause:        moduleFilterClause,
		VerdictStatusFilterClause: verdictStatusFilterClause,
		ModuleStatusFilterClause:  moduleStatusFilterClause,
		ReturnTotalCounts:         hasVerdictFilter, // Return separate matched and total counts if any verdict filters are present.
		PaginationClause:          paginationClause,
		FullAccess:                q.Access.Level == permissions.FullAccess,
		ResultStatuses: testResultStatusDefinitions{
			Passed:           int64(pb.TestResult_PASSED),
			Failed:           int64(pb.TestResult_FAILED),
			Skipped:          int64(pb.TestResult_SKIPPED),
			ExecutionErrored: int64(pb.TestResult_EXECUTION_ERRORED),
			Precluded:        int64(pb.TestResult_PRECLUDED),
		},
		VerdictStatuses: verdictStatusDefinitions{
			Flaky:            int64(pb.TestVerdict_FLAKY),
			Passed:           int64(pb.TestVerdict_PASSED),
			Failed:           int64(pb.TestVerdict_FAILED),
			Skipped:          int64(pb.TestVerdict_SKIPPED),
			ExecutionErrored: int64(pb.TestVerdict_EXECUTION_ERRORED),
			Precluded:        int64(pb.TestVerdict_PRECLUDED),
		},
		WorkUnitStatuses: workUnitStatusDefinitions{
			Pending:   int64(pb.WorkUnit_PENDING),
			Running:   int64(pb.WorkUnit_RUNNING),
			Succeeded: int64(pb.WorkUnit_SUCCEEDED),
			Skipped:   int64(pb.WorkUnit_SKIPPED),
			Failed:    int64(pb.WorkUnit_FAILED),
			Cancelled: int64(pb.WorkUnit_CANCELLED),
		},
		ModuleStatuses: moduleStatusDefinitions{
			Unspecified: int64(pb.TestAggregation_MODULE_STATUS_UNSPECIFIED),
			Pending:     int64(pb.TestAggregation_PENDING),
			Running:     int64(pb.TestAggregation_RUNNING),
			Flaky:       int64(pb.TestAggregation_FLAKY),
			Succeeded:   int64(pb.TestAggregation_SUCCEEDED),
			Skipped:     int64(pb.TestAggregation_SKIPPED),
			Failed:      int64(pb.TestAggregation_FAILED),
			Cancelled:   int64(pb.TestAggregation_CANCELLED),
		},
		SkippedReasonKinds: skippedReasonKinds,
		FailureReasonKinds: failureReasonKinds,
	}
	templateName := ""
	switch q.Level {
	case pb.AggregationLevel_INVOCATION:
		templateName = "invocation"
	case pb.AggregationLevel_MODULE:
		templateName = "modules"
	case pb.AggregationLevel_COARSE, pb.AggregationLevel_FINE:
		templateName = "coarseOrFine"
	default:
		return spanner.Statement{}, false, errors.Fmt("unsupported aggregation level: %v", q.Level)
	}

	stmt, err = genStatement(templateName, templateParams, params)
	if err != nil {
		return spanner.Statement{}, false, errors.Fmt("generate query SQL statement: %w", err)
	}
	return stmt, hasVerdictFilter, nil
}

// queryTmpl is a set of templates that generate the SQL statements used
// by Query type.
var queryTmpl = template.Must(template.New("").Parse(`
-- We do not use WITH clauses below as Spanner query optimizer does not optimize
-- across WITH clause/CTE boundaries and this results in suboptimal query plans. Instead
-- we use templates to include the nested SQL statements.
{{define "Exonerations"}}
				-- Exonerated test IDs.
				SELECT
					RootInvocationShardId, ModuleName, ModuleScheme, ModuleVariantHash, T1CoarseName, T2FineName, T3CaseName
				FROM TestExonerationsV2
				WHERE (RootInvocationShardId IN UNNEST(@shards)) AND {{.WherePrefixClause}}
				-- A given full test identifier will only appear in one shard, so we include RootInvocationShardId
				-- in the group by to improve performance (this makes the GROUP BY columns a primary key prefix).
				GROUP BY RootInvocationShardId, ModuleName, ModuleScheme, ModuleVariantHash, T1CoarseName, T2FineName, T3CaseName
{{end}}
{{define "TestResults"}}
				-- Test Results.
				SELECT
					* EXCEPT (ModuleVariant, Tags, TestMetadataName, TestMetadataLocationRepo, TestMetadataLocationFileName),
				-- Provide masked versions of fields to support filtering on them in the query one level up.
				{{if eq .FullAccess true}}
					-- Directly alias the columns if full access is granted. This can provide
					-- a performance boost as predicates can be pushed down to the storage layer.
					ModuleVariant AS ModuleVariantMasked,
					Tags AS TagsMasked,
					TestMetadataName AS TestMetadataNameMasked,
					TestMetadataLocationRepo AS TestMetadataLocationRepoMasked,
					TestMetadataLocationFileName AS TestMetadataLocationFileNameMasked,
				{{else}}
					-- User has limited acccess by default.
					IF(Realm IN UNNEST(@upgradeRealms), ModuleVariant, NULL) AS ModuleVariantMasked,
					IF(Realm IN UNNEST(@upgradeRealms), Tags, NULL) AS TagsMasked,
					IF(Realm IN UNNEST(@upgradeRealms), TestMetadataName, NULL) AS TestMetadataNameMasked,
					IF(Realm IN UNNEST(@upgradeRealms), TestMetadataLocationRepo, NULL) AS TestMetadataLocationRepoMasked,
					IF(Realm IN UNNEST(@upgradeRealms), TestMetadataLocationFileName, NULL) AS TestMetadataLocationFileNameMasked,
				{{end}}
				FROM TestResultsV2
				WHERE (RootInvocationShardId IN UNNEST(@shards)) AND {{.WherePrefixClause}}
{{end}}
{{define "Verdicts"}}
			-- Verdicts.
			SELECT
				RootInvocationShardId,
				ModuleName,	ModuleScheme, ModuleVariantHash, T1CoarseName, T2FineName, T3CaseName,
				ANY_VALUE(ModuleVariantMasked) AS ModuleVariantMasked,
				-- Compute base verdict status.
				(CASE
					WHEN COUNTIF(TR.StatusV2 = {{.ResultStatuses.Passed}}) = 0 AND COUNTIF(TR.StatusV2 = {{.ResultStatuses.Failed}}) > 0 THEN {{.VerdictStatuses.Failed}} -- Failed
					WHEN COUNTIF(TR.StatusV2 = {{.ResultStatuses.Passed}}) > 0 AND COUNTIF(TR.StatusV2 = {{.ResultStatuses.Failed}}) > 0 THEN {{.VerdictStatuses.Flaky}} -- Flaky
					WHEN COUNTIF(TR.StatusV2 = {{.ResultStatuses.Passed}}) > 0 AND COUNTIF(TR.StatusV2 = {{.ResultStatuses.Failed}}) = 0 THEN {{.VerdictStatuses.Passed}} -- Passed
					-- If we fall through to the cases below, we know that Count(Pass) = 0 AND Count(Fail) = 0.
					WHEN COUNTIF(TR.StatusV2 = {{.ResultStatuses.Skipped}}) > 0 THEN {{.VerdictStatuses.Skipped}} -- Skipped
					-- If we fall through to the cases below, we know that Count(Skip) = 0.
					WHEN COUNTIF(TR.StatusV2 = {{.ResultStatuses.ExecutionErrored}}) > 0 THEN {{.VerdictStatuses.ExecutionErrored}} -- Execution Errored
					-- If we fall through here, we know that Count(ExecutionErrored) = 0. Therefore the only
					-- results we have must be precluded results.
					ELSE {{.VerdictStatuses.Precluded}} -- Precluded
					END) AS VerdictStatus,
				ANY_VALUE(E.T3CaseName IS NOT NULL) AS IsExonerated,
				-- Earliest start and latest end time of the test results. A result without
				-- a start time or duration does not contribute to the end time.
				MIN(TR.StartTime) AS StartTime,
				MAX(TIMESTAMP_ADD(TR.StartTime, INTERVAL TR.RunDurationNanos NANOSECOND)) AS EndTime,
				-- Counts of skipped and failed test results by reason kind. Results
				-- without a reason are counted as KIND_UNSPECIFIED (0).
			{{range .SkippedReasonKinds}}
				COUNTIF(TR.StatusV2 = {{$.ResultStatuses.Skipped}} AND IFNULL(TR.SkippedReasonKind, 0) = {{.}}) AS SkippedResultsKind{{.}},
			{{end}}
			{{range .FailureReasonKinds}}
				COUNTIF(TR.StatusV2 = {{$.ResultStatuses.Failed}} AND IFNULL(TR.FailureReasonKind, 0) = {{.}}) AS FailedResultsKind{{.}},
			{{end}}
			{{if ne .TestResultFilterClause ""}}
				LOGICAL_OR({{.TestResultFilterClause}}) AS ContainsTestResultMatchingFilter,
			{{else}}
				TRUE AS ContainsTestResultMatchingFilter,
			{{end}}
			FROM ({{template "TestResults" .}}
			) TR
			LEFT JOIN@{JOIN_METHOD=MERGE_JOIN} ({{template "Exonerations" .}}
			-- A given full test identifier will only appear in one shard, so we include RootInvocationShardId
			-- in the join key to improve performance.
			) E USING (RootInvocationShardId, ModuleName, ModuleScheme, ModuleVariantHash, T1CoarseName, T2FineName, T3CaseName)
			-- A given full test identifier will only appear in one shard, so we include RootInvocationShardId
			-- in the group by to improve performance (this makes the GROUP BY columns a primary key prefix).
			GROUP BY RootInvocationShardId, ModuleName, ModuleScheme, ModuleVariantHash, T1CoarseName, T2FineName, T3CaseName
{{end}}
{{define "VerdictsWithMatching"}}
			-- Verdicts with filter matching.
			SELECT
				*,
				-- If the verdict matches all filter criteria.
				ContainsTestResultMatchingFilter AND ({{.VerdictStatusFilterClause}}) AS TestMatches,
			FROM ({{template "Verdicts" .}}
			)
{{end}}
{{define "TestAggregationsByShard"}}
    -- Test aggregations, grouped by shard. This allows most aggregation to occur in parallel on each
		-- shard before the results are combined via a distributed union.
		SELECT
			RootInvocationShardId,
		{{if ne .AggregateColumns ""}}
			{{.AggregateColumns}},
			ANY_VALUE(ModuleVariantMasked) AS ModuleVariantMasked,
		{{end}}
			LOGICAL_OR(ContainsTestResultMatchingFilter) AS ContainsTestResultMatchingFilter,
			MIN(StartTime) AS StartTime,
			MAX(EndTime) AS EndTime,
		{{range .SkippedReasonKinds}}
			SUM(SkippedResultsKind{{.}}) AS SkippedResultsKind{{.}},
		{{end}}
		{{range .FailureReasonKinds}}
			SUM(FailedResultsKind{{.}}) AS FailedResultsKind{{.}},
		{{end}}
			COUNTIF(TestMatches) AS TestsMatching,
			COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.Passed}}) AS TestsMatchingAndPassed,
			COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.Failed}} AND NOT IsExonerated) AS TestsMatchingAndFailed,
			COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.Flaky}} AND NOT IsExonerated) AS TestsMatchingAndFlaky,
			COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.Skipped}}) AS TestsMatchingAndSkipped,
			COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.ExecutionErrored}} AND NOT IsExonerated) AS TestsMatchingAndExecutionErrored,
			COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.Precluded}} AND NOT IsExonerated) AS TestsMatchingAndPrecluded,
			COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.Failed}} AND IsExonerated) AS TestsMatchingAndFailedExonerated,
			COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.Flaky}} AND IsExonerated) AS TestsMatchingAndFlakyExonerated,
			COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.ExecutionErrored}} AND IsExonerated) AS TestsMatchingAndExecutionErroredExonerated,
			COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.Precluded}} AND IsExonerated) AS TestsMatchingAndPrecludedExonerated,
		{{if .ReturnTotalCounts}}
			COUNTIF(VerdictStatus = {{.VerdictStatuses.Passed}}) AS TestsPassed,
			COUNTIF(VerdictStatus = {{.VerdictStatuses.Failed}} AND NOT IsExonerated) AS TestsFailed,
			COUNTIF(VerdictStatus = {{.VerdictStatuses.Flaky}} AND NOT IsExonerated) AS TestsFlaky,
			COUNTIF(VerdictStatus = {{.VerdictStatuses.Skipped}}) AS TestsSkipped,
			COUNTIF(VerdictStatus = {{.VerdictStatuses.ExecutionErrored}} AND NOT IsExonerated) AS TestsExecutionErrored,
			COUNTIF(VerdictStatus = {{.VerdictStatuses.Precluded}} AND NOT IsExonerated) AS TestsPrecluded,
			COUNTIF(VerdictStatus = {{.VerdictStatuses.Failed}} AND IsExonerated) AS TestsFailedExonerated,
			COUNTIF(VerdictStatus = {{.VerdictStatuses.Flaky}} AND IsExonerated) AS TestsFlakyExonerated,
			COUNTIF(VerdictStatus = {{.VerdictStatuses.ExecutionErrored}} AND IsExonerated) AS TestsExecutionErroredExonerated,
			COUNTIF(VerdictStatus = {{.VerdictStatuses.Precluded}} AND IsExonerated) AS TestsPrecludedExonerated,
		{{end}}
			-- UIPriority is used to sort aggregations in the UI.
			-- Currently, the UI prefers to prioritise only based on verdicts which match the search criteria.
			(CASE
				-- Has blocking failures: priority 100
				WHEN COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.Failed}} AND NOT IsExonerated) > 0 THEN 100
				-- Has blocking test execution errors: priority 70
				WHEN COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.ExecutionErrored}} AND NOT IsExonerated) > 0 THEN 70
				-- Has blocking precluded results (will typically overlap with module error): priority 70
				WHEN COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.Precluded}} AND NOT IsExonerated) > 0 THEN 70
				-- Has non-exonerated flakes: priority 30
				WHEN COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.Flaky}} AND NOT IsExonerated) > 0 THEN 30
				-- Has exonerations: priority 10
				WHEN COUNTIF(TestMatches AND VerdictStatus = {{.VerdictStatuses.Failed}} AND IsExonerated) > 0 THEN 10
				-- Else: only passes or skips or not matching: priority 0
				ELSE 0
				END) AS UIPriority
		FROM ({{template "VerdictsWithMatching" .}}
		)
		GROUP BY RootInvocationShardId{{if ne .AggregateColumns ""}}, {{.AggregateColumns}}{{end}}
{{end}}
{{define "TestAggregations"}}
	-- Test aggregations.
	SELECT
	{{if ne .AggregateColumns ""}}
		{{.AggregateColumns}},
		ANY_VALUE(ModuleVariantMasked) AS ModuleVariantMasked,
	{{end}}
		MAX(UIPriority) AS UIPriority,
		-- COALESCE required as if there are no rows, LOGICAL_OR will return NULL.
		COALESCE(LOGICAL_OR(ContainsTestResultMatchingFilter), FALSE) AS ContainsTestResultMatchingFilter,
		MIN(StartTime) AS StartTime,
		MAX(EndTime) AS EndTime,
		-- Result counts by reason kind.
		-- COALESCE required as if there are no rows, SUM will return NULL.
	{{range .SkippedReasonKinds}}
		COALESCE(SUM(SkippedResultsKind{{.}}), 0) AS SkippedResultsKind{{.}},
	{{end}}
	{{range .FailureReasonKinds}}
		COALESCE(SUM(FailedResultsKind{{.}}), 0) AS FailedResultsKind{{.}},
	{{end}}
		-- Matched verdict counts, should always be returned as they can be filtered on.
		-- COALESCE required as if there are no rows, SUM will return NULL.
		COALESCE(SUM(TestsMatching), 0) AS TestsMatching,
		COALESCE(SUM(TestsMatchingAndPassed), 0) AS TestsMatchingAndPassed,
		COALESCE(SUM(TestsMatchingAndFailed), 0) AS TestsMatchingAndFailed,
		COALESCE(SUM(TestsMatchingAndFlaky), 0) AS TestsMatchingAndFlaky,
		COALESCE(SUM(TestsMatchingAndSkipped), 0) AS TestsMatchingAndSkipped,
		COALESCE(SUM(TestsMatchingAndExecutionErrored), 0) AS TestsMatchingAndExecutionErrored,
		COALESCE(SUM(TestsMatchingAndPrecluded), 0) AS TestsMatchingAndPrecluded,
		COALESCE(SUM(TestsMatchingAndFailedExonerated), 0) AS TestsMatchingAndFailedExonerated,
		COALESCE(SUM(TestsMatchingAndFlakyExonerated), 0) AS TestsMatchingAndFlakyExonerated,
		COALESCE(SUM(TestsMatchingAndExecutionErroredExonerated), 0) AS TestsMatchingAndExecutionErroredExonerated,
		COALESCE(SUM(TestsMatchingAndPrecludedExonerated), 0) AS TestsMatchingAndPrecludedExonerated,
	{{if .ReturnTotalCounts}}
		-- Total verdict counts. As there is a verdict filter, these may differ from the
		-- matched verdict counts, so should be returned separately.
		-- COALESCE required as if there are no rows, SUM will return NULL.
		COALESCE(SUM(TestsPassed), 0) AS TestsPassed,
		COALESCE(SUM(TestsFailed), 0) AS TestsFailed,
		COALESCE(SUM(TestsFlaky), 0) AS TestsFlaky,
		COALESCE(SUM(TestsSkipped), 0) AS TestsSkipped,
		COALESCE(SUM(TestsExecutionErrored), 0) AS TestsExecutionErrored,
		COALESCE(SUM(TestsPrecluded), 0) AS TestsPrecluded,
		COALESCE(SUM(TestsFailedExonerated), 0) AS TestsFailedExonerated,
		COALESCE(SUM(TestsFlakyExonerated), 0) AS TestsFlakyExonerated,
		COALESCE(SUM(TestsExecutionErroredExonerated), 0) AS TestsExecutionErroredExonerated,
		COALESCE(SUM(TestsPrecludedExonerated), 0) AS TestsPrecludedExonerated,
	{{end}}
	FROM ({{template "TestAggregationsByShard" .}}
	)
	{{if ne .AggregateColumns ""}}GROUP BY {{.AggregateColumns}}{{end}}
{{end}}
{{define "ModuleShards"}}
			-- Module shards.
			SELECT
				ModuleName,
				ModuleScheme,
				ModuleVariantHash,
			{{if eq .FullAccess true}}
				ANY_VALUE(ModuleVariant) AS ModuleVariantMasked,
			{{else}}
				-- User has limited acccess by default.
				ANY_VALUE(IF(Realm IN UNNEST(@upgradeRealms), ModuleVariant, NULL)) AS ModuleVariantMasked,
			{{end}}
				ModuleShardKey,
				-- Aggregate from top-level work units to shards.
				-- FLAKY > SUCCEEDED > RUNNING > PENDING > SKIPPED > FAILED > CANCELLED.
				(CASE
					WHEN COUNTIF(State = {{.WorkUnitStatuses.Succeeded}}) > 0
						AND COUNTIF(State = {{.WorkUnitStatuses.Failed}}) > 0 THEN {{.ModuleStatuses.Flaky}}
					WHEN COUNTIF(State = {{.WorkUnitStatuses.Succeeded}}) > 0 THEN {{.ModuleStatuses.Succeeded}}
					WHEN COUNTIF(State = {{.WorkUnitStatuses.Running}}) > 0 THEN {{.ModuleStatuses.Running}}
					WHEN COUNTIF(State = {{.WorkUnitStatuses.Pending}}) > 0 THEN {{.ModuleStatuses.Pending}}
					WHEN COUNTIF(State = {{.WorkUnitStatuses.Skipped}}) > 0 THEN {{.ModuleStatuses.Skipped}}
					WHEN COUNTIF(State = {{.WorkUnitStatuses.Failed}}) > 0 THEN {{.ModuleStatuses.Failed}}
					ELSE {{.ModuleStatuses.Cancelled}}
					END) AS ShardStatus
			FROM WorkUnits
			WHERE RootInvocationShardId IN UNNEST(@shards)
				AND ModuleInheritanceStatus = 2 -- Top-level module work unit.
				AND {{.WherePrefixClause}}
			GROUP BY ModuleName, ModuleScheme, ModuleVariantHash, ModuleShardKey
{{end}}
{{define "ModuleSummaries"}}
		-- Module summaries.
		SELECT
			ModuleName,
			ModuleScheme,
			ModuleVariantHash,
			ANY_VALUE(ModuleVariantMasked) AS ModuleVariantMasked,
			-- Aggregate from shards to modules.
			-- FAILED > RUNNING > PENDING > CANCELLED > FLAKY > SUCCEEDED > SKIPPED.
			(CASE
				WHEN COUNTIF(ShardStatus = {{.ModuleStatuses.Failed}}) > 0 THEN {{.ModuleStatuses.Failed}}
				WHEN COUNTIF(ShardStatus = {{.ModuleStatuses.Running}}) > 0 THEN {{.ModuleStatuses.Running}}
				WHEN COUNTIF(ShardStatus = {{.ModuleStatuses.Pending}}) > 0 THEN {{.ModuleStatuses.Pending}}
				WHEN COUNTIF(ShardStatus = {{.ModuleStatuses.Cancelled}}) > 0 THEN {{.ModuleStatuses.Cancelled}}
				WHEN COUNTIF(ShardStatus = {{.ModuleStatuses.Flaky}}) > 0 THEN {{.ModuleStatuses.Flaky}}
				WHEN COUNTIF(ShardStatus = {{.ModuleStatuses.Succeeded}}) > 0 THEN {{.ModuleStatuses.Succeeded}}
				ELSE {{.ModuleStatuses.Skipped}}
				END) AS ModuleStatus,
			(CASE
				-- Module failed: priority 70.
				WHEN COUNTIF(ShardStatus = {{.ModuleStatuses.Failed}}) > 0 THEN 70
				-- Module running: priority 0
				WHEN COUNTIF(ShardStatus = {{.ModuleStatuses.Running}}) > 0 THEN 0
				-- Module pending: priority 0
				WHEN COUNTIF(ShardStatus = {{.ModuleStatuses.Pending}}) > 0 THEN 0
				-- Module cancelled: priority 50
				WHEN COUNTIF(ShardStatus = {{.ModuleStatuses.Cancelled}}) > 0 THEN 50
				-- Module succeeded or skipped: priority 0
				ELSE 0
				END) AS UIPriority
		FROM ({{template "ModuleShards" .}}
		)
		GROUP BY ModuleName, ModuleScheme, ModuleVariantHash
{{end}}
{{define "ModulesWithResults"}}
	-- Modules with test result aggregations.
	SELECT
		ModuleName,
		ModuleScheme,
		ModuleVariantHash,
		-- For legacy modules, there may no work unit(s) defining the module.
		-- Take the variant from the test results table.
		COALESCE(M.ModuleVariantMasked, TA.ModuleVariantMasked) as ModuleVariantMasked,
		GREATEST(M.UIPriority, COALESCE(TA.UIPriority, 0)) AS UIPriority,
		-- For legacy modules, there may no work unit(s) defining the module status.
		-- Default the module status to UNSPECIFIED.
		COALESCE(M.ModuleStatus, {{.ModuleStatuses.Unspecified}}) AS ModuleStatus,
		-- These fields are used in downstream queries for filtering.
		COALESCE(TA.ContainsTestResultMatchingFilter, FALSE) AS ContainsTestResultMatchingFilter,
		TA.StartTime,
		TA.EndTime,
	{{range .SkippedReasonKinds}}
		COALESCE(TA.SkippedResultsKind{{.}}, 0) AS SkippedResultsKind{{.}},
	{{end}}
	{{range .FailureReasonKinds}}
		COALESCE(TA.FailedResultsKind{{.}}, 0) AS FailedResultsKind{{.}},
	{{end}}
		COALESCE(TA.TestsMatching, 0) AS TestsMatching,
		-- Matched verdict counts.
		COALESCE(TA.TestsMatchingAndPassed, 0) AS TestsMatchingAndPassed,
		COALESCE(TA.TestsMatchingAndFailed, 0) AS TestsMatchingAndFailed,
		COALESCE(TA.TestsMatchingAndFlaky, 0) AS TestsMatchingAndFlaky,
		COALESCE(TA.TestsMatchingAndSkipped, 0) AS TestsMatchingAndSkipped,
		COALESCE(TA.TestsMatchingAndExecutionErrored, 0) AS TestsMatchingAndExecutionErrored,
		COALESCE(TA.TestsMatchingAndPrecluded, 0) AS TestsMatchingAndPrecluded,
		COALESCE(TA.TestsMatchingAndFailedExonerated, 0) AS TestsMatchingAndFailedExonerated,
		COALESCE(TA.TestsMatchingAndFlakyExonerated, 0) AS TestsMatchingAndFlakyExonerated,
		COALESCE(TA.TestsMatchingAndExecutionErroredExonerated, 0) AS TestsMatchingAndExecutionErroredExonerated,
		COALESCE(TA.TestsMatchingAndPrecludedExonerated, 0) AS TestsMatchingAndPrecludedExonerated,
	{{if .ReturnTotalCounts}}
		-- Total verdict counts. As there is a verdict filter, these may differ from the
		-- matched verdict counts, so should be returned separately.
		COALESCE(TA.TestsPassed, 0) AS TestsPassed,
		COALESCE(TA.TestsFailed, 0) AS TestsFailed,
		COALESCE(TA.TestsFlaky, 0) AS TestsFlaky,
		COALESCE(TA.TestsSkipped, 0) AS TestsSkipped,
		COALESCE(TA.TestsExecutionErrored, 0) AS TestsExecutionErrored,
		COALESCE(TA.TestsPrecluded, 0) AS TestsPrecluded,
		COALESCE(TA.TestsFailedExonerated, 0) AS TestsFailedExonerated,
		COALESCE(TA.TestsFlakyExonerated, 0) AS TestsFlakyExonerated,
		COALESCE(TA.TestsExecutionErroredExonerated, 0) AS TestsExecutionErroredExonerated,
		COALESCE(TA.TestsPrecludedExonerated, 0) AS TestsPrecludedExonerated,
	{{end}}
	FROM ({{template "ModuleSummaries" .}}
	) M
	-- This is an FULL OUTER JOIN instead of a LEFT JOIN to accommodate
	-- for test results uploaded to the module "legacy", which may not
	-- have an associated work unit with an identical variant.
	FULL OUTER JOIN ({{template "TestAggregations" .}}
	) TA USING (ModuleName, ModuleScheme, ModuleVariantHash)
{{end}}
{{define "ModulesWithSearch"}}
	-- Modules with search
	SELECT
		*,
		-- The module matches the free-form filter if either itself or one
		-- of its test results matches the free-form filter.
		--
		-- For the module to match:
		-- - either the module details itself or one of its test results must
		--   match the free-form filter, and
		-- - the module must match the module status filter
		(({{.ModuleFilterClause}}) OR ContainsTestResultMatchingFilter) AND ({{.ModuleStatusFilterClause}}) AS ModuleMatches,
	FROM ({{template "ModulesWithResults" .}}
	)
{{end}}
{{define "ModuleAggregations"}}
	-- Module aggregations.
	SELECT
		COUNTIF(ModuleStatus = {{.ModuleStatuses.Failed}}) AS Failed,
		COUNTIF(ModuleStatus = {{.ModuleStatuses.Running}}) AS Running,
		COUNTIF(ModuleStatus = {{.ModuleStatuses.Pending}}) AS Pending,
		COUNTIF(ModuleStatus = {{.ModuleStatuses.Cancelled}}) AS Cancelled,
		COUNTIF(ModuleStatus = {{.ModuleStatuses.Flaky}}) AS Flaky,
		COUNTIF(ModuleStatus = {{.ModuleStatuses.Succeeded}}) AS Succeeded,
		COUNTIF(ModuleStatus = {{.ModuleStatuses.Skipped}}) AS Skipped
	FROM ({{template "ModuleSummaries" .}}
	)
{{end}}
-- Final queries follow.
{{define "coarseOrFine"}}
SELECT
	{{.AggregateColumns}},
	ModuleVariantMasked,
	UIPriority,
	StartTime,
	EndTime,
{{range .SkippedReasonKinds}}
	SkippedResultsKind{{.}},
{{end}}
{{range .FailureReasonKinds}}
	FailedResultsKind{{.}},
{{end}}
	TestsMatchingAndPassed,
	TestsMatchingAndFailed,
	TestsMatchingAndFlaky,
	TestsMatchingAndSkipped,
	TestsMatchingAndExecutionErrored,
	TestsMatchingAndPrecluded,
	TestsMatchingAndFailedExonerated,
	TestsMatchingAndFlakyExonerated,
	TestsMatchingAndExecutionErroredExonerated,
	TestsMatchingAndPrecludedExonerated,
{{if .ReturnTotalCounts}}
	TestsPassed,
	TestsFailed,
	TestsFlaky,
	TestsSkipped,
	TestsExecutionErrored,
	TestsPrecluded,
	TestsFailedExonerated,
	TestsFlakyExonerated,
	TestsExecutionErroredExonerated,
	TestsPrecludedExonerated,
{{end}}
FROM ({{template "TestAggregations" .}}
)
WHERE {{.PaginationClause}} AND TestsMatching > 0
ORDER BY {{.OrderByColumns}}
LIMIT @pageSize
{{end}}

{{define "modules"}}
SELECT
	ModuleName,
	ModuleScheme,
	ModuleVariantHash,
	ModuleVariantMasked,
	UIPriority,
	ModuleStatus,
	ModuleMatches,
	StartTime,
	EndTime,
{{range .SkippedReasonKinds}}
	SkippedResultsKind{{.}},
{{end}}
{{range .FailureReasonKinds}}
	FailedResultsKind{{.}},
{{end}}
	TestsMatchingAndPassed,
	TestsMatchingAndFailed,
	TestsMatchingAndFlaky,
	TestsMatchingAndSkipped,
	TestsMatchingAndExecutionErrored,
	TestsMatchingAndPrecluded,
	TestsMatchingAndFailedExonerated,
	TestsMatchingAndFlakyExonerated,
	TestsMatchingAndExecutionErroredExonerated,
	TestsMatchingAndPrecludedExonerated,
{{if .ReturnTotalCounts}}
	TestsPassed,
	TestsFailed,
	TestsFlaky,
	TestsSkipped,
	TestsExecutionErrored,
	TestsPrecluded,
	TestsFailedExonerated,
	TestsFlakyExonerated,
	TestsExecutionErroredExonerated,
	TestsPrecludedExonerated,
{{end}}
FROM ({{template "ModulesWithSearch" .}}
)
WHERE {{.PaginationClause}} AND (TestsMatching > 0 OR ModuleMatches)
ORDER BY {{.OrderByColumns}}
LIMIT @pageSize
{{end}}


{{define "invocation"}}
SELECT
	MA.Failed AS ModulesFailed,
	MA.Running AS ModulesRunning,
	MA.Pending AS ModulesPending,
	MA.Cancelled AS ModulesCancelled,
	MA.Flaky AS ModulesFlaky,
	MA.Succeeded AS ModulesSucceeded,
	MA.Skipped AS ModulesSkipped,
	TA.StartTime,
	TA.EndTime,
{{range .SkippedReasonKinds}}
	TA.SkippedResultsKind{{.}},
{{end}}
{{range .FailureReasonKinds}}
	TA.FailedResultsKind{{.}},
{{end}}
	TA.TestsMatchingAndPassed,
	TA.TestsMatchingAndFailed,
	TA.TestsMatchingAndFlaky,
	TA.TestsMatchingAndSkipped,
	TA.TestsMatchingAndExecutionErrored,
	TA.TestsMatchingAndPrecluded,
	TA.TestsMatchingAndFailedExonerated,
	TA.TestsMatchingAndFlakyExonerated,
	TA.TestsMatchingAndExecutionErroredExonerated,
	TA.TestsMatchingAndPrecludedExonerated,
{{if .ReturnTotalCounts}}
	TA.TestsPassed,
	TA.TestsFailed,
	TA.TestsFlaky,
	TA.TestsSkipped,
	TA.TestsExecutionErrored,
	TA.TestsPrecluded,
	TA.TestsFailedExonerated,
	TA.TestsFlakyExonerated,
	TA.TestsExecutionErroredExonerated,
	TA.TestsPrecludedExonerated
{{end}}
-- Each table has exactly one row.
FROM ({{template "TestAggregations" .}}
) TA
CROSS JOIN@{JOIN_TYPE=HASH_JOIN} ({{template "ModuleAggregations" .}}
) MA
{{end}}
`))

// verdictCounts stores the counts of verdicts in a test aggregation, as returned by the Spanner query.
type verdictCounts struct {
	Passed                     int64
	Failed                     int64
	Flaky                      int64
	Skipped                    int64
	ExecutionErrored           int64
	Precluded                  int64
	FailedExonerated           int64
	FlakyExonerated            int64
	ExecutionErroredExonerated int64
	PrecludedExonerated        int64
}

// columnsForVerdictCounts facilitates reading a part of a Spanner row into a verdictCounts struct.
func columnsForVerdictCounts(result *verdictCounts) []interface{} {
	// The order of columns in this method must match the SQL above.
	return []interface{}{
		&result.Passed,
		&result.Failed,
		&result.Flaky,
		&result.Skipped,
		&result.ExecutionErrored,
		&result.Precluded,
		&result.FailedExonerated,
		&result.FlakyExonerated,
		&result.ExecutionErroredExonerated,
		&result.PrecludedExonerated,
	}
}

func toVerdictCountsProto(counts verdictCounts) *pb.TestAggregation_VerdictCounts {
	return &pb.TestAggregation_VerdictCounts{
		// By status after overrides.
		Failed:           int32(counts.Failed),
		Flaky:            int32(counts.Flaky),
		Passed:           int32(counts.Passed),
		Skipped:          int32(counts.Skipped),
		ExecutionErrored: int32(counts.ExecutionErrored),
		Precluded:        int32(counts.Precluded),
		Exonerated:       int32(counts.FailedExonerated + counts.FlakyExonerated + counts.ExecutionErroredExonerated + counts.PrecludedExonerated),
		// By base status.
		FailedBase:           int32(counts.Failed + counts.FailedExonerated),
		FlakyBase:            int32(counts.Flaky + counts.FlakyExonerated),
		PassedBase:           int32(counts.Passed),
		SkippedBase:          int32(counts.Skipped),
		ExecutionErroredBase: int32(counts.ExecutionErrored + counts.ExecutionErroredExonerated),
		PrecludedBase:        int32(counts.Precluded + counts.PrecludedExonerated),
	}
}

// skippedReasonKinds and failureReasonKinds are the reason kinds that skipped
// and failed test results are counted by, in ascending order.
var (
	skippedReasonKinds = slices.Sorted(maps.Keys(pb.SkippedReason_Kind_name))
	failureReasonKinds = slices.Sorted(maps.Keys(pb.FailureReason_Kind_name))
)

// resultReasonCounts stores the counts of skipped and failed test results by
// reason kind, as returned by the Spanner query.
type resultReasonCounts struct {
	// Skipped[i] is the number of skipped results with kind skippedReasonKinds[i].
	Skipped []int64
	// Failed[i] is the number of failed results with kind failureReasonKinds[i].
	Failed []int64
}

// columnsForReasonCounts facilitates reading a part of a Spanner row into a resultReasonCounts struct.
func columnsForReasonCounts(result *resultReasonCounts) []interface{} {
	// The order of columns in this method must match the SQL above.
	result.Skipped = make([]int64, len(skippedReasonKinds))
	result.Failed = make([]int64, len(failureReasonKinds))
	var columns []interface{}
	for i := range result.Skipped {
		columns = append(columns, &result.Skipped[i])
	}
	for i := range result.Failed {
		columns = append(columns, &result.Failed[i])
	}
	return columns
}

// toReasonCountsProtos converts the result reason counts into skipped and
// failure reason counts, each sorted by kind, omitting kinds with no results.
func toReasonCountsProtos(counts resultReasonCounts) ([]*pb.TestAggregation_SkippedReasonCount, []*pb.TestAggregation_FailureReasonCount) {
	var skipped []*pb.TestAggregation_SkippedReasonCount
	for i, count := range counts.Skipped {
		if count > 0 {
			skipped = append(skipped, &pb.TestAggregation_SkippedReasonCount{
				Kind:  pb.SkippedReason_Kind(skippedReasonKinds[i]),
				Count: int32(count),
			})
		}
	}
	var failure []*pb.TestAggregation_FailureReasonCount
	for i, count := range counts.Failed {
		if count > 0 {
			failure = append(failure, &pb.TestAggregation_FailureReasonCount{
				Kind:  pb.FailureReason_Kind(failureReasonKinds[i]),
				Count: int32(count),
			})
		}
	}
	return skipped, failure
}

// moduleStatusCounts stores the counts of module statuses for an invocation-level aggregation,
// as returned by the Spanner query.
type moduleStatusCounts struct {
	Failed    int64
	Flaky     int64
	Running   int64
	Pending   int64
	Cancelled int64
	Succeeded int64
	Skipped   int64
}

// columnsForModuleCounts facilitates reading a part of a Spanner row into a moduleStatusCounts struct.
func columnsForModuleCounts(result *moduleStatusCounts) []interface{} {
	// The order of columns in this method must match the SQL above.
	return []interface{}{
		&result.Failed,
		&result.Running,
		&result.Pending,
		&result.Cancelled,
		&result.Flaky,
		&result.Succeeded,
		&result.Skipped,
	}
}

type templateParameters struct {
	// The comma-separated list of key columns to aggregate by.
	AggregateColumns string
	// The comma-separated list of columns to order by.
	OrderByColumns string
	// The WHERE clause filtering to the test ID prefix we are interested in.
	// This is pushed down as far as possible in the query to maximise the
	// chance it will cut down the amount of data scanned.
	WherePrefixClause string
	// The clause defining the test results we are interested in filtering to.
	// A test verdict must match this filter to be considered 'matched'.
	TestResultFilterClause string
	// The clause defining the modules we are interested in filtering to.
	// To be considered matched, a module must match this filter, or
	// one of its test results must match the TestResultFilterClause filter.
	ModuleFilterClause string
	// The clause defining the verdict statuses we are interested in.
	// To be considered matched, a verdict must match this filter.
	VerdictStatusFilterClause string
	// The clause defining the module statuses we are interested in.
	// To be considered matched, a module must match this filter.
	ModuleStatusFilterClause string
	// Whether there is a meaningful TestResultFilterClause and/or VerdictStatusFilterClause
	// necessitating the return of total counts.
	ReturnTotalCounts bool
	// The WHERE clause to apply to the final query for pagination purposes.
	PaginationClause string
	// Whether the user has full access to the test results, exonerations and work units.
	// If this is false, it is assumed the user has at least limited (masked) access to all of them.
	FullAccess bool

	ResultStatuses   testResultStatusDefinitions
	VerdictStatuses  verdictStatusDefinitions
	WorkUnitStatuses workUnitStatusDefinitions
	ModuleStatuses   moduleStatusDefinitions

	// The reason kinds to count skipped and failed test results by.
	SkippedReasonKinds []int32
	FailureReasonKinds []int32
}

// testResultStatusDefinitions contains the values of the test result status v2 enum.
type testResultStatusDefinitions struct {
	Passed           int64
	Failed           int64
	Skipped          int64
	ExecutionErrored int64
	Precluded        int64
}

// verdictStatusDefinitions contains the values of the verdict status v2 enum.
type verdictStatusDefinitions struct {
	Flaky            int64
	Passed           int64
	Failed           int64
	Skipped          int64
	ExecutionErrored int64
	Precluded        int64
}

// workUnitStatusDefinitions contains the values of the work unit status enum.
type workUnitStatusDefinitions struct {
	Pending   int64
	Running   int64
	Succeeded int64
	Skipped   int64
	Failed    int64
	Cancelled int64
}

// moduleStatusDefinitions contains the values of the module status enum.
type moduleStatusDefinitions struct {
	Unspecified int64
	Pending     int64
	Running     int64
	Flaky       int64
	Succeeded   int64
	Skipped     int64
	Failed      int64
	Cancelled   int64
}

func genStatement(templateName string, templateParams templateParameters, params map[string]any) (spanner.Statement, error) {
	var sql bytes.Buffer
	err := queryTmpl.ExecuteTemplate(&sql, templateName, templateParams)
	if err != nil {
		return spanner.Statement{}, err
	}
	return spanner.Statement{SQL: sql.String(), Params: spanutil.ToSpannerMap(params)}, nil
}

func (q *SingleLevelQuery) makePageToken(lastResult *pb.TestAggregation, lastUIPriority int64) string {
	var components []string
	lastPrefix := lastResult.Id
	if lastPrefix.Level == pb.AggregationLevel_INVOCATION {
		// This aggregation type only ever produces one row, so the page token is empty
		// to signal end of iteration.
		return ""
	}
	if q.Order.ByUIPriority {
		components = append(components, fmt.Sprintf("%d", lastUIPriority))
	}
	components = append(components, lastPrefix.Id.ModuleName)
	components = append(components, lastPrefix.Id.ModuleScheme)
	components = append(components, lastPrefix.Id.ModuleVariantHash)
	if lastPrefix.Level == pb.AggregationLevel_MODULE {
		return pagination.Token(components...)
	}
	components = append(components, lastPrefix.Id.CoarseName)
	if lastPrefix.Level == pb.AggregationLevel_COARSE {
		return pagination.Token(components...)
	}
	components = append(components, lastPrefix.Id.FineName)
	if lastPrefix.Level == pb.AggregationLevel_FINE {
		return pagination.Token(components...)
	}
	// We don't support aggregations finer than FINE in this method.
	// Use an RPC like QueryTestVerdicts instead.
	panic(fmt.Sprintf("logic error: invalid aggregation level %v", lastPrefix.Level))
}

func whereAfterPageToken(level pb.AggregationLevel, order Ordering, token string, params map[string]any) (string, error) {
	if token == "" {
		return "TRUE", nil
	}
	if level == pb.AggregationLevel_INVOCATION {
		// INVOCATION level only ever produces one row, so non-empty page tokens are not allowed.
		return "", errors.Fmt("invalid page token, it is never valid to have a page token for an invocation-level aggregation")
	}
	components, err := pagination.ParseToken(token)
	if err != nil {
		return "", errors.Fmt("invalid page token: %s", err)
	}
	var otherSortColumns int
	if order.ByUIPriority {
		otherSortColumns = 1
	}
	switch level {
	case pb.AggregationLevel_MODULE:
		if len(components) != (3 + otherSortColumns) {
			return "", errors.Fmt("invalid page token, got %v components, expected %v", len(components), 3+otherSortColumns)
		}
	case pb.AggregationLevel_COARSE:
		if len(components) != (4 + otherSortColumns) {
			return "", errors.Fmt("invalid page token, got %v components, expected %v", len(components), 4+otherSortColumns)
		}
	case pb.AggregationLevel_FINE:
		if len(components) != (5 + otherSortColumns) {
			return "", errors.Fmt("invalid page token, got %v components, expected %v", len(components), 5+otherSortColumns)
		}
	default:
		return "", errors.Fmt("invalid aggregation level %v", level)
	}
	var builder strings.Builder
	var commonClause string
	if order.ByUIPriority {
		uiPriority, err := strconv.Atoi(components[0])
		if err != nil {
			return "", errors.Fmt("invalid page token, got non-integer UIPriority: %v", components[0])
		}
		// Once we have paged to the lowest UIPriority of zero, we can stop looking for lower values
		// in the WHERE clause.
		// This allows Spanner to push down the remaining pagination clause over ModuleName, ModuleScheme, ...
		// to the underlying TestResultsV2 table scan, which can provide for a much enhanced query performance.
		if uiPriority > 0 {
			builder.WriteString(`UIPriority < @afterUIPriority OR `)
		}
		params["afterUIPriority"] = uiPriority
		builder.WriteString(`(UIPriority = @afterUIPriority AND ModuleName > @afterModuleName)`)
		commonClause = "UIPriority = @afterUIPriority AND ModuleName = @afterModuleName"
	} else {
		builder.WriteString(`ModuleName > @afterModuleName`)
		commonClause = "ModuleName = @afterModuleName"
	}

	builder.WriteString(` OR (` + commonClause + ` AND ModuleScheme > @afterModuleScheme)`)
	builder.WriteString(` OR (` + commonClause + ` AND ModuleScheme = @afterModuleScheme AND ModuleVariantHash > @afterModuleVariantHash)`)
	params["afterModuleName"] = components[otherSortColumns+0]
	params["afterModuleScheme"] = components[otherSortColumns+1]
	params["afterModuleVariantHash"] = components[otherSortColumns+2]
	if pb.AggregationLevel(level) == pb.AggregationLevel_MODULE {
		return builder.String(), nil
	}
	builder.WriteString(` OR (` + commonClause + ` AND ModuleScheme = @afterModuleScheme AND ModuleVariantHash = @afterModuleVariantHash AND T1CoarseName > @afterCoarseName)`)
	params["afterCoarseName"] = components[otherSortColumns+3]
	if pb.AggregationLevel(level) == pb.AggregationLevel_COARSE {
		return builder.String(), nil
	}
	builder.WriteString(` OR (` + commonClause + ` AND ModuleScheme = @afterModuleScheme AND ModuleVariantHash = @afterModuleVariantHash AND T1CoarseName = @afterCoarseName AND T2FineName > @afterFineName)`)
	params["afterFineName"] = components[otherSortColumns+4]
	return builder.String(), nil
}

func groupingColumns(level pb.AggregationLevel) string {
	switch level {
	case pb.AggregationLevel_INVOCATION:
		return ""
	case pb.AggregationLevel_MODULE:
		return "ModuleName, ModuleScheme, ModuleVariantHash"
	case pb.AggregationLevel_COARSE:
		return "ModuleName, ModuleScheme, ModuleVariantHash, T1CoarseName"
	case pb.AggregationLevel_FINE:
		return "ModuleName, ModuleScheme, ModuleVariantHash, T1CoarseName, T2FineName"
	default:
		// We don't support aggregating to the test case level in this method.
		// Use an RPC like QueryTestVerdicts instead.
		panic(fmt.Sprintf("logic error: invalid aggregation level %v", level))
	}
}

func orderByColumns(order Ordering, level pb.AggregationLevel) string {
	defaultOrder := groupingColumns(level)
	if order.ByUIPriority && level != pb.AggregationLevel_INVOCATION {
		return "UIPriority DESC, " + defaultOrder
	}
	return defaultOrder
}
