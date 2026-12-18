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

package repo

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"iter"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/julienschmidt/httprouter"
	statuspb "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/common/testing/registry"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/auth/service/protocol"
	"go.chromium.org/luci/server/router"
	"go.chromium.org/luci/server/tq"
	"go.chromium.org/luci/server/tq/tqtesting"

	caspb "go.chromium.org/luci/cipd/api/cipd/v1/caspb"
	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/appengine/impl/gs"
	"go.chromium.org/luci/cipd/appengine/impl/metadata"
	"go.chromium.org/luci/cipd/appengine/impl/model"
	"go.chromium.org/luci/cipd/appengine/impl/perm"
	"go.chromium.org/luci/cipd/appengine/impl/prefix"
	"go.chromium.org/luci/cipd/appengine/impl/prefixcfg"
	"go.chromium.org/luci/cipd/appengine/impl/repo/processing"
	"go.chromium.org/luci/cipd/appengine/impl/repo/tasks"
	"go.chromium.org/luci/cipd/appengine/impl/rpcacl"
	"go.chromium.org/luci/cipd/appengine/impl/testutil"
	"go.chromium.org/luci/cipd/appengine/impl/vsa"
	vsapb "go.chromium.org/luci/cipd/appengine/impl/vsa/api"
	"go.chromium.org/luci/cipd/client/cipd/pkg"
	"go.chromium.org/luci/cipd/common"

	// Using transactional datastore TQ tasks.
	_ "go.chromium.org/luci/server/tq/txn/datastore"
)

func init() {
	registry.RegisterCmpOption(cmp.AllowUnexported(visibleRegion{}))
}

////////////////////////////////////////////////////////////////////////////////
// Prefix metadata RPC methods + related helpers including ACL checks.

func makeCfgTree(root *prefixcfg.Entry, entries map[string]*prefixcfg.Entry) *prefix.Tree[*prefixcfg.Entry] {
	if root != nil && root.Global == nil {
		root.Global = prefixcfg.DefaultGlobalGroups()
	}
	for _, e := range entries {
		if e != nil && e.Global == nil {
			e.Global = prefixcfg.DefaultGlobalGroups()
		}
	}
	return prefix.New(root, len(entries), maps.All(entries), nil)
}

func mockWalkPrefixCfg(cfgTree *prefix.Tree[*prefixcfg.Entry]) func(ctx context.Context, pfx string, extraTrackers ...prefix.GenericTrack) (iter.Seq2[string, *prefixcfg.Entry], error) {
	return func(ctx context.Context, pfx string, extraTrackers ...prefix.GenericTrack) (iter.Seq2[string, *prefixcfg.Entry], error) {
		return func(yield func(string, *prefixcfg.Entry) bool) {
			cfgTrack := cfgTree.Track()
			trackers := append([]prefix.GenericTrack{cfgTrack}, extraTrackers...)
			for path := range prefix.Walk(pfx, trackers...) {
				if !yield(path, cfgTrack.Value()) {
					return
				}
			}
		}, nil
	}
}

// newMockImpl will create an mock repoImpl with default value for most fields.
func newMockImpl(meta *testutil.MetadataStore, cas *testutil.MockCAS) *repoImpl {
	baseEntry := &prefixcfg.Entry{
		Global: prefixcfg.DefaultGlobalGroups(),
		Service: &prefixcfg.ServiceEntry{
			EnableLegacyAclFallback: true,
		},
	}
	baseTree := prefix.New(baseEntry, 0, func(func(string, *prefixcfg.Entry) bool) {}, nil)

	return &repoImpl{
		tq:   &tq.Dispatcher{},
		meta: meta,
		cas:  cas,
		vsa:  vsa.NewClient(),
		lookupPrefixCfg: func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return baseEntry, nil
		},
		walkPrefixCfg: mockWalkPrefixCfg(baseTree),
	}
}

// Makes a valid instance zip with `pkgName`.
//
// If `manifest` is given in singular, it will be used as the basis for the
// written manifest. If it's given more than once, this will panic.
func makePackageZip(pkgName string, manifest ...pkg.Manifest) []byte {
	var m pkg.Manifest
	if len(manifest) == 1 {
		m = manifest[0]
	} else if len(manifest) > 1 {
		panic("makePackageZip only accepts one optional manifest")
	}
	if m.FormatVersion == "" {
		m.FormatVersion = pkg.ManifestFormatVersion
	}
	m.PackageName = pkgName

	dat, err := json.Marshal(m)
	if err != nil {
		panic(err)
	}

	return testutil.MakeZip(map[string]string{pkg.ManifestName: string(dat)})
}

func TestMetadataFetching(t *testing.T) {
	t.Parallel()

	_, _, as := testutil.TestingContext(
		authtest.MockMembership("user:prefixes-viewer@google.com", prefixcfg.DefaultGlobalGroups().AclViewerGroup),
		authtest.MockPermission("user:realm-viewer@example.com", "project:realm", perm.ReadLegacyRoles.Perm()),
	)

	meta := testutil.MetadataStore{}

	// ACL.
	rootMeta := meta.Populate("", &repopb.PrefixMetadata{
		Acls: []*repopb.PrefixMetadata_ACL{
			{
				Role:       repopb.Role_OWNER,
				Principals: []string{"user:admin@google.com"},
			},
		},
	})
	topMeta := meta.Populate("a", &repopb.PrefixMetadata{
		Acls: []*repopb.PrefixMetadata_ACL{
			{
				Role:       repopb.Role_OWNER,
				Principals: []string{"user:top-owner@google.com"},
			},
		},
	})

	// The metadata to be fetched.
	leafMeta := meta.Populate("a/b/c/d", &repopb.PrefixMetadata{
		UpdateUser: "user:someone@google.com",
	})

	impl := newMockImpl(&meta, nil)
	impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
		return &prefixcfg.Entry{
			Global: prefixcfg.DefaultGlobalGroups(),
			Service: &prefixcfg.ServiceEntry{
				EnableLegacyAclFallback: true,
			},
			Realm: "project:realm",
		}, nil
	}

	callGet := func(prefix string, user identity.Identity) (*repopb.PrefixMetadata, error) {
		return impl.GetPrefixMetadata(as(user.Email()), &repopb.PrefixRequest{Prefix: prefix})
	}

	callGetInherited := func(prefix string, user identity.Identity) ([]*repopb.PrefixMetadata, error) {
		resp, err := impl.GetInheritedPrefixMetadata(as(user.Email()), &repopb.PrefixRequest{Prefix: prefix})
		if err != nil {
			return nil, err
		}
		return resp.PerPrefixMetadata, nil
	}

	t.Run("GetPrefixMetadata happy path", func(t *testing.T) {
		resp, err := callGet("a/b/c/d", "user:top-owner@google.com")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(leafMeta))
	})

	t.Run("GetPrefixMetadata happy path via global group", func(t *testing.T) {
		resp, err := callGet("a/b/c/d", "user:prefixes-viewer@google.com")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(leafMeta))
	})

	t.Run("GetPrefixMetadata happy path via realm permission", func(t *testing.T) {
		resp, err := callGet("a/b/c/d", "user:realm-viewer@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(leafMeta))
	})

	t.Run("GetInheritedPrefixMetadata happy path", func(t *testing.T) {
		resp, err := callGetInherited("a/b/c/d", "user:top-owner@google.com")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match([]*repopb.PrefixMetadata{rootMeta, topMeta, leafMeta}))
	})

	t.Run("GetInheritedPrefixMetadata happy path via global group", func(t *testing.T) {
		resp, err := callGetInherited("a/b/c/d", "user:prefixes-viewer@google.com")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match([]*repopb.PrefixMetadata{rootMeta, topMeta, leafMeta}))
	})

	t.Run("GetInheritedPrefixMetadata happy path via realm permission", func(t *testing.T) {
		resp, err := callGetInherited("a/b/c/d", "user:realm-viewer@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match([]*repopb.PrefixMetadata{rootMeta, topMeta, leafMeta}))
	})

	t.Run("GetPrefixMetadata bad prefix", func(t *testing.T) {
		resp, err := callGet("a//", "user:top-owner@google.com")
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, resp, should.BeNil)
	})

	t.Run("GetInheritedPrefixMetadata bad prefix", func(t *testing.T) {
		resp, err := callGetInherited("a//", "user:top-owner@google.com")
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, resp, should.BeNil)
	})

	t.Run("GetPrefixMetadata no metadata, caller has access", func(t *testing.T) {
		resp, err := callGet("a/b", "user:top-owner@google.com")
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, resp, should.BeNil)
	})

	t.Run("GetInheritedPrefixMetadata no metadata, caller has access", func(t *testing.T) {
		resp, err := callGetInherited("a/b", "user:top-owner@google.com")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match([]*repopb.PrefixMetadata{rootMeta, topMeta}))
	})

	t.Run("GetPrefixMetadata no metadata, caller has no access", func(t *testing.T) {
		resp, err := callGet("a/b", "user:someone-else@google.com")
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, resp, should.BeNil)
		// Existing metadata that the caller has no access to produces same error,
		// so unauthorized callers can't easily distinguish between the two.
		resp, err = callGet("a/b/c/d", "user:someone-else@google.com")
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, resp, should.BeNil)
		// Same for completely unknown prefix.
		resp, err = callGet("zzz", "user:someone-else@google.com")
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, resp, should.BeNil)
	})

	t.Run("GetInheritedPrefixMetadata no metadata, caller has no access", func(t *testing.T) {
		resp, err := callGetInherited("a/b", "user:someone-else@google.com")
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, resp, should.BeNil)
		// Existing metadata that the caller has no access to produces same error,
		// so unauthorized callers can't easily distinguish between the two.
		resp, err = callGetInherited("a/b/c/d", "user:someone-else@google.com")
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, resp, should.BeNil)
		// Same for completely unknown prefix.
		resp, err = callGetInherited("zzz", "user:someone-else@google.com")
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, resp, should.BeNil)
	})
}

func TestMetadataUpdating(t *testing.T) {
	t.Parallel()

	type fixture struct {
		ctx        context.Context
		tc         interface{ Add(time.Duration) }
		meta       *testutil.MetadataStore
		impl       *repoImpl
		callUpdate func(user identity.Identity, m *repopb.PrefixMetadata) (*repopb.PrefixMetadata, error)
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, tc, as := testutil.TestingContext(
			authtest.MockPermission("user:realm-diagnose@google.com", "project:realm", perm.DiagnoseACL.Perm()),
		)

		meta := &testutil.MetadataStore{}

		// ACL.
		meta.Populate("", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_OWNER,
					Principals: []string{"user:admin@google.com"},
				},
			},
		})
		meta.Populate("a", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_OWNER,
					Principals: []string{"user:top-owner@google.com"},
				},
			},
		})

		impl := newMockImpl(meta, nil)

		callUpdate := func(user identity.Identity, m *repopb.PrefixMetadata) (md *repopb.PrefixMetadata, err error) {
			err = datastore.RunInTransaction(as(user.Email()), func(ctx context.Context) (err error) {
				md, err = impl.UpdatePrefixMetadata(ctx, m)
				return
			}, nil)
			return
		}

		return &fixture{
			ctx:        ctx,
			tc:         tc,
			meta:       meta,
			impl:       impl,
			callUpdate: callUpdate,
		}
	}

	t.Run("Happy path", func(t *testing.T) {
		f := setup(t)

		// Create new metadata entry.
		meta, err := f.callUpdate("user:top-owner@google.com", &repopb.PrefixMetadata{
			Prefix:     "a/b/",
			UpdateTime: timestamppb.New(time.Unix(10000, 0)), // should be overwritten
			UpdateUser: "user:zzz@google.com",                // should be overwritten
			Acls: []*repopb.PrefixMetadata_ACL{
				{Role: repopb.Role_READER, Principals: []string{"user:reader@example.com"}},
			},
		})
		assert.Loosely(t, err, should.BeNil)

		expected := &repopb.PrefixMetadata{
			Prefix:      "a/b",
			Fingerprint: "NKnSLux04lkv5WDj-g_Pq5O0FfA",
			UpdateTime:  timestamppb.New(testutil.TestTime),
			UpdateUser:  "user:top-owner@google.com",
			Acls: []*repopb.PrefixMetadata_ACL{
				{Role: repopb.Role_READER, Principals: []string{"user:reader@example.com"}},
			},
		}
		assert.Loosely(t, meta, should.Match(expected))

		// Update it a bit later.
		f.tc.Add(time.Hour)
		updated := proto.Clone(expected).(*repopb.PrefixMetadata)
		updated.Acls = nil
		meta, err = f.callUpdate("user:top-owner@google.com", updated)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, meta, should.Match(&repopb.PrefixMetadata{
			Prefix:      "a/b",
			Fingerprint: "kjA5UjtMyaRQ6VCWbbAaFs0BGvA",
			UpdateTime:  timestamppb.New(testutil.TestTime.Add(time.Hour)),
			UpdateUser:  "user:top-owner@google.com",
		}))

		// Have these in the event log as well.
		datastore.GetTestable(f.ctx).CatchupIndexes()
		ev, err := model.QueryEvents(f.ctx, model.NewEventsQuery())
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, ev, should.Match([]*repopb.Event{
			{
				Kind:    repopb.EventKind_PREFIX_ACL_CHANGED,
				Package: "a/b",
				Who:     "user:top-owner@google.com",
				When:    timestamppb.New(testutil.TestTime.Add(time.Hour)),
				RevokedRole: []*repopb.PrefixMetadata_ACL{
					{Role: repopb.Role_READER, Principals: []string{"user:reader@example.com"}},
				},
			},
			{
				Kind:    repopb.EventKind_PREFIX_ACL_CHANGED,
				Package: "a/b",
				Who:     "user:top-owner@google.com",
				When:    timestamppb.New(testutil.TestTime),
				GrantedRole: []*repopb.PrefixMetadata_ACL{
					{Role: repopb.Role_READER, Principals: []string{"user:reader@example.com"}},
				},
			},
		}))
	})

	t.Run("Validation works", func(t *testing.T) {
		f := setup(t)

		meta, err := f.callUpdate("user:top-owner@google.com", &repopb.PrefixMetadata{
			Prefix: "a/b//",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, meta, should.BeNil)

		meta, err = f.callUpdate("user:top-owner@google.com", &repopb.PrefixMetadata{
			Prefix: "a/b",
			Acls: []*repopb.PrefixMetadata_ACL{
				{Role: repopb.Role_READER, Principals: []string{"huh?"}},
			},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, meta, should.BeNil)
	})

	t.Run("ACLs work", func(t *testing.T) {
		f := setup(t)

		meta, err := f.callUpdate("user:unknown@google.com", &repopb.PrefixMetadata{
			Prefix: "a/b",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, meta, should.BeNil)

		// Same as completely unknown prefix.
		meta, err = f.callUpdate("user:unknown@google.com", &repopb.PrefixMetadata{
			Prefix: "zzz",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, meta, should.BeNil)
	})

	t.Run("Legacy ACL fallback disabled", func(t *testing.T) {
		f := setup(t)

		f.impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global:  prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{},
				Realm:   "project:realm",
			}, nil
		}
		// Revoked legacy owner without realm diagnoseACL gets generic error.
		meta, err := f.callUpdate("user:top-owner@google.com", &repopb.PrefixMetadata{
			Prefix: "a/b",
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, `prefix "a/b" doesn't exist or "user:top-owner@google.com" is not allowed to see it`)
		assert.Loosely(t, meta, should.BeNil)

		// Caller with diagnoseACL sees that legacy ACLs are disabled.
		meta, err = f.callUpdate("user:realm-diagnose@google.com", &repopb.PrefixMetadata{
			Prefix: "a/b",
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, `prefix "a/b" has legacy ACL setting disabled`)
		assert.Loosely(t, meta, should.BeNil)
	})

	t.Run("Deleted concurrently", func(t *testing.T) {
		f := setup(t)

		m := f.meta.Populate("a/b", &repopb.PrefixMetadata{
			UpdateUser: "user:someone@google.com",
		})
		f.meta.Purge("a/b")

		// If the caller is a prefix owner, they see NotFound.
		meta, err := f.callUpdate("user:top-owner@google.com", m)
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, meta, should.BeNil)

		// Other callers just see regular PermissionDenined.
		meta, err = f.callUpdate("user:unknown@google.com", m)
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, meta, should.BeNil)
	})

	t.Run("Creating existing", func(t *testing.T) {
		f := setup(t)

		m := f.meta.Populate("a/b", &repopb.PrefixMetadata{
			UpdateUser: "user:someone@google.com",
		})

		m.Fingerprint = "" // indicates the caller is expecting to create a new one
		meta, err := f.callUpdate("user:top-owner@google.com", m)
		assert.Loosely(t, status.Code(err), should.Equal(codes.AlreadyExists))
		assert.Loosely(t, meta, should.BeNil)
	})

	t.Run("Changed midway", func(t *testing.T) {
		f := setup(t)

		m := f.meta.Populate("a/b", &repopb.PrefixMetadata{
			UpdateUser: "user:someone@google.com",
		})

		// Someone comes and updates it.
		updated, err := f.callUpdate("user:top-owner@google.com", m)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, updated.Fingerprint, should.NotEqual(m.Fingerprint))

		// Trying to do it again fails, 'm' is stale now.
		_, err = f.callUpdate("user:top-owner@google.com", m)
		assert.Loosely(t, status.Code(err), should.Equal(codes.FailedPrecondition))
	})
}

func TestGetRolesInPrefixOnBehalfOf(t *testing.T) {
	t.Parallel()

	rootCtx, _, _ := testutil.TestingContext()

	meta := testutil.MetadataStore{}

	meta.Populate("", &repopb.PrefixMetadata{
		Acls: []*repopb.PrefixMetadata_ACL{
			{
				Role:       repopb.Role_OWNER,
				Principals: []string{"user:admin@google.com"},
			},
		},
	})
	meta.Populate("a", &repopb.PrefixMetadata{
		Acls: []*repopb.PrefixMetadata_ACL{
			{
				Role:       repopb.Role_WRITER,
				Principals: []string{"user:writer@google.com"},
			},
		},
	})

	impl := newMockImpl(&meta, nil)
	impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
		return &prefixcfg.Entry{
			Global: prefixcfg.DefaultGlobalGroups(),
			Service: &prefixcfg.ServiceEntry{
				EnableLegacyAclFallback: true,
			},
			Realm: "project:realm",
		}, nil
	}

	call := func(prefix string, user identity.Identity, callerIsPrefixViewer bool, mocks ...authtest.MockedDatum) (*repopb.RolesInPrefixResponse, error) {
		caller := identity.Identity("user:roles-caller@google.com")
		if callerIsPrefixViewer {
			mocks = append(mocks, authtest.MockMembership(caller, prefixcfg.DefaultGlobalGroups().AclViewerGroup))
		}
		return impl.GetRolesInPrefixOnBehalfOf(auth.WithState(rootCtx, &authtest.FakeState{
			Identity: caller,
			FakeDB:   authtest.NewFakeDB(mocks...),
		}), &repopb.PrefixRequestOnBehalfOf{Identity: string(user), PrefixRequest: &repopb.PrefixRequest{Prefix: prefix}})
	}

	t.Run("Happy path", func(t *testing.T) {
		resp, err := call("a/b/c/d", "user:writer@google.com", true)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(&repopb.RolesInPrefixResponse{
			Roles: []*repopb.RolesInPrefixResponse_RoleInPrefix{
				{Role: repopb.Role_READER, Prefix: "a"},
				{Role: repopb.Role_WRITER, Prefix: "a"},
			},
		}))
	})

	t.Run("Happy path via realm permission", func(t *testing.T) {
		resp, err := call(
			"a/b/c/d", "user:writer@google.com", false,
			authtest.MockPermission("user:roles-caller@google.com", "project:realm", perm.ReadLegacyRoles.Perm()),
		)
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.RolesInPrefixResponse{
			Roles: []*repopb.RolesInPrefixResponse_RoleInPrefix{
				{Role: repopb.Role_READER, Prefix: "a"},
				{Role: repopb.Role_WRITER, Prefix: "a"},
			},
		}))
	})

	t.Run("Anonymous", func(t *testing.T) {
		resp, err := call("a/b/c/d", "anonymous:anonymous", true)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(&repopb.RolesInPrefixResponse{}))
	})

	t.Run("Admin", func(t *testing.T) {
		resp, err := call("a/b/c/d", "user:admin@google.com", true)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(&repopb.RolesInPrefixResponse{
			Roles: []*repopb.RolesInPrefixResponse_RoleInPrefix{
				{Role: repopb.Role_READER},
				{Role: repopb.Role_WRITER},
				{Role: repopb.Role_OWNER},
			},
		}))
	})

	t.Run("Bad prefix", func(t *testing.T) {
		_, err := call("///", "user:writer@google.com", true)
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("bad 'prefix'"))
	})

	t.Run("Not prefix viewer", func(t *testing.T) {
		_, err := call("a/b/c/d", "user:writer@google.com", false)
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
	})

	t.Run("Disallowed identity types", func(t *testing.T) {
		for _, kind := range []identity.Kind{identity.Bot, identity.Project, identity.Service} {
			ident, err := identity.MakeIdentity(string(kind) + ":somevalue")
			assert.Loosely(t, err, should.BeNil)

			_, err = call("a/b/c/d", ident, true)
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		}
	})
}

func TestGetRolesInPrefix(t *testing.T) {
	t.Parallel()

	rootCtx, _, _ := testutil.TestingContext()

	meta := testutil.MetadataStore{}

	meta.Populate("", &repopb.PrefixMetadata{
		Acls: []*repopb.PrefixMetadata_ACL{
			{
				Role:       repopb.Role_OWNER,
				Principals: []string{"user:admin@google.com"},
			},
		},
	})
	meta.Populate("a", &repopb.PrefixMetadata{
		Acls: []*repopb.PrefixMetadata_ACL{
			{
				Role:       repopb.Role_WRITER,
				Principals: []string{"user:writer@google.com"},
			},
		},
	})

	impl := newMockImpl(&meta, nil)

	call := func(prefix string, user identity.Identity) (*repopb.RolesInPrefixResponse, error) {
		return impl.GetRolesInPrefix(auth.WithState(rootCtx, &authtest.FakeState{
			Identity: user,
			FakeDB:   authtest.NewFakeDB(),
		}), &repopb.PrefixRequest{Prefix: prefix})
	}

	t.Run("Happy path", func(t *testing.T) {
		resp, err := call("a/b/c/d", "user:writer@google.com")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(&repopb.RolesInPrefixResponse{
			Roles: []*repopb.RolesInPrefixResponse_RoleInPrefix{
				{Role: repopb.Role_READER, Prefix: "a"},
				{Role: repopb.Role_WRITER, Prefix: "a"},
			},
		}))
	})

	t.Run("Anonymous", func(t *testing.T) {
		resp, err := call("a/b/c/d", "anonymous:anonymous")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(&repopb.RolesInPrefixResponse{}))
	})

	t.Run("Admin", func(t *testing.T) {
		resp, err := call("a/b/c/d", "user:admin@google.com")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(&repopb.RolesInPrefixResponse{
			Roles: []*repopb.RolesInPrefixResponse_RoleInPrefix{
				{Role: repopb.Role_READER},
				{Role: repopb.Role_WRITER},
				{Role: repopb.Role_OWNER},
			},
		}))
	})

	t.Run("Bad prefix", func(t *testing.T) {
		_, err := call("///", "user:writer@google.com")
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("bad 'prefix'"))
	})

	t.Run("Overly long or deep prefix", func(t *testing.T) {
		_, err := call(strings.Repeat("a", common.MaxPackageNameLen+1), "anonymous:anonymous")
		assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		assert.ErrIsLike(t, err, "too long")

		_, err = call(strings.Repeat("a/", common.MaxPackageNameComponents)+"a", "anonymous:anonymous")
		assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		assert.ErrIsLike(t, err, "too many path components")
	})
}

