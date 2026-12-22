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

import { useMemo } from 'react';

import { calculate24hDelta } from '@/fleet/components/health/ranking_utils';
import {
  TrendlineGrouping,
  TrendlineMetricType,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import {
  buildChromeOsBreakdownViewModel,
  computeBreakdownStats,
  convertProtoCountsToBreakdown,
  EMPTY_CHROMEOS_BREAKDOWN,
} from './state_breakdown';
import {
  getHourAlignedTimeWindow,
  RECENT_HOURS_WINDOW,
} from './time_window_utils';
import { useFleetAvailabilityTrends } from './use_fleet_availability_trends';

export const useChromeOsHealthSnapshot = ({
  filter,
  title,
  hoursWindow = RECENT_HOURS_WINDOW,
}: {
  readonly filter?: string;
  readonly title: string;
  readonly hoursWindow?: number;
}) => {
  const queryRequest = useMemo(() => {
    const { startTime, endTime } = getHourAlignedTimeWindow(hoursWindow);
    return {
      grouping: TrendlineGrouping.GROUP_BY_OVERALL,
      startTime,
      endTime,
      filter: filter ?? '',
    };
  }, [filter, hoursWindow]);

  const { data, isLoading, isError } = useFleetAvailabilityTrends(queryRequest);

  const points = useMemo(() => data?.series?.[0]?.points ?? [], [data?.series]);

  const activePoint = useMemo(
    () =>
      points.length > 0
        ? points.reduce((freshest, point) =>
            (point.timestamp ?? '') > (freshest.timestamp ?? '')
              ? point
              : freshest,
          )
        : undefined,
    [points],
  );

  const delta = useMemo(
    () => (points.length > 0 ? calculate24hDelta(points) : undefined),
    [points],
  );

  const pct = useMemo(() => {
    if (!activePoint || Number.isNaN(activePoint.value)) return undefined;
    return activePoint.value * 100;
  }, [activePoint]);

  const breakdown = useMemo(
    () =>
      convertProtoCountsToBreakdown(activePoint?.stateCounts) ??
      EMPTY_CHROMEOS_BREAKDOWN,
    [activePoint?.stateCounts],
  );

  const stats = useMemo(() => computeBreakdownStats(breakdown), [breakdown]);

  const isAvailability = data?.metricType === TrendlineMetricType.AVAILABILITY;

  const breakdownViewModel = useMemo(
    () =>
      buildChromeOsBreakdownViewModel({
        title,
        breakdown,
        availabilityPct: isAvailability ? pct : undefined,
        healthPct: !isAvailability ? pct : undefined,
        baseFilter: filter,
      }),
    [title, breakdown, isAvailability, pct, filter],
  );

  return {
    pct,
    delta,
    stats,
    isAvailability,
    breakdownViewModel,
    isLoading,
    isError,
  };
};
