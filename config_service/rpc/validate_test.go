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

package rpc

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"testing"

	"github.com/golang/mock/gomock"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/gcloud/gs"
	cfgcommonpb "go.chromium.org/luci/common/proto/config"
	"go.chromium.org/luci/common/testing/registry"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/config"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"

	"go.chromium.org/luci/config_service/internal/clients"
	"go.chromium.org/luci/config_service/internal/common"
	"go.chromium.org/luci/config_service/internal/model"
	"go.chromium.org/luci/config_service/internal/validation"
	configpb "go.chromium.org/luci/config_service/proto"
	"go.chromium.org/luci/config_service/testutil"
)

func init() {
	registry.RegisterCmpOption(cmp.AllowUnexported(validationFile{}))
	registry.RegisterCmpOption(cmpopts.IgnoreUnexported(sync.Mutex{}))
}

type mockValidator struct {
	examineResult  *validation.ExamineResult
	examineErr     error
	validateResult *cfgcommonpb.ValidationResult
	validateErr    error

	recordedExamineFiles  []validation.File
	recordedValidateFiles []validation.File
}

func (mv *mockValidator) Examine(ctx context.Context, cs config.Set, files []validation.File) (*validation.ExamineResult, error) {
	mv.recordedExamineFiles = files
	if mv.examineErr != nil {
		return nil, mv.examineErr
	}
	return mv.examineResult, nil
}

func (mv *mockValidator) Validate(ctx context.Context, cs config.Set, files []validation.File) (*cfgcommonpb.ValidationResult, error) {
	mv.recordedValidateFiles = files
	if mv.validateErr != nil {
		return nil, mv.validateErr
	}
	return mv.validateResult, nil
}

