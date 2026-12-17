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
	"strings"
	"testing"

	"google.golang.org/genproto/protobuf/field_mask"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/logging/memlogger"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/check"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"

	bb "go.chromium.org/luci/buildbucket"
	"go.chromium.org/luci/buildbucket/appengine/model"
	"go.chromium.org/luci/buildbucket/appengine/rpc/testutil"
	"go.chromium.org/luci/buildbucket/bbperms"
	pb "go.chromium.org/luci/buildbucket/proto"
)

func TestValidateSearchBuilds(t *testing.T) {
	t.Parallel()

	t.Run("validateChange", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			err := validateChange(nil)
			assert.Loosely(t, err, should.ErrLike("host is required"))
		})

		t.Run("empty", func(t *testing.T) {
			ch := &pb.GerritChange{}
			err := validateChange(ch)
			assert.Loosely(t, err, should.ErrLike("host is required"))
		})

		t.Run("change", func(t *testing.T) {
			ch := &pb.GerritChange{
				Host: "host",
			}
			err := validateChange(ch)
			assert.Loosely(t, err, should.ErrLike("change is required"))
		})

		t.Run("patchset", func(t *testing.T) {
			ch := &pb.GerritChange{
				Host:   "host",
				Change: 1,
			}
			err := validateChange(ch)
			assert.Loosely(t, err, should.ErrLike("patchset is required"))
		})

		t.Run("valid", func(t *testing.T) {
			ch := &pb.GerritChange{
				Host:     "host",
				Change:   1,
				Patchset: 1,
			}
			err := validateChange(ch)
			assert.Loosely(t, err, should.BeNil)
		})
	})

	t.Run("validatePredicate", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			err := validatePredicate(nil)
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run("empty", func(t *testing.T) {
			pr := &pb.BuildPredicate{}
			err := validatePredicate(pr)
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run("mutual exclusion", func(t *testing.T) {
			pr := &pb.BuildPredicate{
				Build:      &pb.BuildRange{},
				CreateTime: &pb.TimeRange{},
			}
			err := validatePredicate(pr)
			assert.Loosely(t, err, should.ErrLike("build is mutually exclusive with create_time"))
		})

		t.Run("builder id", func(t *testing.T) {
			t.Run("no project", func(t *testing.T) {
				pr := &pb.BuildPredicate{
					Builder: &pb.BuilderID{Bucket: "bucket"},
				}
				err := validatePredicate(pr)
				assert.Loosely(t, err, should.ErrLike(`builder: project must match "^[a-z0-9\\-_]+$"`))
			})
			t.Run("only project and builder", func(t *testing.T) {
				pr := &pb.BuildPredicate{
					Builder: &pb.BuilderID{
						Project: "project",
						Builder: "builder",
					},
				}
				err := validatePredicate(pr)
				assert.Loosely(t, err, should.ErrLike("builder: bucket is required"))
			})
		})

		t.Run("experiments", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				pr := &pb.BuildPredicate{
					Experiments: []string{""},
				}
				err := validatePredicate(pr)
				assert.Loosely(t, err, should.ErrLike(`too short (expected [+-]$experiment_name)`))
			})
			t.Run("bang", func(t *testing.T) {
				pr := &pb.BuildPredicate{
					Experiments: []string{"!something"},
				}
				err := validatePredicate(pr)
				assert.Loosely(t, err, should.ErrLike(`first character must be + or -`))
			})
			t.Run("canary conflict", func(t *testing.T) {
				pr := &pb.BuildPredicate{
					Experiments: []string{"+" + bb.ExperimentBBCanarySoftware},
					Canary:      pb.Trinary_YES,
				}
				err := validatePredicate(pr)
				assert.Loosely(t, err, should.ErrLike(
					`cannot specify "luci.buildbucket.canary_software" and canary in the same predicate`))
			})
			t.Run("duplicate (bad)", func(t *testing.T) {
				pr := &pb.BuildPredicate{
					Experiments: []string{
						"+" + bb.ExperimentBBCanarySoftware,
						"-" + bb.ExperimentBBCanarySoftware,
					},
				}
				err := validatePredicate(pr)
				assert.Loosely(t, err, should.ErrLike(
					`"luci.buildbucket.canary_software" has both inclusive and exclusive filter`))
			})

			t.Run("ok", func(t *testing.T) {
				pr := &pb.BuildPredicate{
					Experiments: []string{
						"+" + bb.ExperimentBBCanarySoftware,
						"+" + bb.ExperimentNonProduction,
					},
				}
				assert.Loosely(t, validatePredicate(pr), should.BeNil)
			})
			t.Run("duplicate (ok)", func(t *testing.T) {
				pr := &pb.BuildPredicate{
					Experiments: []string{
						"+" + bb.ExperimentBBCanarySoftware,
						"+" + bb.ExperimentBBCanarySoftware,
					},
				}
				assert.Loosely(t, validatePredicate(pr), should.BeNil)
			})
		})

		t.Run("descendant_of and child_of mutual exclusion", func(t *testing.T) {
			pr := &pb.BuildPredicate{
				DescendantOf: 1,
				ChildOf:      1,
			}
			err := validatePredicate(pr)
			assert.Loosely(t, err, should.ErrLike("descendant_of is mutually exclusive with child_of"))
		})
	})

	t.Run("validatePageToken", func(t *testing.T) {
		t.Run("empty token", func(t *testing.T) {
			err := validatePageToken("")
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run("invalid page token", func(t *testing.T) {
			err := validatePageToken("abc")
			assert.Loosely(t, err, should.ErrLike("invalid page_token"))
		})

		t.Run("valid page token", func(t *testing.T) {
			err := validatePageToken("id>123")
			assert.Loosely(t, err, should.BeNil)
		})
	})

	t.Run("validateSearch", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			err := validateSearch(nil)
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run("empty", func(t *testing.T) {
			req := &pb.SearchBuildsRequest{}
			err := validateSearch(req)
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run("page size", func(t *testing.T) {
			t.Run("negative", func(t *testing.T) {
				req := &pb.SearchBuildsRequest{
					PageSize: -1,
				}
				err := validateSearch(req)
				assert.Loosely(t, err, should.ErrLike("page_size cannot be negative"))
			})

			t.Run("zero", func(t *testing.T) {
				req := &pb.SearchBuildsRequest{
					PageSize: 0,
				}
				err := validateSearch(req)
				assert.Loosely(t, err, should.BeNil)
			})

			t.Run("positive", func(t *testing.T) {
				req := &pb.SearchBuildsRequest{
					PageSize: 1,
				}
				err := validateSearch(req)
				assert.Loosely(t, err, should.BeNil)
			})
		})
	})
}

func TestSearchBuilds(t *testing.T) {
	t.Parallel()

	const userID = identity.Identity("user:user@example.com")

	setup := func(t *testing.T) (*Builds, context.Context) {
		t.Helper()
		srv := &Builds{}
		ctx := memory.Use(context.Background())
		ctx = memlogger.Use(ctx)
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: userID,
			FakeDB: authtest.NewFakeDB(
				authtest.MockPermission(userID, "project:bucket", bbperms.BuildersList),
				authtest.MockPermission(userID, "project:bucket", bbperms.BuildsList),
				authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
			),
		})
		datastore.GetTestable(ctx).AutoIndex(true)
		datastore.GetTestable(ctx).Consistent(true)
		testutil.PutBucket(ctx, "project", "bucket", nil)
		assert.Loosely(t, datastore.Put(ctx, &model.Build{
			Proto: &pb.Build{
				Id: 1,
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				SummaryMarkdown: "foo summary",
				Input: &pb.Build_Input{
					GerritChanges: []*pb.GerritChange{
						{Host: "h1"},
						{Host: "h2"},
					},
				},
			},
			BucketID:  "project/bucket",
			BuilderID: "project/bucket/builder",
			Tags:      []string{"k1:v1", "k2:v2"},
		}), should.BeNil)
		assert.Loosely(t, datastore.Put(ctx, &model.Build{
			Proto: &pb.Build{
				Id: 2,
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder2",
				},
			},
			BucketID:  "project/bucket",
			BuilderID: "project/bucket/builder2",
		}), should.BeNil)
		return srv, ctx
	}

	t.Run("query search on Builds", func(t *testing.T) {
		srv, ctx := setup(t)
		req := &pb.SearchBuildsRequest{
			Predicate: &pb.BuildPredicate{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				Tags: []*pb.StringPair{
					{Key: "k1", Value: "v1"},
					{Key: "k2", Value: "v2"},
				},
			},
		}
		rsp, err := srv.SearchBuilds(ctx, req)
		assert.Loosely(t, err, should.BeNil)
		expectedRsp := &pb.SearchBuildsResponse{
			Builds: []*pb.Build{
				{
					Id: 1,
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Input: &pb.Build_Input{
						GerritChanges: []*pb.GerritChange{
							{Host: "h1"},
							{Host: "h2"},
						},
					},
				},
			},
		}
		assert.Loosely(t, rsp, should.Match(expectedRsp))
	})

	t.Run("search builds with field masks", func(t *testing.T) {
		srv, ctx := setup(t)
		b := &model.Build{
			ID: 1,
		}
		key := datastore.KeyForObj(ctx, b)
		assert.Loosely(t, datastore.Put(ctx, &model.BuildInfra{
			Build: key,
			Proto: &pb.BuildInfra{
				Buildbucket: &pb.BuildInfra_Buildbucket{
					Hostname: "example.com",
				},
			},
		}), should.BeNil)
		assert.Loosely(t, datastore.Put(ctx, &model.BuildInputProperties{
			Build: key,
			Proto: &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"input": {
						Kind: &structpb.Value_StringValue{
							StringValue: "input value",
						},
					},
				},
			},
		}), should.BeNil)

		req := &pb.SearchBuildsRequest{
			Fields: &field_mask.FieldMask{
				Paths: []string{"builds.*.id", "builds.*.input", "builds.*.infra"},
			},
		}
		rsp, err := srv.SearchBuilds(ctx, req)
		assert.Loosely(t, err, should.BeNil)
		expectedRsp := &pb.SearchBuildsResponse{
			Builds: []*pb.Build{
				{
					Id: 1,
					Input: &pb.Build_Input{
						GerritChanges: []*pb.GerritChange{
							{Host: "h1"},
							{Host: "h2"},
						},
						Properties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"input": {
									Kind: &structpb.Value_StringValue{
										StringValue: "input value",
									},
								},
							},
						},
					},
					Infra: &pb.BuildInfra{
						Buildbucket: &pb.BuildInfra_Buildbucket{
							Hostname: "example.com",
						},
					},
				},
				{
					Id:    2,
					Input: &pb.Build_Input{},
				},
			},
		}
		assert.Loosely(t, rsp, should.Match(expectedRsp))
	})

	t.Run("search builds with limited access", func(t *testing.T) {
		setupLimited := func(t *testing.T) (*Builds, context.Context, *pb.SearchBuildsRequest) {
			t.Helper()
			srv, ctx := setup(t)
			key := datastore.KeyForObj(ctx, &model.Build{ID: 1})
			s, err := proto.Marshal(&pb.Build{
				Steps: []*pb.Step{
					{
						Name: "step",
					},
				},
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, datastore.Put(ctx, &model.BuildSteps{
				Build:    key,
				Bytes:    s,
				IsZipped: false,
			}), should.BeNil)
			assert.Loosely(t, datastore.Put(ctx, &model.BuildInfra{
				Build: key,
				Proto: &pb.BuildInfra{
					Buildbucket: &pb.BuildInfra_Buildbucket{
						Hostname: "example.com",
					},
					Resultdb: &pb.BuildInfra_ResultDB{
						Hostname:   "rdb.example.com",
						Invocation: "bb-12345",
					},
				},
			}), should.BeNil)
			assert.Loosely(t, datastore.Put(ctx, &model.BuildInputProperties{
				Build: key,
				Proto: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"input": {
							Kind: &structpb.Value_StringValue{
								StringValue: "input value",
							},
						},
					},
				},
			}), should.BeNil)
			assert.Loosely(t, datastore.Put(ctx, &model.BuildOutputProperties{
				Build: key,
				Proto: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"output": {
							Kind: &structpb.Value_StringValue{
								StringValue: "output value",
							},
						},
					},
				},
			}), should.BeNil)

			req := &pb.SearchBuildsRequest{
				Mask: &pb.BuildMask{
					AllFields: true,
				},
			}
			return srv, ctx, req
		}

		t.Run("BuildsGetLimited only", func(t *testing.T) {
			srv, ctx, req := setupLimited(t)
			ctx = auth.WithState(ctx, &authtest.FakeState{
				Identity: userID,
				FakeDB: authtest.NewFakeDB(
					authtest.MockPermission(userID, "project:bucket", bbperms.BuildersList),
					authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGetLimited),
				),
			})

			rsp, err := srv.SearchBuilds(ctx, req)
			assert.Loosely(t, err, should.BeNil)
			expectedRsp := &pb.SearchBuildsResponse{
				Builds: []*pb.Build{
					{
						Id: 1,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Input: &pb.Build_Input{
							GerritChanges: []*pb.GerritChange{
								{Host: "h1"},
								{Host: "h2"},
							},
						},
						Infra: &pb.BuildInfra{
							Resultdb: &pb.BuildInfra_ResultDB{
								Hostname:   "rdb.example.com",
								Invocation: "bb-12345",
							},
						},
					},
					{
						Id: 2,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder2",
						},
						Input: &pb.Build_Input{},
					},
				},
			}
			assert.Loosely(t, rsp, should.Match(expectedRsp))
		})

		t.Run("BuildsList only", func(t *testing.T) {
			srv, ctx, req := setupLimited(t)
			ctx = auth.WithState(ctx, &authtest.FakeState{
				Identity: userID,
				FakeDB: authtest.NewFakeDB(
					authtest.MockPermission(userID, "project:bucket", bbperms.BuildersList),
					authtest.MockPermission(userID, "project:bucket", bbperms.BuildsList),
				),
			})

			rsp, err := srv.SearchBuilds(ctx, req)
			assert.Loosely(t, err, should.BeNil)
			expectedRsp := &pb.SearchBuildsResponse{
				Builds: []*pb.Build{
					{
						Id: 1,
					},
					{
						Id: 2,
					},
				},
			}
			assert.Loosely(t, rsp, should.Match(expectedRsp))
		})
	})
}

