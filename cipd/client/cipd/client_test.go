// Copyright 2018 The LUCI Authors.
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

package cipd

import (
	"bytes"
	"context"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"go.chromium.org/luci/auth"
	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/system/environ"
	"go.chromium.org/luci/common/testing/registry"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	caspb "go.chromium.org/luci/cipd/api/cipd/v1/caspb"
	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/client/cipd/builder"
	"go.chromium.org/luci/cipd/client/cipd/digests"
	"go.chromium.org/luci/cipd/client/cipd/fs"
	"go.chromium.org/luci/cipd/client/cipd/pkg"
	"go.chromium.org/luci/cipd/client/cipd/platform"
	"go.chromium.org/luci/cipd/client/cipd/reader"
	"go.chromium.org/luci/cipd/client/cipd/template"
	"go.chromium.org/luci/cipd/common"
	"go.chromium.org/luci/cipd/common/cipderr"
)

func init() {
	registry.RegisterCmpOption(cmp.Comparer(func(a, b UnixTime) bool {
		return time.Time(a).Equal(time.Time(b))
	}))
}

////////////////////////////////////////////////////////////////////////////////
// ACL related calls.

func TestFetchACL(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("Works", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "GetInheritedPrefixMetadata",
			in:     &repopb.PrefixRequest{Prefix: "a/b/c"},
			out: &repopb.InheritedPrefixMetadata{
				PerPrefixMetadata: []*repopb.PrefixMetadata{
					{
						Prefix: "a",
						Acls: []*repopb.PrefixMetadata_ACL{
							{Role: repopb.Role_READER, Principals: []string{"group:a"}},
						},
					},
				},
			},
		})

		acl, err := client.FetchACL(ctx, "a/b/c")
		assert.Loosely(t, err, should.BeNil)

		assert.Loosely(t, acl, should.Match([]PackageACL{
			{
				PackagePath: "a",
				Role:        "READER",
				Principals:  []string{"group:a"},
			},
		}))
	})

	t.Run("Bad prefix", func(t *testing.T) {
		client, _, _, _ := mockedCipdClient(t)
		_, err := client.FetchACL(ctx, "a/b////")
		assert.Loosely(t, err, should.ErrLike("invalid package prefix"))
	})

	t.Run("Error response", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "GetInheritedPrefixMetadata",
			in:     &repopb.PrefixRequest{Prefix: "a/b/c"},
			err:    status.Errorf(codes.PermissionDenied, "blah error"),
		})
		_, err := client.FetchACL(ctx, "a/b/c")
		assert.Loosely(t, err, should.ErrLike("blah error"))
	})
}

func TestFetchPermissions(t *testing.T) {
	t.Parallel()

	t.Run("Full diagnose response", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		client, _, repo, _ := mockedCipdClient(t)

		repo.expect(rpcCall{
			method: "GetPermissions",
			in:     &repopb.PrefixRequest{Prefix: "a/b/c"},
			out: &repopb.Permissions{
				OwningLuciProject:       "chromium",
				Realm:                   "chromium:ci",
				LegacyAclsDisabled:      true,
				LegacyAclWritesDisabled: true,
				Grants: map[string]*repopb.Permissions_Grant{
					"cipd.packages.diagnoseACL": {
						Source: &repopb.Permissions_Grant_GlobalGroup{GlobalGroup: "cipd-acl-diagnosers"},
					},
					"cipd.packages.listInstances": {
						Source: &repopb.Permissions_Grant_Realm{Realm: "chromium:ci"},
					},
					"cipd.packages.writeInstance": {
						Source: &repopb.Permissions_Grant_LegacyRole{LegacyRole: true},
					},
				},
			},
		})

		got, err := client.FetchPermissions(ctx, "a/b/c")
		assert.NoErr(t, err)
		assert.That(t, got, should.Match(&PrefixPermissions{
			OwningLUCIProject:       "chromium",
			Realm:                   "chromium:ci",
			LegacyACLsDisabled:      true,
			LegacyACLWritesDisabled: true,
			Grants: map[string]PermissionGrant{
				"cipd.packages.diagnoseACL":   {GlobalGroup: "cipd-acl-diagnosers"},
				"cipd.packages.listInstances": {Realm: "chromium:ci"},
				"cipd.packages.writeInstance": {LegacyRole: true},
			},
		}))
		assert.That(t, got.Has("cipd.packages.diagnoseACL"), should.BeTrue)
		assert.That(t, got.Has("cipd.packages.delete"), should.BeFalse)
	})

	t.Run("Non-diagnose response and root prefix", func(t *testing.T) {
		t.Parallel()
		ctx := t.Context()
		client, _, repo, _ := mockedCipdClient(t)

		repo.expect(rpcCall{
			method: "GetPermissions",
			in:     &repopb.PrefixRequest{Prefix: ""},
			out: &repopb.Permissions{
				Grants: map[string]*repopb.Permissions_Grant{
					"cipd.packages.listInstances": {},
				},
			},
		})

		got, err := client.FetchPermissions(ctx, "")
		assert.NoErr(t, err)
		assert.That(t, got, should.Match(&PrefixPermissions{
			Grants: map[string]PermissionGrant{
				"cipd.packages.listInstances": {},
			},
		}))
		assert.That(t, got.Has("cipd.packages.listInstances"), should.BeTrue)
		assert.That(t, got.Has("cipd.packages.diagnoseACL"), should.BeFalse)
	})

	t.Run("Bad prefix", func(t *testing.T) {
		t.Parallel()
		client, _, _, _ := mockedCipdClient(t)

		_, err := client.FetchPermissions(t.Context(), "a/b////")
		assert.ErrIsLike(t, err, "invalid package prefix")
	})

	t.Run("Error response", func(t *testing.T) {
		t.Parallel()
		client, _, repo, _ := mockedCipdClient(t)

		repo.expect(rpcCall{
			method: "GetPermissions",
			in:     &repopb.PrefixRequest{Prefix: "a/b/c"},
			err:    status.Errorf(codes.Internal, "boom"),
		})

		_, err := client.FetchPermissions(t.Context(), "a/b/c")
		assert.ErrIsLike(t, err, "boom")
		assert.That(t, cipderr.ToCode(err), should.Equal(cipderr.BackendUnavailable))
	})
}

func TestModifyACL(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	someChanges := []PackageACLChange{
		{Action: RevokeRole, Role: "READER", Principal: "group:a"},
	}

	t.Run("Modifies existing", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "GetPrefixMetadata",
			in:     &repopb.PrefixRequest{Prefix: "a"},
			out: &repopb.PrefixMetadata{
				Prefix: "a",
				Acls: []*repopb.PrefixMetadata_ACL{
					{Role: repopb.Role_READER, Principals: []string{"group:a"}},
				},
				Fingerprint: "abc",
			},
		})
		repo.expect(rpcCall{
			method: "UpdatePrefixMetadata",
			in: &repopb.PrefixMetadata{
				Prefix:      "a",
				Fingerprint: "abc",
			},
			out: &repopb.PrefixMetadata{}, // ignored
		})

		assert.Loosely(t, client.ModifyACL(ctx, "a", []PackageACLChange{
			{Action: RevokeRole, Role: "READER", Principal: "group:a"},
		}), should.BeNil)
	})

	t.Run("Creates new", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "GetPrefixMetadata",
			in:     &repopb.PrefixRequest{Prefix: "a"},
			err:    status.Errorf(codes.NotFound, "no metadata"),
		})
		repo.expect(rpcCall{
			method: "UpdatePrefixMetadata",
			in: &repopb.PrefixMetadata{
				Prefix: "a",
				Acls: []*repopb.PrefixMetadata_ACL{
					{Role: repopb.Role_READER, Principals: []string{"group:a"}},
				},
			},
			out: &repopb.PrefixMetadata{}, // ignored
		})

		assert.Loosely(t, client.ModifyACL(ctx, "a", []PackageACLChange{
			{Action: GrantRole, Role: "READER", Principal: "group:a"},
		}), should.BeNil)
	})

	t.Run("Noop update", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "GetPrefixMetadata",
			in:     &repopb.PrefixRequest{Prefix: "a"},
			out: &repopb.PrefixMetadata{
				Prefix: "a",
				Acls: []*repopb.PrefixMetadata_ACL{
					{Role: repopb.Role_READER, Principals: []string{"group:a"}},
				},
				Fingerprint: "abc",
			},
		})

		assert.Loosely(t, client.ModifyACL(ctx, "a", []PackageACLChange{
			{Action: GrantRole, Role: "READER", Principal: "group:a"},
		}), should.BeNil)
	})

	t.Run("Bad prefix", func(t *testing.T) {
		client, _, _, _ := mockedCipdClient(t)
		assert.Loosely(t, client.ModifyACL(ctx, "a/b////", someChanges), should.ErrLike("invalid package prefix"))
	})

	t.Run("Error response", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "GetPrefixMetadata",
			in:     &repopb.PrefixRequest{Prefix: "a/b/c"},
			err:    status.Errorf(codes.PermissionDenied, "blah error"),
		})
		assert.Loosely(t, client.ModifyACL(ctx, "a/b/c", someChanges), should.ErrLike("blah error"))
	})
}

