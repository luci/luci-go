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
	"go.chromium.org/luci/cipd/appengine/impl/prefixcfg"
)

func TestSet(t *testing.T) {
	t.Parallel()

	assert.That(t, DiagnoseACL.Perms(), should.Match(SetOf(DiagnoseACL)))
	assert.That(t, len((Permission{}).Perms()), should.Equal(0))

	var nilCore *corePermission
	assert.That(t, nilCore.Perm().Name(), should.Equal(""))
	assert.That(t, nilCore.String(), should.Equal("<invalid>"))
	assert.That(t, len(nilCore.Perms()), should.Equal(0))

	var s Set
	assert.That(t, s.String(), should.Equal("<empty>"))
	assert.That(t, s.Has(DiagnoseACL), should.BeFalse)
	assert.That(t, s.Perms(), should.Match(Set(nil)))

	s.Add(Permission{})
	assert.That(t, s, should.Match(Set(nil)))

	s.Add(DiagnoseACL)
	assert.That(t, s.Has(DiagnoseACL), should.BeTrue)
	assert.That(t, s.String(), should.Equal("cipd.packages.diagnoseACL"))

	s.Add(WriteInstance)
	s.Add(ListInstances)
	assert.That(t, s.String(), should.Equal("[cipd.packages.diagnoseACL,cipd.packages.listInstances,cipd.packages.writeInstance]"))

	var first Permission
	count := 0
	for p := range s.Sorted {
		first = p
		count++
		break
	}
	assert.That(t, count, should.Equal(1))
	assert.That(t, first, should.Equal(DiagnoseACL))
}

func TestBindableUnconditional(t *testing.T) {
	t.Parallel()

	u := WriteRef.Unconditional()
	assert.That(t, u.Perm(), should.Equal(WriteRef.Perm()))
	assert.That(t, u.String(), should.Equal("cipd.packages.writeRef"))
	assert.Loosely(t, u.attrs(), should.BeNil)
	assert.Loosely(t, DiagnoseACL.attrs(), should.BeNil)

	bound := WriteRef.Bind("v1")
	attrs := bound.attrs()
	assert.That(t, len(attrs), should.Equal(1))
	assert.That(t, attrs["cipd.package.refName"], should.Equal("v1"))

	s := SetOf(WriteRef.Bind("v2"), u, bound)
	assert.That(t, s.String(), should.Equal(`[cipd.packages.writeRef,cipd.packages.writeRef{cipd.package.refName:"v1"},cipd.packages.writeRef{cipd.package.refName:"v2"}]`))
}

