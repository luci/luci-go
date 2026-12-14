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

// Package testresults contains methods for accessing test results in Spanner.
package testresults

import (
	"context"
	"math"
	"sort"
	"text/template"
	"time"

	"cloud.google.com/go/spanner"
	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/durationpb"

	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/server/span"

	"go.chromium.org/luci/analysis/internal/pagination"
	spanutil "go.chromium.org/luci/analysis/internal/span"
	"go.chromium.org/luci/analysis/internal/tracing"
	"go.chromium.org/luci/analysis/pbutil"
	pb "go.chromium.org/luci/analysis/proto/v1"
)

const pageTokenTimeFormat = time.RFC3339Nano

// contextDeadlineSafetyMargin is subtracted from ctx.Deadline() to form a soft
// deadline before starting another partition query.
const contextDeadlineSafetyMargin = 15 * time.Second

// The suffix used for all gerrit hostnames.
const GerritHostnameSuffix = "-review.googlesource.com"

var (
	// minTimestamp is the minimum Timestamp value in Spanner.
	// https://cloud.google.com/spanner/docs/reference/standard-sql/data-types#timestamp_type
	MinSpannerTimestamp = time.Date(1, time.January, 1, 0, 0, 0, 0, time.UTC)
	// maxSpannerTimestamp is the max Timestamp value in Spanner.
	// https://cloud.google.com/spanner/docs/reference/standard-sql/data-types#timestamp_type
	MaxSpannerTimestamp = time.Date(9999, time.December, 31, 23, 59, 59, 999999999, time.UTC)
)

// Changelist represents a gerrit changelist.
type Changelist struct {
	// Host is the gerrit hostname. E.g. chromium-review.googlesource.com.
	Host      string
	Change    int64
	Patchset  int64
	OwnerKind pb.ChangelistOwnerKind
}

// SortChangelists sorts a slice of changelists to be in ascending
// lexicographical order by (host, change, patchset).
func SortChangelists(cls []Changelist) {
	sort.Slice(cls, func(i, j int) bool {
		// Returns true iff cls[i] is less than cls[j].
		if cls[i].Host < cls[j].Host {
			return true
		}
		if cls[i].Host == cls[j].Host && cls[i].Change < cls[j].Change {
			return true
		}
		if cls[i].Host == cls[j].Host && cls[i].Change == cls[j].Change && cls[i].Patchset < cls[j].Patchset {
			return true
		}
		return false
	})
}

// Sources captures information about the code sources that were
// tested by a test result.
type Sources struct {
	// 8-byte hash of the source reference (e.g. git branch) tested.
	// This refers to the base commit/version tested, before any changelists
	// are applied.
	RefHash []byte
	// The position along the source reference that was tested.
	// This refers to the base commit/version tested, before any changelists
	// are applied.
	Position int64
	// The gerrit changelists applied on top of the base version/commit.
	// At most 10 changelists should be specified here, if there are more
	// then limit to 10 and set HasDirtySources to true.
	Changelists []Changelist
	// Whether other modifications were made to the sources, not described
	// by the fields above. For example, a package was upreved in the build.
	// If this is set, then the source information is approximate: suitable
	// for plotting results by source position the UI but not good enough
	// for change point analysis.
	IsDirty bool
}

// TestResult represents a row in the TestResults table.
type TestResult struct {
	Project              string
	TestID               string
	PartitionTime        time.Time
	VariantHash          string
	IngestedInvocationID string
	RunIndex             int64
	ResultIndex          int64
	IsUnexpected         bool
	RunDuration          *time.Duration
	Status               pb.TestResultStatus
	StatusV2             pb.TestResult_Status
	// Properties of the test verdict (stored denormalised) follow.
	ExonerationReasons []pb.ExonerationReason
	Sources            Sources
	// Properties of the invocation (stored denormalised) follow.
	SubRealm        string
	IsFromBisection bool
}

// ReadTestResults reads test results from the TestResults table.
// Must be called in a spanner transactional context.
func ReadTestResults(ctx context.Context, keys spanner.KeySet, fn func(tr *TestResult) error) error {
	var b spanutil.Buffer
	fields := []string{
		"Project", "TestId", "PartitionTime", "VariantHash", "IngestedInvocationId",
		"RunIndex", "ResultIndex",
		"IsUnexpected", "RunDurationUsec", "Status", "StatusV2",
		"ExonerationReasons",
		"SourceRefHash", "SourcePosition",
		"ChangelistHosts", "ChangelistChanges", "ChangelistPatchsets", "ChangelistOwnerKinds",
		"HasDirtySources",
		"SubRealm",
		"IsFromBisection",
	}
	return span.Read(ctx, "TestResults", keys, fields).Do(
		func(row *spanner.Row) error {
			tr := &TestResult{}
			var runDurationUsec spanner.NullInt64
			var isUnexpected spanner.NullBool
			var statusV2 spanner.NullInt64
			var sourceRefHash []byte
			var sourcePosition spanner.NullInt64
			var changelistHosts []string
			var changelistChanges []int64
			var changelistPatchsets []int64
			var changelistOwnerKinds []string
			var hasDirtySources spanner.NullBool
			var isFromBisection spanner.NullBool
			err := b.FromSpanner(
				row,
				&tr.Project, &tr.TestID, &tr.PartitionTime, &tr.VariantHash, &tr.IngestedInvocationID,
				&tr.RunIndex, &tr.ResultIndex,
				&isUnexpected, &runDurationUsec, &tr.Status, &statusV2,
				&tr.ExonerationReasons,
				&sourceRefHash, &sourcePosition,
				&changelistHosts, &changelistChanges, &changelistPatchsets, &changelistOwnerKinds,
				&hasDirtySources,
				&tr.SubRealm,
				&isFromBisection,
			)
			if err != nil {
				return err
			}
			if runDurationUsec.Valid {
				runDuration := time.Microsecond * time.Duration(runDurationUsec.Int64)
				tr.RunDuration = &runDuration
			}
			if statusV2.Valid {
				tr.StatusV2 = pb.TestResult_Status(statusV2.Int64)
			}
			tr.IsUnexpected = isUnexpected.Valid && isUnexpected.Bool
			tr.IsFromBisection = isFromBisection.Valid && isFromBisection.Bool

			// Data in Spanner should be consistent, so commitPosition.Valid ==
			// (gitReferenceHash != nil).
			if sourcePosition.Valid {
				tr.Sources.RefHash = sourceRefHash
				tr.Sources.Position = sourcePosition.Int64
			}

			// Data in spanner should be consistent, so
			// len(changelistHosts) == len(changelistChanges)
			//    == len(changelistPatchsets).
			//
			// ChangeListOwnerKinds was retrofitted after the table
			// was first created, so it should be of equal length
			// only if present. It was introduced in November 2022,
			// so this special-case can be deleted in March 2023+.
			if len(changelistHosts) != len(changelistChanges) ||
				len(changelistChanges) != len(changelistPatchsets) ||
				(changelistOwnerKinds != nil && len(changelistOwnerKinds) != len(changelistPatchsets)) {
				panic("Changelist arrays have mismatched length in Spanner")
			}
			changelists := make([]Changelist, 0, len(changelistHosts))
			for i := range changelistHosts {
				var ownerKind pb.ChangelistOwnerKind
				if changelistOwnerKinds != nil {
					ownerKind = OwnerKindFromDB(changelistOwnerKinds[i])
				}
				changelists = append(changelists, Changelist{
					Host:      DecompressHost(changelistHosts[i]),
					Change:    changelistChanges[i],
					Patchset:  changelistPatchsets[i],
					OwnerKind: ownerKind,
				})
			}
			tr.Sources.Changelists = changelists
			tr.Sources.IsDirty = hasDirtySources.Valid && hasDirtySources.Bool

			return fn(tr)
		})
}