func TestGetPermissions(t *testing.T) {
	t.Parallel()

	type fixture struct {
		countedMeta *countingMetadataStore
		impl        *repoImpl
		call        func(prefix string, user identity.Identity, mocks ...authtest.MockedDatum) (*repopb.Permissions, error)
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		rootCtx, _, _ := testutil.TestingContext()

		meta := testutil.MetadataStore{}
		meta.Populate("", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_OWNER,
					Principals: []string{"user:admin@google.com"},
				},
			},
		})
		meta.Populate("a", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_WRITER,
					Principals: []string{"user:writer@google.com"},
				},
			},
		})

		countedMeta := &countingMetadataStore{MetadataStore: &meta}
		impl := newMockImpl(&meta, nil)
		impl.meta = countedMeta
		impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					OwningLuciProject:       "project",
					EnableLegacyAclFallback: true,
				},
				Realm: "project:realm",
			}, nil
		}

		call := func(prefix string, user identity.Identity, mocks ...authtest.MockedDatum) (*repopb.Permissions, error) {
			return impl.GetPermissions(auth.WithState(rootCtx, &authtest.FakeState{
				Identity: user,
				FakeDB:   authtest.NewFakeDB(mocks...),
			}), &repopb.PrefixRequest{Prefix: prefix})
		}

		return &fixture{
			countedMeta: countedMeta,
			impl:        impl,
			call:        call,
		}
	}

	grantsForLegacy := func(maxRole repopb.Role) map[string]*repopb.Permissions_Grant {
		ret := make(map[string]*repopb.Permissions_Grant)
		for p := range perm.AllPermissionsSet() {
			if p.Role() != repopb.Role_ROLE_UNSPECIFIED && p.Role() <= maxRole {
				ret[p.Perm().Name()] = &repopb.Permissions_Grant{
					Source: &repopb.Permissions_Grant_LegacyRole{LegacyRole: true},
				}
			}
		}
		return ret
	}

	t.Run("Legacy ACL fallback enabled", func(t *testing.T) {
		f := setup(t)

		// Legacy WRITER implies READER (and therefore DiagnoseACL), so
		// OwningLuciProject, Realm, and grant sources are populated.
		resp, err := f.call("a/b/c/d/", "user:writer@google.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.Permissions{
			OwningLuciProject: "project",
			Realm:             "project:realm",
			Grants:            grantsForLegacy(repopb.Role_WRITER),
		}))

		// Legacy OWNER at root prefix.
		resp, err = f.call("", "user:admin@google.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.Permissions{
			OwningLuciProject: "project",
			Realm:             "project:realm",
			Grants:            grantsForLegacy(repopb.Role_OWNER),
		}))

		// Anonymous without permissions gets empty response and no config details.
		resp, err = f.call("a/b/c/d", "anonymous:anonymous")
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.Permissions{}))
	})

	t.Run("Realm permissions with legacy fallback disabled", func(t *testing.T) {
		f := setup(t)

		f.impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					OwningLuciProject:       "project",
					EnableLegacyAclFallback: false,
				},
				Realm: "project:realm",
			}, nil
		}

		// Caller with DiagnoseACL, unconditional DetachRef, and conditional WriteRef:
		// conditional WriteRef is absent because permissions are checked unconditionally.
		resp, err := f.call(
			"a/b/c/d", "user:writer@google.com",
			authtest.MockPermission("user:writer@google.com", "project:realm", perm.DiagnoseACL.Perm()),
			authtest.MockPermission("user:writer@google.com", "project:realm", perm.DetachRef.Perm()),
			authtest.MockPermission(
				"user:writer@google.com", "project:realm", perm.WriteRef.Perm(),
				authtest.RestrictAttribute("cipd.package.refName", "latest"),
			),
		)
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.Permissions{
			OwningLuciProject:       "project",
			Realm:                   "project:realm",
			LegacyAclsDisabled:      true,
			LegacyAclWritesDisabled: true,
			Grants: map[string]*repopb.Permissions_Grant{
				perm.DiagnoseACL.Perm().Name(): {Source: &repopb.Permissions_Grant_Realm{Realm: "project:realm"}},
				perm.DetachRef.Perm().Name():   {Source: &repopb.Permissions_Grant_Realm{Realm: "project:realm"}},
			},
		}))

		// Caller with read permissions but without DiagnoseACL gets empty Grant
		// values (origin redacted) and none of OwningLuciProject, Realm, or
		// LegacyAclsDisabled.
		resp, err = f.call(
			"a/b/c/d", "user:reader@example.com",
			authtest.MockPermission("user:reader@example.com", "project:realm", perm.ListInstances.Perm()),
			authtest.MockPermission("user:reader@example.com", "project:realm", perm.ReadInstanceData.Perm()),
		)
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.Permissions{
			Grants: map[string]*repopb.Permissions_Grant{
				perm.ListInstances.Perm().Name():    {},
				perm.ReadInstanceData.Perm().Name(): {},
			},
		}))

		// Caller in PrefixesViewers special group gets DiagnoseACL + ReadLegacyRoles
		// and config details even when legacy ACLs are disabled.
		resp, err = f.call(
			"a/b/c/d", "user:viewer@example.com",
			authtest.MockMembership("user:viewer@example.com", prefixcfg.DefaultGlobalGroups().AclViewerGroup),
		)
		assert.NoErr(t, err)
		diagGroup := prefixcfg.DefaultGlobalGroups().AclViewerGroup
		assert.Loosely(t, resp, should.Match(&repopb.Permissions{
			OwningLuciProject:       "project",
			Realm:                   "project:realm",
			LegacyAclsDisabled:      true,
			LegacyAclWritesDisabled: true,
			Grants: map[string]*repopb.Permissions_Grant{
				perm.DiagnoseACL.Perm().Name():     {Source: &repopb.Permissions_Grant_GlobalGroup{GlobalGroup: diagGroup}},
				perm.ReadLegacyRoles.Perm().Name(): {Source: &repopb.Permissions_Grant_GlobalGroup{GlobalGroup: diagGroup}},
			},
		}))

		// Legacy metadata is never fetched when fallback is disabled.
		assert.That(t, f.countedMeta.getCalls.Load(), should.Equal(int64(0)))
	})

	t.Run("AllowWritersFromRegexp policy", func(t *testing.T) {
		f := setup(t)

		f.impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					OwningLuciProject:       "project",
					EnableLegacyAclFallback: false,
					AllowWritersFromRegexp:  []*regexp.Regexp{regexp.MustCompile(`^allowed@example\.com$`)},
				},
				Realm: "project:realm",
			}, nil
		}

		// Blocked identity loses write, cleaner, and admin-group delete
		// permissions, but retains read permissions (with origins redacted since
		// caller lacks DiagnoseACL).
		resp, err := f.call(
			"a/b/c/d", "user:writer@google.com",
			authtest.MockPermission("user:writer@google.com", "project:realm", perm.ReadInstanceData.Perm()),
			authtest.MockPermission("user:writer@google.com", "project:realm", perm.WriteRef.Perm()),
			authtest.MockMembership("user:writer@google.com", rpcacl.AdminGroup),
		)
		assert.NoErr(t, err)
		wantBlocked := make(map[string]*repopb.Permissions_Grant)
		for p := range perm.AllPermissionsSet() {
			if p.Role() == repopb.Role_READER && p != perm.DiagnoseACL {
				wantBlocked[p.Perm().Name()] = &repopb.Permissions_Grant{}
			}
		}
		assert.Loosely(t, resp, should.Match(&repopb.Permissions{
			Grants: wantBlocked,
		}))

		// Allowed identity retains realm and global reader/cleaner/writer/delete
		// permissions.
		resp, err = f.call(
			"a/b/c/d", "user:allowed@example.com",
			authtest.MockPermission("user:allowed@example.com", "project:realm", perm.DiagnoseACL.Perm()),
			authtest.MockPermission("user:allowed@example.com", "project:realm", perm.WriteRef.Perm()),
			authtest.MockMembership("user:allowed@example.com", rpcacl.AdminGroup),
		)
		assert.NoErr(t, err)
		wantAllowed := make(map[string]*repopb.Permissions_Grant, len(perm.AllPermissions)-1)
		for p := range perm.AllPermissionsSet() {
			switch p {
			case perm.ReadLegacyRoles:
				continue
			case perm.DiagnoseACL:
				wantAllowed[p.Perm().Name()] = &repopb.Permissions_Grant{
					Source: &repopb.Permissions_Grant_Realm{Realm: "project:realm"},
				}
			default:
				wantAllowed[p.Perm().Name()] = &repopb.Permissions_Grant{
					Source: &repopb.Permissions_Grant_GlobalGroup{GlobalGroup: rpcacl.AdminGroup},
				}
			}
		}
		assert.Loosely(t, resp, should.Match(&repopb.Permissions{
			OwningLuciProject:       "project",
			Realm:                   "project:realm",
			LegacyAclsDisabled:      true,
			LegacyAclWritesDisabled: true,
			Grants:                  wantAllowed,
		}))
	})

	t.Run("Legacy ACL writes disabled", func(t *testing.T) {
		f := setup(t)

		f.impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					OwningLuciProject:       "project",
					EnableLegacyAclFallback: true,
					DisableLegacyAclWrite:   true,
				},
				Realm: "project:realm",
			}, nil
		}

		// Caller with DiagnoseACL sees LegacyAclWritesDisabled while fallback
		// remains enabled.
		resp, err := f.call("a/b/c/d", "user:writer@google.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.Permissions{
			OwningLuciProject:       "project",
			Realm:                   "project:realm",
			LegacyAclsDisabled:      false,
			LegacyAclWritesDisabled: true,
			Grants:                  grantsForLegacy(repopb.Role_WRITER),
		}))

		// Caller without DiagnoseACL does not see LegacyAclWritesDisabled.
		resp, err = f.call(
			"a/b/c/d", "user:reader@example.com",
			authtest.MockPermission("user:reader@example.com", "project:realm", perm.ListInstances.Perm()),
		)
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.Permissions{
			Grants: map[string]*repopb.Permissions_Grant{
				perm.ListInstances.Perm().Name(): {},
			},
		}))
	})

	t.Run("Errors", func(t *testing.T) {
		t.Run("Bad prefix", func(t *testing.T) {
			f := setup(t)
			_, err := f.call("///", "user:writer@google.com")
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.ErrIsLike(t, err, "bad 'prefix'")
		})

		t.Run("lookupPrefixCfg error", func(t *testing.T) {
			f := setup(t)
			f.impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
				return nil, errors.New("cfg lookup boom")
			}
			_, err := f.call("a/b", "user:writer@google.com")
			assert.ErrIsLike(t, err, "cfg lookup boom")
		})

		t.Run("GetMetadata error", func(t *testing.T) {
			f := setup(t)
			f.countedMeta.getErr = errors.New("meta get boom")
			_, err := f.call("a/b", "user:writer@google.com")
			assert.ErrIsLike(t, err, "meta get boom")
		})
	})
}

////////////////////////////////////////////////////////////////////////////////
// Prefix listing.

type countingMetadataStore struct {
	*testutil.MetadataStore
	getCalls   atomic.Int64
	getErr     error
	visitCalls int
	visitErr   error
}

func (c *countingMetadataStore) GetMetadata(ctx context.Context, prefix string) ([]*repopb.PrefixMetadata, error) {
	c.getCalls.Add(1)
	if c.getErr != nil {
		return nil, c.getErr
	}
	return c.MetadataStore.GetMetadata(ctx, prefix)
}

func (c *countingMetadataStore) VisitMetadata(ctx context.Context, prefix string, cb metadata.Visitor) error {
	c.visitCalls++
	if c.visitErr != nil {
		return c.visitErr
	}
	return c.MetadataStore.VisitMetadata(ctx, prefix, cb)
}

func TestListPrefix(t *testing.T) {
	t.Parallel()

	type fixture struct {
		as   func(string) context.Context
		meta *testutil.MetadataStore
		impl *repoImpl
		call func(prefix string, recursive, hidden bool, user identity.Identity) (*repopb.ListPrefixResponse, error)
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _, as := testutil.TestingContext(
			authtest.MockMembership("user:prefixes-viewer@example.com", prefixcfg.DefaultGlobalGroups().AclViewerGroup),
			authtest.MockMembership("user:global-reader@example.com", "custom-global-readers"),
			authtest.MockPermission("user:realm-reader@example.com", "proj:public", perm.ListInstances.Perm()),
		)

		meta := &testutil.MetadataStore{}

		meta.Populate("", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_OWNER,
					Principals: []string{"user:admin@google.com"},
				},
			},
		})
		meta.Populate("1/a", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_READER,
					Principals: []string{"user:reader@example.com"},
				},
			},
		})
		meta.Populate("6", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_READER,
					Principals: []string{"user:reader@example.com"},
				},
			},
		})
		meta.Populate("7", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_READER,
					Principals: []string{"user:reader@example.com"},
				},
			},
		})

		impl := newMockImpl(meta, nil)

		call := func(prefix string, recursive, hidden bool, user identity.Identity) (*repopb.ListPrefixResponse, error) {
			return impl.ListPrefix(as(user.Email()), &repopb.ListPrefixRequest{
				Prefix:        prefix,
				Recursive:     recursive,
				IncludeHidden: hidden,
			})
		}

		const hidden = true
		const visible = false
		mk := func(name string, hidden bool) {
			t.Helper()
			assert.Loosely(t, datastore.Put(ctx, &model.Package{
				Name:   name,
				Hidden: hidden,
			}), should.BeNil)
		}

		// Note: "1" is both a package and a prefix, this is allowed.
		mk("1", visible)
		mk("1/a", visible) // note: readable to reader@...
		mk("1/b", visible)
		mk("1/c", hidden)
		mk("1/d/a", hidden)
		mk("1/a/b", visible)   // note: readable to reader@...
		mk("1/a/b/c", visible) // note: readable to reader@...
		mk("1/a/c", hidden)    // note: readable to reader@...
		mk("2/a/b/c", visible)
		mk("3", visible)
		mk("4", hidden)
		mk("5/a/b", hidden)
		mk("6", hidden)      // note: readable to reader@...
		mk("6/a/b", visible) // note: readable to reader@...
		mk("7/a", hidden)    // note: readable to reader@...
		datastore.GetTestable(ctx).CatchupIndexes()

		return &fixture{
			as:   as,
			meta: meta,
			impl: impl,
			call: call,
		}
	}

	// Note about the test cases names below:
	//  * "Full" means there are no ACL restriction.
	//  * "Restricted" means some results are filtered out by ACLs.
	//  * "Root" means listing root of the repo.
	//  * "Non-root" means listing some prefix.
	//  * "Recursive" is obvious.
	//  * "Non-recursive" is also obvious.
	//  * "Including hidden" means results includes hidden packages.
	//  * "Visible only" means results includes only non-hidden packages.
	//
	// This 4 test dimensions => 16 test cases.

	t.Run("Full listing", func(t *testing.T) {
		f := setup(t)

		t.Run("Root recursive (including hidden)", func(t *testing.T) {
			resp, err := f.call("", true, true, "user:admin@google.com")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp.Packages, should.Match([]string{
				"1", "1/a", "1/a/b", "1/a/b/c", "1/a/c", "1/b", "1/c", "1/d/a",
				"2/a/b/c", "3", "4", "5/a/b", "6", "6/a/b", "7/a",
			}))
			assert.Loosely(t, resp.Prefixes, should.Match([]string{
				"1", "1/a", "1/a/b", "1/d", "2", "2/a", "2/a/b", "5", "5/a",
				"6", "6/a", "7",
			}))
		})

		t.Run("Root recursive (visible only)", func(t *testing.T) {
			resp, err := f.call("", true, false, "user:admin@google.com")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp.Packages, should.Match([]string{
				"1", "1/a", "1/a/b", "1/a/b/c", "1/b", "2/a/b/c", "3", "6/a/b",
			}))
			assert.Loosely(t, resp.Prefixes, should.Match([]string{
				"1", "1/a", "1/a/b", "2", "2/a", "2/a/b", "6", "6/a",
			}))
		})

		t.Run("Root non-recursive (including hidden)", func(t *testing.T) {
			resp, err := f.call("", false, true, "user:admin@google.com")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp.Packages, should.Match([]string{"1", "3", "4", "6"}))
			assert.Loosely(t, resp.Prefixes, should.Match([]string{"1", "2", "5", "6", "7"}))
		})

		t.Run("Root non-recursive (visible only)", func(t *testing.T) {
			resp, err := f.call("", false, false, "user:admin@google.com")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp.Packages, should.Match([]string{"1", "3"}))
			assert.Loosely(t, resp.Prefixes, should.Match([]string{"1", "2", "6"}))
		})

		t.Run("Non-root recursive (including hidden)", func(t *testing.T) {
			resp, err := f.call("1", true, true, "user:admin@google.com")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp.Packages, should.Match([]string{
				"1/a", "1/a/b", "1/a/b/c", "1/a/c", "1/b", "1/c", "1/d/a",
			}))
			assert.Loosely(t, resp.Prefixes, should.Match([]string{"1/a", "1/a/b", "1/d"}))
		})

		t.Run("Non-root recursive (visible only)", func(t *testing.T) {
			resp, err := f.call("1", true, false, "user:admin@google.com")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp.Packages, should.Match([]string{
				"1/a", "1/a/b", "1/a/b/c", "1/b",
			}))
			assert.Loosely(t, resp.Prefixes, should.Match([]string{"1/a", "1/a/b"}))
		})
	})

	t.Run("Restricted listing", func(t *testing.T) {
		f := setup(t)

		t.Run("Root recursive (including hidden)", func(t *testing.T) {
			resp, err := f.call("", true, true, "user:reader@example.com")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp.Packages, should.Match([]string{
				"1/a", "1/a/b", "1/a/b/c", "1/a/c", "6", "6/a/b", "7/a",
			}))
			assert.Loosely(t, resp.Prefixes, should.Match([]string{
				"1", "1/a", "1/a/b", "6", "6/a", "7",
			}))
		})

		t.Run("Root recursive (visible only)", func(t *testing.T) {
			resp, err := f.call("", true, false, "user:reader@example.com")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp.Packages, should.Match([]string{
				"1/a", "1/a/b", "1/a/b/c", "6/a/b",
			}))
			assert.Loosely(t, resp.Prefixes, should.Match([]string{
				"1", "1/a", "1/a/b", "6", "6/a",
			}))
		})

		t.Run("Root non-recursive (including hidden)", func(t *testing.T) {
			resp, err := f.call("", false, true, "user:reader@example.com")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp.Packages, should.Match([]string{"6"}))
			assert.Loosely(t, resp.Prefixes, should.Match([]string{"1", "6", "7"}))
		})

		t.Run("Root non-recursive (visible only)", func(t *testing.T) {
			resp, err := f.call("", false, false, "user:reader@example.com")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp.Packages, should.Match([]string(nil)))
			assert.Loosely(t, resp.Prefixes, should.Match([]string{"1", "6"}))
		})

		t.Run("Non-root recursive (including hidden)", func(t *testing.T) {
			resp, err := f.call("1", true, true, "user:reader@example.com")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp.Packages, should.Match([]string{
				"1/a", "1/a/b", "1/a/b/c", "1/a/c",
			}))
			assert.Loosely(t, resp.Prefixes, should.Match([]string{"1/a", "1/a/b"}))
		})

		t.Run("Non-root recursive (visible only)", func(t *testing.T) {
			resp, err := f.call("1", true, false, "user:reader@example.com")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp.Packages, should.Match([]string{
				"1/a", "1/a/b", "1/a/b/c",
			}))
			assert.Loosely(t, resp.Prefixes, should.Match([]string{"1/a", "1/a/b"}))
		})
	})

	t.Run("The package is not listed when listing its name directly", func(t *testing.T) {
		f := setup(t)
		resp, err := f.call("3", true, true, "user:admin@google.com")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp.Packages, should.HaveLength(0))
		assert.Loosely(t, resp.Prefixes, should.HaveLength(0))
	})

	t.Run("Realm permissions (legacy fallback disabled)", func(t *testing.T) {
		f := setup(t)
		noLegacy := &prefixcfg.ServiceEntry{EnableLegacyAclFallback: false}
		cfgTree := makeCfgTree(&prefixcfg.Entry{Service: noLegacy}, map[string]*prefixcfg.Entry{
			"1/a": {Service: noLegacy, Realm: "proj:public"},
			"6":   {Service: noLegacy, Realm: "proj:public"},
		})
		f.impl.walkPrefixCfg = mockWalkPrefixCfg(cfgTree)
		countedMeta := &countingMetadataStore{MetadataStore: f.meta}
		f.impl.meta = countedMeta

		// Legacy reader gets nothing when legacy fallback is disabled, without
		// touching legacy metadata.
		resp, err := f.call("", true, false, "user:reader@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.HaveLength(0))
		assert.Loosely(t, resp.Prefixes, should.HaveLength(0))
		assert.That(t, countedMeta.visitCalls, should.Equal(0))

		// PrefixesViewers does not grant ListPrefix access.
		resp, err = f.call("", true, false, "user:prefixes-viewer@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.HaveLength(0))
		assert.Loosely(t, resp.Prefixes, should.HaveLength(0))
		assert.That(t, countedMeta.visitCalls, should.Equal(0))

		// Realm reader sees "1/a" and "6" subtrees without touching metadata.
		resp, err = f.call("", true, false, "user:realm-reader@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.Match([]string{
			"1/a", "1/a/b", "1/a/b/c", "6/a/b",
		}))
		assert.Loosely(t, resp.Prefixes, should.Match([]string{
			"1", "1/a", "1/a/b", "6", "6/a",
		}))
		assert.That(t, countedMeta.visitCalls, should.Equal(0))
	})

	t.Run("Realm permissions skip metadata walk even with legacy fallback enabled", func(t *testing.T) {
		f := setup(t)
		withLegacy := &prefixcfg.ServiceEntry{EnableLegacyAclFallback: true}
		cfgTree := makeCfgTree(&prefixcfg.Entry{Service: withLegacy, Realm: "proj:public"}, nil)
		f.impl.walkPrefixCfg = mockWalkPrefixCfg(cfgTree)
		countedMeta := &countingMetadataStore{MetadataStore: f.meta}
		f.impl.meta = countedMeta

		resp, err := f.call("", true, false, "user:realm-reader@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.Match([]string{
			"1", "1/a", "1/a/b", "1/a/b/c", "1/b", "2/a/b/c", "3", "6/a/b",
		}))
		assert.That(t, countedMeta.visitCalls, should.Equal(0))
	})

	t.Run("Global ReaderGroup grants ListPrefix without metadata walk", func(t *testing.T) {
		f := setup(t)
		noLegacy := &prefixcfg.ServiceEntry{EnableLegacyAclFallback: false}
		customGlobal := &prefixcfg.GlobalGroups{ReaderGroup: "custom-global-readers"}
		cfgTree := makeCfgTree(&prefixcfg.Entry{Global: customGlobal, Service: noLegacy}, map[string]*prefixcfg.Entry{
			"1/a": {Global: customGlobal, Service: noLegacy, Realm: "proj:private"},
		})
		f.impl.walkPrefixCfg = mockWalkPrefixCfg(cfgTree)
		countedMeta := &countingMetadataStore{MetadataStore: f.meta}
		f.impl.meta = countedMeta

		resp, err := f.call("", true, false, "user:global-reader@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.Match([]string{
			"1", "1/a", "1/a/b", "1/a/b/c", "1/b", "2/a/b/c", "3", "6/a/b",
		}))
		assert.That(t, countedMeta.visitCalls, should.Equal(0))
	})

	t.Run("PrefixesViewers does not grant ListPrefix access with legacy fallback enabled", func(t *testing.T) {
		f := setup(t)
		resp, err := f.call("", true, true, "user:prefixes-viewer@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.HaveLength(0))
		assert.Loosely(t, resp.Prefixes, should.HaveLength(0))
	})

	t.Run("Non-monotonic visibility (visible -> hole -> visible)", func(t *testing.T) {
		f := setup(t)
		noLegacy := &prefixcfg.ServiceEntry{EnableLegacyAclFallback: false}
		cfgTree := makeCfgTree(&prefixcfg.Entry{Service: noLegacy, Realm: "proj:public"}, map[string]*prefixcfg.Entry{
			"1":       {Service: noLegacy, Realm: "proj:private"},
			"1/a":     {Service: noLegacy, Realm: "proj:private"},
			"1/a/b":   {Service: noLegacy, Realm: "proj:public"},
			"1/a/b/c": {Service: noLegacy, Realm: "proj:public"},
			"2":       {Service: noLegacy, Realm: "proj:private"},
		})
		f.impl.walkPrefixCfg = mockWalkPrefixCfg(cfgTree)

		// Root recursive.
		resp, err := f.call("", true, false, "user:realm-reader@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.Match([]string{
			"1/a/b", "1/a/b/c", "3", "6/a/b",
		}))
		assert.Loosely(t, resp.Prefixes, should.Match([]string{
			"1", "1/a", "1/a/b", "6", "6/a",
		}))

		regions, err := f.impl.visibleRegions(f.as("realm-reader@example.com"), "")
		assert.NoErr(t, err)
		assert.That(t, regions, should.Match([]visibleRegion{
			{path: "1/a/b"},
			{path: "", excludedPaths: []string{"1", "2"}},
		}))

		// Root non-recursive: package "1" is hidden by hole, prefix "1" surfaces
		// due to visible island "1/a/b", hole "2" is omitted.
		resp, err = f.call("", false, false, "user:realm-reader@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.Match([]string{"3"}))
		assert.Loosely(t, resp.Prefixes, should.Match([]string{"1", "6"}))

		// Non-root inside a hole (recursive and non-recursive).
		resp, err = f.call("1", true, false, "user:realm-reader@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.Match([]string{"1/a/b", "1/a/b/c"}))
		assert.Loosely(t, resp.Prefixes, should.Match([]string{"1/a", "1/a/b"}))

		resp, err = f.call("1", false, false, "user:realm-reader@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.HaveLength(0))
		assert.Loosely(t, resp.Prefixes, should.Match([]string{"1/a"}))

		// Non-root direct parent of visible island (non-recursive).
		resp, err = f.call("1/a", false, false, "user:realm-reader@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.Match([]string{"1/a/b"}))
		assert.Loosely(t, resp.Prefixes, should.Match([]string{"1/a/b"}))
	})

	t.Run("Legacy fallback disabled in subprefix carves a hole", func(t *testing.T) {
		f := setup(t)
		withLegacy := &prefixcfg.ServiceEntry{EnableLegacyAclFallback: true}
		noLegacy := &prefixcfg.ServiceEntry{EnableLegacyAclFallback: false}
		cfgTree := makeCfgTree(&prefixcfg.Entry{Service: withLegacy}, map[string]*prefixcfg.Entry{
			"1/a":     {Service: noLegacy, Realm: "proj:private"},
			"1/a/b/c": {Service: withLegacy},
		})
		f.impl.walkPrefixCfg = mockWalkPrefixCfg(cfgTree)

		// admin@google.com has legacy OWNER at "", which is blocked at "1/a"
		// (excluding "1/a" and "1/a/b") and re-enabled at "1/a/b/c".
		resp, err := f.call("", true, false, "user:admin@google.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.Match([]string{
			"1", "1/a/b/c", "1/b", "2/a/b/c", "3", "6/a/b",
		}))
		assert.Loosely(t, resp.Prefixes, should.Match([]string{
			"1", "1/a", "1/a/b", "2", "2/a", "2/a/b", "6", "6/a",
		}))

		// Non-root listing inheriting legacy OWNER from "" across a hole.
		resp, err = f.call("1", true, false, "user:admin@google.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.Match([]string{"1/a/b/c", "1/b"}))
		assert.Loosely(t, resp.Prefixes, should.Match([]string{"1/a", "1/a/b"}))

		// Non-root listing starting directly at the hole.
		resp, err = f.call("1/a", true, false, "user:admin@google.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.Match([]string{"1/a/b/c"}))
		assert.Loosely(t, resp.Prefixes, should.Match([]string{"1/a/b"}))
	})

	t.Run("Backtracking re-attaches lazily computed legacy reader tree on sibling branch", func(t *testing.T) {
		f := setup(t)
		f.meta.Populate("2/a/b", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_READER,
					Principals: []string{"user:reader@example.com"},
				},
			},
		})

		// Root has legacy fallback disabled so legacyReaderTree is NOT computed
		// or attached at root. Branch "1" triggers computeLegacyReaderTree and
		// discovers deeper "1/a". After backtracking to root (where the tracker
		// is still unbound), sibling branch "2" must re-attach the already
		// computed legacyReaderTree to discover deeper "2/a/b".
		withLegacy := &prefixcfg.ServiceEntry{EnableLegacyAclFallback: true}
		noLegacy := &prefixcfg.ServiceEntry{EnableLegacyAclFallback: false}
		cfgTree := makeCfgTree(&prefixcfg.Entry{Service: noLegacy}, map[string]*prefixcfg.Entry{
			"1": {Service: withLegacy},
			"2": {Service: withLegacy},
		})
		f.impl.walkPrefixCfg = mockWalkPrefixCfg(cfgTree)
		countedMeta := &countingMetadataStore{MetadataStore: f.meta}
		f.impl.meta = countedMeta

		regions, err := f.impl.visibleRegions(f.as("reader@example.com"), "")
		assert.NoErr(t, err)
		assert.That(t, regions, should.Match([]visibleRegion{
			{path: "1/a"},
			{path: "2/a/b"},
		}))
		assert.That(t, countedMeta.visitCalls, should.Equal(1))

		countedMeta.visitCalls = 0
		resp, err := f.call("", true, false, "user:reader@example.com")
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Packages, should.Match([]string{
			"1/a", "1/a/b", "1/a/b/c", "2/a/b/c",
		}))
		assert.Loosely(t, resp.Prefixes, should.Match([]string{
			"1", "1/a", "1/a/b", "2", "2/a", "2/a/b",
		}))
		assert.That(t, countedMeta.visitCalls, should.Equal(1))
	})

	t.Run("Errors propagate from config walk, metadata walk, and canceled context", func(t *testing.T) {
		t.Run("walkPrefixCfg error", func(t *testing.T) {
			f := setup(t)
			f.impl.walkPrefixCfg = func(ctx context.Context, pfx string, extraTrackers ...prefix.GenericTrack) (iter.Seq2[string, *prefixcfg.Entry], error) {
				return nil, errors.New("cfg walk boom")
			}
			_, err := f.call("", true, false, "user:admin@google.com")
			assert.ErrIsLike(t, err, "cfg walk boom")
		})

		t.Run("VisitMetadata error", func(t *testing.T) {
			f := setup(t)
			f.impl.meta = &countingMetadataStore{
				MetadataStore: f.meta,
				visitErr:      errors.New("meta visit boom"),
			}
			_, err := f.call("", true, false, "user:reader@example.com")
			assert.ErrIsLike(t, err, "meta visit boom")
		})

		t.Run("Canceled context does not return partial results", func(t *testing.T) {
			f := setup(t)
			noLegacy := &prefixcfg.ServiceEntry{EnableLegacyAclFallback: false}
			cfgTree := makeCfgTree(&prefixcfg.Entry{Service: noLegacy, Realm: "proj:public"}, nil)
			f.impl.walkPrefixCfg = mockWalkPrefixCfg(cfgTree)

			canceledCtx, cancel := context.WithCancel(f.as("realm-reader@example.com"))
			cancel()
			_, err := f.impl.ListPrefix(canceledCtx, &repopb.ListPrefixRequest{
				Prefix:    "",
				Recursive: true,
			})
			assert.ErrIsLike(t, err, context.Canceled.Error())
		})
	})
}

