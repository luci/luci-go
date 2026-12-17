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
	"crypto/sha256"
	"fmt"
	"math/rand"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	grpcStatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/data/rand/mathrand"
	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/logging/memlogger"
	luciCmProto "go.chromium.org/luci/common/proto"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/common/tsmon"
	"go.chromium.org/luci/gae/filter/txndefer"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"
	rdbPb "go.chromium.org/luci/resultdb/proto/v1"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/caching"
	"go.chromium.org/luci/server/caching/cachingtest"
	"go.chromium.org/luci/server/tq"
	"go.chromium.org/luci/server/tq/tqtesting"

	bb "go.chromium.org/luci/buildbucket"
	"go.chromium.org/luci/buildbucket/appengine/internal/buildtoken"
	"go.chromium.org/luci/buildbucket/appengine/internal/clients"
	"go.chromium.org/luci/buildbucket/appengine/internal/config"
	"go.chromium.org/luci/buildbucket/appengine/internal/metrics"
	"go.chromium.org/luci/buildbucket/appengine/internal/resultdb"
	"go.chromium.org/luci/buildbucket/appengine/model"
	"go.chromium.org/luci/buildbucket/appengine/rpc/testutil"
	taskdefs "go.chromium.org/luci/buildbucket/appengine/tasks/defs"
	"go.chromium.org/luci/buildbucket/bbperms"
	pb "go.chromium.org/luci/buildbucket/proto"
)

func fv(vs ...any) []any {
	ret := []any{"luci.project.bucket", "builder"}
	return append(ret, vs...)
}

