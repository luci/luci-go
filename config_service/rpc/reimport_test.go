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
	"errors"
	"testing"
	"time"

	"google.golang.org/genproto/protobuf/field_mask"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/clock"
	cfgcommonpb "go.chromium.org/luci/common/proto/config"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/config"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/auth/realms"

	"go.chromium.org/luci/config_service/internal/acl"
	"go.chromium.org/luci/config_service/internal/common"
	"go.chromium.org/luci/config_service/internal/model"
	pb "go.chromium.org/luci/config_service/proto"
	"go.chromium.org/luci/config_service/testutil"
)

type fakeImporter struct {
	calledWith []config.Set
	fn         func(ctx context.Context, cfgSet config.Set) error
}

func (f *fakeImporter) ImportConfigSet(ctx context.Context, cfgSet config.Set) error {
	f.calledWith = append(f.calledWith, cfgSet)
	if f.fn != nil {
		return f.fn(ctx, cfgSet)
	}
	return nil
}

func TestReimportConfigSet(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *Configs, *fakeImporter, time.Time) {
		t.Helper()
		ctx := testutil.SetupContext()
		imp := &fakeImporter{}
		srv := &Configs{Importer: imp}

		userID := identity.Identity("user:user@example.com")
		fakeAuthDB := authtest.NewFakeDB()
		testutil.InjectSelfConfigs(ctx, t, map[string]proto.Message{
			common.ACLRegistryFilePath: &cfgcommonpb.AclCfg{
				ProjectAccessGroup:   "project-access-group",
				ProjectReimportGroup: "project-reimport-group",
				ServiceAccessGroup:   "service-access-group",
				ServiceReimportGroup: "service-reimport-group",
			},
		})
		fakeAuthDB.AddMocks(
			authtest.MockMembership(userID, "project-access-group"),
			authtest.MockMembership(userID, "project-reimport-group"),
			authtest.MockMembership(userID, "service-access-group"),
			authtest.MockMembership(userID, "service-reimport-group"),
		)
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: userID,
			FakeDB:   fakeAuthDB,
		})

		testutil.InjectConfigSet(ctx, t, config.MustServiceSet("myservice"), map[string]proto.Message{
			"settings.cfg": nil,
		})
		commitTime := clock.Now(ctx)
		assert.NoErr(t, datastore.Put(ctx, &model.ImportAttempt{
			ConfigSet: datastore.MakeKey(ctx, model.ConfigSetKind, "services/myservice"),
			Success:   true,
			Message:   "Imported",
			Revision: model.RevisionInfo{
				ID:             "1",
				CommitTime:     commitTime,
				CommitterEmail: "committer@example.com",
				AuthorEmail:    "author@example.com",
			},
		}))
		return ctx, srv, imp, commitTime
	}

	t.Run("empty config_set", func(t *testing.T) {
		t.Parallel()
		ctx, srv, imp, _ := setup(t)
		res, err := srv.ReimportConfigSet(ctx, &pb.ReimportConfigSetRequest{})
		assert.Loosely(t, res, should.BeNil)
		assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		assert.ErrIsLike(t, err, "config_set is not specified")
		assert.That(t, len(imp.calledWith), should.Equal(0))
	})

	t.Run("invalid config_set", func(t *testing.T) {
		t.Parallel()
		ctx, srv, imp, _ := setup(t)
		res, err := srv.ReimportConfigSet(ctx, &pb.ReimportConfigSetRequest{
			ConfigSet: "badCfgSet",
		})
		assert.Loosely(t, res, should.BeNil)
		assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		assert.ErrIsLike(t, err, `unknown domain "badCfgSet" for config set "badCfgSet"`)
		assert.That(t, len(imp.calledWith), should.Equal(0))
	})

	t.Run("invalid field mask", func(t *testing.T) {
		t.Parallel()
		ctx, srv, imp, _ := setup(t)
		res, err := srv.ReimportConfigSet(ctx, &pb.ReimportConfigSetRequest{
			ConfigSet: "services/myservice",
			Fields: &field_mask.FieldMask{
				Paths: []string{"nonexistent_field"},
			},
		})
		assert.Loosely(t, res, should.BeNil)
		assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		assert.ErrIsLike(t, err, `invalid fields mask: field "nonexistent_field" does not exist in message ConfigSet`)
		assert.That(t, len(imp.calledWith), should.Equal(0))
	})

	t.Run("anonymous caller denied", func(t *testing.T) {
		t.Parallel()
		ctx, srv, imp, _ := setup(t)
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: identity.AnonymousIdentity,
			FakeDB:   authtest.NewFakeDB(),
		})
		res, err := srv.ReimportConfigSet(ctx, &pb.ReimportConfigSetRequest{
			ConfigSet: "services/myservice",
		})
		assert.Loosely(t, res, should.BeNil)
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "user must be authenticated to reimport config")
		assert.That(t, len(imp.calledWith), should.Equal(0))
	})

	t.Run("no reimport permission", func(t *testing.T) {
		t.Parallel()
		ctx, srv, imp, _ := setup(t)
		readerID := identity.Identity("user:reader@example.com")
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: readerID,
			FakeDB: authtest.NewFakeDB(
				authtest.MockMembership(readerID, "service-access-group"),
			),
		})
		res, err := srv.ReimportConfigSet(ctx, &pb.ReimportConfigSetRequest{
			ConfigSet: "services/myservice",
		})
		assert.Loosely(t, res, should.BeNil)
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, `"user:reader@example.com" does not have permission to reimport config set "services/myservice"`)
		assert.That(t, len(imp.calledWith), should.Equal(0))
	})

	t.Run("unauthorized caller gets PermissionDenied for nonexistent config set", func(t *testing.T) {
		t.Parallel()
		ctx, srv, imp, _ := setup(t)
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: identity.Identity("user:random@example.com"),
			FakeDB:   authtest.NewFakeDB(),
		})
		res, err := srv.ReimportConfigSet(ctx, &pb.ReimportConfigSetRequest{
			ConfigSet: "projects/does-not-exist",
		})
		assert.Loosely(t, res, should.BeNil)
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.That(t, len(imp.calledWith), should.Equal(0))
	})

	t.Run("config set not found", func(t *testing.T) {
		t.Parallel()
		ctx, srv, imp, _ := setup(t)
		res, err := srv.ReimportConfigSet(ctx, &pb.ReimportConfigSetRequest{
			ConfigSet: "services/nonexistent",
		})
		assert.Loosely(t, res, should.BeNil)
		assert.That(t, err, grpccode.ShouldBe(codes.NotFound))
		assert.ErrIsLike(t, err, `config set "services/nonexistent" is not found`)
		assert.That(t, len(imp.calledWith), should.Equal(0))
	})

	t.Run("importer error returns Internal", func(t *testing.T) {
		t.Parallel()
		ctx, srv, imp, _ := setup(t)
		imp.fn = func(ctx context.Context, cfgSet config.Set) error {
			return errors.New("gitiles boom")
		}
		res, err := srv.ReimportConfigSet(ctx, &pb.ReimportConfigSetRequest{
			ConfigSet: "services/myservice",
		})
		assert.Loosely(t, res, should.BeNil)
		assert.That(t, err, grpccode.ShouldBe(codes.Internal))
		assert.ErrIsLike(t, err, `error while reimporting config set "services/myservice"`)
		assert.That(t, imp.calledWith, should.Match([]config.Set{"services/myservice"}))
	})

	t.Run("ok service config set with default mask", func(t *testing.T) {
		t.Parallel()
		ctx, srv, imp, commitTime := setup(t)
		imp.fn = func(ctx context.Context, cfgSet config.Set) error {
			cs := &model.ConfigSet{ID: cfgSet}
			assert.NoErr(t, datastore.Get(ctx, cs))
			cs.LatestRevision.ID = "2"
			attempt := &model.ImportAttempt{
				ConfigSet: datastore.KeyForObj(ctx, cs),
				Success:   true,
				Message:   "Imported",
				Revision: model.RevisionInfo{
					ID:             "2",
					CommitTime:     commitTime,
					CommitterEmail: "committer@example.com",
					AuthorEmail:    "author@example.com",
				},
			}
			return datastore.Put(ctx, cs, attempt)
		}

		res, err := srv.ReimportConfigSet(ctx, &pb.ReimportConfigSetRequest{
			ConfigSet: "services/myservice",
		})
		assert.NoErr(t, err)
		assert.That(t, imp.calledWith, should.Match([]config.Set{"services/myservice"}))
		assert.That(t, res, should.Match(&pb.ConfigSet{
			Name: "services/myservice",
			Revision: &pb.ConfigSet_Revision{
				Id:        "2",
				Timestamp: timestamppb.New(commitTime),
			},
			LastImportAttempt: &pb.ConfigSet_Attempt{
				Success: true,
				Message: "Imported",
				Revision: &pb.ConfigSet_Revision{
					Id:             "2",
					CommitterEmail: "committer@example.com",
					AuthorEmail:    "author@example.com",
					Timestamp:      timestamppb.New(commitTime),
				},
			},
		}))
	})

	t.Run("ok project config set via realm permission and validation failure attempt", func(t *testing.T) {
		t.Parallel()
		ctx, srv, imp, commitTime := setup(t)
		testutil.InjectConfigSet(ctx, t, config.MustProjectSet("proj"), map[string]proto.Message{
			"cipd.cfg": nil,
		})
		realmUser := identity.Identity("user:proj-owner@example.com")
		rootRealm := realms.Join("proj", realms.RootRealm)
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: realmUser,
			FakeDB: authtest.NewFakeDB(
				authtest.MockPermission(realmUser, rootRealm, acl.ReadPermission),
				authtest.MockPermission(realmUser, rootRealm, acl.ReimportPermission),
			),
		})
		imp.fn = func(ctx context.Context, cfgSet config.Set) error {
			return datastore.Put(ctx, &model.ImportAttempt{
				ConfigSet: datastore.MakeKey(ctx, model.ConfigSetKind, string(cfgSet)),
				Success:   false,
				Message:   "Invalid config",
				Revision: model.RevisionInfo{
					ID:         "bad-rev",
					CommitTime: commitTime,
				},
				ValidationResult: &cfgcommonpb.ValidationResult{
					Messages: []*cfgcommonpb.ValidationResult_Message{
						{
							Path:     "cipd.cfg",
							Severity: cfgcommonpb.ValidationResult_ERROR,
							Text:     "invalid prefix",
						},
					},
				},
			})
		}

		res, err := srv.ReimportConfigSet(ctx, &pb.ReimportConfigSetRequest{
			ConfigSet: "projects/proj",
		})
		assert.NoErr(t, err)
		assert.That(t, imp.calledWith, should.Match([]config.Set{"projects/proj"}))
		assert.That(t, res, should.Match(&pb.ConfigSet{
			Name: "projects/proj",
			Revision: &pb.ConfigSet_Revision{
				Id:        "1",
				Timestamp: timestamppb.New(commitTime),
			},
			LastImportAttempt: &pb.ConfigSet_Attempt{
				Success: false,
				Message: "Invalid config",
				Revision: &pb.ConfigSet_Revision{
					Id:        "bad-rev",
					Timestamp: timestamppb.New(commitTime),
				},
				ValidationResult: &cfgcommonpb.ValidationResult{
					Messages: []*cfgcommonpb.ValidationResult_Message{
						{
							Path:     "cipd.cfg",
							Severity: cfgcommonpb.ValidationResult_ERROR,
							Text:     "invalid prefix",
						},
					},
				},
			},
		}))
	})

	t.Run("custom field mask", func(t *testing.T) {
		t.Parallel()
		ctx, srv, _, commitTime := setup(t)
		res, err := srv.ReimportConfigSet(ctx, &pb.ReimportConfigSetRequest{
			ConfigSet: "services/myservice",
			Fields: &field_mask.FieldMask{
				Paths: []string{"name", "revision"},
			},
		})
		assert.NoErr(t, err)
		assert.That(t, res, should.Match(&pb.ConfigSet{
			Name: "services/myservice",
			Revision: &pb.ConfigSet_Revision{
				Id:        "1",
				Timestamp: timestamppb.New(commitTime),
			},
		}))
	})
}