////////////////////////////////////////////////////////////////////////////////
// Hide/unhide package.

func TestHideUnhidePackage(t *testing.T) {
	t.Parallel()

	type fixture struct {
		ctx   context.Context
		as    func(string) context.Context
		impl  *repoImpl
		fetch func(pkg string) *model.Package
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _, as := testutil.TestingContext(
			authtest.MockPermission("user:realm-owner@example.com", "project:realm", perm.HidePackage.Perm()),
		)
		ctx = as("owner@google.com")

		meta := testutil.MetadataStore{}
		meta.Populate("a", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_OWNER,
					Principals: []string{"user:owner@google.com"},
				},
			},
		})

		assert.Loosely(t, datastore.Put(ctx, &model.Package{Name: "a/b"}), should.BeNil)

		fetch := func(pkg string) *model.Package {
			t.Helper()
			p := &model.Package{Name: pkg}
			assert.Loosely(t, datastore.Get(ctx, p), should.BeNil)
			return p
		}

		impl := newMockImpl(&meta, nil)
		impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					EnableLegacyAclFallback: true,
				},
				Realm: "project:realm",
			}, nil
		}

		return &fixture{
			ctx:   ctx,
			as:    as,
			impl:  impl,
			fetch: fetch,
		}
	}

	t.Run("Hides and unhides", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.HidePackage(f.ctx, &repopb.PackageRequest{Package: "a/b"})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, f.fetch("a/b").Hidden, should.BeTrue)

		// Noop is fine.
		_, err = f.impl.HidePackage(f.ctx, &repopb.PackageRequest{Package: "a/b"})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, f.fetch("a/b").Hidden, should.BeTrue)

		_, err = f.impl.UnhidePackage(f.ctx, &repopb.PackageRequest{Package: "a/b"})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, f.fetch("a/b").Hidden, should.BeFalse)
	})

	t.Run("Hides and unhides via realm permission", func(t *testing.T) {
		f := setup(t)
		f.impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					EnableLegacyAclFallback: false,
				},
				Realm: "project:realm",
			}, nil
		}
		rctx := f.as("realm-owner@example.com")
		_, err := f.impl.HidePackage(rctx, &repopb.PackageRequest{Package: "a/b"})
		assert.NoErr(t, err)
		assert.Loosely(t, f.fetch("a/b").Hidden, should.BeTrue)

		_, err = f.impl.UnhidePackage(rctx, &repopb.PackageRequest{Package: "a/b"})
		assert.NoErr(t, err)
		assert.Loosely(t, f.fetch("a/b").Hidden, should.BeFalse)
	})

	t.Run("Bad package name", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.HidePackage(f.ctx, &repopb.PackageRequest{Package: "///"})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("invalid package name"))
	})

	t.Run("No access", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.HidePackage(f.ctx, &repopb.PackageRequest{Package: "zzz"})
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, err, should.ErrLike("not allowed to see it"))
	})

	t.Run("Missing package", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.HidePackage(f.ctx, &repopb.PackageRequest{Package: "a/b/c"})
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, err, should.ErrLike("no such package"))
	})
}

////////////////////////////////////////////////////////////////////////////////
// Package deletion.

func TestDeletePackage(t *testing.T) {
	t.Parallel()

	type fixture struct {
		ctx  context.Context
		as   func(string) context.Context
		impl *repoImpl
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _, as := testutil.TestingContext(
			authtest.MockMembership("user:root@google.com", "administrators"),
			authtest.MockPermission("user:non-root-owner@google.com", "project:realm", perm.DiagnoseACL.Perm()),
		)

		meta := testutil.MetadataStore{}

		assert.Loosely(t, datastore.Put(ctx, &model.Package{Name: "a/b"}), should.BeNil)
		assert.Loosely(t, model.CheckPackageExists(ctx, "a/b"), should.BeNil)

		impl := newMockImpl(&meta, nil)
		impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					EnableLegacyAclFallback: true,
				},
				Realm: "project:realm",
			}, nil
		}

		return &fixture{
			ctx:  ctx,
			as:   as,
			impl: impl,
		}
	}

	t.Run("Works", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.DeletePackage(f.as("root@google.com"), &repopb.PackageRequest{
			Package: "a/b",
		})
		assert.Loosely(t, err, should.BeNil)

		// Gone now.
		assert.Loosely(t, model.CheckPackageExists(f.ctx, "a/b"), should.NotBeNil)

		_, err = f.impl.DeletePackage(f.as("root@google.com"), &repopb.PackageRequest{
			Package: "a/b",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, err, should.ErrLike("no such package"))
	})

	t.Run("Only reader or above can see", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.DeletePackage(f.as("someone@google.com"), &repopb.PackageRequest{
			Package: "a/b",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, err, should.ErrLike("is not allowed to see it"))
	})

	t.Run("Only admin can delete", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.DeletePackage(f.as("non-root-owner@google.com"), &repopb.PackageRequest{
			Package: "a/b",
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, `"user:non-root-owner@google.com" is missing the cipd.packages.delete permission in prefix "a/b" (realm "project:realm")`)
	})

	t.Run("Bad package name", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.DeletePackage(f.ctx, &repopb.PackageRequest{Package: "///"})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("invalid package name"))
	})
}

////////////////////////////////////////////////////////////////////////////////
// Package instance registration and post-registration processing.

func TestRegisterInstance(t *testing.T) {
	t.Parallel()

	type fixture struct {
		ctx    context.Context
		as     func(string) context.Context
		cas    *testutil.MockCAS
		impl   *repoImpl
		sched  *tqtesting.Scheduler
		digest string
		inst   *repopb.Instance
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _, as := testutil.TestingContext(
			authtest.MockPermission("user:owner@example.com", "project:realm", perm.DiagnoseACL.Perm()),
			authtest.MockPermission("user:realm-writer@google.com", "project:realm", perm.WriteInstance.Perm()),
		)
		ctx = as("owner@google.com")

		meta := testutil.MetadataStore{}
		meta.Populate("a", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_OWNER,
					Principals: []string{"user:owner@google.com"},
				},
				{
					Role:       repopb.Role_READER,
					Principals: []string{"user:reader@google.com"},
				},
				{
					Role:       repopb.Role_OWNER,
					Principals: []string{"user:owner@example.com"},
				},
			},
		})

		cas := &testutil.MockCAS{}

		impl := newMockImpl(&meta, cas)
		impl.registerTasks()
		impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			realm := ""
			if strings.HasPrefix(pkg, "a/") {
				realm = "project:realm"
			}
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					AllowWritersFromRegexp:  []*regexp.Regexp{regexp.MustCompile(`^.*@google\.com$`)},
					EnableLegacyAclFallback: true,
				},
				Realm: realm,
			}, nil
		}

		ctx, sched := tq.TestingContext(ctx, impl.tq)

		digest := strings.Repeat("a", 64)
		inst := &repopb.Instance{
			Package: "a/b",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA256,
				HexDigest: digest,
			},
		}

		return &fixture{
			ctx:    ctx,
			as:     as,
			cas:    cas,
			impl:   impl,
			sched:  sched,
			digest: digest,
			inst:   inst,
		}
	}

	t.Run("Happy path", func(t *testing.T) {
		f := setup(t)
		f.impl.registerProcessor(&mockedProcessor{
			ProcID:    "proc_id_1",
			AppliesTo: f.inst.Package,
		})
		f.impl.registerProcessor(&mockedProcessor{
			ProcID:    "proc_id_2",
			AppliesTo: "something else",
		})

		uploadOp := caspb.UploadOperation{
			OperationId: "op_id",
			UploadUrl:   "http://fake.example.com",
			Status:      caspb.UploadStatus_UPLOADING,
		}

		// Mock "successfully started upload op".
		f.cas.BeginUploadImpl = func(_ context.Context, req *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
			assert.Loosely(t, req, should.Match(&caspb.BeginUploadRequest{
				Object: &caspb.ObjectRef{
					HashAlgo:  caspb.HashAlgo_SHA256,
					HexDigest: f.digest,
				},
			}))
			return &uploadOp, nil
		}

		// The instance is not uploaded yet => asks to upload.
		resp, err := f.impl.RegisterInstance(f.ctx, f.inst)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(&repopb.RegisterInstanceResponse{
			Status:   repopb.RegistrationStatus_NOT_UPLOADED,
			UploadOp: &uploadOp,
		}))

		// Mock "already have it in the storage" response.
		f.cas.BeginUploadImpl = func(context.Context, *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
			return nil, status.Errorf(codes.AlreadyExists, "already uploaded")
		}
		f.cas.GetReaderImpl = func(_ context.Context, ref *caspb.ObjectRef, userProject string) (gs.Reader, error) {
			return testutil.NewMockGSReader(makePackageZip(f.inst.Package)), nil
		}

		// The instance is already uploaded => registers it in the datastore.
		fullInstProto := &repopb.Instance{
			Package:      f.inst.Package,
			Instance:     f.inst.Instance,
			RegisteredBy: "user:owner@google.com",
			RegisteredTs: timestamppb.New(testutil.TestTime),
		}
		resp, err = f.impl.RegisterInstance(f.ctx, f.inst)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(&repopb.RegisterInstanceResponse{
			Status:   repopb.RegistrationStatus_REGISTERED,
			Instance: fullInstProto,
		}))

		// Launched post-processors.
		ent := (&model.Instance{}).FromProto(f.ctx, f.inst)
		assert.Loosely(t, datastore.Get(f.ctx, ent), should.BeNil)
		assert.Loosely(t, ent.ProcessorsPending, should.Match([]string{"proc_id_1"}))
		tqt := f.sched.Tasks()
		assert.Loosely(t, tqt, should.HaveLength(1))
		assert.Loosely(t, tqt[0].Payload, should.Match(&tasks.RunProcessors{
			Instance: fullInstProto,
		}))
	})

	t.Run("Already registered", func(t *testing.T) {
		f := setup(t)
		instance := (&model.Instance{
			RegisteredBy: "user:someone@google.com",
		}).FromProto(f.ctx, f.inst)
		_, _, err := model.RegisterInstance(f.ctx, instance, nil, nil)
		assert.Loosely(t, err, should.BeNil)

		resp, err := f.impl.RegisterInstance(f.ctx, f.inst)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(&repopb.RegisterInstanceResponse{
			Status: repopb.RegistrationStatus_ALREADY_REGISTERED,
			Instance: &repopb.Instance{
				Package:      f.inst.Package,
				Instance:     f.inst.Instance,
				RegisteredBy: "user:someone@google.com",
			},
		}))

		resp, err = f.impl.RegisterInstance(f.as("realm-writer@google.com"), f.inst)
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.RegisterInstanceResponse{
			Status: repopb.RegistrationStatus_ALREADY_REGISTERED,
			Instance: &repopb.Instance{
				Package:  f.inst.Package,
				Instance: f.inst.Instance,
			},
		}))
	})

	t.Run("Bad package name", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.RegisterInstance(f.ctx, &repopb.Instance{
			Package: "//a",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("bad 'package'"))
	})

	t.Run("Bad instance ID", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.RegisterInstance(f.ctx, &repopb.Instance{
			Package: "a/b",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA256,
				HexDigest: "abc",
			},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("bad 'instance'"))
	})

	t.Run("SHA1 instance rejected", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.RegisterInstance(f.ctx, &repopb.Instance{
			Package: "a/b",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: strings.Repeat("a", 40),
			},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("bad 'instance': SHA1 not supported"))
	})

	t.Run("No reader access", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.RegisterInstance(f.ctx, &repopb.Instance{
			Package:  "some/other/root",
			Instance: f.inst.Instance,
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, err, should.ErrLike(`prefix "some/other/root" doesn't exist or "user:owner@google.com" is not allowed to see it`))
	})

	t.Run("No writer access - acl", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.RegisterInstance(f.as("reader@google.com"), f.inst)
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, `"user:reader@google.com" is missing the cipd.packages.writeInstance permission in prefix "a/b" (realm "project:realm"), and also does not have role: WRITER`)
	})

	t.Run("No writer access - config", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.RegisterInstance(f.as("owner@example.com"), f.inst)
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, `"user:owner@example.com" is missing the cipd.packages.writeInstance permission in prefix "a/b" (realm "project:realm"): rejected by global policy`)
	})

	t.Run("Corrupted package zip", func(t *testing.T) {
		f := setup(t)
		f.cas.BeginUploadImpl = func(context.Context, *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
			return nil, status.Errorf(codes.AlreadyExists, "already uploaded")
		}
		f.cas.GetReaderImpl = func(_ context.Context, ref *caspb.ObjectRef, userProject string) (gs.Reader, error) {
			return testutil.NewMockGSReader([]byte("not a zip file")), nil
		}
		_, err := f.impl.RegisterInstance(f.ctx, f.inst)
		assert.Loosely(t, status.Code(err), should.Equal(codes.Unknown))
		assert.Loosely(t, err, should.ErrLike("opening instance"))
	})

	t.Run("Corrupted manifest", func(t *testing.T) {
		f := setup(t)
		f.cas.BeginUploadImpl = func(context.Context, *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
			return nil, status.Errorf(codes.AlreadyExists, "already uploaded")
		}
		f.cas.GetReaderImpl = func(_ context.Context, ref *caspb.ObjectRef, userProject string) (gs.Reader, error) {
			return testutil.NewMockGSReader(testutil.MakeZip(map[string]string{
				pkg.ManifestName: "I am a banana",
			})), nil
		}
		_, err := f.impl.RegisterInstance(f.ctx, f.inst)
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("opening manifest"))
	})

	t.Run("Package name mismatch", func(t *testing.T) {
		f := setup(t)
		f.cas.BeginUploadImpl = func(context.Context, *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
			return nil, status.Errorf(codes.AlreadyExists, "already uploaded")
		}
		f.cas.GetReaderImpl = func(_ context.Context, ref *caspb.ObjectRef, userProject string) (gs.Reader, error) {
			return testutil.NewMockGSReader(makePackageZip("wrong/package")), nil
		}
		_, err := f.impl.RegisterInstance(f.ctx, f.inst)
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike(`manifest: unexpected package name: "wrong/package" != "a/b"`))
	})

	t.Run("Manifest version mismatch", func(t *testing.T) {
		f := setup(t)
		f.cas.BeginUploadImpl = func(context.Context, *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
			return nil, status.Errorf(codes.AlreadyExists, "already uploaded")
		}
		f.cas.GetReaderImpl = func(_ context.Context, ref *caspb.ObjectRef, userProject string) (gs.Reader, error) {
			return testutil.NewMockGSReader(makePackageZip("a/b", pkg.Manifest{
				FormatVersion: "nope",
			})), nil
		}
		_, err := f.impl.RegisterInstance(f.ctx, f.inst)
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike(`manifest: unexpected format version`))
	})

	t.Run("Unexpected manifest files", func(t *testing.T) {
		f := setup(t)
		f.cas.BeginUploadImpl = func(context.Context, *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
			return nil, status.Errorf(codes.AlreadyExists, "already uploaded")
		}
		f.cas.GetReaderImpl = func(_ context.Context, ref *caspb.ObjectRef, userProject string) (gs.Reader, error) {
			return testutil.NewMockGSReader(makePackageZip("a/b", pkg.Manifest{
				Files: []pkg.FileInfo{
					{},
				},
			})), nil
		}
		_, err := f.impl.RegisterInstance(f.ctx, f.inst)
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike(`manifest: unexpected files`))
	})

	t.Run("Unexpected manifest actual_install_mode", func(t *testing.T) {
		f := setup(t)
		f.cas.BeginUploadImpl = func(context.Context, *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
			return nil, status.Errorf(codes.AlreadyExists, "already uploaded")
		}
		f.cas.GetReaderImpl = func(_ context.Context, ref *caspb.ObjectRef, userProject string) (gs.Reader, error) {
			return testutil.NewMockGSReader(makePackageZip("a/b", pkg.Manifest{
				ActualInstallMode: pkg.InstallModeCopy,
			})), nil
		}
		_, err := f.impl.RegisterInstance(f.ctx, f.inst)
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike(`manifest: unexpected actual_install_mode`))
	})
}

func TestProcessors(t *testing.T) {
	t.Parallel()

	testZip := testutil.MakeZip(map[string]string{
		"file1": strings.Repeat("hello", 50),
		"file2": "blah",
	})
	goodResult := map[string]string{"result": "OK"}

	type fixture struct {
		ctx              context.Context
		cas              *testutil.MockCAS
		impl             *repoImpl
		inst             *repopb.Instance
		storeInstance    func(pending []string)
		fetchInstance    func() *model.Instance
		fetchProcSuccess func(id string) string
		fetchProcFail    func(id string) string
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _, _ := testutil.TestingContext()

		cas := &testutil.MockCAS{}
		impl := newMockImpl(nil, cas)

		inst := &repopb.Instance{
			Package: "a/b/c",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: strings.Repeat("a", 40),
			},
		}

		storeInstance := func(pending []string) {
			t.Helper()
			i := (&model.Instance{ProcessorsPending: pending}).FromProto(ctx, inst)
			assert.Loosely(t, datastore.Put(ctx, i), should.BeNil)
		}

		fetchInstance := func() *model.Instance {
			t.Helper()
			i := (&model.Instance{}).FromProto(ctx, inst)
			assert.Loosely(t, datastore.Get(ctx, i), should.BeNil)
			return i
		}

		fetchProcRes := func(id string) *model.ProcessingResult {
			t.Helper()
			i := (&model.Instance{}).FromProto(ctx, inst)
			p := &model.ProcessingResult{
				ProcID:   id,
				Instance: datastore.KeyForObj(ctx, i),
			}
			assert.Loosely(t, datastore.Get(ctx, p), should.BeNil)
			return p
		}

		// Note: assumes Result is a map[string]string.
		fetchProcSuccess := func(id string) string {
			t.Helper()
			res := fetchProcRes(id)
			assert.Loosely(t, res, should.NotBeNil)
			assert.Loosely(t, res.Success, should.BeTrue)
			var r map[string]string
			assert.Loosely(t, res.ReadResult(&r), should.BeNil)
			return r["result"]
		}

		fetchProcFail := func(id string) string {
			t.Helper()
			res := fetchProcRes(id)
			assert.Loosely(t, res, should.NotBeNil)
			assert.Loosely(t, res.Success, should.BeFalse)
			return res.Error
		}

		return &fixture{
			ctx:              ctx,
			cas:              cas,
			impl:             impl,
			inst:             inst,
			storeInstance:    storeInstance,
			fetchInstance:    fetchInstance,
			fetchProcSuccess: fetchProcSuccess,
			fetchProcFail:    fetchProcFail,
		}
	}

	t.Run("Noop updateProcessors", func(t *testing.T) {
		f := setup(t)
		f.storeInstance([]string{"a", "b"})
		assert.Loosely(t, f.impl.updateProcessors(f.ctx, f.inst, map[string]processing.Result{
			"some-another": {Err: fmt.Errorf("fail")},
		}), should.BeNil)
		assert.Loosely(t, f.fetchInstance().ProcessorsPending, should.Match([]string{"a", "b"}))
	})

	t.Run("Updates processors successfully", func(t *testing.T) {
		f := setup(t)
		f.storeInstance([]string{"ok", "fail", "pending"})

		assert.Loosely(t, f.impl.updateProcessors(f.ctx, f.inst, map[string]processing.Result{
			"ok":   {Result: goodResult},
			"fail": {Err: fmt.Errorf("failed")},
		}), should.BeNil)

		// Updated the Instance entity.
		inst := f.fetchInstance()
		assert.Loosely(t, inst.ProcessorsPending, should.Match([]string{"pending"}))
		assert.Loosely(t, inst.ProcessorsSuccess, should.Match([]string{"ok"}))
		assert.Loosely(t, inst.ProcessorsFailure, should.Match([]string{"fail"}))

		// Created ProcessingResult entities.
		assert.Loosely(t, f.fetchProcSuccess("ok"), should.Equal("OK"))
		assert.Loosely(t, f.fetchProcFail("fail"), should.Equal("failed"))
	})

	t.Run("Missing entity in updateProcessors", func(t *testing.T) {
		f := setup(t)
		err := f.impl.updateProcessors(f.ctx, f.inst, map[string]processing.Result{
			"proc": {Err: fmt.Errorf("fail")},
		})
		assert.Loosely(t, err, should.ErrLike("the entity is unexpectedly gone"))
	})

	t.Run("runProcessorsTask happy path", func(t *testing.T) {
		f := setup(t)
		// Setup two pending processors that read 'file2'.
		runCB := func(i *model.Instance, r *processing.PackageReader) (processing.Result, error) {
			assert.Loosely(t, i.Proto(true), should.Match(f.inst))

			rd, _, err := r.Open("file2")
			assert.Loosely(t, err, should.BeNil)
			defer rd.Close()
			blob, err := io.ReadAll(rd)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, string(blob), should.Equal("blah"))

			return processing.Result{Result: goodResult}, nil
		}

		f.impl.registerProcessor(&mockedProcessor{ProcID: "proc1", RunCB: runCB})
		f.impl.registerProcessor(&mockedProcessor{ProcID: "proc2", RunCB: runCB})
		f.storeInstance([]string{"proc1", "proc2"})

		// Setup the package.
		f.cas.GetReaderImpl = func(_ context.Context, ref *caspb.ObjectRef, userProject string) (gs.Reader, error) {
			assert.Loosely(t, f.inst.Instance, should.Match(ref))
			return testutil.NewMockGSReader(testZip), nil
		}

		// Run the processor.
		err := f.impl.runProcessorsTask(f.ctx, &tasks.RunProcessors{Instance: f.inst})
		assert.Loosely(t, err, should.BeNil)

		// Both succeeded.
		inst := f.fetchInstance()
		assert.Loosely(t, inst.ProcessorsPending, should.HaveLength(0))
		assert.Loosely(t, inst.ProcessorsSuccess, should.Match([]string{"proc1", "proc2"}))

		// And have the result.
		assert.Loosely(t, f.fetchProcSuccess("proc1"), should.Equal("OK"))
		assert.Loosely(t, f.fetchProcSuccess("proc2"), should.Equal("OK"))
	})

	t.Run("runProcessorsTask no entity", func(t *testing.T) {
		f := setup(t)
		err := f.impl.runProcessorsTask(f.ctx, &tasks.RunProcessors{Instance: f.inst})
		assert.Loosely(t, err, should.ErrLike("unexpectedly gone from the datastore"))
	})

	t.Run("runProcessorsTask no processor", func(t *testing.T) {
		f := setup(t)
		f.storeInstance([]string{"proc"})

		err := f.impl.runProcessorsTask(f.ctx, &tasks.RunProcessors{Instance: f.inst})
		assert.Loosely(t, err, should.BeNil)

		// Failed.
		assert.Loosely(t, f.fetchProcFail("proc"), should.Equal(`unknown processor "proc"`))
	})

	t.Run("runProcessorsTask broken package", func(t *testing.T) {
		f := setup(t)
		f.impl.registerProcessor(&mockedProcessor{
			ProcID: "proc",
			Result: processing.Result{Result: "must not be called"},
		})
		f.storeInstance([]string{"proc"})

		f.cas.GetReaderImpl = func(_ context.Context, ref *caspb.ObjectRef, userProject string) (gs.Reader, error) {
			return testutil.NewMockGSReader([]byte("im not a zip")), nil
		}

		err := f.impl.runProcessorsTask(f.ctx, &tasks.RunProcessors{Instance: f.inst})
		assert.Loosely(t, err, should.BeNil)

		// Failed.
		assert.Loosely(t, f.fetchProcFail("proc"), should.Equal(`error when opening the package: zip: not a valid zip file`))
	})

	t.Run("runProcessorsTask propagates transient proc errors", func(t *testing.T) {
		f := setup(t)
		f.impl.registerProcessor(&mockedProcessor{
			ProcID: "good-proc",
			Result: processing.Result{Result: goodResult},
		})
		f.impl.registerProcessor(&mockedProcessor{
			ProcID: "bad-proc",
			Err:    fmt.Errorf("failed transiently"),
		})
		f.storeInstance([]string{"good-proc", "bad-proc"})

		f.cas.GetReaderImpl = func(_ context.Context, ref *caspb.ObjectRef, userProject string) (gs.Reader, error) {
			return testutil.NewMockGSReader(testZip), nil
		}

		err := f.impl.runProcessorsTask(f.ctx, &tasks.RunProcessors{Instance: f.inst})
		assert.Loosely(t, transient.Tag.In(err), should.BeTrue)
		assert.Loosely(t, err, should.ErrLike("failed transiently"))

		// bad-proc is still pending.
		assert.Loosely(t, f.fetchInstance().ProcessorsPending, should.Match([]string{"bad-proc"}))
		// good-proc is done.
		assert.Loosely(t, f.fetchProcSuccess("good-proc"), should.Equal("OK"))
	})

	t.Run("runProcessorsTask handles fatal errors", func(t *testing.T) {
		f := setup(t)
		f.impl.registerProcessor(&mockedProcessor{
			ProcID: "proc",
			Result: processing.Result{Err: fmt.Errorf("boom")},
		})
		f.storeInstance([]string{"proc"})

		f.cas.GetReaderImpl = func(_ context.Context, ref *caspb.ObjectRef, userProject string) (gs.Reader, error) {
			return testutil.NewMockGSReader(testZip), nil
		}

		err := f.impl.runProcessorsTask(f.ctx, &tasks.RunProcessors{Instance: f.inst})
		assert.Loosely(t, err, should.BeNil)

		// Failed.
		assert.Loosely(t, f.fetchProcFail("proc"), should.Equal("boom"))
	})
}

