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

package server

import (
	"context"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	analysispb "go.chromium.org/luci/analysis/proto/v1"
	"go.chromium.org/luci/buildbucket/bbperms"
	buildbucketpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/filter/count"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/secrets"

	"go.chromium.org/luci/bisection/analysis"
	"go.chromium.org/luci/bisection/internal/buildbucket"
	"go.chromium.org/luci/bisection/model"
	pb "go.chromium.org/luci/bisection/proto/v1"
	"go.chromium.org/luci/bisection/util/testutil"
)

// mockCheckAccessAnalyses is a test ACL function that allows all requests
func mockCheckAccessAnalyses(ctx context.Context, methodName string, req proto.Message) (context.Context, error) {
	return ctx, nil // Allow all requests in tests
}

func TestGetAnalysis(t *testing.T) {
	t.Parallel()
	server := &AnalysesServer{ACL: mockCheckAccessAnalyses}
	setupCtx := func() context.Context {
		c := memory.Use(context.Background())
		testutil.UpdateIndices(c)
		datastore.GetTestable(c).AutoIndex(true)
		return c
	}

	t.Run("Invalid analysis_id", func(t *testing.T) {
		c := setupCtx()
		req := &pb.GetAnalysisRequest{AnalysisId: 0}
		_, err := server.GetAnalysis(c, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))

		req = &pb.GetAnalysisRequest{AnalysisId: -5}
		_, err = server.GetAnalysis(c, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
	})

	t.Run("Not found", func(t *testing.T) {
		c := setupCtx()
		req := &pb.GetAnalysisRequest{AnalysisId: 123}
		_, err := server.GetAnalysis(c, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.NotFound))
	})

	t.Run("Found", func(t *testing.T) {
		c := setupCtx()
		cfa := &model.CompileFailureAnalysis{
			Id: 100,
		}
		assert.Loosely(t, datastore.Put(c, cfa), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		req := &pb.GetAnalysisRequest{AnalysisId: 100}
		res, err := server.GetAnalysis(c, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.AnalysisId, should.Equal(int64(100)))
	})
}

