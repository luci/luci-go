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

// Package testaggregations handles exporting test aggregations to BigQuery.
package testaggregations

import (
	"context"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/errors"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"

	"go.chromium.org/luci/analysis/internal/bqutil"
	"go.chromium.org/luci/analysis/internal/perms"
	bqpb "go.chromium.org/luci/analysis/proto/bq"
)

// InsertClient defines an interface for inserting rows into BigQuery.
type InsertClient interface {
	// Insert inserts the given rows into BigQuery.
	Insert(ctx context.Context, rows []*bqpb.TestAggregationRow) error
}

// Exporter provides methods to stream test aggregations into BigQuery.
type Exporter struct {
	client InsertClient
}

// NewExporter instantiates a new Exporter. The given client is used
// to insert rows into BigQuery.
func NewExporter(client InsertClient) *Exporter {
	return &Exporter{client: client}
}

// ExportOptions captures context which will be exported
// alongside the test aggregations.
type ExportOptions struct {
	RootInvocation *rdbpb.RootInvocation
}

// Export exports the given test aggregations to BigQuery.
func (e *Exporter) Export(ctx context.Context, aggregations []*rdbpb.TestAggregation, opts ExportOptions) error {
	// Time to use as the insert time for all exported rows.
	// Timestamp all rows exported in one batch the same.
	insertTime := clock.Now(ctx)

	rows, err := prepareExportRows(aggregations, opts, insertTime)
	if err != nil {
		return errors.Fmt("prepare rows: %w", err)
	}

	if len(rows) == 0 {
		return nil
	}

	if err := e.client.Insert(ctx, rows); err != nil {
		return errors.Fmt("insert rows: %w", err)
	}
	return nil
}

// prepareExportRows prepares BigQuery export rows for ResultDB test
// aggregations.
func prepareExportRows(aggregations []*rdbpb.TestAggregation, opts ExportOptions, insertTime time.Time) ([]*bqpb.TestAggregationRow, error) {
	rootInvocation := opts.RootInvocation
	if rootInvocation == nil {
		return nil, errors.New("root invocation must be specified")
	}
	if rootInvocation.IsMasked {
		return nil, errors.New("root invocation must not be masked")
	}
	project, _, err := perms.SplitRealm(rootInvocation.Realm)
	if err != nil {
		return nil, errors.Fmt("invalid realm: %w", err)
	}
	definition, err := bqutil.RootInvocationDefinition(rootInvocation.Definition)
	if err != nil {
		return nil, errors.Fmt("root invocation definition: %w", err)
	}
	propertiesJSON, err := bqutil.MarshalStructPB(rootInvocation.Properties)
	if err != nil {
		return nil, errors.Fmt("marshal properties: %w", err)
	}
	primaryBuild := bqutil.BuildDescriptor(rootInvocation.PrimaryBuild)

	rows := make([]*bqpb.TestAggregationRow, 0, len(aggregations))
	for _, agg := range aggregations {
		if agg == nil {
			return nil, errors.New("aggregation must be specified")
		}
		if agg.Id == nil {
			return nil, errors.New("aggregation id must be specified")
		}
		var testIDStructured *bqpb.TestIdentifier
		switch agg.Id.Level {
		case rdbpb.AggregationLevel_INVOCATION:
		case rdbpb.AggregationLevel_MODULE, rdbpb.AggregationLevel_COARSE, rdbpb.AggregationLevel_FINE:
			if agg.Id.Id == nil {
				return nil, errors.New("aggregation test identifier must be specified")
			}
			testIDStructured, err = testIdentifier(agg.Id.Id)
			if err != nil {
				return nil, errors.Fmt("test_id_structured: %w", err)
			}
		default:
			return nil, errors.Fmt("aggregation level %v is not supported", agg.Id.Level)
		}
		rows = append(rows, &bqpb.TestAggregationRow{
			Project:                  project,
			AggregationLevel:         agg.Id.Level,
			DefinitionName:           rootInvocation.Definition.GetName(),
			TestIdPrefix:             agg.TestIdPrefix,
			PartitionTime:            rootInvocation.CreateTime,
			RootInvocationId:         rootInvocation.RootInvocationId,
			RootInvocationDefinition: definition,
			RootInvocationState:      rootInvocation.State,
			RootInvocationProperties: propertiesJSON,
			TestIdStructured:         testIDStructured,
			TotalVerdictCounts:       agg.TotalVerdictCounts,
			StartTime:                agg.StartTime,
			EndTime:                  agg.EndTime,
			PrimaryBuild:             primaryBuild,
			SkippedResultCounts:      agg.SkippedResultCounts,
			FailureResultCounts:      agg.FailureResultCounts,
			InsertTime:               timestamppb.New(insertTime),
		})
	}
	return rows, nil
}

// testIdentifier converts a ResultDB structured test identifier into its
// BigQuery export format.
func testIdentifier(id *rdbpb.TestIdentifier) (*bqpb.TestIdentifier, error) {
	variant, err := bqutil.VariantJSON(id.ModuleVariant)
	if err != nil {
		return nil, errors.Fmt("module variant: %w", err)
	}
	return &bqpb.TestIdentifier{
		ModuleName:        id.ModuleName,
		ModuleScheme:      id.ModuleScheme,
		ModuleVariant:     variant,
		ModuleVariantHash: id.ModuleVariantHash,
		CoarseName:        id.CoarseName,
		FineName:          id.FineName,
		CaseName:          id.CaseName,
	}, nil
}
