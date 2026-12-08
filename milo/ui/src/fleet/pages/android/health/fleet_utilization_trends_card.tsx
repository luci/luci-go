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
  Box,
  MenuItem,
  Paper,
  Select,
  Skeleton,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
  useTheme,
} from '@mui/material';
import { useMemo, useState } from 'react';
import {
  Area,
  AreaChart,
  CartesianGrid,
  ResponsiveContainer,
  Tooltip,
  TooltipProps,
  XAxis,
  YAxis,
} from 'recharts';

import { TRENDS_TOOLTIP_PAPER_SX } from '@/fleet/components/info_tooltip/info_tooltip_styles';
import { HealthChip } from '@/fleet/pages/chromeos/health/health_chip';
import { HealthTrendsCardShell } from '@/fleet/pages/chromeos/health/health_trends_card_shell';
import { MultiSeriesTrendsChart } from '@/fleet/pages/chromeos/health/multi_series_trends_chart';
import {
  buildTimeAxisTicks,
  buildValueAxisTicks,
  CHART_HEIGHT,
  CHART_MARGIN,
  computeTimeAxisDomain,
  DEFAULT_VISIBLE_SERIES_MODEL,
  formatPercentTick,
  formatTickLabel,
  formatTooltipDate,
  getTrendsAxisTickStyle,
  TIME_AXIS_HEIGHT,
  VALUE_AXIS_WIDTH,
} from '@/fleet/pages/chromeos/health/trends_chart_data';
import { compactSelectSx, compactToggleGroupSx } from '@/fleet/theme/recipes';
import { fleetColors, radii, toneColors } from '@/fleet/theme/tokens';
import { getErrorMessage } from '@/fleet/utils/errors';
import { AndroidPageWorkspace } from '@/fleet/workspaces';
import {
  AndroidUtilizationGrouping,
  AndroidUtilizationPoint,
  AndroidUtilizationSeries,
  TrendlinePoint,
  TrendlineSeries,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { useAndroidUtilizationTrends } from './use_android_utilization_trends';
import {
  buildOverallTimeline,
  computeDerivedMetric,
  DERIVED_METRICS,
  DerivedMetricId,
  formatDeviceHours,
  formatPercent,
  normalizeBreakdown,
  OverallTimelineBucket,
  sortCohortSeriesForRail,
  summarizeSeriesPoints,
  UTILIZATION_BUCKETS,
  UtilizationBucketKey,
} from './utilization_metrics';

type TrendsViewTab = 'overall' | 'run_target' | 'host_group';

const TAB_TO_GROUPING: Readonly<
  Record<TrendsViewTab, AndroidUtilizationGrouping>
> = {
  overall: AndroidUtilizationGrouping.ANDROID_UTILIZATION_GROUPING_OVERALL,
  run_target:
    AndroidUtilizationGrouping.ANDROID_UTILIZATION_GROUPING_RUN_TARGET,
  host_group:
    AndroidUtilizationGrouping.ANDROID_UTILIZATION_GROUPING_HOST_GROUP,
};

const TAB_SUBTITLES: Readonly<Record<TrendsViewTab, string>> = {
  overall: 'Overall fleet 4-state utilization over the last 72 hours.',
  run_target: 'Historical utilization trendlines across run targets.',
  host_group: 'Historical utilization trendlines across host groups.',
};

interface StackedAreaRow {
  readonly timestampMs: number;
  readonly testing: number | null;
  readonly idle: number | null;
  readonly fleetTask: number | null;
  readonly broken: number | null;
  readonly bucket: OverallTimelineBucket;
}

interface AreaDotProps {
  readonly cx?: number;
  readonly cy?: number;
  readonly payload?: StackedAreaRow;
}

/**
 * Renders a visible dot for isolated single-hour buckets surrounded by null
 * gaps (which `<Area connectNulls={false}>` would otherwise skip).
 */
const renderIsolatedDot = (color: string) => {
  const IsolatedDot = ({ cx, cy, payload }: AreaDotProps) => {
    if (
      !payload?.bucket.isIsolated ||
      typeof cx !== 'number' ||
      typeof cy !== 'number'
    ) {
      return <g />;
    }
    return (
      <circle
        cx={cx}
        cy={cy}
        r={3}
        fill={color}
        stroke={fleetColors.surface}
        strokeWidth={1.5}
      />
    );
  };
  return IsolatedDot;
};

const ISOLATED_DOT_RENDERERS = Object.fromEntries(
  UTILIZATION_BUCKETS.map((bucket) => [
    bucket.key,
    renderIsolatedDot(bucket.accentColor),
  ]),
) as Readonly<
  Record<UtilizationBucketKey, ReturnType<typeof renderIsolatedDot>>
>;

const OVERALL_Y_TICKS = buildValueAxisTicks(1);

const OverallStackedTooltip = ({
  active,
  payload,
  label,
}: TooltipProps<number, string>) => {
  if (!active || typeof label !== 'number' || !payload?.length) return null;
  const firstPayload = payload[0]?.payload as StackedAreaRow | undefined;
  const breakdown = firstPayload?.bucket.breakdown;
  if (!breakdown || breakdown.total <= 0) return null;

  return (
    <Paper
      elevation={3}
      data-testid="overall-utilization-tooltip"
      sx={{ ...TRENDS_TOOLTIP_PAPER_SX, width: 256 }}
    >
      <Typography
        variant="caption"
        sx={{
          fontWeight: 'bold',
          color: 'text.secondary',
          display: 'block',
          mb: 0.75,
        }}
      >
        {formatTooltipDate(label)}
      </Typography>
      <Box sx={{ display: 'flex', flexDirection: 'column', gap: 0.5 }}>
        {[...UTILIZATION_BUCKETS].reverse().map((bucket) => (
          <Box
            key={bucket.key}
            sx={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 1.25,
            }}
          >
            <Box sx={{ display: 'flex', alignItems: 'center', gap: 0.75 }}>
              <Box
                sx={{
                  width: 8,
                  height: 8,
                  borderRadius: '50%',
                  bgcolor: bucket.accentColor,
                  flexShrink: 0,
                }}
              />
              <Typography variant="caption" color="text.secondary">
                {bucket.label}
              </Typography>
            </Box>
            <Typography
              variant="caption"
              sx={{
                fontWeight: 600,
                fontVariantNumeric: 'tabular-nums',
                color: 'text.primary',
              }}
            >
              {formatPercent(breakdown[bucket.key] / breakdown.total)} (
              {formatDeviceHours(breakdown[bucket.key])})
            </Typography>
          </Box>
        ))}
      </Box>
    </Paper>
  );
};