func TestQueryAnalysis(t *testing.T) {
	t.Parallel()
	server := &AnalysesServer{ACL: mockCheckAccessAnalyses}
	setupCtx := func() context.Context {
		c := memory.Use(context.Background())
		testutil.UpdateIndices(c)
		datastore.GetTestable(c).AutoIndex(true)
		return c
	}

	authorizedCtx := func(c context.Context) context.Context {
		return auth.WithState(c, &authtest.FakeState{
			Identity: "user:caller@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{
					Realm:      "chromium:ci",
					Permission: bbperms.BuildsGet,
				},
			},
		})
	}
	chromiumCIBuild := func(id int64) *buildbucketpb.Build {
		return &buildbucketpb.Build{
			Id: id,
			Builder: &buildbucketpb.BuilderID{
				Project: "chromium",
				Bucket:  "ci",
			},
		}
	}

	t.Run("No BuildFailure Info", func(t *testing.T) {
		c := setupCtx()
		req := &pb.QueryAnalysisRequest{}
		_, err := server.QueryAnalysis(c, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
	})

	t.Run("No bbid", func(t *testing.T) {
		c := setupCtx()
		req := &pb.QueryAnalysisRequest{BuildFailure: &pb.BuildFailure{}}
		_, err := server.QueryAnalysis(c, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
	})

	t.Run("Negative bbid", func(t *testing.T) {
		c := setupCtx()
		req := &pb.QueryAnalysisRequest{BuildFailure: &pb.BuildFailure{Bbid: -1}}
		_, err := server.QueryAnalysis(c, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
	})

	t.Run("Caller lacks builds.get permission", func(t *testing.T) {
		setup := func(t *testing.T) (context.Context, *buildbucket.MockedClient, *pb.QueryAnalysisRequest) {
			t.Helper()
			c := setupCtx()
			ctl := gomock.NewController(t)
			t.Cleanup(ctl.Finish)
			mc := buildbucket.NewMockedClient(c, ctl)
			c = mc.Ctx

			// Seed an analysis in Datastore to verify unauthorized callers cannot read it.
			failedBuild := &model.LuciFailedBuild{
				Id:               555,
				BuildFailureType: pb.BuildFailureType_COMPILE,
			}
			assert.Loosely(t, datastore.Put(c, failedBuild), should.BeNil)
			compileFailure := &model.CompileFailure{
				Id:    555,
				Build: datastore.KeyForObj(c, failedBuild),
			}
			assert.Loosely(t, datastore.Put(c, compileFailure), should.BeNil)
			compileFailureAnalysis := &model.CompileFailureAnalysis{
				CompileFailure:     datastore.KeyForObj(c, compileFailure),
				FirstFailedBuildId: 555,
			}
			assert.Loosely(t, datastore.Put(c, compileFailureAnalysis), should.BeNil)
			datastore.GetTestable(c).CatchupIndexes()

			req := &pb.QueryAnalysisRequest{
				BuildFailure: &pb.BuildFailure{
					FailedStepName: "compile",
					Bbid:           555,
				},
			}
			return c, mc, req
		}

		t.Run("Buildbucket returns NotFound", func(t *testing.T) {
			c, mc, req := setup(t)
			mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(nil, status.Errorf(codes.NotFound, "not found")).Times(1)

			_, err := server.QueryAnalysis(c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.NotFound))
		})

		t.Run("Caller only has builds.getLimited", func(t *testing.T) {
			c, mc, req := setup(t)
			c = auth.WithState(c, &authtest.FakeState{
				Identity: "user:caller@example.com",
				IdentityPermissions: []authtest.RealmPermission{
					{
						Realm:      "chromium:ci",
						Permission: bbperms.BuildsGetLimited,
					},
				},
			})
			mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(chromiumCIBuild(555), nil).Times(1)

			_, err := server.QueryAnalysis(c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.NotFound))
			assert.Loosely(t, status.Convert(err).Message(), should.Equal("build not found"))
		})
	})

	t.Run("Unsupported step", func(t *testing.T) {
		c := setupCtx()
		ctl := gomock.NewController(t)
		defer ctl.Finish()
		mc := buildbucket.NewMockedClient(authorizedCtx(c), ctl)
		c = mc.Ctx
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).
			Return(chromiumCIBuild(123), nil).Times(1)

		req := &pb.QueryAnalysisRequest{
			BuildFailure: &pb.BuildFailure{
				FailedStepName: "some step",
				Bbid:           123,
			},
		}
		_, err := server.QueryAnalysis(c, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
	})

	t.Run("No analysis found", func(t *testing.T) {
		c := setupCtx()
		ctl := gomock.NewController(t)
		defer ctl.Finish()
		mc := buildbucket.NewMockedClient(authorizedCtx(c), ctl)
		c = mc.Ctx
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).
			Return(chromiumCIBuild(123), nil).Times(1)

		req := &pb.QueryAnalysisRequest{
			BuildFailure: &pb.BuildFailure{
				FailedStepName: "compile",
				Bbid:           123,
			},
		}
		_, err := server.QueryAnalysis(c, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.NotFound))
	})

	t.Run("Analysis found", func(t *testing.T) {
		c := setupCtx()
		ctl := gomock.NewController(t)
		defer ctl.Finish()
		mc := buildbucket.NewMockedClient(authorizedCtx(c), ctl)
		c = mc.Ctx
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).
			Return(chromiumCIBuild(123), nil).Times(1)

		// Prepares datastore
		failedBuild := &model.LuciFailedBuild{
			Id: 123,
			LuciBuild: model.LuciBuild{
				Project: "chromium/test",
				Bucket:  "ci",
				Builder: "android",
			},
			BuildFailureType: pb.BuildFailureType_COMPILE,
		}
		assert.Loosely(t, datastore.Put(c, failedBuild), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		compileFailure := &model.CompileFailure{
			Id:    123,
			Build: datastore.KeyForObj(c, failedBuild),
		}
		assert.Loosely(t, datastore.Put(c, compileFailure), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		suspect := &model.Suspect{
			GitilesCommit: buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Id:      "commit5",
			},
			ReviewUrl:   "http://this/is/review/url",
			ReviewTitle: "This is review title",
			ActionDetails: model.ActionDetails{
				RevertURL:         "https://this/is/revert/review/url",
				IsRevertCreated:   true,
				RevertCreateTime:  (&timestamppb.Timestamp{Seconds: 100}).AsTime(),
				IsRevertCommitted: true,
				RevertCommitTime:  (&timestamppb.Timestamp{Seconds: 200}).AsTime(),
				HasTakenActions:   true,
			},
			VerificationStatus: model.SuspectVerificationStatus_ConfirmedCulprit,
			Score:              100,
			Justification:      "Justification",
		}
		assert.Loosely(t, datastore.Put(c, suspect), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		compileFailureAnalysis := &model.CompileFailureAnalysis{
			CompileFailure:     datastore.KeyForObj(c, compileFailure),
			FirstFailedBuildId: 119,
			InitialRegressionRange: &pb.RegressionRange{
				LastPassed: &buildbucketpb.GitilesCommit{
					Host:    "host1",
					Project: "proj1",
					Ref:     "ref",
					Id:      "commit9",
				},
				FirstFailed: &buildbucketpb.GitilesCommit{
					Host:    "host1",
					Project: "proj1",
					Ref:     "ref",
					Id:      "commit0",
				},
			},
		}
		assert.Loosely(t, datastore.Put(c, compileFailureAnalysis), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		// Create genai analysis
		genaiAnalysis := &model.CompileGenAIAnalysis{
			ParentAnalysis: datastore.KeyForObj(c, compileFailureAnalysis),
			Status:         pb.AnalysisStatus_FOUND,
			RunStatus:      pb.AnalysisRunStatus_ENDED,
		}
		assert.Loosely(t, datastore.Put(c, genaiAnalysis), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		// Create nth section analysis
		nsa := &model.CompileNthSectionAnalysis{
			ParentAnalysis: datastore.KeyForObj(c, compileFailureAnalysis),
			Status:         pb.AnalysisStatus_FOUND,
			RunStatus:      pb.AnalysisRunStatus_ENDED,
			StartTime:      (&timestamppb.Timestamp{Seconds: 100}).AsTime(),
			EndTime:        (&timestamppb.Timestamp{Seconds: 102}).AsTime(),
			BlameList:      testutil.CreateBlamelist(10),
		}
		assert.Loosely(t, datastore.Put(c, nsa), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		// Create suspect for nthsection
		nthSectionSuspect := &model.Suspect{
			GitilesCommit: buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Id:      "commit6",
			},
			ReviewUrl:          "http://this/is/review/url1",
			ReviewTitle:        "This is review title1",
			VerificationStatus: model.SuspectVerificationStatus_Vindicated,
			ParentAnalysis:     datastore.KeyForObj(c, nsa),
		}
		assert.Loosely(t, datastore.Put(c, nthSectionSuspect), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		// Create suspect for genai
		genaiSuspect := &model.Suspect{
			Type: model.SuspectType_GenAI,
			GitilesCommit: buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Id:      "commit7",
			},
			ReviewUrl:          "http://this/is/review/url2",
			ReviewTitle:        "This is review title2",
			VerificationStatus: model.SuspectVerificationStatus_Unverified,
			ParentAnalysis:     datastore.KeyForObj(c, genaiAnalysis),
			Justification:      "GenAI Justification",
			Score:              8,
		}
		assert.Loosely(t, datastore.Put(c, genaiSuspect), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		// Add culprit verification rerun build for suspect
		suspectRerunBuild := &model.CompileRerunBuild{
			Id: 8877665544332211,
			LuciBuild: model.LuciBuild{
				BuildId:    8877665544332211,
				Project:    "chromium",
				Bucket:     "findit",
				Builder:    "luci-bisection-single-revision",
				CreateTime: (&timestamppb.Timestamp{Seconds: 100}).AsTime(),
				StartTime:  (&timestamppb.Timestamp{Seconds: 101}).AsTime(),
				EndTime:    (&timestamppb.Timestamp{Seconds: 102}).AsTime(),
				Status:     buildbucketpb.Status_FAILURE,
				GitilesCommit: buildbucketpb.GitilesCommit{
					Host:    "host1",
					Project: "proj1",
					Ref:     "ref",
					Id:      "commit5",
				},
			},
		}
		assert.Loosely(t, datastore.Put(c, suspectRerunBuild), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		// Add culprit verification single rerun for suspect
		suspectSingleRerun := &model.SingleRerun{
			Analysis:   datastore.KeyForObj(c, compileFailureAnalysis),
			Suspect:    datastore.KeyForObj(c, suspect),
			RerunBuild: datastore.KeyForObj(c, suspectRerunBuild),
			Status:     pb.RerunStatus_RERUN_STATUS_FAILED,
			GitilesCommit: buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Ref:     "ref",
				Id:      "commit5",
			},
			CreateTime: (&timestamppb.Timestamp{Seconds: 100}).AsTime(),
			StartTime:  (&timestamppb.Timestamp{Seconds: 101}).AsTime(),
			EndTime:    (&timestamppb.Timestamp{Seconds: 102}).AsTime(),
			Type:       model.RerunBuildType_CulpritVerification,
			Priority:   100,
		}
		assert.Loosely(t, datastore.Put(c, suspectSingleRerun), should.BeNil)

		// Add culprit verification rerun build for parent of suspect
		parentRerunBuild := &model.CompileRerunBuild{
			Id: 7766554433221100,
			LuciBuild: model.LuciBuild{
				BuildId:    7766554433221100,
				Project:    "chromium",
				Bucket:     "findit",
				Builder:    "luci-bisection-single-revision",
				CreateTime: (&timestamppb.Timestamp{Seconds: 200}).AsTime(),
				StartTime:  (&timestamppb.Timestamp{Seconds: 201}).AsTime(),
				EndTime:    (&timestamppb.Timestamp{Seconds: 202}).AsTime(),
				Status:     buildbucketpb.Status_SUCCESS,
				GitilesCommit: buildbucketpb.GitilesCommit{
					Host:    "host1",
					Project: "proj1",
					Ref:     "ref",
					Id:      "commit6",
				},
			},
		}
		assert.Loosely(t, datastore.Put(c, parentRerunBuild), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		// Add culprit verification single rerun for parent of suspect
		parentSingleRerun := &model.SingleRerun{
			Analysis:   datastore.KeyForObj(c, compileFailureAnalysis),
			Suspect:    datastore.KeyForObj(c, suspect),
			RerunBuild: datastore.KeyForObj(c, parentRerunBuild),
			Status:     pb.RerunStatus_RERUN_STATUS_PASSED,
			GitilesCommit: buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Ref:     "ref",
				Id:      "commit6",
			},
			CreateTime: (&timestamppb.Timestamp{Seconds: 200}).AsTime(),
			StartTime:  (&timestamppb.Timestamp{Seconds: 201}).AsTime(),
			EndTime:    (&timestamppb.Timestamp{Seconds: 202}).AsTime(),
			Type:       model.RerunBuildType_CulpritVerification,
			Priority:   100,
		}
		assert.Loosely(t, datastore.Put(c, parentSingleRerun), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		// Create a separate GenAI analysis for the culprit suspect
		ga := &model.CompileGenAIAnalysis{
			ParentAnalysis: datastore.KeyForObj(c, compileFailureAnalysis),
		}
		assert.Loosely(t, datastore.Put(c, ga), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		// Update suspect's culprit verification results
		suspect.ParentAnalysis = datastore.KeyForObj(c, ga)
		suspect.VerificationStatus = model.SuspectVerificationStatus_ConfirmedCulprit
		suspect.SuspectRerunBuild = datastore.KeyForObj(c, suspectRerunBuild)
		suspect.ParentRerunBuild = datastore.KeyForObj(c, parentRerunBuild)
		assert.Loosely(t, datastore.Put(c, suspect), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		compileFailureAnalysis.VerifiedCulprits = []*datastore.Key{
			datastore.KeyForObj(c, suspect),
		}
		assert.Loosely(t, datastore.Put(c, compileFailureAnalysis), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		// nth section rerun
		rrBuild := &model.CompileRerunBuild{
			Id: 800999000,
		}
		assert.Loosely(t, datastore.Put(c, rrBuild), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		nthSectionRerun := &model.SingleRerun{
			Analysis:           datastore.KeyForObj(c, compileFailureAnalysis),
			NthSectionAnalysis: datastore.KeyForObj(c, nsa),
			Status:             pb.RerunStatus_RERUN_STATUS_PASSED,
			GitilesCommit: buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Ref:     "ref",
				Id:      "commit8",
			},
			RerunBuild: datastore.KeyForObj(c, rrBuild),
			CreateTime: (&timestamppb.Timestamp{Seconds: 300}).AsTime(),
			StartTime:  (&timestamppb.Timestamp{Seconds: 301}).AsTime(),
			EndTime:    (&timestamppb.Timestamp{Seconds: 302}).AsTime(),
			Type:       model.RerunBuildType_NthSection,
			Priority:   100,
		}

		assert.Loosely(t, datastore.Put(c, nthSectionRerun), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		req := &pb.QueryAnalysisRequest{
			BuildFailure: &pb.BuildFailure{
				FailedStepName: "compile",
				Bbid:           123,
			},
		}

		res, err := server.QueryAnalysis(c, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(res.Analyses), should.Equal(1))

		analysis := res.Analyses[0]
		assert.Loosely(t, analysis.Builder, should.Match(&buildbucketpb.BuilderID{
			Project: "chromium/test",
			Bucket:  "ci",
			Builder: "android",
		}))
		assert.Loosely(t, analysis.BuildFailureType, should.Equal(pb.BuildFailureType_COMPILE))
		assert.Loosely(t, len(analysis.Culprits), should.Equal(1))
		assert.Loosely(t, proto.Equal(analysis.Culprits[0], &pb.Culprit{
			Commit: &buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Id:      "commit5",
			},
			ReviewUrl:   "http://this/is/review/url",
			ReviewTitle: "This is review title",
			CulpritAction: []*pb.CulpritAction{
				{
					ActionType:  pb.CulpritActionType_CULPRIT_AUTO_REVERTED,
					RevertClUrl: "https://this/is/revert/review/url",
					ActionTime:  &timestamppb.Timestamp{Seconds: 200},
				},
			},
			VerificationDetails: &pb.SuspectVerificationDetails{
				Status: string(model.SuspectVerificationStatus_ConfirmedCulprit),
				SuspectRerun: &pb.SingleRerun{
					Bbid:      8877665544332211,
					StartTime: &timestamppb.Timestamp{Seconds: 101},
					EndTime:   &timestamppb.Timestamp{Seconds: 102},
					RerunResult: &pb.RerunResult{
						RerunStatus: pb.RerunStatus_RERUN_STATUS_FAILED,
					},
					Commit: &buildbucketpb.GitilesCommit{
						Host:    "host1",
						Project: "proj1",
						Ref:     "ref",
						Id:      "commit5",
					},
				},
				ParentRerun: &pb.SingleRerun{
					Bbid:      7766554433221100,
					StartTime: &timestamppb.Timestamp{Seconds: 201},
					EndTime:   &timestamppb.Timestamp{Seconds: 202},
					RerunResult: &pb.RerunResult{
						RerunStatus: pb.RerunStatus_RERUN_STATUS_PASSED,
					},
					Commit: &buildbucketpb.GitilesCommit{
						Host:    "host1",
						Project: "proj1",
						Ref:     "ref",
						Id:      "commit6",
					},
				},
			},
		}), should.BeTrue)

		nthSectionResult := analysis.NthSectionResult
		assert.Loosely(t, nthSectionResult, should.NotBeNil)
		assert.Loosely(t, proto.Equal(nthSectionResult.StartTime, &timestamppb.Timestamp{Seconds: 100}), should.BeTrue)
		assert.Loosely(t, proto.Equal(nthSectionResult.EndTime, &timestamppb.Timestamp{Seconds: 102}), should.BeTrue)
		assert.Loosely(t, nthSectionResult.Status, should.Equal(pb.AnalysisStatus_FOUND))
		assert.Loosely(t, nthSectionResult.Suspect, should.Match(&pb.NthSectionSuspect{
			GitilesCommit: &buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Id:      "commit6",
			},
			ReviewUrl:   "http://this/is/review/url1",
			ReviewTitle: "This is review title1",
			VerificationDetails: &pb.SuspectVerificationDetails{
				Status: string(model.SuspectVerificationStatus_Vindicated),
			},
			Commit: &buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Id:      "commit6",
			},
		}))

		assert.Loosely(t, nthSectionResult.RemainingNthSectionRange, should.Match(&pb.RegressionRange{
			LastPassed: &buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Ref:     "ref",
				Id:      "commit5",
			},
			FirstFailed: &buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Ref:     "ref",
				Id:      "commit5",
			},
		}))

		assert.Loosely(t, len(nthSectionResult.Reruns), should.Equal(3))

		assert.Loosely(t, nthSectionResult.Reruns[0], should.Match(&pb.SingleRerun{
			Bbid:      8877665544332211,
			StartTime: &timestamppb.Timestamp{Seconds: 101},
			EndTime:   &timestamppb.Timestamp{Seconds: 102},
			RerunResult: &pb.RerunResult{
				RerunStatus: pb.RerunStatus_RERUN_STATUS_FAILED,
			},
			Commit: &buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Ref:     "ref",
				Id:      "commit5",
			},
			Index: "5",
			Type:  "Culprit Verification",
		}))

		assert.Loosely(t, nthSectionResult.Reruns[1], should.Match(&pb.SingleRerun{
			Bbid:      7766554433221100,
			StartTime: &timestamppb.Timestamp{Seconds: 201},
			EndTime:   &timestamppb.Timestamp{Seconds: 202},
			RerunResult: &pb.RerunResult{
				RerunStatus: pb.RerunStatus_RERUN_STATUS_PASSED,
			},
			Commit: &buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Ref:     "ref",
				Id:      "commit6",
			},
			Index: "6",
			Type:  "Culprit Verification",
		}))

		assert.Loosely(t, nthSectionResult.Reruns[2], should.Match(&pb.SingleRerun{
			Bbid:      800999000,
			StartTime: &timestamppb.Timestamp{Seconds: 301},
			EndTime:   &timestamppb.Timestamp{Seconds: 302},
			RerunResult: &pb.RerunResult{
				RerunStatus: pb.RerunStatus_RERUN_STATUS_PASSED,
			},
			Commit: &buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Ref:     "ref",
				Id:      "commit8",
			},
			Index: "8",
			Type:  "NthSection",
		}))

		assert.Loosely(t, nthSectionResult.BlameList, should.Match(nsa.BlameList))

		genaiResult := analysis.GenAiResult
		assert.Loosely(t, genaiResult, should.NotBeNil)
		assert.Loosely(t, genaiResult.Suspect, should.NotBeNil)
		assert.Loosely(t, genaiResult.Suspect.Commit.Host, should.Equal("host1"))
		assert.Loosely(t, genaiResult.Suspect.Commit.Project, should.Equal("proj1"))
		assert.Loosely(t, genaiResult.Suspect.Commit.Id, should.Equal("commit7"))
		assert.Loosely(t, genaiResult.Suspect.ReviewUrl, should.Equal("http://this/is/review/url2"))
		assert.Loosely(t, genaiResult.Suspect.ReviewTitle, should.Equal("This is review title2"))
		assert.Loosely(t, genaiResult.Suspect.Justification, should.Equal("GenAI Justification"))
		assert.Loosely(t, genaiResult.Suspect.ConfidenceScore, should.Equal(8))
		assert.Loosely(t, genaiResult.Suspect.VerificationDetails.Status, should.Equal(string(model.SuspectVerificationStatus_Unverified)))
	})

	t.Run("Analysis found for generate_build_files", func(t *testing.T) {
		c := setupCtx()
		ctl := gomock.NewController(t)
		defer ctl.Finish()
		mc := buildbucket.NewMockedClient(authorizedCtx(c), ctl)
		c = mc.Ctx
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).
			Return(chromiumCIBuild(124), nil).Times(1)

		// Prepares datastore
		failedBuild := &model.LuciFailedBuild{
			Id:               124,
			BuildFailureType: pb.BuildFailureType_COMPILE,
		}
		assert.Loosely(t, datastore.Put(c, failedBuild), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		compileFailure := &model.CompileFailure{
			Id:    124,
			Build: datastore.KeyForObj(c, failedBuild),
		}
		assert.Loosely(t, datastore.Put(c, compileFailure), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		compileFailureAnalysis := &model.CompileFailureAnalysis{
			CompileFailure:     datastore.KeyForObj(c, compileFailure),
			FirstFailedBuildId: 124,
		}
		assert.Loosely(t, datastore.Put(c, compileFailureAnalysis), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		req := &pb.QueryAnalysisRequest{
			BuildFailure: &pb.BuildFailure{
				FailedStepName: "generate_build_files",
				Bbid:           124,
			},
		}

		res, err := server.QueryAnalysis(c, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(res.Analyses), should.Equal(1))
	})

	t.Run("Analysis found for a similar failure", func(t *testing.T) {
		c := setupCtx()
		ctl := gomock.NewController(t)
		defer ctl.Finish()
		mc := buildbucket.NewMockedClient(authorizedCtx(c), ctl)
		c = mc.Ctx
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).
			Return(chromiumCIBuild(123), nil).Times(1)

		// Prepares datastore
		basedFailedBuild := &model.LuciFailedBuild{
			Id: 122,
		}
		assert.Loosely(t, datastore.Put(c, basedFailedBuild), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		basedCompileFailure := &model.CompileFailure{
			Id:    122,
			Build: datastore.KeyForObj(c, basedFailedBuild),
		}
		assert.Loosely(t, datastore.Put(c, basedCompileFailure), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		failedBuild := &model.LuciFailedBuild{
			Id: 123,
		}
		assert.Loosely(t, datastore.Put(c, failedBuild), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		compileFailure := &model.CompileFailure{
			Id:               123,
			Build:            datastore.KeyForObj(c, failedBuild),
			MergedFailureKey: datastore.KeyForObj(c, basedCompileFailure),
		}
		assert.Loosely(t, datastore.Put(c, compileFailure), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		compileFailureAnalysis := &model.CompileFailureAnalysis{
			CompileFailure: datastore.KeyForObj(c, basedCompileFailure),
		}
		assert.Loosely(t, datastore.Put(c, compileFailureAnalysis), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		req := &pb.QueryAnalysisRequest{
			BuildFailure: &pb.BuildFailure{
				FailedStepName: "compile",
				Bbid:           123,
			},
		}

		res, err := server.QueryAnalysis(c, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(res.Analyses), should.Equal(1))

		t.Run("Denied caller cannot read merged analysis", func(t *testing.T) {
			deniedCtx := auth.WithState(c, &authtest.FakeState{
				Identity: "user:outsider@example.com",
			})
			mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(chromiumCIBuild(123), nil).Times(1)

			_, err := server.QueryAnalysis(deniedCtx, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.NotFound))
			assert.Loosely(t, status.Convert(err).Message(), should.Equal("build not found"))
		})
	})
}

func TestListAnalyses(t *testing.T) {
	t.Parallel()
	server := &AnalysesServer{ACL: mockCheckAccessAnalyses}

	// Set up context and AEAD so that page tokens can be generated
	c := memory.Use(context.Background())
	c = secrets.GeneratePrimaryTinkAEADForTest(c)
	testutil.UpdateIndices(c)

	// Prepares datastore
	failureAnalysis1 := &model.CompileFailureAnalysis{
		Id:         1,
		Project:    "chromium",
		CreateTime: (&timestamppb.Timestamp{Seconds: 100}).AsTime(),
	}
	failureAnalysis2 := &model.CompileFailureAnalysis{
		Id:         2,
		Project:    "chrome",
		CreateTime: (&timestamppb.Timestamp{Seconds: 102}).AsTime(),
	}
	failureAnalysis3 := &model.CompileFailureAnalysis{
		Id:         3,
		Project:    "chromium",
		CreateTime: (&timestamppb.Timestamp{Seconds: 101}).AsTime(),
	}
	failureAnalysis4 := &model.CompileFailureAnalysis{
		Id:         4,
		Project:    "chrome",
		CreateTime: (&timestamppb.Timestamp{Seconds: 103}).AsTime(),
	}
	failureAnalysis5 := &model.CompileFailureAnalysis{
		Id:         5,
		Project:    "",
		CreateTime: (&timestamppb.Timestamp{Seconds: 99}).AsTime(),
	}
	assert.Loosely(t, datastore.Put(c, failureAnalysis1), should.BeNil)
	assert.Loosely(t, datastore.Put(c, failureAnalysis2), should.BeNil)
	assert.Loosely(t, datastore.Put(c, failureAnalysis3), should.BeNil)
	assert.Loosely(t, datastore.Put(c, failureAnalysis4), should.BeNil)
	assert.Loosely(t, datastore.Put(c, failureAnalysis5), should.BeNil)
	datastore.GetTestable(c).CatchupIndexes()

	t.Run("Invalid page size", func(t *testing.T) {
		req := &pb.ListAnalysesRequest{
			PageSize: -5,
		}
		_, err := server.ListAnalyses(c, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
	})

	t.Run("Specifying page size is optional", func(t *testing.T) {
		req := &pb.ListAnalysesRequest{}
		res, err := server.ListAnalyses(c, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(res.Analyses), should.Equal(3))

		t.Run("Next page token is empty if there are no more analyses", func(t *testing.T) {
			assert.Loosely(t, res.NextPageToken, should.BeEmpty)
		})
	})

	t.Run("Filter by project chrome", func(t *testing.T) {
		req := &pb.ListAnalysesRequest{
			Project: "chrome",
		}
		res, err := server.ListAnalyses(c, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(res.Analyses), should.Equal(2))
		assert.Loosely(t, res.Analyses[0].AnalysisId, should.Equal(4))
		assert.Loosely(t, res.Analyses[1].AnalysisId, should.Equal(2))
	})

	t.Run("Filter by project chromium (includes legacy empty project)", func(t *testing.T) {
		req := &pb.ListAnalysesRequest{
			Project: "chromium",
		}
		res, err := server.ListAnalyses(c, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(res.Analyses), should.Equal(3))
		assert.Loosely(t, res.Analyses[0].AnalysisId, should.Equal(3))
		assert.Loosely(t, res.Analyses[1].AnalysisId, should.Equal(1))
		assert.Loosely(t, res.Analyses[2].AnalysisId, should.Equal(5))
	})

	t.Run("Response is limited by the page size", func(t *testing.T) {
		req := &pb.ListAnalysesRequest{
			Project:  "chromium",
			PageSize: 2,
		}
		res, err := server.ListAnalyses(c, req)
		assert.Loosely(t, err, should.BeNil)
		assert.That(t, len(res.Analyses), should.Equal(int(req.PageSize)))
		assert.Loosely(t, res.NextPageToken, should.NotEqual(""))

		t.Run("Returned analyses are sorted correctly", func(t *testing.T) {
			assert.Loosely(t, res.Analyses[0].AnalysisId, should.Equal(3))
			assert.Loosely(t, res.Analyses[1].AnalysisId, should.Equal(1))

			t.Run("Page token will get the next page of analyses", func(t *testing.T) {
				req = &pb.ListAnalysesRequest{
					Project:   "chromium",
					PageSize:  2,
					PageToken: res.NextPageToken,
				}
				res, err = server.ListAnalyses(c, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, len(res.Analyses), should.Equal(1))
				assert.Loosely(t, res.Analyses[0].AnalysisId, should.Equal(5))
			})
		})
	})
}

func TestGetAnalysisResultDatastoreQueries(t *testing.T) {
	t.Parallel()

	t.Run("rich_analysis_reuses_suspects_and_reruns", func(t *testing.T) {
		c := memory.Use(t.Context())
		testutil.UpdateIndices(c)

		failedBuild := &model.LuciFailedBuild{
			Id: 5001,
			LuciBuild: model.LuciBuild{
				Project: "chromium",
				Bucket:  "ci",
				Builder: "linux-rel",
			},
			BuildFailureType: pb.BuildFailureType_COMPILE,
		}
		assert.Loosely(t, datastore.Put(c, failedBuild), should.BeNil)

		compileFailure := &model.CompileFailure{
			Id:    5001,
			Build: datastore.KeyForObj(c, failedBuild),
		}
		assert.Loosely(t, datastore.Put(c, compileFailure), should.BeNil)

		cfa := &model.CompileFailureAnalysis{
			Id:             6001,
			Project:        "chromium",
			CompileFailure: datastore.KeyForObj(c, compileFailure),
			Status:         pb.AnalysisStatus_FOUND,
			RunStatus:      pb.AnalysisRunStatus_ENDED,
			CreateTime:     time.Unix(100, 0).UTC(),
			EndTime:        time.Unix(500, 0).UTC(),
			InitialRegressionRange: &pb.RegressionRange{
				FirstFailed: &buildbucketpb.GitilesCommit{
					Host:    "host1",
					Project: "proj1",
					Ref:     "refs/heads/main",
					Id:      "commit0",
				},
				LastPassed: &buildbucketpb.GitilesCommit{
					Host:    "host1",
					Project: "proj1",
					Ref:     "refs/heads/main",
					Id:      "commit9",
				},
			},
		}
		assert.Loosely(t, datastore.Put(c, cfa), should.BeNil)

		genaiAnalysis := &model.CompileGenAIAnalysis{
			ParentAnalysis: datastore.KeyForObj(c, cfa),
			Status:         pb.AnalysisStatus_FOUND,
			RunStatus:      pb.AnalysisRunStatus_ENDED,
			StartTime:      time.Unix(110, 0).UTC(),
			EndTime:        time.Unix(120, 0).UTC(),
		}
		nsa := &model.CompileNthSectionAnalysis{
			ParentAnalysis: datastore.KeyForObj(c, cfa),
			Status:         pb.AnalysisStatus_FOUND,
			RunStatus:      pb.AnalysisRunStatus_ENDED,
			StartTime:      time.Unix(110, 0).UTC(),
			EndTime:        time.Unix(200, 0).UTC(),
			BlameList:      testutil.CreateBlamelist(10),
		}
		assert.Loosely(t, datastore.Put(c, genaiAnalysis, nsa), should.BeNil)

		genaiSuspectRerunBuild := &model.CompileRerunBuild{Id: 9001}
		genaiParentRerunBuild := &model.CompileRerunBuild{Id: 9002}
		nsaSuspectRerunBuild := &model.CompileRerunBuild{Id: 9003}
		nsaParentRerunBuild := &model.CompileRerunBuild{Id: 9004}
		nsaBisectRerunBuild := &model.CompileRerunBuild{Id: 9005}
		assert.Loosely(t, datastore.Put(
			c,
			genaiSuspectRerunBuild,
			genaiParentRerunBuild,
			nsaSuspectRerunBuild,
			nsaParentRerunBuild,
			nsaBisectRerunBuild,
		), should.BeNil)

		genaiSuspect := &model.Suspect{
			Type: model.SuspectType_GenAI,
			GitilesCommit: buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Id:      "commit5",
			},
			ReviewUrl:          "https://review/genai",
			ReviewTitle:        "GenAI CL",
			Justification:      "Modified failing file",
			Score:              9,
			VerificationStatus: model.SuspectVerificationStatus_ConfirmedCulprit,
			ParentAnalysis:     datastore.KeyForObj(c, genaiAnalysis),
			SuspectRerunBuild:  datastore.KeyForObj(c, genaiSuspectRerunBuild),
			ParentRerunBuild:   datastore.KeyForObj(c, genaiParentRerunBuild),
		}
		nsaSuspect := &model.Suspect{
			Type: model.SuspectType_NthSection,
			GitilesCommit: buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Id:      "commit4",
			},
			ReviewUrl:          "https://review/nsa",
			ReviewTitle:        "NthSection CL",
			VerificationStatus: model.SuspectVerificationStatus_ConfirmedCulprit,
			ParentAnalysis:     datastore.KeyForObj(c, nsa),
			SuspectRerunBuild:  datastore.KeyForObj(c, nsaSuspectRerunBuild),
			ParentRerunBuild:   datastore.KeyForObj(c, nsaParentRerunBuild),
		}
		assert.Loosely(t, datastore.Put(c, genaiSuspect, nsaSuspect), should.BeNil)

		nsa.Suspect = datastore.KeyForObj(c, nsaSuspect)
		cfa.VerifiedCulprits = []*datastore.Key{
			datastore.KeyForObj(c, genaiSuspect),
			datastore.KeyForObj(c, nsaSuspect),
		}
		assert.Loosely(t, datastore.Put(c, nsa, cfa), should.BeNil)

		// Put two SingleReruns for genaiSuspectRerunBuild to verify the latest
		// start_time wins (matching GetLastRerunForRerunBuild).
		reruns := []*model.SingleRerun{
			{
				Analysis:   datastore.KeyForObj(c, cfa),
				Suspect:    datastore.KeyForObj(c, genaiSuspect),
				RerunBuild: datastore.KeyForObj(c, genaiSuspectRerunBuild),
				Status:     pb.RerunStatus_RERUN_STATUS_INFRA_FAILED,
				GitilesCommit: buildbucketpb.GitilesCommit{
					Host:    "host1",
					Project: "proj1",
					Ref:     "refs/heads/main",
					Id:      "commit5",
				},
				StartTime: time.Unix(200, 0).UTC(),
				EndTime:   time.Unix(210, 0).UTC(),
				Type:      model.RerunBuildType_CulpritVerification,
			},
			{
				Analysis:   datastore.KeyForObj(c, cfa),
				Suspect:    datastore.KeyForObj(c, genaiSuspect),
				RerunBuild: datastore.KeyForObj(c, genaiSuspectRerunBuild),
				Status:     pb.RerunStatus_RERUN_STATUS_FAILED,
				GitilesCommit: buildbucketpb.GitilesCommit{
					Host:    "host1",
					Project: "proj1",
					Ref:     "refs/heads/main",
					Id:      "commit5",
				},
				StartTime: time.Unix(220, 0).UTC(),
				EndTime:   time.Unix(230, 0).UTC(),
				Type:      model.RerunBuildType_CulpritVerification,
			},
			{
				Analysis:   datastore.KeyForObj(c, cfa),
				Suspect:    datastore.KeyForObj(c, genaiSuspect),
				RerunBuild: datastore.KeyForObj(c, genaiParentRerunBuild),
				Status:     pb.RerunStatus_RERUN_STATUS_PASSED,
				GitilesCommit: buildbucketpb.GitilesCommit{
					Host:    "host1",
					Project: "proj1",
					Ref:     "refs/heads/main",
					Id:      "commit6",
				},
				StartTime: time.Unix(240, 0).UTC(),
				EndTime:   time.Unix(250, 0).UTC(),
				Type:      model.RerunBuildType_CulpritVerification,
			},
			{
				Analysis:   datastore.KeyForObj(c, cfa),
				Suspect:    datastore.KeyForObj(c, nsaSuspect),
				RerunBuild: datastore.KeyForObj(c, nsaSuspectRerunBuild),
				Status:     pb.RerunStatus_RERUN_STATUS_FAILED,
				GitilesCommit: buildbucketpb.GitilesCommit{
					Host:    "host1",
					Project: "proj1",
					Ref:     "refs/heads/main",
					Id:      "commit4",
				},
				StartTime: time.Unix(260, 0).UTC(),
				EndTime:   time.Unix(270, 0).UTC(),
				Type:      model.RerunBuildType_CulpritVerification,
			},
			{
				Analysis:   datastore.KeyForObj(c, cfa),
				Suspect:    datastore.KeyForObj(c, nsaSuspect),
				RerunBuild: datastore.KeyForObj(c, nsaParentRerunBuild),
				Status:     pb.RerunStatus_RERUN_STATUS_PASSED,
				GitilesCommit: buildbucketpb.GitilesCommit{
					Host:    "host1",
					Project: "proj1",
					Ref:     "refs/heads/main",
					Id:      "commit5",
				},
				StartTime: time.Unix(280, 0).UTC(),
				EndTime:   time.Unix(290, 0).UTC(),
				Type:      model.RerunBuildType_CulpritVerification,
			},
			{
				Analysis:           datastore.KeyForObj(c, cfa),
				NthSectionAnalysis: datastore.KeyForObj(c, nsa),
				RerunBuild:         datastore.KeyForObj(c, nsaBisectRerunBuild),
				Status:             pb.RerunStatus_RERUN_STATUS_PASSED,
				GitilesCommit: buildbucketpb.GitilesCommit{
					Host:    "host1",
					Project: "proj1",
					Ref:     "refs/heads/main",
					Id:      "commit8",
				},
				StartTime: time.Unix(300, 0).UTC(),
				EndTime:   time.Unix(310, 0).UTC(),
				Type:      model.RerunBuildType_NthSection,
			},
		}
		assert.Loosely(t, datastore.Put(c, reruns), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		countedCtx, counter := count.FilterRDS(c)
		res, err := GetAnalysisResult(countedCtx, cfa)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Builder, should.Match(&buildbucketpb.BuilderID{
			Project: "chromium",
			Bucket:  "ci",
			Builder: "linux-rel",
		}))
		assert.Loosely(t, res.BuildFailureType, should.Equal(pb.BuildFailureType_COMPILE))
		assert.Loosely(t, res.GenAiResult, should.NotBeNil)
		assert.Loosely(t, res.GenAiResult.Suspect, should.NotBeNil)
		assert.Loosely(t, res.GenAiResult.Suspect.VerificationDetails.SuspectRerun.RerunResult.RerunStatus,
			should.Equal(pb.RerunStatus_RERUN_STATUS_FAILED))
		assert.Loosely(t, res.GenAiResult.Suspect.VerificationDetails.SuspectRerun.StartTime.AsTime(),
			should.Match(time.Unix(220, 0).UTC()))
		assert.Loosely(t, len(res.Culprits), should.Equal(2))
		assert.Loosely(t, res.Culprits[0].ReviewUrl, should.Equal("https://review/genai"))
		assert.Loosely(t, res.Culprits[0].VerificationDetails.SuspectRerun.Bbid, should.Equal(9001))
		assert.Loosely(t, res.Culprits[0].VerificationDetails.ParentRerun.Bbid, should.Equal(9002))
		assert.Loosely(t, res.Culprits[1].ReviewUrl, should.Equal("https://review/nsa"))
		assert.Loosely(t, res.Culprits[1].VerificationDetails.SuspectRerun.Bbid, should.Equal(9003))
		assert.Loosely(t, res.Culprits[1].VerificationDetails.ParentRerun.Bbid, should.Equal(9004))
		assert.Loosely(t, res.NthSectionResult, should.NotBeNil)
		assert.Loosely(t, res.NthSectionResult.Suspect, should.NotBeNil)
		assert.Loosely(t, res.NthSectionResult.Suspect.ReviewUrl, should.Equal("https://review/nsa"))
		assert.Loosely(t, res.NthSectionResult.Suspect.VerificationDetails.SuspectRerun.Bbid, should.Equal(9003))
		assert.Loosely(t, len(res.NthSectionResult.Reruns), should.Equal(6))

		// At most 1 GetMulti (LuciFailedBuild) + 4 RunQuery (GenAI, NthSection, Suspects, SingleReruns).
		assert.Loosely(t, counter.GetMulti.Total(), should.Equal(int64(1)))
		assert.Loosely(t, counter.RunQuery.Total(), should.BeLessThanOrEqual(int64(4)))
	})

	t.Run("fallback_mixed_culprits_external_nsa_suspect_and_uncached_rerun", func(t *testing.T) {
		c := memory.Use(t.Context())
		testutil.UpdateIndices(c)

		otherAnalysis := &model.CompileFailureAnalysis{Id: 7000}
		cfa := &model.CompileFailureAnalysis{
			Id:         7001,
			Project:    "chromium",
			CreateTime: time.Unix(100, 0).UTC(),
			InitialRegressionRange: &pb.RegressionRange{
				FirstFailed: &buildbucketpb.GitilesCommit{Host: "host1", Project: "proj1", Ref: "refs/heads/main", Id: "commit0"},
				LastPassed:  &buildbucketpb.GitilesCommit{Host: "host1", Project: "proj1", Ref: "refs/heads/main", Id: "commit3"},
			},
		}
		assert.Loosely(t, datastore.Put(c, otherAnalysis, cfa), should.BeNil)

		localGenAI := &model.CompileGenAIAnalysis{ParentAnalysis: datastore.KeyForObj(c, cfa)}
		otherGenAI := &model.CompileGenAIAnalysis{ParentAnalysis: datastore.KeyForObj(c, otherAnalysis)}
		otherNSA := &model.CompileNthSectionAnalysis{ParentAnalysis: datastore.KeyForObj(c, otherAnalysis)}
		nsa := &model.CompileNthSectionAnalysis{
			ParentAnalysis: datastore.KeyForObj(c, cfa),
			Status:         pb.AnalysisStatus_FOUND,
			BlameList:      testutil.CreateBlamelist(4),
		}
		assert.Loosely(t, datastore.Put(c, localGenAI, otherGenAI, otherNSA, nsa), should.BeNil)

		// Do not store CompileRerunBuild in Datastore to confirm the cache-miss
		// fallback matches cache hits by not fetching CompileRerunBuild.
		rerunBuildKey := datastore.MakeKey(c, "CompileRerunBuild", 9101)
		// SingleRerun belongs to otherAnalysis, so it misses cfa's rerun cache.
		singleRerun := &model.SingleRerun{
			Analysis:   datastore.KeyForObj(c, otherAnalysis),
			RerunBuild: rerunBuildKey,
			Status:     pb.RerunStatus_RERUN_STATUS_FAILED,
			StartTime:  time.Unix(150, 0).UTC(),
			EndTime:    time.Unix(160, 0).UTC(),
			GitilesCommit: buildbucketpb.GitilesCommit{
				Host:    "host1",
				Project: "proj1",
				Id:      "commit-ext",
			},
		}
		assert.Loosely(t, datastore.Put(c, singleRerun), should.BeNil)

		extSuspect1 := &model.Suspect{
			ParentAnalysis:     datastore.KeyForObj(c, otherGenAI),
			ReviewUrl:          "https://review/external-1",
			VerificationStatus: model.SuspectVerificationStatus_ConfirmedCulprit,
			SuspectRerunBuild:  rerunBuildKey,
		}
		localSuspect := &model.Suspect{
			ParentAnalysis:     datastore.KeyForObj(c, localGenAI),
			ReviewUrl:          "https://review/local",
			VerificationStatus: model.SuspectVerificationStatus_ConfirmedCulprit,
		}
		extSuspect2 := &model.Suspect{
			ParentAnalysis:     datastore.KeyForObj(c, otherGenAI),
			ReviewUrl:          "https://review/external-2",
			VerificationStatus: model.SuspectVerificationStatus_ConfirmedCulprit,
		}
		extNSASuspect := &model.Suspect{
			ParentAnalysis:     datastore.KeyForObj(c, otherNSA),
			ReviewUrl:          "https://review/external-nsa",
			VerificationStatus: model.SuspectVerificationStatus_Vindicated,
		}
		assert.Loosely(t, datastore.Put(c, extSuspect1, localSuspect, extSuspect2, extNSASuspect), should.BeNil)

		// Interleave external and cached suspects to verify VerifiedCulprits ordering.
		cfa.VerifiedCulprits = []*datastore.Key{
			datastore.KeyForObj(c, extSuspect1),
			datastore.KeyForObj(c, localSuspect),
			datastore.KeyForObj(c, extSuspect2),
		}
		nsa.Suspect = datastore.KeyForObj(c, extNSASuspect)
		assert.Loosely(t, datastore.Put(c, cfa, nsa), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		res, err := GetAnalysisResult(c, cfa)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(res.Culprits), should.Equal(3))
		assert.Loosely(t, res.Culprits[0].ReviewUrl, should.Equal("https://review/external-1"))
		assert.Loosely(t, res.Culprits[0].VerificationDetails.SuspectRerun.Bbid, should.Equal(9101))
		assert.Loosely(t, res.Culprits[0].VerificationDetails.SuspectRerun.RerunResult.RerunStatus,
			should.Equal(pb.RerunStatus_RERUN_STATUS_FAILED))
		assert.Loosely(t, res.Culprits[1].ReviewUrl, should.Equal("https://review/local"))
		assert.Loosely(t, res.Culprits[2].ReviewUrl, should.Equal("https://review/external-2"))
		assert.Loosely(t, res.NthSectionResult, should.NotBeNil)
		assert.Loosely(t, res.NthSectionResult.Suspect, should.NotBeNil)
		assert.Loosely(t, res.NthSectionResult.Suspect.ReviewUrl, should.Equal("https://review/external-nsa"))
	})

	t.Run("nthsection_nil_suspect_key_uses_parent_lookup", func(t *testing.T) {
		c := memory.Use(t.Context())
		testutil.UpdateIndices(c)

		cfa := &model.CompileFailureAnalysis{
			Id:         7002,
			Project:    "chromium",
			CreateTime: time.Unix(100, 0).UTC(),
			InitialRegressionRange: &pb.RegressionRange{
				FirstFailed: &buildbucketpb.GitilesCommit{Host: "host1", Project: "proj1", Ref: "refs/heads/main", Id: "commit0"},
				LastPassed:  &buildbucketpb.GitilesCommit{Host: "host1", Project: "proj1", Ref: "refs/heads/main", Id: "commit3"},
			},
		}
		assert.Loosely(t, datastore.Put(c, cfa), should.BeNil)

		nsa := &model.CompileNthSectionAnalysis{
			ParentAnalysis: datastore.KeyForObj(c, cfa),
			Status:         pb.AnalysisStatus_FOUND,
			BlameList:      testutil.CreateBlamelist(4),
			// Leave Suspect nil to exercise the suspectsByParent lookup branch.
		}
		assert.Loosely(t, datastore.Put(c, nsa), should.BeNil)

		nsaSuspect := &model.Suspect{
			Type:               model.SuspectType_NthSection,
			ParentAnalysis:     datastore.KeyForObj(c, nsa),
			ReviewUrl:          "https://review/nsa-child",
			VerificationStatus: model.SuspectVerificationStatus_Unverified,
		}
		assert.Loosely(t, datastore.Put(c, nsaSuspect), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		countedCtx, counter := count.FilterRDS(c)
		res, err := GetAnalysisResult(countedCtx, cfa)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.NthSectionResult, should.NotBeNil)
		assert.Loosely(t, res.NthSectionResult.Suspect, should.NotBeNil)
		assert.Loosely(t, res.NthSectionResult.Suspect.ReviewUrl, should.Equal("https://review/nsa-child"))
		assert.Loosely(t, counter.GetMulti.Total(), should.Equal(int64(0)))
		assert.Loosely(t, counter.RunQuery.Total(), should.BeLessThanOrEqual(int64(4)))
	})
}

func TestListAnalysesDatastoreQueries(t *testing.T) {
	t.Parallel()

	c := memory.Use(t.Context())
	c = secrets.GeneratePrimaryTinkAEADForTest(c)
	testutil.UpdateIndices(c)
	server := &AnalysesServer{ACL: mockCheckAccessAnalyses}

	putFixture := func(analysisID, bbid, rerunBBID int64, createSec int64, reviewURL string, build *model.LuciFailedBuild) {
		t.Helper()
		if build != nil {
			assert.Loosely(t, datastore.Put(c, build), should.BeNil)
		}
		cf := &model.CompileFailure{
			Id:    bbid,
			Build: datastore.MakeKey(c, "LuciFailedBuild", bbid),
		}
		assert.Loosely(t, datastore.Put(c, cf), should.BeNil)

		cfa := &model.CompileFailureAnalysis{
			Id:             analysisID,
			Project:        "chromium",
			CompileFailure: datastore.KeyForObj(c, cf),
			CreateTime:     time.Unix(createSec, 0).UTC(),
			Status:         pb.AnalysisStatus_FOUND,
			RunStatus:      pb.AnalysisRunStatus_ENDED,
			InitialRegressionRange: &pb.RegressionRange{
				FirstFailed: &buildbucketpb.GitilesCommit{Host: "h", Project: "p", Ref: "r", Id: "commit0"},
				LastPassed:  &buildbucketpb.GitilesCommit{Host: "h", Project: "p", Ref: "r", Id: "commit3"},
			},
		}
		assert.Loosely(t, datastore.Put(c, cfa), should.BeNil)

		ga := &model.CompileGenAIAnalysis{ParentAnalysis: datastore.KeyForObj(c, cfa), Status: pb.AnalysisStatus_FOUND}
		nsa := &model.CompileNthSectionAnalysis{
			ParentAnalysis: datastore.KeyForObj(c, cfa),
			Status:         pb.AnalysisStatus_FOUND,
			BlameList:      testutil.CreateBlamelist(4),
		}
		assert.Loosely(t, datastore.Put(c, ga, nsa), should.BeNil)

		rerunBuild := &model.CompileRerunBuild{Id: rerunBBID}
		assert.Loosely(t, datastore.Put(c, rerunBuild), should.BeNil)

		suspect := &model.Suspect{
			Type:               model.SuspectType_GenAI,
			ParentAnalysis:     datastore.KeyForObj(c, ga),
			ReviewUrl:          reviewURL,
			VerificationStatus: model.SuspectVerificationStatus_ConfirmedCulprit,
			SuspectRerunBuild:  datastore.KeyForObj(c, rerunBuild),
		}
		assert.Loosely(t, datastore.Put(c, suspect), should.BeNil)

		cfa.VerifiedCulprits = []*datastore.Key{datastore.KeyForObj(c, suspect)}
		assert.Loosely(t, datastore.Put(c, cfa), should.BeNil)

		assert.Loosely(t, datastore.Put(c, &model.SingleRerun{
			Analysis:   datastore.KeyForObj(c, cfa),
			Suspect:    datastore.KeyForObj(c, suspect),
			RerunBuild: datastore.KeyForObj(c, rerunBuild),
			Status:     pb.RerunStatus_RERUN_STATUS_FAILED,
			StartTime:  time.Unix(createSec+100, 0).UTC(),
			EndTime:    time.Unix(createSec+110, 0).UTC(),
			GitilesCommit: buildbucketpb.GitilesCommit{
				Host:    "h",
				Project: "p",
				Ref:     "r",
				Id:      "commit1",
			},
			Type: model.RerunBuildType_CulpritVerification,
		}), should.BeNil)
	}

	putFixture(8101, 8001, 9201, 101, "https://review/1", &model.LuciFailedBuild{
		Id:               8001,
		LuciBuild:        model.LuciBuild{Project: "chromium", Bucket: "ci", Builder: "builder-1"},
		BuildFailureType: pb.BuildFailureType_COMPILE,
	})
	putFixture(8102, 8002, 9202, 102, "https://review/2", &model.LuciFailedBuild{
		Id:               8002,
		LuciBuild:        model.LuciBuild{Project: "chromium", Bucket: "ci", Builder: "builder-2"},
		BuildFailureType: pb.BuildFailureType_COMPILE,
	})
	putFixture(8103, 8003, 9203, 103, "https://review/3", &model.LuciFailedBuild{
		Id:               8003,
		LuciBuild:        model.LuciBuild{Project: "chromium", Bucket: "ci", Builder: "builder-3"},
		BuildFailureType: pb.BuildFailureType_COMPILE,
	})
	// Omit LuciFailedBuild for 8104 to verify missing builds do not fail the batch.
	putFixture(8104, 8004, 9204, 104, "https://review/4", nil)
	datastore.GetTestable(c).CatchupIndexes()

	countedCtx, counter := count.FilterRDS(c)
	res, err := server.ListAnalyses(countedCtx, &pb.ListAnalysesRequest{
		Project:  "chromium",
		PageSize: 10,
	})
	assert.Loosely(t, err, should.BeNil)
	assert.Loosely(t, len(res.Analyses), should.Equal(4))

	// Results are ordered by -create_time (ids 8104, 8103, 8102, 8101).
	assert.Loosely(t, res.Analyses[0].AnalysisId, should.Equal(8104))
	assert.Loosely(t, res.Analyses[0].Builder, should.BeNil)
	assert.Loosely(t, res.Analyses[1].AnalysisId, should.Equal(8103))
	assert.Loosely(t, res.Analyses[1].Builder.Builder, should.Equal("builder-3"))
	assert.Loosely(t, res.Analyses[1].Culprits[0].ReviewUrl, should.Equal("https://review/3"))
	assert.Loosely(t, res.Analyses[1].Culprits[0].VerificationDetails.SuspectRerun.Bbid, should.Equal(9203))
	assert.Loosely(t, res.Analyses[1].GenAiResult.Suspect.ReviewUrl, should.Equal("https://review/3"))
	assert.Loosely(t, res.Analyses[1].NthSectionResult, should.NotBeNil)

	// 1 batched GetMulti for all LuciFailedBuilds across the page.
	assert.Loosely(t, counter.GetMulti.Total(), should.Equal(int64(1)))
	// At most 1 page query + 4 queries (GenAI, NthSection, Suspects, SingleReruns) * 4 analyses = 17.
	assert.Loosely(t, counter.RunQuery.Total(), should.BeLessThanOrEqual(int64(17)))
}

func TestValidateListAnalysesRequest(t *testing.T) {
	t.Parallel()
	t.Run("Empty project", func(t *testing.T) {
		req := &pb.ListAnalysesRequest{
			Project: "",
		}
		err := validateListAnalysesRequest(req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err.Error(), should.ContainSubstring("project must not be empty"))
	})

	t.Run("Invalid page size", func(t *testing.T) {
		req := &pb.ListAnalysesRequest{
			Project:  "chromium",
			PageSize: -5,
		}
		err := validateListAnalysesRequest(req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err.Error(), should.ContainSubstring("Page size can't be negative"))
	})

	t.Run("Valid request", func(t *testing.T) {
		req := &pb.ListAnalysesRequest{
			Project:  "chromium",
			PageSize: 10,
		}
		err := validateListAnalysesRequest(req)
		assert.Loosely(t, err, should.BeNil)
	})
}

func TestListTestAnalyses(t *testing.T) {
	t.Parallel()
	server := &AnalysesServer{ACL: mockCheckAccessAnalyses}

	// Set up context and AEAD so that page tokens can be generated
	ctx := memory.Use(context.Background())
	ctx = secrets.GeneratePrimaryTinkAEADForTest(ctx)
	testutil.UpdateIndices(ctx)

	// Prepares datastore
	for i := 1; i < 5; i++ {
		tfa := testutil.CreateTestFailureAnalysis(ctx, t, &testutil.TestFailureAnalysisCreationOption{
			ID:             int64(i),
			CreateTime:     time.Unix(int64(100+i), 0).UTC(),
			TestFailureKey: datastore.MakeKey(ctx, "TestFailure", i),
		})
		testutil.CreateTestFailure(ctx, t, &testutil.TestFailureCreationOption{
			ID:        int64(i),
			Analysis:  tfa,
			IsPrimary: true,
		})
	}

	t.Run("Empty project", func(t *testing.T) {
		req := &pb.ListTestAnalysesRequest{
			PageSize: 3,
		}
		_, err := server.ListTestAnalyses(ctx, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
	})

	t.Run("Invalid page size", func(t *testing.T) {
		req := &pb.ListTestAnalysesRequest{
			Project:  "chromium",
			PageSize: -5,
		}
		_, err := server.ListTestAnalyses(ctx, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
	})

	t.Run("Specifying page size is optional", func(t *testing.T) {
		req := &pb.ListTestAnalysesRequest{
			Project: "chromium",
		}
		res, err := server.ListTestAnalyses(ctx, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(res.Analyses), should.Equal(4))
		assert.Loosely(t, res.NextPageToken, should.BeEmpty)
	})

	t.Run("Response is limited by the page size", func(t *testing.T) {
		req := &pb.ListTestAnalysesRequest{
			Project:  "chromium",
			PageSize: 3,
		}
		res, err := server.ListTestAnalyses(ctx, req)
		assert.Loosely(t, err, should.BeNil)
		assert.That(t, len(res.Analyses), should.Equal(int(req.PageSize)))
		assert.Loosely(t, res.NextPageToken, should.NotEqual(""))
		assert.Loosely(t, res.Analyses[0].AnalysisId, should.Equal(4))
		assert.Loosely(t, res.Analyses[1].AnalysisId, should.Equal(3))
		assert.Loosely(t, res.Analyses[2].AnalysisId, should.Equal(2))

		// Next page.
		req = &pb.ListTestAnalysesRequest{
			Project:   "chromium",
			PageSize:  3,
			PageToken: res.NextPageToken,
		}
		res, err = server.ListTestAnalyses(ctx, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(res.Analyses), should.Equal(1))
		assert.Loosely(t, res.Analyses[0].AnalysisId, should.Equal(1))
	})
}

func TestGetTestAnalyses(t *testing.T) {
	t.Parallel()
	server := &AnalysesServer{ACL: mockCheckAccessAnalyses}

	// Set up context and AEAD so that page tokens can be generated
	ctx := memory.Use(context.Background())
	ctx = secrets.GeneratePrimaryTinkAEADForTest(ctx)
	testutil.UpdateIndices(ctx)

	tfa := testutil.CreateTestFailureAnalysis(ctx, t, &testutil.TestFailureAnalysisCreationOption{
		ID:             int64(100),
		CreateTime:     time.Unix(int64(100), 0).UTC(),
		TestFailureKey: datastore.MakeKey(ctx, "TestFailure", 100),
	})
	testutil.CreateTestFailure(ctx, t, &testutil.TestFailureCreationOption{
		ID:        int64(100),
		Analysis:  tfa,
		IsPrimary: true,
		TestID:    "testID",
		StartHour: time.Unix(int64(100), 0).UTC(),
	})

	t.Run("Invalid analysis_id", func(t *testing.T) {
		req := &pb.GetTestAnalysisRequest{
			AnalysisId: 0,
		}
		_, err := server.GetTestAnalysis(ctx, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))

		req = &pb.GetTestAnalysisRequest{
			AnalysisId: -5,
		}
		_, err = server.GetTestAnalysis(ctx, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
	})

	t.Run("Not found", func(t *testing.T) {
		req := &pb.GetTestAnalysisRequest{
			AnalysisId: 101,
		}
		_, err := server.GetTestAnalysis(ctx, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.NotFound))
	})

	t.Run("Found", func(t *testing.T) {
		req := &pb.GetTestAnalysisRequest{
			AnalysisId: 100,
		}
		res, err := server.GetTestAnalysis(ctx, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match(&pb.TestAnalysis{
			AnalysisId: 100,
			Builder: &buildbucketpb.BuilderID{
				Project: "chromium",
				Bucket:  "bucket",
				Builder: "builder",
			},
			SampleBbid:  8000,
			CreatedTime: timestamppb.New(time.Unix(100, 0).UTC()),
			StartCommit: &buildbucketpb.GitilesCommit{},
			EndCommit:   &buildbucketpb.GitilesCommit{},
			TestFailures: []*pb.TestFailure{
				{
					TestId:    "testID",
					IsPrimary: true,
					Variant:   &pb.Variant{},
					StartHour: timestamppb.New(time.Unix(100, 0).UTC()),
				},
			},
		}))
	})
}

func TestBatchGetTestAnalyses(t *testing.T) {
	t.Parallel()
	server := &AnalysesServer{ACL: mockCheckAccessAnalyses, LUCIAnalysisHost: "fake-host"}

	setup := func() (context.Context, *analysis.FakeTestVariantBranchesClient) {
		ctx := memory.Use(context.Background())
		testutil.UpdateIndices(ctx)
		fakeAnalysisClient := &analysis.FakeTestVariantBranchesClient{}
		ctx = analysis.UseFakeClient(ctx, fakeAnalysisClient)
		return ctx, fakeAnalysisClient
	}

	t.Run("invalid request", func(t *testing.T) {
		t.Run("missing project", func(t *testing.T) {
			ctx, _ := setup()
			req := &pb.BatchGetTestAnalysesRequest{
				TestFailures: []*pb.BatchGetTestAnalysesRequest_TestFailureIdentifier{},
			}
			_, err := server.BatchGetTestAnalyses(ctx, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err.Error(), should.ContainSubstring("project: unspecified"))
		})
		t.Run("missing test failures", func(t *testing.T) {
			ctx, _ := setup()
			req := &pb.BatchGetTestAnalysesRequest{
				Project:      "chromium",
				TestFailures: []*pb.BatchGetTestAnalysesRequest_TestFailureIdentifier{},
			}
			_, err := server.BatchGetTestAnalyses(ctx, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err.Error(), should.ContainSubstring("test_failures: unspecified"))
		})

		t.Run("missing test id", func(t *testing.T) {
			ctx, _ := setup()
			req := &pb.BatchGetTestAnalysesRequest{
				Project:      "chromium",
				TestFailures: []*pb.BatchGetTestAnalysesRequest_TestFailureIdentifier{{}},
			}
			_, err := server.BatchGetTestAnalyses(ctx, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err.Error(), should.ContainSubstring("test_variants[0]: test_id: unspecified"))
		})

		t.Run("invalid variant hash", func(t *testing.T) {
			ctx, _ := setup()
			req := &pb.BatchGetTestAnalysesRequest{
				Project: "chromium",
				TestFailures: []*pb.BatchGetTestAnalysesRequest_TestFailureIdentifier{{
					TestId:      "testid",
					VariantHash: "randomstring",
					RefHash:     "randomstring",
				}},
			}
			_, err := server.BatchGetTestAnalyses(ctx, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err.Error(), should.ContainSubstring("test_variants[0].variant_hash"))
		})

		t.Run("invalid source position", func(t *testing.T) {
			ctx, _ := setup()
			req := &pb.BatchGetTestAnalysesRequest{
				Project: "chromium",
				TestFailures: []*pb.BatchGetTestAnalysesRequest_TestFailureIdentifier{{
					TestId:         "testid",
					VariantHash:    "aaaaaaaaaaaaaaa",
					RefHash:        "aaaaaaaaaaaaaaa",
					SourcePosition: -1,
				}},
			}
			_, err := server.BatchGetTestAnalyses(ctx, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err.Error(), should.ContainSubstring("test_variants[0]: source_position: must not be negative"))
		})
	})

	t.Run("valid request", func(t *testing.T) {
		setupValid := func(t *testing.T) (context.Context, *analysis.FakeTestVariantBranchesClient, []*pb.BatchGetTestAnalysesRequest_TestFailureIdentifier) {
			t.Helper()
			ctx, fakeAnalysisClient := setup()
			testFailureInRequest := []*pb.BatchGetTestAnalysesRequest_TestFailureIdentifier{}
			for i := 1; i < 6; i++ {
				tfa := testutil.CreateTestFailureAnalysis(ctx, t, &testutil.TestFailureAnalysisCreationOption{
					ID:             int64(100 + i),
					CreateTime:     time.Unix(int64(100), 0).UTC(),
					TestFailureKey: datastore.MakeKey(ctx, "TestFailure", 100+i),
				})
				// Create the most recent test failure.
				testutil.CreateTestFailure(ctx, t, &testutil.TestFailureCreationOption{
					ID:            int64(100 + i),
					Analysis:      tfa,
					TestID:        "testid" + fmt.Sprint(i),
					VariantHash:   "aaaaaaaaaaaaaaa" + fmt.Sprint(i),
					RefHash:       "bbbbbbbbbbbbbbb" + fmt.Sprint(i),
					StartPosition: 101,
					EndPosition:   110,
					IsPrimary:     true,
					StartHour:     time.Unix(int64(99), 0).UTC(),
					IsDiverged:    i == 5, // TestFailure 105 is diverged.
				})
				// Create another less recent test failure.
				testutil.CreateTestFailure(ctx, t, &testutil.TestFailureCreationOption{
					ID:            int64(1000 + i),
					TestID:        "testid" + fmt.Sprint(i),
					VariantHash:   "aaaaaaaaaaaaaaa" + fmt.Sprint(i),
					RefHash:       "bbbbbbbbbbbbbbb" + fmt.Sprint(i),
					StartPosition: 90,
					EndPosition:   99,
				})
				testFailureInRequest = append(testFailureInRequest, &pb.BatchGetTestAnalysesRequest_TestFailureIdentifier{
					TestId:      "testid" + fmt.Sprint(i),
					VariantHash: "aaaaaaaaaaaaaaa" + fmt.Sprint(i),
					RefHash:     "bbbbbbbbbbbbbbb" + fmt.Sprint(i),
				})
			}

			fakeAnalysisClient.TestVariantBranches = []*analysispb.TestVariantBranch{
				makeFakeTestVariantBranch(0, nil), // No changepoint data -> return nil.
				makeFakeTestVariantBranch(1, []*analysispb.Segment{{
					StartPosition: 1,
					EndPosition:   100,
					Counts: &analysispb.Segment_Counts{
						TotalResults:      1,
						UnexpectedResults: 1,
					},
				}}), // One segment -> return nil.
				makeFakeTestVariantBranch(1, []*analysispb.Segment{{
					StartPosition: 1,
					EndPosition:   100,
					Counts: &analysispb.Segment_Counts{
						TotalResults:      1,
						UnexpectedResults: 1,
					},
				}}), // One segment -> return nil.
			}
			return ctx, fakeAnalysisClient, testFailureInRequest
		}

		t.Run("request with multiple test failures", func(t *testing.T) {
			ctx, fakeAnalysisClient, testFailureInRequest := setupValid(t)
			req := &pb.BatchGetTestAnalysesRequest{
				Project:      "chromium",
				TestFailures: testFailureInRequest,
			}
			segments := [][]*analysispb.Segment{
				nil, // No changepoint data -> return nil.
				{{
					StartPosition: 1,
					EndPosition:   100,
					Counts: &analysispb.Segment_Counts{
						TotalResults:      1,
						UnexpectedResults: 1,
					},
				}}, // One segment -> return nil.
				{{
					StartPosition: 111,
					EndPosition:   200,
					Counts: &analysispb.Segment_Counts{
						TotalResults:      1,
						UnexpectedResults: 1,
					},
				},
					{
						StartPosition: 1,
						EndPosition:   105,
						Counts: &analysispb.Segment_Counts{
							TotalResults:      1,
							UnexpectedResults: 0,
						},
					}}, // Two segment, failure not ongoing, regression range (105,111]-> return nil.
				{{
					StartPosition: 109,
					EndPosition:   200,
					Counts: &analysispb.Segment_Counts{
						TotalResults:      1,
						UnexpectedResults: 1,
					},
				},
					{
						StartPosition: 1,
						EndPosition:   101,
						Counts: &analysispb.Segment_Counts{
							TotalResults:      1,
							UnexpectedResults: 0,
						},
					}}, // Two segment, failure is ongoing, regression range (101,109] -> return test analysis 104.
				{{
					StartPosition: 109,
					EndPosition:   200,
					Counts: &analysispb.Segment_Counts{
						TotalResults:      1,
						UnexpectedResults: 1,
					},
				},
					{
						StartPosition: 1,
						EndPosition:   101,
						Counts: &analysispb.Segment_Counts{
							TotalResults:      1,
							UnexpectedResults: 0,
						},
					}}, // Two segment, failure is ongoing, regression range (101,109] -> not return test analysis because test failure is diverged.
			}

			var branches []*analysispb.TestVariantBranch
			for i, segs := range segments {
				branches = append(branches, makeFakeTestVariantBranch(i+1, segs))
			}

			fakeAnalysisClient.TestVariantBranches = branches

			resp, err := server.BatchGetTestAnalyses(ctx, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp, should.Match(&pb.BatchGetTestAnalysesResponse{
				TestAnalyses: []*pb.TestAnalysis{nil, nil, nil, {
					AnalysisId:  104,
					Builder:     &buildbucketpb.BuilderID{Project: "chromium", Bucket: "bucket", Builder: "builder"},
					CreatedTime: timestamppb.New(time.Unix(int64(100), 0).UTC()),
					EndCommit:   &buildbucketpb.GitilesCommit{Position: 110},
					SampleBbid:  8000,
					StartCommit: &buildbucketpb.GitilesCommit{Position: 101},
					TestFailures: []*pb.TestFailure{
						{
							TestId:      "testid4",
							VariantHash: "aaaaaaaaaaaaaaa4",
							RefHash:     "bbbbbbbbbbbbbbb4",
							Variant:     &pb.Variant{},
							IsDiverged:  false,
							IsPrimary:   true,
							StartHour:   timestamppb.New(time.Unix(int64(99), 0).UTC()),
						},
					},
				}, nil},
			}))
		})

		t.Run("request with source position", func(t *testing.T) {
			ctx, _, _ := setupValid(t)
			req := &pb.BatchGetTestAnalysesRequest{
				Project: "chromium",
				TestFailures: []*pb.BatchGetTestAnalysesRequest_TestFailureIdentifier{
					{
						TestId:         "testid1",
						VariantHash:    "aaaaaaaaaaaaaaa1",
						RefHash:        "bbbbbbbbbbbbbbb1",
						SourcePosition: 105,
					},
					{
						TestId:         "testid2",
						VariantHash:    "aaaaaaaaaaaaaaa2",
						RefHash:        "bbbbbbbbbbbbbbb2",
						SourcePosition: 112, // Not found
					},
					{
						TestId:         "testid3",
						VariantHash:    "aaaaaaaaaaaaaaa2", // Not found
						RefHash:        "bbbbbbbbbbbbbbb2",
						SourcePosition: 105,
					},
					{
						TestId:         "testid5", // Diverge
						VariantHash:    "aaaaaaaaaaaaaaa5",
						RefHash:        "bbbbbbbbbbbbbbb5",
						SourcePosition: 109,
					},
				},
			}
			resp, err := server.BatchGetTestAnalyses(ctx, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp, should.Match(&pb.BatchGetTestAnalysesResponse{
				TestAnalyses: []*pb.TestAnalysis{
					{
						AnalysisId:  101,
						Builder:     &buildbucketpb.BuilderID{Project: "chromium", Bucket: "bucket", Builder: "builder"},
						CreatedTime: timestamppb.New(time.Unix(int64(100), 0).UTC()),
						EndCommit:   &buildbucketpb.GitilesCommit{Position: 110},
						SampleBbid:  8000,
						StartCommit: &buildbucketpb.GitilesCommit{Position: 101},
						TestFailures: []*pb.TestFailure{
							{
								TestId:      "testid1",
								VariantHash: "aaaaaaaaaaaaaaa1",
								RefHash:     "bbbbbbbbbbbbbbb1",
								Variant:     &pb.Variant{},
								IsDiverged:  false,
								IsPrimary:   true,
								StartHour:   timestamppb.New(time.Unix(int64(99), 0).UTC()),
							},
						},
					},
					{},
					{},
					{},
				},
			}))
		})
	})

	t.Run("valid request, permission denied obtaining LUCI Analysis test variant branches", func(t *testing.T) {
		ctx, fakeAnalysisClient := setup()
		// When a project does not exist in LUCI, LUCI Analysis returns a permission denied error.
		fakeAnalysisClient.BatchGetErr = status.Error(codes.PermissionDenied, "permission denied")

		req := &pb.BatchGetTestAnalysesRequest{
			Project: "other",
			TestFailures: []*pb.BatchGetTestAnalysesRequest_TestFailureIdentifier{
				{
					TestId:      "aaaa",
					VariantHash: "1234567890abcdef",
					RefHash:     "1234567890abcdef",
				},
			},
		}

		// Expect a response with an empty item for each requested test failure in this case.
		rsp, err := server.BatchGetTestAnalyses(ctx, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, rsp.TestAnalyses, should.Match([]*pb.TestAnalysis{nil}))
	})
}

func makeFakeTestVariantBranch(i int, segments []*analysispb.Segment) *analysispb.TestVariantBranch {
	testID := "testid" + fmt.Sprint(i)
	variantHash := "aaaaaaaaaaaaaaa" + fmt.Sprint(i)
	refHash := "bbbbbbbbbbbbbbb" + fmt.Sprint(i)

	return &analysispb.TestVariantBranch{
		Name:        fmt.Sprintf("projects/chromium/tests/%s/variants/%s/refs/%s", url.PathEscape(testID), variantHash, refHash),
		Project:     "chromium",
		TestId:      testID,
		VariantHash: variantHash,
		RefHash:     refHash,
		Segments:    segments,
	}
}

func testGroupACL(ctx context.Context, methodName string, req proto.Message) (context.Context, error) {
	yes, err := auth.IsMember(ctx, "luci-bisection-access")
	if err != nil {
		return nil, status.Errorf(codes.Internal, "error when checking group membership")
	}
	if !yes {
		return nil, status.Errorf(codes.PermissionDenied, "%s does not have access to method %s of GoFindit", auth.CurrentIdentity(ctx), methodName)
	}
	return ctx, nil
}

func TestVerifyBuildGetPermission(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *buildbucket.MockedClient) {
		t.Helper()
		c := memory.Use(context.Background())
		ctl := gomock.NewController(t)
		t.Cleanup(ctl.Finish)
		mc := buildbucket.NewMockedClient(c, ctl)
		return mc.Ctx, mc
	}

	expectedReq := &buildbucketpb.GetBuildRequest{
		Id: 123,
		Mask: &buildbucketpb.BuildMask{
			Fields: &fieldmaskpb.FieldMask{
				Paths: []string{"id", "builder"},
			},
		},
	}

	chromiumCIBuild := &buildbucketpb.Build{
		Id: 123,
		Builder: &buildbucketpb.BuilderID{
			Project: "chromium",
			Bucket:  "ci",
			Builder: "linux-rel",
		},
	}

	t.Run("Caller has full builds.get permission", func(t *testing.T) {
		c, mc := setup(t)
		c = auth.WithState(c, &authtest.FakeState{
			Identity: "user:caller@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{
					Realm:      "chromium:ci",
					Permission: bbperms.BuildsGet,
				},
			},
		})
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Eq(expectedReq), gomock.Any()).
			Return(chromiumCIBuild, nil).Times(1)

		builder, err := verifyBuildGetPermission(c, 123)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, builder, should.Match(chromiumCIBuild.Builder))
	})

	t.Run("Caller only has builds.getLimited permission", func(t *testing.T) {
		c, mc := setup(t)
		c = auth.WithState(c, &authtest.FakeState{
			Identity: "user:caller@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{
					Realm:      "chromium:ci",
					Permission: bbperms.BuildsGetLimited,
				},
			},
		})
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Eq(expectedReq), gomock.Any()).
			Return(chromiumCIBuild, nil).Times(1)

		_, err := verifyBuildGetPermission(c, 123)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, status.Convert(err).Message(), should.Equal("build not found"))
	})

	t.Run("Caller lacks permission on target realm returns NotFound without leaking realm", func(t *testing.T) {
		c, mc := setup(t)
		c = auth.WithState(c, &authtest.FakeState{
			Identity: "user:caller@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{
					Realm:      "chromium:ci",
					Permission: bbperms.BuildsGet,
				},
			},
		})
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Eq(expectedReq), gomock.Any()).
			Return(&buildbucketpb.Build{
				Id: 123,
				Builder: &buildbucketpb.BuilderID{
					Project: "secret-project",
					Bucket:  "internal",
				},
			}, nil).Times(1)

		_, err := verifyBuildGetPermission(c, 123)
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, status.Convert(err).Message(), should.Equal("build not found"))
	})

	t.Run("Build has empty project or bucket", func(t *testing.T) {
		c, mc := setup(t)
		c = auth.WithState(c, &authtest.FakeState{
			Identity: "user:caller@example.com",
		})
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Eq(expectedReq), gomock.Any()).
			Return(&buildbucketpb.Build{Id: 123}, nil).Times(1)

		_, err := verifyBuildGetPermission(c, 123)
		assert.Loosely(t, status.Code(err), should.Equal(codes.Internal))
		assert.Loosely(t, status.Convert(err).Message(), should.Equal("failed to verify access to build"))
	})

	t.Run("Buildbucket returns NotFound", func(t *testing.T) {
		c, mc := setup(t)
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Eq(expectedReq), gomock.Any()).
			Return(nil, status.Errorf(codes.NotFound, "not found")).Times(1)

		_, err := verifyBuildGetPermission(c, 123)
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, status.Convert(err).Message(), should.Equal("build not found"))
	})

	t.Run("Buildbucket returns Canceled", func(t *testing.T) {
		c, mc := setup(t)
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Eq(expectedReq), gomock.Any()).
			Return(nil, status.Errorf(codes.Canceled, "raw upstream detail")).Times(1)

		_, err := verifyBuildGetPermission(c, 123)
		assert.Loosely(t, status.Code(err), should.Equal(codes.Canceled))
		assert.Loosely(t, status.Convert(err).Message(), should.NotContainSubstring("raw upstream detail"))
	})

	t.Run("Transient Buildbucket errors preserve code without leaking details", func(t *testing.T) {
		c, mc := setup(t)
		for _, code := range []codes.Code{codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted} {
			mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Eq(expectedReq), gomock.Any()).
				Return(nil, status.Errorf(code, "raw upstream detail")).Times(1)

			_, err := verifyBuildGetPermission(c, 123)
			assert.Loosely(t, status.Code(err), should.Equal(code))
			assert.Loosely(t, status.Convert(err).Message(), should.NotContainSubstring("raw upstream detail"))
		}
	})

	t.Run("Non-transient Buildbucket error returns Internal without leaking details", func(t *testing.T) {
		c, mc := setup(t)
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Eq(expectedReq), gomock.Any()).
			Return(nil, status.Errorf(codes.PermissionDenied, "raw upstream detail")).Times(1)

		_, err := verifyBuildGetPermission(c, 123)
		assert.Loosely(t, status.Code(err), should.Equal(codes.Internal))
		assert.Loosely(t, status.Convert(err).Message(), should.NotContainSubstring("raw upstream detail"))
	})
}

