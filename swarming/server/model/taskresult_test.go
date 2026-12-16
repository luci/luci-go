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

package model

import (
	"bytes"
	"context"
	"crypto/rand"
	"testing"
	"time"

	"github.com/klauspost/compress/zlib"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/data/packedintset"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"

	apipb "go.chromium.org/luci/swarming/proto/api_v2"
	"go.chromium.org/luci/swarming/server/acls"
	"go.chromium.org/luci/swarming/server/cursor/cursorpb"
)

func TestResultDBInfo(t *testing.T) {
	t.Parallel()

	t.Run("ToProto", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			r := ResultDBInfo{}
			assert.Loosely(t, r.ToProto(), should.BeNil)
		})
		t.Run("ok", func(t *testing.T) {
			r := ResultDBInfo{Hostname: "abc.com", Invocation: "1234acb"}
			assert.Loosely(t, r.ToProto(), should.Resemble(&apipb.ResultDBInfo{
				Hostname:   "abc.com",
				Invocation: "1234acb",
			}))
		})
	})
}

func TestTaskResultSummary(t *testing.T) {
	t.Parallel()
	var testTime = time.Date(2023, time.January, 1, 2, 3, 4, 0, time.UTC)

	t.Run("With Datastore", func(t *testing.T) {
		setup := func(t *testing.T) (context.Context, *datastore.Key, TaskResultSummary) {
			t.Helper()
			ctx := memory.Use(context.Background())

			reqKey, err := TaskIDToRequestKey(ctx, "65aba3a3e6b99310")
			assert.NoErr(t, err)

			fullyPopulated := TaskResultSummary{
				TaskResultCommon: TaskResultCommon{
					State:               apipb.TaskState_COMPLETED,
					Modified:            testTime,
					BotVersion:          "bot_version_123",
					BotDimensions:       BotDimensions{"os": []string{"linux"}, "cpu": []string{"x86_64"}},
					BotIdleSince:        datastore.NewUnindexedOptional(testTime.Add(-30 * time.Minute)),
					BotLogsCloudProject: "example-cloud-project",
					ServerVersions:      []string{"v1.0"},
					CurrentTaskSlice:    1,
					Started:             datastore.NewIndexedNullable(testTime.Add(-1 * time.Hour)),
					Completed:           datastore.NewIndexedNullable(testTime),
					DurationSecs:        datastore.NewUnindexedOptional(3600.0),
					ExitCode:            datastore.NewUnindexedOptional(int64(0)),
					Failure:             false,
					InternalFailure:     false,
					StdoutChunks:        10,
					CASOutputRoot: CASReference{
						CASInstance: "cas-instance",
						Digest: CASDigest{
							Hash:      "cas-hash",
							SizeBytes: 1024,
						},
					},
					CIPDPins: CIPDInput{
						Server: "https://example.cipd.server",
						ClientPackage: CIPDPackage{
							PackageName: "client_pkg",
							Version:     "1.0.0",
							Path:        "client",
						},
					},
					ResultDBInfo: ResultDBInfo{
						Hostname:   "results.api.example.dev",
						Invocation: "inv123",
					},
					MissingCIPD: []CIPDPackage{
						{
							PackageName: "package",
							Version:     "version",
							Path:        "path",
						},
					},
					MissingCAS: []CASReference{
						{
							CASInstance: "cas-instance2",
							Digest: CASDigest{
								Hash:      "hash",
								SizeBytes: int64(100),
							},
						},
					},
				},
				Key:                  TaskResultSummaryKey(ctx, reqKey),
				BotID:                datastore.NewUnindexedOptional("bot123"),
				Created:              testTime.Add(-2 * time.Hour),
				Tags:                 []string{"tag1", "tag2"},
				RequestName:          "example-request",
				RequestUser:          "user@example.com",
				RequestPriority:      50,
				RequestAuthenticated: "authenticated-user@example.com",
				RequestRealm:         "example-realm",
				RequestPool:          "example-pool",
				RequestBotID:         "bot123",
				PropertiesHash:       datastore.NewIndexedOptional([]byte("prop-hash")),
				TryNumber:            datastore.NewIndexedNullable(int64(1)),
				CostUSD:              0.05,
				CostSavedUSD:         0.00,
				DedupedFrom:          "",
				ExpirationDelay:      datastore.NewUnindexedOptional(0.0),
			}
			return ctx, reqKey, fullyPopulated
		}

		t.Run("Can round trip", func(t *testing.T) {
			ctx, _, fullyPopulated := setup(t)
			assert.NoErr(t, datastore.Put(ctx, &fullyPopulated))
			loaded := TaskResultSummary{Key: fullyPopulated.Key}
			assert.NoErr(t, datastore.Get(ctx, &loaded))
			assert.Loosely(t, loaded, should.Resemble(fullyPopulated))
		})

		t.Run("ToProto", func(t *testing.T) {
			_, _, fullyPopulated := setup(t)
			assert.Loosely(t, fullyPopulated.ToProto(), should.Resemble(&apipb.TaskResultResponse{
				BotDimensions: []*apipb.StringListPair{
					{Key: "cpu", Value: []string{"x86_64"}},
					{Key: "os", Value: []string{"linux"}},
				},
				BotId:               "bot123",
				BotIdleSinceTs:      timestamppb.New(testTime.Add(-30 * time.Minute)),
				BotLogsCloudProject: "example-cloud-project",
				BotVersion:          "bot_version_123",
				CasOutputRoot: &apipb.CASReference{
					CasInstance: "cas-instance",
					Digest: &apipb.Digest{
						Hash:      "cas-hash",
						SizeBytes: 1024,
					},
				},
				CipdPins: &apipb.CipdPins{
					ClientPackage: &apipb.CipdPackage{
						PackageName: "client_pkg",
						Version:     "1.0.0",
						Path:        "client",
					},
				},
				CompletedTs:      timestamppb.New(testTime),
				CostsUsd:         []float32{0.05},
				CreatedTs:        timestamppb.New(testTime.Add(-2 * time.Hour)),
				CurrentTaskSlice: int32(1),
				Duration:         float32(3600),
				MissingCas: []*apipb.CASReference{
					{
						CasInstance: "cas-instance2",
						Digest: &apipb.Digest{
							Hash:      "hash",
							SizeBytes: int64(100),
						},
					},
				},
				MissingCipd: []*apipb.CipdPackage{
					{
						PackageName: "package",
						Version:     "version",
						Path:        "path",
					},
				},
				ModifiedTs: timestamppb.New(testTime),
				Name:       "example-request",
				ResultdbInfo: &apipb.ResultDBInfo{
					Hostname:   "results.api.example.dev",
					Invocation: "inv123",
				},
				RunId:          "65aba3a3e6b99311",
				ServerVersions: []string{"v1.0"},
				StartedTs:      timestamppb.New(testTime.Add(-1 * time.Hour)),
				State:          apipb.TaskState_COMPLETED,
				Tags:           []string{"tag1", "tag2"},
				TaskId:         "65aba3a3e6b99310",
				User:           "user@example.com",
			}))
		})

		t.Run("ToProto: mostly empty", func(t *testing.T) {
			ctx, reqKey, _ := setup(t)
			trs := TaskResultSummary{
				TaskResultCommon: TaskResultCommon{
					Modified: testTime,
				},
				Created: testTime.Add(-2 * time.Hour),
				Key:     TaskResultSummaryKey(ctx, reqKey),
			}
			assert.Loosely(t, trs.ToProto(), should.Resemble(&apipb.TaskResultResponse{
				CreatedTs:  timestamppb.New(testTime.Add(-2 * time.Hour)),
				ModifiedTs: timestamppb.New(testTime),
				TaskId:     "65aba3a3e6b99310",
			}))
		})
	})

	t.Run("TaskToRun association", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		reqKey, err := TaskIDToRequestKey(ctx, "65aba3a3e6b99310")
		assert.NoErr(t, err)

		ttr0 := &TaskToRun{
			Key:        TaskToRunKey(ctx, reqKey, 0, TaskToRunID(0)),
			Expiration: datastore.NewUnindexedOptional(testTime),
		}
		ttr1 := &TaskToRun{
			Key:        TaskToRunKey(ctx, reqKey, 0, TaskToRunID(1)),
			Expiration: datastore.NewUnindexedOptional(testTime.Add(time.Hour)),
		}

		trs := &TaskResultSummary{Key: TaskResultSummaryKey(ctx, reqKey)}

		trs.ActivateTaskToRun(ttr0)
		assert.That(t, trs.CurrentTaskSlice, should.Equal(int64(0)))
		assert.That(t, trs.SliceExpiration.Get(), should.Match(testTime))

		trs.ConsumeTaskToRun(ttr0, "claim-id", testTime)
		assert.That(t, trs.CurrentTaskSlice, should.Equal(int64(0)))
		assert.That(t, trs.SliceExpiration.IsSet(), should.BeFalse)
		assert.That(t, ttr0.ClaimID.Get(), should.Equal("claim-id"))
		assert.That(t, ttr0.Expiration.IsSet(), should.BeFalse)

		trs.ActivateTaskToRun(ttr1)
		assert.That(t, trs.CurrentTaskSlice, should.Equal(int64(1)))
		assert.That(t, trs.SliceExpiration.Get(), should.Match(testTime.Add(time.Hour)))
	})

	t.Run("CostsUSD", func(t *testing.T) {
		t.Run("ok", func(t *testing.T) {
			trs := TaskResultSummary{CostUSD: 100.00}
			assert.Loosely(t, trs.CostsUSD(), should.Match([]float32{float32(100)}))
		})

		t.Run("nil", func(t *testing.T) {
			trs := TaskResultSummary{}
			assert.Loosely(t, trs.CostsUSD(), should.BeNil)
		})
	})

	t.Run("PerformanceStats", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		reqKey, err := TaskIDToRequestKey(ctx, "65aba3a3e6b99310")
		assert.NoErr(t, err)

		t.Run("ok", func(t *testing.T) {
			trs := TaskResultSummary{
				Key: TaskResultSummaryKey(ctx, reqKey),
				TaskResultCommon: TaskResultCommon{
					State: apipb.TaskState_COMPLETED,
				},
			}
			ps := PerformanceStats{
				Key:                  PerformanceStatsKey(ctx, reqKey),
				BotOverheadSecs:      1,
				CacheTrim:            OperationStats{DurationSecs: 2},
				PackageInstallation:  OperationStats{DurationSecs: 3},
				NamedCachesInstall:   OperationStats{DurationSecs: 4},
				NamedCachesUninstall: OperationStats{DurationSecs: 5},
				Cleanup:              OperationStats{DurationSecs: 6},
				IsolatedDownload:     CASOperationStats{DurationSecs: 7},
				IsolatedUpload:       CASOperationStats{DurationSecs: 7},
			}
			assert.NoErr(t, datastore.Put(ctx, &trs, &ps))

			statsKey := trs.PerformanceStatsKey(ctx)
			assert.Loosely(t, statsKey, should.NotBeNil)
			stats := &PerformanceStats{Key: statsKey}
			assert.NoErr(t, datastore.Get(ctx, stats))

			resp, err := stats.ToProto()
			assert.NoErr(t, err)
			assert.Loosely(t, resp, should.Match(&apipb.PerformanceStats{
				BotOverhead:          float32(1),
				CacheTrim:            &apipb.OperationStats{Duration: float32(2)},
				PackageInstallation:  &apipb.OperationStats{Duration: float32(3)},
				NamedCachesInstall:   &apipb.OperationStats{Duration: float32(4)},
				NamedCachesUninstall: &apipb.OperationStats{Duration: float32(5)},
				Cleanup:              &apipb.OperationStats{Duration: float32(6)},
				IsolatedDownload:     &apipb.CASOperationStats{Duration: float32(7)},
				IsolatedUpload:       &apipb.CASOperationStats{Duration: float32(7)},
			}))
		})
	})

	t.Run("TaskAuthInfo", func(t *testing.T) {
		t.Run("Fresh enough entity", func(t *testing.T) {
			ctx := memory.Use(context.Background())
			reqKey, err := TaskIDToRequestKey(ctx, "65aba3a3e6b99310")
			assert.NoErr(t, err)

			trs := TaskResultSummary{
				Key:                  TaskResultSummaryKey(ctx, reqKey),
				RequestAuthenticated: "authenticated-user@example.com",
				RequestRealm:         "example-realm",
				RequestPool:          "example-pool",
				RequestBotID:         "bot123",
			}

			info, err := trs.TaskAuthInfo(ctx)
			assert.NoErr(t, err)
			assert.Loosely(t, info, should.Resemble(&acls.TaskAuthInfo{
				TaskID:    "65aba3a3e6b99310",
				Realm:     "example-realm",
				Pool:      "example-pool",
				BotID:     "bot123",
				Submitter: "authenticated-user@example.com",
			}))
		})

		t.Run("Old entity", func(t *testing.T) {
			ctx := memory.Use(context.Background())
			reqKey, err := TaskIDToRequestKey(ctx, "65aba3a3e6b99310")
			assert.NoErr(t, err)

			trs := TaskResultSummary{
				Key: TaskResultSummaryKey(ctx, reqKey),
			}

			assert.NoErr(t, datastore.Put(ctx, &TaskRequest{
				Key:           reqKey,
				Realm:         "request-realm",
				Authenticated: "request-user@example.com",
				TaskSlices: []TaskSlice{
					{
						Properties: TaskProperties{
							Dimensions: TaskDimensions{
								"pool": {"request-pool"},
							},
						},
					},
				},
			}))

			info, err := trs.TaskAuthInfo(ctx)
			assert.NoErr(t, err)
			assert.Loosely(t, info, should.Resemble(&acls.TaskAuthInfo{
				TaskID:    "65aba3a3e6b99310",
				Realm:     "request-realm",
				Pool:      "request-pool",
				Submitter: "request-user@example.com",
			}))
		})
	})

	t.Run("GetOutput", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		reqKey, err := TaskIDToRequestKey(ctx, "65aba3a3e6b99310")
		assert.NoErr(t, err)

		// Generate non-repeating text, to make sure that offsets are respected
		// precisely (no off by one errors) when reading chunks.
		var expectedOutput bytes.Buffer
		var chunkIndex int64

		writeChunk := func(size int, store bool) {
			if !store {
				expectedOutput.Write(emptyChunk)
				chunkIndex++
				return
			}

			buf := make([]byte, size)
			if _, err := rand.Read(buf); err != nil {
				panic(err)
			}
			expectedOutput.Write(buf)

			var compressed bytes.Buffer
			w := zlib.NewWriter(&compressed)
			if _, err := w.Write(buf); err != nil {
				panic(err)
			}
			if err := w.Close(); err != nil {
				panic(err)
			}

			err := datastore.Put(ctx, &TaskOutputChunk{
				Key:   TaskOutputChunkKey(ctx, reqKey, chunkIndex),
				Chunk: compressed.Bytes(),
			})
			if err != nil {
				panic(err)
			}
			chunkIndex++
		}

		const unfinishedSize = 1000

		// A bunch of complete chunks, one missing chunk and one unfinished chunk.
		writeChunk(ChunkSize, true)
		writeChunk(ChunkSize, true)
		writeChunk(ChunkSize, false) // missing in the datastore
		writeChunk(ChunkSize, true)
		writeChunk(unfinishedSize, true) // incomplete, being written now

		const totalSize = ChunkSize*4 + unfinishedSize
		assert.Loosely(t, expectedOutput.Len(), should.Equal(totalSize))

		trs := TaskResultSummary{
			TaskResultCommon: TaskResultCommon{StdoutChunks: chunkIndex},
			Key:              TaskResultSummaryKey(ctx, reqKey),
			TryNumber:        datastore.NewIndexedNullable(int64(1)),
		}

		assertExpectedOutput := func(t *testing.T, offset, length, expectedLen int) {
			t.Helper()
			var expected []byte
			all := expectedOutput.Bytes()
			expected = all[offset:min(offset+length, len(all))]
			assert.Loosely(t, len(expected), should.Equal(expectedLen))

			got, err := trs.GetOutput(ctx, int64(offset), int64(length))
			assert.NoErr(t, err)
			assert.Loosely(t, len(got), should.Equal(expectedLen))
			assert.Loosely(t, got, should.Resemble(expected))
		}

		t.Run("No offset", func(t *testing.T) {
			// Reading a part of the first chunk.
			assertExpectedOutput(t, 0, 100, 100)
			// Reading one chunk precisely.
			assertExpectedOutput(t, 0, ChunkSize, ChunkSize)
			// Reading one chunk and a little more.
			assertExpectedOutput(t, 0, ChunkSize+1, ChunkSize+1)
			// Reading one chunk and a lot more.
			assertExpectedOutput(t, 0, 2*ChunkSize-1, 2*ChunkSize-1)
			// Reading two chunks precisely.
			assertExpectedOutput(t, 0, ChunkSize*2, ChunkSize*2)
			// Reading two chunks and a bit of a missing chunk.
			assertExpectedOutput(t, 0, ChunkSize*2+100, ChunkSize*2+100)
			// Reading 4 chunks, with the missing one in the middle.
			assertExpectedOutput(t, 0, ChunkSize*3+100, ChunkSize*3+100)
			// Reading all available output.
			assertExpectedOutput(t, 0, ChunkSize*5, totalSize)
		})

		t.Run("With offset within the first chunk", func(t *testing.T) {
			// Reading a part of the first chunk.
			assertExpectedOutput(t, 200, 100, 100)
			// Reading one chunk precisely.
			assertExpectedOutput(t, 200, ChunkSize-200, ChunkSize-200)
			// Reading two chunks.
			assertExpectedOutput(t, 200, ChunkSize, ChunkSize)
			// Reading all available output.
			assertExpectedOutput(t, 200, ChunkSize*5, totalSize-200)
		})

		t.Run("With offset within non-first chunk", func(t *testing.T) {
			// Reading a part of the chunk.
			assertExpectedOutput(t, 2*ChunkSize+200, 100, 100)
			// Reading one chunk precisely.
			assertExpectedOutput(t, 2*ChunkSize+200, ChunkSize-200, ChunkSize-200)
			// Reading two chunk.
			assertExpectedOutput(t, 2*ChunkSize+200, ChunkSize, ChunkSize)
			// Reading all available output.
			assertExpectedOutput(t, 2*ChunkSize+200, ChunkSize*5, totalSize-2*ChunkSize-200)
		})

		t.Run("With offset in the last chunk", func(t *testing.T) {
			// Reading a part of the last chunk
			assertExpectedOutput(t, 4*ChunkSize+100, 100, 100)
			// Reading all available data in the last chunk.
			assertExpectedOutput(t, 4*ChunkSize+100, ChunkSize, unfinishedSize-100)
			// Reading the last available byte.
			assertExpectedOutput(t, totalSize-1, ChunkSize, 1)
		})

		t.Run("With offset outside of available range", func(t *testing.T) {
			// Precisely after the last byte.
			got, err := trs.GetOutput(ctx, 4*ChunkSize+unfinishedSize, 10000)
			assert.NoErr(t, err)
			assert.Loosely(t, got, should.HaveLength(0))

			// Pointing to an incomplete portion of the last chunk.
			got, err = trs.GetOutput(ctx, 4*ChunkSize+unfinishedSize+100, 10000)
			assert.NoErr(t, err)
			assert.Loosely(t, got, should.HaveLength(0))

			// Outside of the last chunk entirely.
			got, err = trs.GetOutput(ctx, 5*ChunkSize+1, 10000)
			assert.NoErr(t, err)
			assert.Loosely(t, got, should.HaveLength(0))
		})
	})

	t.Run("TaskResultSummaryFromID", func(t *testing.T) {
		t.Run("empty_id", func(t *testing.T) {
			ctx := memory.Use(context.Background())
			_, err := TaskResultSummaryFromID(ctx, "")
			assert.That(t, err, should.ErrLike("task_id is required"))
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})

		t.Run("invalid_id", func(t *testing.T) {
			ctx := memory.Use(context.Background())
			_, err := TaskResultSummaryFromID(ctx, "not_a_task_id")
			assert.That(t, err, should.ErrLike("bad task ID"))
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})

		t.Run("not_found", func(t *testing.T) {
			ctx := memory.Use(context.Background())
			_, err := TaskResultSummaryFromID(ctx, "65aba3a3e6b99310")
			assert.That(t, err, should.ErrLike("no such task"))
			assert.That(t, err, grpccode.ShouldBe(codes.NotFound))
		})

		t.Run("ok", func(t *testing.T) {
			ctx := memory.Use(context.Background())
			taskID := "65aba3a3e6b99310"
			reqKey, err := TaskIDToRequestKey(ctx, taskID)
			assert.NoErr(t, err)
			tr := &TaskRequest{
				Key: reqKey,
			}
			trs := &TaskResultSummary{
				Key: TaskResultSummaryKey(ctx, reqKey),
				TaskResultCommon: TaskResultCommon{
					State: apipb.TaskState_COMPLETED,
				},
			}
			assert.NoErr(t, datastore.Put(ctx, tr, trs))
			res, err := TaskResultSummaryFromID(ctx, taskID)
			assert.NoErr(t, err)
			assert.That(t, res.ToProto(), should.Match(trs.ToProto()))
		})
	})

	t.Run("NewTaskResultSummary", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		key, err := TaskIDToRequestKey(ctx, "65aba3a3e6b99310")
		assert.NoErr(t, err)

		created := testclock.TestRecentTimeUTC
		now := created.Add(time.Minute)
		req := &TaskRequest{
			Key:           key,
			Created:       created,
			Name:          "name",
			Authenticated: "authenticated",
			User:          "user",
			Tags:          []string{"tag1", "tag2"},
			Realm:         "realm",
			Priority:      123,
			TaskSlices: []TaskSlice{
				{
					Properties: TaskProperties{
						Dimensions: TaskDimensions{
							"d1":   {"v1", "v2"},
							"pool": {"pool"},
							"id":   {"bot123"},
						},
					},
				},
			},
		}
		srvVer := "v1.0"

		expected := &TaskResultSummary{
			Key: TaskResultSummaryKey(ctx, key),
			TaskResultCommon: TaskResultCommon{
				State:          apipb.TaskState_PENDING,
				Modified:       now,
				ServerVersions: []string{srvVer},
			},
			Created:              created,
			Tags:                 []string{"tag1", "tag2"},
			RequestName:          "name",
			RequestUser:          "user",
			RequestPriority:      123,
			RequestAuthenticated: "authenticated",
			RequestRealm:         "realm",
			RequestPool:          "pool",
			RequestBotID:         "bot123",
		}
		res := NewTaskResultSummary(ctx, req, srvVer, now)
		assert.That(t, res.ToProto(), should.Match(expected.ToProto()))
	})
}

