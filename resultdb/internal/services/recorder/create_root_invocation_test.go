// Copyright 2025 The LUCI Authors.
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

package recorder

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"github.com/golang/protobuf/proto"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/prpctest"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/grpc/appstatus"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/caching"
	"go.chromium.org/luci/server/span"
	"go.chromium.org/luci/server/tq"

	"go.chromium.org/luci/resultdb/internal/config"
	"go.chromium.org/luci/resultdb/internal/instructionutil"
	"go.chromium.org/luci/resultdb/internal/invocations"
	"go.chromium.org/luci/resultdb/internal/rootinvocations"
	"go.chromium.org/luci/resultdb/internal/tasks/taskspb"
	"go.chromium.org/luci/resultdb/internal/testutil"
	"go.chromium.org/luci/resultdb/internal/testutil/insert"
	"go.chromium.org/luci/resultdb/internal/workunits"
	"go.chromium.org/luci/resultdb/pbutil"
	pb "go.chromium.org/luci/resultdb/proto/v1"
)

func TestVerifyCreateRootInvocationPermissions(t *testing.T) {
	t.Parallel()

	ftt.Run(`VerifyCreateRootInvocationPermissions`, t, func(t *ftt.Test) {
		basePerms := []authtest.RealmPermission{
			{Realm: "project:realm", Permission: permCreateRootInvocation},
			{Realm: "project:realm", Permission: permCreateWorkUnit},
		}

		authState := &authtest.FakeState{
			Identity:            "user:someone@example.com",
			IdentityPermissions: basePerms,
		}
		ctx := auth.WithState(context.Background(), authState)

		request := &pb.CreateRootInvocationRequest{
			RootInvocationId: "u-inv",
			RootInvocation: &pb.RootInvocation{
				Realm: "project:realm",
			},
		}
		cfg, err := config.NewCompiledServiceConfig(config.CreatePlaceholderServiceConfig(), "revision")
		assert.Loosely(t, err, should.BeNil)

		t.Run("unspecified root invocation", func(t *ftt.Test) {
			request.RootInvocation = nil
			err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
			assert.Loosely(t, appstatus.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("root_invocation: unspecified"))
		})
		t.Run("unspecified realm", func(t *ftt.Test) {
			request.RootInvocation.Realm = ""
			err := verifyCreateRootInvocationPermissions(ctx, &pb.CreateRootInvocationRequest{
				RootInvocationId: "u-inv",
				RootInvocation:   &pb.RootInvocation{},
			}, cfg)
			assert.Loosely(t, appstatus.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("root_invocation: realm: unspecified"))
		})

		t.Run("invalid realm", func(t *ftt.Test) {
			request.RootInvocation.Realm = "invalid:"
			err := verifyCreateRootInvocationPermissions(ctx, &pb.CreateRootInvocationRequest{
				RootInvocationId: "u-inv",
				RootInvocation: &pb.RootInvocation{
					Realm: "invalid:",
				},
			}, cfg)
			assert.Loosely(t, appstatus.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike(`root_invocation: realm: bad global realm name`))
		})

		t.Run("basic creation", func(t *ftt.Test) {
			t.Run("allowed", func(t *ftt.Test) {
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, err, should.BeNil)
			})
			t.Run("create root invocation disallowed", func(t *ftt.Test) {
				authState.IdentityPermissions = removePermission(authState.IdentityPermissions, permCreateRootInvocation)
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, appstatus.Code(err), should.Equal(codes.PermissionDenied))
				assert.Loosely(t, err, should.ErrLike(`caller does not have permission "resultdb.rootInvocations.create"`))
			})
			t.Run("create work unit disallowed", func(t *ftt.Test) {
				authState.IdentityPermissions = removePermission(authState.IdentityPermissions, permCreateWorkUnit)
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, appstatus.Code(err), should.Equal(codes.PermissionDenied))
				assert.Loosely(t, err, should.ErrLike(`caller does not have permission "resultdb.workUnits.create"`))
			})
		})

		t.Run("reserved id", func(t *ftt.Test) {
			request.RootInvocationId = "build-8765432100"

			t.Run("disallowed", func(t *ftt.Test) {
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, appstatus.Code(err), should.Equal(codes.PermissionDenied))
				assert.Loosely(t, err, should.ErrLike(`only root invocations created by trusted systems may have id not starting with "u-"`))
			})

			t.Run("allowed with realm permission", func(t *ftt.Test) {
				authState.IdentityPermissions = append(authState.IdentityPermissions, authtest.RealmPermission{
					Realm: "project:@root", Permission: permCreateRootInvocationWithReservedID,
				})
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, err, should.BeNil)
			})

			t.Run("allowed with trusted group", func(t *ftt.Test) {
				authState.IdentityGroups = []string{trustedCreatorGroup}
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, err, should.BeNil)
			})
		})

		t.Run("producer resource", func(t *ftt.Test) {
			request.RootInvocation.ProducerResource = &pb.ProducerResource{
				System:    "buildbucket",
				DataRealm: "prod",
				Name:      "builds/1",
			}
			t.Run("disallowed", func(t *ftt.Test) {
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, appstatus.Code(err), should.Equal(codes.PermissionDenied))
				assert.Loosely(t, err, should.ErrLike(`only root invocations created by trusted system may set the producer_resource.system field to "buildbucket"`))
			})

			t.Run("allowed with realm permission", func(t *ftt.Test) {
				authState.IdentityPermissions = append(authState.IdentityPermissions, authtest.RealmPermission{
					Realm: "project:@root", Permission: permSetRootInvocationProducerResource,
				})
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, err, should.BeNil)
			})

			t.Run("allowed with trusted group", func(t *ftt.Test) {
				authState.IdentityGroups = []string{trustedCreatorGroup}
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, err, should.BeNil)
			})

			t.Run("allowed with non-validated system", func(t *ftt.Test) {
				request.RootInvocation.ProducerResource.System = "little-known-system"
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, err, should.BeNil)
			})
		})

		t.Run("sources", func(t *ftt.Test) {
			t.Run("nil or empty sources defers to request validation", func(t *ftt.Test) {
				request.RootInvocation.Sources = nil
				assert.Loosely(t, verifyCreateRootInvocationPermissions(ctx, request, cfg), should.BeNil)

				request.RootInvocation.Sources = &pb.Sources{}
				assert.Loosely(t, verifyCreateRootInvocationPermissions(ctx, request, cfg), should.BeNil)
			})

			t.Run("dirty only without base_sources or changelists is allowed for untrusted callers", func(t *ftt.Test) {
				request.RootInvocation.Sources = &pb.Sources{
					IsDirty: true,
				}
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, err, should.BeNil)
			})

			t.Run("base_sources gitiles_commit", func(t *ftt.Test) {
				request.RootInvocation.Sources = &pb.Sources{
					BaseSources: &pb.Sources_GitilesCommit{
						GitilesCommit: &pb.GitilesCommit{
							Host:       "chromium.googlesource.com",
							Project:    "chromium/src",
							Ref:        "refs/heads/main",
							CommitHash: "1234567890abcdef1234567890abcdef12345678",
							Position:   12345,
						},
					},
				}

				t.Run("disallowed for untrusted caller", func(t *ftt.Test) {
					err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
					assert.Loosely(t, appstatus.Code(err), should.Equal(codes.PermissionDenied))
					assert.Loosely(t, err, should.ErrLike(`only root invocations created by trusted systems may set sources.base_sources or sources.changelists; untrusted callers may only set sources.is_dirty = true`))
				})

				t.Run("disallowed for untrusted caller even with is_dirty=true", func(t *ftt.Test) {
					request.RootInvocation.Sources.IsDirty = true
					err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
					assert.Loosely(t, appstatus.Code(err), should.Equal(codes.PermissionDenied))
				})

				t.Run("allowed with trusted group", func(t *ftt.Test) {
					authState.IdentityGroups = []string{trustedCreatorGroup}
					err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
			})

			t.Run("base_sources submitted_android_build", func(t *ftt.Test) {
				request.RootInvocation.Sources = &pb.Sources{
					BaseSources: &pb.Sources_SubmittedAndroidBuild{
						SubmittedAndroidBuild: &pb.SubmittedAndroidBuild{
							DataRealm: "prod",
							Branch:    "git_main",
							BuildId:   12345678,
						},
					},
				}

				t.Run("disallowed for untrusted caller", func(t *ftt.Test) {
					err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
					assert.Loosely(t, appstatus.Code(err), should.Equal(codes.PermissionDenied))
					assert.Loosely(t, err, should.ErrLike(`only root invocations created by trusted systems may set sources.base_sources or sources.changelists; untrusted callers may only set sources.is_dirty = true`))
				})

				t.Run("allowed with trusted group", func(t *ftt.Test) {
					authState.IdentityGroups = []string{trustedCreatorGroup}
					err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
			})

			t.Run("changelists", func(t *ftt.Test) {
				request.RootInvocation.Sources = &pb.Sources{
					IsDirty: true,
					Changelists: []*pb.GerritChange{
						{
							Host:     "chromium-review.googlesource.com",
							Project:  "chromium/src",
							Change:   12345,
							Patchset: 1,
						},
					},
				}

				t.Run("disallowed for untrusted caller", func(t *ftt.Test) {
					err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
					assert.Loosely(t, appstatus.Code(err), should.Equal(codes.PermissionDenied))
					assert.Loosely(t, err, should.ErrLike(`only root invocations created by trusted systems may set sources.base_sources or sources.changelists; untrusted callers may only set sources.is_dirty = true`))
				})

				t.Run("allowed with trusted group", func(t *ftt.Test) {
					authState.IdentityGroups = []string{trustedCreatorGroup}
					err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
			})
		})

		t.Run("baseline", func(t *ftt.Test) {
			request.RootInvocation.BaselineId = "realm:linux-rel"

			t.Run("disallowed", func(t *ftt.Test) {
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, appstatus.Code(err), should.Equal(codes.PermissionDenied))
				assert.Loosely(t, err, should.ErrLike(`caller does not have permission to write to test baseline`))
			})

			t.Run("mismatched realm", func(t *ftt.Test) {
				request.RootInvocation.BaselineId = "try:linux-rel"
				authState.IdentityPermissions = append(authState.IdentityPermissions, authtest.RealmPermission{
					Realm: "project:@project", Permission: permPutBaseline,
				})
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, appstatus.Code(err), should.Equal(codes.PermissionDenied))
				assert.Loosely(t, err, should.ErrLike(`baseline_id "try:linux-rel" does not match invocation realm "project:realm"`))
			})

			t.Run("invalid format", func(t *ftt.Test) {
				request.RootInvocation.BaselineId = "realm/linux-rel"
				authState.IdentityPermissions = append(authState.IdentityPermissions, authtest.RealmPermission{
					Realm: "project:@project", Permission: permPutBaseline,
				})
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, appstatus.Code(err), should.Equal(codes.InvalidArgument))
				assert.Loosely(t, err, should.ErrLike(`baseline_id: does not match`))
			})

			t.Run("allowed", func(t *ftt.Test) {
				authState.IdentityPermissions = append(authState.IdentityPermissions, authtest.RealmPermission{
					Realm: "project:@project", Permission: permPutBaseline,
				})
				err := verifyCreateRootInvocationPermissions(ctx, request, cfg)
				assert.Loosely(t, err, should.BeNil)
			})
		})
	})
}

