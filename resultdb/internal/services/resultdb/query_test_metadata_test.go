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

package resultdb

import (
	"encoding/hex"
	"sort"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"

	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"

	"go.chromium.org/luci/resultdb/internal/pagination"
	"go.chromium.org/luci/resultdb/internal/testmetadata"
	"go.chromium.org/luci/resultdb/internal/testutil"
	"go.chromium.org/luci/resultdb/internal/testutil/insert"
	"go.chromium.org/luci/resultdb/pbutil"
	pb "go.chromium.org/luci/resultdb/proto/v1"
	"go.chromium.org/luci/resultdb/rdbperms"
)

func TestQueryTestMetadata(t *testing.T) {
	ftt.Run(`QueryTestMetadata`, t, func(t *ftt.Test) {
		ctx := auth.WithState(testutil.SpannerTestContext(t), &authtest.FakeState{
			Identity: "user:someone@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{Realm: "testproject:testrealm1", Permission: rdbperms.PermListTestMetadata},
				{Realm: "testproject:testrealm2", Permission: rdbperms.PermListTestMetadata},
			},
		})
		req := &pb.QueryTestMetadataRequest{
			Project:   "testproject",
			PageSize:  0, // Use default max page size.
			PageToken: "",
		}
		expectedT1Rows := []*testmetadata.TestMetadataRow{
			insert.MakeTestMetadataRow("testproject", "test1", "testrealm1", []byte("hash1")),
			insert.MakeTestMetadataRow("testproject", "test1", "testrealm2", []byte("hash2")),
		}
		expectedT2Rows := []*testmetadata.TestMetadataRow{
			insert.MakeTestMetadataRow("testproject", "test2", "testrealm1", []byte("hash1")),
		}
		otherRows := []*testmetadata.TestMetadataRow{
			insert.MakeTestMetadataRow("testproject", "test1", "testrealm2", []byte("hash1")),      // Duplicated row with allowed realm.
			insert.MakeTestMetadataRow("testprojectother", "test1", "testrealm1", []byte("hash1")), // Different project.
			insert.MakeTestMetadataRow("testprojectother", "test1", "testrealm3", []byte("hash3")), // Realm with no permission.
		}
		testutil.MustApply(ctx, t, insert.TestMetadataRows(append(expectedT1Rows, expectedT2Rows...))...)
		testutil.MustApply(ctx, t, insert.TestMetadataRows(otherRows)...)

		srv := newTestResultDBService()

		t.Run(`Permission denied`, func(t *ftt.Test) {
			res, err := srv.QueryTestMetadata(ctx, &pb.QueryTestMetadataRequest{Project: "x"})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.Loosely(t, err, should.ErrLike("caller does not have permission resultdb.testMetadata.list in any realm in project \"x\""))
			assert.Loosely(t, res, should.BeNil)

			// Auth check runs before predicate validation even when sub_realms is
			// specified (valid or invalid).
			res, err = srv.QueryTestMetadata(ctx, &pb.QueryTestMetadataRequest{
				Project: "x",
				Predicate: &pb.TestMetadataPredicate{
					SubRealms: []string{"x:invalid"},
				},
			})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.Loosely(t, res, should.BeNil)
		})

		t.Run(`Invalid request`, func(t *ftt.Test) {
			request := &pb.QueryTestMetadataRequest{
				Project: "testproject",
				Predicate: &pb.TestMetadataPredicate{
					TestIds: []string{"test"},
				},
			}
			t.Run("Invalid project name", func(t *ftt.Test) {
				request.Project = "testproject:testrealm1"
				res, err := srv.QueryTestMetadata(ctx, request)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
				assert.Loosely(t, err, should.ErrLike(`project: does not match pattern "^[a-z0-9\\-]{1,40}$"`))
				assert.Loosely(t, res, should.BeNil)
			})

			t.Run("Invalid page size", func(t *ftt.Test) {
				request.PageSize = -1
				res, err := srv.QueryTestMetadata(ctx, request)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
				assert.Loosely(t, err, should.ErrLike(`page_size`))
				assert.Loosely(t, res, should.BeNil)
			})

			t.Run("Predicate", func(t *ftt.Test) {
				t.Run("Invalid test ID", func(t *ftt.Test) {
					request.Predicate.TestIds = []string{strings.Repeat("a", 7001)}
					_, err := srv.QueryTestMetadata(ctx, request)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
					assert.Loosely(t, err, should.ErrLike(`predicate: test_ids[0]: longer than 7000 bytes`))
				})
				t.Run("Invalid previous test ID", func(t *ftt.Test) {
					request.Predicate.PreviousTestIds = []string{strings.Repeat("a", 7001)}
					_, err := srv.QueryTestMetadata(ctx, request)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
					assert.Loosely(t, err, should.ErrLike(`predicate: previous_test_ids[0]: longer than 7000 bytes`))
				})
				t.Run("Both test ID and previous test ID", func(t *ftt.Test) {
					request.Predicate.TestIds = []string{"test"}
					request.Predicate.PreviousTestIds = []string{"previous_test"}
					_, err := srv.QueryTestMetadata(ctx, request)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
					assert.Loosely(t, err, should.ErrLike(`predicate: either test_ids or previous_test_ids may be specified; not both`))
				})
				t.Run("Invalid sub_realms", func(t *ftt.Test) {
					request.Predicate.SubRealms = []string{"testproject:testrealm1"}
					_, err := srv.QueryTestMetadata(ctx, request)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
					assert.Loosely(t, err, should.ErrLike(`predicate: sub_realms[0]: bad project-scoped realm name`))
				})
			})
		})

		t.Run(`Valid request`, func(t *ftt.Test) {
			t.Run(`No predicate`, func(t *ftt.Test) {
				req.Predicate = nil
				res, err := srv.QueryTestMetadata(ctx, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, res.NextPageToken, should.BeEmpty)
				expected := toTestMetadataDetails(append(expectedT1Rows, expectedT2Rows...))
				sortMetadata(expected)
				assert.Loosely(t, res.TestMetadata, should.Match(expected))
			})

			t.Run(`Filter on test ID`, func(t *ftt.Test) {
				req.Predicate = &pb.TestMetadataPredicate{
					TestIds: []string{"test1"},
				}
				t.Run(`Baseline`, func(t *ftt.Test) {
					res, err := srv.QueryTestMetadata(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, res.NextPageToken, should.BeEmpty)
					assert.Loosely(t, res.TestMetadata, should.Match(toTestMetadataDetails(expectedT1Rows)))
				})
				t.Run(`Try next page`, func(t *ftt.Test) {
					req.PageToken = pagination.Token("test1", hex.EncodeToString([]byte("hash1")))
					res, err := srv.QueryTestMetadata(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, res.NextPageToken, should.BeEmpty)
					assert.Loosely(t, res.TestMetadata, should.Match(toTestMetadataDetails(expectedT1Rows[1:])))
				})
			})
			t.Run(`Filter previous test ID`, func(t *ftt.Test) {
				req.Predicate = &pb.TestMetadataPredicate{
					PreviousTestIds: []string{"previous_id_for_test1"},
				}
				t.Run(`Baseline`, func(t *ftt.Test) {
					res, err := srv.QueryTestMetadata(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, res.NextPageToken, should.BeEmpty)
					assert.Loosely(t, res.TestMetadata, should.Match(toTestMetadataDetails(expectedT1Rows)))
				})
				t.Run(`Try next page`, func(t *ftt.Test) {
					req.PageToken = pagination.Token("test1", hex.EncodeToString([]byte("hash1")))
					res, err := srv.QueryTestMetadata(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, res.NextPageToken, should.BeEmpty)
					assert.Loosely(t, res.TestMetadata, should.Match(toTestMetadataDetails(expectedT1Rows[1:])))
				})
			})
			t.Run(`Filter on sub_realms`, func(t *ftt.Test) {
				// Seed a test with distinct metadata in testrealm1 vs testrealm2 at the
				// same RefHash so we verify sub_realms overrides MIN(SubRealm) tie-breaking.
				rowRealm1 := insert.MakeTestMetadataRow("testproject", "test_tiebreak", "testrealm1", []byte("hash1"))
				rowRealm1.TestMetadata.PreviousTestId = "from_realm1"
				rowRealm2 := insert.MakeTestMetadataRow("testproject", "test_tiebreak", "testrealm2", []byte("hash1"))
				rowRealm2.TestMetadata.PreviousTestId = "from_realm2"
				rowRealm3 := insert.MakeTestMetadataRow("testproject", "test_tiebreak", "testrealm3", []byte("hash3"))
				rowRealm3.TestMetadata.PreviousTestId = "from_realm3"
				testutil.MustApply(ctx, t, insert.TestMetadataRows([]*testmetadata.TestMetadataRow{rowRealm1, rowRealm2, rowRealm3})...)

				t.Run(`Unfiltered returns lexicographically smallest sub-realm`, func(t *ftt.Test) {
					req.Predicate = &pb.TestMetadataPredicate{
						TestIds: []string{"test_tiebreak"},
					}
					res, err := srv.QueryTestMetadata(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, res.NextPageToken, should.BeEmpty)
					assert.Loosely(t, res.TestMetadata, should.Match(toTestMetadataDetails([]*testmetadata.TestMetadataRow{rowRealm1})))
				})
				t.Run(`Restricts to higher sub-realm on same RefHash`, func(t *ftt.Test) {
					req.Predicate = &pb.TestMetadataPredicate{
						TestIds:   []string{"test_tiebreak"},
						SubRealms: []string{"testrealm2"},
					}
					res, err := srv.QueryTestMetadata(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, res.NextPageToken, should.BeEmpty)
					assert.Loosely(t, res.TestMetadata, should.Match(toTestMetadataDetails([]*testmetadata.TestMetadataRow{rowRealm2})))
				})
				t.Run(`Intersects with authorized sub-realms and deduplicates`, func(t *ftt.Test) {
					req.Predicate = &pb.TestMetadataPredicate{
						TestIds:   []string{"test_tiebreak"},
						SubRealms: []string{"testrealm2", "testrealm2", "testrealm3"},
					}
					res, err := srv.QueryTestMetadata(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, res.NextPageToken, should.BeEmpty)
					assert.Loosely(t, res.TestMetadata, should.Match(toTestMetadataDetails([]*testmetadata.TestMetadataRow{rowRealm2})))
				})
				t.Run(`Empty response when caller lacks permission in all requested sub-realms`, func(t *ftt.Test) {
					req.Predicate = &pb.TestMetadataPredicate{
						TestIds:   []string{"test_tiebreak"},
						SubRealms: []string{"testrealm3"},
					}
					res, err := srv.QueryTestMetadata(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, res.NextPageToken, should.BeEmpty)
					assert.Loosely(t, res.TestMetadata, should.BeEmpty)
				})
				t.Run(`Malformed page_token rejected even when sub_realms intersection is empty`, func(t *ftt.Test) {
					req.Predicate = &pb.TestMetadataPredicate{
						TestIds:   []string{"test_tiebreak"},
						SubRealms: []string{"testrealm3"},
					}
					req.PageToken = "%%%"
					_, err := srv.QueryTestMetadata(ctx, req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
					assert.Loosely(t, err, should.ErrLike("invalid page_token"))
				})
				t.Run(`Combines with previous_test_ids`, func(t *ftt.Test) {
					req.Predicate = &pb.TestMetadataPredicate{
						PreviousTestIds: []string{"from_realm2"},
						SubRealms:       []string{"testrealm2"},
					}
					res, err := srv.QueryTestMetadata(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, res.NextPageToken, should.BeEmpty)
					assert.Loosely(t, res.TestMetadata, should.Match(toTestMetadataDetails([]*testmetadata.TestMetadataRow{rowRealm2})))
				})
				t.Run(`Paginates across multiple rows without test_ids filter`, func(t *ftt.Test) {
					req.Predicate = &pb.TestMetadataPredicate{
						SubRealms: []string{"testrealm2"},
					}
					req.PageSize = 1
					var got []*pb.TestMetadataDetail
					for {
						res, err := srv.QueryTestMetadata(ctx, req)
						assert.Loosely(t, err, should.BeNil)
						got = append(got, res.TestMetadata...)
						if res.NextPageToken == "" {
							break
						}
						req.PageToken = res.NextPageToken
					}
					expected := toTestMetadataDetails([]*testmetadata.TestMetadataRow{
						otherRows[0],      // test1, hash1, testrealm2
						expectedT1Rows[1], // test1, hash2, testrealm2
						rowRealm2,         // test_tiebreak, hash1, testrealm2
					})
					sortMetadata(expected)
					assert.Loosely(t, got, should.Match(expected))
				})
			})
		})
	})
}

func toTestMetadataDetails(rows []*testmetadata.TestMetadataRow) (tmds []*pb.TestMetadataDetail) {
	for _, row := range rows {
		tmds = append(tmds, &pb.TestMetadataDetail{
			Name:         pbutil.TestMetadataName(row.Project, row.TestID, row.RefHash),
			Project:      row.Project,
			TestId:       row.TestID,
			RefHash:      hex.EncodeToString(row.RefHash),
			SourceRef:    row.SourceRef,
			TestMetadata: row.TestMetadata,
			SubRealm:     row.SubRealm,
		})
	}
	return tmds
}

func sortMetadata(tmd []*pb.TestMetadataDetail) {
	combineKey := func(tmd *pb.TestMetadataDetail) string {
		return tmd.Project + "\n" + tmd.TestId + "\n" + tmd.RefHash
	}
	sort.Slice(tmd, func(i, j int) bool {
		return combineKey(tmd[i]) < combineKey(tmd[j])
	})
}
