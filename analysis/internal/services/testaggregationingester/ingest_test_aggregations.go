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

// Package testaggregationingester ingests test aggregations from ResultDB.
package testaggregationingester

import (
	"context"
	"fmt"
	"slices"
	"time"

	"cloud.google.com/go/spanner"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/resultdb/pbutil"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"
	"go.chromium.org/luci/server"
	"go.chromium.org/luci/server/auth/realms"
	"go.chromium.org/luci/server/span"
	"go.chromium.org/luci/server/tq"

	"go.chromium.org/luci/analysis/internal/checkpoints"
	"go.chromium.org/luci/analysis/internal/config"
	"go.chromium.org/luci/analysis/internal/resultdb"
	"go.chromium.org/luci/analysis/internal/tasks/taskspb"
	"go.chromium.org/luci/analysis/internal/testaggregations"
	"go.chromium.org/luci/analysis/internal/tracing"

	// Add support for Spanner transactions in TQ.
	_ "go.chromium.org/luci/server/tq/txn/spanner"
)

// Keep checkpoints for 90 days, so that task retries within 90 days are safe.
const checkpointTTL = 90 * 24 * time.Hour

const (
	testAggregationIngestionTaskClass = "test-aggregation-ingestion"
	testAggregationIngestionQueue     = "test-aggregation-ingestion"
)

// pageSize is the number of test aggregations to query in each task.
const pageSize = 10000

// aggregationLevels are the aggregation levels to ingest, in order.
var aggregationLevels = []rdbpb.AggregationLevel{
	rdbpb.AggregationLevel_INVOCATION,
	rdbpb.AggregationLevel_MODULE,
	rdbpb.AggregationLevel_COARSE,
	rdbpb.AggregationLevel_FINE,
}

var taskClass = tq.RegisterTaskClass(tq.TaskClass{
	ID:        testAggregationIngestionTaskClass,
	Prototype: &taskspb.IngestTestAggregations{},
	Queue:     testAggregationIngestionQueue,
	Kind:      tq.FollowsContext,
})

// RegisterTaskHandler registers the task handler for ingesting test aggregations.
func RegisterTaskHandler(srv *server.Server) error {
	ctx := srv.Context
	bqClient, err := testaggregations.NewClient(ctx, srv.Options.CloudProject)
	if err != nil {
		return err
	}
	srv.RegisterCleanup(func(ctx context.Context) {
		err := bqClient.Close()
		if err != nil {
			logging.Errorf(ctx, "Cleaning up test aggregations BQ exporter client: %s", err)
		}
	})

	ingester := &testAggregationIngester{
		exporter: testaggregations.NewExporter(bqClient),
	}

	taskClass.AttachHandler(func(ctx context.Context, payload proto.Message) error {
		task := payload.(*taskspb.IngestTestAggregations)
		return ingester.run(ctx, task)
	})
	return nil
}

// Schedule enqueues a task to ingest test aggregations.
func Schedule(ctx context.Context, payload *taskspb.IngestTestAggregations) error {
	rootInvID, err := pbutil.ParseRootInvocationName(payload.RootInvocation)
	if err != nil {
		return err
	}
	project, _ := realms.Split(payload.Realm)

	return tq.AddTask(ctx, &tq.Task{
		Payload: payload,
		Title:   fmt.Sprintf("%s-%s-page-%v", project, rootInvID, payload.TaskIndex),
	})
}

// testAggregationIngester ingests test aggregations from ResultDB.
type testAggregationIngester struct {
	exporter *testaggregations.Exporter
}