interface OverallRechartsStackedChartProps {
  readonly points: readonly AndroidUtilizationPoint[];
  readonly timeline: readonly OverallTimelineBucket[];
}

const OverallRechartsStackedChart = ({
  points,
  timeline,
}: OverallRechartsStackedChartProps) => {
  const theme = useTheme();
  const summary = useMemo(() => summarizeSeriesPoints(points), [points]);

  const rows: StackedAreaRow[] = useMemo(
    () =>
      timeline.map((bucket) => {
        const bd = bucket.breakdown;
        const total = bd && bd.total > 0 ? bd.total : 0;
        return {
          timestampMs: bucket.timestampMs,
          testing: total > 0 && bd ? bd.testing / total : null,
          idle: total > 0 && bd ? bd.idle / total : null,
          fleetTask: total > 0 && bd ? bd.fleetTask / total : null,
          broken: total > 0 && bd ? bd.broken / total : null,
          bucket,
        };
      }),
    [timeline],
  );

  const xTicks = useMemo(() => buildTimeAxisTicks(rows), [rows]);
  const xDomain = useMemo(() => computeTimeAxisDomain(rows), [rows]);
  const axisTickStyle = useMemo(() => getTrendsAxisTickStyle(theme), [theme]);

  const summaryRatios = {
    testing: summary.testingPct,
    idle: summary.idlePct,
    fleetTask: summary.fleetTaskPct,
    broken: summary.brokenPct,
  } as const;

  return (
    <Box data-testid="overall-stacked-area-chart">
      <Box
        sx={{
          display: 'flex',
          flexWrap: 'wrap',
          alignItems: 'center',
          gap: 2.5,
          mb: 1.5,
          px: 0.5,
        }}
      >
        {UTILIZATION_BUCKETS.map((bucket) => (
          <Box
            key={bucket.key}
            sx={{ display: 'flex', alignItems: 'baseline', gap: 0.75 }}
          >
            <Box
              sx={{
                width: 8,
                height: 8,
                borderRadius: '50%',
                bgcolor: bucket.accentColor,
                alignSelf: 'center',
              }}
            />
            <Typography variant="caption" color="text.secondary">
              {bucket.label}
            </Typography>
            <Typography
              variant="body2"
              sx={{ fontWeight: 700, fontVariantNumeric: 'tabular-nums' }}
            >
              {formatPercent(summaryRatios[bucket.key])}
            </Typography>
            <Typography
              variant="caption"
              color="text.secondary"
              sx={{ fontVariantNumeric: 'tabular-nums' }}
            >
              ({formatDeviceHours(summary.totals[bucket.key])})
            </Typography>
          </Box>
        ))}
      </Box>

      <Box
        role="img"
        aria-label="Overall fleet 4-state utilization stacked area chart"
        sx={{ width: '100%' }}
      >
        <ResponsiveContainer width="100%" height={CHART_HEIGHT}>
          <AreaChart data={rows} margin={CHART_MARGIN}>
            <CartesianGrid
              vertical={false}
              stroke={toneColors.neutral.border}
              strokeDasharray="2 2"
            />
            <XAxis
              type="number"
              scale="time"
              dataKey="timestampMs"
              domain={xDomain}
              ticks={xTicks}
              height={TIME_AXIS_HEIGHT}
              interval="preserveStartEnd"
              minTickGap={24}
              tickFormatter={formatTickLabel}
              tick={axisTickStyle}
              tickLine={false}
              stroke={toneColors.neutral.border}
            />
            <YAxis
              domain={[0, 1]}
              ticks={OVERALL_Y_TICKS}
              tickFormatter={formatPercentTick}
              tick={axisTickStyle}
              tickLine={false}
              axisLine={false}
              width={VALUE_AXIS_WIDTH}
            />
            <Tooltip
              isAnimationActive={false}
              cursor={{
                stroke: toneColors.neutral.accent,
                strokeWidth: 1,
                strokeDasharray: '3 3',
              }}
              content={<OverallStackedTooltip />}
            />
            {UTILIZATION_BUCKETS.map((bucket) => (
              <Area
                key={bucket.key}
                type="monotone"
                dataKey={bucket.key}
                name={bucket.label}
                stackId="utilization"
                stroke={bucket.accentColor}
                fill={bucket.accentColor}
                fillOpacity={0.28}
                strokeWidth={1.5}
                connectNulls={false}
                dot={ISOLATED_DOT_RENDERERS[bucket.key]}
                isAnimationActive={false}
              />
            ))}
          </AreaChart>
        </ResponsiveContainer>
      </Box>
    </Box>
  );
};