// mockedProcessor implements processing.Processor interface.
type mockedProcessor struct {
	ProcID    string
	AppliesTo string

	RunCB  func(*model.Instance, *processing.PackageReader) (processing.Result, error)
	Result processing.Result
	Err    error
}

func (m *mockedProcessor) ID() string {
	return m.ProcID
}

func (m *mockedProcessor) Applicable(ctx context.Context, inst *model.Instance) (bool, error) {
	return inst.Package.StringID() == m.AppliesTo, nil
}

func (m *mockedProcessor) Run(_ context.Context, i *model.Instance, r *processing.PackageReader) (processing.Result, error) {
	if m.RunCB != nil {
		return m.RunCB(i, r)
	}
	return m.Result, m.Err
}

////////////////////////////////////////////////////////////////////////////////
// Instance listing and querying.

func TestListInstances(t *testing.T) {
	t.Parallel()

	ts := time.Unix(1525136124, 0).UTC()
	ctx, _, as := testutil.TestingContext(
		authtest.MockPermission("user:realm-lister@example.com", "project:realm", perm.ListInstances.Perm()),
		authtest.MockPermission("user:realm-lister@example.com", "project:realm", perm.ReadInstanceInfo.Perm()),
		authtest.MockPermission("user:realm-lister-no-info@example.com", "project:realm", perm.ListInstances.Perm()),
	)
	ctx = as("reader@example.com")

	meta := testutil.MetadataStore{}
	meta.Populate("a", &repopb.PrefixMetadata{
		Acls: []*repopb.PrefixMetadata_ACL{
			{
				Role:       repopb.Role_READER,
				Principals: []string{"user:reader@example.com"},
			},
		},
	})

	assert.Loosely(t, datastore.Put(ctx, &model.Package{Name: "a/b"}), should.BeNil)
	assert.Loosely(t, datastore.Put(ctx, &model.Package{Name: "a/empty"}), should.BeNil)

	for i := range 4 {
		assert.Loosely(t, datastore.Put(ctx, &model.Instance{
			InstanceID:   fmt.Sprintf("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa%d", i),
			Package:      model.PackageKey(ctx, "a/b"),
			RegisteredTs: ts.Add(time.Duration(i) * time.Minute),
		}), should.BeNil)
	}

	inst := func(i int) *repopb.Instance {
		return &repopb.Instance{
			Package: "a/b",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: fmt.Sprintf("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa%d", i),
			},
			RegisteredTs: timestamppb.New(ts.Add(time.Duration(i) * time.Minute)),
		}
	}

	impl := newMockImpl(&meta, nil)
	impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
		return &prefixcfg.Entry{
			Global: prefixcfg.DefaultGlobalGroups(),
			Service: &prefixcfg.ServiceEntry{
				EnableLegacyAclFallback: true,
			},
			Realm: "project:realm",
		}, nil
	}

	t.Run("Bad package name", func(t *testing.T) {
		_, err := impl.ListInstances(ctx, &repopb.ListInstancesRequest{
			Package: "///",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("invalid package name"))
	})

	t.Run("Bad page size", func(t *testing.T) {
		_, err := impl.ListInstances(ctx, &repopb.ListInstancesRequest{
			Package:  "a/b",
			PageSize: -1,
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("it should be non-negative"))
	})

	t.Run("Bad page token", func(t *testing.T) {
		_, err := impl.ListInstances(ctx, &repopb.ListInstancesRequest{
			Package:   "a/b",
			PageToken: "zzzz",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("invalid cursor"))
	})

	t.Run("No access", func(t *testing.T) {
		_, err := impl.ListInstances(ctx, &repopb.ListInstancesRequest{
			Package: "z",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
	})

	t.Run("No package", func(t *testing.T) {
		_, err := impl.ListInstances(ctx, &repopb.ListInstancesRequest{
			Package: "a/missing",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
	})

	t.Run("Empty listing", func(t *testing.T) {
		res, err := impl.ListInstances(ctx, &repopb.ListInstancesRequest{
			Package: "a/empty",
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match(&repopb.ListInstancesResponse{}))
	})

	t.Run("Full listing (no pagination)", func(t *testing.T) {
		res, err := impl.ListInstances(ctx, &repopb.ListInstancesRequest{
			Package: "a/b",
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match(&repopb.ListInstancesResponse{
			Instances: []*repopb.Instance{inst(3), inst(2), inst(1), inst(0)},
		}))

		res, err = impl.ListInstances(as("realm-lister@example.com"), &repopb.ListInstancesRequest{
			Package: "a/b",
		})
		assert.NoErr(t, err)
		assert.Loosely(t, res, should.Match(&repopb.ListInstancesResponse{
			Instances: []*repopb.Instance{inst(3), inst(2), inst(1), inst(0)},
		}))

		instNoInfo := func(i int) *repopb.Instance {
			p := inst(i)
			p.RegisteredTs = nil
			return p
		}
		res, err = impl.ListInstances(as("realm-lister-no-info@example.com"), &repopb.ListInstancesRequest{
			Package: "a/b",
		})
		assert.NoErr(t, err)
		assert.Loosely(t, res, should.Match(&repopb.ListInstancesResponse{
			Instances: []*repopb.Instance{instNoInfo(3), instNoInfo(2), instNoInfo(1), instNoInfo(0)},
		}))
	})

	t.Run("Listing with pagination", func(t *testing.T) {
		// First page.
		res, err := impl.ListInstances(ctx, &repopb.ListInstancesRequest{
			Package:  "a/b",
			PageSize: 3,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Instances, should.Match([]*repopb.Instance{
			inst(3), inst(2), inst(1),
		}))
		assert.Loosely(t, res.NextPageToken, should.NotEqual(""))

		// Second page.
		res, err = impl.ListInstances(ctx, &repopb.ListInstancesRequest{
			Package:   "a/b",
			PageSize:  3,
			PageToken: res.NextPageToken,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match(&repopb.ListInstancesResponse{
			Instances: []*repopb.Instance{inst(0)},
		}))
	})
}

func TestSearchInstances(t *testing.T) {
	t.Parallel()

	ctx, _, as := testutil.TestingContext(
		authtest.MockPermission("user:realm-lister-only@example.com", "project:realm", perm.ListInstances.Perm()),
		authtest.MockPermission("user:realm-searcher@example.com", "project:realm", perm.ListInstances.Perm()),
		authtest.MockPermission("user:realm-searcher@example.com", "project:realm", perm.ReadInstanceTags.Perm()),
	)
	ctx = as("reader@example.com")

	meta := testutil.MetadataStore{}
	meta.Populate("a", &repopb.PrefixMetadata{
		Acls: []*repopb.PrefixMetadata_ACL{
			{
				Role:       repopb.Role_READER,
				Principals: []string{"user:reader@example.com"},
			},
		},
	})

	assert.Loosely(t, datastore.Put(ctx, &model.Package{Name: "a/b"}), should.BeNil)

	put := func(when int, iid string, tags ...string) {
		inst := &model.Instance{
			InstanceID:   iid,
			Package:      model.PackageKey(ctx, "a/b"),
			RegisteredTs: testutil.TestTime.Add(time.Duration(when) * time.Second),
		}
		ents := make([]*model.Tag, len(tags))
		for i, mTag := range tags {
			ents[i] = &model.Tag{
				ID:           model.TagID(common.MustParseInstanceTag(mTag)),
				Instance:     datastore.KeyForObj(ctx, inst),
				Tag:          mTag,
				RegisteredTs: testutil.TestTime.Add(time.Duration(when) * time.Second),
			}
		}
		assert.Loosely(t, datastore.Put(ctx, inst, ents), should.BeNil)
	}

	iid := func(i int) string {
		ch := string([]byte{'0' + byte(i)})
		return strings.Repeat(ch, 40)
	}

	ids := func(inst []*repopb.Instance) []string {
		out := make([]string, len(inst))
		for i, obj := range inst {
			out[i] = common.ObjectRefToInstanceID(obj.Instance)
		}
		return out
	}

	expectedIIDs := make([]string, 10)
	for i := range 10 {
		put(i, iid(i), "a:b")
		expectedIIDs[9-i] = iid(i) // sorted by creation time, most recent first
	}

	impl := newMockImpl(&meta, nil)
	impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
		return &prefixcfg.Entry{
			Global: prefixcfg.DefaultGlobalGroups(),
			Service: &prefixcfg.ServiceEntry{
				EnableLegacyAclFallback: true,
			},
			Realm: "project:realm",
		}, nil
	}

	t.Run("Bad package name", func(t *testing.T) {
		_, err := impl.SearchInstances(ctx, &repopb.SearchInstancesRequest{
			Package: "///",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("invalid package name"))
	})

	t.Run("Bad page size", func(t *testing.T) {
		_, err := impl.SearchInstances(ctx, &repopb.SearchInstancesRequest{
			Package:  "a/b",
			PageSize: -1,
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("it should be non-negative"))
	})

	t.Run("Bad page token", func(t *testing.T) {
		_, err := impl.SearchInstances(ctx, &repopb.SearchInstancesRequest{
			Package:   "a/b",
			PageToken: "zzzz",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("invalid cursor"))
	})

	t.Run("No tags specified", func(t *testing.T) {
		_, err := impl.SearchInstances(ctx, &repopb.SearchInstancesRequest{
			Package: "a/b",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("bad 'tags': cannot be empty"))
	})

	t.Run("Bad tag given", func(t *testing.T) {
		_, err := impl.SearchInstances(ctx, &repopb.SearchInstancesRequest{
			Package: "a/b",
			Tags:    []*repopb.Tag{{Key: "", Value: "zz"}},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike(`bad tag in 'tags': invalid tag key in ":zz"`))
	})

	t.Run("Too many tags", func(t *testing.T) {
		tags := make([]*repopb.Tag, maxSearchInstancesTags+1)
		for i := range tags {
			tags[i] = &repopb.Tag{Key: "k", Value: fmt.Sprintf("v%d", i)}
		}
		_, err := impl.SearchInstances(ctx, &repopb.SearchInstancesRequest{
			Package: "a/b",
			Tags:    tags,
		})
		assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		assert.ErrIsLike(t, err, "too many tags")
	})

	t.Run("No access", func(t *testing.T) {
		_, err := impl.SearchInstances(ctx, &repopb.SearchInstancesRequest{
			Package: "z",
			Tags:    []*repopb.Tag{{Key: "a", Value: "b"}},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))

		// Missing permReadInstanceTags.
		_, err = impl.SearchInstances(as("realm-lister-only@example.com"), &repopb.SearchInstancesRequest{
			Package: "a/b",
			Tags:    []*repopb.Tag{{Key: "a", Value: "b"}},
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "is not allowed to see it")
	})

	t.Run("No package", func(t *testing.T) {
		_, err := impl.SearchInstances(ctx, &repopb.SearchInstancesRequest{
			Package: "a/missing",
			Tags:    []*repopb.Tag{{Key: "a", Value: "b"}},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
	})

	t.Run("Empty results", func(t *testing.T) {
		out, err := impl.SearchInstances(ctx, &repopb.SearchInstancesRequest{
			Package: "a/b",
			Tags:    []*repopb.Tag{{Key: "a", Value: "missing"}},
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, ids(out.Instances), should.HaveLength(0))
		assert.Loosely(t, out.NextPageToken, should.BeEmpty)
	})

	t.Run("Full listing (no pagination)", func(t *testing.T) {
		out, err := impl.SearchInstances(ctx, &repopb.SearchInstancesRequest{
			Package: "a/b",
			Tags:    []*repopb.Tag{{Key: "a", Value: "b"}},
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, ids(out.Instances), should.Match(expectedIIDs))
		assert.Loosely(t, out.NextPageToken, should.BeEmpty)

		out, err = impl.SearchInstances(as("realm-searcher@example.com"), &repopb.SearchInstancesRequest{
			Package: "a/b",
			Tags:    []*repopb.Tag{{Key: "a", Value: "b"}},
		})
		assert.NoErr(t, err)
		assert.Loosely(t, ids(out.Instances), should.Match(expectedIIDs))
	})

	t.Run("Listing with pagination", func(t *testing.T) {
		out, err := impl.SearchInstances(ctx, &repopb.SearchInstancesRequest{
			Package:  "a/b",
			Tags:     []*repopb.Tag{{Key: "a", Value: "b"}},
			PageSize: 6,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, ids(out.Instances), should.Match(expectedIIDs[:6]))
		assert.Loosely(t, out.NextPageToken, should.NotEqual(""))

		out, err = impl.SearchInstances(ctx, &repopb.SearchInstancesRequest{
			Package:   "a/b",
			Tags:      []*repopb.Tag{{Key: "a", Value: "b"}},
			PageSize:  6,
			PageToken: out.NextPageToken,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, ids(out.Instances), should.Match(expectedIIDs[6:]))
		assert.Loosely(t, out.NextPageToken, should.BeEmpty)
	})
}

////////////////////////////////////////////////////////////////////////////////
// Refs support.

func TestRefs(t *testing.T) {
	t.Parallel()

	digest := strings.Repeat("a", 40)

	type fixture struct {
		ctx     context.Context
		as      func(string) context.Context
		impl    *repoImpl
		putInst func(pkg, iid string, pendingProcs, failedProcs []string)
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _, as := testutil.TestingContext(
			authtest.MockPermission("user:realm-ref-writer@example.com", "project:realm", perm.WriteRef.Perm(), authtest.RestrictAttribute("cipd.package.refName", "latest")),
			authtest.MockPermission("user:realm-ref-detacher@example.com", "project:realm", perm.DetachRef.Perm(), authtest.RestrictAttribute("cipd.package.refName", "latest")),
			authtest.MockPermission("user:realm-ref-lister@example.com", "project:realm", perm.ListRefs.Perm()),
		)
		ctx = as("writer@google.com")

		meta := testutil.MetadataStore{}
		meta.Populate("a", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_WRITER,
					Principals: []string{"user:writer@google.com"},
				},
			},
		})

		putInst := func(pkg, iid string, pendingProcs, failedProcs []string) {
			t.Helper()
			assert.Loosely(t, datastore.Put(ctx,
				&model.Package{Name: pkg},
				&model.Instance{
					InstanceID:        iid,
					Package:           model.PackageKey(ctx, pkg),
					ProcessorsPending: pendingProcs,
					ProcessorsFailure: failedProcs,
				}), should.BeNil)
		}

		putInst("a/b/c", digest, nil, nil)

		impl := newMockImpl(&meta, nil)
		impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					EnableLegacyAclFallback: true,
				},
				Realm: "project:realm",
			}, nil
		}

		return &fixture{
			ctx:     ctx,
			as:      as,
			impl:    impl,
			putInst: putInst,
		}
	}

	t.Run("CreateRef via realm permission with attribute", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.CreateRef(f.as("realm-ref-writer@example.com"), &repopb.Ref{
			Name:    "latest",
			Package: "a/b/c",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: digest,
			},
		})
		assert.NoErr(t, err)

		_, err = f.impl.CreateRef(f.as("realm-ref-writer@example.com"), &repopb.Ref{
			Name:    "other",
			Package: "a/b/c",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: digest,
			},
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "is not allowed to see it")
	})

	t.Run("DeleteRef via realm permission with attribute", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.CreateRef(f.ctx, &repopb.Ref{
			Name:    "latest",
			Package: "a/b/c",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: digest,
			},
		})
		assert.NoErr(t, err)

		_, err = f.impl.DeleteRef(f.as("realm-ref-detacher@example.com"), &repopb.DeleteRefRequest{
			Name:    "latest",
			Package: "a/b/c",
		})
		assert.NoErr(t, err)
		refs, err := f.impl.ListRefs(f.ctx, &repopb.ListRefsRequest{Package: "a/b/c"})
		assert.NoErr(t, err)
		assert.Loosely(t, refs.Refs, should.HaveLength(0))

		_, err = f.impl.DeleteRef(f.as("realm-ref-detacher@example.com"), &repopb.DeleteRefRequest{
			Name:    "other",
			Package: "a/b/c",
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "is not allowed to see it")
	})

	t.Run("ListRefs via realm permission", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.CreateRef(f.ctx, &repopb.Ref{
			Name:    "latest",
			Package: "a/b/c",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: digest,
			},
		})
		assert.NoErr(t, err)

		refs, err := f.impl.ListRefs(f.as("realm-ref-lister@example.com"), &repopb.ListRefsRequest{Package: "a/b/c"})
		assert.NoErr(t, err)
		assert.Loosely(t, refs.Refs, should.HaveLength(1))
		assert.That(t, refs.Refs[0].Name, should.Equal("latest"))
	})

	t.Run("CreateRef/ListRefs/DeleteRef happy path", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.CreateRef(f.ctx, &repopb.Ref{
			Name:    "latest",
			Package: "a/b/c",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: digest,
			},
		})
		assert.Loosely(t, err, should.BeNil)

		// Can be listed now.
		refs, err := f.impl.ListRefs(f.ctx, &repopb.ListRefsRequest{Package: "a/b/c"})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, refs.Refs, should.Match([]*repopb.Ref{
			{
				Name:    "latest",
				Package: "a/b/c",
				Instance: &caspb.ObjectRef{
					HashAlgo:  caspb.HashAlgo_SHA1,
					HexDigest: digest,
				},
				ModifiedBy: "user:writer@google.com",
				ModifiedTs: timestamppb.New(testutil.TestTime),
			},
		}))

		_, err = f.impl.DeleteRef(f.ctx, &repopb.DeleteRefRequest{
			Name:    "latest",
			Package: "a/b/c",
		})
		assert.Loosely(t, err, should.BeNil)

		// Missing now.
		refs, err = f.impl.ListRefs(f.ctx, &repopb.ListRefsRequest{Package: "a/b/c"})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, refs.Refs, should.HaveLength(0))
	})

	t.Run("Bad ref", func(t *testing.T) {
		t.Run("CreateRef", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.CreateRef(f.ctx, &repopb.Ref{
				Name:    "bad:ref:name",
				Package: "a/b/c",
				Instance: &caspb.ObjectRef{
					HashAlgo:  caspb.HashAlgo_SHA1,
					HexDigest: digest,
				},
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'name'"))
		})
		t.Run("DeleteRef", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DeleteRef(f.ctx, &repopb.DeleteRefRequest{
				Name:    "bad:ref:name",
				Package: "a/b/c",
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'name'"))
		})
	})

	t.Run("Bad package name", func(t *testing.T) {
		t.Run("CreateRef", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.CreateRef(f.ctx, &repopb.Ref{
				Name:    "latest",
				Package: "///",
				Instance: &caspb.ObjectRef{
					HashAlgo:  caspb.HashAlgo_SHA1,
					HexDigest: digest,
				},
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'package'"))
		})
		t.Run("DeleteRef", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DeleteRef(f.ctx, &repopb.DeleteRefRequest{
				Name:    "latest",
				Package: "///",
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'package'"))
		})
		t.Run("ListRefs", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.ListRefs(f.ctx, &repopb.ListRefsRequest{
				Package: "///",
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'package'"))
		})
	})

	t.Run("No access", func(t *testing.T) {
		t.Run("CreateRef", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.CreateRef(f.ctx, &repopb.Ref{
				Name:    "latest",
				Package: "z",
				Instance: &caspb.ObjectRef{
					HashAlgo:  caspb.HashAlgo_SHA1,
					HexDigest: digest,
				},
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
			assert.Loosely(t, err, should.ErrLike("is not allowed to see it"))
		})
		t.Run("DeleteRef", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DeleteRef(f.ctx, &repopb.DeleteRefRequest{
				Name:    "latest",
				Package: "z",
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
			assert.Loosely(t, err, should.ErrLike("is not allowed to see it"))
		})
		t.Run("ListRefs", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.ListRefs(f.ctx, &repopb.ListRefsRequest{
				Package: "z",
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
			assert.Loosely(t, err, should.ErrLike("is not allowed to see it"))
		})
	})

	t.Run("Missing package", func(t *testing.T) {
		t.Run("CreateRef", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.CreateRef(f.ctx, &repopb.Ref{
				Name:    "latest",
				Package: "a/b/z",
				Instance: &caspb.ObjectRef{
					HashAlgo:  caspb.HashAlgo_SHA1,
					HexDigest: digest,
				},
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such package"))
		})
		t.Run("DeleteRef", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DeleteRef(f.ctx, &repopb.DeleteRefRequest{
				Name:    "latest",
				Package: "a/b/z",
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such package"))
		})
		t.Run("ListRefs", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.ListRefs(f.ctx, &repopb.ListRefsRequest{
				Package: "a/b/z",
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such package"))
		})
	})

	t.Run("Bad instance", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.CreateRef(f.ctx, &repopb.Ref{
			Name:    "latest",
			Package: "a/b/c",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: "123",
			},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("bad 'instance'"))
	})

	t.Run("Missing instance", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.CreateRef(f.ctx, &repopb.Ref{
			Name:    "latest",
			Package: "a/b/c",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: strings.Repeat("b", 40),
			},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, err, should.ErrLike("no such instance"))
	})

	t.Run("Instance is not ready yet", func(t *testing.T) {
		f := setup(t)
		f.putInst("a/b/c", digest, []string{"proc"}, nil)
		_, err := f.impl.CreateRef(f.ctx, &repopb.Ref{
			Name:    "latest",
			Package: "a/b/c",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: digest,
			},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.FailedPrecondition))
		assert.Loosely(t, err, should.ErrLike("the instance is not ready yet, pending processors: proc"))
	})

	t.Run("Failed processors", func(t *testing.T) {
		f := setup(t)
		f.putInst("a/b/c", digest, nil, []string{"proc"})
		_, err := f.impl.CreateRef(f.ctx, &repopb.Ref{
			Name:    "latest",
			Package: "a/b/c",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: digest,
			},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.Aborted))
		assert.Loosely(t, err, should.ErrLike("some processors failed to process this instance: proc"))
	})
}

////////////////////////////////////////////////////////////////////////////////
// Tags support.

func TestTags(t *testing.T) {
	t.Parallel()

	tags := func(tag ...string) []*repopb.Tag {
		out := make([]*repopb.Tag, len(tag))
		for i, s := range tag {
			out[i] = common.MustParseInstanceTag(s)
		}
		return out
	}

	digest := strings.Repeat("a", 40)
	objRef := &caspb.ObjectRef{
		HashAlgo:  caspb.HashAlgo_SHA1,
		HexDigest: digest,
	}

	type fixture struct {
		as     func(string) context.Context
		impl   *repoImpl
		inst   *model.Instance
		getTag func(inst *model.Instance, tag string) *model.Tag
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _, as := testutil.TestingContext(
			authtest.MockPermission("user:realm-tag-writer@example.com", "project:realm", perm.WriteInstanceTag.Perm(), authtest.RestrictAttribute("cipd.instance.tagKey", "a")),
			authtest.MockPermission("user:realm-tag-detacher@example.com", "project:realm", perm.DetachInstanceTag.Perm(), authtest.RestrictAttribute("cipd.instance.tagKey", "a")),
		)

		meta := testutil.MetadataStore{}
		meta.Populate("a", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_READER,
					Principals: []string{"user:reader@example.com"},
				},
				{
					Role:       repopb.Role_WRITER,
					Principals: []string{"user:writer@google.com"},
				},
				{
					Role:       repopb.Role_OWNER,
					Principals: []string{"user:owner@google.com"},
				},
			},
		})

		putInst := func(pkg, iid string, pendingProcs, failedProcs []string) *model.Instance {
			t.Helper()
			inst := &model.Instance{
				InstanceID:        iid,
				Package:           model.PackageKey(ctx, pkg),
				ProcessorsPending: pendingProcs,
				ProcessorsFailure: failedProcs,
			}
			assert.Loosely(t, datastore.Put(ctx, &model.Package{Name: pkg}, inst), should.BeNil)
			return inst
		}

		getTag := func(inst *model.Instance, tag string) *model.Tag {
			t.Helper()
			mTag := &model.Tag{
				ID:       model.TagID(common.MustParseInstanceTag(tag)),
				Instance: datastore.KeyForObj(ctx, inst),
			}
			err := datastore.Get(ctx, mTag)
			if err == datastore.ErrNoSuchEntity {
				return nil
			}
			assert.Loosely(t, err, should.BeNil)
			return mTag
		}

		inst := putInst("a/b/c", digest, nil, nil)

		impl := newMockImpl(&meta, nil)
		impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					EnableLegacyAclFallback: true,
				},
				Realm: "project:realm",
			}, nil
		}

		return &fixture{
			as:     as,
			impl:   impl,
			inst:   inst,
			getTag: getTag,
		}
	}

	t.Run("AttachTags via realm permission with attribute", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.AttachTags(f.as("realm-tag-writer@example.com"), &repopb.AttachTagsRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Tags:     tags("a:0", "a:1"),
		})
		assert.NoErr(t, err)
		assert.Loosely(t, f.getTag(f.inst, "a:0").RegisteredBy, should.Equal("user:realm-tag-writer@example.com"))
		assert.Loosely(t, f.getTag(f.inst, "a:1").RegisteredBy, should.Equal("user:realm-tag-writer@example.com"))

		// Second tag key "b" is not allowed; permitted "a:2" is not attached either.
		_, err = f.impl.AttachTags(f.as("realm-tag-writer@example.com"), &repopb.AttachTagsRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Tags:     tags("a:2", "b:1"),
		})
		assert.Loosely(t, f.getTag(f.inst, "a:2"), should.BeNil)
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "is not allowed to see it")
	})

	t.Run("DetachTags via realm permission with attribute", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.AttachTags(f.as("writer@google.com"), &repopb.AttachTagsRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Tags:     tags("a:0", "b:1"),
		})
		assert.NoErr(t, err)

		// Second tag key "b" is not allowed.
		_, err = f.impl.DetachTags(f.as("realm-tag-detacher@example.com"), &repopb.DetachTagsRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Tags:     tags("a:0", "b:1"),
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "is not allowed to see it")
		assert.Loosely(t, f.getTag(f.inst, "a:0"), should.NotBeNil)

		_, err = f.impl.DetachTags(f.as("realm-tag-detacher@example.com"), &repopb.DetachTagsRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Tags:     tags("a:0"),
		})
		assert.NoErr(t, err)
		assert.Loosely(t, f.getTag(f.inst, "a:0"), should.BeNil)
	})

	t.Run("AttachTags/DetachTags happy path", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.AttachTags(f.as("writer@google.com"), &repopb.AttachTagsRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Tags:     tags("a:0", "a:1"),
		})
		assert.Loosely(t, err, should.BeNil)

		// Attached both.
		assert.Loosely(t, f.getTag(f.inst, "a:0").RegisteredBy, should.Equal("user:writer@google.com"))
		assert.Loosely(t, f.getTag(f.inst, "a:1").RegisteredBy, should.Equal("user:writer@google.com"))

		// Detaching requires OWNER.
		_, err = f.impl.DetachTags(f.as("owner@google.com"), &repopb.DetachTagsRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Tags:     tags("a:0", "a:1", "a:missing"),
		})
		assert.Loosely(t, err, should.BeNil)

		// Missing now.
		assert.Loosely(t, f.getTag(f.inst, "a:0"), should.BeNil)
		assert.Loosely(t, f.getTag(f.inst, "a:1"), should.BeNil)
	})

	t.Run("Bad package", func(t *testing.T) {
		t.Run("AttachTags", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachTags(f.as("owner@google.com"), &repopb.AttachTagsRequest{
				Package:  "a/b///",
				Instance: objRef,
				Tags:     tags("a:0"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'package'"))
		})
		t.Run("DetachTags", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachTags(f.as("owner@google.com"), &repopb.DetachTagsRequest{
				Package:  "a/b///",
				Instance: objRef,
				Tags:     tags("a:0"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'package'"))
		})
	})

	t.Run("Bad ObjectRef", func(t *testing.T) {
		t.Run("AttachTags", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachTags(f.as("owner@google.com"), &repopb.AttachTagsRequest{
				Package: "a/b/c",
				Tags:    tags("a:0"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'instance'"))
		})
		t.Run("DetachTags", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachTags(f.as("owner@google.com"), &repopb.DetachTagsRequest{
				Package: "a/b/c",
				Tags:    tags("a:0"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'instance'"))
		})
	})

	t.Run("Empty tag list", func(t *testing.T) {
		t.Run("AttachTags", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachTags(f.as("owner@google.com"), &repopb.AttachTagsRequest{
				Package:  "a/b/c",
				Instance: objRef,
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("cannot be empty"))
		})
		t.Run("DetachTags", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachTags(f.as("owner@google.com"), &repopb.DetachTagsRequest{
				Package:  "a/b/c",
				Instance: objRef,
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("cannot be empty"))
		})
	})

	t.Run("Bad tag", func(t *testing.T) {
		t.Run("AttachTags", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachTags(f.as("owner@google.com"), &repopb.AttachTagsRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Tags:     []*repopb.Tag{{Key: ":"}},
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike(`invalid tag key`))
		})
		t.Run("DetachTags", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachTags(f.as("owner@google.com"), &repopb.DetachTagsRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Tags:     []*repopb.Tag{{Key: ":"}},
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike(`invalid tag key`))
		})
	})

	t.Run("No access", func(t *testing.T) {
		t.Run("AttachTags", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachTags(f.as("reader@example.com"), &repopb.AttachTagsRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Tags:     tags("good:tag"),
			})
			assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.ErrIsLike(t, err, "does not have role: WRITER")
		})
		t.Run("DetachTags", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachTags(f.as("writer@google.com"), &repopb.DetachTagsRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Tags:     tags("good:tag"),
			})
			assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.ErrIsLike(t, err, "does not have role: OWNER")
		})
	})

	t.Run("Missing package", func(t *testing.T) {
		t.Run("AttachTags", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachTags(f.as("owner@google.com"), &repopb.AttachTagsRequest{
				Package:  "a/b/zzz",
				Instance: objRef,
				Tags:     tags("a:0"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such package"))
		})
		t.Run("DetachTags", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachTags(f.as("owner@google.com"), &repopb.DetachTagsRequest{
				Package:  "a/b/zzz",
				Instance: objRef,
				Tags:     tags("a:0"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such package"))
		})
	})

	t.Run("Missing instance", func(t *testing.T) {
		missingRef := &caspb.ObjectRef{
			HashAlgo:  caspb.HashAlgo_SHA1,
			HexDigest: strings.Repeat("b", 40),
		}
		t.Run("AttachTags", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachTags(f.as("owner@google.com"), &repopb.AttachTagsRequest{
				Package:  "a/b/c",
				Instance: missingRef,
				Tags:     tags("a:0"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such instance"))
		})
		t.Run("DetachTags", func(t *testing.T) {
			f := setup(t)
			// DetachTags doesn't care.
			_, err := f.impl.DetachTags(f.as("owner@google.com"), &repopb.DetachTagsRequest{
				Package:  "a/b/c",
				Instance: missingRef,
				Tags:     tags("a:0"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such instance"))
		})
	})
}

////////////////////////////////////////////////////////////////////////////////
// Instance metadata support.

func TestInstanceMetadata(t *testing.T) {
	t.Parallel()

	md := func(kv ...string) []*repopb.InstanceMetadata {
		out := make([]*repopb.InstanceMetadata, len(kv))
		for i, s := range kv {
			split := strings.SplitN(s, ":", 2)
			out[i] = &repopb.InstanceMetadata{
				Key:   split[0],
				Value: []byte(split[1]),
			}
		}
		return out
	}

	digest := strings.Repeat("a", 40)
	objRef := &caspb.ObjectRef{
		HashAlgo:  caspb.HashAlgo_SHA1,
		HexDigest: digest,
	}

	type fixture struct {
		as    func(string) context.Context
		impl  *repoImpl
		inst  *model.Instance
		getMD func(inst *model.Instance, kv string) *model.InstanceMetadata
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _, as := testutil.TestingContext(
			authtest.MockPermission("user:realm-md-detacher-no-read@example.com", "project:realm", perm.DetachInstanceMetadata.Perm(), authtest.RestrictAttribute("cipd.instance.metadataKey", "k0")),
			authtest.MockPermission("user:realm-md-detacher@example.com", "project:realm", perm.DetachInstanceMetadata.Perm(), authtest.RestrictAttribute("cipd.instance.metadataKey", "k0")),
			authtest.MockPermission("user:realm-md-detacher@example.com", "project:realm", perm.ReadInstanceMetadata.Perm()),
			authtest.MockPermission("user:realm-md-reader@example.com", "project:realm", perm.ReadInstanceMetadata.Perm()),
			authtest.MockPermission("user:realm-md-writer@example.com", "project:realm", perm.WriteInstanceMetadata.Perm(), authtest.RestrictAttribute("cipd.instance.metadataKey", "k0")),
		)

		meta := testutil.MetadataStore{}
		meta.Populate("a", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_READER,
					Principals: []string{"user:reader@example.com"},
				},
				{
					Role:       repopb.Role_WRITER,
					Principals: []string{"user:writer@google.com"},
				},
				{
					Role:       repopb.Role_OWNER,
					Principals: []string{"user:owner@google.com"},
				},
			},
		})

		putInst := func(pkg, iid string, pendingProcs, failedProcs []string) *model.Instance {
			t.Helper()
			inst := &model.Instance{
				InstanceID:        iid,
				Package:           model.PackageKey(ctx, pkg),
				ProcessorsPending: pendingProcs,
				ProcessorsFailure: failedProcs,
			}
			assert.Loosely(t, datastore.Put(ctx, &model.Package{Name: pkg}, inst), should.BeNil)
			return inst
		}

		getMD := func(inst *model.Instance, kv string) *model.InstanceMetadata {
			t.Helper()
			split := strings.SplitN(kv, ":", 2)
			meta := &model.InstanceMetadata{
				Fingerprint: common.InstanceMetadataFingerprint(split[0], []byte(split[1])),
				Instance:    datastore.KeyForObj(ctx, inst),
			}
			if err := datastore.Get(ctx, meta); err != datastore.ErrNoSuchEntity {
				assert.Loosely(t, err, should.BeNil)
				return meta
			}
			return nil
		}

		inst := putInst("a/b/c", digest, nil, nil)

		impl := newMockImpl(&meta, nil)
		impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					EnableLegacyAclFallback: true,
				},
				Realm: "project:realm",
			}, nil
		}

		return &fixture{
			as:    as,
			impl:  impl,
			inst:  inst,
			getMD: getMD,
		}
	}

	t.Run("AttachMetadata via realm permission with attribute", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.AttachMetadata(f.as("realm-md-writer@example.com"), &repopb.AttachMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Metadata: md("k0:0", "k0:1"),
		})
		assert.NoErr(t, err)
		assert.Loosely(t, f.getMD(f.inst, "k0:0").AttachedBy, should.Equal("user:realm-md-writer@example.com"))
		assert.Loosely(t, f.getMD(f.inst, "k0:1").AttachedBy, should.Equal("user:realm-md-writer@example.com"))

		// Second metadata key "k1" is not allowed; permitted "k0:2" is not attached either.
		_, err = f.impl.AttachMetadata(f.as("realm-md-writer@example.com"), &repopb.AttachMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Metadata: md("k0:2", "k1:1"),
		})
		assert.Loosely(t, f.getMD(f.inst, "k0:2"), should.BeNil)
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "is not allowed to see it")
	})

	t.Run("DetachMetadata via realm permission with attribute", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.AttachMetadata(f.as("writer@google.com"), &repopb.AttachMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Metadata: md("k0:0", "k0:1", "k1:1"),
		})
		assert.NoErr(t, err)

		// Missing permReadInstanceMetadata fails even when permDetachInstanceMetadata is granted.
		_, err = f.impl.DetachMetadata(f.as("realm-md-detacher-no-read@example.com"), &repopb.DetachMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Metadata: md("k0:0"),
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "is not allowed to see it")

		// Key "k1" is not allowed by key-value.
		_, err = f.impl.DetachMetadata(f.as("realm-md-detacher@example.com"), &repopb.DetachMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Metadata: md("k0:0", "k1:1"),
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "is not allowed to see it")
		assert.Loosely(t, f.getMD(f.inst, "k0:0"), should.NotBeNil)

		// Key "k1" is not allowed by fingerprint either.
		_, err = f.impl.DetachMetadata(f.as("realm-md-detacher@example.com"), &repopb.DetachMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Metadata: []*repopb.InstanceMetadata{
				{Fingerprint: common.InstanceMetadataFingerprint("k0", []byte{'0'})},
				{Fingerprint: common.InstanceMetadataFingerprint("k1", []byte{'1'})},
			},
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "is not allowed to see it")
		assert.Loosely(t, f.getMD(f.inst, "k0:0"), should.NotBeNil)
		assert.Loosely(t, f.getMD(f.inst, "k1:1"), should.NotBeNil)

		// Key "k0" is allowed by key-value and by fingerprint.
		_, err = f.impl.DetachMetadata(f.as("realm-md-detacher@example.com"), &repopb.DetachMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Metadata: []*repopb.InstanceMetadata{
				{Key: "k0", Value: []byte{'0'}},
				{Fingerprint: common.InstanceMetadataFingerprint("k0", []byte{'1'})},
			},
		})
		assert.NoErr(t, err)
		assert.Loosely(t, f.getMD(f.inst, "k0:0"), should.BeNil)
		assert.Loosely(t, f.getMD(f.inst, "k0:1"), should.BeNil)
		assert.Loosely(t, f.getMD(f.inst, "k1:1"), should.NotBeNil)
	})

	t.Run("ListMetadata via realm permission", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.AttachMetadata(f.as("writer@google.com"), &repopb.AttachMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Metadata: md("k1:1"),
		})
		assert.NoErr(t, err)

		resp, err := f.impl.ListMetadata(f.as("realm-md-reader@example.com"), &repopb.ListMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, resp.Metadata, should.HaveLength(1))
	})

	t.Run("AttachMetadata/DetachMetadata/ListMetadata happy path", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.AttachMetadata(f.as("writer@google.com"), &repopb.AttachMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Metadata: md("k0:0", "k1:1"),
		})
		assert.Loosely(t, err, should.BeNil)

		// Attached both.
		assert.Loosely(t, f.getMD(f.inst, "k0:0").AttachedBy, should.Equal("user:writer@google.com"))
		assert.Loosely(t, f.getMD(f.inst, "k1:1").AttachedBy, should.Equal("user:writer@google.com"))

		// Can retrieve it all.
		resp, err := f.impl.ListMetadata(f.as("reader@example.com"), &repopb.ListMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp.Metadata, should.HaveLength(2))

		// Can retrieve an individual key.
		resp, err = f.impl.ListMetadata(f.as("reader@example.com"), &repopb.ListMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Keys:     []string{"k0"},
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp.Metadata, should.HaveLength(1))

		// Detaching requires OWNER. Detach one by giving a KV pair, and another
		// via its fingerprint.
		_, err = f.impl.DetachMetadata(f.as("owner@google.com"), &repopb.DetachMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Metadata: []*repopb.InstanceMetadata{
				{
					Key:   "k0",
					Value: []byte{'0'},
				},
				{
					Fingerprint: common.InstanceMetadataFingerprint("k1", []byte{'1'}),
				},
			},
		})
		assert.Loosely(t, err, should.BeNil)

		// Missing now.
		assert.Loosely(t, f.getMD(f.inst, "k0:0"), should.BeNil)
		assert.Loosely(t, f.getMD(f.inst, "k1:1"), should.BeNil)
	})

	t.Run("Bad package", func(t *testing.T) {
		t.Run("AttachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachMetadata(f.as("writer@google.com"), &repopb.AttachMetadataRequest{
				Package:  "a/b//",
				Instance: objRef,
				Metadata: md("k:0", "k:1"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'package'"))
		})
		t.Run("DetachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachMetadata(f.as("owner@google.com"), &repopb.DetachMetadataRequest{
				Package:  "a/b//",
				Instance: objRef,
				Metadata: md("k:0", "k:1"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'package'"))
		})
		t.Run("ListMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.ListMetadata(f.as("reader@example.com"), &repopb.ListMetadataRequest{
				Package:  "a/b//",
				Instance: objRef,
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'package'"))
		})
	})

	t.Run("Bad ObjectRef", func(t *testing.T) {
		t.Run("AttachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachMetadata(f.as("writer@google.com"), &repopb.AttachMetadataRequest{
				Package:  "a/b/c",
				Metadata: md("k:0", "k:1"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'instance'"))
		})
		t.Run("DetachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachMetadata(f.as("owner@google.com"), &repopb.DetachMetadataRequest{
				Package:  "a/b/c",
				Metadata: md("k:0", "k:1"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'instance'"))
		})
		t.Run("ListMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.ListMetadata(f.as("reader@example.com"), &repopb.ListMetadataRequest{
				Package: "a/b/c",
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'instance'"))
		})
	})

	t.Run("Empty metadata list", func(t *testing.T) {
		t.Run("AttachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachMetadata(f.as("writer@google.com"), &repopb.AttachMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("cannot be empty"))
		})
		t.Run("DetachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachMetadata(f.as("owner@google.com"), &repopb.DetachMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("cannot be empty"))
		})
	})

	t.Run("Bad metadata key", func(t *testing.T) {
		t.Run("AttachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachMetadata(f.as("writer@google.com"), &repopb.AttachMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Metadata: md("ZZZ:0"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike(`invalid metadata key`))
		})
		t.Run("DetachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachMetadata(f.as("owner@google.com"), &repopb.DetachMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Metadata: md("ZZZ:0"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike(`invalid metadata key`))
		})
		t.Run("ListMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.ListMetadata(f.as("reader@example.com"), &repopb.ListMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Keys:     []string{"ZZZ"},
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike(`invalid metadata key`))
		})
		t.Run("ListMetadata too many keys", func(t *testing.T) {
			f := setup(t)
			keys := make([]string, maxListMetadataKeys+1)
			for i := range keys {
				keys[i] = fmt.Sprintf("k-%d", i)
			}
			_, err := f.impl.ListMetadata(f.as("reader@example.com"), &repopb.ListMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Keys:     keys,
			})
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.ErrIsLike(t, err, "too many keys")
		})
		t.Run("ListMetadata duplicate keys", func(t *testing.T) {
			f := setup(t)
			assert.NoErr(t, model.AttachMetadata(f.as("writer@google.com"), f.inst, md("k:0")))
			resp, err := f.impl.ListMetadata(f.as("reader@example.com"), &repopb.ListMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Keys:     []string{"k", "k"},
			})
			assert.NoErr(t, err)
			assert.That(t, len(resp.Metadata), should.Equal(1))
			assert.That(t, resp.Metadata[0].Key, should.Equal("k"))
		})
	})

	t.Run("Bad metadata value", func(t *testing.T) {
		t.Run("AttachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachMetadata(f.as("writer@google.com"), &repopb.AttachMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Metadata: md("k:" + strings.Repeat("z", 512*1024+1)),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike(`metadata with key "k": the metadata value is too long`))
		})
		t.Run("DetachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachMetadata(f.as("owner@google.com"), &repopb.DetachMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Metadata: md("k:" + strings.Repeat("z", 512*1024+1)),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike(`metadata with key "k": the metadata value is too long`))
		})
	})

	t.Run("Bad metadata content type in AttachMetadata", func(t *testing.T) {
		f := setup(t)
		m := md("k:0")
		m[0].ContentType = "zzz zzz"
		_, err := f.impl.AttachMetadata(f.as("writer@google.com"), &repopb.AttachMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Metadata: m,
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike(`metadata with key "k": bad content type "zzz zzz`))
	})

	t.Run("Bad fingerprint in DetachMetadata", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.DetachMetadata(f.as("owner@google.com"), &repopb.DetachMetadataRequest{
			Package:  "a/b/c",
			Instance: objRef,
			Metadata: []*repopb.InstanceMetadata{
				{Fingerprint: "bad"},
			},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike(`bad metadata fingerprint "bad"`))
	})

	t.Run("Reserved luci- metadata key in DetachMetadata", func(t *testing.T) {
		t.Run("By key", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachMetadata(f.as("owner@google.com"), &repopb.DetachMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Metadata: md("luci-foo:bar"),
			})
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.ErrIsLike(t, err, "`luci-` prefix is reserved for internal use")
		})

		t.Run("By fingerprint", func(t *testing.T) {
			f := setup(t)
			assert.NoErr(t, model.AttachMetadata(f.as("owner@google.com"), f.inst, md("luci-foo:bar")))
			fp := common.InstanceMetadataFingerprint("luci-foo", []byte("bar"))

			_, err := f.impl.DetachMetadata(f.as("owner@google.com"), &repopb.DetachMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Metadata: []*repopb.InstanceMetadata{
					{Fingerprint: fp},
				},
			})
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.ErrIsLike(t, err, "`luci-` prefix is reserved for internal use")
			assert.Loosely(t, f.getMD(f.inst, "luci-foo:bar"), should.NotBeNil)
		})
	})

	t.Run("No access", func(t *testing.T) {
		t.Run("AttachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachMetadata(f.as("reader@example.com"), &repopb.AttachMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Metadata: md("k:0", "k:1"),
			})
			assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.ErrIsLike(t, err, `missing the cipd.packages.writeInstanceMetadata{cipd.instance.metadataKey:"k"} permission`)
		})
		t.Run("DetachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachMetadata(f.as("writer@google.com"), &repopb.DetachMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
				Metadata: md("k:0", "k:1"),
			})
			assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.ErrIsLike(t, err, `missing the cipd.packages.detachInstanceMetadata{cipd.instance.metadataKey:"k"} permission`)
		})
		t.Run("ListMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.ListMetadata(f.as("unknown@google.com"), &repopb.ListMetadataRequest{
				Package:  "a/b/c",
				Instance: objRef,
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
			assert.Loosely(t, err, should.ErrLike("is not allowed to see it"))
		})
	})

	t.Run("Missing package", func(t *testing.T) {
		t.Run("AttachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachMetadata(f.as("writer@google.com"), &repopb.AttachMetadataRequest{
				Package:  "a/b/c/missing",
				Instance: objRef,
				Metadata: md("k:0", "k:1"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such package"))
		})
		t.Run("DetachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachMetadata(f.as("owner@google.com"), &repopb.DetachMetadataRequest{
				Package:  "a/b/c/missing",
				Instance: objRef,
				Metadata: md("k:0", "k:1"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such package"))
		})
		t.Run("ListMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.ListMetadata(f.as("reader@example.com"), &repopb.ListMetadataRequest{
				Package:  "a/b/c/missing",
				Instance: objRef,
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such package"))
		})
	})

	t.Run("Missing instance", func(t *testing.T) {
		missingRef := &caspb.ObjectRef{
			HashAlgo:  caspb.HashAlgo_SHA1,
			HexDigest: strings.Repeat("b", 40),
		}
		t.Run("AttachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.AttachMetadata(f.as("writer@google.com"), &repopb.AttachMetadataRequest{
				Package:  "a/b/c",
				Instance: missingRef,
				Metadata: md("k:0", "k:1"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such instance"))
		})
		t.Run("DetachMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.DetachMetadata(f.as("owner@google.com"), &repopb.DetachMetadataRequest{
				Package:  "a/b/c",
				Instance: missingRef,
				Metadata: md("k:0", "k:1"),
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such instance"))
		})
		t.Run("ListMetadata", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.ListMetadata(f.as("reader@example.com"), &repopb.ListMetadataRequest{
				Package:  "a/b/c",
				Instance: missingRef,
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such instance"))
		})
	})
}