func TestValidateCreateRootInvocationRequest(t *testing.T) {
	t.Parallel()
	now := testclock.TestRecentTimeUTC
	ftt.Run("ValidateCreateRootInvocationRequest", t, func(t *ftt.Test) {
		// Construct a minimal valid request.
		req := &pb.CreateRootInvocationRequest{
			RootInvocationId: "u-my-root-id",
			RootInvocation: &pb.RootInvocation{
				Realm:                "project:realm",
				StreamingExportState: pb.RootInvocation_WAIT_FOR_METADATA,
				Sources: &pb.Sources{
					IsDirty: true,
				},
				ProducerResource: &pb.ProducerResource{
					System:    "buildbucket",
					DataRealm: "prod",
					Name:      "builds/123",
				},
			},
			RootWorkUnit: &pb.WorkUnit{
				Kind:  "EXAMPLE_INVOCATION",
				State: pb.WorkUnit_PENDING,
			},
			RequestId: "request-id",
		}

		cfg, err := config.NewCompiledServiceConfig(config.CreatePlaceholderServiceConfig(), "revision")
		assert.NoErr(t, err)

		t.Run("valid", func(t *ftt.Test) {
			err := validateCreateRootInvocationRequest(req, cfg)
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run("root_invocation_id", func(t *ftt.Test) {
			t.Run("empty", func(t *ftt.Test) {
				req.RootInvocationId = ""
				err := validateCreateRootInvocationRequest(req, cfg)
				assert.Loosely(t, err, should.ErrLike("root_invocation_id: unspecified"))
			})
			t.Run("reserved", func(t *ftt.Test) {
				req.RootInvocationId = "build-1234567890"
				err := validateCreateRootInvocationRequest(req, cfg)
				assert.Loosely(t, err, should.BeNil)
			})
			t.Run("invalid", func(t *ftt.Test) {
				req.RootInvocationId = "INVALID"
				err := validateCreateRootInvocationRequest(req, cfg)
				assert.Loosely(t, err, should.ErrLike("root_invocation_id: does not match"))
			})
		})

		t.Run("root_invocation", func(t *ftt.Test) {
			t.Run("unspecified", func(t *ftt.Test) {
				req.RootInvocation = nil
				err := validateCreateRootInvocationRequest(req, cfg)
				assert.Loosely(t, err, should.ErrLike("root_invocation: unspecified"))
			})
			t.Run("realm", func(t *ftt.Test) {
				t.Run("unspecified", func(t *ftt.Test) {
					req.RootInvocation.Realm = ""
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_invocation: realm: unspecified"))
				})
				t.Run("invalid", func(t *ftt.Test) {
					req.RootInvocation.Realm = "invalid:"
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_invocation: realm: bad global realm name"))
				})
			})
			t.Run("tags", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootInvocation.Tags = nil
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootInvocation.Tags = pbutil.StringPairs("key", "value")
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid", func(t *ftt.Test) {
					req.RootInvocation.Tags = pbutil.StringPairs("1", "a")
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike(`root_invocation: tags: "1":"a": key: does not match`))
				})
				t.Run("too large", func(t *ftt.Test) {
					tags := make([]*pb.StringPair, 51)
					for i := 0; i < 51; i++ {
						tags[i] = pbutil.StringPair(strings.Repeat("k", 64), strings.Repeat("v", 256))
					}
					req.RootInvocation.Tags = tags
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_invocation: tags: got 16575 bytes; exceeds the maximum size of 16384 bytes"))
				})
			})
			t.Run("producer_resource", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootInvocation.ProducerResource = nil
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_invocation: producer_resource: unspecified"))
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootInvocation.ProducerResource = &pb.ProducerResource{
						System:    "buildbucket",
						DataRealm: "prod",
						Name:      "builds/123",
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid structurally", func(t *ftt.Test) {
					req.RootInvocation.ProducerResource = &pb.ProducerResource{
						System:    "INVALID",
						DataRealm: "prod",
						Name:      "builds/123",
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_invocation: producer_resource: system: does not match pattern"))
				})
				t.Run("invalid with respect to config", func(t *ftt.Test) {
					req.RootInvocation.ProducerResource = &pb.ProducerResource{
						System:    "buildbucket",
						DataRealm: "test",
						Name:      "runs/123",
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike(`root_invocation: producer_resource: name: does not match pattern "^builds/(?P<build_id>[0-9]+)$"`))
				})
			})
			t.Run("definition", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootInvocation.Definition = nil
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootInvocation.Definition = &pb.RootInvocationDefinition{
						System:     "buildbucket",
						Name:       "project/bucket/builder",
						Properties: pbutil.DefinitionProperties("key", "value"),
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid", func(t *ftt.Test) {
					req.RootInvocation.Definition = &pb.RootInvocationDefinition{
						System:     "buildbucket",
						Name:       "project/bucket/builder",
						Properties: nil, // must be at least &pb.RootInvocationDefinition_Properties{}.
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike(`root_invocation: definition: properties: unspecified`))
				})
			})
			t.Run("sources", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootInvocation.Sources = nil
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike(`root_invocation: sources: unspecified`))
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootInvocation.Sources = &pb.Sources{
						BaseSources: &pb.Sources_GitilesCommit{
							GitilesCommit: &pb.GitilesCommit{
								Host:       "host",
								Project:    "project",
								Ref:        "refs/heads/main",
								CommitHash: "0123456789012345678901234567890123456789",
								Position:   5,
							},
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid with respect to baseline validation", func(t *ftt.Test) {
					req.RootInvocation.Sources = &pb.Sources{
						BaseSources: &pb.Sources_GitilesCommit{
							GitilesCommit: &pb.GitilesCommit{},
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_invocation: sources: gitiles_commit: host: unspecified"))
				})
				t.Run("invalid with respect to config", func(t *ftt.Test) {
					req.RootInvocation.Sources = &pb.Sources{
						BaseSources: &pb.Sources_SubmittedAndroidBuild{
							SubmittedAndroidBuild: &pb.SubmittedAndroidBuild{
								DataRealm: "qual-nonexistant",
								Branch:    "git_main",
								BuildId:   12345678,
							},
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike(`root_invocation: sources: submitted_android_build: data_realm: does not match pattern "^(prod|qual-staging)$"`))
				})
			})
			t.Run("primary_build", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootInvocation.PrimaryBuild = nil
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootInvocation.PrimaryBuild = &pb.BuildDescriptor{
						Definition: &pb.BuildDescriptor_AndroidBuild{
							AndroidBuild: &pb.AndroidBuildDescriptor{
								DataRealm:   "prod",
								Branch:      "git_main",
								BuildTarget: "some-target",
								BuildId:     "P1234567890",
							},
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid with respect to baseline validation", func(t *ftt.Test) {
					req.RootInvocation.PrimaryBuild = &pb.BuildDescriptor{
						Definition: &pb.BuildDescriptor_AndroidBuild{
							AndroidBuild: &pb.AndroidBuildDescriptor{
								DataRealm: "prod",
								Branch:    "git_main",
								BuildId:   "P1234567890",
							},
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_invocation: primary_build: android_build: build_target: unspecified"))
				})
				t.Run("invalid with respect to config", func(t *ftt.Test) {
					req.RootInvocation.Sources = &pb.Sources{
						BaseSources: &pb.Sources_SubmittedAndroidBuild{
							SubmittedAndroidBuild: &pb.SubmittedAndroidBuild{
								DataRealm: "qual-nonexistant",
								Branch:    "git_main",
								BuildId:   12345678,
							},
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike(`root_invocation: sources: submitted_android_build: data_realm: does not match pattern "^(prod|qual-staging)$"`))
				})
			})
			t.Run("extra_builds", func(t *ftt.Test) {
				// Must set a primary build before extra builds may be set.
				req.RootInvocation.PrimaryBuild = &pb.BuildDescriptor{
					Definition: &pb.BuildDescriptor_AndroidBuild{
						AndroidBuild: &pb.AndroidBuildDescriptor{
							DataRealm:   "prod",
							Branch:      "git_main",
							BuildTarget: "some-target",
							BuildId:     "P1234567890",
						},
					},
				}
				t.Run("empty", func(t *ftt.Test) {
					req.RootInvocation.ExtraBuilds = nil
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootInvocation.ExtraBuilds = []*pb.BuildDescriptor{
						{
							Definition: &pb.BuildDescriptor_AndroidBuild{
								AndroidBuild: &pb.AndroidBuildDescriptor{
									DataRealm:   "prod",
									Branch:      "git_main",
									BuildTarget: "some-other-target",
									BuildId:     "P987654321",
								},
							},
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid with respect to baseline validation", func(t *ftt.Test) {
					req.RootInvocation.ExtraBuilds = []*pb.BuildDescriptor{
						{
							Definition: &pb.BuildDescriptor_AndroidBuild{
								AndroidBuild: &pb.AndroidBuildDescriptor{
									DataRealm: "prod",
									Branch:    "git_main",
									BuildId:   "P987654321",
								},
							},
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_invocation: extra_builds: [0]: android_build: build_target: unspecified"))
				})
				t.Run("invalid with respect to config", func(t *ftt.Test) {
					req.RootInvocation.ExtraBuilds = []*pb.BuildDescriptor{
						{
							Definition: &pb.BuildDescriptor_AndroidBuild{
								AndroidBuild: &pb.AndroidBuildDescriptor{
									DataRealm:   "qual-nonexists",
									Branch:      "git_main",
									BuildTarget: "some-other-target",
									BuildId:     "P987654321",
								},
							},
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike(`root_invocation: extra_builds[0]: android_build: data_realm: does not match pattern "^(prod|qual-staging)$"`))
				})
			})
			t.Run("properties", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootInvocation.Properties = nil
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootInvocation.Properties = &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"@type": structpb.NewStringValue("foo.bar.com/x/some.package.MyMessage"),
							"key_1": structpb.NewStringValue("value_1"),
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid", func(t *ftt.Test) {
					req.RootInvocation.Properties = &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"key_1": structpb.NewStringValue("value_1"),
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike(`root_invocation: properties: must have a field "@type"`))
				})
				t.Run("too large", func(t *ftt.Test) {
					req.RootInvocation.Properties = &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"@type": structpb.NewStringValue("foo.bar.com/x/some.package.MyMessage"),
							"a":     structpb.NewStringValue(strings.Repeat("a", pbutil.MaxSizeInvocationProperties)),
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_invocation: properties: the size of properties (16448) exceeds the maximum size of 16384 bytes"))
				})
			})
			t.Run("baseline_id", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootInvocation.BaselineId = ""
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid", func(t *ftt.Test) {
					req.RootInvocation.BaselineId = "try/linux-rel"
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_invocation: baseline_id: does not match"))
				})
			})
			t.Run("streaming_export_state", func(t *ftt.Test) {
				t.Run("unspecified", func(t *ftt.Test) {
					req.RootInvocation.StreamingExportState = pb.RootInvocation_STREAMING_EXPORT_STATE_UNSPECIFIED
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_invocation: streaming_export_state: unspecified"))
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootInvocation.StreamingExportState = pb.RootInvocation_WAIT_FOR_METADATA
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid", func(t *ftt.Test) {
					req.RootInvocation.StreamingExportState = pb.RootInvocation_StreamingExportState(10)
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_invocation: streaming_export_state: unknown state 10"))
				})
			})
		})
		t.Run("root_work_unit", func(t *ftt.Test) {
			t.Run("unspecified", func(t *ftt.Test) {
				req.RootWorkUnit = nil
				err := validateCreateRootInvocationRequest(req, cfg)
				assert.Loosely(t, err, should.ErrLike("root_work_unit: unspecified"))
			})
			t.Run("kind", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootWorkUnit.Kind = ""
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_work_unit: kind: unspecified"))
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootWorkUnit.Kind = "ATP_INVOCATION"
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid", func(t *ftt.Test) {
					req.RootWorkUnit.Kind = "invalid_kind"
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_work_unit: kind: must match"))
				})
			})
			t.Run("state", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootWorkUnit.State = pb.WorkUnit_STATE_UNSPECIFIED
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_work_unit: state: unspecified"))
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootWorkUnit.State = pb.WorkUnit_PENDING
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid (mask)", func(t *ftt.Test) {
					req.RootWorkUnit.State = pb.WorkUnit_FINAL_STATE_MASK
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_work_unit: state: FINAL_STATE_MASK is not a valid state"))
				})
				t.Run("invalid (final)", func(t *ftt.Test) {
					req.RootWorkUnit.State = pb.WorkUnit_SUCCEEDED
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_work_unit: state: work unit may not be created in a final state (got SUCCEEDED)"))
				})
				t.Run("invalid (out of range)", func(t *ftt.Test) {
					req.RootWorkUnit.State = pb.WorkUnit_State(999)
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_work_unit: state: unknown state 999"))
				})
			})
			t.Run("summary_markdown", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootWorkUnit.SummaryMarkdown = ""
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootWorkUnit.SummaryMarkdown = "The task failed because of..."
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid", func(t *ftt.Test) {
					req.RootWorkUnit.SummaryMarkdown = "\xFF"
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_work_unit: summary_markdown: not valid UTF-8"))
				})
				t.Run("too long", func(t *ftt.Test) {
					req.RootWorkUnit.SummaryMarkdown = strings.Repeat("a", 4097)
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_work_unit: summary_markdown: must be at most 4096 bytes long (was 4097 bytes)"))
				})
			})
			t.Run("realm", func(t *ftt.Test) {
				// Must not be set.
				req.RootWorkUnit.Realm = "project:realm"
				err := validateCreateRootInvocationRequest(req, cfg)
				assert.Loosely(t, err, should.ErrLike("root_work_unit: realm: must not be set"))
			})
			t.Run("deadline", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					// Empty is valid, the deadline will be defaulted.
					req.RootWorkUnit.Deadline = nil
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid", func(t *ftt.Test) {
					req.RootWorkUnit.Deadline = pbutil.MustTimestampProto(now.Add(-time.Hour))
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_work_unit: deadline: must be at least 10 seconds in the future"))
				})
			})
			t.Run("module_id", func(t *ftt.Test) {
				t.Run("nil", func(t *ftt.Test) {
					// This is valid.
					req.RootWorkUnit.ModuleId = nil
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootWorkUnit.ModuleId = &pb.ModuleIdentifier{
						ModuleName:    "mymodule",
						ModuleScheme:  "gtest", // This is in the service config we use for testing.
						ModuleVariant: pbutil.Variant("k", "v"),
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("structurally invalid", func(t *ftt.Test) {
					// pbutil.ValidateModuleIdentifierForStorage has its own
					// exhaustive tests, verify it is being called.
					req.RootWorkUnit.ModuleId = &pb.ModuleIdentifier{
						ModuleName:        "mymodule",
						ModuleScheme:      "gtest",
						ModuleVariantHash: "aaaaaaaaaaaaaaaa", // Variant hash only is not allowed for storage.
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_work_unit: module_id: module_variant: unspecified"))
				})
				t.Run("invalid with respect to service configuration", func(t *ftt.Test) {
					req.RootWorkUnit.ModuleId = &pb.ModuleIdentifier{
						ModuleName:    "mymodule",
						ModuleScheme:  "cooltest", // This is not defined in the service config.
						ModuleVariant: pbutil.Variant("k", "v"),
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike(`root_work_unit: module_id: module_scheme: scheme "cooltest" is not a known scheme by the ResultDB deployment; see go/resultdb-schemes for instructions how to define a new scheme`))
				})
			})
			t.Run("module_shard_key", func(t *ftt.Test) {
				t.Run("with module ID", func(t *ftt.Test) {
					req.RootWorkUnit.ModuleId = &pb.ModuleIdentifier{
						ModuleName:    "mymodule",
						ModuleScheme:  "gtest", // This is in the service config we use for testing.
						ModuleVariant: pbutil.Variant("k", "v"),
					}
					t.Run("empty", func(t *ftt.Test) {
						req.RootWorkUnit.ModuleShardKey = ""
						err := validateCreateRootInvocationRequest(req, cfg)
						assert.Loosely(t, err, should.BeNil)
					})
					t.Run("valid", func(t *ftt.Test) {
						req.RootWorkUnit.ModuleShardKey = "abcdef01234567890"
						err := validateCreateRootInvocationRequest(req, cfg)
						assert.Loosely(t, err, should.BeNil)
					})
					t.Run("invalid", func(t *ftt.Test) {
						req.RootWorkUnit.ModuleShardKey = "\x00"
						err := validateCreateRootInvocationRequest(req, cfg)
						assert.Loosely(t, err, should.ErrLike(`work_unit: module_shard_key: does not match pattern`))
					})
				})
				t.Run("without module ID", func(t *ftt.Test) {
					t.Run("empty", func(t *ftt.Test) {
						req.RootWorkUnit.ModuleShardKey = ""
						err := validateCreateRootInvocationRequest(req, cfg)
						assert.Loosely(t, err, should.BeNil)
					})
					t.Run("set", func(t *ftt.Test) {
						req.RootWorkUnit.ModuleShardKey = "abcdef"
						err := validateCreateRootInvocationRequest(req, cfg)
						assert.Loosely(t, err, should.ErrLike(`work_unit: module_shard_key: must not be set unless module_id is specified`))
					})
				})
			})
			t.Run("producer_resource", func(t *ftt.Test) {
				// Must not be set.
				req.RootWorkUnit.ProducerResource = &pb.ProducerResource{
					System:    "buildbucket",
					DataRealm: "prod",
					Name:      "builds/123",
				}
				err := validateCreateRootInvocationRequest(req, cfg)
				assert.Loosely(t, err, should.ErrLike("root_work_unit: producer_resource: must not be set; always inherited from root invocation"))
			})
			t.Run("tags", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootWorkUnit.Tags = nil
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootWorkUnit.Tags = pbutil.StringPairs("key", "value")
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid", func(t *ftt.Test) {
					req.RootWorkUnit.Tags = pbutil.StringPairs("1", "a")
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike(`root_work_unit: tags: "1":"a": key: does not match`))
				})
				t.Run("too large", func(t *ftt.Test) {
					tags := make([]*pb.StringPair, 51)
					for i := 0; i < 51; i++ {
						tags[i] = pbutil.StringPair(strings.Repeat("k", 64), strings.Repeat("v", 256))
					}
					req.RootWorkUnit.Tags = tags
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_work_unit: tags: got 16575 bytes; exceeds the maximum size of 16384 bytes"))
				})
			})
			t.Run("properties", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootWorkUnit.Properties = nil
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootWorkUnit.Properties = &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"@type": structpb.NewStringValue("foo.bar.com/x/some.package.MyMessage"),
							"key_1": structpb.NewStringValue("value_1"),
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid", func(t *ftt.Test) {
					req.RootWorkUnit.Properties = &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"key_1": structpb.NewStringValue("value_1"),
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike(`root_work_unit: properties: must have a field "@type"`))
				})
				t.Run("too large", func(t *ftt.Test) {
					req.RootWorkUnit.Properties = &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"@type": structpb.NewStringValue("foo.bar.com/x/some.package.MyMessage"),
							"a":     structpb.NewStringValue(strings.Repeat("a", pbutil.MaxSizeInvocationProperties)),
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_work_unit: properties: the size of properties (16448) exceeds the maximum size of 16384 bytes"))
				})
			})
			t.Run("extended_properties", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootWorkUnit.ExtendedProperties = nil
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid key", func(t *ftt.Test) {
					req.RootWorkUnit.ExtendedProperties = testutil.TestInvocationExtendedProperties()
					req.RootWorkUnit.ExtendedProperties["invalid_key@"] = &structpb.Struct{}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike(`root_work_unit: extended_properties: key "invalid_key@"`))
				})
			})
			t.Run("instructions", func(t *ftt.Test) {
				t.Run("empty", func(t *ftt.Test) {
					req.RootWorkUnit.Instructions = nil
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("valid", func(t *ftt.Test) {
					req.RootWorkUnit.Instructions = &pb.Instructions{
						Instructions: []*pb.Instruction{
							{
								Id:              "step",
								Type:            pb.InstructionType_STEP_INSTRUCTION,
								DescriptiveName: "Step Instruction",
								Name:            "random1",
								TargetedInstructions: []*pb.TargetedInstruction{
									{
										Targets: []pb.InstructionTarget{
											pb.InstructionTarget_LOCAL,
											pb.InstructionTarget_REMOTE,
										},
										Content: "step instruction",
										Dependencies: []*pb.InstructionDependency{
											{
												InvocationId:  "dep_inv_id",
												InstructionId: "dep_ins_id",
											},
										},
									},
								},
							},
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.BeNil)
				})
				t.Run("invalid", func(t *ftt.Test) {
					req.RootWorkUnit.Instructions = &pb.Instructions{
						Instructions: []*pb.Instruction{
							{},
						},
					}
					err := validateCreateRootInvocationRequest(req, cfg)
					assert.Loosely(t, err, should.ErrLike("root_work_unit: instructions: instructions[0]: id: unspecified"))
				})
			})
		})

		t.Run("request_id", func(t *ftt.Test) {
			t.Run("empty", func(t *ftt.Test) {
				req.RequestId = ""
				err := validateCreateRootInvocationRequest(req, cfg)
				assert.Loosely(t, err, should.ErrLike("request_id: unspecified (please provide a per-request UUID to ensure idempotence)"))
			})
			t.Run("invalid", func(t *ftt.Test) {
				req.RequestId = "😃"
				err := validateCreateRootInvocationRequest(req, cfg)
				assert.Loosely(t, err, should.ErrLike("request_id: does not match"))
			})
		})
	})
}