/** Adapts Android 4-state series into ChromeOS `TrendlineSeries` for one metric. */
const toCohortTrendlineSeries = (
  series: readonly AndroidUtilizationSeries[],
  metric: DerivedMetricId,
): readonly TrendlineSeries[] =>
  sortCohortSeriesForRail(series)
    .map((s) => {
      const points: TrendlinePoint[] = [];
      for (const p of s.points) {
        if (!p.timestamp) continue;
        const ratio = computeDerivedMetric(
          normalizeBreakdown(p.breakdown),
          metric,
        );
        if (ratio !== undefined) {
          points.push({ timestamp: p.timestamp, value: ratio });
        }
      }
      return { name: s.name, points };
    })
    .filter((s) => s.points.length > 0);

export interface FleetUtilizationTrendsCardProps {
  readonly workspace: AndroidPageWorkspace;
  readonly filter: string;
}

export const FleetUtilizationTrendsCard = ({
  workspace,
  filter,
}: FleetUtilizationTrendsCardProps) => {
  const [activeTab, setActiveTab] = useState<TrendsViewTab>('overall');
  const [selectedMetric, setSelectedMetric] =
    useState<DerivedMetricId>('testing_pct');

  // Derive effective tab synchronously so switching to Pixel never fires a
  // spurious HOST_GROUP RPC before an effect can reset state.
  const effectiveTab: TrendsViewTab =
    workspace === 'Pixel' && activeTab === 'host_group' ? 'overall' : activeTab;

  const grouping = TAB_TO_GROUPING[effectiveTab];
  const trendsQuery = useAndroidUtilizationTrends({
    workspace,
    grouping,
    filter,
  });

  const series = useMemo(
    () => trendsQuery.data?.series ?? [],
    [trendsQuery.data?.series],
  );

  const overallPoints = useMemo(
    () => (effectiveTab === 'overall' ? (series[0]?.points ?? []) : []),
    [effectiveTab, series],
  );

  const overallTimeline = useMemo(
    () =>
      effectiveTab === 'overall' ? buildOverallTimeline(overallPoints) : [],
    [effectiveTab, overallPoints],
  );

  const cohortTrendlineSeries = useMemo(
    () =>
      effectiveTab === 'overall'
        ? []
        : toCohortTrendlineSeries(series, selectedMetric),
    [effectiveTab, series, selectedMetric],
  );

  const hasValidData =
    effectiveTab === 'overall'
      ? overallTimeline.some((b) => b.breakdown !== null)
      : cohortTrendlineSeries.length > 0;

  const selectedMetricMeta =
    DERIVED_METRICS.find((m) => m.id === selectedMetric) ?? DERIVED_METRICS[0];
  const selectionResetKey = `${workspace}|${effectiveTab}|${filter}`;

  return (
    <HealthTrendsCardShell
      testId="fleet-utilization-trends-card"
      title="Fleet Utilization Trends"
      subtitle={TAB_SUBTITLES[effectiveTab]}
      chips={
        <HealthChip
          label="Last 72h"
          testId="trends-time-window-chip"
          tooltip="Historical utilization is aggregated hourly over a rolling 72-hour window."
        />
      }
      controls={
        <>
          {effectiveTab !== 'overall' && (
            <Select
              size="small"
              value={selectedMetric}
              onChange={(e) =>
                setSelectedMetric(e.target.value as DerivedMetricId)
              }
              inputProps={{ 'aria-label': 'Trend metric' }}
              sx={compactSelectSx}
            >
              {DERIVED_METRICS.map((m) => (
                <MenuItem key={m.id} value={m.id}>
                  {m.label}
                </MenuItem>
              ))}
            </Select>
          )}

          <ToggleButtonGroup
            value={effectiveTab}
            exclusive
            onChange={(_, next: TrendsViewTab | null) => {
              if (next !== null) setActiveTab(next);
            }}
            size="small"
            aria-label="Utilization trend view"
            sx={compactToggleGroupSx}
          >
            <ToggleButton value="overall">Overall</ToggleButton>
            <ToggleButton value="run_target">By Run Target</ToggleButton>
            {workspace !== 'Pixel' && (
              <ToggleButton value="host_group">By Host Group</ToggleButton>
            )}
          </ToggleButtonGroup>
        </>
      }
      isLoading={trendsQuery.isPending}
      loadingContent={
        <Box sx={{ display: 'flex', flexDirection: 'column', gap: 1.5 }}>
          <Skeleton
            variant="rounded"
            height={32}
            sx={{ borderRadius: radii.sm }}
          />
          <Skeleton
            variant="rounded"
            height={CHART_HEIGHT}
            sx={{ borderRadius: radii.sm }}
          />
        </Box>
      }
      isError={trendsQuery.isError}
      errorMessage={
        trendsQuery.isError
          ? getErrorMessage(trendsQuery.error, 'loading utilization trends')
          : undefined
      }
    >
      {!hasValidData ? (
        <Box
          sx={{
            py: 8,
            textAlign: 'center',
            color: 'text.secondary',
          }}
        >
          <Typography variant="body2">
            No utilization data found for the current filters in the last 72
            hours.
          </Typography>
        </Box>
      ) : effectiveTab === 'overall' ? (
        <OverallRechartsStackedChart
          points={overallPoints}
          timeline={overallTimeline}
        />
      ) : (
        <Box data-testid="cohort-multi-line-chart">
          <MultiSeriesTrendsChart
            seriesList={cohortTrendlineSeries}
            showSelector
            defaultVisibleCount={DEFAULT_VISIBLE_SERIES_MODEL}
            selectionResetKey={selectionResetKey}
            metricLabel={selectedMetricMeta.shortLabel}
            ariaLabel="Cohort utilization trendlines chart"
            emptyMessage="No utilization data found for the current filters in the last 72 hours."
          />
        </Box>
      )}
    </HealthTrendsCardShell>
  );
};
