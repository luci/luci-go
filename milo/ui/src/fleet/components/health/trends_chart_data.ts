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

import { Theme } from '@mui/material/styles';
import { DateTime } from 'luxon';
import { SVGProps } from 'react';

import { toneColors } from '@/fleet/theme/tokens';
import { TrendlineSeries } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { calculate24hDelta, TrendlinePointLike } from './ranking_utils';

export const CHART_HEIGHT = 300;

/**
 * Layout shared by the main trends chart, its highlight layer, and Android's
 * stacked utilization chart so plot areas and axes align cleanly.
 */
export const CHART_MARGIN = { top: 16, right: 24, bottom: 0, left: 0 } as const;
export const TIME_AXIS_HEIGHT = 30;
export const VALUE_AXIS_WIDTH = 48;

export const getTrendsAxisTickStyle = (
  theme: Theme,
): SVGProps<SVGTextElement> => ({
  fill: toneColors.neutral.main,
  fontSize: theme.typography.caption.fontSize,
  fontFamily: theme.typography.caption.fontFamily,
});

export const PALETTE = [
  toneColors.info.main,
  toneColors.success.main,
  toneColors.warning.main,
  toneColors.error.main,
  toneColors.special.main,
  toneColors.teal.main,
  toneColors.caution.main,
  toneColors.pink.main,
  toneColors.info.onContainer,
  toneColors.success.onContainer,
  toneColors.caution.onContainer,
  toneColors.special.onContainer,
];

/**
 * Converts HSV (h in [0, 360), s in [0, 1], v in [0, 1]) to a CSS hex color `#rrggbb`.
 */
export const hsvToHex = (h: number, s: number, v: number): string => {
  const c = v * s;
  const x = c * (1 - Math.abs(((h / 60) % 2) - 1));
  const m = v - c;
  let r = 0;
  let g = 0;
  let b = 0;
  if (h >= 0 && h < 60) {
    [r, g, b] = [c, x, 0];
  } else if (h >= 60 && h < 120) {
    [r, g, b] = [x, c, 0];
  } else if (h >= 120 && h < 180) {
    [r, g, b] = [0, c, x];
  } else if (h >= 180 && h < 240) {
    [r, g, b] = [0, x, c];
  } else if (h >= 240 && h < 300) {
    [r, g, b] = [x, 0, c];
  } else {
    [r, g, b] = [c, 0, x];
  }
  const toHex = (n: number) =>
    Math.round((n + m) * 255)
      .toString(16)
      .padStart(2, '0');
  return `#${toHex(r)}${toHex(g)}${toHex(b)}`;
};

