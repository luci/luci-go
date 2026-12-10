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

package casclient

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bazelbuild/remote-apis-sdks/go/pkg/client"
	"github.com/bazelbuild/remote-apis-sdks/go/pkg/digest"
	"github.com/bazelbuild/remote-apis-sdks/go/pkg/filemetadata"
	remoteexecutionpb "github.com/bazelbuild/remote-apis/build/bazel/remote/execution/v2"

	"go.chromium.org/luci/common/logging"
)

// DownloadOptions tweaks behavior of Download.
type DownloadOptions struct {
	// UnrestrictedSymlinks allows fetching symlinks with arbitrary targets.
	UnrestrictedSymlinks bool
}

// Download materializes a CAS tree at the given directory.
//
// The given `outDir` must already exist and be empty.
//
// This doesn't use any caches. By default it ignores (with logging) symlinks
// that point outside of the CAS tree.
//
// This is primarily intended for downloading results of a task execution onto
// developer's machines.
func Download(ctx context.Context, cl *client.Client, d digest.Digest, outDir string, opts *DownloadOptions) (map[string]*client.TreeOutput, error) {
	// Make sure the destination is empty, otherwise we may accidentally write
	// though some symlink stored there.
	outDir, err := filepath.Abs(outDir)
	if err != nil {
		return nil, err
	}
	switch entries, err := os.ReadDir(outDir); {
	case err != nil:
		return nil, err
	case len(entries) != 0:
		return nil, fmt.Errorf("CAS download destination directory %q is not empty", outDir)
	}

	// Note this is mostly cl.DownloadDirectory reimplementation with symlink
	// sanitization inserted before any actual FS operations. The vanilla RBE CAS
	// client allows unrestricted symlinks, since they are used in RBE Action
	// inputs. We also allow them in `cas download` used on bots, for the same
	// reason.

	var root remoteexecutionpb.Directory
	if _, err := cl.ReadProto(ctx, d, &root); err != nil {
		return nil, fmt.Errorf("digest %v cannot be mapped to a directory proto: %v", d, err)
	}

	children, err := cl.GetDirectoryTree(ctx, d.ToProto())
	if err != nil {
		return nil, err
	}

	outputs, err := cl.FlattenTree(&remoteexecutionpb.Tree{
		Root:     &root,
		Children: children,
	}, "")
	if err != nil {
		return nil, err
	}

	if opts == nil || !opts.UnrestrictedSymlinks {
		trimDangerousSymlinks(ctx, outputs)
	}

	_, err = cl.DownloadOutputs(ctx, outputs, outDir, filemetadata.NewNoopCache())
	return outputs, err
}

// trimDangerousSymlinks drops symlinks in TreeOutput that may resolve to
// targets outside of the CAS tree root, either directly or via symlink chains.
//
// Modifies `out` in-place. Logs entries it threw away.
//
// Note that client.Client.DownloadOutputs already makes sure that fetched
// symlinks aren't used as path components of other outputs (only as leafs),
// and that all output paths are under the root. However, a symlink's target
// itself can still traverse through another symlink in the tree and then use
// ".." to escape the root (e.g. `a/b/s1 -> ../..` and `a/b/s2 -> s1/../out`).
//
// To prevent escaping the root even via arbitrary symlink chains, we require
// every symlink target to be a relative path of the form `(../)*(<normal>/)*`
// (ignoring "." and empty segments), with at most as many leading ".." segments
// as the depth of the symlink's parent directory relative to the root.
//
// Why this is sufficient (by induction on OS path resolution steps starting
// from any real directory under the root with a relative path containing no
// ".."):
//   - All ancestor directories of any symlink in the tree are real directories
//     (symlinks are leaves), so walking up via ".." never hits a symlink.
//   - Whenever resolution follows a symlink at real directory depth D >= 0,
//     its target's K <= D leading ".." segments are processed immediately,
//     moving up to a real directory at depth D - K >= 0 (never leaving the
//     root).
//   - Because no ".." is allowed after any non-".." component, the remaining
//     path queue after those K steps still contains no ".." segments. Thus
//     leading ".." segments from chained symlinks can never accumulate.
func trimDangerousSymlinks(ctx context.Context, out map[string]*client.TreeOutput) {
	// Returns a reason why `t` is a dangerous symlink that must be dropped.
	dangerous := func(t *client.TreeOutput) string {
		// Note RBE-CAS protocol mandates symlink targets to use "/" path separator,
		// with "/..." representing absolute symlinks (how exactly this is supposed
		// to work on Windows is not mentioned). But *client.Client makes no efforts
		// to validate any of that, it just passes the symlink target directly to
		// os.Symlink(...), so we need to help it a bit.
		if t.SymlinkTarget == "" {
			return ""
		}
		if strings.Contains(t.SymlinkTarget, "\\") {
			return fmt.Sprintf("the symlink target %q contains a backslash", t.SymlinkTarget)
		}
		if strings.HasPrefix(t.SymlinkTarget, "/") {
			return fmt.Sprintf("the symlink target %q is absolute", t.SymlinkTarget)
		}
		target := filepath.FromSlash(t.SymlinkTarget)
		if filepath.IsAbs(target) || filepath.VolumeName(target) != "" {
			return fmt.Sprintf("the symlink target %q is absolute", t.SymlinkTarget)
		}

		// Compute the depth of the symlink's parent directory relative to the root.
		// E.g. "a" has depth 0, "a/b" has depth 1, "a/b/c" has depth 2.
		if strings.HasPrefix(t.Path, "/") || strings.HasPrefix(t.Path, "\\") {
			return fmt.Sprintf("the symlink path %q is not under the root directory", t.Path)
		}
		relPath := filepath.Clean(filepath.FromSlash(t.Path))
		if filepath.IsAbs(relPath) || filepath.VolumeName(relPath) != "" ||
			relPath == "." || relPath == ".." || strings.HasPrefix(relPath, ".."+string(filepath.Separator)) {
			return fmt.Sprintf("the symlink path %q is not under the root directory", t.Path)
		}
		dir := filepath.Dir(relPath)
		depth := 0
		if dir != "." {
			depth = strings.Count(dir, string(filepath.Separator)) + 1
		}

		// Forbid ".." after any normal path component to prevent symlink chains
		// from combining ".." segments and escaping the root.
		leadingUp := 0
		seenComponent := false
		for _, seg := range strings.Split(t.SymlinkTarget, "/") {
			switch seg {
			case "", ".":
				// Empty segments and "." stay in the same directory and cannot be symlinks.
			case "..":
				if seenComponent {
					return fmt.Sprintf("the symlink target %q has \"..\" after a path component", t.SymlinkTarget)
				}
				leadingUp++
			default:
				seenComponent = true
			}
		}
		if leadingUp > depth {
			return fmt.Sprintf("the symlink target %q is not under the root directory", t.SymlinkTarget)
		}
		return ""
	}

	for k, v := range out {
		if reason := dangerous(v); reason != "" {
			logging.Warningf(ctx, "RBE-CAS: Ignoring symlink %q: %s", k, reason)
			delete(out, k)
		}
	}
}
