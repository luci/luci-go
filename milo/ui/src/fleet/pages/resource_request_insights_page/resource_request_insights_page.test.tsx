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

import { act, render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { ShortcutProvider } from '@/fleet/components/shortcut_provider';
import { SettingsProvider } from '@/fleet/context/providers';
import { FleetConsoleMockAPI } from '@/fleet/testing_tools/mock_api';
import { RRI_VERSION_TEST_URLS } from '@/fleet/testing_tools/version_test_urls';
import {
  CountResourceRequestsResponse,
  GetResourceRequestsMultiselectFilterValuesResponse,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { Component as RriPageComponent } from './resource_request_insights_page';

const MOCK_FILTER_VALUES =
  GetResourceRequestsMultiselectFilterValuesResponse.fromPartial({
    rrIds: ['RR-001', 'RR-0012'],
    resourceDetails: [
      'FF Creation Testing - [Resource Request Demo][Annual]: ' +
        'Pixel Tablet (2023) x 549 units for xTS Quality Improvement - Devices for automated testing',
      'FF Creation Testing 2 - [Resource Request Demo][Annual]: ' +
        'Pixel Tablet (2023) x 451 units for xTS Quality Improvement - Devices for automated testing',
    ],
    customer: ['ANPLAT', 'BROTHER'],
    resourceGroups: ['ANDROID_TABLET', 'CHROME_DESKTOP'],
  });

describe('<ResourceRequestListPage />', () => {
  beforeEach(() => {
    FleetConsoleMockAPI.enableBrowserInterceptor();
    FleetConsoleMockAPI.resetFixtures();

    FleetConsoleMockAPI.setFixture(
      'GetResourceRequestsMultiselectFilterValues',
      MOCK_FILTER_VALUES,
    );
    FleetConsoleMockAPI.setFixture('CountResourceRequests', { count: 10 });
    FleetConsoleMockAPI.setFixture('ListResourceRequests', {
      resourceRequests: [],
    });
  });

  it('renders loading by default', async () => {
    FleetConsoleMockAPI.setFixture(
      'GetResourceRequestsMultiselectFilterValues',
      new Promise(() => {}) as unknown,
    );

    render(
      <FakeContextProvider>
        <ShortcutProvider>
          <SettingsProvider>
            <RriPageComponent />
          </SettingsProvider>
        </ShortcutProvider>
      </FakeContextProvider>,
    );

    expect(screen.getAllByRole('progressbar').length).toBeGreaterThan(0);
  });

  const testCases = [
    {
      name: 'should redirect from legacy URL to v2 and show chips',
      inputUrl: RRI_VERSION_TEST_URLS.v1,
      expectedChips: [
        '1 | Fulfillment Status IN Not Started',
        '2 | Customer IN ANPLAT, BROTHER',
        '2 | RR ID IN RR-001, RR-0012',
        '2 | Resource Details IN FF Creation Testing - [Resource Request Demo][Annual]: ' +
          'Pixel Tablet (2023) x 549 units for xTS Quality Improvement - Devices for automated testing, ' +
          'FF Creation Testing 2 - [Resource Request Demo][Annual]: ' +
          'Pixel Tablet (2023) x 451 units for xTS Quality Improvement - Devices for automated testing',
        '2 | Resource Groups IN ANDROID_TABLET, CHROME_DESKTOP',
        '1 | Build Est. Date to 1/1/2026',
        '1 | Material Sourcing Est. Date from 1/1/2026',
        '1 | Target Date from 1/1/2025 to 1/1/2026',
      ],
    },
  ];

  testCases.forEach((tc) => {
    it(`${tc.name}`, async () => {
      const queryString = tc.inputUrl.split('?')[1];

      render(
        <FakeContextProvider
          mountedPath="/ui/fleet/requests"
          routerOptions={{
            initialEntries: [`/ui/fleet/requests?${queryString}`],
          }}
        >
          <ShortcutProvider>
            <SettingsProvider>
              <RriPageComponent />
            </SettingsProvider>
          </ShortcutProvider>
        </FakeContextProvider>,
      );

      // Wait for chips to appear and match
      await waitFor(() => {
        const chips = screen.queryAllByTestId('filter-chip');
        const chipTexts = Array.from(chips).map((el) => el.textContent || '');
        expect(chipTexts.sort()).toEqual(tc.expectedChips.sort());
      });
    });
  });

  describe('Request status summary counters', () => {
    const MOCK_COUNTS = CountResourceRequestsResponse.fromPartial({
      total: 100,
      inProgress: 15,
      completed: 40,
      materialSourcing: 5,
      build: 12,
      qa: 3,
      config: 8,
    });

    const getRecordedFilters = (method: string): (string | undefined)[] =>
      FleetConsoleMockAPI.getCalls(method).map(({ payload }) =>
        typeof payload === 'object' &&
        payload !== null &&
        'filter' in payload &&
        typeof payload.filter === 'string'
          ? payload.filter
          : undefined,
      );

    const getUnexpectedAlerts = () =>
      screen
        .queryAllByRole('alert')
        .filter(
          (el) => !el.textContent?.includes('Try pressing ? for shortcuts'),
        );

    const renderPage = (initialEntry = '/ui/fleet/requests?v=2') =>
      render(
        <FakeContextProvider
          mountedPath="/ui/fleet/requests"
          routerOptions={{ initialEntries: [initialEntry] }}
        >
          <ShortcutProvider>
            <SettingsProvider>
              <RriPageComponent />
            </SettingsProvider>
          </ShortcutProvider>
        </FakeContextProvider>,
      );

    beforeEach(() => {
      FleetConsoleMockAPI.setFixture('CountResourceRequests', MOCK_COUNTS);
    });

    afterEach(() => {
      jest.restoreAllMocks();
    });

    it.each([
      {
        label: 'In Progress',
        chip: '1 | Fulfillment Status IN In Progress',
        filter: '(fulfillment_status = "IN_PROGRESS")',
      },
      {
        label: 'Completed',
        chip: '1 | Fulfillment Status IN Complete',
        filter: '(fulfillment_status = "COMPLETE")',
      },
      {
        label: 'Material Sourcing',
        chip: '1 | Material Sourcing Status IN In Progress',
        filter: '(material_sourcing_status = "IN_PROGRESS")',
      },
      {
        label: 'Build',
        chip: '1 | Build Status IN In Progress',
        filter: '(build_status = "IN_PROGRESS")',
      },
      {
        label: 'QA',
        chip: '1 | QA Status IN In Progress',
        filter: '(qa_status = "IN_PROGRESS")',
      },
      {
        label: 'Config',
        chip: '1 | Config Status IN In Progress',
        filter: '(config_status = "IN_PROGRESS")',
      },
    ])(
      'applies $filter when clicking the $label counter',
      async ({ label, chip, filter }) => {
        const user = userEvent.setup();
        renderPage();

        await waitFor(() => {
          expect(
            screen.getByPlaceholderText(/Add a filter/i),
          ).not.toBeDisabled();
        });
        await waitFor(() => {
          expect(
            screen.getAllByRole('button', { name: new RegExp(`^${label}\\b`) }),
          ).toHaveLength(1);
        });

        FleetConsoleMockAPI.clearCalls();
        await user.click(
          screen.getByRole('button', { name: new RegExp(`^${label}\\b`) }),
        );

        expect(await screen.findByText(chip)).toBeInTheDocument();
        await waitFor(() => {
          expect(getRecordedFilters('ListResourceRequests')).toContain(filter);
          expect(getRecordedFilters('CountResourceRequests')).toContain(filter);
        });
        expect(getUnexpectedAlerts()).toEqual([]);
      },
    );

    it('composes stage status filters with existing filters and resets exclusion', async () => {
      const user = userEvent.setup();
      renderPage(
        `/ui/fleet/requests?v=2&filters=${encodeURIComponent(
          'material_sourcing_status != "COMPLETE"',
        )}`,
      );

      expect(
        await screen.findByText('1 | Material Sourcing Status NOT IN Complete'),
      ).toBeInTheDocument();

      await user.click(
        screen.getByRole('button', { name: /^Material Sourcing\b/ }),
      );
      expect(
        await screen.findByText('1 | Material Sourcing Status IN In Progress'),
      ).toBeInTheDocument();

      await user.click(screen.getByRole('button', { name: /^Build\b/ }));
      expect(
        await screen.findByText('1 | Build Status IN In Progress'),
      ).toBeInTheDocument();

      await waitFor(() => {
        expect(getRecordedFilters('ListResourceRequests')).toContain(
          '(material_sourcing_status = "IN_PROGRESS") AND (build_status = "IN_PROGRESS")',
        );
      });
    });

    it('activates stage status counters via Enter and Space keys', async () => {
      const user = userEvent.setup();
      renderPage();

      await waitFor(() => {
        expect(screen.getByPlaceholderText(/Add a filter/i)).not.toBeDisabled();
      });

      const msButton = await screen.findByRole('button', {
        name: /^Material Sourcing\b/,
      });
      act(() => {
        msButton.focus();
      });
      await user.keyboard('{Enter}');
      expect(
        await screen.findByText('1 | Material Sourcing Status IN In Progress'),
      ).toBeInTheDocument();

      const qaButton = screen.getByRole('button', { name: /^QA\b/ });
      act(() => {
        qaButton.focus();
      });
      await user.keyboard(' ');
      expect(
        await screen.findByText('1 | QA Status IN In Progress'),
      ).toBeInTheDocument();
    });

    it('loads a stage status filter from URL without warnings even when multiselect values are empty', async () => {
      renderPage(
        `/ui/fleet/requests?v=2&filters=${encodeURIComponent(
          '(qa_status = "IN_PROGRESS")',
        )}`,
      );

      expect(
        await screen.findByText('1 | QA Status IN In Progress'),
      ).toBeInTheDocument();
      expect(getUnexpectedAlerts()).toEqual([]);
    });
  });
});
