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

import { useCallback, useMemo, useEffect, useRef } from 'react';

import { FILTERS_PARAM_KEY } from '@/fleet/constants/param_keys';
import { useFleetAnalytics } from '@/fleet/hooks/use_fleet_analytics';
import * as ast from '@/fleet/utils/aip160/ast/ast';
import { parseFilter } from '@/fleet/utils/aip160/parser/parser';
import { useWarnings } from '@/fleet/utils/use_warnings';
import { useSyncedSearchParams } from '@/generic_libs/hooks/synced_search_params';

import { LoadingFilterCategory } from './loading_filter';
import { memberToKey, normalizeFilterKey } from './normalize_filter_key';
import { UnrecognizedFilterCategory } from './unrecognized_filter';

export type FilterValuesFromBuilders<T> = {
  [Key in keyof T]: T[Key] extends FilterCategoryBuilder<infer FC> ? FC : never;
};

interface SupportsBatchUpdate {
  setSelectedOptions(
    values: string[],
    silent: boolean,
    allowUnknown?: boolean,
  ): void;
}

function supportsBatchUpdate(
  f: FilterCategory,
): f is FilterCategory & SupportsBatchUpdate {
  return 'setSelectedOptions' in f;
}

export const serializeFilters = (
  filterValues: Record<string, FilterCategory>,
): string => {
  return Object.values(filterValues)
    .filter((f) => f.isActive())
    .map((f) => f.toAIP160())
    .filter((f) => f !== '')
    .join(' AND ');
};

export const MAX_GA4_PARAM_LENGTH = 100;

const extractFilterFieldSignatureMap = (
  filtersAIP160: string | null | undefined,
): Map<string, string> => {
  const map = new Map<string, string>();
  if (!filtersAIP160 || !filtersAIP160.trim()) {
    return map;
  }
  const parsed = constructFiltersFromAIP160(filtersAIP160);
  if (parsed.isError) {
    return map;
  }
  for (const [rawKey, terms] of Object.entries(parsed.terms)) {
    const key = normalizeFilterKey(rawKey);
    const sig = JSON.stringify(terms);
    const prev = map.get(key);
    map.set(key, prev ? `${prev}|${sig}` : sig);
  }
  return map;
};

export const extractActiveFilterFields = (
  filtersAIP160: string | null | undefined,
): string[] => {
  return [...extractFilterFieldSignatureMap(filtersAIP160).keys()].sort();
};

export const extractChangedFilterFields = (
  prevAIP160: string | null | undefined,
  nextAIP160: string | null | undefined,
): string[] => {
  const prevMap = extractFilterFieldSignatureMap(prevAIP160);
  const nextMap = extractFilterFieldSignatureMap(nextAIP160);
  const allKeys = new Set<string>([...prevMap.keys(), ...nextMap.keys()]);
  const changed: string[] = [];
  for (const key of allKeys) {
    if (prevMap.get(key) !== nextMap.get(key)) {
      changed.push(key);
    }
  }
  return changed.sort();
};

export const formatTrackedFilterFields = (
  fields: readonly string[],
  maxLength = MAX_GA4_PARAM_LENGTH,
): string => {
  const joined = fields.join(',');
  if (joined.length <= maxLength) {
    return joined;
  }
  return joined.slice(0, maxLength);
};

export const useTrackedFilterChange = (
  onFilterChange?: (searchParams: URLSearchParams) => URLSearchParams | void,
  componentName = 'device_list_filter',
) => {
  const { trackEvent } = useFleetAnalytics();
  const [searchParams] = useSyncedSearchParams();
  const prevFilterRef = useRef(searchParams.get(FILTERS_PARAM_KEY));
  prevFilterRef.current = searchParams.get(FILTERS_PARAM_KEY);

  return useCallback(
    (nextSearchParams: URLSearchParams) => {
      const nextFilter = nextSearchParams.get(FILTERS_PARAM_KEY);
      const changedFields = extractChangedFilterFields(
        prevFilterRef.current,
        nextFilter,
      );
      const fieldsToReport =
        changedFields.length > 0
          ? changedFields
          : extractActiveFilterFields(nextFilter);
      trackEvent('filter_changed', {
        componentName,
        editedFields: formatTrackedFilterFields(fieldsToReport),
        fieldCount: fieldsToReport.length,
      });
      return onFilterChange?.(nextSearchParams) ?? nextSearchParams;
    },
    [componentName, onFilterChange, trackEvent],
  );
};

