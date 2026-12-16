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

import { StringListFilterCategoryBuilder } from '@/fleet/components/filters/string_list_filter';
import {
  addColdCachePlaceholderBuilders,
  useHealthFiltersFromBuilders,
  useHealthFilterStateFromBuilders,
} from '@/fleet/components/health/use_health_filter_builders';
import { FILTERS_PARAM_KEY } from '@/fleet/constants/param_keys';
import { getAndroidColumnHeader } from '@/fleet/pages/device_list_page/android/android_fields';
import { useDeviceDimensions } from '@/fleet/pages/device_list_page/common/use_device_dimensions';
import { AndroidPageWorkspace } from '@/fleet/workspaces';
import { useSyncedSearchParams } from '@/generic_libs/hooks/synced_search_params';
import { Platform } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

const EXCLUDED_LABEL_KEYS = new Set([
  'status',
  'health_category',
  'subdevice_dimensions',
  'mh.last_sync',
  'ufs.last_sync',
  'ufs.nlyte_last_sync',
  'ufs.nlyte_update_time',
]);

// Static lowercased set of base column keys that must never appear as duplicate
// `labels.*` filters — always includes `host_group`, even in Pixel workspace
// where the top-level `host_group` selector is hidden.
const SUPERSEDED_BASE_LABEL_KEYS = new Set([
  'run_target',
  'host_group',
  'lab_name',
  'hostname',
  'id',
  'realm',
]);

interface BaseFilterSpec {
  readonly key: string;
  readonly label: string;
}

const getBaseFilterSpecs = (
  workspace: AndroidPageWorkspace,
): readonly BaseFilterSpec[] => {
  const specs: BaseFilterSpec[] = [{ key: 'run_target', label: 'Run Target' }];
  if (workspace !== 'Pixel') {
    specs.push({ key: 'host_group', label: 'Host Group' });
  }
  specs.push(
    { key: 'lab_name', label: 'Lab Name' },
    { key: 'hostname', label: 'Hostname' },
    { key: 'id', label: 'Device ID' },
    { key: 'realm', label: 'Realm' },
  );
  return specs;
};

export const useAndroidHealthFilterBuilders = (
  workspace: AndroidPageWorkspace,
  currentFiltersAIP160?: string | null,
) => {
  const dimensionsQuery = useDeviceDimensions({ platform: Platform.ANDROID });
  const isLoading = dimensionsQuery.isPending;
  const [searchParams] = useSyncedSearchParams();

  const rawFilters =
    (currentFiltersAIP160 !== undefined
      ? currentFiltersAIP160
      : searchParams.get(FILTERS_PARAM_KEY)) ?? '';

  const filterBuilders = useMemo(() => {
    const builders: Record<string, StringListFilterCategoryBuilder> = {};
    const baseDims = dimensionsQuery.data?.baseDimensions ?? {};
    const labelDims = dimensionsQuery.data?.labels ?? {};
    const baseSpecs = getBaseFilterSpecs(workspace);

    for (const spec of baseSpecs) {
      let values = [...(baseDims[spec.key]?.values ?? [])];
      if (spec.key === 'host_group') {
        values = values.filter((v) => v !== 'pte_labs');
      }
      builders[spec.key] = new StringListFilterCategoryBuilder()
        .setLabel(spec.label)
        .setOptions(values.map((v) => ({ label: v, value: v })))
        .setAllowUnknownOptions(
          spec.key === 'run_target' || spec.key === 'host_group',
        )
        .setIsLoading(isLoading);
    }

    for (const [labelKey, lv] of Object.entries(labelDims)) {
      const lowerKey = labelKey.toLowerCase();
      if (
        EXCLUDED_LABEL_KEYS.has(lowerKey) ||
        SUPERSEDED_BASE_LABEL_KEYS.has(lowerKey)
      ) {
        continue;
      }
      if (lv.values.length === 0 && !isLoading) continue;
      const filterKey = `labels."${labelKey}"`;
      builders[filterKey] = new StringListFilterCategoryBuilder()
        .setLabel(getAndroidColumnHeader(labelKey, workspace))
        .setOptions(lv.values.map((v) => ({ label: v, value: v })))
        .setIsLoading(isLoading);
    }

    // Preserve allowed URL/slice filters immediately during cold-cache loads.
    // All allowed base columns are already registered above, so any remaining
    // key is either an allowed dynamic `labels.*` filter or a disallowed key.
    if (isLoading) {
      addColdCachePlaceholderBuilders(builders, rawFilters, (rawKey, clean) => {
        if (!rawKey.startsWith('labels.')) return null;
        const lower = clean.toLowerCase();
        if (
          EXCLUDED_LABEL_KEYS.has(lower) ||
          SUPERSEDED_BASE_LABEL_KEYS.has(lower)
        ) {
          return null;
        }
        return {
          key: `labels."${clean}"`,
          label: getAndroidColumnHeader(clean, workspace),
        };
      });
    }

    return builders;
  }, [dimensionsQuery.data, isLoading, workspace, rawFilters]);

  return useMemo(
    () => ({ filterBuilders, isLoading }),
    [filterBuilders, isLoading],
  );
};

export const useAndroidHealthFilters = (workspace: AndroidPageWorkspace) => {
  const { filterBuilders, isLoading } =
    useAndroidHealthFilterBuilders(workspace);
  return useHealthFiltersFromBuilders(
    filterBuilders,
    isLoading,
    `android_health_${workspace.toLowerCase()}`,
  );
};

export const useAndroidHealthFilterState = (
  workspace: AndroidPageWorkspace,
  initialAip160?: string | null,
  onFilterChange?: (nextAip160: string) => void,
) => {
  const { filterBuilders, isLoading } = useAndroidHealthFilterBuilders(
    workspace,
    initialAip160,
  );
  return useHealthFilterStateFromBuilders(
    filterBuilders,
    isLoading,
    initialAip160,
    onFilterChange,
  );
};
