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

package format

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"
)

func TestParseInvocationContext(t *testing.T) {
	t.Parallel()

	ftt.Run(`ParseInvocationContext`, t, func(t *ftt.Test) {
		t.Run(`build invocation`, func(t *ftt.Test) {
			res := ParseInvocationContext("invocations/build-8676971682343117873/tests/test1/results/res1")
			assert.Loosely(t, res, should.Equal("build 8676971682343117873"))
		})

		t.Run(`swarming task invocation`, func(t *ftt.Test) {
			res := ParseInvocationContext("invocations/task-chromium-swarm.appspot.com-5a1b2c3d4e5f/tests/test1/results/res1")
			assert.Loosely(t, res, should.Equal("task 5a1b2c3d4e5f"))
		})

		t.Run(`generic invocation`, func(t *ftt.Test) {
			res := ParseInvocationContext("invocations/u-my-invocation/tests/test1/results/res1")
			assert.Loosely(t, res, should.Equal("invocation u-my-invocation"))
		})

		t.Run(`invalid name`, func(t *ftt.Test) {
			res := ParseInvocationContext("invalid")
			assert.Loosely(t, res, should.Equal(""))
		})
	})

	ftt.Run(`Breadcrumbs`, t, func(t *ftt.Test) {
		t.Run(`TestResult breadcrumb`, func(t *ftt.Test) {
			tr := "invocations/task-chromium-swarm.appspot.com-7a07b808bfa95b11/tests/my_test/results/0c30c334-01920"
			res := FormatTestResultBreadcrumb(tr)
			assert.Loosely(t, res, should.Equal("Result 0c30c334-01920 in task 7a07b808bfa95b11"))
		})

		t.Run(`WorkUnit breadcrumb`, func(t *ftt.Test) {
			wu := "rootInvocations/build-8673802696052024673/workUnits/run-tests"
			res := FormatWorkUnitBreadcrumb(wu)
			assert.Loosely(t, res, should.Equal("Work Unit run-tests in build 8673802696052024673"))
		})

		t.Run(`Invocation breadcrumb`, func(t *ftt.Test) {
			inv := "invocations/build-8673802696052024673"
			res := FormatInvocationBreadcrumb(inv)
			assert.Loosely(t, res, should.Equal("build 8673802696052024673"))

			inv2 := "invocations/u-root-2026-09-07"
			res2 := FormatInvocationBreadcrumb(inv2)
			assert.Loosely(t, res2, should.Equal("invocation u-root-2026-09-07"))
		})

		t.Run(`GetParentGroup`, func(t *ftt.Test) {
			pgTask := GetParentGroup("invocations/task-chromium-swarm.appspot.com-7a07b808bfa95b11/tests/test1/results/res1")
			assert.Loosely(t, pgTask.Label, should.Equal("Task 7a07b808bfa95b11"))
			assert.Loosely(t, pgTask.ID, should.Equal("invocations/task-chromium-swarm.appspot.com-7a07b808bfa95b11"))

			pgWU := GetParentGroup("rootInvocations/build-8673802696052024673/workUnits/run-tests/tests/test1/results/res1")
			assert.Loosely(t, pgWU.Label, should.Equal("Work Unit run-tests"))
			assert.Loosely(t, pgWU.ID, should.Equal("rootInvocations/build-8673802696052024673/workUnits/run-tests"))

			pgBuild := GetParentGroup("invocations/build-8673802696052024673/tests/test1/results/res1")
			assert.Loosely(t, pgBuild.Label, should.Equal("build-8673802696052024673"))
			assert.Loosely(t, pgBuild.ID, should.Equal("invocations/build-8673802696052024673"))

			pgGeneric := GetParentGroup("invocations/u-test-inv/tests/test1/results/res1")
			assert.Loosely(t, pgGeneric.Label, should.Equal("u-test-inv"))
			assert.Loosely(t, pgGeneric.ID, should.Equal("invocations/u-test-inv"))
		})
	})
}

func TestFormatVariant(t *testing.T) {
	t.Parallel()

	ftt.Run(`FormatVariant`, t, func(t *ftt.Test) {
		t.Run(`nil variant`, func(t *ftt.Test) {
			assert.Loosely(t, FormatVariant(nil), should.Equal(""))
		})

		t.Run(`empty variant`, func(t *ftt.Test) {
			v := &rdbpb.Variant{Def: map[string]string{}}
			assert.Loosely(t, FormatVariant(v), should.Equal(""))
		})

		t.Run(`populated variant`, func(t *ftt.Test) {
			v := &rdbpb.Variant{
				Def: map[string]string{
					"builder":    "win-rel",
					"os":         "Windows-10",
					"test_suite": "browser_tests",
				},
			}
			assert.Loosely(t, FormatVariant(v), should.Equal("builder=win-rel os=Windows-10 test_suite=browser_tests"))
		})
	})
}

func TestStripHTML(t *testing.T) {
	t.Parallel()

	ftt.Run(`StripHTML`, t, func(t *ftt.Test) {
		t.Run(`plain text`, func(t *ftt.Test) {
			assert.Loosely(t, StripHTML("hello world"), should.Equal("hello world"))
		})

		t.Run(`simple tags`, func(t *ftt.Test) {
			assert.Loosely(t, StripHTML("<p>hello <b>world</b></p>"), should.Equal("hello world"))
		})

		t.Run(`links`, func(t *ftt.Test) {
			assert.Loosely(t, StripHTML("click <a href=\"http://example.com\">here</a>"), should.Equal("click here"))
		})

		t.Run(`complex tags and entities`, func(t *ftt.Test) {
			assert.Loosely(t, StripHTML(`<div title="foo > bar">text &lt; with &amp; entities</div>`), should.Equal("text < with & entities"))
		})

		t.Run(`empty`, func(t *ftt.Test) {
			assert.Loosely(t, StripHTML(""), should.BeEmpty)
		})
	})
}

type fakeRDBClient struct {
	rdbpb.ResultDBClient
	getArtifactFunc           func(ctx context.Context, in *rdbpb.GetArtifactRequest, opts ...grpc.CallOption) (*rdbpb.Artifact, error)
	queryTestAggregationsFunc func(ctx context.Context, in *rdbpb.QueryTestAggregationsRequest, opts ...grpc.CallOption) (*rdbpb.QueryTestAggregationsResponse, error)
}

func (f *fakeRDBClient) GetArtifact(ctx context.Context, in *rdbpb.GetArtifactRequest, opts ...grpc.CallOption) (*rdbpb.Artifact, error) {
	if f.getArtifactFunc != nil {
		return f.getArtifactFunc(ctx, in, opts...)
	}
	return nil, nil
}

func (f *fakeRDBClient) QueryTestAggregations(ctx context.Context, in *rdbpb.QueryTestAggregationsRequest, opts ...grpc.CallOption) (*rdbpb.QueryTestAggregationsResponse, error) {
	if f.queryTestAggregationsFunc != nil {
		return f.queryTestAggregationsFunc(ctx, in, opts...)
	}
	return &rdbpb.QueryTestAggregationsResponse{}, nil
}

func TestFormatVerdictCountsInline(t *testing.T) {
	t.Parallel()

	ftt.Run(`FormatVerdictCountsInline`, t, func(t *ftt.Test) {
		t.Run(`nil or zero counts`, func(t *ftt.Test) {
			assert.Loosely(t, FormatVerdictCountsInline(nil), should.Equal(""))
			assert.Loosely(t, FormatVerdictCountsInline(&rdbpb.TestAggregation_VerdictCounts{}), should.Equal(""))
		})

		t.Run(`failed with zero passed explicitly shows 0 passed`, func(t *ftt.Test) {
			vc := &rdbpb.TestAggregation_VerdictCounts{
				Failed: 16,
				Passed: 0,
			}
			assert.Loosely(t, FormatVerdictCountsInline(vc), should.Equal("[16 failed, 0 passed]"))
		})

		t.Run(`failed, passed, and skipped`, func(t *ftt.Test) {
			vc := &rdbpb.TestAggregation_VerdictCounts{
				Failed:  245,
				Passed:  218,
				Skipped: 7,
			}
			assert.Loosely(t, FormatVerdictCountsInline(vc), should.Equal("[245 failed, 218 passed, 7 skipped]"))
		})

		t.Run(`only passed`, func(t *ftt.Test) {
			vc := &rdbpb.TestAggregation_VerdictCounts{
				Passed: 50,
			}
			assert.Loosely(t, FormatVerdictCountsInline(vc), should.Equal("[50 passed]"))
		})
	})

	ftt.Run(`FormatVerdictCountsSummary`, t, func(t *ftt.Test) {
		t.Run(`nil returns empty`, func(t *ftt.Test) {
			assert.Loosely(t, FormatVerdictCountsSummary(nil), should.Equal(""))
		})

		t.Run(`zero counts returns 0 tests ran`, func(t *ftt.Test) {
			assert.Loosely(t, FormatVerdictCountsSummary(&rdbpb.TestAggregation_VerdictCounts{}), should.Equal("0 tests ran"))
		})

		t.Run(`populated counts includes total`, func(t *ftt.Test) {
			vc := &rdbpb.TestAggregation_VerdictCounts{
				Failed:           3,
				ExecutionErrored: 1,
				Flaky:            2,
				Passed:           144,
				Skipped:          5,
			}
			assert.Loosely(t, FormatVerdictCountsSummary(vc), should.Equal("[3 failed, 1 execution_errored, 2 flaky, 144 passed, 5 skipped] (155 total)"))
		})
	})

	ftt.Run(`FormatModuleStatusCountsSummary`, t, func(t *ftt.Test) {
		t.Run(`nil or zero returns empty`, func(t *ftt.Test) {
			assert.Loosely(t, FormatModuleStatusCountsSummary(nil), should.Equal(""))
			assert.Loosely(t, FormatModuleStatusCountsSummary(&rdbpb.TestAggregation_ModuleStatusCounts{}), should.Equal(""))
		})

		t.Run(`failed with zero succeeded explicitly shows 0 succeeded`, func(t *ftt.Test) {
			mc := &rdbpb.TestAggregation_ModuleStatusCounts{
				Failed: 2,
			}
			assert.Loosely(t, FormatModuleStatusCountsSummary(mc), should.Equal("[2 failed, 0 succeeded] (2 total)"))
		})

		t.Run(`mixed module statuses`, func(t *ftt.Test) {
			mc := &rdbpb.TestAggregation_ModuleStatusCounts{
				Failed:    1,
				Flaky:     1,
				Succeeded: 18,
				Skipped:   2,
			}
			assert.Loosely(t, FormatModuleStatusCountsSummary(mc), should.Equal("[1 failed, 1 flaky, 18 succeeded, 2 skipped] (22 total)"))
		})
	})
}

