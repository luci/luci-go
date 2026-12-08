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

package rpc

import (
	"context"
	"fmt"
	"testing"

	"github.com/golang/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/appengine/gaetesting"
	"go.chromium.org/luci/auth/identity"
	buildbucketpb "go.chromium.org/luci/buildbucket/proto"
	bbgrpcpb "go.chromium.org/luci/buildbucket/proto/grpcpb"
	"go.chromium.org/luci/buildbucket/protoutil"
	gitpb "go.chromium.org/luci/common/proto/git"
	"go.chromium.org/luci/common/proto/gitiles"
	"go.chromium.org/luci/common/proto/gitiles/mock_gitiles"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/grpc/appstatus"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"

	"go.chromium.org/luci/milo/internal/model"
	"go.chromium.org/luci/milo/internal/projectconfig"
	"go.chromium.org/luci/milo/internal/utils"
	configpb "go.chromium.org/luci/milo/proto/config"
	milopb "go.chromium.org/luci/milo/proto/v1"
)

func TestPrepareQueryBlamelistRequest(t *testing.T) {
	t.Parallel()

	t.Run(`extract commit ID correctly`, func(t *testing.T) {
		t.Run(`when there's no page token`, func(t *testing.T) {
			startRev, token, err := prepareQueryBlamelistRequest(&milopb.QueryBlamelistRequest{
				GitilesCommit: &buildbucketpb.GitilesCommit{
					Host:    "chromium.googlesource.com",
					Project: "project/src",
					Id:      "commit-id",
					Ref:     "commit-ref",
				},
				Builder: &buildbucketpb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, token, should.BeNil)
			// commit ID should take priority.
			assert.Loosely(t, startRev, should.Equal("commit-id"))
		})

		t.Run(`when there's no page token or commit ID`, func(t *testing.T) {
			startRev, token, err := prepareQueryBlamelistRequest(&milopb.QueryBlamelistRequest{
				GitilesCommit: &buildbucketpb.GitilesCommit{
					Host:    "chromium.googlesource.com",
					Project: "project/src",
					Ref:     "commit-ref",
				},
				Builder: &buildbucketpb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, token, should.BeNil)
			assert.Loosely(t, startRev, should.Equal("commit-ref"))
		})

		t.Run(`when there's a page token`, func(t *testing.T) {
			startRev, token, err := prepareQueryBlamelistRequest(&milopb.QueryBlamelistRequest{
				GitilesCommit: &buildbucketpb.GitilesCommit{
					Host:    "chromium.googlesource.com",
					Project: "project/src",
					Id:      "commit-id-1",
				},
				Builder: &buildbucketpb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, token, should.BeNil)
			assert.Loosely(t, startRev, should.Equal("commit-id-1"))

			pageToken, err := serializeQueryBlamelistPageToken(&milopb.QueryBlamelistPageToken{
				NextCommitId:       "commit-id-2",
				ExcludeAncestorsOf: "exclude-commit-id",
			})
			assert.Loosely(t, err, should.BeNil)

			nextCommitRev, parsedToken, err := prepareQueryBlamelistRequest(&milopb.QueryBlamelistRequest{
				GitilesCommit: &buildbucketpb.GitilesCommit{
					Host:    "chromium.googlesource.com",
					Project: "project/src",
					Id:      "commit-id-1",
				},
				Builder: &buildbucketpb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				PageToken: pageToken,
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, nextCommitRev, should.Equal("commit-id-2"))
			assert.Loosely(t, parsedToken.ExcludeAncestorsOf, should.Equal("exclude-commit-id"))
		})
	})

	t.Run(`reject the page token when the page token is invalid`, func(t *testing.T) {
		_, _, err := prepareQueryBlamelistRequest(&milopb.QueryBlamelistRequest{
			GitilesCommit: &buildbucketpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "project/src",
				Id:      "commit-id-1",
			},
			Builder: &buildbucketpb.BuilderID{
				Project: "project",
				Bucket:  "bucket",
				Builder: "builder",
			},
			PageToken: "abc",
		})
		assert.Loosely(t, err, should.NotBeNil)
	})

	t.Run("no builder", func(t *testing.T) {
		_, _, err := prepareQueryBlamelistRequest(&milopb.QueryBlamelistRequest{
			GitilesCommit: &buildbucketpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "project/src",
				Id:      "commit-id",
				Ref:     "commit-ref",
			},
		})
		assert.Loosely(t, err, should.ErrLike("builder: project must match"))
	})

	t.Run("invalid builder", func(t *testing.T) {
		_, _, err := prepareQueryBlamelistRequest(&milopb.QueryBlamelistRequest{
			GitilesCommit: &buildbucketpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "project/src",
				Id:      "commit-id",
				Ref:     "commit-ref",
			},
			Builder: &buildbucketpb.BuilderID{
				Project: "fake_proj",
				Bucket:  "fake[]ucket",
				Builder: "fake_/uilder1",
			},
		})
		assert.Loosely(t, err, should.ErrLike("builder: bucket must match"))
	})

	t.Run(`invalid gitiles host`, func(t *testing.T) {
		_, _, err := prepareQueryBlamelistRequest(&milopb.QueryBlamelistRequest{
			GitilesCommit: &buildbucketpb.GitilesCommit{
				Host:    "invalid.host",
				Project: "project/src",
				Id:      "commit-id",
				Ref:     "commit-ref",
			},
			Builder: &buildbucketpb.BuilderID{
				Project: "project",
				Bucket:  "bucket",
				Builder: "builder",
			},
		})
		assert.Loosely(t, err, should.ErrLike("gitiles_commit.host must be a subdomain of .googlesource.com"))
	})
}

func TestQueryBlamelist(t *testing.T) {
	t.Parallel()

	type blamelistFixture struct {
		c        context.Context
		ctrl     *gomock.Controller
		gitMock  *mock_gitiles.MockGitilesClient
		srv      *MiloInternalService
		builder1 *buildbucketpb.BuilderID
		commits  []*gitpb.Commit
	}

	setup := func(t *testing.T) *blamelistFixture {
		t.Helper()
		c := gaetesting.TestingContextWithAppID("luci-milo-dev")
		datastore.GetTestable(c).Consistent(true)
		ctrl := gomock.NewController(t)
		t.Cleanup(ctrl.Finish)
		gitMock := mock_gitiles.NewMockGitilesClient(ctrl)
		srv := &MiloInternalService{
			GetGitilesClient: func(c context.Context, host string, as auth.RPCAuthorityKind) (gitiles.GitilesClient, error) {
				return gitMock, nil
			},
		}
		c = auth.WithState(c, &authtest.FakeState{Identity: "user"})

		builder1 := &buildbucketpb.BuilderID{
			Project: "fake_project",
			Bucket:  "fake_bucket",
			Builder: "fake_builder1",
		}
		builder2 := &buildbucketpb.BuilderID{
			Project: "fake_project",
			Bucket:  "fake_bucket",
			Builder: "fake_builder2",
		}

		commits := []*gitpb.Commit{
			{Id: "commit8"},
			{Id: "commit7"},
			{Id: "commit6"},
			{Id: "commit5"},
			{Id: "commit4"},
			{Id: "commit3"},
			{Id: "commit2"},
			{Id: "commit1"},
		}

		createFakeBuild := func(builder *buildbucketpb.BuilderID, buildNum int, commitID string, additionalBlamelistPins ...string) *model.BuildSummary {
			builderID := utils.LegacyBuilderIDString(builder)
			buildID := fmt.Sprintf("%s/%d", builderID, buildNum)
			buildSet := protoutil.GitilesBuildSet(&buildbucketpb.GitilesCommit{
				Host:    "fake_host.googlesource.com",
				Project: "fake_gitiles_project",
				Id:      commitID,
			})
			blamelistPins := append(additionalBlamelistPins, buildSet)
			return &model.BuildSummary{
				BuildKey:      datastore.MakeKey(c, "build", buildID),
				ProjectID:     builder.Project,
				BuilderID:     builderID,
				BuildID:       buildID,
				BuildSet:      []string{buildSet},
				BlamelistPins: blamelistPins,
			}
		}

		builds := []*model.BuildSummary{
			createFakeBuild(builder1, 1, "commit8", protoutil.GitilesBuildSet(&buildbucketpb.GitilesCommit{
				Host:    "fake_host.googlesource.com",
				Project: "other_fake_gitiles_project",
				Id:      "commit3",
			})),
			createFakeBuild(builder2, 1, "commit7"),
			createFakeBuild(builder1, 2, "commit5", protoutil.GitilesBuildSet(&buildbucketpb.GitilesCommit{
				Host:    "fake_host.googlesource.com",
				Project: "other_fake_gitiles_project",
				Id:      "commit1",
			})),
			createFakeBuild(builder1, 3, "commit3"),
		}

		err := datastore.Put(c, builds)
		assert.Loosely(t, err, should.BeNil)

		err = datastore.Put(c, &projectconfig.Project{
			ID:      "fake_project",
			ACL:     projectconfig.ACL{Identities: []identity.Identity{"user"}},
			LogoURL: "https://logo.com",
		})
		assert.Loosely(t, err, should.BeNil)

		return &blamelistFixture{
			c:        c,
			ctrl:     ctrl,
			gitMock:  gitMock,
			srv:      srv,
			builder1: builder1,
			commits:  commits,
		}
	}

	t.Run(`reject users with no access`, func(t *testing.T) {
		f := setup(t)
		req := &milopb.QueryBlamelistRequest{
			GitilesCommit: &buildbucketpb.GitilesCommit{
				Host:    "fake_host.googlesource.com",
				Project: "fake_gitiles_project",
				Id:      "commit1",
			},
			Builder: &buildbucketpb.BuilderID{
				Project: "secret_fake_project",
				Bucket:  "secret_fake_bucket",
				Builder: "secret_fake_builder",
			},
			PageSize: 2000,
		}
		_, err := f.srv.QueryBlamelist(f.c, req)
		assert.Loosely(t, err, should.NotBeNil)
	})

	t.Run(`bubble up gitiles auth errors`, func(t *testing.T) {
		t.Run(`unauthenticated`, func(t *testing.T) {
			f := setup(t)
			req := &milopb.QueryBlamelistRequest{
				GitilesCommit: &buildbucketpb.GitilesCommit{
					Host:    "fake_host.googlesource.com",
					Project: "fake_gitiles_project",
					Id:      "commit1",
				},
				Builder: f.builder1,
			}
			f.gitMock.
				EXPECT().
				Log(gomock.Any(), gomock.Any()).
				Return(nil, status.Error(codes.Unauthenticated, "some unauthenticated error"))

			_, err := f.srv.QueryBlamelist(f.c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, appstatus.Code(err), should.Equal(codes.Unauthenticated))
			assert.Loosely(t, err, should.ErrLike("retrieving log from gitiles: some unauthenticated error"))
		})

		t.Run(`permission denied`, func(t *testing.T) {
			f := setup(t)
			req := &milopb.QueryBlamelistRequest{
				GitilesCommit: &buildbucketpb.GitilesCommit{
					Host:    "fake_host.googlesource.com",
					Project: "fake_gitiles_project",
					Id:      "commit1",
				},
				Builder: f.builder1,
			}
			f.gitMock.
				EXPECT().
				Log(gomock.Any(), gomock.Any()).
				Return(nil, status.Error(codes.PermissionDenied, "some permission denied error"))

			_, err := f.srv.QueryBlamelist(f.c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, appstatus.Code(err), should.Equal(codes.PermissionDenied))
			assert.Loosely(t, err, should.ErrLike("retrieving log from gitiles: some permission denied error"))
		})
	})

	t.Run(`coerce page_size`, func(t *testing.T) {
		t.Run(`to 1000 if it's greater than 1000`, func(t *testing.T) {
			f := setup(t)
			req := &milopb.QueryBlamelistRequest{
				GitilesCommit: &buildbucketpb.GitilesCommit{
					Host:    "fake_host.googlesource.com",
					Project: "fake_gitiles_project",
					Id:      "commit1",
				},
				Builder:  f.builder1,
				PageSize: 2000,
			}
			f.gitMock.
				EXPECT().
				Log(gomock.Any(), &gitiles.LogRequest{
					Project:    "fake_gitiles_project",
					Committish: "commit1",
					PageSize:   1001,
					TreeDiff:   true,
				}).
				Return(&gitiles.LogResponse{
					Log: f.commits,
				}, nil)

			_, err := f.srv.QueryBlamelist(f.c, req)
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run(`to 100 if it's not set`, func(t *testing.T) {
			f := setup(t)
			req := &milopb.QueryBlamelistRequest{
				GitilesCommit: &buildbucketpb.GitilesCommit{
					Host:    "fake_host.googlesource.com",
					Project: "fake_gitiles_project",
					Id:      "commit8",
				},
				Builder: f.builder1,
			}
			f.gitMock.
				EXPECT().
				Log(gomock.Any(), &gitiles.LogRequest{
					Project:    req.GitilesCommit.Project,
					Committish: req.GitilesCommit.Id,
					PageSize:   101,
					TreeDiff:   true,
				}).
				Return(&gitiles.LogResponse{
					Log: f.commits,
				}, nil)

			_, err := f.srv.QueryBlamelist(f.c, req)
			assert.Loosely(t, err, should.BeNil)
		})
	})

	t.Run(`get all the commits in the blamelist`, func(t *testing.T) {
		t.Run(`in one page`, func(t *testing.T) {
			t.Run(`when we found the previous build`, func(t *testing.T) {
				f := setup(t)
				req := &milopb.QueryBlamelistRequest{
					GitilesCommit: &buildbucketpb.GitilesCommit{
						Host:    "fake_host.googlesource.com",
						Project: "fake_gitiles_project",
						Id:      "commit8",
					},
					Builder: f.builder1,
				}
				f.gitMock.
					EXPECT().
					Log(gomock.Any(), &gitiles.LogRequest{
						Project:    req.GitilesCommit.Project,
						Committish: req.GitilesCommit.Id,
						PageSize:   101,
						TreeDiff:   true,
					}).
					Return(&gitiles.LogResponse{
						Log: f.commits,
					}, nil)

				res, err := f.srv.QueryBlamelist(f.c, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, res.Commits, should.HaveLength(3))
				assert.Loosely(t, res.Commits[0].Id, should.Equal("commit8"))
				assert.Loosely(t, res.Commits[1].Id, should.Equal("commit7"))
				assert.Loosely(t, res.Commits[2].Id, should.Equal("commit6"))
				assert.Loosely(t, res.PrecedingCommit.Id, should.Equal("commit5"))
			})

			t.Run(`when there's no previous build`, func(t *testing.T) {
				f := setup(t)
				req := &milopb.QueryBlamelistRequest{
					GitilesCommit: &buildbucketpb.GitilesCommit{
						Host:    "fake_host.googlesource.com",
						Project: "fake_gitiles_project",
						Id:      "commit3",
					},
					Builder: f.builder1,
				}
				f.gitMock.
					EXPECT().
					Log(gomock.Any(), &gitiles.LogRequest{
						Project:    req.GitilesCommit.Project,
						Committish: req.GitilesCommit.Id,
						PageSize:   101,
						TreeDiff:   true,
					}).
					Return(&gitiles.LogResponse{
						Log: f.commits[5:],
					}, nil)

				res, err := f.srv.QueryBlamelist(f.c, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, res.Commits, should.HaveLength(3))
				assert.Loosely(t, res.Commits[0].Id, should.Equal("commit3"))
				assert.Loosely(t, res.Commits[1].Id, should.Equal("commit2"))
				assert.Loosely(t, res.Commits[2].Id, should.Equal("commit1"))
				assert.Loosely(t, res.PrecedingCommit.String(), should.Equal("<nil>"))
			})
		})

		t.Run(`in multiple pages`, func(t *testing.T) {
			t.Run(`when we found the previous build`, func(t *testing.T) {
				f := setup(t)
				// Query the first page.
				req := &milopb.QueryBlamelistRequest{
					GitilesCommit: &buildbucketpb.GitilesCommit{
						Host:    "fake_host.googlesource.com",
						Project: "fake_gitiles_project",
						Id:      "commit8",
					},
					Builder:  f.builder1,
					PageSize: 2,
				}

				f.gitMock.
					EXPECT().
					Log(gomock.Any(), &gitiles.LogRequest{
						Project:    req.GitilesCommit.Project,
						Committish: req.GitilesCommit.Id,
						PageSize:   3,
						TreeDiff:   true,
					}).
					Return(&gitiles.LogResponse{
						Log: f.commits[0:3],
					}, nil)

				res, err := f.srv.QueryBlamelist(f.c, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, res.Commits, should.HaveLength(2))
				assert.Loosely(t, res.Commits[0].Id, should.Equal("commit8"))
				assert.Loosely(t, res.Commits[1].Id, should.Equal("commit7"))
				assert.Loosely(t, res.NextPageToken, should.NotEqual(""))
				assert.Loosely(t, res.PrecedingCommit.Id, should.Equal("commit6"))

				// Query the second page.
				req = &milopb.QueryBlamelistRequest{
					GitilesCommit: &buildbucketpb.GitilesCommit{
						Host:    "fake_host.googlesource.com",
						Project: "fake_gitiles_project",
						Id:      "commit8",
					},
					Builder:   f.builder1,
					PageSize:  2,
					PageToken: res.NextPageToken,
				}

				f.gitMock.
					EXPECT().
					Log(gomock.Any(), &gitiles.LogRequest{
						Project:    req.GitilesCommit.Project,
						Committish: "commit6",
						PageSize:   3,
						TreeDiff:   true,
					}).
					Return(&gitiles.LogResponse{
						Log: f.commits[2:5],
					}, nil)

				res, err = f.srv.QueryBlamelist(f.c, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, res.Commits, should.HaveLength(1))
				assert.Loosely(t, res.Commits[0].Id, should.Equal("commit6"))
				assert.Loosely(t, res.NextPageToken, should.Equal(""))
				assert.Loosely(t, res.PrecedingCommit.Id, should.Equal("commit5"))
			})

			t.Run(`when there's no previous build`, func(t *testing.T) {
				f := setup(t)
				// Query the first page.
				req := &milopb.QueryBlamelistRequest{
					GitilesCommit: &buildbucketpb.GitilesCommit{
						Host:    "fake_host.googlesource.com",
						Project: "fake_gitiles_project",
						Id:      "commit3",
					},
					Builder:  f.builder1,
					PageSize: 2,
				}

				f.gitMock.
					EXPECT().
					Log(gomock.Any(), &gitiles.LogRequest{
						Project:    req.GitilesCommit.Project,
						Committish: req.GitilesCommit.Id,
						PageSize:   3,
						TreeDiff:   true,
					}).
					Return(&gitiles.LogResponse{
						Log: f.commits[5:8],
					}, nil)

				res, err := f.srv.QueryBlamelist(f.c, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, res.Commits, should.HaveLength(2))
				assert.Loosely(t, res.Commits[0].Id, should.Equal("commit3"))
				assert.Loosely(t, res.Commits[1].Id, should.Equal("commit2"))
				assert.Loosely(t, res.NextPageToken, should.NotEqual(""))
				assert.Loosely(t, res.PrecedingCommit.Id, should.Equal("commit1"))

				// Query the second page.
				req = &milopb.QueryBlamelistRequest{
					GitilesCommit: &buildbucketpb.GitilesCommit{
						Host:    "fake_host.googlesource.com",
						Project: "fake_gitiles_project",
						Id:      "commit3",
					},
					Builder:   f.builder1,
					PageSize:  2,
					PageToken: res.NextPageToken,
				}

				f.gitMock.
					EXPECT().
					Log(gomock.Any(), &gitiles.LogRequest{
						Project:    req.GitilesCommit.Project,
						Committish: "commit1",
						PageSize:   3,
						TreeDiff:   true,
					}).
					Return(&gitiles.LogResponse{
						Log: f.commits[7:],
					}, nil)

				res, err = f.srv.QueryBlamelist(f.c, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, res.Commits, should.HaveLength(1))
				assert.Loosely(t, res.Commits[0].Id, should.Equal("commit1"))
				assert.Loosely(t, res.NextPageToken, should.Equal(""))
				assert.Loosely(t, res.PrecedingCommit.String(), should.Equal("<nil>"))
			})
		})
	})

	t.Run(`get blamelist of other projects`, func(t *testing.T) {
		f := setup(t)
		req := &milopb.QueryBlamelistRequest{
			GitilesCommit: &buildbucketpb.GitilesCommit{
				Host:    "fake_host.googlesource.com",
				Project: "other_fake_gitiles_project",
				Id:      "commit3",
			},
			Builder: f.builder1,
		}
		f.gitMock.
			EXPECT().
			Log(gomock.Any(), &gitiles.LogRequest{
				Project:    req.GitilesCommit.Project,
				Committish: req.GitilesCommit.Id,
				PageSize:   101,
				TreeDiff:   true,
			}).
			Return(&gitiles.LogResponse{
				Log: f.commits[5:],
			}, nil)

		res, err := f.srv.QueryBlamelist(f.c, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Commits, should.HaveLength(2))
		assert.Loosely(t, res.Commits[0].Id, should.Equal("commit3"))
		assert.Loosely(t, res.Commits[1].Id, should.Equal("commit2"))
		assert.Loosely(t, res.PrecedingCommit.Id, should.Equal("commit1"))
	})

	t.Run(`versioned tag blamelist`, func(t *testing.T) {
		setupVersioned := func(t *testing.T) (*blamelistFixture, *bbgrpcpb.MockBuildsClient) {
			t.Helper()
			f := setup(t)
			bbMock := bbgrpcpb.NewMockBuildsClient(f.ctrl)
			f.srv.GetSettings = func(c context.Context) (*configpb.Settings, error) {
				return &configpb.Settings{
					Buildbucket: &configpb.Settings_Buildbucket{
						Host: "cr-buildbucket.appspot.com",
					},
				}, nil
			}
			f.srv.GetBuildsClient = func(
				c context.Context, host string, as auth.RPCAuthorityKind,
			) (bbgrpcpb.BuildsClient, error) {
				return bbMock, nil
			}
			return f, bbMock
		}

		t.Run(`first page and pagination`, func(t *testing.T) {
			f, bbMock := setupVersioned(t)
			req := &milopb.QueryBlamelistRequest{
				GitilesCommit: &buildbucketpb.GitilesCommit{
					Host:    "fake_host.googlesource.com",
					Project: "fake_gitiles_project",
					Id:      "commit44",
					Ref:     "refs/tags/130.0.6723.44",
				},
				Builder:  f.builder1,
				PageSize: 2,
			}

			bbBuilds := []*buildbucketpb.Build{
				// Larger version: skip.
				{
					Id:     200,
					Status: buildbucketpb.Status_SUCCESS,
					Output: &buildbucketpb.Build_Output{
						GitilesCommit: &buildbucketpb.GitilesCommit{
							Ref: "refs/tags/131.0.6750.0",
							Id:  "commit200",
						},
					},
				},
				// Same version: skip.
				{
					Id:     199,
					Status: buildbucketpb.Status_SUCCESS,
					Output: &buildbucketpb.Build_Output{
						GitilesCommit: &buildbucketpb.GitilesCommit{
							Ref: "refs/tags/130.0.6723.44",
							Id:  "commit44",
						},
					},
				},
				// Failed build: skip.
				{
					Id:     198,
					Status: buildbucketpb.Status_FAILURE,
					Output: &buildbucketpb.Build_Output{
						GitilesCommit: &buildbucketpb.GitilesCommit{
							Ref: "refs/tags/130.0.6723.40",
							Id:  "commit40",
						},
					},
				},
				// Nearest smaller passed build!
				{
					Id:     195,
					Status: buildbucketpb.Status_SUCCESS,
					Output: &buildbucketpb.Build_Output{
						GitilesCommit: &buildbucketpb.GitilesCommit{
							Ref: "refs/tags/130.0.6723.30",
							Id:  "commit30",
						},
					},
				},
				// Older build: smaller but not nearest.
				{
					Id:     190,
					Status: buildbucketpb.Status_SUCCESS,
					Output: &buildbucketpb.Build_Output{
						GitilesCommit: &buildbucketpb.GitilesCommit{
							Ref: "refs/tags/129.0.6600.1",
							Id:  "commit1",
						},
					},
				},
			}

			bbMock.
				EXPECT().
				SearchBuilds(gomock.Any(), gomock.Any()).
				Return(&buildbucketpb.SearchBuildsResponse{
					Builds: bbBuilds,
				}, nil)

			f.gitMock.
				EXPECT().
				Log(gomock.Any(), &gitiles.LogRequest{
					Project:            req.GitilesCommit.Project,
					Committish:         "commit44",
					ExcludeAncestorsOf: "commit30",
					PageSize:           3,
					TreeDiff:           true,
				}).
				Return(&gitiles.LogResponse{
					Log: []*gitpb.Commit{
						{Id: "commit44"},
						{Id: "commit43"},
						{Id: "commit42"},
					},
				}, nil)

			res, err := f.srv.QueryBlamelist(f.c, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, res.Commits, should.HaveLength(2))
			assert.Loosely(t, res.Commits[0].Id, should.Equal("commit44"))
			assert.Loosely(t, res.Commits[1].Id, should.Equal("commit43"))
			assert.Loosely(t, res.PrecedingCommit.Id, should.Equal("commit42"))
			assert.Loosely(t, res.NextPageToken, should.NotEqual(""))

			// Page 2: uses page token, does not call Buildbucket again.
			page2Req := &milopb.QueryBlamelistRequest{
				GitilesCommit: req.GitilesCommit,
				Builder:       req.Builder,
				PageSize:      2,
				PageToken:     res.NextPageToken,
			}

			f.gitMock.
				EXPECT().
				Log(gomock.Any(), &gitiles.LogRequest{
					Project:            req.GitilesCommit.Project,
					Committish:         "commit42",
					ExcludeAncestorsOf: "commit30",
					PageSize:           3,
					TreeDiff:           true,
				}).
				Return(&gitiles.LogResponse{
					Log: []*gitpb.Commit{
						{Id: "commit42"},
						{Id: "commit41"},
					},
				}, nil)

			page2Res, err := f.srv.QueryBlamelist(f.c, page2Req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, page2Res.Commits, should.HaveLength(2))
			assert.Loosely(t, page2Res.Commits[0].Id, should.Equal("commit42"))
			assert.Loosely(t, page2Res.Commits[1].Id, should.Equal("commit41"))
			assert.Loosely(t, page2Res.PrecedingCommit.Id, should.Equal("commit30"))
			assert.Loosely(t, page2Res.NextPageToken, should.Equal(""))
		})

		t.Run(`no previous build found`, func(t *testing.T) {
			f, bbMock := setupVersioned(t)
			req := &milopb.QueryBlamelistRequest{
				GitilesCommit: &buildbucketpb.GitilesCommit{
					Host:    "fake_host.googlesource.com",
					Project: "fake_gitiles_project",
					Id:      "commit100",
					Ref:     "refs/tags/100.0.1000.0",
				},
				Builder: f.builder1,
			}

			bbMock.
				EXPECT().
				SearchBuilds(gomock.Any(), gomock.Any()).
				Return(&buildbucketpb.SearchBuildsResponse{
					Builds: []*buildbucketpb.Build{},
				}, nil)

			res, err := f.srv.QueryBlamelist(f.c, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, res.Commits, should.BeEmpty)
			assert.Loosely(t, res.NextPageToken, should.Equal(""))
			assert.Loosely(t, res.PrecedingCommit, should.BeNil)
		})

		t.Run(`buildbucket search error`, func(t *testing.T) {
			f, bbMock := setupVersioned(t)
			req := &milopb.QueryBlamelistRequest{
				GitilesCommit: &buildbucketpb.GitilesCommit{
					Host:    "fake_host.googlesource.com",
					Project: "fake_gitiles_project",
					Id:      "commit44",
					Ref:     "refs/tags/130.0.6723.44",
				},
				Builder: f.builder1,
			}

			bbMock.
				EXPECT().
				SearchBuilds(gomock.Any(), gomock.Any()).
				Return(nil, status.Errorf(codes.PermissionDenied, "access denied"))

			_, err := f.srv.QueryBlamelist(f.c, req)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, appstatus.Code(err), should.Equal(codes.PermissionDenied))
		})
	})
}