export const useFilterState = <
  T extends Record<string, FilterCategoryBuilder<FilterCategory>>,
>(
  rawBuilders: T | undefined,
  aip160String: string | null,
  onFilterChange?: (nextAip160: string) => void,
  options: {
    areFilterValuesLoading?: boolean;
    preserveUnrecognizedFilters?: boolean;
    formatLoadingFilterKey?: (rawKey: string) => string;
  } = {},
): {
  filterValues: FilterValuesFromBuilders<T> | undefined;
  aip160: () => string;
  warnings: string[];
  filterErrors: string[];
  setFiltersBatch: (updates: Record<string, string[]>) => void;
} => {
  const {
    areFilterValuesLoading = false,
    preserveUnrecognizedFilters = false,
  } = options;
  const [warnings, addWarning] = useWarnings();

  const onFilterChangeRef = useRef(onFilterChange);
  onFilterChangeRef.current = onFilterChange;

  const formatLoadingFilterKeyRef = useRef(options.formatLoadingFilterKey);
  formatLoadingFilterKeyRef.current = options.formatLoadingFilterKey;

  const aip160Ref = useRef(aip160String);
  aip160Ref.current = aip160String;

  // Stabilize builders to prevent infinite loops if the parent passes a new object every render.
  // eslint-disable-next-line react-hooks/exhaustive-deps
  const builders = useMemo(() => rawBuilders, [JSON.stringify(rawBuilders)]);

  const handleFilterUpdate = useCallback(
    (newFilters: Record<string, FilterCategory>): void => {
      const nextAip160 = serializeFilters(newFilters);
      if (nextAip160 !== (aip160Ref.current ?? '')) {
        onFilterChangeRef.current?.(nextAip160);
      }
    },
    [],
  );

  const [filterValues, warningsFromBuilder, hasParseError]: [
    FilterValuesFromBuilders<T> | undefined,
    string[],
    boolean,
  ] = useMemo(() => {
    if (builders === undefined) return [undefined, [], false];

    const { filters, warnings, hasParseError } = buildFilters(
      builders,
      handleFilterUpdate,
      aip160String,
      areFilterValuesLoading || false,
      {
        preserveUnrecognizedFilters,
        formatLoadingFilterKey: formatLoadingFilterKeyRef.current,
      },
    );

    return [filters, warnings, hasParseError];
  }, [
    builders,
    aip160String,
    areFilterValuesLoading,
    preserveUnrecognizedFilters,
    handleFilterUpdate,
  ]);

  useEffect(() => {
    if (
      filterValues !== undefined &&
      !Object.values(filterValues).some(
        (o) => o instanceof LoadingFilterCategory,
      )
    ) {
      const currentSerialized = serializeFilters(
        filterValues as Record<string, FilterCategory>,
      );
      if (aip160Ref.current === null && currentSerialized !== '') {
        onFilterChangeRef.current?.(currentSerialized);
      }
    }
  }, [filterValues]);

  useEffect(() => {
    warningsFromBuilder.forEach((w) => addWarning(w));
  }, [warningsFromBuilder, addWarning]);

  const aip160 = useCallback(() => {
    if (hasParseError && !preserveUnrecognizedFilters) return '';
    if (!filterValues) return aip160String || '';
    return serializeFilters(filterValues as Record<string, FilterCategory>);
  }, [filterValues, aip160String, hasParseError, preserveUnrecognizedFilters]);

  const setFiltersBatch = useCallback(
    (updates: Record<string, string[]>) => {
      if (!filterValues) return;

      const newFilters = { ...filterValues } as unknown as Record<
        string,
        FilterCategory
      >;

      for (const [key, values] of Object.entries(updates)) {
        const f = newFilters[key];
        if (f && supportsBatchUpdate(f)) {
          f.setSelectedOptions(values, true, true);
        }
      }

      handleFilterUpdate(newFilters);
    },
    [filterValues, handleFilterUpdate],
  );

  return {
    filterValues,
    aip160,
    warnings,
    filterErrors: warningsFromBuilder,
    setFiltersBatch,
  };
};

