// Copyright 2015 The LUCI Authors.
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

package auth

import (
	"context"
	"net"
	"net/url"
	"testing"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/server/auth/service/protocol"
	"go.chromium.org/luci/server/auth/signing"
	"go.chromium.org/luci/server/auth/signing/signingtest"
)

func TestState(t *testing.T) {
	t.Parallel()

	ftt.Run("Check empty ctx", t, func(t *ftt.Test) {
		ctx := context.Background()
		assert.Loosely(t, GetState(ctx), should.BeNil)
		assert.Loosely(t, CurrentUser(ctx).Identity, should.Equal(identity.AnonymousIdentity))
		assert.Loosely(t, CurrentIdentity(ctx), should.Equal(identity.AnonymousIdentity))

		res, err := IsMember(ctx, "group")
		assert.Loosely(t, res, should.BeFalse)
		assert.Loosely(t, err, should.Equal(ErrNotConfigured))

		res, err = IsAllowedIP(ctx, "bots")
		assert.Loosely(t, res, should.BeFalse)
		assert.Loosely(t, err, should.Equal(ErrNotConfigured))
	})

	ftt.Run("Check non-empty ctx", t, func(t *ftt.Test) {
		s := state{
			db: &fakeDB{
				groups: map[string][]identity.Identity{
					"group": {"user:abc@example.com"},
				},
			},
			user:      &User{Identity: "user:abc@example.com"},
			peerIdent: "user:abc@example.com",
			peerIP:    net.IP{1, 2, 3, 4},
		}
		ctx := context.WithValue(context.Background(), stateContextKey(0), &s)
		assert.Loosely(t, GetState(ctx), should.NotBeNil)
		assert.Loosely(t, GetState(ctx).Method(), should.BeNil)
		assert.Loosely(t, GetState(ctx).PeerIdentity(), should.Equal(identity.Identity("user:abc@example.com")))
		assert.Loosely(t, GetState(ctx).PeerIP().String(), should.Equal("1.2.3.4"))
		assert.Loosely(t, CurrentUser(ctx).Identity, should.Equal(identity.Identity("user:abc@example.com")))
		assert.Loosely(t, CurrentIdentity(ctx), should.Equal(identity.Identity("user:abc@example.com")))

		res, err := IsMember(ctx, "group")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.BeTrue)

		res, err = IsAllowedIP(ctx, "bots")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.BeTrue) // fakeDB contains the list "bots" with member "1.2.3.4"
	})

	ftt.Run("Check background ctx", t, func(t *ftt.Test) {
		ctx := injectTestDB(context.Background(), &fakeDB{
			authServiceURL: "https://example.com/auth_service",
		})
		url, err := GetState(ctx).DB().GetAuthServiceURL(ctx)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, url, should.Equal("https://example.com/auth_service"))
	})

	ftt.Run("GetRealmData", t, func(t *ftt.Test) {
		ctx := injectTestDB(context.Background(), &fakeDB{
			realmData: map[string]*protocol.RealmData{
				"proj:@root": {BillingCloudProjectId: 123},
			},
		})

		got, err := GetRealmData(ctx, "proj:@root")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, got, should.Match(&protocol.RealmData{BillingCloudProjectId: 123}))

		got, err = GetRealmData(ctx, "missing:@root")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, got, should.BeNil)
	})

	ftt.Run("ShouldEnforceRealmACL", t, func(t *ftt.Test) {
		ctx := ModifyConfig(context.Background(), func(cfg Config) Config {
			cfg.Signer = signingtest.NewSigner(&signing.ServiceInfo{
				AppID: "my-app-id",
			})
			return cfg
		})

		ctx = WithState(ctx, &state{
			db: &fakeDB{
				realmData: map[string]*protocol.RealmData{
					"proj:empty": {},
					"proj:yes":   {EnforceInService: []string{"zzz", "my-app-id"}},
					"proj:no":    {EnforceInService: []string{"zzz", "xxx"}},
				},
			},
		})

		// No data.
		yes, err := ShouldEnforceRealmACL(ctx, "proj:unknown")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, yes, should.BeFalse)

		// Empty data.
		yes, err = ShouldEnforceRealmACL(ctx, "proj:empty")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, yes, should.BeFalse)

		// In the set.
		yes, err = ShouldEnforceRealmACL(ctx, "proj:yes")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, yes, should.BeTrue)

		// Not in the set.
		yes, err = ShouldEnforceRealmACL(ctx, "proj:no")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, yes, should.BeFalse)
	})
}