func TestTaskRunResult(t *testing.T) {
	t.Parallel()
	var testTime = time.Date(2023, time.January, 1, 2, 3, 4, 0, time.UTC)

	setup := func(t *testing.T) (context.Context, TaskRunResult) {
		t.Helper()
		ctx := memory.Use(context.Background())

		reqKey, err := TaskIDToRequestKey(ctx, "65aba3a3e6b99310")
		assert.NoErr(t, err)

		fullyPopulated := TaskRunResult{
			TaskResultCommon: TaskResultCommon{
				State:               apipb.TaskState_COMPLETED,
				Modified:            testTime,
				BotVersion:          "bot_version_123",
				BotDimensions:       BotDimensions{"os": []string{"linux"}, "cpu": []string{"x86_64"}},
				BotIdleSince:        datastore.NewUnindexedOptional(testTime.Add(-30 * time.Minute)),
				BotLogsCloudProject: "example-cloud-project",
				ServerVersions:      []string{"v1.0"},
				CurrentTaskSlice:    1,
				Started:             datastore.NewIndexedNullable(testTime.Add(-1 * time.Hour)),
				Completed:           datastore.NewIndexedNullable(testTime),
				DurationSecs:        datastore.NewUnindexedOptional(3600.0),
				ExitCode:            datastore.NewUnindexedOptional(int64(0)),
				Failure:             false,
				InternalFailure:     false,
				StdoutChunks:        10,
				CASOutputRoot: CASReference{
					CASInstance: "cas-instance",
					Digest: CASDigest{
						Hash:      "cas-hash",
						SizeBytes: 1024,
					},
				},
				CIPDPins: CIPDInput{
					Server: "https://example.cipd.server",
					ClientPackage: CIPDPackage{
						PackageName: "client_pkg",
						Version:     "1.0.0",
						Path:        "client",
					},
				},
				ResultDBInfo: ResultDBInfo{
					Hostname:   "results.api.example.dev",
					Invocation: "inv123",
				},
				MissingCIPD: []CIPDPackage{
					{
						PackageName: "package",
						Version:     "version",
						Path:        "path",
					},
				},
				MissingCAS: []CASReference{
					{
						CASInstance: "cas-instance2",
						Digest: CASDigest{
							Hash:      "hash",
							SizeBytes: int64(100),
						},
					},
				},
			},
			Key:            TaskRunResultKey(ctx, reqKey),
			RequestCreated: testTime,
			RequestTags:    []string{"a:b", "c:d"},
			RequestName:    "request-name",
			RequestUser:    "request-user",
			BotID:          "some-bot-id",
			CostUSD:        123.456,
			Killing:        true,
			DeadAfter:      datastore.NewUnindexedOptional(testTime.Add(time.Hour)),
		}
		return ctx, fullyPopulated
	}

	t.Run("Can round-trip", func(t *testing.T) {
		ctx, fullyPopulated := setup(t)
		assert.NoErr(t, datastore.Put(ctx, &fullyPopulated))
		loaded := TaskRunResult{Key: fullyPopulated.Key}
		assert.NoErr(t, datastore.Get(ctx, &loaded))
		assert.Loosely(t, loaded, should.Resemble(fullyPopulated))
	})

	t.Run("ToProto", func(t *testing.T) {
		_, fullyPopulated := setup(t)
		assert.Loosely(t, fullyPopulated.ToProto(), should.Resemble(&apipb.TaskResultResponse{
			BotDimensions: []*apipb.StringListPair{
				{Key: "cpu", Value: []string{"x86_64"}},
				{Key: "os", Value: []string{"linux"}},
			},
			BotId:               "some-bot-id",
			BotIdleSinceTs:      timestamppb.New(testTime.Add(-30 * time.Minute)),
			BotLogsCloudProject: "example-cloud-project",
			BotVersion:          "bot_version_123",
			CasOutputRoot: &apipb.CASReference{
				CasInstance: "cas-instance",
				Digest: &apipb.Digest{
					Hash:      "cas-hash",
					SizeBytes: 1024,
				},
			},
			CipdPins: &apipb.CipdPins{
				ClientPackage: &apipb.CipdPackage{
					PackageName: "client_pkg",
					Version:     "1.0.0",
					Path:        "client",
				},
			},
			CompletedTs:      timestamppb.New(testTime),
			CostsUsd:         []float32{123.456},
			CreatedTs:        timestamppb.New(testTime),
			CurrentTaskSlice: int32(1),
			Duration:         float32(3600),
			MissingCas: []*apipb.CASReference{
				{
					CasInstance: "cas-instance2",
					Digest: &apipb.Digest{
						Hash:      "hash",
						SizeBytes: int64(100),
					},
				},
			},
			MissingCipd: []*apipb.CipdPackage{
				{
					PackageName: "package",
					Version:     "version",
					Path:        "path",
				},
			},
			ModifiedTs: timestamppb.New(testTime),
			Name:       "request-name",
			ResultdbInfo: &apipb.ResultDBInfo{
				Hostname:   "results.api.example.dev",
				Invocation: "inv123",
			},
			RunId:          "65aba3a3e6b99311",
			ServerVersions: []string{"v1.0"},
			StartedTs:      timestamppb.New(testTime.Add(-1 * time.Hour)),
			State:          apipb.TaskState_COMPLETED,
			Tags:           []string{"a:b", "c:d"},
			TaskId:         "65aba3a3e6b99310",
			User:           "request-user",
		}))
	})
}

