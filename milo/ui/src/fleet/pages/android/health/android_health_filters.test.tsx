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

import { renderHook } from '@testing-library/react';
import React from 'react';

import { useAndroidFilters } from '@/fleet/pages/device_list_page/android/use_android_filters';
import { useDeviceDimensions } from '@/fleet/pages/device_list_page/common/use_device_dimensions';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import {
  buildAndroidDevicesDrilldownUrl,
  STATE_DRILLDOWN_CLAUSES,
} from './android_health_filters';
import { useAndroidHealthFilterBuilders } from './use_android_health_filters';
import { UtilizationBucketKey } from './utilization_metrics';

jest.mock('@/fleet/pages/device_list_page/common/use_device_dimensions');

describe('android_health_filters', () => {
  afterEach(() => {
    jest.clearAllMocks();
  });

  it('builds NULL-safe live devices drilldown URLs for Android and Pixel workspaces', () => {
    const idleUrl = buildAndroidDevicesDrilldownUrl('Android', {
      globalFilter: 'id = "dev-9"',
      cohortType: 'run_target',
      cohortValue: 'android-board-a',
      bucket: 'idle',
    });
    expect(idleUrl.startsWith('/ui/fleet/p/android/devices?filters=')).toBe(
      true,
    );
    const decodedIdle = decodeURIComponent(idleUrl.split('filters=')[1]);
    expect(decodedIdle).toContain('id = "dev-9"');
    expect(decodedIdle).toContain('run_target = "android-board-a"');
    expect(decodedIdle).toContain('fc_machine_type = "device"');
    expect(decodedIdle).toContain(STATE_DRILLDOWN_CLAUSES.idle);
    expect(decodedIdle).toContain('NOT state:*');
    expect(decodedIdle).not.toContain('state != "BUSY"');

    const brokenPixelUrl = buildAndroidDevicesDrilldownUrl('Pixel', {
      cohortType: 'run_target',
      cohortValue: 'pte-target-1',
      bucket: 'broken',
    });
    expect(
      brokenPixelUrl.startsWith('/ui/fleet/p/pixel/devices?filters='),
    ).toBe(true);
    const decodedBroken = decodeURIComponent(
      brokenPixelUrl.split('filters=')[1],
    );
    expect(decodedBroken).toContain('fc_machine_type = "device"');
    expect(decodedBroken).toContain('NOT health_category:*');
    expect(decodedBroken).toContain('HEALTH_CATEGORY_NEED_MANUAL_REPAIR');
  });

  it('excludes host_group and case-variant superseded labels even in Pixel workspace', () => {
    (useDeviceDimensions as jest.Mock).mockReturnValue({
      data: {
        baseDimensions: {
          run_target: { values: ['pte-target-1'] },
          host_group: { values: ['pte_labs', 'other-group'] },
        },
        labels: {
          host_group: { values: ['pte_labs'] },
          Host_Group: { values: ['pte_labs'] },
          Run_Target: { values: ['pte-target-1'] },
          Status: { values: ['IDLE'] },
          pool: { values: ['presubmit'] },
        },
      },
      isLoading: false,
      isPending: false,
    });

    const { result } = renderHook(
      () => useAndroidHealthFilterBuilders('Pixel'),
      { wrapper: FakeContextProvider },
    );

    const keys = Object.keys(result.current.filterBuilders);
    expect(keys).not.toContain('host_group');
    expect(keys).not.toContain('labels."host_group"');
    expect(keys).not.toContain('labels."Host_Group"');
    expect(keys).not.toContain('labels."Run_Target"');
    expect(keys).not.toContain('labels."Status"');
    expect(keys).toContain('labels."pool"');
  });

  it('filters pte_labs out of host_group options in Android workspace', () => {
    (useDeviceDimensions as jest.Mock).mockReturnValue({
      data: {
        baseDimensions: {
          run_target: { values: ['android-board-a'] },
          host_group: { values: ['pte_labs', 'lab-group-a', 'lab-group-b'] },
        },
        labels: {},
      },
      isLoading: false,
      isPending: false,
    });

    const { result } = renderHook(
      () => useAndroidHealthFilterBuilders('Android'),
      { wrapper: FakeContextProvider },
    );

    const built = result.current.filterBuilders['host_group'].build(
      'host_group',
      jest.fn(),
      null,
    );
    expect(built.isError).toBe(false);
    expect(built.isError ? [] : Object.keys(built.value.getOptions())).toEqual([
      'lab-group-a',
      'lab-group-b',
    ]);
  });

  it('preserves allowed cold-cache placeholders while pending and skips disallowed keys', () => {
    (useDeviceDimensions as jest.Mock).mockReturnValue({
      data: undefined,
      isLoading: true,
      isPending: true,
      isError: false,
    });

    const { result } = renderHook(
      () =>
        useAndroidHealthFilterBuilders(
          'Pixel',
          'labels."pool" = "presubmit" AND host_group = "pte_labs" AND labels."status" = "IDLE" AND labels."host_group" = "pte_labs"',
        ),
      { wrapper: FakeContextProvider },
    );

    expect(result.current.isLoading).toBe(true);
    const keys = Object.keys(result.current.filterBuilders);
    expect(keys).toContain('labels."pool"');
    expect(keys).not.toContain('host_group');
    expect(keys).not.toContain('labels."status"');
    expect(keys).not.toContain('labels."host_group"');
  });

  it('clears isLoading when GetDeviceDimensions fails', () => {
    (useDeviceDimensions as jest.Mock).mockReturnValue({
      data: undefined,
      isLoading: false,
      isPending: false,
      isError: true,
    });

    const { result } = renderHook(
      () => useAndroidHealthFilterBuilders('Android'),
      { wrapper: FakeContextProvider },
    );

    expect(result.current.isLoading).toBe(false);
  });

  it.each<[UtilizationBucketKey, boolean]>([
    ['testing', true],
    ['idle', true],
    ['fleetTask', false],
    ['broken', false],
  ])(
    'round-trips %s drilldown URL cleanly through useAndroidFilters with zero warnings',
    (bucket, expectStateActive) => {
      (useDeviceDimensions as jest.Mock).mockReturnValue({
        data: {
          baseDimensions: {
            run_target: { values: ['android-board-a'] },
            fc_machine_type: { values: ['device', 'host'] },
          },
          labels: {},
        },
        isLoading: false,
        isPending: false,
      });

      const url = buildAndroidDevicesDrilldownUrl('Android', {
        cohortType: 'run_target',
        cohortValue: 'android-board-a',
        bucket,
      });

      const { result } = renderHook(() => useAndroidFilters('Android'), {
        wrapper: ({ children }: { children: React.ReactNode }) => (
          <FakeContextProvider
            mountedPath="/ui/fleet/p/android/devices"
            routerOptions={{ initialEntries: [url] }}
          >
            {children}
          </FakeContextProvider>
        ),
      });

      expect(result.current.warnings).toEqual([]);
      const fv = result.current.filterValues ?? {};
      expect(fv['"health_category"']?.isActive()).toBe(true);
      expect(fv['"state"']?.isActive() ?? false).toBe(expectStateActive);
    },
  );
});
