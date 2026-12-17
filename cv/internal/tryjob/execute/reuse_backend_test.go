// Copyright 2022 The LUCI Authors.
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

package execute

import (
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp/cmpopts"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	bbpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/data/stringset"
	gerritpb "go.chromium.org/luci/common/proto/gerrit"
	"go.chromium.org/luci/common/proto/git"
	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/registry"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/service/datastore"

	cfgpb "go.chromium.org/luci/cv/api/config/v2"
	bbfacade "go.chromium.org/luci/cv/internal/buildbucket/facade"
	"go.chromium.org/luci/cv/internal/changelist"
	"go.chromium.org/luci/cv/internal/common"
	"go.chromium.org/luci/cv/internal/cvtesting"
	"go.chromium.org/luci/cv/internal/run"
	"go.chromium.org/luci/cv/internal/tryjob"
)

func init() {
	registry.RegisterCmpOption(cmpopts.IgnoreUnexported(tryjob.Tryjob{}))
}

func TestFindReuseInBackend(t *testing.T) {
	t.Parallel()

	ftt.Run("FindReuseInBackend", t, func(t *ftt.Test) {
		ct := cvtesting.Test{}
		ctx := ct.SetUp(t)

		const (
			lProject     = "testProj"
			bbHost       = "buildbucket.example.com"
			reuseKey     = "cafecafe"
			clid         = 34586452134
			gHost        = "example-review.com"
			gRepo        = "repo/a"
			gChange      = 123
			gPatchset    = 5
			gMinPatchset = 4
		)
		var runID = common.MakeRunID(lProject, ct.Clock.Now().Add(-1*time.Hour), 1, []byte("abcd"))

		w := &worker{
			run: &run.Run{
				ID:   runID,
				Mode: run.DryRun,
				CLs:  common.CLIDs{clid},
			},
			cls: []*run.RunCL{
				{
					ID: clid,
					Detail: &changelist.Snapshot{
						Patchset:              gPatchset,
						MinEquivalentPatchset: gMinPatchset,
						Kind: &changelist.Snapshot_Gerrit{
							Gerrit: &changelist.Gerrit{
								Host: gHost,
								Info: &gerritpb.ChangeInfo{
									Project: gRepo,
									Number:  gChange,
								},
							},
						},
					},
				},
			},
			knownTryjobIDs: make(common.TryjobIDSet),
			clPatchsets:    tryjob.CLPatchsets{tryjob.MakeCLPatchset(clid, gPatchset)},
			backend: &bbfacade.Facade{
				ClientFactory: ct.BuildbucketFake.NewClientFactory(),
			},
			mutator: tryjob.NewMutator(run.NewNotifier(ct.TQDispatcher)),
		}
		builder := &bbpb.BuilderID{
			Project: lProject,
			Bucket:  "BucketFoo",
			Builder: "BuilderFoo",
		}
		defFoo := &tryjob.Definition{
			Backend: &tryjob.Definition_Buildbucket_{
				Buildbucket: &tryjob.Definition_Buildbucket{
					Host:    "buildbucket.example.com",
					Builder: builder,
				},
			},
		}

		ct.BuildbucketFake.AddBuilder(bbHost, builder, nil)
		bbClient := ct.BuildbucketFake.MustNewClient(ctx, bbHost, lProject)
		build, err := bbClient.ScheduleBuild(ctx, &bbpb.ScheduleBuildRequest{
			Builder: builder,
			GerritChanges: []*bbpb.GerritChange{{
				Host:     gHost,
				Project:  gRepo,
				Change:   gChange,
				Patchset: gPatchset,
			}},
		})
		assert.NoErr(t, err)
		epoch := ct.Clock.Now().UTC()
		build = ct.BuildbucketFake.MutateBuild(ctx, bbHost, build.GetId(), func(build *bbpb.Build) {
			build.Status = bbpb.Status_SUCCESS
			build.StartTime = timestamppb.New(epoch)
			build.EndTime = timestamppb.New(epoch.Add(30 * time.Minute))
		})
		ct.Clock.Add(1 * time.Hour)

		t.Run("Found reuse", func(t *ftt.Test) {
			result, err := w.findReuseInBackend(ctx, reuseKey, []*tryjob.Definition{defFoo})
			assert.NoErr(t, err)
			assert.Loosely(t, result, should.HaveLength(1))
			assert.Loosely(t, result, should.ContainKey(defFoo))
			eid := tryjob.MustBuildbucketID(bbHost, build.GetId())
			result[defFoo].RetentionKey = "" // clear the retention key before comparison
			assert.That(t, result[defFoo], should.Match(&tryjob.Tryjob{
				ID:               tryjob.MustResolve(ctx, eid)[0],
				ExternalID:       eid,
				EVersion:         1,
				EntityCreateTime: datastore.RoundTime(ct.Clock.Now().UTC()),
				EntityUpdateTime: datastore.RoundTime(ct.Clock.Now().UTC()),
				ReuseKey:         reuseKey,
				Definition:       defFoo,
				CLPatchsets:      tryjob.CLPatchsets{tryjob.MakeCLPatchset(clid, gPatchset)},
				Status:           tryjob.Status_ENDED,
				ReusedBy:         common.RunIDs{runID},
				Result: &tryjob.Result{
					CreateTime: build.GetCreateTime(),
					UpdateTime: build.GetUpdateTime(),
					Backend: &tryjob.Result_Buildbucket_{
						Buildbucket: &tryjob.Result_Buildbucket{
							Id:      build.GetId(),
							Builder: builder,
							Status:  bbpb.Status_SUCCESS,
						},
					},
					Status: tryjob.Result_SUCCEEDED,
				},
			}))
		})

		t.Run("Multiple matches and picks latest", func(t *ftt.Test) {
			newerBuild, err := bbClient.ScheduleBuild(ctx, &bbpb.ScheduleBuildRequest{
				Builder:       builder,
				GerritChanges: build.GetInput().GetGerritChanges(),
			})
			assert.NoErr(t, err)
			epoch := ct.Clock.Now().UTC()
			newerBuild = ct.BuildbucketFake.MutateBuild(ctx, bbHost, newerBuild.GetId(), func(build *bbpb.Build) {
				build.Status = bbpb.Status_SUCCESS
				build.StartTime = timestamppb.New(epoch)
				build.EndTime = timestamppb.New(epoch.Add(10 * time.Minute))
			})
			result, err := w.findReuseInBackend(ctx, reuseKey, []*tryjob.Definition{defFoo})
			assert.NoErr(t, err)
			assert.Loosely(t, result, should.HaveLength(1))
			assert.Loosely(t, result, should.ContainKey(defFoo))
			assert.Loosely(t, result[defFoo].ExternalID, should.Equal(tryjob.MustBuildbucketID(bbHost, newerBuild.GetId())))
		})

		t.Run("Build already known", func(t *ftt.Test) {
			w.knownExternalIDs = stringset.NewFromSlice(string(tryjob.MustBuildbucketID(bbHost, build.GetId())))
			result, err := w.findReuseInBackend(ctx, reuseKey, []*tryjob.Definition{defFoo})
			assert.NoErr(t, err)
			assert.Loosely(t, result, should.BeEmpty)
		})

		t.Run("Not reusable", func(t *ftt.Test) {
			failedButNewerBuild, err := bbClient.ScheduleBuild(ctx, &bbpb.ScheduleBuildRequest{
				Builder:       builder,
				GerritChanges: build.GetInput().GetGerritChanges(),
			})
			assert.NoErr(t, err)
			epoch := ct.Clock.Now().UTC()
			ct.BuildbucketFake.MutateBuild(ctx, bbHost, failedButNewerBuild.GetId(), func(build *bbpb.Build) {
				build.Status = bbpb.Status_FAILURE // failed build is not reusable
				build.StartTime = timestamppb.New(epoch)
				build.EndTime = timestamppb.New(epoch.Add(10 * time.Minute))
			})

			result, err := w.findReuseInBackend(ctx, reuseKey, []*tryjob.Definition{defFoo})
			assert.NoErr(t, err)
			assert.Loosely(t, result, should.HaveLength(1))
			assert.Loosely(t, result, should.ContainKey(defFoo))
			assert.Loosely(t, result[defFoo].ExternalID, should.Equal(tryjob.MustBuildbucketID(bbHost, build.Id))) // reuse the old successful build
		})

		t.Run("Not reusable due to footer changes", func(t *ftt.Test) {
			defFoo.DisableReuseFooters = []string{"Disable-Reuse-Footer"}

			cl := w.cls[0]
			cl.Detail.Patchset++
			cl.Detail.Metadata = []*changelist.StringPair{
				{Key: "Other-Footer", Value: "bar"},
				{Key: "Disable-Reuse-Footer", Value: "foo"},
			}
			cl.Detail.GetGerrit().Info.Revisions = map[string]*gerritpb.RevisionInfo{
				"abc123": {
					Number: gPatchset,
					Commit: &gerritpb.CommitInfo{
						Message: strings.Join([]string{
							"Do something",
							"",
							"Disable-Reuse-Footer: foo",
							"Other-Footer: bar",
						}, "\n"),
					},
				},
			}

			result, err := w.findReuseInBackend(ctx, reuseKey, []*tryjob.Definition{defFoo})
			assert.NoErr(t, err)
			assert.Loosely(t, result, should.HaveLength(1))

			// Changing the value of a footer that's *not* in
			// `DisableReuseFooters` should not leave the tryjob reusable.
			cl.Detail.Metadata[0].Value += "-blah"
			result, err = w.findReuseInBackend(ctx, reuseKey, []*tryjob.Definition{defFoo})
			assert.NoErr(t, err)
			assert.Loosely(t, result, should.HaveLength(1))

			// Changing the value of a footer that's in `DisableReuseFooters`
			// should leave the tryjob un-reusable.
			cl.Detail.Metadata[1].Value += "-blah"

			result, err = w.findReuseInBackend(ctx, reuseKey, []*tryjob.Definition{defFoo})
			assert.NoErr(t, err)
			assert.Loosely(t, result, should.BeEmpty)
		})

		t.Run("Found reuse older than 24h with commit-distance window", func(t *ftt.Test) {
			ct.Clock.Add(26 * time.Hour)
			// Without commit distance window, it should return empty due to 24h cutoff.
			result, err := w.findReuseInBackend(ctx, reuseKey, []*tryjob.Definition{defFoo})
			assert.NoErr(t, err)
			assert.Loosely(t, result, should.BeEmpty)

			// With commit distance window and matching output commit, it should find and reuse the build.
			host := "chromium.googlesource.com"
			project := "chromium/src"
			ref := "refs/heads/main"
			w.cls[0].Detail.GetGerrit().Host = "chromium-review.googlesource.com"
			w.cls[0].Detail.GetGerrit().GetInfo().Project = project
			w.cls[0].Detail.GetGerrit().GetInfo().Ref = ref
			ct.GitilesFake.SetRepository(host, project, map[string]string{
				ref: "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2",
			}, []*git.Commit{
				{
					Id:      "a1b2c3d4e5f6a1b2c3d4e5f6a1b2c3d4e5f6a1b2",
					Message: "Commit message\n\nCr-Commit-Position: refs/heads/main@{#1000}",
				},
			})
			w.gitilesFactory = ct.GitilesFactory()
			build = ct.BuildbucketFake.MutateBuild(ctx, bbHost, build.GetId(), func(build *bbpb.Build) {
				build.Input.GerritChanges[0].Host = "chromium-review.googlesource.com"
				build.Input.GerritChanges[0].Project = project
				build.Output = &bbpb.Build_Output{
					GitilesCommit: &bbpb.GitilesCommit{
						Host:     host,
						Project:  project,
						Ref:      ref,
						Position: 950,
					},
				}
			})
			defDist := proto.CloneOf(defFoo)
			defDist.ReuseWindow = &cfgpb.ReuseWindow{MaxCommitDistance: 100}

			result, err = w.findReuseInBackend(ctx, reuseKey, []*tryjob.Definition{defDist})
			assert.NoErr(t, err)
			assert.Loosely(t, result, should.HaveLength(1))
			assert.Loosely(t, result, should.ContainKey(defDist))
		})

		t.Run("Respects max_age reuse window", func(t *ftt.Test) {
			ct.Clock.Add(2 * time.Hour) // The build is now ~3h old.

			defFoo.ReuseWindow = &cfgpb.ReuseWindow{MaxAge: durationpb.New(4 * time.Hour)}
			result, err := w.findReuseInBackend(ctx, reuseKey, []*tryjob.Definition{defFoo})
			assert.NoErr(t, err)
			assert.Loosely(t, result, should.HaveLength(1))
			assert.Loosely(t, result, should.ContainKey(defFoo))

			defFoo.ReuseWindow = &cfgpb.ReuseWindow{MaxAge: durationpb.New(2 * time.Hour)}
			result, err = w.findReuseInBackend(ctx, reuseKey, []*tryjob.Definition{defFoo})
			assert.NoErr(t, err)
			assert.Loosely(t, result, should.BeEmpty)
		})

		t.Run("Tryjob already exists", func(t *ftt.Test) {
			eid := tryjob.MustBuildbucketID(bbHost, build.GetId())
			tj := eid.MustCreateIfNotExists(ctx)
			ct.Clock.Add(10 * time.Second)
			result, err := w.findReuseInBackend(ctx, reuseKey, []*tryjob.Definition{defFoo})
			assert.NoErr(t, err)
			assert.Loosely(t, result, should.HaveLength(1))
			assert.Loosely(t, result, should.ContainKey(defFoo))
			assert.Loosely(t, result[defFoo].ExternalID, should.Equal(tryjob.MustBuildbucketID(bbHost, build.Id)))
			latest := &tryjob.Tryjob{ID: common.TryjobID(tj.ID)}
			assert.NoErr(t, datastore.Get(ctx, latest))
			latest.RetentionKey = "" // clear the retention key before comparison
			assert.That(t, latest, should.Match(&tryjob.Tryjob{
				ID:               tj.ID,
				ExternalID:       eid,
				EVersion:         tj.EVersion + 1,
				EntityCreateTime: tj.EntityCreateTime,
				EntityUpdateTime: datastore.RoundTime(ct.Clock.Now().UTC()),
				Definition:       defFoo,
				ReuseKey:         reuseKey,
				CLPatchsets:      w.clPatchsets,
				Status:           tryjob.Status_ENDED,
				ReusedBy:         common.RunIDs{runID},
				Result: &tryjob.Result{
					CreateTime: build.GetCreateTime(),
					UpdateTime: build.GetUpdateTime(),
					Backend: &tryjob.Result_Buildbucket_{
						Buildbucket: &tryjob.Result_Buildbucket{
							Id:      build.GetId(),
							Builder: builder,
							Status:  bbpb.Status_SUCCESS,
						},
					},
					Status: tryjob.Result_SUCCEEDED,
				},
			}))
		})
	})
}