func TestPerformanceStats(t *testing.T) {
	t.Parallel()

	t.Run("With Datastore", func(t *testing.T) {
		ctx := memory.Use(context.Background())

		reqKey, err := TaskIDToRequestKey(ctx, "65aba3a3e6b99310")
		assert.NoErr(t, err)

		fullyPopulated := PerformanceStats{
			Key:                  PerformanceStatsKey(ctx, reqKey),
			BotOverheadSecs:      1,
			CacheTrim:            OperationStats{DurationSecs: 2},
			PackageInstallation:  OperationStats{DurationSecs: 3},
			NamedCachesInstall:   OperationStats{DurationSecs: 4},
			NamedCachesUninstall: OperationStats{DurationSecs: 5},
			Cleanup:              OperationStats{DurationSecs: 6},
			IsolatedDownload:     CASOperationStats{DurationSecs: 7},
			IsolatedUpload:       CASOperationStats{DurationSecs: 7},
		}
		assert.NoErr(t, datastore.Put(ctx, &fullyPopulated))
		loaded := PerformanceStats{Key: PerformanceStatsKey(ctx, reqKey)}
		assert.NoErr(t, datastore.Get(ctx, &loaded))
		assert.Loosely(t, loaded, should.Resemble(fullyPopulated))
	})

	t.Run("ToProto", func(t *testing.T) {
		ctx := memory.Use(context.Background())

		reqKey, err := TaskIDToRequestKey(ctx, "65aba3a3e6b99310")
		assert.NoErr(t, err)

		t.Run("ok", func(t *testing.T) {
			ps := PerformanceStats{
				Key:                  PerformanceStatsKey(ctx, reqKey),
				BotOverheadSecs:      1,
				CacheTrim:            OperationStats{DurationSecs: 2},
				PackageInstallation:  OperationStats{DurationSecs: 3},
				NamedCachesInstall:   OperationStats{DurationSecs: 4},
				NamedCachesUninstall: OperationStats{DurationSecs: 5},
				Cleanup:              OperationStats{DurationSecs: 6},
				IsolatedDownload:     CASOperationStats{DurationSecs: 7},
				IsolatedUpload:       CASOperationStats{DurationSecs: 7},
			}
			resp, err := ps.ToProto()
			assert.NoErr(t, err)
			assert.Loosely(t, resp, should.Match(&apipb.PerformanceStats{
				BotOverhead:          float32(1),
				CacheTrim:            &apipb.OperationStats{Duration: float32(2)},
				PackageInstallation:  &apipb.OperationStats{Duration: float32(3)},
				NamedCachesInstall:   &apipb.OperationStats{Duration: float32(4)},
				NamedCachesUninstall: &apipb.OperationStats{Duration: float32(5)},
				Cleanup:              &apipb.OperationStats{Duration: float32(6)},
				IsolatedDownload:     &apipb.CASOperationStats{Duration: float32(7)},
				IsolatedUpload:       &apipb.CASOperationStats{Duration: float32(7)},
			}))
		})
		t.Run("error with CASOperationStats", func(t *testing.T) {
			ps := PerformanceStats{
				Key:                  PerformanceStatsKey(ctx, reqKey),
				BotOverheadSecs:      1,
				CacheTrim:            OperationStats{DurationSecs: 2},
				PackageInstallation:  OperationStats{DurationSecs: 3},
				NamedCachesInstall:   OperationStats{DurationSecs: 4},
				NamedCachesUninstall: OperationStats{DurationSecs: 5},
				Cleanup:              OperationStats{DurationSecs: 6},
				IsolatedDownload: CASOperationStats{
					DurationSecs: 7,
					ItemsCold:    []byte("aoasfasfaiof"),
				},
				IsolatedUpload: CASOperationStats{DurationSecs: 7},
			}
			_, err := ps.ToProto()
			assert.Loosely(t, err, should.ErrLike("failed to get zlib reader: zlib: invalid header"))
		})
	})
}

