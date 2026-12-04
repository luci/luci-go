// Copyright 2021 The LUCI Authors.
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

package bqexporter

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"google.golang.org/genproto/googleapis/bytestream"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	artifactcontenttest "go.chromium.org/luci/resultdb/internal/artifactcontent/testutil"
	"go.chromium.org/luci/resultdb/internal/artifacts"
	"go.chromium.org/luci/resultdb/pbutil"
	bqpb "go.chromium.org/luci/resultdb/proto/bq"
	pb "go.chromium.org/luci/resultdb/proto/v1"
)

func TestGenerateArtifactBQRow(t *testing.T) {
	t.Parallel()

	ftt.Run("GenerateBQRow", t, func(t *ftt.Test) {
		input := &textArtifactRowInput{
			exported: &pb.Invocation{
				Name:       "invocations/exported",
				CreateTime: pbutil.MustTimestampProto(testclock.TestRecentTimeUTC),
				Realm:      "testproject:testrealm",
			},
			parent: &pb.Invocation{
				Name: "invocations/parent",
			},
			a: &pb.Artifact{
				Name:      "invocations/a/tests/ninja:%2F%2Fchrome%2Ftest:foo_tests%2FBarTest.DoBaz/results/result5/artifacts/a",
				SizeBytes: 2e7,
			},
			shardID: 0,
			content: "deadbeef",
		}
		row := input.toRow()
		actual, ok := row.content.(*bqpb.TextArtifactRowLegacy)
		assert.Loosely(t, ok, should.BeTrue)
		assert.Loosely(t, actual.Content, should.Match(input.content))

		assert.Loosely(t, row.id, should.Match([]byte(fmt.Sprintf("%s/%d", input.a.Name, input.shardID))))
	})
}

func TestEstimateJSONSize(t *testing.T) {
	t.Parallel()

	ftt.Run("EstimateJSONSize", t, func(t *ftt.Test) {
		testCases := []struct {
			name     string
			content  string
			expected int
		}{
			{
				name:     "empty string",
				content:  "",
				expected: 2, // ""
			},
			{
				name:     "simple string",
				content:  "hello world",
				expected: 13, // "hello world"
			},
			{
				name:     "backslashes",
				content:  `\\`,
				expected: 6, // "\\\\"
			},
			{
				name:     "invalid unicode",
				content:  "\xFF\xFF\xFF\xFF",
				expected: 26, // "\ufffd\ufffd\ufffd\ufffd"
			},
			{
				name:     "lower control characters",
				content:  "\x01\x02\n\t",
				expected: 26, // We assume 6 bytes per control character, plus two for the opening and closing quotes.
			},
		}

		for _, tc := range testCases {
			t.Run(tc.name, func(t *ftt.Test) {
				actual := estimateJSONSize(tc.content)
				assert.Loosely(t, actual, should.Equal(tc.expected))
			})
		}
	})
}

func TestEstimateJSONSizeEscapedASCII(t *testing.T) {
	t.Parallel()

	ftt.Run("EstimateJSONSize accounts for escaped quotes and HTML characters", t, func(t *ftt.Test) {
		for _, s := range []string{`"`, `<>&`, `<script attr="x">&</script>`} {
			marshaled, err := json.Marshal(s)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, estimateJSONSize(s), should.Equal(len(marshaled)))
		}
	})
}

type errByteStreamClient struct {
	bytestream.ByteStreamClient
	readErr error
	recvErr error
}

func (c *errByteStreamClient) Read(ctx context.Context, in *bytestream.ReadRequest, opts ...grpc.CallOption) (bytestream.ByteStream_ReadClient, error) {
	if c.readErr != nil {
		return nil, c.readErr
	}
	return &artifactcontenttest.FakeCASReader{
		ResErr: c.recvErr,
	}, nil
}

func TestDownloadArtifactContent(t *testing.T) {
	t.Parallel()

	ftt.Run("downloadArtifactContent", t, func(t *ftt.Test) {
		ctx := context.Background()
		opts := DefaultOptions()
		art := &artifact{
			Artifact: &artifacts.Artifact{
				Artifact: &pb.Artifact{
					Name:      "invocations/inv1/tests/t/results/r/artifacts/a",
					SizeBytes: 100,
				},
				RBECASHash: "sha256:deadbeef",
			},
			exported: &pb.Invocation{Name: "invocations/exported"},
			parent:   &pb.Invocation{Name: "invocations/inv1"},
		}

		t.Run("skips artifact without RBE-CAS hash", func(t *ftt.Test) {
			art.RBECASHash = ""
			b := &bqExporter{
				Options:      &opts,
				rbecasClient: &errByteStreamClient{readErr: status.Error(codes.Internal, "should not be called")},
				maxTokenSize: 10,
			}
			rowC := make(chan bigqueryRow, 1)
			assert.Loosely(t, b.downloadArtifactContent(ctx, art, rowC), should.BeNil)
			assert.Loosely(t, len(rowC), should.Equal(0))
		})

		t.Run("skips artifact when Read returns NotFound", func(t *ftt.Test) {
			b := &bqExporter{
				Options:      &opts,
				rbecasClient: &errByteStreamClient{readErr: status.Error(codes.NotFound, "missing")},
				maxTokenSize: 10,
			}
			rowC := make(chan bigqueryRow, 1)
			assert.Loosely(t, b.downloadArtifactContent(ctx, art, rowC), should.BeNil)
			assert.Loosely(t, len(rowC), should.Equal(0))
		})

		t.Run("skips artifact when Recv returns NotFound", func(t *ftt.Test) {
			b := &bqExporter{
				Options:      &opts,
				rbecasClient: &errByteStreamClient{recvErr: status.Error(codes.NotFound, "missing")},
				maxTokenSize: 10,
			}
			rowC := make(chan bigqueryRow, 1)
			assert.Loosely(t, b.downloadArtifactContent(ctx, art, rowC), should.BeNil)
			assert.Loosely(t, len(rowC), should.Equal(0))
		})

		t.Run("returns non-NotFound errors", func(t *ftt.Test) {
			b := &bqExporter{
				Options:      &opts,
				rbecasClient: &errByteStreamClient{recvErr: status.Error(codes.Unavailable, "transient")},
				maxTokenSize: 10,
			}
			rowC := make(chan bigqueryRow, 1)
			err := b.downloadArtifactContent(ctx, art, rowC)
			assert.Loosely(t, err, should.ErrLike("read artifact content"))
			assert.Loosely(t, err, should.ErrLike("transient"))
		})
	})
}