func TestRealmConfigURL(t *testing.T) {
	t.Parallel()

	prodCfg := &url.URL{Scheme: "https", Host: "config.luci.app"}
	relCfg := &url.URL{Path: "/_config"}

	t.Run("Empty cfgURL, file scheme, or empty realm returns empty string", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()

		got, err := RealmConfigURL(ctx, nil, "chromium:ci")
		assert.NoErr(t, err)
		assert.That(t, got, should.Equal(""))

		got, err = RealmConfigURL(ctx, &url.URL{Scheme: "file", Path: "/tmp/cfg"}, "chromium:ci")
		assert.NoErr(t, err)
		assert.That(t, got, should.Equal(""))

		got, err = RealmConfigURL(ctx, prodCfg, "")
		assert.NoErr(t, err)
		assert.That(t, got, should.Equal(""))
	})

	t.Run("Invalid realm returns error", func(t *testing.T) {
		t.Parallel()
		_, err := RealmConfigURL(context.Background(), prodCfg, "not-a-global-realm")
		assert.ErrIsLike(t, err, "bad global realm name")
	})

	t.Run("Unconfigured auth state", func(t *testing.T) {
		t.Parallel()
		_, err := RealmConfigURL(context.Background(), prodCfg, "chromium:ci")
		assert.That(t, err, should.Equal(ErrNotConfigured))
	})

	t.Run("Prod auth service project realm with hyphen escaping", func(t *testing.T) {
		t.Parallel()
		ctx := injectTestDB(context.Background(), &fakeDB{
			authServiceURL: "https://chrome-infra-auth.appspot.com",
		})
		got, err := RealmConfigURL(ctx, prodCfg, "chromium:refs-only")
		assert.NoErr(t, err)
		assert.That(t, got, should.Equal(
			`https://config.luci.app/config_set/projects/chromium?path=realms.cfg#:~:text=name%3A%20%22-,refs%2Donly,-%22`,
		))
	})

	t.Run("Dev auth service project realm with relative config URL", func(t *testing.T) {
		t.Parallel()
		ctx := injectTestDB(context.Background(), &fakeDB{
			authServiceURL: "https://chrome-infra-auth-dev.appspot.com",
		})
		got, err := RealmConfigURL(ctx, relCfg, "chromium:refs-only")
		assert.NoErr(t, err)
		assert.That(t, got, should.Equal(
			`/_config/config_set/projects/chromium?path=realms-dev.cfg#:~:text=name%3A%20%22-,refs%2Donly,-%22`,
		))
	})

	t.Run("Internal realm links to auth service config set", func(t *testing.T) {
		t.Parallel()
		prodCtx := injectTestDB(context.Background(), &fakeDB{
			authServiceURL: "https://chrome-infra-auth.appspot.com",
		})
		got, err := RealmConfigURL(prodCtx, prodCfg, "@internal:legacy-realm")
		assert.NoErr(t, err)
		assert.That(t, got, should.Equal(
			`https://config.luci.app/config_set/services/chrome-infra-auth?path=realms.cfg#:~:text=name%3A%20%22-,legacy%2Drealm,-%22`,
		))

		devCtx := injectTestDB(context.Background(), &fakeDB{
			authServiceURL: "https://chrome-infra-auth-dev.appspot.com",
		})
		got, err = RealmConfigURL(devCtx, prodCfg, "@internal:@root")
		assert.NoErr(t, err)
		assert.That(t, got, should.Equal(
			`https://config.luci.app/config_set/services/chrome-infra-auth-dev?path=realms-dev.cfg#:~:text=name%3A%20%22-,%40root,-%22`,
		))

		otherCtx := injectTestDB(context.Background(), &fakeDB{
			authServiceURL: "https://auth.example.com",
		})
		got, err = RealmConfigURL(otherCtx, prodCfg, "@internal:@root")
		assert.NoErr(t, err)
		assert.That(t, got, should.Equal(""))
	})
}
