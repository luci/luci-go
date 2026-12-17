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

package rpc

import (
	"context"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/check"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"

	"go.chromium.org/luci/buildbucket/appengine/internal/config"
	"go.chromium.org/luci/buildbucket/appengine/model"
	"go.chromium.org/luci/buildbucket/appengine/rpc/testutil"
	"go.chromium.org/luci/buildbucket/bbperms"
	pb "go.chromium.org/luci/buildbucket/proto"
)

// propertiesOfSize returns properties of exactly the given size, in bytes of
// their binary encoding.
func propertiesOfSize(t *testing.T, size int) *structpb.Struct {
	t.Helper()
	p := &structpb.Struct{Fields: map[string]*structpb.Value{
		"key": structpb.NewStringValue(strings.Repeat("x", size)),
	}}
	// Shorten the value by the size of everything else.
	overhead := proto.Size(p) - size
	p.Fields["key"] = structpb.NewStringValue(strings.Repeat("x", size-overhead))
	assert.That(t, proto.Size(p), should.Equal(size))
	return p
}

func TestValidateScheduleSizeLimits(t *testing.T) {
	t.Parallel()

	gerritChange := func(project string) []*pb.GerritChange {
		return []*pb.GerritChange{{
			Host:     "example-review.googlesource.com",
			Project:  project,
			Change:   1,
			Patchset: 1,
		}}
	}

	gerritChanges := func(n int) []*pb.GerritChange {
		changes := make([]*pb.GerritChange, n)
		for i := range changes {
			changes[i] = &pb.GerritChange{
				Host:     "example-review.googlesource.com",
				Project:  "project",
				Change:   int64(i + 1),
				Patchset: 1,
			}
		}
		return changes
	}

	cases := []struct {
		name string
		req  func(t *testing.T) *pb.ScheduleBuildRequest
		// wantErr is a substring of the expected error. Empty means that the
		// request must be valid.
		wantErr string
	}{
		{
			name: "properties at the size limit",
			req: func(t *testing.T) *pb.ScheduleBuildRequest {
				return &pb.ScheduleBuildRequest{
					Properties: propertiesOfSize(t, maxRequestedPropertiesSize),
				}
			},
		},
		{
			name: "properties over the size limit",
			req: func(t *testing.T) *pb.ScheduleBuildRequest {
				return &pb.ScheduleBuildRequest{
					Properties: propertiesOfSize(t, maxRequestedPropertiesSize+1),
				}
			},
			wantErr: "properties: too big to accept (1048577 > 1048576 bytes)",
		},
		{
			name: "gerrit project at the length limit",
			req: func(t *testing.T) *pb.ScheduleBuildRequest {
				return &pb.ScheduleBuildRequest{
					GerritChanges: gerritChange(strings.Repeat("p", maxGerritProjectLen)),
				}
			},
		},
		{
			name: "gerrit project over the length limit",
			req: func(t *testing.T) *pb.ScheduleBuildRequest {
				return &pb.ScheduleBuildRequest{
					GerritChanges: gerritChange(strings.Repeat("p", maxGerritProjectLen+1)),
				}
			},
			wantErr: "gerrit_changes: [0]: project must not exceed 1024 bytes",
		},
		{
			name: "gerrit changes at the count limit",
			req: func(t *testing.T) *pb.ScheduleBuildRequest {
				return &pb.ScheduleBuildRequest{
					GerritChanges: gerritChanges(maxGerritChanges),
				}
			},
		},
		{
			name: "gerrit changes over the count limit",
			req: func(t *testing.T) *pb.ScheduleBuildRequest {
				return &pb.ScheduleBuildRequest{
					GerritChanges: gerritChanges(maxGerritChanges + 1),
				}
			},
			wantErr: "gerrit_changes: must not have more than 256 changes",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			req := tc.req(t)
			req.Builder = &pb.BuilderID{Project: "project", Bucket: "bucket", Builder: "builder"}

			err := validateSchedule(context.Background(), req, nil, nil)

			if tc.wantErr == "" {
				check.NoErr(t, err)
			} else {
				check.ErrIsLike(t, err, tc.wantErr)
			}
		})
	}
}

// The size limit is for the properties given in a request. A template build
// may have got more than that from its builder's config.
func TestScheduleBuildFromTemplateOverSizeLimit(t *testing.T) {
	t.Parallel()

	const userID = identity.Identity("user:caller@example.com")

	ctx := memory.Use(context.Background())
	ctx = auth.WithState(ctx, &authtest.FakeState{
		Identity: userID,
		FakeDB: authtest.NewFakeDB(
			authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
			authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAdd),
		),
	})
	assert.NoErr(t, config.SetTestSettingsCfg(ctx, &pb.SettingsCfg{
		Swarming: &pb.SwarmingSettings{
			BbagentPackage: &pb.SwarmingSettings_Package{PackageName: "bbagent/${platform}", Version: "bbagent-version"},
		},
	}))
	testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{Swarming: &pb.Swarming{}})
	testutil.PutBuilder(ctx, "project", "bucket", "builder")

	tmpl := &model.Build{
		ID: 1000,
		Proto: &pb.Build{
			Id:      1000,
			Builder: &pb.BuilderID{Project: "project", Bucket: "bucket", Builder: "builder"},
		},
	}
	tmplProperties := propertiesOfSize(t, maxRequestedPropertiesSize+1)
	assert.NoErr(t, datastore.Put(ctx, tmpl, &model.BuildInputProperties{
		Build: datastore.KeyForObj(ctx, tmpl),
		Proto: tmplProperties,
	}))

	blds, merr := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{{TemplateBuildId: 1000, DryRun: true}}, nil)

	assert.NoErr(t, merr[0])
	assert.That(t, blds[0].Input.Properties, should.Match(tmplProperties))
}
