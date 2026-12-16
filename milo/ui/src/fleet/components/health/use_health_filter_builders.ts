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

import { normalizeFilterKey } from '@/fleet/components/filters/normalize_filter_key';
import { StringListFilterCategoryBuilder } from '@/fleet/components/filters/string_list_filter';
import {
  constructFiltersFromAIP160,
  FilterCategory,
  useFilters,
  useFilterState,
  useTrackedFilterChange,
} from '@/fleet/components/filters/use_filters';

/**
 * Adds loading placeholder builders for any filter keys present in `rawFilters`
 * while dimensions are still fetching, so URL / saved-slice filters parse and
 * stay active immediately during cold-cache loads.
 */
export const addColdCachePlaceholderBuilders = (
  builders: Record<string, StringListFilterCategoryBuilder>,
  rawFilters: string | null | undefined,
  resolveBuilder: (
    rawKey: string,
    cleanKey: string,
  ) => { readonly key: string; readonly label: string } | null,
) => {
  if (!rawFilters) return;
  const parsed = constructFiltersFromAIP160(rawFilters);
  if (parsed.isError) return;
  const existingKeys = new Set(
    Object.keys(builders).map((k) => normalizeFilterKey(k).toLowerCase()),
  );
  for (const rawKey of Object.keys(parsed.terms)) {
    const cleanKey = normalizeFilterKey(rawKey);
    const normKey = cleanKey.toLowerCase();
    if (existingKeys.has(normKey)) continue;
    const resolved = resolveBuilder(rawKey, cleanKey);
    if (!resolved) continue;
    builders[resolved.key] = new StringListFilterCategoryBuilder()
      .setLabel(resolved.label)
      .setOptions([])
      .setIsLoading(true);
    existingKeys.add(normKey);
  }
};

/**
 * Shared wrapper binding health filter builders to URL-synced `useFilters`
 * with GA4 filter-change tracking.
 */
export const useHealthFiltersFromBuilders = <TKey extends string = string>(
  filterBuilders: Record<TKey, StringListFilterCategoryBuilder>,
  isLoading: boolean,
  componentName: string,
  onApply?: (searchParams: URLSearchParams) => URLSearchParams | void,
): {
  filterValues: Record<TKey, FilterCategory> | undefined;
  aip160: () => string;
  isLoading: boolean;
  warnings: string[];
  setFiltersBatch: (updates: Record<string, string[]>) => void;
} => {
  const onFilterChange = useTrackedFilterChange(onApply, componentName);
  const { filterValues, aip160, warnings, setFiltersBatch } = useFilters(
    filterBuilders,
    {
      areFilterValuesLoading: isLoading,
      onFilterChange,
    },
  );

  return useMemo(
    () => ({
      filterValues: filterValues as Record<TKey, FilterCategory> | undefined,
      aip160,
      isLoading,
      warnings,
      setFiltersBatch,
    }),
    [filterValues, aip160, isLoading, warnings, setFiltersBatch],
  );
};

/**
 * Shared wrapper binding health filter builders to controlled `useFilterState`
 * (e.g. inside saved health slice dialogs).
 */
export const useHealthFilterStateFromBuilders = (
  filterBuilders: Record<string, StringListFilterCategoryBuilder>,
  isLoading: boolean,
  initialAip160?: string | null,
  onFilterChange?: (nextAip160: string) => void,
): {
  filterValues: Record<string, FilterCategory> | undefined;
  filterCategoryDatas: FilterCategory[];
  aip160: () => string;
  isLoading: boolean;
  warnings: string[];
  setFiltersBatch: (updates: Record<string, string[]>) => void;
} => {
  const { filterValues, aip160, warnings, setFiltersBatch } = useFilterState(
    filterBuilders,
    initialAip160 ?? null,
    onFilterChange,
    { areFilterValuesLoading: isLoading },
  );

  const filterCategoryDatas = useMemo<FilterCategory[]>(
    () => (filterValues ? Object.values(filterValues) : []),
    [filterValues],
  );

  return useMemo(
    () => ({
      filterValues: filterValues as Record<string, FilterCategory> | undefined,
      filterCategoryDatas,
      aip160,
      isLoading,
      warnings,
      setFiltersBatch,
    }),
    [
      filterValues,
      filterCategoryDatas,
      aip160,
      isLoading,
      warnings,
      setFiltersBatch,
    ],
  );
};