// TestResultSaveCols is the set of columns written to in a test result save.
// Allocated here once to avoid reallocating on every test result save.
var TestResultSaveCols = []string{
	"Project", "TestId", "PartitionTime", "VariantHash",
	"IngestedInvocationId", "RunIndex", "ResultIndex",
	"IsUnexpected", "RunDurationUsec", "Status", "StatusV2",
	"ExonerationReasons",
	"SourceRefHash", "SourcePosition",
	"ChangelistHosts", "ChangelistChanges", "ChangelistPatchsets",
	"ChangelistOwnerKinds",
	"HasDirtySources",
	"SubRealm", "IsFromBisection",
}

// SaveUnverified prepare a mutation to insert the test result into the
// TestResults table. The test result is not validated.
func (tr *TestResult) SaveUnverified() *spanner.Mutation {
	var runDurationUsec spanner.NullInt64
	if tr.RunDuration != nil {
		runDurationUsec.Int64 = tr.RunDuration.Microseconds()
		runDurationUsec.Valid = true
	}

	var sourceRefHash []byte
	var sourcePosition spanner.NullInt64
	if tr.Sources.Position > 0 && len(tr.Sources.RefHash) > 0 {
		sourceRefHash = tr.Sources.RefHash
		sourcePosition = spanner.NullInt64{Valid: true, Int64: tr.Sources.Position}
	}

	changelistHosts := make([]string, 0, len(tr.Sources.Changelists))
	changelistChanges := make([]int64, 0, len(tr.Sources.Changelists))
	changelistPatchsets := make([]int64, 0, len(tr.Sources.Changelists))
	changelistOwnerKinds := make([]string, 0, len(tr.Sources.Changelists))
	for _, cl := range tr.Sources.Changelists {
		changelistHosts = append(changelistHosts, CompressHost(cl.Host))
		changelistChanges = append(changelistChanges, cl.Change)
		changelistPatchsets = append(changelistPatchsets, int64(cl.Patchset))
		changelistOwnerKinds = append(changelistOwnerKinds, OwnerKindToDB(cl.OwnerKind))
	}

	hasDirtySources := spanner.NullBool{Bool: tr.Sources.IsDirty, Valid: tr.Sources.IsDirty}

	isUnexpected := spanner.NullBool{Bool: tr.IsUnexpected, Valid: tr.IsUnexpected}
	isFromBisection := spanner.NullBool{Bool: tr.IsFromBisection, Valid: tr.IsFromBisection}

	exonerationReasons := tr.ExonerationReasons
	if len(exonerationReasons) == 0 {
		// Store absence of exonerations as a NULL value in the database
		// rather than an empty array. Backfilling the column is too
		// time consuming and NULLs use slightly less storage space.
		exonerationReasons = nil
	}

	// Specify values in a slice directly instead of
	// creating a map and using spanner.InsertOrUpdateMap.
	// Profiling revealed ~15% of all CPU cycles spent
	// ingesting test results were wasted generating a
	// map and converting it back to the slice
	// needed for a *spanner.Mutation using InsertOrUpdateMap.
	// Ingestion appears to be CPU bound at times.
	vals := []any{
		tr.Project, tr.TestID, tr.PartitionTime, tr.VariantHash,
		tr.IngestedInvocationID, tr.RunIndex, tr.ResultIndex,
		isUnexpected, runDurationUsec, int64(tr.Status), int64(tr.StatusV2),
		spanutil.ToSpanner(exonerationReasons),
		sourceRefHash, sourcePosition,
		changelistHosts, changelistChanges, changelistPatchsets, changelistOwnerKinds,
		hasDirtySources,
		tr.SubRealm, isFromBisection,
	}
	return spanner.InsertOrUpdate("TestResults", TestResultSaveCols, vals)
}

// ReadTestHistoryOptions specifies options for ReadTestHistory().
type ReadTestHistoryOptions struct {
	Project                 string
	TestID                  string
	PreviousTestID          string // The ID this test previously used, if any.
	SubRealms               []string
	VariantPredicate        *pb.VariantPredicate
	SubmittedFilter         pb.SubmittedFilter
	TimeRange               *pb.TimeRange
	ExcludeBisectionResults bool
	PageSize                int
	PageToken               string
}

func (opts ReadTestHistoryOptions) traceAttrs() []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		attribute.String("project", opts.Project),
		attribute.String("test_id", opts.TestID),
		attribute.StringSlice("sub_realms", opts.SubRealms),
		attribute.String("submitted_filter", opts.SubmittedFilter.String()),
		attribute.Bool("exclude_bisection_results", opts.ExcludeBisectionResults),
		attribute.Int("page_size", opts.PageSize),
		attribute.String("page_token", opts.PageToken),
	}
	if opts.PreviousTestID != "" {
		attrs = append(attrs, attribute.String("previous_test_id", opts.PreviousTestID))
	}
	if opts.VariantPredicate != nil {
		attrs = append(attrs, attribute.String("variant_predicate", opts.VariantPredicate.String()))
	}
	if opts.TimeRange != nil {
		if opts.TimeRange.Earliest != nil {
			attrs = append(attrs, attribute.String("time_range_earliest", opts.TimeRange.Earliest.AsTime().Format(time.RFC3339)))
		}
		if opts.TimeRange.Latest != nil {
			attrs = append(attrs, attribute.String("time_range_latest", opts.TimeRange.Latest.AsTime().Format(time.RFC3339)))
		}
	}
	return attrs
}

func softDeadline(ctx context.Context) (time.Time, bool) {
	ctxDeadline, ok := ctx.Deadline()
	if !ok {
		return time.Time{}, false
	}
	return ctxDeadline.Add(-contextDeadlineSafetyMargin), true
}