func TestFormatSummaryHTML(t *testing.T) {
	t.Parallel()

	ftt.Run(`FormatSummaryHTML`, t, func(t *ftt.Test) {
		ctx := context.Background()

		t.Run(`without client returns placeholder`, func(t *ftt.Test) {
			html := `<p>Test failed</p><br><text-artifact artifact-id="log.txt">`
			res := FormatSummaryHTML(ctx, nil, nil, "invocations/inv1/tests/t1/results/r1", html)
			assert.Loosely(t, res, should.Equal("Test failed\n\n[Embedded Artifact: log.txt - use 'luci artifact get' to view]"))
		})

		t.Run(`expands small text-artifact by default`, func(t *ftt.Test) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				w.Write([]byte("Error log content from artifact"))
			}))
			defer server.Close()

			fakeClient := &fakeRDBClient{
				getArtifactFunc: func(ctx context.Context, in *rdbpb.GetArtifactRequest, opts ...grpc.CallOption) (*rdbpb.Artifact, error) {
					return &rdbpb.Artifact{
						Name:       in.Name,
						ArtifactId: "log.txt",
						SizeBytes:  31,
						FetchUrl:   server.URL,
					}, nil
				},
			}

			html := `<p>Test failed</p><text-artifact artifact-id="log.txt">`
			res := FormatSummaryHTML(ctx, fakeClient, server.Client(), "invocations/inv1/tests/t1/results/r1", html)
			assert.Loosely(t, res, should.Equal("Test failed\n\n--- Embedded Artifact: log.txt ---\nError log content from artifact\n--- End Artifact ---"))
		})

		t.Run(`skips large text-artifact exceeding inline threshold`, func(t *ftt.Test) {
			fakeClient := &fakeRDBClient{
				getArtifactFunc: func(ctx context.Context, in *rdbpb.GetArtifactRequest, opts ...grpc.CallOption) (*rdbpb.Artifact, error) {
					return &rdbpb.Artifact{
						Name:       in.Name,
						ArtifactId: "big.txt",
						SizeBytes:  128 * 1024,
						FetchUrl:   "https://example.com/big.txt",
					}, nil
				},
			}

			html := `<p>Test failed</p><text-artifact artifact-id="big.txt">`
			res := FormatSummaryHTML(ctx, fakeClient, http.DefaultClient, "invocations/inv1/tests/t1/results/r1", html)
			assert.Loosely(t, res, should.Equal("Test failed\n[Embedded Artifact: big.txt (128.0 KiB (131072 bytes)) - use 'luci artifact get' to view]"))
		})

		t.Run(`FormatSummaryHTMLWithExpanded tracks only expanded direct test-result artifacts`, func(t *ftt.Test) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("inline content"))
			}))
			defer server.Close()

			fakeClient := &fakeRDBClient{
				getArtifactFunc: func(ctx context.Context, in *rdbpb.GetArtifactRequest, opts ...grpc.CallOption) (*rdbpb.Artifact, error) {
					if in.Name == "invocations/inv1/tests/t1/results/r1/artifacts/big.txt" {
						return &rdbpb.Artifact{Name: in.Name, ArtifactId: "big.txt", SizeBytes: 128 * 1024, FetchUrl: server.URL}, nil
					}
					return &rdbpb.Artifact{Name: in.Name, ArtifactId: "small.txt", SizeBytes: 14, FetchUrl: server.URL}, nil
				},
			}

			html := `<text-artifact artifact-id="small.txt"><text-artifact artifact-id="big.txt"><text-artifact artifact-id="inv_log.txt" inv-level>`
			_, expanded := FormatSummaryHTMLWithExpanded(ctx, fakeClient, server.Client(), "invocations/inv1/tests/t1/results/r1", html)
			assert.Loosely(t, expanded["small.txt"], should.BeTrue)
			assert.Loosely(t, expanded["big.txt"], should.BeFalse)
			assert.Loosely(t, expanded["inv_log.txt"], should.BeFalse)
		})
	})
}

func TestTruncateOutputBytes(t *testing.T) {
	t.Parallel()

	ftt.Run(`TruncateOutputBytes`, t, func(t *ftt.Test) {
		assert.Loosely(t, TruncateOutputBytes("short", 100, "pass -show-metadata"), should.Equal("short"))

		var lines bytes.Buffer
		for i := range 200 {
			fmt.Fprintf(&lines, "frame %03d: at com.example.Test.method%03d(Test.java:%d) — 详情\n", i, i, i)
		}
		full := lines.String()
		hint := "pass -show-metadata to view full output"
		got := TruncateOutputBytes(full, 600, hint)
		assert.Loosely(t, len(got) <= 600, should.BeTrue)
		assert.Loosely(t, utf8.ValidString(got), should.BeTrue)
		assert.Loosely(t, got, should.ContainSubstring("frame 000:"))
		assert.Loosely(t, got, should.ContainSubstring("bytes truncated; pass -show-metadata to view full output"))
		assert.Loosely(t, got, should.ContainSubstring("frame 199:"))

		for _, limit := range []int{1, 5, 10, 50, 72, 73, 74, 75, 76, 120} {
			capped := TruncateOutputBytes(full, limit, hint)
			assert.Loosely(t, len(capped) <= limit, should.BeTrue)
			assert.Loosely(t, utf8.ValidString(capped), should.BeTrue)
		}
	})

	ftt.Run(`TruncateUTF8Prefix`, t, func(t *ftt.Test) {
		assert.Loosely(t, TruncateUTF8Prefix("hello ‘world’", 0), should.Equal(""))
		assert.Loosely(t, TruncateUTF8Prefix("hello ‘world’", 100), should.Equal("hello ‘world’"))
		// 3-byte curly quote ‘ starts at index 6; cutting mid-rune backs off cleanly.
		assert.Loosely(t, TruncateUTF8Prefix("hello ‘world’", 7), should.Equal("hello "))
		assert.Loosely(t, TruncateUTF8Prefix("hello ‘world’", 8), should.Equal("hello "))
		assert.Loosely(t, TruncateUTF8Prefix("hello ‘world’", 9), should.Equal("hello ‘"))
		// Pre-sliced input truncated at maxBytes+1 still detects incomplete rune prefix.
		assert.Loosely(t, TruncateUTF8Prefix("hello ‘world’"[:8], 7), should.Equal("hello "))
		// 4-byte UTF-8 rune (U+1D400): full and pre-sliced to maxBytes+1.
		assert.Loosely(t, TruncateUTF8Prefix("ab\xf0\x9d\x90\x80cd", 4), should.Equal("ab"))
		assert.Loosely(t, TruncateUTF8Prefix("ab\xf0\x9d\x90\x80cd"[:5], 4), should.Equal("ab"))
		// Encoded U+FFFD (\xef\xbf\xbd) is a valid 3-byte rune and must not be split.
		assert.Loosely(t, TruncateUTF8Prefix("ab\ufffdcd", 3), should.Equal("ab"))
		assert.Loosely(t, TruncateUTF8Prefix("ab\ufffdcd", 4), should.Equal("ab"))
		assert.Loosely(t, TruncateUTF8Prefix("ab\ufffdcd", 5), should.Equal("ab\ufffd"))
		// Non-UTF-8 byte runs are preserved as-is instead of wiping to "".
		raw := strings.Repeat("\x80", 100)
		assert.Loosely(t, TruncateUTF8Prefix(raw, 50), should.Equal(raw[:50]))
	})
}

func TestFetchArtifactContent(t *testing.T) {
	t.Parallel()

	ftt.Run(`FetchArtifactContent`, t, func(t *ftt.Test) {
		ctx := context.Background()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			w.Write([]byte("artifact data"))
		}))
		defer server.Close()

		var buf bytes.Buffer
		err := FetchArtifactContent(ctx, server.Client(), server.URL, &buf)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, buf.String(), should.Equal("artifact data"))
	})
}

func TestFormatSize(t *testing.T) {
	t.Parallel()

	ftt.Run(`FormatSize and FormatCompactSize`, t, func(t *ftt.Test) {
		t.Run(`zero and negative bytes`, func(t *ftt.Test) {
			assert.Loosely(t, FormatSize(0), should.Equal("0 B"))
			assert.Loosely(t, FormatSize(-1), should.Equal("0 B"))
			assert.Loosely(t, FormatCompactSize(0), should.Equal("0 B"))
			assert.Loosely(t, FormatCompactSize(-1), should.Equal("0 B"))
		})
		t.Run(`bytes under 1024`, func(t *ftt.Test) {
			assert.Loosely(t, FormatSize(512), should.Equal("512 B"))
			assert.Loosely(t, FormatCompactSize(512), should.Equal("512 B"))
		})
		t.Run(`KiB`, func(t *ftt.Test) {
			assert.Loosely(t, FormatSize(1536), should.Equal("1.5 KiB (1536 bytes)"))
			assert.Loosely(t, FormatCompactSize(1536), should.Equal("1.5 KiB"))
		})
		t.Run(`MiB`, func(t *ftt.Test) {
			assert.Loosely(t, FormatSize(2621440), should.Equal("2.5 MiB (2621440 bytes)"))
			assert.Loosely(t, FormatCompactSize(2621440), should.Equal("2.5 MiB"))
		})
	})
}

