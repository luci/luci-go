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

import { DateTime } from 'luxon';

import {
  DIMENSION_PREFIX,
  DIMENSION_PREFIX_REGEX,
  GLOBAL_TIME_RANGE_COLUMN,
  STATISTICAL_KEY_COLUMN,
} from '@/crystal_ball/constants';
import {
  MeasurementFilterColumn,
  MeasurementFilterColumn_FilterScope,
  PerfFilter,
  PerfFilterDefault_FilterOperator,
  perfFilterDefault_FilterOperatorFromJSON,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

/**
 * Helper function to widen dynamic scope types for safe TypeScript comparison without unsafe 'as' casting.
 */
const widenScopeType = (val: unknown): string | number => {
  return typeof val === 'string' || typeof val === 'number' ? val : '';
};

/**
 * Filters measurement filter columns to only those suitable as filter dimensions or breakdown table dimensions.
 * Excludes metric keys, the global time range column, statistical key column, and columns with no valid filter scopes.
 */

/**
 * Known columns that are not meant to be used for splitting series because they are too granular or internal identifiers.
 */
const NON_SPLITTABLE_COLUMNS = new Set([
  'ants_invocation_id',
  'ants_test_result_id',
  'build_id',
  'invocation_url',
  'perfetto_artifact_url',
  'stat_key',
  'statistical_key',
  'statistical_significance',
]);

/**
 * Filters measurement filter columns to only those suitable for breaking down / splitting series.
 */
export const getSplittableColumns = (
  columns: readonly MeasurementFilterColumn[],
): MeasurementFilterColumn[] => {
  return getFilterableColumns(columns).filter(
    (c) => !NON_SPLITTABLE_COLUMNS.has(c.column.toLowerCase()),
  );
};

export const getFilterableColumns = (
  columns: readonly MeasurementFilterColumn[],
): MeasurementFilterColumn[] => {
  return columns.filter((c) => {
    if (c.isMetricKey) {
      return false;
    }
    if (c.column === GLOBAL_TIME_RANGE_COLUMN) {
      return false;
    }
    if (c.column === STATISTICAL_KEY_COLUMN) {
      return false;
    }
    return c.applicableScopes?.some((scope) => {
      const s = widenScopeType(scope);
      return (
        s === MeasurementFilterColumn_FilterScope.GLOBAL ||
        s === MeasurementFilterColumn_FilterScope.WIDGET ||
        s === MeasurementFilterColumn_FilterScope.METRIC ||
        s === 'GLOBAL' ||
        s === 'WIDGET' ||
        s === 'METRIC'
      );
    });
  });
};

/**
 * Internal representation of a parsed filter.
 */
export interface ParsedFilter {
  column: string;
  value: string | readonly string[];
  operator: PerfFilterDefault_FilterOperator;
  type: 'number' | 'string';
}

/**
 * Maps relative duration units (e.g. the 'd' in '7d') to luxon duration units.
 */
const RELATIVE_DURATION_UNITS: Record<string, string> = {
  d: 'days',
  h: 'hours',
  m: 'minutes',
  w: 'weeks',
};

/**
 * Expands IN_PAST and BETWEEN operators into AIP-160 compatible comparisons.
 * IN_PAST values (e.g. '7d') are resolved to an absolute UTC timestamp, since
 * relative durations are not valid filter values on the backend.
 *
 * @returns The expanded filters, or undefined if the operator is not a range
 * operator.
 */
const expandRangeOperator = (
  column: string,
  operator: PerfFilterDefault_FilterOperator,
  values: readonly string[],
  type: ParsedFilter['type'],
): ParsedFilter[] | undefined => {
  if (operator === PerfFilterDefault_FilterOperator.IN_PAST) {
    const match = values[0]?.match(/^(\d+)([a-zA-Z])$/);
    if (!match) {
      return [];
    }
    const amount = parseInt(match[1], 10);
    const luxonUnit = RELATIVE_DURATION_UNITS[match[2]] ?? 'days';
    // Truncate to the minute so that filter strings (and therefore react-query
    // keys) stay stable across re-renders. A millisecond-precision timestamp
    // makes every recomputation a brand-new, uncached backend query.
    const computedDate = DateTime.now()
      .minus({ [luxonUnit]: amount })
      .toUTC()
      .startOf('minute')
      .toISO({ suppressMilliseconds: true });
    return computedDate
      ? [
          {
            column,
            value: computedDate,
            operator: PerfFilterDefault_FilterOperator.GREATER_THAN_OR_EQUAL,
            type: 'string',
          },
        ]
      : [];
  }

  if (operator === PerfFilterDefault_FilterOperator.BETWEEN) {
    if (values.length < 2) {
      return [];
    }
    const results: ParsedFilter[] = [];
    if (values[0]) {
      results.push({
        column,
        value: values[0],
        operator: PerfFilterDefault_FilterOperator.GREATER_THAN_OR_EQUAL,
        type,
      });
    }
    if (values[1]) {
      results.push({
        column,
        value: values[1],
        operator: PerfFilterDefault_FilterOperator.LESS_THAN_OR_EQUAL,
        type,
      });
    }
    return results;
  }

  return undefined;
};

/**
 * Parses a single PerfFilter into an array of internal ParsedFilter objects.
 * Handles range operators (IN_PAST, BETWEEN) for both range and text/number
 * input filters, as well as simple text/number filters.
 * Returns empty array if the filter should be excluded (wrong column or current filter ID).
 */
export const parseSingleFilter = (
  f: PerfFilter,
  currentFilterId?: string,
): ParsedFilter[] => {
  if (f.id === currentFilterId) {
    return [];
  }

  if (f.range) {
    const rangeOp =
      f.range.defaultValue?.filterOperator !== undefined
        ? perfFilterDefault_FilterOperatorFromJSON(
            f.range.defaultValue.filterOperator,
          )
        : PerfFilterDefault_FilterOperator.IN_PAST;
    const values = f.range.defaultValue?.values ?? [];
    return expandRangeOperator(f.column, rangeOp, values, 'string') ?? [];
  }

  const results: ParsedFilter[] = [];
  const values =
    f.textInput?.defaultValue?.values ??
    f.numberInput?.defaultValue?.values ??
    [];
  const isNumber = Boolean(f.numberInput);
  const op =
    f.textInput?.defaultValue?.filterOperator !== undefined
      ? perfFilterDefault_FilterOperatorFromJSON(
          f.textInput.defaultValue.filterOperator,
        )
      : f.numberInput?.defaultValue?.filterOperator !== undefined
        ? perfFilterDefault_FilterOperatorFromJSON(
            f.numberInput.defaultValue.filterOperator,
          )
        : PerfFilterDefault_FilterOperator.EQUAL;

  const expandedRange = expandRangeOperator(
    f.column,
    op,
    values,
    isNumber ? 'number' : 'string',
  );
  if (expandedRange) {
    return expandedRange;
  }

  if (
    op === PerfFilterDefault_FilterOperator.IN ||
    op === PerfFilterDefault_FilterOperator.NOT_IN
  ) {
    if (values.length > 0) {
      results.push({
        column: f.column,
        value: values,
        operator: op,
        type: isNumber ? 'number' : 'string',
      });
    }
  } else {
    const val = values[0];
    if (val) {
      results.push({
        column: f.column,
        value: val,
        operator: op,
        type: isNumber ? 'number' : 'string',
      });
    }
  }

  return results;
};

/**
 * Escapes a value for use inside a double-quoted AIP-160 string literal.
 * Backslashes are escaped first so that the escape added for a double quote
 * is not itself escaped.
 */
const escapeFilterString = (val: string): string =>
  val.replace(/\\/g, '\\\\').replace(/"/g, '\\"');

/**
 * Builds an AIP-160 compliant filter string for specified columns based on
 * provided global and widget-level filters.
 *
 * @param columnsToFilterBy - Array of column names to include in the filter.
 * @param globalFilters - Optional readonly array of global filters.
 * @param widgetFilters - Optional readonly array of widget-level filters.
 * @param currentFilterId - Optional ID of the filter currently being edited, to exclude from the result.
 * @returns An AIP-160 compliant filter string.
 */
export const buildFilterString = (
  filters: readonly PerfFilter[],
  currentFilterId?: string,
): string => {
  const parsedFilters: ParsedFilter[] = [];

  filters.forEach((f) => {
    parsedFilters.push(...parseSingleFilter(f, currentFilterId));
  });

  // Eliminate duplicates
  const uniqueFilters = parsedFilters.filter(
    (f, index, self) =>
      index ===
      self.findIndex(
        (t) =>
          t.column === f.column &&
          t.value === f.value &&
          t.operator === f.operator,
      ),
  );

  return uniqueFilters
    .map((f) => {
      const vals = Array.isArray(f.value) ? f.value : [f.value];

      if (
        f.operator === PerfFilterDefault_FilterOperator.IN ||
        f.operator === PerfFilterDefault_FilterOperator.NOT_IN
      ) {
        // AIP-160 has no IN operator, so expand IN to an OR of equalities and
        // NOT IN to an AND of inequalities on the same column.
        const isIn = f.operator === PerfFilterDefault_FilterOperator.IN;
        const conditions = vals.map((v) => {
          const formattedVal =
            f.type === 'number' ? v : `"${escapeFilterString(v)}"`;
          return `${f.column} ${isIn ? '=' : '!='} ${formattedVal}`;
        });
        return isIn && conditions.length > 1
          ? `(${conditions.join(' OR ')})`
          : conditions.join(' AND ');
      }

      const val = vals[0] ?? '';
      let opStr = '=';

      if (f.type === 'number') {
        switch (f.operator) {
          case PerfFilterDefault_FilterOperator.NOT_EQUAL:
            opStr = '!=';
            break;
          case PerfFilterDefault_FilterOperator.GREATER_THAN:
            opStr = '>';
            break;
          case PerfFilterDefault_FilterOperator.GREATER_THAN_OR_EQUAL:
            opStr = '>=';
            break;
          case PerfFilterDefault_FilterOperator.LESS_THAN:
            opStr = '<';
            break;
          case PerfFilterDefault_FilterOperator.LESS_THAN_OR_EQUAL:
            opStr = '<=';
            break;
          case PerfFilterDefault_FilterOperator.EQUAL:
          default:
            opStr = '=';
            break;
        }
        return `${f.column} ${opStr} ${val}`;
      } else {
        let finalVal = val;
        switch (f.operator) {
          case PerfFilterDefault_FilterOperator.STARTS_WITH:
            if (!finalVal.includes('*') && !finalVal.includes('%')) {
              finalVal += '*';
            }
            opStr = '=';
            break;
          case PerfFilterDefault_FilterOperator.NOT_EQUAL:
            opStr = '!=';
            break;
          case PerfFilterDefault_FilterOperator.GREATER_THAN:
            opStr = '>';
            break;
          case PerfFilterDefault_FilterOperator.GREATER_THAN_OR_EQUAL:
            opStr = '>=';
            break;
          case PerfFilterDefault_FilterOperator.LESS_THAN:
            opStr = '<';
            break;
          case PerfFilterDefault_FilterOperator.LESS_THAN_OR_EQUAL:
            opStr = '<=';
            break;
          case PerfFilterDefault_FilterOperator.EQUAL:
          default:
            opStr = '=';
            break;
        }
        const formattedVal = escapeFilterString(finalVal);
        return `${f.column} ${opStr} "${formattedVal}"`;
      }
    })
    .join(' AND ');
};

/**
 * Generates a human-readable label for a PerfFilter, handling multiple values for IN and NOT_IN operators.
 */
export const getFilterLabel = (
  filter: PerfFilter,
  operatorDisplayNames: Record<PerfFilterDefault_FilterOperator, string>,
  columnDisplayNameMap?: Record<string, string>,
): string => {
  const values =
    filter.textInput?.defaultValue?.values ??
    filter.numberInput?.defaultValue?.values ??
    [];
  const op =
    filter.textInput?.defaultValue?.filterOperator !== undefined
      ? perfFilterDefault_FilterOperatorFromJSON(
          filter.textInput.defaultValue.filterOperator,
        )
      : filter.numberInput?.defaultValue?.filterOperator !== undefined
        ? perfFilterDefault_FilterOperatorFromJSON(
            filter.numberInput.defaultValue.filterOperator,
          )
        : PerfFilterDefault_FilterOperator.EQUAL;

  const opStr =
    operatorDisplayNames[op] ?? PerfFilterDefault_FilterOperator[op];
  const isNumber = Boolean(filter.numberInput);
  const columnName = columnDisplayNameMap?.[filter.column] ?? filter.column;

  if (
    op === PerfFilterDefault_FilterOperator.IN ||
    op === PerfFilterDefault_FilterOperator.NOT_IN
  ) {
    const formattedVals = values
      .map((v) => (isNumber ? v : `"${v}"`))
      .join(', ');
    return `${columnName} ${opStr} (${formattedVals})`;
  }

  const val = values[0] ?? '';
  return `${columnName} ${opStr} ${isNumber ? val : `"${val}"`}`;
};

/**
 * Formats a raw column name to a capitalized, friendly name as a fallback.
 * Automatically strips any dynamic dimension prefix 'dim.' (e.g. 'build_branch' -> 'BUILD BRANCH',
 * 'dim.device_id' -> 'DEVICE ID').
 */
export const formatColumnNameFallback = (column: string): string => {
  const cleaned = (column !== '' ? column : 'UNKNOWN')
    .replace(DIMENSION_PREFIX_REGEX, '')
    .replace(/_/g, ' ')
    .toUpperCase();
  return cleaned !== '' ? cleaned : 'UNKNOWN';
};

/**
 * Gets the display name for a filter column, falling back to its raw name if not provided.
 */
export const getColumnDisplayName = (col: MeasurementFilterColumn): string => {
  return (
    (col.displayName ? col.displayName : undefined) ??
    formatColumnNameFallback(col.column)
  );
};

/**
 * Creates a map from raw column name to its display name.
 * Maps both raw keys and 'dim.'-prefixed keys so dynamic dimensions
 * can be resolved regardless of prefix presence.
 */
export const getColumnDisplayNameMap = (
  columns: readonly MeasurementFilterColumn[],
): Record<string, string> => {
  const map: Record<string, string> = {};
  for (const col of columns) {
    if (col.column) {
      const displayName = getColumnDisplayName(col);
      map[col.column] = displayName;
      if (col.column.startsWith(DIMENSION_PREFIX)) {
        map[col.column.slice(DIMENSION_PREFIX.length)] = displayName;
      } else {
        map[`${DIMENSION_PREFIX}${col.column}`] = displayName;
      }
    }
  }
  return map;
};

/**
 * Resolves the display label for a dimension or column name using available
 * metadata and fallbacks.
 *
 * Precedence:
 * 1. Explicit display name provided directly (e.g. from proto section metadata).
 * 2. Lookup in the column display name map by raw key.
 * 3. Lookup in the column display name map without the 'dim.' prefix.
 * 4. Fallback formatting via formatColumnNameFallback (strips 'dim.' and converts to uppercase).
 */
export const getDimensionLabel = (
  rawCol: string,
  explicitDisplayName?: string | null,
  displayNameMap?: Record<string, string>,
): string => {
  if (explicitDisplayName && explicitDisplayName.trim() !== '') {
    return explicitDisplayName;
  }
  if (displayNameMap) {
    const direct = displayNameMap[rawCol];
    if (direct) {
      return direct;
    }
    const strippedKey = rawCol.replace(DIMENSION_PREFIX_REGEX, '');
    const stripped = displayNameMap[strippedKey];
    if (stripped) {
      return stripped;
    }
  }
  return formatColumnNameFallback(rawCol);
};

/**
 * Returns the values that `operator` actually uses: all of them for IN and
 * NOT_IN, the first two for BETWEEN, none for operators that take no value
 * (IS_EMPTY, IS_NOT_EMPTY, IS_NULL, IS_NOT_NULL, IS_TRUE, IS_FALSE; see
 * NO_VALUE_OPERATORS in the backend), and only the first one otherwise.
 *
 * Use this whenever a filter's operator changes so that the filter never
 * stores values that its editor does not show and the backend ignores.
 * `values` defaults to an empty list because raw proto3 JSON omits empty
 * repeated fields.
 */
export const trimValuesForOperator = (
  operator: PerfFilterDefault_FilterOperator,
  values: readonly string[] = [],
): string[] => {
  switch (operator) {
    case PerfFilterDefault_FilterOperator.IN:
    case PerfFilterDefault_FilterOperator.NOT_IN:
      return [...values];
    case PerfFilterDefault_FilterOperator.BETWEEN:
      return values.slice(0, 2);
    case PerfFilterDefault_FilterOperator.IS_EMPTY:
    case PerfFilterDefault_FilterOperator.IS_FALSE:
    case PerfFilterDefault_FilterOperator.IS_NOT_EMPTY:
    case PerfFilterDefault_FilterOperator.IS_NOT_NULL:
    case PerfFilterDefault_FilterOperator.IS_NULL:
    case PerfFilterDefault_FilterOperator.IS_TRUE:
      return [];
    default:
      return values.slice(0, 1);
  }
};
