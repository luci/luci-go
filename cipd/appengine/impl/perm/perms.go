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
	"cmp"
	"slices"

	"go.chromium.org/luci/cipd/api/cipd/v1/repopb"
)

var (
	readerPermOpts = permOpts{
		role:  repopb.Role_READER,
		group: GroupReader,
	}
	cleanerPermOpts = permOpts{
		role:    repopb.Role_WRITER,
		isWrite: true,
		group:   GroupCleaner,
	}
	writerPermOpts = permOpts{
		role:    repopb.Role_WRITER,
		isWrite: true,
		group:   GroupWriter,
	}
	ownerPermOpts = permOpts{
		role:    repopb.Role_OWNER,
		isWrite: true,
		group:   GroupCleaner,
	}
)

// Realm permissions that CIPD will check.
var (
	// READER permissions
	ListInstances = definePerm(
		"cipd.packages.listInstances",
		"List package instances and browse packages and subprefixes.",
		readerPermOpts,
	)
	DiagnoseACL = definePerm(
		"cipd.packages.diagnoseACL",
		"View owning project, realm, detailed permission errors, and grant origins.",
		permOpts{
			role:  repopb.Role_READER,
			group: GroupACLViewer,
		},
	)
	ListRefs = definePerm(
		"cipd.packages.listRefs",
		"List refs pointing to package instances.",
		readerPermOpts,
	)
	ReadInstanceData = definePerm(
		"cipd.packages.readInstanceData",
		"Download package instance binary contents.",
		readerPermOpts,
	)
	ReadInstanceInfo = definePerm(
		"cipd.packages.readInstanceInfo",
		"View uploader identity and registration timestamp of an instance.",
		readerPermOpts,
	)
	ReadInstanceProcessors = definePerm(
		"cipd.packages.readInstanceProcessors",
		"View server-side verification and processor results for an instance.",
		readerPermOpts,
	)
	ReadInstanceTags = definePerm(
		"cipd.packages.readInstanceTags",
		"Read tags attached to package instances.",
		readerPermOpts,
	)
	ResolveVersion = definePerm(
		"cipd.packages.resolveVersion",
		"Resolve a ref or tag to a concrete package instance ID.",
		readerPermOpts,
	)
	ReadInstanceMetadata = definePerm(
		"cipd.packages.readInstanceMetadata",
		"Read key-value metadata attached to package instances.",
		readerPermOpts,
	)

	// WRITER permissions
	DetachRef = defineBindable(
		"cipd.packages.detachRef", attrRefNameKey,
		"Delete refs from a package.",
		cleanerPermOpts,
	)
	WriteInstance = definePerm(
		"cipd.packages.writeInstance",
		"Upload and register new package instances.",
		writerPermOpts,
	)
	WriteInstanceMetadata = defineBindable(
		"cipd.packages.writeInstanceMetadata", attrMetadataKey,
		"Attach key-value metadata entries to package instances.",
		writerPermOpts,
	)
	WriteInstanceTag = defineBindable(
		"cipd.packages.writeInstanceTag", attrTagKey,
		"Attach tags to package instances.",
		writerPermOpts,
	)
	WriteRef = defineBindable(
		"cipd.packages.writeRef", attrRefNameKey,
		"Create or move refs pointing to package instances.",
		writerPermOpts,
	)

	// OWNER permissions
	DetachInstanceMetadata = defineBindable(
		"cipd.packages.detachInstanceMetadata", attrMetadataKey,
		"Remove metadata entries from package instances.",
		ownerPermOpts,
	)
	DetachInstanceTag = defineBindable(
		"cipd.packages.detachInstanceTag", attrTagKey,
		"Remove tags from package instances.",
		ownerPermOpts,
	)
	HidePackage = definePerm(
		"cipd.packages.hide",
		"Hide or unhide packages from prefix listings.",
		ownerPermOpts,
	)

	// NOTE: This permission is implied by OWNER, but the acl_viewer_group
	// (defaulting to `cipd-prefixes-viewers`) is granted this.
	ReadLegacyRoles = definePerm(
		"cipd.packages.readLegacyRoles",
		"View legacy Datastore prefix ACL metadata.",
		permOpts{
			role:  repopb.Role_OWNER,
			group: GroupACLViewer,
		},
	)

	// DeletePackage is not a real realm permission, but is here for API uniformity.
	DeletePackage = definePerm(
		"cipd.packages.delete",
		"Permanently delete a package and all its instances (global group only).",
		permOpts{
			isWrite:   true,
			group:     GroupPackageDeleter,
			groupOnly: true,
		},
	)

	// AllPermissions is the set of all Grantables defined in this package.
	AllPermissions = map[Grantable]struct{}{}
)

// Permissions returns all registered unconditional permissions belonging to `g`,
// sorted by name.
func (g Group) Permissions() []Permission {
	var ret []Permission
	for p := range AllPermissions {
		core := p.(*corePermission)
		if core.group == g {
			ret = append(ret, Permission{core: core})
		}
	}
	slices.SortFunc(ret, func(a, b Permission) int {
		return cmp.Compare(a.Perm().Name(), b.Perm().Name())
	})
	return ret
}

// AllPermissionsSet returns [AllPermissions] as a [Checkable] [Set].
//
// Note that for bindable permissions, this contains their unconditional
// variants.
func AllPermissionsSet() Set {
	ret := make(Set, len(AllPermissions))
	for perm := range AllPermissions {
		ret.Add(Permission{core: perm.(*corePermission)})
	}
	return ret
}