func TestPrintFailureReason(t *testing.T) {
	t.Parallel()

	ftt.Run(`PrintFailureReason`, t, func(t *ftt.Test) {
		t.Run(`nil failure reason`, func(t *ftt.Test) {
			PrintFailureReason(nil, "")
		})

		t.Run(`primary error message only`, func(t *ftt.Test) {
			fr := &rdbpb.FailureReason{PrimaryErrorMessage: "Something went wrong"}
			PrintFailureReason(fr, "")
		})

		t.Run(`single error with message and trace`, func(t *ftt.Test) {
			fr := &rdbpb.FailureReason{
				Errors: []*rdbpb.FailureReason_Error{
					{
						Message: "NullPointerException: object was null",
						Trace:   "java.lang.NullPointerException\n\tat com.example.MyClass.run(MyClass.java:42)",
					},
				},
			}
			PrintFailureReason(fr, "")
		})

		t.Run(`multiple errors`, func(t *ftt.Test) {
			fr := &rdbpb.FailureReason{
				Errors: []*rdbpb.FailureReason_Error{
					{
						Message: "Error 1",
						Trace:   "trace 1",
					},
					{
						Message: "Error 2\nsecond line",
					},
				},
			}
			PrintFailureReason(fr, "  ")
		})

		t.Run(`empty error message with PrimaryErrorMessage fallback`, func(t *ftt.Test) {
			fr := &rdbpb.FailureReason{
				PrimaryErrorMessage: "Primary error message here",
				Errors: []*rdbpb.FailureReason_Error{
					{
						Message: "",
						Trace:   "trace 1",
					},
				},
			}
			PrintFailureReason(fr, "  ")
		})
	})

	ftt.Run(`TruncateFirstLine and FormatFailureReasonFirstLine`, t, func(t *ftt.Test) {
		t.Run(`TruncateFirstLine`, func(t *ftt.Test) {
			s1, t1 := TruncateFirstLine("hello\nworld", 0)
			assert.Loosely(t, s1, should.Equal("hello"))
			assert.Loosely(t, t1, should.BeTrue)

			s2, t2 := TruncateFirstLine("hello world this is a long line", 10)
			assert.Loosely(t, s2, should.Equal("hello worl..."))
			assert.Loosely(t, t2, should.BeTrue)

			sRune, tRune := TruncateFirstLine("你好世界，这是一个测试", 4)
			assert.Loosely(t, sRune, should.Equal("你好世界..."))
			assert.Loosely(t, tRune, should.BeTrue)

			s3, t3 := TruncateFirstLine("short", 10)
			assert.Loosely(t, s3, should.Equal("short"))
			assert.Loosely(t, t3, should.BeFalse)

			s4, t4 := TruncateFirstLine("", 10)
			assert.Loosely(t, s4, should.Equal(""))
			assert.Loosely(t, t4, should.BeFalse)
		})

		t.Run(`FormatFailureReasonFirstLine`, func(t *ftt.Test) {
			s0, t0 := FormatFailureReasonFirstLine(nil, 50)
			assert.Loosely(t, s0, should.Equal(""))
			assert.Loosely(t, t0, should.BeFalse)

			fr := &rdbpb.FailureReason{
				Errors: []*rdbpb.FailureReason_Error{
					{
						Message: "AssertionError: expected true but was false\nextra details here",
					},
				},
			}
			s1, t1 := FormatFailureReasonFirstLine(fr, 100)
			assert.Loosely(t, s1, should.Equal("AssertionError: expected true but was false"))
			assert.Loosely(t, t1, should.BeTrue)

			frSingle := &rdbpb.FailureReason{
				Errors: []*rdbpb.FailureReason_Error{
					{
						Message: "Single line error",
					},
				},
			}
			s2, t2 := FormatFailureReasonFirstLine(frSingle, 100)
			assert.Loosely(t, s2, should.Equal("Single line error"))
			assert.Loosely(t, t2, should.BeFalse)

			frFallback := &rdbpb.FailureReason{
				PrimaryErrorMessage: "Fallback primary error",
				Errors: []*rdbpb.FailureReason_Error{
					{
						Message: "",
					},
				},
			}
			s3, t3 := FormatFailureReasonFirstLine(frFallback, 100)
			assert.Loosely(t, s3, should.Equal("Fallback primary error"))
			assert.Loosely(t, t3, should.BeFalse)
		})
	})

	ftt.Run(`SortArtifacts`, t, func(t *ftt.Test) {
		t.Run(`orders by Huckle ATI priority tiers, test-result before work-unit, and alphabetical`, func(t *ftt.Test) {
			arts := []*rdbpb.Artifact{
				{
					Name:       "rootInvocations/ants-i1/workUnits/wu1/artifacts/zebra.bin",
					ArtifactId: "zebra.bin",
				},
				{
					Name:         "rootInvocations/ants-i1/workUnits/wu1/artifacts/injectables.txt",
					ArtifactId:   "injectables.txt",
					ArtifactType: "TEXT",
				},
				{
					Name:         "rootInvocations/ants-i1/workUnits/wu1/artifacts/host_adb_log.txt",
					ArtifactId:   "host_adb_log.txt",
					ArtifactType: "HOST_LOG",
				},
				{
					Name:         "rootInvocations/ants-i1/workUnits/wu1/artifacts/screenshot.png",
					ArtifactId:   "screenshot.png",
					ArtifactType: "SCREENSHOT",
				},
				{
					Name:         "rootInvocations/ants-i1/workUnits/wu1/artifacts/bugreport.zip",
					ArtifactId:   "bugreport.zip",
					ArtifactType: "BUGREPORTZ",
				},
				{
					Name:         "rootInvocations/ants-i1/workUnits/wu1/artifacts/device_logcat_setup.txt",
					ArtifactId:   "device_logcat_setup.txt",
					ArtifactType: "LOGCAT",
				},
				{
					Name:         "rootInvocations/ants-i1/workUnits/wu1/tests/t1/results/0/artifacts/test_logcat.txt",
					ArtifactId:   "test_logcat.txt",
					ArtifactType: "LOGCAT",
				},
				{
					Name:       "rootInvocations/ants-i1/workUnits/wu1/artifacts/untyped_logcat_fallback.txt",
					ArtifactId: "untyped_logcat_fallback.txt",
				},
				{
					Name:       "rootInvocations/ants-i1/workUnits/wu1/tests/t1/results/0/artifacts/testFailed_trace",
					ArtifactId: "testFailed_trace",
				},
			}
			SortArtifacts(arts)
			var gotIDs []string
			for _, a := range arts {
				gotIDs = append(gotIDs, a.ArtifactId)
			}
			assert.Loosely(t, gotIDs, should.Resemble([]string{
				"test_logcat.txt",             // LOGCAT (test-result level first)
				"device_logcat_setup.txt",     // LOGCAT (work-unit level)
				"untyped_logcat_fallback.txt", // inferred LOGCAT from filename
				"bugreport.zip",               // BUGREPORTZ
				"screenshot.png",              // SCREENSHOT
				"host_adb_log.txt",            // HOST_LOG
				"testFailed_trace",            // test-result artifact before low-priority work-unit artifacts
				"injectables.txt",             // other typed work-unit (TEXT)
				"zebra.bin",                   // untyped work-unit
			}))
		})

		t.Run(`FilterRecommendedDebugArtifacts filters diagnostic and target-matching artifacts with target matches first`, func(t *ftt.Test) {
			mkArt := func(id, artType string) *rdbpb.Artifact {
				return &rdbpb.Artifact{Name: "rootInvocations/ants-i1/workUnits/wu1/artifacts/" + id, ArtifactId: id, ArtifactType: artType}
			}
			arts := []*rdbpb.Artifact{
				mkArt("16502346/test-mapping-presubmit/inv_1/injectables-999123999.json", "TEXT"),
				mkArt("otherTest_dump.txt", ""),
				mkArt("device_logcat_setup.txt", "LOGCAT"),
				mkArt("bugreport.zip", "BUGREPORTZ"),
				mkArt("cvd_bugreport_builder.log", "CUTTLEFISH_LOG"),
				mkArt("failure-screenshot.png", "PNG"),
				mkArt("debug-hostlog-on-failure.txt", "TEXT"),
				mkArt("CombinedEventsTest_testCombinedEvents_001_trace.txt", "TEXT"),
				mkArt("res-abc-123_dump.bin", ""),
			}
			got := FilterRecommendedDebugArtifacts(
				arts,
				":CtsJdwpTestCases!junit:org.apache.harmony.jpda.tests.jdwp.Events:CombinedEventsTest#testCombinedEvents_001[0]",
				"res-abc-123",
			)
			var gotIDs []string
			for _, a := range got {
				gotIDs = append(gotIDs, a.ArtifactId)
			}
			assert.Loosely(t, gotIDs, should.Resemble([]string{
				"CombinedEventsTest_testCombinedEvents_001_trace.txt",
				"res-abc-123_dump.bin",
				"device_logcat_setup.txt",
				"bugreport.zip",
				"failure-screenshot.png",
				"debug-hostlog-on-failure.txt",
			}))

			gotGeneric := FilterRecommendedDebugArtifacts([]*rdbpb.Artifact{
				mkArt("16502346/test-mapping-presubmit/inv_1/injectables-999123999.json", "TEXT"),
				mkArt("otherTest_metric_0.json", ""),
				mkArt("device_logcat_test_oriole.txt", "LOGCAT"),
				mkArt("WidgetCheck_test_dump.txt", "TEXT"),
			}, ":Module!junit:com.example:WidgetCheck#test", "123")
			assert.Loosely(t, len(gotGeneric), should.Equal(2))
			assert.Loosely(t, gotGeneric[0].ArtifactId, should.Equal("WidgetCheck_test_dump.txt"))
			assert.Loosely(t, gotGeneric[1].ArtifactId, should.Equal("device_logcat_test_oriole.txt"))
		})
	})

	ftt.Run(`FormatArtifactFetchHint supports legacy invocations`, t, func(t *ftt.Test) {
		assert.Loosely(t,
			FormatArtifactFetchHint("invocations/build-8765/tests/ninja:%2F%2Fchrome%2Ftest:browser_tests%2FFoo.Bar/results/r1/artifacts/crash.txt", false),
			should.Equal("luci test-result artifact <get|head|tail> -invocationid=build-8765 -testid=ninja://chrome/test:browser_tests/Foo.Bar -resultid=r1 -artifactid=<ARTIFACT_ID>"))
		assert.Loosely(t,
			FormatArtifactFetchHint("invocations/build-8765/artifacts/vm_logs.txt", false),
			should.Equal("luci artifact <get|head|tail> -invocationid=build-8765 -artifactid=<ARTIFACT_ID>"))
		assert.Loosely(t,
			FormatArtifactFetchHint("invocations/build-8765/tests/t1/results/r1/artifacts/a1", true),
			should.Equal("luci artifact <get|head|tail> -invocationid=build-8765 -artifactid=<ARTIFACT_ID> [FLAGS]"))
	})

	ftt.Run(`FormatReadyArtifactGetCommand`, t, func(t *ftt.Test) {
		assert.Loosely(t,
			FormatReadyArtifactGetCommand("rootInvocations/ants-i123/workUnits/wu-1/tests/com.android.FooTest%23testBar/results/0/artifacts/logcat.txt"),
			should.Equal("luci test-result artifact get -invocationid=ants-i123 -workunitid=wu-1 -testid='com.android.FooTest#testBar' -resultid=0 -artifactid=logcat.txt"))
		assert.Loosely(t,
			FormatReadyArtifactGetCommand("invocations/build-8765/tests/ninja:%2F%2Fchrome%2Ftest:browser_tests%2FFoo.Bar/results/r1/artifacts/my%20crash%20log.txt"),
			should.Equal("luci test-result artifact get -invocationid=build-8765 -testid=ninja://chrome/test:browser_tests/Foo.Bar -resultid=r1 -artifactid='my crash log.txt'"))
		assert.Loosely(t,
			FormatReadyArtifactGetCommand("rootInvocations/ants-i123/workUnits/ants-wu505/artifacts/host_log.txt"),
			should.Equal("luci artifact get -invocationid=ants-i123 -workunitid=ants-wu505 -artifactid=host_log.txt"))
		assert.Loosely(t,
			FormatReadyArtifactGetCommand("invocations/build-8765/artifacts/vm_logs.txt"),
			should.Equal("luci artifact get -invocationid=build-8765 -artifactid=vm_logs.txt"))
		assert.Loosely(t,
			FormatReadyArtifactGetCommand("rootInvocations/ants-i123/workUnits/ants-wu505"),
			should.Equal(""))
		assert.Loosely(t,
			FormatReadyArtifactGetCommand("invalid/path"),
			should.Equal(""))
	})

	ftt.Run(`PrintArtifactListTo and PrintInvocationArtifactListTo`, t, func(t *ftt.Test) {
		t.Run(`empty artifacts`, func(t *ftt.Test) {
			var buf bytes.Buffer
			PrintInvocationArtifactListTo(&buf, nil)
			assert.Loosely(t, buf.String(), should.Equal("  (no artifacts)\n\n"))

			buf.Reset()
			PrintArtifactListTo(&buf, nil)
			assert.Loosely(t, buf.String(), should.Equal("  (no artifacts)\n\n"))
		})

		t.Run(`single work unit compact table with command template footer`, func(t *ftt.Test) {
			var buf bytes.Buffer
			arts := []*rdbpb.Artifact{
				{
					Name:         "rootInvocations/ants-i05300010637202289/workUnits/ants-wu56200010637202289/artifacts/injectables-10101285828505166678.txt",
					ArtifactId:   "injectables-10101285828505166678.txt",
					SizeBytes:    671,
					ContentType:  "text/plain",
					ArtifactType: "TEXT",
				},
				{
					Name:         "rootInvocations/ants-i05300010637202289/workUnits/ants-wu56200010637202289/artifacts/device_logcat_test_oriole.txt",
					ArtifactId:   "device_logcat_test_oriole.txt",
					SizeBytes:    1258291,
					ContentType:  "text/plain",
					ArtifactType: "LOGCAT",
				},
				{
					Name:         "rootInvocations/ants-i05300010637202289/workUnits/ants-wu56200010637202289/artifacts/bugreport-oriole-123.zip",
					ArtifactId:   "bugreport-oriole-123.zip",
					SizeBytes:    19293798,
					ContentType:  "application/zip",
					ArtifactType: "BUGREPORTZ",
				},
			}
			PrintArtifactListTo(&buf, arts)
			expected := "" +
				"  ARTIFACT ID                           TYPE        SIZE      CONTENT-TYPE\n" +
				"  device_logcat_test_oriole.txt         LOGCAT      1.2 MiB   text/plain\n" +
				"  bugreport-oriole-123.zip              BUGREPORTZ  18.4 MiB  application/zip\n" +
				"  injectables-10101285828505166678.txt  TEXT        671 B     text/plain\n" +
				"\n" +
				"To fetch an artifact:\n" +
				"  luci work-unit artifact <get|head|tail> -invocationid=ants-i05300010637202289 -workunitid=ants-wu56200010637202289 -artifactid=<ARTIFACT_ID>\n\n"
			assert.Loosely(t, buf.String(), should.Equal(expected))
		})

		t.Run(`single test result compact table with command template footer`, func(t *ftt.Test) {
			var buf bytes.Buffer
			arts := []*rdbpb.Artifact{
				{
					Name:         "rootInvocations/ants-i123/workUnits/wu-1/tests/com.android.FooTest%23testBar/results/0/artifacts/logcat.txt",
					ArtifactId:   "logcat.txt",
					SizeBytes:    145715,
					ContentType:  "text/plain",
					ArtifactType: "LOGCAT",
				},
			}
			PrintArtifactListTo(&buf, arts)
			expected := "" +
				"  ARTIFACT ID  TYPE    SIZE       CONTENT-TYPE\n" +
				"  logcat.txt   LOGCAT  142.3 KiB  text/plain\n" +
				"\n" +
				"To fetch an artifact:\n" +
				"  luci test-result artifact <get|head|tail> -invocationid=ants-i123 -workunitid=wu-1 -testid='com.android.FooTest#testBar' -resultid=0 -artifactid=<ARTIFACT_ID>\n\n"
			assert.Loosely(t, buf.String(), should.Equal(expected))
		})

		t.Run(`root invocation work unit and test result artifacts`, func(t *ftt.Test) {
			var buf bytes.Buffer
			arts := []*rdbpb.Artifact{
				{
					Name:         "rootInvocations/ants-i05300010637202289/workUnits/ants-wu56200010637202289/artifacts/bugreport-oriole-123.zip",
					ArtifactId:   "bugreport-oriole-123.zip",
					SizeBytes:    19293798,
					ContentType:  "application/zip",
					ArtifactType: "BUGREPORTZ",
				},
				{
					Name:         "rootInvocations/ants-i05300010637202289/workUnits/ants-wu56200010637202290/tests/com.android.FooTest%23testBar/results/0/artifacts/logcat_test_foo_123.txt",
					ArtifactId:   "logcat_test_foo_123.txt",
					SizeBytes:    145715,
					ContentType:  "text/plain",
					ArtifactType: "LOGCAT",
				},
			}
			PrintInvocationArtifactListTo(&buf, arts)
			expected := "" +
				"  ARTIFACT ID               TYPE        SIZE       CONTENT-TYPE     FLAGS\n" +
				"  logcat_test_foo_123.txt   LOGCAT      142.3 KiB  text/plain       -workunitid=ants-wu56200010637202290 -testid='com.android.FooTest#testBar' -resultid=0\n" +
				"  bugreport-oriole-123.zip  BUGREPORTZ  18.4 MiB   application/zip  -workunitid=ants-wu56200010637202289\n" +
				"\n" +
				"To fetch an artifact:\n" +
				"  luci artifact <get|head|tail> -invocationid=ants-i05300010637202289 -artifactid=<ARTIFACT_ID> [FLAGS]\n\n"
			assert.Loosely(t, buf.String(), should.Equal(expected))
		})
	})

	ftt.Run(`RootInvocation formatting helpers`, t, func(t *ftt.Test) {
		t.Run(`FormatRootInvocationState`, func(t *ftt.Test) {
			assert.Loosely(t, FormatRootInvocationState(nil), should.Equal(""))
			assert.Loosely(t, FormatRootInvocationState(&rdbpb.RootInvocation{}), should.Equal(""))
			assert.Loosely(t, FormatRootInvocationState(&rdbpb.RootInvocation{
				State:             rdbpb.RootInvocation_SUCCEEDED,
				FinalizationState: rdbpb.RootInvocation_FINALIZED,
			}), should.Equal("SUCCEEDED (FINALIZED)"))
			assert.Loosely(t, FormatRootInvocationState(&rdbpb.RootInvocation{
				State: rdbpb.RootInvocation_RUNNING,
			}), should.Equal("RUNNING"))
		})

		t.Run(`FormatBuildDescriptor and FormatExtraBuilds`, func(t *ftt.Test) {
			assert.Loosely(t, FormatBuildDescriptor(nil), should.Equal(""))
			bd1 := &rdbpb.BuildDescriptor{
				Definition: &rdbpb.BuildDescriptor_AndroidBuild{
					AndroidBuild: &rdbpb.AndroidBuildDescriptor{
						DataRealm:   "prod",
						Branch:      "git_main",
						BuildTarget: "cf_x86_64_phone-trunk_staging-userdebug",
						BuildId:     "16133789",
					},
				},
			}
			assert.Loosely(t, FormatBuildDescriptor(bd1), should.Equal("branch=git_main build_target=cf_x86_64_phone-trunk_staging-userdebug build_id=16133789"))

			bd2 := &rdbpb.BuildDescriptor{
				Definition: &rdbpb.BuildDescriptor_AndroidBuild{
					AndroidBuild: &rdbpb.AndroidBuildDescriptor{
						DataRealm:   "staging",
						Branch:      "aosp-main",
						BuildTarget: "test_suites_x86_64",
						BuildId:     "P999999",
					},
				},
			}
			assert.Loosely(t, FormatExtraBuilds([]*rdbpb.BuildDescriptor{bd1, bd2}), should.Equal(
				"branch=git_main build_target=cf_x86_64_phone-trunk_staging-userdebug build_id=16133789; branch=aosp-main build_target=test_suites_x86_64 build_id=P999999 data_realm=staging",
			))
		})

		t.Run(`FormatSources`, func(t *ftt.Test) {
			assert.Loosely(t, FormatSources(nil), should.Equal(""))
			src := &rdbpb.Sources{
				BaseSources: &rdbpb.Sources_SubmittedAndroidBuild{
					SubmittedAndroidBuild: &rdbpb.SubmittedAndroidBuild{
						DataRealm: "prod",
						Branch:    "git_main",
						BuildId:   16133789,
					},
				},
				Changelists: []*rdbpb.GerritChange{
					{
						Host:     "android-review.googlesource.com",
						Project:  "platform/packages/apps/CellBroadcastReceiver",
						Change:   3456789,
						Patchset: 2,
					},
				},
				IsDirty: true,
			}
			assert.Loosely(t, FormatSources(src), should.Equal(
				"submitted_android_build(branch=git_main build_id=16133789); changelist(host=android-review.googlesource.com project=platform/packages/apps/CellBroadcastReceiver change=3456789 patchset=2); is_dirty=true",
			))

			gitSrc := &rdbpb.Sources{
				BaseSources: &rdbpb.Sources_GitilesCommit{
					GitilesCommit: &rdbpb.GitilesCommit{
						Host:       "chromium.googlesource.com",
						Project:    "chromium/src",
						Ref:        "refs/heads/main",
						CommitHash: "abcdef123456",
						Position:   12345,
					},
				},
			}
			assert.Loosely(t, FormatSources(gitSrc), should.Equal(
				"gitiles_commit(host=chromium.googlesource.com project=chromium/src ref=refs/heads/main commit_hash=abcdef123456 position=12345)",
			))
		})

		t.Run(`FormatRootInvocationDefinition and FormatProducerResource`, func(t *ftt.Test) {
			def := &rdbpb.RootInvocationDefinition{
				System: "atp",
				Name:   "v2/android-crystalball-eng/health/microbench/uibench/HotAppStartTest",
				Properties: &rdbpb.RootInvocationDefinition_Properties{
					Def: map[string]string{
						"run_target": "brya_device_on_satlab",
						"cluster_id": "freeform-test-runner",
					},
				},
			}
			assert.Loosely(t, FormatRootInvocationDefinition(def), should.Equal(
				"system=atp name=v2/android-crystalball-eng/health/microbench/uibench/HotAppStartTest [cluster_id=freeform-test-runner run_target=brya_device_on_satlab]",
			))

			pr := &rdbpb.ProducerResource{
				System: "ants",
				Name:   "ants-i14600010609614895",
				Url:    "https://android-build.corp.google.com/test_investigate/invocation/I14600010609614895",
			}
			assert.Loosely(t, FormatProducerResource(pr), should.Equal(
				"system=ants name=ants-i14600010609614895 (https://android-build.corp.google.com/test_investigate/invocation/I14600010609614895)",
			))
		})

		t.Run(`FprintRootInvocationMetadata and FprintRootInvocationAdditionalMetadata`, func(t *ftt.Test) {
			props, _ := structpb.NewStruct(map[string]any{
				"scheduler": "ATP",
			})
			rootInv := &rdbpb.RootInvocation{
				Name:              "rootInvocations/ants-i14600010609614895",
				State:             rdbpb.RootInvocation_SUCCEEDED,
				FinalizationState: rdbpb.RootInvocation_FINALIZED,
				Realm:             "google:android-test-results",
				BaselineId:        "atp:v2/test",
				PrimaryBuild: &rdbpb.BuildDescriptor{
					Definition: &rdbpb.BuildDescriptor_AndroidBuild{
						AndroidBuild: &rdbpb.AndroidBuildDescriptor{
							DataRealm:   "prod",
							Branch:      "git_main",
							BuildTarget: "cf_x86_64_phone-trunk_staging-userdebug",
							BuildId:     "16133789",
						},
					},
				},
				ExtraBuilds: []*rdbpb.BuildDescriptor{
					{
						Definition: &rdbpb.BuildDescriptor_AndroidBuild{
							AndroidBuild: &rdbpb.AndroidBuildDescriptor{
								DataRealm:   "prod",
								Branch:      "git_main",
								BuildTarget: "test_suites_x86_64",
								BuildId:     "16133790",
							},
						},
					},
				},
				Sources: &rdbpb.Sources{
					BaseSources: &rdbpb.Sources_SubmittedAndroidBuild{
						SubmittedAndroidBuild: &rdbpb.SubmittedAndroidBuild{
							DataRealm: "prod",
							Branch:    "git_main",
							BuildId:   16133789,
						},
					},
				},
				Definition: &rdbpb.RootInvocationDefinition{
					System: "atp",
					Name:   "v2/android-mts/mts-cellbroadcast",
					Properties: &rdbpb.RootInvocationDefinition_Properties{
						Def: map[string]string{
							"run_target": "cf_x86_64_phone",
						},
					},
				},
				ProducerResource: &rdbpb.ProducerResource{
					System: "ants",
					Name:   "ants-i14600010609614895",
				},
				Tags: []*rdbpb.StringPair{
					{Key: "test_plan", Value: "mts"},
				},
				Properties: props,
			}

			var buf bytes.Buffer
			FprintRootInvocationMetadata(&buf, rootInv)
			expectedMeta := "" +
				"Inv State:     SUCCEEDED (FINALIZED)\n" +
				"Primary Build: branch=git_main build_target=cf_x86_64_phone-trunk_staging-userdebug build_id=16133789\n" +
				"Extra Builds:  branch=git_main build_target=test_suites_x86_64 build_id=16133790\n" +
				"Sources:       submitted_android_build(branch=git_main build_id=16133789)\n" +
				"Definition:    system=atp name=v2/android-mts/mts-cellbroadcast [run_target=cf_x86_64_phone]\n" +
				"Producer:      system=ants name=ants-i14600010609614895\n"
			assert.Loosely(t, buf.String(), should.Equal(expectedMeta))

			buf.Reset()
			FprintRootInvocationAdditionalMetadata(&buf, rootInv)
			assert.Loosely(t, buf.String(), should.ContainSubstring("Realm:        google:android-test-results\n"))
			assert.Loosely(t, buf.String(), should.ContainSubstring("Baseline ID:  atp:v2/test\n"))
			assert.Loosely(t, buf.String(), should.ContainSubstring("Invocation Tags:\n  test_plan: mts\n"))
			assert.Loosely(t, buf.String(), should.ContainSubstring("Invocation Properties:\n"))
			assert.Loosely(t, buf.String(), should.ContainSubstring(`"scheduler"`))
			assert.Loosely(t, buf.String(), should.ContainSubstring(`"ATP"`))
		})

		t.Run(`FprintRootInvocationMetadata with Sponge2 and Fusion2 links, runner fallback, and failure policy tags`, func(t *ftt.Test) {
			props, _ := structpb.NewStruct(map[string]any{"runner": "TRADEFED"})
			rootInv := &rdbpb.RootInvocation{
				Name:              "rootInvocations/ants-i90900010658207079",
				State:             rdbpb.RootInvocation_SUCCEEDED,
				FinalizationState: rdbpb.RootInvocation_FINALIZED,
				Tags: []*rdbpb.StringPair{
					{Key: "result_link", Value: "http://sponge2/3920feb1-7663-4085-b120-47a767784c3c"},
					{Key: "sponge_invocation_id", Value: "19cd1c2a-4869-45ec-98a5-17651f29d248"},
					{Key: "test_uri", Value: "http://fusion2/19cd1c2a-4869-45ec-98a5-17651f29d248"},
					{Key: "runner_url", Value: "https://mobileharness-fe.corp.google.com/sessiondetailview/3920feb1-7663-4085-b120-47a767784c3c"},
					{Key: "failure_status", Value: "presubmit_error"},
					{Key: "presubmit_failure_status", Value: "ERROR"},
				},
				Properties: props,
			}

			var buf bytes.Buffer
			FprintRootInvocationMetadata(&buf, rootInv)
			expected := "" +
				"Inv State:     SUCCEEDED (FINALIZED)\n" +
				"Runner:        TRADEFED\n" +
				"Result Link:   http://sponge2/3920feb1-7663-4085-b120-47a767784c3c\n" +
				"Sponge Invocation ID: 19cd1c2a-4869-45ec-98a5-17651f29d248\n" +
				"Test URI:      http://fusion2/19cd1c2a-4869-45ec-98a5-17651f29d248\n" +
				"Runner URL:    https://mobileharness-fe.corp.google.com/sessiondetailview/3920feb1-7663-4085-b120-47a767784c3c\n" +
				"Failure Policy: failure_status=presubmit_error presubmit_failure_status=ERROR\n"
			assert.Loosely(t, buf.String(), should.Equal(expected))

			// Explicit runner tag overrides properties["runner"], and postsubmit_failure_status is surfaced.
			rootInv.Tags = append(rootInv.Tags,
				&rdbpb.StringPair{Key: "runner", Value: "MobileHarness"},
				&rdbpb.StringPair{Key: "postsubmit_failure_status", Value: "DISABLED"},
			)
			extInfo := ExtractRootInvocationExternalInfo(rootInv)
			assert.Loosely(t, extInfo.Runner, should.Equal("MobileHarness"))
			assert.Loosely(t, extInfo.PostsubmitFailureStatus, should.Equal("DISABLED"))
			buf.Reset()
			FprintRootInvocationMetadata(&buf, rootInv)
			assert.Loosely(t, buf.String(), should.ContainSubstring("Failure Policy: failure_status=presubmit_error presubmit_failure_status=ERROR postsubmit_failure_status=DISABLED\n"))
		})

		t.Run(`FprintRootInvocationSummary normalizes CRLF and deduplicates external links`, func(t *ftt.Test) {
			rootInv := &rdbpb.RootInvocation{
				SummaryMarkdown: "http://fusion2/19cd1c2a-4869-45ec-98a5-17651f29d248",
				Tags: []*rdbpb.StringPair{
					{Key: "test_uri", Value: "http://fusion2/19cd1c2a-4869-45ec-98a5-17651f29d248"},
					{Key: "runner_url", Value: "https://mobileharness-fe.corp.google.com/sessiondetailview/123"},
				},
			}
			var buf bytes.Buffer
			FprintRootInvocationSummary(&buf, rootInv.GetSummaryMarkdown(), rootInv)
			assert.Loosely(t, buf.String(), should.BeEmpty)

			rootInv.SummaryMarkdown = "https://mobileharness-fe.corp.google.com/sessiondetailview/123"
			FprintRootInvocationSummary(&buf, rootInv.GetSummaryMarkdown(), rootInv)
			assert.Loosely(t, buf.String(), should.BeEmpty)

			rootInv.SummaryMarkdown = "Line 1\r\n\r\nLine 2\r\n"
			FprintRootInvocationSummary(&buf, rootInv.GetSummaryMarkdown(), rootInv)
			assert.Loosely(t, buf.String(), should.Equal("Summary:\n  Line 1\n\n  Line 2\n"))
		})

		t.Run(`FetchRootInvocationAggregation and FprintRootInvocationAggregationSummary`, func(t *ftt.Test) {
			var gotReq *rdbpb.QueryTestAggregationsRequest
			client := &fakeRDBClient{
				queryTestAggregationsFunc: func(ctx context.Context, in *rdbpb.QueryTestAggregationsRequest, opts ...grpc.CallOption) (*rdbpb.QueryTestAggregationsResponse, error) {
					gotReq = in
					return &rdbpb.QueryTestAggregationsResponse{
						Aggregations: []*rdbpb.TestAggregation{
							{
								ModuleStatusCounts: &rdbpb.TestAggregation_ModuleStatusCounts{Skipped: 1},
								TotalVerdictCounts: &rdbpb.TestAggregation_VerdictCounts{},
							},
						},
					}, nil
				},
			}

			// Normalizes raw AnTS IDs and resource names before querying.
			agg := FetchRootInvocationAggregation(context.Background(), client, "I90900010658207079")
			assert.Loosely(t, gotReq, should.NotBeNil)
			assert.Loosely(t, gotReq.Parent, should.Equal("rootInvocations/ants-i90900010658207079"))
			assert.Loosely(t, gotReq.PageSize, should.Equal(1))
			assert.Loosely(t, gotReq.Predicate.GetAggregationLevel(), should.Equal(rdbpb.AggregationLevel_INVOCATION))

			gotReq = nil
			_ = FetchRootInvocationAggregation(context.Background(), client, "rootInvocations/ants-i90900010658207079")
			assert.Loosely(t, gotReq.Parent, should.Equal("rootInvocations/ants-i90900010658207079"))

			var buf bytes.Buffer
			FprintRootInvocationAggregationSummary(&buf, agg)
			assert.Loosely(t, buf.String(), should.Equal(
				"Module Statuses: [1 skipped] (1 total)\n"+
					"Test Verdicts:   0 tests ran\n",
			))

			// Nil / error paths return nil safely.
			assert.Loosely(t, FetchRootInvocationAggregation(context.Background(), nil, "ants-i1"), should.BeNil)
			assert.Loosely(t, FetchRootInvocationAggregation(context.Background(), client, ""), should.BeNil)
			errClient := &fakeRDBClient{
				queryTestAggregationsFunc: func(ctx context.Context, in *rdbpb.QueryTestAggregationsRequest, opts ...grpc.CallOption) (*rdbpb.QueryTestAggregationsResponse, error) {
					return nil, fmt.Errorf("permission denied")
				},
			}
			assert.Loosely(t, FetchRootInvocationAggregation(context.Background(), errClient, "ants-i1"), should.BeNil)
		})

		t.Run(`FormatExternalResultHints and FprintZeroVerdictDiagnostics`, func(t *ftt.Test) {
			assert.Loosely(t, FormatExternalResultHints(RootInvocationExternalInfo{
				ResultLink: "http://sponge2/abc",
			}), should.Resemble([]string{
				"Inspect external test results in Sponge2 (pass bare UUID --invocation_id=abc via sponge skill; http://sponge2/abc)",
			}))
			assert.Loosely(t, FormatExternalResultHints(RootInvocationExternalInfo{
				TestURI: "http://fusion2/def",
			}), should.Resemble([]string{
				"Inspect external test results in Sponge2 (pass bare UUID --invocation_id=def via sponge skill; http://fusion2/def)",
			}))
			assert.Loosely(t, FormatExternalResultHints(RootInvocationExternalInfo{
				ResultLink: "http://sponge2/same",
				TestURI:    "http://sponge2/same",
			}), should.Resemble([]string{
				"Inspect external test results in Sponge2 (pass bare UUID --invocation_id=same via sponge skill; http://sponge2/same)",
			}))
			assert.Loosely(t, FormatExternalResultHints(RootInvocationExternalInfo{
				SpongeInvocationID: "19cd1c2a-4869-45ec-98a5-17651f29d248",
			}), should.Resemble([]string{
				"Inspect external test results in Sponge2 (pass bare UUID --invocation_id=19cd1c2a-4869-45ec-98a5-17651f29d248 via sponge skill; http://sponge2/19cd1c2a-4869-45ec-98a5-17651f29d248)",
			}))
			assert.Loosely(t, FormatExternalResultHints(RootInvocationExternalInfo{
				ResultLink:         "https://android-build.corp.google.com/test_investigate/invocation/I123",
				SpongeInvocationID: "19cd1c2a-4869-45ec-98a5-17651f29d248",
			}), should.Resemble([]string{
				"Inspect external test results in Sponge2 (pass bare UUID --invocation_id=19cd1c2a-4869-45ec-98a5-17651f29d248 via sponge skill; http://sponge2/19cd1c2a-4869-45ec-98a5-17651f29d248)",
				"Inspect external test results at Result Link (https://android-build.corp.google.com/test_investigate/invocation/I123)",
			}))
			assert.Loosely(t, FormatExternalResultHints(RootInvocationExternalInfo{
				ResultLink:         "http://sponge2/outer-uuid",
				SpongeInvocationID: "inner-uuid",
				TestURI:            "https://android-build.corp.google.com/test_investigate/invocation/I123",
			}), should.Resemble([]string{
				"Inspect inner Sponge2 test targets/logs first (pass bare UUID --invocation_id=inner-uuid via sponge skill; http://sponge2/inner-uuid)",
				"Inspect outer session in Sponge2 if inner run is absent (pass bare UUID --invocation_id=outer-uuid; http://sponge2/outer-uuid)",
				"Inspect external test results at Test URI (https://android-build.corp.google.com/test_investigate/invocation/I123)",
			}))
			assert.Loosely(t, FormatExternalResultHints(RootInvocationExternalInfo{
				ResultLink: "http://sponge2/outer-uuid",
				TestURI:    "https://android-build.corp.google.com/test_investigate/invocation/I123",
			}), should.Resemble([]string{
				"Inspect external test results in Sponge2 (pass bare UUID --invocation_id=outer-uuid via sponge skill; http://sponge2/outer-uuid)",
				"Inspect external test results at Test URI (https://android-build.corp.google.com/test_investigate/invocation/I123)",
			}))
			assert.Loosely(t, FormatExternalResultHints(RootInvocationExternalInfo{
				ResultLink: "http://sponge2/invocations",
			}), should.Resemble([]string{
				"Inspect external test results at Result Link (http://sponge2/invocations)",
			}))
			assert.Loosely(t, FormatExternalResultHints(RootInvocationExternalInfo{
				RunnerURL: "https://mobileharness-fe.corp.google.com/sessiondetailview/abc",
			}), should.Resemble([]string{
				"Inspect external test runner session at Runner URL (https://mobileharness-fe.corp.google.com/sessiondetailview/abc)",
			}))

			rootInv := &rdbpb.RootInvocation{
				State: rdbpb.RootInvocation_SUCCEEDED,
				Tags: []*rdbpb.StringPair{
					{Key: "failure_status", Value: "presubmit_error"},
					{Key: "result_link", Value: "http://sponge2/outer-uuid"},
					{Key: "sponge_invocation_id", Value: "inner-uuid"},
					{Key: "test_uri", Value: "http://fusion2/inner-uuid"},
				},
			}
			zeroAgg := &rdbpb.TestAggregation{TotalVerdictCounts: &rdbpb.TestAggregation_VerdictCounts{}}
			var buf bytes.Buffer
			FprintZeroVerdictDiagnostics(&buf, "ants-i123", rootInv, zeroAgg, ZeroVerdictDiagnosticOptions{
				IncludeEmptyBanner: false,
				IncludeWorkUnitGet: false,
			})
			out := buf.String()
			assert.Loosely(t, out, should.NotContainSubstring("No test verdicts were uploaded"))
			assert.Loosely(t, out, should.ContainSubstring("Note: Inv State: SUCCEEDED with 0 ResultDB verdicts"))
			assert.Loosely(t, out, should.ContainSubstring("Failure Policy reflects static test config"))
			assert.Loosely(t, out, should.ContainSubstring("Do not fall back to ants_cli"))
			assert.Loosely(t, out, should.NotContainSubstring("luci work-unit get"))
			assert.Loosely(t, out, should.ContainSubstring("luci artifact list -invocationid=ants-i123"))
			assert.Loosely(t, out, should.ContainSubstring("--invocation_id=inner-uuid via sponge skill; http://fusion2/inner-uuid"))
			assert.Loosely(t, out, should.ContainSubstring("--invocation_id=outer-uuid; http://sponge2/outer-uuid"))

			// No-op when non-zero verdicts exist.
			buf.Reset()
			FprintZeroVerdictDiagnostics(&buf, "ants-i123", rootInv, &rdbpb.TestAggregation{
				TotalVerdictCounts: &rdbpb.TestAggregation_VerdictCounts{Passed: 1},
			}, ZeroVerdictDiagnosticOptions{IncludeEmptyBanner: true, IncludeWorkUnitGet: true})
			assert.Loosely(t, buf.String(), should.BeEmpty)
		})

		t.Run(`FprintWorkUnitMetadata`, func(t *ftt.Test) {
			wuProps, _ := structpb.NewStruct(map[string]any{"abi": "x86_64"})
			wu := &rdbpb.WorkUnit{
				Name:   "rootInvocations/ants-i123/workUnits/ants-wu456",
				Parent: "rootInvocations/ants-i123/workUnits/root",
				ModuleId: &rdbpb.ModuleIdentifier{
					ModuleScheme:      "junit",
					ModuleVariantHash: "abcd1234",
					ModuleVariant: &rdbpb.Variant{
						Def: map[string]string{"abi": "x86_64"},
					},
				},
				Tags: []*rdbpb.StringPair{
					{Key: "module_tag", Value: "val1"},
				},
				Properties: wuProps,
			}

			var buf bytes.Buffer
			FprintWorkUnitMetadata(&buf, wu, "", false)
			out := buf.String()
			assert.Loosely(t, out, should.ContainSubstring("Full Name:    rootInvocations/ants-i123/workUnits/ants-wu456\n"))
			assert.Loosely(t, out, should.NotContainSubstring("Parent:"))
			assert.Loosely(t, out, should.ContainSubstring("Scheme:       junit\n"))
			assert.Loosely(t, out, should.ContainSubstring("Variant:      abi=x86_64 (hash: abcd1234)\n"))
			assert.Loosely(t, out, should.ContainSubstring("Tags:\n  module_tag: val1\n"))
			assert.Loosely(t, out, should.ContainSubstring("Properties:\n"))
			assert.Loosely(t, out, should.ContainSubstring(`"abi"`))
			assert.Loosely(t, out, should.ContainSubstring(`"x86_64"`))

			buf.Reset()
			FprintWorkUnitMetadata(&buf, wu, "    ", true)
			indentedOut := buf.String()
			assert.Loosely(t, indentedOut, should.ContainSubstring("    Full Name:    rootInvocations/ants-i123/workUnits/ants-wu456\n"))
			assert.Loosely(t, indentedOut, should.ContainSubstring("    Parent:       Work Unit root in invocation ants-i123\n"))
			assert.Loosely(t, indentedOut, should.ContainSubstring("    Scheme:       junit\n"))
			assert.Loosely(t, indentedOut, should.ContainSubstring("    Variant:      abi=x86_64 (hash: abcd1234)\n"))
			assert.Loosely(t, indentedOut, should.ContainSubstring("    Tags:\n      module_tag: val1\n"))
			assert.Loosely(t, indentedOut, should.ContainSubstring("    Properties:\n      {"))
		})
	})
}