export const useFilters = <
  T extends Record<string, FilterCategoryBuilder<FilterCategory>>,
>(
  rawBuilders: T | undefined,
  options: {
    areFilterValuesLoading?: boolean;
    onFilterChange?: (searchParams: URLSearchParams) => URLSearchParams | void;
    formatLoadingFilterKey?: (rawKey: string) => string;
  } = {},
): {
  filterValues: FilterValuesFromBuilders<T> | undefined;
  aip160: () => string;
  warnings: string[];
  filterErrors: string[];
  setFiltersBatch: (updates: Record<string, string[]>) => void;
} => {
  const { areFilterValuesLoading = false, onFilterChange } = options;
  const [searchParams, setSearchParams] = useSyncedSearchParams();
  const filtersAIP160 = searchParams.get(FILTERS_PARAM_KEY);

  const onFilterChangeRef = useRef(onFilterChange);
  onFilterChangeRef.current = onFilterChange;

  const filtersRef = useRef(filtersAIP160);
  filtersRef.current = filtersAIP160;

  const handleFilterChange = useCallback(
    (nextAip160: string): void => {
      setSearchParams(
        (prev: URLSearchParams) => {
          const isFilterUnchanged =
            nextAip160 === (prev.get(FILTERS_PARAM_KEY) ?? '') &&
            nextAip160 === (filtersRef.current ?? '');
          if (isFilterUnchanged) {
            return prev;
          }

          let next = new URLSearchParams(prev);
          next.set(FILTERS_PARAM_KEY, nextAip160);

          if (nextAip160 !== (filtersRef.current ?? '')) {
            next = onFilterChangeRef.current?.(next) ?? next;
          }

          return next;
        },
        { replace: filtersRef.current === null },
      );
    },
    [setSearchParams],
  );

  return useFilterState(rawBuilders, filtersAIP160, handleFilterChange, {
    areFilterValuesLoading,
    formatLoadingFilterKey: options.formatLoadingFilterKey,
  });
};

export type BuildResult<T> =
  | { isError: false; value: T; warnings: string[] }
  | { isError: true; error: string };

export interface FilterCategoryBuilder<T extends FilterCategory> {
  isFilledIn(): boolean;
  build(
    key: string,
    reRender: (newFilter: T) => void,
    // If the url is missing FILTERS_PARAM_KEY terms will equal null
    terms: (ast.Term & { simple: ast.Restriction })[] | null,
  ): BuildResult<T>;
}

export interface FilterCategory {
  key: string;
  label: string;

  toAIP160(): string;
  render(
    childrenSearchQuery: string,
    onNavigateUp: (e: React.KeyboardEvent) => void,
    onApply: () => void,
    onClose: () => void,
    ref?: React.Ref<unknown>,
  ): React.ReactNode;
  getChipLabel: () => string;
  isActive: () => boolean;
  clear: () => void;
  getChildrenSearchScore: (searchQuery: string) => number;
  setReRender: (reRender: (newFilter: FilterCategory) => void) => void;
}

export type ParseResult =
  | {
      isError: false;
      terms: Record<string, (ast.Term & { simple: ast.Restriction })[]>;
    }
  | { isError: true; error: string };

