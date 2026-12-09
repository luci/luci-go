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
		trimDangerousSymlinks(ctx, outDir, outputs)
	}

	_, err = cl.DownloadOutputs(ctx, outputs, outDir, filemetadata.NewNoopCache())
	return outputs, err
}

// trimDangerousSymlinks drops symlinks in TreeOutput that point to targets
// outside of the CAS tree root.
//
// Modifies `out` in-place. Logs entries it threw away.
//
// Note that client.Client.DownloadOutputs already makes sure that fetched
// symlinks aren't used as path components (only as leafs), so we can safely
// use `Join(SymlinkPath, SymlinkTarget)` to get the destination without
// worrying about relative symlink chains. Likewise it verifies that all files
// (symlink or not) are under the root to begin with.
func trimDangerousSymlinks(ctx context.Context, root string, out map[string]*client.TreeOutput) {
	// True if `p` is under `root` or is `root` itself.
	isUnderRoot := func(p string) bool {
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return false
		}
		if rel == ".." {
			return false
		}
		if strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return false
		}
		return true
	}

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
		if strings.HasPrefix(t.SymlinkTarget, "/") || strings.HasPrefix(t.SymlinkTarget, "\\") {
			return fmt.Sprintf("the symlink target %q is absolute", t.SymlinkTarget)
		}
		target := filepath.FromSlash(t.SymlinkTarget)
		if filepath.IsAbs(target) || filepath.VolumeName(target) != "" {
			return fmt.Sprintf("the symlink target %q is absolute", t.SymlinkTarget)
		}
		path := filepath.Join(root, filepath.FromSlash(t.Path))
		if !isUnderRoot(filepath.Join(filepath.Dir(path), target)) {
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