func TestLimitResponseSize(t *testing.T) {
	t.Parallel()

	// build returns a build of exactly 1000 bytes. It has no ID, like a build
	// trimmed by a mask without the ID.
	build := func(t *testing.T) *pb.Build {
		t.Helper()
		b := &pb.Build{SummaryMarkdown: strings.Repeat("x", 500)}
		// Pad the summary to make up for the size of everything else.
		b.SummaryMarkdown = strings.Repeat("x", 500+1000-proto.Size(b))
		assert.That(t, proto.Size(b), should.Equal(1000), truth.LineContext())
		return b
	}

	cases := []struct {
		name string
		// numBuilds is the number of builds in the response before limiting.
		// Their IDs are 1, 2, 3, etc.
		numBuilds int
		// pageToken is the next page token of the response before limiting.
		pageToken string
		maxSize   int

		wantNumBuilds int
		wantPageToken string
	}{
		{
			name:    "no builds",
			maxSize: 2500,
		},
		{
			name:          "under the limit",
			numBuilds:     2,
			maxSize:       2500,
			wantNumBuilds: 2,
		},
		{
			name:          "under the limit, keeps the page token",
			numBuilds:     2,
			pageToken:     "id>2",
			maxSize:       2500,
			wantNumBuilds: 2,
			wantPageToken: "id>2",
		},
		{
			name:          "exactly at the limit",
			numBuilds:     2,
			maxSize:       2000,
			wantNumBuilds: 2,
		},
		{
			name:          "over the limit, was the last page",
			numBuilds:     5,
			maxSize:       2500,
			wantNumBuilds: 2,
			wantPageToken: "id>2",
		},
		{
			name:          "over the limit, replaces the page token",
			numBuilds:     5,
			pageToken:     "id>5",
			maxSize:       3999,
			wantNumBuilds: 3,
			wantPageToken: "id>3",
		},
		{
			name:          "always keeps the first build",
			numBuilds:     3,
			maxSize:       10,
			wantNumBuilds: 1,
			wantPageToken: "id>1",
		},
		{
			name:          "the only build is over the limit",
			numBuilds:     1,
			maxSize:       10,
			wantNumBuilds: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			rsp := &pb.SearchBuildsResponse{NextPageToken: tc.pageToken}
			var buildIDs []int64
			for id := 1; id <= tc.numBuilds; id++ {
				rsp.Builds = append(rsp.Builds, build(t))
				buildIDs = append(buildIDs, int64(id))
			}

			limitResponseSize(rsp, buildIDs, tc.maxSize)

			check.Loosely(t, rsp.Builds, should.HaveLength(tc.wantNumBuilds))
			check.That(t, rsp.NextPageToken, should.Equal(tc.wantPageToken))
		})
	}
}

