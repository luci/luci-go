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

import { ToggleButton, ToggleButtonGroup } from '@mui/material';
import { useMemo, useState } from 'react';

import { HealthChip } from '@/fleet/components/health/health_chip';
import { HealthTrendsCardShell } from '@/fleet/components/health/health_trends_card_shell';
import { MultiSeriesTrendsChart } from '@/fleet/components/health/multi_series_trends_chart';
import { TrendlineAnnotation } from '@/fleet/components/health/trendline_annotations';
import {
  DEFAULT_VISIBLE_SERIES_MODEL,
  DEFAULT_VISIBLE_SERIES_POOL,
  sortModelSeries,
  sortPoolSeries,
} from '@/fleet/components/health/trends_chart_data';
import { compactToggleGroupSx } from '@/fleet/theme/recipes';
import {
  TrendlineGrouping,
  TrendlineMetricType,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { BaselineChip } from './baseline_chip';
import { TRENDLINE_ANNOTATIONS } from './chromeos_trendline_annotations';
import { useFleetAvailabilityTrends } from './use_fleet_availability_trends';

export interface HistoricalAvailabilityTrendsChartProps {
  filter?: string;
  annotations?: readonly TrendlineAnnotation[];
}

export const HistoricalAvailabilityTrendsChart = ({
  filter = '',
  annotations = TRENDLINE_ANNOTATIONS,
}: HistoricalAvailabilityTrendsChartProps) => {
  const [viewBy, setViewBy] = useState<TrendlineGrouping>(
    TrendlineGrouping.GROUP_BY_OVERALL,
  );

  const queryRequest = useMemo(
    () => ({
      grouping: viewBy,
      startTime: undefined,
      endTime: undefined,
      filter,
    }),
    [viewBy, filter],
  );

  const { data, isLoading, isError, error } =
    useFleetAvailabilityTrends(queryRequest);

  const seriesList = useMemo(() => {
    const series = data?.series ?? [];
    if (viewBy === TrendlineGrouping.GROUP_BY_POOL) {
      return sortPoolSeries(series);
    }
    if (viewBy === TrendlineGrouping.GROUP_BY_MODEL) {
      return sortModelSeries(series);
    }
    return series;
  }, [data?.series, viewBy]);

  const currentQueryKey = `${viewBy}::${filter}`;
  const defaultVisibleCount =
    viewBy === TrendlineGrouping.GROUP_BY_POOL
      ? DEFAULT_VISIBLE_SERIES_POOL
      : DEFAULT_VISIBLE_SERIES_MODEL;

  const isAvailability = data?.metricType === TrendlineMetricType.AVAILABILITY;
  const metricLabel = isAvailability ? 'Availability' : 'Health';

  const subtitle = useMemo(() => {
    switch (viewBy) {
      case TrendlineGrouping.GROUP_BY_MODEL:
        return isAvailability
          ? 'Historical availability trendlines across models.'
          : 'Historical health percentage trendlines across models.';
      case TrendlineGrouping.GROUP_BY_POOL:
        return 'Historical health percentage trendlines across pools.';
      case TrendlineGrouping.GROUP_BY_OVERALL:
      default:
        return isAvailability
          ? 'Overall fleet availability trendline over the last 72 hours.'
          : 'Overall fleet health percentage trendline over the last 72 hours.';
    }
  }, [viewBy, isAvailability]);

  return (
    <HealthTrendsCardShell
      overflow="visible"
      title="Fleet Availability & Health Trends"
      subtitle={subtitle}
      chips={
        <>
          <HealthChip
            label="Last 72h"
            testId="trends-time-window-chip"
            tooltip="Historical data is aggregated hourly over a rolling 72-hour window."
          />
          <BaselineChip
            isAvailability={isAvailability}
            testId="trends-baseline-chip"
          />
        </>
      }
      controls={
        <ToggleButtonGroup
          value={viewBy}
          exclusive
          onChange={(_, val: TrendlineGrouping | null) => {
            if (val !== null) setViewBy(val);
          }}
          size="small"
          aria-label="Trendline grouping tabs"
          sx={compactToggleGroupSx}
        >
          <ToggleButton value={TrendlineGrouping.GROUP_BY_OVERALL}>
            Overall
          </ToggleButton>
          <ToggleButton value={TrendlineGrouping.GROUP_BY_MODEL}>
            By Model
          </ToggleButton>
          <ToggleButton value={TrendlineGrouping.GROUP_BY_POOL}>
            By Pool
          </ToggleButton>
        </ToggleButtonGroup>
      }
      isLoading={isLoading}
      isError={isError}
      errorMessage={`Failed to load historical trendlines: ${error?.message || 'Unknown error'}`}
    >
      <MultiSeriesTrendsChart
        seriesList={seriesList}
        showSelector={viewBy !== TrendlineGrouping.GROUP_BY_OVERALL}
        defaultVisibleCount={defaultVisibleCount}
        selectionResetKey={currentQueryKey}
        metricLabel={metricLabel}
        ariaLabel="Fleet historical availability and health trendlines chart"
        annotations={annotations}
      />
    </HealthTrendsCardShell>
  );
};