func TestFetchRoles(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("Works", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "GetRolesInPrefix",
			in:     &repopb.PrefixRequest{Prefix: "a/b/c"},
			out: &repopb.RolesInPrefixResponse{
				Roles: []*repopb.RolesInPrefixResponse_RoleInPrefix{
					{Role: repopb.Role_OWNER},
					{Role: repopb.Role_WRITER},
					{Role: repopb.Role_READER},
				},
			},
		})

		roles, err := client.FetchRoles(ctx, "a/b/c")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, roles, should.Match([]string{"OWNER", "WRITER", "READER"}))
	})

	t.Run("Bad prefix", func(t *testing.T) {
		client, _, _, _ := mockedCipdClient(t)
		_, err := client.FetchRoles(ctx, "a/b////")
		assert.Loosely(t, err, should.ErrLike("invalid package prefix"))
	})

	t.Run("Error response", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "GetRolesInPrefix",
			in:     &repopb.PrefixRequest{Prefix: "a/b/c"},
			err:    status.Errorf(codes.PermissionDenied, "blah error"),
		})
		_, err := client.FetchRoles(ctx, "a/b/c")
		assert.Loosely(t, err, should.ErrLike("blah error"))
	})
}

func TestFetchRolesOnBehalfOf(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("Works", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "GetRolesInPrefixOnBehalfOf",
			in: &repopb.PrefixRequestOnBehalfOf{
				PrefixRequest: &repopb.PrefixRequest{Prefix: "a/b/c"},
				Identity:      "anonymous:anonymous",
			},
			out: &repopb.RolesInPrefixResponse{
				Roles: []*repopb.RolesInPrefixResponse_RoleInPrefix{
					{Role: repopb.Role_OWNER},
					{Role: repopb.Role_WRITER},
					{Role: repopb.Role_READER},
				},
			},
		})
		id := identity.Identity("anonymous:anonymous")
		roles, err := client.FetchRolesOnBehalfOf(ctx, "a/b/c", id)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, roles, should.Match([]string{"OWNER", "WRITER", "READER"}))
	})

	t.Run("Bad prefix", func(t *testing.T) {
		client, _, _, _ := mockedCipdClient(t)
		id := identity.Identity("anonymous:anonymous")
		_, err := client.FetchRolesOnBehalfOf(ctx, "a/b////", id)
		assert.Loosely(t, err, should.ErrLike("invalid package prefix"))
	})

	t.Run("Bad id", func(t *testing.T) {
		client, _, _, _ := mockedCipdClient(t)
		id := identity.Identity("chicken")
		_, err := client.FetchRolesOnBehalfOf(ctx, "a/b/c", id)
		assert.Loosely(t, err, should.ErrLike("auth: bad identity string \"chicken\""))
	})

	t.Run("Error response", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "GetRolesInPrefixOnBehalfOf",
			in: &repopb.PrefixRequestOnBehalfOf{
				PrefixRequest: &repopb.PrefixRequest{Prefix: "a/b/c"},
				Identity:      "anonymous:anonymous",
			},
			err: status.Errorf(codes.PermissionDenied, "blah error"),
		})
		id := identity.Identity("anonymous:anonymous")
		_, err := client.FetchRolesOnBehalfOf(ctx, "a/b/c", id)
		assert.Loosely(t, err, should.ErrLike("blah error"))
	})
}

////////////////////////////////////////////////////////////////////////////////
// Instance upload and registration.

func TestRegisterInstance(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *clientImpl, *mockedStorageClient, *mockedRepoClient, *mockedStorage, pkg.Instance) {
		t.Helper()
		ctx, tc := testclock.UseTime(context.Background(), testclock.TestTimeLocal)
		tc.SetTimerCallback(func(d time.Duration, t clock.Timer) {
			if testclock.HasTags(t, "cipd-sleeping") {
				tc.Add(d)
			}
		})

		client, cas, repo, storage := mockedCipdClient(t)
		inst := fakeInstance(t, "pkg/inst")
		return ctx, client, cas, repo, storage, inst
	}

	registerInstanceRPC := func(inst pkg.Instance, s repopb.RegistrationStatus, op *caspb.UploadOperation) rpcCall {
		return rpcCall{
			method: "RegisterInstance",
			in: &repopb.Instance{
				Package:  "pkg/inst",
				Instance: common.InstanceIDToObjectRef(inst.Pin().InstanceID),
			},
			out: &repopb.RegisterInstanceResponse{
				Status: s,
				Instance: &repopb.Instance{
					Package:  "pkg/inst",
					Instance: common.InstanceIDToObjectRef(inst.Pin().InstanceID),
				},
				UploadOp: op,
			},
		}
	}

	finishUploadRPC := func(opID string, out *caspb.UploadOperation) rpcCall {
		return rpcCall{
			method: "FinishUpload",
			in:     &caspb.FinishUploadRequest{UploadOperationId: opID},
			out:    out,
		}
	}

	op := caspb.UploadOperation{
		OperationId: "zzz",
		UploadUrl:   "http://example.com/zzz_op",
	}

	t.Run("Happy path", func(t *testing.T) {
		ctx, client, cas, repo, storage, inst := setup(t)
		repo.expect(registerInstanceRPC(inst, repopb.RegistrationStatus_NOT_UPLOADED, &op))
		cas.expect(finishUploadRPC(op.OperationId, &caspb.UploadOperation{
			Status: caspb.UploadStatus_VERIFYING,
		}))
		cas.expect(finishUploadRPC(op.OperationId, &caspb.UploadOperation{
			Status: caspb.UploadStatus_PUBLISHED,
		}))
		repo.expect(registerInstanceRPC(inst, repopb.RegistrationStatus_REGISTERED, nil))

		assert.Loosely(t, client.RegisterInstance(ctx, inst.Pin(), inst.Source(), "", 0), should.BeNil)
		assert.Loosely(t, storage.getStored(op.UploadUrl), should.NotEqual(""))
	})

	t.Run("Already registered", func(t *testing.T) {
		ctx, client, _, repo, _, inst := setup(t)
		repo.expect(registerInstanceRPC(inst, repopb.RegistrationStatus_ALREADY_REGISTERED, nil))
		assert.Loosely(t, client.RegisterInstance(ctx, inst.Pin(), inst.Source(), "", 0), should.BeNil)
	})

	t.Run("Registration error", func(t *testing.T) {
		ctx, client, _, repo, _, inst := setup(t)
		rpc := registerInstanceRPC(inst, repopb.RegistrationStatus_ALREADY_REGISTERED, nil)
		rpc.err = status.Errorf(codes.PermissionDenied, "denied blah")
		repo.expect(rpc)
		assert.Loosely(t, client.RegisterInstance(ctx, inst.Pin(), inst.Source(), "", 0), should.ErrLike("denied blah"))
	})

	t.Run("Upload error", func(t *testing.T) {
		ctx, client, _, repo, storage, inst := setup(t)
		storage.returnErr(fmt.Errorf("upload err blah"))
		repo.expect(registerInstanceRPC(inst, repopb.RegistrationStatus_NOT_UPLOADED, &op))
		assert.Loosely(t, client.RegisterInstance(ctx, inst.Pin(), inst.Source(), "", 0), should.ErrLike("upload err blah"))
	})

	t.Run("Verification error", func(t *testing.T) {
		ctx, client, cas, repo, _, inst := setup(t)
		repo.expect(registerInstanceRPC(inst, repopb.RegistrationStatus_NOT_UPLOADED, &op))
		cas.expect(finishUploadRPC(op.OperationId, &caspb.UploadOperation{
			Status:       caspb.UploadStatus_ERRORED,
			ErrorMessage: "baaaaad",
		}))
		assert.Loosely(t, client.RegisterInstance(ctx, inst.Pin(), inst.Source(), "", 0), should.ErrLike("baaaaad"))
	})

	t.Run("Confused backend", func(t *testing.T) {
		ctx, client, cas, repo, _, inst := setup(t)
		repo.expect(registerInstanceRPC(inst, repopb.RegistrationStatus_NOT_UPLOADED, &op))
		cas.expect(finishUploadRPC(op.OperationId, &caspb.UploadOperation{
			Status: caspb.UploadStatus_PUBLISHED,
		}))
		repo.expect(registerInstanceRPC(inst, repopb.RegistrationStatus_NOT_UPLOADED, &op))
		assert.Loosely(t, client.RegisterInstance(ctx, inst.Pin(), inst.Source(), "", 0), should.ErrLike("servers asks us to upload it again"))
	})

	t.Run("Verification timeout", func(t *testing.T) {
		ctx, client, cas, repo, _, inst := setup(t)
		repo.expect(registerInstanceRPC(inst, repopb.RegistrationStatus_NOT_UPLOADED, &op))
		cas.expectMany(finishUploadRPC(op.OperationId, &caspb.UploadOperation{
			Status: caspb.UploadStatus_VERIFYING,
		}))
		assert.Loosely(t, client.RegisterInstance(ctx, inst.Pin(), inst.Source(), "", 0), should.ErrLike("timeout while waiting"))
	})
}

