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
import * as UseAndroidRepairQueueModule from '@/fleet/pages/android/repair_queue/use_android_repair_queue';
import { getAndroidRepairQueueRowId } from '@/fleet/pages/android/repair_queue/use_android_repair_queue_columns';
import * as UseClaimAndroidRepairTaskModule from '@/fleet/pages/android/repair_queue/use_claim_android_repair_task';
import { Component as AndroidRepairsPageComponent } from '@/fleet/pages/android/repairs/repairs_page';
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
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { AndroidRepairDashboard } from './android_repair_dashboard';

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

  describe('RepairsPage feature flag routing', () => {
    const SearchDisplay = () => {
      const { search } = useLocation();
      return <div data-testid="location-search">{search}</div>;
    };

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
});
