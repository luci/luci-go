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

package ui

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/config/cfgclient"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authdb"
	"go.chromium.org/luci/server/auth/realms"

	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/appengine/impl/perm"
)

// prefixMetadataBlock is passed to the templates as Metadata arg.
type prefixMetadataBlock struct {
	// CanDiagnose is true if the caller has `cipd.packages.diagnoseACL`.
	// OwningLuciProject, Realm, and LegacyACLsDisabled are only populated when
	// CanDiagnose is true.
	CanDiagnose           bool
	OwningLuciProject     string
	OwningLuciProjectHref string
	Realm                 string
	RealmHref             string
	LegacyACLsDisabled    bool

	// CallerPermissions is a sorted list of unconditional permissions granted to
	// the caller.
	CallerPermissions []string

	// CanReadInstanceInfo is true if the caller has `cipd.packages.readInstanceInfo`.
	CanReadInstanceInfo bool

	// CanViewLegacyACLs is true if the caller is able to see all legacy prefix
	// metadata. Populated only when CanDiagnose && !LegacyACLsDisabled.
	CanViewLegacyACLs bool

	// ACLs is per-principal legacy ACLs sorted by role, prefix length, and
	// principal. Populated only when CanDiagnose && CanViewLegacyACLs && !LegacyACLsDisabled.
	ACLs []*metadataACL

	// CallerRoles is legacy roles of the current caller.
	// Populated only when CanDiagnose && !CanViewLegacyACLs && !LegacyACLsDisabled.
	CallerRoles []string
}

type metadataACL struct {
	RolePb     repopb.Role // original role enum, for sorting
	Role       string      // e.g. "Reader"
	Who        string      // either an email or a group name
	WhoHref    string      // for groups, link to a group definition
	Group      bool        // if true, this entry is a group
	Missing    bool        // if true, this entry refers to a missing group
	Prefix     string      // via what prefix this role is granted
	PrefixHref string      // link to the corresponding prefix page
}

func roleLabel(r repopb.Role) string {
	switch r {
	case repopb.Role_READER:
		return "Reader"
	case repopb.Role_WRITER:
		return "Writer"
	case repopb.Role_OWNER:
		return "Owner"
	default:
		return r.String()
	}
}

var textFragmentReplacer = strings.NewReplacer("+", "%20", "-", "%2D")

// escapeTextFragment percent-encodes s for a #:~:text= URL text fragment
// directive, including encoding '-' as "%2D" per the WICG Text Fragments spec.
func escapeTextFragment(s string) string {
	return textFragmentReplacer.Replace(url.QueryEscape(s))
}

