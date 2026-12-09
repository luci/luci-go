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

package userhtml

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/buildbucket/bbperms"
	bbpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/check"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authdb"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/auth/realms"

	"go.chromium.org/luci/cv/internal/common"
	"go.chromium.org/luci/cv/internal/cvtesting"
	"go.chromium.org/luci/cv/internal/run"
	"go.chromium.org/luci/cv/internal/tryjob"
)

func bbBuilder(project, bucket, builder string) *bbpb.BuilderID {
	return &bbpb.BuilderID{
		Project: project,
		Bucket:  bucket,
		Builder: builder,
	}
}

func bbDef(project, bucket, builder string) *tryjob.Definition {
	return &tryjob.Definition{
		Backend: &tryjob.Definition_Buildbucket_{
			Buildbucket: &tryjob.Definition_Buildbucket{
				Host:    "cr-buildbucket.appspot.com",
				Builder: bbBuilder(project, bucket, builder),
			},
		},
	}
}

func bbResult(id int64, project, bucket, builder string, status tryjob.Result_Status) *tryjob.Result {
	return &tryjob.Result{
		Status: status,
		Backend: &tryjob.Result_Buildbucket_{
			Buildbucket: &tryjob.Result_Buildbucket{
				Id:      id,
				Builder: bbBuilder(project, bucket, builder),
			},
		},
	}
}

type countingAuthDB struct {
	authdb.DB
	calls int
	err   error
}

func (db *countingAuthDB) HasPermission(ctx context.Context, id identity.Identity, perm realms.Permission, realm string, attrs realms.Attrs) (bool, error) {
	db.calls++
	if db.err != nil {
		return false, db.err
	}
	return db.DB.HasPermission(ctx, id, perm, realm, attrs)
}