// nextPartitionDays computes daysRequired for the next partition query based on
// two factors:
//  1. Item density: estimates how many days are needed to collect
//     remainingItems at the rate observed in the previous query (with a 10%
//     buffer, at least 1 day, and capped at 31 days).
//  2. Remaining time budget: when hasSoftDeadline is true, estimates scan cost
//     per day from the previous query duration and clamps daysRequired to the
//     number of whole UTC days expected to fit within remainingTime.
//
// Returns (days, true) when another partition should be queried, or (0, false)
// when less than 1 UTC day is estimated to fit within remainingTime so the
// caller should stop early.
func nextPartitionDays(
	itemsInLastQuery int,
	remainingItems int,
	lastQueryDays float64,
	lastQueryDuration time.Duration,
	hasSoftDeadline bool,
	remainingTime time.Duration,
) (days int, ok bool) {
	// Factor 1: Item density.
	// Estimate the average number of items we have read per day.
	// Even if we read nothing, estimate there were ~0.5 items in the query interval
	// to avoid divide by zero errors later.
	itemsPerDay := (math.Max(float64(itemsInLastQuery), 0.5)) / lastQueryDays

	// Read about 10% more than we think we need, and at least one day.
	// The 10% is to reduce the likelihood of missing with the next query.
	// The 1 day floor (via math.Ceil) is to make sure we make progress.
	daysRequired := math.Ceil((float64(remainingItems) / itemsPerDay) * 1.1)
	if daysRequired > 31 {
		// Cap the number of days read at a time to 31 to avoid
		// overly expensive queries (e.g. due to early underestimates of
		// the number of results per day).
		daysRequired = 31
	}

	// Factor 2: Remaining time budget before the soft deadline.
	if hasSoftDeadline {
		if remainingTime <= 0 {
			return 0, false
		}
		if lastQueryDuration > 0 {
			durationPerDay := float64(lastQueryDuration) / lastQueryDays
			maxDaysForBudget := math.Floor(float64(remainingTime) / durationPerDay)
			if maxDaysForBudget < 1 {
				return 0, false
			}
			if daysRequired > maxDaysForBudget {
				daysRequired = maxDaysForBudget
			}
		}
	}

	return int(daysRequired), true
}

// statement generates a spanner statement for the specified query template.
// timeRange specifies the range of partition times queried.
func (opts ReadTestHistoryOptions) statement(tmpl string, paginationParams []string, timeRange TimeRange) (spanner.Statement, error) {
	params := map[string]any{
		"project":        opts.Project,
		"testId":         opts.TestID,
		"previousTestId": opts.PreviousTestID,
		"subRealms":      opts.SubRealms,
		"limit":          opts.PageSize,

		// If the filter is unspecified, this param will be ignored during the
		// statement generation step.
		"hasUnsubmittedChanges": opts.SubmittedFilter == pb.SubmittedFilter_ONLY_UNSUBMITTED,

		// Verdict status v1 enum values.
		"unexpected":          int(pb.TestVerdictStatus_UNEXPECTED),
		"unexpectedlySkipped": int(pb.TestVerdictStatus_UNEXPECTEDLY_SKIPPED),
		"flaky":               int(pb.TestVerdictStatus_FLAKY),
		"exonerated":          int(pb.TestVerdictStatus_EXONERATED),
		"expected":            int(pb.TestVerdictStatus_EXPECTED),

		// Test result status v1 enum values.
		"skip": int(pb.TestResultStatus_SKIP),
		"pass": int(pb.TestResultStatus_PASS),

		// Verdict status v2 enum values.
		"passedVerdict":           int(pb.TestVerdict_PASSED),
		"flakyVerdict":            int(pb.TestVerdict_FLAKY),
		"failedVerdict":           int(pb.TestVerdict_FAILED),
		"skippedVerdict":          int(pb.TestVerdict_SKIPPED),
		"executionErroredVerdict": int(pb.TestVerdict_EXECUTION_ERRORED),
		"precludedVerdict":        int(pb.TestVerdict_PRECLUDED),

		// Test result status v2 enum values.
		"passedV2":           int(pb.TestResult_PASSED),
		"failedV2":           int(pb.TestResult_FAILED),
		"skippedV2":          int(pb.TestResult_SKIPPED),
		"executionErroredV2": int(pb.TestResult_EXECUTION_ERRORED),
	}
	input := map[string]any{
		"hasLimit":                opts.PageSize > 0,
		"hasPreviousTestId":       opts.PreviousTestID != "",
		"hasSubmittedFilter":      opts.SubmittedFilter != pb.SubmittedFilter_SUBMITTED_FILTER_UNSPECIFIED,
		"excludeBisectionResults": opts.ExcludeBisectionResults,
		"pagination":              opts.PageToken != "",
		"params":                  params,
	}

	params["onOrAfterTime"] = timeRange.Earliest
	params["beforeTime"] = timeRange.Latest

	switch p := opts.VariantPredicate.GetPredicate().(type) {
	case *pb.VariantPredicate_Equals:
		input["hasVariantHash"] = true
		params["variantHash"] = pbutil.VariantHash(p.Equals)
	case *pb.VariantPredicate_Contains:
		if len(p.Contains.Def) > 0 {
			input["hasVariantKVs"] = true
			params["variantKVs"] = pbutil.VariantToStrings(p.Contains)
		}
	case *pb.VariantPredicate_HashEquals:
		input["hasVariantHash"] = true
		params["variantHash"] = p.HashEquals
	case nil:
		// No filter.
	default:
		panic(errors.Fmt("unexpected variant predicate %q", opts.VariantPredicate))
	}

	if opts.PageToken != "" {
		tokens, err := pagination.ParseToken(opts.PageToken)
		if err != nil {
			return spanner.Statement{}, err
		}

		if len(tokens) != len(paginationParams) {
			return spanner.Statement{}, pagination.InvalidToken(errors.Fmt("expected %d components, got %d", len(paginationParams), len(tokens)))
		}

		// Keep all pagination params as strings and convert them to other data
		// types in the query as necessary. So we can have a unified way of handling
		// different page tokens.
		for i, param := range paginationParams {
			params[param] = tokens[i]
		}
	}

	stmt, err := spanutil.GenerateStatement(testHistoryQueryTmpl, tmpl, input)
	if err != nil {
		return spanner.Statement{}, err
	}
	stmt.Params = params

	return stmt, nil
}