export const constructFiltersFromAIP160 = (
  filtersAIP160: string,
): ParseResult => {
  const wrapper = (node: ast.Node | null): ParseResult => {
    if (!node) return { isError: false, terms: {} };

    switch (node.kind) {
      case 'Filter':
        return node.expression
          ? wrapper(node.expression)
          : { isError: false, terms: {} };
      case 'Expression':
        return node.sequences.reduce(
          (acc, seq) => {
            if (acc.isError) {
              return acc;
            }

            const restrictions = wrapper(seq);
            if (restrictions.isError) {
              return restrictions;
            }
            for (const [key, value] of Object.entries(restrictions.terms)) {
              if (!acc.terms[key]) {
                acc.terms[key] = [];
              }
              acc.terms[key].push(...value);
            }
            return { isError: false, terms: acc.terms };
          },
          { isError: false, terms: {} } as ParseResult,
        );
      case 'Sequence':
        return node.factors.reduce(
          (acc, seq) => {
            if (acc.isError) {
              return acc;
            }

            const restrictions = wrapper(seq);
            if (restrictions.isError) {
              return restrictions;
            }
            for (const [key, value] of Object.entries(restrictions.terms)) {
              if (!acc.terms[key]) {
                acc.terms[key] = [];
              }
              acc.terms[key].push(...value);
            }
            return { isError: false, terms: acc.terms };
          },
          { isError: false, terms: {} } as ParseResult,
        );
      case 'Factor':
        const wrappedTerms = combineWrappedResults(node.terms.map(wrapper));
        if (wrappedTerms.isError) return wrappedTerms;

        if (node.terms.length > 1 && Object.keys(wrappedTerms.terms).length > 1)
          return {
            isError: true,
            error: 'OR between filters is not supported yet',
          };

        return wrappedTerms;
      case 'Term':
        if (node.simple.kind === 'Restriction') {
          return {
            isError: false,
            terms: {
              [memberToKey(node.simple.comparable.member)]: [
                {
                  kind: 'Term',
                  negated: node.negated,
                  simple: node.simple,
                },
              ],
            },
          };
        }

        const result = wrapper(node.simple);
        if (result.isError) return result;

        if (node.negated) {
          const negatedTerms: Record<
            string,
            (ast.Term & { simple: ast.Restriction })[]
          > = {};
          for (const [key, terms] of Object.entries(result.terms)) {
            negatedTerms[key] = terms.map((t) => ({
              ...t,
              negated: !t.negated,
            }));
          }
          return { isError: false, terms: negatedTerms };
        }

        return result;
      case 'Restriction':
      case 'Comparable':
      case 'Member':
      case 'Value':
        return {
          isError: true,
          error: 'Something went wrong while parsing the filters.',
        };
    }
  };

  const parseResult = parseFilter(filtersAIP160);
  if (parseResult.isError) {
    return { isError: true, error: parseResult.error };
  }

  return wrapper(parseResult.ast);
};

export function buildFilters<
  T extends Record<string, FilterCategoryBuilder<FilterCategory>>,
