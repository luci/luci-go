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
  act,
  render,
  screen,
  fireEvent,
  waitFor,
} from '@testing-library/react';

import { ShortcutProvider } from '@/fleet/components/shortcut_provider';
import { SettingsProvider } from '@/fleet/context/providers';
import { useFleetConsoleClient } from '@/fleet/hooks/prpc_clients';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { AndroidDevicesPage } from './android_devices_page';

jest.mock('@/fleet/hooks/prpc_clients');
jest.mock('@/generic_libs/components/google_analytics', () => ({
  useGoogleAnalytics: () => ({ trackEvent: jest.fn() }),
  TrackLeafRoutePageView: ({ children }: { children: React.ReactNode }) =>
    children,
}));

// Stub background admin tasks alert polling to prevent unneeded network requests
jest.mock('../common/admin_tasks_alert', () => ({
  AdminTasksAlert: () => null,
}));

describe('<AndroidDevicesPage /> Integration', () => {
  const mockHealthResponse = {
    totalDevices: 100,
    totalHosts: 10,
    labRunningHosts: 8,
    labMissingHosts: 2,
    average7d: 0.842,
    average30d: 0.815,
    healthCategoryInService: {
      total: 70,
      statusCounts: { IDLE: 50, BUSY: 20 },
      average7d: 0.912,
      average30d: 0.895,
    },
    healthCategoryInTransition: {
      total: 10,
      statusCounts: { INIT: 5, PREPPING: 5 },
    },
    healthCategoryInAutoRecovery: {
      total: 10,
      statusCounts: { DIRTY: 10 },
    },
    healthCategoryNeedManualRepair: {
      total: 10,
      statusCounts: { MISSING: 5, FAILED: 5 },
    },
    healthCategoryUnspecified: {
      total: 0,
      statusCounts: {},
    },
  };

  const mockListResponse = {
    devices: [
      {
        id: 'dev-1',
        runTarget: 'pixel8',
        realm: 'test-realm',
        healthCategory: 'HEALTH_CATEGORY_IN_SERVICE',
        omnilabSpec: {
          labels: {
            lab_name: { values: ['mock-pixel-lab'] },
          },
        },
      },
      {
        id: 'dev-2',
        runTarget: 'pixel9',
        realm: 'test-realm',
        healthCategory: 'HEALTH_CATEGORY_NEED_MANUAL_REPAIR',
        omnilabSpec: {
          labels: {
            lab_name: { values: ['mock-pixel-lab'] },
          },
        },
      },
    ],
    totalSize: 2,
    nextPageToken: '',
  };

  beforeEach(() => {
    jest.clearAllMocks();
    localStorage.clear();
    sessionStorage.clear();
    window.history.pushState({}, '', '/');

    const mockUseFleetConsoleClient = useFleetConsoleClient as jest.Mock;
    mockUseFleetConsoleClient.mockReturnValue({
      CountAndroidDevices: {
        query: () => ({
          queryKey: ['CountAndroidDevices'],
          queryFn: async () => mockHealthResponse,
        }),
      },
      CountDevices: {
        query: () => ({
          queryKey: ['CountDevices'],
          queryFn: async () => ({
            androidCount: {
              totalDevices: 100,
              totalHosts: 10,
              idleDevices: 50,
              busyDevices: 20,
              labRunningHosts: 8,
              labMissingHosts: 2,
              average7d: 0.842,
              average30d: 0.815,
            },
          }),
        }),
      },
      ListAndroidDevices: {
        query: () => ({
          queryKey: ['ListAndroidDevices'],
          queryFn: async () => mockListResponse,
        }),
      },
      GetDeviceDimensions: {
        query: () => ({
          queryKey: ['GetDeviceDimensions'],
          queryFn: async () => ({
            baseDimensions: {},
            labels: {
              location_group_tag: { values: ['demo-location-1'] },
            },
          }),
        }),
      },
    });
  });

  afterEach(() => {
    localStorage.clear();
    sessionStorage.clear();
    window.history.pushState({}, '', '/');
  });

  it('renders page with AndroidHealthSummaryHeader', async () => {
    render(
      <FakeContextProvider
        mountedPath="/p/:platform/devices"
        routerOptions={{
          initialEntries: ['/p/android/devices'],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <AndroidDevicesPage workspace="Android" />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(screen.getByText('Device Health Metrics')).toBeInTheDocument();
    expect(await screen.findByText('In Service')).toBeInTheDocument();
    expect(screen.getByText('Need Manual Repair')).toBeInTheDocument();
    expect(screen.getByText('In Automated Maintenance')).toBeInTheDocument();
  });

  it('renders utilization metrics when utilization flag is enabled', async () => {
    localStorage.setItem(
      'featureFlag:fleet-console:android-utilization-metrics',
      'on',
    );

    render(
      <FakeContextProvider
        mountedPath="/p/:platform/devices"
        routerOptions={{
          initialEntries: ['/p/android/devices'],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <AndroidDevicesPage workspace="Android" />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(screen.getByText('Device Health Metrics')).toBeInTheDocument();
    // Total Devices utilization is shown
    expect(await screen.findByText('84.20%')).toBeInTheDocument();
    expect(screen.getByText('81.50%')).toBeInTheDocument();
  });

  it('filters by category when clicking In Service metric on health header', async () => {
    render(
      <FakeContextProvider
        mountedPath="/p/:platform/devices"
        routerOptions={{
          initialEntries: ['/p/android/devices'],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <AndroidDevicesPage workspace="Android" />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    const inServiceBtn = await screen.findByRole('button', {
      name: /In Service/i,
    });
    fireEvent.click(inServiceBtn);

    expect(screen.getByText('In Service')).toBeInTheDocument();
  });

  it('renders Location Tag column header when location_group_tag is requested in URL params', async () => {
    render(
      <FakeContextProvider
        mountedPath="/p/:platform/devices"
        routerOptions={{
          initialEntries: ['/p/android/devices?c=id&c=location_group_tag'],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <AndroidDevicesPage workspace="Android" />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(await screen.findByText('Location Tag')).toBeInTheDocument();
  });

  it('renders Request Restoration button when devices are selected in Pixel workspace', async () => {
    render(
      <FakeContextProvider
        mountedPath="/p/:platform/devices"
        routerOptions={{
          initialEntries: ['/p/pixel/devices'],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <AndroidDevicesPage workspace="Pixel" />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(await screen.findByText('dev-1')).toBeInTheDocument();
    expect(
      screen.queryByTestId('file-restoration-bug-button'),
    ).not.toBeInTheDocument();

    const checkbox = screen.getByTestId('select-checkbox-dev-1');
    fireEvent.click(checkbox);

    const button = await screen.findByTestId('file-restoration-bug-button');
    expect(button).toBeInTheDocument();
    expect(button).toHaveTextContent('Request restoration');
  });

  it('does not render Request Restoration button when devices are selected in Android workspace', async () => {
    render(
      <FakeContextProvider
        mountedPath="/p/:platform/devices"
        routerOptions={{
          initialEntries: ['/p/android/devices'],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <AndroidDevicesPage workspace="Android" />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(await screen.findByText('dev-1')).toBeInTheDocument();

    const checkbox = screen.getByTestId('select-checkbox-dev-1');
    fireEvent.click(checkbox);

    expect(
      screen.queryByTestId('file-restoration-bug-button'),
    ).not.toBeInTheDocument();
  });

  it.each([
    { workspace: 'Android' as const, platformPath: 'android' },
    { workspace: 'Pixel' as const, platformPath: 'pixel' },
  ])(
    'disambiguates shared host and device IDs for row selection and details links in $workspace workspace',
    async ({ workspace, platformPath }) => {
      const mockUseFleetConsoleClient = useFleetConsoleClient as jest.Mock;
      const baseClient = mockUseFleetConsoleClient.mock.results[0]?.value ?? {};
      mockUseFleetConsoleClient.mockReturnValue({
        ...baseClient,
        CountAndroidDevices: {
          query: () => ({
            queryKey: ['CountAndroidDevices'],
            queryFn: async () => mockHealthResponse,
          }),
        },
        CountDevices: {
          query: () => ({
            queryKey: ['CountDevices'],
            queryFn: async () => ({
              androidCount: {
                totalDevices: 1,
                totalHosts: 1,
              },
            }),
          }),
        },
        GetDeviceDimensions: {
          query: () => ({
            queryKey: ['GetDeviceDimensions'],
            queryFn: async () => ({ baseDimensions: {}, labels: {} }),
          }),
        },
        ListAndroidDevices: {
          query: () => ({
            queryKey: ['ListAndroidDevices', workspace, 'shared-id'],
            queryFn: async () => ({
              devices: [
                {
                  id: 'shared-id',
                  runTarget: 'pixel9',
                  realm: 'test-realm',
                  healthCategory: 'HEALTH_CATEGORY_IN_SERVICE',
                  omnilabSpec: {
                    labels: {
                      fc_machine_type: { values: ['device'] },
                      lab_name: { values: ['mock-pixel-lab'] },
                    },
                  },
                },
                {
                  id: 'shared-id',
                  runTarget: '',
                  realm: 'test-realm',
                  healthCategory: 'HEALTH_CATEGORY_NEED_MANUAL_REPAIR',
                  omnilabSpec: {
                    labels: {
                      fc_machine_type: { values: ['host'] },
                      lab_name: { values: ['mock-pixel-lab'] },
                    },
                  },
                },
              ],
              totalSize: 2,
              nextPageToken: '',
            }),
          }),
        },
      });

      render(
        <FakeContextProvider
          mountedPath="/p/:platform/devices"
          routerOptions={{
            initialEntries: [`/p/${platformPath}/devices`],
          }}
        >
          <SettingsProvider>
            <ShortcutProvider>
              <AndroidDevicesPage workspace={workspace} />
            </ShortcutProvider>
          </SettingsProvider>
        </FakeContextProvider>,
      );

      const links = await screen.findAllByRole('link', { name: 'shared-id' });
      expect(links).toHaveLength(2);
      expect(links.map((l) => l.getAttribute('href'))).toEqual([
        `/ui/fleet/p/${platformPath}/devices/shared-id?machine_type=device`,
        `/ui/fleet/p/${platformPath}/devices/shared-id?machine_type=host`,
      ]);

      const deviceCheckbox = screen.getByTestId(
        'select-checkbox-shared-id:device',
      ) as HTMLInputElement;
      const hostCheckbox = screen.getByTestId(
        'select-checkbox-shared-id:host',
      ) as HTMLInputElement;
      expect(deviceCheckbox.checked).toBe(false);
      expect(hostCheckbox.checked).toBe(false);

      fireEvent.click(hostCheckbox);
      expect(hostCheckbox.checked).toBe(true);
      expect(deviceCheckbox.checked).toBe(false);
    },
  );

  const setupPaginatedDevicesMock = () => {
    const mockUseFleetConsoleClient = useFleetConsoleClient as jest.Mock;
    const baseClient = mockUseFleetConsoleClient.mock.results[0]?.value ?? {};
    mockUseFleetConsoleClient.mockReturnValue({
      ...baseClient,
      CountAndroidDevices: {
        query: () => ({
          queryKey: ['CountAndroidDevices'],
          queryFn: async () => mockHealthResponse,
        }),
      },
      CountDevices: {
        query: () => ({
          queryKey: ['CountDevices'],
          queryFn: async () => ({
            androidCount: {
              totalDevices: 200,
              totalHosts: 0,
            },
          }),
        }),
      },
      GetDeviceDimensions: {
        query: () => ({
          queryKey: ['GetDeviceDimensions'],
          queryFn: async () => ({ baseDimensions: {}, labels: {} }),
        }),
      },
      ListAndroidDevices: {
        query: (req: { pageToken?: string; pageSize?: number }) => ({
          queryKey: ['ListAndroidDevices', req.pageToken, req.pageSize],
          queryFn: async () =>
            req.pageToken === 'page-2'
              ? {
                  devices: [
                    {
                      id: 'dev-page-2',
                      runTarget: 'pixel9',
                      realm: 'test-realm',
                      healthCategory: 'HEALTH_CATEGORY_IN_SERVICE',
                      omnilabSpec: {
                        labels: {
                          fc_machine_type: { values: ['device'] },
                          lab_name: { values: ['mock-pixel-lab'] },
                        },
                      },
                    },
                  ],
                  totalSize: 200,
                  nextPageToken: '',
                }
              : {
                  devices: [
                    {
                      id: 'dev-page-1',
                      runTarget: 'pixel8',
                      realm: 'test-realm',
                      healthCategory: 'HEALTH_CATEGORY_IN_SERVICE',
                      omnilabSpec: {
                        labels: {
                          fc_machine_type: { values: ['device'] },
                          lab_name: { values: ['mock-pixel-lab'] },
                        },
                      },
                    },
                  ],
                  totalSize: 200,
                  nextPageToken: 'page-2',
                },
        }),
      },
    });
  };

  it('clears row selection when navigating to another page', async () => {
    setupPaginatedDevicesMock();

    render(
      <FakeContextProvider
        mountedPath="/p/:platform/devices"
        routerOptions={{
          initialEntries: ['/p/pixel/devices'],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <AndroidDevicesPage workspace="Pixel" />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(await screen.findByText('dev-page-1')).toBeInTheDocument();

    const page1Checkbox = screen.getByTestId(
      'select-checkbox-dev-page-1:device',
    ) as HTMLInputElement;
    fireEvent.click(page1Checkbox);
    expect(page1Checkbox.checked).toBe(true);

    // Navigating to page 2 should clear rowSelection so Export menu resets.
    fireEvent.click(screen.getByLabelText('Go to next page'));
    expect(await screen.findByText('dev-page-2')).toBeInTheDocument();

    fireEvent.click(screen.getByText('Export'));
    expect(
      await screen.findByText('Current page (1) (CSV)'),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Selected rows/)).not.toBeInTheDocument();
  });

  it('clears row selection when changing page size', async () => {
    setupPaginatedDevicesMock();

    render(
      <FakeContextProvider
        mountedPath="/p/:platform/devices"
        routerOptions={{
          initialEntries: ['/p/pixel/devices'],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <AndroidDevicesPage workspace="Pixel" />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(await screen.findByText('dev-page-1')).toBeInTheDocument();

    const page1Checkbox = screen.getByTestId(
      'select-checkbox-dev-page-1:device',
    ) as HTMLInputElement;
    fireEvent.click(page1Checkbox);
    expect(page1Checkbox.checked).toBe(true);

    // Change page size on page 1 (pageToken stays empty) to exercise pageSize.
    fireEvent.mouseDown(screen.getByLabelText(/Rows per page/i));
    fireEvent.click(await screen.findByText('25'));

    expect(await screen.findByText('dev-page-1')).toBeInTheDocument();
    const page1CheckboxAfterResize = screen.getByTestId(
      'select-checkbox-dev-page-1:device',
    ) as HTMLInputElement;
    expect(page1CheckboxAfterResize.checked).toBe(false);

    fireEvent.click(screen.getByText('Export'));
    expect(
      await screen.findByText('Current page (1) (CSV)'),
    ).toBeInTheDocument();
    expect(screen.queryByText(/Selected rows/)).not.toBeInTheDocument();
  });

  it('applies URL filters immediately on cold cache without flashing unfiltered totals or refetching on hydration', async () => {
    let resolveDimensions!: (val: {
      baseDimensions: Record<string, { values: string[] }>;
      labels: Record<string, { values: string[] }>;
    }) => void;
    const dimensionsPromise = new Promise<{
      baseDimensions: Record<string, { values: string[] }>;
      labels: Record<string, { values: string[] }>;
    }>((resolve) => {
      resolveDimensions = resolve;
    });

    const countFiltersSeen: string[] = [];
    const listFiltersSeen: string[] = [];
    const filteredHealthResponse = {
      ...mockHealthResponse,
      totalDevices: 3,
      totalHosts: 2,
      labRunningHosts: 2,
      labMissingHosts: 0,
      healthCategoryInService: {
        total: 3,
        statusCounts: { IDLE: 3 },
      },
      healthCategoryInTransition: { total: 0, statusCounts: {} },
      healthCategoryInAutoRecovery: { total: 0, statusCounts: {} },
      healthCategoryNeedManualRepair: { total: 0, statusCounts: {} },
    };
    const unfilteredHealthResponse = {
      ...mockHealthResponse,
      totalDevices: 27846,
    };

    const mockUseFleetConsoleClient = useFleetConsoleClient as jest.Mock;
    mockUseFleetConsoleClient.mockReturnValue({
      CountAndroidDevices: {
        query: (req: { filter?: string }) => ({
          queryKey: ['CountAndroidDevices', req.filter],
          queryFn: async () => {
            const filter = req.filter ?? '';
            countFiltersSeen.push(filter);
            return filter.includes('lab_location')
              ? filteredHealthResponse
              : unfilteredHealthResponse;
          },
        }),
      },
      ListAndroidDevices: {
        query: (req: { filter?: string }) => ({
          queryKey: ['ListAndroidDevices', req.filter],
          queryFn: async () => {
            const filter = req.filter ?? '';
            listFiltersSeen.push(filter);
            return {
              ...mockListResponse,
              totalSize: filter.includes('lab_location') ? 3 : 27846,
            };
          },
        }),
      },
      GetDeviceDimensions: {
        query: () => ({
          queryKey: ['GetDeviceDimensions', 'cold-cache-test'],
          queryFn: () => dimensionsPromise,
        }),
      },
    });

    render(
      <FakeContextProvider
        mountedPath="/p/:platform/devices"
        routerOptions={{
          initialEntries: [
            '/p/android/devices?filters=labels.%22lab_location%22+%3D+%22mock-lab-a%22',
          ],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <AndroidDevicesPage workspace="Android" />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    // Filtered count and devices load immediately while GetDeviceDimensions is still pending.
    expect(await screen.findByText('dev-1')).toBeInTheDocument();
    expect(screen.queryByText('27,846')).not.toBeInTheDocument();
    expect(countFiltersSeen).toEqual([
      'host_group != "pte_labs" AND (labels."lab_location" = "mock-lab-a")',
    ]);
    expect(listFiltersSeen).toEqual([
      'host_group != "pte_labs" AND (labels."lab_location" = "mock-lab-a")',
    ]);
    expect(screen.getByTestId('filter-chip')).toHaveTextContent(
      '1 | Lab Location IN mock-lab-a',
    );

    // Select a row before dimensions finish hydrating.
    const rowCheckbox = screen.getByTestId(
      'select-checkbox-dev-1',
    ) as HTMLInputElement;
    fireEvent.click(rowCheckbox);
    expect(rowCheckbox.checked).toBe(true);

    // Hydrate dimensions; filter string must stay byte-identical so neither
    // CountAndroidDevices nor ListAndroidDevices refetches and selection stays intact.
    await act(async () => {
      resolveDimensions({
        baseDimensions: {},
        labels: {
          lab_location: { values: ['mock-lab-a', 'mock-lab-b'] },
        },
      });
    });

    await waitFor(() => {
      expect(screen.getByTestId('filter-chip')).toHaveTextContent(
        '1 | Lab Location IN mock-lab-a',
      );
    });

    expect(countFiltersSeen).toHaveLength(1);
    expect(listFiltersSeen).toHaveLength(1);
    expect(
      (screen.getByTestId('select-checkbox-dev-1') as HTMLInputElement).checked,
    ).toBe(true);
  });
});