////////////////////////////////////////////////////////////////////////////////
// Version resolution and instance info fetching.

func TestResolveVersion(t *testing.T) {
	t.Parallel()

	ctx, _, as := testutil.TestingContext(
		authtest.MockPermission("user:realm-resolver@example.com", "project:realm", perm.ResolveVersion.Perm()),
		authtest.MockPermission("user:realm-resolver-info@example.com", "project:realm", perm.ResolveVersion.Perm()),
		authtest.MockPermission("user:realm-resolver-info@example.com", "project:realm", perm.ReadInstanceInfo.Perm()),
	)
	ctx = as("reader@example.com")

	meta := testutil.MetadataStore{}
	meta.Populate("a", &repopb.PrefixMetadata{
		Acls: []*repopb.PrefixMetadata_ACL{
			{
				Role:       repopb.Role_READER,
				Principals: []string{"user:reader@example.com"},
			},
		},
	})
	impl := newMockImpl(&meta, nil)
	impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
		return &prefixcfg.Entry{
			Global: prefixcfg.DefaultGlobalGroups(),
			Service: &prefixcfg.ServiceEntry{
				EnableLegacyAclFallback: true,
			},
			Realm: "project:realm",
		}, nil
	}

	pkg := &model.Package{Name: "a/pkg"}
	inst1 := &model.Instance{
		InstanceID:   strings.Repeat("1", 40),
		Package:      model.PackageKey(ctx, "a/pkg"),
		RegisteredBy: "user:1@google.com",
	}
	inst2 := &model.Instance{
		InstanceID:   strings.Repeat("2", 40),
		Package:      model.PackageKey(ctx, "a/pkg"),
		RegisteredBy: "user:2@google.com",
	}

	assert.Loosely(t, datastore.Put(ctx, pkg, inst1, inst2), should.BeNil)
	assert.Loosely(t, model.SetRef(ctx, "latest", inst2), should.BeNil)
	assert.Loosely(t, model.AttachTags(ctx, inst1, []*repopb.Tag{
		{Key: "ver", Value: "1"},
		{Key: "ver", Value: "ambiguous"},
	}), should.BeNil)
	assert.Loosely(t, model.AttachTags(ctx, inst2, []*repopb.Tag{
		{Key: "ver", Value: "2"},
		{Key: "ver", Value: "ambiguous"},
	}), should.BeNil)

	t.Run("Happy path", func(t *testing.T) {
		inst, err := impl.ResolveVersion(ctx, &repopb.ResolveVersionRequest{
			Package: "a/pkg",
			Version: "latest",
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, inst, should.Match(inst2.Proto(true)))

		inst, err = impl.ResolveVersion(as("realm-resolver@example.com"), &repopb.ResolveVersionRequest{
			Package: "a/pkg",
			Version: "latest",
		})
		assert.NoErr(t, err)
		// false because realm-resolver does not have permReadInstanceInfo.
		assert.Loosely(t, inst, should.Match(inst2.Proto(false)))

		inst, err = impl.ResolveVersion(as("realm-resolver-info@example.com"), &repopb.ResolveVersionRequest{
			Package: "a/pkg",
			Version: "ver:2",
		})
		assert.NoErr(t, err)
		assert.Loosely(t, inst, should.Match(inst2.Proto(true)))
	})

	t.Run("Bad package name", func(t *testing.T) {
		_, err := impl.ResolveVersion(ctx, &repopb.ResolveVersionRequest{
			Package: "///",
			Version: "latest",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("bad 'package'"))
	})

	t.Run("Bad version name", func(t *testing.T) {
		_, err := impl.ResolveVersion(ctx, &repopb.ResolveVersionRequest{
			Package: "a/pkg",
			Version: "::",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("bad 'version'"))
	})

	t.Run("No access", func(t *testing.T) {
		_, err := impl.ResolveVersion(ctx, &repopb.ResolveVersionRequest{
			Package: "b",
			Version: "latest",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, err, should.ErrLike("is not allowed to see it"))
	})

	t.Run("Missing package", func(t *testing.T) {
		_, err := impl.ResolveVersion(ctx, &repopb.ResolveVersionRequest{
			Package: "a/b",
			Version: "latest",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, err, should.ErrLike("no such package"))
	})

	t.Run("Missing instance", func(t *testing.T) {
		_, err := impl.ResolveVersion(ctx, &repopb.ResolveVersionRequest{
			Package: "a/pkg",
			Version: strings.Repeat("f", 40),
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, err, should.ErrLike("no such instance"))
	})

	t.Run("Missing ref", func(t *testing.T) {
		_, err := impl.ResolveVersion(ctx, &repopb.ResolveVersionRequest{
			Package: "a/pkg",
			Version: "missing",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, err, should.ErrLike("no such ref"))
	})

	t.Run("Missing tag", func(t *testing.T) {
		_, err := impl.ResolveVersion(ctx, &repopb.ResolveVersionRequest{
			Package: "a/pkg",
			Version: "ver:missing",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, err, should.ErrLike("no such tag"))
	})

	t.Run("Ambiguous tag", func(t *testing.T) {
		_, err := impl.ResolveVersion(ctx, &repopb.ResolveVersionRequest{
			Package: "a/pkg",
			Version: "ver:ambiguous",
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.FailedPrecondition))
		assert.Loosely(t, err, should.ErrLike("ambiguity when resolving the tag"))
	})
}

func TestGetInstanceURLAndDownloads(t *testing.T) {
	t.Parallel()

	type fixture struct {
		ctx         context.Context
		as          func(string) context.Context
		prefixCfgPb *prefixcfg.ServiceEntry
		impl        *repoImpl
		inst        *model.Instance
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _, as := testutil.TestingContext(
			authtest.MockPermission("user:realm-data-reader@example.com", "project:realm", perm.ReadInstanceData.Perm()),
			authtest.MockPermission("user:realm-resolver-only@example.com", "project:realm", perm.ResolveVersion.Perm()),
		)
		ctx = as("reader@example.com")

		meta := testutil.MetadataStore{}
		meta.Populate("a", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_READER,
					Principals: []string{"user:reader@example.com"},
				},
			},
		})

		prefixCfgPb := &prefixcfg.ServiceEntry{
			EnableLegacyAclFallback: true,
		}

		cas := &testutil.MockCAS{}
		impl := newMockImpl(&meta, cas)
		impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{Global: prefixcfg.DefaultGlobalGroups(), Service: prefixCfgPb, Realm: "project:realm"}, nil
		}
		impl.lookupBillingProject = func(ctx context.Context, luciProject, prefix string) (string, error) {
			return "gcs-" + luciProject, nil
		}

		inst := &model.Instance{
			InstanceID:   strings.Repeat("1", 40),
			Package:      model.PackageKey(ctx, "a/pkg"),
			RegisteredBy: "user:1@google.com",
		}
		assert.Loosely(t, datastore.Put(ctx, &model.Package{Name: "a/pkg"}, inst), should.BeNil)

		cas.GetObjectURLImpl = func(_ context.Context, r *caspb.GetObjectURLRequest) (*caspb.ObjectURL, error) {
			assert.Loosely(t, r.Object.HashAlgo, should.Equal(caspb.HashAlgo_SHA1))
			assert.Loosely(t, r.Object.HexDigest, should.Equal(inst.InstanceID))
			values := make(url.Values)
			if r.DownloadFilename != "" {
				values.Add("d", r.DownloadFilename)
			}
			if r.UserProject != "" {
				values.Add("p", r.UserProject)
			}
			signed := fmt.Sprintf("http://example.com/%s", r.Object.HexDigest)
			if len(values) > 0 {
				signed += "?" + values.Encode()
			}
			return &caspb.ObjectURL{
				SignedUrl: signed,
			}, nil
		}

		return &fixture{
			ctx:         ctx,
			as:          as,
			prefixCfgPb: prefixCfgPb,
			impl:        impl,
			inst:        inst,
		}
	}

	t.Run("GetInstanceURL", func(t *testing.T) {
		t.Run("Happy path", func(t *testing.T) {
			f := setup(t)
			resp, err := f.impl.GetInstanceURL(f.ctx, &repopb.GetInstanceURLRequest{
				Package:  f.inst.Package.StringID(),
				Instance: f.inst.Proto(true).Instance,
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp, should.Match(&caspb.ObjectURL{
				SignedUrl: "http://example.com/1111111111111111111111111111111111111111",
			}))

			resp, err = f.impl.GetInstanceURL(f.as("realm-data-reader@example.com"), &repopb.GetInstanceURLRequest{
				Package:  f.inst.Package.StringID(),
				Instance: f.inst.Proto(true).Instance,
			})
			assert.NoErr(t, err)
			assert.Loosely(t, resp, should.Match(&caspb.ObjectURL{
				SignedUrl: "http://example.com/1111111111111111111111111111111111111111",
			}))
		})

		t.Run("Happy path with user project", func(t *testing.T) {
			f := setup(t)
			f.prefixCfgPb.OwningLuciProject = "luci-proj"
			resp, err := f.impl.GetInstanceURL(f.ctx, &repopb.GetInstanceURLRequest{
				Package:  f.inst.Package.StringID(),
				Instance: f.inst.Proto(true).Instance,
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp, should.Match(&caspb.ObjectURL{
				SignedUrl: "http://example.com/1111111111111111111111111111111111111111?p=gcs-luci-proj",
			}))
		})

		t.Run("Bad package name", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.GetInstanceURL(f.ctx, &repopb.GetInstanceURLRequest{
				Package:  "///",
				Instance: f.inst.Proto(true).Instance,
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'package'"))
		})

		t.Run("Bad instance", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.GetInstanceURL(f.ctx, &repopb.GetInstanceURLRequest{
				Package: "a/pkg",
				Instance: &caspb.ObjectRef{
					HashAlgo:  caspb.HashAlgo_SHA1,
					HexDigest: "huh",
				},
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("bad 'instance'"))
		})

		t.Run("No access", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.GetInstanceURL(f.ctx, &repopb.GetInstanceURLRequest{
				Package:  "b",
				Instance: f.inst.Proto(true).Instance,
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
			assert.Loosely(t, err, should.ErrLike("is not allowed to see it"))
		})

		t.Run("Missing package", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.GetInstanceURL(f.ctx, &repopb.GetInstanceURLRequest{
				Package:  "a/missing",
				Instance: f.inst.Proto(true).Instance,
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such package"))
		})

		t.Run("Missing instance", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.GetInstanceURL(f.ctx, &repopb.GetInstanceURLRequest{
				Package: "a/pkg",
				Instance: &caspb.ObjectRef{
					HashAlgo:  caspb.HashAlgo_SHA1,
					HexDigest: strings.Repeat("f", 40),
				},
			})
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such instance"))
		})
	})

	t.Run("Raw download handler", func(t *testing.T) {
		call := func(f *fixture, path string) *httptest.ResponseRecorder {
			rr := httptest.NewRecorder()
			adaptGrpcErr(f.impl.handlePackageDownload)(&router.Context{
				Request: (&http.Request{}).WithContext(f.ctx),
				Params: httprouter.Params{
					{Key: "path", Value: path},
				},
				Writer: rr,
			})
			return rr
		}

		t.Run("Happy path", func(t *testing.T) {
			f := setup(t)
			rr := call(f, "/a/pkg/+/1111111111111111111111111111111111111111")
			assert.Loosely(t, rr.Code, should.Equal(http.StatusFound))
			assert.Loosely(t, rr.Header().Get("Location"), should.Equal("http://example.com/1111111111111111111111111111111111111111?d=a-pkg.zip"))
			assert.Loosely(t, rr.Header().Get(cipdInstanceHeader), should.Equal(f.inst.InstanceID))
		})

		t.Run("Malformed URL", func(t *testing.T) {
			f := setup(t)
			rr := call(f, "huh")
			assert.Loosely(t, rr.Code, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("the URL should have form"))
		})

		t.Run("Bad package name", func(t *testing.T) {
			f := setup(t)
			rr := call(f, "/???/+/live")
			assert.Loosely(t, rr.Code, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("invalid package name"))
		})

		t.Run("Bad version", func(t *testing.T) {
			f := setup(t)
			rr := call(f, "/pkg/+/???")
			assert.Loosely(t, rr.Code, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("bad version"))
		})

		t.Run("No access", func(t *testing.T) {
			f := setup(t)
			rr := call(f, "/b/+/live")
			assert.Loosely(t, rr.Code, should.Equal(http.StatusForbidden))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("is not allowed to see it"))

			// Has permResolveVersion on "a/pkg", but lacks permReadInstanceData.
			f.ctx = f.as("realm-resolver-only@example.com")
			rr = call(f, "/a/pkg/+/1111111111111111111111111111111111111111")
			assert.Loosely(t, rr.Code, should.Equal(http.StatusForbidden))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("is not allowed to see it"))
		})

		t.Run("Missing package", func(t *testing.T) {
			f := setup(t)
			rr := call(f, "/a/missing/+/live")
			assert.Loosely(t, rr.Code, should.Equal(http.StatusNotFound))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("no such package"))
		})

		t.Run("Missing instance", func(t *testing.T) {
			f := setup(t)
			rr := call(f, "/a/pkg/+/1111111111111111111111111111111111111112")
			assert.Loosely(t, rr.Code, should.Equal(http.StatusNotFound))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("no such instance"))
		})
	})
}

func TestDescribeInstance(t *testing.T) {
	t.Parallel()

	type fixture struct {
		ctx  context.Context
		as   func(string) context.Context
		impl *repoImpl
		inst *model.Instance
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _, as := testutil.TestingContext(
			authtest.MockPermission("user:partial-reader@example.com", "project:realm", perm.ReadInstanceData.Perm()),
			authtest.MockPermission("user:partial-reader@example.com", "project:realm", perm.ReadInstanceInfo.Perm()),
			authtest.MockPermission("user:partial-reader@example.com", "project:realm", perm.ReadInstanceTags.Perm()),
			authtest.MockPermission("user:data-only@example.com", "project:realm", perm.ReadInstanceData.Perm()),
		)
		ctx = as("reader@example.com")

		meta := testutil.MetadataStore{}
		meta.Populate("a", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_READER,
					Principals: []string{"user:reader@example.com"},
				},
			},
		})

		impl := newMockImpl(&meta, nil)
		impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					EnableLegacyAclFallback: true,
				},
				Realm: "project:realm",
			}, nil
		}

		inst := &model.Instance{
			InstanceID:   strings.Repeat("1", 40),
			Package:      model.PackageKey(ctx, "a/pkg"),
			RegisteredBy: "user:1@google.com",
			RegisteredTs: testutil.TestTime,
		}
		assert.Loosely(t, datastore.Put(ctx, &model.Package{Name: "a/pkg"}, inst), should.BeNil)

		return &fixture{
			ctx:  ctx,
			as:   as,
			impl: impl,
			inst: inst,
		}
	}

	t.Run("Happy path, basic info", func(t *testing.T) {
		f := setup(t)
		resp, err := f.impl.DescribeInstance(f.ctx, &repopb.DescribeInstanceRequest{
			Package:  "a/pkg",
			Instance: f.inst.Proto(true).Instance,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(&repopb.DescribeInstanceResponse{
			Instance: f.inst.Proto(true),
		}))
	})

	t.Run("Happy path, full info", func(t *testing.T) {
		f := setup(t)
		model.AttachTags(f.as("tag@google.com"), f.inst, []*repopb.Tag{
			{Key: "a", Value: "0"},
			{Key: "a", Value: "1"},
		})

		model.SetRef(f.as("ref@google.com"), "ref_a", f.inst)
		model.SetRef(f.as("ref@google.com"), "ref_b", f.inst)

		model.AttachMetadata(f.as("metadata@google.com"), f.inst, []*repopb.InstanceMetadata{
			{
				Key:         "foo",
				Value:       []byte("bar"),
				ContentType: "image/png",
			},
			{
				Key:         "bar",
				Value:       []byte("baz"),
				ContentType: "text/plain",
			},
		})

		f.inst.ProcessorsSuccess = []string{"proc"}
		datastore.Put(f.ctx, f.inst, &model.ProcessingResult{
			ProcID:    "proc",
			Instance:  datastore.KeyForObj(f.ctx, f.inst),
			Success:   true,
			CreatedTs: testutil.TestTime,
		})

		resp, err := f.impl.DescribeInstance(f.ctx, &repopb.DescribeInstanceRequest{
			Package:            "a/pkg",
			Instance:           f.inst.Proto(true).Instance,
			DescribeTags:       true,
			DescribeRefs:       true,
			DescribeProcessors: true,
			DescribeMetadata:   true,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(&repopb.DescribeInstanceResponse{
			Instance: f.inst.Proto(true),
			Tags: []*repopb.Tag{
				{
					Key:        "a",
					Value:      "0",
					AttachedBy: "user:tag@google.com",
					AttachedTs: timestamppb.New(testutil.TestTime),
				},
				{
					Key:        "a",
					Value:      "1",
					AttachedBy: "user:tag@google.com",
					AttachedTs: timestamppb.New(testutil.TestTime),
				},
			},
			Refs: []*repopb.Ref{
				{
					Name:       "ref_a",
					Package:    "a/pkg",
					Instance:   f.inst.Proto(true).Instance,
					ModifiedBy: "user:ref@google.com",
					ModifiedTs: timestamppb.New(testutil.TestTime),
				},
				{
					Name:       "ref_b",
					Package:    "a/pkg",
					Instance:   f.inst.Proto(true).Instance,
					ModifiedBy: "user:ref@google.com",
					ModifiedTs: timestamppb.New(testutil.TestTime),
				},
			},
			Processors: []*repopb.Processor{
				{
					Id:         "proc",
					State:      repopb.Processor_SUCCEEDED,
					FinishedTs: timestamppb.New(testutil.TestTime),
				},
			},
			// Note that metadata is returned LIFO.
			Metadata: []*repopb.InstanceMetadata{
				{
					Key:         "bar",
					Value:       []byte("baz"),
					ContentType: "text/plain",
					Fingerprint: "aec8a983ee3429852adfcfecacad886d",
					AttachedBy:  "user:metadata@google.com",
					AttachedTs:  timestamppb.New(testutil.TestTime),
				},
				{
					Key:         "foo",
					Value:       []byte("bar"),
					ContentType: "image/png",
					Fingerprint: "a765a8beaa9d561d4c5cbed29d8f4e30",
					AttachedBy:  "user:metadata@google.com",
					AttachedTs:  timestamppb.New(testutil.TestTime),
				},
			},
		}))

		// Partial response when caller only has permReadInstanceData, permReadInstanceInfo, and permReadInstanceTags.
		resp, err = f.impl.DescribeInstance(f.as("partial-reader@example.com"), &repopb.DescribeInstanceRequest{
			Package:                "a/pkg",
			Instance:               f.inst.Proto(true).Instance,
			DescribeTags:           true,
			DescribeRefs:           true,
			DescribeProcessors:     true,
			DescribeMetadata:       true,
			OmitUnpermittedDetails: true,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.DescribeInstanceResponse{
			Instance: f.inst.Proto(true),
			Tags: []*repopb.Tag{
				{
					Key:        "a",
					Value:      "0",
					AttachedBy: "user:tag@google.com",
					AttachedTs: timestamppb.New(testutil.TestTime),
				},
				{
					Key:        "a",
					Value:      "1",
					AttachedBy: "user:tag@google.com",
					AttachedTs: timestamppb.New(testutil.TestTime),
				},
			},
			Omitted: &repopb.DescribeInstanceResponse_Omitted{
				Refs:       true,
				Processors: true,
				Metadata:   true,
			},
		}))
	})

	t.Run("RequireInfo and OmitUnpermittedDetails combinations", func(t *testing.T) {
		f := setup(t)
		// Default (require_info=false, omit_unpermitted_details=false):
		// missing permReadInstanceInfo still succeeds with redacted info and Omitted.Info=true.
		resp, err := f.impl.DescribeInstance(f.as("data-only@example.com"), &repopb.DescribeInstanceRequest{
			Package:  "a/pkg",
			Instance: f.inst.Proto(true).Instance,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.DescribeInstanceResponse{
			Instance: f.inst.Proto(false),
			Omitted: &repopb.DescribeInstanceResponse_Omitted{
				Info: true,
			},
		}))

		// omit_unpermitted_details=true when nothing is omitted leaves Omitted nil.
		resp, err = f.impl.DescribeInstance(f.as("partial-reader@example.com"), &repopb.DescribeInstanceRequest{
			Package:                "a/pkg",
			Instance:               f.inst.Proto(true).Instance,
			DescribeTags:           true,
			OmitUnpermittedDetails: true,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.DescribeInstanceResponse{
			Instance: f.inst.Proto(true),
		}))

		// require_info=true, omit_unpermitted_details=false:
		// fails with PermissionDenied when caller lacks permReadInstanceInfo.
		_, err = f.impl.DescribeInstance(f.as("data-only@example.com"), &repopb.DescribeInstanceRequest{
			Package:     "a/pkg",
			Instance:    f.inst.Proto(true).Instance,
			RequireInfo: true,
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "is not allowed to see it")

		// require_info=true, omit_unpermitted_details=false:
		// succeeds when caller has permReadInstanceInfo.
		resp, err = f.impl.DescribeInstance(f.as("partial-reader@example.com"), &repopb.DescribeInstanceRequest{
			Package:     "a/pkg",
			Instance:    f.inst.Proto(true).Instance,
			RequireInfo: true,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.DescribeInstanceResponse{
			Instance: f.inst.Proto(true),
		}))

		// require_info=true, omit_unpermitted_details=true:
		// require_info is orthogonal to omit_unpermitted_details; missing
		// permReadInstanceInfo still fails with PermissionDenied.
		_, err = f.impl.DescribeInstance(f.as("data-only@example.com"), &repopb.DescribeInstanceRequest{
			Package:                "a/pkg",
			Instance:               f.inst.Proto(true).Instance,
			RequireInfo:            true,
			OmitUnpermittedDetails: true,
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "is not allowed to see it")

		// require_info=true, omit_unpermitted_details=true with unpermitted
		// describe_* field succeeds when caller has permReadInstanceInfo.
		resp, err = f.impl.DescribeInstance(f.as("partial-reader@example.com"), &repopb.DescribeInstanceRequest{
			Package:                "a/pkg",
			Instance:               f.inst.Proto(true).Instance,
			RequireInfo:            true,
			DescribeRefs:           true,
			OmitUnpermittedDetails: true,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, resp, should.Match(&repopb.DescribeInstanceResponse{
			Instance: f.inst.Proto(true),
			Omitted: &repopb.DescribeInstanceResponse_Omitted{
				Refs: true,
			},
		}))

		// omit_unpermitted_details=false with unpermitted describe_* field fails with PermissionDenied.
		_, err = f.impl.DescribeInstance(f.as("partial-reader@example.com"), &repopb.DescribeInstanceRequest{
			Package:      "a/pkg",
			Instance:     f.inst.Proto(true).Instance,
			DescribeRefs: true,
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "is not allowed to see it")

		// Missing permReadInstanceData always fails even with omit_unpermitted_details=true.
		_, err = f.impl.DescribeInstance(f.as("stranger@example.com"), &repopb.DescribeInstanceRequest{
			Package:                "a/pkg",
			Instance:               f.inst.Proto(true).Instance,
			OmitUnpermittedDetails: true,
		})
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.ErrIsLike(t, err, "is not allowed to see it")
	})

	t.Run("Bad package name", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.DescribeInstance(f.ctx, &repopb.DescribeInstanceRequest{
			Package:  "///",
			Instance: f.inst.Proto(true).Instance,
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("bad 'package'"))
	})

	t.Run("Bad instance", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.DescribeInstance(f.ctx, &repopb.DescribeInstanceRequest{
			Package: "a/pkg",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: "huh",
			},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("bad 'instance'"))
	})

	t.Run("No access", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.DescribeInstance(f.ctx, &repopb.DescribeInstanceRequest{
			Package:  "b",
			Instance: f.inst.Proto(true).Instance,
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		assert.Loosely(t, err, should.ErrLike("is not allowed to see it"))
	})

	t.Run("Missing package", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.DescribeInstance(f.ctx, &repopb.DescribeInstanceRequest{
			Package:  "a/missing",
			Instance: f.inst.Proto(true).Instance,
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, err, should.ErrLike("no such package"))
	})

	t.Run("Missing instance", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.DescribeInstance(f.ctx, &repopb.DescribeInstanceRequest{
			Package: "a/pkg",
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: strings.Repeat("f", 40),
			},
		})
		assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
		assert.Loosely(t, err, should.ErrLike("no such instance"))
	})
}

func TestDescribeBootstrapBundle(t *testing.T) {
	t.Parallel()

	defaultRoot := &prefixcfg.Entry{
		Global: prefixcfg.DefaultGlobalGroups(),
		Service: &prefixcfg.ServiceEntry{
			EnableLegacyAclFallback: true,
		},
		Realm: "project:realm",
	}

	expectedFile := func(pkg, extracted string) *repopb.DescribeBootstrapBundleResponse_BootstrapFile {
		return &repopb.DescribeBootstrapBundleResponse_BootstrapFile{
			Package: pkg,
			Instance: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA256,
				HexDigest: strings.Repeat("1", 64),
			},
			File: &caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA256,
				HexDigest: strings.Repeat("a", 64),
			},
			Name: extracted,
			Size: 12345,
		}
	}

	expectedError := func(pkg string, code codes.Code, msg string) *repopb.DescribeBootstrapBundleResponse_BootstrapFile {
		return &repopb.DescribeBootstrapBundleResponse_BootstrapFile{
			Package: pkg,
			Status: &statuspb.Status{
				Code:    int32(code),
				Message: msg,
			},
		}
	}

	type fixture struct {
		ctx     context.Context
		as      func(string) context.Context
		meta    *testutil.MetadataStore
		cfgTree *prefix.Tree[*prefixcfg.Entry]
		impl    *repoImpl
		putInst func(pkg, extracted string)
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _, as := testutil.TestingContext(
			authtest.MockPermission("user:realm-resolver-only@example.com", "project:realm", perm.ResolveVersion.Perm()),
			authtest.MockPermission("user:realm-data-only@example.com", "project:realm", perm.ReadInstanceData.Perm()),
			authtest.MockPermission("user:realm-list-only@example.com", "project:realm", perm.ListInstances.Perm()),
			authtest.MockPermission("user:realm-no-list@example.com", "project:realm", perm.ResolveVersion.Perm()),
			authtest.MockPermission("user:realm-no-list@example.com", "project:realm", perm.ReadInstanceData.Perm()),
			authtest.MockPermission("user:realm-bundle-reader@example.com", "project:realm", perm.ListInstances.Perm()),
			authtest.MockPermission("user:realm-bundle-reader@example.com", "project:realm", perm.ResolveVersion.Perm()),
			authtest.MockPermission("user:realm-bundle-reader@example.com", "project:realm", perm.ReadInstanceData.Perm()),
		)
		ctx = as("reader@example.com")

		meta := &testutil.MetadataStore{}
		meta.Populate("a", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_READER,
					Principals: []string{"user:reader@example.com"},
				},
			},
		})

		f := &fixture{
			ctx:     ctx,
			as:      as,
			meta:    meta,
			cfgTree: makeCfgTree(defaultRoot, nil),
		}

		f.impl = newMockImpl(meta, nil)
		f.impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return f.cfgTree.Get(pkg), nil
		}

		f.putInst = func(pkg, extracted string) {
			t.Helper()
			inst := &model.Instance{
				InstanceID: common.ObjectRefToInstanceID(&caspb.ObjectRef{
					HashAlgo:  caspb.HashAlgo_SHA256,
					HexDigest: strings.Repeat("1", 64),
				}),
				Package:      model.PackageKey(ctx, pkg),
				RegisteredBy: "user:1@google.com",
			}
			if extracted != "" {
				r := &model.ProcessingResult{
					ProcID:   processing.BootstrapPackageExtractorProcID,
					Instance: datastore.KeyForObj(ctx, inst),
				}
				if extracted != "BROKEN" {
					r.Success = true
					r.WriteResult(processing.BootstrapExtractorResult{
						File:       extracted,
						HashAlgo:   "SHA256",
						HashDigest: strings.Repeat("a", 64),
						Size:       12345,
					})
					inst.ProcessorsSuccess = []string{processing.BootstrapPackageExtractorProcID}
				} else {
					r.Error = "Extraction broken"
					inst.ProcessorsFailure = []string{processing.BootstrapPackageExtractorProcID}
				}
				assert.Loosely(t, datastore.Put(ctx, r), should.BeNil)
			}
			assert.Loosely(t, datastore.Put(ctx,
				&model.Package{Name: pkg},
				inst,
				&model.Ref{Name: "latest", Package: inst.Package, InstanceID: inst.InstanceID},
			), should.BeNil)
			datastore.GetTestable(ctx).CatchupIndexes()
		}

		return f
	}

	t.Run("Happy path", func(t *testing.T) {
		f := setup(t)
		f.putInst("a/pkg/var-1", "file1")
		f.putInst("a/pkg/var-2", "file2")
		f.putInst("a/pkg/var-3", "file3")
		f.putInst("a/pkg", "")             // will be ignored
		f.putInst("a/pkg/sun/package", "") // will be ignored

		t.Run("With prefix listing", func(t *testing.T) {
			resp, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
				Prefix:  "a/pkg",
				Version: "latest",
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp, should.Match(&repopb.DescribeBootstrapBundleResponse{
				Files: []*repopb.DescribeBootstrapBundleResponse_BootstrapFile{
					expectedFile("a/pkg/var-1", "file1"),
					expectedFile("a/pkg/var-2", "file2"),
					expectedFile("a/pkg/var-3", "file3"),
				},
			}))

			resp2, err := f.impl.DescribeBootstrapBundle(f.as("realm-bundle-reader@example.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:  "a/pkg",
				Version: "latest",
			})
			assert.NoErr(t, err)
			assert.Loosely(t, resp2, should.Match(resp))
		})

		t.Run("With variants", func(t *testing.T) {
			resp, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
				Prefix:   "a/pkg",
				Variants: []string{"var-3", "var-1"},
				Version:  "latest",
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp, should.Match(&repopb.DescribeBootstrapBundleResponse{
				Files: []*repopb.DescribeBootstrapBundleResponse_BootstrapFile{
					expectedFile("a/pkg/var-3", "file3"),
					expectedFile("a/pkg/var-1", "file1"),
				},
			}))
		})
	})

	t.Run("Partial failure", func(t *testing.T) {
		f := setup(t)
		f.putInst("a/pkg/var-1", "file1")
		f.putInst("a/pkg/var-2", "")

		resp, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
			Prefix:  "a/pkg",
			Version: "latest",
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, resp, should.Match(&repopb.DescribeBootstrapBundleResponse{
			Files: []*repopb.DescribeBootstrapBundleResponse_BootstrapFile{
				expectedFile("a/pkg/var-1", "file1"),
				expectedError("a/pkg/var-2", codes.FailedPrecondition, `"a/pkg/var-2" is not a bootstrap package`),
			},
		}))
	})

	t.Run("Total failure", func(t *testing.T) {
		f := setup(t)
		f.putInst("a/pkg/var-1", "")
		f.putInst("a/pkg/var-2", "")
		f.putInst("a/pkg/var-3", "")

		_, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
			Prefix:  "a/pkg",
			Version: "latest",
		})
		assert.Loosely(t, err, grpccode.ShouldBe(codes.FailedPrecondition))
		assert.Loosely(t, err, should.ErrLike(`"a/pkg/var-1" is not a bootstrap package (and 2 other errors like this)`))
	})

	t.Run("Empty prefix", func(t *testing.T) {
		f := setup(t)
		_, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
			Prefix:  "a/pkg",
			Version: "latest",
		})
		assert.Loosely(t, err, grpccode.ShouldBe(codes.NotFound))
		assert.Loosely(t, err, should.ErrLike(`no packages directly under prefix "a/pkg"`))
	})

	t.Run("Missing version", func(t *testing.T) {
		f := setup(t)
		f.putInst("a/pkg/var-1", "file1")
		_, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
			Prefix:  "a/pkg",
			Version: "not-latest",
		})
		assert.Loosely(t, err, grpccode.ShouldBe(codes.NotFound))
		assert.Loosely(t, err, should.ErrLike(`no such ref`))
	})

	t.Run("Broken processor", func(t *testing.T) {
		f := setup(t)
		f.putInst("a/pkg/var-1", "BROKEN")
		_, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
			Prefix:  "a/pkg",
			Version: "latest",
		})
		assert.Loosely(t, err, grpccode.ShouldBe(codes.Aborted))
		assert.Loosely(t, err, should.ErrLike(`some processors failed to process this instance`))
	})

	t.Run("Request validation", func(t *testing.T) {
		f := setup(t)
		f.putInst("a/pkg/var-1", "file1")

		t.Run("Bad prefix format", func(t *testing.T) {
			_, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
				Prefix:  "///",
				Version: "latest",
			})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})

		t.Run("Variant with /", func(t *testing.T) {
			_, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
				Prefix:   "a/pkg",
				Variants: []string{"some/thing"},
				Version:  "latest",
			})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})

		t.Run("Empty variant", func(t *testing.T) {
			_, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
				Prefix:   "a/pkg",
				Variants: []string{""},
				Version:  "latest",
			})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})

		t.Run("Malformed variant name", func(t *testing.T) {
			_, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
				Prefix:   "a/pkg",
				Variants: []string{"BAD"},
				Version:  "latest",
			})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})

		t.Run("Duplicate variants", func(t *testing.T) {
			_, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
				Prefix:   "a/pkg",
				Variants: []string{"var-1", "var-1"},
				Version:  "latest",
			})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})

		t.Run("Too many variants", func(t *testing.T) {
			variants := make([]string, maxBootstrapVariants+1)
			for i := range variants {
				variants[i] = fmt.Sprintf("var-%d", i)
			}
			_, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
				Prefix:   "a/pkg",
				Variants: variants,
				Version:  "latest",
			})
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.ErrIsLike(t, err, "too many variants")
		})

		t.Run("Canceled context", func(t *testing.T) {
			cctx, cancel := context.WithCancel(f.ctx)
			cancel()
			_, err := f.impl.DescribeBootstrapBundle(cctx, &repopb.DescribeBootstrapBundleRequest{
				Prefix:   "a/pkg",
				Variants: []string{"var-1", "var-2"},
				Version:  "latest",
			})
			assert.That(t, err, grpccode.ShouldBe(codes.Canceled))
		})

		t.Run("Bad version", func(t *testing.T) {
			_, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
				Prefix:  "a/pkg",
				Version: "bad version ID",
			})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})

		t.Run("Not a reader", func(t *testing.T) {
			_, err := f.impl.DescribeBootstrapBundle(f.as("someone@google.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:  "a/pkg",
				Version: "latest",
			})
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))

			// Missing perm.ListInstances on auto-discovery, but explicit variants succeed.
			_, err = f.impl.DescribeBootstrapBundle(f.as("realm-no-list@example.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:  "a/pkg",
				Version: "latest",
			})
			assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.ErrIsLike(t, err, "is not allowed to see it")

			resp, err := f.impl.DescribeBootstrapBundle(f.as("realm-no-list@example.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:   "a/pkg",
				Variants: []string{"var-1"},
				Version:  "latest",
			})
			assert.NoErr(t, err)
			assert.Loosely(t, resp, should.Match(&repopb.DescribeBootstrapBundleResponse{
				Files: []*repopb.DescribeBootstrapBundleResponse_BootstrapFile{
					expectedFile("a/pkg/var-1", "file1"),
				},
			}))

			// Missing perm.ReadInstanceData on explicit variant.
			_, err = f.impl.DescribeBootstrapBundle(f.as("realm-resolver-only@example.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:   "a/pkg",
				Variants: []string{"var-1"},
				Version:  "latest",
			})
			assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.ErrIsLike(t, err, "is not allowed to see it")

			// Missing perm.ResolveVersion on explicit variant.
			_, err = f.impl.DescribeBootstrapBundle(f.as("realm-data-only@example.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:   "a/pkg",
				Variants: []string{"var-1"},
				Version:  "latest",
			})
			assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.ErrIsLike(t, err, "is not allowed to see it")
		})
	})

	t.Run("Subprefix realm overrides", func(t *testing.T) {
		noLegacy := &prefixcfg.ServiceEntry{EnableLegacyAclFallback: false}

		setupSubprefix := func(t *testing.T) *fixture {
			t.Helper()
			f := setup(t)
			f.putInst("a/pkg/var-1", "file1")
			f.putInst("a/pkg/var-2", "file2")
			f.putInst("a/pkg/var-3", "file3")
			return f
		}

		t.Run("Excluded subprefix in auto-discovery and explicit variants", func(t *testing.T) {
			f := setupSubprefix(t)
			f.cfgTree = makeCfgTree(defaultRoot, map[string]*prefixcfg.Entry{
				"a/pkg/var-2": {
					Service: noLegacy,
					Realm:   "project:secret",
				},
			})

			// Auto-discovery excludes a/pkg/var-2.
			resp, err := f.impl.DescribeBootstrapBundle(f.as("realm-bundle-reader@example.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:  "a/pkg",
				Version: "latest",
			})
			assert.NoErr(t, err)
			assert.Loosely(t, resp, should.Match(&repopb.DescribeBootstrapBundleResponse{
				Files: []*repopb.DescribeBootstrapBundleResponse_BootstrapFile{
					expectedFile("a/pkg/var-1", "file1"),
					expectedFile("a/pkg/var-3", "file3"),
				},
			}))

			// Explicit variants reports PermissionDenied on the restricted variant.
			resp, err = f.impl.DescribeBootstrapBundle(f.as("realm-bundle-reader@example.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:   "a/pkg",
				Variants: []string{"var-1", "var-2"},
				Version:  "latest",
			})
			assert.NoErr(t, err)
			assert.Loosely(t, resp, should.Match(&repopb.DescribeBootstrapBundleResponse{
				Files: []*repopb.DescribeBootstrapBundleResponse_BootstrapFile{
					expectedFile("a/pkg/var-1", "file1"),
					expectedError("a/pkg/var-2", codes.PermissionDenied, `prefix "a/pkg/var-2" doesn't exist or "user:realm-bundle-reader@example.com" is not allowed to see it`),
				},
			}))

			// Requesting only the restricted variant fails the RPC with PermissionDenied.
			_, err = f.impl.DescribeBootstrapBundle(f.as("realm-bundle-reader@example.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:   "a/pkg",
				Variants: []string{"var-2"},
				Version:  "latest",
			})
			assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.ErrIsLike(t, err, "is not allowed to see it")
		})

		t.Run("All auto-discovered variants denied returns NotFound", func(t *testing.T) {
			f := setupSubprefix(t)
			// Caller has ListInstances on prefix, but lacks variant read perms.
			_, err := f.impl.DescribeBootstrapBundle(f.as("realm-list-only@example.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:  "a/pkg",
				Version: "latest",
			})
			assert.That(t, err, grpccode.ShouldBe(codes.NotFound))
			assert.ErrIsLike(t, err, `no packages directly under prefix "a/pkg"`)

			// All child variants overridden to an inaccessible realm.
			f.cfgTree = makeCfgTree(defaultRoot, map[string]*prefixcfg.Entry{
				"a/pkg/var-1": {Service: noLegacy, Realm: "project:secret"},
				"a/pkg/var-2": {Service: noLegacy, Realm: "project:secret"},
				"a/pkg/var-3": {Service: noLegacy, Realm: "project:secret"},
			})
			_, err = f.impl.DescribeBootstrapBundle(f.as("realm-bundle-reader@example.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:  "a/pkg",
				Version: "latest",
			})
			assert.That(t, err, grpccode.ShouldBe(codes.NotFound))
			assert.ErrIsLike(t, err, `no packages directly under prefix "a/pkg"`)
		})

		t.Run("Legacy READER blocked by subprefix fallback disable and cached across variants", func(t *testing.T) {
			f := setupSubprefix(t)
			f.cfgTree = makeCfgTree(defaultRoot, map[string]*prefixcfg.Entry{
				"a/pkg/var-2": {
					Service: noLegacy,
					Realm:   "project:secret",
				},
			})
			countedMeta := &countingMetadataStore{MetadataStore: f.meta}
			f.impl.meta = countedMeta

			// Auto-discovery for legacy reader excludes a/pkg/var-2 and fetches
			// metadata at most once across prefix + all variants.
			resp, err := f.impl.DescribeBootstrapBundle(f.ctx, &repopb.DescribeBootstrapBundleRequest{
				Prefix:  "a/pkg",
				Version: "latest",
			})
			assert.NoErr(t, err)
			assert.Loosely(t, resp, should.Match(&repopb.DescribeBootstrapBundleResponse{
				Files: []*repopb.DescribeBootstrapBundleResponse_BootstrapFile{
					expectedFile("a/pkg/var-1", "file1"),
					expectedFile("a/pkg/var-3", "file3"),
				},
			}))
			assert.That(t, countedMeta.getCalls.Load(), should.Equal(int64(1)))

			// Realm-satisfied auto-discovery does not touch legacy metadata.
			countedMeta.getCalls.Store(0)
			resp, err = f.impl.DescribeBootstrapBundle(f.as("realm-bundle-reader@example.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:  "a/pkg",
				Version: "latest",
			})
			assert.NoErr(t, err)
			assert.Loosely(t, resp, should.Match(&repopb.DescribeBootstrapBundleResponse{
				Files: []*repopb.DescribeBootstrapBundleResponse_BootstrapFile{
					expectedFile("a/pkg/var-1", "file1"),
					expectedFile("a/pkg/var-3", "file3"),
				},
			}))
			assert.That(t, countedMeta.getCalls.Load(), should.Equal(int64(0)))
		})

		t.Run("Access granted only on child variant", func(t *testing.T) {
			f := setupSubprefix(t)
			f.cfgTree = makeCfgTree(&prefixcfg.Entry{
				Service: noLegacy,
				Realm:   "project:secret",
			}, map[string]*prefixcfg.Entry{
				"a/pkg/var-2": {
					Service: noLegacy,
					Realm:   "project:realm",
				},
			})

			// Auto-discovery requires access to the prefix itself.
			_, err := f.impl.DescribeBootstrapBundle(f.as("realm-bundle-reader@example.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:  "a/pkg",
				Version: "latest",
			})
			assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.ErrIsLike(t, err, "is not allowed to see it")

			// Explicit variant succeeds for the permitted child variant.
			resp, err := f.impl.DescribeBootstrapBundle(f.as("realm-bundle-reader@example.com"), &repopb.DescribeBootstrapBundleRequest{
				Prefix:   "a/pkg",
				Variants: []string{"var-2"},
				Version:  "latest",
			})
			assert.NoErr(t, err)
			assert.Loosely(t, resp, should.Match(&repopb.DescribeBootstrapBundleResponse{
				Files: []*repopb.DescribeBootstrapBundleResponse_BootstrapFile{
					expectedFile("a/pkg/var-2", "file2"),
				},
			}))
		})
	})
}