// ReadTestHistory reads verdicts from the spanner database.
// Must be called in a spanner transactional context.
//
// If opts.PageSize == 0, there is no page size limit; otherwise at most
// opts.PageSize verdicts are returned.
//
// When approaching ctx.Deadline(), ReadTestHistory stops early
// and returns fewer than opts.PageSize verdicts (including zero verdicts) with
// a non-empty nextPageToken.
func ReadTestHistory(ctx context.Context, opts ReadTestHistoryOptions, now time.Time) (verdicts []*pb.TestVerdict, nextPageToken string, err error) {
	var partitionsQueried int
	var stoppedEarly bool
	ctx, s := tracing.Start(ctx, "go.chromium.org/luci/analysis/internal/testresults.ReadTestHistory", opts.traceAttrs()...)
	defer func() {
		tracing.End(s, err,
			attribute.Int("partitions_queried", partitionsQueried),
			attribute.Int("verdicts_returned", len(verdicts)),
			attribute.Bool("stopped_early", stoppedEarly),
		)
	}()

	// Find the partition time range to query.
	totalQueryInterval, err := findQueryInterval(opts, now, false)
	if err != nil {
		return nil, "", err
	}

	// For efficiency, do not query all results for a test at once as the
	// query design is hard for Spanner to do a LIMIT-clause push down on.
	// (It will tend to read all rows for the test each time). Instead,
	// read a chunk of results, and only continue if we do not have enough
	// for a page.
	partitioner := totalQueryInterval.Partition()

	// Start querying at most 2 UTC days (typically today's fractional data plus yesterday).
	// After the first run, we will update our estimate of days to query.
	partitionDays := 2
	deadline, hasSoftDeadline := softDeadline(ctx)

	verdicts = make([]*pb.TestVerdict, 0, opts.PageSize)

	var lastQueryRange TimeRange
	// Keep reading until one of three conditions:
	// - We have finished reading all date partitions for this test.
	// - We have filled up a page of results.
	// - Less than 1 UTC day is estimated to fit before the soft deadline.
	for {
		queryRange, ok := partitioner.Next(partitionDays)
		if !ok {
			// We have finished querying all partitions.
			break
		}
		lastQueryRange = queryRange
		partitionsQueried++
		logging.Debugf(ctx, "History: querying interval from %v to %v (%v days).", queryRange.Earliest, queryRange.Latest, queryRange.Days())

		stmt, err := opts.statement("testHistoryQuery", []string{"paginationTime", "paginationVariantHash", "paginationInvId"}, queryRange)
		if err != nil {
			return nil, "", err
		}

		var b spanutil.Buffer
		var itemsInThisLastQuery int
		queryStartTime := time.Now()
		err = span.Query(ctx, stmt).Do(func(row *spanner.Row) error {
			tv := &pb.TestVerdict{}
			var isPreviousTestID bool
			var status int64
			var statusV2 int64
			var passedAvgDurationUsec spanner.NullInt64
			var isExonerated bool
			var changelistHosts []string
			var changelistChanges []int64
			var changelistPatchsets []int64
			var changelistOwnerKinds []string
			err := b.FromSpanner(
				row,
				&isPreviousTestID,
				&tv.PartitionTime,
				&tv.VariantHash,
				&tv.InvocationId,
				&status,
				&statusV2,
				&isExonerated,
				&passedAvgDurationUsec,
				&changelistHosts,
				&changelistChanges,
				&changelistPatchsets,
				&changelistOwnerKinds,
			)
			if err != nil {
				return err
			}
			if isPreviousTestID {
				tv.TestId = opts.PreviousTestID
			} else {
				tv.TestId = opts.TestID
			}
			tv.Status = pb.TestVerdictStatus(status)
			tv.StatusV2 = pb.TestVerdict_Status(statusV2)

			if isExonerated && (tv.StatusV2 == pb.TestVerdict_FAILED || tv.StatusV2 == pb.TestVerdict_EXECUTION_ERRORED || tv.StatusV2 == pb.TestVerdict_PRECLUDED) {
				// Exonerated override only ever applies to failed, execution errored
				// and precluded verdicts. While exonerations can be uploaded for any
				// verdict, they have no effect for the other verdict statuses.
				tv.StatusOverride = pb.TestVerdict_EXONERATED
			} else {
				tv.StatusOverride = pb.TestVerdict_NOT_OVERRIDDEN
			}

			if passedAvgDurationUsec.Valid {
				tv.PassedAvgDuration = durationpb.New(time.Microsecond * time.Duration(passedAvgDurationUsec.Int64))
			}

			// Data in spanner should be consistent, so
			// len(changelistHosts) == len(changelistChanges)
			//    == len(changelistPatchsets).
			//
			// ChangeListOwnerKinds was retrofitted after the table
			// was first created, so it should be of equal length
			// only if present. It was introduced in November 2022,
			// so this special-case can be deleted in March 2023+.
			if len(changelistHosts) != len(changelistChanges) ||
				len(changelistChanges) != len(changelistPatchsets) ||
				(changelistOwnerKinds != nil && len(changelistOwnerKinds) != len(changelistPatchsets)) {
				panic("Changelist arrays have mismatched length in Spanner")
			}
			changelists := make([]*pb.Changelist, 0, len(changelistHosts))
			for i := range changelistHosts {
				var ownerKind pb.ChangelistOwnerKind
				if changelistOwnerKinds != nil {
					ownerKind = OwnerKindFromDB(changelistOwnerKinds[i])
				}
				changelists = append(changelists, &pb.Changelist{
					Host:      DecompressHost(changelistHosts[i]),
					Change:    changelistChanges[i],
					Patchset:  int32(changelistPatchsets[i]),
					OwnerKind: ownerKind,
				})
			}
			tv.Changelists = changelists

			// Do not read more than the requested page size.
			if opts.PageSize != 0 && len(verdicts) >= opts.PageSize {
				// Signal we want to stop reading early.
				return complete
			}
			verdicts = append(verdicts, tv)
			itemsInThisLastQuery++
			return nil
		})
		queryDuration := time.Since(queryStartTime)
		if err != nil && err != complete {
			return nil, "", errors.Fmt("query test history for %q in %q: %w", opts.TestID, opts.Project, err)
		}

		var remainingItems int
		if opts.PageSize != 0 {
			remainingItems = opts.PageSize - len(verdicts)
		} else {
			// When page size = 0, there is no page size limit (though scanning may
			// still stop early if ctx has a deadline). Assume there are a lot of
			// items in the table.
			remainingItems = 1_000_000
		}
		if remainingItems <= 0 {
			// We have a full page. No need to read further.
			break
		}
		if !partitioner.HasMore() {
			// We have finished querying all partitions.
			break
		}

		var remainingTime time.Duration
		if hasSoftDeadline {
			remainingTime = time.Until(deadline)
		}
		var hasBudget bool
		partitionDays, hasBudget = nextPartitionDays(itemsInThisLastQuery, remainingItems, queryRange.Days(), queryDuration, hasSoftDeadline, remainingTime)
		if !hasBudget {
			stoppedEarly = true
			break
		}
	}

	if opts.PageSize != 0 && len(verdicts) == opts.PageSize {
		lastTV := verdicts[len(verdicts)-1]
		nextPageToken = pagination.Token(lastTV.PartitionTime.AsTime().Format(pageTokenTimeFormat), lastTV.VariantHash, lastTV.InvocationId)
	} else if stoppedEarly {
		// Position the continuation token immediately before lastQueryRange.Earliest
		// so findQueryInterval sets Latest = lastQueryRange.Earliest on the next call.
		nextPageToken = pagination.Token(lastQueryRange.Earliest.Add(-time.Microsecond).Format(pageTokenTimeFormat), "", "")
	}
	return verdicts, nextPageToken, nil
}

