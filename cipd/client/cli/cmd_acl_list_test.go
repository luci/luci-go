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

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"go.chromium.org/luci/common/testing/registry"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/cipd/client/cipd"
)

func init() {
	registry.RegisterCmpOption(cmp.Comparer(func(a, b cipd.UnixTime) bool {
		return time.Time(a).Equal(time.Time(b))
	}))
}

type fakeACLClient struct {
	cipd.Client

	perms      *cipd.PrefixPermissions
	permsErr   error
	acls       []cipd.PackageACL
	aclsErr    error
	aclCalls   int
	lastPrefix string
}

func (f *fakeACLClient) FetchPermissions(_ context.Context, prefix string) (*cipd.PrefixPermissions, error) {
	f.lastPrefix = prefix
	if f.permsErr != nil {
		return nil, f.permsErr
	}
	return f.perms, nil
}

func (f *fakeACLClient) FetchACL(_ context.Context, prefix string) ([]cipd.PackageACL, error) {
	f.aclCalls++
	f.lastPrefix = prefix
	if f.aclsErr != nil {
		return nil, f.aclsErr
	}
	return f.acls, nil
}

func TestListACLWithClient(t *testing.T) {
	t.Parallel()

	t.Run("Realms-only prefix still fetches and labels disabled legacy ACLs", func(t *testing.T) {
		t.Parallel()
		client := &fakeACLClient{
			perms: &cipd.PrefixPermissions{
				OwningLUCIProject:  "chromium",
				Realm:              "chromium:ci",
				LegacyACLsDisabled: true,
				Grants: map[string]cipd.PermissionGrant{
					"cipd.packages.diagnoseACL":     {GlobalGroup: "cipd-acl-diagnosers"},
					"cipd.packages.listInstances":   {Realm: "chromium:ci"},
					"cipd.packages.readLegacyRoles": {GlobalGroup: "cipd-acl-diagnosers"},
				},
			},
			acls: []cipd.PackageACL{
				{PackagePath: "", Role: "OWNER", Principals: []string{"group:administrators"}},
				{PackagePath: "chromium", Role: "READER", Principals: []string{"user:legacy@example.com"}},
			},
		}

		var buf bytes.Buffer
		res, err := listACLWithClient(t.Context(), client, "chromium/ci", &buf)
		assert.NoErr(t, err)
		assert.That(t, client.aclCalls, should.Equal(1))
		assert.That(t, res.Permissions, should.Match(client.perms))
		assert.That(t, res.LegacyACLs, should.Match(map[string][]cipd.PackageACL{
			"OWNER":  {{PackagePath: "", Role: "OWNER", Principals: []string{"group:administrators"}}},
			"READER": {{PackagePath: "chromium", Role: "READER", Principals: []string{"user:legacy@example.com"}}},
		}))

		expected := "" +
			"Access control:\n" +
			"  Owning LUCI project: chromium\n" +
			"  Realm:               chromium:ci\n" +
			"  Legacy ACLs:         disabled\n" +
			"\n" +
			"Your permissions:\n" +
			"  cipd.packages.diagnoseACL      via global group \"cipd-acl-diagnosers\"\n" +
			"  cipd.packages.listInstances    via realm \"chromium:ci\"\n" +
			"  cipd.packages.readLegacyRoles  via global group \"cipd-acl-diagnosers\"\n" +
			"\n" +
			"Legacy ACLs (disabled):\n" +
			"  Owners:\n" +
			"    via \"\":\n" +
			"      group:administrators\n" +
			"  Writers:\n" +
			"    none\n" +
			"  Readers:\n" +
			"    via \"chromium\":\n" +
			"      user:legacy@example.com\n"
		assert.That(t, buf.String(), should.Equal(expected))
	})

	t.Run("Hybrid prefix with diagnoseACL and readLegacyRoles includes legacy ACLs and JSON output", func(t *testing.T) {
		t.Parallel()
		client := &fakeACLClient{
			perms: &cipd.PrefixPermissions{
				OwningLUCIProject:  "infra",
				Realm:              "infra:@root",
				LegacyACLsDisabled: false,
				Grants: map[string]cipd.PermissionGrant{
					"cipd.packages.diagnoseACL":     {GlobalGroup: "cipd-acl-diagnosers"},
					"cipd.packages.listInstances":   {LegacyRole: true},
					"cipd.packages.readLegacyRoles": {LegacyRole: true},
					"cipd.packages.writeInstance":   {LegacyRole: true},
				},
			},
			acls: []cipd.PackageACL{
				{PackagePath: "infra", Role: "OWNER", Principals: []string{"user:admin@example.com"}},
				{PackagePath: "infra", Role: "READER", Principals: []string{"group:all"}},
				{PackagePath: "infra", Role: "WRITER", Principals: nil},
			},
		}

		var buf bytes.Buffer
		res, err := listACLWithClient(t.Context(), client, "infra/tools", &buf)
		assert.NoErr(t, err)
		assert.That(t, client.aclCalls, should.Equal(1))

		expected := "" +
			"Access control:\n" +
			"  Owning LUCI project: infra\n" +
			"  Realm:               infra:@root\n" +
			"  Legacy ACLs:         enabled\n" +
			"\n" +
			"Your permissions:\n" +
			"  cipd.packages.diagnoseACL      via global group \"cipd-acl-diagnosers\"\n" +
			"  cipd.packages.listInstances    via legacy role\n" +
			"  cipd.packages.readLegacyRoles  via legacy role\n" +
			"  cipd.packages.writeInstance    via legacy role\n" +
			"\n" +
			"Legacy ACLs:\n" +
			"  Owners:\n" +
			"    via \"infra\":\n" +
			"      user:admin@example.com\n" +
			"  Writers:\n" +
			"    none\n" +
			"  Readers:\n" +
			"    via \"infra\":\n" +
			"      group:all\n"
		assert.That(t, buf.String(), should.Equal(expected))

		// Verify JSON structure exposes both permissions and legacy_acls.
		raw, err := json.Marshal(res)
		assert.NoErr(t, err)
		var decoded map[string]any
		assert.NoErr(t, json.Unmarshal(raw, &decoded))
		assert.That(t, decoded["permissions"] != nil, should.BeTrue)
		assert.That(t, decoded["legacy_acls"] != nil, should.BeTrue)
	})

	t.Run("Hybrid prefix with legacy ACL writes disabled renders read-only status", func(t *testing.T) {
		t.Parallel()
		client := &fakeACLClient{
			perms: &cipd.PrefixPermissions{
				OwningLUCIProject:       "infra",
				Realm:                   "infra:@root",
				LegacyACLsDisabled:      false,
				LegacyACLWritesDisabled: true,
				Grants: map[string]cipd.PermissionGrant{
					"cipd.packages.diagnoseACL":     {GlobalGroup: "cipd-prefixes-viewers"},
					"cipd.packages.readLegacyRoles": {GlobalGroup: "cipd-prefixes-viewers"},
				},
			},
			acls: []cipd.PackageACL{
				{PackagePath: "infra", Role: "OWNER", Principals: []string{"user:admin@example.com"}},
			},
		}

		var buf bytes.Buffer
		res, err := listACLWithClient(t.Context(), client, "infra/tools", &buf)
		assert.NoErr(t, err)
		assert.That(t, client.aclCalls, should.Equal(1))

		expected := "" +
			"Access control:\n" +
			"  Owning LUCI project: infra\n" +
			"  Realm:               infra:@root\n" +
			"  Legacy ACLs:         enabled (read-only)\n" +
			"\n" +
			"Your permissions:\n" +
			"  cipd.packages.diagnoseACL      via global group \"cipd-prefixes-viewers\"\n" +
			"  cipd.packages.readLegacyRoles  via global group \"cipd-prefixes-viewers\"\n" +
			"\n" +
			"Legacy ACLs (read-only):\n" +
			"  Owners:\n" +
			"    via \"infra\":\n" +
			"      user:admin@example.com\n" +
			"  Writers:\n" +
			"    none\n" +
			"  Readers:\n" +
			"    none\n"
		assert.That(t, buf.String(), should.Equal(expected))

		raw, err := json.Marshal(res)
		assert.NoErr(t, err)
		var decoded struct {
			Permissions struct {
				LegacyACLWritesDisabled bool `json:"legacy_acl_writes_disabled"`
			} `json:"permissions"`
		}
		assert.NoErr(t, json.Unmarshal(raw, &decoded))
		assert.That(t, decoded.Permissions.LegacyACLWritesDisabled, should.BeTrue)
	})

	t.Run("Hybrid prefix without readLegacyRoles skips FetchACL", func(t *testing.T) {
		t.Parallel()
		client := &fakeACLClient{
			perms: &cipd.PrefixPermissions{
				OwningLUCIProject:  "",
				Realm:              "",
				LegacyACLsDisabled: false,
				Grants: map[string]cipd.PermissionGrant{
					"cipd.packages.diagnoseACL": {GlobalGroup: "cipd-acl-diagnosers"},
				},
			},
			aclsErr: errors.New("should not be called"),
		}

		var buf bytes.Buffer
		res, err := listACLWithClient(t.Context(), client, "legacy/only", &buf)
		assert.NoErr(t, err)
		assert.That(t, client.aclCalls, should.Equal(0))
		assert.That(t, res.LegacyACLs == nil, should.BeTrue)

		expected := "" +
			"Access control:\n" +
			"  Owning LUCI project: none\n" +
			"  Realm:               none\n" +
			"  Legacy ACLs:         enabled\n" +
			"\n" +
			"Your permissions:\n" +
			"  cipd.packages.diagnoseACL  via global group \"cipd-acl-diagnosers\"\n"
		assert.That(t, buf.String(), should.Equal(expected))
	})

	t.Run("Caller without diagnoseACL omits access control section and origins", func(t *testing.T) {
		t.Parallel()
		client := &fakeACLClient{
			perms: &cipd.PrefixPermissions{
				Grants: map[string]cipd.PermissionGrant{
					"cipd.packages.listInstances": {},
					"cipd.packages.listRefs":      {},
				},
			},
		}

		var buf bytes.Buffer
		_, err := listACLWithClient(t.Context(), client, "public/sdk", &buf)
		assert.NoErr(t, err)
		assert.That(t, client.aclCalls, should.Equal(0))

		expected := "" +
			"Your permissions:\n" +
			"  cipd.packages.listInstances\n" +
			"  cipd.packages.listRefs\n"
		assert.That(t, buf.String(), should.Equal(expected))
	})

	t.Run("Caller with readLegacyRoles without diagnoseACL still prints legacy ACLs", func(t *testing.T) {
		t.Parallel()
		client := &fakeACLClient{
			perms: &cipd.PrefixPermissions{
				Grants: map[string]cipd.PermissionGrant{
					"cipd.packages.readLegacyRoles": {},
				},
			},
			acls: []cipd.PackageACL{
				{PackagePath: "", Role: "OWNER", Principals: []string{"group:administrators"}},
			},
		}

		var buf bytes.Buffer
		_, err := listACLWithClient(t.Context(), client, "proj", &buf)
		assert.NoErr(t, err)
		assert.That(t, client.aclCalls, should.Equal(1))

		expected := "" +
			"Your permissions:\n" +
			"  cipd.packages.readLegacyRoles\n" +
			"\n" +
			"Legacy ACLs:\n" +
			"  Owners:\n" +
			"    via \"\":\n" +
			"      group:administrators\n" +
			"  Writers:\n" +
			"    none\n" +
			"  Readers:\n" +
			"    none\n"
		assert.That(t, buf.String(), should.Equal(expected))
	})

	t.Run("Caller with zero permissions prints none", func(t *testing.T) {
		t.Parallel()
		client := &fakeACLClient{
			perms: &cipd.PrefixPermissions{},
		}

		var buf bytes.Buffer
		_, err := listACLWithClient(t.Context(), client, "private/pkg", &buf)
		assert.NoErr(t, err)
		assert.That(t, buf.String(), should.Equal("Your permissions:\n  none\n"))
	})

	t.Run("Propagates FetchPermissions error", func(t *testing.T) {
		t.Parallel()
		client := &fakeACLClient{
			permsErr: errors.New("backend unavailable"),
		}

		var buf bytes.Buffer
		_, err := listACLWithClient(t.Context(), client, "a/b", &buf)
		assert.ErrIsLike(t, err, "backend unavailable")
		assert.That(t, client.aclCalls, should.Equal(0))
	})
}
