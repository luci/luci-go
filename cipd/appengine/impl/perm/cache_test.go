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

package perm

import (
	"context"
	"errors"
	"testing"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authdb"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/auth/realms"

	"go.chromium.org/luci/cipd/appengine/impl/prefixcfg"
)

type countingDB struct {
	authdb.DB
	permCalls  int
	groupCalls int
	err        error
	groupErr   error
}

func (d *countingDB) HasPermission(ctx context.Context, id identity.Identity, perm realms.Permission, realm string, attrs realms.Attrs) (bool, error) {
	d.permCalls++
	if d.err != nil {
		return false, d.err
	}
	return d.DB.HasPermission(ctx, id, perm, realm, attrs)
}

func (d *countingDB) IsMember(ctx context.Context, id identity.Identity, groups []string) (bool, error) {
	d.groupCalls++
	if d.groupErr != nil {
		return false, d.groupErr
	}
	return d.DB.IsMember(ctx, id, groups)
}

func TestCacheHasPerm(t *testing.T) {
	t.Parallel()

	const user = identity.Identity("user:caller@example.com")
	db := &countingDB{
		DB: authtest.NewFakeDB(
			authtest.MockPermission(user, "proj:granted", DiagnoseACL.Perm()),
		),
	}
	ctx := auth.WithState(t.Context(), &authtest.FakeState{
		Identity: user,
		FakeDB:   db,
	})
	cache := NewCache(ctx, nil)
	defaultGG := prefixcfg.DefaultGlobalGroups()
	disabledGG := &prefixcfg.GlobalGroups{}

	// Empty realm checks configured global group and skips HasPermission.
	grant, err := cache.HasPerm(ctx, defaultGG, "", DiagnoseACL)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(Grant{}))
	assert.That(t, db.groupCalls, should.Equal(1))
	assert.That(t, db.permCalls, should.Equal(0))

	// Disabled global group ("") hits neither IsMember nor HasPermission.
	grant, err = cache.HasPerm(ctx, disabledGG, "", WriteInstance)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(Grant{}))
	assert.That(t, db.groupCalls, should.Equal(1))
	assert.That(t, db.permCalls, should.Equal(0))

	// Granted permission is cached across repeated lookups; global group lookup
	// is also served from checkedGroups.
	wantRealmGrant := Grant{Kind: GrantRealm, Value: "proj:granted"}
	grant, err = cache.HasPerm(ctx, defaultGG, "proj:granted", DiagnoseACL)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(wantRealmGrant))
	assert.That(t, db.groupCalls, should.Equal(1))
	assert.That(t, db.permCalls, should.Equal(1))

	grant, err = cache.HasPerm(ctx, defaultGG, "proj:granted", DiagnoseACL)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(wantRealmGrant))
	assert.That(t, db.groupCalls, should.Equal(1))
	assert.That(t, db.permCalls, should.Equal(1))

	// Transient errors are not cached; subsequent calls retry authdb.
	db.err = errors.New("authdb boom")
	_, err = cache.HasPerm(ctx, defaultGG, "proj:denied", DiagnoseACL)
	assert.ErrIsLike(t, err, "authdb boom")
	assert.That(t, db.groupCalls, should.Equal(1))
	assert.That(t, db.permCalls, should.Equal(2))

	// Denied permission is cached once the error clears.
	db.err = nil
	grant, err = cache.HasPerm(ctx, defaultGG, "proj:denied", DiagnoseACL)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(Grant{}))
	assert.That(t, db.groupCalls, should.Equal(1))
	assert.That(t, db.permCalls, should.Equal(3))

	grant, err = cache.HasPerm(ctx, defaultGG, "proj:denied", DiagnoseACL)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(Grant{}))
	assert.That(t, db.groupCalls, should.Equal(1))
	assert.That(t, db.permCalls, should.Equal(3))
}