// fetchPrefixMetadata fetches and formats for UI metadata and permissions of
// the given prefix.
//
// It first calls GetPermissions to determine the caller's effective
// permissions and (if permitted) prefix configuration, then queries legacy
// metadata or roles only when legacy ACLs are enabled and relevant.
func fetchPrefixMetadata(ctx context.Context, pfx string) (*prefixMetadataBlock, error) {
	svc := state(ctx).services.PublicRepo

	permsResp, err := svc.GetPermissions(ctx, &repopb.PrefixRequest{
		Prefix: pfx,
	})
	if err != nil {
		return nil, err
	}

	var perms []string
	for p, granted := range permsResp.Permissions {
		if granted {
			perms = append(perms, p)
		}
	}
	slices.Sort(perms)

	hasDiagnoseACL := permsResp.Permissions[perm.DiagnoseACL.Perm().Name()]
	canViewLegacyACLs := permsResp.Permissions[perm.ReadLegacyRoles.Perm().Name()]

	out := &prefixMetadataBlock{
		CanDiagnose:         hasDiagnoseACL,
		OwningLuciProject:   permsResp.OwningLuciProject,
		Realm:               permsResp.Realm,
		LegacyACLsDisabled:  permsResp.LegacyAclsDisabled,
		CallerPermissions:   perms,
		CanReadInstanceInfo: permsResp.Permissions[perm.ReadInstanceInfo.Perm().Name()],
	}
	if cfgURL := cfgclient.ServiceURL(ctx); cfgURL != (url.URL{}) && cfgURL.Scheme != "file" {
		if out.OwningLuciProject != "" {
			out.OwningLuciProjectHref = cfgURL.JoinPath("config_set", "projects", out.OwningLuciProject).String()
		}
		if out.Realm != "" {
			proj, subrealm := realms.Split(out.Realm)
			u := cfgURL.JoinPath("config_set", "projects", proj)
			u.RawQuery = "path=realms.cfg"
			out.RealmHref = fmt.Sprintf(
				"%s#:~:text=name%%3A%%20%%22-,%s,-%%22",
				u.String(), escapeTextFragment(subrealm),
			)
		}
	}

	// LegacyAclsDisabled is only populated when the caller has diagnoseACL.
	// Without diagnoseACL we cannot tell whether legacy ACLs are enabled (and
	// legacy READER implies diagnoseACL, so callers lacking diagnoseACL have no
	// active legacy roles either).
	if !hasDiagnoseACL || out.LegacyACLsDisabled {
		return out, nil
	}

	var meta *repopb.InheritedPrefixMetadata
	if canViewLegacyACLs {
		resp, err := svc.GetInheritedPrefixMetadata(ctx, &repopb.PrefixRequest{
			Prefix: pfx,
		})
		switch status.Code(err) {
		case codes.OK:
			meta = resp
			out.CanViewLegacyACLs = true
		case codes.PermissionDenied:
			// Permissions changed between RPCs; fall through to caller roles.
		default:
			return nil, err
		}
	}

	if !out.CanViewLegacyACLs {
		// Anonymous callers do not render CallerRoles.
		if auth.CurrentIdentity(ctx) == identity.AnonymousIdentity {
			return out, nil
		}
		roles, err := svc.GetRolesInPrefix(ctx, &repopb.PrefixRequest{
			Prefix: pfx,
		})
		if err != nil {
			return nil, err
		}
		out.CallerRoles = make([]string, len(roles.Roles))
		for i, r := range roles.Roles {
			out.CallerRoles[i] = roleLabel(r.Role)
		}
		return out, nil
	}

	db := auth.GetState(ctx).DB()

	// Grab URL of an auth server with the groups, if available.
	groupsURL := ""
	if url, err := db.GetAuthServiceURL(ctx); err == nil {
		groupsURL = url + "/auth/groups/"
	}

	// Collect all groups mentioned by the ACL to flag unknown ones.
	groups := stringset.New(0)

	for _, m := range meta.PerPrefixMetadata {
		for _, a := range m.Acls {
			role := roleLabel(a.Role)

			prefix := m.Prefix
			if prefix == "" {
				prefix = "[root]"
			}

			for _, p := range a.Principals {
				whoHref := ""
				group := false
				switch {
				case strings.HasPrefix(p, "group:"):
					p = strings.TrimPrefix(p, "group:")
					if groupsURL != "" {
						whoHref = groupsURL + p
					}
					groups.Add(p)
					group = true
				case p == string(identity.AnonymousIdentity):
					p = "anonymous"
				default:
					p = strings.TrimPrefix(p, "user:")
				}

				out.ACLs = append(out.ACLs, &metadataACL{
					RolePb:     a.Role,
					Role:       role,
					Who:        p,
					WhoHref:    whoHref,
					Group:      group,
					Prefix:     prefix,
					PrefixHref: listingPageURL(m.Prefix, ""),
				})
			}
		}
	}

	slices.SortFunc(out.ACLs, func(l, r *metadataACL) int {
		return cmp.Or(
			cmp.Compare(r.RolePb, l.RolePb), // "stronger" role (e.g. OWNERS) first
			cmp.Compare(r.Prefix, l.Prefix), // longer prefix first
			cmp.Compare(l.Who, r.Who),       // alphabetically
		)
	})

	// If the caller is allowed to see actual contents of groups, flag groups that
	// do not exist.
	if groups.Len() > 0 {
		switch yes, err := db.IsMember(ctx, auth.CurrentIdentity(ctx), []string{authdb.AuthServiceAccessGroup}); {
		case yes:
			known, err := db.FilterKnownGroups(ctx, groups.ToSlice())
			if err != nil {
				return nil, err
			}
			knownSet := stringset.NewFromSlice(known...)
			for _, acl := range out.ACLs {
				acl.Missing = acl.Group && !knownSet.Has(acl.Who)
			}
		case err != nil:
			return nil, err
		}
	}

	return out, nil
}
