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
	"fmt"
	"strings"

	"go.chromium.org/luci/server/auth/realms"

	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/appengine/impl/prefixcfg"
)

// Group indicates which of the 'global groups' from prefixes.cfg implies a
// given permission.
//
// Groups are ordered from least to most sensitive matching GlobalACLs in
// prefixes.cfg. Each defined permission belongs to exactly one Group.
type Group byte

const (
	GroupUnspecified Group = iota

	GroupACLViewer
	GroupReader
	GroupCleaner
	GroupPackageDeleter
	GroupWriter
)

// AllGroups returns all permission groups in GlobalACLs order (least to most
// sensitive).
func AllGroups() []Group {
	return []Group{
		GroupACLViewer,
		GroupReader,
		GroupCleaner,
		GroupPackageDeleter,
		GroupWriter,
	}
}

// Label returns the human-readable display name for this Group.
func (g Group) Label() string {
	switch g {
	case GroupACLViewer:
		return "ACL Viewer"
	case GroupReader:
		return "Reader"
	case GroupCleaner:
		return "Cleaner"
	case GroupPackageDeleter:
		return "Package Deleter"
	case GroupWriter:
		return "Writer"
	default:
		return fmt.Sprintf("<unknown group %d>", g)
	}
}

func (g Group) String() string { return g.Label() }

func (g Group) lookup(gg *prefixcfg.GlobalGroups) string {
	switch g {
	case GroupACLViewer:
		return gg.AclViewerGroup
	case GroupReader:
		return gg.ReaderGroup
	case GroupCleaner:
		return gg.CleanerGroup
	case GroupPackageDeleter:
		return gg.PackageDeleterGroup
	case GroupWriter:
		return gg.WriterGroup
	default:
		panic(fmt.Sprintf("unknown group %d", g))
	}
}

type permOpts struct {
	role      repopb.Role
	group     Group
	groupOnly bool
	isWrite   bool
}

func (opts permOpts) register(permission, description string, attrKey attrKey) *corePermission {
	if permission == "" {
		panic("permission is required")
	}
	if description == "" {
		panic("description is required")
	}
	if opts.group == GroupUnspecified {
		panic("group is required")
	}
	if opts.groupOnly && opts.role != 0 {
		panic("groupOnly requires no role")
	}
	core := &corePermission{
		perm:        realms.RegisterPermission(permission),
		description: description,
		groupOnly:   opts.groupOnly,
		isWrite:     opts.isWrite,
		role:        opts.role,
		group:       opts.group,
		attrKey:     attrKey,
	}
	AllPermissions[core] = struct{}{}
	return core
}

type attrKey string

const (
	attrMetadataKey attrKey = `cipd.instance.metadataKey`
	attrTagKey      attrKey = `cipd.instance.tagKey`
	attrRefNameKey  attrKey = `cipd.package.refName`
)

var attrKeyLabels = map[attrKey]string{
	attrMetadataKey: "metadata key",
	attrTagKey:      "tag key",
	attrRefNameKey:  "ref name",
}

// definePerm registers `permission` as a realms permission, and returns a new
// [Permission].
func definePerm(permission, description string, opts permOpts) Permission {
	return Permission{core: opts.register(permission, description, "")}
}

// defineBindable registers `permission` as a realms permission, and returns a
// new [Bindable] with attrKey.
func defineBindable(permission string, attrKey attrKey, description string, opts permOpts) Bindable {
	label, ok := attrKeyLabels[attrKey]
	if !ok {
		panic("bad attrKey")
	}
	if description != "" {
		description = fmt.Sprintf("%s (may be granted conditionally on %s).", strings.TrimSuffix(description, "."), label)
	}
	return Bindable{core: opts.register(permission, description, attrKey)}
}
