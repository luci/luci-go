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

package testaggregations

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"

	bqpb "go.chromium.org/luci/analysis/proto/bq"
)

func TestExport(t *testing.T) {
	ftt.Run("Export", t, func(t *ftt.Test) {
		ctx := context.Background()
		ctx, _ = testclock.UseTime(ctx, testclock.TestRecentTimeLocal)
		client := NewFakeClient()
		exporter := NewExporter(client)

		createTime := timestamppb.New(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
		properties, err := structpb.NewStruct(map[string]any{"trigger": "BUILD"})
		assert.Loosely(t, err, should.BeNil)
		opts := ExportOptions{
			RootInvocation: &rdbpb.RootInvocation{
				RootInvocationId: "build-123",
				Realm:            "android:ci",
				State:            rdbpb.RootInvocation_SUCCEEDED,
				CreateTime:       createTime,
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
				Properties: properties,
			},
		}

		variant := &rdbpb.Variant{Def: map[string]string{"module_abi": "arm64"}}
		verdictCounts := &rdbpb.TestAggregation_VerdictCounts{Passed: 2, Failed: 1, Skipped: 1}
		startTime := timestamppb.New(time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC))
		endTime := timestamppb.New(time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC))
		skippedResultCounts := []*rdbpb.TestAggregation_SkippedReasonCount{
			{Kind: rdbpb.SkippedReason_DEMOTED, Count: 1},
		}
		failureResultCounts := []*rdbpb.TestAggregation_FailureReasonCount{
			{Kind: rdbpb.FailureReason_CRASH, Count: 1},
		}
		aggregations := []*rdbpb.TestAggregation{
			{
				Id: &rdbpb.TestIdentifierPrefix{
					Level: rdbpb.AggregationLevel_INVOCATION,
					Id:    &rdbpb.TestIdentifier{},
				},
				TotalVerdictCounts:  verdictCounts,
				StartTime:           startTime,
				EndTime:             endTime,
				SkippedResultCounts: skippedResultCounts,
				FailureResultCounts: failureResultCounts,
			},
			{
				Id: &rdbpb.TestIdentifierPrefix{
					Level: rdbpb.AggregationLevel_MODULE,
					Id: &rdbpb.TestIdentifier{
						ModuleName:        "module",
						ModuleScheme:      "junit",
						ModuleVariant:     variant,
						ModuleVariantHash: "variant-hash",
					},
				},
				TestIdPrefix:        ":module!junit",
				TotalVerdictCounts:  verdictCounts,
				StartTime:           startTime,
				EndTime:             endTime,
				SkippedResultCounts: skippedResultCounts,
				FailureResultCounts: failureResultCounts,
			},
			{
				Id: &rdbpb.TestIdentifierPrefix{
					Level: rdbpb.AggregationLevel_COARSE,
					Id: &rdbpb.TestIdentifier{
						ModuleName:        "module",
						ModuleScheme:      "junit",
						ModuleVariant:     variant,
						ModuleVariantHash: "variant-hash",
						CoarseName:        "com.example",
					},
				},
				TestIdPrefix:        ":module!junit:com.example",
				TotalVerdictCounts:  verdictCounts,
				StartTime:           startTime,
				EndTime:             endTime,
				SkippedResultCounts: skippedResultCounts,
				FailureResultCounts: failureResultCounts,
			},
			{
				Id: &rdbpb.TestIdentifierPrefix{
					Level: rdbpb.AggregationLevel_FINE,
					Id: &rdbpb.TestIdentifier{
						ModuleName:        "module",
						ModuleScheme:      "junit",
						ModuleVariant:     variant,
						ModuleVariantHash: "variant-hash",
						CoarseName:        "com.example",
						FineName:          "ExampleTest",
					},
				},
				TestIdPrefix:        ":module!junit:com.example:ExampleTest",
				TotalVerdictCounts:  verdictCounts,
				StartTime:           startTime,
				EndTime:             endTime,
				SkippedResultCounts: skippedResultCounts,
				FailureResultCounts: failureResultCounts,
			},
		}

		invocationRow := &bqpb.TestAggregationRow{
			Project:          "android",
			AggregationLevel: rdbpb.AggregationLevel_INVOCATION,
			DefinitionName:   "test-definition",
			PartitionTime:    createTime,
			RootInvocationId: "build-123",
			RootInvocationDefinition: &bqpb.RootInvocationDefinition{
				System:         "atp",
				Name:           "test-definition",
				Properties:     `{"run_target":"test-run-target"}`,
				PropertiesHash: "hash",
			},
			RootInvocationState:      rdbpb.RootInvocation_SUCCEEDED,
			RootInvocationProperties: `{"trigger":"BUILD"}`,
			TotalVerdictCounts:       verdictCounts,
			StartTime:                startTime,
			EndTime:                  endTime,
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
			SkippedResultCounts: skippedResultCounts,
			FailureResultCounts: failureResultCounts,
			InsertTime:          timestamppb.New(testclock.TestRecentTimeLocal),
		}
		moduleRow := proto.Clone(invocationRow).(*bqpb.TestAggregationRow)
		moduleRow.AggregationLevel = rdbpb.AggregationLevel_MODULE
		moduleRow.TestIdPrefix = ":module!junit"
		moduleRow.TestIdStructured = &bqpb.TestIdentifier{
			ModuleName:        "module",
			ModuleScheme:      "junit",
			ModuleVariant:     `{"module_abi":"arm64"}`,
			ModuleVariantHash: "variant-hash",
		}
		coarseRow := proto.Clone(moduleRow).(*bqpb.TestAggregationRow)
		coarseRow.AggregationLevel = rdbpb.AggregationLevel_COARSE
		coarseRow.TestIdPrefix = ":module!junit:com.example"
		coarseRow.TestIdStructured.CoarseName = "com.example"
		fineRow := proto.Clone(coarseRow).(*bqpb.TestAggregationRow)
		fineRow.AggregationLevel = rdbpb.AggregationLevel_FINE
		fineRow.TestIdPrefix = ":module!junit:com.example:ExampleTest"
		fineRow.TestIdStructured.FineName = "ExampleTest"
		expectedRows := []*bqpb.TestAggregationRow{invocationRow, moduleRow, coarseRow, fineRow}

		t.Run("Baseline", func(t *ftt.Test) {
			err := exporter.Export(ctx, aggregations, opts)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, client.Insertions, should.Match(expectedRows))
		})
		t.Run("Without definition", func(t *ftt.Test) {
			opts.RootInvocation.Definition = nil
			for _, row := range expectedRows {
				row.DefinitionName = ""
				row.RootInvocationDefinition = nil
			}

			err := exporter.Export(ctx, aggregations, opts)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, client.Insertions, should.Match(expectedRows))
		})
		t.Run("Without primary build", func(t *ftt.Test) {
			opts.RootInvocation.PrimaryBuild = nil
			for _, row := range expectedRows {
				row.PrimaryBuild = nil
			}

			err := exporter.Export(ctx, aggregations, opts)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, client.Insertions, should.Match(expectedRows))
		})
		t.Run("Empty aggregations", func(t *ftt.Test) {
			err := exporter.Export(ctx, nil, opts)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, client.Insertions, should.BeEmpty)
		})
		t.Run("Without root invocation", func(t *ftt.Test) {
			opts.RootInvocation = nil

			err := exporter.Export(ctx, aggregations, opts)
			assert.Loosely(t, err, should.ErrLike("root invocation must be specified"))
		})
		t.Run("Masked root invocation", func(t *ftt.Test) {
			opts.RootInvocation.IsMasked = true

			err := exporter.Export(ctx, aggregations, opts)
			assert.Loosely(t, err, should.ErrLike("root invocation must not be masked"))
		})
		t.Run("Nil aggregation", func(t *ftt.Test) {
			aggregations[1] = nil

			err := exporter.Export(ctx, aggregations, opts)
			assert.Loosely(t, err, should.ErrLike("aggregation must be specified"))
		})
		t.Run("Aggregation without ID", func(t *ftt.Test) {
			aggregations[1].Id = nil

			err := exporter.Export(ctx, aggregations, opts)
			assert.Loosely(t, err, should.ErrLike("aggregation id must be specified"))
		})
		t.Run("Aggregation with unspecified level", func(t *ftt.Test) {
			aggregations[1].Id.Level = rdbpb.AggregationLevel_AGGREGATION_LEVEL_UNSPECIFIED

			err := exporter.Export(ctx, aggregations, opts)
			assert.Loosely(t, err, should.ErrLike("aggregation level AGGREGATION_LEVEL_UNSPECIFIED is not supported"))
		})
		t.Run("Aggregation with CASE level", func(t *ftt.Test) {
			aggregations[1].Id.Level = rdbpb.AggregationLevel_CASE

			err := exporter.Export(ctx, aggregations, opts)
			assert.Loosely(t, err, should.ErrLike("aggregation level CASE is not supported"))
		})
		t.Run("Aggregation without test identifier", func(t *ftt.Test) {
			aggregations[1].Id.Id = nil

			err := exporter.Export(ctx, aggregations, opts)
			assert.Loosely(t, err, should.ErrLike("aggregation test identifier must be specified"))
		})
	})
}