////////////////////////////////////////////////////////////////////////////////
// Setting refs, attaching tags and metadata.

func TestAttachingStuffWhenReady(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *clientImpl, *mockedRepoClient) {
		t.Helper()
		ctx, tc := testclock.UseTime(context.Background(), testclock.TestTimeLocal)
		tc.SetTimerCallback(func(d time.Duration, t clock.Timer) {
			if testclock.HasTags(t, "cipd-sleeping") {
				tc.Add(d)
			}
		})

		client, _, repo, _ := mockedCipdClient(t)
		return ctx, client, repo
	}

	objRef := &caspb.ObjectRef{
		HashAlgo:  caspb.HashAlgo_SHA256,
		HexDigest: strings.Repeat("a", 64),
	}
	pin := common.Pin{
		PackageName: "pkg/name",
		InstanceID:  common.ObjectRefToInstanceID(objRef),
	}

	createRefRPC := func() rpcCall {
		return rpcCall{
			method: "CreateRef",
			in: &repopb.Ref{
				Name:     "zzz",
				Package:  "pkg/name",
				Instance: objRef,
			},
			out: &emptypb.Empty{},
		}
	}

	attachTagsRPC := func() rpcCall {
		return rpcCall{
			method: "AttachTags",
			in: &repopb.AttachTagsRequest{
				Package:  "pkg/name",
				Instance: objRef,
				Tags: []*repopb.Tag{
					{Key: "k1", Value: "v1"},
					{Key: "k2", Value: "v2"},
				},
			},
			out: &emptypb.Empty{},
		}
	}

	attachMetadataRPC := func() rpcCall {
		return rpcCall{
			method: "AttachMetadata",
			in: &repopb.AttachMetadataRequest{
				Package:  "pkg/name",
				Instance: objRef,
				Metadata: []*repopb.InstanceMetadata{
					{Key: "k1", Value: []byte("v1"), ContentType: "text/1"},
					{Key: "k2", Value: []byte("v2"), ContentType: "text/2"},
				},
			},
			out: &emptypb.Empty{},
		}
	}

	cannedMD := []Metadata{
		{Key: "k1", Value: []byte("v1"), ContentType: "text/1"},
		{Key: "k2", Value: []byte("v2"), ContentType: "text/2"},
	}

	t.Run("SetRefWhenReady happy path", func(t *testing.T) {
		ctx, client, repo := setup(t)
		repo.expect(createRefRPC())
		assert.Loosely(t, client.SetRefWhenReady(ctx, "zzz", pin), should.BeNil)
	})

	t.Run("AttachTagsWhenReady happy path", func(t *testing.T) {
		ctx, client, repo := setup(t)
		repo.expect(attachTagsRPC())
		assert.Loosely(t, client.AttachTagsWhenReady(ctx, pin, []string{"k1:v1", "k2:v2"}), should.BeNil)
	})

	t.Run("AttachMetadataWhenReady happy path", func(t *testing.T) {
		ctx, client, repo := setup(t)
		repo.expect(attachMetadataRPC())
		assert.Loosely(t, client.AttachMetadataWhenReady(ctx, pin, cannedMD), should.BeNil)
	})

	t.Run("SetRefWhenReady timeout", func(t *testing.T) {
		ctx, client, repo := setup(t)
		rpc := createRefRPC()
		rpc.err = status.Errorf(codes.FailedPrecondition, "not ready")
		repo.expectMany(rpc)
		assert.Loosely(t, client.SetRefWhenReady(ctx, "zzz", pin), should.ErrLike("timeout"))
	})

	t.Run("AttachTagsWhenReady timeout", func(t *testing.T) {
		ctx, client, repo := setup(t)
		rpc := attachTagsRPC()
		rpc.err = status.Errorf(codes.FailedPrecondition, "not ready")
		repo.expectMany(rpc)
		assert.Loosely(t, client.AttachTagsWhenReady(ctx, pin, []string{"k1:v1", "k2:v2"}), should.ErrLike("timeout"))
	})

	t.Run("AttachMetadataWhenReady timeout", func(t *testing.T) {
		ctx, client, repo := setup(t)
		rpc := attachMetadataRPC()
		rpc.err = status.Errorf(codes.FailedPrecondition, "not ready")
		repo.expectMany(rpc)
		assert.Loosely(t, client.AttachMetadataWhenReady(ctx, pin, cannedMD), should.ErrLike("timeout"))
	})

	t.Run("SetRefWhenReady fatal RPC err", func(t *testing.T) {
		ctx, client, repo := setup(t)
		rpc := createRefRPC()
		rpc.err = status.Errorf(codes.PermissionDenied, "boo")
		repo.expect(rpc)
		assert.Loosely(t, client.SetRefWhenReady(ctx, "zzz", pin), should.ErrLike("boo"))
	})

	t.Run("AttachTagsWhenReady fatal RPC err", func(t *testing.T) {
		ctx, client, repo := setup(t)
		rpc := attachTagsRPC()
		rpc.err = status.Errorf(codes.PermissionDenied, "boo")
		repo.expect(rpc)
		assert.Loosely(t, client.AttachTagsWhenReady(ctx, pin, []string{"k1:v1", "k2:v2"}), should.ErrLike("boo"))
	})

	t.Run("AttachMetadataWhenReady fatal RPC err", func(t *testing.T) {
		ctx, client, repo := setup(t)
		rpc := attachMetadataRPC()
		rpc.err = status.Errorf(codes.PermissionDenied, "boo")
		repo.expect(rpc)
		assert.Loosely(t, client.AttachMetadataWhenReady(ctx, pin, cannedMD), should.ErrLike("boo"))
	})

	t.Run("SetRefWhenReady bad pin", func(t *testing.T) {
		ctx, client, _ := setup(t)
		assert.Loosely(t, client.SetRefWhenReady(ctx, "zzz", common.Pin{
			PackageName: "////",
		}), should.ErrLike("invalid package name"))
	})

	t.Run("SetRefWhenReady bad ref", func(t *testing.T) {
		ctx, client, _ := setup(t)
		assert.Loosely(t, client.SetRefWhenReady(ctx, "????", pin), should.ErrLike("invalid ref name"))
	})

	t.Run("AttachTagsWhenReady noop", func(t *testing.T) {
		ctx, client, _ := setup(t)
		assert.Loosely(t, client.AttachTagsWhenReady(ctx, pin, nil), should.BeNil)
	})

	t.Run("AttachTagsWhenReady bad pin", func(t *testing.T) {
		ctx, client, _ := setup(t)
		assert.Loosely(t, client.AttachTagsWhenReady(ctx, common.Pin{
			PackageName: "////",
		}, []string{"k:v"}), should.ErrLike("invalid package name"))
	})

	t.Run("AttachTagsWhenReady bad tag", func(t *testing.T) {
		ctx, client, _ := setup(t)
		assert.Loosely(t, client.AttachTagsWhenReady(ctx, pin, []string{"good:tag", "bad_tag"}), should.ErrLike(
			"doesn't look like a tag"))
	})

	t.Run("AttachMetadataWhenReady noop", func(t *testing.T) {
		ctx, client, _ := setup(t)
		assert.Loosely(t, client.AttachMetadataWhenReady(ctx, pin, nil), should.BeNil)
	})

	t.Run("AttachMetadataWhenReady bad pin", func(t *testing.T) {
		ctx, client, _ := setup(t)
		assert.Loosely(t, client.AttachMetadataWhenReady(ctx, common.Pin{
			PackageName: "////",
		}, cannedMD), should.ErrLike("invalid package name"))
	})

	t.Run("AttachMetadataWhenReady bad key", func(t *testing.T) {
		ctx, client, _ := setup(t)
		assert.Loosely(t, client.AttachMetadataWhenReady(ctx, pin, []Metadata{
			{Key: "ZZZ", Value: nil},
		}), should.ErrLike("invalid metadata key"))
	})

	t.Run("AttachMetadataWhenReady bad value", func(t *testing.T) {
		ctx, client, _ := setup(t)
		assert.Loosely(t, client.AttachMetadataWhenReady(ctx, pin, []Metadata{
			{Key: "k", Value: bytes.Repeat([]byte{0}, 512*1024+1)},
		}), should.ErrLike("the metadata value is too long"))
	})

	t.Run("AttachMetadataWhenReady bad content type", func(t *testing.T) {
		ctx, client, _ := setup(t)
		assert.Loosely(t, client.AttachMetadataWhenReady(ctx, pin, []Metadata{
			{Key: "k", ContentType: "zzz zzz"},
		}), should.ErrLike("bad content type"))
	})
}