type verdictCountsV2 struct {
	Failed                     int64
	Flaky                      int64
	Passed                     int64
	Skipped                    int64
	ExecutionErrored           int64
	Precluded                  int64
	FailedExonerated           int64
	ExecutionErroredExonerated int64
	PrecludedExonerated        int64
}

type verdictCountsV1 struct {
	Unexpected          int64
	UnexpectedlySkipped int64
	Flaky               int64
	Exonerated          int64
	Expected            int64
}

// findQueryInterval returns the partition time range to query for this query.
// This considers:
// - The data retention period of the table
// - The pagination position
// - The query options
func findQueryInterval(opts ReadTestHistoryOptions, now time.Time, isDayGrouped bool) (TimeRange, error) {
	// Start with all times.
	result := TimeRange{
		Latest:   MaxSpannerTimestamp,
		Earliest: MinSpannerTimestamp,
	}
	if opts.PageToken != "" {
		// If we have paginated, start reading from the pagination point.
		// The pagination token contains the PartitionTime (or PartitionDate) as
		// the first component.
		tokens, err := pagination.ParseToken(opts.PageToken)
		if err != nil {
			return TimeRange{}, err
		}
		lastGroupTime, err := time.Parse(pageTokenTimeFormat, tokens[0])
		if err != nil {
			return TimeRange{}, err
		}
		if isDayGrouped {
			// For ReadTestHistoryStats, results are grouped by UTC day (PartitionDate).
			// Latest is an exclusive bound, and we need to scan the entire UTC day of
			// lastGroupTime to aggregate stats for the remaining variants on that day,
			// so truncate to the UTC day and add 24 hours.
			result.Latest = lastGroupTime.UTC().Add(24 * time.Hour)
		} else {
			// For ReadTestHistory, verdicts are ordered by exact PartitionTime DESC,
			// so no verdict on subsequent pages can have PartitionTime > lastGroupTime.
			// Since Latest is an exclusive bound, add 1 microsecond to treat lastGroupTime as inclusive.
			result.Latest = lastGroupTime.UTC().Add(time.Microsecond)
		}
	}
	// Intersect with the retention period of the table.
	result = result.Intersect(TimeRange{
		Latest:   now.UTC(),
		Earliest: now.UTC().Add(-90 * 24 * time.Hour), // table has 90 days data retention.
	})
	// Intersect with the requested time range.
	result = result.Intersect(TimeRangeFromProto(opts.TimeRange))
	return result, nil
}

// complete is an error used to indicate a callback does not need any more rows.
var complete = errors.New("callback does not want any more test verdicts")

// ReadTestHistoryStats reads stats of verdicts grouped by UTC dates from the
// spanner database.
// Must be called in a spanner transactional context.
//
// If opts.PageSize == 0, there is no page size limit; otherwise at most
// opts.PageSize groups are returned.
//
// When approaching ctx.Deadline(), ReadTestHistoryStats stops early
// and returns fewer than opts.PageSize groups (including zero groups) with
// a non-empty nextPageToken.
func ReadTestHistoryStats(ctx context.Context, opts ReadTestHistoryOptions, now time.Time) (groups []*pb.QueryTestHistoryStatsResponse_Group, nextPageToken string, err error) {
	var partitionsQueried int
	var stoppedEarly bool
	ctx, s := tracing.Start(ctx, "go.chromium.org/luci/analysis/internal/testresults.ReadTestHistoryStats", opts.traceAttrs()...)
	defer func() {
		tracing.End(s, err,
			attribute.Int("partitions_queried", partitionsQueried),
			attribute.Int("groups_returned", len(groups)),
			attribute.Bool("stopped_early", stoppedEarly),
		)
	}()

	// Find the partition time range to query.
	totalQueryInterval, err := findQueryInterval(opts, now, true)
	if err != nil {
		return nil, "", err
	}

	// For efficiency, do not query the all results for a test at once as the
	// query design is hard for Spanner to do a LIMIT-clause push down on.
	// (It will tend to read all rows for the test each time). Instead,
	// read a chunk of results, and only continue if we do not have enough
	// for a page.
	partitioner := totalQueryInterval.Partition()

	// Start querying at most 2 UTC days (typically today's fractional data plus yesterday).
	// After the first run, we will update our estimate of days to query.
	partitionDays := 2
	deadline, hasSoftDeadline := softDeadline(ctx)

	groups = make([]*pb.QueryTestHistoryStatsResponse_Group, 0, opts.PageSize)

	var lastQueryRange TimeRange
	// Keep reading until one of three conditions:
	// - We have finished reading all date partitions for this test.
	// - We have filled up a page of results.
	// - Less than 1 UTC day is estimated to fit before the soft deadline.
	for {
		queryRange, ok := partitioner.Next(partitionDays)
		if !ok {
			// We have finished querying all partitions.
			break
		}
		lastQueryRange = queryRange
		partitionsQueried++
		logging.Debugf(ctx, "Stats: querying interval from %v to %v (%v days).", queryRange.Earliest, queryRange.Latest, queryRange.Days())

		stmt, err := opts.statement("testHistoryStatsQuery", []string{"paginationDate", "paginationVariantHash"}, queryRange)
		if err != nil {
			return nil, "", err
		}

		var b spanutil.Buffer
		var itemsInThisLastQuery int
		queryStartTime := time.Now()
		err = span.Query(ctx, stmt).Do(func(row *spanner.Row) error {
			group := &pb.QueryTestHistoryStatsResponse_Group{}
			var (
				verdictCountsV2       verdictCountsV2
				verdictCountsV1       verdictCountsV1
				passedAvgDurationUsec spanner.NullInt64
			)
			err := b.FromSpanner(
				row,
				&group.PartitionTime,
				&group.VariantHash,
				&verdictCountsV2.Failed,
				&verdictCountsV2.Flaky,
				&verdictCountsV2.Passed,
				&verdictCountsV2.Skipped,
				&verdictCountsV2.ExecutionErrored,
				&verdictCountsV2.Precluded,
				&verdictCountsV2.FailedExonerated,
				&verdictCountsV2.ExecutionErroredExonerated,
				&verdictCountsV2.PrecludedExonerated,
				&verdictCountsV1.Unexpected,
				&verdictCountsV1.UnexpectedlySkipped,
				&verdictCountsV1.Flaky,
				&verdictCountsV1.Exonerated,
				&verdictCountsV1.Expected,
				&passedAvgDurationUsec,
			)
			if err != nil {
				return err
			}

			group.VerdictCounts = &pb.QueryTestHistoryStatsResponse_Group_VerdictCounts{
				Failed:                     int32(verdictCountsV2.Failed),
				Flaky:                      int32(verdictCountsV2.Flaky),
				Passed:                     int32(verdictCountsV2.Passed),
				Skipped:                    int32(verdictCountsV2.Skipped),
				ExecutionErrored:           int32(verdictCountsV2.ExecutionErrored),
				Precluded:                  int32(verdictCountsV2.Precluded),
				FailedExonerated:           int32(verdictCountsV2.FailedExonerated),
				ExecutionErroredExonerated: int32(verdictCountsV2.ExecutionErroredExonerated),
				PrecludedExonerated:        int32(verdictCountsV2.PrecludedExonerated),
			}
			group.UnexpectedCount = int32(verdictCountsV1.Unexpected)
			group.UnexpectedlySkippedCount = int32(verdictCountsV1.UnexpectedlySkipped)
			group.FlakyCount = int32(verdictCountsV1.Flaky)
			group.ExoneratedCount = int32(verdictCountsV1.Exonerated)
			group.ExpectedCount = int32(verdictCountsV1.Expected)
			if passedAvgDurationUsec.Valid {
				group.PassedAvgDuration = durationpb.New(time.Microsecond * time.Duration(passedAvgDurationUsec.Int64))
			}

			// Do not read more than the requested page size.
			if opts.PageSize != 0 && len(groups) >= opts.PageSize {
				// Signal we want to stop reading early.
				return complete
			}
			groups = append(groups, group)
			itemsInThisLastQuery++
			return nil
		})
		queryDuration := time.Since(queryStartTime)
		if err != nil && err != complete {
			return nil, "", errors.Fmt("query test history stats: %w", err)
		}

		var remainingItems int
		if opts.PageSize != 0 {
			remainingItems = opts.PageSize - len(groups)
		} else {
			// When page size = 0, there is no page size limit (though scanning may
			// still stop early if ctx has a deadline). Assume there are a lot of
			// items in the table.
			remainingItems = 1_000_000
		}
		if remainingItems <= 0 {
			// We have a full page. No need to read further.
			break
		}
		if !partitioner.HasMore() {
			// We have finished querying all partitions.
			break
		}

		var remainingTime time.Duration
		if hasSoftDeadline {
			remainingTime = time.Until(deadline)
		}
		var hasBudget bool
		partitionDays, hasBudget = nextPartitionDays(itemsInThisLastQuery, remainingItems, queryRange.Days(), queryDuration, hasSoftDeadline, remainingTime)
		if !hasBudget {
			stoppedEarly = true
			break
		}
	}

	if opts.PageSize != 0 && len(groups) == opts.PageSize {
		lastGroup := groups[len(groups)-1]
		nextPageToken = pagination.Token(lastGroup.PartitionTime.AsTime().Format(pageTokenTimeFormat), lastGroup.VariantHash)
	} else if stoppedEarly {
		// Position the continuation token at the UTC day immediately preceding
		// lastQueryRange.Earliest so findQueryInterval sets
		// Latest = lastQueryRange.Earliest on the next call.
		nextPageToken = pagination.Token(lastQueryRange.Earliest.Add(-24*time.Hour).Format(pageTokenTimeFormat), "")
	}
	return groups, nextPageToken, nil
}

