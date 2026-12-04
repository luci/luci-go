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
  buildAndroidRepairViewSearch,
  parseAndroidRepairView,
} from './repair_view';

describe('repair_view', () => {
  it('parses valid views and defaults to metrics when missing or unrecognized', () => {
    expect(parseAndroidRepairView('metrics')).toBe('metrics');
    expect(parseAndroidRepairView('queue')).toBe('queue');
    expect(parseAndroidRepairView(null)).toBe('metrics');
    expect(parseAndroidRepairView('unknown')).toBe('metrics');
  });

  it('preserves site query param while stripping metrics-only params on view switch', () => {
    expect(
      buildAndroidRepairViewSearch(
        new URLSearchParams(
          'site=US-SJC-MDPT9&filters=lab_name%3D%22lab1%22&cursor=page2&order_by=priority+asc&c=lab_name',
        ),
        'metrics',
      ),
    ).toBe('?site=US-SJC-MDPT9&view=metrics');

    expect(
      buildAndroidRepairViewSearch(
        new URLSearchParams('site=  SITE-ALPHA  &view=metrics'),
        'queue',
      ),
    ).toBe('?site=SITE-ALPHA&view=queue');

    expect(
      buildAndroidRepairViewSearch(
        new URLSearchParams('filters=lab_name%3D%22lab1%22&cursor=page2'),
        'queue',
      ),
    ).toBe('?view=queue');

    expect(
      buildAndroidRepairViewSearch(new URLSearchParams('site=   '), 'metrics'),
    ).toBe('?view=metrics');
  });
});