////////////////////////////////////////////////////////////////////////////////
// Fetching info about packages and instances.

func TestListPackages(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("Works", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "ListPrefix",
			in: &repopb.ListPrefixRequest{
				Prefix:        "a/b/c",
				Recursive:     true,
				IncludeHidden: true,
			},
			out: &repopb.ListPrefixResponse{
				Packages: []string{"a/b/c/d/pkg1", "a/b/c/d/pkg2"},
				Prefixes: []string{"a/b/c/d", "a/b/c/e", "a/b/c/e/f"},
			},
		})

		out, err := client.ListPackages(ctx, "a/b/c", true, true)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, out, should.Match([]string{
			"a/b/c/d/",
			"a/b/c/d/pkg1",
			"a/b/c/d/pkg2",
			"a/b/c/e/",
			"a/b/c/e/f/",
		}))
	})

	t.Run("Bad prefix", func(t *testing.T) {
		client, _, _, _ := mockedCipdClient(t)
		_, err := client.ListPackages(ctx, "a/b////", true, true)
		assert.Loosely(t, err, should.ErrLike("invalid package prefix"))
	})

	t.Run("Error response", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "ListPrefix",
			in:     &repopb.ListPrefixRequest{Prefix: "a/b/c"},
			err:    status.Errorf(codes.PermissionDenied, "blah error"),
		})
		_, err := client.ListPackages(ctx, "a/b/c", false, false)
		assert.Loosely(t, err, should.ErrLike("blah error"))
	})
}

func TestSearchInstances(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	searchInstanceRPC := func() rpcCall {
		return rpcCall{
			method: "SearchInstances",
			in: &repopb.SearchInstancesRequest{
				Package: "a/b",
				Tags: []*repopb.Tag{
					{Key: "k1", Value: "v1"},
					{Key: "k2", Value: "v2"},
				},
				PageSize: 1000,
			},
			out: &repopb.SearchInstancesResponse{
				Instances: []*repopb.Instance{
					{
						Package:  "a/b",
						Instance: fakeObjectRef("0"),
					},
					{
						Package:  "a/b",
						Instance: fakeObjectRef("1"),
					},
				},
				NextPageToken: "blah", // ignored for now
			},
		}
	}

	t.Run("Works", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(searchInstanceRPC())

		out, err := client.SearchInstances(ctx, "a/b", []string{"k1:v1", "k2:v2"})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, out, should.Match(common.PinSlice{
			{PackageName: "a/b", InstanceID: fakeIID("0")},
			{PackageName: "a/b", InstanceID: fakeIID("1")},
		}))
	})

	t.Run("Bad package name", func(t *testing.T) {
		client, _, _, _ := mockedCipdClient(t)
		_, err := client.SearchInstances(ctx, "a/b////", []string{"k:v"})
		assert.Loosely(t, err, should.ErrLike("invalid package name"))
	})

	t.Run("No tags", func(t *testing.T) {
		client, _, _, _ := mockedCipdClient(t)
		_, err := client.SearchInstances(ctx, "a/b", nil)
		assert.Loosely(t, err, should.ErrLike("at least one tag is required"))
	})

	t.Run("Bad tag", func(t *testing.T) {
		client, _, _, _ := mockedCipdClient(t)
		_, err := client.SearchInstances(ctx, "a/b", []string{"bad_tag"})
		assert.Loosely(t, err, should.ErrLike("doesn't look like a tag"))
	})

	t.Run("Error response", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		rpc := searchInstanceRPC()
		rpc.err = status.Errorf(codes.PermissionDenied, "blah error")
		repo.expect(rpc)

		_, err := client.SearchInstances(ctx, "a/b", []string{"k1:v1", "k2:v2"})
		assert.Loosely(t, err, should.ErrLike("blah error"))
	})

	t.Run("No package", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		rpc := searchInstanceRPC()
		rpc.err = status.Errorf(codes.NotFound, "no such package")
		repo.expect(rpc)

		out, err := client.SearchInstances(ctx, "a/b", []string{"k1:v1", "k2:v2"})
		assert.Loosely(t, out, should.HaveLength(0))
		assert.Loosely(t, err, should.BeNil)
	})
}

func TestListInstances(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	fakeAPIInst := func(id string) *repopb.Instance {
		return &repopb.Instance{
			Package:  "a/b",
			Instance: fakeObjectRef(id),
		}
	}

	fakeInstInfo := func(id string) InstanceInfo {
		return InstanceInfo{
			Pin: common.Pin{
				PackageName: "a/b",
				InstanceID:  fakeIID(id),
			},
		}
	}

	t.Run("Works", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "ListInstances",
			in: &repopb.ListInstancesRequest{
				Package:  "a/b",
				PageSize: 2,
			},
			out: &repopb.ListInstancesResponse{
				Instances:     []*repopb.Instance{fakeAPIInst("0"), fakeAPIInst("1")},
				NextPageToken: "page_tok",
			},
		})
		repo.expect(rpcCall{
			method: "ListInstances",
			in: &repopb.ListInstancesRequest{
				Package:   "a/b",
				PageSize:  2,
				PageToken: "page_tok",
			},
			out: &repopb.ListInstancesResponse{
				Instances: []*repopb.Instance{fakeAPIInst("2")},
			},
		})

		enum, err := client.ListInstances(ctx, "a/b")
		assert.Loosely(t, err, should.BeNil)

		all := []InstanceInfo{}
		for {
			batch, err := enum.Next(ctx, 2)
			assert.Loosely(t, err, should.BeNil)
			if len(batch) == 0 {
				break
			}
			all = append(all, batch...)
		}

		assert.Loosely(t, all, should.Match([]InstanceInfo{
			fakeInstInfo("0"),
			fakeInstInfo("1"),
			fakeInstInfo("2"),
		}))
	})

	t.Run("Bad package name", func(t *testing.T) {
		client, _, _, _ := mockedCipdClient(t)
		_, err := client.ListInstances(ctx, "a/b////")
		assert.Loosely(t, err, should.ErrLike("invalid package name"))
	})

	t.Run("Error response", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "ListInstances",
			in: &repopb.ListInstancesRequest{
				Package:  "a/b",
				PageSize: 100,
			},
			err: status.Errorf(codes.PermissionDenied, "blah error"),
		})
		enum, err := client.ListInstances(ctx, "a/b")
		assert.Loosely(t, err, should.BeNil)
		_, err = enum.Next(ctx, 100)
		assert.Loosely(t, err, should.ErrLike("blah error"))
	})
}

func TestFetchPackageRefs(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("Works", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "ListRefs",
			in:     &repopb.ListRefsRequest{Package: "a/b"},
			out: &repopb.ListRefsResponse{
				Refs: []*repopb.Ref{
					{
						Name:     "r1",
						Instance: fakeObjectRef("0"),
					},
					{
						Name:     "r2",
						Instance: fakeObjectRef("1"),
					},
				},
			},
		})

		out, err := client.FetchPackageRefs(ctx, "a/b")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, out, should.Match([]RefInfo{
			{Ref: "r1", InstanceID: fakeIID("0")},
			{Ref: "r2", InstanceID: fakeIID("1")},
		}))
	})

	t.Run("Bad package name", func(t *testing.T) {
		client, _, _, _ := mockedCipdClient(t)
		_, err := client.FetchPackageRefs(ctx, "a/b////")
		assert.Loosely(t, err, should.ErrLike("invalid package name"))
	})

	t.Run("Error response", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "ListRefs",
			in:     &repopb.ListRefsRequest{Package: "a/b"},
			err:    status.Errorf(codes.PermissionDenied, "blah error"),
		})
		_, err := client.FetchPackageRefs(ctx, "a/b")
		assert.Loosely(t, err, should.ErrLike("blah error"))
	})
}