// TestVariantRealm represents a row in the TestVariantRealm table.
type TestVariantRealm struct {
	Project           string
	TestID            string
	VariantHash       string
	SubRealm          string
	Variant           *pb.Variant
	LastIngestionTime time.Time
}

// ReadTestVariantRealms read test variant realms from the TestVariantRealms
// table.
// Must be called in a spanner transactional context.
func ReadTestVariantRealms(ctx context.Context, keys spanner.KeySet, fn func(tvr *TestVariantRealm) error) error {
	var b spanutil.Buffer
	fields := []string{"Project", "TestId", "VariantHash", "SubRealm", "Variant", "LastIngestionTime"}
	return span.Read(ctx, "TestVariantRealms", keys, fields).Do(
		func(row *spanner.Row) error {
			tvr := &TestVariantRealm{}
			err := b.FromSpanner(
				row,
				&tvr.Project,
				&tvr.TestID,
				&tvr.VariantHash,
				&tvr.SubRealm,
				&tvr.Variant,
				&tvr.LastIngestionTime,
			)
			if err != nil {
				return err
			}
			return fn(tvr)
		})
}

// TestVariantRealmSaveCols is the set of columns written to in a test variant
// realm save. Allocated here once to avoid reallocating on every save.
var TestVariantRealmSaveCols = []string{
	"Project", "TestId", "VariantHash", "SubRealm",
	"Variant", "LastIngestionTime",
}

// SaveUnverified creates a mutation to save the test variant realm into
// the TestVariantRealms table. The test variant realm is not verified.
// Must be called in spanner RW transactional context.
func (tvr *TestVariantRealm) SaveUnverified() *spanner.Mutation {
	vals := []any{
		tvr.Project, tvr.TestID, tvr.VariantHash, tvr.SubRealm,
		pbutil.VariantToStrings(tvr.Variant), tvr.LastIngestionTime,
	}
	return spanner.InsertOrUpdate("TestVariantRealms", TestVariantRealmSaveCols, vals)
}

// ReadVariantsOptions specifies options for ReadVariants().
type ReadVariantsOptions struct {
	Project          string
	TestID           string
	PreviousTestID   string // The ID this test previously used, if any.
	SubRealms        []string
	VariantPredicate *pb.VariantPredicate
	PageSize         int
	PageToken        string
}

// parseQueryVariantsPageToken parses the positions from the page token.
func parseQueryVariantsPageToken(pageToken string) (afterHash string, err error) {
	tokens, err := pagination.ParseToken(pageToken)
	if err != nil {
		return "", err
	}

	if len(tokens) != 1 {
		return "", pagination.InvalidToken(errors.Fmt("expected 1 components, got %d", len(tokens)))
	}

	return tokens[0], nil
}

// ReadVariants reads all the variants of the specified test from the
// spanner database.
// Must be called in a spanner transactional context.
func ReadVariants(ctx context.Context, opts ReadVariantsOptions) (variants []*pb.QueryVariantsResponse_VariantInfo, nextPageToken string, err error) {
	paginationVariantHash := ""
	if opts.PageToken != "" {
		paginationVariantHash, err = parseQueryVariantsPageToken(opts.PageToken)
		if err != nil {
			return nil, "", err
		}
	}

	params := map[string]any{
		"project":        opts.Project,
		"testId":         opts.TestID,
		"previousTestId": opts.PreviousTestID,
		"subRealms":      opts.SubRealms,

		// Control pagination.
		"limit":                 opts.PageSize,
		"paginationVariantHash": paginationVariantHash,
	}
	input := map[string]any{
		"hasLimit":          opts.PageSize > 0,
		"hasPreviousTestId": opts.PreviousTestID != "",
		"params":            params,
	}

	switch p := opts.VariantPredicate.GetPredicate().(type) {
	case *pb.VariantPredicate_Equals:
		input["hasVariantHash"] = true
		params["variantHash"] = pbutil.VariantHash(p.Equals)
	case *pb.VariantPredicate_Contains:
		if len(p.Contains.Def) > 0 {
			input["hasVariantKVs"] = true
			params["variantKVs"] = pbutil.VariantToStrings(p.Contains)
		}
	case *pb.VariantPredicate_HashEquals:
		input["hasVariantHash"] = true
		params["variantHash"] = p.HashEquals
	case nil:
		// No filter.
	default:
		panic(errors.Fmt("unexpected variant predicate %q", opts.VariantPredicate))
	}

	stmt, err := spanutil.GenerateStatement(variantsQueryTmpl, variantsQueryTmpl.Name(), input)
	if err != nil {
		return nil, "", err
	}
	stmt.Params = params

	var b spanutil.Buffer
	variants = make([]*pb.QueryVariantsResponse_VariantInfo, 0, opts.PageSize)
	err = span.Query(ctx, stmt).Do(func(row *spanner.Row) error {
		variant := &pb.QueryVariantsResponse_VariantInfo{}
		err := b.FromSpanner(
			row,
			&variant.VariantHash,
			&variant.Variant,
		)
		if err != nil {
			return err
		}
		variants = append(variants, variant)
		return nil
	})
	if err != nil {
		return nil, "", err
	}

	if opts.PageSize != 0 && len(variants) == opts.PageSize {
		lastVariant := variants[len(variants)-1]
		nextPageToken = pagination.Token(lastVariant.VariantHash)
	}
	return variants, nextPageToken, nil
}

