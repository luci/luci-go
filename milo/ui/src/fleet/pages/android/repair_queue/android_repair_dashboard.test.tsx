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
import { fireEvent, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useLocation } from 'react-router';

import * as FeatureFlagsModule from '@/common/feature_flags';
import { ShortcutProvider } from '@/fleet/components/shortcut_provider';
import { SettingsProvider } from '@/fleet/context/providers';
import * as PrpcClientsModule from '@/fleet/hooks/prpc_clients';
import * as UseAndroidPriorityRulesModule from '@/fleet/pages/android/repair_queue/use_android_priority_rules';
import * as UseAndroidRepairQueueModule from '@/fleet/pages/android/repair_queue/use_android_repair_queue';
import { getAndroidRepairQueueRowId } from '@/fleet/pages/android/repair_queue/use_android_repair_queue_columns';
import * as UseClaimAndroidRepairTaskModule from '@/fleet/pages/android/repair_queue/use_claim_android_repair_task';
import { Component as AndroidRepairsPageComponent } from '@/fleet/pages/android/repairs/repairs_page';
import * as UsePhysicalSitesModule from '@/fleet/pages/sites_page/use_physical_sites';
import { createMockUseFleetConsoleClient } from '@/fleet/testing_tools/mocks/fleet_console_client';
import {
  getMobileHarnessDeviceListLink,
  getMobileHarnessHostListLink,
} from '@/fleet/utils/mobile_harness';
import { AndroidPageWorkspace } from '@/fleet/workspaces';
import {
  AndroidMachineType,
  AndroidRepairQueueItem,
  AndroidWorkspace,
  PhysicalSite,
  Platform,
  PlatformDeviceFilter,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { AndroidRepairDashboard } from './android_repair_dashboard';
import { resolveAndroidRepairSiteOptions } from './use_android_repair_site';

const mockTrackEvent = jest.fn();
jest.mock('@/generic_libs/components/google_analytics', () => ({
  ...jest.requireActual('@/generic_libs/components/google_analytics'),
  useGoogleAnalytics: () => ({ trackEvent: mockTrackEvent }),
  TrackLeafRoutePageView: ({ children }: { children: React.ReactNode }) =>
    children,
}));

const MOCK_QUEUE_ITEMS: readonly AndroidRepairQueueItem[] = [
  {
    deviceId: 'android-device-101',
    fcMachineType: AndroidMachineType.ANDROID_MACHINE_TYPE_DEVICE,
    hostGroups: ['group1', 'group2'],
    runTarget: 'seahawk',
    state: 'MISSING',
    taskId: '101',
    claimedBy: '',
    claimedAt: undefined,
    hostGroupHealthPct: 0.824,
    runTargetHealthPct: 0.95,
    priorityScore: '250',
    labName: 'MTV-1',
    matchedRuleIds: ['1'],
    etag: 'etag-101',
    rank: 1,
  },
  {
    deviceId: 'android-device-102',
    fcMachineType: AndroidMachineType.ANDROID_MACHINE_TYPE_DEVICE,
    hostGroups: ['group3'],
    runTarget: 'mustang',
    state: 'FAILED',
    taskId: '102',
    claimedBy: 'user@example.com',
    claimedAt: '2026-09-16T10:00:00Z',
    hostGroupHealthPct: undefined,
    runTargetHealthPct: undefined,
    priorityScore: '50',
    labName: 'MTV-2',
    matchedRuleIds: [],
    etag: 'etag-102',
    rank: 2,
  },
];

// A device and a host sharing the same `deviceId` and no `taskId`; the
// table must still key them as distinct rows via `fcMachineType`.
const MOCK_SAME_ID_ITEMS: readonly AndroidRepairQueueItem[] = [
  {
    ...MOCK_QUEUE_ITEMS[0],
    deviceId: 'shared-id-1',
    fcMachineType: AndroidMachineType.ANDROID_MACHINE_TYPE_DEVICE,
    taskId: '0',
    labName: 'LAB-DEVICE',
  },
  {
    ...MOCK_QUEUE_ITEMS[0],
    deviceId: 'shared-id-1',
    fcMachineType: AndroidMachineType.ANDROID_MACHINE_TYPE_HOST,
    taskId: '0',
    labName: 'LAB-HOST',
  },
];

describe('<AndroidRepairDashboard />', () => {
  let queryClient: QueryClient;

  beforeEach(() => {
    window.localStorage.clear();
    queryClient = new QueryClient({
      defaultOptions: {
        queries: {
          retry: false,
        },
      },
    });

    jest
      .spyOn(PrpcClientsModule, 'useFleetConsoleClient')
      .mockImplementation(createMockUseFleetConsoleClient());
  });

  afterEach(() => {
    window.localStorage.clear();
    jest.restoreAllMocks();
  });

  const renderDashboard = (workspace: AndroidPageWorkspace = 'Android') =>
    render(
      <QueryClientProvider client={queryClient}>
        <FakeContextProvider
          mountedPath="/p/:platform/repairs"
          routerOptions={{
            initialEntries: [
              workspace === 'Pixel' ? '/p/pixel/repairs' : '/p/android/repairs',
            ],
          }}
        >
          <SettingsProvider>
            <ShortcutProvider>
              <AndroidRepairDashboard workspace={workspace} />
            </ShortcutProvider>
          </SettingsProvider>
        </FakeContextProvider>
      </QueryClientProvider>,
    );

  it('renders all columns for Android and hides Host Group for Pixel', () => {
    jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: {
          repairQueueItems: MOCK_QUEUE_ITEMS,
          totalSize: 2,
          nextPageToken: '',
        },
        inProgressCount: 1,
        isPending: false,
        isError: false,
        isFetching: false,
        isLoading: false,
        isPlaceholderData: false,
      } as unknown as ReturnType<
        typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
      >);

    const { unmount } = renderDashboard('Android');

    expect(
      screen.getByText('Android Manual Repair Dashboard'),
    ).toBeInTheDocument();
    expect(screen.getByText(/My tasks \(\d+\):/)).toBeInTheDocument();
    expect(screen.getByText('Show devices')).toBeInTheDocument();
    expect(screen.getByText('Rank')).toBeInTheDocument();
    expect(screen.getByText('ID')).toBeInTheDocument();
    expect(screen.queryByText('Id')).not.toBeInTheDocument();
    expect(screen.getByText('Machine Type')).toBeInTheDocument();
    expect(screen.getByText('Lab')).toBeInTheDocument();
    expect(screen.getByText('Host Group')).toBeInTheDocument();
    expect(screen.getByText('Run Target')).toBeInTheDocument();
    expect(
      screen.getByText('Host Group / Run Target Health'),
    ).toBeInTheDocument();
    expect(screen.getByText('State')).toBeInTheDocument();
    expect(screen.getByText('Priority Score')).toBeInTheDocument();
    expect(screen.getByText('Assignee')).toBeInTheDocument();
    expect(screen.getByText('MTV-1')).toBeInTheDocument();
    expect(screen.getByText('MTV-2')).toBeInTheDocument();
    expect(screen.getByText('+250 pts')).toBeInTheDocument();
    expect(screen.getByText('+50 pts')).toBeInTheDocument();

    unmount();

    renderDashboard('Pixel');

    expect(
      screen.getByText('Pixel Manual Repair Dashboard'),
    ).toBeInTheDocument();
    expect(screen.getByText('Rank')).toBeInTheDocument();
    expect(screen.getByText('ID')).toBeInTheDocument();
    expect(screen.queryByText('Id')).not.toBeInTheDocument();
    expect(screen.getByText('Machine Type')).toBeInTheDocument();
    expect(screen.getByText('Lab')).toBeInTheDocument();
    expect(screen.queryByText('Host Group')).not.toBeInTheDocument();
    expect(screen.getByText('Run Target')).toBeInTheDocument();
    expect(
      screen.getByText('Host Group / Run Target Health'),
    ).toBeInTheDocument();
    expect(screen.getByText('State')).toBeInTheDocument();
    expect(screen.getByText('Priority Score')).toBeInTheDocument();
    expect(screen.getByText('Assignee')).toBeInTheDocument();
  });

  it('triggers claim and unclaim mutations when clicking Assignee buttons/avatars', () => {
    const mockClaim = jest.fn();
    const mockUnclaim = jest.fn();

    jest
      .spyOn(UseClaimAndroidRepairTaskModule, 'useClaimAndroidRepairTask')
      .mockReturnValue({
        mutate: mockClaim,
        isPending: false,
      } as unknown as ReturnType<
        typeof UseClaimAndroidRepairTaskModule.useClaimAndroidRepairTask
      >);

    jest
      .spyOn(UseClaimAndroidRepairTaskModule, 'useUnclaimAndroidRepairTask')
      .mockReturnValue({
        mutate: mockUnclaim,
        isPending: false,
      } as unknown as ReturnType<
        typeof UseClaimAndroidRepairTaskModule.useUnclaimAndroidRepairTask
      >);

    jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: {
          repairQueueItems: MOCK_QUEUE_ITEMS,
          totalSize: 2,
          nextPageToken: '',
        },
        inProgressCount: 1,
        isPending: false,
        isError: false,
        isFetching: false,
        isLoading: false,
        isPlaceholderData: false,
      } as unknown as ReturnType<
        typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
      >);

    renderDashboard('Android');

    const claimButton = screen.getByRole('button', { name: 'Claim' });
    fireEvent.click(claimButton);
    expect(mockClaim).toHaveBeenCalledWith({ taskId: '101', etag: 'etag-101' });

    const avatar = screen.getByText('U');
    fireEvent.click(avatar);
    expect(mockUnclaim).toHaveBeenCalledWith({
      taskId: '102',
      etag: 'etag-102',
    });
  });

  it('keys device and host rows sharing a deviceId separately and links hosts to the MH lab list', () => {
    jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: {
          repairQueueItems: MOCK_SAME_ID_ITEMS,
          totalSize: 2,
          nextPageToken: '',
        },
        inProgressCount: 0,
        isPending: false,
        isError: false,
        isFetching: false,
        isLoading: false,
        isPlaceholderData: false,
      } as unknown as ReturnType<
        typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
      >);

    renderDashboard('Android');

    // Both rows render: no duplicate-key collapse on the shared deviceId.
    expect(MOCK_SAME_ID_ITEMS.map(getAndroidRepairQueueRowId)).toEqual([
      'shared-id-1/device',
      'shared-id-1/host',
    ]);
    expect(screen.getByText('LAB-DEVICE')).toBeInTheDocument();
    expect(screen.getByText('LAB-HOST')).toBeInTheDocument();
    expect(screen.getByText('device')).toBeInTheDocument();
    expect(screen.getByText('host')).toBeInTheDocument();

    const mhLinks = screen
      .getAllByRole('link')
      .map((link) => link.getAttribute('href') ?? '')
      .filter((href) => href.startsWith('https://mobileharness-fe'));
    expect(mhLinks).toEqual([
      getMobileHarnessDeviceListLink('shared-id-1'),
      getMobileHarnessHostListLink('shared-id-1'),
    ]);
    expect(mhLinks[1]).toContain('/lablistview?');
  });

  it('scopes the queue request to the selected workspace', () => {
    const mockUseQueue = jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: {
          repairQueueItems: [],
          totalSize: 0,
          nextPageToken: '',
        },
        inProgressCount: 0,
        isPending: false,
        isError: false,
        isFetching: false,
        isLoading: false,
        isPlaceholderData: false,
      } as unknown as ReturnType<
        typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
      >);

    const { unmount } = renderDashboard('Pixel');

    const allRequests = mockUseQueue.mock.calls.map(([request]) => request);
    expect(allRequests.length).toBeGreaterThan(0);
    for (const request of allRequests) {
      expect(request.workspace).toBe(AndroidWorkspace.ANDROID_WORKSPACE_PIXEL);
      expect(request.filter).toBe('');
    }
    expect(mockUseQueue).not.toHaveBeenCalledWith(
      expect.objectContaining({
        workspace: AndroidWorkspace.ANDROID_WORKSPACE_ANDROID,
      }),
    );

    unmount();
    mockUseQueue.mockClear();

    renderDashboard('Android');

    expect(mockUseQueue).toHaveBeenCalledWith(
      expect.objectContaining({
        workspace: AndroidWorkspace.ANDROID_WORKSPACE_ANDROID,
        filter: '',
      }),
    );
  });

  it('renders backend-pinned claimed tasks at the top while displaying their objective Rank', () => {
    // Backend returns caller-claimed task first (even with lower priority score
    // and objective rank 42), followed by the highest-priority unclaimed task
    // with objective rank 1.
    const pinnedItems: readonly AndroidRepairQueueItem[] = [
      {
        ...MOCK_QUEUE_ITEMS[1],
        rank: 42,
      },
      {
        ...MOCK_QUEUE_ITEMS[0],
        rank: 1,
      },
    ];

    jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: {
          repairQueueItems: pinnedItems,
          totalSize: 50,
          nextPageToken: 'next',
        },
        inProgressCount: 1,
        isPending: false,
        isError: false,
        isFetching: false,
        isLoading: false,
        isPlaceholderData: false,
      } as unknown as ReturnType<
        typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
      >);

    renderDashboard('Android');

    // Header "My tasks" action counts only the caller's claimed task on page 1.
    expect(screen.getByText('My tasks (1):')).toBeInTheDocument();
    // Both rows display their objective queue rank rather than row index + 1,
    // and only the caller's pinned row carries the pinned indicator.
    expect(screen.getByLabelText('Rank 42, pinned to top')).toBeInTheDocument();
    expect(screen.getByText('42')).toBeInTheDocument();
    expect(screen.getByText('1')).toBeInTheDocument();
    expect(
      screen.queryByLabelText('Rank 1, pinned to top'),
    ).not.toBeInTheDocument();
  });

  it('renders "-" placeholders when host Run Target, Lab, or Host Group are empty', () => {
    const hostWithEmptyFields: readonly AndroidRepairQueueItem[] = [
      {
        ...MOCK_QUEUE_ITEMS[0],
        deviceId: 'android-host-1.example.com',
        fcMachineType: AndroidMachineType.ANDROID_MACHINE_TYPE_HOST,
        labName: '',
        hostGroups: [],
        runTarget: '',
        hostGroupHealthPct: 0.72,
        runTargetHealthPct: undefined,
      },
    ];

    jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: {
          repairQueueItems: hostWithEmptyFields,
          totalSize: 1,
          nextPageToken: '',
        },
        inProgressCount: 0,
        isPending: false,
        isError: false,
        isFetching: false,
        isLoading: false,
        isPlaceholderData: false,
      } as unknown as ReturnType<
        typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
      >);

    renderDashboard('Android');

    const row = screen.getByText('android-host-1.example.com').closest('tr');
    expect(row).not.toBeNull();
    const cells = Array.from(row!.querySelectorAll('td')).map((td) =>
      td.textContent?.trim(),
    );
    // Columns: Rank(0), ID(1), Machine Type(2), Lab(3), Host Group(4), Run Target(5), State(6), Assignee(7), Health(8), Score(9)
    expect(cells[2]).toBe('host');
    expect(cells[3]).toBe('-');
    expect(cells[4]).toBe('-');
    expect(cells[5]).toBe('-');
    expect(cells[8]).toBe('72% / -');
  });

  it('scopes priority rules and repair queue by selected physical site', () => {
    jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);
    jest.spyOn(UsePhysicalSitesModule, 'usePhysicalSites').mockReturnValue({
      sites: [
        PhysicalSite.fromPartial({
          id: 'SITE-ALPHA',
          name: 'Alpha Lab',
          platformFilters: [
            PlatformDeviceFilter.fromPartial({
              platform: Platform.ANDROID,
              filter: 'lab_name = "custom-lab"',
            }),
          ],
        }),
        PhysicalSite.fromPartial({
          id: 'SITE-BETA',
          name: 'Beta Lab',
          platformFilters: [
            PlatformDeviceFilter.fromPartial({
              platform: Platform.ANDROID,
              filter: 'lab_name = "beta-lab"',
            }),
          ],
        }),
      ],
      isLoading: false,
      isError: false,
      error: null,
    } as unknown as ReturnType<typeof UsePhysicalSitesModule.usePhysicalSites>);

    const mockUseRules = jest.spyOn(
      UseAndroidPriorityRulesModule,
      'useAndroidPriorityRules',
    );
    const mockUseQueue = jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: {
          repairQueueItems: MOCK_QUEUE_ITEMS,
          totalSize: 2,
          nextPageToken: '',
        },
        inProgressCount: 0,
        isPending: false,
        isError: false,
        isFetching: false,
        isLoading: false,
        isPlaceholderData: false,
      } as unknown as ReturnType<
        typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
      >);

    render(
      <QueryClientProvider client={queryClient}>
        <FakeContextProvider
          mountedPath="/p/:platform/repairs"
          routerOptions={{
            initialEntries: ['/p/android/repairs?site=SITE-ALPHA'],
          }}
        >
          <SettingsProvider>
            <ShortcutProvider>
              <AndroidRepairDashboard workspace="Android" />
            </ShortcutProvider>
          </SettingsProvider>
        </FakeContextProvider>
      </QueryClientProvider>,
    );

    expect(mockUseRules).toHaveBeenCalledWith('Android', 'SITE-ALPHA', true);
    expect(mockUseRules).not.toHaveBeenCalledWith('Android', '', true);
    for (const call of mockUseRules.mock.calls) {
      expect(call).toEqual(['Android', 'SITE-ALPHA', true]);
    }
    expect(mockUseQueue).toHaveBeenCalledWith(
      expect.objectContaining({
        workspace: AndroidWorkspace.ANDROID_WORKSPACE_ANDROID,
        siteId: 'SITE-ALPHA',
        filter: '',
      }),
    );

    const siteBtn = screen.getByTestId('android-repair-site-select');
    expect(siteBtn).toHaveTextContent('Site: SITE-ALPHA');
    fireEvent.click(siteBtn);
    expect(
      screen.getByTestId('android-repair-manage-sites-link'),
    ).toHaveAttribute('href', '/ui/fleet/sites');
    mockUseQueue.mockClear();
    fireEvent.click(screen.getByTestId('android-repair-site-option-all'));
    expect(siteBtn).toHaveTextContent('All sites');
    expect(mockUseQueue).toHaveBeenCalledWith(
      expect.objectContaining({
        workspace: AndroidWorkspace.ANDROID_WORKSPACE_ANDROID,
        siteId: '',
        filter: '',
      }),
    );
  });

  it('falls back to All sites when ?site= does not match an Android PhysicalSite', () => {
    jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);
    jest.spyOn(UsePhysicalSitesModule, 'usePhysicalSites').mockReturnValue({
      sites: [
        PhysicalSite.fromPartial({
          id: 'SITE-CROS-ONLY',
          name: 'ChromeOS Only Lab',
          platformFilters: [
            PlatformDeviceFilter.fromPartial({
              platform: Platform.CHROMEOS,
              filter: 'labels.zone = "cros"',
            }),
          ],
        }),
      ],
      isLoading: false,
      isError: false,
      error: null,
    } as unknown as ReturnType<typeof UsePhysicalSitesModule.usePhysicalSites>);
    const mockUseQueue = jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: { repairQueueItems: [], totalSize: 0, nextPageToken: '' },
        inProgressCount: 0,
        isPending: false,
        isError: false,
        isFetching: false,
        isLoading: false,
        isPlaceholderData: false,
      } as unknown as ReturnType<
        typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
      >);

    render(
      <QueryClientProvider client={queryClient}>
        <FakeContextProvider
          mountedPath="/p/:platform/repairs"
          routerOptions={{
            initialEntries: ['/p/android/repairs?site=SITE-CROS-ONLY'],
          }}
        >
          <SettingsProvider>
            <ShortcutProvider>
              <AndroidRepairDashboard workspace="Android" />
            </ShortcutProvider>
          </SettingsProvider>
        </FakeContextProvider>
      </QueryClientProvider>,
    );

    expect(screen.getByTestId('android-repair-site-select')).toHaveTextContent(
      'All sites',
    );
    expect(mockUseQueue).toHaveBeenCalledWith(
      expect.objectContaining({ siteId: '', filter: '' }),
    );
  });

  it('sorts Android repair site options by broken device count', () => {
    const options = resolveAndroidRepairSiteOptions(
      [
        PhysicalSite.fromPartial({
          id: 'SITE-BETA',
          name: 'Beta Lab',
          platformFilters: [
            PlatformDeviceFilter.fromPartial({
              platform: Platform.ANDROID,
              filter: 'lab_name = "beta-lab"',
            }),
          ],
        }),
        PhysicalSite.fromPartial({
          id: 'SITE-ALPHA',
          name: 'Alpha Lab',
          platformFilters: [
            PlatformDeviceFilter.fromPartial({
              platform: Platform.ANDROID,
              filter: 'lab_name = "custom-lab"',
            }),
          ],
        }),
      ],
      { 'SITE-BETA': 2, 'SITE-ALPHA': 42 },
    );
    expect(options.map((o) => o.id)).toEqual(['', 'SITE-ALPHA', 'SITE-BETA']);
    expect(options.map((o) => o.displayName)).toEqual([
      'All sites',
      'Alpha Lab (SITE-ALPHA)',
      'Beta Lab (SITE-BETA)',
    ]);
    expect(options.map((o) => o.label)).toEqual([
      'All sites',
      'Alpha Lab (SITE-ALPHA) · 42 broken',
      'Beta Lab (SITE-BETA) · 2 broken',
    ]);
  });

  it('gates queue and priority rules while PhysicalSites load and renders broken count pills in the site menu', () => {
    jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);
    const mockUseSites = jest
      .spyOn(UsePhysicalSitesModule, 'usePhysicalSites')
      .mockReturnValue({
        sites: [],
        isLoading: true,
        isError: false,
        error: null,
      } as unknown as ReturnType<
        typeof UsePhysicalSitesModule.usePhysicalSites
      >);
    jest
      .spyOn(UsePhysicalSitesModule, 'usePlatformSiteBrokenCounts')
      .mockReturnValue({ 'SITE-ALPHA': 14, 'SITE-BETA': 0 });
    const mockUseRules = jest.spyOn(
      UseAndroidPriorityRulesModule,
      'useAndroidPriorityRules',
    );
    const mockUseQueue = jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: { repairQueueItems: [], totalSize: 0, nextPageToken: '' },
        inProgressCount: 0,
        isPending: false,
        isError: false,
        isFetching: false,
        isLoading: false,
        isPlaceholderData: false,
      } as unknown as ReturnType<
        typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
      >);

    const { unmount } = render(
      <QueryClientProvider client={queryClient}>
        <FakeContextProvider
          mountedPath="/p/:platform/repairs"
          routerOptions={{
            initialEntries: ['/p/android/repairs?site=SITE-ALPHA'],
          }}
        >
          <SettingsProvider>
            <ShortcutProvider>
              <AndroidRepairDashboard workspace="Android" />
            </ShortcutProvider>
          </SettingsProvider>
        </FakeContextProvider>
      </QueryClientProvider>,
    );

    expect(mockUseRules).toHaveBeenCalledWith('Android', 'SITE-ALPHA', false);
    expect(mockUseQueue).toHaveBeenCalledWith(
      expect.objectContaining({ siteId: 'SITE-ALPHA' }),
      { enabled: false },
    );
    unmount();

    mockUseSites.mockReturnValue({
      sites: [
        PhysicalSite.fromPartial({
          id: 'SITE-ALPHA',
          name: 'Alpha Lab',
          platformFilters: [
            PlatformDeviceFilter.fromPartial({
              platform: Platform.ANDROID,
              filter: 'lab_name = "alpha"',
            }),
          ],
        }),
        PhysicalSite.fromPartial({
          id: 'SITE-BETA',
          name: 'Beta Lab',
          platformFilters: [
            PlatformDeviceFilter.fromPartial({
              platform: Platform.ANDROID,
              filter: 'lab_name = "beta"',
            }),
          ],
        }),
      ],
      isLoading: false,
      isError: false,
      error: null,
    } as unknown as ReturnType<typeof UsePhysicalSitesModule.usePhysicalSites>);

    render(
      <QueryClientProvider client={queryClient}>
        <FakeContextProvider
          mountedPath="/p/:platform/repairs"
          routerOptions={{
            initialEntries: ['/p/android/repairs?site=SITE-ALPHA'],
          }}
        >
          <SettingsProvider>
            <ShortcutProvider>
              <AndroidRepairDashboard workspace="Android" />
            </ShortcutProvider>
          </SettingsProvider>
        </FakeContextProvider>
      </QueryClientProvider>,
    );

    fireEvent.click(screen.getByTestId('android-repair-site-select'));
    expect(
      screen.getByTestId('android-repair-site-option-SITE-ALPHA'),
    ).toHaveTextContent('Alpha Lab (SITE-ALPHA)14 broken');
    expect(
      screen.getByTestId('android-repair-site-option-SITE-BETA'),
    ).toHaveTextContent('Beta Lab (SITE-BETA)0 broken');
  });

  const SearchDisplay = () => {
    const { search } = useLocation();
    return <div data-testid="location-search">{search}</div>;
  };

  describe('RepairsPage feature flag routing', () => {
    const mockQueueData = () => {
      jest
        .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
        .mockReturnValue({
          data: {
            repairQueueItems: MOCK_QUEUE_ITEMS,
            totalSize: 2,
            nextPageToken: '',
          },
          inProgressCount: 1,
          isPending: false,
          isError: false,
          isFetching: false,
          isLoading: false,
          isPlaceholderData: false,
        } as unknown as ReturnType<
          typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
        >);
    };

    const renderRepairsPage = (initialUrl = '/p/android/repairs') =>
      render(
        <QueryClientProvider client={queryClient}>
          <FakeContextProvider
            mountedPath="/p/:platform/repairs"
            routerOptions={{
              initialEntries: [initialUrl],
            }}
          >
            <SettingsProvider>
              <ShortcutProvider>
                <AndroidRepairsPageComponent workspace="Android" />
                <SearchDisplay />
              </ShortcutProvider>
            </SettingsProvider>
          </FakeContextProvider>
        </QueryClientProvider>,
      );

    it('renders RepairListPage without switcher when enableAndroidRepairQueue is false', () => {
      jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(false);

      renderRepairsPage('/p/android/repairs?view=queue');

      expect(screen.getByText('Repair metrics')).toBeInTheDocument();
      expect(
        screen.queryByRole('button', { name: /switch to repair/i }),
      ).not.toBeInTheDocument();
    });

    it('defaults to RepairListPage with switcher when enableAndroidRepairQueue is true and view param is missing', () => {
      jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);

      renderRepairsPage('/p/android/repairs');

      expect(screen.getByText('Repair metrics')).toBeInTheDocument();
      expect(
        screen.getByRole('button', { name: 'Switch to repair queue' }),
      ).toBeInTheDocument();
    });

    it('falls back to default RepairListPage when view param is unrecognized', () => {
      jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);

      renderRepairsPage('/p/android/repairs?view=unknown');

      expect(screen.getByText('Repair metrics')).toBeInTheDocument();
      expect(
        screen.getByRole('button', { name: 'Switch to repair queue' }),
      ).toBeInTheDocument();
    });

    it('renders RepairListPage with switcher when enableAndroidRepairQueue is true and view=metrics', () => {
      jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);

      renderRepairsPage('/p/android/repairs?view=metrics');

      expect(screen.getByText('Repair metrics')).toBeInTheDocument();
      expect(
        screen.getByRole('button', { name: 'Switch to repair queue' }),
      ).toBeInTheDocument();
    });

    it('renders AndroidRepairDashboard with switcher when enableAndroidRepairQueue is true and view=queue', () => {
      jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);
      mockQueueData();

      renderRepairsPage('/p/android/repairs?view=queue');

      expect(
        screen.getByText('Android Manual Repair Dashboard'),
      ).toBeInTheDocument();
      const switcherButton = screen.getByRole('button', {
        name: 'Switch to repair metrics',
      });
      const workforceButton = screen.getByRole('button', {
        name: /Workforce Activity/i,
      });
      expect(switcherButton).toBeInTheDocument();
      expect(workforceButton).toHaveTextContent('1 In-Progress');
      expect(
        switcherButton.compareDocumentPosition(workforceButton) &
          Node.DOCUMENT_POSITION_FOLLOWING,
      ).toBeTruthy();
    });

    it('switches between repair metrics and repair queue via navigation with a clean query string', async () => {
      const user = userEvent.setup();
      jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);
      mockQueueData();

      renderRepairsPage(
        '/p/android/repairs?filters=lab_name%3D%22lab1%22&cursor=page2&order_by=priority+asc&c=lab_name',
      );

      expect(screen.getByText('Repair metrics')).toBeInTheDocument();

      await user.click(
        screen.getByRole('button', { name: 'Switch to repair queue' }),
      );

      expect(
        screen.getByText('Android Manual Repair Dashboard'),
      ).toBeInTheDocument();
      expect(screen.getByTestId('location-search')).toHaveTextContent(
        '?view=queue',
      );

      await user.click(
        screen.getByRole('button', { name: 'Switch to repair metrics' }),
      );

      expect(screen.getByText('Repair metrics')).toBeInTheDocument();
      expect(screen.getByTestId('location-search')).toHaveTextContent(
        '?view=metrics',
      );
    });

    it('defaults to RepairListPage when view param is omitted even if ?site= is present', () => {
      jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);

      renderRepairsPage('/p/android/repairs?site=US-SJC-MDPT9');

      expect(screen.getByText('Repair metrics')).toBeInTheDocument();
      expect(
        screen.getByRole('button', { name: 'Switch to repair queue' }),
      ).toBeInTheDocument();
    });

    it('preserves ?site= and strips metrics-only params across view switches', async () => {
      const user = userEvent.setup();
      jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);
      mockQueueData();

      renderRepairsPage(
        '/p/android/repairs?site=US-SJC-MDPT9&view=metrics&filters=lab_name%3D%22lab1%22&cursor=page2',
      );

      expect(screen.getByText('Repair metrics')).toBeInTheDocument();

      await user.click(
        screen.getByRole('button', { name: 'Switch to repair queue' }),
      );

      expect(
        screen.getByText('Android Manual Repair Dashboard'),
      ).toBeInTheDocument();
      expect(screen.getByTestId('location-search')).toHaveTextContent(
        '?site=US-SJC-MDPT9&view=queue',
      );

      await user.click(
        screen.getByRole('button', { name: 'Switch to repair metrics' }),
      );

      expect(screen.getByText('Repair metrics')).toBeInTheDocument();
      expect(screen.getByTestId('location-search')).toHaveTextContent(
        '?site=US-SJC-MDPT9&view=metrics',
      );
    });
  });

  it('hides Workforce Activity button when enableAndroidWorkforceActivity is false', () => {
    jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(false);

    render(
      <QueryClientProvider client={queryClient}>
        <FakeContextProvider
          mountedPath="/ui/fleet/p/:platform/repairs"
          routerOptions={{
            initialEntries: ['/ui/fleet/p/android/repairs'],
          }}
        >
          <SettingsProvider>
            <ShortcutProvider>
              <AndroidRepairDashboard workspace="Android" />
            </ShortcutProvider>
          </SettingsProvider>
        </FakeContextProvider>
      </QueryClientProvider>,
    );

    expect(
      screen.queryByRole('button', { name: /Workforce Activity/i }),
    ).not.toBeInTheDocument();
  });

  it('navigates to the workspace workforce activity page when clicking Workforce Activity', async () => {
    jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);
    jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: {
          repairQueueItems: MOCK_QUEUE_ITEMS,
          totalSize: 2,
          nextPageToken: '',
        },
        inProgressCount: 3,
        isPending: false,
        isError: false,
        isFetching: false,
        isLoading: false,
        isPlaceholderData: false,
      } as unknown as ReturnType<
        typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
      >);

    render(
      <QueryClientProvider client={queryClient}>
        <FakeContextProvider
          mountedPath="/ui/fleet/p/:platform/repairs"
          siblingRoutes={[
            {
              path: '/ui/fleet/p/pixel/repairs/workforce',
              element: (
                <div data-testid="pixel-workforce-dest">Pixel Workforce</div>
              ),
            },
          ]}
          routerOptions={{
            initialEntries: ['/ui/fleet/p/pixel/repairs'],
          }}
        >
          <SettingsProvider>
            <ShortcutProvider>
              <AndroidRepairDashboard workspace="Pixel" />
            </ShortcutProvider>
          </SettingsProvider>
        </FakeContextProvider>
      </QueryClientProvider>,
    );

    const btn = screen.getByRole('button', { name: /Workforce Activity/i });
    expect(btn).toHaveTextContent('3 In-Progress');
    fireEvent.click(btn);

    expect(
      await screen.findByTestId('pixel-workforce-dest'),
    ).toBeInTheDocument();
  });

  it('preserves ?site= when navigating to Workforce Activity', async () => {
    jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);
    jest.spyOn(UsePhysicalSitesModule, 'usePhysicalSites').mockReturnValue({
      sites: [
        PhysicalSite.fromPartial({
          id: 'US-SJC-MDPT9',
          name: 'MDPT9 Lab',
          platformFilters: [
            PlatformDeviceFilter.fromPartial({
              platform: Platform.ANDROID,
              filter: 'lab_name = "custom-lab"',
            }),
          ],
        }),
      ],
      isLoading: false,
      isError: false,
      error: null,
    } as unknown as ReturnType<typeof UsePhysicalSitesModule.usePhysicalSites>);
    jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: {
          repairQueueItems: MOCK_QUEUE_ITEMS,
          totalSize: 2,
          nextPageToken: '',
        },
        inProgressCount: 2,
        isPending: false,
        isError: false,
        isFetching: false,
        isLoading: false,
        isPlaceholderData: false,
      } as unknown as ReturnType<
        typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
      >);

    render(
      <QueryClientProvider client={queryClient}>
        <FakeContextProvider
          mountedPath="/ui/fleet/p/:platform/repairs"
          siblingRoutes={[
            {
              path: '/ui/fleet/p/android/repairs/workforce',
              element: (
                <>
                  <div data-testid="android-workforce-dest">
                    Android Workforce
                  </div>
                  <SearchDisplay />
                </>
              ),
            },
          ]}
          routerOptions={{
            initialEntries: [
              '/ui/fleet/p/android/repairs?site=US-SJC-MDPT9&view=queue',
            ],
          }}
        >
          <SettingsProvider>
            <ShortcutProvider>
              <AndroidRepairDashboard workspace="Android" />
            </ShortcutProvider>
          </SettingsProvider>
        </FakeContextProvider>
      </QueryClientProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', { name: /Workforce Activity/i }),
    );

    expect(
      await screen.findByTestId('android-workforce-dest'),
    ).toBeInTheDocument();
    expect(screen.getByTestId('location-search')).toHaveTextContent(
      '?site=US-SJC-MDPT9',
    );
  });

  it('persists selected site per workspace in localStorage, isolates Android vs Pixel, and clears on All sites', () => {
    jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);
    jest.spyOn(UsePhysicalSitesModule, 'usePhysicalSites').mockReturnValue({
      sites: [
        PhysicalSite.fromPartial({
          id: 'SITE-ALPHA',
          name: 'Alpha Lab',
          platformFilters: [
            PlatformDeviceFilter.fromPartial({
              platform: Platform.ANDROID,
              filter: 'lab_name = "alpha"',
            }),
          ],
        }),
      ],
      isLoading: false,
      isError: false,
      error: null,
    } as unknown as ReturnType<typeof UsePhysicalSitesModule.usePhysicalSites>);
    const mockClaimHook = jest
      .spyOn(UseClaimAndroidRepairTaskModule, 'useClaimAndroidRepairTask')
      .mockReturnValue({
        mutate: jest.fn(),
        isPending: false,
      } as unknown as ReturnType<
        typeof UseClaimAndroidRepairTaskModule.useClaimAndroidRepairTask
      >);
    jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: { repairQueueItems: [], totalSize: 0, nextPageToken: '' },
        inProgressCount: 0,
        isPending: false,
        isError: false,
        isFetching: false,
        isLoading: false,
        isPlaceholderData: false,
      } as unknown as ReturnType<
        typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
      >);

    const first = renderDashboard('Android');
    fireEvent.click(screen.getByTestId('android-repair-site-select'));
    fireEvent.click(
      screen.getByTestId('android-repair-site-option-SITE-ALPHA'),
    );
    expect(
      window.localStorage.getItem('fleet-console:selected-repair-site:android'),
    ).toBe('SITE-ALPHA');
    expect(mockClaimHook).toHaveBeenLastCalledWith(
      expect.objectContaining({ siteId: 'SITE-ALPHA' }),
    );
    first.unmount();

    // Remounting Android without ?site= restores SITE-ALPHA from localStorage.
    const second = renderDashboard('Android');
    expect(screen.getByTestId('android-repair-site-select')).toHaveTextContent(
      'Site: SITE-ALPHA',
    );
    second.unmount();

    // Pixel workspace uses an isolated key and remains on All sites.
    const pixel = renderDashboard('Pixel');
    expect(screen.getByTestId('android-repair-site-select')).toHaveTextContent(
      'All sites',
    );
    pixel.unmount();

    // Selecting All sites in Android clears the stored Android key.
    const third = renderDashboard('Android');
    fireEvent.click(screen.getByTestId('android-repair-site-select'));
    fireEvent.click(screen.getByTestId('android-repair-site-option-all'));
    expect(
      window.localStorage.getItem('fleet-console:selected-repair-site:android'),
    ).toBeNull();
    expect(screen.getByTestId('android-repair-site-select')).toHaveTextContent(
      'All sites',
    );
    third.unmount();
  });

  it('preserves ?site= when usePhysicalSites fails and does not block All sites while loading', () => {
    jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);
    const mockUseSites = jest
      .spyOn(UsePhysicalSitesModule, 'usePhysicalSites')
      .mockReturnValue({
        sites: [],
        isLoading: true,
        isError: false,
        error: null,
      } as unknown as ReturnType<
        typeof UsePhysicalSitesModule.usePhysicalSites
      >);
    const mockUseRules = jest.spyOn(
      UseAndroidPriorityRulesModule,
      'useAndroidPriorityRules',
    );
    const mockUseQueue = jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: { repairQueueItems: [], totalSize: 0, nextPageToken: '' },
        inProgressCount: 0,
        isPending: false,
        isError: false,
        isFetching: false,
        isLoading: false,
        isPlaceholderData: false,
      } as unknown as ReturnType<
        typeof UseAndroidRepairQueueModule.useAndroidRepairQueue
      >);

    // 1. Bare URL + no localStorage while PhysicalSites loads -> no All sites waterfall.
    const bare = renderDashboard('Android');
    expect(mockUseRules).toHaveBeenCalledWith('Android', '', true);
    expect(mockUseQueue).toHaveBeenCalledWith(
      expect.objectContaining({ siteId: '' }),
      { enabled: true },
    );
    bare.unmount();

    // 2. PhysicalSites error -> preserve ?site=SITE-ALPHA instead of resetting to All sites.
    mockUseSites.mockReturnValue({
      sites: [],
      isLoading: false,
      isError: true,
      error: new Error('unavailable'),
    } as unknown as ReturnType<typeof UsePhysicalSitesModule.usePhysicalSites>);

    render(
      <QueryClientProvider client={queryClient}>
        <FakeContextProvider
          mountedPath="/p/:platform/repairs"
          routerOptions={{
            initialEntries: ['/p/android/repairs?site=SITE-ALPHA'],
          }}
        >
          <SettingsProvider>
            <ShortcutProvider>
              <AndroidRepairDashboard workspace="Android" />
            </ShortcutProvider>
          </SettingsProvider>
        </FakeContextProvider>
      </QueryClientProvider>,
    );

    expect(screen.getByTestId('android-repair-site-select')).toHaveTextContent(
      'Site: SITE-ALPHA',
    );
    expect(mockUseRules).toHaveBeenLastCalledWith(
      'Android',
      'SITE-ALPHA',
      true,
    );
    expect(mockUseQueue).toHaveBeenCalledWith(
      expect.objectContaining({ siteId: 'SITE-ALPHA' }),
      { enabled: true },
    );
  });
});