func TestTryjobReadChecker(t *testing.T) {
	t.Parallel()

	const caller = identity.Identity("user:caller@example.com")

	t.Run("permissions and builder precedence", func(t *testing.T) {
		t.Parallel()

		cases := []struct {
			name  string
			perms []authtest.RealmPermission
			def   *tryjob.Definition
			res   *tryjob.Result
			want  bool
		}{
			{
				name: "allowed via BuildsGet",
				perms: []authtest.RealmPermission{
					{Realm: "chromium:try", Permission: bbperms.BuildsGet},
				},
				def:  bbDef("chromium", "try", "linux-rel"),
				want: true,
			},
			{
				name: "allowed via BuildsGetLimited",
				perms: []authtest.RealmPermission{
					{Realm: "chromium:try", Permission: bbperms.BuildsGetLimited},
				},
				def:  bbDef("chromium", "try", "linux-rel"),
				want: true,
			},
			{
				name: "denied without BuildsGet or BuildsGetLimited",
				perms: []authtest.RealmPermission{
					{Realm: "chromium:try", Permission: bbperms.BuildsList},
				},
				def:  bbDef("chromium", "try", "linux-rel"),
				want: false,
			},
			{
				name: "denied for different bucket realm",
				perms: []authtest.RealmPermission{
					{Realm: "chromium:try", Permission: bbperms.BuildsGet},
				},
				def:  bbDef("chrome", "try", "internal-rel"),
				want: false,
			},
			{
				name: "equivalent_to restricted Result builder overrides public Definition",
				perms: []authtest.RealmPermission{
					{Realm: "chromium:try", Permission: bbperms.BuildsGet},
				},
				def:  bbDef("chromium", "try", "linux-rel"),
				res:  bbResult(100, "chrome", "try", "linux-rel-internal", tryjob.Result_SUCCEEDED),
				want: false,
			},
			{
				name: "equivalent_to restricted Result builder allowed when caller has Result realm",
				perms: []authtest.RealmPermission{
					{Realm: "chrome:try", Permission: bbperms.BuildsGetLimited},
				},
				def:  bbDef("chromium", "try", "linux-rel"),
				res:  bbResult(100, "chrome", "try", "linux-rel-internal", tryjob.Result_SUCCEEDED),
				want: true,
			},
			{
				name: "equivalent_to public Result builder allowed even if Definition is restricted",
				perms: []authtest.RealmPermission{
					{Realm: "chromium:try", Permission: bbperms.BuildsGet},
				},
				def:  bbDef("chrome", "try", "linux-rel-internal"),
				res:  bbResult(101, "chromium", "try", "linux-rel", tryjob.Result_SUCCEEDED),
				want: true,
			},
			{
				name: "nil definition and result fail closed",
				perms: []authtest.RealmPermission{
					{Realm: "chromium:try", Permission: bbperms.BuildsGet},
				},
				want: false,
			},
			{
				name: "empty project or bucket fail closed",
				perms: []authtest.RealmPermission{
					{Realm: "chromium:try", Permission: bbperms.BuildsGet},
				},
				def:  bbDef("chromium", "", "linux-rel"),
				want: false,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				ctx := auth.WithState(context.Background(), &authtest.FakeState{
					Identity:            caller,
					IdentityPermissions: tc.perms,
				})
				checker := newTryjobReadChecker()
				got, err := checker.canReadTryjob(ctx, tc.def, tc.res)
				assert.NoErr(t, err)
				assert.That(t, got, should.Equal(tc.want))
			})
		}
	})

	t.Run("caches realm checks per request", func(t *testing.T) {
		t.Parallel()
		db := &countingAuthDB{
			DB: authtest.NewFakeDB(
				authtest.MockPermission(caller, "chromium:try", bbperms.BuildsGet),
			),
		}
		ctx := auth.WithState(context.Background(), &authtest.FakeState{
			Identity: caller,
			FakeDB:   db,
		})
		checker := newTryjobReadChecker()

		allowed, err := checker.canReadBuilder(ctx, bbBuilder("chromium", "try", "b1"))
		assert.NoErr(t, err)
		assert.That(t, allowed, should.BeTrue)
		assert.That(t, db.calls, should.Equal(1))

		// Same realm, different builder: hits cache without calling auth DB again.
		allowed, err = checker.canReadBuilder(ctx, bbBuilder("chromium", "try", "b2"))
		assert.NoErr(t, err)
		assert.That(t, allowed, should.BeTrue)
		assert.That(t, db.calls, should.Equal(1))

		// Different unauthorized realm: checks BuildsGet + BuildsGetLimited once, then caches false.
		allowed, err = checker.canReadBuilder(ctx, bbBuilder("chrome", "try", "b3"))
		assert.NoErr(t, err)
		assert.That(t, allowed, should.BeFalse)
		assert.That(t, db.calls, should.Equal(3))

		allowed, err = checker.canReadBuilder(ctx, bbBuilder("chrome", "try", "b4"))
		assert.NoErr(t, err)
		assert.That(t, allowed, should.BeFalse)
		assert.That(t, db.calls, should.Equal(3))
	})

	t.Run("propagates auth DB errors", func(t *testing.T) {
		t.Parallel()
		db := &countingAuthDB{
			err: errors.New("auth db unavailable"),
		}
		ctx := auth.WithState(context.Background(), &authtest.FakeState{
			Identity: caller,
			FakeDB:   db,
		})
		checker := newTryjobReadChecker()
		allowed, err := checker.canReadBuilder(ctx, bbBuilder("chromium", "try", "b1"))
		assert.ErrIsLike(t, err, "auth db unavailable")
		assert.That(t, allowed, should.BeFalse)
	})
}