func TestVerifyQueryAnalysisPermissions(t *testing.T) {
	t.Parallel()

	server := &AnalysesServer{
		ACL:          testGroupACL,
		CloudProject: "test-project",
	}

	setup := func(t *testing.T) (context.Context, *buildbucket.MockedClient) {
		t.Helper()
		c := memory.Use(context.Background())
		ctl := gomock.NewController(t)
		t.Cleanup(ctl.Finish)
		mc := buildbucket.NewMockedClient(c, ctl)
		return mc.Ctx, mc
	}

	validReq := &pb.QueryAnalysisRequest{
		BuildFailure: &pb.BuildFailure{
			Bbid:           123,
			FailedStepName: "compile",
		},
	}

	t.Run("Caller not in access group", func(t *testing.T) {
		c, _ := setup(t)
		c = auth.WithState(c, &authtest.FakeState{
			Identity: "user:outsider@example.com",
		})

		// Rejects before validating request or calling Buildbucket.
		_, err := server.verifyQueryAnalysisPermissions(c, &pb.QueryAnalysisRequest{})
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
	})

	t.Run("Invalid BuildFailure or bbid", func(t *testing.T) {
		c, _ := setup(t)
		c = auth.WithState(c, &authtest.FakeState{
			Identity:       "user:caller@example.com",
			IdentityGroups: []string{"luci-bisection-access"},
		})

		_, err := server.verifyQueryAnalysisPermissions(c, &pb.QueryAnalysisRequest{})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))

		_, err = server.verifyQueryAnalysisPermissions(c, &pb.QueryAnalysisRequest{
			BuildFailure: &pb.BuildFailure{Bbid: 0},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))

		_, err = server.verifyQueryAnalysisPermissions(c, &pb.QueryAnalysisRequest{
			BuildFailure: &pb.BuildFailure{Bbid: -10},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
	})

	t.Run("Caller only has builds.getLimited permission", func(t *testing.T) {
		c, mc := setup(t)
		c = auth.WithState(c, &authtest.FakeState{
			Identity:       "user:caller@example.com",
			IdentityGroups: []string{"luci-bisection-access"},
			IdentityPermissions: []authtest.RealmPermission{
				{
					Realm:      "chromium:ci",
					Permission: bbperms.BuildsGetLimited,
				},
			},
		})

		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(&buildbucketpb.Build{
			Id: 123,
			Builder: &buildbucketpb.BuilderID{
				Project: "chromium",
				Bucket:  "ci",
			},
		}, nil).Times(1)

		_, err := server.verifyQueryAnalysisPermissions(c, validReq)
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, status.Convert(err).Message(), should.Equal("build not found"))
	})

	t.Run("Authorized caller with builds.get permission", func(t *testing.T) {
		c, mc := setup(t)
		c = auth.WithState(c, &authtest.FakeState{
			Identity:       "user:caller@example.com",
			IdentityGroups: []string{"luci-bisection-access"},
			IdentityPermissions: []authtest.RealmPermission{
				{
					Realm:      "chromium:ci",
					Permission: bbperms.BuildsGet,
				},
			},
		})

		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(&buildbucketpb.Build{
			Id: 123,
			Builder: &buildbucketpb.BuilderID{
				Project: "chromium",
				Bucket:  "ci",
			},
		}, nil).Times(1)

		gotCtx, err := server.verifyQueryAnalysisPermissions(c, validReq)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, gotCtx, should.NotBeNil)
	})
}

