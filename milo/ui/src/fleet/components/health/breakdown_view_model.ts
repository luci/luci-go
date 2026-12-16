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

export interface BreakdownHeaderMetric {
  readonly label: string;
  readonly valueText: string;
  /** MUI palette path or CSS color string (e.g. 'success.main'). */
  readonly color?: string;
}

export interface BreakdownColumnLabels {
  readonly primary: string;
  readonly secondary: string;
  readonly tertiary?: string;
}

export interface BreakdownSegment {
  readonly key: string;
  readonly label: string;
  readonly color: string;
  /** Numeric weight used for bar segment flex proportions. */
  readonly count: number;
  /** Formatted primary column string (e.g. device count '957' or start % '56.3%'). */
  readonly countText: string;
  /** Percentage in [0, 100] rendered in the secondary column. */
  readonly pct: number;
  /** Optional 72h peak percentage in [0, 100]. */
  readonly peakPct?: number;
  /** Optional custom tertiary column text (e.g. '+1.3 pp'), overriding peakPct. */
  readonly tertiaryText?: string;
  /** Optional text color for the tertiary column. */
  readonly tertiaryColor?: string;
  /** Optional hover spotlight highlight / dim states (used in interactive charts). */
  readonly isHighlighted?: boolean;
  readonly isDimmed?: boolean;
  /** Optional drilldown URL (omitted in read-only hover tooltips). */
  readonly url?: string;
  readonly linkTitle?: string;
}

export interface BreakdownCategory {
  readonly key: string;
  readonly label: string;
  readonly color: string;
  /** Formatted category value aligned under the primary column (e.g. '1,514' or '93.9%'). */
  readonly countText: string;
  /** Category percentage in [0, 100], aligned under the secondary column. */
  readonly pct: number;
  /** Optional category 72h peak percentage in [0, 100]. */
  readonly peakPct?: number;
  /** Optional custom tertiary column text (e.g. '-1.2 pp'), overriding peakPct. */
  readonly tertiaryText?: string;
  /** Optional text color for the tertiary column. */
  readonly tertiaryColor?: string;
  readonly items: readonly BreakdownSegment[];
}

export interface BreakdownFooterMetric {
  readonly label: string;
  readonly valueText: string;
  /** Optional secondary annotation (e.g. 'Peak 74.1%' or '65.3% → 68.4%'). */
  readonly secondaryText?: string;
  /** Optional hover tooltip explaining the metric formula. */
  readonly tooltip?: string;
}

/**
 * Platform-agnostic view model for the shared segmented health bar and state
 * breakdown popover across ChromeOS, Android, and Pixel Health dashboards.
 */
export interface HealthBreakdownViewModel {
  readonly title: string;
  /** Optional drilldown URL for the header title (omitted in chart tooltips). */
  readonly titleUrl?: string;
  readonly titleLinkTitle?: string;
  /** Optional compact badge displayed next to the title (e.g. "Locked"). */
  readonly titleBadge?: string;
  readonly subtitle: string;
  readonly total: number;
  readonly ariaValueNow?: number;
  readonly headerMetrics: readonly BreakdownHeaderMetric[];
  readonly segments: readonly BreakdownSegment[];
  readonly categories: readonly BreakdownCategory[];
  readonly footerMetrics?: readonly BreakdownFooterMetric[];
  readonly showPeakColumn?: boolean;
  /**
   * When true (default, used by ChromeOS raw states), hides rows whose count
   * is 0. Set false on Android to always display all 4 macro states.
   */
  readonly hideZeroStates?: boolean;
  /** Optional custom column header labels (defaults to Devices / Now / 72h Pk when showPeakColumn is true). */
  readonly columnLabels?: BreakdownColumnLabels;
  /**
   * Controls column visual hierarchy:
   * - 'snapshot' (default): emphasizes primary column (device count).
   * - 'comparison': emphasizes secondary (end value) and tertiary (delta) columns.
   */
  readonly variant?: 'snapshot' | 'comparison';
  readonly emptyTitle?: string;
  readonly emptySubtitle?: string;
}

/**
 * Formats a device count nicely:
 * - Integer numbers render as whole numbers: 10 -> "10"
 * - Fractional numbers render rounded to 1 decimal place: 0.333 -> "0.3"
 */
export const formatStateCount = (count: number): string => {
  if (Number.isInteger(count)) {
    return count.toLocaleString();
  }
  return Number(count.toFixed(1)).toLocaleString();
};