>(
  builders: T,
  onFilterUpdate: (filterValues: Record<string, FilterCategory>) => void,
  filtersAIP160: string | null,
  areFilterValuesLoading: boolean,
  options: {
    preserveUnrecognizedFilters?: boolean;
    formatLoadingFilterKey?: (rawKey: string) => string;
  } = {},
): {
  filters: FilterValuesFromBuilders<T> | undefined;
  warnings: string[];
  hasParseError: boolean;
} {
  const { preserveUnrecognizedFilters = false } = options;
  const formatLoadingFilterKey = options.formatLoadingFilterKey;
  const parseResult =
    filtersAIP160 === null ? null : constructFiltersFromAIP160(filtersAIP160);

  const filters: Record<string, FilterCategory> = {};
  const warnings: string[] = [];
  let hasParseError = false;

  if (parseResult?.isError) {
    warnings.push(
      `There was an error parsing your filters: ${parseResult.error}`,
    );
    hasParseError = true;
  }

  for (const [key, bob] of Object.entries(builders)) {
    if (!bob.isFilledIn()) {
      throw new Error(`Builder ${key} is not filled in: ${bob}`);
    }

    let terms = null;
    if (parseResult !== null && !parseResult.isError) {
      const matchKey = normalizeFilterKey(key).toLowerCase();
      const matches = Object.entries(parseResult.terms).filter(
        ([k]) => normalizeFilterKey(k).toLowerCase() === matchKey,
      );
      terms = parseResult.terms[key] ?? matches[0]?.[1] ?? [];
    }
    const result = bob.build(key, () => {}, terms);
    if (result.isError) {
      if (!areFilterValuesLoading) {
        warnings.push(`Error with ${key}: ${result.error}`);
      }
    } else {
      const category = result.value;

      filters[key] = category;
      if (result.warnings.length > 0 && !areFilterValuesLoading) {
        warnings.push(
          ...result.warnings.map((w) => `Warning with ${key}: ${w}`),
        );
      }
    }
  }

  if (parseResult !== null && !parseResult.isError) {
    const unmatchedEntries = Object.entries(parseResult.terms).filter(
      ([key]) => {
        const matchKey = normalizeFilterKey(key).toLowerCase();
        return !Object.keys(filters).some(
          (k) => normalizeFilterKey(k).toLowerCase() === matchKey,
        );
      },
    );
    if (areFilterValuesLoading) {
      // Order base keys before `labels.*` keys, sorted alphabetically to match
      // hydrated dimension order while merging colliding normalized keys.
      unmatchedEntries.sort(([a], [b]) => {
        const aIsLabel = /^"?labels"?\./.test(a);
        const bIsLabel = /^"?labels"?\./.test(b);
        if (aIsLabel !== bIsLabel) return aIsLabel ? 1 : -1;
        return normalizeFilterKey(a)
          .toLowerCase()
          .localeCompare(normalizeFilterKey(b).toLowerCase());
      });
      const merged = new Map<string, (typeof unmatchedEntries)[number][1]>();
      for (const [key, terms] of unmatchedEntries) {
        const resolved = formatLoadingFilterKey?.(key) ?? key;
        merged.set(resolved, [...(merged.get(resolved) ?? []), ...terms]);
      }
      for (const [resolved, terms] of merged) {
        filters[resolved] = new LoadingFilterCategory(resolved, terms);
      }
    } else {
      for (const [key] of unmatchedEntries) {
        warnings.push(`${key} is not a valid filter`);
      }
    }
  }

  let resultFilters = filters;
  if (
    preserveUnrecognizedFilters &&
    !areFilterValuesLoading &&
    filtersAIP160?.trim() &&
    (hasParseError || warnings.length > 0)
  ) {
    const trimmed = filtersAIP160.trim();
    const warningMessage = `${warnings.join('; ')}. Active rule: ${trimmed}. Remove this chip to replace it.`;
    resultFilters = {
      __unrecognized__: new UnrecognizedFilterCategory(trimmed, warningMessage),
    };
    for (const [key, bob] of Object.entries(builders)) {
      const emptyResult = bob.build(key, () => {}, []);
      if (!emptyResult.isError) {
        resultFilters[key] = emptyResult.value;
      }
    }
  }

  for (const [key, filter] of Object.entries(resultFilters)) {
    filter.setReRender((newF) =>
      onFilterUpdate({ ...resultFilters, [key]: newF }),
    );
  }

  return {
    filters: resultFilters as FilterValuesFromBuilders<T>,
    warnings,
    hasParseError,
  };
}

function combineWrappedResults(wrapped: ParseResult[]) {
  const out: ParseResult = { isError: false, terms: {} };

  for (const w of wrapped) {
    if (w.isError) return w;

    for (const [key, val] of Object.entries(w.terms)) {
      if (!out.terms[key]) {
        out.terms[key] = [];
      }
      out.terms[key].push(...val);
    }
  }
  return out;
}
