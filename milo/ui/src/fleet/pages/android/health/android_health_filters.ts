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

import { BLANK_VALUE } from '@/fleet/constants/filters';
import { FILTERS_PARAM_KEY } from '@/fleet/constants/param_keys';
import { generateDeviceListURL } from '@/fleet/constants/paths';
import { androidState } from '@/fleet/pages/device_list_page/android/android_state';
import {
  combineAipFiltersWithParentheses,
  formatAipClause,
  stripOuterParentheses,
} from '@/fleet/utils/search_param';
import { AndroidPageWorkspace, workspaces } from '@/fleet/workspaces';
import {
  HealthCategory,
  healthCategoryToJSON,
} from '@/proto/go.chromium.org/infra/fleetconsole/internal/infra/ext/omnilab/omnilab-device.pb';

import { UtilizationBucketKey } from './utilization_metrics';

export const normalizeFilterForComparison = (raw?: string | null): string =>
  stripOuterParentheses(raw ?? '');

const NON_BUSY_ANDROID_STATES = Object.values(androidState).filter(
  (s) => s !== androidState.BUSY,
);

const hc = (category: HealthCategory): string => healthCategoryToJSON(category);

const DEVICE_ONLY_CLAUSE = formatAipClause('fc_machine_type', ['device']);

/**
 * NULL-safe AIP-160 drilldown clauses for the live Android/Pixel Devices table.
 * Because `android_devices.health_category` and `android_devices.state` are
 * nullable in PostgreSQL, Idle and Broken clauses use pure positive inclusion
 * (including `BLANK_VALUE` -> `NOT ...:*` for NULL rows) so
 * `StringListFilterCategory` parses them without mixed inclusion/exclusion
 * errors and never drops NULLs.
 */
export const STATE_DRILLDOWN_CLAUSES: Readonly<
  Record<UtilizationBucketKey, string>
> = {
  testing: combineAipFiltersWithParentheses(
    formatAipClause('health_category', [
      hc(HealthCategory.HEALTH_CATEGORY_IN_SERVICE),
    ]),
    formatAipClause('state', [androidState.BUSY]),
  ),
  idle: combineAipFiltersWithParentheses(
    formatAipClause('health_category', [
      hc(HealthCategory.HEALTH_CATEGORY_IN_SERVICE),
    ]),
    formatAipClause('state', [BLANK_VALUE, ...NON_BUSY_ANDROID_STATES]),
  ),
  fleetTask: formatAipClause('health_category', [
    hc(HealthCategory.HEALTH_CATEGORY_IN_AUTO_RECOVERY),
    hc(HealthCategory.HEALTH_CATEGORY_IN_TRANSITION),
  ]),
  broken: formatAipClause('health_category', [
    hc(HealthCategory.HEALTH_CATEGORY_NEED_MANUAL_REPAIR),
    hc(HealthCategory.HEALTH_CATEGORY_UNSPECIFIED),
    BLANK_VALUE,
  ]),
};

export const buildAndroidDevicesDrilldownUrl = (
  workspace: AndroidPageWorkspace,
  options: {
    readonly globalFilter?: string;
    readonly cohortType?: 'run_target' | 'host_group';
    readonly cohortValue?: string;
    readonly bucket?: UtilizationBucketKey;
  } = {},
): string => {
  const basePath = generateDeviceListURL(workspaces[workspace].baseUrl);

  const clauses: string[] = [];
  const trimmedGlobal = options.globalFilter?.trim() ?? '';
  if (trimmedGlobal) {
    clauses.push(trimmedGlobal);
  }
  if (options.cohortType && options.cohortValue) {
    clauses.push(formatAipClause(options.cohortType, [options.cohortValue]));
  }
  clauses.push(DEVICE_ONLY_CLAUSE);
  if (options.bucket) {
    clauses.push(STATE_DRILLDOWN_CLAUSES[options.bucket]);
  }

  let combined = '';
  for (const c of clauses) {
    combined = combineAipFiltersWithParentheses(combined, c);
  }

  return combined
    ? `${basePath}?${FILTERS_PARAM_KEY}=${encodeURIComponent(combined)}`
    : basePath;
};