func TestDescribeInstance(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	pin := common.Pin{
		PackageName: "a/b",
		InstanceID:  fakeIID("0"),
	}

	t.Run("Works", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "DescribeInstance",
			in: &repopb.DescribeInstanceRequest{
				Package:      "a/b",
				Instance:     fakeObjectRef("0"),
				DescribeRefs: true,
				DescribeTags: true,
			},
			out: &repopb.DescribeInstanceResponse{
				Instance: &repopb.Instance{
					Package:  "a/b",
					Instance: fakeObjectRef("0"),
				},
			},
		})

		desc, err := client.DescribeInstance(ctx, pin, &DescribeInstanceOpts{
			DescribeRefs: true,
			DescribeTags: true,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, desc, should.Match(&InstanceDescription{
			InstanceInfo: InstanceInfo{Pin: pin},
		}))
	})

	t.Run("Bad pin", func(t *testing.T) {
		client, _, _, _ := mockedCipdClient(t)
		_, err := client.DescribeInstance(ctx, common.Pin{
			PackageName: "a/b////",
		}, nil)
		assert.Loosely(t, err, should.ErrLike("invalid package name"))
	})

	t.Run("Error response", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "DescribeInstance",
			in: &repopb.DescribeInstanceRequest{
				Package:  "a/b",
				Instance: fakeObjectRef("0"),
			},
			err: status.Errorf(codes.PermissionDenied, "blah error"),
		})
		_, err := client.DescribeInstance(ctx, pin, nil)
		assert.Loosely(t, err, should.ErrLike("blah error"))
	})
}

func TestDescribeClient(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	pin := common.Pin{
		PackageName: "a/b",
		InstanceID:  fakeIID("0"),
	}

	t.Run("Works", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		sha1Ref := &caspb.ObjectRef{
			HashAlgo:  caspb.HashAlgo_SHA1,
			HexDigest: strings.Repeat("a", 40),
		}
		sha256Ref := &caspb.ObjectRef{
			HashAlgo:  caspb.HashAlgo_SHA256,
			HexDigest: strings.Repeat("a", 64),
		}
		futureRef := &caspb.ObjectRef{
			HashAlgo:  345,
			HexDigest: strings.Repeat("a", 16),
		}

		repo.expect(rpcCall{
			method: "DescribeClient",
			in: &repopb.DescribeClientRequest{
				Package:  "a/b",
				Instance: fakeObjectRef("0"),
			},
			out: &repopb.DescribeClientResponse{
				Instance: &repopb.Instance{
					Package:  "a/b",
					Instance: fakeObjectRef("0"),
				},
				ClientSize: 12345,
				ClientBinary: &caspb.ObjectURL{
					SignedUrl: "http://example.com/client_binary",
				},
				ClientRefAliases: []*caspb.ObjectRef{sha1Ref, sha256Ref, futureRef},
				LegacySha1:       sha1Ref.HexDigest,
			},
		})

		desc, err := client.DescribeClient(ctx, pin)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, desc, should.Match(&ClientDescription{
			InstanceInfo:       InstanceInfo{Pin: pin},
			Size:               12345,
			SignedURL:          "http://example.com/client_binary",
			Digest:             sha256Ref, // best supported
			AlternativeDigests: []*caspb.ObjectRef{sha1Ref, futureRef},
		}))
	})

	t.Run("Bad pin", func(t *testing.T) {
		client, _, _, _ := mockedCipdClient(t)
		_, err := client.DescribeClient(ctx, common.Pin{
			PackageName: "a/b////",
		})
		assert.Loosely(t, err, should.ErrLike("invalid package name"))
	})

	t.Run("Error response", func(t *testing.T) {
		client, _, repo, _ := mockedCipdClient(t)
		repo.expect(rpcCall{
			method: "DescribeClient",
			in: &repopb.DescribeClientRequest{
				Package:  "a/b",
				Instance: fakeObjectRef("0"),
			},
			err: status.Errorf(codes.PermissionDenied, "blah error"),
		})
		_, err := client.DescribeClient(ctx, pin)
		assert.Loosely(t, err, should.ErrLike("blah error"))
	})
}

////////////////////////////////////////////////////////////////////////////////
// Version resolution (including tag and ref cache).

func TestResolveVersion(t *testing.T) {
	t.Parallel()

	expectedPin := common.Pin{
		PackageName: "a/b",
		InstanceID:  fakeIID("0"),
	}
	resolvedInst := &repopb.Instance{
		Package:  "a/b",
		Instance: fakeObjectRef("0"),
	}

	t.Run("Resolves ref (no ref cache)", func(t *testing.T) {
		ctx := makeTestContext(t)
		opts, _, repo, _ := mockedClientOpts(t)
		opts.Root = "" // Disable default cache initialization
		client, err := NewClient(opts)
		assert.Loosely(t, err, should.BeNil)
		defer client.Close(ctx)

		repo.expect(rpcCall{
			method: "ResolveVersion",
			in: &repopb.ResolveVersionRequest{
				Package: "a/b",
				Version: "latest",
			},
			out: resolvedInst,
		})
		pin, err := client.ResolveVersion(ctx, "a/b", "latest")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pin, should.Match(expectedPin))
	})

	t.Run("Resolves ref (with ref cache)", func(t *testing.T) {
		ctx := makeTestContext(t)
		client, _, repo, _ := mockedCipdClient(t)

		// Only one RPC, even though we did two ResolveVersion calls.
		repo.expect(rpcCall{
			method: "ResolveVersion",
			in: &repopb.ResolveVersionRequest{
				Package: "a/b",
				Version: "latest",
			},
			out: resolvedInst,
		})

		pin, err := client.ResolveVersion(ctx, "a/b", "latest")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pin, should.Match(expectedPin))

		pin, err = client.ResolveVersion(ctx, "a/b", "latest")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pin, should.Match(expectedPin))
	})

	t.Run("Skips resolving instance ID", func(t *testing.T) {
		ctx := makeTestContext(t)
		client, _, _, _ := mockedCipdClient(t)

		pin, err := client.ResolveVersion(ctx, "a/b", expectedPin.InstanceID)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pin, should.Match(expectedPin))
	})

	t.Run("Resolves tag (no tag cache)", func(t *testing.T) {
		ctx := makeTestContext(t)
		opts, _, repo, _ := mockedClientOpts(t)

		opts.Root = "" // Disable default cache initialization
		client, err := NewClient(opts)
		assert.Loosely(t, err, should.BeNil)
		defer client.Close(ctx)

		repo.expect(rpcCall{
			method: "ResolveVersion",
			in: &repopb.ResolveVersionRequest{
				Package: "a/b",
				Version: "k:v",
			},
			out: resolvedInst,
		})
		pin, err := client.ResolveVersion(ctx, "a/b", "k:v")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pin, should.Match(expectedPin))
	})

	t.Run("Resolves tag (with tag cache)", func(t *testing.T) {
		ctx := makeTestContext(t)
		client, _, repo, _ := mockedCipdClient(t)

		// Only one RPC, even though we did two ResolveVersion calls.
		repo.expect(rpcCall{
			method: "ResolveVersion",
			in: &repopb.ResolveVersionRequest{
				Package: "a/b",
				Version: "k:v",
			},
			out: resolvedInst,
		})

		// Cache miss.
		pin, err := client.ResolveVersion(ctx, "a/b", "k:v")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pin, should.Match(expectedPin))

		// Cache hit.
		pin, err = client.ResolveVersion(ctx, "a/b", "k:v")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pin, should.Match(expectedPin))
	})

	t.Run("Bad package name", func(t *testing.T) {
		ctx := makeTestContext(t)
		client, _, _, _ := mockedCipdClient(t)

		_, err := client.ResolveVersion(ctx, "a/b////", "latest")
		assert.Loosely(t, err, should.ErrLike("invalid package name"))
	})

	t.Run("Bad version identifier", func(t *testing.T) {
		ctx := makeTestContext(t)
		client, _, _, _ := mockedCipdClient(t)

		_, err := client.ResolveVersion(ctx, "a/b", "???")
		assert.Loosely(t, err, should.ErrLike("bad version"))
	})

	t.Run("Error response", func(t *testing.T) {
		ctx := makeTestContext(t)
		client, _, repo, _ := mockedCipdClient(t)

		repo.expect(rpcCall{
			method: "ResolveVersion",
			in: &repopb.ResolveVersionRequest{
				Package: "a/b",
				Version: "k:v",
			},
			err: status.Errorf(codes.FailedPrecondition, "conflict"),
		})
		_, err := client.ResolveVersion(ctx, "a/b", "k:v")
		assert.Loosely(t, err, should.ErrLike("conflict"))
	})
}

