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

import {
  isValidDashboardStateId,
  toResourcePath,
} from '@/crystal_ball/utils/resource_name';

describe('isValidDashboardStateId', () => {
  it.each([
    'abcd',
    'a9fb7282b7934123',
    'release-health-7f3a',
    'a'.repeat(63),
    `a${'-'.repeat(61)}b`,
  ])('accepts %s', (id) => {
    expect(isValidDashboardStateId(id)).toBe(true);
  });

  it.each([
    ['empty', ''],
    ['too short', 'abc'],
    ['too long', 'a'.repeat(64)],
    ['leading digit', '9abc'],
    ['leading hyphen', '-abc'],
    ['trailing hyphen', 'abc-'],
    ['uppercase', 'Abcd'],
    ['trailing whitespace', 'abcd '],
    ['query string', 'abcd?fields=name'],
    ['fragment', 'abcd#x'],
    ['path separator', 'abcd/dataSpecs/x'],
    ['dot segment', '..'],
    ['custom method', 'abcd:undelete'],
  ])('rejects an ID with a %s', (_, id) => {
    expect(isValidDashboardStateId(id)).toBe(false);
  });
});

describe('toResourcePath', () => {
  it('leaves well-formed resource names unchanged', () => {
    expect(toResourcePath('dashboardStates/abcd/dataSpecs/-')).toBe(
      'dashboardStates/abcd/dataSpecs/-',
    );
  });

  it('encodes URL delimiters inside a segment', () => {
    expect(toResourcePath('dashboardStates/abcd?fields=name#x')).toBe(
      'dashboardStates/abcd%3Ffields%3Dname%23x',
    );
  });
});
