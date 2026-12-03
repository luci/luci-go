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

package main

import (
	"context"
	"slices"
	"time"

	"golang.org/x/sync/errgroup"

	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"

	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/appengine/impl/metadata"
)

// fetchACLs reads all legacy ACLs directly from Datastore under `roots`.
//
// Returns a slice sorted by [comparePrefixes] containing each root (with all
// ancestor ACLs folded in) and every non-excluded descendant prefix under
// `roots` that has metadata attached.
func fetchACLs(ctx context.Context, roots []captureRoot) ([]*prefixACLs, error) {
	storage := metadata.GetStorage()
	perRoot := make([][]*prefixACLs, len(roots))

	eg, egCtx := errgroup.WithContext(ctx)
	eg.SetLimit(8)
	for i, root := range roots {
		eg.Go(func() error {
			start := time.Now()
			ctx := logging.SetField(egCtx, "root", root.prefix)
			logging.Infof(ctx, "Fetching legacy ACLs...")
			var out []*prefixACLs
			err := storage.VisitMetadata(ctx, root.prefix, func(pfx string, mds []*repopb.PrefixMetadata) (bool, error) {
				if root.isExcluded(pfx) {
					return false, nil
				}
				ctx := logging.SetField(ctx, "pfx", pfx)
				acls := newPrefixACLs(pfx)
				if pfx == root.prefix {
					// Fold root and all ancestor ACLs above it into `root`.
					for _, md := range mds {
						acls.addMetadata(ctx, md)
					}
				} else {
					acls.addMetadata(ctx, mds[len(mds)-1])
				}
				out = append(out, acls)
				return true, nil
			})
			if err != nil {
				return errors.Fmt("visiting metadata for %q: %w", root.prefix, err)
			}
			perRoot[i] = out
			logging.Infof(ctx, "Fetched %d prefix(es) under %q in %s", len(out), root.prefix, time.Since(start).Round(time.Millisecond))
			return nil
		})
	}
	if err := eg.Wait(); err != nil {
		return nil, err
	}

	ret := slices.Concat(perRoot...)
	slices.SortFunc(ret, func(a, b *prefixACLs) int {
		return comparePrefixes(a.prefix, b.prefix)
	})
	return ret, nil
}