func TestVerifyTriggerAnalysisPermissions(t *testing.T) {
	t.Parallel()

	server := &AnalysesServer{
		ACL:          testGroupACL,
		CloudProject: "test-project",
	}

	setup := func(t *testing.T) (context.Context, *buildbucket.MockedClient) {
		t.Helper()
		c := memory.Use(context.Background())
		ctl := gomock.NewController(t)
		t.Cleanup(ctl.Finish)
		mc := buildbucket.NewMockedClient(c, ctl)
		return mc.Ctx, mc
	}

	validReq := &pb.TriggerAnalysisRequest{
		BuildFailure: &pb.BuildFailure{
			Bbid:           123,
			FailedStepName: "compile",
		},
	}

	t.Run("Caller not in access group", func(t *testing.T) {
		c, _ := setup(t)
		c = auth.WithState(c, &authtest.FakeState{
			Identity: "user:outsider@example.com",
		})

		// Rejects before validating request or calling Buildbucket.
		_, _, err := server.verifyTriggerAnalysisPermissions(c, &pb.TriggerAnalysisRequest{})
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
	})

	t.Run("Invalid BuildFailure or bbid", func(t *testing.T) {
		c, _ := setup(t)
		c = auth.WithState(c, &authtest.FakeState{
			Identity:       "user:caller@example.com",
			IdentityGroups: []string{"luci-bisection-access"},
		})

		_, _, err := server.verifyTriggerAnalysisPermissions(c, &pb.TriggerAnalysisRequest{})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))

		_, _, err = server.verifyTriggerAnalysisPermissions(c, &pb.TriggerAnalysisRequest{
			BuildFailure: &pb.BuildFailure{Bbid: 0},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))

		_, _, err = server.verifyTriggerAnalysisPermissions(c, &pb.TriggerAnalysisRequest{
			BuildFailure: &pb.BuildFailure{Bbid: -10},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
	})

	t.Run("Caller only has builds.getLimited permission", func(t *testing.T) {
		c, mc := setup(t)
		c = auth.WithState(c, &authtest.FakeState{
			Identity:       "user:caller@example.com",
			IdentityGroups: []string{"luci-bisection-access"},
			IdentityPermissions: []authtest.RealmPermission{
				{
					Realm:      "chromium:ci",
					Permission: bbperms.BuildsGetLimited,
				},
			},
		})

		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(&buildbucketpb.Build{
			Id: 123,
			Builder: &buildbucketpb.BuilderID{
				Project: "chromium",
				Bucket:  "ci",
			},
		}, nil).Times(1)

		_, _, err := server.verifyTriggerAnalysisPermissions(c, validReq)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, status.Convert(err).Message(), should.Equal("build not found"))
	})

	t.Run("Build not found in Buildbucket", func(t *testing.T) {
		c, mc := setup(t)
		c = auth.WithState(c, &authtest.FakeState{
			Identity:       "user:caller@example.com",
			IdentityGroups: []string{"luci-bisection-access"},
		})

		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).
			Return(nil, status.Errorf(codes.NotFound, "not found")).Times(1)

		_, _, err := server.verifyTriggerAnalysisPermissions(c, validReq)
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, status.Convert(err).Message(), should.Equal("build not found"))
	})

	t.Run("Authorized caller with builds.get permission", func(t *testing.T) {
		c, mc := setup(t)
		c = auth.WithState(c, &authtest.FakeState{
			Identity:       "user:caller@example.com",
			IdentityGroups: []string{"luci-bisection-access"},
			IdentityPermissions: []authtest.RealmPermission{
				{
					Realm:      "chromium:ci",
					Permission: bbperms.BuildsGet,
				},
			},
		})

		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(&buildbucketpb.Build{
			Id: 123,
			Builder: &buildbucketpb.BuilderID{
				Project: "chromium",
				Bucket:  "ci",
			},
		}, nil).Times(1)

		gotCtx, builder, err := server.verifyTriggerAnalysisPermissions(c, validReq)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, gotCtx, should.NotBeNil)
		assert.Loosely(t, builder, should.Match(&buildbucketpb.BuilderID{
			Project: "chromium",
			Bucket:  "ci",
		}))
	})
}

