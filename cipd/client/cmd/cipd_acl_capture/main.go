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

// Command cipd_acl_capture snapshots legacy CIPD ACLs for one or more prefixes
// and writes a `cipd.star` file using `luci.cipd_prefix`.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"go.chromium.org/luci/auth/client/authcli"
	"go.chromium.org/luci/auth/scopes"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/logging/gologger"
	"go.chromium.org/luci/common/system/signals"
	"go.chromium.org/luci/hardcoded/chromeinfra"

	"go.chromium.org/luci/cipd/common"
)

type options struct {
	outPath      string
	cloudProject string
	authFlags    authcli.Flags
}

func splitPrefix(p string) []string {
	if p == "" {
		return nil
	}
	return strings.Split(p, "/")
}

func comparePrefixes(a, b string) int {
	return slices.Compare(splitPrefix(a), splitPrefix(b))
}

func isAncestor(anc, desc string) bool {
	if anc == desc {
		return false
	}
	if anc == "" {
		return true
	}
	return strings.HasPrefix(desc, anc+"/")
}

func run(ctx context.Context, opts options, roots []string) error {
	logging.Infof(ctx, "Connecting to Cloud Datastore project %q...", opts.cloudProject)
	ctx, closeDS, err := initDatastore(ctx, opts)
	if err != nil {
		return err
	}
	defer closeDS()

	rawACLs, err := fetchACLs(ctx, roots)
	if err != nil {
		return err
	}

	logging.Infof(ctx, "Collected ACLs for %d prefix(es); writing %s...", len(rawACLs), opts.outPath)

	var out io.Writer
	if opts.outPath == "-" {
		out = os.Stdout
	} else {
		of, err := os.Create(opts.outPath)
		if err != nil {
			return errors.Fmt("opening outfile %q: %w", opts.outPath, err)
		}
		defer of.Close()
		out = of
	}

	if err := generateConfig(out, roots, computeACLs(rawACLs)); err != nil {
		return err
	}
	logging.Infof(ctx, "Done.")
	return nil
}

func main() {
	var opts options
	flag.StringVar(&opts.outPath, "out", "cipd.star", "Output path for generated Starlark file, or '-' for stdout.")
	flag.StringVar(&opts.cloudProject, "cloud-project", "chrome-infra-packages", "Cloud Datastore project ID.")
	defaultAuthOpts := chromeinfra.DefaultAuthOptions()
	defaultAuthOpts.Scopes = scopes.CloudScopeSet()
	opts.authFlags.Register(flag.CommandLine, defaultAuthOpts)

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: cipd_acl_capture [flags] <prefix> [<prefix> ...]\n\nFlags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	// Validate prefixes.
	prefixes := flag.Args()
	roots := make([]string, 0, len(prefixes))
	if len(prefixes) > 0 {
		norm := make([]string, 0, len(prefixes))
		for _, raw := range prefixes {
			p, err := common.ValidatePackagePrefix(raw)
			if err != nil {
				fmt.Fprintf(os.Stderr, "bad prefix %q: %s\n", raw, err)
				flag.Usage()
				os.Exit(2)
			}
			norm = append(norm, p)
		}
		slices.SortFunc(norm, comparePrefixes)
		prefixes = slices.Compact(norm)

		// Remove any redundant prefixes (e.g. a/b/c is implied by a).
		for _, p := range prefixes {
			if len(roots) == 0 || !isAncestor(roots[len(roots)-1], p) {
				roots = append(roots, p)
			}
		}
	} else {
		roots = []string{""}
	}

	ctx := gologger.StdConfig.Use(context.Background())
	ctx, cancel := context.WithCancel(ctx)
	signals.HandleInterrupt(cancel)

	if err := run(ctx, opts, roots); err != nil {
		fmt.Fprintf(os.Stderr, "cipd_acl_capture: %s\n", err)
		os.Exit(1)
	}
}
