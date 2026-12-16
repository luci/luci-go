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
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useLocation } from 'react-router';

import * as FeatureFlagsModule from '@/common/feature_flags';
import { ShortcutProvider } from '@/fleet/components/shortcut_provider';
import { SettingsProvider } from '@/fleet/context/providers';
import * as PrpcClientsModule from '@/fleet/hooks/prpc_clients';
import * as UseAndroidRepairQueueModule from '@/fleet/pages/android/repair_queue/use_android_repair_queue';
import { createMockUseFleetConsoleClient } from '@/fleet/testing_tools/mocks/fleet_console_client';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { Component as AndroidRepairsPageComponent } from './repairs_page';

const mockTrackEvent = jest.fn();
jest.mock('@/generic_libs/components/google_analytics', () => ({
  ...jest.requireActual('@/generic_libs/components/google_analytics'),
  useGoogleAnalytics: () => ({ trackEvent: mockTrackEvent }),
  TrackLeafRoutePageView: ({ children }: { children: React.ReactNode }) =>
    children,
}));

const SearchDisplay = () => {
  const { search } = useLocation();
  return <div data-testid="location-search">{search}</div>;
};

describe('RepairsPage feature flag routing', () => {
  let queryClient: QueryClient;

  const mockQueueData = () => {
    jest
      .spyOn(UseAndroidRepairQueueModule, 'useAndroidRepairQueue')
      .mockReturnValue({
        data: {
          repairQueueItems: [],
          totalSize: 0,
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

  beforeEach(() => {
    mockTrackEvent.mockClear();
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

  it('renders RepairListPage without switcher when enableAndroidRepairQueue is false', () => {
    jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(false);

    renderRepairsPage('/p/android/repairs?view=queue');

    expect(screen.getByText('Repair metrics')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /switch to repair/i }),
    ).not.toBeInTheDocument();
  });

  it('preserves ?site= and strips metrics-only params across view switches', async () => {
    const user = userEvent.setup();
    jest.spyOn(FeatureFlagsModule, 'useFeatureFlag').mockReturnValue(true);
    mockQueueData();

    renderRepairsPage(
      '/p/android/repairs?site=US-SJC-MDPT9&filters=lab_name%3D%22lab1%22&cursor=page2&order_by=priority+asc&c=lab_name',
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
});