func TestValidateDeadline(t *testing.T) {
	t.Parallel()
	ftt.Run(`ValidateDeadline`, t, func(t *ftt.Test) {
		now := testclock.TestRecentTimeUTC

		t.Run(`deadline in the past`, func(t *ftt.Test) {
			deadline := pbutil.MustTimestampProto(now.Add(-time.Hour))
			err := validateDeadline(deadline, now)
			assert.Loosely(t, err, should.ErrLike(`must be at least 10 seconds in the future`))
		})

		t.Run(`deadline 5s in the future`, func(t *ftt.Test) {
			deadline := pbutil.MustTimestampProto(now.Add(5 * time.Second))
			err := validateDeadline(deadline, now)
			assert.Loosely(t, err, should.ErrLike(`must be at least 10 seconds in the future`))
		})

		t.Run(`deadline too far in the future`, func(t *ftt.Test) {
			deadline := pbutil.MustTimestampProto(now.Add(1e3 * time.Hour))
			err := validateDeadline(deadline, now)
			assert.Loosely(t, err, should.ErrLike(`must be before 169h in the future`))
		})

		t.Run(`valid`, func(t *ftt.Test) {
			deadline := pbutil.MustTimestampProto(now.Add(time.Hour))
			err := validateDeadline(deadline, now)
			assert.Loosely(t, err, should.BeNil)
		})
	})
}