func TestOperationStats(t *testing.T) {
	t.Parallel()

	t.Run("ToProto", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			r := OperationStats{}
			assert.Loosely(t, r.ToProto(), should.BeNil)
		})

		t.Run("ok", func(t *testing.T) {
			r := OperationStats{DurationSecs: 1}
			assert.Loosely(t, r.ToProto(), should.Resemble(&apipb.OperationStats{
				Duration: 1,
			}))
		})
	})
}

func TestCASOperationStats(t *testing.T) {
	t.Parallel()

	t.Run("ToProto", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			r := CASOperationStats{}
			resp, err := r.ToProto()
			assert.NoErr(t, err)
			assert.Loosely(t, resp, should.BeNil)
		})

		t.Run("ok", func(t *testing.T) {
			r := CASOperationStats{
				DurationSecs: 1,
				InitialItems: 2,
				InitialSize:  3,
			}
			itemsColdBytes, err := packedintset.Pack([]int64{1, 2, 3})
			assert.NoErr(t, err)
			itemsHotBytes, err := packedintset.Pack([]int64{4, 5, 5, 6})
			assert.NoErr(t, err)
			r.ItemsCold = itemsColdBytes
			r.ItemsHot = itemsHotBytes
			resp, err := r.ToProto()
			assert.NoErr(t, err)
			assert.Loosely(t, resp, should.Resemble(&apipb.CASOperationStats{
				Duration:            1,
				InitialNumberItems:  2,
				InitialSize:         3,
				ItemsCold:           itemsColdBytes,
				ItemsHot:            itemsHotBytes,
				NumItemsCold:        3,
				TotalBytesItemsCold: 6,
				NumItemsHot:         4,
				TotalBytesItemsHot:  20,
			}))
		})

		t.Run("error with Unpack used for ItemsCold and ItemsHot", func(t *testing.T) {
			r := CASOperationStats{
				DurationSecs: 1,
				InitialItems: 2,
				InitialSize:  3,
				ItemsCold:    []byte("abcdefg"),
			}
			_, err := r.ToProto()
			assert.Loosely(t, err, should.ErrLike("failed to get zlib reader: zlib: invalid header"))
		})
	})
}

