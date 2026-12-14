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

package testhistory

import (
	"context"
	"encoding/hex"
	"testing"
	"time"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	rdbpbutil "go.chromium.org/luci/resultdb/pbutil"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"
	"go.chromium.org/luci/resultdb/rdbperms"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/span"

	"go.chromium.org/luci/analysis/internal/resultdb"
	"go.chromium.org/luci/analysis/internal/testrealms"
	"go.chromium.org/luci/analysis/internal/testresults"
	"go.chromium.org/luci/analysis/internal/testutil"
	"go.chromium.org/luci/analysis/pbutil"
	pb "go.chromium.org/luci/analysis/proto/v1"
)

func TestSelectTestMetadata(t *testing.T) {
	t.Parallel()

	ftt.Run("selectTestMetadata", t, func(t *ftt.Test) {
		mainHash := rdbpbutil.SourceRefHash(mainSourceRef)
		mainHashHex := hex.EncodeToString(mainHash)
		otherHash := rdbpbutil.SourceRefHash(otherSourceRef)
		otherHashHex := hex.EncodeToString(otherHash)

		t.Run("returns nil on empty slice", func(t *ftt.Test) {
			assert.Loosely(t, selectTestMetadata(nil), should.BeNil)
		})

		t.Run("prefers refs/heads/main over non-main branch", func(t *ftt.Test) {
			md := []*rdbpb.TestMetadataDetail{
				{
					RefHash:      otherHashHex,
					SourceRef:    otherSourceRef,
					TestMetadata: &rdbpb.TestMetadata{PreviousTestId: "from_other"},
				},
				{
					RefHash:      mainHashHex,
					SourceRef:    mainSourceRef,
					TestMetadata: &rdbpb.TestMetadata{PreviousTestId: "from_main"},
				},
			}
			got := selectTestMetadata(md)
			assert.Loosely(t, got.TestMetadata.GetPreviousTestId(), should.Equal("from_main"))
		})

		t.Run("falls back to first entry when refs/heads/main is absent", func(t *ftt.Test) {
			md := []*rdbpb.TestMetadataDetail{
				{
					RefHash:      otherHashHex,
					SourceRef:    otherSourceRef,
					TestMetadata: &rdbpb.TestMetadata{PreviousTestId: "from_other"},
				},
			}
			got := selectTestMetadata(md)
			assert.Loosely(t, got.TestMetadata.GetPreviousTestId(), should.Equal("from_other"))
		})

		t.Run("metadataRefHashBytes validates hex length and falls back to SourceRef", func(t *ftt.Test) {
			_, ok := metadataRefHashBytes(&rdbpb.TestMetadataDetail{RefHash: "not-hex!", SourceRef: mainSourceRef})
			assert.Loosely(t, ok, should.BeFalse)

			_, ok = metadataRefHashBytes(&rdbpb.TestMetadataDetail{RefHash: "0102", SourceRef: mainSourceRef})
			assert.Loosely(t, ok, should.BeFalse)

			_, ok = metadataRefHashBytes(&rdbpb.TestMetadataDetail{})
			assert.Loosely(t, ok, should.BeFalse)

			_, ok = metadataRefHashBytes(&rdbpb.TestMetadataDetail{SourceRef: &rdbpb.SourceRef{}})
			assert.Loosely(t, ok, should.BeFalse)

			got, ok := metadataRefHashBytes(&rdbpb.TestMetadataDetail{SourceRef: otherSourceRef})
			assert.Loosely(t, ok, should.BeTrue)
			assert.Loosely(t, got, should.Match(otherHash))
		})
	})
}