// HasCleanSubmittedTestResultOptions specifies options for
// HasCleanSubmittedTestResult.
type HasCleanSubmittedTestResultOptions struct {
	Project  string
	TestID   string
	SubRealm string
	// RefHash is the 8-byte SourceRefHash to verify.
	RefHash []byte
}

const (
	// cleanSubmittedTestResultTimeout caps how long the TestResults existence
	// check may run before failing closed.
	cleanSubmittedTestResultTimeout = 3 * time.Second
	// cleanSubmittedTestResultMinParentRemaining is the minimum remaining parent
	// deadline reserved for the caller's main query.
	cleanSubmittedTestResultMinParentRemaining = 2 * time.Second
)

// HasCleanSubmittedTestResult reports whether TestResults contains at least one
// clean submitted row (no changelists and HasDirtySources IS NULL) within the
// 90-day retention window for (opts.Project, opts.TestID, opts.SubRealm,
// opts.RefHash).
//
// If the bounded query timeout expires while the parent context is still alive
// (or if insufficient parent deadline remains), it fails closed by returning
// (false, nil).
//
// Must be called with a single-use Spanner read-only context (span.Single),
// because the internal sub-timeout would close a shared ReadOnlyTransaction if
// it expired.
func HasCleanSubmittedTestResult(ctx context.Context, opts HasCleanSubmittedTestResultOptions, now time.Time) (found bool, err error) {
	timedOut := false
	ctx, s := tracing.Start(ctx, "go.chromium.org/luci/analysis/internal/testresults.HasCleanSubmittedTestResult",
		attribute.String("project", opts.Project),
		attribute.String("test_id", opts.TestID),
	)
	defer func() {
		tracing.End(s, err,
			attribute.Bool("found", found),
			attribute.Bool("timed_out", timedOut),
		)
	}()

	if opts.SubRealm == "" || len(opts.RefHash) != 8 {
		return false, nil
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}

	budget := cleanSubmittedTestResultTimeout
	if parentDeadline, ok := ctx.Deadline(); ok {
		remaining := time.Until(parentDeadline)
		if remaining <= cleanSubmittedTestResultMinParentRemaining {
			return false, nil
		}
		if available := remaining - cleanSubmittedTestResultMinParentRemaining; available < budget {
			budget = available
		}
	}
	qCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()

	stmt := spanner.NewStatement(hasCleanSubmittedTestResultSQL)
	stmt.Params = map[string]any{
		"project":      opts.Project,
		"testId":       opts.TestID,
		"subRealm":     opts.SubRealm,
		"refHash":      opts.RefHash,
		"earliestTime": now.UTC().Add(-90 * 24 * time.Hour),
	}

	err = span.Query(qCtx, stmt).Do(func(row *spanner.Row) error {
		found = true
		return nil
	})
	if err != nil {
		if ctx.Err() == nil && (errors.Is(err, context.DeadlineExceeded) || spanner.ErrCode(err) == codes.DeadlineExceeded || qCtx.Err() == context.DeadlineExceeded) {
			timedOut = true
			logging.Warningf(ctx, "Clean submitted test result check timed out for project %s test %s; failing closed", opts.Project, opts.TestID)
			return false, nil
		}
		return false, err
	}
	return found, nil
}

const hasCleanSubmittedTestResultSQL = `
	SELECT 1
	FROM TestResults
	WHERE
		Project = @project
		AND TestId = @testId
		AND PartitionTime >= @earliestTime
		AND SubRealm = @subRealm
		AND SourceRefHash = @refHash
		AND ARRAY_LENGTH(ChangelistHosts) = 0
		AND HasDirtySources IS NULL
	ORDER BY PartitionTime DESC
	LIMIT 1
`

