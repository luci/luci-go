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

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { ReactNode } from 'react';
import { MemoryRouter } from 'react-router';

import { useFleetConsoleClient } from '@/fleet/hooks/prpc_clients';
import { SyncedSearchParamsProvider } from '@/generic_libs/hooks/synced_search_params';
import {
  CountAndroidDevicesResponse,
  CountDevicesResponse,
  Platform,
  PlatformDeviceFilter,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { resolveBreakdownDimension } from './site_breakdown_helpers';
import {
  BREAKDOWN_MAX_PAGES,
  useSiteBreakdownUrlState,
  useSiteDeviceBreakdown,
} from './use_site_device_breakdown';

jest.mock('@/fleet/hooks/prpc_clients', () => ({
  useFleetConsoleClient: jest.fn(),
}));

const mockedUseFleetConsoleClient =
  useFleetConsoleClient as jest.MockedFunction<typeof useFleetConsoleClient>;

function createWrapper(initialUrl = '/ui/fleet/sites/EM25') {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const Wrapper = ({ children }: { children: ReactNode }) => (
    <MemoryRouter initialEntries={[initialUrl]}>
      <SyncedSearchParamsProvider>
        <QueryClientProvider client={queryClient}>
          {children}
        </QueryClientProvider>
      </SyncedSearchParamsProvider>
    </MemoryRouter>
  );
  return { Wrapper, queryClient };
}

describe('useSiteBreakdownUrlState', () => {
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

  it('syncs ?platform= and ?groupBy= and preserves ?groupBy= when re-selecting the active platform', () => {
    const { Wrapper } = createWrapper(
      '/ui/fleet/sites/EM25?platform=chromeos&groupBy=board',
    );
    const { result } = renderHook(() => useSiteBreakdownUrlState(filters), {
      wrapper: Wrapper,
    });

    expect(result.current.activePlatform).toBe(Platform.CHROMEOS);
    expect(result.current.activeDimension?.id).toBe('board');

    // Re-selecting the active platform must not clear ?groupBy=.
    act(() => {
      result.current.selectPlatform(Platform.CHROMEOS);
    });
    expect(result.current.activePlatform).toBe(Platform.CHROMEOS);
    expect(result.current.activeDimension?.id).toBe('board');

    // Selecting the active dimension is a no-op; switching updates ?groupBy=.
    act(() => {
      result.current.selectDimension('board');
    });
    expect(result.current.activeDimension?.id).toBe('board');
    act(() => {
      result.current.selectDimension('model');
    });
    expect(result.current.activeDimension?.id).toBe('model');

    // Switching platform clears ?groupBy= so the new platform uses its default.
    act(() => {
      result.current.selectPlatform(Platform.CHROMIUM);
    });
    expect(result.current.activePlatform).toBe(Platform.CHROMIUM);
    expect(result.current.activeDimension?.id).toBe('pool');
  });
});

describe('useSiteDeviceBreakdown', () => {
  afterEach(() => {
    jest.resetAllMocks();
  });

  it('paginates across nextPageToken and uses page-1 response total when platformTotal is null', async () => {
    const countAndroidDevices = jest
      .fn()
      .mockResolvedValueOnce(
        CountAndroidDevicesResponse.fromPartial({
          totalDevices: 100,
          records: [
            {
              dimensions: {
                'labels."host_group"': 'hg-a',
                '"health_category"': 'HEALTH_CATEGORY_IN_SERVICE',
              },
              count: '60',
            },
          ],
          nextPageToken: 'tok-2',
        }),
      )
      .mockResolvedValueOnce(
        CountAndroidDevicesResponse.fromPartial({
          totalDevices: 0,
          records: [
            {
              dimensions: {
                'labels."host_group"': 'hg-b',
                '"health_category"': '',
              },
              count: '60',
            },
          ],
          nextPageToken: '',
        }),
      );
    mockedUseFleetConsoleClient.mockReturnValue({
      CountAndroidDevices: countAndroidDevices,
    } as unknown as ReturnType<typeof useFleetConsoleClient>);

    const dim = resolveBreakdownDimension(Platform.ANDROID, 'host_group')!;
    const { Wrapper } = createWrapper();
    const { result } = renderHook(
      () =>
        useSiteDeviceBreakdown(
          Platform.ANDROID,
          '("lab_name" = "lab-a")',
          dim,
          null,
        ),
      { wrapper: Wrapper },
    );

    await waitFor(() => expect(result.current.rows).toHaveLength(2));
    expect(countAndroidDevices).toHaveBeenCalledTimes(2);
    expect(countAndroidDevices).toHaveBeenNthCalledWith(
      2,
      expect.objectContaining({ pageToken: 'tok-2' }),
    );
    expect(result.current.isTruncated).toBe(false);
    // Both rows share the page-1 response total (100), not bucketSum (120).
    expect(result.current.rows[0]).toMatchObject({
      value: 'hg-a',
      sharePercent: 60,
    });
    expect(result.current.rows[1]).toMatchObject({
      value: 'hg-b',
      recoveringCount: 60,
      sharePercent: 60,
    });
  });

  it('sets isTruncated after MAX_PAGES and drops the trailing potentially split group', async () => {
    const countDevices = jest.fn().mockImplementation(async (req) => {
      const pageIdx = req.pageToken ? Number(req.pageToken) : 0;
      return CountDevicesResponse.fromPartial({
        total: 500,
        records: [
          {
            dimensions: {
              'labels."label-pool"': `pool-${pageIdx}`,
              'labels."dut_state"': 'ready',
            },
            count: '10',
          },
        ],
        nextPageToken: String(pageIdx + 1),
      });
    });
    mockedUseFleetConsoleClient.mockReturnValue({
      CountDevices: countDevices,
    } as unknown as ReturnType<typeof useFleetConsoleClient>);

    const dim = resolveBreakdownDimension(Platform.CHROMEOS, 'pool')!;
    const { Wrapper } = createWrapper();
    const { result } = renderHook(
      () =>
        useSiteDeviceBreakdown(
          Platform.CHROMEOS,
          '(labels."ufs_zone" = "ZONE_TEST")',
          dim,
          500,
        ),
      { wrapper: Wrapper },
    );

    await waitFor(() => expect(result.current.isTruncated).toBe(true));
    expect(countDevices).toHaveBeenCalledTimes(BREAKDOWN_MAX_PAGES);
    // pool-4 (last page's trailing group) is dropped to avoid split state counts.
    expect(result.current.rows.map((r) => r.value)).not.toContain(
      `pool-${BREAKDOWN_MAX_PAGES - 1}`,
    );
    expect(result.current.rows).toHaveLength(BREAKDOWN_MAX_PAGES - 1);
  });

  it('stops paginating when the TanStack Query signal is aborted mid-loop', async () => {
    let resolveFirstPage!: (val: CountDevicesResponse) => void;
    const countDevices = jest.fn().mockImplementationOnce(
      () =>
        new Promise<CountDevicesResponse>((resolve) => {
          resolveFirstPage = resolve;
        }),
    );
    mockedUseFleetConsoleClient.mockReturnValue({
      CountDevices: countDevices,
    } as unknown as ReturnType<typeof useFleetConsoleClient>);

    const dim = resolveBreakdownDimension(Platform.CHROMEOS, 'pool')!;
    const { Wrapper, queryClient } = createWrapper();
    renderHook(
      () =>
        useSiteDeviceBreakdown(
          Platform.CHROMEOS,
          '(labels."ufs_zone" = "ZONE_TEST")',
          dim,
          100,
        ),
      { wrapper: Wrapper },
    );

    await waitFor(() => expect(countDevices).toHaveBeenCalledTimes(1));
    await queryClient.cancelQueries({ queryKey: ['SiteDeviceBreakdown'] });
    await act(async () => {
      resolveFirstPage(
        CountDevicesResponse.fromPartial({
          total: 100,
          records: [
            {
              dimensions: {
                'labels."label-pool"': 'pool-a',
                'labels."dut_state"': 'ready',
              },
              count: '10',
            },
          ],
          nextPageToken: 'page-2',
        }),
      );
      await Promise.resolve();
    });

    expect(countDevices).toHaveBeenCalledTimes(1);
  });

  it('queries CountAndroidDevices with Pixel workspace baseFilter for Pixel breakdowns', async () => {
    const countAndroidDevices = jest.fn().mockResolvedValue(
      CountAndroidDevicesResponse.fromPartial({
        totalDevices: 12,
        records: [
          {
            dimensions: {
              '"run_target"': 'target-alpha',
              '"health_category"': 'HEALTH_CATEGORY_IN_SERVICE',
            },
            count: '12',
          },
        ],
      }),
    );
    mockedUseFleetConsoleClient.mockReturnValue({
      CountAndroidDevices: countAndroidDevices,
    } as unknown as ReturnType<typeof useFleetConsoleClient>);

    const dim = resolveBreakdownDimension(Platform.PIXEL, 'run_target')!;
    const { Wrapper } = createWrapper('/ui/fleet/sites/DEMO-PIXEL');
    const { result } = renderHook(
      () =>
        useSiteDeviceBreakdown(
          Platform.PIXEL,
          '("lab_name" = "custom-lab")',
          dim,
          12,
        ),
      { wrapper: Wrapper },
    );

    await waitFor(() => expect(result.current.rows).toHaveLength(1));
    expect(countAndroidDevices).toHaveBeenCalledWith(
      expect.objectContaining({
        filter:
          '(("host_group" = "pte_labs")) AND (("lab_name" = "custom-lab"))',
      }),
    );
    expect(result.current.rows[0]).toMatchObject({
      value: 'target-alpha',
      total: 12,
      healthyCount: 12,
    });
  });
});
