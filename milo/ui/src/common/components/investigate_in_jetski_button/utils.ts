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

export const JETSKI_BASE_URL = 'https://jetski.corp.google.com/';

/**
 * Strips `#hash` fragments and optionally restricts query parameters to an
 * explicit allowlist so arbitrary external URL fragments/params are not
 * forwarded into the Jetski prompt.
 */
export function canonicalizeTargetUrl(
  rawUrl: string,
  allowedQueryParams?: readonly string[],
): string {
  try {
    const url = new URL(rawUrl, window.location.origin);
    url.hash = '';
    if (allowedQueryParams !== undefined) {
      const allowed = new Set(allowedQueryParams);
      const filtered = new URLSearchParams();
      for (const [key, value] of url.searchParams.entries()) {
        if (allowed.has(key)) {
          filtered.append(key, value);
        }
      }
      url.search = filtered.toString();
    }
    return url.toString();
  } catch {
    return rawUrl;
  }
}

export function constructJetskiInvestigateUrl(
  targetUrl: string,
  promptPrefix = 'Investigate this LUCI URL',
  allowedQueryParams?: readonly string[],
): string {
  const canonicalUrl = canonicalizeTargetUrl(targetUrl, allowedQueryParams);
  const prompt = `${promptPrefix}: ${canonicalUrl}`;
  return `${JETSKI_BASE_URL}?q=${encodeURIComponent(prompt)}`;
}
