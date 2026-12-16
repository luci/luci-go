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

import { healthToDeviceFilter } from '@/fleet/adapters/filter_adapters';
import {
  BreakdownCategory,
  BreakdownSegment,
  formatStateCount,
  HealthBreakdownViewModel,
} from '@/fleet/components/health/breakdown_view_model';
import { getHealthStatus } from '@/fleet/components/health/health_status_utils';
import { FILTERS_PARAM_KEY } from '@/fleet/constants/param_keys';

import {
  computeBreakdownStats,
  DeviceStateBreakdown,
} from './compute_breakdown_stats';
import { ExactDutStateKey } from './health_state_definitions';
import { getDeviceListStateUrl } from './state_navigation_utils';

export const EMPTY_CHROMEOS_BREAKDOWN: DeviceStateBreakdown = {
  total: 0,
  ready: 0,
  needsRepair: 0,
  repairFailed: 0,
  needsManualRepair: 0,
  needsReplacement: 0,
  reserved: 0,
  needsDeploy: 0,
};

export interface ChromeOsBreakdownViewModelInput {
  readonly title: string;
  readonly breakdown?: DeviceStateBreakdown | undefined;
  readonly availabilityPct?: number;
  readonly healthPct?: number;
  readonly baseFilter?: string;
}

export const buildChromeOsBreakdownViewModel = ({
  title,
  breakdown = EMPTY_CHROMEOS_BREAKDOWN,
  availabilityPct: explicitAvailabilityPct,
  healthPct: explicitHealthPct,
  baseFilter,
}: ChromeOsBreakdownViewModelInput): HealthBreakdownViewModel => {
  const stats = computeBreakdownStats(breakdown);
  const total = stats.total;
  const healthPct = explicitHealthPct ?? stats.healthyTotalPct;
  const displayAvailabilityPct = explicitAvailabilityPct ?? healthPct;

  const availabilityStatus = getHealthStatus(displayAvailabilityPct);
  const healthStatus = getHealthStatus(healthPct);

  const adaptedBaseFilter = healthToDeviceFilter(baseFilter);
  const allDevicesUrl = `/ui/fleet/p/chromeos/devices${
    adaptedBaseFilter
      ? `?${FILTERS_PARAM_KEY}=${encodeURIComponent(adaptedBaseFilter)}`
      : ''
  }`;

  const toSegment = (s: (typeof stats.states)[number]): BreakdownSegment => ({
    key: s.config.key,
    label: s.config.label,
    color: s.config.color,
    count: s.count,
    countText: formatStateCount(s.count),
    pct: s.pct,
    url: getDeviceListStateUrl(s.config.key as ExactDutStateKey, baseFilter),
    linkTitle: 'Open device list in new tab',
  });

  const categories: BreakdownCategory[] = stats.categories.map((cat) => ({
    key: cat.category,
    label: cat.label,
    color: cat.color,
    countText: formatStateCount(cat.count),
    pct: cat.pct,
    items: cat.states.map(toSegment),
  }));

  return {
    title,
    titleUrl: allDevicesUrl,
    titleLinkTitle: 'Open device list in new tab',
    subtitle: `${formatStateCount(total)} total enrolled`,
    total,
    ariaValueNow: explicitAvailabilityPct ?? explicitHealthPct,
    headerMetrics: [
      {
        label: 'Availability',
        valueText: `${displayAvailabilityPct.toFixed(1)}%`,
        color: `${availabilityStatus.color}.main`,
      },
      {
        label: 'Health',
        valueText: `${healthPct.toFixed(1)}%`,
        color: `${healthStatus.color}.main`,
      },
    ],
    segments: stats.states.map(toSegment),
    categories,
  };
};
