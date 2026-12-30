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

import { render, screen } from '@testing-library/react';

import { getFeatureFlagLocalStorageKey } from '@/common/feature_flags';
import { ShortcutProvider } from '@/fleet/components/shortcut_provider';
import { SettingsProvider } from '@/fleet/context/providers';
import { enablePhysicalSites } from '@/fleet/features';
import { useChromeOSFields } from '@/fleet/pages/device_list_page/chromeos/use_chromeos_available_columns';
import { prettyDateTime } from '@/fleet/utils/dates';
import {
  PeripheralState,
  RepairHistoryItem,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { RepairHistoryView } from './repair_history_view';
import * as useRepairHistoryModule from './use_repair_history';

jest.mock('./use_repair_history');
jest.mock(
  '@/fleet/pages/device_list_page/chromeos/use_chromeos_available_columns',
  () => ({
    useChromeOSFields: jest.fn(),
  }),
);

const mockUseRepairHistory =
  useRepairHistoryModule.useRepairHistory as jest.Mock;
const mockUseChromeOSFields = useChromeOSFields as jest.Mock;

function makeHistoryItem(
  overrides: Partial<RepairHistoryItem> = {},
): RepairHistoryItem {
  return RepairHistoryItem.fromPartial({
    id: '42',
    dutId: 'dut-1',
    deviceId: 'chromeos15-row2-rack8-host5',
    board: 'grunt',
    model: 'barla',
    pools: ['wificell'],
    dutState: 'needs_manual_repair',
    servoState: PeripheralState.PERIPHERAL_STATE_BROKEN,
    wifiState: PeripheralState.PERIPHERAL_STATE_OK,
    bluetoothState: PeripheralState.PERIPHERAL_STATE_OK,
    chameleonState: PeripheralState.PERIPHERAL_STATE_NOT_APPLICABLE,
    audioboxJackpluggerState: PeripheralState.PERIPHERAL_STATE_NOT_APPLICABLE,
    historicalPriorityScore: '85',
    claimedBy: 'tech@google.com',
    createdAt: '2026-12-20T10:00:00Z',
    claimedAt: '2026-12-20T11:00:00Z',
    closedAt: '2026-12-20T12:30:00Z',
    poolHealthPct: 0.68,
    modelHealthPct: 0.79,
    ...overrides,
  });
}

describe('RepairHistoryView', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockUseChromeOSFields.mockReturnValue({
      availableFields: [],
      getValues: () => [],
      isLoading: false,
    });
  });

  it('renders closed repair history rows with Repair Queue columns', () => {
    mockUseRepairHistory.mockReturnValue({
      data: {
        items: [makeHistoryItem()],
        totalSize: 1,
        nextPageToken: '',
      },
      isPending: false,
      isPlaceholderData: false,
      isFetching: false,
      isError: false,
      error: null,
    });

    render(
      <FakeContextProvider>
        <SettingsProvider>
          <ShortcutProvider>
            <RepairHistoryView />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(screen.getByText('ChromeOS Repair History')).toBeInTheDocument();
    expect(screen.getByText('chromeos15-row2-rack8-host5')).toBeInTheDocument();
    expect(screen.getByText('wificell')).toBeInTheDocument();
    expect(screen.getByText('barla')).toBeInTheDocument();
    expect(
      screen.getByLabelText('Assigned to tech@google.com'),
    ).toBeInTheDocument();
    expect(screen.getByText('68% / 79%')).toBeInTheDocument();
    expect(screen.getByText('+85 pts')).toBeInTheDocument();
    expect(
      screen.getByText(prettyDateTime('2026-12-20T12:30:00Z')),
    ).toBeInTheDocument();
  });

  it('renders empty state when there are no closed repairs', () => {
    mockUseRepairHistory.mockReturnValue({
      data: {
        items: [],
        totalSize: 0,
        nextPageToken: '',
      },
      isPending: false,
      isPlaceholderData: false,
      isFetching: false,
      isError: false,
      error: null,
    });

    render(
      <FakeContextProvider>
        <SettingsProvider>
          <ShortcutProvider>
            <RepairHistoryView />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(
      screen.getByText('No closed repair tasks found.'),
    ).toBeInTheDocument();
  });

  it('renders dash for missing deviceId and missing closedAt timestamp', () => {
    mockUseRepairHistory.mockReturnValue({
      data: {
        items: [
          makeHistoryItem({
            deviceId: '',
            dutId: 'asset-only-id',
            closedAt: undefined,
          }),
        ],
        totalSize: 1,
        nextPageToken: '',
      },
      isPending: false,
      isPlaceholderData: false,
      isFetching: false,
      isError: false,
      error: null,
    });

    render(
      <FakeContextProvider>
        <SettingsProvider>
          <ShortcutProvider>
            <RepairHistoryView />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(screen.queryByText('asset-only-id')).not.toBeInTheDocument();
    expect(screen.queryByText('0s')).not.toBeInTheDocument();
  });

  it('passes URL filters as AIP-160 filter to ListRepairHistory', () => {
    mockUseRepairHistory.mockReturnValue({
      data: {
        items: [makeHistoryItem()],
        totalSize: 1,
        nextPageToken: '',
      },
      isPending: false,
      isPlaceholderData: false,
      isFetching: false,
      isError: false,
      error: null,
    });

    render(
      <FakeContextProvider
        routerOptions={{
          initialEntries: ['/?filters=model+%3D+%22barla%22'],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <RepairHistoryView />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(mockUseRepairHistory).toHaveBeenCalledWith(
      expect.objectContaining({
        filter: '(model = "barla")',
      }),
      { enabled: true },
    );
  });

  afterEach(() => {
    window.localStorage.removeItem(
      getFeatureFlagLocalStorageKey(enablePhysicalSites),
    );
  });

  it('parses claimed_by, closed_at, and site params from URL into ListRepairHistory request', () => {
    window.localStorage.setItem(
      getFeatureFlagLocalStorageKey(enablePhysicalSites),
      'off',
    );
    mockUseRepairHistory.mockReturnValue({
      data: {
        items: [makeHistoryItem()],
        totalSize: 1,
        nextPageToken: '',
      },
      isPending: false,
      isPlaceholderData: false,
      isFetching: false,
      isError: false,
      error: null,
    });

    render(
      <FakeContextProvider
        routerOptions={{
          initialEntries: [
            {
              pathname: '/',
              search:
                '?lab=IAD65&filters=claimed_by+%3D+%22tech%40google.com%22+AND+closed_at+%3E%3D+%222026-12-20T00%3A00%3A00.000Z%22',
              state: { returnTo: '/ui/fleet/p/chromeos/repairs/workforce' },
            },
          ],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <RepairHistoryView />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(mockUseRepairHistory).toHaveBeenCalledWith(
      expect.objectContaining({
        siteId: 'IAD65',
        filter:
          '(claimed_by = "tech@google.com") AND closed_at >= "2026-12-20T00:00:00.000Z"',
      }),
      { enabled: true },
    );
    expect(
      screen.getByRole('button', { name: 'Workforce Activity' }),
    ).toBeInTheDocument();
  });
});