func TestPermission(t *testing.T) {
	t.Parallel()

	defaultGG := prefixcfg.DefaultGlobalGroups()
	customGG := &prefixcfg.GlobalGroups{
		AclViewerGroup:      "g-acl-viewer",
		ReaderGroup:         "g-reader",
		CleanerGroup:        "g-cleaner",
		PackageDeleterGroup: "g-package-deleter",
		WriterGroup:         "g-writer",
	}
	disabledGG := &prefixcfg.GlobalGroups{}

	assert.That(t, DiagnoseACL.Perm().Name(), should.Equal("cipd.packages.diagnoseACL"))
	assert.That(t, DiagnoseACL.Description(), should.NotEqual(""))
	assert.That(t, DiagnoseACL.Group(), should.Equal(GroupACLViewer))
	assert.That(t, DiagnoseACL.String(), should.Equal("cipd.packages.diagnoseACL"))
	assert.That(t, DiagnoseACL.Role(), should.Equal(repopb.Role_READER))
	assert.That(t, DiagnoseACL.group(defaultGG), should.Equal("cipd-prefixes-viewers"))
	assert.That(t, DiagnoseACL.group(customGG), should.Equal("g-acl-viewer"))
	assert.That(t, DiagnoseACL.group(disabledGG), should.Equal(""))
	assert.That(t, DiagnoseACL.IsGroupOnly(), should.BeFalse)
	assert.That(t, DiagnoseACL.IsWrite(), should.BeFalse)
	assert.That(t, (Permission{}).Perm().Name(), should.Equal(""))
	assert.That(t, (Permission{}).Description(), should.Equal(""))
	assert.That(t, (Permission{}).Group(), should.Equal(GroupUnspecified))
	assert.That(t, (Permission{}).String(), should.Equal("<invalid>"))
	assert.That(t, (Permission{}).group(defaultGG), should.Equal(""))
	assert.That(t, (Bindable{}).Perm().Name(), should.Equal(""))
	assert.That(t, func() { _ = DiagnoseACL.group(nil) }, should.Panic)

	t.Run("modifiers_and_binding", func(t *testing.T) {
		t.Parallel()

		assert.That(t, WriteRef.Perm().Name(), should.Equal("cipd.packages.writeRef"))
		assert.That(t, WriteRef.Unconditional().Description(), should.ContainSubstring("(may be granted conditionally on ref name)"))
		assert.That(t, WriteInstanceMetadata.Unconditional().Description(), should.ContainSubstring("(may be granted conditionally on metadata key)"))
		assert.That(t, WriteInstanceTag.Unconditional().Description(), should.ContainSubstring("(may be granted conditionally on tag key)"))

		p1 := WriteRef.Bind("v1")
		p2 := WriteRef.Bind("v2")
		assert.That(t, p1.IsWrite(), should.BeTrue)
		assert.That(t, p1.Role(), should.Equal(repopb.Role_WRITER))
		assert.That(t, p1.group(defaultGG), should.Equal("administrators"))
		assert.That(t, p1.group(customGG), should.Equal("g-writer"))
		assert.That(t, p1.IsGroupOnly(), should.BeFalse)
		assert.That(t, p1.String(), should.Equal(`cipd.packages.writeRef{cipd.package.refName:"v1"}`))
		assert.That(t, p2.String(), should.Equal(`cipd.packages.writeRef{cipd.package.refName:"v2"}`))

		detachRef := DetachRef.Bind("v1")
		assert.That(t, detachRef.IsWrite(), should.BeTrue)
		assert.That(t, detachRef.Role(), should.Equal(repopb.Role_WRITER))
		assert.That(t, detachRef.group(customGG), should.Equal("g-cleaner"))

		ownerBound := DetachInstanceMetadata.Bind("v1")
		assert.That(t, ownerBound.IsWrite(), should.BeTrue)
		assert.That(t, ownerBound.Role(), should.Equal(repopb.Role_OWNER))
		assert.That(t, ownerBound.group(customGG), should.Equal("g-cleaner"))
		assert.That(t, ownerBound.String(), should.Equal(`cipd.packages.detachInstanceMetadata{cipd.instance.metadataKey:"v1"}`))

		assert.That(t, WriteInstance.IsWrite(), should.BeTrue)
		assert.That(t, WriteInstance.Role(), should.Equal(repopb.Role_WRITER))
		assert.That(t, WriteInstance.group(customGG), should.Equal("g-writer"))

		assert.That(t, ResolveVersion.IsWrite(), should.BeFalse)
		assert.That(t, ResolveVersion.Role(), should.Equal(repopb.Role_READER))
		assert.That(t, ResolveVersion.group(customGG), should.Equal("g-reader"))

		assert.That(t, ReadLegacyRoles.IsWrite(), should.BeFalse)
		assert.That(t, ReadLegacyRoles.Role(), should.Equal(repopb.Role_OWNER))
		assert.That(t, ReadLegacyRoles.IsGroupOnly(), should.BeFalse)
		assert.That(t, ReadLegacyRoles.group(defaultGG), should.Equal("cipd-prefixes-viewers"))
		assert.That(t, ReadLegacyRoles.group(customGG), should.Equal("g-acl-viewer"))

		assert.That(t, DeletePackage.IsWrite(), should.BeTrue)
		assert.That(t, DeletePackage.Role(), should.Equal(repopb.Role_ROLE_UNSPECIFIED))
		assert.That(t, DeletePackage.IsGroupOnly(), should.BeTrue)
		assert.That(t, DeletePackage.group(defaultGG), should.Equal("administrators"))
		assert.That(t, DeletePackage.group(customGG), should.Equal("g-package-deleter"))
	})
}