func TestTaskResultSummaryQueries(t *testing.T) {
	t.Parallel()
	ctx := memory.Use(context.Background())
	testTime := time.Date(2023, 1, 1, 2, 3, 4, 0, time.UTC)

	t.Run("FilterTasksByCreationTime: ok", func(t *testing.T) {
		q, err := FilterTasksByCreationTime(ctx,
			TaskResultSummaryQuery(),
			testTime,
			testTime.Add(1*time.Hour),
			nil,
		)
		assert.NoErr(t, err)
		fq, err := q.Finalize()
		assert.NoErr(t, err)
		assert.Loosely(t, fq.GQL(), should.Equal(
			"SELECT * FROM `TaskResultSummary` WHERE "+
				"`__key__` > KEY(DATASET(\"dev~app\"), \"TaskRequest\", 8793206122828791806, \"TaskResultSummary\", 1) AND "+
				"`__key__` <= KEY(DATASET(\"dev~app\"), \"TaskRequest\", 8793209897702391806, \"TaskResultSummary\", 1) "+
				"ORDER BY `__key__`",
		))
	})

	t.Run("FilterTasksByCreationTime: open end", func(t *testing.T) {
		q, err := FilterTasksByCreationTime(ctx,
			TaskResultSummaryQuery(),
			testTime,
			time.Time{},
			nil,
		)
		assert.NoErr(t, err)
		fq, err := q.Finalize()
		assert.NoErr(t, err)
		assert.Loosely(t, fq.GQL(), should.Equal(
			"SELECT * FROM `TaskResultSummary` WHERE "+
				"`__key__` <= KEY(DATASET(\"dev~app\"), \"TaskRequest\", 8793209897702391806, \"TaskResultSummary\", 1) "+
				"ORDER BY `__key__`",
		))
	})

	t.Run("FilterTasksByCreationTime: bad time", func(t *testing.T) {
		_, err := FilterTasksByCreationTime(ctx,
			TaskResultSummaryQuery(),
			time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
			time.Time{},
			nil,
		)
		assert.Loosely(t, err, should.ErrLike("invalid start time"))
	})

	t.Run("FilterTasksByCreationTime: with cursor", func(t *testing.T) {
		q, err := FilterTasksByCreationTime(ctx,
			TaskResultSummaryQuery(),
			testTime,
			testTime.Add(1*time.Hour),
			&cursorpb.TasksCursor{
				LastTaskRequestEntityId: 8793206122828796666, // larger than the original end age
			},
		)
		assert.NoErr(t, err)
		fq, err := q.Finalize()
		assert.NoErr(t, err)
		assert.Loosely(t, fq.GQL(), should.Equal(
			"SELECT * FROM `TaskResultSummary` WHERE "+
				"`__key__` > KEY(DATASET(\"dev~app\"), \"TaskRequest\", 8793206122828796666, \"TaskResultSummary\", 1) AND "+
				"`__key__` <= KEY(DATASET(\"dev~app\"), \"TaskRequest\", 8793209897702391806, \"TaskResultSummary\", 1) "+
				"ORDER BY `__key__`",
		))
	})

	t.Run("FilterTasksByCreationTime: with cursor past the start time", func(t *testing.T) {
		_, err := FilterTasksByCreationTime(ctx,
			TaskResultSummaryQuery(),
			testTime,
			testTime.Add(1*time.Hour),
			&cursorpb.TasksCursor{
				LastTaskRequestEntityId: 8793209897702391807, // larger than the start age
			},
		)
		assert.Loosely(t, err, should.ErrLike("the cursor is outside of the requested time range"))
	})

	t.Run("FilterTasksByCreationTime: many tasks in a millisecond", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		put := func(when time.Time, sfx int64) {
			reqKey, err := TimestampToRequestKey(ctx, when, sfx)
			assert.NoErr(t, err)
			assert.NoErr(t, datastore.Put(ctx, &TaskResultSummary{
				Key:     TaskResultSummaryKey(ctx, reqKey),
				Created: when,
			}))
		}

		// Create a bunch of tasks, all within the same millisecond.
		put(testTime, 0)
		put(testTime, 1)
		put(testTime, 2)
		put(testTime, 3)
		put(testTime, 4)
		put(testTime, 0xffff) // the last allowed suffix

		// The previous millisecond should be ignored.
		put(testTime.Add(-time.Millisecond), 0)
		put(testTime.Add(-time.Millisecond), 0xffff)
		// The next millisecond should be ignored.
		put(testTime.Add(time.Millisecond), 0)
		put(testTime.Add(time.Millisecond), 0xffff)

		datastore.GetTestable(ctx).CatchupIndexes()

		// Query tasks that happened within the testTime millisecond.
		query := func(lastSeenID int64, limit int) []int64 {
			var cur *cursorpb.TasksCursor
			if lastSeenID != 0 {
				cur = &cursorpb.TasksCursor{LastTaskRequestEntityId: lastSeenID}
			}
			q, err := FilterTasksByCreationTime(ctx,
				TaskResultSummaryQuery(),
				testTime,
				testTime.Add(time.Millisecond),
				cur,
			)
			if errors.Is(err, datastore.ErrNullQuery) {
				return nil
			}
			assert.NoErr(t, err)
			var out []int64
			for e, err := range datastore.RunQuery[*TaskResultSummary](ctx, q).Results {
				assert.NoErr(t, err)
				assert.Loosely(t, e.Created.Equal(testTime), should.BeTrue)
				out = append(out, e.TaskRequestKey().IntID())
				if len(out) == limit {
					break
				}
			}
			return out
		}

		// Entity IDs => suffixes passed to TimestampToRequestKey.
		suffixes := func(ids []int64) (out []int) {
			for _, id := range ids {
				id = id ^ taskRequestIDMask
				out = append(out, int(id>>4)&0xffff)
			}
			return
		}

		// Querying all tasks at once. Note that tasks scheduled within the same
		// millisecond are not ordered (that are ordered by an ID suffix, which is
		// random in prod, but deterministic in this test).
		assert.Loosely(t, suffixes(query(0, 100)), should.Resemble([]int{0xffff, 4, 3, 2, 1, 0}))

		// Querying with a cursor.
		q := query(0, 2)
		assert.Loosely(t, suffixes(q), should.Resemble([]int{0xffff, 4}))
		q = query(q[1], 2)
		assert.Loosely(t, suffixes(q), should.Resemble([]int{3, 2}))
		q = query(q[1], 2)
		assert.Loosely(t, suffixes(q), should.Resemble([]int{1, 0}))

		// This was the last page, but callers don't really know that yet (because
		// the listing ends exactly on the page boundary). When querying the next
		// page, we should get no results: this signals to callers the end of the
		// listing.
		q = query(q[1], 2)
		assert.Loosely(t, suffixes(q), should.Resemble([]int(nil)))
	})

	t.Run("FilterTasksByState: running", func(t *testing.T) {
		qs, mode := FilterTasksByState(TaskResultSummaryQuery(), apipb.StateQuery_QUERY_RUNNING, SplitOptimally)
		assert.Loosely(t, qs, should.HaveLength(1))
		assert.Loosely(t, mode, should.Equal(SplitOptimally))
		fq, err := qs[0].Finalize()
		assert.NoErr(t, err)
		assert.Loosely(t, fq.GQL(), should.Equal(
			"SELECT * FROM `TaskResultSummary` WHERE `state` = 16 ORDER BY `__key__`"))
	})

	t.Run("FilterTasksByState: pending+running", func(t *testing.T) {
		t.Run("SplitOptimally", func(t *testing.T) {
			qs, mode := FilterTasksByState(TaskResultSummaryQuery(), apipb.StateQuery_QUERY_PENDING_RUNNING, SplitOptimally)
			assert.Loosely(t, qs, should.HaveLength(1))
			assert.Loosely(t, mode, should.Equal(SplitCompletely))
			fq, err := qs[0].Finalize()
			assert.NoErr(t, err)
			assert.Loosely(t, fq.GQL(), should.Equal(
				"SELECT * FROM `TaskResultSummary` WHERE `state` IN ARRAY(16, 32) ORDER BY `__key__`"))
		})

		t.Run("SplitCompletely", func(t *testing.T) {
			qs, mode := FilterTasksByState(TaskResultSummaryQuery(), apipb.StateQuery_QUERY_PENDING_RUNNING, SplitCompletely)
			assert.Loosely(t, qs, should.HaveLength(2))
			assert.Loosely(t, mode, should.Equal(SplitCompletely))

			fq0, err := qs[0].Finalize()
			assert.NoErr(t, err)
			assert.Loosely(t, fq0.GQL(), should.Equal(
				"SELECT * FROM `TaskResultSummary` WHERE `state` = 16 ORDER BY `__key__`"))

			fq1, err := qs[1].Finalize()
			assert.NoErr(t, err)
			assert.Loosely(t, fq1.GQL(), should.Equal(
				"SELECT * FROM `TaskResultSummary` WHERE `state` = 32 ORDER BY `__key__`"))
		})
	})

	t.Run("FilterTasksByTags", func(t *testing.T) {
		tags := []*apipb.StringPair{
			{Key: "pool", Value: "chromium.tests"},
			{Key: "buildbucket_id", Value: "1"},
			{Key: "os", Value: "ubuntu1|ubuntu2"},
			{Key: "board", Value: "board1|board2"},
		}
		filter, err := NewFilter(tags, ValidateAsTags, false)
		assert.NoErr(t, err)

		queries, err := FilterTasksByTags(TaskResultSummaryQuery(), SplitOptimally, filter)
		assert.NoErr(t, err)
		assert.Loosely(t, len(queries), should.Equal(2))

		q1, err := queries[0].Finalize()
		assert.NoErr(t, err)
		assert.Loosely(t, q1.GQL(), should.Equal(
			"SELECT * FROM `TaskResultSummary` "+
				"WHERE "+
				"`tags` = \"board:board1\" AND "+
				"`tags` = \"buildbucket_id:1\" AND "+
				"`tags` = \"pool:chromium.tests\" AND "+
				"`tags` IN ARRAY(\"os:ubuntu1\", \"os:ubuntu2\") "+
				"ORDER BY `__key__`",
		))

		q2, err := queries[1].Finalize()
		assert.NoErr(t, err)
		assert.Loosely(t, q2.GQL(), should.Equal(
			"SELECT * FROM `TaskResultSummary` "+
				"WHERE "+
				"`tags` = \"board:board2\" AND "+
				"`tags` = \"buildbucket_id:1\" AND "+
				"`tags` = \"pool:chromium.tests\" AND "+
				"`tags` IN ARRAY(\"os:ubuntu1\", \"os:ubuntu2\") "+
				"ORDER BY `__key__`",
		))
	})
}