func TestWorkUnitTiming(t *testing.T) {
	t.Parallel()

	ftt.Run(`WorkUnitTiming`, t, func(t *ftt.Test) {
		baseTime := time.Date(2026, 10, 6, 7, 0, 0, 0, time.UTC)

		t.Run(`FormatTimeDuration`, func(t *ftt.Test) {
			assert.Loosely(t, FormatTimeDuration(-5*time.Second), should.Equal("0s"))
			assert.Loosely(t, FormatTimeDuration(250*time.Millisecond), should.Equal("250ms"))
			assert.Loosely(t, FormatTimeDuration(8*time.Second), should.Equal("8s"))
			assert.Loosely(t, FormatTimeDuration(12*time.Minute+5*time.Second), should.Equal("12m 05s"))
			assert.Loosely(t, FormatTimeDuration(9*time.Hour+42*time.Minute), should.Equal("9h 42m 00s"))
		})

		t.Run(`finalized work unit`, func(t *ftt.Test) {
			wu := &rdbpb.WorkUnit{
				CreateTime:        timestamppb.New(baseTime),
				FinalizeStartTime: timestamppb.New(baseTime.Add(9*time.Hour + 41*time.Minute + 50*time.Second)),
				FinalizeTime:      timestamppb.New(baseTime.Add(9*time.Hour + 42*time.Minute)),
				Deadline:          timestamppb.New(baseTime.Add(24 * time.Hour)),
			}
			var buf bytes.Buffer
			FprintWorkUnitTimingWithNow(&buf, wu, "", baseTime.Add(10*time.Hour))
			out := buf.String()
			assert.Loosely(t, out, should.ContainSubstring("Created:      2026-10-06T07:00:00Z\n"))
			assert.Loosely(t, out, should.ContainSubstring("Finalize Start: 2026-10-06T16:41:50Z\n"))
			assert.Loosely(t, out, should.ContainSubstring("Finalized:    2026-10-06T16:42:00Z\n"))
			assert.Loosely(t, out, should.NotContainSubstring("Deadline:"))
			assert.Loosely(t, out, should.ContainSubstring("Duration:     9h 41m 50s\n"))
		})

		t.Run(`finalizing work unit with deadline`, func(t *ftt.Test) {
			wu := &rdbpb.WorkUnit{
				State:             rdbpb.WorkUnit_SUCCEEDED,
				FinalizationState: rdbpb.WorkUnit_FINALIZING,
				CreateTime:        timestamppb.New(baseTime),
				FinalizeStartTime: timestamppb.New(baseTime.Add(5 * time.Minute)),
				Deadline:          timestamppb.New(baseTime.Add(24 * time.Hour)),
			}
			var buf bytes.Buffer
			FprintWorkUnitTimingWithNow(&buf, wu, "", baseTime.Add(1*time.Hour))
			out := buf.String()
			assert.Loosely(t, out, should.ContainSubstring("Finalize Start: 2026-10-06T07:05:00Z\n"))
			assert.Loosely(t, out, should.NotContainSubstring("Finalized:"))
			assert.Loosely(t, out, should.NotContainSubstring("Deadline:"))
			assert.Loosely(t, out, should.ContainSubstring("Duration:     5m 00s\n"))
		})

		t.Run(`same-second FinalizeStartTime and FinalizeTime omits Finalize Start`, func(t *ftt.Test) {
			fin := baseTime.Add(10 * time.Second)
			wu := &rdbpb.WorkUnit{
				CreateTime:        timestamppb.New(baseTime),
				FinalizeStartTime: timestamppb.New(fin),
				FinalizeTime:      timestamppb.New(fin.Add(250 * time.Millisecond)),
			}
			var buf bytes.Buffer
			FprintWorkUnitTimingWithNow(&buf, wu, "", baseTime.Add(1*time.Minute))
			out := buf.String()
			assert.Loosely(t, out, should.NotContainSubstring("Finalize Start:"))
			assert.Loosely(t, out, should.ContainSubstring("Finalized:    2026-10-06T07:00:10Z\n"))
		})

		t.Run(`terminal work unit without finalize timestamps`, func(t *ftt.Test) {
			wu := &rdbpb.WorkUnit{
				State:      rdbpb.WorkUnit_SUCCEEDED,
				CreateTime: timestamppb.New(baseTime),
				Deadline:   timestamppb.New(baseTime.Add(2 * time.Hour)),
			}
			dur, running, ok := WorkUnitDuration(wu, baseTime.Add(1*time.Hour))
			assert.Loosely(t, ok, should.BeFalse)
			assert.Loosely(t, running, should.BeFalse)
			assert.Loosely(t, dur, should.Equal(time.Duration(0)))

			var buf bytes.Buffer
			FprintWorkUnitTimingWithNow(&buf, wu, "", baseTime.Add(1*time.Hour))
			assert.Loosely(t, buf.String(), should.NotContainSubstring("Deadline:"))
			assert.Loosely(t, buf.String(), should.NotContainSubstring("Duration:"))
		})

		t.Run(`active work unit with deadline`, func(t *ftt.Test) {
			wu := &rdbpb.WorkUnit{
				State:      rdbpb.WorkUnit_RUNNING,
				CreateTime: timestamppb.New(baseTime),
				Deadline:   timestamppb.New(baseTime.Add(2 * time.Hour)),
			}
			var buf bytes.Buffer
			FprintWorkUnitTimingWithNow(&buf, wu, "  ", baseTime.Add(15*time.Minute+30*time.Second))
			out := buf.String()
			assert.Loosely(t, out, should.ContainSubstring("  Created:      2026-10-06T07:00:00Z\n"))
			assert.Loosely(t, out, should.ContainSubstring("  Deadline:     2026-10-06T09:00:00Z\n"))
			assert.Loosely(t, out, should.ContainSubstring("  Duration:     15m 30s (running)\n"))

			buf.Reset()
			wu.State = rdbpb.WorkUnit_PENDING
			FprintWorkUnitTimingWithNow(&buf, wu, "", baseTime.Add(45*time.Second))
			assert.Loosely(t, buf.String(), should.ContainSubstring("Duration:     45s (pending)\n"))
		})

		t.Run(`missing create time`, func(t *ftt.Test) {
			dur, running, ok := WorkUnitDuration(&rdbpb.WorkUnit{}, baseTime)
			assert.Loosely(t, ok, should.BeFalse)
			assert.Loosely(t, running, should.BeFalse)
			assert.Loosely(t, dur, should.Equal(time.Duration(0)))
		})
	})
}

