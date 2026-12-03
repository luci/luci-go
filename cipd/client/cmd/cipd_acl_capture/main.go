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
	"bytes"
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
	luciflag "go.chromium.org/luci/common/flag"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/logging/gologger"
	"go.chromium.org/luci/common/system/signals"
	"go.chromium.org/luci/hardcoded/chromeinfra"

	"go.chromium.org/luci/cipd/common"
)

type options struct {
	outPath      string
	cloudProject string
	exclude      []string
	authFlags    authcli.Flags
}

// captureRoot is a normalized package prefix root to capture, along with any
// direct strict descendant prefixes to exclude from that root's traversal.
type captureRoot struct {
	prefix   string
	excludes []string
}

// isExcluded reports whether `pfx` is equal to or a descendant of any excluded
// prefix under `r`.
func (r captureRoot) isExcluded(pfx string) bool {
	if len(r.excludes) == 0 {
		return false
	}
	idx, found := slices.BinarySearchFunc(r.excludes, pfx, comparePrefixes)
	if found {
		return true
	}
	return idx > 0 && isAncestor(r.excludes[idx-1], pfx)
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

func normalizePrefixes(raw []string) ([]string, error) {
	norm := make([]string, 0, len(raw))
	for _, r := range raw {
		p, err := common.ValidatePackagePrefix(r)
		if err != nil {
			return nil, errors.Fmt("bad prefix %q: %w", r, err)
		}
		norm = append(norm, p)
	}
	slices.SortFunc(norm, comparePrefixes)
	return slices.Compact(norm), nil
}

// resolveCaptureRoots validates, normalizes, and simplifies included and
// excluded prefixes into a sorted slice of capture roots.
//
// If `rawIncludes` is empty, it defaults to the repository root ("").
// Longest-prefix (most specific) semantics apply: an included prefix under an
// excluded prefix re-includes that subtree, while redundant nested includes or
// excludes are dropped. Passing the exact same prefix as both included and
// excluded returns an error.
func resolveCaptureRoots(rawIncludes, rawExcludes []string) ([]captureRoot, error) {
	var includes []string
	if len(rawIncludes) > 0 {
		var err error
		if includes, err = normalizePrefixes(rawIncludes); err != nil {
			return nil, err
		}
	} else {
		includes = []string{""}
	}

	excludes, err := normalizePrefixes(rawExcludes)
	if err != nil {
		return nil, errors.Fmt("exclude: %w", err)
	}

	type rule struct {
		prefix  string
		include bool
	}
	rules := make([]rule, 0, len(includes)+len(excludes))
	for _, p := range includes {
		rules = append(rules, rule{prefix: p, include: true})
	}
	for _, p := range excludes {
		rules = append(rules, rule{prefix: p, include: false})
	}
	slices.SortFunc(rules, func(a, b rule) int {
		return comparePrefixes(a.prefix, b.prefix)
	})
	for i := 1; i < len(rules); i++ {
		if rules[i].prefix == rules[i-1].prefix {
			return nil, errors.Fmt("prefix %q cannot be both included and excluded", rules[i].prefix)
		}
	}

	type stackEntry struct {
		prefix  string
		include bool
		rootIdx int
	}
	var roots []captureRoot
	var stack []stackEntry
	for _, r := range rules {
		for len(stack) > 0 && !isAncestor(stack[len(stack)-1].prefix, r.prefix) {
			stack = stack[:len(stack)-1]
		}
		parentIncluded := len(stack) > 0 && stack[len(stack)-1].include
		if r.include == parentIncluded {
			continue
		}
		if r.include {
			roots = append(roots, captureRoot{prefix: r.prefix})
			stack = append(stack, stackEntry{
				prefix:  r.prefix,
				include: true,
				rootIdx: len(roots) - 1,
			})
		} else {
			parent := &roots[stack[len(stack)-1].rootIdx]
			parent.excludes = append(parent.excludes, r.prefix)
			stack = append(stack, stackEntry{
				prefix:  r.prefix,
				include: false,
			})
		}
	}
	return roots, nil
}

func capture(ctx context.Context, out io.Writer, roots []captureRoot) error {
	rawACLs, err := fetchACLs(ctx, roots)
	if err != nil {
		return err
	}

	logging.Infof(ctx, "Collected ACLs for %d prefix(es)...", len(rawACLs))
	return generateConfig(out, roots, computeACLs(rawACLs))
}

func run(ctx context.Context, opts options, roots []captureRoot) error {
	logging.Infof(ctx, "Connecting to Cloud Datastore project %q...", opts.cloudProject)
	ctx, closeDS, err := initDatastore(ctx, opts)
	if err != nil {
		return err
	}
	defer closeDS()

	var buf bytes.Buffer
	if err := capture(ctx, &buf, roots); err != nil {
		return err
	}

	logging.Infof(ctx, "Writing %s...", opts.outPath)
	if opts.outPath == "-" {
		if _, err := os.Stdout.Write(buf.Bytes()); err != nil {
			return errors.Fmt("writing stdout: %w", err)
		}
	} else {
		if err := os.WriteFile(opts.outPath, buf.Bytes(), 0o666); err != nil {
			return errors.Fmt("writing outfile %q: %w", opts.outPath, err)
		}
	}

	logging.Infof(ctx, "Done.")
	return nil
}

func main() {
	var opts options
	flag.StringVar(&opts.outPath, "out", "cipd.star", "Output path for generated Starlark file, or '-' for stdout.")
	flag.StringVar(&opts.cloudProject, "cloud-project", "chrome-infra-packages", "Cloud Datastore project ID.")
	flag.Var(luciflag.StringSlice(&opts.exclude), "exclude", "Package prefix to exclude from capture (repeatable).")
	defaultAuthOpts := chromeinfra.DefaultAuthOptions()
	defaultAuthOpts.Scopes = scopes.CloudScopeSet()
	opts.authFlags.Register(flag.CommandLine, defaultAuthOpts)

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: cipd_acl_capture [flags] [<prefix> ...]\n\nFlags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	roots, err := resolveCaptureRoots(flag.Args(), opts.exclude)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s\n", err)
		flag.Usage()
		os.Exit(2)
	}

	ctx := gologger.StdConfig.Use(context.Background())
	ctx, cancel := context.WithCancel(ctx)
	signals.HandleInterrupt(cancel)

	if err := run(ctx, opts, roots); err != nil {
		fmt.Fprintf(os.Stderr, "cipd_acl_capture: %s\n", err)
		os.Exit(1)
	}
}
