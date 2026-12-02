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

package base

import (
	"context"
	"testing"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/grpc/appstatus"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"
)

type mockTargetsResultDBClient struct {
	rdbpb.ResultDBClient
	getRootInvocation func(ctx context.Context, in *rdbpb.GetRootInvocationRequest, opts ...grpc.CallOption) (*rdbpb.RootInvocation, error)
	getInvocation     func(ctx context.Context, in *rdbpb.GetInvocationRequest, opts ...grpc.CallOption) (*rdbpb.Invocation, error)
	getWorkUnit       func(ctx context.Context, in *rdbpb.GetWorkUnitRequest, opts ...grpc.CallOption) (*rdbpb.WorkUnit, error)
	batchGetWorkUnits func(ctx context.Context, in *rdbpb.BatchGetWorkUnitsRequest, opts ...grpc.CallOption) (*rdbpb.BatchGetWorkUnitsResponse, error)
	queryTestVerdicts func(ctx context.Context, in *rdbpb.QueryTestVerdictsRequest, opts ...grpc.CallOption) (*rdbpb.QueryTestVerdictsResponse, error)
}

func (m *mockTargetsResultDBClient) GetRootInvocation(ctx context.Context, in *rdbpb.GetRootInvocationRequest, opts ...grpc.CallOption) (*rdbpb.RootInvocation, error) {
	if m.getRootInvocation != nil {
		return m.getRootInvocation(ctx, in, opts...)
	}
	return nil, status.Error(codes.NotFound, "not found")
}

func (m *mockTargetsResultDBClient) GetInvocation(ctx context.Context, in *rdbpb.GetInvocationRequest, opts ...grpc.CallOption) (*rdbpb.Invocation, error) {
	if m.getInvocation != nil {
		return m.getInvocation(ctx, in, opts...)
	}
	return nil, status.Error(codes.NotFound, "not found")
}

func (m *mockTargetsResultDBClient) GetWorkUnit(ctx context.Context, in *rdbpb.GetWorkUnitRequest, opts ...grpc.CallOption) (*rdbpb.WorkUnit, error) {
	if m.getWorkUnit != nil {
		return m.getWorkUnit(ctx, in, opts...)
	}
	return nil, status.Error(codes.NotFound, "not found")
}

func (m *mockTargetsResultDBClient) BatchGetWorkUnits(ctx context.Context, in *rdbpb.BatchGetWorkUnitsRequest, opts ...grpc.CallOption) (*rdbpb.BatchGetWorkUnitsResponse, error) {
	if m.batchGetWorkUnits != nil {
		return m.batchGetWorkUnits(ctx, in, opts...)
	}
	return nil, status.Error(codes.NotFound, "not found")
}

func (m *mockTargetsResultDBClient) QueryTestVerdicts(ctx context.Context, in *rdbpb.QueryTestVerdictsRequest, opts ...grpc.CallOption) (*rdbpb.QueryTestVerdictsResponse, error) {
	if m.queryTestVerdicts != nil {
		return m.queryTestVerdicts(ctx, in, opts...)
	}
	return nil, status.Error(codes.NotFound, "not found")
}