func (i *testAggregationIngester) run(ctx context.Context, task *taskspb.IngestTestAggregations) error {
	if err := validatePayload(task); err != nil {
		return tq.Fatal.Apply(errors.Fmt("validate payload: %w", err))
	}

	rootInvName := task.RootInvocation
	project, _ := realms.Split(task.Realm)
	ctx = logging.SetFields(ctx, logging.Fields{"Project": project, "RootInvocation": rootInvName})

	isProjectEnabled, err := config.IsProjectEnabledForIngestion(ctx, project)
	if err != nil {
		return transient.Tag.Apply(err)
	}
	if !isProjectEnabled {
		// Project not enabled for data ingestion.
		return nil
	}

	// Create ResultDB client.
	rdbClient, err := resultdb.NewClient(ctx, task.ResultdbHost, project)
	if err != nil {
		return transient.Tag.Apply(err)
	}

	// Fetch test aggregations.
	req := &rdbpb.QueryTestAggregationsRequest{
		Parent: rootInvName,
		Predicate: &rdbpb.TestAggregationPredicate{
			AggregationLevel: task.AggregationLevel,
		},
		PageSize:  pageSize,
		PageToken: task.PageToken,
	}
	rsp, err := rdbClient.QueryTestAggregations(ctx, req)
	code := status.Code(err)
	if code == codes.NotFound {
		// Root invocation not found, end the task gracefully.
		logging.Warningf(ctx, "Root invocation not found.")
		return nil
	}
	if code == codes.PermissionDenied {
		logging.Warningf(ctx, "Query test aggregations permission denied.")
		return tq.Fatal.Apply(errors.Fmt("query test aggregations: %w", err))
	}
	if err != nil {
		// Other error.
		return transient.Tag.Apply(errors.Fmt("query test aggregations: %w", err))
	}

	// Schedule next task before the actual export.
	if next := nextTask(task, rsp.NextPageToken); next != nil {
		if err := scheduleNextTask(ctx, task, next); err != nil {
			return transient.Tag.Apply(errors.Fmt("schedule next test aggregation task: %w", err))
		}
	}
	// Export test aggregations.
	if len(rsp.Aggregations) > 0 {
		if err := i.exportTestAggregations(ctx, task, rdbClient, rsp.Aggregations); err != nil {
			return transient.Tag.Apply(errors.Fmt("export test aggregations: %w", err))
		}
	}
	return nil
}

// exportTestAggregations exports the page of test aggregations read by the
// given task to BigQuery. If the page has been exported before (e.g. in a
// previous try of this task), this method does nothing.
func (i *testAggregationIngester) exportTestAggregations(ctx context.Context, task *taskspb.IngestTestAggregations, rdbClient *resultdb.Client, aggregations []*rdbpb.TestAggregation) (retErr error) {
	ctx, s := tracing.Start(ctx, "go.chromium.org/luci/analysis/internal/services/testaggregationingester.exportTestAggregations")
	defer func() { tracing.End(s, retErr) }()

	project, _ := realms.Split(task.Realm)
	rootInvID, err := pbutil.ParseRootInvocationName(task.RootInvocation)
	if err != nil {
		return err
	}
	key := checkpoints.Key{
		Project:    project,
		ResourceID: fmt.Sprintf("%s/%s", task.ResultdbHost, rootInvID),
		ProcessID:  "test-aggregation-ingestion/export-test-aggregations",
		Uniquifier: fmt.Sprintf("%v", task.TaskIndex),
	}
	exists, err := checkpoints.Exists(span.Single(ctx), key)
	if err != nil {
		return errors.Fmt("test existence of checkpoint: %w", err)
	}
	if exists {
		// We already performed this export previously. Do not perform it
		// again to avoid duplicate rows in the destination table.
		return nil
	}

	rootInvocation, err := rdbClient.GetRootInvocation(ctx, task.RootInvocation)
	code := status.Code(err)
	if code == codes.NotFound {
		// Root invocation not found, end the task gracefully.
		logging.Warningf(ctx, "Root invocation not found.")
		return nil
	}
	if code == codes.PermissionDenied {
		// Root invocation not accessible, end the task gracefully.
		logging.Warningf(ctx, "Root invocation permission denied.")
		return nil
	}
	if err != nil {
		// Other error.
		return errors.Fmt("read root invocation: %w", err)
	}
	if rootInvocation.IsMasked {
		// Root invocation only partially accessible, end the task gracefully.
		logging.Warningf(ctx, "Root invocation is masked.")
		return nil
	}

	exportOptions := testaggregations.ExportOptions{
		RootInvocation: rootInvocation,
	}
	if err := i.exporter.Export(ctx, aggregations, exportOptions); err != nil {
		return errors.Fmt("export: %w", err)
	}
	// Create the checkpoint.
	ms := []*spanner.Mutation{checkpoints.Insert(ctx, key, checkpointTTL)}
	if _, err := span.Apply(ctx, ms); err != nil {
		return errors.Fmt("create checkpoint: %w", err)
	}
	return nil
}