////////////////////////////////////////////////////////////////////////////////
// Instance fetching and installation (including instance cache).

func TestEnsurePackage(t *testing.T) {
	t.Parallel()

	mkInst := func() ([]byte, string, common.Pin) {
		// Generate a pretty big and random file to be put into the test package, so
		// we have enough bytes to corrupt to trigger flate errors later in the test.
		buf := strings.Builder{}
		src := rand.NewSource(42)
		for range 1000 {
			fmt.Fprintf(&buf, "%d\n", src.Int63())
		}
		testFileBody := buf.String()

		body, pin := buildTestInstance("pkg", map[string]string{"test_name": testFileBody})
		return body, testFileBody, pin
	}

	t.Run("EnsurePackages works", func(t *testing.T) {
		ctx := makeTestContext(t)
		client, _, repo, storage := mockedCipdClient(t)
		body, testFileBody, pin := mkInst()

		setupRemoteInstance(body, pin, repo, storage)

		_, err := client.EnsurePackages(ctx, common.PinSliceBySubdir{"": {pin}}, nil)
		assert.Loosely(t, err, should.BeNil)

		body, err = os.ReadFile(filepath.Join(client.Root, "test_name"))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, string(body), should.Equal(testFileBody))
	})

	// on windows the ONLY install mode is copy, so this is pointless.
	if platform.CurrentOS() != "windows" {
		t.Run("EnsurePackages works with OverrideInstallMode", func(t *testing.T) {
			ctx := makeTestContext(t)
			client, _, repo, storage := mockedCipdClient(t)
			body, _, pin := mkInst()

			setupRemoteInstance(body, pin, repo, storage)
			pins := common.PinSliceBySubdir{"": {pin}}
			eo := &EnsureOptions{
				Paranoia:            CheckPresence,
				OverrideInstallMode: pkg.InstallModeCopy,
			}
			_, err := client.EnsurePackages(ctx, pins, eo)
			assert.Loosely(t, err, should.BeNil)

			testFile := filepath.Join(client.Root, "test_name")
			fi, err := os.Lstat(testFile)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, fi.Mode().IsRegular(), should.BeTrue) // it's a file

			// and can reverse the override
			// setupRemoteInstance adds another mock call to GetInstanceURL
			setupRemoteInstance(body, pin, repo, storage)
			eo.OverrideInstallMode = ""
			_, err = client.EnsurePackages(ctx, pins, eo)
			assert.Loosely(t, err, should.BeNil)

			fi, err = os.Lstat(testFile)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, fi.Mode().IsRegular(), should.BeFalse) // it's a symlink
		})
	}

	t.Run("EnsurePackages uses instance cache", func(t *testing.T) {
		ctx := makeTestContext(t)
		opts, _, repo, storage := mockedClientOpts(t)
		body, _, pin := mkInst()

		cacheDir := t.TempDir()
		opts.CacheDir = cacheDir
		client, err := NewClient(opts)
		assert.Loosely(t, err, should.BeNil)
		t.Cleanup(func() { client.Close(ctx) })

		setupRemoteInstance(body, pin, repo, storage)

		// The initial fetch.
		_, err = client.EnsurePackages(ctx, common.PinSliceBySubdir{"1": {pin}}, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, storage.downloads(), should.Equal(1))

		// The file is in the cache now.
		_, err = os.Stat(filepath.Join(cacheDir, "instances", pin.InstanceID))
		assert.Loosely(t, err, should.BeNil)

		// The second fetch should use the instance cache (and thus make no
		// additional RPCs).
		_, err = client.EnsurePackages(ctx, common.PinSliceBySubdir{"1": {pin}, "2": {pin}}, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, storage.downloads(), should.Equal(1))
	})

	t.Run("EnsurePackages handles cache corruption", func(t *testing.T) {
		ctx := makeTestContext(t)
		opts, _, repo, storage := mockedClientOpts(t)
		body, _, pin := mkInst()

		cacheDir := t.TempDir()
		opts.CacheDir = cacheDir
		client, err := NewClient(opts)
		assert.Loosely(t, err, should.BeNil)
		t.Cleanup(func() { client.Close(ctx) })

		setupRemoteInstance(body, pin, repo, storage)

		// The initial fetch.
		_, err = client.EnsurePackages(ctx, common.PinSliceBySubdir{"1": {pin}}, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, storage.downloads(), should.Equal(1))

		// The file is in the cache now. Corrupt it by writing a bunch of zeros
		// in the middle.
		f, err := os.OpenFile(filepath.Join(cacheDir, "instances", pin.InstanceID), os.O_RDWR, 0644)
		assert.Loosely(t, err, should.BeNil)
		off, _ := f.Seek(1000, 0)
		assert.Loosely(t, off, should.Equal(1000))
		_, err = f.Write(bytes.Repeat([]byte{0}, 100))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, f.Close(), should.BeNil)

		// The second fetch should discard the cache and redownload the package.
		setupRemoteInstance(body, pin, repo, storage)
		_, err = client.EnsurePackages(ctx, common.PinSliceBySubdir{"1": {pin}, "2": {pin}}, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, storage.downloads(), should.Equal(2))
	})

	// TODO: Add more tests.
}

////////////////////////////////////////////////////////////////////////////////
// Client self-update.