func TestTargets(t *testing.T) {
	ftt.Run("Targets parsing and formatting", t, func(t *ftt.Test) {
		t.Run("TrimResourceURL", func(t *ftt.Test) {
			assert.Loosely(t, TrimResourceURL("https://ci.chromium.org/ui/test-investigate/invocations/build-123/tests/test1?result=r1#top"), should.Equal("invocations/build-123/tests/test1"))
			assert.Loosely(t, TrimResourceURL("https://ci.chromium.org/ui/test-investigate/rootInvocations/ants-123/workUnits/wu-456"), should.Equal("rootInvocations/ants-123/workUnits/wu-456"))
		})

		t.Run("FormatTestResultResourceName", func(t *ftt.Test) {
			assert.Loosely(t, FormatTestResultResourceName("build-123", "test/one", "res1"), should.Equal("invocations/build-123/tests/test%2Fone/results/res1"))
			assert.Loosely(t, FormatTestResultResourceName("8673802696052024673", "test/one", "res1"), should.Equal("invocations/build-8673802696052024673/tests/test%2Fone/results/res1"))
		})

		t.Run("FormatWorkUnitResourceName", func(t *ftt.Test) {
			assert.Loosely(t, FormatWorkUnitResourceName("ants-123", "wu-456"), should.Equal("rootInvocations/ants-123/workUnits/wu-456"))
			assert.Loosely(t, FormatWorkUnitResourceName("8673802696052024673", "wu-456"), should.Equal("rootInvocations/build-8673802696052024673/workUnits/wu-456"))
		})

		t.Run("ExtractTestResultComponents", func(t *ftt.Test) {
			inv, testID, resID := ExtractTestResultComponents("rootInvocations/ants-i123/workUnits/wu-1/tests/:MTS!junit:Test#case/results/res-01")
			assert.Loosely(t, inv, should.Equal("ants-i123"))
			assert.Loosely(t, testID, should.Equal(":MTS!junit:Test#case"))
			assert.Loosely(t, resID, should.Equal("res-01"))

			inv2, testID2, resID2 := ExtractTestResultComponents("invocations/build-123/tests/test_foo/results/0")
			assert.Loosely(t, inv2, should.Equal("build-123"))
			assert.Loosely(t, testID2, should.Equal("test_foo"))
			assert.Loosely(t, resID2, should.Equal("0"))
		})

		t.Run("NormalizeInvocation", func(t *ftt.Test) {
			assert.Loosely(t, NormalizeInvocation("b8676886509240051393"), should.Equal("build-8676886509240051393"))
			assert.Loosely(t, NormalizeInvocation("8676886509240051393"), should.Equal("build-8676886509240051393"))
			assert.Loosely(t, NormalizeInvocation("I77100010600769898"), should.Equal("ants-i77100010600769898"))
			assert.Loosely(t, NormalizeInvocation("i77100010600769898"), should.Equal("ants-i77100010600769898"))
			assert.Loosely(t, NormalizeInvocation("ants-I77100010600769898"), should.Equal("ants-i77100010600769898"))
			assert.Loosely(t, NormalizeInvocation("invocations/build-123"), should.Equal("build-123"))
			assert.Loosely(t, NormalizeInvocation("rootInvocations/build-123"), should.Equal("build-123"))
		})

		t.Run("NormalizeWorkUnit", func(t *ftt.Test) {
			assert.Loosely(t, NormalizeWorkUnit("WU17100269020689387"), should.Equal("ants-wu17100269020689387"))
			assert.Loosely(t, NormalizeWorkUnit("wu17100269020689387"), should.Equal("ants-wu17100269020689387"))
			assert.Loosely(t, NormalizeWorkUnit("workUnits/wu-1"), should.Equal("wu-1"))
			assert.Loosely(t, NormalizeWorkUnit("WU50500270009982574:u-354dc939-8efe-4e98-96f7-df0e9bb26b64"), should.Equal("ants-wu50500270009982574:u-354dc939-8efe-4e98-96f7-df0e9bb26b64"))
			assert.Loosely(t, NormalizeWorkUnit("ants-wu78200270526224282-attempt__0:u-f5bacc67-4d7a-428d-a417-be4fe61e05a8"), should.Equal("ants-wu78200270526224282-attempt__0:u-f5bacc67-4d7a-428d-a417-be4fe61e05a8"))
			assert.Loosely(t, NormalizeWorkUnit("WU78200270526224282-attempt__0"), should.Equal("ants-wu78200270526224282-attempt__0"))
			assert.Loosely(t, NormalizeWorkUnit("ANTS-WU123-ATTEMPT__0:U-ABC"), should.Equal("ants-wu123-attempt__0:u-abc"))
			assert.Loosely(t, NormalizeWorkUnit("workUnits/WU123:u-abc"), should.Equal("ants-wu123:u-abc"))
		})

		t.Run("LooksLikeAndroidTarget and ResultDBPermissionReason", func(t *ftt.Test) {
			for _, androidTarget := range []string{
				"I77100010600769898",
				"i77100010600769898",
				"ants-i77100010600769898",
				"WU17100269020689387",
				"ants-wu17100269020689387:u-abc",
				"TR13830335277435395",
				"rootInvocations/ants-i77100010600769898",
				"invocations/ants-i77100010600769898",
				"rootInvocations/ants-i77100010600769898/workUnits/ants-wu123/artifacts/logcat.txt",
				"https://android-build.corp.google.com/test_investigate/invocation/I77100010600769898/test/TR13830335277435395/",
			} {
				assert.Loosely(t, LooksLikeAndroidTarget(androidTarget), should.BeTrue)
				assert.Loosely(t, ResultDBPermissionReason(androidTarget), should.ContainSubstring("missing ResultDB realm permission"))
				assert.Loosely(t, ResultDBPermissionReason(androidTarget), should.ContainSubstring(AndroidAccessHint))
			}

			for _, nonAndroidTarget := range []string{
				"",
				"build-8676886509240051393",
				"8676886509240051393",
				"task-chromium-swarm.appspot.com-123",
				"u-swarming-123",
				"rootInvocations/build-123/workUnits/root/artifacts/stdout.txt",
				"invocations/build-123/tests/test_foo/results/0/artifacts/log.txt",
			} {
				assert.Loosely(t, LooksLikeAndroidTarget(nonAndroidTarget), should.BeFalse)
				assert.Loosely(t, ResultDBPermissionReason(nonAndroidTarget), should.Equal("missing ResultDB realm permission"))
			}

			// Structured errdetails.ErrorInfo with project="android" on a non-ants build ID
			// should still surface the project name and Android MDB guidance.
			stAndroid := appstatus.MustWithDetails(
				status.New(codes.PermissionDenied, `caller does not have permission resultdb.rootInvocations.get in realm of root invocation "rootInvocations/build-123" (project "android")`),
				&errdetails.ErrorInfo{
					Reason:   "PERMISSION_DENIED",
					Domain:   "resultdb.api.luci.app",
					Metadata: map[string]string{"project": "android"},
				},
			)
			reasonAndroid := ResultDBPermissionReason("build-123", stAndroid.Err())
			assert.Loosely(t, reasonAndroid, should.ContainSubstring(`missing ResultDB realm permission in project "android"`))
			assert.Loosely(t, reasonAndroid, should.ContainSubstring(AndroidAccessHint))

			// Structured errdetails.ErrorInfo with project="chromium" should surface the
			// project name without Android MDB guidance.
			stChromium := appstatus.MustWithDetails(
				status.New(codes.PermissionDenied, `caller does not have permission resultdb.rootInvocations.get in realm of root invocation "rootInvocations/build-123" (project "chromium")`),
				&errdetails.ErrorInfo{
					Reason:   "PERMISSION_DENIED",
					Domain:   "resultdb.api.luci.app",
					Metadata: map[string]string{"project": "chromium"},
				},
			)
			reasonChromium := ResultDBPermissionReason("build-123", stChromium.Err())
			assert.Loosely(t, reasonChromium, should.Equal(`missing ResultDB realm permission in project "chromium"`))

			// Upgrade-limited-to-full error disclosing the full work unit realm.
			errUpgrade := status.Error(codes.PermissionDenied, `caller does not have permission resultdb.workUnits.get in realm "android:al/board/model" of work unit "rootInvocations/ants-i123/workUnits/ants-wu456" (trying to upgrade limited access to full access)`)
			reasonUpgrade := ResultDBPermissionReason("build-123", errUpgrade)
			assert.Loosely(t, reasonUpgrade, should.ContainSubstring(`missing ResultDB realm permission in realm "android:al/board/model"`))
			assert.Loosely(t, reasonUpgrade, should.ContainSubstring(AndroidAccessHint))

			// Realm without a colon does not mistakenly populate project.
			stNoColon := appstatus.MustWithDetails(
				status.New(codes.PermissionDenied, `caller does not have permission in realm "subrealm"`),
				&errdetails.ErrorInfo{
					Reason:   "PERMISSION_DENIED",
					Domain:   "resultdb.api.luci.app",
					Metadata: map[string]string{"realm": "subrealm"},
				},
			)
			projNoColon, realmNoColon := ExtractDeniedProjectAndRealm(stNoColon.Err())
			assert.Loosely(t, projNoColon, should.BeEmpty)
			assert.Loosely(t, realmNoColon, should.Equal("subrealm"))
		})

		t.Run("ResolveInvocation", func(t *ftt.Test) {
			ctx := context.Background()

			t.Run("Queries both GetRootInvocation and GetInvocation in parallel and returns RootInvocation when found", func(t *ftt.Test) {
				expectedRoot := &rdbpb.RootInvocation{Name: "rootInvocations/ants-i77100010600769898", SummaryMarkdown: "root summary"}
				client := &mockTargetsResultDBClient{
					getRootInvocation: func(ctx context.Context, in *rdbpb.GetRootInvocationRequest, opts ...grpc.CallOption) (*rdbpb.RootInvocation, error) {
						return expectedRoot, nil
					},
					getInvocation: func(ctx context.Context, in *rdbpb.GetInvocationRequest, opts ...grpc.CallOption) (*rdbpb.Invocation, error) {
						return nil, status.Error(codes.NotFound, "not found")
					},
				}
				resolved, err := ResolveInvocation(ctx, client, "I77100010600769898")
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, resolved.ID, should.Equal("ants-i77100010600769898"))
				assert.Loosely(t, resolved.Legacy, should.BeFalse)
				assert.Loosely(t, resolved.RootInvocation, should.Equal(expectedRoot))
			})

			t.Run("Resolves legacy Invocation when GetRootInvocation returns NotFound", func(t *ftt.Test) {
				expectedLegacy := &rdbpb.Invocation{Name: "invocations/build-8697111068122866129"}
				client := &mockTargetsResultDBClient{
					getRootInvocation: func(ctx context.Context, in *rdbpb.GetRootInvocationRequest, opts ...grpc.CallOption) (*rdbpb.RootInvocation, error) {
						return nil, status.Error(codes.NotFound, "root not found")
					},
					getInvocation: func(ctx context.Context, in *rdbpb.GetInvocationRequest, opts ...grpc.CallOption) (*rdbpb.Invocation, error) {
						return expectedLegacy, nil
					},
				}
				resolved, err := ResolveInvocation(ctx, client, "8697111068122866129")
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, resolved.ID, should.Equal("build-8697111068122866129"))
				assert.Loosely(t, resolved.Legacy, should.BeTrue)
				assert.Loosely(t, resolved.Invocation, should.Equal(expectedLegacy))
			})

			t.Run("PermissionDenied on GetRootInvocation fails immediately", func(t *ftt.Test) {
				client := &mockTargetsResultDBClient{
					getRootInvocation: func(ctx context.Context, in *rdbpb.GetRootInvocationRequest, opts ...grpc.CallOption) (*rdbpb.RootInvocation, error) {
						return nil, status.Error(codes.PermissionDenied, "caller does not have permission resultdb.rootInvocations.get")
					},
					getInvocation: func(ctx context.Context, in *rdbpb.GetInvocationRequest, opts ...grpc.CallOption) (*rdbpb.Invocation, error) {
						return nil, status.Error(codes.NotFound, "not found")
					},
				}
				_, err := ResolveInvocation(ctx, client, "build-123")
				assert.Loosely(t, err, should.ErrLike("missing ResultDB realm permission"))
				assert.Loosely(t, err.Error(), should.NotContainSubstring("mdb/android-build-access"))

				_, errAndroid := ResolveInvocation(ctx, client, "I77100010600769898")
				assert.Loosely(t, errAndroid, should.ErrLike("missing ResultDB realm permission"))
				assert.Loosely(t, errAndroid, should.ErrLike(AndroidAccessHint))
			})

			t.Run("PermissionDenied on GetInvocation fails immediately", func(t *ftt.Test) {
				client := &mockTargetsResultDBClient{
					getRootInvocation: func(ctx context.Context, in *rdbpb.GetRootInvocationRequest, opts ...grpc.CallOption) (*rdbpb.RootInvocation, error) {
						return nil, status.Error(codes.NotFound, "not found")
					},
					getInvocation: func(ctx context.Context, in *rdbpb.GetInvocationRequest, opts ...grpc.CallOption) (*rdbpb.Invocation, error) {
						return nil, status.Error(codes.PermissionDenied, "caller does not have permission resultdb.invocations.get")
					},
				}
				_, err := ResolveInvocation(ctx, client, "build-123")
				assert.Loosely(t, err, should.ErrLike("missing ResultDB realm permission"))
				assert.Loosely(t, err.Error(), should.NotContainSubstring("mdb/android-build-access"))

				_, errAndroid := ResolveInvocation(ctx, client, "ants-i77100010600769898")
				assert.Loosely(t, errAndroid, should.ErrLike("missing ResultDB realm permission"))
				assert.Loosely(t, errAndroid, should.ErrLike(AndroidAccessHint))
			})

			t.Run("Returns NotFound error when both root and legacy probes return NotFound", func(t *ftt.Test) {
				client := &mockTargetsResultDBClient{
					getRootInvocation: func(ctx context.Context, in *rdbpb.GetRootInvocationRequest, opts ...grpc.CallOption) (*rdbpb.RootInvocation, error) {
						return nil, status.Error(codes.NotFound, "root not found")
					},
					getInvocation: func(ctx context.Context, in *rdbpb.GetInvocationRequest, opts ...grpc.CallOption) (*rdbpb.Invocation, error) {
						return nil, status.Error(codes.NotFound, "legacy not found")
					},
				}

				_, err := ResolveInvocation(ctx, client, "build-123")
				assert.Loosely(t, err, should.ErrLike(`invocation "build-123" not found in ResultDB`))
				assert.Loosely(t, err, should.ErrLike("root not found"))
				assert.Loosely(t, err.Error(), should.NotContainSubstring("non-ResultDB AnTS run"))

				_, errAnts := ResolveInvocation(ctx, client, "I13200010666658788")
				assert.Loosely(t, errAnts, should.ErrLike(`invocation "ants-i13200010666658788" not found in ResultDB`))
				assert.Loosely(t, errAnts, should.ErrLike("non-ResultDB AnTS run"))
			})

			t.Run("Surfaces non-NotFound RPC error when both probes fail", func(t *ftt.Test) {
				clientRootErr := &mockTargetsResultDBClient{
					getRootInvocation: func(ctx context.Context, in *rdbpb.GetRootInvocationRequest, opts ...grpc.CallOption) (*rdbpb.RootInvocation, error) {
						return nil, status.Error(codes.Unavailable, "root backend unavailable")
					},
					getInvocation: func(ctx context.Context, in *rdbpb.GetInvocationRequest, opts ...grpc.CallOption) (*rdbpb.Invocation, error) {
						return nil, status.Error(codes.NotFound, "legacy not found")
					},
				}
				_, err := ResolveInvocation(ctx, clientRootErr, "build-123")
				assert.Loosely(t, err, should.ErrLike("root backend unavailable"))

				clientLegacyErr := &mockTargetsResultDBClient{
					getRootInvocation: func(ctx context.Context, in *rdbpb.GetRootInvocationRequest, opts ...grpc.CallOption) (*rdbpb.RootInvocation, error) {
						return nil, status.Error(codes.NotFound, "root not found")
					},
					getInvocation: func(ctx context.Context, in *rdbpb.GetInvocationRequest, opts ...grpc.CallOption) (*rdbpb.Invocation, error) {
						return nil, status.Error(codes.Unavailable, "legacy backend unavailable")
					},
				}
				_, err = ResolveInvocation(ctx, clientLegacyErr, "build-123")
				assert.Loosely(t, err, should.ErrLike("legacy backend unavailable"))
			})
		})

		t.Run("ExtractArtifactMetadata and FormatFlags", func(t *ftt.Test) {
			t.Run("root invocation work unit artifact", func(t *ftt.Test) {
				meta := ExtractArtifactMetadata("rootInvocations/ants-i05300010637202289/workUnits/ants-wu56200010637202289/artifacts/bugreport.zip")
				assert.Loosely(t, meta, should.Equal(ArtifactMetadata{
					InvocationID: "ants-i05300010637202289",
					WorkUnitID:   "ants-wu56200010637202289",
					ArtifactID:   "bugreport.zip",
				}))
				assert.Loosely(t, meta.FormatFlags(), should.Equal("-workunitid=ants-wu56200010637202289"))
			})

			t.Run("root invocation test result artifact with special chars in test ID", func(t *ftt.Test) {
				meta := ExtractArtifactMetadata("rootInvocations/ants-i05300010637202289/workUnits/ants-wu56200010637202290/tests/com.android.FooTest%23testBar/results/0/artifacts/logcat.txt")
				assert.Loosely(t, meta, should.Equal(ArtifactMetadata{
					InvocationID: "ants-i05300010637202289",
					WorkUnitID:   "ants-wu56200010637202290",
					TestID:       "com.android.FooTest#testBar",
					ResultID:     "0",
					ArtifactID:   "logcat.txt",
				}))
				assert.Loosely(t, meta.FormatFlags(), should.Equal(`-workunitid=ants-wu56200010637202290 -testid='com.android.FooTest#testBar' -resultid=0`))
			})

			t.Run("resource IDs matching collection keywords are not confused with keys", func(t *ftt.Test) {
				meta := ExtractArtifactMetadata("rootInvocations/ants-i123/workUnits/tests/tests/artifacts/results/workUnits/artifacts/dir%2Flog.txt")
				assert.Loosely(t, meta, should.Equal(ArtifactMetadata{
					InvocationID: "ants-i123",
					WorkUnitID:   "tests",
					TestID:       "artifacts",
					ResultID:     "workUnits",
					ArtifactID:   "dir/log.txt",
				}))
			})
		})

		t.Run("ExtractModuleNameFromTestID", func(t *ftt.Test) {
			assert.Loosely(t, ExtractModuleNameFromTestID(":CtsMediaAudioTestCases!junit:android.media:AudioTest#testPlay"), should.Equal("CtsMediaAudioTestCases"))
			assert.Loosely(t, ExtractModuleNameFromTestID(`://chrome/test\:browser_tests!gtest::Suite#Case`), should.Equal("//chrome/test:browser_tests"))
			assert.Loosely(t, ExtractModuleNameFromTestID("ninja://chrome/test:browser_tests/Suite.Case"), should.BeEmpty)
		})
	})
}