func TestSearchBuildsResponseSize(t *testing.T) {
	t.Parallel()

	const userID = identity.Identity("user:user@example.com")

	ctx := memory.Use(context.Background())
	ctx = memlogger.Use(ctx)
	ctx = auth.WithState(ctx, &authtest.FakeState{
		Identity: userID,
		FakeDB: authtest.NewFakeDB(
			authtest.MockPermission(userID, "project:bucket", bbperms.BuildersList),
			authtest.MockPermission(userID, "project:bucket", bbperms.BuildsList),
			authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
		),
	})
	datastore.GetTestable(ctx).AutoIndex(true)
	datastore.GetTestable(ctx).Consistent(true)
	testutil.PutBucket(ctx, "project", "bucket", nil)

	// Each build has properties of about 1 MB, which is about as much as a
	// Datastore entity can hold. 5 such builds fit in a response, 6 don't.
	const (
		propSize  = 1000 * 1000
		numBuilds = 8
		firstPage = 5
	)
	assert.That(t, firstPage*propSize, should.BeLessThan(maxSearchResponseSize))
	assert.That(t, (firstPage+1)*propSize, should.BeGreaterThan(maxSearchResponseSize))
	var allIDs []int64
	for id := int64(1); id <= numBuilds; id++ {
		allIDs = append(allIDs, id)
		b := &model.Build{
			ID: id,
			Proto: &pb.Build{
				Id: id,
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
			},
			BucketID:  "project/bucket",
			BuilderID: "project/bucket/builder",
		}
		assert.NoErr(t, datastore.Put(ctx, b, &model.BuildInputProperties{
			Build: datastore.KeyForObj(ctx, b),
			Proto: &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"big": structpb.NewStringValue(strings.Repeat("x", propSize)),
				},
			},
		}))
	}

	ids := func(rsp *pb.SearchBuildsResponse) []int64 {
		var ret []int64
		for _, b := range rsp.GetBuilds() {
			ret = append(ret, b.GetId())
		}
		return ret
	}
	srv := &Builds{}
	predicate := &pb.BuildPredicate{
		Builder: &pb.BuilderID{
			Project: "project",
			Bucket:  "bucket",
			Builder: "builder",
		},
	}

	t.Run("small builds", func(t *testing.T) {
		t.Parallel()

		// Without the properties all builds fit in one page.
		rsp, err := srv.SearchBuilds(ctx, &pb.SearchBuildsRequest{
			Predicate: predicate,
			Mask:      &pb.BuildMask{Fields: &field_mask.FieldMask{Paths: []string{"id"}}},
		})
		assert.NoErr(t, err)
		check.That(t, ids(rsp), should.Match(allIDs))
		check.That(t, rsp.NextPageToken, should.Equal(""))
	})

	t.Run("large builds", func(t *testing.T) {
		t.Parallel()

		req := &pb.SearchBuildsRequest{
			Predicate: predicate,
			Mask:      &pb.BuildMask{Fields: &field_mask.FieldMask{Paths: []string{"id", "input.properties"}}},
		}
		rsp, err := srv.SearchBuilds(ctx, req)
		assert.NoErr(t, err)
		check.That(t, ids(rsp), should.Match(allIDs[:firstPage]))
		assert.That(t, rsp.NextPageToken, should.Equal("id>5"))

		// The page token returns the rest.
		req.PageToken = rsp.NextPageToken
		rsp, err = srv.SearchBuilds(ctx, req)
		assert.NoErr(t, err)
		check.That(t, ids(rsp), should.Match(allIDs[firstPage:]))
		check.That(t, rsp.NextPageToken, should.Equal(""))
		for _, b := range rsp.GetBuilds() {
			check.Loosely(t, b.GetInput().GetProperties().GetFields()["big"].GetStringValue(), should.HaveLength(propSize))
		}
	})

	t.Run("large builds, mask without the ID", func(t *testing.T) {
		t.Parallel()

		// The builds in the response have no IDs. The page token must still
		// point after the last returned build.
		req := &pb.SearchBuildsRequest{
			Predicate: predicate,
			Mask:      &pb.BuildMask{Fields: &field_mask.FieldMask{Paths: []string{"input.properties"}}},
		}
		rsp, err := srv.SearchBuilds(ctx, req)
		assert.NoErr(t, err)
		check.Loosely(t, rsp.Builds, should.HaveLength(firstPage))
		check.That(t, ids(rsp), should.Match(make([]int64, firstPage)))
		assert.That(t, rsp.NextPageToken, should.Equal("id>5"))

		// The page token returns the rest.
		req.PageToken = rsp.NextPageToken
		rsp, err = srv.SearchBuilds(ctx, req)
		assert.NoErr(t, err)
		check.Loosely(t, rsp.Builds, should.HaveLength(numBuilds-firstPage))
		check.That(t, rsp.NextPageToken, should.Equal(""))
	})
}