func TestUILogEntryFiltering(t *testing.T) {
	t.Parallel()

	const caller = identity.Identity("user:caller@example.com")
	ctx := auth.WithState(context.Background(), &authtest.FakeState{
		Identity: caller,
		IdentityPermissions: []authtest.RealmPermission{
			{Realm: "chromium:try", Permission: bbperms.BuildsGet},
		},
	})
	r := &run.Run{ID: common.RunID("chromium/123-abc")}
	ts := timestamppb.New(time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC))

	pubSnap := &tryjob.ExecutionLogEntry_TryjobSnapshot{
		Id:         1,
		ExternalId: string(tryjob.MustBuildbucketID("cr-buildbucket.appspot.com", 1001)),
		Definition: bbDef("chromium", "try", "linux-rel"),
		Status:     tryjob.Status_ENDED,
		Result:     bbResult(1001, "chromium", "try", "linux-rel", tryjob.Result_SUCCEEDED),
	}
	privSnap := &tryjob.ExecutionLogEntry_TryjobSnapshot{
		Id:         2,
		ExternalId: string(tryjob.MustBuildbucketID("cr-buildbucket.appspot.com", 1002)),
		Definition: bbDef("chrome", "try", "secret-builder"),
		Status:     tryjob.Status_ENDED,
		Result:     bbResult(1002, "chrome", "try", "secret-builder", tryjob.Result_FAILED_PERMANENTLY),
	}
	equivPrivSnap := &tryjob.ExecutionLogEntry_TryjobSnapshot{
		Id:         3,
		ExternalId: string(tryjob.MustBuildbucketID("cr-buildbucket.appspot.com", 1003)),
		Definition: bbDef("chromium", "try", "linux-rel"),
		Status:     tryjob.Status_ENDED,
		Result:     bbResult(1003, "chrome", "try", "linux-rel-internal", tryjob.Result_SUCCEEDED),
	}

	t.Run("TryjobsLaunched mixed and all-denied", func(t *testing.T) {
		t.Parallel()
		checker := newTryjobReadChecker()

		mixed, err := newTryjobUILogEntry(ctx, checker, &tryjob.ExecutionLogEntry{
			Time: ts,
			Kind: &tryjob.ExecutionLogEntry_TryjobsLaunched_{
				TryjobsLaunched: &tryjob.ExecutionLogEntry_TryjobsLaunched{
					Tryjobs: []*tryjob.ExecutionLogEntry_TryjobSnapshot{pubSnap, privSnap, equivPrivSnap},
				},
			},
		}, r, nil)
		assert.NoErr(t, err)
		assert.Loosely(t, mixed, should.NotBeNil)
		check.That(t, mixed.HasTryjobChips(), should.BeTrue)
		assert.Loosely(t, mixed.Tryjobs(), should.HaveLength(1))
		assert.That(t, mixed.Tryjobs()[0].Name(), should.Equal("chromium/try/linux-rel"))

		allDenied, err := newTryjobUILogEntry(ctx, checker, &tryjob.ExecutionLogEntry{
			Time: ts,
			Kind: &tryjob.ExecutionLogEntry_TryjobsLaunched_{
				TryjobsLaunched: &tryjob.ExecutionLogEntry_TryjobsLaunched{
					Tryjobs: []*tryjob.ExecutionLogEntry_TryjobSnapshot{privSnap, equivPrivSnap},
				},
			},
		}, r, nil)
		assert.NoErr(t, err)
		assert.Loosely(t, allDenied, should.BeNil)
	})

	t.Run("TryjobsReused, TryjobsEnded, RetryDenied filter snapshots", func(t *testing.T) {
		t.Parallel()
		checker := newTryjobReadChecker()

		entries := []*tryjob.ExecutionLogEntry{
			{
				Time: ts,
				Kind: &tryjob.ExecutionLogEntry_TryjobsReused_{
					TryjobsReused: &tryjob.ExecutionLogEntry_TryjobsReused{
						Tryjobs: []*tryjob.ExecutionLogEntry_TryjobSnapshot{privSnap, pubSnap},
					},
				},
			},
			{
				Time: ts,
				Kind: &tryjob.ExecutionLogEntry_TryjobsEnded_{
					TryjobsEnded: &tryjob.ExecutionLogEntry_TryjobsEnded{
						Tryjobs: []*tryjob.ExecutionLogEntry_TryjobSnapshot{privSnap, pubSnap},
					},
				},
			},
			{
				Time: ts,
				Kind: &tryjob.ExecutionLogEntry_RetryDenied_{
					RetryDenied: &tryjob.ExecutionLogEntry_RetryDenied{
						Tryjobs: []*tryjob.ExecutionLogEntry_TryjobSnapshot{privSnap, pubSnap},
						Reason:  "insufficient quota",
					},
				},
			},
		}
		for _, tl := range entries {
			got, err := newTryjobUILogEntry(ctx, checker, tl, r, nil)
			assert.NoErr(t, err)
			assert.Loosely(t, got, should.NotBeNil)
			assert.Loosely(t, got.Tryjobs(), should.HaveLength(1))
			assert.That(t, got.Tryjobs()[0].Name(), should.Equal("chromium/try/linux-rel"))
		}
	})

	t.Run("TryjobDiscarded omits unauthorized entry including reason", func(t *testing.T) {
		t.Parallel()
		checker := newTryjobReadChecker()

		denied, err := newTryjobUILogEntry(ctx, checker, &tryjob.ExecutionLogEntry{
			Time: ts,
			Kind: &tryjob.ExecutionLogEntry_TryjobDiscarded_{
				TryjobDiscarded: &tryjob.ExecutionLogEntry_TryjobDiscarded{
					Snapshot: privSnap,
					Reason:   "no longer required",
				},
			},
		}, r, nil)
		assert.NoErr(t, err)
		assert.Loosely(t, denied, should.BeNil)

		allowed, err := newTryjobUILogEntry(ctx, checker, &tryjob.ExecutionLogEntry{
			Time: ts,
			Kind: &tryjob.ExecutionLogEntry_TryjobDiscarded_{
				TryjobDiscarded: &tryjob.ExecutionLogEntry_TryjobDiscarded{
					Snapshot: pubSnap,
					Reason:   "no longer required",
				},
			},
		}, r, nil)
		assert.NoErr(t, err)
		assert.Loosely(t, allowed, should.NotBeNil)
		assert.That(t, allowed.Message(), should.Equal("Reason: no longer required"))
		assert.Loosely(t, allowed.Tryjobs(), should.HaveLength(1))
	})

	t.Run("TryjobsLaunchFailed redacts unauthorized builder and reason", func(t *testing.T) {
		t.Parallel()
		checker := newTryjobReadChecker()

		mixed, err := newTryjobUILogEntry(ctx, checker, &tryjob.ExecutionLogEntry{
			Time: ts,
			Kind: &tryjob.ExecutionLogEntry_TryjobsLaunchFailed_{
				TryjobsLaunchFailed: &tryjob.ExecutionLogEntry_TryjobsLaunchFailed{
					Tryjobs: []*tryjob.ExecutionLogEntry_TryjobLaunchFailed{
						{
							Definition: bbDef("chrome", "try", "secret-builder"),
							Reason:     "internal secret failure detail",
						},
						{
							Definition: bbDef("chromium", "try", "linux-rel"),
							Reason:     "public quota error",
						},
					},
				},
			},
		}, r, nil)
		assert.NoErr(t, err)
		assert.Loosely(t, mixed, should.NotBeNil)
		check.That(t, mixed.HasTryjobChips(), should.BeFalse)
		assert.That(t, mixed.Message(), should.Equal("* chromium/try/linux-rel: public quota error"))

		allDenied, err := newTryjobUILogEntry(ctx, checker, &tryjob.ExecutionLogEntry{
			Time: ts,
			Kind: &tryjob.ExecutionLogEntry_TryjobsLaunchFailed_{
				TryjobsLaunchFailed: &tryjob.ExecutionLogEntry_TryjobsLaunchFailed{
					Tryjobs: []*tryjob.ExecutionLogEntry_TryjobLaunchFailed{
						{
							Definition: bbDef("chrome", "try", "secret-builder"),
							Reason:     "internal secret failure detail",
						},
					},
				},
			},
		}, r, nil)
		assert.NoErr(t, err)
		assert.Loosely(t, allDenied, should.BeNil)
	})

	t.Run("RequirementChanged is always kept", func(t *testing.T) {
		t.Parallel()
		checker := newTryjobReadChecker()

		entry, err := newTryjobUILogEntry(ctx, checker, &tryjob.ExecutionLogEntry{
			Time: ts,
			Kind: &tryjob.ExecutionLogEntry_RequirementChanged_{
				RequirementChanged: &tryjob.ExecutionLogEntry_RequirementChanged{},
			},
		}, r, nil)
		assert.NoErr(t, err)
		assert.Loosely(t, entry, should.NotBeNil)
		check.That(t, entry.HasTryjobChips(), should.BeFalse)
		check.That(t, entry.EventType(), should.Equal("Tryjob Requirement Changed"))
	})
}

