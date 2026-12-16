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

import { getHealthStatus } from '@/fleet/pages/chromeos/health/health_status_utils';
import {
  BreakdownCategory,
  BreakdownFooterMetric,
  BreakdownSegment,
  formatStateCount,
  HealthBreakdownViewModel,
} from '@/fleet/pages/chromeos/health/state_breakdown';
import { healthStateColors } from '@/fleet/theme/tokens';
import { AndroidPageWorkspace } from '@/fleet/workspaces';

import { buildAndroidDevicesDrilldownUrl } from './android_health_filters';
import {
  AndroidHealthSnapshot,
  buildAndroidHealthSnapshot,
  formatPercent,
  NumericBreakdown,
  UTILIZATION_BUCKETS,
  UtilizationBucketKey,
} from './utilization_metrics';

export const IN_SERVICE_TESTING_FORMULA_TOOLTIP =
  'Testing / (Testing + Idle) — share of in-service devices actively executing tests.';
export const OPERATIONAL_TIME_FORMULA_TOOLTIP =
  '(Testing + Fleet Task) / Total — share of total fleet capacity running tests or automated fleet tasks.';

const roundPct1 = (ratio: number | undefined): number => {
  if (ratio === undefined || !Number.isFinite(ratio)) return 0;
  return Math.round(ratio * 1000) / 10;
};

const formatDeviceCount = (count: number): string =>
  `${formatStateCount(count)} ${count === 1 ? 'device' : 'devices'}`;

export interface AndroidHealthBreakdownViewModelInput {
  readonly workspace: AndroidPageWorkspace;
  readonly title: string;
  readonly globalFilter?: string;
  readonly cohortType?: 'run_target' | 'host_group';
  readonly cohortValue?: string;
  readonly snapshot: AndroidHealthSnapshot;
  readonly includeLinks?: boolean;
  readonly includePeaks?: boolean;
  readonly subtitle?: string;
}

/**
 * Adapts an `AndroidHealthSnapshot` (freshest hourly bucket + 72h peaks) into
 * the shared ChromeOS-aligned `HealthBreakdownViewModel`.
 */
export const buildAndroidHealthBreakdownViewModel = ({
  workspace,
  title,
  globalFilter,
  cohortType,
  cohortValue,
  snapshot,
  includeLinks = true,
  includePeaks = true,
  subtitle,
}: AndroidHealthBreakdownViewModelInput): HealthBreakdownViewModel => {
  const { hasData, deviceCounts, peaks } = snapshot;
  const healthPct = roundPct1(snapshot.healthPct);
  const brokenPct = roundPct1(snapshot.brokenPct);
  const healthStatus = getHealthStatus(healthPct);

  const ratioByKey: Record<UtilizationBucketKey, number | undefined> = {
    testing: snapshot.testingPct,
    idle: snapshot.idlePct,
    fleetTask: snapshot.fleetTaskPct,
    broken: snapshot.brokenPct,
  };

  const peakByKey: Record<UtilizationBucketKey, number | undefined> = {
    testing: peaks.testingPct,
    idle: peaks.idlePct,
    fleetTask: peaks.fleetTaskPct,
    broken: peaks.brokenPct,
  };

  const countByKey: Record<UtilizationBucketKey, number> = {
    testing: deviceCounts.testing,
    idle: deviceCounts.idle,
    fleetTask: deviceCounts.fleetTask,
    broken: deviceCounts.broken,
  };

  const segments: BreakdownSegment[] = UTILIZATION_BUCKETS.map((bucket) => {
    const count = countByKey[bucket.key];
    const peakRatio = peakByKey[bucket.key];
    return {
      key: bucket.key,
      label: bucket.label,
      color: bucket.accentColor,
      count,
      countText: formatStateCount(count),
      pct: roundPct1(ratioByKey[bucket.key]),
      peakPct:
        includePeaks && peakRatio !== undefined
          ? roundPct1(peakRatio)
          : undefined,
      url: includeLinks
        ? buildAndroidDevicesDrilldownUrl(workspace, {
            globalFilter,
            cohortType,
            cohortValue,
            bucket: bucket.key,
          })
        : undefined,
      linkTitle: `View ${bucket.label} devices for ${title}`,
    };
  });

  const healthySegments = segments.filter((s) => s.key !== 'broken');
  const unhealthySegments = segments.filter((s) => s.key === 'broken');

  const categories: BreakdownCategory[] = [
    {
      key: 'healthy',
      label: 'Healthy (Operable Capacity)',
      color: healthStateColors.macroHealthy,
      countText: formatStateCount(deviceCounts.healthy),
      pct: healthPct,
      peakPct:
        includePeaks && peaks.healthPct !== undefined
          ? roundPct1(peaks.healthPct)
          : undefined,
      items: healthySegments,
    },
    {
      key: 'action_required',
      label: 'Unhealthy (Action Required)',
      color: healthStateColors.macroActionRequired,
      countText: formatStateCount(deviceCounts.broken),
      pct: brokenPct,
      peakPct:
        includePeaks && peaks.brokenPct !== undefined
          ? roundPct1(peaks.brokenPct)
          : undefined,
      items: unhealthySegments,
    },
  ];

  const footerMetrics: BreakdownFooterMetric[] = [
    {
      label: 'In-Service Testing',
      valueText: formatPercent(snapshot.inServiceTestingPct),
      secondaryText:
        includePeaks && peaks.inServiceTestingPct !== undefined
          ? `Peak ${formatPercent(peaks.inServiceTestingPct)}`
          : undefined,
      tooltip: IN_SERVICE_TESTING_FORMULA_TOOLTIP,
    },
    {
      label: 'Operational Time',
      valueText: formatPercent(snapshot.operationalPct),
      secondaryText:
        includePeaks && peaks.operationalPct !== undefined
          ? `Peak ${formatPercent(peaks.operationalPct)}`
          : undefined,
      tooltip: OPERATIONAL_TIME_FORMULA_TOOLTIP,
    },
  ];

  const titleUrl = includeLinks
    ? buildAndroidDevicesDrilldownUrl(workspace, {
        globalFilter,
        cohortType,
        cohortValue,
      })
    : undefined;

  return {
    title,
    titleUrl,
    titleLinkTitle: `View all devices for ${title}`,
    subtitle:
      subtitle ??
      (hasData
        ? `${formatDeviceCount(deviceCounts.total)} (latest hr)`
        : '0 devices'),
    total: hasData ? deviceCounts.total : 0,
    ariaValueNow: hasData ? healthPct : undefined,
    headerMetrics: hasData
      ? [
          {
            label: 'Health',
            valueText: `${healthPct.toFixed(1)}%`,
            color: `${healthStatus.color}.main`,
          },
        ]
      : [],
    segments,
    categories,
    footerMetrics,
    showPeakColumn: includePeaks,
    hideZeroStates: false,
    emptyTitle: 'No devices observed',
    emptySubtitle:
      'There are no utilization samples recorded for this cohort in the last 72h.',
  };
};

/**
 * Builds a read-only single-hour `HealthBreakdownViewModel` for the Overall
 * utilization stacked-area chart hover tooltip.
 */
export const buildAndroidHourBreakdownViewModel = (
  workspace: AndroidPageWorkspace,
  title: string,
  breakdown: NumericBreakdown,
): HealthBreakdownViewModel => {
  const snapshot = buildAndroidHealthSnapshot(breakdown);
  return buildAndroidHealthBreakdownViewModel({
    workspace,
    title,
    snapshot,
    includeLinks: false,
    includePeaks: false,
    subtitle: formatDeviceCount(snapshot.deviceCounts.total),
  });
};