// nextTask returns the task to ingest the next page of test aggregations,
// which is the first page of the next aggregation level if this task read the
// last page of its level. Returns nil if there is nothing left to ingest.
func nextTask(task *taskspb.IngestTestAggregations, nextPageToken string) *taskspb.IngestTestAggregations {
	next := proto.Clone(task).(*taskspb.IngestTestAggregations)
	next.TaskIndex = task.TaskIndex + 1
	if nextPageToken != "" {
		next.PageToken = nextPageToken
		return next
	}
	i := slices.Index(aggregationLevels, task.AggregationLevel)
	if i == len(aggregationLevels)-1 {
		return nil
	}
	next.AggregationLevel = aggregationLevels[i+1]
	next.PageToken = ""
	return next
}

// scheduleNextTask schedules the given continuation task of the given task.
// If a continuation task for this task has been previously scheduled
// (e.g. in a previous try of this task), this method does nothing.
func scheduleNextTask(ctx context.Context, task, next *taskspb.IngestTestAggregations) (retErr error) {
	ctx, s := tracing.Start(ctx, "go.chromium.org/luci/analysis/internal/services/testaggregationingester.scheduleNextTask")
	defer func() { tracing.End(s, retErr) }()

	project, _ := realms.Split(task.Realm)
	rootInvID, err := pbutil.ParseRootInvocationName(task.RootInvocation)
	if err != nil {
		return err
	}
	// Schedule the task transactionally, conditioned on it not having been
	// scheduled before.
	_, err = span.ReadWriteTransaction(ctx, func(ctx context.Context) error {
		key := checkpoints.Key{
			Project:    project,
			ResourceID: fmt.Sprintf("%s/%s", task.ResultdbHost, rootInvID),
			ProcessID:  "test-aggregation-ingestion/schedule-continuation",
			Uniquifier: fmt.Sprintf("%v", task.TaskIndex),
		}
		exists, err := checkpoints.Exists(ctx, key)
		if err != nil {
			return errors.Fmt("test existence of checkpoint: %w", err)
		}
		if exists {
			// Next task has already been created in the past. Do not create
			// it again.
			return nil
		}
		// Insert checkpoint.
		m := checkpoints.Insert(ctx, key, checkpointTTL)
		span.BufferWrite(ctx, m)

		if err := Schedule(ctx, next); err != nil {
			return errors.Fmt("schedule task: %w", err)
		}
		return nil
	})
	return err
}

func validatePayload(payload *taskspb.IngestTestAggregations) error {
	if payload.ResultdbHost == "" {
		return errors.New("resultdb host is required")
	}
	if err := pbutil.ValidateRootInvocationName(payload.RootInvocation); err != nil {
		return errors.Fmt("root invocation name: %w", err)
	}
	if err := realms.ValidateRealmName(payload.Realm, realms.GlobalScope); err != nil {
		return errors.Fmt("realm: %w", err)
	}
	if !slices.Contains(aggregationLevels, payload.AggregationLevel) {
		return errors.Fmt("aggregation level %v is not supported", payload.AggregationLevel)
	}
	if payload.TaskIndex <= 0 {
		return errors.New("task index must be positive")
	}
	return nil
}