func TestLoadRunInfoFiltersTryjobs(t *testing.T) {
	t.Parallel()

	ct := cvtesting.Test{}
	ctx := ct.SetUp(t)

	runID := common.RunID("chromium/9042331396854-1-deadbeef")
	runKey := datastore.MakeKey(ctx, common.RunKind, string(runID))
	now := ct.Clock.Now().UTC()

	pubTJ := &tryjob.Tryjob{
		ID:         1,
		ExternalID: tryjob.MustBuildbucketID("cr-buildbucket.appspot.com", 101),
		Definition: bbDef("chromium", "try", "linux-rel"),
		Status:     tryjob.Status_ENDED,
		Result:     bbResult(101, "chromium", "try", "linux-rel", tryjob.Result_SUCCEEDED),
		LaunchedBy: runID,
	}
	privTJ := &tryjob.Tryjob{
		ID:         2,
		ExternalID: tryjob.MustBuildbucketID("cr-buildbucket.appspot.com", 102),
		Definition: bbDef("chrome", "try", "secret-rel"),
		Status:     tryjob.Status_ENDED,
		Result:     bbResult(102, "chrome", "try", "secret-rel", tryjob.Result_FAILED_PERMANENTLY),
		LaunchedBy: runID,
	}
	equivPrivTJ := &tryjob.Tryjob{
		ID:         3,
		ExternalID: tryjob.MustBuildbucketID("cr-buildbucket.appspot.com", 103),
		Definition: bbDef("chromium", "try", "linux-rel"),
		Status:     tryjob.Status_ENDED,
		Result:     bbResult(103, "chrome", "try", "linux-rel-internal", tryjob.Result_SUCCEEDED),
		LaunchedBy: runID,
	}

	r := &run.Run{
		ID: runID,
		Tryjobs: &run.Tryjobs{
			State: &tryjob.ExecutionState{
				Executions: []*tryjob.ExecutionState_Execution{
					{Attempts: []*tryjob.ExecutionState_Execution_Attempt{{TryjobId: int64(pubTJ.ID)}}},
					{Attempts: []*tryjob.ExecutionState_Execution_Attempt{{TryjobId: int64(privTJ.ID)}}},
					{Attempts: []*tryjob.ExecutionState_Execution_Attempt{{TryjobId: int64(equivPrivTJ.ID)}}},
				},
			},
		},
	}

	runLog := &run.RunLog{
		ID:  1,
		Run: runKey,
		Entries: &run.LogEntries{
			Entries: []*run.LogEntry{
				{
					Time: timestamppb.New(now),
					Kind: &run.LogEntry_Started_{Started: &run.LogEntry_Started{}},
				},
				{
					Time: timestamppb.New(now.Add(time.Second)),
					Kind: &run.LogEntry_TryjobsUpdated_{
						TryjobsUpdated: &run.LogEntry_TryjobsUpdated{
							Tryjobs: []*run.Tryjob{
								{
									ExternalId: string(privTJ.ExternalID),
									Definition: privTJ.Definition,
									Status:     privTJ.Status,
									Result:     privTJ.Result,
								},
							},
						},
					},
				},
			},
		},
	}
	assert.NoErr(t, datastore.Put(ctx, pubTJ, privTJ, equivPrivTJ, r, runLog))

	err := datastore.RunInTransaction(ctx, func(ctx context.Context) error {
		return tryjob.SaveExecutionState(ctx, runID, r.Tryjobs.State, 0, []*tryjob.ExecutionLogEntry{
			{
				Time: timestamppb.New(now.Add(2 * time.Second)),
				Kind: &tryjob.ExecutionLogEntry_TryjobsLaunched_{
					TryjobsLaunched: &tryjob.ExecutionLogEntry_TryjobsLaunched{
						Tryjobs: []*tryjob.ExecutionLogEntry_TryjobSnapshot{
							{
								Id:         int64(pubTJ.ID),
								ExternalId: string(pubTJ.ExternalID),
								Definition: pubTJ.Definition,
								Status:     pubTJ.Status,
								Result:     pubTJ.Result,
							},
							{
								Id:         int64(privTJ.ID),
								ExternalId: string(privTJ.ExternalID),
								Definition: privTJ.Definition,
								Status:     privTJ.Status,
								Result:     privTJ.Result,
							},
						},
					},
				},
			},
			{
				Time: timestamppb.New(now.Add(3 * time.Second)),
				Kind: &tryjob.ExecutionLogEntry_TryjobsLaunchFailed_{
					TryjobsLaunchFailed: &tryjob.ExecutionLogEntry_TryjobsLaunchFailed{
						Tryjobs: []*tryjob.ExecutionLogEntry_TryjobLaunchFailed{
							{
								Definition: privTJ.Definition,
								Reason:     "secret launch failure",
							},
						},
					},
				},
			},
		})
	}, nil)
	assert.NoErr(t, err)

	t.Run("public reader sees only public tryjobs", func(t *testing.T) {
		callerCtx := auth.WithState(ctx, &authtest.FakeState{
			Identity: "user:public@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{Realm: "chromium:try", Permission: bbperms.BuildsGetLimited},
			},
		})

		_, latestTryjobs, logs, err := loadRunInfo(callerCtx, r)
		assert.NoErr(t, err)

		assert.Loosely(t, latestTryjobs, should.HaveLength(1))
		assert.That(t, latestTryjobs[0].Name(), should.Equal("chromium/try/linux-rel"))

		// Legacy TryjobsUpdated is ignored; TryjobsLaunchFailed (priv only) is omitted.
		assert.Loosely(t, logs, should.HaveLength(2))
		assert.That(t, logs[0].EventType(), should.Equal("Tryjob Launched"))
		assert.Loosely(t, logs[0].Tryjobs(), should.HaveLength(1))
		assert.That(t, logs[0].Tryjobs()[0].Name(), should.Equal("chromium/try/linux-rel"))
		assert.That(t, logs[1].EventType(), should.Equal("Run Started"))
	})

	t.Run("internal reader sees all tryjobs and logs except legacy TryjobsUpdated", func(t *testing.T) {
		callerCtx := auth.WithState(ctx, &authtest.FakeState{
			Identity: "user:internal@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{Realm: "chromium:try", Permission: bbperms.BuildsGet},
				{Realm: "chrome:try", Permission: bbperms.BuildsGet},
			},
		})

		_, latestTryjobs, logs, err := loadRunInfo(callerCtx, r)
		assert.NoErr(t, err)

		assert.Loosely(t, latestTryjobs, should.HaveLength(3))
		assert.Loosely(t, logs, should.HaveLength(3))
		assert.That(t, logs[0].EventType(), should.Equal("Tryjob Launch Failure"))
		assert.That(t, logs[0].Message(), should.Equal("* chrome/try/secret-rel: secret launch failure"))
		assert.That(t, logs[1].EventType(), should.Equal("Tryjob Launched"))
		assert.That(t, logs[2].EventType(), should.Equal("Run Started"))
	})
}
