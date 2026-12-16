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
import { getFieldDefinition } from '@/fleet/pages/device_list_page/chromeos/chromeos_fields';
import { useChromeOSFields } from '@/fleet/pages/device_list_page/chromeos/use_chromeos_available_columns';
import { useSyncedSearchParams } from '@/generic_libs/hooks/synced_search_params';

import { HEALTH_FILTER_CONFIGS, HealthFilterKey } from './filter_constants';

export { HEALTH_FILTER_CONFIGS, type HealthFilterKey };

export const useHealthFilterBuilders = (
  currentFiltersAIP160?: string | null,
): {
  filterBuilders: Record<HealthFilterKey, StringListFilterCategoryBuilder>;
  isLoading: boolean;
} => {
  const { availableFields, getValues, isLoading } = useChromeOSFields();
  const [searchParams] = useSyncedSearchParams();
  const rawFilters =
    currentFiltersAIP160 !== undefined
      ? currentFiltersAIP160
      : searchParams.get(FILTERS_PARAM_KEY);

  const filterBuilders = useMemo(() => {
    const builders: Record<string, StringListFilterCategoryBuilder> = {};

    // 1. Core health filters (Model, Pool)
    for (const config of Object.values(HEALTH_FILTER_CONFIGS)) {
      const rawValues = getValues(config.dimensionSource);

      builders[config.key] = new StringListFilterCategoryBuilder()
        .setLabel(config.label)
        .setOptions(rawValues.map((v) => ({ label: v, value: v })))
        .setIsLoading(isLoading);
    }

    // 2. Dynamic labels from ChromeOS device dimensions
    const supersededLabelKeys = new Set(
      Object.values(HEALTH_FILTER_CONFIGS).flatMap((c) =>
        c.supersededLabelKeys.map((k) => k.toLowerCase()),
      ),
    );

    availableFields.forEach((def) => {
      // Exclude base and special fields (e.g. type, id, state, realm, current_task)
      if (def.type !== 'label') {
        return;
      }
      if (
        builders[def.filterKey] ||
        supersededLabelKeys.has(def.id.toLowerCase())
      ) {
        return;
      }

      const values = getValues(def.id);
      if (values.length === 0 && !isLoading) {
        return;
      }

      builders[def.filterKey] = new StringListFilterCategoryBuilder()
        .setLabel(def.header)
        .setOptions(values.map((v) => ({ label: v, value: v })))
        .setIsLoading(isLoading);
    });

    // 3. While dimensions are loading, ensure any filter keys currently in the URL have a builder
    // so they are immediately parsed and active without waiting 10s for dimensions.
    if (isLoading) {
      addColdCachePlaceholderBuilders(builders, rawFilters, (_, cleanKey) => {
        const def = getFieldDefinition(cleanKey);
        return { key: def.filterKey, label: def.header };
      });
    }

    return builders;
  }, [availableFields, getValues, isLoading, rawFilters]);

  return useMemo(
    () => ({
      filterBuilders,
      isLoading,
    }),
    [filterBuilders, isLoading],
  );
};

export const useHealthFilters = (
  onApply?: (searchParams: URLSearchParams) => URLSearchParams | void,
) => {
  const { filterBuilders, isLoading } = useHealthFilterBuilders();
  return useHealthFiltersFromBuilders(
    filterBuilders,
    isLoading,
    'health_dashboard_filter',
    onApply,
  );
};

export const useHealthFilterState = (
  initialAip160?: string | null,
  onFilterChange?: (nextAip160: string) => void,
) => {
  const { filterBuilders, isLoading } = useHealthFilterBuilders(initialAip160);
  return useHealthFilterStateFromBuilders(
    filterBuilders,
    isLoading,
    initialAip160,
    onFilterChange,
  );
};
