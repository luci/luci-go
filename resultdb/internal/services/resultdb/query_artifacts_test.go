// Copyright 2020 The LUCI Authors.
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

package resultdb

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"testing"

	"cloud.google.com/go/spanner"
	"google.golang.org/genproto/protobuf/field_mask"
	"google.golang.org/grpc/codes"

	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/common/tsmon"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"

	"go.chromium.org/luci/resultdb/internal/artifactcontent"
	"go.chromium.org/luci/resultdb/internal/gsutil"
	"go.chromium.org/luci/resultdb/internal/invocations"
	"go.chromium.org/luci/resultdb/internal/rootinvocations"
	"go.chromium.org/luci/resultdb/internal/testutil"
	"go.chromium.org/luci/resultdb/internal/testutil/insert"
	"go.chromium.org/luci/resultdb/internal/workunits"
	pb "go.chromium.org/luci/resultdb/proto/v1"
	"go.chromium.org/luci/resultdb/rdbperms"
)

func TestValidateQueryArtifactsRequest(t *testing.T) {
	t.Parallel()
	ftt.Run(`TestValidateQueryArtifactsRequest`, t, func(t *ftt.Test) {
		t.Run(`Valid`, func(t *ftt.Test) {
			err := validateQueryArtifactsRequest(&pb.QueryArtifactsRequest{
				Invocations: []string{"invocations/x"},
				PageSize:    50,
			})
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run(`Invalid invocation`, func(t *ftt.Test) {
			err := validateQueryArtifactsRequest(&pb.QueryArtifactsRequest{
				Invocations: []string{"x"},
			})
			assert.Loosely(t, err, should.ErrLike(`invocations: "x": does not match`))
		})

		t.Run(`Valid with parent`, func(t *ftt.Test) {
			err := validateQueryArtifactsRequest(&pb.QueryArtifactsRequest{
				Parent:   "rootInvocations/inv1",
				PageSize: 50,
			})
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run(`Invalid parent`, func(t *ftt.Test) {
			err := validateQueryArtifactsRequest(&pb.QueryArtifactsRequest{
				Parent: "invalid",
			})
			assert.Loosely(t, err, should.ErrLike(`parent: "invalid": does not match`))
		})

		t.Run(`Both invocations and parent specified`, func(t *ftt.Test) {
			err := validateQueryArtifactsRequest(&pb.QueryArtifactsRequest{
				Invocations: []string{"invocations/x"},
				Parent:      "rootInvocations/inv1",
			})
			assert.Loosely(t, err, should.ErrLike(`invocations and parent: mutually exclusive`))
		})

		t.Run(`Neither invocations nor parent specified`, func(t *ftt.Test) {
			err := validateQueryArtifactsRequest(&pb.QueryArtifactsRequest{})
			assert.Loosely(t, err, should.ErrLike(`invocations or parent: must be specified`))
		})

		t.Run(`Invalid test result predicate`, func(t *ftt.Test) {
			err := validateQueryArtifactsRequest(&pb.QueryArtifactsRequest{
				Invocations: []string{"x"},
				Predicate: &pb.ArtifactPredicate{
					TestResultPredicate: &pb.TestResultPredicate{TestIdRegexp: ")"},
				},
			})
			assert.Loosely(t, err, should.ErrLike(`predicate: test_id_regexp: error parsing regexp`))
		})

		t.Run(`Invalid artifact_id_regexp`, func(t *ftt.Test) {
			err := validateQueryArtifactsRequest(&pb.QueryArtifactsRequest{
				Parent: "rootInvocations/inv1",
				Predicate: &pb.ArtifactPredicate{
					ArtifactIdRegexp: ")",
				},
			})
			assert.Loosely(t, err, should.ErrLike(`predicate: artifact_id_regexp: error parsing regexp`))
		})

		t.Run(`Invalid artifact_type_regexp`, func(t *ftt.Test) {
			err := validateQueryArtifactsRequest(&pb.QueryArtifactsRequest{
				Parent: "rootInvocations/inv1",
				Predicate: &pb.ArtifactPredicate{
					ArtifactTypeRegexp: ")",
				},
			})
			assert.Loosely(t, err, should.ErrLike(`predicate: artifact_type_regexp: error parsing regexp`))
		})
	})
}

func TestQueryArtifacts(t *testing.T) {
	ftt.Run(`QueryArtifacts`, t, func(t *ftt.Test) {
		ctx := auth.WithState(testutil.SpannerTestContext(t), &authtest.FakeState{
			Identity: "user:someone@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{Realm: "testproject:testrealm", Permission: rdbperms.PermListArtifacts},
				{Realm: "testproject2:testrealm2", Permission: rdbperms.PermListArtifacts},
			},
		})
		ctx, _ = tsmon.WithDummyInMemory(ctx)

		testutil.MustApply(
			ctx, t,
			insert.InvocationWithInclusions("inv1", pb.Invocation_ACTIVE, map[string]any{"Realm": "testproject:testrealm"}, "inv2")...,
		)
		testutil.MustApply(
			ctx, t,
			insert.Invocation("inv2", pb.Invocation_ACTIVE, map[string]any{"Realm": "testproject:testrealm"}),
			insert.Invocation("inv3", pb.Invocation_ACTIVE, map[string]any{"Realm": "testproject2:testrealm2"}),
			insert.Invocation("invx", pb.Invocation_ACTIVE, map[string]any{"Realm": "secretproject:testrealm"}),
		)

		req := &pb.QueryArtifactsRequest{
			Invocations: []string{"invocations/inv1"},
			PageSize:    100,
			Predicate: &pb.ArtifactPredicate{
				TestResultPredicate: &pb.TestResultPredicate{},
			},
		}

		srv := newTestResultDBService()

		mustFetch := func(t testing.TB, req *pb.QueryArtifactsRequest) (arts []*pb.Artifact, token string) {
			t.Helper()
			// Set up cloud storage test client.
			ctx = context.WithValue(ctx, &gsutil.MockedGSClientKey, &gsutil.MockClient{})

			res, err := srv.QueryArtifacts(ctx, req)
			assert.Loosely(t, err, should.BeNil, truth.LineContext())
			return res.Artifacts, res.NextPageToken
		}

		mustFetchNames := func(t testing.TB, req *pb.QueryArtifactsRequest) []string {
			t.Helper()
			arts, _ := mustFetch(t, req)
			names := make([]string, len(arts))
			for i, a := range arts {
				names[i] = a.Name
			}
			return names
		}

		t.Run(`Permission denied`, func(t *ftt.Test) {
			req.Invocations = []string{"invocations/invx"}
			_, err := srv.QueryArtifacts(ctx, req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.Loosely(t, err, should.ErrLike("caller does not have permission resultdb.artifacts.list in realm of \"invocations/invx\""))
		})

		t.Run(`Read mask`, func(t *ftt.Test) {
			testutil.MustApply(ctx, t,
				insert.Artifact("inv1", "tr/t t/r", "aa", map[string]any{"ContentType": "text/plain", "Size": 100}),
			)
			t.Run(`Invalid mask`, func(t *ftt.Test) {
				_, err := srv.QueryArtifacts(ctx, &pb.QueryArtifactsRequest{
					Invocations: []string{"invocations/inv1"},
					ReadMask:    &field_mask.FieldMask{Paths: []string{"artifact_id", "bad_path"}},
				})
				assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
				assert.Loosely(t, err, should.ErrLike(`field "bad_path" does not exist in message Artifact`))
			})

			t.Run(`Exclude fetch url`, func(t *ftt.Test) {
				actual, _ := mustFetch(t, &pb.QueryArtifactsRequest{
					Invocations: []string{"invocations/inv1"},
					ReadMask:    &field_mask.FieldMask{Paths: []string{"name", "content_type"}},
				})
				assert.Loosely(t, actual, should.HaveLength(1))
				assert.Loosely(t, actual[0], should.Match(&pb.Artifact{
					Name:        "invocations/inv1/tests/t%20t/results/r/artifacts/aa",
					ContentType: "text/plain",
				}))
			})

			t.Run(`Can pagination with read mask`, func(t *ftt.Test) {
				testutil.MustApply(ctx, t,
					insert.Artifact("inv1", "tr/t t/r", "aa1", map[string]any{"ContentType": "text/plain", "Size": 100}),
				)
				actual, token := mustFetch(t, &pb.QueryArtifactsRequest{
					Invocations: []string{"invocations/inv1"},
					ReadMask:    &field_mask.FieldMask{Paths: []string{"artifact_id"}},
					PageSize:    1,
				})
				assert.Loosely(t, actual, should.HaveLength(1))
				assert.Loosely(t, actual[0], should.Match(&pb.Artifact{
					Name:       "invocations/inv1/tests/t%20t/results/r/artifacts/aa",
					ArtifactId: "aa",
				}))
				assert.Loosely(t, token, should.NotBeEmpty)

				actual, _ = mustFetch(t, &pb.QueryArtifactsRequest{
					Invocations: []string{"invocations/inv1"},
					ReadMask:    &field_mask.FieldMask{Paths: []string{"artifact_id"}},
					PageSize:    1,
					PageToken:   token,
				})
				assert.Loosely(t, actual, should.HaveLength(1))
				assert.Loosely(t, actual[0], should.Match(&pb.Artifact{
					Name:       "invocations/inv1/tests/t%20t/results/r/artifacts/aa1",
					ArtifactId: "aa1",
				}))
			})

			t.Run(`Empty mask`, func(t *ftt.Test) {
				actual, _ := mustFetch(t, &pb.QueryArtifactsRequest{
					Invocations: []string{"invocations/inv1"},
				})

				assert.Loosely(t, actual, should.HaveLength(1))
				expected := &pb.Artifact{
					Name:        "invocations/inv1/tests/t%20t/results/r/artifacts/aa",
					ArtifactId:  "aa",
					ContentType: "text/plain",
					HasLines:    true,
					SizeBytes:   100,
				}
				expected.FetchUrl = actual[0].FetchUrl
				expected.FetchUrlExpiration = actual[0].FetchUrlExpiration
				assert.Loosely(t, actual[0], should.Match(expected))
				assert.Loosely(t, strings.HasPrefix(actual[0].FetchUrl, "https://signed-url.example.com/invocations/inv1/tests/t%20t/results/r/artifacts/aa"), should.BeTrue)
			})
		})

		t.Run(`ArtifactId filter works`, func(t *ftt.Test) {
			testutil.MustApply(ctx, t,
				insert.Artifact("inv1", "", "a", nil),
				insert.Artifact("inv1", "tr/t t/r", "aa", nil),
				insert.Artifact("inv2", "", "baa", nil),
				insert.Artifact("inv2", "tr/t t/r", "aaa", nil),
			)

			req.Predicate.ArtifactIdRegexp = "a+"

			actual := mustFetchNames(t, req)
			assert.Loosely(t, actual, should.Match([]string{
				"invocations/inv1/artifacts/a",
				"invocations/inv1/tests/t%20t/results/r/artifacts/aa",
				"invocations/inv2/tests/t%20t/results/r/artifacts/aaa",
			}))
		})

		t.Run(`ArtifactType filter works`, func(t *ftt.Test) {
			testutil.MustApply(ctx, t,
				insert.Artifact("inv1", "", "a", map[string]any{"ArtifactType": "COVERAGE_REPORT"}),
				insert.Artifact("inv1", "tr/t t/r", "aa", map[string]any{"ArtifactType": "COVERAGE_REPORT"}),
				insert.Artifact("inv2", "", "baa", map[string]any{"ArtifactType": "SCREENSHOT"}),
				insert.Artifact("inv2", "tr/t t/r", "aaa", map[string]any{"ArtifactType": "COVERAGE_REPORT"}),
			)

			req.Predicate.ArtifactTypeRegexp = "COVERAGE.+"

			actual := mustFetchNames(t, req)
			assert.Loosely(t, actual, should.Match([]string{
				"invocations/inv1/artifacts/a",
				"invocations/inv1/tests/t%20t/results/r/artifacts/aa",
				"invocations/inv2/tests/t%20t/results/r/artifacts/aaa",
			}))
		})

		t.Run(`Reads test result artifacts by invocation with included invocation`, func(t *ftt.Test) {
			testutil.MustApply(ctx, t,
				insert.Artifact("inv1", "", "a", nil),
				insert.Artifact("inv1", "tr/t t/r", "a", nil),
				insert.Artifact("inv2", "", "b", nil),
				insert.Artifact("inv2", "tr/t t/r", "b", nil),
			)
			actual := mustFetchNames(t, req)
			assert.Loosely(t, actual, should.Match([]string{
				"invocations/inv1/artifacts/a",
				"invocations/inv1/tests/t%20t/results/r/artifacts/a",
				"invocations/inv2/artifacts/b",
				"invocations/inv2/tests/t%20t/results/r/artifacts/b",
			}))
		})

		t.Run(`Reads test result artifacts by invocation without included invocation`, func(t *ftt.Test) {
			req.Invocations = []string{"invocations/inv2"}
			testutil.MustApply(ctx, t,
				insert.Artifact("inv2", "", "b", nil),
				insert.Artifact("inv2", "tr/t t/r", "b", nil),
			)
			actual := mustFetchNames(t, req)
			assert.Loosely(t, actual, should.Match([]string{
				"invocations/inv2/artifacts/b",
				"invocations/inv2/tests/t%20t/results/r/artifacts/b",
			}))
		})

		t.Run(`Reads test result artifacts by invocation with missing included invocation`, func(t *ftt.Test) {
			testutil.MustApply(ctx, t,
				// The invocation missinginv is missing in Invocations table.
				insert.Inclusion("inv1", "missinginv"),
				insert.Artifact("inv1", "", "a", nil),
				insert.Artifact("inv1", "tr/t t/r", "a", nil),
			)
			req.Invocations = []string{"invocations/inv1"}
			actual := mustFetchNames(t, req)
			assert.Loosely(t, actual, should.Match([]string{
				"invocations/inv1/artifacts/a",
				"invocations/inv1/tests/t%20t/results/r/artifacts/a",
			}))
		})

		t.Run(`Fetch URL`, func(t *ftt.Test) {
			testutil.MustApply(ctx, t,
				insert.Artifact("inv1", "", "a", nil),
			)
			actual, _ := mustFetch(t, req)
			assert.Loosely(t, actual, should.HaveLength(1))
			assert.Loosely(t, strings.HasPrefix(actual[0].FetchUrl, "https://signed-url.example.com/invocations/inv1/artifacts/a"), should.BeTrue)
		})

		t.Run(`Fetch URL with GcsURI`, func(t *ftt.Test) {
			testutil.MustApply(ctx, t,
				insert.Artifact("inv1", "", "a", map[string]any{"GcsURI": "gs://bucket1/file1.txt"}),
			)

			actual, _ := mustFetch(t, req)
			assert.Loosely(t, actual, should.HaveLength(1))
			assert.Loosely(t, actual[0].FetchUrl, should.Equal("https://fake-signed-url/bucket1/file1.txt?x-project=testproject"))
		})

		t.Run(`Fetch URL wtih GCSURI from multiple projects`, func(t *ftt.Test) {
			// This test makes sure the correct project-scoped service account is used for generating signed URL.
			testutil.MustApply(ctx, t,
				// Include inv3 into inv1.
				insert.Inclusion("inv1", "inv3"),
				insert.Artifact("inv1", "", "a", map[string]any{"GcsURI": "gs://bucket1/file1.txt"}),
				insert.Artifact("inv3", "", "a", map[string]any{"GcsURI": "gs://bucket2/file2.txt"}),
				insert.Artifact("inv2", "tr/test/resultid", "a", map[string]any{"GcsURI": "gs://bucket1/testfile2.txt"}),
			)

			actual, _ := mustFetch(t, req)
			assert.Loosely(t, actual, should.HaveLength(3))
			assert.Loosely(t, actual[0].FetchUrl, should.Equal("https://fake-signed-url/bucket2/file2.txt?x-project=testproject2"))
			assert.Loosely(t, actual[1].FetchUrl, should.Equal("https://fake-signed-url/bucket1/file1.txt?x-project=testproject"))
			assert.Loosely(t, actual[2].FetchUrl, should.Equal("https://fake-signed-url/bucket1/testfile2.txt?x-project=testproject"))
		})

		t.Run(`Fetch URL with RbeURI`, func(t *ftt.Test) {
			testutil.MustApply(ctx, t,
				insert.Artifact("inv1", "", "a", map[string]any{"RbeURI": "bytestream://remotebuildexecution.googleapis.com/projects/testproject/instances/default_instance/blobs/test_artifact/10"}),
			)

			actual, _ := mustFetch(t, req)
			assert.Loosely(t, actual, should.HaveLength(1))
			assert.Loosely(t, strings.HasPrefix(actual[0].FetchUrl, "https://signed-url.example.com/invocations/inv1/artifacts/a?token="), should.BeTrue)
		})

		t.Run(`Fetch URL wtih RbeURI from multiple projects`, func(t *ftt.Test) {
			testutil.MustApply(ctx, t,
				// Include inv3 into inv1.
				insert.Inclusion("inv1", "inv3"),
				insert.Artifact("inv1", "", "a", map[string]any{"RbeURI": "bytestream://remotebuildexecution.googleapis.com/projects/rbe-project-a/instances/default_instance1/blobs/test_artifact1/10"}),
				insert.Artifact("inv3", "", "a", map[string]any{"RbeURI": "bytestream://remotebuildexecution.googleapis.com/projects/rbe-project-b/instances/default_instance/blobs/test_artifact3/10"}),
				insert.Artifact("inv2", "tr/t t/r", "a", map[string]any{"RbeURI": "bytestream://remotebuildexecution.googleapis.com/projects/rbe-project-a/instances/default_instance/blobs/test_artifact2/10"}),
			)

			actual, _ := mustFetch(t, req)
			assert.Loosely(t, actual, should.HaveLength(3))

			// Check the artifact from inv1.
			u, err := url.Parse(actual[0].FetchUrl)
			assert.Loosely(t, err, should.BeNil)
			token := u.Query().Get("token")
			assert.Loosely(t, token, should.NotBeEmpty)
			embedded, err := artifactcontent.ValidateTokenForTesting(ctx, token, actual[0].Name)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, embedded["project"], should.Equal("testproject2"))

			// Check the artifact from inv2.
			u, err = url.Parse(actual[1].FetchUrl)
			assert.Loosely(t, err, should.BeNil)
			token = u.Query().Get("token")
			assert.Loosely(t, token, should.NotBeEmpty)
			embedded, err = artifactcontent.ValidateTokenForTesting(ctx, token, actual[1].Name)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, embedded["project"], should.Equal("testproject"))

			// Check the artifact from inv3.
			u, err = url.Parse(actual[2].FetchUrl)
			assert.Loosely(t, err, should.BeNil)
			token = u.Query().Get("token")
			assert.Loosely(t, token, should.NotBeEmpty)
			embedded, err = artifactcontent.ValidateTokenForTesting(ctx, token, actual[2].Name)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, embedded["project"], should.Equal("testproject"))
		})

		t.Run(`Root invocations`, func(t *ftt.Test) {
			// Insert a root invocation.

			// We need to insert the RootInvocation and WorkUnit for WorkUnitInclusion
			// to work.
			testutil.MustApply(ctx, t,
				insert.RootInvocationOnly(&rootinvocations.RootInvocationRow{
					RootInvocationID:  "inv1",
					Realm:             "testproject:testrealm",
					FinalizationState: pb.RootInvocation_ACTIVE,
				})...)
			testutil.MustApply(ctx, t,
				insert.RootInvocationOnly(&rootinvocations.RootInvocationRow{
					RootInvocationID:  "invx",
					Realm:             "secretproject:testrealm",
					FinalizationState: pb.RootInvocation_ACTIVE,
				})...)
			testutil.MustApply(ctx, t,
				insert.WorkUnit(&workunits.WorkUnitRow{
					ID: workunits.ID{
						RootInvocationID: "inv1",
						WorkUnitID:       "wu1",
					},
					FinalizationState: pb.WorkUnit_ACTIVE,
					Realm:             "testproject:testrealm",
				})...)

			wuID := invocations.ID("workunit:inv1:wu1")
			testutil.MustApply(ctx, t,
				insert.Artifact(wuID, "", "wu_artifact", nil),
				insert.Artifact(wuID, "tr/t t/r", "tr_artifact", nil),
			)

			// This option is not supported for root invocations.
			req.Predicate.TestResultPredicate = nil

			t.Run(`Permission denied`, func(t *ftt.Test) {
				req.Invocations = nil
				req.Parent = "rootInvocations/invx"
				_, err := srv.QueryArtifacts(ctx, req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
				assert.Loosely(t, err, should.ErrLike(`caller does not have permission resultdb.artifacts.list (or resultdb.artifacts.listLimited) in realm of root invocation "rootInvocations/invx" (project "secretproject")`))
			})

			t.Run(`Limited permission`, func(t *ftt.Test) {
				testutil.MustApply(ctx, t,
					insert.WorkUnit(&workunits.WorkUnitRow{
						ID: workunits.ID{
							RootInvocationID: "inv1",
							WorkUnitID:       "wu_allowed",
						},
						ParentWorkUnitID:  spanner.NullString{StringVal: "wu1", Valid: true},
						FinalizationState: pb.WorkUnit_ACTIVE,
						Realm:             "testproject2:allowedrealm",
					})...)
				testutil.MustApply(ctx, t,
					insert.WorkUnit(&workunits.WorkUnitRow{
						ID: workunits.ID{
							RootInvocationID: "inv1",
							WorkUnitID:       "wu_allowed2",
						},
						ParentWorkUnitID:  spanner.NullString{StringVal: "wu1", Valid: true},
						FinalizationState: pb.WorkUnit_ACTIVE,
						Realm:             "testproject2:allowedrealm",
					})...)
				testutil.MustApply(ctx, t,
					insert.WorkUnit(&workunits.WorkUnitRow{
						ID: workunits.ID{
							RootInvocationID: "inv1",
							WorkUnitID:       "wu_denied",
						},
						ParentWorkUnitID:  spanner.NullString{StringVal: "wu1", Valid: true},
						FinalizationState: pb.WorkUnit_ACTIVE,
						Realm:             "testproject:deniedrealm",
					})...)
				testutil.MustApply(ctx, t,
					insert.Artifact(invocations.ID("workunit:inv1:wu_allowed"), "", "allowed_wu_art", map[string]any{"GcsURI": "gs://bucket2/allowed.txt"}),
					insert.Artifact(invocations.ID("workunit:inv1:wu_allowed"), "tr/t t/r", "allowed_tr_art", nil),
					insert.Artifact(invocations.ID("workunit:inv1:wu_allowed2"), "", "allowed_wu_art2", nil),
					insert.Artifact(invocations.ID("workunit:inv1:wu_denied"), "", "denied_wu_art", nil),
					insert.Artifact(invocations.ID("workunit:inv1:wu_denied"), "tr/t t/r", "denied_tr_art", nil),
				)

				req.Invocations = nil
				req.Parent = "rootInvocations/inv1"

				t.Run(`without PermGetArtifact on any work unit returns empty`, func(t *ftt.Test) {
					ctxLimited := auth.WithState(ctx, &authtest.FakeState{
						Identity: "user:someone@example.com",
						IdentityPermissions: []authtest.RealmPermission{
							{Realm: "testproject:testrealm", Permission: rdbperms.PermListLimitedArtifacts},
						},
					})
					ctxLimited = context.WithValue(ctxLimited, &gsutil.MockedGSClientKey, &gsutil.MockClient{})
					res, err := srv.QueryArtifacts(ctxLimited, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, res.Artifacts, should.BeEmpty)
					assert.Loosely(t, res.NextPageToken, should.BeEmpty)
				})

				t.Run(`with PermGetArtifact on child work unit realm only without root listLimited is denied`, func(t *ftt.Test) {
					ctxChildOnly := auth.WithState(ctx, &authtest.FakeState{
						Identity: "user:someone@example.com",
						IdentityPermissions: []authtest.RealmPermission{
							{Realm: "testproject2:allowedrealm", Permission: rdbperms.PermGetArtifact},
						},
					})
					_, err := srv.QueryArtifacts(ctxChildOnly, req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
					assert.Loosely(t, err, should.ErrLike(`caller does not have permission resultdb.artifacts.list (or resultdb.artifacts.listLimited) in realm of root invocation "rootInvocations/inv1" (project "testproject")`))
				})

				t.Run(`with PermListLimitedArtifacts on root and PermGetArtifact on subset of work units`, func(t *ftt.Test) {
					ctxLimited := auth.WithState(ctx, &authtest.FakeState{
						Identity: "user:someone@example.com",
						IdentityPermissions: []authtest.RealmPermission{
							{Realm: "testproject:testrealm", Permission: rdbperms.PermListLimitedArtifacts},
							{Realm: "testproject2:allowedrealm", Permission: rdbperms.PermGetArtifact},
						},
					})
					ctxLimited = context.WithValue(ctxLimited, &gsutil.MockedGSClientKey, &gsutil.MockClient{})

					t.Run(`returns only artifacts from upgraded work units`, func(t *ftt.Test) {
						res, err := srv.QueryArtifacts(ctxLimited, req)
						assert.Loosely(t, err, should.BeNil)
						assert.Loosely(t, res.NextPageToken, should.BeEmpty)

						names := make([]string, len(res.Artifacts))
						var gcsFetchURL string
						for i, a := range res.Artifacts {
							names[i] = a.Name
							if a.Name == "rootInvocations/inv1/workUnits/wu_allowed/artifacts/allowed_wu_art" {
								gcsFetchURL = a.FetchUrl
							}
						}
						slices.Sort(names)
						assert.Loosely(t, names, should.Match([]string{
							"rootInvocations/inv1/workUnits/wu_allowed/artifacts/allowed_wu_art",
							"rootInvocations/inv1/workUnits/wu_allowed/tests/t%20t/results/r/artifacts/allowed_tr_art",
							"rootInvocations/inv1/workUnits/wu_allowed2/artifacts/allowed_wu_art2",
						}))
						assert.Loosely(t, gcsFetchURL, should.Equal("https://fake-signed-url/bucket2/allowed.txt?x-project=testproject2"))
					})

					t.Run(`respects ArtifactKind=WORK_UNIT`, func(t *ftt.Test) {
						req.Predicate.ArtifactKind = pb.ArtifactPredicate_WORK_UNIT
						res, err := srv.QueryArtifacts(ctxLimited, req)
						assert.Loosely(t, err, should.BeNil)
						names := make([]string, len(res.Artifacts))
						for i, a := range res.Artifacts {
							names[i] = a.Name
						}
						slices.Sort(names)
						assert.Loosely(t, names, should.Match([]string{
							"rootInvocations/inv1/workUnits/wu_allowed/artifacts/allowed_wu_art",
							"rootInvocations/inv1/workUnits/wu_allowed2/artifacts/allowed_wu_art2",
						}))
					})

					t.Run(`paginates only upgraded work unit artifacts`, func(t *ftt.Test) {
						req.PageSize = 1
						var allNames []string
						for {
							res, err := srv.QueryArtifacts(ctxLimited, req)
							assert.Loosely(t, err, should.BeNil)
							for _, a := range res.Artifacts {
								allNames = append(allNames, a.Name)
							}
							if res.NextPageToken == "" {
								break
							}
							req.PageToken = res.NextPageToken
						}
						slices.Sort(allNames)
						assert.Loosely(t, allNames, should.Match([]string{
							"rootInvocations/inv1/workUnits/wu_allowed/artifacts/allowed_wu_art",
							"rootInvocations/inv1/workUnits/wu_allowed/tests/t%20t/results/r/artifacts/allowed_tr_art",
							"rootInvocations/inv1/workUnits/wu_allowed2/artifacts/allowed_wu_art2",
						}))
					})
				})
			})

			t.Run(`Limited permission upgraded to full access with WorkUnits filter`, func(t *ftt.Test) {
				req.Invocations = nil
				req.Parent = "rootInvocations/inv1"
				req.Predicate.WorkUnits = []string{"rootInvocations/inv1/workUnits/wu1"}

				t.Run(`denied without PermGetArtifact on work unit`, func(t *ftt.Test) {
					ctxLimited := auth.WithState(ctx, &authtest.FakeState{
						Identity: "user:someone@example.com",
						IdentityPermissions: []authtest.RealmPermission{
							{Realm: "testproject:testrealm", Permission: rdbperms.PermListLimitedArtifacts},
						},
					})
					_, err := srv.QueryArtifacts(ctxLimited, req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
					assert.Loosely(t, err, should.ErrLike(`caller does not have permission resultdb.artifacts.get in realm "testproject:testrealm" of work unit "rootInvocations/inv1/workUnits/wu1" (trying to upgrade limited access to full access)`))
				})

				t.Run(`allowed with PermGetArtifact on work unit`, func(t *ftt.Test) {
					ctxUpgraded := auth.WithState(ctx, &authtest.FakeState{
						Identity: "user:someone@example.com",
						IdentityPermissions: []authtest.RealmPermission{
							{Realm: "testproject:testrealm", Permission: rdbperms.PermListLimitedArtifacts},
							{Realm: "testproject:testrealm", Permission: rdbperms.PermGetArtifact},
						},
					})
					ctxUpgraded = context.WithValue(ctxUpgraded, &gsutil.MockedGSClientKey, &gsutil.MockClient{})
					res, err := srv.QueryArtifacts(ctxUpgraded, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, res.Artifacts, should.HaveLength(2))
				})
			})

			t.Run(`Root invocation not found`, func(t *ftt.Test) {
				req.Invocations = nil
				req.Parent = "rootInvocations/not-found"
				_, err := srv.QueryArtifacts(ctx, req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.NotFound))
				assert.Loosely(t, err, should.ErrLike(`"rootInvocations/not-found" not found`))
			})

			t.Run(`Invalid root invocation parent`, func(t *ftt.Test) {
				req.Invocations = nil
				req.Parent = "invalid-name"
				_, err := srv.QueryArtifacts(ctx, req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
				assert.Loosely(t, err, should.ErrLike(`parent: does not match pattern`))
			})

			t.Run(`Query by Parent (Root Invocation)`, func(t *ftt.Test) {
				req.Invocations = nil
				req.Parent = "rootInvocations/inv1"
				actual := mustFetchNames(t, req)
				assert.Loosely(t, actual, should.Match([]string{
					"rootInvocations/inv1/workUnits/wu1/artifacts/wu_artifact",
					"rootInvocations/inv1/workUnits/wu1/tests/t%20t/results/r/artifacts/tr_artifact",
				}))
			})

			t.Run(`Query by Parent with WorkUnits filter`, func(t *ftt.Test) {
				// Create a child work unit.
				childWuID := invocations.ID("workunit:inv1:wu2")
				wuIDParsed := workunits.MustParseLegacyInvocationID(wuID)
				testutil.MustApply(ctx, t,
					insert.Invocation(childWuID, pb.Invocation_ACTIVE, map[string]any{"Realm": "testproject:testrealm"}),
					insert.Artifact(childWuID, "", "child_artifact", nil),
				)
				testutil.MustApply(ctx, t, insert.WorkUnitInclusion(wuIDParsed, childWuID)...)

				req.Invocations = nil
				req.Parent = "rootInvocations/inv1"
				req.Predicate.WorkUnits = []string{"rootInvocations/inv1/workUnits/wu1"}

				// Should only return artifacts from wu1.
				// Recursion is disabled when WorkUnits is specified.
				actual := mustFetchNames(t, req)
				assert.Loosely(t, actual, should.Match([]string{
					"rootInvocations/inv1/workUnits/wu1/artifacts/wu_artifact",
					"rootInvocations/inv1/workUnits/wu1/tests/t%20t/results/r/artifacts/tr_artifact",
				}))
			})

			t.Run(`Query by Parent with ArtifactKind=WORK_UNIT`, func(t *ftt.Test) {
				req.Invocations = nil
				req.Parent = "rootInvocations/inv1"
				req.Predicate.ArtifactKind = pb.ArtifactPredicate_WORK_UNIT

				// Should return only work unit artifacts (invocation-level).
				// Should exclude test result artifacts.
				actual := mustFetchNames(t, req)
				assert.Loosely(t, actual, should.Match([]string{
					"rootInvocations/inv1/workUnits/wu1/artifacts/wu_artifact",
				}))
			})

			t.Run(`Invalid Work Unit Parent`, func(t *ftt.Test) {
				req.Invocations = nil
				req.Parent = "rootInvocations/inv1"
				// wu3 belongs to inv2, not inv1.
				req.Predicate.WorkUnits = []string{"rootInvocations/inv2/workUnits/wu3"}

				ctx = context.WithValue(ctx, &gsutil.MockedGSClientKey, &gsutil.MockClient{})
				_, err := srv.QueryArtifacts(ctx, req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
				assert.Loosely(t, err, should.ErrLike("is not in parent root invocation"))
			})
			t.Run(`Pagination with Work Unit artifacts`, func(t *ftt.Test) {
				// Insert 2 work unit artifacts.
				wuID := invocations.ID("workunit:inv1:wu1")
				testutil.MustApply(ctx, t,
					insert.Artifact(wuID, "", "a1", nil),
					insert.Artifact(wuID, "", "a2", nil),
				)

				req.Invocations = nil
				req.Parent = "rootInvocations/inv1"
				req.Predicate.WorkUnits = []string{"rootInvocations/inv1/workUnits/wu1"}
				req.PageSize = 1

				// This should not panic.
				_, token := mustFetch(t, req)
				assert.Loosely(t, token, should.NotBeEmpty)

				// Fetch the second page.
				req.PageToken = token
				actual, _ := mustFetch(t, req)
				assert.Loosely(t, actual, should.HaveLength(1))
				assert.Loosely(t, actual[0].Name, should.Equal("rootInvocations/inv1/workUnits/wu1/artifacts/a2"))
			})
		})
	})
}
