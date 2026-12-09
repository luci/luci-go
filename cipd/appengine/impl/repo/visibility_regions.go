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

package repo

import (
	"context"
	"maps"
	"slices"
	"strings"

	"go.chromium.org/luci/common/errors"

	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/appengine/impl/perm"
	"go.chromium.org/luci/cipd/appengine/impl/prefix"
)

// visibleRegion is a visible prefix root and its invisible subprefixes (holes).
//
// Used for ListPrefix to see which packages to load.
type visibleRegion struct {
	path          string
	excludedPaths []string
}

// isAncestor reports whether normalized prefix `ancestor` is a strict ancestor
// of normalized prefix `target` (e.g. "" is an ancestor of "a", "a" is an
// ancestor of "a/b").
func isAncestor(ancestor, target string) bool {
	if target == "" {
		// Nothing is ever an ancestor of root.
		return false
	}
	if ancestor == "" {
		// Root is an ancestor of everything.
		return true
	}
	return len(target) > len(ancestor) &&
		target[len(ancestor)] == '/' &&
		strings.HasPrefix(target, ancestor)
}

// visibleRegionStack tracks alternating visible-region and excluded-hole roots
// as [repoImpl.visibleRegions] walks the prefix tree in DFS preorder.
//
// Only visibility transitions are pushed, so frames alternate:
//   - evens: visible regions (yielded when popped)
//   - odds: excluded hole roots (recorded in parent's excludedPaths)
type visibleRegionStack struct {
	frames []visibleRegion
}

func (s *visibleRegionStack) topVisible() bool {
	return len(s.frames)%2 == 1
}

func (s *visibleRegionStack) top() *visibleRegion {
	return &s.frames[len(s.frames)-1]
}

// popUntilAncestor pops frames until the top frame's path is a strict ancestor
// of `target`, yielding each popped visible region.
//
// Pushes popped frames onto `out` (deepest to shallowest).
func (s *visibleRegionStack) popUntilAncestor(out *[]visibleRegion, target string) {
	for len(s.frames) > 0 && !isAncestor(s.frames[len(s.frames)-1].path, target) {
		visible := s.topVisible()
		top := s.top()
		s.frames = s.frames[:len(s.frames)-1]
		if visible {
			*out = append(*out, *top)
		}
	}
}

// push records the visibility at `path` (which must be a strict descendant of
// the current top of the stack, if any).
func (s *visibleRegionStack) push(path string, visible bool) {
	topVisible := s.topVisible()
	// If `path` has the same visibility as the top of the stack, there is
	// nothing to do.
	if visible == topVisible {
		return
	}

	// `path` has opposite visibility from the top of the stack, so we need to
	// push a frame to reverse the visibility of the top.

	if topVisible {
		// If the top *is* visible transition visible -> invisible, and mark `path`
		// as an excluded path in the otherwise visible `top`.
		top := s.top()
		top.excludedPaths = append(top.excludedPaths, path)
	}

	s.frames = append(s.frames, visibleRegion{path: path})
}

