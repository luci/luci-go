// Copyright 2025 The LUCI Authors.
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
  emptyPageTokenUpdater,
  PagerContext,
} from '@/common/components/params_pager';
import { FILTERS_PARAM_KEY } from '@/fleet/constants/param_keys';
import { DateFilterValue, SelectedOptions } from '@/fleet/types';

import { DateFilterCategoryData } from '../components/filters/date_filter';
import { StringListFilterCategoryBuilder } from '../components/filters/string_list_filter';
import { OrderBy, OrderByDirection } from '../hooks/order_by';

/**
 * Takes an existing set of URLSearchParams and updates that object with a
 * new set of values.
 *
 * @param searchParams existing URLParams
 * @param key query parameter name
 * @param value query parameter value
 * @returns new URLSearchParams instance
 */
export const addOrUpdateQueryParam = (
  searchParams: URLSearchParams,
  key: string,
  value: string,
) => {
  const newParams = new URLSearchParams(searchParams.toString());
  newParams.set(key, value);
  return newParams;
};

export function getVisibilityModel(
  allColumns: string[],
  visibleColumns: string[],
): Record<string, boolean> {
  return allColumns.reduce(
    (acc, val) => ({
      ...acc,
      [val]: visibleColumns.includes(val),
    }),
    {},
  );
}

export function parseOrderByParam(orderByParam: string): OrderBy | null {
  const [field, direction] = orderByParam.split(' ');

  if (!field) {
    return null;
  }

  return {
    field: field,
    direction:
      direction === OrderByDirection.DESC
        ? OrderByDirection.DESC
        : OrderByDirection.ASC,
  };
}

export function escapeAipValue(val: string): string {
  return val
    .replace(/\\/g, '\\\\')
    .replace(/"/g, '\\"')
    .replace(/\n/g, '\\n')
    .replace(/\r/g, '\\r')
    .replace(/\t/g, '\\t');
}

export function quoteAipKey(key: string): string {
  if (key.startsWith('"') && key.endsWith('"')) return key;
  if (/^[a-zA-Z0-9_]+$/.test(key)) return key;
  if (key.includes('.')) {
    const [prefix, ...rest] = key.split('.');
    const sub = rest.join('.').replace(/"/g, '');
    return `${prefix}."${sub}"`;
  }
  return `"${key}"`;
}

export function formatAipClause(
  name: string,
  values: string[],
  comparator: ':' | '=' = '=',
): string {
  if (!values?.length) return '';
  const qName = quoteAipKey(name);
  const result = new StringListFilterCategoryBuilder()
    .setLabel(name)
    .setComparator(comparator)
    .setOptions(values.map((v) => ({ label: v, value: v })))
    .setDefaultOptions(values)
    .build(qName, () => {}, null);
  if (result.isError) return '';
  return result.value.toAIP160();
}

export function combineAipFilters(base: string, clause: string): string {
  if (!base) return clause;
  if (!clause) return base;
  return `${base} AND ${clause}`;
}

/**
 * Strips redundant balanced outer parentheses so `(model = "brya")` and
 * `model = "brya"` compare equal without breaking expressions like `(A) AND (B)`.
 */
export function stripOuterParentheses(raw: string): string {
  let s = raw.trim();
  while (s.startsWith('(') && s.endsWith(')')) {
    let depth = 0;
    let inQuotes = false;
    let escaped = false;
    let wrapsWhole = true;
    for (let i = 0; i < s.length; i++) {
      const ch = s[i];
      if (escaped) {
        escaped = false;
        continue;
      }
      if (ch === '\\' && inQuotes) {
        escaped = true;
        continue;
      }
      if (ch === '"') {
        inQuotes = !inQuotes;
        continue;
      }
      if (inQuotes) continue;
      if (ch === '(') depth++;
      else if (ch === ')') {
        depth--;
        if (depth === 0 && i < s.length - 1) {
          wrapsWhole = false;
          break;
        }
      }
    }
    if (!wrapsWhole || depth !== 0) break;
    s = s.slice(1, -1).trim();
  }
  return s;
}

/**
 * Safely combines two AIP-160 filter expressions using AND, wrapping non-empty
 * expressions in parentheses to preserve boolean operator precedence (e.g. when
 * either side contains OR disjunctions).
 *
 * TODO(b/569891683): Audit existing callers of combineAipFilters across other
 * pages to see if they can be safely migrated or unified with this function.
 */
export function combineAipFiltersWithParentheses(
  base?: string,
  clause?: string,
): string {
  const b = base?.trim();
  const c = clause?.trim();
  if (b && c) {
    // Compare ignoring balanced outer parentheses so `(A)` and `A` short-circuit
    // cleanly without emitting `(A) AND (A)` or splitting React Query cache keys.
    if (stripOuterParentheses(b) === stripOuterParentheses(c)) return b;
    return `(${b}) AND (${c})`;
  }
  return b || c || '';
}

/**
 * Returns a filter query string, falling back to legacy URL parameters (`filter`, `q`, `f`, `search`)
 * when `filters` is not present, and auto-wrapping bare query tokens into `id = "raw"`.
 *
 * Note: Legacy query fallback (`?q=`, `?f=`) is maintained for backwards compatibility
 * during transition. For all new components and URLs, use `searchParams.get(FILTERS_PARAM_KEY)` or
 * modern AIP-160 filtering hooks directly.
 */
export function getLegacyFilterOrQuery(
  searchParams: URLSearchParams | undefined,
): string {
  if (!searchParams) return '';
  const raw =
    searchParams.get(FILTERS_PARAM_KEY) ||
    searchParams.get('filter') ||
    searchParams.get('q') ||
    searchParams.get('f') ||
    searchParams.get('search') ||
    '';
  if (!raw) return '';
  if (!raw.includes('=') && !raw.includes(':') && !raw.includes('(')) {
    return `id = "${escapeAipValue(raw)}"`;
  }
  return raw;
}

export function formatDateAipClause(
  name: string,
  value: DateFilterValue,
): string {
  const qName = quoteAipKey(name);
  const result = DateFilterCategoryData.create(name, qName, () => {}, null);
  if (result.isError) return '';
  result.value.value = value;
  return result.value.toAIP160();
}

export function getFilterQueryString(
  filters: SelectedOptions,
  searchParams: URLSearchParams | undefined,
  pagerContext?: PagerContext,
): string {
  let newSearchParams = new URLSearchParams(searchParams);
  if (pagerContext) {
    newSearchParams = emptyPageTokenUpdater(pagerContext)(newSearchParams);
  }
  let currentFilters = newSearchParams.get(FILTERS_PARAM_KEY) ?? '';
  for (const [name, values] of Object.entries(filters)) {
    const clause = Array.isArray(values)
      ? formatAipClause(name, values)
      : formatDateAipClause(name, values);
    currentFilters = combineAipFilters(currentFilters, clause);
  }
  if (currentFilters) {
    newSearchParams.set(FILTERS_PARAM_KEY, currentFilters);
  } else {
    newSearchParams.delete(FILTERS_PARAM_KEY);
  }
  return '?' + newSearchParams.toString();
}