func TestCreateRootInvocation(t *testing.T) {
	ftt.Run(`TestCreateRootInvocation`, t, func(t *ftt.Test) {
		ctx := testutil.SpannerTestContext(t)
		ctx = caching.WithEmptyProcessCache(ctx) // For config in-process cache.
		ctx = memory.Use(ctx)                    // For config datastore cache.
		ctx, sched := tq.TestingContext(ctx, nil)
		err := config.SetServiceConfigForTesting(ctx, config.CreatePlaceholderServiceConfig())
		assert.NoErr(t, err)

		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity:       "user:someone@example.com",
			IdentityGroups: []string{trustedCreatorGroup},
			IdentityPermissions: []authtest.RealmPermission{
				{Realm: "testproject:testrealm", Permission: permCreateRootInvocation},
				{Realm: "testproject:testrealm", Permission: permCreateWorkUnit},
				{Realm: "testproject:@root", Permission: permCreateRootInvocationWithReservedID},
				{Realm: "testproject:@project", Permission: permPutBaseline},
				{Realm: "testproject:@root", Permission: permSetRootInvocationProducerResource},
			},
		})

		// set test clock
		start := testclock.TestRecentTimeUTC
		ctx, _ = testclock.UseTime(ctx, start)

		// Setup a full HTTP server in order to retrieve response headers.
		server := &prpctest.Server{}
		pb.RegisterRecorderServer(server, newTestRecorderServer())
		server.Start(ctx)
		defer server.Close()
		client, err := server.NewClient()
		assert.Loosely(t, err, should.BeNil)
		recorder := pb.NewRecorderPRPCClient(client)

		req := &pb.CreateRootInvocationRequest{
			RootInvocationId: "root-inv-id",
			RootInvocation: &pb.RootInvocation{
				Realm:                "testproject:testrealm",
				StreamingExportState: pb.RootInvocation_METADATA_FINAL,
				Sources: &pb.Sources{
					BaseSources: &pb.Sources_GitilesCommit{
						GitilesCommit: &pb.GitilesCommit{
							Host:       "chromium.googlesource.com",
							Project:    "chromium/src",
							Ref:        "refs/heads/main",
							CommitHash: "1234567890abcdef1234567890abcdef12345678",
							Position:   12345,
						},
					},
				},
				ProducerResource: &pb.ProducerResource{
					System:    "buildbucket",
					DataRealm: "prod",
					Name:      "builds/123",
				},
			},
			RootWorkUnit: &pb.WorkUnit{
				Kind:  "EXAMPLE_INVOCATION",
				State: pb.WorkUnit_RUNNING,
			},
			RequestId: "request-id",
		}

		t.Run("invalid request", func(t *ftt.Test) {
			// Request validation exhaustively tested in test cases for validateCreateRootInvocationRequest.
			// These tests only exist to ensure that method is called.

			t.Run("empty request", func(t *ftt.Test) {
				_, err := recorder.CreateRootInvocation(ctx, &pb.CreateRootInvocationRequest{})
				assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
				assert.That(t, err, should.ErrLike("root_invocation: unspecified"))
			})

			t.Run("invalid root invocation id", func(t *ftt.Test) {
				req.RootInvocationId = "invalid id"

				_, err := recorder.CreateRootInvocation(ctx, req)
				assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
				assert.That(t, err, should.ErrLike("root_invocation_id: does not match"))
			})

			t.Run("missing realm", func(t *ftt.Test) {
				req.RootInvocation.Realm = ""

				_, err := recorder.CreateRootInvocation(ctx, req)
				assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
				assert.That(t, err, should.ErrLike("realm: unspecified"))
			})

			t.Run("root work unit invalid", func(t *ftt.Test) {
				req.RootWorkUnit.Realm = "secretproject:testrealm"

				_, err := recorder.CreateRootInvocation(ctx, req)
				assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
				assert.That(t, err, should.ErrLike("root_work_unit: realm: must not be set; always inherited from root invocation"))
			})
		})

		// Request authorisation exhaustively tested in test cases for verifyCreateRootInvocationPermissions.
		// This test case only exists to verify that method is called.
		t.Run("permission denied for create", func(t *ftt.Test) {
			req.RootInvocation.Realm = "secretproject:testrealm"

			_, err := recorder.CreateRootInvocation(ctx, req)
			assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.That(t, err, should.ErrLike("caller does not have permission \"resultdb.rootInvocations.create\" in realm \"secretproject:testrealm\""))
		})
		t.Run("already exists with different request id", func(t *ftt.Test) {
			testData := rootinvocations.NewBuilder("u-already-exists").Build()
			testutil.MustApply(ctx, t, insert.RootInvocationOnly(testData)...)
			req.RootInvocationId = "u-already-exists"

			_, err := recorder.CreateRootInvocation(ctx, req)
			assert.That(t, err, grpccode.ShouldBe(codes.AlreadyExists))
			assert.That(t, err, should.ErrLike("rootInvocations/u-already-exists already exists"))
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})

		t.Run("create is idempotent", func(t *ftt.Test) {
			res1, err := recorder.CreateRootInvocation(ctx, req)
			assert.Loosely(t, err, should.BeNil)

			// Send the exact same request again.
			res2, err := recorder.CreateRootInvocation(ctx, req)
			assert.Loosely(t, err, should.BeNil)
			assert.That(t, res2, should.Match(res1))

			// Creation notification task should only be enqueued once.
			assert.That(t, sched.Tasks().Payloads(), should.Match([]protoreflect.ProtoMessage{
				&taskspb.PublishRootInvocationCreatedTask{
					RootInvocationId: "root-inv-id",
				},
			}))
		})

		t.Run("end to end success", func(t *ftt.Test) {
			// Set all fields helps optimise test coverage.
			invProperties := &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"@type": structpb.NewStringValue("foo.bar.com/x/some.package.MyMessage"),
					"key":   structpb.NewStringValue("rootinvocation"),
				},
			}
			wuProperties := &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"@type": structpb.NewStringValue("foo.bar.com/x/some.package.MyMessage"),
					"key":   structpb.NewStringValue("workunit"),
				},
			}
			extendedProperties := map[string]*structpb.Struct{
				"mykey": {
					Fields: map[string]*structpb.Value{
						"@type":       structpb.NewStringValue("foo.bar.com/x/some.package.MyMessage"),
						"child_key_1": structpb.NewStringValue("child_value_1"),
					},
				},
			}
			instructions := testutil.TestInstructions()
			workUnitTags := pbutil.StringPairs("wu_key", "wu_value")
			invTags := pbutil.StringPairs("tag_key", "tag_value")
			definition := &pb.RootInvocationDefinition{
				System:     "buildbucket",
				Name:       "project/bucket/builder",
				Properties: pbutil.DefinitionProperties("def_key", "def_value"),
			}
			sources := &pb.Sources{
				BaseSources: &pb.Sources_GitilesCommit{
					GitilesCommit: &pb.GitilesCommit{
						Host:       "chromium.googlesource.com",
						Project:    "chromium/src",
						Ref:        "refs/heads/main",
						CommitHash: "1234567890abcdef1234567890abcdef12345678",
						Position:   12345,
					},
				},
			}
			primaryBuild := &pb.BuildDescriptor{
				Definition: &pb.BuildDescriptor_AndroidBuild{
					AndroidBuild: &pb.AndroidBuildDescriptor{
						DataRealm:   "prod",
						Branch:      "git_main",
						BuildTarget: "some-target",
						BuildId:     "P1234567890",
					},
				},
			}
			extraBuilds := []*pb.BuildDescriptor{
				{
					Definition: &pb.BuildDescriptor_AndroidBuild{
						AndroidBuild: &pb.AndroidBuildDescriptor{
							DataRealm:   "prod",
							Branch:      "git_main",
							BuildTarget: "some-other-target",
							BuildId:     "P987654321",
						},
					},
				},
				{
					Definition: &pb.BuildDescriptor_AndroidBuild{
						AndroidBuild: &pb.AndroidBuildDescriptor{
							DataRealm:   "prod",
							Branch:      "git_main",
							BuildTarget: "another-other-target",
							BuildId:     "1234567890",
						},
					},
				},
			}

			req := &pb.CreateRootInvocationRequest{
				RootInvocationId: "u-e2e-success",
				RequestId:        "e2e-request",
				RootInvocation: &pb.RootInvocation{
					Realm: "testproject:testrealm",
					ProducerResource: &pb.ProducerResource{
						System:    "buildbucket",
						DataRealm: "prod",
						Name:      "builds/1",
					},
					Definition:           definition,
					Sources:              sources,
					PrimaryBuild:         primaryBuild,
					ExtraBuilds:          extraBuilds,
					Tags:                 invTags,
					Properties:           invProperties,
					BaselineId:           "testrealm:test-builder",
					StreamingExportState: pb.RootInvocation_METADATA_FINAL,
				},
				RootWorkUnit: &pb.WorkUnit{
					Kind:            "EXAMPLE_INVOCATION",
					State:           pb.WorkUnit_RUNNING,
					SummaryMarkdown: "Running FooBar...",
					ModuleId: &pb.ModuleIdentifier{
						ModuleName:    "mymodule",
						ModuleScheme:  "gtest",
						ModuleVariant: pbutil.Variant("k", "v"),
					},
					ModuleShardKey: "shard_key",
					Tags:           workUnitTags,
					Properties:     wuProperties,
					InheritedProperties: &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"inherited_key": structpb.NewStringValue("inherited_value"),
						},
					},
					ExtendedProperties: extendedProperties,
					Instructions:       instructions,
				},
			}

			// Expected Response.
			expectedInv := proto.Clone(req.RootInvocation).(*pb.RootInvocation)
			proto.Merge(expectedInv, &pb.RootInvocation{ // Merge defaulted and output-only fields.
				Name:             "rootInvocations/u-e2e-success",
				RootInvocationId: "u-e2e-success",
				// Copied from root work unit.
				State:             pb.RootInvocation_RUNNING,
				SummaryMarkdown:   "Running FooBar...",
				FinalizationState: pb.RootInvocation_ACTIVE,

				Creator: "user:someone@example.com",
			})
			pbutil.PopulateDefinitionHashes(expectedInv.Definition)
			// URLs are populated according to service configuration
			expectedInv.ProducerResource.Url = "https://milo-prod/ui/b/1"
			expectedInv.PrimaryBuild.Url = "https://android-build.googleplex.com/build_explorer/build_details/P1234567890/some-target/"
			expectedInv.ExtraBuilds[0].Url = "https://android-build.googleplex.com/build_explorer/build_details/P987654321/some-other-target/"
			expectedInv.ExtraBuilds[1].Url = "https://android-build.googleplex.com/build_explorer/build_details/1234567890/another-other-target/"

			wuID := workunits.ID{
				RootInvocationID: "u-e2e-success",
				WorkUnitID:       "root",
			}
			expectedWU := proto.Clone(req.RootWorkUnit).(*pb.WorkUnit)
			proto.Merge(expectedWU, &pb.WorkUnit{ // Merge defaulted and output-only fields.
				Name:              "rootInvocations/u-e2e-success/workUnits/root",
				Parent:            "rootInvocations/u-e2e-success",
				WorkUnitId:        "root",
				FinalizationState: pb.WorkUnit_ACTIVE,
				Realm:             "testproject:testrealm",
				Creator:           "user:someone@example.com",
				Deadline:          timestamppb.New(start.Add(defaultDeadlineDuration)),
				ProducerResource: &pb.ProducerResource{
					System:    "buildbucket",
					DataRealm: "prod",
					Name:      "builds/1",
					Url:       "https://milo-prod/ui/b/1",
				},
			})
			expectedWU.Instructions = instructionutil.InstructionsWithNames(instructions, wuID.Name())
			pbutil.PopulateModuleIdentifierHashes(expectedWU.ModuleId)

			rootInvocationID := rootinvocations.ID("u-e2e-success")
			expectInvRow := &rootinvocations.RootInvocationRow{
				RootInvocationID:                        rootInvocationID,
				FinalizationState:                       pb.RootInvocation_ACTIVE,
				State:                                   pb.RootInvocation_RUNNING,
				SummaryMarkdown:                         "Running FooBar...",
				Realm:                                   "testproject:testrealm",
				CreatedBy:                               "user:someone@example.com",
				FinalizeStartTime:                       spanner.NullTime{},
				FinalizeTime:                            spanner.NullTime{},
				UninterestingTestVerdictsExpirationTime: spanner.NullTime{Valid: true, Time: start.Add(expectedResultExpiration)},
				CreateRequestID:                         "e2e-request",
				ProducerResource: &pb.ProducerResource{
					System:    "buildbucket",
					DataRealm: "prod",
					Name:      "builds/1",
				},
				Definition:           proto.Clone(definition).(*pb.RootInvocationDefinition),
				Sources:              sources,
				PrimaryBuild:         primaryBuild,
				ExtraBuilds:          extraBuilds,
				Tags:                 invTags,
				Properties:           invProperties,
				BaselineID:           "testrealm:test-builder",
				StreamingExportState: pb.RootInvocation_METADATA_FINAL,
				Submitted:            false,
				FinalizerPending:     false,
				FinalizerSequence:    0,
			}
			pbutil.PopulateDefinitionHashes(expectInvRow.Definition)

			expectWURow := &workunits.WorkUnitRow{
				ID:                wuID,
				ParentWorkUnitID:  spanner.NullString{Valid: false},
				Kind:              "EXAMPLE_INVOCATION",
				State:             pb.WorkUnit_RUNNING,
				FinalizationState: pb.WorkUnit_ACTIVE,
				SummaryMarkdown:   "Running FooBar...",
				Realm:             "testproject:testrealm",
				CreatedBy:         "user:someone@example.com",
				FinalizeStartTime: spanner.NullTime{},
				FinalizeTime:      spanner.NullTime{},
				Deadline:          start.Add(defaultDeadlineDuration),
				CreateRequestID:   "e2e-request",
				ModuleID: &pb.ModuleIdentifier{
					ModuleName:        "mymodule",
					ModuleScheme:      "gtest",
					ModuleVariant:     pbutil.Variant("k", "v"),
					ModuleVariantHash: pbutil.VariantHash(pbutil.Variant("k", "v")),
				},
				ModuleShardKey:          "shard_key",
				ModuleInheritanceStatus: workunits.ModuleInheritanceStatusRoot,
				ProducerResource: &pb.ProducerResource{
					System:    "buildbucket",
					DataRealm: "prod",
					Name:      "builds/1",
				},
				Tags:       pbutil.StringPairs("wu_key", "wu_value"),
				Properties: wuProperties,
				InheritedProperties: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"inherited_key": structpb.NewStringValue("inherited_value"),
					},
				},
				Instructions:       instructionutil.InstructionsWithNames(instructions, wuID.Name()),
				ExtendedProperties: extendedProperties,
			}

			var headers metadata.MD
			res, err := recorder.CreateRootInvocation(ctx, req, grpc.Header(&headers))
			assert.Loosely(t, err, should.BeNil)
			commitTime := res.RootInvocation.CreateTime.AsTime()
			proto.Merge(expectedInv, &pb.RootInvocation{
				CreateTime:  timestamppb.New(commitTime),
				LastUpdated: timestamppb.New(commitTime),
				Etag:        fmt.Sprintf(`W/"%s"`, commitTime.UTC().Format(time.RFC3339Nano)),
			})
			assert.That(t, res.RootInvocation, should.Match(expectedInv))
			proto.Merge(expectedWU, &pb.WorkUnit{
				CreateTime:  timestamppb.New(commitTime),
				LastUpdated: timestamppb.New(commitTime),
				Etag:        fmt.Sprintf(`W/"+f/%s"`, commitTime.UTC().Format(time.RFC3339Nano)),
			})
			assert.That(t, res.RootWorkUnit, should.Match(expectedWU))

			// Check the update token in headers.
			token := headers.Get(pb.UpdateTokenMetadataKey)
			assert.Loosely(t, token, should.HaveLength(1))
			assert.Loosely(t, token[0], should.NotBeEmpty)

			// Check the database.
			ctx, cancel := span.ReadOnlyTransaction(ctx)
			defer cancel()
			row, err := rootinvocations.Read(ctx, rootInvocationID)
			assert.Loosely(t, err, should.BeNil)
			expectInvRow.SecondaryIndexShardID = row.SecondaryIndexShardID
			expectInvRow.TestShardingAlgorithm = row.TestShardingAlgorithm // Accept the value set by the implementation.
			expectInvRow.CreateTime = commitTime
			expectInvRow.LastUpdated = commitTime
			expectInvRow.MetadataFinalizedTime = spanner.NullTime{Valid: true, Time: commitTime}
			assert.That(t, row, should.Match(expectInvRow))

			// Check the test sharding algorithm exists.
			alg, err := rootinvocations.ShardingAlgorithmByID(row.TestShardingAlgorithm)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, alg, should.NotBeNil)

			wuRow, err := workunits.Read(ctx, wuID, workunits.AllFields)
			assert.Loosely(t, err, should.BeNil)
			expectWURow.SecondaryIndexShardID = wuRow.SecondaryIndexShardID
			expectWURow.CreateTime = commitTime
			expectWURow.LastUpdated = commitTime
			assert.That(t, wuRow, should.Match(expectWURow))

			// Check inclusion is added to IncludedInvocations.
			includedIDs, err := invocations.ReadIncluded(ctx, rootInvocationID.LegacyInvocationID())
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, includedIDs, should.HaveLength(1))
			assert.That(t, includedIDs.Has(wuID.LegacyInvocationID()), should.BeTrue)

			// Check that a creation notification task was enqueued.
			assert.That(t, sched.Tasks().Payloads(), should.Match([]protoreflect.ProtoMessage{
				&taskspb.PublishRootInvocationCreatedTask{
					RootInvocationId: "u-e2e-success",
				},
			}))
		})
	})
}
