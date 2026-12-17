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

import {
  Platform,
  PlatformDeviceFilter,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import {
  aggregateBreakdownRecords,
  buildBreakdownQueryFilter,
  getPlatformBreakdownConfig,
  resolveBreakdownDimension,
  resolveBreakdownPlatform,
} from './site_breakdown_helpers';

describe('site_breakdown_helpers', () => {
  it('resolves platform and dimension slugs with clean defaults', () => {
    const filters = [
      PlatformDeviceFilter.fromPartial({
        platform: Platform.CHROMEOS,
        filter: '(labels."ufs_zone" = "ZONE_TEST_OS")',
      }),
      PlatformDeviceFilter.fromPartial({
        platform: Platform.CHROMIUM,
        filter: '(ufs."zone" = "TEST_BROWSER")',
      }),
    ];
    expect(resolveBreakdownPlatform(filters, null)).toBe(Platform.CHROMEOS);
    expect(resolveBreakdownPlatform(filters, 'chromium')).toBe(
      Platform.CHROMIUM,
    );
    expect(resolveBreakdownPlatform(filters, 'android')).toBe(
      Platform.CHROMEOS,
    );

    expect(resolveBreakdownDimension(Platform.CHROMEOS, null)?.id).toBe('pool');
    expect(resolveBreakdownDimension(Platform.CHROMEOS, 'board')?.id).toBe(
      'board',
    );
    expect(resolveBreakdownDimension(Platform.ANDROID, null)?.id).toBe(
      'host_group',
    );
    expect(resolveBreakdownDimension(Platform.ANDROID, 'run_target')?.id).toBe(
      'run_target',
    );
    expect(resolveBreakdownDimension(Platform.CHROMIUM, 'os')?.id).toBe('os');
  });

  it('preserves Android workspace base filter in breakdown filters', () => {
    expect(
      buildBreakdownQueryFilter(Platform.ANDROID, '("lab_name" = "lab-a")'),
    ).toContain('pte_labs');
    expect(
      buildBreakdownQueryFilter(
        Platform.CHROMEOS,
        '(labels."ufs_zone" = "ZONE_TEST_OS")',
      ),
    ).toBe('(labels."ufs_zone" = "ZONE_TEST_OS")');
  });

  it('aggregates ChromeOS pool x dut_state records into sorted health rows with drill-down URLs', () => {
    const dim = resolveBreakdownDimension(Platform.CHROMEOS, 'pool')!;
    const rows = aggregateBreakdownRecords(
      Platform.CHROMEOS,
      dim,
      '(labels."ufs_zone" = "ZONE_TEST_OS")',
      [
        {
          dimensions: {
            'labels."label-pool"': 'pool-b',
            'labels."dut_state"': 'ready',
          },
          count: '18',
        },
        {
          dimensions: {
            'labels."label-pool"': 'pool-b',
            'labels."dut_state"': 'needs_repair',
          },
          count: '2',
        },
        {
          dimensions: {
            'labels."label-pool"': 'pool-a',
            'labels."dut_state"': 'ready',
          },
          count: '70',
        },
        {
          dimensions: {
            'labels."label-pool"': 'pool-a',
            'labels."dut_state"': 'needs_manual_repair',
          },
          count: '10',
        },
      ],
      100,
    );

    expect(rows).toHaveLength(2);
    expect(rows[0]).toMatchObject({
      value: 'pool-a',
      total: 80,
      sharePercent: 80,
      healthyCount: 70,
      healthyPercent: 87.5,
      primaryHealthyCount: 70,
      recoveringCount: 0,
      repairCount: 10,
      isHealthTbd: false,
    });
    expect(rows[0].devicesUrl).toContain('label-pool');
    expect(rows[0].repairUrl).toContain('needs_manual_repair');

    expect(rows[1]).toMatchObject({
      value: 'pool-b',
      total: 20,
      healthyCount: 20,
      healthyPercent: 100,
      primaryHealthyCount: 18,
      recoveringCount: 2,
      repairCount: 0,
      repairUrl: null,
    });
  });

  it('aggregates Android host_group x health_category records and marks Browser health TBD', () => {
    const androidDim = resolveBreakdownDimension(
      Platform.ANDROID,
      'host_group',
    )!;
    const androidRows = aggregateBreakdownRecords(
      Platform.ANDROID,
      androidDim,
      '("lab_name" = "lab-a")',
      [
        {
          dimensions: {
            'labels."host_group"': 'host-group-a',
            '"health_category"': 'HEALTH_CATEGORY_IN_SERVICE',
          },
          count: '40',
        },
        {
          dimensions: {
            'labels."host_group"': 'host-group-a',
            '"health_category"': 'HEALTH_CATEGORY_IN_AUTO_RECOVERY',
          },
          count: '5',
        },
        {
          dimensions: {
            'labels."host_group"': 'host-group-a',
            '"health_category"': 'HEALTH_CATEGORY_NEED_MANUAL_REPAIR',
          },
          count: '5',
        },
      ],
      50,
    );

    expect(androidRows[0]).toMatchObject({
      value: 'host-group-a',
      total: 50,
      healthyCount: 40,
      healthyPercent: 80,
      primaryHealthyCount: 40,
      recoveringCount: 5,
      repairCount: 5,
      isHealthTbd: false,
    });
    expect(androidRows[0].devicesUrl).toContain(
      '%22host_group%22+%3D+%22host-group-a%22',
    );
    expect(androidRows[0].repairUrl).toContain(
      'HEALTH_CATEGORY_NEED_MANUAL_REPAIR',
    );

    const browserDim = resolveBreakdownDimension(Platform.CHROMIUM, 'pool')!;
    const browserRows = aggregateBreakdownRecords(
      Platform.CHROMIUM,
      browserDim,
      '(ufs."zone" = "TEST_BROWSER")',
      [
        { dimensions: { 'sw."pool"': 'browser-pool-a' }, count: '120' },
        { dimensions: {}, count: '5' },
      ],
      125,
    );

    expect(browserRows[0]).toMatchObject({
      value: 'browser-pool-a',
      total: 120,
      sharePercent: 96,
      healthyCount: null,
      healthyPercent: null,
      isHealthTbd: true,
      repairUrl: null,
    });
    expect(browserRows[1]).toMatchObject({
      value: '',
      displayValue: '(unassigned)',
      total: 5,
      devicesUrl: null,
    });
  });

  it('treats empty or unknown Android health_category values as recovering', () => {
    const androidDim = resolveBreakdownDimension(
      Platform.ANDROID,
      'host_group',
    )!;
    const rows = aggregateBreakdownRecords(
      Platform.ANDROID,
      androidDim,
      '("lab_name" = "lab-a")',
      [
        {
          dimensions: {
            'labels."host_group"': 'hg-1',
            '"health_category"': 'HEALTH_CATEGORY_IN_SERVICE',
          },
          count: '10',
        },
        {
          dimensions: {
            'labels."host_group"': 'hg-1',
            '"health_category"': '',
          },
          count: '3',
        },
        {
          dimensions: {
            'labels."host_group"': 'hg-1',
            '"health_category"': 'HEALTH_CATEGORY_UNKNOWN_FUTURE',
          },
          count: '2',
        },
      ],
      15,
    );
    expect(rows[0]).toMatchObject({
      value: 'hg-1',
      total: 15,
      primaryHealthyCount: 10,
      recoveringCount: 5,
      repairCount: 0,
    });
  });

  it('prefers responseTotal over bucketSum when platformTotal is null and drops trailing split group when truncated', () => {
    const dim = resolveBreakdownDimension(Platform.CHROMEOS, 'pool')!;
    const rows = aggregateBreakdownRecords(
      Platform.CHROMEOS,
      dim,
      '(labels."ufs_zone" = "ZONE_TEST_OS")',
      [
        {
          dimensions: {
            'labels."label-pool"': 'pool-a',
            'labels."dut_state"': 'ready',
          },
          count: '60',
        },
        {
          dimensions: {
            'labels."label-pool"': 'pool-b',
            'labels."dut_state"': 'ready',
          },
          count: '60',
        },
        {
          dimensions: {
            'labels."label-pool"': 'pool-z-split',
            'labels."dut_state"': 'ready',
          },
          count: '10',
        },
      ],
      null,
      { responseTotal: 100, isTruncated: true },
    );

    expect(rows.map((r) => r.value)).toEqual(['pool-a', 'pool-b']);
    expect(rows[0].sharePercent).toBe(60);
    expect(rows[1].sharePercent).toBe(60);
  });

  it('scopes Pixel breakdown queries to the Pixel workspace and links to Pixel devices', () => {
    expect(
      buildBreakdownQueryFilter(Platform.PIXEL, '("lab_name" = "custom-lab")'),
    ).toBe('(("host_group" = "pte_labs")) AND (("lab_name" = "custom-lab"))');

    const pixelFilters = [
      PlatformDeviceFilter.fromPartial({
        platform: Platform.PIXEL,
        filter: '("lab_name" = "custom-lab")',
      }),
    ];
    expect(resolveBreakdownPlatform(pixelFilters, 'pixel')).toBe(
      Platform.PIXEL,
    );

    expect(resolveBreakdownDimension(Platform.PIXEL, null)?.id).toBe('pool');
    const pixelCfg = getPlatformBreakdownConfig(Platform.PIXEL);
    expect(getPlatformBreakdownConfig(Platform.PIXEL)).toBe(pixelCfg);
    expect(pixelCfg?.dimensions.map((d) => d.id)).toEqual([
      'pool',
      'model',
      'run_target',
      'lab',
    ]);

    const pixelDim = resolveBreakdownDimension(Platform.PIXEL, 'run_target')!;
    const rows = aggregateBreakdownRecords(
      Platform.PIXEL,
      pixelDim,
      '("lab_name" = "custom-lab")',
      [
        {
          dimensions: {
            '"run_target"': 'target-alpha',
            '"health_category"': 'HEALTH_CATEGORY_IN_SERVICE',
          },
          count: '18',
        },
        {
          dimensions: {
            '"run_target"': 'target-alpha',
            '"health_category"': 'HEALTH_CATEGORY_NEED_MANUAL_REPAIR',
          },
          count: '2',
        },
      ],
      20,
    );
    expect(rows[0]).toMatchObject({
      value: 'target-alpha',
      total: 20,
      healthyCount: 18,
      repairCount: 2,
    });
    expect(rows[0].devicesUrl).toContain('/ui/fleet/p/pixel/devices?filters=');
    expect(rows[0].repairUrl).toContain('/ui/fleet/p/pixel/devices?filters=');
  });
});