////////////////////////////////////////////////////////////////////////////////
// Client bootstrap and legacy API.

func TestClientBootstrap(t *testing.T) {
	t.Parallel()

	goodPlat := "linux-amd64"
	goodDigest := strings.Repeat("f", 64)
	goodIID := common.ObjectRefToInstanceID(&caspb.ObjectRef{
		HashAlgo:  caspb.HashAlgo_SHA256,
		HexDigest: goodDigest,
	})
	goodPkg, err := processing.GetClientPackage(goodPlat)
	assert.Loosely(t, err, should.BeNil)

	res := processing.ClientExtractorResult{}
	res.ClientBinary.HashAlgo = "SHA256"
	res.ClientBinary.HashDigest = strings.Repeat("b", 64)
	res.ClientBinary.AllHashDigests = map[string]string{
		"SHA1":   strings.Repeat("c", 40),
		"SHA256": strings.Repeat("b", 64),
	}
	res.ClientBinary.Size = 123456789101112

	expectedClientURL := fmt.Sprintf("http://fake/%s/%s?d=cipd&blah=zzz", res.ClientBinary.HashAlgo, res.ClientBinary.HashDigest)

	type fixture struct {
		ctx   context.Context
		as    func(string) context.Context
		impl  *repoImpl
		inst  *model.Instance
		proc  *model.ProcessingResult
		setup func(res *processing.ClientExtractorResult, fail string) (*model.Instance, *model.ProcessingResult)
	}

	newFixture := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _, as := testutil.TestingContext(
			authtest.MockPermission("user:realm-client-data-only@example.com", "project:realm", perm.ReadInstanceData.Perm()),
			authtest.MockPermission("user:realm-client-reader@example.com", "project:realm", perm.ReadInstanceData.Perm()),
			authtest.MockPermission("user:realm-client-reader@example.com", "project:realm", perm.ReadInstanceInfo.Perm()),
			authtest.MockPermission("user:realm-resolver-only@example.com", "project:realm", perm.ResolveVersion.Perm()),
		)
		ctx = as("reader@example.com")

		meta := testutil.MetadataStore{}
		meta.Populate("", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_READER,
					Principals: []string{"user:reader@example.com"},
				},
			},
		})

		cas := testutil.MockCAS{
			GetObjectURLImpl: func(_ context.Context, r *caspb.GetObjectURLRequest) (*caspb.ObjectURL, error) {
				return &caspb.ObjectURL{
					SignedUrl: fmt.Sprintf("http://fake/%s/%s?d=%s&blah=zzz", r.Object.HashAlgo, r.Object.HexDigest, r.DownloadFilename),
				}, nil
			},
		}

		impl := newMockImpl(&meta, &cas)
		impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					EnableLegacyAclFallback: true,
				},
				Realm: "project:realm",
			}, nil
		}

		setup := func(res *processing.ClientExtractorResult, fail string) (*model.Instance, *model.ProcessingResult) {
			t.Helper()
			pkgName, err := processing.GetClientPackage(goodPlat)
			assert.Loosely(t, err, should.BeNil)
			pkg := &model.Package{Name: pkgName}
			inst := &model.Instance{
				InstanceID: goodIID,
				Package:    datastore.KeyForObj(ctx, pkg),
			}
			proc := &model.ProcessingResult{
				ProcID:   processing.ClientExtractorProcID,
				Instance: datastore.KeyForObj(ctx, inst),
			}
			if res != nil {
				proc.Success = true
				proc.WriteResult(res)
				inst.ProcessorsSuccess = []string{proc.ProcID}
			} else {
				proc.Error = fail
				inst.ProcessorsFailure = []string{proc.ProcID}
			}
			assert.Loosely(t, datastore.Put(ctx, pkg, inst, proc), should.BeNil)
			return inst, proc
		}

		inst, proc := setup(&res, "")

		return &fixture{
			ctx:   ctx,
			as:    as,
			impl:  impl,
			inst:  inst,
			proc:  proc,
			setup: setup,
		}
	}

	t.Run("Bootstrap endpoint", func(t *testing.T) {
		call := func(f *fixture, plat, ver string) *httptest.ResponseRecorder {
			form := url.Values{}
			form.Add("platform", plat)
			form.Add("version", ver)
			rr := httptest.NewRecorder()
			adaptGrpcErr(f.impl.handleClientBootstrap)(&router.Context{
				Request: (&http.Request{Form: form}).WithContext(f.ctx),
				Writer:  rr,
			})
			return rr
		}

		t.Run("Happy path", func(t *testing.T) {
			f := newFixture(t)
			rr := call(f, goodPlat, goodIID)
			assert.Loosely(t, rr.Code, should.Equal(http.StatusFound))
			assert.Loosely(t, rr.Header().Get("Location"), should.Equal(expectedClientURL))
			assert.Loosely(t, rr.Header().Get(cipdInstanceHeader), should.Equal(goodIID))
		})

		t.Run("No plat", func(t *testing.T) {
			f := newFixture(t)
			rr := call(f, "", goodIID)
			assert.Loosely(t, rr.Code, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("no 'platform' specified"))
		})

		t.Run("Bad plat", func(t *testing.T) {
			f := newFixture(t)
			rr := call(f, "...", goodIID)
			assert.Loosely(t, rr.Code, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("bad platform name"))
		})

		t.Run("No ver", func(t *testing.T) {
			f := newFixture(t)
			rr := call(f, goodPlat, "")
			assert.Loosely(t, rr.Code, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("no 'version' specified"))
		})

		t.Run("Bad ver", func(t *testing.T) {
			f := newFixture(t)
			rr := call(f, goodPlat, "!!!!")
			assert.Loosely(t, rr.Code, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("bad version"))
		})

		t.Run("No access", func(t *testing.T) {
			f := newFixture(t)
			f.ctx = f.as("someone@google.com")
			rr := call(f, goodPlat, goodIID)
			assert.Loosely(t, rr.Code, should.Equal(http.StatusForbidden))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("is not allowed to see it"))

			// Has permResolveVersion, but lacks permReadInstanceData.
			f.ctx = f.as("realm-resolver-only@example.com")
			rr = call(f, goodPlat, goodIID)
			assert.Loosely(t, rr.Code, should.Equal(http.StatusForbidden))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("is not allowed to see it"))
		})

		t.Run("Missing ver", func(t *testing.T) {
			f := newFixture(t)
			rr := call(f, goodPlat, "missing")
			assert.Loosely(t, rr.Code, should.Equal(http.StatusNotFound))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("no such ref"))
		})

		t.Run("Missing instance ID", func(t *testing.T) {
			f := newFixture(t)
			rr := call(f, goodPlat, strings.Repeat("b", 40))
			assert.Loosely(t, rr.Code, should.Equal(http.StatusNotFound))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("no such instance"))
		})

		t.Run("Not extracted yet", func(t *testing.T) {
			f := newFixture(t)
			f.inst.ProcessorsPending = []string{f.proc.ProcID}
			datastore.Delete(f.ctx, f.proc)
			datastore.Put(f.ctx, f.inst)

			rr := call(f, goodPlat, goodIID)
			assert.Loosely(t, rr.Code, should.Equal(http.StatusNotFound))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("is not extracted yet"))
		})

		t.Run("Fatal error during extraction", func(t *testing.T) {
			f := newFixture(t)
			f.setup(nil, "BOOM")

			rr := call(f, goodPlat, goodIID)
			assert.Loosely(t, rr.Code, should.Equal(http.StatusNotFound))
			assert.Loosely(t, rr.Body.String(), should.ContainSubstring("BOOM"))
		})
	})

	t.Run("DescribeClient RPC", func(t *testing.T) {
		newDescribeFixture := func(t *testing.T) *fixture {
			t.Helper()
			f := newFixture(t)
			f.inst.RegisteredBy = "user:registrar@example.com"
			f.inst.RegisteredTs = testutil.TestTime
			assert.NoErr(t, datastore.Put(f.ctx, f.inst))
			return f
		}

		call := func(f *fixture, pkg, sha256Digest string) (*repopb.DescribeClientResponse, error) {
			return f.impl.DescribeClient(f.ctx, &repopb.DescribeClientRequest{
				Package: pkg,
				Instance: &caspb.ObjectRef{
					HashAlgo:  caspb.HashAlgo_SHA256,
					HexDigest: sha256Digest,
				},
			})
		}

		t.Run("Happy path", func(t *testing.T) {
			f := newDescribeFixture(t)
			resp, err := call(f, goodPkg, goodDigest)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, resp, should.Match(&repopb.DescribeClientResponse{
				Instance: &repopb.Instance{
					Package: goodPkg,
					Instance: &caspb.ObjectRef{
						HashAlgo:  caspb.HashAlgo_SHA256,
						HexDigest: goodDigest,
					},
					RegisteredBy: "user:registrar@example.com",
					RegisteredTs: timestamppb.New(testutil.TestTime),
				},
				ClientRef: &caspb.ObjectRef{
					HashAlgo:  caspb.HashAlgo_SHA256,
					HexDigest: res.ClientBinary.AllHashDigests["SHA256"],
				},
				ClientBinary: &caspb.ObjectURL{
					SignedUrl: expectedClientURL,
				},
				ClientSize: res.ClientBinary.Size,
				LegacySha1: res.ClientBinary.AllHashDigests["SHA1"],
				ClientRefAliases: []*caspb.ObjectRef{
					{
						HashAlgo:  caspb.HashAlgo_SHA1,
						HexDigest: res.ClientBinary.AllHashDigests["SHA1"],
					},
					{
						HashAlgo:  caspb.HashAlgo_SHA256,
						HexDigest: res.ClientBinary.AllHashDigests["SHA256"],
					},
				},
			}))

			f.ctx = f.as("realm-client-reader@example.com")
			resp2, err := call(f, goodPkg, goodDigest)
			assert.NoErr(t, err)
			assert.Loosely(t, resp2, should.Match(resp))

			// Missing permReadInstanceInfo can still see it, with info redacted.
			f.ctx = f.as("realm-client-data-only@example.com")
			resp3, err := call(f, goodPkg, goodDigest)
			assert.NoErr(t, err)
			assert.That(t, resp3.Instance.RegisteredBy, should.Equal(""))
			assert.Loosely(t, resp3.Instance.RegisteredTs, should.BeNil)
		})

		t.Run("Bad package name", func(t *testing.T) {
			f := newDescribeFixture(t)
			_, err := call(f, "not/a/client", goodDigest)
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("not a CIPD client package"))
		})

		t.Run("Bad instance ref", func(t *testing.T) {
			f := newDescribeFixture(t)
			_, err := call(f, goodPkg, "not-an-id")
			assert.Loosely(t, status.Code(err), should.Equal(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("invalid SHA256 hex digest"))
		})

		t.Run("Missing instance", func(t *testing.T) {
			f := newDescribeFixture(t)
			_, err := call(f, goodPkg, strings.Repeat("e", 64))
			assert.Loosely(t, status.Code(err), should.Equal(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("no such instance"))
		})

		t.Run("No access", func(t *testing.T) {
			f := newDescribeFixture(t)
			f.ctx = f.as("someone@google.com")
			_, err := call(f, goodPkg, goodDigest)
			assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
			assert.Loosely(t, err, should.ErrLike("not allowed to see it"))
		})

		t.Run("Not extracted yet", func(t *testing.T) {
			f := newDescribeFixture(t)
			f.inst.ProcessorsPending = []string{f.proc.ProcID}
			datastore.Delete(f.ctx, f.proc)
			datastore.Put(f.ctx, f.inst)

			_, err := call(f, goodPkg, goodDigest)
			assert.Loosely(t, status.Code(err), should.Equal(codes.FailedPrecondition))
			assert.Loosely(t, err, should.ErrLike("the instance is not ready yet"))
		})

		t.Run("Fatal error during extraction", func(t *testing.T) {
			f := newDescribeFixture(t)
			f.setup(nil, "BOOM")

			_, err := call(f, goodPkg, goodDigest)
			assert.Loosely(t, status.Code(err), should.Equal(codes.Aborted))
			assert.Loosely(t, err, should.ErrLike("some processors failed to process this instance"))
		})
	})

	t.Run("Legacy API", func(t *testing.T) {
		call := func(t *testing.T, f *fixture, pkg, iid, ct string) (code int, body string) {
			t.Helper()
			rr := httptest.NewRecorder()
			adaptGrpcErr(f.impl.handleLegacyClientInfo)(&router.Context{
				Request: (&http.Request{Form: url.Values{
					"package_name": {pkg},
					"instance_id":  {iid},
				}}).WithContext(f.ctx),
				Writer: rr,
			})
			expCT := "text/plain; charset=utf-8"
			if ct == "json" {
				expCT = "application/json; charset=utf-8"
			}
			assert.Loosely(t, rr.Header().Get("Content-Type"), should.Equal(expCT))
			code = rr.Code
			body = strings.TrimSpace(rr.Body.String())
			return
		}

		t.Run("Happy path", func(t *testing.T) {
			f := newFixture(t)
			code, body := call(t, f, goodPkg, goodIID, "json")
			assert.Loosely(t, code, should.Equal(http.StatusOK))
			assert.Loosely(t, body, should.Equal(
				fmt.Sprintf(`{
  "client_binary": {
    "fetch_url": "%s",
    "file_name": "cipd",
    "sha1": "%s",
    "size": "123456789101112"
  },
  "instance": {
    "package_name": "infra/tools/cipd/linux-amd64",
    "instance_id": "%s"
  },
  "status": "SUCCESS"
}`,
					expectedClientURL,
					res.ClientBinary.AllHashDigests["SHA1"],
					f.inst.InstanceID)))
		})

		t.Run("Bad package name", func(t *testing.T) {
			f := newFixture(t)
			code, body := call(t, f, "not/a/client", goodIID, "text")
			assert.Loosely(t, code, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, body, should.ContainSubstring("not a CIPD client package"))
		})

		t.Run("Bad instance ID", func(t *testing.T) {
			f := newFixture(t)
			code, body := call(t, f, goodPkg, "not-an-id", "text")
			assert.Loosely(t, code, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, body, should.ContainSubstring("not a valid package instance ID"))
		})

		t.Run("Missing instance", func(t *testing.T) {
			f := newFixture(t)
			badIID := common.ObjectRefToInstanceID(&caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA256,
				HexDigest: strings.Repeat("d", 64),
			})
			code, body := call(t, f, goodPkg, badIID, "json")
			assert.Loosely(t, code, should.Equal(http.StatusOK))
			assert.Loosely(t, body, should.Equal(`{
  "error_message": "no such instance",
  "status": "INSTANCE_NOT_FOUND"
}`))
		})

		t.Run("No access", func(t *testing.T) {
			f := newFixture(t)
			f.ctx = f.as("someone@google.com")
			code, body := call(t, f, goodPkg, goodIID, "text")
			assert.Loosely(t, code, should.Equal(http.StatusForbidden))
			assert.Loosely(t, body, should.ContainSubstring("not allowed to see it"))
		})

		t.Run("Not extracted yet", func(t *testing.T) {
			f := newFixture(t)
			f.inst.ProcessorsPending = []string{f.proc.ProcID}
			datastore.Delete(f.ctx, f.proc)
			datastore.Put(f.ctx, f.inst)

			code, body := call(t, f, goodPkg, goodIID, "json")
			assert.Loosely(t, code, should.Equal(http.StatusOK))
			assert.Loosely(t, body, should.Equal(`{
  "error_message": "the client binary is not extracted yet, try later",
  "status": "NOT_EXTRACTED_YET"
}`))
		})

		t.Run("Fatal error during extraction", func(t *testing.T) {
			f := newFixture(t)
			f.setup(nil, "BOOM")

			code, body := call(t, f, goodPkg, goodIID, "json")
			assert.Loosely(t, code, should.Equal(http.StatusOK))
			assert.Loosely(t, body, should.Equal(`{
  "error_message": "the client binary is not available: some processors failed to process this instance: cipd_client_binary:v1",
  "status": "ERROR"
}`))
		})
	})
}