// visibleRegions returns visible regions at or under rootPrefix.
//
// Visibility is determined by possession of [perm.ListInstances].
//
// This traverses global prefix config, project configs, as well as legacy
// datastore roles simultaneously.
//
// Each yielded region is disjoint; a region will only be a (transitive) child
// of another parent region IF it was excluded from that parent region.
//
// Example:
//
//	<>       (NOT visible)
//	  a      (visible)
//	    b    (NOT visible)
//	      c  (visible)
//	  d      (visible)
//
// Would yield:
//   - visibleRegion{path: "a/b/c"}
//   - visibleRegion{path: "a", excludedPaths: ["a/b"]}
//   - visibleRegion{path: "d"}
//
// This MAY do a *single* datastore operation (impl.meta.VisitMetadata) if
// legacy ACLs are required. Otherwise this operates entirely on the in-memory
// config trees.
func (impl *repoImpl) visibleRegions(ctx context.Context, rootPrefix string) ([]visibleRegion, error) {
	pcache := impl.newPermissionCache(ctx)

	// This legacyReaderTree/hasReaderTracker setup is weird.
	//
	// We want to postpone walking the legacy ACLs as long as possible -
	// however once we discover we need to do so, we also need our
	// `walkPrefixCfg` below to visit every node in legacyReaderTree where the
	// user starts having read access.
	//
	// We start with a nil tracker and a nil tree, and set `computeLegacyReaderTree`
	// as the HasReader callback for every prefix we visit.
	//
	// As soon as any prefix falls back to checking the legacy permissions,
	// the permission cache will call computeLegacyReaderTree, which will walk
	// *everything* under `rootPrefix`, and build a prefix.Tree[bool] which
	// indicates where (if any) the user starts having read access.
	//
	// This is then saved as legacyReaderTree and tracked in hasReaderTracker,
	// which then causes our walker to start yielding paths in legacyReaderTree,
	// too.
	var legacyReaderTree *prefix.Tree[bool]
	legacyReaderTracker := legacyReaderTree.Track()

	computeLegacyReaderTree := func() (*prefix.Tree[bool], error) {
		// Check to see if *anything* potentially needs legacy fallback.
		//
		// This is much simpler than trying to 'stream' the prefix data from
		// the datastore, and is equivalent to the previous version of this
		// code (one big happy VisitMetadata which covers rootPrefix).
		//
		// Note that we only have to explore metadata 'down' until we hit
		// something with READER. This means that the HasReader tree will be
		// 'bushy', holding only `true` entries which override a higher-up
		// `false` entry. Legacy READER role cannot be revoked by a leaf once
		// granted by a branch higher up the tree.

		hasReaderMap := map[string]bool{}
		// Load all the "has READER role" data into hasReaderMap - prefix.New
		// should know the total number of entries up front.
		// Note: HasRole ignores cfg for Role_READER.
		err := impl.meta.VisitMetadata(ctx, rootPrefix, func(mdPfx string, md []*repopb.PrefixMetadata) (bool, error) {
			has, _, err := perm.HasRole(ctx, nil, md, repopb.Role_READER)
			if err != nil {
				return false, err
			}
			if has {
				hasReaderMap[mdPfx] = true
				return false, nil
			}
			return true, nil
		})
		if err != nil {
			return nil, err
		}

		return prefix.New(false, len(hasReaderMap), maps.All(hasReaderMap), nil), nil
	}
	hasRoleFunc := func(role repopb.Role) (bool, error) {
		if role != repopb.Role_READER {
			return false, errors.Fmt("only know how to check READER, got %q", repopb.Role_name[int32(role)])
		}
		if legacyReaderTree == nil {
			var err error
			if legacyReaderTree, err = computeLegacyReaderTree(); err != nil {
				return false, err
			}
		}
		// NOTE: We must SetTree even after computing and setting hasReaderTree
		// for the first time, because its possible to:
		//
		//   root
		//     fallback DENIED   (tree is calculated first here)
		//       deeper ALLOWED  (tree is tracked and our iterator finds this)
		//     other_fallback  <-(fallback, tree is computed, but untracked)
		//
		// The tree will be computed at `root/fallback` for the first time.
		// Setting it at `root/fallback/deeper` is redundant, but not harmful.
		// However, once we pop up and are at `root/other_fallback` we are in a
		// state where the tree is computed, but is not set on the tracker.
		legacyReaderTracker.SetTree(legacyReaderTree)
		return legacyReaderTracker.Value(), nil
	}

	// Otherwise we have to walk the tree.
	cfgWalker, err := impl.walkPrefixCfg(ctx, rootPrefix, legacyReaderTracker)
	if err != nil {
		return nil, errors.Fmt("failed to walk prefix config: %w", err)
	}

	// stack holds our state as we walk down the CIPD package hierarchy.
	stack := visibleRegionStack{}
	var out []visibleRegion

	// Walk through the global+project config tree (unioned with HasReader),
	// getting paths-with-config-changes and their corresponding snapshot
	// prefixcfg.Entry.
	for cfgPath, cfg := range cfgWalker {
		// If we got e.g. "a/d" after "a/b/c" we need to clear the stack out
		// until the top is an ancestor of "a/d".
		stack.popUntilAncestor(&out, cfgPath)

		grant, _, err := pcache.ForPrefix(cfgPath, cfg).
			SetHasRoleFunc(hasRoleFunc).
			CheckOne(ctx, perm.ListInstances)
		if err != nil {
			return nil, errors.Fmt("failed to check permission at %q: %w", cfgPath, err)
		}
		stack.push(cfgPath, grant.Valid())
	}

	// Pop the rest of the stack.
	out = slices.Grow(out, len(stack.frames))
	stack.popUntilAncestor(&out, "")
	return out, nil
}
