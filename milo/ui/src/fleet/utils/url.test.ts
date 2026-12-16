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

import { isSafeLinkUrl } from './url';

describe('isSafeLinkUrl', () => {
  it('accepts http and https URLs', () => {
    expect(isSafeLinkUrl('https://b.corp.google.com/issues/new')).toBe(true);
    expect(isSafeLinkUrl('http://localhost:8080/ui/fleet')).toBe(true);
  });

  it('accepts relative paths starting with a single slash', () => {
    expect(isSafeLinkUrl('/ui/fleet/labs/p/chromeos/repairs')).toBe(true);
  });

  it('rejects empty strings and whitespace', () => {
    expect(isSafeLinkUrl('')).toBe(false);
    expect(isSafeLinkUrl('https://example.com/foo bar')).toBe(false);
  });

  it('rejects protocol-relative and backslash URLs', () => {
    expect(isSafeLinkUrl('//evil.example.com')).toBe(false);
    expect(isSafeLinkUrl('/\\evil.example.com')).toBe(false);
    expect(isSafeLinkUrl('https://example.com\\evil')).toBe(false);
  });

  it('rejects unsafe schemes', () => {
    expect(isSafeLinkUrl('javascript:alert(1)')).toBe(false);
    expect(isSafeLinkUrl('data:text/html,<script>alert(1)</script>')).toBe(
      false,
    );
  });
});