func TestLegacyHandlers(t *testing.T) {
	t.Parallel()

	ctx, _, as := testutil.TestingContext()
	ctx = as("reader@example.com")

	meta := testutil.MetadataStore{}
	meta.Populate("a", &repopb.PrefixMetadata{
		Acls: []*repopb.PrefixMetadata_ACL{
			{
				Role:       repopb.Role_READER,
				Principals: []string{"user:reader@example.com"},
			},
		},
	})

	cas := testutil.MockCAS{
		GetObjectURLImpl: func(_ context.Context, r *caspb.GetObjectURLRequest) (*caspb.ObjectURL, error) {
			return &caspb.ObjectURL{
				SignedUrl: "http://fake/" + common.ObjectRefToInstanceID(r.Object),
			}, nil
		},
	}
	impl := newMockImpl(&meta, &cas)

	inst1 := &model.Instance{
		InstanceID:   strings.Repeat("a", 40),
		Package:      model.PackageKey(ctx, "a/b"),
		RegisteredBy: "user:reg@google.com",
		RegisteredTs: testutil.TestTime,
	}
	inst2 := &model.Instance{
		InstanceID: strings.Repeat("b", 40),
		Package:    model.PackageKey(ctx, "a/b"),
	}
	assert.Loosely(t, datastore.Put(ctx, &model.Package{Name: "a/b"}, inst1, inst2), should.BeNil)

	// Make an ambiguous tag.
	model.AttachTags(ctx, inst1, []*repopb.Tag{{Key: "k", Value: "v"}})
	model.AttachTags(ctx, inst2, []*repopb.Tag{{Key: "k", Value: "v"}})

	callHandler := func(t *testing.T, h router.Handler, f url.Values, ct string) (code int, body string) {
		t.Helper()
		rr := httptest.NewRecorder()
		h(&router.Context{
			Request: (&http.Request{Form: f}).WithContext(ctx),
			Writer:  rr,
		})
		expCT := "text/plain; charset=utf-8"
		if ct == "json" {
			expCT = "application/json; charset=utf-8"
		}
		assert.Loosely(t, rr.Header().Get("Content-Type"), should.Equal(expCT))
		code = rr.Code
		body = strings.TrimSpace(rr.Body.String())
		return
	}

	t.Run("handleLegacyInstance works", func(t *testing.T) {
		callInstance := func(t *testing.T, pkg, iid, ct string) (code int, body string) {
			t.Helper()
			return callHandler(t, adaptGrpcErr(impl.handleLegacyInstance), url.Values{
				"package_name": {pkg},
				"instance_id":  {iid},
			}, ct)
		}

		t.Run("Happy path", func(t *testing.T) {
			code, body := callInstance(t, "a/b", strings.Repeat("a", 40), "json")
			assert.Loosely(t, code, should.Equal(http.StatusOK))
			assert.Loosely(t, body, should.Equal(`{
  "fetch_url": "http://fake/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "instance": {
    "package_name": "a/b",
    "instance_id": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    "registered_by": "user:reg@google.com",
    "registered_ts": "1454472306000000"
  },
  "status": "SUCCESS"
}`))

			code, body = callInstance(t, "a/b", strings.Repeat("b", 40), "json")
			assert.Loosely(t, code, should.Equal(http.StatusOK))
			assert.Loosely(t, body, should.Equal(`{
  "fetch_url": "http://fake/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
  "instance": {
    "package_name": "a/b",
    "instance_id": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
  },
  "status": "SUCCESS"
}`))
		})

		t.Run("Bad package", func(t *testing.T) {
			code, body := callInstance(t, "///", strings.Repeat("a", 40), "plain")
			assert.Loosely(t, code, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, body, should.ContainSubstring("invalid package name"))
		})

		t.Run("Bad instance ID", func(t *testing.T) {
			code, body := callInstance(t, "a/b", strings.Repeat("a", 99), "plain")
			assert.Loosely(t, code, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, body, should.ContainSubstring("not a valid package instance ID"))
		})

		t.Run("No access", func(t *testing.T) {
			code, body := callInstance(t, "z/z/z", strings.Repeat("a", 40), "plain")
			assert.Loosely(t, code, should.Equal(http.StatusForbidden))
			assert.Loosely(t, body, should.ContainSubstring("not allowed to see"))
		})

		t.Run("Missing pkg", func(t *testing.T) {
			code, body := callInstance(t, "a/z/z", strings.Repeat("a", 40), "json")
			assert.Loosely(t, code, should.Equal(http.StatusOK))
			assert.Loosely(t, body, should.Equal(`{
  "error_message": "no such package: a/z/z",
  "status": "INSTANCE_NOT_FOUND"
}`))
		})
	})

	t.Run("handleLegacyResolve works", func(t *testing.T) {
		callResolve := func(t *testing.T, pkg, ver, ct string) (code int, body string) {
			t.Helper()
			return callHandler(t, adaptGrpcErr(impl.handleLegacyResolve), url.Values{
				"package_name": {pkg},
				"version":      {ver},
			}, ct)
		}

		t.Run("Happy path", func(t *testing.T) {
			code, body := callResolve(t, "a/b", strings.Repeat("a", 40), "json")
			assert.Loosely(t, code, should.Equal(http.StatusOK))
			assert.Loosely(t, body, should.Equal(`{
  "instance_id": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "status": "SUCCESS"
}`))
		})

		t.Run("Bad request", func(t *testing.T) {
			code, body := callResolve(t, "///", strings.Repeat("a", 40), "plain")
			assert.Loosely(t, code, should.Equal(http.StatusBadRequest))
			assert.Loosely(t, body, should.ContainSubstring("invalid package name"))
		})

		t.Run("No access", func(t *testing.T) {
			code, body := callResolve(t, "z/z/z", strings.Repeat("a", 40), "plain")
			assert.Loosely(t, code, should.Equal(http.StatusForbidden))
			assert.Loosely(t, body, should.ContainSubstring("not allowed to see"))
		})

		t.Run("Missing pkg", func(t *testing.T) {
			code, body := callResolve(t, "a/z/z", strings.Repeat("a", 40), "json")
			assert.Loosely(t, code, should.Equal(http.StatusOK))
			assert.Loosely(t, body, should.Equal(`{
  "error_message": "no such package: a/z/z",
  "status": "INSTANCE_NOT_FOUND"
}`))
		})

		t.Run("Ambiguous version", func(t *testing.T) {
			code, body := callResolve(t, "a/b", "k:v", "json")
			assert.Loosely(t, code, should.Equal(http.StatusOK))
			assert.Loosely(t, body, should.Equal(`{
  "error_message": "ambiguity when resolving the tag, more than one instance has it",
  "status": "AMBIGUOUS_VERSION"
}`))
		})
	})
}