func TestValidate(t *testing.T) {
	t.Parallel()

	requester := identity.Identity(fmt.Sprintf("%s:requester@example.com", identity.User))
	cs := config.MustProjectSet("example-project")
	const filePath = "sub/foo.cfg"
	fileSHA256 := fmt.Sprintf("%x", sha256.Sum256([]byte("some content")))
	userHash := fmt.Sprintf("%x", sha256.Sum256([]byte(requester)))

	type fixture struct {
		ctx             context.Context
		fakeAuthDB      *authtest.FakeDB
		mv              *mockValidator
		c               *Configs
		validateRequest *configpb.ValidateConfigsRequest
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()
		ctx := testutil.SetupContext()
		fakeAuthDB := authtest.NewFakeDB()
		testutil.InjectSelfConfigs(ctx, t, map[string]proto.Message{
			common.ACLRegistryFilePath: &cfgcommonpb.AclCfg{
				ProjectAccessGroup:     "access-group",
				ProjectValidationGroup: "validate-group",
			},
		})
		fakeAuthDB.AddMocks(
			authtest.MockMembership(requester, "access-group"),
			authtest.MockMembership(requester, "validate-group"),
		)
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: requester,
			FakeDB:   fakeAuthDB,
		})

		mv := &mockValidator{}
		c := &Configs{
			Validator:          mv,
			GSValidationBucket: "test-bucket",
		}
		assert.Loosely(t, datastore.Put(ctx, &model.ConfigSet{ID: cs}), should.BeNil)
		validateRequest := &configpb.ValidateConfigsRequest{
			ConfigSet: string(cs),
			FileHashes: []*configpb.ValidateConfigsRequest_FileHash{
				{Path: filePath, Sha256: fileSHA256},
			},
		}
		return &fixture{
			ctx:             ctx,
			fakeAuthDB:      fakeAuthDB,
			mv:              mv,
			c:               c,
			validateRequest: validateRequest,
		}
	}

	t.Run("Invalid input", func(t *testing.T) {
		t.Run("Empty config set", func(t *testing.T) {
			f := setup(t)
			req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
			req.ConfigSet = ""
			res, err := f.c.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("config set is required"))
		})
		t.Run("Invalid config set", func(t *testing.T) {
			f := setup(t)
			req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
			req.ConfigSet = "bad bad"
			res, err := f.c.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("invalid config set"))
		})
		t.Run("Empty file hashes", func(t *testing.T) {
			f := setup(t)
			req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
			req.FileHashes = nil
			res, err := f.c.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("must provide non-empty file_hashes"))
		})
		t.Run("Empty path", func(t *testing.T) {
			f := setup(t)
			req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
			req.FileHashes[0].Path = ""
			res, err := f.c.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("file_hash[0]: path is empty"))
		})
		t.Run("Absolute path", func(t *testing.T) {
			f := setup(t)
			req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
			req.FileHashes[0].Path = "/home/foo.cfg"
			res, err := f.c.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("must not be absolute"))
		})
		for _, invalidSeg := range []string{".", ".."} {
			t.Run(fmt.Sprintf("Path contain %q", invalidSeg), func(t *testing.T) {
				f := setup(t)
				req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
				req.FileHashes[0].Path = fmt.Sprintf("sub/%s/a.cfg", invalidSeg)
				res, err := f.c.ValidateConfigs(f.ctx, req)
				assert.Loosely(t, res, should.BeNil)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
				assert.Loosely(t, err, should.ErrLike("must not contain '.' or '..' components"))
			})
		}

		t.Run("Empty hash", func(t *testing.T) {
			f := setup(t)
			req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
			req.FileHashes[0].Sha256 = ""
			res, err := f.c.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("file_hash[0]: sha256 is empty"))
		})
		t.Run("Invalid hash", func(t *testing.T) {
			f := setup(t)
			req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
			req.FileHashes[0].Sha256 = "x.y.z"
			res, err := f.c.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("invalid sha256 hash"))
		})
		t.Run("Duplicate path", func(t *testing.T) {
			f := setup(t)
			req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
			req.FileHashes = append(req.FileHashes, &configpb.ValidateConfigsRequest_FileHash{
				Path:   filePath,
				Sha256: fileSHA256,
			})
			res, err := f.c.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("duplicate path"))
		})
		t.Run("Duplicate path checked before checkFileHash", func(t *testing.T) {
			f := setup(t)
			req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
			req.FileHashes = append(req.FileHashes, &configpb.ValidateConfigsRequest_FileHash{
				Path: filePath,
			})
			res, err := f.c.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("duplicate path"))
		})
		t.Run("Oversized config set", func(t *testing.T) {
			f := setup(t)
			req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
			req.ConfigSet = "projects/" + strings.Repeat("a", 5000)
			res, err := f.c.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.ErrIsLike(t, err, "invalid config set")
			assert.That(t, len(err.Error()), should.BeLessThan(500))
		})
		t.Run("Oversized path", func(t *testing.T) {
			f := setup(t)
			req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
			req.FileHashes[0].Path = strings.Repeat("a", maxConfigPathLen+1)
			res, err := f.c.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.ErrIsLike(t, err, "too long (1025 bytes, max 1024)")
			assert.That(t, len(err.Error()), should.BeLessThan(maxConfigPathLen))
		})
		t.Run("Oversized hash", func(t *testing.T) {
			f := setup(t)
			req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
			req.FileHashes[0].Sha256 = strings.Repeat("a", 5000)
			res, err := f.c.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.ErrIsLike(t, err, "invalid sha256 hash")
			assert.That(t, len(err.Error()), should.BeLessThan(500))
		})
		t.Run("Oversized duplicate path", func(t *testing.T) {
			f := setup(t)
			longPath := strings.Repeat("a", maxConfigPathLen)
			req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
			req.FileHashes = []*configpb.ValidateConfigsRequest_FileHash{
				{Path: longPath, Sha256: fileSHA256},
				{Path: longPath, Sha256: fileSHA256},
			}
			res, err := f.c.ValidateConfigs(f.ctx, req)
			assert.Loosely(t, res, should.BeNil)
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.ErrIsLike(t, err, "duplicate path")
			assert.That(t, len(err.Error()), should.BeLessThan(maxConfigPathLen))
		})
	})

	t.Run("ACL Check", func(t *testing.T) {
		t.Run("Disallow anonymous", func(t *testing.T) {
			f := setup(t)
			ctx := auth.WithState(f.ctx, &authtest.FakeState{
				Identity: identity.AnonymousIdentity,
				FakeDB:   f.fakeAuthDB,
			})
			res, err := f.c.ValidateConfigs(ctx, f.validateRequest)
			assert.Loosely(t, res, should.BeNil)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.Loosely(t, err, should.ErrLike("user must be authenticated to validate config"))
		})

		t.Run("Permission Denied", func(t *testing.T) {
			f := setup(t)
			ctx := auth.WithState(f.ctx, &authtest.FakeState{
				Identity: identity.Identity(fmt.Sprintf("%s:another-requester@example.com", identity.User)),
				FakeDB:   f.fakeAuthDB,
			})
			res, err := f.c.ValidateConfigs(ctx, f.validateRequest)
			assert.Loosely(t, res, should.BeNil)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.Loosely(t, err, should.ErrLike("\"user:another-requester@example.com\" does not have permission to validate config set"))
		})
	})

	t.Run("Unknown config Set", func(t *testing.T) {
		f := setup(t)
		assert.Loosely(t, datastore.Delete(f.ctx, &model.ConfigSet{ID: cs}), should.BeNil)
		res, err := f.c.ValidateConfigs(f.ctx, f.validateRequest)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match(&cfgcommonpb.ValidationResult{
			Messages: []*cfgcommonpb.ValidationResult_Message{
				{
					Path:     ".",
					Severity: cfgcommonpb.ValidationResult_WARNING,
					Text:     "The config set is not registered, skipping validation",
				},
			},
		}))
	})

	t.Run("Successful validation", func(t *testing.T) {
		f := setup(t)
		vr := &cfgcommonpb.ValidationResult{
			Messages: []*cfgcommonpb.ValidationResult_Message{
				{
					Path:     filePath,
					Severity: cfgcommonpb.ValidationResult_ERROR,
					Text:     "something is wrong",
				},
			},
		}
		f.mv.examineResult = &validation.ExamineResult{} //passed
		assert.Loosely(t, f.mv.examineResult.Passed(), should.BeTrue)
		f.mv.validateResult = vr
		req := proto.Clone(f.validateRequest).(*configpb.ValidateConfigsRequest)
		req.FileHashes[0].Sha256 = strings.ToUpper(fileSHA256)
		res, err := f.c.ValidateConfigs(f.ctx, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match(vr))
		expectedValidationFiles := []validation.File{
			&validationFile{
				path:   filePath,
				bucket: "test-bucket",
				object: path.Join("validation", "users", userHash, "configs", "sha256", fileSHA256),
			},
		}
		assert.Loosely(t, f.mv.recordedExamineFiles, should.Match(expectedValidationFiles))
		assert.Loosely(t, f.mv.recordedValidateFiles, should.Match(expectedValidationFiles))
	})
	t.Run("Validate error", func(t *testing.T) {
		f := setup(t)
		f.mv.examineResult = &validation.ExamineResult{} //passed
		f.mv.validateErr = errors.New("something went wrong. Transient but confidential!!!")
		res, err := f.c.ValidateConfigs(f.ctx, f.validateRequest)
		assert.Loosely(t, err, grpccode.ShouldBe(codes.Internal))
		assert.Loosely(t, err, should.ErrLike("failed to validate the configs"))
		assert.Loosely(t, res, should.BeNil)
	})

	t.Run("Doesn't pass examination", func(t *testing.T) {
		t.Run("Require uploading file", func(t *testing.T) {
			f := setup(t)
			vf := &validationFile{
				path:   filePath,
				bucket: "test-bucket",
				object: path.Join("validation", "users", userHash, "configs", "sha256", fileSHA256),
			}
			f.mv.examineResult = &validation.ExamineResult{
				MissingFiles: []struct {
					File      validation.File
					SignedURL string
				}{
					{
						File:      vf,
						SignedURL: "http://example.com/signed-url",
					},
				},
			}
			f.mv.validateErr = errors.New("unreachable")
			res, err := f.c.ValidateConfigs(f.ctx, f.validateRequest)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, res, should.BeNil)
			st, ok := status.FromError(err)
			assert.Loosely(t, ok, should.BeTrue, truth.Explain("err must be a grpc error status"))
			assert.Loosely(t, st.Code(), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, st.Message(), should.Equal("invalid validate config request. See status detail for fix instruction."))
			assert.Loosely(t, st.Details(), should.HaveLength(1))
			assert.Loosely(t, st.Details()[0], should.Match(&configpb.BadValidationRequestFixInfo{
				UploadFiles: []*configpb.BadValidationRequestFixInfo_UploadFile{
					{
						Path:          vf.GetPath(),
						SignedUrl:     "http://example.com/signed-url",
						MaxConfigSize: common.ConfigMaxSize,
					},
				},
			}))
			assert.Loosely(t, f.mv.recordedExamineFiles, should.Match([]validation.File{vf}))
		})
		t.Run("Unvalidatable file", func(t *testing.T) {
			f := setup(t)
			vf := &validationFile{
				path:   filePath,
				bucket: "test-bucket",
				object: path.Join("validation", "users", userHash, "configs", "sha256", fileSHA256),
			}
			f.mv.examineResult = &validation.ExamineResult{
				UnvalidatableFiles: []validation.File{vf},
			}
			f.mv.validateErr = errors.New("unreachable")
			res, err := f.c.ValidateConfigs(f.ctx, f.validateRequest)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, res, should.BeNil)
			st, ok := status.FromError(err)
			assert.Loosely(t, ok, should.BeTrue, truth.Explain("err must be a grpc error status"))
			assert.Loosely(t, st.Code(), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, st.Message(), should.Equal("invalid validate config request. See status detail for fix instruction."))
			assert.Loosely(t, st.Details(), should.HaveLength(1))
			assert.Loosely(t, st.Details()[0], should.Match(&configpb.BadValidationRequestFixInfo{
				UnvalidatableFiles: []string{vf.GetPath()},
			}))
			assert.Loosely(t, f.mv.recordedExamineFiles, should.Match([]validation.File{vf}))
		})
	})
}

