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

import { TrendlineAnnotation } from '@/fleet/components/health/trendline_annotations';

/**
 * ChromeOS Health trendline annotations and algorithm change markers.
 * Add new ChromeOS timeline events here to display vertical event markers and
 * tooltips on historical availability and health trendlines.
 */
export const TRENDLINE_ANNOTATIONS: readonly TrendlineAnnotation[] = [
  {
    // 2026-10-20 20:00 CEST (Europe/Warsaw, UTC+2) -> 18:00 UTC
    timestamp: DateTime.fromISO('2026-10-20T18:00:00Z', { zone: 'utc' }),
    title: 'Algorithm change',
    description:
      'Health calculation updated to include additional device statuses. An increase in health scores is expected as a result.',
  },
];

export const TRENDLINE_EVENTS = TRENDLINE_ANNOTATIONS;
