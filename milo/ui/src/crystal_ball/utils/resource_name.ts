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

/**
 * The grammar of a dashboard state ID, as enforced by the CrystalBall API
 * (see `dashboard_state_id` in `CreateDashboardStateRequest`): RFC-1034, 4-63
 * characters, starting with a lowercase letter, followed by lowercase letters,
 * digits or hyphens, and not ending with a hyphen.
 */
const DASHBOARD_STATE_ID_PATTERN = /^[a-z][a-z0-9-]{2,61}[a-z0-9]$/;

/**
 * Returns whether `id` is a well-formed dashboard state ID.
 *
 * Use it on untrusted input, such as the `:dashboardId` route parameter,
 * before building a resource name from it. React Router percent-decodes route
 * parameters, so without this check a link could smuggle `?`, `#` or `/` into
 * the API request path.
 * @param id The candidate dashboard state ID.
 * @returns True if `id` matches the dashboard state ID grammar.
 */
export function isValidDashboardStateId(id: string): boolean {
  return DASHBOARD_STATE_ID_PATTERN.test(id);
}

/**
 * Converts a slash-separated resource name (e.g.
 * `dashboardStates/foo/dataSpecs/bar`) into a URL path, percent-encoding each
 * segment so that a segment can never add query parameters, a fragment or
 * extra path segments to the request.
 * @param name The resource name.
 * @returns The URL path for the resource name.
 */
export function toResourcePath(name: string): string {
  return name.split('/').map(encodeURIComponent).join('/');
}