var testHistoryQueryTmpl = template.Must(template.New("").Parse(`
	{{define "tvStatus"}}
		CASE
			WHEN ANY_VALUE(ExonerationReasons IS NOT NULL AND ARRAY_LENGTH(ExonerationReasons) > 0) THEN @exonerated
			-- Use COALESCE as IsUnexpected uses NULL to indicate false.
			WHEN LOGICAL_AND(NOT COALESCE(IsUnexpected, FALSE)) THEN @expected
			WHEN LOGICAL_AND(COALESCE(IsUnexpected, FALSE) AND Status = @skip) THEN @unexpectedlySkipped
			WHEN LOGICAL_AND(COALESCE(IsUnexpected, FALSE)) THEN @unexpected
			ELSE @flaky
		END TvStatus
	{{end}}
	{{define "tvStatusV2"}}
	  -- TODO: From August 2025, the COALESCE can be removed and the statement can
		-- rely only on StatusV2 as it will always be set.
		CASE
			WHEN LOGICAL_OR(COALESCE(StatusV2 = @passedV2, NOT COALESCE(IsUnexpected, FALSE) AND Status <> @skip)) AND LOGICAL_OR(COALESCE(StatusV2 = @failedV2, COALESCE(IsUnexpected, FALSE) AND Status <> @skip)) THEN @flakyVerdict
			WHEN LOGICAL_OR(COALESCE(StatusV2 = @passedV2, NOT COALESCE(IsUnexpected, FALSE) AND Status <> @skip)) THEN @passedVerdict
			WHEN LOGICAL_OR(COALESCE(StatusV2 = @failedV2, COALESCE(IsUnexpected, FALSE) AND Status <> @skip)) THEN @failedVerdict
			WHEN LOGICAL_OR(COALESCE(StatusV2 = @skippedV2, NOT COALESCE(IsUnexpected, FALSE) AND Status = @skip)) THEN @skippedVerdict
			WHEN LOGICAL_OR(COALESCE(StatusV2 = @executionErroredV2, COALESCE(IsUnexpected, FALSE) and Status = @skip)) THEN @executionErroredVerdict
			ELSE @precludedVerdict
		END TvStatusV2
	{{end}}

	{{define "testResultFilter"}}
		Project = @project
			AND (
				TestId = @testId
				{{if .hasPreviousTestId}}
					OR TestId = @previousTestId
				{{end}}
			)
			AND PartitionTime >= @onOrAfterTime
			AND PartitionTime < @beforeTime
			AND SubRealm IN UNNEST(@subRealms)
			{{if .hasVariantHash}}
				AND VariantHash = @variantHash
			{{end}}
			{{if .hasVariantKVs}}
				AND VariantHash IN (
					SELECT DISTINCT VariantHash
					FROM TestVariantRealms
					WHERE
						Project = @project
						AND (
							TestId = @testId
							{{if .hasPreviousTestId}}
								OR TestId = @previousTestId
							{{end}}
						)
						AND SubRealm IN UNNEST(@subRealms)
						AND (SELECT LOGICAL_AND(kv IN UNNEST(Variant)) FROM UNNEST(@variantKVs) kv)
				)
			{{end}}
			{{if .hasSubmittedFilter}}
				AND (ARRAY_LENGTH(ChangelistHosts) > 0) = @hasUnsubmittedChanges
			{{end}}
			{{if .excludeBisectionResults}}
				-- IsFromBisection uses NULL to indicate false.
				AND IsFromBisection IS NULL
			{{end}}
	{{end}}

	{{define "testHistoryQuery"}}
		SELECT
			TestId = @previousTestId AS IsPreviousTestId,
			PartitionTime,
			VariantHash,
			IngestedInvocationId,
			{{template "tvStatus" .}},
			{{template "tvStatusV2" .}},
			ANY_VALUE(ExonerationReasons IS NOT NULL AND ARRAY_LENGTH(ExonerationReasons) > 0) AS IsExonerated,
			CAST(AVG(IF(Status = @pass, RunDurationUsec, NULL)) AS INT64) AS PassedAvgDurationUsec,
			ANY_VALUE(ChangelistHosts) AS ChangelistHosts,
			ANY_VALUE(ChangelistChanges) AS ChangelistChanges,
			ANY_VALUE(ChangelistPatchsets) AS ChangelistPatchsets,
			ANY_VALUE(ChangelistOwnerKinds) AS ChangelistOwnerKinds,
		FROM TestResults
		WHERE
			{{template "testResultFilter" .}}
			{{if .pagination}}
				AND	(
					PartitionTime < TIMESTAMP(@paginationTime)
						OR (PartitionTime = TIMESTAMP(@paginationTime) AND VariantHash > @paginationVariantHash)
						OR (PartitionTime = TIMESTAMP(@paginationTime) AND VariantHash = @paginationVariantHash AND IngestedInvocationId > @paginationInvId)
				)
			{{end}}
		GROUP BY Project, TestId, PartitionTime, VariantHash, IngestedInvocationId
		ORDER BY
			PartitionTime DESC,
			TestId ASC,
			VariantHash ASC,
			IngestedInvocationId ASC
		{{if .hasLimit}}
			LIMIT @limit
		{{end}}
	{{end}}

	{{define "testHistoryStatsQuery"}}
		WITH verdicts AS (
			SELECT
				PartitionTime,
				VariantHash,
				IngestedInvocationId,
				{{template "tvStatus" .}},
				{{template "tvStatusV2" .}},
				ANY_VALUE(ExonerationReasons IS NOT NULL AND ARRAY_LENGTH(ExonerationReasons) > 0) As IsExonerated,
				COUNTIF(Status = @pass AND RunDurationUsec IS NOT NULL) AS PassedWithDurationCount,
				SUM(IF(Status = @pass, RunDurationUsec, 0)) AS SumPassedDurationUsec,
			FROM TestResults
			WHERE
				{{template "testResultFilter" .}}
				{{if .pagination}}
					AND	PartitionTime < TIMESTAMP_ADD(TIMESTAMP(@paginationDate), INTERVAL 1 DAY)
				{{end}}
			GROUP BY Project, TestId, PartitionTime, VariantHash, IngestedInvocationId
		)

		SELECT
			TIMESTAMP_TRUNC(PartitionTime, DAY, "UTC") AS PartitionDate,
			VariantHash,
			COUNTIF(TvStatusV2 = @failedVerdict) AS Failed,
			COUNTIF(TvStatusV2 = @flakyVerdict) AS Flaky,
			COUNTIF(TvStatusV2 = @passedVerdict) AS Passed,
			COUNTIF(TvStatusV2 = @skippedVerdict) AS Skipped,
			COUNTIF(TvStatusV2 = @executionErroredVerdict) AS ExecutionErrored,
			COUNTIF(TvStatusV2 = @precludedVerdict) AS Precluded,
			COUNTIF(TvStatusV2 = @failedVerdict AND IsExonerated) AS FailedExonerated,
			COUNTIF(TvStatusV2 = @executionErroredVerdict AND IsExonerated) AS ExecutionErroredExonerated,
			COUNTIF(TvStatusV2 = @precludedVerdict AND IsExonerated) AS PrecludedExonerated,
			COUNTIF(TvStatus = @unexpected) AS Unexpected,
			COUNTIF(TvStatus = @unexpectedlySkipped) AS UnexpectedlySkipped,
			COUNTIF(TvStatus = @flaky) AS Flaky,
			COUNTIF(TvStatus = @exonerated) AS Exonerated,
			COUNTIF(TvStatus = @expected) AS Expected,
			CAST(SAFE_DIVIDE(SUM(SumPassedDurationUsec), SUM(PassedWithDurationCount)) AS INT64) AS PassedAvgDurationUsec,
		FROM verdicts
		GROUP BY PartitionDate, VariantHash
		{{if .pagination}}
			HAVING
				PartitionDate < TIMESTAMP(@paginationDate)
					OR (PartitionDate = TIMESTAMP(@paginationDate) AND VariantHash > @paginationVariantHash)
		{{end}}
		ORDER BY
			PartitionDate DESC,
			VariantHash ASC
		{{if .hasLimit}}
			LIMIT @limit
		{{end}}
	{{end}}
`))

var variantsQueryTmpl = template.Must(template.New("variantsQuery").Parse(`
	SELECT
		VariantHash,
		ANY_VALUE(Variant) as Variant,
	FROM TestVariantRealms
	WHERE
		Project = @project
			AND (
				TestId = @testId
				{{if .hasPreviousTestId}}
					OR TestId = @previousTestId
				{{end}}
			)
			AND SubRealm IN UNNEST(@subRealms)
			{{if .hasVariantHash}}
				AND VariantHash = @variantHash
			{{end}}
			{{if .hasVariantKVs}}
				AND (SELECT LOGICAL_AND(kv IN UNNEST(Variant)) FROM UNNEST(@variantKVs) kv)
			{{end}}
			AND VariantHash > @paginationVariantHash
	GROUP BY VariantHash
	ORDER BY VariantHash ASC
	{{if .hasLimit}}
		LIMIT @limit
	{{end}}
`))