func TestTriggerAnalysis(t *testing.T) {
	t.Parallel()
	server := &AnalysesServer{
		ACL:          mockCheckAccessAnalyses,
		CloudProject: "test-project",
	}

	authorizedCtx := func(c context.Context) context.Context {
		return auth.WithState(c, &authtest.FakeState{
			Identity: "user:caller@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{
					Realm:      "chromium:ci",
					Permission: bbperms.BuildsGet,
				},
			},
		})
	}

	setup := func(t *testing.T) (context.Context, *buildbucket.MockedClient) {
		t.Helper()
		c := memory.Use(context.Background())
		testutil.UpdateIndices(c)
		ctl := gomock.NewController(t)
		t.Cleanup(ctl.Finish)
		mc := buildbucket.NewMockedClient(c, ctl)
		return mc.Ctx, mc
	}

	t.Run("Validation Errors", func(t *testing.T) {
		t.Run("No BuildFailure Info", func(t *testing.T) {
			c, _ := setup(t)
			c = authorizedCtx(c)
			req := &pb.TriggerAnalysisRequest{}
			_, err := server.TriggerAnalysis(c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, status.Convert(err).Message(), should.ContainSubstring("BuildFailure must not be empty"))
		})

		t.Run("No bbid", func(t *testing.T) {
			c, _ := setup(t)
			c = authorizedCtx(c)
			req := &pb.TriggerAnalysisRequest{
				BuildFailure: &pb.BuildFailure{},
			}
			_, err := server.TriggerAnalysis(c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, status.Convert(err).Message(), should.ContainSubstring("bbid must not be empty"))
		})

		t.Run("Negative bbid", func(t *testing.T) {
			c, _ := setup(t)
			c = authorizedCtx(c)
			req := &pb.TriggerAnalysisRequest{
				BuildFailure: &pb.BuildFailure{
					Bbid:           -1,
					FailedStepName: "compile",
				},
			}
			_, err := server.TriggerAnalysis(c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, status.Convert(err).Message(), should.ContainSubstring("bbid must be positive"))
		})

		t.Run("Unsupported step", func(t *testing.T) {
			c, mc := setup(t)
			c = authorizedCtx(c)
			mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(&buildbucketpb.Build{
				Id: 123,
				Builder: &buildbucketpb.BuilderID{
					Project: "chromium",
					Bucket:  "ci",
				},
			}, nil).Times(1)

			req := &pb.TriggerAnalysisRequest{
				BuildFailure: &pb.BuildFailure{
					FailedStepName: "some_unsupported_step",
					Bbid:           123,
				},
			}
			_, err := server.TriggerAnalysis(c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, status.Convert(err).Message(), should.ContainSubstring("only compile and generate_build_files failures are supported"))
		})
	})

	t.Run("Permission Checks", func(t *testing.T) {
		t.Run("Buildbucket denies access without persisting Datastore entities", func(t *testing.T) {
			c, mc := setup(t)
			mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(nil, status.Errorf(codes.NotFound, "not found")).Times(1)

			req := &pb.TriggerAnalysisRequest{
				BuildFailure: &pb.BuildFailure{
					FailedStepName: "compile",
					Bbid:           800000001,
				},
			}
			_, err := server.TriggerAnalysis(c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))

			// Verify nothing was persisted to Datastore.
			assert.Loosely(t, datastore.Get(c, &model.LuciFailedBuild{Id: 800000001}), should.Equal(datastore.ErrNoSuchEntity))
		})

		t.Run("BuildsGetLimited-only caller denied without persisting Datastore entities", func(t *testing.T) {
			c, mc := setup(t)
			c = auth.WithState(c, &authtest.FakeState{
				Identity: "user:caller@example.com",
				IdentityPermissions: []authtest.RealmPermission{
					{
						Realm:      "chromium:ci",
						Permission: bbperms.BuildsGetLimited,
					},
				},
			})
			mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(&buildbucketpb.Build{
				Id: 800000002,
				Builder: &buildbucketpb.BuilderID{
					Project: "chromium",
					Bucket:  "ci",
				},
			}, nil).Times(1)

			req := &pb.TriggerAnalysisRequest{
				BuildFailure: &pb.BuildFailure{
					FailedStepName: "compile",
					Bbid:           800000002,
				},
			}
			_, err := server.TriggerAnalysis(c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, status.Convert(err).Message(), should.Equal("build not found"))

			// Verify nothing was persisted to Datastore.
			assert.Loosely(t, datastore.Get(c, &model.LuciFailedBuild{Id: 800000002}), should.Equal(datastore.ErrNoSuchEntity))
		})
	})

	t.Run("Project and Bucket Allowlist Checks", func(t *testing.T) {
		t.Run("Unsupported foreign project rejected before AnalyzeBuild", func(t *testing.T) {
			c, mc := setup(t)
			c = auth.WithState(c, &authtest.FakeState{
				Identity: "user:attacker@example.com",
				IdentityPermissions: []authtest.RealmPermission{
					{
						Realm:      "attacker-project:ci",
						Permission: bbperms.BuildsGet,
					},
				},
			})
			mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(&buildbucketpb.Build{
				Id: 800000010,
				Builder: &buildbucketpb.BuilderID{
					Project: "attacker-project",
					Bucket:  "ci",
					Builder: "repro",
				},
			}, nil).Times(1)

			req := &pb.TriggerAnalysisRequest{
				BuildFailure: &pb.BuildFailure{
					FailedStepName: "compile",
					Bbid:           800000010,
				},
			}
			_, err := server.TriggerAnalysis(c, req)
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, status.Convert(err).Message(), should.ContainSubstring("unsupported project/bucket"))
			assert.Loosely(t, datastore.Get(c, &model.LuciFailedBuild{Id: 800000010}), should.Equal(datastore.ErrNoSuchEntity))
		})

		t.Run("Unsupported bucket in supported project rejected", func(t *testing.T) {
			for _, bucket := range []string{"try", "ci.shadow"} {
				t.Run(bucket, func(t *testing.T) {
					c, mc := setup(t)
					c = auth.WithState(c, &authtest.FakeState{
						Identity: "user:caller@example.com",
						IdentityPermissions: []authtest.RealmPermission{
							{
								Realm:      "chromium:" + bucket,
								Permission: bbperms.BuildsGet,
							},
						},
					})
					mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(&buildbucketpb.Build{
						Id: 800000011,
						Builder: &buildbucketpb.BuilderID{
							Project: "chromium",
							Bucket:  bucket,
							Builder: "linux-rel",
						},
					}, nil).Times(1)

					req := &pb.TriggerAnalysisRequest{
						BuildFailure: &pb.BuildFailure{
							FailedStepName: "compile",
							Bbid:           800000011,
						},
					}
					_, err := server.TriggerAnalysis(c, req)
					assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
					assert.Loosely(t, status.Convert(err).Message(), should.ContainSubstring("unsupported project/bucket"))
					assert.Loosely(t, datastore.Get(c, &model.LuciFailedBuild{Id: 800000011}), should.Equal(datastore.ErrNoSuchEntity))
				})
			}
		})
	})

	t.Run("Build Does Not Meet Criteria", func(t *testing.T) {
		t.Run("Build not found", func(t *testing.T) {
			c, mc := setup(t)
			c = authorizedCtx(c)
			// Mock GetBuild to return not found error
			mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(nil, status.Errorf(codes.NotFound, "build not found")).Times(1)

			req := &pb.TriggerAnalysisRequest{
				BuildFailure: &pb.BuildFailure{
					FailedStepName: "compile",
					Bbid:           123,
				},
			}
			_, err := server.TriggerAnalysis(c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.NotFound))
		})

		t.Run("Build without compile failure", func(t *testing.T) {
			c, mc := setup(t)
			c = authorizedCtx(c)
			// Mock GetBuild to return a build without compile failure
			build := &buildbucketpb.Build{
				Id: 123,
				Builder: &buildbucketpb.BuilderID{
					Project: "chromium",
					Bucket:  "ci",
				},
				Status: buildbucketpb.Status_SUCCESS,
				Steps: []*buildbucketpb.Step{
					{
						Name:   "compile",
						Status: buildbucketpb.Status_SUCCESS,
					},
				},
			}
			mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(build, nil).Times(2)

			req := &pb.TriggerAnalysisRequest{
				BuildFailure: &pb.BuildFailure{
					FailedStepName: "compile",
					Bbid:           123,
				},
			}
			_, err := server.TriggerAnalysis(c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, status.Convert(err).Message(), should.ContainSubstring("does not meet criteria"))
		})

		t.Run("Cannot find regression range", func(t *testing.T) {
			c, mc := setup(t)
			c = authorizedCtx(c)
			// Mock GetBuild to return a failed build
			build := &buildbucketpb.Build{
				Id: 124,
				Builder: &buildbucketpb.BuilderID{
					Project: "chromium",
					Bucket:  "ci",
				},
				Status: buildbucketpb.Status_FAILURE,
				Steps: []*buildbucketpb.Step{
					{
						Name:   "compile",
						Status: buildbucketpb.Status_FAILURE,
					},
				},
				Input: &buildbucketpb.Build_Input{
					GitilesCommit: &buildbucketpb.GitilesCommit{
						Host:    "chromium.googlesource.com",
						Project: "chromium/src",
						Id:      "failed_commit",
						Ref:     "refs/heads/main",
					},
				},
			}
			mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(build, nil).Times(2)

			// Mock SearchBuilds to return no passed builds (cannot find regression range)
			searchRes := &buildbucketpb.SearchBuildsResponse{
				Builds: []*buildbucketpb.Build{},
			}
			mc.Client.EXPECT().SearchBuilds(gomock.Any(), gomock.Any(), gomock.Any()).
				Return(searchRes, nil).Times(1)

			req := &pb.TriggerAnalysisRequest{
				BuildFailure: &pb.BuildFailure{
					FailedStepName: "compile",
					Bbid:           124,
				},
			}
			_, err := server.TriggerAnalysis(c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
		})
	})

	t.Run("Empty step name is not allowed", func(t *testing.T) {
		c, mc := setup(t)
		c = authorizedCtx(c)

		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(&buildbucketpb.Build{
			Id: 123,
			Builder: &buildbucketpb.BuilderID{
				Project: "chromium",
				Bucket:  "ci",
			},
		}, nil).Times(1)

		req := &pb.TriggerAnalysisRequest{
			BuildFailure: &pb.BuildFailure{
				FailedStepName: "", // Empty step name should not be allowed
				Bbid:           123,
			},
		}

		// This should return a validation error
		_, err := server.TriggerAnalysis(c, req)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, status.Convert(err).Code(), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, status.Convert(err).Message(), should.ContainSubstring("only compile and generate_build_files failures are supported"))
	})
}