func TestShellQuoteIfNeeded(t *testing.T) {
	t.Parallel()

	ftt.Run("ShellQuoteIfNeeded", t, func(t *ftt.Test) {
		assert.Loosely(t, ShellQuoteIfNeeded(""), should.Equal("''"))
		assert.Loosely(t, ShellQuoteIfNeeded("ants-wu56200010637202289"), should.Equal("ants-wu56200010637202289"))
		assert.Loosely(t, ShellQuoteIfNeeded("dir_a/log.txt"), should.Equal("dir_a/log.txt"))
		assert.Loosely(t, ShellQuoteIfNeeded("com.android.FooTest$Inner#testBar"), should.Equal(`'com.android.FooTest$Inner#testBar'`))
		assert.Loosely(t, ShellQuoteIfNeeded(":CellBroadcastServiceTests!junit:com.android.Foo$Inner#testBar"), should.Equal(`':CellBroadcastServiceTests!junit:com.android.Foo$Inner#testBar'`))
		assert.Loosely(t, ShellQuoteIfNeeded("test'with'quotes"), should.Equal(`'test'\''with'\''quotes'`))
	})
}

func TestParseBuilderFlags(t *testing.T) {
	t.Parallel()

	ftt.Run("ParseBuilderFlags", t, func(t *ftt.Test) {
		t.Run("All empty", func(t *ftt.Test) {
			proj, bucket, builder, err := ParseBuilderFlags("", "", "")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, proj, should.BeEmpty)
			assert.Loosely(t, bucket, should.BeEmpty)
			assert.Loosely(t, builder, should.BeEmpty)
		})

		t.Run("-builder only", func(t *ftt.Test) {
			proj, bucket, builder, err := ParseBuilderFlags("", "", "chromium/ci/Linux UBSan Tests")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, proj, should.Equal("chromium"))
			assert.Loosely(t, bucket, should.Equal("ci"))
			assert.Loosely(t, builder, should.Equal("Linux UBSan Tests"))

			proj, bucket, builder, err = ParseBuilderFlags("", "", "chromium/ci")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, proj, should.Equal("chromium"))
			assert.Loosely(t, bucket, should.Equal("ci"))
			assert.Loosely(t, builder, should.BeEmpty)

			proj, bucket, builder, err = ParseBuilderFlags("", "", "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, proj, should.Equal("chromium"))
			assert.Loosely(t, bucket, should.BeEmpty)
			assert.Loosely(t, builder, should.BeEmpty)
		})

		t.Run("Separate -project, -bucket, and -builder flags", func(t *ftt.Test) {
			proj, bucket, builder, err := ParseBuilderFlags("chromium", "", "")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, proj, should.Equal("chromium"))
			assert.Loosely(t, bucket, should.BeEmpty)
			assert.Loosely(t, builder, should.BeEmpty)

			proj, bucket, builder, err = ParseBuilderFlags("chromium", "ci", "")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, proj, should.Equal("chromium"))
			assert.Loosely(t, bucket, should.Equal("ci"))
			assert.Loosely(t, builder, should.BeEmpty)

			proj, bucket, builder, err = ParseBuilderFlags("chromium", "ci", "linux-rel")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, proj, should.Equal("chromium"))
			assert.Loosely(t, bucket, should.Equal("ci"))
			assert.Loosely(t, builder, should.Equal("linux-rel"))
		})

		t.Run("Validation and conflict errors", func(t *ftt.Test) {
			_, _, _, err := ParseBuilderFlags("chromium/ci", "", "")
			assert.Loosely(t, err, should.ErrLike("invalid -project"))

			_, _, _, err = ParseBuilderFlags("chromium", "chromium/ci", "")
			assert.Loosely(t, err, should.ErrLike("invalid -bucket"))

			_, _, _, err = ParseBuilderFlags("", "chromium/ci", "")
			assert.Loosely(t, err, should.ErrLike("invalid -bucket"))

			_, _, _, err = ParseBuilderFlags("chromeos", "", "chrome/ci/linux-rel")
			assert.Loosely(t, err, should.ErrLike("invalid -builder"))

			_, _, _, err = ParseBuilderFlags("chromium", "", "chromium/ci/linux-rel")
			assert.Loosely(t, err, should.ErrLike("invalid -builder"))

			_, _, _, err = ParseBuilderFlags("chromium", "", "ci/linux-rel")
			assert.Loosely(t, err, should.ErrLike("invalid -builder"))

			_, _, _, err = ParseBuilderFlags("chromium", "ci", "ci/linux-rel")
			assert.Loosely(t, err, should.ErrLike("invalid -builder"))

			_, _, _, err = ParseBuilderFlags("chromium", "ci", "chromium/ci/linux-rel")
			assert.Loosely(t, err, should.ErrLike("invalid -builder"))

			_, _, _, err = ParseBuilderFlags("", "ci", "chromium/ci/linux-rel")
			assert.Loosely(t, err, should.ErrLike("invalid -builder"))

			_, _, _, err = ParseBuilderFlags("", "ci", "")
			assert.Loosely(t, err, should.ErrLike("-project is required"))

			_, _, _, err = ParseBuilderFlags("", "ci", "linux-rel")
			assert.Loosely(t, err, should.ErrLike("-project is required"))

			_, _, _, err = ParseBuilderFlags("chromium", "", "linux-rel")
			assert.Loosely(t, err, should.ErrLike("-bucket is required"))

			_, _, _, err = ParseBuilderFlags("", "", "a/b/c/d")
			assert.Loosely(t, err, should.ErrLike("invalid -builder"))

			_, _, _, err = ParseBuilderFlags("", "", "chromium//linux-rel")
			assert.Loosely(t, err, should.ErrLike("invalid -builder"))

			_, _, _, err = ParseBuilderFlags("", "", "/chromium/ci/linux-rel")
			assert.Loosely(t, err, should.ErrLike("invalid -builder"))
		})
	})
}

