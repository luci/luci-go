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
	"cmp"
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"

	"github.com/maruel/subcommands"

	"go.chromium.org/luci/common/cli"

	"go.chromium.org/luci/cipd/client/cipd"
)

const (
	permDiagnoseACL     = "cipd.packages.diagnoseACL"
	permReadLegacyRoles = "cipd.packages.readLegacyRoles"
)

////////////////////////////////////////////////////////////////////////////////
// 'acl-list' subcommand.

func cmdListACL(params Parameters) *subcommands.Command {
	return &subcommands.Command{
		Advanced:  true,
		UsageLine: "acl-list <package subpath>",
		ShortDesc: "lists permissions and ACLs for a package prefix",
		LongDesc:  "Lists the caller's permissions, realm/project ownership, and (when permitted) legacy ACLs for a package prefix.",
		CommandRun: func() subcommands.CommandRun {
			c := &listACLRun{}
			c.registerBaseFlags()
			c.clientOptions.registerFlags(&c.Flags, params, withoutRootDir, withoutMaxThreads)
			return c
		},
	}
}

type listACLRun struct {
	cipdSubcommand
	clientOptions
}

type aclListResult struct {
	Permissions *cipd.PrefixPermissions      `json:"permissions,omitempty"`
	LegacyACLs  map[string][]cipd.PackageACL `json:"legacy_acls,omitempty"`
}

func (c *listACLRun) Run(a subcommands.Application, args []string, env subcommands.Env) int {
	if !c.checkArgs(args, 1, 1) {
		return 1
	}
	pkg, err := expandTemplate(args[0])
	if err != nil {
		return c.done(nil, err)
	}

	ctx := cli.GetContext(a, c, env)
	return c.done(listACL(ctx, pkg, c.clientOptions))
}

func listACL(ctx context.Context, packagePath string, clientOpts clientOptions) (*aclListResult, error) {
	client, err := clientOpts.makeCIPDClient(ctx, "", nil)
	if err != nil {
		return nil, err
	}
	defer client.Close(ctx)

	return listACLWithClient(ctx, client, packagePath, os.Stdout)
}

func listACLWithClient(ctx context.Context, client cipd.Client, packagePath string, out io.Writer) (*aclListResult, error) {
	perms, err := client.FetchPermissions(ctx, packagePath)
	if err != nil {
		return nil, err
	}

	res := &aclListResult{Permissions: perms}
	if perms.Has(permDiagnoseACL) {
		fmt.Fprintf(out, "Access control:\n")
		fmt.Fprintf(out, "  Owning LUCI project: %s\n", cmp.Or(perms.OwningLUCIProject, "none"))
		fmt.Fprintf(out, "  Realm:               %s\n", cmp.Or(perms.Realm, "none"))
		legacyStatus := "enabled"
		switch {
		case perms.LegacyACLsDisabled:
			legacyStatus = "disabled"
		case perms.LegacyACLWritesDisabled:
			legacyStatus = "enabled (read-only)"
		}
		fmt.Fprintf(out, "  Legacy ACLs:         %s\n", legacyStatus)
		fmt.Fprintf(out, "\n")
	}

	granted := slices.Sorted(maps.Keys(perms.Grants))

	fmt.Fprintf(out, "Your permissions:\n")
	if len(granted) == 0 {
		fmt.Fprintf(out, "  none\n")
	} else {
		maxLen := 0
		for _, name := range granted {
			maxLen = max(maxLen, len(name))
		}
		for _, name := range granted {
			if origin := formatGrantOrigin(perms.Grants[name]); origin != "" {
				fmt.Fprintf(out, "  %-*s  %s\n", maxLen, name, origin)
			} else {
				fmt.Fprintf(out, "  %s\n", name)
			}
		}
	}

	if perms.Has(permReadLegacyRoles) {
		byRole, err := fetchLegacyACLsByRole(ctx, client, packagePath)
		if err != nil {
			return nil, err
		}
		res.LegacyACLs = byRole
		switch {
		case perms.LegacyACLsDisabled:
			fmt.Fprintf(out, "\nLegacy ACLs (disabled):\n")
		case perms.LegacyACLWritesDisabled:
			fmt.Fprintf(out, "\nLegacy ACLs (read-only):\n")
		default:
			fmt.Fprintf(out, "\nLegacy ACLs:\n")
		}
		printLegacyACLs(out, byRole)
	}

	return res, nil
}

func fetchLegacyACLsByRole(ctx context.Context, client cipd.Client, packagePath string) (map[string][]cipd.PackageACL, error) {
	acls, err := client.FetchACL(ctx, packagePath)
	if err != nil {
		return nil, err
	}
	// Split by role, drop empty ACLs.
	byRole := map[string][]cipd.PackageACL{}
	for _, a := range acls {
		if len(a.Principals) != 0 {
			byRole[a.Role] = append(byRole[a.Role], a)
		}
	}
	return byRole, nil
}

func printLegacyACLs(out io.Writer, byRole map[string][]cipd.PackageACL) {
	listRoleACL := func(title string, acls []cipd.PackageACL) {
		fmt.Fprintf(out, "  %s:\n", title)
		if len(acls) == 0 {
			fmt.Fprintf(out, "    none\n")
			return
		}
		for _, a := range acls {
			fmt.Fprintf(out, "    via %q:\n", a.PackagePath)
			for _, u := range a.Principals {
				fmt.Fprintf(out, "      %s\n", u)
			}
		}
	}

	listRoleACL("Owners", byRole["OWNER"])
	listRoleACL("Writers", byRole["WRITER"])
	listRoleACL("Readers", byRole["READER"])
}

func formatGrantOrigin(g cipd.PermissionGrant) string {
	switch {
	case g.GlobalGroup != "":
		return fmt.Sprintf("via global group %q", g.GlobalGroup)
	case g.Realm != "":
		return fmt.Sprintf("via realm %q", g.Realm)
	case g.LegacyRole:
		return "via legacy role"
	default:
		return ""
	}
}
