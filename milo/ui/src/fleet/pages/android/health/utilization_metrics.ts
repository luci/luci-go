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

import { findClosestPoint24hPrior } from '@/fleet/pages/chromeos/health/ranking_utils';
import {
  materializeHourlyBuckets,
  parseUtcHourBucketMs,
} from '@/fleet/pages/chromeos/health/trends_chart_data';
import {
  fleetColors,
  healthStateColors,
  toneColors,
} from '@/fleet/theme/tokens';
import {
  AndroidUtilizationBreakdown,
  AndroidUtilizationPoint,
  AndroidUtilizationSeries,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

const BUCKET_INTERVAL_MS = 60 * 60 * 1000;
const DELTA_24H_TOLERANCE_MS = 2 * 60 * 60 * 1000;
const FLAT_DELTA_DEADBAND_PP = 0.05;

export type UtilizationBucketKey = 'testing' | 'idle' | 'fleetTask' | 'broken';

export interface UtilizationBucketMeta {
  readonly key: UtilizationBucketKey;
  readonly label: string;
  readonly description: string;
  readonly accentColor: string;
}

/** Stacked bottom-to-top order for the 100% stacked area chart and breakdown rows. */
export const UTILIZATION_BUCKETS: readonly UtilizationBucketMeta[] = [
  {
    key: 'testing',
    label: 'Testing',
    description: 'In service and actively executing test workloads.',
    accentColor: healthStateColors.reserved,
  },
  {
    key: 'idle',
    label: 'Idle',
    description:
      'In service and available for test assignment without an active run.',
    accentColor: healthStateColors.ready,
  },
  {
    key: 'fleetTask',
    label: 'Fleet Task',
    description:
      'Running automated fleet maintenance, auto-recovery, or state transitions.',
    accentColor: healthStateColors.needsRepair,
  },
  {
    key: 'broken',
    label: 'Broken',
    description:
      'Requires manual lab repair or reporting an unspecified/unknown health state.',
    accentColor: healthStateColors.needsManualRepair,
  },
] as const;

export type DerivedMetricId =
  | 'health_pct'
  | 'testing_pct'
  | 'in_service_testing_pct'
  | 'idle_pct'
  | 'fleet_task_pct'
  | 'broken_pct'
  | 'operational_pct';

export interface DerivedMetricMeta {
  readonly id: DerivedMetricId;
  readonly label: string;
  readonly shortLabel: string;
}

export const DERIVED_METRICS: readonly DerivedMetricMeta[] = [
  {
    id: 'health_pct',
    label: 'Health % of Total',
    shortLabel: 'Health %',
  },
  {
    id: 'testing_pct',
    label: 'Testing % of Total',
    shortLabel: 'Testing %',
  },
  {
    id: 'in_service_testing_pct',
    label: 'In-Service Testing %',
    shortLabel: 'In-Service Testing %',
  },
  {
    id: 'idle_pct',
    label: 'Idle % of Total',
    shortLabel: 'Idle %',
  },
  {
    id: 'fleet_task_pct',
    label: 'Fleet Task % of Total',
    shortLabel: 'Fleet Task %',
  },
  {
    id: 'broken_pct',
    label: 'Broken % of Total',
    shortLabel: 'Broken %',
  },
  {
    id: 'operational_pct',
    label: 'Operational Time %',
    shortLabel: 'Operational %',
  },
] as const;

export interface NumericBreakdown {
  readonly testing: number;
  readonly idle: number;
  readonly fleetTask: number;
  readonly broken: number;
  readonly total: number;
}

export const normalizeBreakdown = (
  raw?: AndroidUtilizationBreakdown | null,
): NumericBreakdown => {
  const testing = Math.max(0, raw?.testing ?? 0);
  const idle = Math.max(0, raw?.idle ?? 0);
  const fleetTask = Math.max(0, raw?.fleetTask ?? 0);
  const broken = Math.max(0, raw?.broken ?? 0);
  return {
    testing,
    idle,
    fleetTask,
    broken,
    total: testing + idle + fleetTask + broken,
  };
};

const clampUnit = (v: number): number => Math.min(1, Math.max(0, v));

/**
 * Computes one of the 6 derived percentage ratios in [0, 1].
 * Returns `undefined` when the denominator is <= 0 (never fabricates 0.0%).
 */
export const computeDerivedMetric = (
  breakdown: NumericBreakdown,
  metric: DerivedMetricId,
): number | undefined => {
  switch (metric) {
    case 'health_pct':
      return breakdown.total > 0
        ? clampUnit(
            (breakdown.testing + breakdown.idle + breakdown.fleetTask) /
              breakdown.total,
          )
        : undefined;
    case 'testing_pct':
      return breakdown.total > 0
        ? clampUnit(breakdown.testing / breakdown.total)
        : undefined;
    case 'in_service_testing_pct': {
      const inService = breakdown.testing + breakdown.idle;
      return inService > 0
        ? clampUnit(breakdown.testing / inService)
        : undefined;
    }
    case 'idle_pct':
      return breakdown.total > 0
        ? clampUnit(breakdown.idle / breakdown.total)
        : undefined;
    case 'fleet_task_pct':
      return breakdown.total > 0
        ? clampUnit(breakdown.fleetTask / breakdown.total)
        : undefined;
    case 'broken_pct':
      return breakdown.total > 0
        ? clampUnit(breakdown.broken / breakdown.total)
        : undefined;
    case 'operational_pct':
      return breakdown.total > 0
        ? clampUnit((breakdown.testing + breakdown.fleetTask) / breakdown.total)
        : undefined;
  }
};

export interface SeriesRollupSummary {
  readonly totals: NumericBreakdown;
  readonly testingPct: number | undefined;
  readonly idlePct: number | undefined;
  readonly fleetTaskPct: number | undefined;
  readonly brokenPct: number | undefined;
  readonly inServiceTestingPct: number | undefined;
  readonly operationalPct: number | undefined;
  readonly peakTestingPct: number | undefined;
  readonly validPointCount: number;
}

/**
 * Computes time-weighted sum-of-sums rollup over a series' points
 * (never an unweighted average of hourly percentages).
 */
export const summarizeSeriesPoints = (
  points: readonly AndroidUtilizationPoint[],
): SeriesRollupSummary => {
  let testing = 0;
  let idle = 0;
  let fleetTask = 0;
  let broken = 0;
  let peakTestingPct: number | undefined;
  let validPointCount = 0;

  for (const pt of points) {
    const bd = normalizeBreakdown(pt.breakdown);
    if (bd.total <= 0) continue;
    validPointCount++;
    testing += bd.testing;
    idle += bd.idle;
    fleetTask += bd.fleetTask;
    broken += bd.broken;
    const hrTesting = clampUnit(bd.testing / bd.total);
    if (peakTestingPct === undefined || hrTesting > peakTestingPct) {
      peakTestingPct = hrTesting;
    }
  }

  const totals: NumericBreakdown = {
    testing,
    idle,
    fleetTask,
    broken,
    total: testing + idle + fleetTask + broken,
  };

  return {
    totals,
    testingPct: computeDerivedMetric(totals, 'testing_pct'),
    idlePct: computeDerivedMetric(totals, 'idle_pct'),
    fleetTaskPct: computeDerivedMetric(totals, 'fleet_task_pct'),
    brokenPct: computeDerivedMetric(totals, 'broken_pct'),
    inServiceTestingPct: computeDerivedMetric(totals, 'in_service_testing_pct'),
    operationalPct: computeDerivedMetric(totals, 'operational_pct'),
    peakTestingPct,
    validPointCount,
  };
};

export interface AndroidHealthPeaks {
  readonly healthPct: number | undefined;
  readonly testingPct: number | undefined;
  readonly idlePct: number | undefined;
  readonly fleetTaskPct: number | undefined;
  readonly brokenPct: number | undefined;
  readonly inServiceTestingPct: number | undefined;
  readonly operationalPct: number | undefined;
}

export interface AndroidHealthDeviceCounts {
  readonly testing: number;
  readonly idle: number;
  readonly fleetTask: number;
  readonly broken: number;
  readonly healthy: number;
  readonly total: number;
}

/**
 * Latest-hour health snapshot + 72h hourly peaks for Android/Pixel slices,
 * ranking rows, and tooltips (aligned with ChromeOS freshest-point semantics).
 */
export interface AndroidHealthSnapshot {
  readonly hasData: boolean;
  readonly latestTimestampMs: number | undefined;
  readonly current: NumericBreakdown;
  /** Rounded integer device counts from the freshest hourly bucket. */
  readonly deviceCounts: AndroidHealthDeviceCounts;
  readonly healthPct: number | undefined;
  readonly testingPct: number | undefined;
  readonly idlePct: number | undefined;
  readonly fleetTaskPct: number | undefined;
  readonly brokenPct: number | undefined;
  readonly inServiceTestingPct: number | undefined;
  readonly operationalPct: number | undefined;
  readonly peaks: AndroidHealthPeaks;
}

const maxOpt = (
  prev: number | undefined,
  next: number | undefined,
): number | undefined => {
  if (next === undefined) return prev;
  if (prev === undefined) return next;
  return next > prev ? next : prev;
};

const EMPTY_PEAKS: AndroidHealthSnapshot['peaks'] = {
  healthPct: undefined,
  testingPct: undefined,
  idlePct: undefined,
  fleetTaskPct: undefined,
  brokenPct: undefined,
  inServiceTestingPct: undefined,
  operationalPct: undefined,
};

/**
 * Builds an `AndroidHealthSnapshot` from a single normalized breakdown and
 * optional 72h hourly peak ratios. Shared by full 72h series summaries and
 * single-hour chart hover tooltips.
 */
export const buildAndroidHealthSnapshot = (
  breakdown: NumericBreakdown,
  peaks: AndroidHealthSnapshot['peaks'] = EMPTY_PEAKS,
  latestTimestampMs?: number,
): AndroidHealthSnapshot => {
  const testing = Math.round(breakdown.testing);
  const idle = Math.round(breakdown.idle);
  const fleetTask = Math.round(breakdown.fleetTask);
  const broken = Math.round(breakdown.broken);
  const healthy = testing + idle + fleetTask;
  const total = healthy + broken;

  return {
    hasData: breakdown.total > 0,
    latestTimestampMs,
    current: breakdown,
    deviceCounts: {
      testing,
      idle,
      fleetTask,
      broken,
      healthy,
      total,
    },
    healthPct: computeDerivedMetric(breakdown, 'health_pct'),
    testingPct: computeDerivedMetric(breakdown, 'testing_pct'),
    idlePct: computeDerivedMetric(breakdown, 'idle_pct'),
    fleetTaskPct: computeDerivedMetric(breakdown, 'fleet_task_pct'),
    brokenPct: computeDerivedMetric(breakdown, 'broken_pct'),
    inServiceTestingPct: computeDerivedMetric(
      breakdown,
      'in_service_testing_pct',
    ),
    operationalPct: computeDerivedMetric(breakdown, 'operational_pct'),
    peaks,
  };
};

/**
 * Summarizes the freshest hourly bucket (current % and raw device counts) and
 * 72h hourly peak percentages across all valid buckets in `points`.
 */
export const summarizeAndroidHealthSnapshot = (
  points: readonly AndroidUtilizationPoint[],
): AndroidHealthSnapshot => {
  let latestTsMs: number | undefined;
  let latestBreakdown: NumericBreakdown = {
    testing: 0,
    idle: 0,
    fleetTask: 0,
    broken: 0,
    total: 0,
  };

  let peakHealth: number | undefined;
  let peakTesting: number | undefined;
  let peakIdle: number | undefined;
  let peakFleetTask: number | undefined;
  let peakBroken: number | undefined;
  let peakInService: number | undefined;
  let peakOperational: number | undefined;

  for (const pt of points) {
    const bd = normalizeBreakdown(pt.breakdown);
    if (bd.total <= 0) continue;

    peakHealth = maxOpt(peakHealth, computeDerivedMetric(bd, 'health_pct'));
    peakTesting = maxOpt(peakTesting, computeDerivedMetric(bd, 'testing_pct'));
    peakIdle = maxOpt(peakIdle, computeDerivedMetric(bd, 'idle_pct'));
    peakFleetTask = maxOpt(
      peakFleetTask,
      computeDerivedMetric(bd, 'fleet_task_pct'),
    );
    peakBroken = maxOpt(peakBroken, computeDerivedMetric(bd, 'broken_pct'));
    peakInService = maxOpt(
      peakInService,
      computeDerivedMetric(bd, 'in_service_testing_pct'),
    );
    peakOperational = maxOpt(
      peakOperational,
      computeDerivedMetric(bd, 'operational_pct'),
    );

    const tsMs = parseUtcHourBucketMs(pt.timestamp);
    if (
      latestBreakdown.total === 0 ||
      (tsMs !== undefined && (latestTsMs === undefined || tsMs >= latestTsMs))
    ) {
      latestTsMs = tsMs;
      latestBreakdown = bd;
    }
  }

  return buildAndroidHealthSnapshot(
    latestBreakdown,
    {
      healthPct: peakHealth,
      testingPct: peakTesting,
      idlePct: peakIdle,
      fleetTaskPct: peakFleetTask,
      brokenPct: peakBroken,
      inServiceTestingPct: peakInService,
      operationalPct: peakOperational,
    },
    latestTsMs,
  );
};

export interface Utilization24hDelta {
  readonly hasDelta: boolean;
  /** Signed percentage-point change (latest - 24h ago), in [-100, 100]. */
  readonly deltaPp: number | undefined;
  readonly trend: 'up' | 'down' | 'flat';
}

/**
 * Unified 24-hour delta calculation matching ChromeOS Health Dashboard parity:
 * - Compares the latest valid hourly bucket against the single valid bucket
 *   closest to `latest_timestamp - 24h` within a `±2h` tolerance.
 * - Omits the delta (`hasDelta: false`) if either endpoint is undefined or no
 *   valid bucket exists within `±2h`.
 * - Applies a `< 0.05 pp` deadband so sub-rounding noise classifies as `flat`.
 */
export const calculateUtilization24hDelta = (
  points: readonly AndroidUtilizationPoint[],
  metric: DerivedMetricId = 'testing_pct',
): Utilization24hDelta => {
  const validBuckets: { tsMs: number; breakdown: NumericBreakdown }[] = [];
  for (const pt of points) {
    const tsMs = parseUtcHourBucketMs(pt.timestamp);
    if (tsMs === undefined) continue;
    const breakdown = normalizeBreakdown(pt.breakdown);
    if (breakdown.total <= 0) continue;
    validBuckets.push({ tsMs, breakdown });
  }

  if (validBuckets.length < 2) {
    return { hasDelta: false, deltaPp: undefined, trend: 'flat' };
  }

  validBuckets.sort((a, b) => a.tsMs - b.tsMs);
  // Always anchor to the latest observed hourly bucket; if the requested
  // metric is undefined at that latest hour (e.g. testing + idle == 0), omit
  // the delta instead of falling back to an older hour.
  const latest = validBuckets[validBuckets.length - 1];
  const latestVal = computeDerivedMetric(latest.breakdown, metric);
  if (latestVal === undefined) {
    return { hasDelta: false, deltaPp: undefined, trend: 'flat' };
  }

  const priorBuckets = validBuckets.slice(0, -1);
  const closestBucket = findClosestPoint24hPrior(
    priorBuckets,
    latest.tsMs,
    (b) => b.tsMs,
    {
      maxDiffMs: DELTA_24H_TOLERANCE_MS,
      predicate: (b) => computeDerivedMetric(b.breakdown, metric) !== undefined,
    },
  );
  const closestVal = closestBucket
    ? computeDerivedMetric(closestBucket.breakdown, metric)
    : undefined;

  if (closestVal === undefined) {
    return { hasDelta: false, deltaPp: undefined, trend: 'flat' };
  }

  const deltaPp = (latestVal - closestVal) * 100;
  if (Math.abs(deltaPp) < FLAT_DELTA_DEADBAND_PP) {
    return { hasDelta: true, deltaPp: 0, trend: 'flat' };
  }
  return {
    hasDelta: true,
    deltaPp,
    trend: deltaPp > 0 ? 'up' : 'down',
  };
};

/**
 * Sorts cohort series for the selector rail: highest Testing Device-Hours first,
 * tie-broken by Testing %, total Device-Hours, then lexicographical name.
 */
export const sortCohortSeriesForRail = (
  series: readonly AndroidUtilizationSeries[],
): readonly AndroidUtilizationSeries[] => {
  const summaries = new Map<AndroidUtilizationSeries, SeriesRollupSummary>();
  for (const s of series) {
    summaries.set(s, summarizeSeriesPoints(s.points));
  }
  return [...series].sort((a, b) => {
    const sa = summaries.get(a);
    const sb = summaries.get(b);
    const testingHrsDiff =
      (sb?.totals.testing ?? 0) - (sa?.totals.testing ?? 0);
    if (Math.abs(testingHrsDiff) > 1e-9) return testingHrsDiff;
    const testingPctDiff = (sb?.testingPct ?? -1) - (sa?.testingPct ?? -1);
    if (Math.abs(testingPctDiff) > 1e-9) return testingPctDiff;
    const totalDiff = (sb?.totals.total ?? 0) - (sa?.totals.total ?? 0);
    if (Math.abs(totalDiff) > 1e-9) return totalDiff;
    return a.name.localeCompare(b.name);
  });
};

export interface OverallTimelineBucket {
  readonly timestampMs: number;
  readonly breakdown: NumericBreakdown | null;
  /** True when valid and both adjacent hourly buckets are missing/absent. */
  readonly isIsolated: boolean;
}

export const buildOverallTimeline = (
  points: readonly AndroidUtilizationPoint[],
): readonly OverallTimelineBucket[] => {
  const byBucket = new Map<number, NumericBreakdown>();
  let earliest = Number.POSITIVE_INFINITY;
  let latest = Number.NEGATIVE_INFINITY;

  for (const pt of points) {
    const tsMs = parseUtcHourBucketMs(pt.timestamp);
    if (tsMs === undefined) continue;
    const bd = normalizeBreakdown(pt.breakdown);
    if (bd.total <= 0) continue;
    byBucket.set(tsMs, bd);
    earliest = Math.min(earliest, tsMs);
    latest = Math.max(latest, tsMs);
  }

  if (byBucket.size === 0) return [];

  const timestamps = materializeHourlyBuckets(
    byBucket.keys(),
    earliest,
    latest,
  );

  return timestamps.map((ts, idx) => {
    const bd = byBucket.get(ts) ?? null;
    if (bd === null) {
      return { timestampMs: ts, breakdown: null, isIsolated: false };
    }
    const prevHasData =
      idx > 0 &&
      ts - timestamps[idx - 1] === BUCKET_INTERVAL_MS &&
      byBucket.has(timestamps[idx - 1]);
    const nextHasData =
      idx < timestamps.length - 1 &&
      timestamps[idx + 1] - ts === BUCKET_INTERVAL_MS &&
      byBucket.has(timestamps[idx + 1]);
    return {
      timestampMs: ts,
      breakdown: bd,
      isIsolated: !prevHasData && !nextHasData,
    };
  });
};

export const formatPercent = (ratio: number | undefined): string => {
  if (ratio === undefined || !Number.isFinite(ratio)) return '—';
  return `${(ratio * 100).toFixed(1)}%`;
};

export const formatDeltaPp = (delta: Utilization24hDelta): string => {
  if (!delta.hasDelta || delta.deltaPp === undefined) return '—';
  if (delta.trend === 'flat') return '0.0%';
  const sign = delta.deltaPp > 0 ? '+' : '';
  return `${sign}${delta.deltaPp.toFixed(1)}%`;
};

/**
 * Returns the semantic text color for a 24h delta indicator:
 * - Positive metrics (`testing`, `in_service_testing`, `operational`): green up, red down
 * - Negative metric (`broken`): red up, green down
 * - Neutral buckets (`idle`, `fleetTask`): neutral secondary color (since a drop in Idle
 *   often reflects higher Testing utilization rather than a regression)
 */
export const getDeltaToneColor = (
  delta: Utilization24hDelta,
  subject: DerivedMetricId | UtilizationBucketKey,
): string => {
  if (!delta.hasDelta || delta.trend === 'flat') {
    return fleetColors.textTertiary;
  }
  if (
    subject === 'idle' ||
    subject === 'idle_pct' ||
    subject === 'fleetTask' ||
    subject === 'fleet_task_pct'
  ) {
    return fleetColors.textSecondary;
  }
  const isNegativeMetric = subject === 'broken' || subject === 'broken_pct';
  if (delta.trend === 'up') {
    return isNegativeMetric ? toneColors.error.main : toneColors.success.main;
  }
  return isNegativeMetric ? toneColors.success.main : toneColors.error.main;
};

export const formatDeviceHours = (hours: number): string => {
  if (!Number.isFinite(hours) || hours <= 0) return '0 dev-hrs';
  if (hours >= 1000) return `${(hours / 1000).toFixed(1)}k dev-hrs`;
  if (hours >= 100) return `${Math.round(hours)} dev-hrs`;
  return `${hours.toFixed(1)} dev-hrs`;
};

export type RankingSortOption =
  | 'health_pct'
  | 'health_drop'
  | 'testing_pct'
  | 'testing_hours'
  | 'in_service_testing_pct'
  | 'operational_pct'
  | 'idle_pct'
  | 'broken_pct'
  | 'delta_24h';

export interface RankedCohortRow {
  readonly name: string;
  readonly summary: SeriesRollupSummary;
  readonly snapshot?: AndroidHealthSnapshot;
  readonly delta: Utilization24hDelta;
}

export const sortRankedCohortRows = (
  rows: readonly RankedCohortRow[],
  sortBy: RankingSortOption,
): readonly RankedCohortRow[] => {
  const numOrNegInf = (v: number | undefined): number =>
    v === undefined || !Number.isFinite(v) ? Number.NEGATIVE_INFINITY : v;
  const numOrPosInf = (v: number | undefined): number =>
    v === undefined || !Number.isFinite(v) ? Number.POSITIVE_INFINITY : v;

  const getHealthPct = (row: RankedCohortRow): number | undefined =>
    row.snapshot?.healthPct ??
    computeDerivedMetric(row.summary.totals, 'health_pct');

  return [...rows].sort((a, b) => {
    if (sortBy === 'health_drop') {
      // Biggest health drop (most negative 24h delta) first; missing deltas last.
      if (a.delta.hasDelta !== b.delta.hasDelta) {
        return a.delta.hasDelta ? -1 : 1;
      }
      if (a.delta.hasDelta && b.delta.hasDelta) {
        const diff = (a.delta.deltaPp ?? 0) - (b.delta.deltaPp ?? 0);
        if (Math.abs(diff) > 1e-9) return diff;
      }
      const fallback =
        numOrPosInf(getHealthPct(a)) - numOrPosInf(getHealthPct(b));
      if (Math.abs(fallback) > 1e-9) return fallback;
      return a.name.localeCompare(b.name);
    }

    if (sortBy === 'delta_24h') {
      // Cohorts with hasDelta === false always sort last.
      if (a.delta.hasDelta !== b.delta.hasDelta) {
        return a.delta.hasDelta ? -1 : 1;
      }
      if (a.delta.hasDelta && b.delta.hasDelta) {
        const diff = (b.delta.deltaPp ?? 0) - (a.delta.deltaPp ?? 0);
        if (Math.abs(diff) > 1e-9) return diff;
      }
      const fallback =
        numOrNegInf(b.summary.testingPct) - numOrNegInf(a.summary.testingPct);
      if (Math.abs(fallback) > 1e-9) return fallback;
      return a.name.localeCompare(b.name);
    }

    let primaryDiff = 0;
    switch (sortBy) {
      case 'health_pct':
        // Lowest health first (matching ChromeOS Availability sort); missing last.
        primaryDiff =
          numOrPosInf(getHealthPct(a)) - numOrPosInf(getHealthPct(b));
        break;
      case 'testing_pct':
        primaryDiff =
          numOrNegInf(b.snapshot?.testingPct ?? b.summary.testingPct) -
          numOrNegInf(a.snapshot?.testingPct ?? a.summary.testingPct);
        break;
      case 'testing_hours':
        primaryDiff = b.summary.totals.testing - a.summary.totals.testing;
        break;
      case 'in_service_testing_pct':
        primaryDiff =
          numOrNegInf(
            b.snapshot?.inServiceTestingPct ?? b.summary.inServiceTestingPct,
          ) -
          numOrNegInf(
            a.snapshot?.inServiceTestingPct ?? a.summary.inServiceTestingPct,
          );
        break;
      case 'operational_pct':
        primaryDiff =
          numOrNegInf(b.snapshot?.operationalPct ?? b.summary.operationalPct) -
          numOrNegInf(a.snapshot?.operationalPct ?? a.summary.operationalPct);
        break;
      case 'idle_pct':
        primaryDiff =
          numOrNegInf(b.snapshot?.idlePct ?? b.summary.idlePct) -
          numOrNegInf(a.snapshot?.idlePct ?? a.summary.idlePct);
        break;
      case 'broken_pct':
        primaryDiff =
          numOrNegInf(b.snapshot?.brokenPct ?? b.summary.brokenPct) -
          numOrNegInf(a.snapshot?.brokenPct ?? a.summary.brokenPct);
        break;
    }

    if (Math.abs(primaryDiff) > 1e-9) return primaryDiff;
    const hrsDiff = b.summary.totals.total - a.summary.totals.total;
    if (Math.abs(hrsDiff) > 1e-9) return hrsDiff;
    return a.name.localeCompare(b.name);
  });
};