func TestCacheHasPermAttrs(t *testing.T) {
	t.Parallel()

	const (
		condUser   = identity.Identity("user:cond@example.com")
		uncondUser = identity.Identity("user:uncond@example.com")
		realm      = "proj:realm"
	)
	db := &countingDB{
		DB: authtest.NewFakeDB(
			authtest.MockPermission(
				condUser, realm, WriteRef.Perm(),
				authtest.RestrictAttribute("cipd.package.refName", "latest"),
			),
			authtest.MockPermission(uncondUser, realm, WriteRef.Perm()),
		),
	}

	condCtx := auth.WithState(t.Context(), &authtest.FakeState{
		Identity: condUser,
		FakeDB:   db,
	})
	condCache := NewCache(condCtx, nil)

	wantRealmGrant := Grant{Kind: GrantRealm, Value: realm}
	grant, err := condCache.HasPerm(condCtx, &prefixcfg.GlobalGroups{}, realm, WriteRef.Bind("latest"))
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(wantRealmGrant))
	assert.That(t, db.permCalls, should.Equal(1))

	// Repeat call hits cache.
	grant, err = condCache.HasPerm(condCtx, &prefixcfg.GlobalGroups{}, realm, WriteRef.Bind("latest"))
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(wantRealmGrant))
	assert.That(t, db.permCalls, should.Equal(1))

	// Different bound value uses a distinct cache key.
	grant, err = condCache.HasPerm(condCtx, &prefixcfg.GlobalGroups{}, realm, WriteRef.Bind("prod"))
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(Grant{}))
	assert.That(t, db.permCalls, should.Equal(2))

	// Unconditional uses a distinct cache key and passes nil attrs, so a
	// conditionally restricted grant does not satisfy it.
	grant, err = condCache.HasPerm(condCtx, &prefixcfg.GlobalGroups{}, realm, WriteRef.Unconditional())
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(Grant{}))
	assert.That(t, db.permCalls, should.Equal(3))

	grant, err = condCache.HasPerm(condCtx, &prefixcfg.GlobalGroups{}, realm, WriteRef.Unconditional())
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(Grant{}))
	assert.That(t, db.permCalls, should.Equal(3))

	// Unconditionally granted user satisfies both Unconditional and Bind.
	uncondCtx := auth.WithState(t.Context(), &authtest.FakeState{
		Identity: uncondUser,
		FakeDB:   db,
	})
	uncondCache := NewCache(uncondCtx, nil)

	grant, err = uncondCache.HasPerm(uncondCtx, &prefixcfg.GlobalGroups{}, realm, WriteRef.Unconditional())
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(wantRealmGrant))
	assert.That(t, db.permCalls, should.Equal(4))

	grant, err = uncondCache.HasPerm(uncondCtx, &prefixcfg.GlobalGroups{}, realm, WriteRef.Bind("prod"))
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(wantRealmGrant))
	assert.That(t, db.permCalls, should.Equal(5))
}

func TestCacheRawGroupCheck(t *testing.T) {
	t.Parallel()

	const user = identity.Identity("user:member@example.com")
	db := &countingDB{
		DB: authtest.NewFakeDB(
			authtest.MockMembership(user, "granted-group"),
		),
	}
	ctx := auth.WithState(t.Context(), &authtest.FakeState{
		Identity: user,
		FakeDB:   db,
	})
	cache := NewCache(ctx, nil)

	// Empty group name returns false without calling authdb.
	has, err := cache.RawGroupCheck(ctx, "")
	assert.NoErr(t, err)
	assert.That(t, has, should.BeFalse)
	assert.That(t, db.groupCalls, should.Equal(0))

	has, err = cache.RawGroupCheck(ctx, "granted-group")
	assert.NoErr(t, err)
	assert.That(t, has, should.BeTrue)
	assert.That(t, db.groupCalls, should.Equal(1))

	has, err = cache.RawGroupCheck(ctx, "granted-group")
	assert.NoErr(t, err)
	assert.That(t, has, should.BeTrue)
	assert.That(t, db.groupCalls, should.Equal(1))

	// Transient errors are not cached.
	db.groupErr = errors.New("group boom")
	_, err = cache.RawGroupCheck(ctx, "denied-group")
	assert.ErrIsLike(t, err, "group boom")
	assert.That(t, db.groupCalls, should.Equal(2))

	db.groupErr = nil
	has, err = cache.RawGroupCheck(ctx, "denied-group")
	assert.NoErr(t, err)
	assert.That(t, has, should.BeFalse)
	assert.That(t, db.groupCalls, should.Equal(3))

	has, err = cache.RawGroupCheck(ctx, "denied-group")
	assert.NoErr(t, err)
	assert.That(t, has, should.BeFalse)
	assert.That(t, db.groupCalls, should.Equal(3))
}