func TestFollowTestIDRenamingVerification(t *testing.T) {
	ftt.Run("FollowTestIdRenaming source verification", t, func(t *ftt.Test) {
		ctx := testutil.IntegrationTestContext(t)
		now := referenceTime.Add(20 * time.Minute)
		ctx, _ = testclock.UseTime(ctx, now)

		// "alpha" sorts lexicographically before "postsubmit" so any metadata row
		// in "alpha" wins ResultDB's MIN(SubRealm) tie-breaker on the same RefHash.
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: "user:someone@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{Realm: "project:alpha", Permission: rdbperms.PermListTestResults},
				{Realm: "project:alpha", Permission: rdbperms.PermListTestExonerations},
				{Realm: "project:postsubmit", Permission: rdbperms.PermListTestResults},
				{Realm: "project:postsubmit", Permission: rdbperms.PermListTestExonerations},
			},
		})

		unverifiedRef := &rdbpb.SourceRef{
			System: &rdbpb.SourceRef_Gitiles{
				Gitiles: &rdbpb.GitilesRef{
					Host:    "chromium.googlesource.com",
					Project: "chromium/src",
					Ref:     "refs/heads/unverified-branch",
				},
			},
		}
		mainHash := rdbpbutil.SourceRefHash(mainSourceRef)
		unverifiedHash := rdbpbutil.SourceRefHash(unverifiedRef)
		// Explicit lower-sorting 8-byte ref hash so it appears first in
		// ResultDB's ORDER BY TestId, RefHash response.
		lowUnverifiedHash := []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x01}

		insertTVRAndTV := func(testID, subRealm, invID string, variant *pb.Variant, partitionTime time.Time, srcs testresults.Sources) {
			_, err := span.ReadWriteTransaction(ctx, func(ctx context.Context) error {
				span.BufferWrite(ctx, (&testresults.TestVariantRealm{
					Project:     "project",
					TestID:      testID,
					SubRealm:    subRealm,
					Variant:     variant,
					VariantHash: pbutil.VariantHash(variant),
				}).SaveUnverified())

				base := testresults.NewTestResult().
					WithProject("project").
					WithTestID(testID).
					WithVariantHash(pbutil.VariantHash(variant)).
					WithPartitionTime(partitionTime).
					WithIngestedInvocationID(invID).
					WithSubRealm(subRealm).
					WithStatus(pb.TestResultStatus_PASS).
					WithStatusV2(pb.TestResult_PASSED).
					WithoutRunDuration().
					WithSources(srcs).
					Build()
				for _, tr := range testresults.NewTestVerdict().
					WithBaseTestResult(base).
					WithStatus(pb.TestVerdict_PASSED).
					WithPassedAvgDuration(nil).
					Build() {
					span.BufferWrite(ctx, tr.SaveUnverified())
				}
				return nil
			})
			assert.NoErr(t, err)
		}

		// Clean submitted verdicts for two unrelated / previous test IDs.
		insertTVRAndTV("unrelated_test", "postsubmit", "inv-unrelated", var2, referenceTime.Add(-2*day), testresults.Sources{
			RefHash:  mainHash,
			Position: 90,
		})
		insertTVRAndTV("legit_prev_test", "postsubmit", "inv-legit-prev", var3, referenceTime.Add(-3*day), testresults.Sources{
			RefHash:  mainHash,
			Position: 80,
		})

		// Current test has:
		// 1. Clean submitted results on mainHash in "postsubmit".
		// 2. Unsubmitted CL-tagged result on mainHash in "alpha".
		// 3. Dirty (IsDirty=true, empty changelists) result on mainHash in "alpha".
		// 4. Unsubmitted CL-tagged and dirty results on unverifiedHash / lowUnverifiedHash in "alpha".
		insertTVRAndTV("current_test", "postsubmit", "inv-clean-main", var1, referenceTime.Add(-1*day), testresults.Sources{
			RefHash:  mainHash,
			Position: 100,
		})
		insertTVRAndTV("current_test", "alpha", "inv-cl-main", var1, referenceTime.Add(-1*day), testresults.Sources{
			RefHash:  mainHash,
			Position: 100,
			Changelists: []testresults.Changelist{
				{
					Host:      "mygerrit-review.googlesource.com",
					Change:    12345,
					Patchset:  1,
					OwnerKind: pb.ChangelistOwnerKind_HUMAN,
				},
			},
		})
		insertTVRAndTV("current_test", "alpha", "inv-dirty-main", var1, referenceTime.Add(-1*day), testresults.Sources{
			RefHash:  mainHash,
			Position: 100,
			IsDirty:  true,
		})
		insertTVRAndTV("current_test", "alpha", "inv-dirty-low", var1, referenceTime.Add(-1*day), testresults.Sources{
			RefHash:  lowUnverifiedHash,
			Position: 100,
			IsDirty:  true,
		})
		insertTVRAndTV("current_test", "alpha", "inv-cl-unverified", var1, referenceTime.Add(-1*day), testresults.Sources{
			RefHash:  unverifiedHash,
			Position: 100,
			Changelists: []testresults.Changelist{
				{
					Host:      "mygerrit-review.googlesource.com",
					Change:    99999,
					Patchset:  2,
					OwnerKind: pb.ChangelistOwnerKind_HUMAN,
				},
			},
		})

		searchClient := &testrealms.FakeClient{}
		server := NewTestHistoryServer(searchClient)

		t.Run("fails closed on unverified ref hash sorting first across Query, QueryStats, and QueryVariants", func(t *ftt.Test) {
			fakeRDBClient := &resultdb.FakeClient{
				TestMetadataBySubRealm: map[string][]*rdbpb.TestMetadataDetail{
					"postsubmit": {
						{
							Project:   "project",
							TestId:    "current_test",
							RefHash:   hex.EncodeToString(lowUnverifiedHash),
							SourceRef: unverifiedRef,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "unrelated_test",
							},
						},
					},
				},
			}
			ctx := resultdb.UseClientForTesting(ctx, fakeRDBClient)

			// Query must not return verdicts from unrelated_test.
			qRes, err := server.Query(ctx, &pb.QueryTestHistoryRequest{
				Project:              "project",
				TestId:               "current_test",
				Predicate:            &pb.TestVerdictPredicate{SubRealm: "postsubmit"},
				FollowTestIdRenaming: true,
			})
			assert.NoErr(t, err)
			assert.Loosely(t, qRes.Verdicts, should.HaveLength(1))
			assert.Loosely(t, qRes.Verdicts[0].TestId, should.Equal("current_test"))
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls, should.HaveLength(1))

			// QueryStats must not include unrelated_test's variant/date group.
			fakeRDBClient.QueryTestMetadataCalls = nil
			sRes, err := server.QueryStats(ctx, &pb.QueryTestHistoryStatsRequest{
				Project:              "project",
				TestId:               "current_test",
				Predicate:            &pb.TestVerdictPredicate{SubRealm: "postsubmit"},
				FollowTestIdRenaming: true,
			})
			assert.NoErr(t, err)
			assert.Loosely(t, sRes.Groups, should.HaveLength(1))
			assert.Loosely(t, sRes.Groups[0].VariantHash, should.Equal(pbutil.VariantHash(var1)))
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls, should.HaveLength(1))

			// QueryVariants must not include unrelated_test's variant (var2).
			fakeRDBClient.QueryTestMetadataCalls = nil
			vRes, err := server.QueryVariants(ctx, &pb.QueryVariantsRequest{
				Project:              "project",
				TestId:               "current_test",
				SubRealm:             "postsubmit",
				FollowTestIdRenaming: true,
			})
			assert.NoErr(t, err)
			assert.Loosely(t, vRes.Variants, should.HaveLength(1))
			assert.Loosely(t, vRes.Variants[0].VariantHash, should.Equal(pbutil.VariantHash(var1)))
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls, should.HaveLength(1))
		})

		t.Run("fails closed on multi-realm same-RefHash tie-break in unverified sub-realm with single RPC", func(t *ftt.Test) {
			fakeRDBClient := &resultdb.FakeClient{
				TestMetadataBySubRealm: map[string][]*rdbpb.TestMetadataDetail{
					// "alpha" sorts before "postsubmit" and only has unsubmitted/dirty
					// test results on mainHash.
					"alpha": {
						{
							Project:   "project",
							TestId:    "current_test",
							RefHash:   hex.EncodeToString(mainHash),
							SourceRef: mainSourceRef,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "unrelated_test",
							},
						},
					},
					"postsubmit": {
						{
							Project:   "project",
							TestId:    "current_test",
							RefHash:   hex.EncodeToString(mainHash),
							SourceRef: mainSourceRef,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "legit_prev_test",
							},
						},
					},
				},
			}
			ctx := resultdb.UseClientForTesting(ctx, fakeRDBClient)

			// Multi-realm Query (SubRealm == ""): ResultDB selects sub_realm="alpha",
			// which has no clean submitted row on mainHash, so it fails closed in 1 RPC.
			qRes, err := server.Query(ctx, &pb.QueryTestHistoryRequest{
				Project:              "project",
				TestId:               "current_test",
				Predicate:            &pb.TestVerdictPredicate{},
				FollowTestIdRenaming: true,
			})
			assert.NoErr(t, err)
			assert.Loosely(t, qRes.Verdicts, should.NotBeEmpty)
			for _, v := range qRes.Verdicts {
				assert.Loosely(t, v.TestId, should.Equal("current_test"))
			}
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls, should.HaveLength(1))
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls[0].GetPredicate().GetSubRealms(), should.BeEmpty)

			// Multi-realm QueryStats.
			fakeRDBClient.QueryTestMetadataCalls = nil
			sRes, err := server.QueryStats(ctx, &pb.QueryTestHistoryStatsRequest{
				Project:              "project",
				TestId:               "current_test",
				Predicate:            &pb.TestVerdictPredicate{},
				FollowTestIdRenaming: true,
			})
			assert.NoErr(t, err)
			assert.Loosely(t, sRes.Groups, should.NotBeEmpty)
			for _, g := range sRes.Groups {
				assert.Loosely(t, g.VariantHash, should.Equal(pbutil.VariantHash(var1)))
			}
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls, should.HaveLength(1))

			// Multi-realm QueryVariants.
			fakeRDBClient.QueryTestMetadataCalls = nil
			vRes, err := server.QueryVariants(ctx, &pb.QueryVariantsRequest{
				Project:              "project",
				TestId:               "current_test",
				FollowTestIdRenaming: true,
			})
			assert.NoErr(t, err)
			assert.Loosely(t, vRes.Variants, should.HaveLength(1))
			assert.Loosely(t, vRes.Variants[0].VariantHash, should.Equal(pbutil.VariantHash(var1)))
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls, should.HaveLength(1))
		})

		t.Run("explicit SubRealm scopes ResultDB call and follows verified rename", func(t *ftt.Test) {
			fakeRDBClient := &resultdb.FakeClient{
				TestMetadataBySubRealm: map[string][]*rdbpb.TestMetadataDetail{
					"alpha": {
						{
							Project:   "project",
							TestId:    "current_test",
							RefHash:   hex.EncodeToString(mainHash),
							SourceRef: mainSourceRef,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "unrelated_test",
							},
						},
					},
					"postsubmit": {
						{
							Project:   "project",
							TestId:    "current_test",
							RefHash:   hex.EncodeToString(mainHash),
							SourceRef: mainSourceRef,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "legit_prev_test",
							},
						},
					},
				},
			}
			ctx := resultdb.UseClientForTesting(ctx, fakeRDBClient)

			qRes, err := server.Query(ctx, &pb.QueryTestHistoryRequest{
				Project:              "project",
				TestId:               "current_test",
				Predicate:            &pb.TestVerdictPredicate{SubRealm: "postsubmit"},
				FollowTestIdRenaming: true,
			})
			assert.NoErr(t, err)
			assert.Loosely(t, qRes.Verdicts, should.HaveLength(2))
			var testIDs []string
			for _, v := range qRes.Verdicts {
				testIDs = append(testIDs, v.TestId)
			}
			assert.Loosely(t, testIDs, should.Contain("legit_prev_test"))
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls, should.HaveLength(1))
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls[0].GetPredicate().GetSubRealms(), should.Match([]string{"postsubmit"}))

			// Seed a verdict for unrelated_test in "alpha" so querying "alpha"
			// would return it if the guard failed to reject "alpha".
			insertTVRAndTV("unrelated_test", "alpha", "inv-unrelated-alpha", var2, referenceTime.Add(-2*day), testresults.Sources{
				RefHash:  mainHash,
				Position: 90,
			})

			// Querying "alpha" explicitly (which only has unsubmitted/dirty results
			// for current_test) must not follow "unrelated_test".
			fakeRDBClient.QueryTestMetadataCalls = nil
			qRes, err = server.Query(ctx, &pb.QueryTestHistoryRequest{
				Project:              "project",
				TestId:               "current_test",
				Predicate:            &pb.TestVerdictPredicate{SubRealm: "alpha"},
				FollowTestIdRenaming: true,
			})
			assert.NoErr(t, err)
			assert.Loosely(t, qRes.Verdicts, should.NotBeEmpty)
			for _, v := range qRes.Verdicts {
				assert.Loosely(t, v.TestId, should.Equal("current_test"))
			}
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls, should.HaveLength(1))
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls[0].GetPredicate().GetSubRealms(), should.Match([]string{"alpha"}))
		})

		t.Run("fails closed when ResultDB returns empty or unauthorized sub_realm", func(t *ftt.Test) {
			// Insert a clean row in "forbidden" (caller lacks permissions in "forbidden").
			insertTVRAndTV("current_test", "forbidden", "inv-clean-forbidden", var1, referenceTime.Add(-1*day), testresults.Sources{
				RefHash:  mainHash,
				Position: 100,
			})

			for _, tc := range []struct {
				name     string
				subRealm string
			}{
				{name: "empty sub_realm", subRealm: ""},
				{name: "unauthorized sub_realm", subRealm: "forbidden"},
			} {
				t.Run(tc.name, func(t *ftt.Test) {
					fakeRDBClient := &resultdb.FakeClient{
						TestMetadata: []*rdbpb.TestMetadataDetail{
							{
								Project:   "project",
								TestId:    "current_test",
								RefHash:   hex.EncodeToString(mainHash),
								SourceRef: mainSourceRef,
								SubRealm:  tc.subRealm,
								TestMetadata: &rdbpb.TestMetadata{
									PreviousTestId: "unrelated_test",
								},
							},
						},
					}
					ctx := resultdb.UseClientForTesting(ctx, fakeRDBClient)

					qRes, err := server.Query(ctx, &pb.QueryTestHistoryRequest{
						Project:              "project",
						TestId:               "current_test",
						Predicate:            &pb.TestVerdictPredicate{},
						FollowTestIdRenaming: true,
					})
					assert.NoErr(t, err)
					assert.Loosely(t, qRes.Verdicts, should.NotBeEmpty)
					for _, v := range qRes.Verdicts {
						assert.Loosely(t, v.TestId, should.Equal("current_test"))
					}
				})
			}
		})

		t.Run("unsubmitted-only and dirty-only test does not follow renames", func(t *ftt.Test) {
			insertTVRAndTV("unsubmitted_only_test", "alpha", "inv-u1", var1, referenceTime.Add(-1*day), testresults.Sources{
				RefHash:  mainHash,
				Position: 100,
				Changelists: []testresults.Changelist{
					{
						Host:      "mygerrit-review.googlesource.com",
						Change:    55555,
						Patchset:  1,
						OwnerKind: pb.ChangelistOwnerKind_HUMAN,
					},
				},
			})
			insertTVRAndTV("unsubmitted_only_test", "alpha", "inv-u2", var1, referenceTime.Add(-1*day), testresults.Sources{
				RefHash:  mainHash,
				Position: 100,
				IsDirty:  true,
			})

			fakeRDBClient := &resultdb.FakeClient{
				TestMetadataBySubRealm: map[string][]*rdbpb.TestMetadataDetail{
					"alpha": {
						{
							Project:   "project",
							TestId:    "unsubmitted_only_test",
							RefHash:   hex.EncodeToString(mainHash),
							SourceRef: mainSourceRef,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "unrelated_test",
							},
						},
					},
				},
			}
			ctx := resultdb.UseClientForTesting(ctx, fakeRDBClient)

			qRes, err := server.Query(ctx, &pb.QueryTestHistoryRequest{
				Project:              "project",
				TestId:               "unsubmitted_only_test",
				Predicate:            &pb.TestVerdictPredicate{},
				FollowTestIdRenaming: true,
			})
			assert.NoErr(t, err)
			assert.Loosely(t, qRes.Verdicts, should.HaveLength(2))
			for _, v := range qRes.Verdicts {
				assert.Loosely(t, v.TestId, should.Equal("unsubmitted_only_test"))
			}
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls, should.HaveLength(1))
		})

		t.Run("dormant test verifies within 90-day retention window", func(t *ftt.Test) {
			insertTVRAndTV("dormant_test", "postsubmit", "inv-dormant", var1, referenceTime.Add(-60*day), testresults.Sources{
				RefHash:  mainHash,
				Position: 50,
			})
			insertTVRAndTV("previous_dormant_test", "postsubmit", "inv-prev-dormant", var1, referenceTime.Add(-70*day), testresults.Sources{
				RefHash:  mainHash,
				Position: 40,
			})

			fakeRDBClient := &resultdb.FakeClient{
				TestMetadataBySubRealm: map[string][]*rdbpb.TestMetadataDetail{
					"postsubmit": {
						{
							Project:   "project",
							TestId:    "dormant_test",
							RefHash:   hex.EncodeToString(mainHash),
							SourceRef: mainSourceRef,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "previous_dormant_test",
							},
						},
					},
				},
			}
			ctx := resultdb.UseClientForTesting(ctx, fakeRDBClient)

			qRes, err := server.Query(ctx, &pb.QueryTestHistoryRequest{
				Project:              "project",
				TestId:               "dormant_test",
				Predicate:            &pb.TestVerdictPredicate{},
				FollowTestIdRenaming: true,
			})
			assert.NoErr(t, err)
			assert.Loosely(t, qRes.Verdicts, should.HaveLength(2))
			assert.Loosely(t, qRes.Verdicts[0].TestId, should.Equal("dormant_test"))
			assert.Loosely(t, qRes.Verdicts[1].TestId, should.Equal("previous_dormant_test"))
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls, should.HaveLength(1))
		})

		t.Run("returns empty without querying Spanner when selected metadata has no previous_test_id", func(t *ftt.Test) {
			fakeRDBClient := &resultdb.FakeClient{
				TestMetadataBySubRealm: map[string][]*rdbpb.TestMetadataDetail{
					"postsubmit": {
						{
							Project:   "project",
							TestId:    "current_test",
							RefHash:   hex.EncodeToString(lowUnverifiedHash),
							SourceRef: unverifiedRef,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "unrelated_test",
							},
						},
						{
							Project:   "project",
							TestId:    "current_test",
							RefHash:   hex.EncodeToString(mainHash),
							SourceRef: mainSourceRef,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "",
							},
						},
					},
				},
			}
			// Call queryPreviousTestIDFromResultDB with a context lacking a Spanner
			// client; it would panic if it attempted any Spanner query.
			noSpanCtx := resultdb.UseClientForTesting(context.Background(), fakeRDBClient)
			prevID, err := queryPreviousTestIDFromResultDB(noSpanCtx, "project", "current_test", "", []string{"postsubmit"}, now)
			assert.NoErr(t, err)
			assert.Loosely(t, prevID, should.BeEmpty)
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls, should.HaveLength(1))
		})

		t.Run("blocks cross-ref sub-realm mix-up by verifying exact (sub_realm, RefHash) pair", func(t *ftt.Test) {
			// Two non-main refs:
			// - (refA, "alpha") has clean submitted results.
			// - (refB, "postsubmit") has clean submitted results.
			// - "alpha" (< "postsubmit") also has unverified metadata on refB.
			// ResultDB selects refB with sub_realm="alpha"; verifying (refB, "alpha")
			// against TestResults fails closed so unrelated_test is blocked.
			refB := []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x10}
			refA := []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x20}
			branchB := &rdbpb.SourceRef{
				System: &rdbpb.SourceRef_Gitiles{
					Gitiles: &rdbpb.GitilesRef{Host: "chromium.googlesource.com", Ref: "refs/heads/branch-b"},
				},
			}
			branchA := &rdbpb.SourceRef{
				System: &rdbpb.SourceRef_Gitiles{
					Gitiles: &rdbpb.GitilesRef{Host: "chromium.googlesource.com", Ref: "refs/heads/branch-a"},
				},
			}

			insertTVRAndTV("cartesian_test", "alpha", "inv-clean-a", var1, referenceTime.Add(-1*day), testresults.Sources{
				RefHash:  refA,
				Position: 100,
			})
			insertTVRAndTV("cartesian_test", "postsubmit", "inv-clean-b", var1, referenceTime.Add(-1*day), testresults.Sources{
				RefHash:  refB,
				Position: 100,
			})

			fakeRDBClient := &resultdb.FakeClient{
				TestMetadataBySubRealm: map[string][]*rdbpb.TestMetadataDetail{
					"alpha": {
						{
							Project:   "project",
							TestId:    "cartesian_test",
							RefHash:   hex.EncodeToString(refA),
							SourceRef: branchA,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "",
							},
						},
						{
							Project:   "project",
							TestId:    "cartesian_test",
							RefHash:   hex.EncodeToString(refB),
							SourceRef: branchB,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "unrelated_test",
							},
						},
					},
					"postsubmit": {
						{
							Project:   "project",
							TestId:    "cartesian_test",
							RefHash:   hex.EncodeToString(refB),
							SourceRef: branchB,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "legit_prev_test",
							},
						},
					},
				},
			}
			ctx := resultdb.UseClientForTesting(ctx, fakeRDBClient)

			qRes, err := server.Query(ctx, &pb.QueryTestHistoryRequest{
				Project:              "project",
				TestId:               "cartesian_test",
				Predicate:            &pb.TestVerdictPredicate{},
				FollowTestIdRenaming: true,
			})
			assert.NoErr(t, err)
			assert.Loosely(t, qRes.Verdicts, should.NotBeEmpty)
			for _, v := range qRes.Verdicts {
				assert.Loosely(t, v.TestId, should.Equal("cartesian_test"))
			}
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls, should.HaveLength(1))
		})

		t.Run("prioritizes refs/heads/main over recent non-main branch", func(t *ftt.Test) {
			otherHash := rdbpbutil.SourceRefHash(otherSourceRef)
			insertTVRAndTV("main_priority_test", "postsubmit", "inv-recent-other", var1, referenceTime.Add(-1*day), testresults.Sources{
				RefHash:  otherHash,
				Position: 200,
			})
			insertTVRAndTV("main_priority_test", "postsubmit", "inv-older-main", var1, referenceTime.Add(-30*day), testresults.Sources{
				RefHash:  mainHash,
				Position: 100,
			})

			fakeRDBClient := &resultdb.FakeClient{
				TestMetadataBySubRealm: map[string][]*rdbpb.TestMetadataDetail{
					"postsubmit": {
						{
							Project:   "project",
							TestId:    "main_priority_test",
							RefHash:   hex.EncodeToString(otherHash),
							SourceRef: otherSourceRef,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "unrelated_test",
							},
						},
						{
							Project:   "project",
							TestId:    "main_priority_test",
							RefHash:   hex.EncodeToString(mainHash),
							SourceRef: mainSourceRef,
							TestMetadata: &rdbpb.TestMetadata{
								PreviousTestId: "legit_prev_test",
							},
						},
					},
				},
			}
			ctx := resultdb.UseClientForTesting(ctx, fakeRDBClient)

			qRes, err := server.Query(ctx, &pb.QueryTestHistoryRequest{
				Project:              "project",
				TestId:               "main_priority_test",
				Predicate:            &pb.TestVerdictPredicate{},
				FollowTestIdRenaming: true,
			})
			assert.NoErr(t, err)
			var testIDs []string
			for _, v := range qRes.Verdicts {
				testIDs = append(testIDs, v.TestId)
			}
			assert.Loosely(t, testIDs, should.Contain("legit_prev_test"))
			assert.Loosely(t, testIDs, should.NotContain("unrelated_test"))
			assert.Loosely(t, fakeRDBClient.QueryTestMetadataCalls, should.HaveLength(1))
		})
	})
}
