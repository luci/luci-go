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

import { fleetColors, toneColors } from '@/fleet/theme/tokens';
import {
  AndroidUtilizationPoint,
  AndroidUtilizationSeries,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import {
  buildOverallTimeline,
  calculateUtilization24hDelta,
  computeDerivedMetric,
  formatDeltaPp,
  formatDeviceHours,
  formatPercent,
  getDeltaToneColor,
  normalizeBreakdown,
  sortCohortSeriesForRail,
  sortRankedCohortRows,
  summarizeAndroidHealthSnapshot,
  summarizeSeriesPoints,
} from './utilization_metrics';

const makePoint = (
  timestamp: string,
  testing: number,
  idle: number,
  fleetTask: number,
  broken: number,
): AndroidUtilizationPoint => ({
  timestamp,
  breakdown: { testing, idle, fleetTask, broken },
});

describe('utilization_metrics', () => {
  describe('computeDerivedMetric', () => {
    it('computes all 6 derived metrics accurately', () => {
      const bd = normalizeBreakdown({
        testing: 6,
        idle: 2,
        fleetTask: 1,
        broken: 1,
      });
      expect(computeDerivedMetric(bd, 'testing_pct')).toBeCloseTo(0.6);
      expect(computeDerivedMetric(bd, 'in_service_testing_pct')).toBeCloseTo(
        0.75,
      );
      expect(computeDerivedMetric(bd, 'idle_pct')).toBeCloseTo(0.2);
      expect(computeDerivedMetric(bd, 'fleet_task_pct')).toBeCloseTo(0.1);
      expect(computeDerivedMetric(bd, 'broken_pct')).toBeCloseTo(0.1);
      expect(computeDerivedMetric(bd, 'operational_pct')).toBeCloseTo(0.7);
    });

    it('returns undefined when denominator is zero (never fabricates 0%)', () => {
      const allBroken = normalizeBreakdown({
        testing: 0,
        idle: 0,
        fleetTask: 0,
        broken: 5,
      });
      expect(
        computeDerivedMetric(allBroken, 'in_service_testing_pct'),
      ).toBeUndefined();
      expect(computeDerivedMetric(allBroken, 'broken_pct')).toBeCloseTo(1);

      const empty = normalizeBreakdown({
        testing: 0,
        idle: 0,
        fleetTask: 0,
        broken: 0,
      });
      expect(computeDerivedMetric(empty, 'testing_pct')).toBeUndefined();
      expect(computeDerivedMetric(empty, 'operational_pct')).toBeUndefined();
      expect(formatPercent(undefined)).toBe('—');
    });
  });

  describe('summarizeSeriesPoints (time-weighted sum-of-sums)', () => {
    it('weights hours by total device-hours rather than unweighted hourly average', () => {
      const points = [
        makePoint('2026-11-30T00:00:00Z', 10, 90, 0, 0),
        makePoint('2026-11-30T01:00:00Z', 9, 1, 0, 0),
      ];
      const summary = summarizeSeriesPoints(points);
      expect(summary.totals.testing).toBeCloseTo(19);
      expect(summary.totals.total).toBeCloseTo(110);
      expect(summary.testingPct).toBeCloseTo(19 / 110);
      expect(summary.peakTestingPct).toBeCloseTo(0.9);
      expect(summary.validPointCount).toBe(2);
    });
  });

  describe('calculateUtilization24hDelta', () => {
    it('matches closest valid bucket within ±2h tolerance', () => {
      const points = [
        makePoint('2026-11-29T08:00:00Z', 5, 5, 0, 0),
        makePoint('2026-11-29T09:00:00Z', 6, 4, 0, 0),
        makePoint('2026-11-30T10:00:00Z', 8, 2, 0, 0),
      ];
      const delta = calculateUtilization24hDelta(points, 'testing_pct');
      expect(delta.hasDelta).toBe(true);
      expect(delta.trend).toBe('up');
      expect(delta.deltaPp).toBeCloseTo(20);
      expect(formatDeltaPp(delta)).toBe('+20.0%');
    });

    it('returns hasDelta=false when metric is undefined at latest observed bucket', () => {
      const points = [
        makePoint('2026-11-29T09:00:00Z', 5, 5, 0, 0),
        makePoint('2026-11-30T09:00:00Z', 8, 2, 0, 0),
        // Latest bucket has testing + idle == 0 (all broken) -> in_service_testing_pct undefined
        makePoint('2026-11-30T10:00:00Z', 0, 0, 0, 10),
      ];
      const delta = calculateUtilization24hDelta(
        points,
        'in_service_testing_pct',
      );
      expect(delta.hasDelta).toBe(false);
    });

    it('omits delta when no valid bucket exists within ±2h', () => {
      const points = [
        makePoint('2026-11-29T07:00:00Z', 5, 5, 0, 0),
        makePoint('2026-11-30T10:00:00Z', 8, 2, 0, 0),
      ];
      const delta = calculateUtilization24hDelta(points, 'testing_pct');
      expect(delta.hasDelta).toBe(false);
      expect(delta.deltaPp).toBeUndefined();
      expect(formatDeltaPp(delta)).toBe('—');
    });

    it('applies < 0.05 pp flat deadband', () => {
      const points = [
        makePoint('2026-11-29T10:00:00Z', 5000, 5000, 0, 0),
        makePoint('2026-11-30T10:00:00Z', 5004, 4996, 0, 0),
      ];
      const delta = calculateUtilization24hDelta(points, 'testing_pct');
      expect(delta.hasDelta).toBe(true);
      expect(delta.trend).toBe('flat');
      expect(delta.deltaPp).toBe(0);
      expect(formatDeltaPp(delta)).toBe('0.0%');
    });
  });

  describe('sortCohortSeriesForRail', () => {
    it('sorts by testing hours desc, then testing %, total hours, name', () => {
      const series: AndroidUtilizationSeries[] = [
        {
          name: 'zeta',
          points: [makePoint('2026-11-30T00:00:00Z', 5, 5, 0, 0)],
        },
        {
          name: 'alpha',
          points: [makePoint('2026-11-30T00:00:00Z', 10, 0, 0, 0)],
        },
        {
          name: 'beta',
          points: [makePoint('2026-11-30T00:00:00Z', 5, 0, 0, 0)],
        },
      ];
      expect(sortCohortSeriesForRail(series).map((s) => s.name)).toEqual([
        'alpha',
        'beta',
        'zeta',
      ]);
    });
  });

  describe('sortRankedCohortRows', () => {
    it('always sorts cohorts with hasDelta=false last when sorting by delta_24h', () => {
      const rows = [
        {
          name: 'no-delta-high',
          summary: summarizeSeriesPoints([
            makePoint('2026-11-30T10:00:00Z', 9, 1, 0, 0),
          ]),
          delta: {
            hasDelta: false,
            deltaPp: undefined,
            trend: 'flat' as const,
          },
        },
        {
          name: 'negative-delta',
          summary: summarizeSeriesPoints([
            makePoint('2026-11-30T10:00:00Z', 4, 6, 0, 0),
          ]),
          delta: { hasDelta: true, deltaPp: -15, trend: 'down' as const },
        },
        {
          name: 'positive-delta',
          summary: summarizeSeriesPoints([
            makePoint('2026-11-30T10:00:00Z', 7, 3, 0, 0),
          ]),
          delta: { hasDelta: true, deltaPp: 12, trend: 'up' as const },
        },
      ];
      expect(
        sortRankedCohortRows(rows, 'delta_24h').map((r) => r.name),
      ).toEqual(['positive-delta', 'negative-delta', 'no-delta-high']);
    });
  });

  describe('timeline gap and isolated point detection', () => {
    it('inserts null gaps and flags isolated single-hour buckets', () => {
      const points = [
        makePoint('2026-11-30T00:00:00Z', 5, 5, 0, 0),
        makePoint('2026-11-30T02:00:00Z', 6, 4, 0, 0),
        makePoint('2026-11-30T03:00:00Z', 7, 3, 0, 0),
      ];
      const timeline = buildOverallTimeline(points);
      expect(timeline).toHaveLength(4);
      expect(timeline[0].isIsolated).toBe(true);
      expect(timeline[1].breakdown).toBeNull();
      expect(timeline[2].isIsolated).toBe(false);
      expect(timeline[3].isIsolated).toBe(false);
    });

    it('still marks non-adjacent points isolated in the > MAX_BUCKETS fallback span', () => {
      // Span exceeds MAX_BUCKETS (2000h ~ 83 days) so materializeHourlyBuckets
      // returns only observed keys without gap placeholders.
      const points = [
        makePoint('2026-01-01T00:00:00Z', 5, 5, 0, 0),
        makePoint('2026-06-01T00:00:00Z', 6, 4, 0, 0),
        makePoint('2026-06-01T01:00:00Z', 7, 3, 0, 0),
      ];
      const timeline = buildOverallTimeline(points);
      expect(timeline).toHaveLength(3);
      expect(timeline[0].isIsolated).toBe(true);
      expect(timeline[1].isIsolated).toBe(false);
      expect(timeline[2].isIsolated).toBe(false);
    });
  });

  describe('formatting and delta semantics', () => {
    it('formats device hours cleanly', () => {
      expect(formatDeviceHours(1250)).toBe('1.3k dev-hrs');
      expect(formatDeviceHours(12.5)).toBe('12.5 dev-hrs');
    });

    it('uses neutral tone for idle/fleetTask and inverted tone for broken', () => {
      const up = { hasDelta: true, deltaPp: 5, trend: 'up' as const };
      expect(getDeltaToneColor(up, 'testing')).toBe(toneColors.success.main);
      expect(getDeltaToneColor(up, 'broken')).toBe(toneColors.error.main);
      expect(getDeltaToneColor(up, 'idle')).toBe(fleetColors.textSecondary);
      expect(getDeltaToneColor(up, 'fleetTask')).toBe(
        fleetColors.textSecondary,
      );
      expect(getDeltaToneColor(up, 'health_pct')).toBe(toneColors.success.main);
    });
  });

  describe('summarizeAndroidHealthSnapshot and health_pct ranking', () => {
    it('extracts freshest hourly bucket counts/ratios and 72h peaks', () => {
      const points = [
        makePoint('2026-12-01T10:00:00Z', 70, 10, 10, 10), // 90% health, 70% testing, 87.5% in-service, 80% op
        makePoint('2026-12-01T12:00:00Z', 50, 30, 15, 5), // freshest: 95% health, 50% testing, 62.5% in-service, 65% op
        makePoint('2026-12-01T11:00:00Z', 40, 20, 10, 30), // 70% health, 30% broken
      ];
      const snap = summarizeAndroidHealthSnapshot(points);
      expect(snap.hasData).toBe(true);
      expect(snap.healthPct).toBeCloseTo(0.95);
      expect(snap.testingPct).toBeCloseTo(0.5);
      expect(snap.inServiceTestingPct).toBeCloseTo(50 / 80);
      expect(snap.operationalPct).toBeCloseTo(0.65);
      expect(snap.deviceCounts).toEqual({
        testing: 50,
        idle: 30,
        fleetTask: 15,
        broken: 5,
        healthy: 95,
        total: 100,
      });
      expect(snap.peaks.healthPct).toBeCloseTo(0.95);
      expect(snap.peaks.testingPct).toBeCloseTo(0.7);
      expect(snap.peaks.brokenPct).toBeCloseTo(0.3);
      expect(snap.peaks.inServiceTestingPct).toBeCloseTo(70 / 80);
      expect(snap.peaks.operationalPct).toBeCloseTo(0.8);
    });

    it('sorts health_pct ascending (lowest first) and health_drop most-negative first', () => {
      const healthyPts = [
        makePoint('2026-12-01T00:00:00Z', 60, 25, 10, 5),
        makePoint('2026-12-02T00:00:00Z', 62, 24, 10, 4), // 96% health, +1pp
      ];
      const degradedPts = [
        makePoint('2026-12-01T00:00:00Z', 60, 25, 10, 5),
        makePoint('2026-12-02T00:00:00Z', 50, 20, 10, 20), // 80% health, -15pp
      ];
      const rows = [
        {
          name: 'healthy-target',
          summary: summarizeSeriesPoints(healthyPts),
          snapshot: summarizeAndroidHealthSnapshot(healthyPts),
          delta: calculateUtilization24hDelta(healthyPts, 'health_pct'),
        },
        {
          name: 'degraded-target',
          summary: summarizeSeriesPoints(degradedPts),
          snapshot: summarizeAndroidHealthSnapshot(degradedPts),
          delta: calculateUtilization24hDelta(degradedPts, 'health_pct'),
        },
      ];
      expect(
        sortRankedCohortRows(rows, 'health_pct').map((r) => r.name),
      ).toEqual(['degraded-target', 'healthy-target']);
      expect(
        sortRankedCohortRows(rows, 'health_drop').map((r) => r.name),
      ).toEqual(['degraded-target', 'healthy-target']);
    });
  });
});