type fakeSchemasClient struct {
	rdbpb.SchemasClient
	getSchemeFunc func(ctx context.Context, in *rdbpb.GetSchemeRequest, opts ...grpc.CallOption) (*rdbpb.Scheme, error)
}

func (f *fakeSchemasClient) GetScheme(ctx context.Context, in *rdbpb.GetSchemeRequest, opts ...grpc.CallOption) (*rdbpb.Scheme, error) {
	if f.getSchemeFunc != nil {
		return f.getSchemeFunc(ctx, in, opts...)
	}
	return nil, status.Error(codes.NotFound, "scheme not found")
}

func TestFprintTestIDWithAggregations(t *testing.T) {
	t.Parallel()

	ftt.Run("fprint_test_id_with_aggregations", t, func(t *ftt.Test) {
		t.Run("unregistered_scheme_suppresses_warning_and_uses_fallback_labels", func(t *ftt.Test) {
			ctx := logging.SetLevel(t.Context(), logging.Warning)
			warningEnabledInRPC := true
			schemasClient := &fakeSchemasClient{
				getSchemeFunc: func(rpcCtx context.Context, in *rdbpb.GetSchemeRequest, opts ...grpc.CallOption) (*rdbpb.Scheme, error) {
					warningEnabledInRPC = logging.IsLogging(rpcCtx, logging.Warning)
					return nil, status.Error(codes.NotFound, `scheme with ID "tradefed" not found`)
				},
			}

			var buf bytes.Buffer
			FprintTestID(&buf, ctx, schemasClient, &rdbpb.TestResult{
				TestId: ":libkoru_get_svgelem_size_gtest!tradefed::#binderRpcTest",
				TestIdStructured: &rdbpb.TestIdentifier{
					ModuleName:   "libkoru_get_svgelem_size_gtest",
					ModuleScheme: "tradefed",
					CaseName:     "binderRpcTest",
				},
			})

			assert.Loosely(t, buf.String(), should.Equal("Test ID:\n  Module:    libkoru_get_svgelem_size_gtest (scheme: tradefed)\n  Case:      binderRpcTest\n"))
			assert.Loosely(t, warningEnabledInRPC, should.BeFalse)
		})
	})
}