func TestMaybeUpdateClient(t *testing.T) {
	t.Parallel()

	clientPackage, err := template.DefaultExpander().Expand(ClientPackage)
	if err != nil {
		panic(err)
	}
	clientFileName := "cipd"
	if platform.CurrentOS() == "windows" {
		clientFileName = "cipd.exe"
	}
	platform := template.DefaultExpander()["platform"]

	ctx := context.Background()

	clientPkgRef := &caspb.ObjectRef{
		HashAlgo:  caspb.HashAlgo_SHA256,
		HexDigest: strings.Repeat("a", 64),
	}
	clientPin := common.Pin{
		PackageName: clientPackage,
		InstanceID:  common.ObjectRefToInstanceID(clientPkgRef),
	}

	caclObjRef := func(body string, algo caspb.HashAlgo) *caspb.ObjectRef {
		h := common.MustNewHash(algo)
		h.Write([]byte(body))
		return &caspb.ObjectRef{
			HashAlgo:  algo,
			HexDigest: common.HexDigest(h),
		}
	}

	writeFile := func(t *testing.T, path, body string) {
		t.Helper()
		assert.Loosely(t, os.WriteFile(path, []byte(body), 0777), should.BeNil)
	}

	readFile := func(t *testing.T, path string) string {
		t.Helper()
		body, err := os.ReadFile(path)
		assert.Loosely(t, err, should.BeNil)
		return string(body)
	}

	upToDateSHA256Ref := caclObjRef("up-to-date", caspb.HashAlgo_SHA256)
	upToDateSHA1Ref := caclObjRef("up-to-date", caspb.HashAlgo_SHA256)

	type fixture struct {
		tempDir              string
		clientOpts           ClientOptions
		clientBin            string
		expectDescribeClient func(refs ...*caspb.ObjectRef)
		expectRPCs           func(refs ...*caspb.ObjectRef)
	}

	setup := func(t *testing.T) fixture {
		t.Helper()
		tempDir := t.TempDir()
		clientOpts, _, repo, storage := mockedClientOpts(t)
		clientBin := filepath.Join(tempDir, clientFileName)

		storage.putStored("http://example.com/client_bin", "up-to-date")
		writeFile(t, clientBin, "outdated")

		expectResolveVersion := func() {
			repo.expect(rpcCall{
				method: "ResolveVersion",
				in: &repopb.ResolveVersionRequest{
					Package: clientPackage,
					Version: "git:deadbeef",
				},
				out: &repopb.Instance{
					Package:  clientPackage,
					Instance: clientPkgRef,
				},
			})
		}

		expectDescribeClient := func(refs ...*caspb.ObjectRef) {
			if len(refs) == 0 {
				refs = []*caspb.ObjectRef{
					upToDateSHA256Ref,
					upToDateSHA1Ref,
					{HashAlgo: 555, HexDigest: strings.Repeat("f", 66)},
				}
			}
			repo.expect(rpcCall{
				method: "DescribeClient",
				in: &repopb.DescribeClientRequest{
					Package:  clientPackage,
					Instance: clientPkgRef,
				},
				out: &repopb.DescribeClientResponse{
					Instance: &repopb.Instance{
						Package:  clientPackage,
						Instance: clientPkgRef,
					},
					ClientRef: refs[0],
					ClientBinary: &caspb.ObjectURL{
						SignedUrl: "http://example.com/client_bin",
					},
					ClientSize:       10000,
					LegacySha1:       upToDateSHA1Ref.HexDigest,
					ClientRefAliases: refs,
				},
			})
		}

		expectRPCs := func(refs ...*caspb.ObjectRef) {
			expectResolveVersion()
			expectDescribeClient(refs...)
		}

		return fixture{
			tempDir:              tempDir,
			clientOpts:           clientOpts,
			clientBin:            clientBin,
			expectDescribeClient: expectDescribeClient,
			expectRPCs:           expectRPCs,
		}
	}

	t.Run("Updates outdated client, warming cold caches", func(t *testing.T) {
		f := setup(t)
		// Should update 'outdated' to 'up-to-date' and warm up the tag cache.
		f.expectRPCs()
		pin, err := MaybeUpdateClient(ctx, f.clientOpts, "git:deadbeef", f.clientBin, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pin, should.Match(clientPin))

		// Yep, updated.
		assert.Loosely(t, readFile(t, f.clientBin), should.Equal("up-to-date"))

		// Also drops .cipd_version file.
		verFile := filepath.Join(f.tempDir, ".versions", clientFileName+".cipd_version")
		assert.Loosely(t, readFile(t, verFile), should.Equal(
			fmt.Sprintf(`{"package_name":"%s","instance_id":"%s"}`, clientPin.PackageName, clientPin.InstanceID)))

		// And the second update call does nothing and hits no RPCs, since the
		// client is up-to-date and the tag cache is warm.
		pin, err = MaybeUpdateClient(ctx, f.clientOpts, "git:deadbeef", f.clientBin, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pin, should.Match(clientPin))

		t.Run("Updates outdated client using warm cache", func(t *testing.T) {
			writeFile(t, f.clientBin, "outdated")

			// Should update 'outdated' to 'up-to-date'. It skips ResolveVersion,
			// since the tag cache is warm. Still needs DescribeClient to grab
			// the download URL.
			f.expectDescribeClient()
			pin, err := MaybeUpdateClient(ctx, f.clientOpts, "git:deadbeef", f.clientBin, nil)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, pin, should.Match(clientPin))

			// Yep, updated.
			assert.Loosely(t, readFile(t, f.clientBin), should.Equal("up-to-date"))
		})
	})

	t.Run("Skips updating up-to-date client, warming the cache", func(t *testing.T) {
		f := setup(t)
		writeFile(t, f.clientBin, "up-to-date")

		// Should just warm the tag cache.
		f.expectRPCs()
		pin, err := MaybeUpdateClient(ctx, f.clientOpts, "git:deadbeef", f.clientBin, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pin, should.Match(clientPin))

		// Also drops .cipd_version file.
		verFile := filepath.Join(f.tempDir, ".versions", clientFileName+".cipd_version")
		assert.Loosely(t, readFile(t, verFile), should.Equal(
			fmt.Sprintf(`{"package_name":"%s","instance_id":"%s"}`, clientPin.PackageName, clientPin.InstanceID)))

		// And the second update call does nothing and hits no RPCs, since the
		// client is up-to-date and the tag cache is warm.
		pin, err = MaybeUpdateClient(ctx, f.clientOpts, "git:deadbeef", f.clientBin, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pin, should.Match(clientPin))
	})

	t.Run("Updates outdated client using digests file", func(t *testing.T) {
		f := setup(t)
		dig := digests.ClientDigestsFile{}
		dig.AddClientRef(platform, upToDateSHA256Ref)

		// Should update 'outdated' to 'up-to-date' and warm up the tag cache.
		f.expectRPCs()
		pin, err := MaybeUpdateClient(ctx, f.clientOpts, "git:deadbeef", f.clientBin, &dig)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pin, should.Match(clientPin))

		// Yep, updated.
		assert.Loosely(t, readFile(t, f.clientBin), should.Equal("up-to-date"))

		// And the second update call does nothing and hits no RPCs, since the
		// client is up-to-date already.
		pin, err = MaybeUpdateClient(ctx, f.clientOpts, "git:deadbeef", f.clientBin, &dig)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pin, should.Match(clientPin))
	})

	t.Run("Refuses to update if *.digests doesn't match what backend says", func(t *testing.T) {
		f := setup(t)
		dig := digests.ClientDigestsFile{}
		dig.AddClientRef(platform, caclObjRef("something-else", caspb.HashAlgo_SHA256))

		// Should refuse the update.
		f.expectRPCs()
		pin, err := MaybeUpdateClient(ctx, f.clientOpts, "git:deadbeef", f.clientBin, &dig)
		assert.Loosely(t, err, should.ErrLike("is not in *.digests file"))
		assert.Loosely(t, pin, should.Match(common.Pin{}))

		// The client file wasn't replaced.
		assert.Loosely(t, readFile(t, f.clientBin), should.Equal("outdated"))
	})

	t.Run("Refuses to update on hash mismatch", func(t *testing.T) {
		f := setup(t)
		expectedRef := caclObjRef("something-else", caspb.HashAlgo_SHA256)

		dig := digests.ClientDigestsFile{}
		dig.AddClientRef(platform, expectedRef)

		// Should refuse the update.
		f.expectRPCs(expectedRef)
		pin, err := MaybeUpdateClient(ctx, f.clientOpts, "git:deadbeef", f.clientBin, &dig)
		assert.Loosely(t, err, should.ErrLike("file hash mismatch"))
		assert.Loosely(t, pin, should.Match(common.Pin{}))

		// The client file wasn't replaced.
		assert.Loosely(t, readFile(t, f.clientBin), should.Equal("outdated"))
	})

	t.Run("Refuses to fetch unknown unpinned platform", func(t *testing.T) {
		f := setup(t)
		dig := digests.ClientDigestsFile{}

		// Should refuse the update.
		f.expectRPCs()
		pin, err := MaybeUpdateClient(ctx, f.clientOpts, "git:deadbeef", f.clientBin, &dig)
		assert.Loosely(t, err, should.ErrLike("there's no supported hash for"))
		assert.Loosely(t, pin, should.Match(common.Pin{}))

		// The client file wasn't replaced.
		assert.Loosely(t, readFile(t, f.clientBin), should.Equal("outdated"))
	})
}

////////////////////////////////////////////////////////////////////////////////
// Batch ops.

// TODO

////////////////////////////////////////////////////////////////////////////////
// Constructing the client.

