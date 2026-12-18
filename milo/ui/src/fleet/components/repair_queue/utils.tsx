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

import { ReactNode } from 'react';

import { FilterChip } from '@/fleet/components/filter_dropdown/filter_chip';
import { DurationRangeFilterCategoryBuilder } from '@/fleet/components/filters/duration_range_filter';
import { RangeFilterCategoryBuilder } from '@/fleet/components/filters/range_filter';
import { UnrecognizedFilterCategory } from '@/fleet/components/filters/unrecognized_filter';
import {
  buildFilters,
  FilterCategory,
  FilterCategoryBuilder,
} from '@/fleet/components/filters/use_filters';

import { RepairPriorityRule } from './editable_rule_row';

export const TIME_BROKEN_FILTER_KEY = 'time_broken_minutes';

export const buildTimeBrokenRangeFilter = () =>
  new DurationRangeFilterCategoryBuilder().setLabel('Time Broken');

const MINUTES_PER_HOUR = 60;
const MINUTES_PER_DAY = 24 * MINUTES_PER_HOUR;

/**
 * Formats the elapsed duration since `createdAt` into a compact, scannable
 * string (e.g. `< 1m`, `45m`, `3h 15m`, `2d 4h`). Returns `-` if `createdAt`
 * is absent or cannot be parsed.
 */
export const formatTimeBroken = (
  createdAt: string | undefined,
  nowMs: number = Date.now(),
): string => {
  if (!createdAt) {
    return '-';
  }
  const createdMs = Date.parse(createdAt);
  if (Number.isNaN(createdMs)) {
    return '-';
  }

  const elapsedMinutes = Math.max(0, Math.floor((nowMs - createdMs) / 60_000));
  if (elapsedMinutes < 1) {
    return '< 1m';
  }
  if (elapsedMinutes < MINUTES_PER_HOUR) {
    return `${elapsedMinutes}m`;
  }
  if (elapsedMinutes < MINUTES_PER_DAY) {
    const hours = Math.floor(elapsedMinutes / MINUTES_PER_HOUR);
    const mins = elapsedMinutes % MINUTES_PER_HOUR;
    return mins > 0 ? `${hours}h ${mins}m` : `${hours}h`;
  }
  const days = Math.floor(elapsedMinutes / MINUTES_PER_DAY);
  const remHours = Math.floor(
    (elapsedMinutes % MINUTES_PER_DAY) / MINUTES_PER_HOUR,
  );
  return remHours > 0 ? `${days}d ${remHours}h` : `${days}d`;
};

export const EFFECTIVE_HEALTH_HELPER_TEXT =
  '* Note: Claimed devices count as healthy';

export const buildEffectiveHealthRangeFilter = (label: string) =>
  new RangeFilterCategoryBuilder()
    .setLabel(label)
    .setMin(0)
    .setMax(100)
    .setScaleFactor(0.01)
    .setUnit('%')
    .setHelperText(EFFECTIVE_HEALTH_HELPER_TEXT);

/**
 * Formats a signed point value (priority score or rule weight) for display,
 * e.g. `+350 pts`, `-50 pts`, `0 pts`. Values are kept as strings so int64
 * scores are not truncated.
 */
export const formatPoints = (value?: string | number): string => {
  const valueStr = typeof value === 'number' ? String(value) : value || '0';
  if (!valueStr || valueStr === '0' || valueStr === '-0') {
    return '0 pts';
  }
  if (valueStr.startsWith('-')) {
    const absVal = valueStr.slice(1);
    return `-${absVal} pts`;
  }
  const clean = valueStr.startsWith('+') ? valueStr.slice(1) : valueStr;
  return `+${clean} pts`;
};

export const getBugUrl = (bugId: string): string =>
  `https://b.corp.google.com/issues/${encodeURIComponent(bugId)}`;

/**
 * Returns true when `claimedBy` and `currentUser` refer to the same identity,
 * normalizing optional `user:` prefixes.
 */
export const isClaimedByCurrentUser = (
  claimedBy: string | undefined,
  currentUser: string,
): boolean => {
  const normalizedClaimedBy = (claimedBy ?? '').trim().replace(/^user:/, '');
  const normalizedCurrentUser = currentUser.trim().replace(/^user:/, '');
  return Boolean(
    normalizedClaimedBy &&
      normalizedCurrentUser &&
      normalizedClaimedBy === normalizedCurrentUser,
  );
};

/**
 * Sentinel expression list representing a match against all devices across
 * the fleet. By convention, a single empty string denotes a universal match.
 */
export const ALL_DEVICES_EXPRESSIONS: readonly string[] = [''];

/**
 * Checks whether an AIP-160 filter expression list represents a universal
 * match ("All devices across the fleet").
 */
export const isAllDevicesFilter = (expressions?: readonly string[]): boolean =>
  expressions?.length === 1 && expressions[0].trim() === '';

export interface ParsedPriorityRule {
  readonly id: string;
  readonly expressionAip160: string;
  readonly weight: string;
  readonly chips: readonly ReactNode[];
}

/**
 * Extracts rule condition chips for breakdown display using shared
 * FilterChip components and AIP-160 buildFilters.
 */
export const extractRuleChips = (
  rawExpr: string,
  filterBuilders?: Record<string, FilterCategoryBuilder<FilterCategory>>,
): ReactNode[] => {
  if (!rawExpr?.trim()) return [];
  if (!filterBuilders) {
    return [
      <FilterChip
        key="fallback"
        label={rawExpr.trim()}
        sx={{ cursor: 'default' }}
      />,
    ];
  }

  try {
    const { filters } = buildFilters(filterBuilders, () => {}, rawExpr, false, {
      preserveUnrecognizedFilters: true,
    });
    const active = filters
      ? Object.values(filters).filter((c) => c.isActive())
      : [];

    if (active.length > 0) {
      return active.map((cat, idx) => {
        const isUnrecognized = cat instanceof UnrecognizedFilterCategory;
        return (
          <FilterChip
            key={`${cat.key}-${idx}`}
            label={cat.getChipLabel()}
            warning={isUnrecognized}
            title={isUnrecognized ? cat.warningMessage : undefined}
            sx={{
              cursor: 'default',
            }}
          />
        );
      });
    }
  } catch {
    // Fall through to fallback chip
  }

  return [
    <FilterChip
      key="fallback"
      label={rawExpr.trim()}
      sx={{ cursor: 'default' }}
    />,
  ];
};

/**
 * Pre-parses priority rules into `ParsedPriorityRule` records containing
 * pre-computed native filter chips keyed by rule ID.
 */
export const parsePriorityRules = (
  rules: readonly RepairPriorityRule[],
  filterBuilders?: Record<string, FilterCategoryBuilder<FilterCategory>>,
): ReadonlyMap<string, ParsedPriorityRule> => {
  const map = new Map<string, ParsedPriorityRule>();
  for (const rule of rules) {
    map.set(rule.id, {
      id: rule.id,
      expressionAip160: rule.expressionAip160,
      weight: rule.weight,
      chips: extractRuleChips(rule.expressionAip160, filterBuilders),
    });
  }
  return map;
};
