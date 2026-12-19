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

import { escapeRegExp } from '@/crystal_ball/utils';

/**
 * Quotes a value for an AIP-160 filter string literal.
 */
function quoteFilterValue(value: string): string {
  return `"${value.replace(/[\\"]/g, '\\$&')}"`;
}

/**
 * Builds a ListDashboardStates filter for display names containing `text`.
 *
 * The server matches `:` values as case-insensitive RE2 regular expressions
 * with `*` as a wildcard, so regex metacharacters in `text` are escaped and a
 * literal `*` is written as `\x2a`.
 */
export function displayNameContainsFilter(text: string): string {
  const pattern = escapeRegExp(text).replace(/\\\*/g, '\\x2a');
  return `display_name : ${quoteFilterValue(`*${pattern}*`)}`;
}