func TestScheduleBuild(t *testing.T) {
	t.Parallel()

	// Note: request deduplication IDs depend on a hash of this value.
	const userID = identity.Identity("user:caller@example.com")

	t.Run("builderMatches", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			assert.Loosely(t, builderMatches("", nil), should.BeTrue)
			assert.Loosely(t, builderMatches("project/bucket/builder", nil), should.BeTrue)
		})

		t.Run("empty", func(t *testing.T) {
			p := &pb.BuilderPredicate{}
			assert.Loosely(t, builderMatches("", p), should.BeTrue)
			assert.Loosely(t, builderMatches("project/bucket/builder", p), should.BeTrue)
		})

		t.Run("regex", func(t *testing.T) {
			p := &pb.BuilderPredicate{
				Regex: []string{
					"project/bucket/.+",
				},
			}
			assert.Loosely(t, builderMatches("", p), should.BeFalse)
			assert.Loosely(t, builderMatches("project/bucket/builder", p), should.BeTrue)
			assert.Loosely(t, builderMatches("project/other/builder", p), should.BeFalse)
		})

		t.Run("regex exclude", func(t *testing.T) {
			p := &pb.BuilderPredicate{
				RegexExclude: []string{
					"project/bucket/.+",
				},
			}
			assert.Loosely(t, builderMatches("", p), should.BeTrue)
			assert.Loosely(t, builderMatches("project/bucket/builder", p), should.BeFalse)
			assert.Loosely(t, builderMatches("project/other/builder", p), should.BeTrue)
		})

		t.Run("regex exclude > regex", func(t *testing.T) {
			p := &pb.BuilderPredicate{
				Regex: []string{
					"project/bucket/.+",
				},
				RegexExclude: []string{
					"project/bucket/builder",
				},
			}
			assert.Loosely(t, builderMatches("", p), should.BeFalse)
			assert.Loosely(t, builderMatches("project/bucket/builder", p), should.BeFalse)
			assert.Loosely(t, builderMatches("project/bucket/other", p), should.BeTrue)
		})
	})

	t.Run("generateBuildNumbers", func(t *testing.T) {
		setup := func() context.Context {
			ctx := metrics.WithServiceInfo(memory.Use(context.Background()), "svc", "job", "ins")
			ctx, _ = metrics.WithCustomMetrics(ctx, &pb.SettingsCfg{})
			datastore.GetTestable(ctx).AutoIndex(true)
			datastore.GetTestable(ctx).Consistent(true)
			return ctx
		}

		t.Run("one", func(t *testing.T) {
			ctx := setup()
			blds := []*model.Build{
				{
					Proto: &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					},
				},
			}
			err := generateBuildNumbers(ctx, blds)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, blds, should.Resemble([]*model.Build{
				{
					Proto: &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Number: 1,
					},
					Tags: []string{
						"build_address:luci.project.bucket/builder/1",
					},
				},
			}))
		})

		t.Run("many", func(t *testing.T) {
			ctx := setup()
			blds := []*model.Build{
				{
					Proto: &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder1",
						},
					},
				},
				{
					Proto: &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder2",
						},
					},
				},
				{
					Proto: &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder1",
						},
					},
				},
			}
			err := generateBuildNumbers(ctx, blds)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, blds, should.Resemble([]*model.Build{
				{
					Proto: &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder1",
						},
						Number: 1,
					},
					Tags: []string{
						"build_address:luci.project.bucket/builder1/1",
					},
				},
				{
					Proto: &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder2",
						},
						Number: 1,
					},
					Tags: []string{
						"build_address:luci.project.bucket/builder2/1",
					},
				},
				{
					Proto: &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder1",
						},
						Number: 2,
					},
					Tags: []string{
						"build_address:luci.project.bucket/builder1/2",
					},
				},
			}))
		})
	})

	t.Run("scheduleRequestFromTemplate", func(t *testing.T) {
		setup := func() context.Context {
			ctx := metrics.WithServiceInfo(memory.Use(context.Background()), "svc", "job", "ins")
			datastore.GetTestable(ctx).AutoIndex(true)
			datastore.GetTestable(ctx).Consistent(true)
			ctx = auth.WithState(ctx, &authtest.FakeState{
				Identity: userID,
				FakeDB: authtest.NewFakeDB(
					authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
				),
			})

			testutil.PutBucket(ctx, "project", "bucket", nil)
			return ctx
		}

		t.Run("nil", func(t *testing.T) {
			ctx := setup()
			ret, err := scheduleRequestFromTemplate(ctx, nil)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, ret, should.BeNil)
		})

		t.Run("empty", func(t *testing.T) {
			ctx := setup()
			req := &pb.ScheduleBuildRequest{}
			ret, err := scheduleRequestFromTemplate(ctx, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{}))
			assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{}))
		})

		t.Run("not found", func(t *testing.T) {
			ctx := setup()
			req := &pb.ScheduleBuildRequest{
				TemplateBuildId: 1,
			}
			ret, err := scheduleRequestFromTemplate(ctx, req)
			assert.Loosely(t, err, should.ErrLike("not found"))
			assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
				TemplateBuildId: 1,
			}))
			assert.Loosely(t, ret, should.BeNil)
		})

		t.Run("permission denied", func(t *testing.T) {
			ctx := setup()
			ctx = auth.WithState(ctx, &authtest.FakeState{
				Identity: "user:unauthorized@example.com",
			})
			assert.Loosely(t, datastore.Put(ctx, &model.Build{
				Proto: &pb.Build{
					Id: 1,
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
				},
			}), should.BeNil)
			req := &pb.ScheduleBuildRequest{
				TemplateBuildId: 1,
			}
			ret, err := scheduleRequestFromTemplate(ctx, req)
			assert.Loosely(t, err, should.ErrLike("not found"))
			assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
				TemplateBuildId: 1,
			}))
			assert.Loosely(t, ret, should.BeNil)
		})

		t.Run("canary", func(t *testing.T) {
			t.Run("false default", func(t *testing.T) {
				setupBuild := func(t *testing.T) context.Context {
					t.Helper()
					ctx := setup()
					assert.Loosely(t, datastore.Put(ctx, &model.Build{
						Proto: &pb.Build{
							Id: 1,
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "bucket",
								Builder: "builder",
							},
						},
						Experiments: []string{
							"-" + bb.ExperimentBBCanarySoftware,
						},
					}), should.BeNil)
					return ctx
				}

				t.Run("merge", func(t *testing.T) {
					ctx := setupBuild(t)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Experiments:     map[string]bool{bb.ExperimentBBCanarySoftware: true},
					}
					ret, err := scheduleRequestFromTemplate(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Experiments:     map[string]bool{bb.ExperimentBBCanarySoftware: true},
					}))
					assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: true,
							bb.ExperimentNonProduction:    false,
						},
					}))
				})

				t.Run("ok", func(t *testing.T) {
					ctx := setupBuild(t)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
					}
					ret, err := scheduleRequestFromTemplate(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
					}))
					assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: false,
							bb.ExperimentNonProduction:    false,
						},
					}))
				})
			})

			t.Run("true default", func(t *testing.T) {
				setupBuild := func(t *testing.T) context.Context {
					t.Helper()
					ctx := setup()
					assert.Loosely(t, datastore.Put(ctx, &model.Build{
						Proto: &pb.Build{
							Id: 1,
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "bucket",
								Builder: "builder",
							},
						},
						Experiments: []string{
							"+" + bb.ExperimentBBCanarySoftware,
						},
					}), should.BeNil)
					return ctx
				}

				t.Run("merge", func(t *testing.T) {
					ctx := setupBuild(t)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: false,
						},
					}
					ret, err := scheduleRequestFromTemplate(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: false,
						},
					}))
					assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: false,
							bb.ExperimentNonProduction:    false,
						},
					}))
				})

				t.Run("ok", func(t *testing.T) {
					ctx := setupBuild(t)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
					}
					ret, err := scheduleRequestFromTemplate(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
					}))
					assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: true,
							bb.ExperimentNonProduction:    false,
						},
					}))
				})
			})
		})

		t.Run("critical", func(t *testing.T) {
			setupBuild := func(t *testing.T) context.Context {
				t.Helper()
				ctx := setup()
				assert.Loosely(t, datastore.Put(ctx, &model.Build{
					Proto: &pb.Build{
						Id: 1,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Critical: pb.Trinary_YES,
					},
					Experiments: []string{"-" + bb.ExperimentBBCanarySoftware},
				}), should.BeNil)
				return ctx
			}

			t.Run("merge", func(t *testing.T) {
				ctx := setupBuild(t)
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
					Critical:        pb.Trinary_NO,
				}
				ret, err := scheduleRequestFromTemplate(ctx, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
					Critical:        pb.Trinary_NO,
				}))
				assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Critical: pb.Trinary_NO,
					Experiments: map[string]bool{
						bb.ExperimentBBCanarySoftware: false,
						bb.ExperimentNonProduction:    false,
					},
				}))
			})

			t.Run("ok", func(t *testing.T) {
				ctx := setupBuild(t)
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
				}
				ret, err := scheduleRequestFromTemplate(ctx, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
				}))
				assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Critical: pb.Trinary_YES,
					Experiments: map[string]bool{
						bb.ExperimentBBCanarySoftware: false,
						bb.ExperimentNonProduction:    false,
					},
				}))
			})
		})

		t.Run("exe", func(t *testing.T) {
			setupBuild := func(t *testing.T) context.Context {
				t.Helper()
				ctx := setup()
				assert.Loosely(t, datastore.Put(ctx, &model.Build{
					Proto: &pb.Build{
						Id: 1,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Exe: &pb.Executable{
							CipdPackage: "package",
							CipdVersion: "version",
						},
					},
					Experiments: []string{"-" + bb.ExperimentBBCanarySoftware},
				}), should.BeNil)
				return ctx
			}

			t.Run("merge", func(t *testing.T) {
				t.Run("empty", func(t *testing.T) {
					ctx := setupBuild(t)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Exe:             &pb.Executable{},
					}
					ret, err := scheduleRequestFromTemplate(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Exe:             &pb.Executable{},
					}))
					assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Exe: &pb.Executable{},
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: false,
							bb.ExperimentNonProduction:    false,
						},
					}))
				})

				t.Run("non-empty", func(t *testing.T) {
					ctx := setupBuild(t)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Exe: &pb.Executable{
							CipdPackage: "package",
							CipdVersion: "new",
						},
					}
					ret, err := scheduleRequestFromTemplate(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Exe: &pb.Executable{
							CipdPackage: "package",
							CipdVersion: "new",
						},
					}))
					assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: false,
							bb.ExperimentNonProduction:    false,
						},
						Exe: &pb.Executable{
							CipdPackage: "package",
							CipdVersion: "new",
						},
					}))
				})
			})

			t.Run("ok", func(t *testing.T) {
				ctx := setupBuild(t)
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
				}
				ret, err := scheduleRequestFromTemplate(ctx, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
				}))
				assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Experiments: map[string]bool{
						bb.ExperimentBBCanarySoftware: false,
						bb.ExperimentNonProduction:    false,
					},
					Exe: &pb.Executable{
						CipdPackage: "package",
						CipdVersion: "version",
					},
				}))
			})
		})

		t.Run("gerrit changes", func(t *testing.T) {
			setupBuild := func(t *testing.T) context.Context {
				t.Helper()
				ctx := setup()
				assert.Loosely(t, datastore.Put(ctx, &model.Build{
					Proto: &pb.Build{
						Id: 1,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Input: &pb.Build_Input{
							GerritChanges: []*pb.GerritChange{
								{
									Host:     "example.com",
									Project:  "project",
									Change:   1,
									Patchset: 1,
								},
							},
						},
					},
					Experiments: []string{"-" + bb.ExperimentBBCanarySoftware},
				}), should.BeNil)
				return ctx
			}

			t.Run("merge", func(t *testing.T) {
				t.Run("empty", func(t *testing.T) {
					ctx := setupBuild(t)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						GerritChanges:   []*pb.GerritChange{},
					}
					ret, err := scheduleRequestFromTemplate(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						GerritChanges:   []*pb.GerritChange{},
					}))
					assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: false,
							bb.ExperimentNonProduction:    false,
						},
						GerritChanges: []*pb.GerritChange{
							{
								Host:     "example.com",
								Project:  "project",
								Change:   1,
								Patchset: 1,
							},
						},
					}))
				})

				t.Run("non-empty", func(t *testing.T) {
					ctx := setupBuild(t)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						GerritChanges: []*pb.GerritChange{
							{
								Host:     "example.com",
								Project:  "project",
								Change:   1,
								Patchset: 2,
							},
						},
					}
					ret, err := scheduleRequestFromTemplate(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						GerritChanges: []*pb.GerritChange{
							{
								Host:     "example.com",
								Project:  "project",
								Change:   1,
								Patchset: 2,
							},
						},
					}))
					assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: false,
							bb.ExperimentNonProduction:    false,
						},
						GerritChanges: []*pb.GerritChange{
							{
								Host:     "example.com",
								Project:  "project",
								Change:   1,
								Patchset: 2,
							},
						},
					}))
				})
			})

			t.Run("ok", func(t *testing.T) {
				ctx := setupBuild(t)
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
				}
				ret, err := scheduleRequestFromTemplate(ctx, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
				}))
				assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Experiments: map[string]bool{
						bb.ExperimentBBCanarySoftware: false,
						bb.ExperimentNonProduction:    false,
					},
					GerritChanges: []*pb.GerritChange{
						{
							Host:     "example.com",
							Project:  "project",
							Change:   1,
							Patchset: 1,
						},
					},
				}))
			})
		})

		t.Run("gitiles commit", func(t *testing.T) {
			ctx := setup()
			assert.Loosely(t, datastore.Put(ctx, &model.Build{
				Proto: &pb.Build{
					Id: 1,
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Input: &pb.Build_Input{
						GitilesCommit: &pb.GitilesCommit{
							Host:    "example.com",
							Project: "project",
							Ref:     "refs/heads/master",
						},
					},
				},
				Experiments: []string{"-" + bb.ExperimentBBCanarySoftware},
			}), should.BeNil)
			req := &pb.ScheduleBuildRequest{
				TemplateBuildId: 1,
			}
			ret, err := scheduleRequestFromTemplate(ctx, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
				TemplateBuildId: 1,
			}))
			assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				Experiments: map[string]bool{
					bb.ExperimentBBCanarySoftware: false,
					bb.ExperimentNonProduction:    false,
				},
				GitilesCommit: &pb.GitilesCommit{
					Host:    "example.com",
					Project: "project",
					Ref:     "refs/heads/master",
				},
			}))
		})

		t.Run("input properties", func(t *testing.T) {
			setupBuild := func(t *testing.T) context.Context {
				t.Helper()
				ctx := setup()
				assert.Loosely(t, datastore.Put(ctx, &model.Build{
					Proto: &pb.Build{
						Id: 1,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					},
					Experiments: []string{"-" + bb.ExperimentBBCanarySoftware},
				}), should.BeNil)
				return ctx
			}

			t.Run("empty", func(t *testing.T) {
				setupEmpty := func(t *testing.T) context.Context {
					t.Helper()
					ctx := setupBuild(t)
					assert.Loosely(t, datastore.Put(ctx, &model.BuildInputProperties{
						Build: datastore.MakeKey(ctx, "Build", 1),
					}), should.BeNil)
					return ctx
				}

				t.Run("merge", func(t *testing.T) {
					ctx := setupEmpty(t)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Properties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"input": {
									Kind: &structpb.Value_StringValue{
										StringValue: "input value",
									},
								},
							},
						},
					}
					ret, err := scheduleRequestFromTemplate(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Properties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"input": {
									Kind: &structpb.Value_StringValue{
										StringValue: "input value",
									},
								},
							},
						},
					}))
					assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: false,
							bb.ExperimentNonProduction:    false,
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
					}))
				})

				t.Run("ok", func(t *testing.T) {
					ctx := setupEmpty(t)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
					}
					ret, err := scheduleRequestFromTemplate(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
					}))
					assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: false,
							bb.ExperimentNonProduction:    false,
						},
					}))
				})
			})

			t.Run("non-empty", func(t *testing.T) {
				setupNonEmpty := func(t *testing.T) context.Context {
					t.Helper()
					ctx := setupBuild(t)
					assert.Loosely(t, datastore.Put(ctx, &model.BuildInputProperties{
						Build: datastore.MakeKey(ctx, "Build", 1),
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
					return ctx
				}

				t.Run("merge", func(t *testing.T) {
					t.Run("empty", func(t *testing.T) {
						ctx := setupNonEmpty(t)
						req := &pb.ScheduleBuildRequest{
							TemplateBuildId: 1,
							Properties:      &structpb.Struct{},
						}
						ret, err := scheduleRequestFromTemplate(ctx, req)
						assert.Loosely(t, err, should.BeNil)
						assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
							TemplateBuildId: 1,
							Properties:      &structpb.Struct{},
						}))
						assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "bucket",
								Builder: "builder",
							},
							Experiments: map[string]bool{
								bb.ExperimentBBCanarySoftware: false,
								bb.ExperimentNonProduction:    false,
							},
							Properties: &structpb.Struct{},
						}))
					})

					t.Run("non-empty", func(t *testing.T) {
						ctx := setupNonEmpty(t)
						req := &pb.ScheduleBuildRequest{
							TemplateBuildId: 1,
							Properties: &structpb.Struct{
								Fields: map[string]*structpb.Value{
									"other": {
										Kind: &structpb.Value_StringValue{
											StringValue: "other value",
										},
									},
								},
							},
						}
						ret, err := scheduleRequestFromTemplate(ctx, req)
						assert.Loosely(t, err, should.BeNil)
						assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
							TemplateBuildId: 1,
							Properties: &structpb.Struct{
								Fields: map[string]*structpb.Value{
									"other": {
										Kind: &structpb.Value_StringValue{
											StringValue: "other value",
										},
									},
								},
							},
						}))
						assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "bucket",
								Builder: "builder",
							},
							Experiments: map[string]bool{
								bb.ExperimentBBCanarySoftware: false,
								bb.ExperimentNonProduction:    false,
							},
							Properties: &structpb.Struct{
								Fields: map[string]*structpb.Value{
									"other": {
										Kind: &structpb.Value_StringValue{
											StringValue: "other value",
										},
									},
								},
							},
						}))
					})
				})

				t.Run("ok", func(t *testing.T) {
					ctx := setupNonEmpty(t)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
					}
					ret, err := scheduleRequestFromTemplate(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
					}))
					assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: false,
							bb.ExperimentNonProduction:    false,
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
					}))
				})
			})
		})

		t.Run("tags", func(t *testing.T) {
			setupBuild := func(t *testing.T) context.Context {
				t.Helper()
				ctx := setup()
				assert.Loosely(t, datastore.Put(ctx, &model.Build{
					Proto: &pb.Build{
						Id: 1,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					},
					Tags: []string{
						"key:value",
					},
					Experiments: []string{"-" + bb.ExperimentBBCanarySoftware},
				}), should.BeNil)
				return ctx
			}

			t.Run("merge", func(t *testing.T) {
				t.Run("empty", func(t *testing.T) {
					ctx := setupBuild(t)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Tags:            []*pb.StringPair{},
					}
					ret, err := scheduleRequestFromTemplate(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Tags:            []*pb.StringPair{},
					}))
					assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: false,
							bb.ExperimentNonProduction:    false,
						},
						Tags: []*pb.StringPair{
							{
								Key:   "key",
								Value: "value",
							},
						},
					}))
				})

				t.Run("non-empty", func(t *testing.T) {
					ctx := setupBuild(t)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Tags: []*pb.StringPair{
							{
								Key:   "other",
								Value: "other",
							},
						},
					}
					ret, err := scheduleRequestFromTemplate(ctx, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
						TemplateBuildId: 1,
						Tags: []*pb.StringPair{
							{
								Key:   "other",
								Value: "other",
							},
						},
					}))
					assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Experiments: map[string]bool{
							bb.ExperimentBBCanarySoftware: false,
							bb.ExperimentNonProduction:    false,
						},
						Tags: []*pb.StringPair{
							{
								Key:   "other",
								Value: "other",
							},
						},
					}))
				})
			})

			t.Run("ok", func(t *testing.T) {
				ctx := setupBuild(t)
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
				}
				ret, err := scheduleRequestFromTemplate(ctx, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
				}))
				assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Experiments: map[string]bool{
						bb.ExperimentBBCanarySoftware: false,
						bb.ExperimentNonProduction:    false,
					},
					Tags: []*pb.StringPair{
						{
							Key:   "key",
							Value: "value",
						},
					},
				}))
			})
		})

		t.Run("requested dimensions", func(t *testing.T) {
			setupBuild := func(t *testing.T) context.Context {
				t.Helper()
				ctx := setup()
				assert.Loosely(t, datastore.Put(ctx, &model.Build{
					Proto: &pb.Build{
						Id: 1,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					},
					Experiments: []string{"-" + bb.ExperimentBBCanarySoftware},
				}), should.BeNil)
				assert.Loosely(t, datastore.Put(ctx, &model.BuildInfra{
					Build: datastore.MakeKey(ctx, "Build", 1),
					Proto: &pb.BuildInfra{
						Buildbucket: &pb.BuildInfra_Buildbucket{
							Hostname: "app.appspot.com",
							RequestedDimensions: []*pb.RequestedDimension{
								{Key: "key_in_db", Value: "value_in_db"},
							},
						},
					},
				}), should.BeNil)
				return ctx
			}

			t.Run("ok", func(t *testing.T) {
				ctx := setupBuild(t)
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
				}
				ret, err := scheduleRequestFromTemplate(ctx, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Dimensions: []*pb.RequestedDimension{
						{Key: "key_in_db", Value: "value_in_db"},
					},
					Experiments: map[string]bool{
						bb.ExperimentBBCanarySoftware: false,
						bb.ExperimentNonProduction:    false,
					},
				}))
			})

			t.Run("override", func(t *testing.T) {
				ctx := setupBuild(t)
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
					Dimensions: []*pb.RequestedDimension{
						{Key: "key_in_req", Value: "value_in_req"},
					},
				}
				ret, err := scheduleRequestFromTemplate(ctx, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Dimensions: []*pb.RequestedDimension{
						{Key: "key_in_req", Value: "value_in_req"},
					},
					Experiments: map[string]bool{
						bb.ExperimentBBCanarySoftware: false,
						bb.ExperimentNonProduction:    false,
					},
				}))
			})
		})

		t.Run("priority", func(t *testing.T) {
			setupBuild := func(t *testing.T) context.Context {
				t.Helper()
				ctx := setup()
				assert.Loosely(t, datastore.Put(ctx, &model.Build{
					Proto: &pb.Build{
						Id: 1,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					},
					Experiments: []string{"-" + bb.ExperimentBBCanarySoftware},
				}), should.BeNil)
				assert.Loosely(t, datastore.Put(ctx, &model.BuildInfra{
					Build: datastore.MakeKey(ctx, "Build", 1),
					Proto: &pb.BuildInfra{
						Swarming: &pb.BuildInfra_Swarming{
							Priority: int32(30),
						},
					},
				}), should.BeNil)
				return ctx
			}

			t.Run("ok", func(t *testing.T) {
				ctx := setupBuild(t)
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
				}
				ret, err := scheduleRequestFromTemplate(ctx, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Priority: int32(30),
					Experiments: map[string]bool{
						bb.ExperimentBBCanarySoftware: false,
						bb.ExperimentNonProduction:    false,
					},
				}))
			})

			t.Run("override", func(t *testing.T) {
				ctx := setupBuild(t)
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
					Priority:        int32(25),
				}
				ret, err := scheduleRequestFromTemplate(ctx, req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Priority: int32(25),
					Experiments: map[string]bool{
						bb.ExperimentBBCanarySoftware: false,
						bb.ExperimentNonProduction:    false,
					},
				}))
			})
		})

		t.Run("ok", func(t *testing.T) {
			ctx := setup()
			assert.Loosely(t, datastore.Put(ctx, &model.Build{
				Proto: &pb.Build{
					Id: 1,
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
				},
				Experiments: []string{"-" + bb.ExperimentBBCanarySoftware},
			}), should.BeNil)
			req := &pb.ScheduleBuildRequest{
				TemplateBuildId: 1,
			}
			ret, err := scheduleRequestFromTemplate(ctx, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, req, should.Resemble(&pb.ScheduleBuildRequest{
				TemplateBuildId: 1,
			}))
			assert.Loosely(t, ret, should.Resemble(&pb.ScheduleBuildRequest{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				Experiments: map[string]bool{
					bb.ExperimentBBCanarySoftware: false,
					bb.ExperimentNonProduction:    false,
				},
			}))
		})
	})

	t.Run("setDimensions", func(t *testing.T) {
		t.Run("config", func(t *testing.T) {
			t.Run("omit", func(t *testing.T) {
				cfg := &pb.BuilderConfig{
					Dimensions: []string{
						"key:",
					},
				}
				b := &pb.Build{
					Infra: &pb.BuildInfra{
						Backend: &pb.BuildInfra_Backend{},
					},
				}

				setDimensions(nil, cfg, b)
				assert.Loosely(t, b.Infra.Backend, should.Resemble(&pb.BuildInfra_Backend{}))
			})

			t.Run("simple", func(t *testing.T) {
				cfg := &pb.BuilderConfig{
					Dimensions: []string{
						"key:value",
					},
				}
				b := &pb.Build{
					Infra: &pb.BuildInfra{
						Backend: &pb.BuildInfra_Backend{},
					},
				}

				setDimensions(nil, cfg, b)
				assert.Loosely(t, b.Infra.Backend, should.Resemble(&pb.BuildInfra_Backend{
					TaskDimensions: []*pb.RequestedDimension{
						{
							Key:   "key",
							Value: "value",
						},
					},
				}))
			})

			t.Run("expiration", func(t *testing.T) {
				cfg := &pb.BuilderConfig{
					Dimensions: []string{
						"1:key:value",
					},
				}
				b := &pb.Build{
					Infra: &pb.BuildInfra{
						Backend: &pb.BuildInfra_Backend{},
					},
				}

				setDimensions(nil, cfg, b)
				assert.Loosely(t, b.Infra.Backend, should.Resemble(&pb.BuildInfra_Backend{
					TaskDimensions: []*pb.RequestedDimension{
						{
							Expiration: &durationpb.Duration{
								Seconds: 1,
							},
							Key:   "key",
							Value: "value",
						},
					},
				}))
			})

			t.Run("many", func(t *testing.T) {
				cfg := &pb.BuilderConfig{
					Dimensions: []string{
						"key:",
						"key:value",
						"key:value:",
						"key:val:ue",
						"0:key:",
						"0:key:value",
						"0:key:value:",
						"0:key:val:ue",
						"1:key:",
						"1:key:value",
						"1:key:value:",
						"1:key:val:ue",
					},
				}
				b := &pb.Build{
					Infra: &pb.BuildInfra{
						Backend: &pb.BuildInfra_Backend{},
					},
				}

				setDimensions(nil, cfg, b)
				assert.Loosely(t, b.Infra, should.Resemble(&pb.BuildInfra{
					Backend: &pb.BuildInfra_Backend{
						TaskDimensions: []*pb.RequestedDimension{
							{
								Key:   "key",
								Value: "value",
							},
							{
								Key:   "key",
								Value: "value:",
							},
							{
								Key:   "key",
								Value: "val:ue",
							},
							{
								Key:   "key",
								Value: "value",
							},
							{
								Key:   "key",
								Value: "value:",
							},
							{
								Key:   "key",
								Value: "val:ue",
							},
							{
								Expiration: &durationpb.Duration{
									Seconds: 1,
								},
								Key:   "key",
								Value: "value",
							},
							{
								Expiration: &durationpb.Duration{
									Seconds: 1,
								},
								Key:   "key",
								Value: "value:",
							},
							{
								Expiration: &durationpb.Duration{
									Seconds: 1,
								},
								Key:   "key",
								Value: "val:ue",
							},
						},
					},
				}))
			})

			t.Run("auto builder", func(t *testing.T) {
				cfg := &pb.BuilderConfig{
					AutoBuilderDimension: pb.Toggle_YES,
					Name:                 "builder",
				}
				b := &pb.Build{
					Infra: &pb.BuildInfra{
						Backend: &pb.BuildInfra_Backend{},
					},
				}

				setDimensions(nil, cfg, b)
				assert.Loosely(t, b.Infra.Backend, should.Resemble(&pb.BuildInfra_Backend{
					TaskDimensions: []*pb.RequestedDimension{
						{
							Key:   "builder",
							Value: "builder",
						},
					},
				}))
			})

			t.Run("builder > auto builder", func(t *testing.T) {
				cfg := &pb.BuilderConfig{
					AutoBuilderDimension: pb.Toggle_YES,
					Dimensions: []string{
						"1:builder:cfg builder",
					},
					Name: "auto builder",
				}
				b := &pb.Build{
					Infra: &pb.BuildInfra{
						Backend: &pb.BuildInfra_Backend{},
					},
				}

				setDimensions(nil, cfg, b)
				assert.Loosely(t, b.Infra.Backend, should.Resemble(&pb.BuildInfra_Backend{
					TaskDimensions: []*pb.RequestedDimension{
						{
							Expiration: &durationpb.Duration{
								Seconds: 1,
							},
							Key:   "builder",
							Value: "cfg builder",
						},
					},
				}))
			})

			t.Run("omit builder > auto builder", func(t *testing.T) {
				cfg := &pb.BuilderConfig{
					AutoBuilderDimension: pb.Toggle_YES,
					Dimensions: []string{
						"builder:",
					},
					Name: "auto builder",
				}
				b := &pb.Build{
					Infra: &pb.BuildInfra{
						Backend: &pb.BuildInfra_Backend{},
					},
				}

				setDimensions(nil, cfg, b)
				assert.Loosely(t, b.Infra.Backend, should.Resemble(&pb.BuildInfra_Backend{}))
			})
		})

		t.Run("request", func(t *testing.T) {
			req := &pb.ScheduleBuildRequest{
				Dimensions: []*pb.RequestedDimension{
					{
						Expiration: &durationpb.Duration{
							Seconds: 1,
						},
						Key:   "key",
						Value: "value",
					},
				},
			}
			b := &pb.Build{
				Infra: &pb.BuildInfra{
					Backend: &pb.BuildInfra_Backend{},
				},
			}

			setDimensions(req, nil, b)
			assert.Loosely(t, b.Infra.Backend, should.Resemble(&pb.BuildInfra_Backend{
				TaskDimensions: []*pb.RequestedDimension{
					{
						Expiration: &durationpb.Duration{
							Seconds: 1,
						},
						Key:   "key",
						Value: "value",
					},
				},
			}))
		})

		t.Run("request > config", func(t *testing.T) {
			req := &pb.ScheduleBuildRequest{
				Dimensions: []*pb.RequestedDimension{
					{
						Expiration: &durationpb.Duration{
							Seconds: 1,
						},
						Key:   "req only",
						Value: "req value",
					},
					{
						Key:   "req only",
						Value: "req value",
					},
					{
						Key:   "key",
						Value: "req value",
					},
					{
						Key:   "key_to_exclude",
						Value: "",
					},
				},
			}
			cfg := &pb.BuilderConfig{
				AutoBuilderDimension: pb.Toggle_YES,
				Dimensions: []string{
					"1:cfg only:cfg value",
					"cfg only:cfg value",
					"cfg only:",
					"1:key:cfg value",
					"1:key_to_exclude:cfg value",
				},
				Name: "auto builder",
			}
			b := &pb.Build{
				Infra: &pb.BuildInfra{
					Backend: &pb.BuildInfra_Backend{},
				},
			}

			setDimensions(req, cfg, b)
			assert.Loosely(t, b.Infra.Backend, should.Resemble(&pb.BuildInfra_Backend{
				TaskDimensions: []*pb.RequestedDimension{
					{
						Key:   "builder",
						Value: "auto builder",
					},
					{
						Key:   "cfg only",
						Value: "cfg value",
					},
					{
						Expiration: &durationpb.Duration{
							Seconds: 1,
						},
						Key:   "cfg only",
						Value: "cfg value",
					},
					{
						Key:   "key",
						Value: "req value",
					},
					{
						Key:   "req only",
						Value: "req value",
					},
					{
						Expiration: &durationpb.Duration{
							Seconds: 1,
						},
						Key:   "req only",
						Value: "req value",
					},
				},
			}))
		})
	})

	t.Run("setExecutable", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			b := &pb.Build{}

			setExecutable(nil, nil, b)
			assert.Loosely(t, b.Exe, should.Resemble(&pb.Executable{}))
		})

		t.Run("request only", func(t *testing.T) {
			req := &pb.ScheduleBuildRequest{
				Exe: &pb.Executable{
					CipdPackage: "package",
					CipdVersion: "version",
					Cmd:         []string{"command"},
				},
			}
			b := &pb.Build{}

			setExecutable(req, nil, b)
			assert.Loosely(t, b.Exe, should.Resemble(&pb.Executable{
				CipdVersion: "version",
			}))
		})

		t.Run("config only", func(t *testing.T) {
			t.Run("exe", func(t *testing.T) {
				cfg := &pb.BuilderConfig{
					Exe: &pb.Executable{
						CipdPackage: "package",
						CipdVersion: "version",
						Cmd:         []string{"command"},
					},
				}
				b := &pb.Build{}

				setExecutable(nil, cfg, b)
				assert.Loosely(t, b.Exe, should.Resemble(&pb.Executable{
					CipdPackage: "package",
					CipdVersion: "version",
					Cmd:         []string{"command"},
				}))
			})

			t.Run("recipe", func(t *testing.T) {
				cfg := &pb.BuilderConfig{
					Exe: &pb.Executable{
						CipdPackage: "package 1",
						CipdVersion: "version 1",
						Cmd:         []string{"command"},
					},
					Recipe: &pb.BuilderConfig_Recipe{
						CipdPackage: "package 2",
						CipdVersion: "version 2",
					},
				}
				b := &pb.Build{}

				setExecutable(nil, cfg, b)
				assert.Loosely(t, b.Exe, should.Resemble(&pb.Executable{
					CipdPackage: "package 2",
					CipdVersion: "version 2",
					Cmd:         []string{"command"},
				}))
			})
		})

		t.Run("request > config", func(t *testing.T) {
			req := &pb.ScheduleBuildRequest{
				Exe: &pb.Executable{
					CipdPackage: "package 1",
					CipdVersion: "version 1",
					Cmd:         []string{"command 1"},
				},
			}
			cfg := &pb.BuilderConfig{
				Exe: &pb.Executable{
					CipdPackage: "package 2",
					CipdVersion: "version 2",
					Cmd:         []string{"command 2"},
				},
			}
			b := &pb.Build{}

			setExecutable(req, cfg, b)
			assert.Loosely(t, b.Exe, should.Resemble(&pb.Executable{
				CipdPackage: "package 2",
				CipdVersion: "version 1",
				Cmd:         []string{"command 2"},
			}))
		})
	})

	t.Run("setExperiments", func(t *testing.T) {
		type expFixture struct {
			gCfg        *pb.SettingsCfg
			cfg         *pb.BuilderConfig
			ent         *model.Build
			expect      *model.Build
			req         *pb.ScheduleBuildRequest
			setExps     func(params *scheduleBuildsParams)
			initReasons func() map[string]pb.BuildInfra_Buildbucket_ExperimentReason
		}

		setup := func() *expFixture {
			ctx := mathrand.Set(memory.Use(context.Background()), rand.New(rand.NewSource(1)))
			ctx = metrics.WithServiceInfo(ctx, "svc", "job", "ins")

			// settings.cfg
			gCfg := &pb.SettingsCfg{
				Experiment: &pb.ExperimentSettings{},
			}

			// builder config
			cfg := &pb.BuilderConfig{
				Experiments: map[string]int32{},
			}

			// base datastore entity (and embedded Build Proto)
			ent := &model.Build{
				Proto: &pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Exe: &pb.Executable{},
					Infra: &pb.BuildInfra{
						Buildbucket: &pb.BuildInfra_Buildbucket{
							Hostname: "app.appspot.com",
						},
					},
					Input: &pb.Build_Input{},
				},
			}

			expect := &model.Build{
				Proto: &pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Exe: &pb.Executable{
						Cmd: []string{"recipes"},
					},
					Infra: &pb.BuildInfra{
						Buildbucket: &pb.BuildInfra_Buildbucket{
							Hostname: "app.appspot.com",
						},
					},
					Input: &pb.Build_Input{},
				},
			}

			req := &pb.ScheduleBuildRequest{
				Experiments: map[string]bool{},
			}

			return &expFixture{
				gCfg:   gCfg,
				cfg:    cfg,
				ent:    ent,
				expect: expect,
				req:    req,
				setExps: func(params *scheduleBuildsParams) {
					normalizeSchedule(req)
					setExperiments(ctx, req, cfg, gCfg, ent.Proto, params)
					setExperimentsFromProto(ent)
				},
				initReasons: func() map[string]pb.BuildInfra_Buildbucket_ExperimentReason {
					er := make(map[string]pb.BuildInfra_Buildbucket_ExperimentReason)
					expect.Proto.Infra.Buildbucket.ExperimentReasons = er
					return er
				},
			}
		}

		t.Run("nil", func(t *testing.T) {
			f := setup()
			f.setExps(nil)
			assert.Loosely(t, f.ent, should.Resemble(f.expect))
		})

		t.Run("dice rolling works", func(t *testing.T) {
			f := setup()
			for i := 0; i < 100; i += 10 {
				f.cfg.Experiments["exp"+strconv.Itoa(i)] = int32(i)
			}
			f.setExps(nil)

			assert.Loosely(t, f.ent.Proto.Input.Experiments, should.Resemble([]string{
				"exp60", "exp70", "exp80", "exp90",
			}))
		})

		t.Run("command", func(t *testing.T) {
			t.Run("recipes", func(t *testing.T) {
				f := setup()
				f.req.Experiments[bb.ExperimentBBAgent] = false
				f.setExps(nil)

				assert.Loosely(t, f.ent.Proto.Exe, should.Resemble(&pb.Executable{
					Cmd: []string{"recipes"},
				}))
				assert.Loosely(t, f.ent.Proto.Infra.Buildbucket.ExperimentReasons[bb.ExperimentBBAgent],
					should.Equal(pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED))
			})

			t.Run("recipes (explicit)", func(t *testing.T) {
				f := setup()
				f.ent.Proto.Exe.Cmd = []string{"recipes"}
				f.req.Experiments[bb.ExperimentBBAgent] = false
				f.setExps(nil)

				assert.Loosely(t, f.ent.Proto.Exe, should.Resemble(&pb.Executable{
					Cmd: []string{"recipes"},
				}))
				assert.Loosely(t, f.ent.Proto.Input.Experiments, should.BeEmpty)
				assert.Loosely(t, f.ent.Proto.Infra.Buildbucket.ExperimentReasons[bb.ExperimentBBAgent],
					should.Equal(pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_BUILDER_CONFIG))
			})

			t.Run("luciexe (experiment)", func(t *testing.T) {
				f := setup()
				f.req.Experiments[bb.ExperimentBBAgent] = true
				f.setExps(nil)

				assert.Loosely(t, f.ent.Proto.Exe, should.Resemble(&pb.Executable{
					Cmd: []string{"luciexe"},
				}))
				assert.Loosely(t, f.ent.Proto.Input.Experiments, should.Contain(bb.ExperimentBBAgent))
				assert.Loosely(t, f.ent.Experiments, should.Contain("+"+bb.ExperimentBBAgent))
				assert.Loosely(t, f.ent.Proto.Infra.Buildbucket.ExperimentReasons[bb.ExperimentBBAgent],
					should.Equal(pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED))
			})

			t.Run("luciexe (explicit)", func(t *testing.T) {
				f := setup()
				f.ent.Proto.Exe.Cmd = []string{"luciexe"}
				f.setExps(nil)

				assert.Loosely(t, f.ent.Proto.Exe, should.Resemble(&pb.Executable{
					Cmd: []string{"luciexe"},
				}))
				assert.Loosely(t, f.ent.Proto.Input.Experiments, should.Contain(bb.ExperimentBBAgent))
				assert.Loosely(t, f.ent.Proto.Infra.Buildbucket.ExperimentReasons[bb.ExperimentBBAgent],
					should.Equal(pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_BUILDER_CONFIG))
			})

			t.Run("cmd > experiment", func(t *testing.T) {
				f := setup()
				f.req.Experiments[bb.ExperimentBBAgent] = false
				f.ent.Proto.Exe.Cmd = []string{"command"}
				f.setExps(nil)

				assert.Loosely(t, f.ent.Proto.Exe, should.Resemble(&pb.Executable{
					Cmd: []string{"command"},
				}))
				assert.Loosely(t, f.ent.Proto.Input.Experiments, should.Contain(bb.ExperimentBBAgent))
				assert.Loosely(t, f.ent.Proto.Infra.Buildbucket.ExperimentReasons[bb.ExperimentBBAgent],
					should.Equal(pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_BUILDER_CONFIG))
			})
		})

		t.Run("request only", func(t *testing.T) {
			f := setup()
			f.req.Experiments["experiment1"] = true
			f.req.Experiments["experiment2"] = false
			f.setExps(nil)

			f.expect.Experiments = []string{
				"+experiment1",
				"-experiment2",
			}
			f.expect.Proto.Input.Experiments = []string{"experiment1"}
			er := f.initReasons()
			er["experiment1"] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED
			er["experiment2"] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED

			assert.Loosely(t, f.ent, should.Resemble(f.expect))
		})

		t.Run("legacy only", func(t *testing.T) {
			f := setup()
			f.req.Canary = pb.Trinary_YES
			f.req.Experimental = pb.Trinary_NO
			f.setExps(nil)

			f.expect.Canary = true
			f.expect.Experiments = []string{
				"+" + bb.ExperimentBBCanarySoftware,
				"-" + bb.ExperimentNonProduction,
			}
			f.expect.Proto.Canary = true
			f.expect.Proto.Input.Experiments = []string{bb.ExperimentBBCanarySoftware}
			er := f.initReasons()
			er[bb.ExperimentBBCanarySoftware] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED
			er[bb.ExperimentNonProduction] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED

			assert.Loosely(t, f.ent, should.Resemble(f.expect))
		})

		t.Run("config only", func(t *testing.T) {
			f := setup()
			f.cfg.Experiments["experiment1"] = 100
			f.cfg.Experiments["experiment2"] = 0
			f.setExps(nil)

			f.expect.Experiments = []string{
				"+experiment1",
				"-experiment2",
			}
			f.expect.Proto.Input.Experiments = []string{"experiment1"}
			er := f.initReasons()
			er["experiment1"] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_BUILDER_CONFIG
			er["experiment2"] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_BUILDER_CONFIG

			assert.Loosely(t, f.ent, should.Resemble(f.expect))
		})

		t.Run("override", func(t *testing.T) {
			t.Run("request > legacy", func(t *testing.T) {
				f := setup()
				f.req.Canary = pb.Trinary_YES
				f.req.Experimental = pb.Trinary_NO
				f.req.Experiments[bb.ExperimentBBCanarySoftware] = false
				f.req.Experiments[bb.ExperimentNonProduction] = true
				f.setExps(nil)

				f.expect.Experiments = []string{
					"+" + bb.ExperimentNonProduction,
					"-" + bb.ExperimentBBCanarySoftware,
				}
				f.expect.Experimental = true
				f.expect.Proto.Input.Experimental = true
				f.expect.Proto.Input.Experiments = []string{bb.ExperimentNonProduction}
				er := f.initReasons()
				er[bb.ExperimentNonProduction] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED
				er[bb.ExperimentBBCanarySoftware] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED

				assert.Loosely(t, f.ent, should.Resemble(f.expect))
			})

			t.Run("legacy > config", func(t *testing.T) {
				f := setup()
				f.req.Canary = pb.Trinary_YES
				f.req.Experimental = pb.Trinary_NO
				f.cfg.Experiments[bb.ExperimentBBCanarySoftware] = 0
				f.cfg.Experiments[bb.ExperimentNonProduction] = 100
				f.setExps(nil)

				f.expect.Experiments = []string{
					"+" + bb.ExperimentBBCanarySoftware,
					"-" + bb.ExperimentNonProduction,
				}
				f.expect.Canary = true
				f.expect.Proto.Canary = true
				f.expect.Proto.Input.Experiments = []string{bb.ExperimentBBCanarySoftware}
				er := f.initReasons()
				er[bb.ExperimentNonProduction] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED
				er[bb.ExperimentBBCanarySoftware] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED

				assert.Loosely(t, f.ent, should.Resemble(f.expect))
			})

			t.Run("request > config", func(t *testing.T) {
				f := setup()
				f.req.Experiments["experiment1"] = true
				f.req.Experiments["experiment2"] = false
				f.cfg.Experiments["experiment1"] = 0
				f.cfg.Experiments["experiment2"] = 100
				f.setExps(nil)

				f.expect.Experiments = []string{
					"+experiment1",
					"-experiment2",
				}
				f.expect.Proto.Input.Experiments = []string{"experiment1"}
				er := f.initReasons()
				er["experiment1"] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED
				er["experiment2"] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED

				assert.Loosely(t, f.ent, should.Resemble(f.expect))
			})

			t.Run("request > legacy > config", func(t *testing.T) {
				f := setup()
				f.req.Canary = pb.Trinary_YES
				f.req.Experimental = pb.Trinary_NO
				f.req.Experiments[bb.ExperimentBBCanarySoftware] = false
				f.req.Experiments[bb.ExperimentNonProduction] = true
				f.req.Experiments["experiment1"] = true
				f.req.Experiments["experiment2"] = false
				f.cfg.Experiments[bb.ExperimentBBCanarySoftware] = 100
				f.cfg.Experiments[bb.ExperimentNonProduction] = 100
				f.cfg.Experiments["experiment1"] = 0
				f.cfg.Experiments["experiment2"] = 0
				f.setExps(nil)

				f.expect.Experiments = []string{
					"+experiment1",
					"+" + bb.ExperimentNonProduction,
					"-experiment2",
					"-" + bb.ExperimentBBCanarySoftware,
				}
				f.expect.Experimental = true
				f.expect.Proto.Input.Experimental = true
				f.expect.Proto.Input.Experiments = []string{
					"experiment1",
					bb.ExperimentNonProduction,
				}
				er := f.initReasons()
				er["experiment1"] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED
				er["experiment2"] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED
				er[bb.ExperimentBBCanarySoftware] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED
				er[bb.ExperimentNonProduction] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED

				assert.Loosely(t, f.ent, should.Resemble(f.expect))
			})
		})

		t.Run("global configuration", func(t *testing.T) {
			addExp := func(f *expFixture, name string, dflt, min int32, inactive bool, b *pb.BuilderPredicate) {
				f.gCfg.Experiment.Experiments = append(f.gCfg.Experiment.Experiments, &pb.ExperimentSettings_Experiment{
					Name:         name,
					DefaultValue: dflt,
					MinimumValue: min,
					Builders:     b,
					Inactive:     inactive,
				})
			}

			t.Run("default always", func(t *testing.T) {
				setupAlways := func() *expFixture {
					f := setup()
					addExp(f, "always", 100, 0, false, nil)
					return f
				}

				t.Run("will fill in if unset", func(t *testing.T) {
					f := setupAlways()
					f.setExps(nil)

					assert.Loosely(t, f.ent.Proto.Input.Experiments, should.Resemble([]string{"always"}))
					assert.Loosely(t, f.ent.Proto.Infra.Buildbucket.ExperimentReasons, should.Resemble(map[string]pb.BuildInfra_Buildbucket_ExperimentReason{
						"always": pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_GLOBAL_DEFAULT,
					}))
				})

				t.Run("can be overridden from request", func(t *testing.T) {
					f := setupAlways()
					f.req.Experiments["always"] = false
					f.setExps(nil)

					assert.Loosely(t, f.ent.Proto.Input.Experiments, should.BeEmpty)
					assert.Loosely(t, f.ent.Proto.Infra.Buildbucket.ExperimentReasons, should.Resemble(map[string]pb.BuildInfra_Buildbucket_ExperimentReason{
						"always": pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED,
					}))
				})
			})

			t.Run("per builder", func(t *testing.T) {
				f := setup()
				addExp(f, "per.builder", 100, 0, false, &pb.BuilderPredicate{
					Regex: []string{"project/bucket/builder"},
				})
				addExp(f, "other.builder", 100, 0, false, &pb.BuilderPredicate{
					Regex: []string{"project/bucket/other"},
				})
				f.setExps(nil)

				assert.Loosely(t, f.ent.Proto.Input.Experiments, should.Resemble([]string{"per.builder"}))
				assert.Loosely(t, f.ent.Experiments, should.Contain("-other.builder"))
				assert.Loosely(t, f.ent.Proto.Infra.Buildbucket.ExperimentReasons, should.Resemble(map[string]pb.BuildInfra_Buildbucket_ExperimentReason{
					"per.builder":   pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_GLOBAL_DEFAULT,
					"other.builder": pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_GLOBAL_DEFAULT,
				}))
			})

			t.Run("min value", func(t *testing.T) {
				setupMin := func() *expFixture {
					f := setup()
					// note that default == 0, min == 100 is a bit silly, but works for this
					// test.
					addExp(f, "min.value", 0, 100, false, nil)
					return f
				}

				t.Run("overrides builder config", func(t *testing.T) {
					f := setupMin()
					f.cfg.Experiments["min.value"] = 0
					f.setExps(nil)

					assert.Loosely(t, f.ent.Proto.Input.Experiments, should.Resemble([]string{"min.value"}))
					assert.Loosely(t, f.ent.Proto.Infra.Buildbucket.ExperimentReasons, should.Resemble(map[string]pb.BuildInfra_Buildbucket_ExperimentReason{
						"min.value": pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_GLOBAL_MINIMUM,
					}))
				})

				t.Run("can be overridden from request", func(t *testing.T) {
					f := setupMin()
					f.req.Experiments["min.value"] = false
					f.setExps(nil)

					assert.Loosely(t, f.ent.Proto.Input.Experiments, should.BeEmpty)
					assert.Loosely(t, f.ent.Proto.Infra.Buildbucket.ExperimentReasons, should.Resemble(map[string]pb.BuildInfra_Buildbucket_ExperimentReason{
						"min.value": pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_REQUESTED,
					}))
				})
			})

			t.Run("inactive", func(t *testing.T) {
				f := setup()
				addExp(f, "inactive", 30, 30, true, nil)
				addExp(f, "other_inactive", 30, 30, true, nil)
				f.cfg.Experiments["inactive"] = 100
				f.setExps(nil)

				assert.Loosely(t, f.ent.Proto.Input.Experiments, should.BeEmpty)
				assert.Loosely(t, f.ent.Proto.Infra.Buildbucket.ExperimentReasons, should.Resemble(map[string]pb.BuildInfra_Buildbucket_ExperimentReason{
					"inactive": pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_GLOBAL_INACTIVE,
					// Note that other_inactive wasn't requested in the build so it's
					// absent here.
				}))
			})
		})

		t.Run("turboci", func(t *testing.T) {
			f := setup()
			f.req.Experiments[bb.ExperimentRunInTurboCI] = false
			f.setExps(&scheduleBuildsParams{
				TurboCIHost: "host",
			})

			f.expect.Experiments = []string{
				fmt.Sprintf("+%s", bb.ExperimentRunInTurboCI),
			}
			f.expect.Proto.Input.Experiments = []string{bb.ExperimentRunInTurboCI}
			er := f.initReasons()
			er[bb.ExperimentRunInTurboCI] = pb.BuildInfra_Buildbucket_EXPERIMENT_REASON_TURBO_CI

			assert.Loosely(t, f.ent, should.Resemble(f.expect))
		})
	})

	t.Run("buildFromScheduleRequest", func(t *testing.T) {
		t.Run("backend is enabled", func(t *testing.T) {
			ctx := memory.Use(context.Background())
			s := &pb.SettingsCfg{
				Backends: []*pb.BackendSetting{
					{
						Target:   "swarming://chromium-swarm",
						Hostname: "chromium-swarm.appspot.com",
					},
				},
				Cipd: &pb.CipdSettings{
					Server: "cipd_server",
				},
				Swarming: &pb.SwarmingSettings{
					BbagentPackage: &pb.SwarmingSettings_Package{
						PackageName: "cipd_pkg/${platform}",
						Version:     "cipd_vers",
					},
				},
			}
			bldrCfg := &pb.BuilderConfig{
				Dimensions: []string{
					"key:value",
				},
				ServiceAccount: "account",
				Backend: &pb.BuilderConfig_Backend{
					Target: "swarming://chromium-swarm",
				},
				Experiments: map[string]int32{
					bb.ExperimentBackendAlt: 100,
				},
				WaitForCapacity: pb.Trinary_YES,
			}
			req := &pb.ScheduleBuildRequest{
				Builder: &pb.BuilderID{
					Bucket:  "bucket",
					Builder: "builder",
					Project: "project",
				},
				RequestId: "request_id",
				Priority:  100,
			}

			buildResult, err := buildFromScheduleRequest(ctx, req, nil, "", bldrCfg, s, nil)
			assert.NoErr(t, err)
			expectedBackendConfig := &structpb.Struct{}
			expectedBackendConfig.Fields = make(map[string]*structpb.Value)
			expectedBackendConfig.Fields["priority"] = &structpb.Value{Kind: &structpb.Value_NumberValue{NumberValue: 100}}
			expectedBackendConfig.Fields["service_account"] = &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "account"}}
			expectedBackendConfig.Fields["agent_binary_cipd_pkg"] = &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "cipd_pkg/${platform}"}}
			expectedBackendConfig.Fields["agent_binary_cipd_vers"] = &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "cipd_vers"}}
			expectedBackendConfig.Fields["agent_binary_cipd_server"] = &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "https://cipd_server"}}
			expectedBackendConfig.Fields["agent_binary_cipd_filename"] = &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "bbagent${EXECUTABLE_SUFFIX}"}}
			expectedBackendConfig.Fields["wait_for_capacity"] = &structpb.Value{Kind: &structpb.Value_BoolValue{BoolValue: true}}

			assert.Loosely(t, buildResult.Infra.Backend, should.Match(&pb.BuildInfra_Backend{
				Caches: []*pb.CacheEntry{
					{
						Name:             "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
						Path:             "cache/builder",
						WaitForWarmCache: &durationpb.Duration{Seconds: 240},
					},
				},
				Config:   expectedBackendConfig,
				Hostname: "chromium-swarm.appspot.com",
				Task: &pb.Task{
					Id: &pb.TaskID{
						Target: "swarming://chromium-swarm",
					},
				},
				TaskDimensions: []*pb.RequestedDimension{
					{
						Key:   "key",
						Value: "value",
					},
				},
			}))
		})
	})

	t.Run("setInfra", func(t *testing.T) {
		setup := func() context.Context {
			ctx := mathrand.Set(memory.Use(context.Background()), rand.New(rand.NewSource(1)))
			return metrics.WithServiceInfo(ctx, "svc", "job", "ins")
		}

		t.Run("nil", func(t *testing.T) {
			ctx := setup()
			b := &pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
			}

			setInfra(ctx, nil, nil, b, nil)
			assert.Loosely(t, b.Infra, should.Resemble(&pb.BuildInfra{
				Bbagent: &pb.BuildInfra_BBAgent{
					CacheDir:    "cache",
					PayloadPath: "kitchen-checkout",
				},
				Buildbucket: &pb.BuildInfra_Buildbucket{
					Hostname: "app.appspot.com",
				},
				Logdog: &pb.BuildInfra_LogDog{
					Project: "project",
				},
				Resultdb: &pb.BuildInfra_ResultDB{},
			}))
		})

		t.Run("bbagent", func(t *testing.T) {
			ctx := setup()
			b := &pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
			}
			s := &pb.SettingsCfg{
				KnownPublicGerritHosts: []string{
					"host",
				},
			}

			setInfra(ctx, nil, nil, b, s)
			assert.Loosely(t, b.Infra, should.Resemble(&pb.BuildInfra{
				Bbagent: &pb.BuildInfra_BBAgent{
					CacheDir:    "cache",
					PayloadPath: "kitchen-checkout",
				},
				Buildbucket: &pb.BuildInfra_Buildbucket{
					Hostname: "app.appspot.com",
					KnownPublicGerritHosts: []string{
						"host",
					},
				},
				Logdog: &pb.BuildInfra_LogDog{
					Project: "project",
				},
				Resultdb: &pb.BuildInfra_ResultDB{},
			}))
		})

		t.Run("logdog", func(t *testing.T) {
			ctx := setup()
			b := &pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
			}
			s := &pb.SettingsCfg{
				Logdog: &pb.LogDogSettings{
					Hostname: "host",
				},
			}

			setInfra(ctx, nil, nil, b, s)
			assert.Loosely(t, b.Infra, should.Resemble(&pb.BuildInfra{
				Bbagent: &pb.BuildInfra_BBAgent{
					CacheDir:    "cache",
					PayloadPath: "kitchen-checkout",
				},
				Buildbucket: &pb.BuildInfra_Buildbucket{
					Hostname: "app.appspot.com",
				},
				Logdog: &pb.BuildInfra_LogDog{
					Hostname: "host",
					Project:  "project",
				},
				Resultdb: &pb.BuildInfra_ResultDB{},
			}))
		})

		t.Run("resultdb", func(t *testing.T) {
			ctx := setup()
			b := &pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				Id: 1,
			}
			s := &pb.SettingsCfg{
				Resultdb: &pb.ResultDBSettings{
					Hostname: "host",
				},
			}

			bqExports := []*rdbPb.BigQueryExport{}
			cfg := &pb.BuilderConfig{
				Resultdb: &pb.BuilderConfig_ResultDB{
					Enable:    true,
					BqExports: bqExports,
				},
			}

			setInfra(ctx, nil, cfg, b, s)
			assert.Loosely(t, b.Infra, should.Resemble(&pb.BuildInfra{
				Bbagent: &pb.BuildInfra_BBAgent{
					PayloadPath: "kitchen-checkout",
					CacheDir:    "cache",
				},
				Buildbucket: &pb.BuildInfra_Buildbucket{
					Hostname: "app.appspot.com",
				},
				Logdog: &pb.BuildInfra_LogDog{
					Hostname: "",
					Project:  "project",
				},
				Resultdb: &pb.BuildInfra_ResultDB{
					Hostname:  "host",
					Enable:    true,
					BqExports: bqExports,
				},
			}))
		})

		t.Run("config", func(t *testing.T) {
			t.Run("recipe", func(t *testing.T) {
				ctx := setup()
				cfg := &pb.BuilderConfig{
					Recipe: &pb.BuilderConfig_Recipe{
						CipdPackage: "package",
						Name:        "name",
					},
				}
				b := &pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
				}

				setInfra(ctx, nil, cfg, b, nil)
				assert.Loosely(t, b.Infra, should.Resemble(&pb.BuildInfra{
					Bbagent: &pb.BuildInfra_BBAgent{
						CacheDir:    "cache",
						PayloadPath: "kitchen-checkout",
					},
					Buildbucket: &pb.BuildInfra_Buildbucket{
						Hostname: "app.appspot.com",
					},
					Logdog: &pb.BuildInfra_LogDog{
						Project: "project",
					},
					Recipe: &pb.BuildInfra_Recipe{
						CipdPackage: "package",
						Name:        "name",
					},
					Resultdb: &pb.BuildInfra_ResultDB{},
				}))
			})
		})

		t.Run("request", func(t *testing.T) {
			t.Run("dimensions", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					Dimensions: []*pb.RequestedDimension{
						{
							Expiration: &durationpb.Duration{
								Seconds: 1,
							},
							Key:   "key",
							Value: "value",
						},
					},
				}
				b := &pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
				}

				setInfra(ctx, req, nil, b, nil)
				assert.Loosely(t, b.Infra, should.Resemble(&pb.BuildInfra{
					Bbagent: &pb.BuildInfra_BBAgent{
						CacheDir:    "cache",
						PayloadPath: "kitchen-checkout",
					},
					Buildbucket: &pb.BuildInfra_Buildbucket{
						Hostname: "app.appspot.com",
						RequestedDimensions: []*pb.RequestedDimension{
							{
								Expiration: &durationpb.Duration{
									Seconds: 1,
								},
								Key:   "key",
								Value: "value",
							},
						},
					},
					Logdog: &pb.BuildInfra_LogDog{
						Project: "project",
					},
					Resultdb: &pb.BuildInfra_ResultDB{},
				}))
			})

			t.Run("properties", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					Properties: &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"key": {
								Kind: &structpb.Value_StringValue{
									StringValue: "value",
								},
							},
						},
					},
				}
				b := &pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
				}

				setInfra(ctx, req, nil, b, nil)
				assert.Loosely(t, b.Infra, should.Resemble(&pb.BuildInfra{
					Bbagent: &pb.BuildInfra_BBAgent{
						CacheDir:    "cache",
						PayloadPath: "kitchen-checkout",
					},
					Buildbucket: &pb.BuildInfra_Buildbucket{
						Hostname: "app.appspot.com",
						RequestedProperties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"key": {
									Kind: &structpb.Value_StringValue{
										StringValue: "value",
									},
								},
							},
						},
					},
					Logdog: &pb.BuildInfra_LogDog{
						Project: "project",
					},
					Resultdb: &pb.BuildInfra_ResultDB{},
				}))
			})
		})
	})

	t.Run("setBackend", func(t *testing.T) {
		setup := func() context.Context {
			ctx := mathrand.Set(memory.Use(context.Background()), rand.New(rand.NewSource(1)))
			return metrics.WithServiceInfo(ctx, "svc", "job", "ins")
		}

		t.Run("nil", func(t *testing.T) {
			ctx := setup()
			b := &pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				Infra: &pb.BuildInfra{
					Bbagent: &pb.BuildInfra_BBAgent{
						CacheDir:    "cache",
						PayloadPath: "kitchen-checkout",
					},
					Buildbucket: &pb.BuildInfra_Buildbucket{
						Hostname: "app.appspot.com",
					},
					Logdog: &pb.BuildInfra_LogDog{
						Hostname: "host",
						Project:  "project",
					},
					Resultdb: &pb.BuildInfra_ResultDB{},
				},
			}

			err := SetInfraBackend(ctx, nil, nil, b, nil)
			assert.Loosely(t, err, should.ErrLike(`swarming_host "" is not in global config swarming_backends`))
		})

		t.Run("priority", func(t *testing.T) {
			setupPriority := func() (context.Context, *pb.Build, *pb.SettingsCfg, *pb.BuilderConfig) {
				ctx := setup()
				b := &pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Infra: &pb.BuildInfra{
						Bbagent: &pb.BuildInfra_BBAgent{
							CacheDir:    "cache",
							PayloadPath: "kitchen-checkout",
						},
						Buildbucket: &pb.BuildInfra_Buildbucket{
							Hostname: "app.appspot.com",
						},
						Logdog: &pb.BuildInfra_LogDog{
							Hostname: "host",
							Project:  "project",
						},
						Resultdb: &pb.BuildInfra_ResultDB{},
					},
					Input: &pb.Build_Input{
						Experiments: []string{},
					},
				}
				s := &pb.SettingsCfg{
					SwarmingBackends: map[string]string{
						"host": "swarming://chromium-swarm",
					},
					Backends: []*pb.BackendSetting{
						{
							Target:   "swarming://chromium-swarm",
							Hostname: "chromium-swarm.appspot.com",
						},
					},
				}
				cfg := &pb.BuilderConfig{
					SwarmingHost: "host",
				}
				return ctx, b, s, cfg
			}

			t.Run("default production", func(t *testing.T) {
				ctx, b, s, cfg := setupPriority()
				assert.Loosely(t, SetInfraBackend(ctx, nil, cfg, b, s), should.BeNil)
				assert.Loosely(t, b.Infra.Backend.Config.Fields["priority"].GetNumberValue(), should.Equal(float64(30)))
				assert.Loosely(t, b.Input.Experimental, should.BeFalse)
			})

			t.Run("non-production", func(t *testing.T) {
				ctx, b, s, cfg := setupPriority()
				b.Input.Experiments = append(b.Input.Experiments, bb.ExperimentNonProduction)
				assert.Loosely(t, SetInfraBackend(ctx, nil, cfg, b, s), should.BeNil)
				assert.Loosely(t, b.Infra.Backend.Config.Fields["priority"].GetNumberValue(), should.Equal(float64(255)))
				assert.Loosely(t, b.Input.Experimental, should.BeFalse)
			})

			t.Run("req > experiment", func(t *testing.T) {
				ctx, b, s, cfg := setupPriority()
				b.Input.Experiments = append(b.Input.Experiments, bb.ExperimentNonProduction)
				req := &pb.ScheduleBuildRequest{
					Priority: 1,
				}
				assert.Loosely(t, SetInfraBackend(ctx, req, cfg, b, s), should.BeNil)
				assert.Loosely(t, b.Infra.Backend.Config.Fields["priority"].GetNumberValue(), should.Equal(float64(1)))
			})
		})

		t.Run("swarming", func(t *testing.T) {
			t.Run("unregistered host", func(t *testing.T) {
				ctx := setup()
				cfg := &pb.BuilderConfig{
					Priority:       1,
					ServiceAccount: "account",
					SwarmingHost:   "unregistered-host",
				}
				b := &pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Infra: &pb.BuildInfra{
						Bbagent: &pb.BuildInfra_BBAgent{
							PayloadPath: "kitchen-checkout",
							CacheDir:    "cache",
						},
						Buildbucket: &pb.BuildInfra_Buildbucket{
							Hostname: "app.appspot.com",
						},
						Logdog: &pb.BuildInfra_LogDog{
							Project: "project",
						},
						Resultdb: &pb.BuildInfra_ResultDB{},
					},
				}
				err := SetInfraBackend(ctx, nil, cfg, b, nil)
				assert.Loosely(t, err, should.ErrLike(`swarming_host "unregistered-host" is not in global config swarming_backends`))
			})

			t.Run("no dimensions", func(t *testing.T) {
				ctx := setup()
				cfg := &pb.BuilderConfig{
					Priority:       1,
					ServiceAccount: "account",
					SwarmingHost:   "host",
				}
				s := &pb.SettingsCfg{
					SwarmingBackends: map[string]string{
						"host": "swarming://host",
					},
					Backends: []*pb.BackendSetting{
						{
							Target:   "swarming://host",
							Hostname: "host",
						},
					},
				}
				b := &pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Infra: &pb.BuildInfra{
						Bbagent: &pb.BuildInfra_BBAgent{
							PayloadPath: "kitchen-checkout",
							CacheDir:    "cache",
						},
						Buildbucket: &pb.BuildInfra_Buildbucket{
							Hostname: "app.appspot.com",
						},
						Logdog: &pb.BuildInfra_LogDog{
							Project: "project",
						},
						Resultdb: &pb.BuildInfra_ResultDB{},
					},
				}

				assert.Loosely(t, SetInfraBackend(ctx, nil, cfg, b, s), should.BeNil)
				expectedBackendConfig := &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"priority":        structpb.NewNumberValue(1),
						"service_account": structpb.NewStringValue("account"),
					},
				}
				assert.Loosely(t, b.Infra.Backend, should.Match(&pb.BuildInfra_Backend{
					Caches: []*pb.CacheEntry{
						{
							Name:             "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
							Path:             "cache/builder",
							WaitForWarmCache: &durationpb.Duration{Seconds: 240},
						},
					},
					Config:   expectedBackendConfig,
					Hostname: "host",
					Task: &pb.Task{
						Id: &pb.TaskID{
							Target: "swarming://host",
						},
					},
				}))
			})

			t.Run("caches", func(t *testing.T) {
				setupCaches := func() (context.Context, *pb.SettingsCfg, *pb.BuilderConfig) {
					ctx := setup()
					s := &pb.SettingsCfg{
						SwarmingBackends: map[string]string{
							"host": "swarming://host",
						},
						Backends: []*pb.BackendSetting{
							{
								Target:   "swarming://host",
								Hostname: "host",
							},
						},
					}
					cfg := &pb.BuilderConfig{
						SwarmingHost: "host",
					}
					return ctx, s, cfg
				}

				t.Run("nil", func(t *testing.T) {
					ctx, s, cfg := setupCaches()
					b := &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Infra: &pb.BuildInfra{
							Bbagent: &pb.BuildInfra_BBAgent{
								PayloadPath: "kitchen-checkout",
								CacheDir:    "cache",
							},
							Buildbucket: &pb.BuildInfra_Buildbucket{
								Hostname: "app.appspot.com",
							},
							Logdog: &pb.BuildInfra_LogDog{
								Project: "project",
							},
							Resultdb: &pb.BuildInfra_ResultDB{},
						},
					}

					assert.Loosely(t, SetInfraBackend(ctx, nil, cfg, b, s), should.BeNil)
					expectedConfig := &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"priority": structpb.NewNumberValue(30),
						},
					}
					assert.Loosely(t, b.Infra.Backend, should.Match(&pb.BuildInfra_Backend{
						Caches: []*pb.CacheEntry{
							{
								Name:             "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
								Path:             "cache/builder",
								WaitForWarmCache: &durationpb.Duration{Seconds: 240},
							},
						},
						Config:   expectedConfig,
						Hostname: "host",
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "swarming://host",
							},
						},
					}))
				})

				t.Run("global", func(t *testing.T) {
					ctx, s, cfg := setupCaches()
					b := &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Infra: &pb.BuildInfra{
							Bbagent: &pb.BuildInfra_BBAgent{
								PayloadPath: "kitchen-checkout",
								CacheDir:    "cache",
							},
							Buildbucket: &pb.BuildInfra_Buildbucket{
								Hostname: "app.appspot.com",
							},
							Logdog: &pb.BuildInfra_LogDog{
								Project: "project",
							},
							Resultdb: &pb.BuildInfra_ResultDB{},
						},
					}
					sWithCaches := proto.Clone(s).(*pb.SettingsCfg)
					sWithCaches.Swarming = &pb.SwarmingSettings{
						GlobalCaches: []*pb.BuilderConfig_CacheEntry{
							{
								Path: "cache",
							},
						},
					}

					assert.Loosely(t, SetInfraBackend(ctx, nil, cfg, b, sWithCaches), should.BeNil)
					expectedConfig := &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"priority": structpb.NewNumberValue(30),
						},
					}
					assert.Loosely(t, b.Infra.Backend, should.Match(&pb.BuildInfra_Backend{
						Caches: []*pb.CacheEntry{
							{
								Name:             "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
								Path:             "cache/builder",
								WaitForWarmCache: &durationpb.Duration{Seconds: 240},
							},
							{
								Name: "cache",
								Path: "cache/cache",
							},
						},
						Config:   expectedConfig,
						Hostname: "host",
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "swarming://host",
							},
						},
					}))
				})

				t.Run("config", func(t *testing.T) {
					ctx, s, _ := setupCaches()
					cfgWithCaches := &pb.BuilderConfig{
						SwarmingHost: "host",
						Caches: []*pb.BuilderConfig_CacheEntry{
							{
								Path: "cache",
							},
						},
					}
					b := &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Infra: &pb.BuildInfra{
							Bbagent: &pb.BuildInfra_BBAgent{
								PayloadPath: "kitchen-checkout",
								CacheDir:    "cache",
							},
							Buildbucket: &pb.BuildInfra_Buildbucket{
								Hostname: "app.appspot.com",
							},
							Logdog: &pb.BuildInfra_LogDog{
								Project: "project",
							},
							Resultdb: &pb.BuildInfra_ResultDB{},
						},
					}

					assert.Loosely(t, SetInfraBackend(ctx, nil, cfgWithCaches, b, s), should.BeNil)
					expectedConfig := &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"priority": structpb.NewNumberValue(30),
						},
					}
					assert.Loosely(t, b.Infra.Backend, should.Match(&pb.BuildInfra_Backend{
						Caches: []*pb.CacheEntry{
							{
								Name:             "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
								Path:             "cache/builder",
								WaitForWarmCache: &durationpb.Duration{Seconds: 240},
							},
							{
								Name: "cache",
								Path: "cache/cache",
							},
						},
						Config:   expectedConfig,
						Hostname: "host",
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "swarming://host",
							},
						},
					}))
				})

				t.Run("config > global", func(t *testing.T) {
					ctx, s, _ := setupCaches()
					cfgWithCaches := &pb.BuilderConfig{
						SwarmingHost: "host",
						Caches: []*pb.BuilderConfig_CacheEntry{
							{
								Name: "builder only name",
								Path: "builder only path",
							},
							{
								Name: "name",
								Path: "builder path",
							},
							{
								Name: "builder name",
								Path: "path",
							},
							{
								EnvVar: "builder env",
								Path:   "env",
							},
						},
					}
					b := &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Infra: &pb.BuildInfra{
							Bbagent: &pb.BuildInfra_BBAgent{
								PayloadPath: "kitchen-checkout",
								CacheDir:    "cache",
							},
							Buildbucket: &pb.BuildInfra_Buildbucket{
								Hostname: "app.appspot.com",
							},
							Logdog: &pb.BuildInfra_LogDog{
								Project: "project",
							},
							Resultdb: &pb.BuildInfra_ResultDB{},
						},
					}
					sWithCaches := proto.Clone(s).(*pb.SettingsCfg)
					sWithCaches.Swarming = &pb.SwarmingSettings{
						GlobalCaches: []*pb.BuilderConfig_CacheEntry{
							{
								Name: "global only name",
								Path: "global only path",
							},
							{
								Name: "name",
								Path: "global path",
							},
							{
								Name: "global name",
								Path: "path",
							},
							{
								EnvVar: "global env",
								Path:   "path",
							},
						},
					}

					assert.Loosely(t, SetInfraBackend(ctx, nil, cfgWithCaches, b, sWithCaches), should.BeNil)
					expectedConfig := &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"priority": structpb.NewNumberValue(30),
						},
					}
					assert.Loosely(t, b.Infra.Backend, should.Match(&pb.BuildInfra_Backend{
						Caches: []*pb.CacheEntry{
							{
								Name:             "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
								Path:             "cache/builder",
								WaitForWarmCache: &durationpb.Duration{Seconds: 240},
							},
							{
								Name: "builder only name",
								Path: "cache/builder only path",
							},
							{
								Name: "name",
								Path: "cache/builder path",
							},
							{
								EnvVar: "builder env",
								Name:   "env",
								Path:   "cache/env",
							},
							{
								Name: "global only name",
								Path: "cache/global only path",
							},
							{
								Name: "builder name",
								Path: "cache/path",
							},
						},
						Config:   expectedConfig,
						Hostname: "host",
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "swarming://host",
							},
						},
					}))
				})
			})

			t.Run("priority", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					Priority: 1,
				}
				b := &pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Infra: &pb.BuildInfra{
						Bbagent: &pb.BuildInfra_BBAgent{
							PayloadPath: "kitchen-checkout",
							CacheDir:    "cache",
						},
						Buildbucket: &pb.BuildInfra_Buildbucket{
							Hostname: "app.appspot.com",
						},
						Logdog: &pb.BuildInfra_LogDog{
							Project: "project",
						},
						Resultdb: &pb.BuildInfra_ResultDB{},
					},
				}
				s := &pb.SettingsCfg{
					SwarmingBackends: map[string]string{
						"host": "swarming://host",
					},
					Backends: []*pb.BackendSetting{
						{
							Target:   "swarming://host",
							Hostname: "host",
						},
					},
				}
				cfg := &pb.BuilderConfig{
					SwarmingHost: "host",
				}

				assert.Loosely(t, SetInfraBackend(ctx, req, cfg, b, s), should.BeNil)
				assert.Loosely(t, b.Infra.Backend.Config.Fields["priority"].GetNumberValue(), should.Equal(float64(1)))
			})
		})

		t.Run("backend", func(t *testing.T) {
			setupBackend := func(t *testing.T) (context.Context, *pb.Build, *pb.SettingsCfg, *pb.BuilderConfig) {
				t.Helper()
				ctx := setup()
				b := &pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Infra: &pb.BuildInfra{
						Bbagent: &pb.BuildInfra_BBAgent{
							CacheDir:    "cache",
							PayloadPath: "kitchen-checkout",
						},
						Buildbucket: &pb.BuildInfra_Buildbucket{
							Hostname: "app.appspot.com",
						},
						Logdog: &pb.BuildInfra_LogDog{
							Hostname: "host",
							Project:  "project",
						},
						Resultdb: &pb.BuildInfra_ResultDB{},
					},
				}
				s := &pb.SettingsCfg{
					Backends: []*pb.BackendSetting{
						{
							Target:   "swarming://chromium-swarm",
							Hostname: "chromium-swarm.appspot.com",
						},
					},
				}
				bldrCfg := &pb.BuilderConfig{
					ServiceAccount: "account",
					Priority:       200,
					Backend: &pb.BuilderConfig_Backend{
						Target: "swarming://chromium-swarm",
					},
					Experiments: map[string]int32{
						bb.ExperimentBackendAlt: 100,
					},
				}

				// Need these to be set so that setBackend can be set.
				setExecutable(nil, bldrCfg, b)
				assert.NoErr(t, setInput(ctx, nil, bldrCfg, b))
				setExperiments(ctx, nil, bldrCfg, s, b, nil)
				return ctx, b, s, bldrCfg
			}

			t.Run("use builder Priority and ServiceAccount", func(t *testing.T) {
				ctx, b, s, bldrCfg := setupBackend(t)
				SetInfraBackend(ctx, nil, bldrCfg, b, s)

				expectedBackendConfig := &structpb.Struct{}
				expectedBackendConfig.Fields = make(map[string]*structpb.Value)
				expectedBackendConfig.Fields["priority"] = &structpb.Value{Kind: &structpb.Value_NumberValue{NumberValue: 200}}
				expectedBackendConfig.Fields["service_account"] = &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "account"}}

				assert.Loosely(t, b.Infra.Backend, should.Match(&pb.BuildInfra_Backend{
					Caches: []*pb.CacheEntry{
						{
							Name:             "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
							Path:             "cache/builder",
							WaitForWarmCache: &durationpb.Duration{Seconds: 240},
						},
					},
					Config:   expectedBackendConfig,
					Hostname: "chromium-swarm.appspot.com",
					Task: &pb.Task{
						Id: &pb.TaskID{
							Target: "swarming://chromium-swarm",
						},
					},
				}))
			})

			t.Run("use backend priority and ServiceAccount", func(t *testing.T) {
				ctx, b, s, bldrCfg := setupBackend(t)
				bldrCfg.Backend.ConfigJson = "{\"priority\": 2, \"service_account\": \"service_account\"}"
				SetInfraBackend(ctx, nil, bldrCfg, b, s)

				expectedBackendConfig := &structpb.Struct{}
				expectedBackendConfig.Fields = make(map[string]*structpb.Value)
				expectedBackendConfig.Fields["priority"] = &structpb.Value{Kind: &structpb.Value_NumberValue{NumberValue: 2}}
				expectedBackendConfig.Fields["service_account"] = &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "service_account"}}

				assert.Loosely(t, b.Infra.Backend, should.Match(&pb.BuildInfra_Backend{
					Caches: []*pb.CacheEntry{
						{
							Name:             "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
							Path:             "cache/builder",
							WaitForWarmCache: &durationpb.Duration{Seconds: 240},
						},
					},
					Config:   expectedBackendConfig,
					Hostname: "chromium-swarm.appspot.com",
					Task: &pb.Task{
						Id: &pb.TaskID{
							Target: "swarming://chromium-swarm",
						},
					},
				}))
			})

			t.Run("use user requested priority", func(t *testing.T) {
				ctx, b, s, bldrCfg := setupBackend(t)
				req := &pb.ScheduleBuildRequest{Priority: 22}
				SetInfraBackend(ctx, req, bldrCfg, b, s)

				expectedBackendConfig := &structpb.Struct{}
				expectedBackendConfig.Fields = make(map[string]*structpb.Value)
				expectedBackendConfig.Fields["priority"] = &structpb.Value{Kind: &structpb.Value_NumberValue{NumberValue: 22}}
				expectedBackendConfig.Fields["service_account"] = &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "account"}}

				assert.Loosely(t, b.Infra.Backend, should.Match(&pb.BuildInfra_Backend{
					Caches: []*pb.CacheEntry{
						{
							Name:             "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
							Path:             "cache/builder",
							WaitForWarmCache: &durationpb.Duration{Seconds: 240},
						},
					},
					Config:   expectedBackendConfig,
					Hostname: "chromium-swarm.appspot.com",
					Task: &pb.Task{
						Id: &pb.TaskID{
							Target: "swarming://chromium-swarm",
						},
					},
				}))
			})

			t.Run("backend alt is used", func(t *testing.T) {
				ctx, b, s, bldrCfg := setupBackend(t)
				bldrCfg.BackendAlt = &pb.BuilderConfig_Backend{
					Target: "swarming://chromium-swarm-alt",
				}

				SetInfraBackend(ctx, nil, bldrCfg, b, s)

				expectedBackendConfig := &structpb.Struct{}
				expectedBackendConfig.Fields = make(map[string]*structpb.Value)
				expectedBackendConfig.Fields["priority"] = &structpb.Value{Kind: &structpb.Value_NumberValue{NumberValue: 200}}
				expectedBackendConfig.Fields["service_account"] = &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "account"}}

				assert.Loosely(t, b.Infra.Backend, should.Match(&pb.BuildInfra_Backend{
					Caches: []*pb.CacheEntry{
						{
							Name:             "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
							Path:             "cache/builder",
							WaitForWarmCache: &durationpb.Duration{Seconds: 240},
						},
					},
					Config: expectedBackendConfig,
					Task: &pb.Task{
						Id: &pb.TaskID{
							Target: "swarming://chromium-swarm-alt",
						},
					},
				}))
			})

			t.Run("backend_alt exp is true, derive backend from swarming", func(t *testing.T) {
				ctx, b, s, _ := setupBackend(t)
				bldrCfg := &pb.BuilderConfig{
					ServiceAccount: "account",
					Priority:       200,
					Experiments: map[string]int32{
						bb.ExperimentBackendAlt: 100,
					},
					SwarmingHost: "chromium-swarming.appspot.com",
				}

				s.SwarmingBackends = map[string]string{
					"chromium-swarming.appspot.com": "swarming://chromium-swarm",
				}
				SetInfraBackend(ctx, nil, bldrCfg, b, s)

				expectedBackendConfig := &structpb.Struct{}
				expectedBackendConfig.Fields = make(map[string]*structpb.Value)
				expectedBackendConfig.Fields["priority"] = &structpb.Value{Kind: &structpb.Value_NumberValue{NumberValue: 200}}
				expectedBackendConfig.Fields["service_account"] = &structpb.Value{Kind: &structpb.Value_StringValue{StringValue: "account"}}

				assert.Loosely(t, b.Infra.Swarming, should.BeNil)
				assert.Loosely(t, b.Infra.Backend, should.Match(&pb.BuildInfra_Backend{
					Caches: []*pb.CacheEntry{
						{
							Name:             "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
							Path:             "cache/builder",
							WaitForWarmCache: &durationpb.Duration{Seconds: 240},
						},
					},
					Config:   expectedBackendConfig,
					Hostname: "chromium-swarm.appspot.com",
					Task: &pb.Task{
						Id: &pb.TaskID{
							Target: "swarming://chromium-swarm",
						},
					},
				}))
			})

			t.Run("backend_alt exp is true but no swarming to backend mapping, fails closed", func(t *testing.T) {
				ctx, b, s, _ := setupBackend(t)
				bldrCfg := &pb.BuilderConfig{
					ServiceAccount: "account",
					Priority:       200,
					Experiments: map[string]int32{
						bb.ExperimentBackendAlt: 100,
					},
				}

				err := SetInfraBackend(ctx, nil, bldrCfg, b, s)
				assert.Loosely(t, err, should.ErrLike(`swarming_host "" is not in global config swarming_backends`))
			})

			t.Run("no swarming to backend mapping fails closed", func(t *testing.T) {
				ctx, b, s, _ := setupBackend(t)
				bldrCfg := &pb.BuilderConfig{
					ServiceAccount: "account",
					Priority:       200,
				}

				err := SetInfraBackend(ctx, nil, bldrCfg, b, s)
				assert.Loosely(t, err, should.ErrLike(`swarming_host "" is not in global config swarming_backends`))
			})
		})
	})

	t.Run("setInput", func(t *testing.T) {
		setup := func() context.Context {
			return memlogger.Use(context.Background())
		}

		t.Run("nil", func(t *testing.T) {
			ctx := setup()
			b := &pb.Build{}

			assert.NoErr(t, setInput(ctx, nil, nil, b))
			assert.Loosely(t, b.Input, should.Resemble(&pb.Build_Input{
				Properties: &structpb.Struct{},
			}))
		})

		t.Run("request", func(t *testing.T) {
			t.Run("properties", func(t *testing.T) {
				t.Run("empty", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{}
					b := &pb.Build{}

					assert.NoErr(t, setInput(ctx, req, nil, b))
					assert.Loosely(t, b.Input, should.Resemble(&pb.Build_Input{
						Properties: &structpb.Struct{},
					}))
				})

				t.Run("non-empty", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{
						Properties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"int": {
									Kind: &structpb.Value_NumberValue{
										NumberValue: 1,
									},
								},
								"str": {
									Kind: &structpb.Value_StringValue{
										StringValue: "value",
									},
								},
							},
						},
					}
					b := &pb.Build{}

					assert.NoErr(t, setInput(ctx, req, nil, b))
					assert.Loosely(t, b.Input, should.Resemble(&pb.Build_Input{
						Properties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"int": {
									Kind: &structpb.Value_NumberValue{
										NumberValue: 1,
									},
								},
								"str": {
									Kind: &structpb.Value_StringValue{
										StringValue: "value",
									},
								},
							},
						},
					}))
				})
			})
		})

		t.Run("config", func(t *testing.T) {
			t.Run("properties", func(t *testing.T) {
				ctx := setup()
				cfg := &pb.BuilderConfig{
					Properties: "{\"int\": 1, \"str\": \"value\"}",
				}
				b := &pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
				}

				assert.NoErr(t, setInput(ctx, nil, cfg, b))
				assert.Loosely(t, b.Input, should.Resemble(&pb.Build_Input{
					Properties: &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"int": {
								Kind: &structpb.Value_NumberValue{
									NumberValue: 1,
								},
							},
							"str": {
								Kind: &structpb.Value_StringValue{
									StringValue: "value",
								},
							},
						},
					},
				}))
			})

			t.Run("recipe", func(t *testing.T) {
				t.Run("empty", func(t *testing.T) {
					ctx := setup()
					cfg := &pb.BuilderConfig{
						Recipe: &pb.BuilderConfig_Recipe{},
					}
					b := &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					}

					assert.NoErr(t, setInput(ctx, nil, cfg, b))
					assert.Loosely(t, b.Input, should.Resemble(&pb.Build_Input{
						Properties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"recipe": {
									Kind: &structpb.Value_StringValue{},
								},
							},
						},
					}))
				})

				t.Run("properties", func(t *testing.T) {
					ctx := setup()
					cfg := &pb.BuilderConfig{
						Recipe: &pb.BuilderConfig_Recipe{
							Properties: []string{
								"key:value",
							},
						},
					}
					b := &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					}

					assert.NoErr(t, setInput(ctx, nil, cfg, b))
					assert.Loosely(t, b.Input, should.Resemble(&pb.Build_Input{
						Properties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"key": {
									Kind: &structpb.Value_StringValue{
										StringValue: "value",
									},
								},
								"recipe": {
									Kind: &structpb.Value_StringValue{
										StringValue: "",
									},
								},
							},
						},
					}))
				})

				t.Run("properties json", func(t *testing.T) {
					ctx := setup()
					cfg := &pb.BuilderConfig{
						Recipe: &pb.BuilderConfig_Recipe{
							PropertiesJ: []string{
								"str:\"value\"",
								"int:1",
							},
						},
					}
					b := &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					}

					assert.NoErr(t, setInput(ctx, nil, cfg, b))
					assert.Loosely(t, b.Input, should.Resemble(&pb.Build_Input{
						Properties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"int": {
									Kind: &structpb.Value_NumberValue{
										NumberValue: 1,
									},
								},
								"recipe": {
									Kind: &structpb.Value_StringValue{},
								},
								"str": {
									Kind: &structpb.Value_StringValue{
										StringValue: "value",
									},
								},
							},
						},
					}))
				})

				t.Run("recipe", func(t *testing.T) {
					ctx := setup()
					cfg := &pb.BuilderConfig{
						Recipe: &pb.BuilderConfig_Recipe{
							Name: "recipe",
						},
					}
					b := &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					}

					assert.NoErr(t, setInput(ctx, nil, cfg, b))
					assert.Loosely(t, b.Input, should.Resemble(&pb.Build_Input{
						Properties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"recipe": {
									Kind: &structpb.Value_StringValue{
										StringValue: "recipe",
									},
								},
							},
						},
					}))
				})

				t.Run("properties json > properties", func(t *testing.T) {
					ctx := setup()
					cfg := &pb.BuilderConfig{
						Recipe: &pb.BuilderConfig_Recipe{
							Properties: []string{
								"key:value",
							},
							PropertiesJ: []string{
								"key:1",
							},
						},
					}
					b := &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					}

					assert.NoErr(t, setInput(ctx, nil, cfg, b))
					assert.Loosely(t, b.Input, should.Resemble(&pb.Build_Input{
						Properties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"key": {
									Kind: &structpb.Value_NumberValue{
										NumberValue: 1,
									},
								},
								"recipe": {
									Kind: &structpb.Value_StringValue{
										StringValue: "",
									},
								},
							},
						},
					}))
				})

				t.Run("recipe > properties", func(t *testing.T) {
					ctx := setup()
					cfg := &pb.BuilderConfig{
						Recipe: &pb.BuilderConfig_Recipe{
							Name: "recipe",
							Properties: []string{
								"recipe:value",
							},
						},
					}
					b := &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					}

					assert.NoErr(t, setInput(ctx, nil, cfg, b))
					assert.Loosely(t, b.Input, should.Resemble(&pb.Build_Input{
						Properties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"recipe": {
									Kind: &structpb.Value_StringValue{
										StringValue: "recipe",
									},
								},
							},
						},
					}))
				})

				t.Run("recipe > properties json", func(t *testing.T) {
					ctx := setup()
					cfg := &pb.BuilderConfig{
						Recipe: &pb.BuilderConfig_Recipe{
							Name: "recipe",
							PropertiesJ: []string{
								"recipe:\"value\"",
							},
						},
					}
					b := &pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					}

					assert.NoErr(t, setInput(ctx, nil, cfg, b))
					assert.Loosely(t, b.Input, should.Resemble(&pb.Build_Input{
						Properties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"recipe": {
									Kind: &structpb.Value_StringValue{
										StringValue: "recipe",
									},
								},
							},
						},
					}))
				})
			})
		})

		t.Run("disallowed overrides", func(t *testing.T) {
			ctx := setup()
			req := &pb.ScheduleBuildRequest{
				Properties: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"allowed": {
							Kind: &structpb.Value_StringValue{
								StringValue: "I'm alright",
							},
						},
						"override": {
							Kind: &structpb.Value_StringValue{
								StringValue: "req value",
							},
						},
						"same key": {
							Kind: &structpb.Value_StringValue{
								StringValue: "cfg value",
							},
						},
						"req key": {
							Kind: &structpb.Value_StringValue{
								StringValue: "req value",
							},
						},
					},
				},
			}
			cfg := &pb.BuilderConfig{
				Properties:               "{\"override\": \"cfg value\", \"allowed\": \"stuff\", \"same key\": \"cfg value\", \"cfg key\": \"cfg value\"}",
				AllowedPropertyOverrides: []string{"allowed"},
			}
			b := &pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
			}

			assert.ErrIsLike(t, setInput(ctx, req, cfg, b), `property "override": invalid property override`)
		})

		t.Run("request > config", func(t *testing.T) {
			ctx := setup()
			req := &pb.ScheduleBuildRequest{
				Properties: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"allowed": {
							Kind: &structpb.Value_StringValue{
								StringValue: "I'm alright",
							},
						},
						"same key": {
							Kind: &structpb.Value_StringValue{
								StringValue: "cfg value",
							},
						},
						"req key": {
							Kind: &structpb.Value_StringValue{
								StringValue: "req value",
							},
						},
					},
				},
			}
			cfg := &pb.BuilderConfig{
				Properties:               "{\"override\": \"cfg value\", \"allowed\": \"stuff\", \"same key\": \"cfg value\", \"cfg key\": \"cfg value\"}",
				AllowedPropertyOverrides: []string{"allowed"},
			}
			b := &pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
			}

			assert.NoErr(t, setInput(ctx, req, cfg, b))
			assert.Loosely(t, b.Input, should.Resemble(&pb.Build_Input{
				Properties: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"allowed": {
							Kind: &structpb.Value_StringValue{
								StringValue: "I'm alright",
							},
						},
						"cfg key": {
							Kind: &structpb.Value_StringValue{
								StringValue: "cfg value",
							},
						},
						"override": {
							Kind: &structpb.Value_StringValue{
								StringValue: "cfg value",
							},
						},
						"same key": {
							Kind: &structpb.Value_StringValue{
								StringValue: "cfg value",
							},
						},
						"req key": {
							Kind: &structpb.Value_StringValue{
								StringValue: "req value",
							},
						},
					},
				},
			}))
		})
	})

	t.Run("setTags", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			b := &pb.Build{}

			setTags(nil, b, "")
			assert.Loosely(t, b.Tags, should.Resemble([]*pb.StringPair{}))
		})

		t.Run("request", func(t *testing.T) {
			req := &pb.ScheduleBuildRequest{
				Tags: []*pb.StringPair{
					{
						Key:   "key2",
						Value: "value2",
					},
					{
						Key:   "key1",
						Value: "value1",
					},
				},
			}
			normalizeSchedule(req)
			b := &pb.Build{}

			setTags(req, b, "")
			assert.Loosely(t, b.Tags, should.Resemble([]*pb.StringPair{
				{
					Key:   "key1",
					Value: "value1",
				},
				{
					Key:   "key2",
					Value: "value2",
				},
			}))
		})

		t.Run("builder", func(t *testing.T) {
			req := &pb.ScheduleBuildRequest{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
			}
			normalizeSchedule(req)
			b := &pb.Build{}

			setTags(req, b, "")
			assert.Loosely(t, b.Tags, should.Resemble([]*pb.StringPair{
				{
					Key:   "builder",
					Value: "builder",
				},
			}))
		})

		t.Run("gitiles commit", func(t *testing.T) {
			req := &pb.ScheduleBuildRequest{
				GitilesCommit: &pb.GitilesCommit{
					Host:    "host",
					Project: "project",
					Id:      "id",
					Ref:     "ref",
				},
			}
			normalizeSchedule(req)
			b := &pb.Build{}

			setTags(req, b, "")
			assert.Loosely(t, b.Tags, should.Resemble([]*pb.StringPair{
				{
					Key:   "buildset",
					Value: "commit/gitiles/host/project/+/id",
				},
				{
					Key:   "gitiles_ref",
					Value: "ref",
				},
			}))
		})

		t.Run("partial gitiles commit", func(t *testing.T) {
			req := &pb.ScheduleBuildRequest{
				GitilesCommit: &pb.GitilesCommit{
					Host:    "host",
					Project: "project",
					Ref:     "ref",
				},
			}
			normalizeSchedule(req)
			b := &pb.Build{}

			setTags(req, b, "")
			assert.Loosely(t, b.Tags, should.Resemble([]*pb.StringPair{
				{
					Key:   "gitiles_ref",
					Value: "ref",
				},
			}))
		})

		t.Run("gerrit changes", func(t *testing.T) {
			t.Run("one", func(t *testing.T) {
				req := &pb.ScheduleBuildRequest{
					GerritChanges: []*pb.GerritChange{
						{
							Host:     "host",
							Change:   1,
							Patchset: 2,
						},
					},
				}
				normalizeSchedule(req)
				b := &pb.Build{}

				setTags(req, b, "")
				assert.Loosely(t, b.Tags, should.Resemble([]*pb.StringPair{
					{
						Key:   "buildset",
						Value: "patch/gerrit/host/1/2",
					},
				}))
			})

			t.Run("many", func(t *testing.T) {
				req := &pb.ScheduleBuildRequest{
					GerritChanges: []*pb.GerritChange{
						{
							Host:     "host",
							Change:   3,
							Patchset: 4,
						},
						{
							Host:     "host",
							Change:   1,
							Patchset: 2,
						},
					},
				}
				normalizeSchedule(req)
				b := &pb.Build{}

				setTags(req, b, "")
				assert.Loosely(t, b.Tags, should.Resemble([]*pb.StringPair{
					{
						Key:   "buildset",
						Value: "patch/gerrit/host/1/2",
					},
					{
						Key:   "buildset",
						Value: "patch/gerrit/host/3/4",
					},
				}))
			})
		})

		t.Run("various", func(t *testing.T) {
			req := &pb.ScheduleBuildRequest{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				GerritChanges: []*pb.GerritChange{
					{
						Host:     "host",
						Change:   3,
						Patchset: 4,
					},
					{
						Host:     "host",
						Change:   1,
						Patchset: 2,
					},
				},
				GitilesCommit: &pb.GitilesCommit{
					Host:    "host",
					Project: "project",
					Id:      "id",
					Ref:     "ref",
				},
				Tags: []*pb.StringPair{
					{
						Key:   "key2",
						Value: "value2",
					},
					{
						Key:   "key1",
						Value: "value1",
					},
				},
			}
			normalizeSchedule(req)
			b := &pb.Build{}

			setTags(req, b, "")
			assert.Loosely(t, b.Tags, should.Resemble([]*pb.StringPair{
				{
					Key:   "builder",
					Value: "builder",
				},
				{
					Key:   "buildset",
					Value: "commit/gitiles/host/project/+/id",
				},
				{
					Key:   "buildset",
					Value: "patch/gerrit/host/1/2",
				},
				{
					Key:   "buildset",
					Value: "patch/gerrit/host/3/4",
				},
				{
					Key:   "gitiles_ref",
					Value: "ref",
				},
				{
					Key:   "key1",
					Value: "value1",
				},
				{
					Key:   "key2",
					Value: "value2",
				},
			}))
		})
	})

	t.Run("setTimeouts", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			b := &pb.Build{}

			setTimeouts(nil, nil, b)
			assert.Loosely(t, b.ExecutionTimeout, should.Resemble(&durationpb.Duration{
				Seconds: 10800,
			}))
			assert.Loosely(t, b.GracePeriod, should.Resemble(&durationpb.Duration{
				Seconds: 30,
			}))
			assert.Loosely(t, b.SchedulingTimeout, should.Resemble(&durationpb.Duration{
				Seconds: 21600,
			}))
		})

		t.Run("request only", func(t *testing.T) {
			req := &pb.ScheduleBuildRequest{
				ExecutionTimeout: &durationpb.Duration{
					Seconds: 1,
				},
				GracePeriod: &durationpb.Duration{
					Seconds: 2,
				},
				SchedulingTimeout: &durationpb.Duration{
					Seconds: 3,
				},
			}
			normalizeSchedule(req)
			b := &pb.Build{}

			setTimeouts(req, nil, b)
			assert.Loosely(t, b.ExecutionTimeout, should.Resemble(&durationpb.Duration{
				Seconds: 1,
			}))
			assert.Loosely(t, b.GracePeriod, should.Resemble(&durationpb.Duration{
				Seconds: 2,
			}))
			assert.Loosely(t, b.SchedulingTimeout, should.Resemble(&durationpb.Duration{
				Seconds: 3,
			}))
		})

		t.Run("config only", func(t *testing.T) {
			cfg := &pb.BuilderConfig{
				ExecutionTimeoutSecs: 1,
				ExpirationSecs:       3,
				GracePeriod: &durationpb.Duration{
					Seconds: 2,
				},
			}
			b := &pb.Build{}

			setTimeouts(nil, cfg, b)
			assert.Loosely(t, b.ExecutionTimeout, should.Resemble(&durationpb.Duration{
				Seconds: 1,
			}))
			assert.Loosely(t, b.GracePeriod, should.Resemble(&durationpb.Duration{
				Seconds: 2,
			}))
			assert.Loosely(t, b.SchedulingTimeout, should.Resemble(&durationpb.Duration{
				Seconds: 3,
			}))
		})

		t.Run("override", func(t *testing.T) {
			req := &pb.ScheduleBuildRequest{
				ExecutionTimeout: &durationpb.Duration{
					Seconds: 1,
				},
				GracePeriod: &durationpb.Duration{
					Seconds: 2,
				},
				SchedulingTimeout: &durationpb.Duration{
					Seconds: 3,
				},
			}
			normalizeSchedule(req)
			cfg := &pb.BuilderConfig{
				ExecutionTimeoutSecs: 4,
				ExpirationSecs:       6,
				GracePeriod: &durationpb.Duration{
					Seconds: 5,
				},
			}
			b := &pb.Build{}

			setTimeouts(req, cfg, b)
			assert.Loosely(t, b.ExecutionTimeout, should.Resemble(&durationpb.Duration{
				Seconds: 1,
			}))
			assert.Loosely(t, b.GracePeriod, should.Resemble(&durationpb.Duration{
				Seconds: 2,
			}))
			assert.Loosely(t, b.SchedulingTimeout, should.Resemble(&durationpb.Duration{
				Seconds: 3,
			}))
		})
	})

	t.Run("scheduleBuilds, one build", func(t *testing.T) {
		setup := func(t *testing.T) (context.Context, *tqtesting.Scheduler) {
			t.Helper()
			ctx := txndefer.FilterRDS(memory.Use(context.Background()))
			ctx = metrics.WithServiceInfo(ctx, "svc", "job", "ins")
			ctx, _ = metrics.WithCustomMetrics(ctx, &pb.SettingsCfg{})
			ctx = mathrand.Set(ctx, rand.New(rand.NewSource(0)))
			ctx, _ = testclock.UseTime(ctx, testclock.TestRecentTimeUTC)
			ctx, sch := tq.TestingContext(ctx, nil)
			datastore.GetTestable(ctx).AutoIndex(true)
			datastore.GetTestable(ctx).Consistent(true)
			ctx = auth.WithState(ctx, &authtest.FakeState{
				Identity: userID,
			})

			assert.Loosely(t, config.SetTestSettingsCfg(ctx, &pb.SettingsCfg{
				SwarmingBackends: map[string]string{
					"host":                 "swarming://host",
					"swarming.appspot.com": "swarming://swarming.appspot.com",
				},
				Resultdb: &pb.ResultDBSettings{
					Hostname: "rdbHost",
				},
				Swarming: &pb.SwarmingSettings{
					BbagentPackage: &pb.SwarmingSettings_Package{
						PackageName: "bbagent/${platform}",
						Version:     "bbagent-version",
					},
					KitchenPackage: &pb.SwarmingSettings_Package{
						PackageName: "kitchen",
						Version:     "kitchen-version",
					},
				},
				Backends: []*pb.BackendSetting{
					{
						Target:   "lite://foo-lite",
						Hostname: "foo_hostname",
						Mode:     &pb.BackendSetting_LiteMode_{},
					},
				},
			}), should.BeNil)
			return ctx, sch
		}

		t.Run("builder", func(t *testing.T) {
			t.Run("not found", func(t *testing.T) {
				ctx, sch := setup(t)
				req := &pb.ScheduleBuildRequest{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
				}
				rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
				assert.Loosely(t, err[0], should.ErrLike("not found"))
				assert.Loosely(t, rsp[0], should.BeNil)
				assert.Loosely(t, sch.Tasks(), should.BeEmpty)
			})

			t.Run("permission denied", func(t *testing.T) {
				ctx, sch := setup(t)
				assert.Loosely(t, datastore.Put(ctx, &model.Build{
					Proto: &pb.Build{
						Id: 1,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					},
				}), should.BeNil)
				req := &pb.ScheduleBuildRequest{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
				}
				rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
				assert.Loosely(t, err[0], should.ErrLike("not found"))
				assert.Loosely(t, rsp[0], should.BeNil)
				assert.Loosely(t, sch.Tasks(), should.BeEmpty)
			})

			t.Run("directly from dynamic", func(t *testing.T) {
				setupDynamic := func(t *testing.T) (context.Context, *tqtesting.Scheduler) {
					t.Helper()
					ctx, sch := setup(t)
					ctx = auth.WithState(ctx, &authtest.FakeState{
						Identity: userID,
						FakeDB: authtest.NewFakeDB(
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAdd),
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
						),
					})
					return ctx, sch
				}

				t.Run("no template in dynamic_builder_template", func(t *testing.T) {
					ctx, sch := setupDynamic(t)
					testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{DynamicBuilderTemplate: &pb.Bucket_DynamicBuilderTemplate{}})
					req := &pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					}

					_, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
					assert.Loosely(t, err[0], should.ErrLike(`builder "project/bucket/builder" is unexpectedly missing its config`))
					assert.Loosely(t, sch.Tasks(), should.BeEmpty)
				})

				t.Run("has template in dynamic_builder_template", func(t *testing.T) {
					ctx, sch := setupDynamic(t)
					testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
						DynamicBuilderTemplate: &pb.Bucket_DynamicBuilderTemplate{
							Template: &pb.BuilderConfig{
								Backend: &pb.BuilderConfig_Backend{
									Target: "lite://foo-lite",
								},
								Experiments: map[string]int32{
									"luci.buildbucket.backend_alt": 100,
								},
							},
						},
					})
					req := &pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					}

					rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
					assert.Loosely(t, err[0], should.BeNil)
					assert.Loosely(t, rsp[0], should.Resemble(&pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						CreatedBy:  string(userID),
						CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						Id:         9021868963221667745,
						Input:      &pb.Build_Input{},
						Status:     pb.Status_SCHEDULED,
					}))

					buildInDB := &model.Build{ID: 9021868963221667745}
					bInfra := &model.BuildInfra{Build: datastore.KeyForObj(ctx, buildInDB)}
					assert.Loosely(t, datastore.Get(ctx, buildInDB, bInfra), should.BeNil)
					assert.Loosely(t, bInfra.Proto.Backend, should.Match(&pb.BuildInfra_Backend{
						Caches: []*pb.CacheEntry{
							{
								Name:             "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
								Path:             "cache/builder",
								WaitForWarmCache: &durationpb.Duration{Seconds: 240},
							},
						},
						Config: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"priority": structpb.NewNumberValue(30),
							},
						},
						Hostname: "foo_hostname",
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "lite://foo-lite",
							},
						},
					}))

					tasks := sch.Tasks()
					assert.Loosely(t, tasks, should.HaveLength(2))
					sortTasksByClassName(tasks)
					backendTask, ok := tasks.Payloads()[0].(*taskdefs.CreateBackendBuildTask)
					assert.Loosely(t, ok, should.BeTrue)
					assert.Loosely(t, backendTask.BuildId, should.Equal(9021868963221667745))
					assert.Loosely(t, tasks.Payloads()[1], should.Resemble(&taskdefs.NotifyPubSubGoProxy{
						BuildId: 9021868963221667745,
						Project: "project",
					}))
				})
			})

			t.Run("static", func(t *testing.T) {
				setupStatic := func(t *testing.T) (context.Context, *tqtesting.Scheduler, *pb.ScheduleBuildRequest) {
					t.Helper()
					ctx, sch := setup(t)
					ctx = auth.WithState(ctx, &authtest.FakeState{
						Identity: userID,
						FakeDB: authtest.NewFakeDB(
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAdd),
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAddWithParams),
						),
					})

					testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
						Swarming: &pb.Swarming{},
					})
					req := &pb.ScheduleBuildRequest{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					}
					return ctx, sch, req
				}

				t.Run("not found", func(t *testing.T) {
					ctx, sch, req := setupStatic(t)
					rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
					assert.Loosely(t, err[0], should.ErrLike("builder not found: \"builder\""))
					assert.Loosely(t, rsp[0], should.BeNil)
					assert.Loosely(t, sch.Tasks(), should.BeEmpty)
				})

				t.Run("exists", func(t *testing.T) {
					ctx, sch, req := setupStatic(t)
					testutil.PutBuilder(ctx, "project", "bucket", "builder")
					assert.Loosely(t, datastore.Put(ctx, &model.Build{
						ID: 9021868963221667745,
						Proto: &pb.Build{
							Id: 9021868963221667745,
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "bucket",
								Builder: "builder",
							},
						},
					}), should.BeNil)

					rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
					assert.Loosely(t, err[0], should.ErrLike("build already exists"))
					assert.Loosely(t, rsp[0], should.BeNil)
					assert.Loosely(t, sch.Tasks(), should.BeEmpty)
				})

				t.Run("ok with backend_go exp", func(t *testing.T) {
					ctx, sch, req := setupStatic(t)
					assert.Loosely(t, datastore.Put(ctx, &model.Builder{
						Parent: model.BucketKey(ctx, "project", "bucket"),
						ID:     "builder",
						Config: &pb.BuilderConfig{
							BuildNumbers: pb.Toggle_YES,
							Name:         "builder",
							Experiments:  map[string]int32{bb.ExperimentBackendGo: 100},
							SwarmingHost: "host",
						},
					}), should.BeNil)

					req.Properties = &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"input key": {
								Kind: &structpb.Value_StringValue{
									StringValue: "input value",
								},
							},
						},
					}
					rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
					assert.Loosely(t, err[0], should.BeNil)
					assert.Loosely(t, rsp[0], should.Resemble(&pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						CreatedBy:  string(userID),
						CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						Id:         9021868963221667745,
						Input:      &pb.Build_Input{},
						Number:     1,
						Status:     pb.Status_SCHEDULED,
					}))

					// check input.properties and infra are stored in their own Datastore
					// entities and not in Build entity.
					buildInDB := &model.Build{ID: 9021868963221667745}
					assert.Loosely(t, datastore.Get(ctx, buildInDB), should.BeNil)
					assert.Loosely(t, buildInDB.Proto.Input.Properties, should.BeNil)
					assert.Loosely(t, buildInDB.Proto.Infra, should.BeNil)
					inProp := &model.BuildInputProperties{Build: datastore.KeyForObj(ctx, buildInDB)}
					bInfra := &model.BuildInfra{Build: datastore.KeyForObj(ctx, buildInDB)}
					bs := &model.BuildStatus{Build: datastore.KeyForObj(ctx, buildInDB)}
					assert.Loosely(t, datastore.Get(ctx, inProp, bInfra, bs), should.BeNil)
					assert.Loosely(t, inProp.Proto, should.Resemble(&structpb.Struct{
						Fields: map[string]*structpb.Value{
							"input key": {
								Kind: &structpb.Value_StringValue{
									StringValue: "input value",
								},
							},
						},
					}))
					assert.Loosely(t, bInfra.Proto, should.NotBeNil)
					assert.Loosely(t, bs.BuildAddress, should.Equal("project/bucket/builder/1"))
					assert.Loosely(t, bs.Status, should.Equal(pb.Status_SCHEDULED))

					tasks := sch.Tasks()
					assert.Loosely(t, tasks, should.HaveLength(2))
					sortTasksByClassName(tasks)
					assert.Loosely(t, tasks.Payloads()[0].(*taskdefs.CreateBackendBuildTask).BuildId, should.Equal(9021868963221667745))
					assert.Loosely(t, tasks.Payloads()[1], should.Resemble(&taskdefs.NotifyPubSubGoProxy{
						BuildId: 9021868963221667745,
						Project: "project",
					}))
				})

				t.Run("dry_run", func(t *testing.T) {
					ctx, sch, req := setupStatic(t)
					assert.Loosely(t, datastore.Put(ctx, &model.Builder{
						Parent: model.BucketKey(ctx, "project", "bucket"),
						ID:     "builder",
						Config: &pb.BuilderConfig{
							BuildNumbers: pb.Toggle_YES,
							Name:         "builder",
							SwarmingHost: "host",
						},
					}), should.BeNil)

					req.DryRun = true
					rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
					assert.Loosely(t, err[0], should.BeNil)
					assert.Loosely(t, rsp[0], should.Resemble(&pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Input: &pb.Build_Input{
							Properties: &structpb.Struct{},
						},
						Tags: []*pb.StringPair{
							{
								Key:   "builder",
								Value: "builder",
							},
						},
						Infra: &pb.BuildInfra{
							Bbagent: &pb.BuildInfra_BBAgent{
								CacheDir:    "cache",
								PayloadPath: "kitchen-checkout",
							},
							Buildbucket: &pb.BuildInfra_Buildbucket{
								Hostname: "app.appspot.com",
								Agent: &pb.BuildInfra_Buildbucket_Agent{
									Input: &pb.BuildInfra_Buildbucket_Agent_Input{},
									Purposes: map[string]pb.BuildInfra_Buildbucket_Agent_Purpose{
										"kitchen-checkout": pb.BuildInfra_Buildbucket_Agent_PURPOSE_EXE_PAYLOAD,
									},
									Source: &pb.BuildInfra_Buildbucket_Agent_Source{
										DataType: &pb.BuildInfra_Buildbucket_Agent_Source_Cipd{
											Cipd: &pb.BuildInfra_Buildbucket_Agent_Source_CIPD{
												Package: "bbagent/${platform}",
												Version: "bbagent-version",
											},
										},
									},
								},
								BuildNumber: true,
							},
							Logdog: &pb.BuildInfra_LogDog{
								Project: "project",
							},
							Resultdb: &pb.BuildInfra_ResultDB{
								Hostname: "rdbHost",
							},
							Backend: &pb.BuildInfra_Backend{
								Caches: []*pb.CacheEntry{
									{
										Name: "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
										Path: "cache/builder",
										WaitForWarmCache: &durationpb.Duration{
											Seconds: 240,
										},
									},
								},
								Config: &structpb.Struct{
									Fields: map[string]*structpb.Value{
										"agent_binary_cipd_filename": structpb.NewStringValue("bbagent${EXECUTABLE_SUFFIX}"),
										"agent_binary_cipd_pkg":      structpb.NewStringValue("bbagent/${platform}"),
										"agent_binary_cipd_server":   structpb.NewStringValue("https:"),
										"agent_binary_cipd_vers":     structpb.NewStringValue("bbagent-version"),
										"priority":                   structpb.NewNumberValue(30),
									},
								},
								Task: &pb.Task{
									Id: &pb.TaskID{
										Target: "swarming://host",
									},
								},
							},
						},
						Exe:               &pb.Executable{Cmd: []string{"recipes"}},
						SchedulingTimeout: &durationpb.Duration{Seconds: 21600},
						ExecutionTimeout:  &durationpb.Duration{Seconds: 10800},
						GracePeriod:       &durationpb.Duration{Seconds: 30},
					}))
					assert.Loosely(t, sch.Tasks(), should.BeEmpty)
				})

				t.Run("request ID", func(t *testing.T) {
					setupReqID := func(t *testing.T) (context.Context, *tqtesting.Scheduler, *pb.ScheduleBuildRequest) {
						t.Helper()
						ctx, sch, _ := setupStatic(t)
						req := &pb.ScheduleBuildRequest{
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "bucket",
								Builder: "builder",
							},
							RequestId: "id",
						}
						testutil.PutBuilder(ctx, "project", "bucket", "builder")
						return ctx, sch, req
					}

					t.Run("deduplication", func(t *testing.T) {
						setupDedup := func(t *testing.T) (context.Context, *tqtesting.Scheduler, *pb.ScheduleBuildRequest) {
							t.Helper()
							ctx, sch, req := setupReqID(t)
							assert.Loosely(t, datastore.Put(ctx, &model.RequestID{
								ID:      "6d03f5c780125e74ac6cb0f25c5e0b6467ff96c96d98bfb41ba382863ba7707a",
								BuildID: 1,
							}), should.BeNil)
							return ctx, sch, req
						}

						t.Run("not found", func(t *testing.T) {
							ctx, sch, req := setupDedup(t)
							rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
							assert.Loosely(t, err[0], should.ErrLike("no such entity"))
							assert.Loosely(t, rsp[0], should.BeNil)
							assert.Loosely(t, sch.Tasks(), should.BeEmpty)
						})

						t.Run("ok", func(t *testing.T) {
							ctx, sch, req := setupDedup(t)
							// Set the Build status to CANCELED to intentionally
							// fail the scheduleBuilds call if it doesn't dedup before
							// returning the parent has ended error as expected.
							parent := &model.Build{
								ID: 2,
								Proto: &pb.Build{
									Builder: &pb.BuilderID{
										Project: "project",
										Bucket:  "bucket",
										Builder: "builder",
									},
									Id:     2,
									Status: pb.Status_CANCELED,
								},
							}
							pInfra := &model.BuildInfra{Build: datastore.KeyForObj(ctx, parent)}

							build := &model.Build{
								ID: 1,
								Proto: &pb.Build{
									Builder: &pb.BuilderID{
										Project: "project",
										Bucket:  "bucket",
										Builder: "builder",
									},
									Id: 1,
								},
								ParentID: 2,
							}
							assert.Loosely(t, datastore.Put(ctx, build, parent, pInfra), should.BeNil)

							rsp, merr := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req},
								&scheduleBuildsParams{
									OverrideParent: parent,
								})
							assert.Loosely(t, merr[0], should.BeNil)
							assert.Loosely(t, rsp[0], should.Resemble(&pb.Build{
								Builder: &pb.BuilderID{
									Project: "project",
									Bucket:  "bucket",
									Builder: "builder",
								},
								Id:    1,
								Input: &pb.Build_Input{},
							}))
							assert.Loosely(t, sch.Tasks(), should.BeEmpty)
						})
					})

					t.Run("ok", func(t *testing.T) {
						ctx, sch, req := setupReqID(t)
						rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
						assert.Loosely(t, err[0], should.BeNil)
						assert.Loosely(t, rsp[0], should.Resemble(&pb.Build{
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "bucket",
								Builder: "builder",
							},
							CreatedBy:  string(userID),
							CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
							UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
							Id:         9021868963221667745,
							Input:      &pb.Build_Input{},
							Status:     pb.Status_SCHEDULED,
						}))
						assert.Loosely(t, sch.Tasks(), should.HaveLength(2))

						r := &model.RequestID{
							ID: "6d03f5c780125e74ac6cb0f25c5e0b6467ff96c96d98bfb41ba382863ba7707a",
						}
						assert.Loosely(t, datastore.Get(ctx, r), should.BeNil)
						assert.Loosely(t, r, should.Resemble(&model.RequestID{
							ID:         "6d03f5c780125e74ac6cb0f25c5e0b6467ff96c96d98bfb41ba382863ba7707a",
							BuildID:    9021868963221667745,
							CreatedBy:  userID,
							CreateTime: datastore.RoundTime(testclock.TestRecentTimeUTC),
							RequestID:  "id",
						}))
					})

					t.Run("builder description", func(t *testing.T) {
						ctx, _, req := setupReqID(t)
						assert.Loosely(t, datastore.Put(ctx, &model.Builder{
							Parent: model.BucketKey(ctx, "project", "bucket"),
							ID:     "builder",
							Config: &pb.BuilderConfig{
								BuildNumbers:    pb.Toggle_YES,
								Name:            "builder",
								SwarmingHost:    "host",
								DescriptionHtml: "test builder description",
							},
						}), should.BeNil)
						req.Mask = &pb.BuildMask{
							Fields: &fieldmaskpb.FieldMask{
								Paths: []string{
									"builder_info",
								},
							},
						}
						rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
						assert.Loosely(t, err[0], should.BeNil)
						assert.Loosely(t, rsp[0].BuilderInfo.Description, should.Equal("test builder description"))
					})
				})
			})
		})

		t.Run("template build ID", func(t *testing.T) {
			t.Run("not found", func(t *testing.T) {
				ctx, sch := setup(t)
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1000,
				}
				rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
				assert.Loosely(t, err[0], should.ErrLike("not found"))
				assert.Loosely(t, rsp[0], should.BeNil)
				assert.Loosely(t, sch.Tasks(), should.BeEmpty)
			})

			t.Run("permission denied", func(t *testing.T) {
				ctx, sch := setup(t)
				assert.Loosely(t, datastore.Put(ctx, &model.Build{
					ID: 1000,
					Proto: &pb.Build{
						Id: 1000,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					},
				}), should.BeNil)
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
				}
				rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
				assert.Loosely(t, err[0], should.ErrLike("not found"))
				assert.Loosely(t, rsp[0], should.BeNil)
				assert.Loosely(t, sch.Tasks(), should.BeEmpty)
			})

			t.Run("not retriable", func(t *testing.T) {
				ctx, sch := setup(t)
				ctx = auth.WithState(ctx, &authtest.FakeState{
					Identity: userID,
					FakeDB: authtest.NewFakeDB(
						authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
						authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAdd),
					),
				})
				testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
					Name:     "bucket",
					Swarming: &pb.Swarming{},
				})
				assert.Loosely(t, datastore.Put(ctx, &model.Build{
					ID: 1000,
					Proto: &pb.Build{
						Id: 1000,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Retriable: pb.Trinary_NO,
					},
				}), should.BeNil)
				assert.Loosely(t, datastore.Put(ctx, &model.Builder{
					Parent: model.BucketKey(ctx, "project", "bucket"),
					ID:     "builder",
					Config: &pb.BuilderConfig{
						BuildNumbers: pb.Toggle_YES,
						Name:         "builder",
						SwarmingHost: "host",
					},
				}), should.BeNil)
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1000,
				}

				rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
				assert.Loosely(t, err[0], should.ErrLike("build 1000 is not retriable"))
				assert.Loosely(t, rsp[0], should.BeNil)
				assert.Loosely(t, sch.Tasks(), should.BeEmpty)
			})

			t.Run("ok", func(t *testing.T) {
				setupTemplateOK := func(t *testing.T) (context.Context, *tqtesting.Scheduler, *pb.ScheduleBuildRequest) {
					t.Helper()
					ctx, sch := setup(t)
					ctx = auth.WithState(ctx, &authtest.FakeState{
						Identity: userID,
						FakeDB: authtest.NewFakeDB(
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAdd),
						),
					})
					testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
						Name:     "bucket",
						Swarming: &pb.Swarming{},
					})
					assert.Loosely(t, datastore.Put(ctx, &model.Build{
						ID: 1000,
						Proto: &pb.Build{
							Id: 1000,
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "bucket",
								Builder: "builder",
							},
						},
					}), should.BeNil)
					req := &pb.ScheduleBuildRequest{
						TemplateBuildId: 1000,
					}
					return ctx, sch, req
				}

				t.Run("not found", func(t *testing.T) {
					ctx, sch, req := setupTemplateOK(t)
					rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
					assert.Loosely(t, err[0], should.ErrLike("builder not found: \"builder\""))
					assert.Loosely(t, rsp[0], should.BeNil)
					assert.Loosely(t, sch.Tasks(), should.BeEmpty)
				})

				t.Run("ok", func(t *testing.T) {
					ctx, sch, req := setupTemplateOK(t)
					assert.Loosely(t, datastore.Put(ctx, &model.Builder{
						Parent: model.BucketKey(ctx, "project", "bucket"),
						ID:     "builder",
						Config: &pb.BuilderConfig{
							BuildNumbers: pb.Toggle_YES,
							Name:         "builder",
							SwarmingHost: "host",
						},
					}), should.BeNil)
					rsp, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{req}, nil)
					assert.Loosely(t, err[0], should.BeNil)
					assert.Loosely(t, rsp[0], should.Resemble(&pb.Build{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						CreatedBy:  string(userID),
						CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						Id:         9021868963221667745,
						Input:      &pb.Build_Input{},
						Number:     1,
						Status:     pb.Status_SCHEDULED,
					}))
					assert.Loosely(t, sch.Tasks(), should.HaveLength(2))
				})
			})
		})
	})

	t.Run("scheduleBuilds, many builds", func(t *testing.T) {
		setup := func(t *testing.T) (context.Context, *tqtesting.Scheduler) {
			t.Helper()
			ctx := txndefer.FilterRDS(memory.Use(context.Background()))
			ctx, _ = tsmon.WithDummyInMemory(ctx)
			ctx = metrics.WithServiceInfo(ctx, "svc", "job", "ins")
			ctx, _ = metrics.WithCustomMetrics(ctx, &pb.SettingsCfg{})
			ctx = mathrand.Set(ctx, rand.New(rand.NewSource(0)))
			ctx, _ = testclock.UseTime(ctx, testclock.TestRecentTimeUTC)
			ctx, sch := tq.TestingContext(ctx, nil)
			datastore.GetTestable(ctx).AutoIndex(true)
			datastore.GetTestable(ctx).Consistent(true)
			ctx = auth.WithState(ctx, &authtest.FakeState{
				Identity: userID,
				FakeDB: authtest.NewFakeDB(
					authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
					authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAdd),
					// Needed to set tags other than user_agent.
					authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAddWithParams),
				),
			})
			globalCfg := &pb.SettingsCfg{
				SwarmingBackends: map[string]string{
					"host":                 "swarming://host",
					"swarming.appspot.com": "swarming://swarming.appspot.com",
				},
				Resultdb: &pb.ResultDBSettings{
					Hostname: "rdbHost",
				},
				Swarming: &pb.SwarmingSettings{
					BbagentPackage: &pb.SwarmingSettings_Package{
						PackageName: "bbagent/${platform}",
						Version:     "bbagent-version",
					},
					KitchenPackage: &pb.SwarmingSettings_Package{
						PackageName: "kitchen",
						Version:     "kitchen-version",
					},
				},
			}
			assert.NoErr(t, config.SetTestSettingsCfg(ctx, globalCfg))

			testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
				Name:     "bucket",
				Swarming: &pb.Swarming{},
			})
			assert.Loosely(t, datastore.Put(ctx, &model.Build{
				ID: 1000,
				Proto: &pb.Build{
					Id: 1000,
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
				},
			}), should.BeNil)
			assert.Loosely(t, datastore.Put(ctx, &model.Build{
				ID: 9999,
				Proto: &pb.Build{
					Id: 1001,
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "maxConc",
					},
				},
			}), should.BeNil)
			assert.Loosely(t, datastore.Put(ctx, &model.Builder{
				Parent: model.BucketKey(ctx, "project", "bucket"),
				ID:     "builder",
				Config: &pb.BuilderConfig{
					BuildNumbers: pb.Toggle_YES,
					Name:         "builder",
					SwarmingHost: "host",
				},
			}), should.BeNil)
			assert.Loosely(t, datastore.Put(ctx, &model.Builder{
				Parent: model.BucketKey(ctx, "project", "bucket"),
				ID:     "maxConc",
				Config: &pb.BuilderConfig{
					BuildNumbers:        pb.Toggle_YES,
					Name:                "maxConc",
					SwarmingHost:        "host",
					MaxConcurrentBuilds: 2,
				},
			}), should.BeNil)
			return ctx, sch
		}

		t.Run("mixed", func(t *testing.T) {
			ctx, sch := setup(t)
			reqs := []*pb.ScheduleBuildRequest{
				{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
				},
				{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					DryRun: true,
				},
				{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					DryRun: false,
				},
			}

			rsp, merr := scheduleBuilds(ctx, reqs, nil)
			assert.Loosely(t, merr, should.HaveLength(3))
			assert.Loosely(t, rsp, should.HaveLength(3))
			for i := range 3 {
				assert.Loosely(t, rsp[i], should.BeNil)
				assert.Loosely(t, merr[i], should.ErrLike("all requests must have the same dry_run value"))
			}
			assert.Loosely(t, sch.Tasks(), should.BeEmpty)
		})

		t.Run("one", func(t *testing.T) {
			ctx, sch := setup(t)
			reqs := []*pb.ScheduleBuildRequest{
				{
					TemplateBuildId: 1000,
					Tags: []*pb.StringPair{
						{
							Key:   "buildset",
							Value: "buildset",
						},
					},
				},
			}

			rsp, merr := scheduleBuilds(ctx, reqs, nil)
			assert.Loosely(t, merr.First(), should.BeNil)
			assert.Loosely(t, merr, should.HaveLength(1))
			assert.Loosely(t, rsp, should.HaveLength(1))
			assert.Loosely(t, rsp[0], should.Resemble(&pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				CreatedBy:  string(userID),
				CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
				UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
				Id:         9021868963221667745,
				Input:      &pb.Build_Input{},
				Number:     1,
				Status:     pb.Status_SCHEDULED,
			}))
			assert.Loosely(t, sch.Tasks(), should.HaveLength(2))

			ind, err := model.SearchTagIndex(ctx, "buildset", "buildset")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, ind, should.Resemble([]*model.TagIndexEntry{
				{
					BuildID:     9021868963221667745,
					BucketID:    "project/bucket",
					CreatedTime: datastore.RoundTime(testclock.TestRecentTimeUTC),
				},
			}))
		})

		t.Run("one with max_concurrent_builds", func(t *testing.T) {
			ctx, sch := setup(t)
			reqs := []*pb.ScheduleBuildRequest{
				{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "maxConc",
					},
				},
			}

			rsp, merr := scheduleBuilds(ctx, reqs, nil)
			assert.Loosely(t, merr.First(), should.BeNil)
			assert.Loosely(t, merr, should.HaveLength(1))
			assert.Loosely(t, rsp, should.HaveLength(1))
			assert.Loosely(t, rsp[0], should.Resemble(&pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "maxConc",
				},
				CreatedBy:  string(userID),
				CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
				UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
				Id:         9021868963221667745,
				Number:     1,
				Input:      &pb.Build_Input{},
				Status:     pb.Status_SCHEDULED,
			}))
			assert.Loosely(t, sch.Tasks(), should.HaveLength(2))
			assert.Loosely(t, sch.Tasks()[0].Payload.(*taskdefs.NotifyPubSubGoProxy).GetBuildId(), should.Equal(9021868963221667745))
			assert.Loosely(t, sch.Tasks()[1].Payload.(*taskdefs.PushPendingBuildTask).GetBuildId(), should.Equal(9021868963221667745))
		})

		t.Run("one with custom metrics", func(t *testing.T) {
			ctx, sch := setup(t)
			globalCfg := &pb.SettingsCfg{
				SwarmingBackends: map[string]string{
					"host":                 "swarming://host",
					"swarming.appspot.com": "swarming://swarming.appspot.com",
				},
				Resultdb: &pb.ResultDBSettings{
					Hostname: "rdbHost",
				},
				Swarming: &pb.SwarmingSettings{
					BbagentPackage: &pb.SwarmingSettings_Package{
						PackageName: "bbagent/${platform}",
						Version:     "bbagent-version",
					},
					KitchenPackage: &pb.SwarmingSettings_Package{
						PackageName: "kitchen",
						Version:     "kitchen-version",
					},
				},
				CustomMetrics: []*pb.CustomMetric{
					{
						Name:        "chrome/infra/custom/builds/created",
						ExtraFields: []string{"os"},
						Class: &pb.CustomMetric_MetricBase{
							MetricBase: pb.CustomMetricBase_CUSTOM_METRIC_BASE_CREATED,
						},
					},
					{
						Name:        "chrome/infra/custom/builds/completed",
						ExtraFields: []string{"os"},
						Class: &pb.CustomMetric_MetricBase{
							MetricBase: pb.CustomMetricBase_CUSTOM_METRIC_BASE_COMPLETED,
						},
					},
					{
						Name: "chrome/infra/custom/builds/max_age",
						Class: &pb.CustomMetric_MetricBase{
							MetricBase: pb.CustomMetricBase_CUSTOM_METRIC_BASE_MAX_AGE_SCHEDULED,
						},
					},
				},
			}
			assert.NoErr(t, config.SetTestSettingsCfg(ctx, globalCfg))
			ctx, _ = metrics.WithCustomMetrics(ctx, globalCfg)
			cm1 := &pb.CustomMetricDefinition{
				Name:       "chrome/infra/custom/builds/created",
				Predicates: []string{`build.tags.get_value("os")!=""`},
				ExtraFields: map[string]string{
					"os": `build.tags.get_value("os")`,
				},
			}
			cm2 := &pb.CustomMetricDefinition{
				Name:        "chrome/infra/custom/builds/completed",
				Predicates:  []string{`build.tags.get_value("os")!=""`},
				ExtraFields: map[string]string{"os": `build.tags.get_value("os")`},
			}
			cm3 := &pb.CustomMetricDefinition{
				Name:        "chrome/infra/custom/builds/missing",
				Predicates:  []string{`build.tags.get_value("os")!=""`},
				ExtraFields: map[string]string{"os": `build.tags.get_value("os")`},
			}
			cm4 := &pb.CustomMetricDefinition{
				Name:       "chrome/infra/custom/builds/max_age",
				Predicates: []string{`build.tags.get_value("buildset")!=""`},
			}
			assert.Loosely(t, datastore.Put(ctx, &model.Builder{
				Parent: model.BucketKey(ctx, "project", "bucket"),
				ID:     "builder",
				Config: &pb.BuilderConfig{
					BuildNumbers:            pb.Toggle_YES,
					Name:                    "builder",
					SwarmingHost:            "host",
					CustomMetricDefinitions: []*pb.CustomMetricDefinition{cm1, cm2, cm3, cm4},
				},
			}), should.BeNil)
			reqs := []*pb.ScheduleBuildRequest{
				{
					TemplateBuildId: 1000,
					Tags: []*pb.StringPair{
						{
							Key:   "buildset",
							Value: "buildset",
						},
						{
							Key:   "os",
							Value: "Linux",
						},
					},
				},
			}
			rsp, merr := scheduleBuilds(ctx, reqs, nil)
			assert.Loosely(t, merr.First(), should.BeNil)
			assert.Loosely(t, merr, should.HaveLength(1))
			assert.Loosely(t, rsp, should.HaveLength(1))
			assert.Loosely(t, rsp[0], should.Resemble(&pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				CreatedBy:  string(userID),
				CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
				UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
				Id:         9021868963221667745,
				Input:      &pb.Build_Input{},
				Number:     1,
				Status:     pb.Status_SCHEDULED,
			}))
			assert.Loosely(t, sch.Tasks(), should.HaveLength(2))

			ind, err := model.SearchTagIndex(ctx, "buildset", "buildset")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, ind, should.Resemble([]*model.TagIndexEntry{
				{
					BuildID:     9021868963221667745,
					BucketID:    "project/bucket",
					CreatedTime: datastore.RoundTime(testclock.TestRecentTimeUTC),
				},
			}))
			bld := &model.Build{ID: 9021868963221667745}
			assert.Loosely(t, datastore.Get(ctx, bld), should.BeNil)
			assert.Loosely(t, len(bld.CustomMetrics), should.Equal(3))
			assert.Loosely(t, bld.CustomMetrics[0].Base, should.Equal(pb.CustomMetricBase_CUSTOM_METRIC_BASE_CREATED))
			assert.Loosely(t, bld.CustomMetrics[0].Metric, should.Resemble(cm1))
			assert.Loosely(t, bld.CustomMetrics[1].Base, should.Equal(pb.CustomMetricBase_CUSTOM_METRIC_BASE_COMPLETED))
			assert.Loosely(t, bld.CustomMetrics[1].Metric, should.Resemble(cm2))
			assert.Loosely(t, bld.CustomMetrics[2].Base, should.Equal(pb.CustomMetricBase_CUSTOM_METRIC_BASE_MAX_AGE_SCHEDULED))
			assert.Loosely(t, bld.CustomMetrics[2].Metric, should.Resemble(cm4))
			assert.Loosely(t, bld.CustomBuilderMaxAgeMetrics, should.Resemble([]string{"chrome/infra/custom/builds/max_age"}))
		})

		t.Run("many", func(t *testing.T) {
			t.Run("one of TemplateBuildId builds not found", func(t *testing.T) {
				ctx, _ := setup(t)
				reqs := []*pb.ScheduleBuildRequest{
					{
						TemplateBuildId: 1000,
						Tags: []*pb.StringPair{
							{
								Key:   "buildset",
								Value: "buildset",
							},
						},
					},
					{
						TemplateBuildId: 1001,
						Tags: []*pb.StringPair{
							{
								Key:   "buildset",
								Value: "buildset",
							},
						},
					},
					{
						TemplateBuildId: 1000,
						Tags: []*pb.StringPair{
							{
								Key:   "buildset",
								Value: "buildset",
							},
						},
					},
				}

				rsp, err := scheduleBuilds(ctx, reqs, nil)
				assert.Loosely(t, err, should.NotBeNil)
				assert.Loosely(t, err[0], should.BeNil)
				assert.Loosely(t, err[1], should.ErrLike(`requested resource not found or "user:caller@example.com" does not have permission to view it`))
				assert.Loosely(t, err[2], should.BeNil)
				assert.Loosely(t, rsp, should.Resemble([]*pb.Build{
					{
						Id:         9021868963222163313,
						Builder:    &pb.BuilderID{Project: "project", Bucket: "bucket", Builder: "builder"},
						Number:     1,
						CreatedBy:  string(userID),
						Status:     pb.Status_SCHEDULED,
						CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						Input:      &pb.Build_Input{},
					},
					nil,
					{
						Id:         9021868963222163297,
						Builder:    &pb.BuilderID{Project: "project", Bucket: "bucket", Builder: "builder"},
						Number:     2,
						CreatedBy:  string(userID),
						Status:     pb.Status_SCHEDULED,
						CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						Input:      &pb.Build_Input{},
					},
				}))
			})

			t.Run("one of builds missing builderCfg", func(t *testing.T) {
				ctx, _ := setup(t)
				assert.Loosely(t, datastore.Put(ctx, &model.Build{
					ID: 1010,
					Proto: &pb.Build{
						Id: 1010,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "miss_builder_cfg",
						},
					},
				}), should.BeNil)

				reqs := []*pb.ScheduleBuildRequest{
					{
						TemplateBuildId: 1000,
						Tags: []*pb.StringPair{
							{
								Key:   "buildset",
								Value: "buildset",
							},
						},
					},
					{
						TemplateBuildId: 1010,
					},
					{
						TemplateBuildId: 1000,
						Tags: []*pb.StringPair{
							{
								Key:   "buildset",
								Value: "buildset",
							},
						},
					},
				}

				rsp, err := scheduleBuilds(ctx, reqs, nil)
				assert.Loosely(t, err, should.NotBeNil)
				assert.Loosely(t, err[0], should.BeNil)
				assert.Loosely(t, err[1], should.ErrLike(`builder not found: "miss_builder_cfg"`))
				assert.Loosely(t, err[2], should.BeNil)
				assert.Loosely(t, rsp, should.Resemble([]*pb.Build{
					{
						Id:         9021868963222163313,
						Builder:    &pb.BuilderID{Project: "project", Bucket: "bucket", Builder: "builder"},
						Number:     1,
						CreatedBy:  string(userID),
						Status:     pb.Status_SCHEDULED,
						CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						Input:      &pb.Build_Input{},
					},
					nil,
					{
						Id:         9021868963222163297,
						Builder:    &pb.BuilderID{Project: "project", Bucket: "bucket", Builder: "builder"},
						Number:     2,
						CreatedBy:  string(userID),
						Status:     pb.Status_SCHEDULED,
						CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						Input:      &pb.Build_Input{},
					},
				}))
			})

			t.Run("one of builds failed in `createBuilds` part", func(t *testing.T) {
				ctx, _ := setup(t)
				assert.Loosely(t, datastore.Put(ctx, &model.Build{
					ID: 1011,
					Proto: &pb.Build{
						Id: 1011,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder_with_rdb",
						},
					},
				}), should.BeNil)
				bqExports := []*rdbPb.BigQueryExport{}
				assert.Loosely(t, datastore.Put(ctx, &model.Builder{
					Parent: model.BucketKey(ctx, "project", "bucket"),
					ID:     "builder_with_rdb",
					Config: &pb.BuilderConfig{
						BuildNumbers: pb.Toggle_YES,
						Name:         "builder_with_rdb",
						SwarmingHost: "host",
						Resultdb: &pb.BuilderConfig_ResultDB{
							Enable:    true,
							BqExports: bqExports,
						},
					},
				}), should.BeNil)

				ctl := gomock.NewController(t)
				defer ctl.Finish()
				mockRdbClient := rdbPb.NewMockRecorderClient(ctl)
				ctx = resultdb.SetMockRecorder(ctx, mockRdbClient)
				deadline := testclock.TestRecentTimeUTC.Add(time.Second * 10800).Add(time.Second * 21600)
				ctx, _ = testclock.UseTime(ctx, testclock.TestRecentTimeUTC)
				mockRdbClient.EXPECT().CreateInvocation(gomock.Any(), luciCmProto.MatcherEqual(
					&rdbPb.CreateInvocationRequest{
						InvocationId: "build-9021868963221610321",
						Invocation: &rdbPb.Invocation{
							BigqueryExports:  bqExports,
							ProducerResource: "//app.appspot.com/builds/9021868963221610321",
							Realm:            "project:bucket",
							Deadline:         timestamppb.New(deadline),
							IsExportRoot:     true,
						},
						RequestId: "build-9021868963221610321",
					}), gomock.Any()).Return(nil, grpcStatus.Error(codes.Internal, "internal error"))

				reqs := []*pb.ScheduleBuildRequest{
					{
						TemplateBuildId: 1000,
						Tags: []*pb.StringPair{
							{
								Key:   "buildset",
								Value: "buildset",
							},
						},
					},
					{
						TemplateBuildId: 1011,
						Tags: []*pb.StringPair{
							{
								Key:   "buildset",
								Value: "buildset",
							},
						},
					},
					{
						TemplateBuildId: 1000,
						Tags: []*pb.StringPair{
							{
								Key:   "buildset",
								Value: "buildset",
							},
						},
					},
				}

				rsp, err := scheduleBuilds(ctx, reqs, nil)
				assert.Loosely(t, err, should.NotBeNil)
				assert.Loosely(t, err[0], should.BeNil)
				assert.Loosely(t, err[1], should.ErrLike("failed to create the invocation for build id: 9021868963221610321: rpc error: code = Internal desc = internal error"))
				assert.Loosely(t, err[2], should.BeNil)
				assert.Loosely(t, rsp, should.Resemble([]*pb.Build{
					{
						Id:         9021868963221610337,
						Builder:    &pb.BuilderID{Project: "project", Bucket: "bucket", Builder: "builder"},
						Number:     1,
						CreatedBy:  string(userID),
						Status:     pb.Status_SCHEDULED,
						CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						Input:      &pb.Build_Input{},
					},
					nil,
					{
						Id:         9021868963221610305,
						Builder:    &pb.BuilderID{Project: "project", Bucket: "bucket", Builder: "builder"},
						Number:     2,
						CreatedBy:  string(userID),
						Status:     pb.Status_SCHEDULED,
						CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
						Input:      &pb.Build_Input{},
					},
				}))
			})

			t.Run("scheduleBuilds with parent_build_id", func(t *testing.T) {
				setupWithParent := func(t *testing.T) (context.Context, []*pb.ScheduleBuildRequest) {
					t.Helper()
					ctx, _ := setup(t)
					testutil.PutBucket(ctx, "project", "bucket1", &pb.Bucket{
						Name:     "bucket1",
						Swarming: &pb.Swarming{},
					})
					testutil.PutBuilder(ctx, "project", "bucket1", "builder")
					testutil.PutBucket(ctx, "project", "parent_bucket", &pb.Bucket{
						Name:     "parent_bucket",
						Swarming: &pb.Swarming{},
					})
					p1 := &model.Build{
						ID: 1,
						Proto: &pb.Build{
							Id: 1,
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "parent_bucket",
								Builder: "builder",
							},
							Status: pb.Status_STARTED,
						},
					}
					pi1 := &model.BuildInfra{
						Build: datastore.KeyForObj(ctx, p1),
					}
					p2 := &model.Build{
						ID: 2,
						Proto: &pb.Build{
							Id: 2,
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "parent_bucket",
								Builder: "builder",
							},
							Status: pb.Status_STARTED,
						},
					}
					pi2 := &model.BuildInfra{
						Build: datastore.KeyForObj(ctx, p2),
					}
					assert.Loosely(t, datastore.Put(ctx, p1, p2, pi1, pi2), should.BeNil)

					reqs := []*pb.ScheduleBuildRequest{
						{
							TemplateBuildId: 1000,
							Tags: []*pb.StringPair{
								{
									Key:   "buildset",
									Value: "buildset",
								},
							},
							ParentBuildId: 1,
						},
						{
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "bucket1",
								Builder: "builder",
							},
							Tags: []*pb.StringPair{
								{
									Key:   "buildset",
									Value: "buildset",
								},
							},
							ParentBuildId: 2,
						},
					}
					return ctx, reqs
				}

				t.Run("no permission to update parent to include children", func(t *testing.T) {
					ctx, reqs := setupWithParent(t)
					ctx = auth.WithState(ctx, &authtest.FakeState{
						Identity: userID,
						FakeDB: authtest.NewFakeDB(
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAdd),
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAddWithParams),
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAddAsChild),
							// Because it's using TemplateBuildId
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
							authtest.MockPermission(userID, "project:bucket1", bbperms.BuildsAdd),
							authtest.MockPermission(userID, "project:bucket1", bbperms.BuildsAddWithParams),
							authtest.MockPermission(userID, "project:bucket1", bbperms.BuildsAddAsChild),
							authtest.MockPermission(userID, "project:parent_bucket", bbperms.BuildersGet),
						),
					})
					_, merr := scheduleBuilds(ctx, reqs, nil)
					assert.Loosely(t, merr, should.NotBeNil)
					assert.Loosely(t, merr[0], grpccode.ShouldBe(codes.PermissionDenied))
					assert.Loosely(t, merr[1], grpccode.ShouldBe(codes.PermissionDenied))
				})

				t.Run("one of builds doesn't have permission to set parent_build_id", func(t *testing.T) {
					ctx, reqs := setupWithParent(t)
					ctx = auth.WithState(ctx, &authtest.FakeState{
						Identity: userID,
						FakeDB: authtest.NewFakeDB(
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAdd),
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAddWithParams),
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAddAsChild),
							// Because it's using TemplateBuildId
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
							authtest.MockPermission(userID, "project:bucket1", bbperms.BuildersGet),
							authtest.MockPermission(userID, "project:parent_bucket", bbperms.BuildsIncludeChild),
						),
					})
					_, merr := scheduleBuilds(ctx, reqs, nil)
					assert.Loosely(t, merr, should.NotBeNil)
					assert.Loosely(t, merr[0], should.BeNil)
					assert.Loosely(t, merr[1], grpccode.ShouldBe(codes.PermissionDenied))
				})
				t.Run("OK", func(t *testing.T) {
					ctx, reqs := setupWithParent(t)
					ctx = auth.WithState(ctx, &authtest.FakeState{
						Identity: userID,
						FakeDB: authtest.NewFakeDB(
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAdd),
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAddWithParams),
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAddAsChild),
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
							authtest.MockPermission(userID, "project:bucket1", bbperms.BuildsAdd),
							authtest.MockPermission(userID, "project:bucket1", bbperms.BuildsAddWithParams),
							authtest.MockPermission(userID, "project:bucket1", bbperms.BuildsAddAsChild),
							authtest.MockPermission(userID, "project:parent_bucket", bbperms.BuildsIncludeChild),
						),
					})
					_, merr := scheduleBuilds(ctx, reqs, nil)
					assert.Loosely(t, merr.First(), should.BeNil)
				})
				t.Run("resultdb is_export_root", func(t *testing.T) {
					ctx, _ := setupWithParent(t)
					bqExports := []*rdbPb.BigQueryExport{}
					assert.Loosely(t, datastore.Put(ctx, &model.Builder{
						Parent: model.BucketKey(ctx, "project", "bucket1"),
						ID:     "builder_with_rdb",
						Config: &pb.BuilderConfig{
							Name:         "builder_with_rdb",
							SwarmingHost: "host",
							Resultdb: &pb.BuilderConfig_ResultDB{
								Enable:    true,
								BqExports: bqExports,
							},
						},
					}), should.BeNil)
					ctx = auth.WithState(ctx, &authtest.FakeState{
						Identity: userID,
						FakeDB: authtest.NewFakeDB(
							authtest.MockPermission(userID, "project:bucket1", bbperms.BuildsAdd),
							authtest.MockPermission(userID, "project:bucket1", bbperms.BuildsAddWithParams),
							authtest.MockPermission(userID, "project:bucket1", bbperms.BuildsAddAsChild),
							authtest.MockPermission(userID, "project:parent_bucket", bbperms.BuildsIncludeChild),
						),
					})
					ctl := gomock.NewController(t)
					defer ctl.Finish()
					mockRdbClient := rdbPb.NewMockRecorderClient(ctl)
					ctx = resultdb.SetMockRecorder(ctx, mockRdbClient)
					deadline := testclock.TestRecentTimeUTC.Add(time.Second * 10800).Add(time.Second * 21600)
					ctx, _ = testclock.UseTime(ctx, testclock.TestRecentTimeUTC)
					mockRdbClient.EXPECT().CreateInvocation(gomock.Any(), luciCmProto.MatcherEqual(
						&rdbPb.CreateInvocationRequest{
							InvocationId: "build-9021868963222163313",
							Invocation: &rdbPb.Invocation{
								BigqueryExports:  bqExports,
								ProducerResource: "//app.appspot.com/builds/9021868963222163313",
								Realm:            "project:bucket1",
								Deadline:         timestamppb.New(deadline),
								IsExportRoot:     false,
							},
							RequestId: "build-9021868963222163313",
						}), gomock.Any()).DoAndReturn(func(ctx context.Context, in *rdbPb.CreateInvocationRequest, opt grpc.CallOption) (*rdbPb.Invocation, error) {
						h, _ := opt.(grpc.HeaderCallOption)
						h.HeaderAddr.Set("update-token", "token-1")
						return &rdbPb.Invocation{}, nil
					})
					mockRdbClient.EXPECT().CreateInvocation(gomock.Any(), luciCmProto.MatcherEqual(
						&rdbPb.CreateInvocationRequest{
							InvocationId: "build-9021868963222163297",
							Invocation: &rdbPb.Invocation{
								BigqueryExports:  bqExports,
								ProducerResource: "//app.appspot.com/builds/9021868963222163297",
								Realm:            "project:bucket1",
								Deadline:         timestamppb.New(deadline),
								IsExportRoot:     true,
							},
							RequestId: "build-9021868963222163297",
						}), gomock.Any()).DoAndReturn(func(ctx context.Context, in *rdbPb.CreateInvocationRequest, opt grpc.CallOption) (*rdbPb.Invocation, error) {
						h, _ := opt.(grpc.HeaderCallOption)
						h.HeaderAddr.Set("update-token", "token-2")
						return &rdbPb.Invocation{}, nil
					})

					rdbReqs := []*pb.ScheduleBuildRequest{
						{
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "bucket1",
								Builder: "builder_with_rdb",
							},
							ParentBuildId: 1,
						},
						{
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "bucket1",
								Builder: "builder_with_rdb",
							},
							ParentBuildId: 2,
							Resultdb: &pb.ScheduleBuildRequest_ResultDB{
								IsExportRootOverride: true,
							},
						},
					}
					rsp, merr := scheduleBuilds(ctx, rdbReqs, nil)
					assert.Loosely(t, merr.First(), should.BeNil)
					assert.Loosely(t, rsp, should.HaveLength(2))
					b0 := &model.Build{ID: rsp[0].Id}
					b1 := &model.Build{ID: rsp[1].Id}
					assert.Loosely(t, datastore.Get(ctx, b0, b1), should.BeNil)
					assert.Loosely(t, b0.AncestorIds, should.Resemble([]int64{1}))
					assert.Loosely(t, b0.ParentID, should.Equal(int64(1)))
					assert.Loosely(t, b1.AncestorIds, should.Resemble([]int64{2}))
					assert.Loosely(t, b1.ParentID, should.Equal(int64(2)))
				})
			})

			t.Run("ok", func(t *testing.T) {
				ctx, sch := setup(t)
				reqs := []*pb.ScheduleBuildRequest{
					{
						TemplateBuildId: 1000,
						Tags: []*pb.StringPair{
							{
								Key:   "buildset",
								Value: "buildset",
							},
						},
					},
					{
						TemplateBuildId: 1000,
						Tags: []*pb.StringPair{
							{
								Key:   "buildset",
								Value: "buildset",
							},
						},
					},
					{
						TemplateBuildId: 9999,
						Tags: []*pb.StringPair{
							{
								Key:   "buildset",
								Value: "buildset",
							},
						},
					},
				}

				rsp, merr := scheduleBuilds(ctx, reqs, nil)
				assert.Loosely(t, merr.First(), should.BeNil)
				assert.Loosely(t, merr, should.HaveLength(3))
				assert.Loosely(t, rsp, should.HaveLength(3))
				assert.Loosely(t, rsp[0], should.Resemble(&pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					CreatedBy:  string(userID),
					UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
					CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
					Id:         9021868963221610337,
					Input:      &pb.Build_Input{},
					Number:     1,
					Status:     pb.Status_SCHEDULED,
				}))
				assert.Loosely(t, rsp[1], should.Resemble(&pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					CreatedBy:  string(userID),
					UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
					CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
					Id:         9021868963221610321,
					Input:      &pb.Build_Input{},
					Number:     2,
					Status:     pb.Status_SCHEDULED,
				}))
				assert.Loosely(t, rsp[2], should.Resemble(&pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "maxConc",
					},
					CreatedBy:  string(userID),
					UpdateTime: timestamppb.New(testclock.TestRecentTimeUTC),
					CreateTime: timestamppb.New(testclock.TestRecentTimeUTC),
					Id:         9021868963221610305,
					Input:      &pb.Build_Input{},
					Number:     1,
					Status:     pb.Status_SCHEDULED,
				}))
				assert.Loosely(t, sch.Tasks(), should.HaveLength(6))
				sum := 0
				for _, task := range sch.Tasks() {
					switch task.Payload.(type) {
					case *taskdefs.NotifyPubSubGoProxy:
						sum += 2
					case *taskdefs.PushPendingBuildTask:
						sum += 4
					case *taskdefs.CreateBackendBuildTask:
						sum += 8
					default:
						panic("invalid task payload")
					}
				}
				assert.Loosely(t, sum, should.Equal(26))

				ind, err := model.SearchTagIndex(ctx, "buildset", "buildset")
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, ind, should.Resemble([]*model.TagIndexEntry{
					{
						BuildID:     9021868963221610337,
						BucketID:    "project/bucket",
						CreatedTime: datastore.RoundTime(testclock.TestRecentTimeUTC),
					},
					{
						BuildID:     9021868963221610321,
						BucketID:    "project/bucket",
						CreatedTime: datastore.RoundTime(testclock.TestRecentTimeUTC),
					},
					{
						BuildID:     9021868963221610305,
						BucketID:    "project/bucket",
						CreatedTime: datastore.RoundTime(testclock.TestRecentTimeUTC),
					},
				}))
			})
		})

		t.Run("schedule in shadow", func(t *testing.T) {
			setupShadow := func(t *testing.T) context.Context {
				t.Helper()
				ctx, _ := setup(t)
				testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{Swarming: &pb.Swarming{}, Shadow: "bucket.shadow"})
				testutil.PutBucket(ctx, "project", "bucket.shadow", &pb.Bucket{DynamicBuilderTemplate: &pb.Bucket_DynamicBuilderTemplate{}})
				assert.Loosely(t, datastore.Put(ctx, &model.Builder{
					Parent: model.BucketKey(ctx, "project", "bucket"),
					ID:     "builder",
					Config: &pb.BuilderConfig{
						Name:           "builder",
						ServiceAccount: "sa@chops-service-accounts.iam.gserviceaccount.com",
						SwarmingHost:   "swarming.appspot.com",
						Dimensions:     []string{"pool:pool1"},
						Properties:     `{"a":"b","b":"b"}`,
						ShadowBuilderAdjustments: &pb.BuilderConfig_ShadowBuilderAdjustments{
							ServiceAccount: "shadow@chops-service-accounts.iam.gserviceaccount.com",
							Pool:           "pool2",
							Properties:     `{"a":"b2","c":"c"}`,
							Dimensions: []string{
								"pool:pool2",
							},
						},
					},
				}), should.BeNil)
				return ctx
			}

			t.Run("no permission", func(t *testing.T) {
				ctx := setupShadow(t)
				ctx = auth.WithState(ctx, &authtest.FakeState{
					Identity: userID,
					FakeDB: authtest.NewFakeDB(
						authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
						authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAdd),
						authtest.MockPermission(userID, "project:bucket.shadow", bbperms.BuildersGet),
					),
				})
				reqs := []*pb.ScheduleBuildRequest{
					{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						ShadowInput: &pb.ScheduleBuildRequest_ShadowInput{},
					},
				}
				_, err := scheduleBuilds(ctx, reqs, nil)
				assert.Loosely(t, err, should.ErrLike(`does not have permission "buildbucket.builds.add"`))
			})

			t.Run("inherit from parent", func(t *testing.T) {
				ctx := setupShadow(t)
				ctx = auth.WithState(ctx, &authtest.FakeState{
					Identity: userID,
					FakeDB: authtest.NewFakeDB(
						authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
						authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAdd),
						authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAddWithParams),
						authtest.MockPermission(userID, "project:bucket", bbperms.BuildsIncludeChild),
						authtest.MockPermission(userID, "project:bucket.shadow", bbperms.BuildsGet),
						authtest.MockPermission(userID, "project:bucket.shadow", bbperms.BuildsAdd),
						authtest.MockPermission(userID, "project:bucket.shadow", bbperms.BuildsAddWithParams),
						authtest.MockPermission(userID, "project:bucket.shadow", bbperms.BuildsAddAsChild),
					),
				})

				parentBuild := &model.Build{
					ID: 1234,
					Proto: &pb.Build{
						Id: 1234,
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Exe: &pb.Executable{
							CipdPackage: "some/package",
						},
						Status: pb.Status_STARTED,
					},
				}
				parentBuildInfra := &model.BuildInfra{
					Build: datastore.KeyForObj(ctx, parentBuild),
					Proto: &pb.BuildInfra{
						Buildbucket: &pb.BuildInfra_Buildbucket{
							Agent: &pb.BuildInfra_Buildbucket_Agent{
								Input: &pb.BuildInfra_Buildbucket_Agent_Input{
									Data: map[string]*pb.InputDataRef{
										"some-key": {},
									},
								},
								Source: &pb.BuildInfra_Buildbucket_Agent_Source{
									DataType: &pb.BuildInfra_Buildbucket_Agent_Source_Cipd{
										Cipd: &pb.BuildInfra_Buildbucket_Agent_Source_CIPD{
											Package: "infra/tools/luci/bbagent/${platform}",
											Version: "canary-version",
											Server:  "cipd server",
										},
									},
								},
							},
						},
					},
				}
				assert.Loosely(t, datastore.Put(ctx, parentBuild, parentBuildInfra), should.BeNil)

				blds, err := scheduleBuilds(ctx, []*pb.ScheduleBuildRequest{
					{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						Properties: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"a":     structpb.NewStringValue("b"),
								"b":     structpb.NewStringValue("overridden_b"),
								"extra": structpb.NewStringValue("extra_val"),
							},
						},
						ShadowInput: &pb.ScheduleBuildRequest_ShadowInput{
							InheritFromParent: true,
						},
						ParentBuildId: 1234,
						Mask:          &pb.BuildMask{AllFields: true},
					},
				}, nil)
				assert.Loosely(t, err[0], should.BeNil)

				expectedAgent := proto.Clone(parentBuildInfra.Proto.Buildbucket.Agent).(*pb.BuildInfra_Buildbucket_Agent)
				expectedAgent.Purposes = map[string]pb.BuildInfra_Buildbucket_Agent_Purpose{
					"kitchen-checkout": pb.BuildInfra_Buildbucket_Agent_PURPOSE_EXE_PAYLOAD,
				}
				expectedAgent.CipdPackagesCache = &pb.CacheEntry{
					Name: fmt.Sprintf("cipd_cache_%x", sha256.Sum256([]byte("shadow@chops-service-accounts.iam.gserviceaccount.com"))),
					Path: "cipd_cache",
				}
				assert.That(t, blds[0].Infra.Buildbucket.Agent, should.Match(expectedAgent))
				assert.That(t, blds[0].Exe, should.Match(parentBuild.Proto.Exe))
				assert.That(t, blds[0].Input.Properties, should.Match(&structpb.Struct{
					Fields: map[string]*structpb.Value{
						"$recipe_engine/led": {
							Kind: &structpb.Value_StructValue{
								StructValue: &structpb.Struct{
									Fields: map[string]*structpb.Value{
										"shadowed_bucket": structpb.NewStringValue("bucket"),
									},
								},
							},
						},
						"a":     structpb.NewStringValue("b2"),
						"b":     structpb.NewStringValue("overridden_b"),
						"c":     structpb.NewStringValue("c"),
						"extra": structpb.NewStringValue("extra_val"),
					},
				}))
			})

			t.Run("one shadow, one original, and one with no shadow bucket", func(t *testing.T) {
				ctx := setupShadow(t)
				ctx = auth.WithState(ctx, &authtest.FakeState{
					Identity: userID,
					FakeDB: authtest.NewFakeDB(
						authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
						authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAdd),
						authtest.MockPermission(userID, "project:bucket", bbperms.BuildsAddWithParams),
						authtest.MockPermission(userID, "project:bucket.shadow", bbperms.BuildsGet),
						authtest.MockPermission(userID, "project:bucket.shadow", bbperms.BuildsAdd),
						authtest.MockPermission(userID, "project:bucket.shadow", bbperms.BuildsAddWithParams),
					),
				})
				reqs := []*pb.ScheduleBuildRequest{
					{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
						ShadowInput: &pb.ScheduleBuildRequest_ShadowInput{},
					},
					{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket",
							Builder: "builder",
						},
					},
					{
						Builder: &pb.BuilderID{
							Project: "project",
							Bucket:  "bucket.shadow",
							Builder: "builder",
						},
						ShadowInput: &pb.ScheduleBuildRequest_ShadowInput{},
					},
				}
				blds, err := scheduleBuilds(ctx, reqs, nil)
				assert.Loosely(t, err[0], should.BeNil)
				assert.Loosely(t, err[1], should.BeNil)
				assert.Loosely(t, err[2], should.ErrLike("scheduling a shadow build in the original bucket is not allowed"))
				assert.Loosely(t, len(blds), should.Equal(3))
				assert.Loosely(t, blds[2], should.BeNil)
			})
		})
	})

	t.Run("structContains", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			assert.Loosely(t, structContains(nil, nil), should.BeTrue)
		})

		t.Run("nil struct", func(t *testing.T) {
			path := []string{"path"}
			assert.Loosely(t, structContains(nil, path), should.BeFalse)
		})

		t.Run("nil path", func(t *testing.T) {
			s := &structpb.Struct{}
			assert.Loosely(t, structContains(s, nil), should.BeTrue)
		})

		t.Run("one component", func(t *testing.T) {
			s := &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"key": {
						Kind: &structpb.Value_StringValue{
							StringValue: "value",
						},
					},
				},
			}
			path := []string{"key"}
			assert.Loosely(t, structContains(s, path), should.BeTrue)
		})

		t.Run("many components", func(t *testing.T) {
			s := &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"key1": {
						Kind: &structpb.Value_StructValue{
							StructValue: &structpb.Struct{
								Fields: map[string]*structpb.Value{
									"key2": {
										Kind: &structpb.Value_StructValue{
											StructValue: &structpb.Struct{
												Fields: map[string]*structpb.Value{
													"key3": {
														Kind: &structpb.Value_StringValue{
															StringValue: "value",
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			}
			path := []string{"key1", "key2", "key3"}
			assert.Loosely(t, structContains(s, path), should.BeTrue)
		})

		t.Run("excess component", func(t *testing.T) {
			s := &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"key1": {
						Kind: &structpb.Value_StructValue{
							StructValue: &structpb.Struct{
								Fields: map[string]*structpb.Value{
									"key2": {
										Kind: &structpb.Value_StringValue{
											StringValue: "value",
										},
									},
								},
							},
						},
					},
				},
			}
			path := []string{"key1"}
			assert.Loosely(t, structContains(s, path), should.BeTrue)
		})
	})

	t.Run("validateSchedule", func(t *testing.T) {
		setup := func() context.Context {
			ctx := memory.Use(context.Background())
			return installTestSecret(ctx)
		}

		t.Run("nil", func(t *testing.T) {
			ctx := setup()
			err := validateSchedule(ctx, nil, nil, nil)
			assert.Loosely(t, err, should.ErrLike("builder or template_build_id is required"))
		})

		t.Run("empty", func(t *testing.T) {
			ctx := setup()
			req := &pb.ScheduleBuildRequest{}
			err := validateSchedule(ctx, req, nil, nil)
			assert.Loosely(t, err, should.ErrLike("builder or template_build_id is required"))
		})

		t.Run("builder ID", func(t *testing.T) {
			ctx := setup()
			req := &pb.ScheduleBuildRequest{
				Builder: &pb.BuilderID{},
			}
			err := validateSchedule(ctx, req, nil, nil)
			assert.Loosely(t, err, should.ErrLike("project must match"))
		})

		t.Run("dimensions", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					Dimensions: []*pb.RequestedDimension{
						{},
					},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.ErrLike("dimensions"))
			})

			t.Run("expiration", func(t *testing.T) {
				t.Run("empty", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{
						Dimensions: []*pb.RequestedDimension{
							{
								Expiration: &durationpb.Duration{},
								Key:        "key",
								Value:      "value",
							},
						},
						TemplateBuildId: 1,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.BeNil)
				})

				t.Run("nanos", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{
						Dimensions: []*pb.RequestedDimension{
							{
								Expiration: &durationpb.Duration{
									Nanos: 1,
								},
								Key:   "key",
								Value: "value",
							},
						},
						TemplateBuildId: 1,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.ErrLike("nanos must not be specified"))
				})

				t.Run("seconds", func(t *testing.T) {
					t.Run("negative", func(t *testing.T) {
						ctx := setup()
						req := &pb.ScheduleBuildRequest{
							Dimensions: []*pb.RequestedDimension{
								{
									Expiration: &durationpb.Duration{
										Seconds: -60,
									},
									Key:   "key",
									Value: "value",
								},
							},
							TemplateBuildId: 1,
						}
						err := validateSchedule(ctx, req, nil, nil)
						assert.Loosely(t, err, should.ErrLike("seconds must not be negative"))
					})

					t.Run("whole minute", func(t *testing.T) {
						ctx := setup()
						req := &pb.ScheduleBuildRequest{
							Dimensions: []*pb.RequestedDimension{
								{
									Expiration: &durationpb.Duration{
										Seconds: 1,
									},
									Key:   "key",
									Value: "value",
								},
							},
							TemplateBuildId: 1,
						}
						err := validateSchedule(ctx, req, nil, nil)
						assert.Loosely(t, err, should.ErrLike("seconds must be a multiple of 60"))
					})
				})

				t.Run("ok", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{
						Dimensions: []*pb.RequestedDimension{
							{
								Expiration: &durationpb.Duration{
									Seconds: 60,
								},
								Key:   "key",
								Value: "value",
							},
						},
						TemplateBuildId: 1,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.BeNil)
				})
			})

			t.Run("key", func(t *testing.T) {
				t.Run("empty", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{
						Dimensions: []*pb.RequestedDimension{
							{
								Value: "value",
							},
						},
						TemplateBuildId: 1,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.ErrLike("the key cannot be empty"))
				})

				t.Run("caches", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{
						Dimensions: []*pb.RequestedDimension{
							{
								Key:   "caches",
								Value: "value",
							},
						},
						TemplateBuildId: 1,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.ErrLike("caches may only be specified in builder configs"))
				})

				t.Run("pool", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{
						Dimensions: []*pb.RequestedDimension{
							{
								Key:   "pool",
								Value: "value",
							},
						},
						TemplateBuildId: 1,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.ErrLike("pool may only be specified in builder configs"))
				})

				t.Run("ok", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{
						Dimensions: []*pb.RequestedDimension{
							{
								Key:   "key",
								Value: "value",
							},
							{
								Key: "key1",
							},
						},
						TemplateBuildId: 1,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.BeNil)
				})
			})

			t.Run("parent", func(t *testing.T) {
				setupParent := func(t *testing.T) (context.Context, string, *model.Build) {
					t.Helper()
					ctx := setup()
					ctx = auth.WithState(ctx, &authtest.FakeState{
						Identity: userID,
						FakeDB: authtest.NewFakeDB(
							authtest.MockPermission(userID, "project:bucket", bbperms.BuildersGet),
						),
					})
					tk, err := buildtoken.GenerateToken(ctx, 1, pb.TokenBody_BUILD)
					assert.Loosely(t, err, should.BeNil)
					testutil.PutBucket(ctx, "project", "bucket", nil)
					pBld := &model.Build{
						ID: 1,
						Proto: &pb.Build{
							Id: 1,
							Builder: &pb.BuilderID{
								Project: "project",
								Bucket:  "bucket",
								Builder: "builder",
							},
							Status: pb.Status_STARTED,
						},
						UpdateToken: tk,
					}
					pBldInfra := &model.BuildInfra{
						Build: datastore.KeyForObj(ctx, pBld),
					}
					assert.Loosely(t, datastore.Put(ctx, pBld, pBldInfra), should.BeNil)
					return ctx, tk, pBld
				}

				t.Run("missing parent", func(t *testing.T) {
					ctx, _, _ := setupParent(t)
					req := &pb.ScheduleBuildRequest{
						Dimensions: []*pb.RequestedDimension{
							{
								Key:   "key",
								Value: "value",
							},
						},
						TemplateBuildId:  1,
						CanOutliveParent: pb.Trinary_NO,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.ErrLike("can_outlive_parent is specified without parent"))
				})

				t.Run("schedule no parent build", func(t *testing.T) {
					ctx, _, _ := setupParent(t)
					req := &pb.ScheduleBuildRequest{
						Dimensions: []*pb.RequestedDimension{
							{
								Key:   "key",
								Value: "value",
							},
						},
						TemplateBuildId:  1,
						CanOutliveParent: pb.Trinary_UNSET,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.BeNil)
				})

				t.Run("request ID", func(t *testing.T) {
					ctx, _, _ := setupParent(t)
					req := &pb.ScheduleBuildRequest{
						RequestId:       "request/id",
						TemplateBuildId: 1,
					}
					op := &scheduleBuildOp{
						Reqs: []*pb.ScheduleBuildRequest{req},
					}
					_, _, err := validateScheduleBuild(ctx, op, req, true)
					assert.Loosely(t, err, should.ErrLike("request_id cannot contain"))
				})

				t.Run("internal request ID", func(t *testing.T) {
					ctx, _, _ := setupParent(t)
					req := &pb.ScheduleBuildRequest{
						RequestId:       "__bb__:zz",
						TemplateBuildId: 1,
					}
					op := &scheduleBuildOp{
						Reqs: []*pb.ScheduleBuildRequest{req},
					}
					_, _, err := validateScheduleBuild(ctx, op, req, false)
					assert.Loosely(t, err, should.ErrLike(`request_id prefix "__bb__:" is reserved for internal use`))
				})

				t.Run("use parent build token", func(t *testing.T) {
					t.Run("ended parent", func(t *testing.T) {
						ctx, tk, pBld := setupParent(t)
						pBld.Proto.Status = pb.Status_SUCCESS
						assert.Loosely(t, datastore.Put(ctx, pBld), should.BeNil)
						assert.Loosely(t, datastore.Put(ctx, pBld), should.BeNil)
						ctx = metadata.NewIncomingContext(ctx, metadata.Pairs(bb.BuildbucketTokenHeader, tk))
						ps, err := validateParents(ctx, nil, nil)
						assert.Loosely(t, err, should.ErrLike("1 has ended, cannot add child to it"))
						assert.Loosely(t, ps, should.BeNil)
					})

					t.Run("OK", func(t *testing.T) {
						ctx, tk, pBld := setupParent(t)
						pBld.Proto.Status = pb.Status_STARTED
						assert.Loosely(t, datastore.Put(ctx, pBld), should.BeNil)
						ctx = metadata.NewIncomingContext(ctx, metadata.Pairs(bb.BuildbucketTokenHeader, tk))
						pMap, err := validateParents(ctx, nil, nil)
						assert.Loosely(t, err, should.BeNil)
						assert.Loosely(t, pMap.fromToken.bld.Proto.Id, should.Equal(1))
					})

					t.Run("both token and id are provided", func(t *testing.T) {
						ctx, tk, _ := setupParent(t)
						ctx = metadata.NewIncomingContext(ctx, metadata.Pairs(bb.BuildbucketTokenHeader, tk))
						_, err := validateParents(ctx, []int64{1}, nil)
						assert.Loosely(t, err, should.ErrLike("parent buildbucket token and parent_build_id are mutually exclusive"))
					})
				})

				t.Run("use parent_build_id", func(t *testing.T) {
					t.Run("no permission to set parent_build_id", func(t *testing.T) {
						ctx, _, pBld := setupParent(t)
						req := &pb.ScheduleBuildRequest{
							Dimensions: []*pb.RequestedDimension{
								{
									Key:   "key",
									Value: "value",
								},
							},
							TemplateBuildId:  1,
							CanOutliveParent: pb.Trinary_NO,
							ParentBuildId:    1,
						}
						op := &scheduleBuildOp{
							Reqs: []*pb.ScheduleBuildRequest{req},
							Parents: &parentsMap{
								fromRequests: map[int64]*parent{
									1: {bld: pBld},
								},
							},
						}
						_, _, err := validateScheduleBuild(ctx, op, req, false)
						assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
					})

					t.Run("missing build entities", func(t *testing.T) {
						ctx, _, _ := setupParent(t)
						assert.Loosely(t, datastore.Put(ctx, &model.Build{
							Proto: &pb.Build{
								Id: 333,
								Builder: &pb.BuilderID{
									Project: "project",
									Bucket:  "bucket",
									Builder: "builder",
								},
								Status: pb.Status_STARTED,
							},
						}), should.BeNil)
						ctx = auth.WithState(ctx, &authtest.FakeState{
							Identity: userID,
							FakeDB: authtest.NewFakeDB(
								authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
								authtest.MockPermission(userID, "project:bucket", bbperms.BuildsIncludeChild),
							),
						})
						pMap, err := validateParents(ctx, []int64{333, 444}, nil)
						assert.Loosely(t, err, should.BeNil)
						assert.Loosely(t, pMap.fromRequests[333].err, grpccode.ShouldBe(codes.NotFound))
						assert.Loosely(t, pMap.fromRequests[444].err, grpccode.ShouldBe(codes.NotFound))
					})

					t.Run("OK", func(t *testing.T) {
						ctx, _, _ := setupParent(t)
						ctx = auth.WithState(ctx, &authtest.FakeState{
							Identity: userID,
							FakeDB: authtest.NewFakeDB(
								authtest.MockPermission(userID, "project:bucket", bbperms.BuildsGet),
								authtest.MockPermission(userID, "project:bucket", bbperms.BuildsIncludeChild),
							),
						})
						pMap, err := validateParents(ctx, []int64{1}, nil)
						assert.Loosely(t, err, should.BeNil)
						assert.Loosely(t, pMap.fromRequests[1].bld.Proto.Id, should.Equal(1))
					})
				})
			})

			t.Run("ok", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					Dimensions: []*pb.RequestedDimension{
						{
							Key:   "key",
							Value: "value",
						},
					},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.BeNil)
			})

			t.Run("empty value & non-value", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					Dimensions: []*pb.RequestedDimension{
						{
							Key:   "req_key",
							Value: "value",
						},
						{
							Key: "req_key",
						},
					},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.ErrLike(`dimensions: contain both empty and non-empty value for the same key - "req_key"`))
			})
		})

		t.Run("exe", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					Exe:             &pb.Executable{},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.BeNil)
			})

			t.Run("package", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					Exe: &pb.Executable{
						CipdPackage: "package",
					},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.ErrLike("cipd_package must not be specified"))
			})

			t.Run("version", func(t *testing.T) {
				t.Run("invalid", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{
						Exe: &pb.Executable{
							CipdVersion: "invalid!",
						},
						TemplateBuildId: 1,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.ErrLike("cipd_version"))
				})

				t.Run("valid", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{
						Exe: &pb.Executable{
							CipdVersion: "valid",
						},
						TemplateBuildId: 1,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.BeNil)
				})
			})
		})

		t.Run("gerrit changes", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					GerritChanges:   []*pb.GerritChange{},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.BeNil)
			})

			t.Run("unspecified", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					GerritChanges: []*pb.GerritChange{
						{},
					},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.ErrLike("gerrit_changes"))
			})

			t.Run("change", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					GerritChanges: []*pb.GerritChange{
						{
							Host:     "host",
							Patchset: 1,
							Project:  "project",
						},
					},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.ErrLike("change must be specified"))
			})

			t.Run("host", func(t *testing.T) {
				t.Run("not specified", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{
						GerritChanges: []*pb.GerritChange{
							{
								Change:   1,
								Patchset: 1,
								Project:  "project",
							},
						},
						TemplateBuildId: 1,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.ErrLike("host must be specified"))
				})
				t.Run("invalid", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{
						GerritChanges: []*pb.GerritChange{
							{
								Change:   1,
								Host:     "https://somehost", // host should not include the protocol.
								Patchset: 1,
								Project:  "project",
							},
						},
						TemplateBuildId: 1,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.ErrLike("host does not match pattern"))
				})
				t.Run("too long", func(t *testing.T) {
					ctx := setup()
					req := &pb.ScheduleBuildRequest{
						GerritChanges: []*pb.GerritChange{
							{
								Change:   1,
								Host:     strings.Repeat("h", 256),
								Patchset: 1,
								Project:  "project",
							},
						},
						TemplateBuildId: 1,
					}
					err := validateSchedule(ctx, req, nil, nil)
					assert.Loosely(t, err, should.ErrLike("host must not exceed 255 characters"))
				})
			})

			t.Run("patchset", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					GerritChanges: []*pb.GerritChange{
						{
							Change:  1,
							Host:    "host",
							Project: "project",
						},
					},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.ErrLike("patchset must be specified"))
			})

			t.Run("project", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					GerritChanges: []*pb.GerritChange{
						{
							Change:   1,
							Host:     "host",
							Patchset: 1,
						},
					},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.ErrLike("project must be specified"))
			})

			t.Run("ok", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					GerritChanges: []*pb.GerritChange{
						{
							Change:   1,
							Host:     "host",
							Patchset: 1,
							Project:  "project",
						},
					},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.BeNil)
			})
		})

		t.Run("gitiles commit", func(t *testing.T) {
			ctx := setup()
			req := &pb.ScheduleBuildRequest{
				GitilesCommit: &pb.GitilesCommit{
					Host: "example.com",
				},
				TemplateBuildId: 1,
			}
			err := validateSchedule(ctx, req, nil, nil)
			assert.Loosely(t, err, should.ErrLike("gitiles_commit"))
		})

		t.Run("notify", func(t *testing.T) {
			setupNotify := func(t *testing.T) context.Context {
				t.Helper()
				ctx := setup()
				ctx, psserver, psclient, err := clients.SetupTestPubsub(ctx, "project")
				assert.Loosely(t, err, should.BeNil)
				t.Cleanup(func() {
					psclient.Close()
					psserver.Close()
				})
				tpc, err := psclient.CreateTopic(ctx, "topic")
				tpc.IAM()
				assert.Loosely(t, err, should.BeNil)
				return cachingtest.WithGlobalCache(ctx, map[string]caching.BlobCache{
					"has_perm_on_pubsub_callback_topic": cachingtest.NewBlobCache(),
				})
			}

			t.Run("empty", func(t *testing.T) {
				ctx := setupNotify(t)
				req := &pb.ScheduleBuildRequest{
					Notify:          &pb.NotificationConfig{},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.ErrLike("notify"))
			})

			t.Run("pubsub topic", func(t *testing.T) {
				ctx := setupNotify(t)
				req := &pb.ScheduleBuildRequest{
					Notify: &pb.NotificationConfig{
						UserData: []byte("user data"),
					},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.ErrLike("pubsub_topic"))
			})

			t.Run("user data", func(t *testing.T) {
				ctx := setupNotify(t)
				req := &pb.ScheduleBuildRequest{
					Notify: &pb.NotificationConfig{
						PubsubTopic: "projects/project/topics/topic",
						UserData:    make([]byte, 4097),
					},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.ErrLike("user_data"))
			})

			t.Run("ok - pubsub topic perm cached", func(t *testing.T) {
				ctx := setupNotify(t)
				cache := caching.GlobalCache(ctx, "has_perm_on_pubsub_callback_topic")
				err := cache.Set(ctx, "projects/project/topics/topic", []byte{1}, 10*time.Hour)
				assert.Loosely(t, err, should.BeNil)
				req := &pb.ScheduleBuildRequest{
					Notify: &pb.NotificationConfig{
						PubsubTopic: "projects/project/topics/topic",
						UserData:    []byte("user data"),
					},
					TemplateBuildId: 1,
				}
				err = validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.BeNil)
			})

			t.Run("ok - pubsub topic perm not cached", func(t *testing.T) {
				ctx := setupNotify(t)
				req := &pb.ScheduleBuildRequest{
					Notify: &pb.NotificationConfig{
						PubsubTopic: "projects/project/topics/topic",
						UserData:    []byte("user data"),
					},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				// "cloud.google.com/go/pubsub/pstest" lib doesn't expose a way to mock
				// IAM policy check. Therefore, only check if our `validateSchedule`
				// tries to call `topic.IAM().TestPermissions()` and get the expected
				// `Unimplemented` err msg.
				assert.Loosely(t, err, should.ErrLike("Unimplemented desc = unknown service google.iam.v1.IAMPolicy"))
				// The bad result should not be cached.
				cache := caching.GlobalCache(ctx, "has_perm_on_pubsub_callback_topic")
				_, err = cache.Get(ctx, "projects/project/topics/topic")
				assert.Loosely(t, err, should.ErrLike(caching.ErrCacheMiss))
			})
		})

		t.Run("priority", func(t *testing.T) {
			t.Run("negative", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					Priority:        -1,
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.ErrLike("priority must be in"))
			})

			t.Run("excessive", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					Priority:        256,
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.ErrLike("priority must be in"))
			})
		})

		t.Run("properties", func(t *testing.T) {
			t.Run("prohibited", func(t *testing.T) {
				cases := []struct {
					name    string
					props   map[string]any
					wantErr string
				}{
					{
						name:    "buildbucket",
						props:   map[string]any{"buildbucket": ""},
						wantErr: `properties: "buildbucket" must not be specified`,
					},
					{
						name:    "$recipe_engine/step",
						props:   map[string]any{"$recipe_engine/step": map[string]any{"prefix_path": []any{"foo"}}},
						wantErr: `properties: "$recipe_engine/step" must not be specified`,
					},
				}
				for _, tc := range cases {
					t.Run(tc.name, func(t *testing.T) {
						ctx := setup()
						props, err := structpb.NewStruct(tc.props)
						assert.NoErr(t, err)
						req := &pb.ScheduleBuildRequest{
							Properties:      props,
							TemplateBuildId: 1,
						}
						err = validateSchedule(ctx, req, nil, nil)
						assert.ErrIsLike(t, err, tc.wantErr)
					})
				}
			})

			t.Run("ok", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					Properties: &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"key": {
								Kind: &structpb.Value_StringValue{},
							},
						},
					},
					TemplateBuildId: 1,
				}
				err := validateSchedule(ctx, req, nil, nil)
				assert.Loosely(t, err, should.BeNil)
			})
		})

		t.Run("tags", func(t *testing.T) {
			ctx := setup()
			req := &pb.ScheduleBuildRequest{
				Tags: []*pb.StringPair{
					{
						Key: "key:value",
					},
				},
				TemplateBuildId: 1,
			}
			err := validateSchedule(ctx, req, nil, nil)
			assert.Loosely(t, err, should.ErrLike("tags"))
		})

		t.Run("experiments", func(t *testing.T) {
			t.Run("ok", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
					Experiments: map[string]bool{
						bb.ExperimentBBAgent:    true,
						"cool.experiment_thing": true,
					},
				}
				assert.Loosely(t, validateSchedule(ctx, req, stringset.NewFromSlice(bb.ExperimentBBAgent), nil), should.BeNil)
			})

			t.Run("bad name", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
					Experiments: map[string]bool{
						"bad name": true,
					},
				}
				assert.Loosely(t, validateSchedule(ctx, req, nil, nil), should.ErrLike("does not match"))
			})

			t.Run("bad reserved", func(t *testing.T) {
				ctx := setup()
				req := &pb.ScheduleBuildRequest{
					TemplateBuildId: 1,
					Experiments: map[string]bool{
						"luci.use_ralms": true,
					},
				}
				assert.Loosely(t, validateSchedule(ctx, req, nil, nil), should.ErrLike("unknown experiment has reserved prefix"))
			})
		})
	})

	t.Run("setInfraAgent", func(t *testing.T) {
		t.Run("bbagent+userpackages", func(t *testing.T) {
			b := &pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				Canary: true,
				Exe: &pb.Executable{
					CipdPackage: "exe",
					CipdVersion: "exe-version",
				},
				Infra: &pb.BuildInfra{
					Buildbucket: &pb.BuildInfra_Buildbucket{
						Hostname: "app.appspot.com",
					},
				},
				Input: &pb.Build_Input{
					Experiments: []string{"omit", "include"},
				},
			}
			cfg := &pb.SettingsCfg{
				Swarming: &pb.SwarmingSettings{
					BbagentPackage: &pb.SwarmingSettings_Package{
						PackageName:   "infra/tools/luci/bbagent/${platform}",
						Version:       "version",
						VersionCanary: "canary-version",
					},
					UserPackages: []*pb.SwarmingSettings_Package{
						{
							PackageName:   "include",
							Version:       "version",
							VersionCanary: "canary-version",
						},
						{
							Builders: &pb.BuilderPredicate{
								RegexExclude: []string{
									".*",
								},
							},
							PackageName:   "exclude",
							Version:       "version",
							VersionCanary: "canary-version",
						},
						{
							Builders: &pb.BuilderPredicate{
								Regex: []string{
									".*",
								},
							},
							PackageName:   "subdir",
							Subdir:        "subdir",
							Version:       "version",
							VersionCanary: "canary-version",
						},
						{
							PackageName:         "include_experiment",
							Version:             "version",
							IncludeOnExperiment: []string{"include"},
						},
						{
							PackageName:         "not_include_experiment",
							Version:             "version",
							IncludeOnExperiment: []string{"not_include"},
						},
						{
							PackageName:      "omit_experiment",
							Version:          "version",
							OmitOnExperiment: []string{"omit"},
						},
					},
				},
				Cipd: &pb.CipdSettings{
					Server: "cipd server",
					Source: &pb.CipdSettings_Source{
						PackageName:   "the/offical/cipd/package/${platform}",
						Version:       "1",
						VersionCanary: "1canary",
					},
				},
			}
			err := setInfraAgent(b, cfg)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, b.Infra.Buildbucket.Agent, should.Resemble(&pb.BuildInfra_Buildbucket_Agent{
				Source: &pb.BuildInfra_Buildbucket_Agent_Source{
					DataType: &pb.BuildInfra_Buildbucket_Agent_Source_Cipd{
						Cipd: &pb.BuildInfra_Buildbucket_Agent_Source_CIPD{
							Package: "infra/tools/luci/bbagent/${platform}",
							Version: "canary-version",
							Server:  "cipd server",
						},
					},
				},
				Input: &pb.BuildInfra_Buildbucket_Agent_Input{
					CipdSource: map[string]*pb.InputDataRef{
						"cipd": {
							DataType: &pb.InputDataRef_Cipd{
								Cipd: &pb.InputDataRef_CIPD{
									Server: "cipd server",
									Specs: []*pb.InputDataRef_CIPD_PkgSpec{
										{
											Package: "the/offical/cipd/package/${platform}",
											Version: "1canary",
										},
									},
								},
							},
							OnPath: []string{"cipd", "cipd/bin"},
						},
					},
					Data: map[string]*pb.InputDataRef{
						"cipd_bin_packages": {
							DataType: &pb.InputDataRef_Cipd{
								Cipd: &pb.InputDataRef_CIPD{
									Server: "cipd server",
									Specs: []*pb.InputDataRef_CIPD_PkgSpec{
										{Package: "include", Version: "canary-version"},
										{Package: "include_experiment", Version: "version"},
									},
								},
							},
							OnPath: []string{"cipd_bin_packages", "cipd_bin_packages/bin"},
						},
						"cipd_bin_packages/subdir": {
							DataType: &pb.InputDataRef_Cipd{
								Cipd: &pb.InputDataRef_CIPD{
									Server: "cipd server",
									Specs: []*pb.InputDataRef_CIPD_PkgSpec{
										{Package: "subdir", Version: "canary-version"},
									},
								},
							},
							OnPath: []string{"cipd_bin_packages/subdir", "cipd_bin_packages/subdir/bin"},
						},
						"kitchen-checkout": {
							DataType: &pb.InputDataRef_Cipd{
								Cipd: &pb.InputDataRef_CIPD{
									Server: "cipd server",
									Specs: []*pb.InputDataRef_CIPD_PkgSpec{
										{Package: "exe", Version: "exe-version"},
									},
								},
							},
						},
					},
				},
				Purposes: map[string]pb.BuildInfra_Buildbucket_Agent_Purpose{
					"kitchen-checkout": pb.BuildInfra_Buildbucket_Agent_PURPOSE_EXE_PAYLOAD,
				},
				CipdClientCache: &pb.CacheEntry{
					Name: "cipd_client_c3bb9331ecf2d9dfe25df9012569bcc1278974c87ea33a56b2f4aa2761078578",
					Path: "cipd_client",
				},
				CipdPackagesCache: &pb.CacheEntry{
					Name: "cipd_cache_e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
					Path: "cipd_cache",
				},
			}))
		})

		t.Run("bad bbagent cfg", func(t *testing.T) {
			b := &pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				Exe: &pb.Executable{
					CipdPackage: "exe",
					CipdVersion: "exe-version",
				},
				Infra: &pb.BuildInfra{
					Buildbucket: &pb.BuildInfra_Buildbucket{
						Hostname: "app.appspot.com",
					},
				},
			}
			cfg := &pb.SettingsCfg{
				Swarming: &pb.SwarmingSettings{
					BbagentPackage: &pb.SwarmingSettings_Package{
						PackageName: "infra/tools/luci/bbagent/${bad}",
						Version:     "bbagent-version",
					},
				},
				Cipd: &pb.CipdSettings{
					Server: "cipd server",
					Source: &pb.CipdSettings_Source{
						PackageName: "the/offical/cipd/package/${platform}",
						Version:     "1",
					},
				},
			}
			err := setInfraAgent(b, cfg)
			assert.Loosely(t, err, should.ErrLike("bad settings: bbagent package name must end with '/${platform}'"))
			assert.Loosely(t, b.Infra.Buildbucket.Agent.Source, should.BeNil)
		})

		t.Run("empty settings", func(t *testing.T) {
			b := &pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				Infra: &pb.BuildInfra{
					Buildbucket: &pb.BuildInfra_Buildbucket{
						Hostname: "app.appspot.com",
					},
				},
			}
			err := setInfraAgent(b, &pb.SettingsCfg{})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, b.Infra.Buildbucket.Agent.Source, should.BeNil)
			assert.Loosely(t, b.Infra.Buildbucket.Agent.Input.Data, should.BeEmpty)
		})

		t.Run("bbagent alternative", func(t *testing.T) {
			setupBuild := func() *pb.Build {
				return &pb.Build{
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "builder",
					},
					Canary: true,
					Infra: &pb.BuildInfra{
						Buildbucket: &pb.BuildInfra_Buildbucket{
							Hostname: "app.appspot.com",
						},
					},
					Input: &pb.Build_Input{
						Experiments: []string{"omit", "include"},
					},
				}
			}

			t.Run("cannot decide bbagent", func(t *testing.T) {
				b := setupBuild()
				cfg := &pb.SettingsCfg{
					Swarming: &pb.SwarmingSettings{
						BbagentPackage: &pb.SwarmingSettings_Package{
							PackageName:   "infra/tools/luci/bbagent/${platform}",
							Version:       "version",
							VersionCanary: "canary-version",
						},
						AlternativeAgentPackages: []*pb.SwarmingSettings_Package{
							{
								PackageName:         "bbagent_alternative/${platform}",
								Version:             "version",
								IncludeOnExperiment: []string{"include"},
							},
							{
								PackageName:         "bbagent_alternative_2/${platform}",
								Version:             "version",
								IncludeOnExperiment: []string{"include"},
							},
						},
					},
					Cipd: &pb.CipdSettings{
						Server: "cipd server",
					},
				}
				err := setInfraAgent(b, cfg)
				assert.Loosely(t, err, should.ErrLike("cannot decide buildbucket agent source"))
			})
			t.Run("pass", func(t *testing.T) {
				b := setupBuild()
				cfg := &pb.SettingsCfg{
					Swarming: &pb.SwarmingSettings{
						BbagentPackage: &pb.SwarmingSettings_Package{
							PackageName:   "infra/tools/luci/bbagent/${platform}",
							Version:       "version",
							VersionCanary: "canary-version",
						},
						AlternativeAgentPackages: []*pb.SwarmingSettings_Package{
							{
								PackageName:         "bbagent_alternative/${platform}",
								Version:             "version",
								IncludeOnExperiment: []string{"include"},
							},
						},
					},
					Cipd: &pb.CipdSettings{
						Server: "cipd server",
						Source: &pb.CipdSettings_Source{
							PackageName: "the/offical/cipd/package/${platform}",
							Version:     "1",
						},
					},
				}
				err := setInfraAgent(b, cfg)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, b.Infra.Buildbucket.Agent, should.Resemble(&pb.BuildInfra_Buildbucket_Agent{
					Source: &pb.BuildInfra_Buildbucket_Agent_Source{
						DataType: &pb.BuildInfra_Buildbucket_Agent_Source_Cipd{
							Cipd: &pb.BuildInfra_Buildbucket_Agent_Source_CIPD{
								Package: "bbagent_alternative/${platform}",
								Version: "version",
								Server:  "cipd server",
							},
						},
					},
					Input: &pb.BuildInfra_Buildbucket_Agent_Input{
						CipdSource: map[string]*pb.InputDataRef{
							"cipd": {
								DataType: &pb.InputDataRef_Cipd{
									Cipd: &pb.InputDataRef_CIPD{
										Server: "cipd server",
										Specs: []*pb.InputDataRef_CIPD_PkgSpec{
											{
												Package: "the/offical/cipd/package/${platform}",
												Version: "1",
											},
										},
									},
								},
								OnPath: []string{"cipd", "cipd/bin"},
							},
						},
					},
					Purposes: map[string]pb.BuildInfra_Buildbucket_Agent_Purpose{
						"kitchen-checkout": pb.BuildInfra_Buildbucket_Agent_PURPOSE_EXE_PAYLOAD,
					},
					CipdClientCache: &pb.CacheEntry{
						Name: "cipd_client_6b86b273ff34fce19d6b804eff5a3f5747ada4eaa22f1d49c01e52ddb7875b4b",
						Path: "cipd_client",
					},
				}))
			})
		})

		t.Run("bbagent_utilility_packages", func(t *testing.T) {
			b := &pb.Build{
				Builder: &pb.BuilderID{
					Project: "project",
					Bucket:  "bucket",
					Builder: "builder",
				},
				Canary: true,
				Infra: &pb.BuildInfra{
					Buildbucket: &pb.BuildInfra_Buildbucket{
						Hostname: "app.appspot.com",
					},
				},
				Input: &pb.Build_Input{
					Experiments: []string{"omit", "include"},
				},
			}
			cfg := &pb.SettingsCfg{
				Swarming: &pb.SwarmingSettings{
					BbagentPackage: &pb.SwarmingSettings_Package{
						PackageName:   "infra/tools/luci/bbagent/${platform}",
						Version:       "version",
						VersionCanary: "canary-version",
					},
					BbagentUtilityPackages: []*pb.SwarmingSettings_Package{
						{
							PackageName:   "include",
							Version:       "version",
							VersionCanary: "canary-version",
						},
						{
							Builders: &pb.BuilderPredicate{
								RegexExclude: []string{
									".*",
								},
							},
							PackageName:   "exclude",
							Version:       "version",
							VersionCanary: "canary-version",
						},
						{
							Builders: &pb.BuilderPredicate{
								Regex: []string{
									".*",
								},
							},
							PackageName:   "subdir",
							Subdir:        "subdir",
							Version:       "version",
							VersionCanary: "canary-version",
						},
						{
							PackageName:         "include_experiment",
							Version:             "version",
							IncludeOnExperiment: []string{"include"},
						},
						{
							PackageName:         "not_include_experiment",
							Version:             "version",
							IncludeOnExperiment: []string{"not_include"},
						},
						{
							PackageName:      "omit_experiment",
							Version:          "version",
							OmitOnExperiment: []string{"omit"},
						},
					},
				},
				Cipd: &pb.CipdSettings{
					Server: "cipd server",
					Source: &pb.CipdSettings_Source{
						PackageName: "the/offical/cipd/package/${platform}",
						Version:     "1",
					},
				},
			}
			err := setInfraAgent(b, cfg)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, b.Infra.Buildbucket.Agent, should.Resemble(&pb.BuildInfra_Buildbucket_Agent{
				Source: &pb.BuildInfra_Buildbucket_Agent_Source{
					DataType: &pb.BuildInfra_Buildbucket_Agent_Source_Cipd{
						Cipd: &pb.BuildInfra_Buildbucket_Agent_Source_CIPD{
							Package: "infra/tools/luci/bbagent/${platform}",
							Version: "canary-version",
							Server:  "cipd server",
						},
					},
				},
				Input: &pb.BuildInfra_Buildbucket_Agent_Input{
					CipdSource: map[string]*pb.InputDataRef{
						"cipd": {
							DataType: &pb.InputDataRef_Cipd{
								Cipd: &pb.InputDataRef_CIPD{
									Server: "cipd server",
									Specs: []*pb.InputDataRef_CIPD_PkgSpec{
										{
											Package: "the/offical/cipd/package/${platform}",
											Version: "1",
										},
									},
								},
							},
							OnPath: []string{"cipd", "cipd/bin"},
						},
					},
					Data: map[string]*pb.InputDataRef{
						"bbagent_utility_packages": {
							DataType: &pb.InputDataRef_Cipd{
								Cipd: &pb.InputDataRef_CIPD{
									Server: "cipd server",
									Specs: []*pb.InputDataRef_CIPD_PkgSpec{
										{Package: "include", Version: "canary-version"},
										{Package: "include_experiment", Version: "version"},
									},
								},
							},
							OnPath: []string{"bbagent_utility_packages", "bbagent_utility_packages/bin"},
						},
						"bbagent_utility_packages/subdir": {
							DataType: &pb.InputDataRef_Cipd{
								Cipd: &pb.InputDataRef_CIPD{
									Server: "cipd server",
									Specs: []*pb.InputDataRef_CIPD_PkgSpec{
										{Package: "subdir", Version: "canary-version"},
									},
								},
							},
							OnPath: []string{"bbagent_utility_packages/subdir", "bbagent_utility_packages/subdir/bin"},
						},
					},
				},
				Purposes: map[string]pb.BuildInfra_Buildbucket_Agent_Purpose{
					"kitchen-checkout":                pb.BuildInfra_Buildbucket_Agent_PURPOSE_EXE_PAYLOAD,
					"bbagent_utility_packages":        pb.BuildInfra_Buildbucket_Agent_PURPOSE_BBAGENT_UTILITY,
					"bbagent_utility_packages/subdir": pb.BuildInfra_Buildbucket_Agent_PURPOSE_BBAGENT_UTILITY,
				},
				CipdClientCache: &pb.CacheEntry{
					Name: "cipd_client_6b86b273ff34fce19d6b804eff5a3f5747ada4eaa22f1d49c01e52ddb7875b4b",
					Path: "cipd_client",
				},
				CipdPackagesCache: &pb.CacheEntry{
					Name: "cipd_cache_e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
					Path: "cipd_cache",
				},
			}))
		})
	})
}

func sortTasksByClassName(tasks tqtesting.TaskList) {
	sort.Slice(tasks, func(i, j int) bool {
		return tasks[i].Class < tasks[j].Class
	})
}
