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

package artifact

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"go.chromium.org/luci/client/cmd/luci/base"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"
)

func TestExtractHeadLines(t *testing.T) {
	t.Parallel()

	data := []byte("line 1\nline 2\nline 3\nline 4\nline 5\n")

	t.Run(`n <= 0`, func(t *testing.T) {
		res, ok := ExtractHeadLines(data, 0)
		assert.Loosely(t, ok, should.BeTrue)
		assert.Loosely(t, res, should.BeNil)
	})

	t.Run(`exact lines`, func(t *testing.T) {
		res, ok := ExtractHeadLines(data, 2)
		assert.Loosely(t, ok, should.BeTrue)
		assert.Loosely(t, string(res), should.Equal("line 1\nline 2\n"))
	})

	t.Run(`more lines requested than present in buffer`, func(t *testing.T) {
		res, ok := ExtractHeadLines(data, 10)
		assert.Loosely(t, ok, should.BeFalse)
		assert.Loosely(t, string(res), should.Equal(string(data)))
	})
}

func TestFetchHeadLines(t *testing.T) {
	t.Parallel()

	t.Run(`FetchHeadLines`, func(t *testing.T) {
		ctx := context.Background()
		fullContent := "line 1: hello\nline 2: world\nline 3: luci\nline 4: resultdb\n"

		t.Run(`server returns 200 OK`, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				w.Write([]byte(fullContent))
			}))
			defer server.Close()

			var buf bytes.Buffer
			err := FetchHeadLines(ctx, server.Client(), server.URL, 2, &buf)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, buf.String(), should.Equal("line 1: hello\nline 2: world\n"))

			buf.Reset()
			err = FetchHeadLinesWithInitialChunkSize(ctx, server.Client(), server.URL, 3, 20, &buf)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, buf.String(), should.Equal("line 1: hello\nline 2: world\nline 3: luci\n"))
		})

		t.Run(`multi-chunk where only one chunk is needed`, func(t *testing.T) {
			content := "line 1\nline 2\nline 3\nline 4\nline 5\n"
			var requestCount atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requestCount.Add(1)
				serveHTTPRange(w, r, []byte(content))
			}))
			defer server.Close()

			var buf bytes.Buffer
			// Initial chunk size 25 bytes is enough to contain the first 2 lines ("line 1\nline 2\n" is 14 bytes)
			err := FetchHeadLinesWithInitialChunkSize(ctx, server.Client(), server.URL, 2, 25, &buf)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, buf.String(), should.Equal("line 1\nline 2\n"))
			assert.Loosely(t, requestCount.Load(), should.Equal(1))
		})

		t.Run(`multi-chunk where two chunks are needed`, func(t *testing.T) {
			content := "line 1: aaaa\nline 2: bbbb\nline 3: cccc\nline 4: dddd\n"
			var requestCount atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requestCount.Add(1)
				serveHTTPRange(w, r, []byte(content))
			}))
			defer server.Close()

			var buf bytes.Buffer
			// Initial chunk size 20 bytes only covers "line 1: aaaa\n" (13 bytes) + partial line 2.
			// Requesting 3 lines (39 bytes) requires doubling chunk size to 40 bytes on second request.
			err := FetchHeadLinesWithInitialChunkSize(ctx, server.Client(), server.URL, 3, 20, &buf)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, buf.String(), should.Equal("line 1: aaaa\nline 2: bbbb\nline 3: cccc\n"))
			assert.Loosely(t, requestCount.Load(), should.Equal(2))
		})

		t.Run(`chunk boundary in middle of line`, func(t *testing.T) {
			content := "line 1: short\nline 2: a very long line that spans across the boundary\nline 3: end\n"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				serveHTTPRange(w, r, []byte(content))
			}))
			defer server.Close()

			var buf bytes.Buffer
			// Initial chunk size 25 bytes splits "very long line"
			err := FetchHeadLinesWithInitialChunkSize(ctx, server.Client(), server.URL, 2, 25, &buf)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, buf.String(), should.Equal("line 1: short\nline 2: a very long line that spans across the boundary\n"))
		})

		t.Run(`chunk boundary immediately before newline`, func(t *testing.T) {
			// Total length: "line 1\nline 2\nline 3\n" = 21 bytes
			// First 6 bytes is "line 1" (byte 6 is '\n', so chunk of size 6 ends right before '\n').
			content := "line 1\nline 2\nline 3\n"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				serveHTTPRange(w, r, []byte(content))
			}))
			defer server.Close()

			var buf bytes.Buffer
			// Initial chunk size 6 ends immediately before '\n' of line 1
			err := FetchHeadLinesWithInitialChunkSize(ctx, server.Client(), server.URL, 1, 6, &buf)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, buf.String(), should.Equal("line 1\n"))
		})

		t.Run(`chunk boundary immediately after newline`, func(t *testing.T) {
			// Total length: "line 1\nline 2\nline 3\n" = 21 bytes
			// First 7 bytes is "line 1\n" where last byte of chunk 1 is '\n'.
			content := "line 1\nline 2\nline 3\n"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				serveHTTPRange(w, r, []byte(content))
			}))
			defer server.Close()

			var buf bytes.Buffer
			// Request 1 line with chunk size 7 (ending on '\n')
			err := FetchHeadLinesWithInitialChunkSize(ctx, server.Client(), server.URL, 1, 7, &buf)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, buf.String(), should.Equal("line 1\n"))

			// Request 2 lines with chunk size 7 (needs chunk 2 to get line 2)
			buf.Reset()
			err = FetchHeadLinesWithInitialChunkSize(ctx, server.Client(), server.URL, 2, 7, &buf)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, buf.String(), should.Equal("line 1\nline 2\n"))
		})

		t.Run(`chunk boundary in middle of unicode multibyte character`, func(t *testing.T) {
			// 🎉 is 4 bytes (0xF0, 0x9F, 0x8E, 0x89), ✓ is 3 bytes (0xE2, 0x9C, 0x93)
			content := "line 1: start 🎉 emoji\nline 2: status ✓ passed\nline 3: end\n"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				serveHTTPRange(w, r, []byte(content))
			}))
			defer server.Close()

			var buf bytes.Buffer
			// Request 2 lines with initial chunk 17 bytes that splits 🎉
			err := FetchHeadLinesWithInitialChunkSize(ctx, server.Client(), server.URL, 2, 17, &buf)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, buf.String(), should.Equal("line 1: start 🎉 emoji\nline 2: status ✓ passed\n"))
		})

		t.Run(`fewer lines than requested from small file reaching EOF`, func(t *testing.T) {
			smallContent := "only line 1\nonly line 2\n"
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				serveHTTPRange(w, r, []byte(smallContent))
			}))
			defer server.Close()

			var buf bytes.Buffer
			// Request 10 lines from 2-line file
			err := FetchHeadLinesWithInitialChunkSize(ctx, server.Client(), server.URL, 10, 10, &buf)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, buf.String(), should.Equal(smallContent))
		})
	})

	t.Run(`HeadCmd flags`, func(t *testing.T) {
		cmd := HeadCmd(base.NewAuthFlags(), ParentTypeWorkUnit)
		run, ok := cmd.CommandRun().(*artifactHeadRun)
		assert.Loosely(t, ok, should.BeTrue)
		assert.Loosely(t, run.Flags.Lookup("o"), should.NotBeNil)
		assert.Loosely(t, run.Flags.Lookup("output"), should.NotBeNil)
		assert.Loosely(t, run.Flags.Lookup("out"), should.NotBeNil)

		unknownCmd := HeadCmd(base.NewAuthFlags(), ParentTypeUnknown)
		unknownRun, ok := unknownCmd.CommandRun().(*artifactHeadRun)
		assert.Loosely(t, ok, should.BeTrue)
		assert.Loosely(t, unknownRun.Flags.Lookup("invocationid"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("invocation-id"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("workunitid"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("work-unit-id"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("testid"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("test-id"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("resultid"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("result-id"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("artifactid"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("artifact-id"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("legacy"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("n"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("lines"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("c"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("bytes"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("o"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("output"), should.NotBeNil)
		assert.Loosely(t, unknownRun.Flags.Lookup("out"), should.NotBeNil)

		err := unknownRun.Flags.Parse([]string{
			"-invocation-id", "inv-1",
			"-work-unit-id", "wu-1",
			"-test-id", "test-1",
			"-result-id", "res-1",
			"-artifact-id", "art-1",
			"-lines", "25",
			"-bytes", "512",
			"-out", "out.txt",
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, unknownRun.invocationID, should.Equal("inv-1"))
		assert.Loosely(t, unknownRun.workUnitID, should.Equal("wu-1"))
		assert.Loosely(t, unknownRun.testID, should.Equal("test-1"))
		assert.Loosely(t, unknownRun.resultID, should.Equal("res-1"))
		assert.Loosely(t, unknownRun.artifactID, should.Equal("art-1"))
		assert.Loosely(t, unknownRun.lines, should.Equal(25))
		assert.Loosely(t, unknownRun.bytes, should.Equal(int64(512)))
		assert.Loosely(t, unknownRun.outputFile, should.Equal("out.txt"))
	})

	t.Run(`artifactHeadRun invocation-wide without -workunitid`, func(t *testing.T) {
		newServer := func(t *testing.T) *httptest.Server {
			t.Helper()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				serveHTTPRange(w, r, []byte("line 1\nline 2\nline 3\n"))
			}))
			t.Cleanup(server.Close)
			return server
		}

		server := newServer(t)
		for _, rawInv := range []string{"ants-i05300010637202289", "I05300010637202289", "i05300010637202289"} {
			outFile := filepath.Join(t.TempDir(), "head_out.txt")
			client := &mockResultDBClient{
				queryArtifacts: func(ctx context.Context, in *rdbpb.QueryArtifactsRequest) (*rdbpb.QueryArtifactsResponse, error) {
					return &rdbpb.QueryArtifactsResponse{
						Artifacts: []*rdbpb.Artifact{
							{
								Name:       "rootInvocations/ants-i05300010637202289/workUnits/ants-wu56200010637202289/artifacts/host_log.txt",
								ArtifactId: "host_log.txt",
								FetchUrl:   server.URL,
							},
						},
					}, nil
				},
			}
			run := &artifactHeadRun{
				artifactCommonRun: artifactCommonRun{
					client:       client,
					httpClient:   server.Client(),
					parentType:   ParentTypeUnknown,
					invocationID: rawInv,
					artifactID:   "/builds/I05300010637202289/12345/target/inv_1/host_log.txt",
					outputFile:   outFile,
				},
				lines: 2,
			}
			assert.Loosely(t, run.Run(nil, nil, nil), should.Equal(0))
			got, err := os.ReadFile(outFile)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, string(got), should.Equal("line 1\nline 2\n"))
		}

		t.Run(`accepts positional artifact resource name and prints derived IDs`, func(t *testing.T) {
			server := newServer(t)
			client := &mockResultDBClient{
				getArtifact: func(ctx context.Context, in *rdbpb.GetArtifactRequest) (*rdbpb.Artifact, error) {
					return &rdbpb.Artifact{
						Name:       in.Name,
						ArtifactId: "host_log.txt",
						FetchUrl:   server.URL,
					}, nil
				},
			}
			var outBuf bytes.Buffer
			cmd := HeadCmd(nil, ParentTypeUnknown)
			run := cmd.CommandRun().(*artifactHeadRun)
			run.client = client
			run.httpClient = server.Client()
			run.out = &outBuf
			rc := run.Run(nil, []string{"rootInvocations/ants-i05300010637202289/workUnits/ants-wu56200010637202289/artifacts/host_log.txt", "-n", "2"}, nil)
			assert.Loosely(t, rc, should.Equal(0))
			out := outBuf.String()
			assert.Loosely(t, out, should.ContainSubstring("Invocation ID:     ants-i05300010637202289"))
			assert.Loosely(t, out, should.ContainSubstring("Work Unit ID:      ants-wu56200010637202289"))
			assert.Loosely(t, out, should.ContainSubstring("Artifact ID:       host_log.txt"))
			assert.Loosely(t, out, should.ContainSubstring("line 1\nline 2\n"))
		})
	})
}
