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

import { DateTime } from 'luxon';

import { getAnnotationTimestampMs } from '@/fleet/components/health/trendline_annotations';

import { TRENDLINE_ANNOTATIONS } from './chromeos_trendline_annotations';

describe('chromeos_trendline_annotations', () => {
  it('contains valid default annotations with non-empty fields and valid DateTime timestamps', () => {
    expect(TRENDLINE_ANNOTATIONS.length).toBeGreaterThan(0);
    for (const annotation of TRENDLINE_ANNOTATIONS) {
      expect(annotation.title).toBeTruthy();
      expect(annotation.description).toBeTruthy();
      expect(annotation.timestamp).toBeInstanceOf(DateTime);
      expect(annotation.timestamp.isValid).toBe(true);
      const ts = getAnnotationTimestampMs(annotation);
      expect(ts).toBeDefined();
      expect(Number.isFinite(ts)).toBe(true);
    }
  });

  it('includes the 2026-10-20 algorithm change annotation', () => {
    const change = TRENDLINE_ANNOTATIONS.find(
      (a) => a.title === 'Algorithm change',
    );
    expect(change).toBeDefined();
    expect(change?.description).toContain('additional device statuses');
    expect(change?.timestamp.toISO()).toContain('2026-10-20T18:00:00');
  });
});
