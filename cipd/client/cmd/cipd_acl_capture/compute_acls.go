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

import "iter"

// computeACLs walks `rawACLs` (disjoint roots and their descendants, sorted by
// [comparePrefixes]), trimming bindings already granted by an ancestor and
// yielding the minimal set of prefix ACLs needed for realms.
//
// This function mutates elements of `rawACLs` in place.
func computeACLs(rawACLs []*prefixACLs) iter.Seq[*prefixACLs] {
	return func(yield func(*prefixACLs) bool) {
		var stack []*prefixACLs
		for _, acl := range rawACLs {
			// Pop that stack until the top is an ancestor of acl.prefix.
			for len(stack) > 0 && !isAncestor(stack[len(stack)-1].prefix, acl.prefix) {
				stack = stack[:len(stack)-1]
			}

			isRoot := len(stack) == 0
			// Remove all ancestors' bindings from `acl`, since they will be implied
			// via realm extensions.
			for _, anc := range stack {
				acl.trimAncestorACLs(anc)
			}

			if isRoot || !acl.empty() {
				// Push and yield. We always push the root, and we only need to push
				// `acl` if it wasn't fully trimmed away in our loop above.
				stack = append(stack, acl)
				if !yield(acl) {
					return
				}
			}
		}
	}
}