func TestCacheHasPermGroups(t *testing.T) {
	t.Parallel()

	const (
		viewer       = identity.Identity("user:viewer@example.com")
		reader       = identity.Identity("user:reader@example.com")
		cleaner      = identity.Identity("user:cleaner@example.com")
		admin        = identity.Identity("user:admin@example.com")
		writer       = identity.Identity("user:writer@example.com")
		fakeRealmUsr = identity.Identity("user:fake-realm@example.com")
		realm        = "proj:realm"
	)
	customGG := &prefixcfg.GlobalGroups{
		AclViewerGroup:      "global-acl-viewers",
		ReaderGroup:         "global-readers",
		CleanerGroup:        "global-cleaners",
		PackageDeleterGroup: "global-package-deleters",
		WriterGroup:         "global-writers",
	}
	db := &countingDB{
		DB: authtest.NewFakeDB(
			authtest.MockMembership(viewer, customGG.AclViewerGroup),
			authtest.MockMembership(reader, customGG.ReaderGroup),
			authtest.MockMembership(cleaner, customGG.CleanerGroup),
			authtest.MockMembership(admin, customGG.PackageDeleterGroup),
			authtest.MockMembership(writer, customGG.WriterGroup),
			authtest.MockPermission(fakeRealmUsr, realm, DeletePackage.Perm()),
		),
	}

	// Configured global group grants permission even with empty realm,
	// short-circuits HasPermission when realm is non-empty, and shares
	// checkedGroups across permissions with the same group.
	viewerCtx := auth.WithState(t.Context(), &authtest.FakeState{
		Identity: viewer,
		FakeDB:   db,
	})
	viewerCache := NewCache(viewerCtx, nil)

	wantDiagGrant := Grant{Kind: GrantGlobalGroup, Value: customGG.AclViewerGroup}
	grant, err := viewerCache.HasPerm(viewerCtx, customGG, "", DiagnoseACL)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(wantDiagGrant))
	assert.That(t, db.groupCalls, should.Equal(1))
	assert.That(t, db.permCalls, should.Equal(0))

	grant, err = viewerCache.HasPerm(viewerCtx, customGG, realm, DiagnoseACL)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(wantDiagGrant))
	assert.That(t, db.groupCalls, should.Equal(1))
	assert.That(t, db.permCalls, should.Equal(0))

	grant, err = viewerCache.HasPerm(viewerCtx, customGG, realm, ReadLegacyRoles)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(wantDiagGrant))
	assert.That(t, db.groupCalls, should.Equal(1))
	assert.That(t, db.permCalls, should.Equal(0))

	// Reader, cleaner, and writer groups grant their own categories only.
	for _, tc := range []struct {
		id     identity.Identity
		group  string
		allow  Permission
		denied Permission
	}{
		{reader, customGG.ReaderGroup, ResolveVersion, DiagnoseACL},
		{cleaner, customGG.CleanerGroup, DetachRef.Bind("latest"), WriteRef.Bind("latest")},
		{writer, customGG.WriterGroup, WriteRef.Bind("latest"), DetachRef.Bind("latest")},
	} {
		ctx := auth.WithState(t.Context(), &authtest.FakeState{Identity: tc.id, FakeDB: db})
		c := NewCache(ctx, nil)
		grant, err = c.HasPerm(ctx, customGG, "", tc.allow)
		assert.NoErr(t, err)
		assert.That(t, grant, should.Match(Grant{Kind: GrantGlobalGroup, Value: tc.group}))
		grant, err = c.HasPerm(ctx, customGG, "", tc.denied)
		assert.NoErr(t, err)
		assert.That(t, grant, should.Match(Grant{}))
	}

	// groupOnly permission grants via group (with or without realm) and never
	// falls back to HasPermission even when mocked in a realm.
	adminCtx := auth.WithState(t.Context(), &authtest.FakeState{
		Identity: admin,
		FakeDB:   db,
	})
	adminCache := NewCache(adminCtx, nil)
	callsBeforeAdmin := db.groupCalls
	wantDestroyGrant := Grant{Kind: GrantGlobalGroup, Value: customGG.PackageDeleterGroup}

	grant, err = adminCache.HasPerm(adminCtx, customGG, "", DeletePackage)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(wantDestroyGrant))
	assert.That(t, db.groupCalls, should.Equal(callsBeforeAdmin+1))
	assert.That(t, db.permCalls, should.Equal(0))

	grant, err = adminCache.HasPerm(adminCtx, customGG, realm, DeletePackage)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(wantDestroyGrant))
	assert.That(t, db.groupCalls, should.Equal(callsBeforeAdmin+1))
	assert.That(t, db.permCalls, should.Equal(0))

	// Disabled package deleter group ("") skips authdb and still denies even if
	// DeletePackage is granted in the realm.
	grant, err = adminCache.HasPerm(adminCtx, &prefixcfg.GlobalGroups{}, realm, DeletePackage)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(Grant{}))
	assert.That(t, db.groupCalls, should.Equal(callsBeforeAdmin+1))
	assert.That(t, db.permCalls, should.Equal(0))

	fakeCtx := auth.WithState(t.Context(), &authtest.FakeState{
		Identity: fakeRealmUsr,
		FakeDB:   db,
	})
	fakeCache := NewCache(fakeCtx, nil)

	grant, err = fakeCache.HasPerm(fakeCtx, &prefixcfg.GlobalGroups{}, realm, DeletePackage)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(Grant{}))
	assert.That(t, db.groupCalls, should.Equal(callsBeforeAdmin+1))
	assert.That(t, db.permCalls, should.Equal(0))

	db.groupErr = errors.New("group check boom")
	_, err = fakeCache.HasPerm(fakeCtx, customGG, realm, DeletePackage)
	assert.ErrIsLike(t, err, "group check boom")
	assert.That(t, db.groupCalls, should.Equal(callsBeforeAdmin+2))
	assert.That(t, db.permCalls, should.Equal(0))

	db.groupErr = nil
	grant, err = fakeCache.HasPerm(fakeCtx, customGG, realm, DeletePackage)
	assert.NoErr(t, err)
	assert.That(t, grant, should.Match(Grant{}))
	assert.That(t, db.groupCalls, should.Equal(callsBeforeAdmin+3))
	assert.That(t, db.permCalls, should.Equal(0))
}