const hexLuminance = (hex: string): number => {
  const ch = (offset: number) => {
    const s = parseInt(hex.slice(offset, offset + 2), 16) / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * ch(1) + 0.7152 * ch(3) + 0.0722 * ch(5);
};

/**
 * Returns a consistent, distinct color for any series slot.
 *
 * The first slots use a curated hand-picked palette from the design system.
 * Subsequent slots step around the color wheel using the golden ratio hue
 * interval (~137.508°) and normalize value to mid-luminance (~0.21) so every
 * hue stays >= 3:1 (WCAG 1.4.11 graphical contrast) on both light and dark
 * chart surfaces.
 */
export const getSeriesColor = (slot: number): string => {
  if (slot < PALETTE.length) {
    return PALETTE[slot];
  }
  const index = slot - PALETTE.length;
  const hue = (index * 137.508) % 360;
  let lo = 0.35;
  let hi = 1.0;
  let color = hsvToHex(hue, 0.65, 0.75);
  for (let i = 0; i < 12; i++) {
    const mid = (lo + hi) / 2;
    color = hsvToHex(hue, 0.65, mid);
    if (hexLuminance(color) < 0.21) {
      lo = mid;
    } else {
      hi = mid;
    }
  }
  return color;
};

/** How many model series are plotted by default before the user picks their own. */
export const DEFAULT_VISIBLE_SERIES_MODEL = 5;

/** How many pool series are plotted by default before the user picks their own. */
export const DEFAULT_VISIBLE_SERIES_POOL = 2;

/**
 * Sorts model series in descending order of 24h health drop so that models
 * with the highest health degradation appear first and are selected by default.
 */
export const sortModelSeries = <
  T extends {
    readonly name: string;
    readonly points?: readonly TrendlinePointLike[];
  },
>(
  series: readonly T[],
): readonly T[] => {
  const drops = new Map<T, number>();
  for (const s of series) {
    drops.set(s, calculate24hDelta(s.points ?? []).healthDrop);
  }
  return [...series].sort((a, b) => (drops.get(b) ?? 0) - (drops.get(a) ?? 0));
};

/**
 * Prioritizes primary quota ("DUT_POOL_QUOTA") and FAFT ("faft-test") pools
 * before sorting remaining pools alphabetically.
 */
export const sortPoolSeries = <T extends { readonly name: string }>(
  series: readonly T[],
): readonly T[] => {
  const quota = series.find((s) => s.name === 'DUT_POOL_QUOTA');
  const faft = series.find((s) => s.name === 'faft-test');
  const rest = series
    .filter((s) => s.name !== 'DUT_POOL_QUOTA' && s.name !== 'faft-test')
    .sort((a, b) => a.name.localeCompare(b.name));
  return [quota, faft, ...rest].filter((s): s is T => s !== undefined);
};

/**
 * Maps a series name to the palette slot it owns. A name is present if and
 * only if that series is plotted, and the value is an index into `PALETTE`
 * or procedural color slot.
 *
 * Slots are handed out when the user selects a series and are keyed by name
 * rather than by position in the RPC response. A background refetch that
 * reorders, adds or drops series therefore cannot recolor the series already
 * on the chart, and a series that temporarily disappears from the response
 * keeps its color when it comes back.
 */
export type SeriesColorSlots = Record<string, number>;

/**
 * Returns the lowest color slot not currently owned by a series.
 */
export const findFreeColorSlot = (slots: SeriesColorSlots): number => {
  const taken = new Set(Object.values(slots));
  let slot = 0;
  while (taken.has(slot)) {
    slot++;
  }
  return slot;
};

/** The backend aggregates metrics into one bucket per hour. */
export const BUCKET_INTERVAL_MS = 60 * 60 * 1000;

/**
 * Upper bound on the number of buckets to materialize, as a guard against a
 * stray timestamp far outside the requested window. The chart asks for 72
 * hours, so a month of headroom is generous.
 */
const MAX_BUCKETS = 24 * 30;

/**
 * One row of chart data: every series' value, if any, in a single hourly
 * bucket. A series missing from `values` had no data in that bucket and is
 * plotted as a break in its line rather than as an interpolated point.
 */
export interface TrendsChartRow {
  readonly timestampMs: number;
  readonly values: Readonly<Record<string, number>>;
}

/**
 * Returns the start of the hour containing `isoString`, in epoch ms.
 *
 * Bucketing is done in UTC. Doing it in the viewer's zone would move the
 * boundaries in zones offset by half an hour, splitting a single backend
 * bucket across two rows and inventing gaps that the data does not have.
 */
export const parseUtcHourBucketMs = (
  isoString?: string,
): number | undefined => {
  if (!isoString) return undefined;
  const dt = DateTime.fromISO(isoString, { zone: 'utc' });
  return dt.isValid ? dt.startOf('hour').toMillis() : undefined;
};

/**
 * Emits evenly spaced hourly timestamps from `earliest` to `latest` inclusive,
 * falling back to sorted observed keys if the span exceeds `MAX_BUCKETS` (a
 * guard against stray outlier timestamps exhausting memory).
 */
export const materializeHourlyBuckets = (
  observedKeys: Iterable<number>,
  earliest: number,
  latest: number,
): number[] => {
  const bucketCount = Math.floor((latest - earliest) / BUCKET_INTERVAL_MS) + 1;
  if (bucketCount > MAX_BUCKETS) {
    return Array.from(observedKeys).sort((a, b) => a - b);
  }
  const timestamps: number[] = [];
  for (let ts = earliest; ts <= latest; ts += BUCKET_INTERVAL_MS) {
    timestamps.push(ts);
  }
  return timestamps;
};

/**
 * Reshapes the per-series points returned by the RPC into the row-per-bucket
 * form that recharts consumes.
 *
 * Points are assigned to hourly buckets and rows are emitted for every bucket
 * between the earliest and the latest, including buckets in which no series
 * reported anything. Two properties follow, and both matter:
 *
 *  - Whether a series has a gap is decided by the real one-hour bucket
 *    interval, not by that series' position among the timestamps other series
 *    happen to have reported. A series sampled on its own schedule therefore
 *    still draws a continuous line.
 *  - Rows are evenly spaced in time, so an outage occupies width in proportion
 *    to how long it lasted.
 */
export const buildTrendsChartRows = (
  series: readonly TrendlineSeries[],
): readonly TrendsChartRow[] => {
  const byBucket = new Map<number, Record<string, number>>();
  let earliest = Number.POSITIVE_INFINITY;
  let latest = Number.NEGATIVE_INFINITY;

  for (const s of series) {
    for (const point of s.points) {
      const bucket = parseUtcHourBucketMs(point.timestamp);
      if (bucket === undefined) continue;

      const row = byBucket.get(bucket) ?? {};
      // Several points inside one hour should not happen, but if the backend
      // ever emits them the last one wins rather than both being dropped.
      //
      // Negative readings are clamped: the value axis starts at zero, and a
      // negative would stretch it below the labelled range.
      row[s.name] = Math.max(0, point.value);
      byBucket.set(bucket, row);

      earliest = Math.min(earliest, bucket);
      latest = Math.max(latest, bucket);
    }
  }

  if (byBucket.size === 0) return [];

  return materializeHourlyBuckets(byBucket.keys(), earliest, latest).map(
    (timestampMs) => ({
      timestampMs,
      values: byBucket.get(timestampMs) ?? {},
    }),
  );
};

/**
 * Picks evenly spaced rows to label on the time axis, always including the
 * first and the last. Appending the last bucket can yield one label more than
 * `maxTicks`, and make the final interval shorter than the rest.
 */
export const buildTimeAxisTicks = (
  rows: readonly { readonly timestampMs: number }[],
  maxTicks = 6,
): number[] => {
  if (rows.length === 0) return [];
  if (rows.length <= maxTicks) return rows.map((row) => row.timestampMs);

  const step = Math.max(1, Math.floor((rows.length - 1) / (maxTicks - 1)));
  const ticks: number[] = [];
  for (let i = 0; i < rows.length; i += step) {
    ticks.push(rows[i].timestampMs);
  }

  const last = rows[rows.length - 1].timestampMs;
  if (ticks[ticks.length - 1] !== last) {
    ticks.push(last);
  }
  return ticks;
};

/**
 * Computes the time-axis domain from ordered bucket rows. A single bucket
 * would collapse the time axis to a point, so it gets half an hour of
 * breathing room on either side.
 */
export const computeTimeAxisDomain = (
  rows: readonly { readonly timestampMs: number }[],
): [number, number] | undefined => {
  if (rows.length === 0) return undefined;
  const first = rows[0].timestampMs;
  const last = rows[rows.length - 1].timestampMs;
  return first === last
    ? [first - BUCKET_INTERVAL_MS / 2, last + BUCKET_INTERVAL_MS / 2]
    : [first, last];
};

/**
 * The upper bound of the value axis. It is at least 100%, and grows when
 * surplus availability pushes a series above it.
 */
export const computeMaxYScale = (
  series: readonly TrendlineSeries[],
): number => {
  let max = 1.0;
  for (const s of series) {
    for (const point of s.points) {
      if (point.value > max) {
        max = point.value;
      }
    }
  }
  return Math.max(1.0, Math.ceil(max * 5) / 5);
};

/** Six evenly spaced value-axis ticks, from zero to `maxYScale`. */
export const buildValueAxisTicks = (maxYScale: number): number[] =>
  [0, 0.2, 0.4, 0.6, 0.8, 1.0].map((step) => +(step * maxYScale).toFixed(2));

export const formatTickLabel = (timestampMs: number) => {
  const dt = DateTime.fromMillis(timestampMs).setZone('UTC-7');
  return `${dt.toFormat('M/d HH:mm')} GMT-7`;
};

export const formatTooltipDate = (timestampMs: number) => {
  const dt = DateTime.fromMillis(timestampMs).setZone('UTC-7');
  return `${dt.toFormat('ccc, dd LLL yyyy, HH:mm')} GMT-7`;
};

export const formatPercentTick = (value: number) =>
  `${Math.round(value * 100)}%`;

/**
 * How many series the tooltip lists at once; the rest are folded into "+N
 * more" lines above and below. With a hundred series selected, listing every
 * one of them makes the tooltip taller than the chart.
 */
export const MAX_TOOLTIP_ROWS = 9;

/** A single series' reading in the hovered bucket. */
export interface TooltipReading {
  readonly name: string;
  readonly value: number;
}

/**
 * Converts the cursor's vertical position, in chart pixels, to a value on the
 * value axis, which runs from zero at the bottom of the plot area to
 * `maxYScale` at its top.
 *
 * Returns undefined when the plot area has no height, i.e. before recharts has
 * laid the chart out.
 */
export const valueAtCursor = (
  cursorY: number,
  plotTop: number,
  plotHeight: number,
  maxYScale: number,
): number | undefined => {
  if (!(plotHeight > 0) || !Number.isFinite(cursorY)) return undefined;
  const fraction = (plotTop + plotHeight - cursorY) / plotHeight;
  return Math.min(maxYScale, Math.max(0, fraction * maxYScale));
};

/**
 * Returns the reading drawn closest to the cursor, which is the line the user
 * is pointing at. Recharts' shared tooltip only knows the hovered bucket, not
 * the hovered line, so the line is recovered from the cursor's height.
 *
 * Ties go to the series whose name sorts first, so the result does not depend
 * on the order the series happen to be drawn in.
 *
 * Known limit: the cursor's x snaps to the nearest bucket, and its height is
 * compared with the readings in that bucket, not with the drawn segments.
 * Between buckets, on steep or crossing lines, the pick can differ from the
 * line visually under the cursor.
 */
export const findNearestReading = <T extends TooltipReading>(
  readings: readonly T[],
  cursorValue: number,
): T | undefined => {
  let nearest: T | undefined;
  let nearestDistance = Number.POSITIVE_INFINITY;
  for (const reading of readings) {
    const distance = Math.abs(reading.value - cursorValue);
    if (
      distance < nearestDistance ||
      (distance === nearestDistance &&
        nearest !== undefined &&
        reading.name.localeCompare(nearest.name) < 0)
    ) {
      nearest = reading;
      nearestDistance = distance;
    }
  }
  return nearest;
};

/**
 * Orders readings for display in the tooltip: highest value first, ties by
 * name. Without this, rows appear in the order the lines were drawn, which
 * follows the selection order and reads as random.
 */
const sortTooltipReadings = <T extends TooltipReading>(
  readings: readonly T[],
): T[] =>
  [...readings].sort(
    (a, b) => b.value - a.value || a.name.localeCompare(b.name),
  );

/**
 * Picks the rows the tooltip shows: a window of at most `maxRows` over the
 * readings sorted by value. The window starts at the top and slides down just
 * far enough to keep the hovered reading in view, as its last row, so the rows
 * next to it by value stay visible. Rows cut off on either side are counted.
 */
export const selectTooltipRows = <T extends TooltipReading>(
  readings: readonly T[],
  hoveredName: string | null,
  maxRows: number,
): { shown: T[]; hiddenAbove: number; hiddenBelow: number } => {
  const sorted = sortTooltipReadings(readings);
  const hoveredIndex = sorted.findIndex((r) => r.name === hoveredName);
  const start = Math.max(0, hoveredIndex - maxRows + 1);
  const shown = sorted.slice(start, start + maxRows);
  return {
    shown,
    hiddenAbove: start,
    hiddenBelow: sorted.length - start - shown.length,
  };
};