func TestPendingNow(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	now := testclock.TestRecentTimeUTC

	t.Run("normal", func(t *testing.T) {
		trs := &TaskResultSummary{
			TaskResultCommon: TaskResultCommon{
				Started: datastore.NewIndexedNullable(now.Add(-1 * time.Hour)),
			},
			Created: now.Add(-2 * time.Hour),
		}
		diff, deduped := trs.PendingNow(ctx, now)
		assert.Loosely(t, diff, should.Equal(time.Hour))
		assert.Loosely(t, deduped, should.BeFalse)
	})

	t.Run("not started", func(t *testing.T) {
		trs := &TaskResultSummary{
			Created: now.Add(-2 * time.Hour),
		}
		diff, deduped := trs.PendingNow(ctx, now)
		assert.Loosely(t, diff, should.Equal(2*time.Hour))
		assert.Loosely(t, deduped, should.BeFalse)
	})

	t.Run("deduped", func(t *testing.T) {
		trs := &TaskResultSummary{
			TaskResultCommon: TaskResultCommon{
				Started: datastore.NewIndexedNullable(now.Add(-1 * time.Hour)),
			},
			Created:     now.Add(-2 * time.Hour),
			DedupedFrom: "deduped",
		}
		diff, deduped := trs.PendingNow(ctx, now)
		assert.Loosely(t, diff, should.Equal(0))
		assert.Loosely(t, deduped, should.BeTrue)
	})

	t.Run("invalid diff", func(t *testing.T) {
		trs := &TaskResultSummary{
			Created: now.Add(-2 * time.Hour),
		}
		diff, deduped := trs.PendingNow(ctx, now.Add(-3*time.Hour))
		assert.Loosely(t, diff, should.Equal(0))
		assert.Loosely(t, deduped, should.BeFalse)
	})
}