func TestNewClientFromEnv(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	ctx = environ.New(nil).SetInCtx(ctx)

	t.Run("Defaults", func(t *testing.T) {
		cl, err := NewClientFromEnv(ctx, ClientOptions{
			mockedConfigFile: "something-definitely-missing-and-thats-ok.cfg",
		})
		assert.Loosely(t, err, should.BeNil)

		opts := cl.Options()
		assert.Loosely(t, opts.ServiceURL, should.HavePrefix("https://"))
		assert.Loosely(t, opts.Root, should.BeEmpty)
		assert.Loosely(t, opts.CacheDir, should.BeEmpty)
		assert.Loosely(t, opts.Versions, should.BeNil)
		assert.Loosely(t, opts.AnonymousClient, should.Equal(http.DefaultClient))
		assert.Loosely(t, opts.AuthenticatedClient, should.NotBeNil)
		assert.Loosely(t, opts.MaxThreads, should.Equal(runtime.NumCPU()))
		assert.Loosely(t, opts.ParallelDownloads, should.Equal(DefaultParallelDownloads))
		assert.Loosely(t, opts.UserAgent, should.Equal(UserAgent))
		assert.Loosely(t, opts.LoginInstructions, should.NotBeEmpty)
		assert.Loosely(t, opts.PluginsContext, should.Equal(ctx))
		assert.Loosely(t, opts.AdmissionPlugin, should.BeNil)
	})

	t.Run("With default config file", func(t *testing.T) {
		cfg := filepath.Join(t.TempDir(), "cipd.cfg")
		err := os.WriteFile(cfg, []byte(`
		plugins: {
			admission: {
				cmd: "something"
				args: "arg 1"
				args: "arg 2"
				unrecognized_extra: "zzz"
				more_extra: {
					blarg: 123
				}
			}
		}`), 0600)
		assert.Loosely(t, err, should.BeNil)

		t.Run("Without CIPD_CONFIG_FILE", func(t *testing.T) {
			cl, err := NewClientFromEnv(ctx, ClientOptions{mockedConfigFile: cfg})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, cl.Options().AdmissionPlugin, should.Match([]string{"something", "arg 1", "arg 2"}))
		})

		t.Run("With CIPD_CONFIG_FILE", func(t *testing.T) {
			cfg2 := filepath.Join(t.TempDir(), "cipd_2.cfg")
			err := os.WriteFile(cfg2, []byte(`
			plugins: {
				admission: {
					cmd: "override"
				}
			}`), 0600)
			assert.Loosely(t, err, should.BeNil)

			env := environ.FromCtx(ctx)
			env.Set(EnvConfigFile, cfg2)
			ctx := env.SetInCtx(ctx)

			cl, err := NewClientFromEnv(ctx, ClientOptions{mockedConfigFile: cfg})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, cl.Options().AdmissionPlugin, should.Match([]string{"override"}))
		})

		t.Run("CIPD_CONFIG_FILE is empty", func(t *testing.T) {
			env := environ.FromCtx(ctx)
			env.Set(EnvConfigFile, "")
			ctx := env.SetInCtx(ctx)

			cl, err := NewClientFromEnv(ctx, ClientOptions{mockedConfigFile: cfg})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, cl.Options().AdmissionPlugin, should.Match([]string{"something", "arg 1", "arg 2"}))
		})

		t.Run("CIPD_CONFIG_FILE is -", func(t *testing.T) {
			env := environ.FromCtx(ctx)
			env.Set(EnvConfigFile, "-")
			ctx := env.SetInCtx(ctx)

			cl, err := NewClientFromEnv(ctx, ClientOptions{mockedConfigFile: cfg})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, cl.Options().AdmissionPlugin, should.BeNil)
		})

		t.Run("CIPD_CONFIG_FILE missing", func(t *testing.T) {
			missingAbs, _ := filepath.Abs("something-definitely-missing.cfg")

			env := environ.FromCtx(ctx)
			env.Set(EnvConfigFile, missingAbs)
			ctx := env.SetInCtx(ctx)

			_, err := NewClientFromEnv(ctx, ClientOptions{mockedConfigFile: cfg})
			assert.Loosely(t, err, should.ErrLike("loading CIPD config"))
		})

		t.Run("CIPD_CONFIG_FILE is not absolute", func(t *testing.T) {
			env := environ.FromCtx(ctx)
			env.Set(EnvConfigFile, "relative-not-allowed")
			ctx := env.SetInCtx(ctx)

			_, err := NewClientFromEnv(ctx, ClientOptions{mockedConfigFile: cfg})
			assert.Loosely(t, err, should.ErrLike("must be an absolute path"))
		})
	})
}

////////////////////////////////////////////////////////////////////////////////
// Network disablement.

func TestModifyAuthOpts(t *testing.T) {
	t.Parallel()

	t.Run("Populates KnownServiceHosts", func(t *testing.T) {
		in := auth.Options{}
		out := ModifyAuthOpts(in)
		assert.That(t, out.RestrictToHosts, should.Match([]string{
			"chrome-infra-packages-dev.appspot.com",
			"chrome-infra-packages.appspot.com",
		}))
		assert.That(t, in.RestrictToHosts, should.Match([]string(nil)))
	})

	t.Run("Preserves existing RestrictToHosts", func(t *testing.T) {
		in := auth.Options{
			RestrictToHosts: []string{"custom.example.com"},
		}
		out := ModifyAuthOpts(in)
		assert.That(t, out.RestrictToHosts, should.Match([]string{
			"chrome-infra-packages-dev.appspot.com",
			"chrome-infra-packages.appspot.com",
			"custom.example.com",
		}))
		assert.That(t, KnownServiceHosts.Has("custom.example.com"), should.BeFalse)
	})
}

func TestDisableNetwork(t *testing.T) {
	t.Parallel()

	env := environ.New(nil)
	env.Set(EnvCIPDDisableNetwork, "1")
	ctx := env.SetInCtx(t.Context())

	cli, err := NewClientFromEnv(ctx, ClientOptions{})
	assert.NoErr(t, err)

	_, err = cli.ResolveVersion(ctx, "some/pkg", "tag:123")
	assert.ErrIsLike(t, err, ErrNetworkDisabled)

	_, err = cli.FetchRoles(ctx, "some/pkg")
	assert.ErrIsLike(t, err, ErrNetworkDisabled)
}

////////////////////////////////////////////////////////////////////////////////

type bytesInstanceFile struct {
	*bytes.Reader
}

func (bytesInstanceFile) Close(context.Context, bool) error { return nil }

func bytesInstance(data []byte) pkg.Source {
	return bytesInstanceFile{bytes.NewReader(data)}
}

func fakeInstance(t testing.TB, name string) pkg.Instance {
	ctx := context.Background()
	out := bytes.Buffer{}
	_, err := builder.BuildInstance(ctx, builder.Options{
		Output:      &out,
		PackageName: name,
	})
	assert.Loosely(t, err, should.BeNil)
	inst, err := reader.OpenInstance(ctx, bytesInstance(out.Bytes()), reader.OpenInstanceOpts{
		VerificationMode: reader.CalculateHash,
		HashAlgo:         caspb.HashAlgo_SHA256,
	})
	assert.Loosely(t, err, should.BeNil)
	return inst
}

func fakeObjectRef(letter string) *caspb.ObjectRef {
	return &caspb.ObjectRef{
		HashAlgo:  caspb.HashAlgo_SHA256,
		HexDigest: strings.Repeat(letter, 64),
	}
}

func fakeIID(letter string) string {
	return common.ObjectRefToInstanceID(fakeObjectRef(letter))
}

func buildTestInstance(pkg string, blobs map[string]string) ([]byte, common.Pin) {
	keys := make([]string, 0, len(blobs))
	for k := range blobs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	files := make([]fs.File, 0, len(keys))
	for _, k := range keys {
		files = append(files, fs.NewTestFile(k, blobs[k], fs.TestFileOpts{}))
	}

	out := bytes.Buffer{}
	pin, err := builder.BuildInstance(context.Background(), builder.Options{
		Input:            files,
		Output:           &out,
		PackageName:      pkg,
		CompressionLevel: 5,
	})
	if err != nil {
		panic(err)
	}
	return out.Bytes(), pin
}

////////////////////////////////////////////////////////////////////////////////

func mockedClientOpts(t testing.TB) (ClientOptions, *mockedStorageClient, *mockedRepoClient, *mockedStorage) {
	cas := &mockedStorageClient{}
	cas.TB(t)
	repo := &mockedRepoClient{}
	repo.TB(t)

	// When the test case ends, make sure all expected RPCs were called.
	t.Cleanup(func() {
		cas.assertAllCalled()
		repo.assertAllCalled()
	})

	storage := &mockedStorage{}

	siteRoot := t.TempDir()

	return ClientOptions{
		ServiceURL:  "https://service.example.com",
		Root:        siteRoot,
		casMock:     cas,
		repoMock:    repo,
		storageMock: storage,
	}, cas, repo, storage
}

func mockedCipdClient(t testing.TB) (*clientImpl, *mockedStorageClient, *mockedRepoClient, *mockedStorage) {
	opts, cas, repo, storage := mockedClientOpts(t)
	client, err := NewClient(opts)
	assert.Loosely(t, err, should.BeNil)
	t.Cleanup(func() { client.Close(context.Background()) })
	impl := client.(*clientImpl)
	return impl, cas, repo, storage
}

func setupRemoteInstance(body []byte, pin common.Pin, repo *mockedRepoClient, storage *mockedStorage) {
	// "Plant" the package into the storage mock.
	pkgURL := fmt.Sprintf("https://example.com/fake/%s/%s", pin.PackageName, pin.InstanceID)
	storage.putStored(pkgURL, string(body))

	// Make the planted package discoverable.
	repo.expect(rpcCall{
		method: "GetInstanceURL",
		in: &repopb.GetInstanceURLRequest{
			Package:  pin.PackageName,
			Instance: common.InstanceIDToObjectRef(pin.InstanceID),
		},
		out: &caspb.ObjectURL{SignedUrl: pkgURL},
	})
}
