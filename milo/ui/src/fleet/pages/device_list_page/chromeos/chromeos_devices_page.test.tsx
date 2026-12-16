// Copyright 2025 The LUCI Authors.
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

import { render, screen, fireEvent, act } from '@testing-library/react';

import { ShortcutProvider } from '@/fleet/components/shortcut_provider';
import { SettingsProvider } from '@/fleet/context/providers';
import { FleetConsoleMockAPI } from '@/fleet/testing_tools/mock_api';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { ChromeOSDevicesPage } from './chromeos_devices_page';

const mockTrackEvent = jest.fn();
jest.mock('@/generic_libs/components/google_analytics', () => ({
  ...jest.requireActual('@/generic_libs/components/google_analytics'),
  useGoogleAnalytics: () => ({ trackEvent: mockTrackEvent }),
}));

jest.mock('./use_chromeos_current_tasks', () => ({
  useChromeOSCurrentTasks: () => ({
    tasks: {},
    error: null,
    isError: false,
    isPending: false,
  }),
}));

jest.mock('../common/admin_tasks_alert', () => ({
  AdminTasksAlert: () => <div data-testid="admin-tasks-alert"></div>,
}));

describe('<ChromeOSDevicesPage />', () => {
  beforeAll(() => {
    window.URL.createObjectURL = jest.fn(() => 'mock-url');
    window.URL.revokeObjectURL = jest.fn();
  });

  beforeEach(() => {
    FleetConsoleMockAPI.enableBrowserInterceptor();
    FleetConsoleMockAPI.resetFixtures();
    FleetConsoleMockAPI.setFixture('ListDevices', {
      devices: [
        {
          id: 'chromeos-device-01',
          dutId: 'dut-1',
        },
        {
          id: 'chromeos-device-02',
          dutId: 'dut-2',
        },
      ],
      nextPageToken: '',
    });
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('should render', async () => {
    render(
      <FakeContextProvider
        mountedPath="/test/:platform"
        routerOptions={{
          initialEntries: ['/test/chromeos'],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <ChromeOSDevicesPage />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(screen.getByText('Device Health Metrics')).toBeVisible();
  });

  it('should allow clicking action buttons when rows are selected', async () => {
    render(
      <FakeContextProvider
        mountedPath="/test/:platform"
        routerOptions={{
          initialEntries: ['/test/chromeos'],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <ChromeOSDevicesPage />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    // Wait for first device row checkbox to load and appear
    const rowCheckbox = await screen.findByTestId(
      'select-checkbox-chromeos-device-01',
    );
    fireEvent.click(rowCheckbox);

    // Check that "Run autorepair" button is visible
    const autorepairButton = await screen.findByText(/run autorepair/i);
    expect(autorepairButton).toBeVisible();

    // Click it
    fireEvent.click(autorepairButton);
  });

  it('should allow customizing columns', async () => {
    render(
      <FakeContextProvider
        mountedPath="/test/:platform"
        routerOptions={{
          initialEntries: ['/test/chromeos'],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <ChromeOSDevicesPage />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    // Find and click "Columns" button
    const columnsButton = await screen.findByText('Columns');
    expect(columnsButton).toBeVisible();
    fireEvent.click(columnsButton);

    // Wait for the dropdown to appear
    const searchInput = screen.getByPlaceholderText(/search/i);
    expect(searchInput).toBeVisible();
  });

  it('should call ExportDevicesToCSV with correct filters', async () => {
    FleetConsoleMockAPI.setFixture('GetDeviceDimensions', {
      baseDimensions: {},
      labels: {
        'label-pool': { values: ['cellular'] },
        ufs_zone: { values: ['ZONE_CHROMEOS7'] },
      },
    });

    FleetConsoleMockAPI.setFixture('ExportDevicesToCSV', {
      csvData: 'id,dut_id\n1,dut-1\n',
    });

    render(
      <FakeContextProvider
        mountedPath="/test/:platform"
        routerOptions={{
          initialEntries: [
            '/test/chromeos?filters=' +
              encodeURIComponent(
                '(labels."label-pool" = "cellular") AND (labels."ufs_zone" = "ZONE_CHROMEOS7")',
              ),
          ],
        }}
      >
        <SettingsProvider>
          <ShortcutProvider>
            <ChromeOSDevicesPage />
          </ShortcutProvider>
        </SettingsProvider>
      </FakeContextProvider>,
    );

    // Wait for filter chips to parse and load from GetDeviceDimensions query
    await screen.findAllByTestId('filter-chip');

    // Find and click the Export button
    const exportButton = screen.getByText('Export');
    fireEvent.click(exportButton);

    // Find and click "All matching rows (CSV)" menu item
    const exportAllItem = await screen.findByText('All matching rows (CSV)');
    await act(async () => {
      fireEvent.click(exportAllItem);
    });

    const calls = FleetConsoleMockAPI.getCalls('ExportDevicesToCSV');
    expect(calls.length).toBeGreaterThan(0);
    expect(
      (calls[calls.length - 1].payload as { filter?: string }).filter,
    ).toBe(
      '(labels."label-pool" = "cellular") AND (labels."ufs_zone" = "ZONE_CHROMEOS7")',
    );
  });
});
