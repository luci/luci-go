// Copyright 2021 The LUCI Authors.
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
	"math"
	"testing"

	"github.com/golang/mock/gomock"
	"google.golang.org/grpc/codes"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/buildbucket/bbperms"
	buildbucketpb "go.chromium.org/luci/buildbucket/proto"
	buildbucketgrpcpb "go.chromium.org/luci/buildbucket/proto/grpcpb"
	"go.chromium.org/luci/common/proto"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/grpc/appstatus"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/caching"

	"go.chromium.org/luci/milo/internal/projectconfig"
	"go.chromium.org/luci/milo/internal/testutils"
	configpb "go.chromium.org/luci/milo/proto/config"
	milopb "go.chromium.org/luci/milo/proto/v1"
)

func TestListBuilders(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *MiloInternalService) {
		t.Helper()
		ctx := memory.Use(context.Background())
		ctx = caching.WithEmptyProcessCache(ctx)
		ctx = testutils.SetUpTestGlobalCache(ctx)

		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: "user",
			IdentityPermissions: []authtest.RealmPermission{
				{
					Realm:      "this_project:fake.bucket_1",
					Permission: bbperms.BuildersList,
				},
				{
					Realm:      "this_project:fake.bucket_2",
					Permission: bbperms.BuildersList,
				},
				{
					Realm:      "other_project:fake.bucket_2",
					Permission: bbperms.BuildersList,
				},
			},
		})

		datastore.GetTestable(ctx).AddIndexes(&datastore.IndexDefinition{
			Kind: "BuildSummary",
			SortBy: []datastore.IndexColumn{
				{Property: "BuilderID"},
				{Property: "Created", Descending: true},
			},
		})
		datastore.GetTestable(ctx).Consistent(true)
		mockBuildersClient := buildbucketgrpcpb.NewMockBuildersClient(gomock.NewController(t))
		srv := &MiloInternalService{
			GetSettings: func(c context.Context) (*configpb.Settings, error) {
				return &configpb.Settings{
					Buildbucket: &configpb.Settings_Buildbucket{
						Host: "buildbucket_host",
					},
				}, nil
			},
			GetBuildersClient: func(c context.Context, host string, as auth.RPCAuthorityKind) (buildbucketgrpcpb.BuildersClient, error) {
				return mockBuildersClient, nil
			},
		}

		err := datastore.Put(ctx, []*projectconfig.Project{
			{
				ID:  "this_project",
				ACL: projectconfig.ACL{Identities: []identity.Identity{"user"}},
				ExternalBuilderIDs: []string{
					"other_project/bucket_without.access/fake.builder 1",
					"other_project/fake.bucket_2/fake.builder 1",
					"other_project/fake.bucket_2/fake.builder 2",
				},
			},
			{
				ID: "other_project",
			},
		})
		assert.Loosely(t, err, should.BeNil)

		err = datastore.Put(ctx, []*projectconfig.Console{
			{
				Parent: datastore.MakeKey(ctx, "Project", "this_project"),
				ID:     "console1",
				Builders: []string{
					"buildbucket/luci.other_project.fake.bucket_2/fake.builder 2",
					"buildbucket/luci.other_project.bucket_without.access/fake.builder 1",
					"buildbucket/luci.this_project.fake.bucket_2/fake.builder 1",
					"buildbucket/luci.this_project.fake.bucket_1/fake.builder 1",
				},
			},
			{
				Parent: datastore.MakeKey(ctx, "Project", "this_project"),
				ID:     "console2",
				Builders: []string{
					"buildbucket/luci.other_project.fake.bucket_2/fake.builder 1",
					"buildbucket/luci.this_project.fake.bucket_2/fake.builder 1",
					"buildbucket/luci.this_project.fake.bucket_1/fake.builder 2",
				},
			},
		})
		assert.Loosely(t, err, should.BeNil)

		// Mock the first buildbucket ListBuilders response.
		expectedReq := &buildbucketpb.ListBuildersRequest{
			PageSize: 1000,
		}
		mockBuildersClient.
			EXPECT().
			ListBuilders(gomock.Any(), proto.MatcherEqual(expectedReq)).
			MaxTimes(1).
			Return(&buildbucketpb.ListBuildersResponse{
				Builders: []*buildbucketpb.BuilderItem{
					{
						Id: &buildbucketpb.BuilderID{
							Project: "other_project",
							Bucket:  "fake.bucket_2",
							Builder: "fake.builder 1",
						},
					},
					{
						Id: &buildbucketpb.BuilderID{
							Project: "this_project",
							Bucket:  "fake.bucket_1",
							Builder: "fake.builder 1",
						},
					},
					{
						Id: &buildbucketpb.BuilderID{
							Project: "this_project",
							Bucket:  "fake.bucket_1",
							Builder: "fake.builder 2",
						},
					},
				},
				NextPageToken: "page 2",
			}, nil)

		// Mock the second buildbucket ListBuilders response.
		expectedReq = &buildbucketpb.ListBuildersRequest{
			PageSize:  1000,
			PageToken: "page 2",
		}
		mockBuildersClient.
			EXPECT().
			ListBuilders(gomock.Any(), proto.MatcherEqual(expectedReq)).
			MaxTimes(1).
			Return(&buildbucketpb.ListBuildersResponse{
				Builders: []*buildbucketpb.BuilderItem{
					{
						Id: &buildbucketpb.BuilderID{
							Project: "this_project",
							Bucket:  "fake.bucket_2",
							Builder: "fake.builder 1",
						},
					},
					{
						Id: &buildbucketpb.BuilderID{
							Project: "this_project",
							Bucket:  "bucket_without.access",
							Builder: "fake.builder 1",
						},
					},
				},
			}, nil)

		return ctx, srv
	}

	t.Run(`list all builders E2E`, func(t *testing.T) {
		ctx, srv := setup(t)
		// Test the first page.
		// It should return builders from the first page of the buildbucket.ListBuilders Response.
		res, err := srv.ListBuilders(ctx, &milopb.ListBuildersRequest{
			PageSize: 3,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Builders, should.Match([]*buildbucketpb.BuilderItem{
			{
				Id: &buildbucketpb.BuilderID{
					Project: "other_project",
					Bucket:  "fake.bucket_2",
					Builder: "fake.builder 1",
				},
			},
			{
				Id: &buildbucketpb.BuilderID{
					Project: "this_project",
					Bucket:  "fake.bucket_1",
					Builder: "fake.builder 1",
				},
			},
			{
				Id: &buildbucketpb.BuilderID{
					Project: "this_project",
					Bucket:  "fake.bucket_1",
					Builder: "fake.builder 2",
				},
			},
		}))
		assert.Loosely(t, res.NextPageToken, should.NotBeEmpty)

		// Test the second page.
		// It should return builders from the second page of the buildbucket.ListBuilders Response.
		// without returning anything from the external builders list defined in the consoles, since
		// they should be included in the list builders response already.
		res, err = srv.ListBuilders(ctx, &milopb.ListBuildersRequest{
			PageSize:  3,
			PageToken: res.NextPageToken,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Builders, should.Match([]*buildbucketpb.BuilderItem{
			{
				Id: &buildbucketpb.BuilderID{
					Project: "this_project",
					Bucket:  "fake.bucket_2",
					Builder: "fake.builder 1",
				},
			},
		}))
		assert.Loosely(t, res.NextPageToken, should.BeEmpty)
	})

	t.Run(`list project builders E2E`, func(t *testing.T) {
		ctx, srv := setup(t)
		// Test the first page.
		// It should return builders from the first page of the buildbucket.ListBuilders Response.
		// With builders from other_project filtered out.
		res, err := srv.ListBuilders(ctx, &milopb.ListBuildersRequest{
			Project:  "this_project",
			PageSize: 2,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Builders, should.Match([]*buildbucketpb.BuilderItem{
			{
				Id: &buildbucketpb.BuilderID{
					Project: "this_project",
					Bucket:  "fake.bucket_1",
					Builder: "fake.builder 1",
				},
			},
			{
				Id: &buildbucketpb.BuilderID{
					Project: "this_project",
					Bucket:  "fake.bucket_1",
					Builder: "fake.builder 2",
				},
			},
		}))
		assert.Loosely(t, res.NextPageToken, should.NotBeEmpty)

		// Test the second page.
		// It should return builders from the second page of the buildbucket.ListBuilders Response.
		// with accessable external builders filling the rest of the page.
		res, err = srv.ListBuilders(ctx, &milopb.ListBuildersRequest{
			Project:   "this_project",
			PageSize:  2,
			PageToken: res.NextPageToken,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Builders, should.Match([]*buildbucketpb.BuilderItem{
			{
				Id: &buildbucketpb.BuilderID{
					Project: "this_project",
					Bucket:  "fake.bucket_2",
					Builder: "fake.builder 1",
				},
			},
			{
				Id: &buildbucketpb.BuilderID{
					Project: "other_project",
					Bucket:  "fake.bucket_2",
					Builder: "fake.builder 1",
				},
			},
		}))
		assert.Loosely(t, res.NextPageToken, should.NotBeEmpty)

		// Test the third page.
		// It should return the remaining accessible external builders.
		res, err = srv.ListBuilders(ctx, &milopb.ListBuildersRequest{
			Project:   "this_project",
			PageSize:  2,
			PageToken: res.NextPageToken,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Builders, should.Match([]*buildbucketpb.BuilderItem{
			{
				Id: &buildbucketpb.BuilderID{
					Project: "other_project",
					Bucket:  "fake.bucket_2",
					Builder: "fake.builder 2",
				},
			},
		}))
		assert.Loosely(t, res.NextPageToken, should.BeEmpty)
	})

	t.Run(`list group builders E2E`, func(t *testing.T) {
		ctx, srv := setup(t)
		// Test the first page.
		// It should return accessible internal builders first.
		res, err := srv.ListBuilders(ctx, &milopb.ListBuildersRequest{
			Project:  "this_project",
			Group:    "console1",
			PageSize: 2,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Builders, should.Match([]*buildbucketpb.BuilderItem{
			{
				Id: &buildbucketpb.BuilderID{
					Project: "this_project",
					Bucket:  "fake.bucket_1",
					Builder: "fake.builder 1",
				},
			},
			{
				Id: &buildbucketpb.BuilderID{
					Project: "this_project",
					Bucket:  "fake.bucket_2",
					Builder: "fake.builder 1",
				},
			},
		}))
		assert.Loosely(t, res.NextPageToken, should.NotBeEmpty)

		// Test the second page.
		// It should return the remaining accessible external builders.
		res, err = srv.ListBuilders(ctx, &milopb.ListBuildersRequest{
			Project:   "this_project",
			Group:     "console1",
			PageSize:  2,
			PageToken: res.NextPageToken,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Builders, should.Match([]*buildbucketpb.BuilderItem{
			{
				Id: &buildbucketpb.BuilderID{
					Project: "other_project",
					Bucket:  "fake.bucket_2",
					Builder: "fake.builder 2",
				},
			},
		}))
		assert.Loosely(t, res.NextPageToken, should.BeEmpty)
	})

	t.Run(`reject users without access to the project`, func(t *testing.T) {
		ctx, srv := setup(t)
		c := auth.WithState(ctx, &authtest.FakeState{Identity: "user2"})

		_, err := srv.ListBuilders(c, &milopb.ListBuildersRequest{
			Project:  "this_project",
			Group:    "console1",
			PageSize: 2,
		})
		assert.Loosely(t, err, should.NotBeNil)
	})

	t.Run(`reject negative page_token index`, func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name    string
			project string
			group   string
			token   *milopb.ListBuildersPageToken
		}{
			{
				name:    "buildbucket index",
				project: "this_project",
				token:   &milopb.ListBuildersPageToken{NextBuildbucketBuilderIndex: -1},
			},
			{
				name:    "milo index",
				project: "this_project",
				token:   &milopb.ListBuildersPageToken{NextMiloBuilderIndex: -1},
			},
			{
				name:    "group milo index",
				project: "this_project",
				group:   "console1",
				token:   &milopb.ListBuildersPageToken{NextMiloBuilderIndex: -1},
			},
			{
				name:  "min int32 buildbucket index",
				token: &milopb.ListBuildersPageToken{NextBuildbucketBuilderIndex: math.MinInt32},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				ctx, srv := setup(t)
				pageToken, err := serializeListBuildersPageToken(tc.token)
				assert.NoErr(t, err)

				_, err = srv.ListBuilders(ctx, &milopb.ListBuildersRequest{
					Project:   tc.project,
					Group:     tc.group,
					PageSize:  2,
					PageToken: pageToken,
				})
				assert.That(t, appstatus.Code(err), should.Equal(codes.InvalidArgument))
				assert.ErrIsLike(t, err, "page_token index cannot be negative")
			})
		}
	})

	t.Run(`clamp out-of-range page_token index`, func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name         string
			project      string
			group        string
			token        *milopb.ListBuildersPageToken
			wantBuilders []*buildbucketpb.BuilderItem
		}{
			{
				name:  "all builders",
				token: &milopb.ListBuildersPageToken{NextBuildbucketBuilderIndex: 100},
			},
			{
				name:  "all builders max int32",
				token: &milopb.ListBuildersPageToken{NextBuildbucketBuilderIndex: math.MaxInt32},
			},
			{
				name:    "project buildbucket builders",
				project: "this_project",
				token:   &milopb.ListBuildersPageToken{NextBuildbucketBuilderIndex: 100},
				wantBuilders: []*buildbucketpb.BuilderItem{
					{
						Id: &buildbucketpb.BuilderID{
							Project: "other_project",
							Bucket:  "fake.bucket_2",
							Builder: "fake.builder 1",
						},
					},
					{
						Id: &buildbucketpb.BuilderID{
							Project: "other_project",
							Bucket:  "fake.bucket_2",
							Builder: "fake.builder 2",
						},
					},
				},
			},
			{
				name:    "project external builders",
				project: "this_project",
				token:   &milopb.ListBuildersPageToken{NextMiloBuilderIndex: 100},
			},
			{
				name:    "group builders",
				project: "this_project",
				group:   "console1",
				token:   &milopb.ListBuildersPageToken{NextMiloBuilderIndex: 100},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				ctx, srv := setup(t)
				pageToken, err := serializeListBuildersPageToken(tc.token)
				assert.NoErr(t, err)

				res, err := srv.ListBuilders(ctx, &milopb.ListBuildersRequest{
					Project:   tc.project,
					Group:     tc.group,
					PageSize:  2,
					PageToken: pageToken,
				})
				assert.NoErr(t, err)
				if len(tc.wantBuilders) == 0 {
					assert.Loosely(t, res.Builders, should.BeEmpty)
				} else {
					assert.That(t, res.Builders, should.Match(tc.wantBuilders))
				}
				assert.Loosely(t, res.NextPageToken, should.BeEmpty)
			})
		}
	})
}
