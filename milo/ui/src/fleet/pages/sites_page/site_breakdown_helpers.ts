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

import { platformToURL } from '@/fleet/constants/paths';
import {
  combineAipFiltersWithParentheses,
  escapeAipValue,
} from '@/fleet/utils/search_param';
import { workspaces } from '@/fleet/workspaces';
import {
  CountRecord,
  Platform,
  PlatformDeviceFilter,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { getPlatformDevicesUrl } from './site_helpers';

export interface BreakdownDimensionSpec {
  readonly id: string;
  readonly label: string;
  readonly pluralLabel: string;
  readonly groupByKey: string;
  readonly filterKey: string;
}

export interface PlatformBreakdownConfig {
  readonly platform: Platform;
  readonly label: string;
  readonly defaultDimensionId: string;
  readonly stateGroupByKey: string | null;
  readonly primaryHealthyLabel: string | null;
  readonly recoveringLabel: string | null;
  readonly repairLabel: string | null;
  readonly repairFilterClause: string | null;
  readonly isHealthTbd: boolean;
  readonly dimensions: readonly BreakdownDimensionSpec[];
}

export interface SiteBreakdownRow {
  readonly value: string;
  readonly displayValue: string;
  readonly total: number;
  readonly sharePercent: number | null;
  readonly healthyCount: number | null;
  readonly healthyPercent: number | null;
  readonly primaryHealthyCount: number | null;
  readonly recoveringCount: number | null;
  readonly repairCount: number | null;
  readonly isHealthTbd: boolean;
  readonly devicesUrl: string | null;
  readonly repairUrl: string | null;
}

const UNASSIGNED = '(unassigned)';
const CROS_RECOVERING = new Set(['needs_repair', 'repair_failed']);

export interface AggregateBreakdownOptions {
  readonly responseTotal?: number | null;
  readonly isTruncated?: boolean;
}

const makeDim = (
  id: string,
  label: string,
  pluralLabel: string,
  groupByKey: string,
  filterKey = groupByKey,
): BreakdownDimensionSpec => ({
  id,
  label,
  pluralLabel,
  groupByKey,
  filterKey,
});

const PLATFORM_BREAKDOWN_CONFIGS: Partial<
  Record<Platform, PlatformBreakdownConfig>
> = {
  [Platform.CHROMEOS]: {
    platform: Platform.CHROMEOS,
    label: 'ChromeOS',
    defaultDimensionId: 'pool',
    stateGroupByKey: 'labels."dut_state"',
    primaryHealthyLabel: 'Ready',
    recoveringLabel: 'Recovering',
    repairLabel: 'Manual repair',
    repairFilterClause: 'labels."dut_state" = "needs_manual_repair"',
    isHealthTbd: false,
    dimensions: [
      makeDim('pool', 'Pool', 'pools', 'labels."label-pool"'),
      makeDim('board', 'Board', 'boards', 'labels."label-board"'),
      makeDim('model', 'Model', 'models', 'labels."label-model"'),
    ],
  },
  [Platform.ANDROID]: {
    platform: Platform.ANDROID,
    label: 'Android',
    defaultDimensionId: 'host_group',
    stateGroupByKey: '"health_category"',
    primaryHealthyLabel: 'In service',
    recoveringLabel: 'Auto-maint.',
    repairLabel: 'Manual repair',
    repairFilterClause:
      '"health_category" = "HEALTH_CATEGORY_NEED_MANUAL_REPAIR"',
    isHealthTbd: false,
    dimensions: [
      // OmniLab device labels expose scalar `labels."host_group"` for group_by,
      // while the Android Devices filter bar keys host_group as `"host_group"`.
      makeDim(
        'host_group',
        'Host group',
        'host groups',
        'labels."host_group"',
        '"host_group"',
      ),
      makeDim('model', 'Model', 'models', 'labels."model"'),
      makeDim('run_target', 'Run target', 'run targets', '"run_target"'),
      // Unlike top-level `host_group`, `pool` is stored under `labels` in
      // `android_devicedb.FilterMap`, so both group_by and filter bar use `labels."pool"`.
      makeDim('pool', 'Pool', 'pools', 'labels."pool"'),
      makeDim('lab', 'Lab', 'labs', '"lab_name"'),
    ],
  },
  // TODO(b/570719011): Add Browser health state breakdown once a unified
  // Browser health definition is established across Swarming and UFS.
  [Platform.CHROMIUM]: {
    platform: Platform.CHROMIUM,
    label: 'Browser',
    defaultDimensionId: 'pool',
    stateGroupByKey: null,
    primaryHealthyLabel: null,
    recoveringLabel: null,
    repairLabel: null,
    repairFilterClause: null,
    isHealthTbd: true,
    dimensions: [
      makeDim('pool', 'Pool', 'pools', 'sw."pool"'),
      makeDim('model', 'Model', 'models', 'ufs."model"'),
      makeDim('os', 'OS', 'OSes', 'sw."os"'),
    ],
  },
};

const ANDROID_BREAKDOWN_CONFIG = PLATFORM_BREAKDOWN_CONFIGS[Platform.ANDROID]!;
const PIXEL_POOL_DIM = ANDROID_BREAKDOWN_CONFIG.dimensions.find(
  (d) => d.id === 'pool',
);
const PIXEL_OTHER_DIMS = ANDROID_BREAKDOWN_CONFIG.dimensions.filter(
  (d) => d.id !== 'host_group' && d.id !== 'pool',
);
PLATFORM_BREAKDOWN_CONFIGS[Platform.PIXEL] = {
  ...ANDROID_BREAKDOWN_CONFIG,
  platform: Platform.PIXEL,
  label: 'Pixel',
  defaultDimensionId: 'pool',
  dimensions: PIXEL_POOL_DIM
    ? [PIXEL_POOL_DIM, ...PIXEL_OTHER_DIMS]
    : PIXEL_OTHER_DIMS,
};

export const getPlatformBreakdownConfig = (
  platform: Platform,
): PlatformBreakdownConfig | undefined => PLATFORM_BREAKDOWN_CONFIGS[platform];

export function resolveBreakdownPlatform(
  platformFilters: readonly PlatformDeviceFilter[] | undefined,
  paramSlug: string | null,
): Platform | null {
  const configured = (platformFilters ?? [])
    .filter(
      (f) =>
        f.filter.trim() !== '' &&
        Boolean(getPlatformBreakdownConfig(f.platform)),
    )
    .map((f) => f.platform);
  if (configured.length === 0) return null;
  const slug = paramSlug?.trim().toLowerCase();
  const matched = slug
    ? configured.find((p) => platformToURL(p) === slug)
    : undefined;
  return matched ?? configured[0];
}

export function resolveBreakdownDimension(
  platform: Platform,
  dimensionParam: string | null,
): BreakdownDimensionSpec | null {
  const cfg = getPlatformBreakdownConfig(platform);
  if (!cfg?.dimensions.length) return null;
  const id = dimensionParam?.trim().toLowerCase();
  return (
    (id && cfg.dimensions.find((d) => d.id === id)) ||
    cfg.dimensions.find((d) => d.id === cfg.defaultDimensionId) ||
    cfg.dimensions[0]
  );
}

export function buildBreakdownQueryFilter(
  platform: Platform,
  siteFilter: string,
): string {
  const trimmed = siteFilter.trim();
  if (!trimmed) return '';
  if (platform === Platform.ANDROID) {
    return combineAipFiltersWithParentheses(
      workspaces.Android.baseFilter,
      trimmed,
    );
  }
  if (platform === Platform.PIXEL) {
    return combineAipFiltersWithParentheses(
      workspaces.Pixel.baseFilter,
      trimmed,
    );
  }
  return trimmed;
}

function buildGroupDevicesUrl(
  platform: Platform,
  siteFilter: string,
  dimension: BreakdownDimensionSpec,
  value: string,
  extraClause?: string | null,
): string | null {
  const trimmedSite = siteFilter.trim();
  if (!trimmedSite) return null;
  let combined = trimmedSite;
  const trimmedVal = value.trim();
  if (trimmedVal) {
    combined = combineAipFiltersWithParentheses(
      combined,
      `${dimension.filterKey} = "${escapeAipValue(trimmedVal)}"`,
    );
  }
  if (extraClause) {
    combined = combineAipFiltersWithParentheses(combined, extraClause);
  }
  return getPlatformDevicesUrl(platform, combined);
}

interface MutableBucket {
  value: string;
  total: number;
  primary: number;
  recovering: number;
  repair: number;
  healthy: number;
}

function addStateCount(
  platform: Platform,
  rawState: string,
  count: number,
  b: MutableBucket,
) {
  if (platform === Platform.CHROMEOS) {
    const s = rawState.toLowerCase();
    if (s === 'ready') {
      b.primary += count;
      b.healthy += count;
    } else if (CROS_RECOVERING.has(s)) {
      b.recovering += count;
      b.healthy += count;
    } else if (s === 'needs_manual_repair') {
      b.repair += count;
    }
    return;
  }
  const s = rawState.toUpperCase();
  if (s === 'HEALTH_CATEGORY_IN_SERVICE') {
    b.primary += count;
    b.healthy += count;
  } else if (s === 'HEALTH_CATEGORY_NEED_MANUAL_REPAIR') {
    b.repair += count;
  } else {
    // Missing/NULL/unspecified/unknown Android health_category counts as
    // recovering to stay aligned with the scorecard rollup.
    b.recovering += count;
  }
}

export function aggregateBreakdownRecords(
  platform: Platform,
  dimension: BreakdownDimensionSpec,
  siteFilter: string,
  records: readonly CountRecord[],
  platformTotal: number | null = null,
  options?: AggregateBreakdownOptions,
): SiteBreakdownRow[] {
  const cfg = getPlatformBreakdownConfig(platform);
  if (!cfg) return [];

  const buckets = new Map<string, MutableBucket>();
  let bucketSum = 0;
  let lastGroupVal: string | null = null;
  for (const rec of records) {
    const count = Number(rec.count);
    if (!Number.isFinite(count) || count <= 0) continue;
    const val = (rec.dimensions?.[dimension.groupByKey] ?? '').trim();
    lastGroupVal = val;
    let b = buckets.get(val);
    if (!b) {
      b = {
        value: val,
        total: 0,
        primary: 0,
        recovering: 0,
        repair: 0,
        healthy: 0,
      };
      buckets.set(val, b);
    }
    b.total += count;
    bucketSum += count;
    if (cfg.stateGroupByKey) {
      addStateCount(
        platform,
        (rec.dimensions?.[cfg.stateGroupByKey] ?? '').trim(),
        count,
        b,
      );
    }
  }

  // When pagination hits MAX_PAGES, alphabetical paging can split the trailing
  // group across state rows; drop that incomplete trailing group when other
  // complete groups exist.
  if (options?.isTruncated && lastGroupVal !== null && buckets.size > 1) {
    buckets.delete(lastGroupVal);
  }

  const responseTotal = options?.responseTotal ?? null;
  const denom =
    platformTotal !== null && platformTotal > 0
      ? platformTotal
      : responseTotal !== null && responseTotal > 0
        ? responseTotal
        : bucketSum;
  const hasHealth = !cfg.isHealthTbd && cfg.stateGroupByKey !== null;

  return Array.from(buckets.values())
    .map(
      (b): SiteBreakdownRow => ({
        value: b.value,
        displayValue: b.value || UNASSIGNED,
        total: b.total,
        sharePercent: denom > 0 ? Math.min((b.total / denom) * 100, 100) : null,
        healthyCount: hasHealth ? b.healthy : null,
        healthyPercent:
          hasHealth && b.total > 0
            ? Math.min((b.healthy / b.total) * 100, 100)
            : null,
        primaryHealthyCount: hasHealth ? b.primary : null,
        recoveringCount: hasHealth ? b.recovering : null,
        repairCount: hasHealth ? b.repair : null,
        isHealthTbd: cfg.isHealthTbd,
        devicesUrl: b.value
          ? buildGroupDevicesUrl(platform, siteFilter, dimension, b.value)
          : null,
        repairUrl:
          hasHealth && b.repair > 0 && cfg.repairFilterClause && b.value
            ? buildGroupDevicesUrl(
                platform,
                siteFilter,
                dimension,
                b.value,
                cfg.repairFilterClause,
              )
            : null,
      }),
    )
    .sort(
      (a, b) =>
        b.total - a.total || a.displayValue.localeCompare(b.displayValue),
    );
}
