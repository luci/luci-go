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
 * Returns true if rawUrl is a relative path starting with a single "/"
 * or an absolute http(s) URL. Rejects unsafe schemes (e.g. javascript:, data:)
 * and protocol-relative URLs ("//...").
 */
export function isSafeLinkUrl(rawUrl: string): boolean {
  if (!rawUrl || /[\s\\]/.test(rawUrl)) {
    return false;
  }
  if (rawUrl.startsWith('/') && !rawUrl.startsWith('//')) {
    return true;
  }
  try {
    const parsed = new URL(rawUrl);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:';
  } catch {
    return false;
  }
}
