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

package acls

import (
	"testing"

	"github.com/google/go-cmp/cmp/cmpopts"
	"google.golang.org/grpc/codes"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/testing/registry"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/check"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/grpc/appstatus"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"

	cfgpb "go.chromium.org/luci/cv/api/config/v2"
	"go.chromium.org/luci/cv/internal/common"
	"go.chromium.org/luci/cv/internal/configs/prjcfg/prjcfgtest"
	"go.chromium.org/luci/cv/internal/configs/validation"
	"go.chromium.org/luci/cv/internal/cvtesting"
	"go.chromium.org/luci/cv/internal/run"
)

func init() {
	registry.RegisterCmpOption(cmpopts.IgnoreUnexported(run.Run{}))
}

func TestRunReadChecker(t *testing.T) {
	t.Parallel()

	ct := cvtesting.Test{}
	ctx := ct.SetUp(t)

	const (
		projectPublic   = "infra"
		projectInternal = "infra-internal"
		projectPrivate  = "infra-private"
	)

	prjcfgtest.Create(ctx, projectPublic, &cfgpb.Config{
		// TODO(crbug/1233963): update this test to stop relying on legacy-based
		// ACL.
		CqStatusHost: validation.CQStatusHostPublic,
		ConfigGroups: []*cfgpb.ConfigGroup{{
			Name: "first",
		}},
	})
	prjcfgtest.Create(ctx, projectInternal, &cfgpb.Config{
		// TODO(crbug/1233963): update this test to stop relying on legacy-based
		// ACL.
		CqStatusHost: validation.CQStatusHostInternal,
		ConfigGroups: []*cfgpb.ConfigGroup{{
			Name: "first",
		}},
	})
	prjcfgtest.Create(ctx, projectPrivate, &cfgpb.Config{
		// Empty CqStatusHost means neither public nor internal CQ status access.
		ConfigGroups: []*cfgpb.ConfigGroup{{
			Name: "first",
		}},
	})

	publicRun := &run.Run{
		ID:            common.RunID(projectPublic + "/123-visible"),
		EVersion:      5,
		ConfigGroupID: prjcfgtest.MustExist(ctx, projectPublic).ConfigGroupIDs[0],
	}
	internalRun := &run.Run{
		ID:            common.RunID(projectInternal + "/456-invisible"),
		EVersion:      5,
		ConfigGroupID: prjcfgtest.MustExist(ctx, projectInternal).ConfigGroupIDs[0],
	}
	privateRun := &run.Run{
		ID:            common.RunID(projectPrivate + "/789-private"),
		EVersion:      5,
		ConfigGroupID: prjcfgtest.MustExist(ctx, projectPrivate).ConfigGroupIDs[0],
	}
	assert.NoErr(t, datastore.Put(ctx, publicRun, internalRun, privateRun))

	anonCtx := auth.WithState(ctx, &authtest.FakeState{
		Identity: identity.AnonymousIdentity,
	})

	t.Run("No access is indistinguishable from not existing Run", func(t *testing.T) {
		_, errNotExist := run.LoadRun(anonCtx, common.RunID("foo/bar"), NewRunReadChecker())
		assert.That(t, appstatus.Code(errNotExist), should.Equal(codes.NotFound))

		_, errNoAccess := run.LoadRun(anonCtx, internalRun.ID, NewRunReadChecker())
		assert.That(t, appstatus.Code(errNoAccess), should.Equal(codes.NotFound))

		st1, _ := appstatus.Get(errNotExist)
		st2, _ := appstatus.Get(errNoAccess)
		check.That(t, st1.Message(), should.Equal(st2.Message()))
		check.Loosely(t, st1.Details(), should.BeEmpty)
		check.Loosely(t, st2.Details(), should.BeEmpty)
	})

	cases := []struct {
		name         string
		state        *authtest.FakeState
		wantPublic   bool
		wantInternal bool
		wantPrivate  bool
	}{
		{
			name: "anonymous user",
			state: &authtest.FakeState{
				Identity: identity.AnonymousIdentity,
			},
			wantPublic: true,
		},
		{
			name: "user with insufficient group",
			state: &authtest.FakeState{
				Identity:       "user:public-user@example.com",
				IdentityGroups: []string{"insufficient"},
			},
			wantPublic: true,
		},
		{
			name: "legacy internal CQ status user",
			state: &authtest.FakeState{
				Identity:       "user:googler@example.com",
				IdentityGroups: []string{cqStatusInternalCrIAGroup},
			},
			wantPublic:   true,
			wantInternal: true,
		},
		{
			name: "v0 API user without internal readers group",
			state: &authtest.FakeState{
				Identity:       "user:v0-api-user@example.com",
				IdentityGroups: []string{V0APIAllowGroup},
			},
			wantPublic: true,
		},
		{
			name: "internal readers group member",
			state: &authtest.FakeState{
				Identity:       "user:internal-reader@example.com",
				IdentityGroups: []string{InternalReadersGroup},
			},
			wantPublic:   true,
			wantInternal: true,
			wantPrivate:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			testCtx := auth.WithState(ctx, tc.state)

			assertAccess := func(target *run.Run, wantAllowed bool) {
				t.Helper()
				r, err := run.LoadRun(testCtx, target.ID, NewRunReadChecker())
				if wantAllowed {
					assert.NoErr(t, err, truth.LineContext())
					assert.That(t, r, should.Match(target), truth.LineContext())
				} else {
					assert.That(t, appstatus.Code(err), should.Equal(codes.NotFound), truth.LineContext())
				}
			}

			assertAccess(publicRun, tc.wantPublic)
			assertAccess(internalRun, tc.wantInternal)
			assertAccess(privateRun, tc.wantPrivate)
		})
	}
}
