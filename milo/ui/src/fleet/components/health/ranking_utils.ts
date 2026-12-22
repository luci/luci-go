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

export const MS_IN_24_HOURS = 24 * 60 * 60 * 1000;

/**
 * Explanatory tooltip for health change (drop/gain) indicators:
 * explains that delta is compared to the reading 24 hours ago.
 */
export const HEALTH_COMPARISON_TOOLTIP = 'Compared to 24 hours ago';

export interface TrendlinePointLike {
  readonly timestamp?: string | undefined;
  readonly value: number;
}

export interface DeltaCalculationResult {
  readonly availabilityPct: number;
  readonly prevAvailabilityPct: number;
  readonly healthDrop: number;
  readonly healthGain: number;
  readonly trend: 'up' | 'down' | 'flat';
}

/**
 * Finds the point whose timestamp is closest to `anchorTimestampMs - 24h`,
 * optionally bounded by `maxDiffMs` and filtered by `predicate`.
 */
export const findClosestPoint24hPrior = <T>(
  points: readonly T[],
  anchorTimestampMs: number,
  getTimestampMs: (point: T) => number | undefined,
  options?: {
    readonly maxDiffMs?: number;
    readonly predicate?: (point: T) => boolean;
  },
): T | undefined => {
  const targetTime24hAgo = anchorTimestampMs - MS_IN_24_HOURS;
  let closest: T | undefined;
  let closestDiff = Number.POSITIVE_INFINITY;
  for (const p of points) {
    const pTime = getTimestampMs(p);
    if (pTime === undefined || Number.isNaN(pTime)) continue;
    const diff = Math.abs(pTime - targetTime24hAgo);
    if (options?.maxDiffMs !== undefined && diff > options.maxDiffMs) continue;
    if (options?.predicate && !options.predicate(p)) continue;
    if (diff < closestDiff) {
      closestDiff = diff;
      closest = p;
    }
  }
  return closest;
};

/**
 * Calculates current availability and 24h health delta by comparing
 * the latest data point with the historical point closest to 24 hours prior.
 */
export const calculate24hDelta = (
  points: readonly TrendlinePointLike[],
): DeltaCalculationResult => {
  if (!points || points.length === 0) {
    return {
      availabilityPct: 0,
      prevAvailabilityPct: 0,
      healthDrop: 0,
      healthGain: 0,
      trend: 'flat',
    };
  }

  const latestPoint = points[points.length - 1];
  const availabilityPct = latestPoint.value * 100;

  let prevPoint = latestPoint;
  if (latestPoint.timestamp) {
    const latestTime = new Date(latestPoint.timestamp).getTime();
    if (!Number.isNaN(latestTime)) {
      prevPoint =
        findClosestPoint24hPrior(points, latestTime, (p) =>
          p.timestamp ? new Date(p.timestamp).getTime() : undefined,
        ) ?? latestPoint;
    }
  } else if (points.length >= 2) {
    prevPoint = points[0];
  }

  const prevAvailabilityPct = prevPoint.value * 100;

  const healthDrop = Math.max(0, prevAvailabilityPct - availabilityPct);
  const healthGain = Math.max(0, availabilityPct - prevAvailabilityPct);
  const trend: 'up' | 'down' | 'flat' =
    availabilityPct > prevAvailabilityPct
      ? 'up'
      : availabilityPct < prevAvailabilityPct
        ? 'down'
        : 'flat';

  return {
    availabilityPct,
    prevAvailabilityPct,
    healthDrop,
    healthGain,
    trend,
  };
};

export const formatDeltaLabel = (
  delta: DeltaCalculationResult,
): string | undefined => {
  if (delta.trend === 'down') return `-${delta.healthDrop.toFixed(1)}%`;
  if (delta.trend === 'up') return `+${delta.healthGain.toFixed(1)}%`;
  return undefined;
};