func TestBuildIDFromInvocation(t *testing.T) {
	t.Parallel()

	ftt.Run("BuildIDFromInvocation", t, func(t *ftt.Test) {
		assert.Loosely(t, BuildIDFromInvocation("build-8664642485229324129"), should.Equal("8664642485229324129"))
		assert.Loosely(t, BuildIDFromInvocation("build-12345678901"), should.Equal("12345678901"))
		assert.Loosely(t, BuildIDFromInvocation("build-1234567890"), should.BeEmpty)
		assert.Loosely(t, BuildIDFromInvocation("build-abc"), should.BeEmpty)
		assert.Loosely(t, BuildIDFromInvocation("build-"), should.BeEmpty)
		assert.Loosely(t, BuildIDFromInvocation("ants-i12345678901234"), should.BeEmpty)
	})
}

func TestNormalizeFlatTestID(t *testing.T) {
	t.Parallel()

	ftt.Run("NormalizeFlatTestID", t, func(t *ftt.Test) {
		cases := []struct {
			name string
			in   string
			want string
		}{
			{
				name: "empty",
				in:   "",
				want: "",
			},
			{
				name: "legacy test ID untouched",
				in:   "ninja://chrome/test:browser_tests/Suite.Test",
				want: "ninja://chrome/test:browser_tests/Suite.Test",
			},
			{
				name: "already canonical flat ID untouched",
				in:   `://wireless/android/desktop/testgen_test/system_ui\:albat_plus_tests_emulator!flat::#TestMetaRunner\#test_x`,
				want: `://wireless/android/desktop/testgen_test/system_ui\:albat_plus_tests_emulator!flat::#TestMetaRunner\#test_x`,
			},
			{
				name: "unescaped colon in module and hash in flat case_name",
				in:   "://wireless/android/desktop/testgen_test/system_ui:albat_plus_tests_emulator!flat::#TestMetaRunner#test_x",
				want: `://wireless/android/desktop/testgen_test/system_ui\:albat_plus_tests_emulator!flat::#TestMetaRunner\#test_x`,
			},
			{
				name: "unescaped leading hash in flat case_name",
				in:   "://mod:sub!flat::##test_x",
				want: `://mod\:sub!flat::#test_x`,
			},
			{
				name: "escaped leading hash in flat case_name",
				in:   `://mod\:sub!flat::#\#test_x`,
				want: `://mod\:sub!flat::#test_x`,
			},
			{
				name: "summary placeholder leading hash in flat case_name",
				in:   `://mod!flat::#\#.`,
				want: `://mod!flat::#.`,
			},
			{
				name: "synthetic attempt suffixes stripped",
				in:   "://mod:sub!flat::#Runner#test_x#attempt_1",
				want: `://mod\:sub!flat::#Runner\#test_x`,
			},
			{
				name: "synthetic dash attempt__ suffix stripped from valid ID",
				in:   `://mod\:sub!flat::#Runner\#test_x-attempt__0`,
				want: `://mod\:sub!flat::#Runner\#test_x`,
			},
			{
				name: "preserves escaped colon in case_name",
				in:   `://mod:sub!flat::#Top\:Sub#Part`,
				want: `://mod\:sub!flat::#Top\:Sub\#Part`,
			},
			{
				name: "shorthand module error placeholder untouched",
				in:   ":MyModule#.",
				want: ":MyModule#.",
			},
			{
				name: "valid non-flat structured ID with attempt suffix untouched",
				in:   ":MyMod!junit:pkg:Cls#testFoo-attempt__0",
				want: ":MyMod!junit:pkg:Cls#testFoo-attempt__0",
			},
			{
				name: "escaped backslash before #attempt_0 preserved",
				in:   `://mod!flat::#foo\\#attempt_0`,
				want: `://mod!flat::#foo\\`,
			},
			{
				name: "rawCase solely unescaped leading hash + attempt suffix untouched",
				in:   "://mod:sub!flat::##attempt_0",
				want: "://mod:sub!flat::##attempt_0",
			},
			{
				name: "rawCase solely escaped leading hash + attempt suffix untouched",
				in:   `://mod!flat::#\#attempt_0`,
				want: `://mod!flat::#\#attempt_0`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *ftt.Test) {
				assert.Loosely(t, NormalizeFlatTestID(tc.in), should.Equal(tc.want))
			})
		}
	})
}
