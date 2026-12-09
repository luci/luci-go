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
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/cipd/api/cipd/v1/repopb"
)

func TestGrants(t *testing.T) {
	t.Parallel()

	var g Grants
	assert.That(t, g.Has(DiagnoseACL), should.BeFalse)
	assert.That(t, g.Set(), should.Match(Set(nil)))

	// Invalid permission and invalid Grant are ignored.
	g.Add(Permission{}, Grant{Kind: GrantLegacyRole})
	g.Add(DiagnoseACL, Grant{})
	assert.That(t, len(g), should.Equal(0))

	wantDiag := Grant{Kind: GrantGlobalGroup, Value: "cipd-prefixes-viewers"}
	wantDel := Grant{Kind: GrantGlobalGroup, Value: "administrators"}
	g.Add(DiagnoseACL, wantDiag)
	assert.That(t, g.Has(DiagnoseACL), should.BeTrue)
	assert.That(t, g[DiagnoseACL], should.Match(wantDiag))

	var empty Grants
	g.Update(empty)
	assert.That(t, len(g), should.Equal(1))

	var dst Grants
	dst.Update(empty)
	assert.That(t, dst, should.Match(Grants(nil)))

	dst.Update(g)
	dst.Add(DeletePackage, wantDel)
	assert.That(t, g.Has(DeletePackage), should.BeFalse) // clone isolated from g
	assert.That(t, dst.Set(), should.Match(SetOf(DiagnoseACL, DeletePackage)))

	assert.Loosely(t, (Grant{}).ToProto(true), should.BeNil)
	assert.That(t, wantDiag.ToProto(true), should.Match(&repopb.Permissions_Grant{
		Source: &repopb.Permissions_Grant_GlobalGroup{GlobalGroup: "cipd-prefixes-viewers"},
	}))
	assert.Loosely(t, wantDiag.ToProto(false), should.BeNil)
	assert.That(t, (Grant{Kind: GrantRealm, Value: "proj:ci"}).ToProto(true), should.Match(&repopb.Permissions_Grant{
		Source: &repopb.Permissions_Grant_Realm{Realm: "proj:ci"},
	}))
	assert.Loosely(t, (Grant{Kind: GrantRealm, Value: "proj:ci"}).ToProto(false), should.BeNil)
	assert.That(t, (Grant{Kind: GrantLegacyRole}).ToProto(true), should.Match(&repopb.Permissions_Grant{
		Source: &repopb.Permissions_Grant_LegacyRole{LegacyRole: true},
	}))
	assert.Loosely(t, (Grant{Kind: GrantLegacyRole}).ToProto(false), should.BeNil)
}