func TestValidationFile(t *testing.T) {
	t.Parallel()

	t.Run("existing object", func(t *testing.T) {
		t.Parallel()
		ctx := testutil.SetupContext()
		ctl := gomock.NewController(t)
		mockGsClient := clients.NewMockGsClient(ctl)
		ctx = clients.WithGsClient(ctx, mockGsClient)

		vf := &validationFile{
			path:   "sub/foo.cfg",
			bucket: "test-bucket",
			object: "validation/users/abc/configs/sha256/deadbeef",
		}
		assert.That(t, vf.GetPath(), should.Equal("sub/foo.cfg"))
		assert.That(t, vf.GetGSPath(), should.Equal(gs.MakePath("test-bucket", "validation/users/abc/configs/sha256/deadbeef")))

		udh := clients.NewMockUserDataHandle(ctl)
		mockGsClient.EXPECT().UserDataHandle(gomock.Any(), "test-bucket", "validation/users/abc/configs/sha256/deadbeef").Return(udh, nil).Times(1)
		udh.EXPECT().Exists().Return(true)
		udh.EXPECT().GetURL(gomock.Any()).Return("https://example.com/get", nil)
		udh.EXPECT().Read(gomock.Any()).Return([]byte("raw content"), nil)

		putURL, err := vf.PutURL(ctx)
		assert.NoErr(t, err)
		assert.That(t, putURL, should.Equal(""))

		getURL, err := vf.GetURL(ctx)
		assert.NoErr(t, err)
		assert.That(t, getURL, should.Equal("https://example.com/get"))

		raw, err := vf.GetRawContent(ctx)
		assert.NoErr(t, err)
		assert.That(t, raw, should.Match([]byte("raw content")))
	})

	t.Run("missing object", func(t *testing.T) {
		t.Parallel()
		ctx := testutil.SetupContext()
		ctl := gomock.NewController(t)
		mockGsClient := clients.NewMockGsClient(ctl)
		ctx = clients.WithGsClient(ctx, mockGsClient)

		vf := &validationFile{
			path:   "sub/foo.cfg",
			bucket: "test-bucket",
			object: "validation/users/abc/configs/sha256/deadbeef",
		}

		udh := clients.NewMockUserDataHandle(ctl)
		mockGsClient.EXPECT().UserDataHandle(gomock.Any(), "test-bucket", "validation/users/abc/configs/sha256/deadbeef").Return(udh, nil).Times(1)
		udh.EXPECT().Exists().Return(false)
		udh.EXPECT().PutURL(gomock.Any()).Return("https://example.com/put", nil)

		putURL, err := vf.PutURL(ctx)
		assert.NoErr(t, err)
		assert.That(t, putURL, should.Equal("https://example.com/put"))
	})

	t.Run("UserDataHandle error", func(t *testing.T) {
		t.Parallel()
		ctx := testutil.SetupContext()
		ctl := gomock.NewController(t)
		mockGsClient := clients.NewMockGsClient(ctl)
		ctx = clients.WithGsClient(ctx, mockGsClient)

		vf := &validationFile{
			path:   "sub/foo.cfg",
			bucket: "test-bucket",
			object: "validation/users/abc/configs/sha256/deadbeef",
		}

		mockGsClient.EXPECT().UserDataHandle(gomock.Any(), "test-bucket", "validation/users/abc/configs/sha256/deadbeef").Return(nil, errors.New("handle error"))

		_, err := vf.PutURL(ctx)
		assert.ErrIsLike(t, err, "handle error")
	})
}