func TestLegacyTestVariantHelpers(t *testing.T) {
	t.Parallel()

	ftt.Run("legacy_test_variant_helpers", t, func(t *ftt.Test) {
		assert.Loosely(t, IsLegacyTestVariantExonerated(nil), should.BeFalse)
		assert.Loosely(t, LegacyTestVariantStatusV2(nil), should.Equal(rdbpb.TestVerdict_STATUS_UNSPECIFIED))

		assert.Loosely(t, IsLegacyTestVariantExonerated(&rdbpb.TestVariant{Status: rdbpb.TestVariantStatus_EXONERATED}), should.BeTrue)
		assert.Loosely(t, IsLegacyTestVariantExonerated(&rdbpb.TestVariant{StatusOverride: rdbpb.TestVerdict_EXONERATED}), should.BeTrue)
		assert.Loosely(t, IsLegacyTestVariantExonerated(&rdbpb.TestVariant{Exonerations: []*rdbpb.TestExoneration{{}}}), should.BeTrue)
		assert.Loosely(t, IsLegacyTestVariantExonerated(&rdbpb.TestVariant{Status: rdbpb.TestVariantStatus_UNEXPECTED}), should.BeFalse)

		// Prefers StatusV2 when populated (e.g. EXECUTION_ERRORED + PASSED -> v1 FLAKY, v2 PASSED).
		assert.Loosely(t, LegacyTestVariantStatusV2(&rdbpb.TestVariant{
			Status:   rdbpb.TestVariantStatus_FLAKY,
			StatusV2: rdbpb.TestVerdict_PASSED,
		}), should.Equal(rdbpb.TestVerdict_PASSED))
		assert.Loosely(t, LegacyTestVariantStatusV2(&rdbpb.TestVariant{
			Status:   rdbpb.TestVariantStatus_FLAKY,
			StatusV2: rdbpb.TestVerdict_FAILED,
		}), should.Equal(rdbpb.TestVerdict_FAILED))

		// Falls back to v1 status when StatusV2 is unspecified.
		assert.Loosely(t, LegacyTestVariantStatusV2(&rdbpb.TestVariant{Status: rdbpb.TestVariantStatus_UNEXPECTED}), should.Equal(rdbpb.TestVerdict_FAILED))
		assert.Loosely(t, LegacyTestVariantStatusV2(&rdbpb.TestVariant{Status: rdbpb.TestVariantStatus_UNEXPECTEDLY_SKIPPED}), should.Equal(rdbpb.TestVerdict_EXECUTION_ERRORED))
		assert.Loosely(t, LegacyTestVariantStatusV2(&rdbpb.TestVariant{Status: rdbpb.TestVariantStatus_FLAKY}), should.Equal(rdbpb.TestVerdict_FLAKY))
		assert.Loosely(t, LegacyTestVariantStatusV2(&rdbpb.TestVariant{Status: rdbpb.TestVariantStatus_EXPECTED}), should.Equal(rdbpb.TestVerdict_PASSED))
	})

	ftt.Run("FormatUnexpectedVerdictCountsInline", t, func(t *ftt.Test) {
		assert.Loosely(t, FormatUnexpectedVerdictCountsInline(nil, false), should.BeEmpty)
		assert.Loosely(t, FormatUnexpectedVerdictCountsInline(&rdbpb.TestAggregation_VerdictCounts{Passed: 10, Skipped: 2}, true), should.BeEmpty)
		assert.Loosely(t, FormatUnexpectedVerdictCountsInline(&rdbpb.TestAggregation_VerdictCounts{
			Failed:           2,
			ExecutionErrored: 1,
			Precluded:        1,
			Flaky:            3,
			Exonerated:       4,
		}, false), should.Equal("[2 failed, 1 execution_errored, 1 precluded, 3 flaky, 4 exonerated]"))
		assert.Loosely(t, FormatUnexpectedVerdictCountsInline(&rdbpb.TestAggregation_VerdictCounts{Failed: 5}, true), should.Equal("[5 failed, more available]"))
	})

	ftt.Run("FprintLegacyInvocationAdditionalMetadata", t, func(t *ftt.Test) {
		props, err := structpb.NewStruct(map[string]any{"builder": "linux-rel"})
		assert.Loosely(t, err, should.BeNil)
		var buf bytes.Buffer
		FprintLegacyInvocationAdditionalMetadata(&buf, &rdbpb.Invocation{
			Realm:      "chromium:try",
			BaselineId: "try:linux-rel",
			Tags:       []*rdbpb.StringPair{{Key: "os", Value: "Ubuntu"}},
			Properties: props,
		})
		out := buf.String()
		assert.Loosely(t, out, should.ContainSubstring("Realm:        chromium:try\n"))
		assert.Loosely(t, out, should.ContainSubstring("Baseline ID:  try:linux-rel\n"))
		assert.Loosely(t, out, should.ContainSubstring("Invocation Tags:\n  os: Ubuntu\n"))
		_, propsJSON, found := strings.Cut(out, "Invocation Properties:\n")
		assert.Loosely(t, found, should.BeTrue)
		var gotProps map[string]any
		assert.Loosely(t, json.Unmarshal([]byte(propsJSON), &gotProps), should.BeNil)
		assert.Loosely(t, gotProps, should.Match(map[string]any{"builder": "linux-rel"}))

		buf.Reset()
		FprintLegacyInvocationAdditionalMetadata(&buf, nil)
		assert.Loosely(t, buf.String(), should.BeEmpty)
	})
}