func TestTooOldForAll(t *testing.T) {
	t.Parallel()

	defDefault := &tryjob.Definition{}
	defMaxAge := &tryjob.Definition{
		ReuseWindow: &cfgpb.ReuseWindow{MaxAge: durationpb.New(4 * time.Hour)},
	}
	defCommitDist := &tryjob.Definition{
		ReuseWindow: &cfgpb.ReuseWindow{MaxCommitDistance: 100},
	}

	testCases := []struct {
		name        string
		age         time.Duration
		definitions []*tryjob.Definition
		satisfied   []*tryjob.Definition
		want        bool
	}{
		{"default window, fresh", 12 * time.Hour, []*tryjob.Definition{defDefault}, nil, false},
		{"default window, stale", 26 * time.Hour, []*tryjob.Definition{defDefault}, nil, true},
		{"max_age, fresh", 2 * time.Hour, []*tryjob.Definition{defMaxAge}, nil, false},
		{"max_age, stale", 6 * time.Hour, []*tryjob.Definition{defMaxAge}, nil, true},
		{"max_age stale but default window fresh", 6 * time.Hour, []*tryjob.Definition{defMaxAge, defDefault}, nil, false},
		{"max_age stale and default window satisfied", 6 * time.Hour, []*tryjob.Definition{defMaxAge, defDefault}, []*tryjob.Definition{defDefault}, true},
		{"commit distance is not bounded by age", 100 * time.Hour, []*tryjob.Definition{defCommitDist}, nil, false},
	}

	for _, tc := range testCases {
		ftt.Run(tc.name, t, func(t *ftt.Test) {
			candidates := make(map[*tryjob.Definition]*tryjob.Tryjob)
			for _, d := range tc.satisfied {
				candidates[d] = &tryjob.Tryjob{}
			}
			assert.Loosely(t, tooOldForAll(tc.age, tc.definitions, candidates), should.Equal(tc.want))
		})
	}
}