func TestTaskMetricFields(t *testing.T) {
	t.Parallel()

	cases := []struct {
		tags           []string
		withDeviceType bool
		fields         TaskMetricFields
	}{
		{
			tags: []string{},
			fields: TaskMetricFields{
				RBE: "none",
			},
		},
		{
			tags: []string{
				"spec_name:some-spec",
				"rbe:ignored",
				"rbe:used",
				"project:proj",
				"subproject:subproj",
				"pool:some-pool",
				"device_type:ignored",
			},
			fields: TaskMetricFields{
				SpecName:     "some-spec",
				ProjectID:    "proj",
				SubprojectID: "subproj",
				Pool:         "some-pool",
				RBE:          "used",
			},
		},
		{
			tags: []string{
				"device_type:used",
			},
			withDeviceType: true,
			fields: TaskMetricFields{
				RBE:        "none",
				DeviceType: "used",
			},
		},
		{
			tags: []string{
				"buildername:builder",
			},
			fields: TaskMetricFields{
				SpecName: "builder",
				RBE:      "none",
			},
		},
		{
			tags: []string{
				"buildername:builder",
				"build_is_experimental:true",
			},
			fields: TaskMetricFields{
				SpecName: "builder:experimental",
				RBE:      "none",
			},
		},
		{
			tags: []string{
				"terminate:1",
			},
			fields: TaskMetricFields{
				SpecName: "swarming:terminate",
				RBE:      "none",
			},
		},
		{
			tags: []string{
				"swarming.terminate:1",
			},
			fields: TaskMetricFields{
				SpecName: "swarming:terminate",
				RBE:      "none",
			},
		},
	}
	for _, c := range cases {
		assert.That(t, (&TaskResultSummary{Tags: c.tags}).MetricFields(c.withDeviceType), should.Match(c.fields))
	}
}