func TestParseDownloadPath(t *testing.T) {
	t.Parallel()

	t.Run("OK", func(t *testing.T) {
		pkg, ver, err := parseDownloadPath("/a/b/c/+/latest")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pkg, should.Equal("a/b/c"))
		assert.Loosely(t, ver, should.Equal("latest"))

		pkg, ver, err = parseDownloadPath("/a/b/c/+/repo:https://abc")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pkg, should.Equal("a/b/c"))
		assert.Loosely(t, ver, should.Equal("repo:https://abc"))

		pkg, ver, err = parseDownloadPath("/a/b/c/+/" + strings.Repeat("a", 40))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pkg, should.Equal("a/b/c"))
		assert.Loosely(t, ver, should.Equal(strings.Repeat("a", 40)))
	})

	t.Run("Bad chunks", func(t *testing.T) {
		_, _, err := parseDownloadPath("/+/latest")
		assert.Loosely(t, err, should.ErrLike(`should have form`))

		_, _, err = parseDownloadPath("latest")
		assert.Loosely(t, err, should.ErrLike(`should have form`))

		_, _, err = parseDownloadPath("/a/b/c")
		assert.Loosely(t, err, should.ErrLike(`should have form`))
	})

	t.Run("Bad package", func(t *testing.T) {
		_, _, err := parseDownloadPath("BAD/+/latest")
		assert.Loosely(t, err, should.ErrLike(`invalid package name`))

		_, _, err = parseDownloadPath("/a//b/+/latest")
		assert.Loosely(t, err, should.ErrLike(`invalid package name`))

		_, _, err = parseDownloadPath("//+/latest")
		assert.Loosely(t, err, should.ErrLike(`invalid package name`))
	})

	t.Run("Bad version", func(t *testing.T) {
		_, _, err := parseDownloadPath("a/+/")
		assert.Loosely(t, err, should.ErrLike(`bad version`))

		_, _, err = parseDownloadPath("a/+/!!!!")
		assert.Loosely(t, err, should.ErrLike(`bad version`))
	})
}

type MockVSA struct {
	resp *vsapb.VerifySoftwareArtifactResponse
	err  error
}

func (m *MockVSA) Register(f *flag.FlagSet)       {}
func (m *MockVSA) Init(ctx context.Context) error { return nil }
func (m *MockVSA) VerifySoftwareArtifact(ctx context.Context, inst *model.Instance, bundle string) (*vsapb.VerifySoftwareArtifactResponse, error) {
	return m.resp, m.err
}

func TestVSA(t *testing.T) {
	t.Parallel()

	type fixture struct {
		ctx  context.Context
		mvsa *MockVSA
		cas  *testutil.MockCAS
		impl *repoImpl
		inst *model.Instance
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _, as := testutil.TestingContext()
		ctx = as("owner@google.com")

		meta := testutil.MetadataStore{}
		meta.Populate("a", &repopb.PrefixMetadata{
			Acls: []*repopb.PrefixMetadata_ACL{
				{
					Role:       repopb.Role_OWNER,
					Principals: []string{"user:owner@google.com"},
				},
			},
		})

		mvsa := &MockVSA{
			resp: &vsapb.VerifySoftwareArtifactResponse{Allowed: true, VerificationSummary: "vsa content"},
		}
		cas := &testutil.MockCAS{}

		impl := newMockImpl(&meta, cas)
		impl.vsa = mvsa
		impl.registerTasks()

		ctx, _ = tq.TestingContext(ctx, impl.tq)

		instRef := &caspb.ObjectRef{
			HashAlgo:  caspb.HashAlgo_SHA256,
			HexDigest: strings.Repeat("1", 64),
		}
		inst := &model.Instance{
			InstanceID: common.ObjectRefToInstanceID(instRef),
			Package:    model.PackageKey(ctx, "a/pkg"),
		}

		assert.Loosely(t, datastore.Put(ctx, &model.Package{Name: "a/pkg"}, inst), should.BeNil)

		cas.GetObjectURLImpl = func(_ context.Context, r *caspb.GetObjectURLRequest) (*caspb.ObjectURL, error) {
			assert.Loosely(t, r.Object.HashAlgo, should.Equal(caspb.HashAlgo_SHA256))
			assert.Loosely(t, r.Object.HexDigest, should.Equal(instRef.HexDigest))
			return &caspb.ObjectURL{
				SignedUrl: fmt.Sprintf("http://example.com/%s?d=%s", r.Object.HexDigest, r.DownloadFilename),
			}, nil
		}

		return &fixture{
			ctx:  ctx,
			mvsa: mvsa,
			cas:  cas,
			impl: impl,
			inst: inst,
		}
	}

	t.Run("RegisterInstance", func(t *testing.T) {
		setupReg := func(t *testing.T) *fixture {
			t.Helper()
			f := setup(t)
			f.cas.BeginUploadImpl = func(context.Context, *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
				return nil, status.Errorf(codes.AlreadyExists, "already uploaded")
			}
			f.cas.GetReaderImpl = func(_ context.Context, ref *caspb.ObjectRef, userProject string) (gs.Reader, error) {
				return testutil.NewMockGSReader(makePackageZip("a/pkg")), nil
			}
			return f
		}

		t.Run("Success", func(t *testing.T) {
			f := setupReg(t)
			resp, err := f.impl.RegisterInstance(f.ctx, &repopb.Instance{
				Package: "a/pkg",
				Instance: &caspb.ObjectRef{
					HashAlgo:  caspb.HashAlgo_SHA256,
					HexDigest: strings.Repeat("2", 64),
				},
				Attestations: "attestation bundle",
			})
			assert.NoErr(t, err)
			assert.Loosely(t, resp.Status, should.Equal(repopb.RegistrationStatus_REGISTERED))

			m, err := model.ListMetadata(f.ctx, (&model.Instance{}).FromProto(f.ctx, resp.Instance))
			assert.NoErr(t, err)
			assert.Loosely(t, m, should.HaveLength(1))
			assert.Loosely(t, m[0].Key, should.Equal(slsaVSAKey))
			assert.Loosely(t, m[0].Value, should.Match([]byte("vsa content")))
		})

		t.Run("Already registered", func(t *testing.T) {
			f := setupReg(t)
			// Register it first without VSA.
			instance := (&model.Instance{
				RegisteredBy: "user:someone@google.com",
			}).FromProto(f.ctx, f.inst.Proto(true))
			_, _, err := model.RegisterInstance(f.ctx, instance, nil, nil)
			assert.NoErr(t, err)

			resp, err := f.impl.RegisterInstance(f.ctx, &repopb.Instance{
				Package:      "a/pkg",
				Instance:     f.inst.Proto(true).Instance,
				Attestations: "attestation bundle",
			})
			assert.NoErr(t, err)
			assert.Loosely(t, resp.Status, should.Equal(repopb.RegistrationStatus_ALREADY_REGISTERED))

			m, err := model.ListMetadata(f.ctx, instance)
			assert.NoErr(t, err)
			assert.Loosely(t, m, should.HaveLength(1))
			assert.Loosely(t, m[0].Key, should.Equal(slsaVSAKey))
			assert.Loosely(t, m[0].Value, should.Match([]byte("vsa content")))
		})

		t.Run("Verification failure", func(t *testing.T) {
			f := setupReg(t)
			f.mvsa.resp = &vsapb.VerifySoftwareArtifactResponse{
				Allowed:             false,
				RejectionMessage:    "rejected",
				VerificationSummary: "should be ignored",
			}

			_, err := f.impl.RegisterInstance(f.ctx, &repopb.Instance{
				Package:      "a/pkg/new",
				Instance:     f.inst.Proto(true).Instance,
				Attestations: "bad bundle",
			})
			assert.ErrIsLike(t, err, "attestations verification rejected: rejected")
			assert.Loosely(t, status.Code(err), should.Equal(codes.PermissionDenied))
		})

		t.Run("API error", func(t *testing.T) {
			f := setupReg(t)
			f.mvsa.resp = nil
			f.mvsa.err = fmt.Errorf("something wrong")
			_, err := f.impl.RegisterInstance(f.ctx, &repopb.Instance{
				Package:      "a/pkg/new",
				Instance:     f.inst.Proto(true).Instance,
				Attestations: "attestation bundle",
			})
			assert.ErrIsLike(t, err, "something wrong")
		})
	})

	t.Run("Exemption", func(t *testing.T) {
		f := setup(t)
		f.impl.lookupPrefixCfg = func(ctx context.Context, pkg string) (*prefixcfg.Entry, error) {
			return &prefixcfg.Entry{
				Global: prefixcfg.DefaultGlobalGroups(),
				Service: &prefixcfg.ServiceEntry{
					EnableLegacyAclFallback:           true,
					ExemptFromVerifySoftwareArtifacts: true,
				},
			}, nil
		}

		f.cas.BeginUploadImpl = func(context.Context, *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
			return nil, status.Errorf(codes.AlreadyExists, "already uploaded")
		}
		f.cas.GetReaderImpl = func(_ context.Context, ref *caspb.ObjectRef, userProject string) (gs.Reader, error) {
			return testutil.NewMockGSReader(makePackageZip("a/pkg")), nil
		}

		t.Run("RegisterInstance", func(t *testing.T) {
			f.mvsa.err = status.Errorf(codes.Internal, "should not be called")
			resp, err := f.impl.RegisterInstance(f.ctx, &repopb.Instance{
				Package: "a/pkg",
				Instance: &caspb.ObjectRef{
					HashAlgo:  caspb.HashAlgo_SHA256,
					HexDigest: strings.Repeat("e", 64),
				},
				Attestations: "some attestations",
			})
			assert.NoErr(t, err)
			assert.Loosely(t, resp.Status, should.Equal(repopb.RegistrationStatus_REGISTERED))
		})
	})
}

func TestLookupBillingProject(t *testing.T) {
	t.Parallel()

	db := authtest.NewFakeDB(
		authtest.MockBillingCloudProjectID("present", 123),
		authtest.MockRealmData("empty:@root", &protocol.RealmData{}),
	)
	ctx := db.Use(context.Background())

	id, err := lookupBillingProject(ctx, "present", "a/b/c")
	assert.NoErr(t, err)
	assert.That(t, id, should.Equal("123"))

	id, err = lookupBillingProject(ctx, "empty", "a/b/c")
	assert.NoErr(t, err)
	assert.That(t, id, should.Equal(""))

	id, err = lookupBillingProject(ctx, "unknown", "a/b/c")
	assert.NoErr(t, err)
	assert.That(t, id, should.Equal(""))
}
