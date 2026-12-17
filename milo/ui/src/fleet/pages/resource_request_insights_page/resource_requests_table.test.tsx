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

import { useQuery } from '@tanstack/react-query';
import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { ShortcutProvider } from '@/fleet/components/shortcut_provider';
import { SettingsProvider } from '@/fleet/context/providers';
import { mockVirtualizedListDomProperties } from '@/fleet/testing_tools/dom_mocks';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { ResourceRequestTable } from './resource_requests_table';
import { useRriColumns } from './use_rri_columns';
import { useRriFilters } from './use_rri_filters';

// Mock dependencies
jest.mock('@/fleet/hooks/prpc_clients', () => ({
  useFleetConsoleClient: jest.fn(() => ({
    ListResourceRequests: {
      query: jest.fn(() => ({ queryKey: ['list'], queryFn: jest.fn() })),
    },
    GetResourceRequestsMultiselectFilterValues: {
      query: jest.fn(() => ({ queryKey: ['filters'], queryFn: jest.fn() })),
    },
    CountResourceRequests: {
      query: jest.fn(() => ({ queryKey: ['count'], queryFn: jest.fn() })),
    },
  })),
}));

jest.mock('@tanstack/react-query', () => {
  const original = jest.requireActual('@tanstack/react-query');
  return {
    ...original,
    useQuery: jest.fn(),
  };
});

const TestWrapper = () => {
  const { filterValues, isLoading } = useRriFilters();
  const { mrtColumnManager } = useRriColumns(filterValues, isLoading, false);
  return <ResourceRequestTable mrtColumnManager={mrtColumnManager} />;
};

describe('<ResourceRequestTable />', () => {
  const mockResourceRequests = [
    {
      resourceDetails: 'Laptop 1',
      rrId: 'rr-123',
      resource_request_bug_id: '12345',
      resourceGroups: ['group1'],
      resourceRequestTargetDeliveryDate: { year: 2023, month: 1, day: 1 },
      resourceRequestActualDeliveryDate: { year: 2023, month: 1, day: 5 },
      fulfillmentStatus: 1, // FULFILLED or similar
      resourceRequestStatus: 1,
      resourceRequestBugStatus: 'Fixed',
      procurementActualDeliveryDate: undefined,
      procurementTargetDeliveryDate: undefined,
      buildActualDeliveryDate: undefined,
      buildTargetDeliveryDate: undefined,
      qaActualDeliveryDate: undefined,
      qaTargetDeliveryDate: undefined,
      configActualDeliveryDate: undefined,
      configTargetDeliveryDate: undefined,
      customer: 'Customer A',
      resourceName: 'Pixel 7',
      acceptedQuantity: 10,
      criticality: 'High',
      requestApproval: 'Approved',
      resourcePm: 'PM A',
      fulfillmentChannel: 'Channel A',
      executionStatus: 'Done',
    },
    {
      resourceDetails: 'Laptop 2',
      rrId: 'rr-456',
      resource_request_bug_id: '67890',
      resourceGroups: [],
      resourceRequestTargetDeliveryDate: { year: 2023, month: 2, day: 1 },
      resourceRequestActualDeliveryDate: { year: 2023, month: 2, day: 5 },
      fulfillmentStatus: 1,
      resourceRequestStatus: 1,
      resourceRequestBugStatus: 'Fixed',
      procurementActualDeliveryDate: undefined,
      procurementTargetDeliveryDate: undefined,
      buildActualDeliveryDate: undefined,
      buildTargetDeliveryDate: undefined,
      qaActualDeliveryDate: undefined,
      qaTargetDeliveryDate: undefined,
      configActualDeliveryDate: undefined,
      configTargetDeliveryDate: undefined,
      customer: 'Customer B',
      resourceName: 'Pixel 8',
      acceptedQuantity: 5,
      criticality: 'Low',
      requestApproval: 'Pending',
      resourcePm: 'PM B',
      fulfillmentChannel: 'Channel B',
      executionStatus: 'In Progress',
    },
  ];

  const mockFiltersResponse = {
    rrIds: [],
    resourceDetails: [],
    customer: [],
    resourceName: [],
    criticality: [],
    requestApproval: [],
    resourcePm: [],
    fulfillmentChannel: [],
    executionStatus: [],
    resourceRequestBugStatus: [],
    resourceGroups: [],
  };

  let cleanupDomMocks: (() => void) | undefined;

  beforeEach(() => {
    cleanupDomMocks = mockVirtualizedListDomProperties();
    (useQuery as jest.Mock).mockImplementation((options) => {
      if (options?.queryKey?.[0] === 'filters') {
        return {
          data: mockFiltersResponse,
          isPending: false,
          isError: false,
        };
      }
      if (options?.queryKey?.[0] === 'count') {
        return {
          data: { total: 42 },
          isPending: false,
          isError: false,
        };
      }
      if (options?.queryKey?.[0] === 'list') {
        return {
          data: {
            resourceRequests: mockResourceRequests,
            nextPageToken: 'next-token',
          },
          isPending: false,
          isError: false,
        };
      }
      return { data: undefined, isPending: true };
    });
  });

  afterEach(() => {
    cleanupDomMocks?.();
    cleanupDomMocks = undefined;
    jest.clearAllMocks();
    localStorage.clear();
  });

  it('renders data rows', async () => {
    render(
      <FakeContextProvider>
        <ShortcutProvider>
          <SettingsProvider>
            <TestWrapper />
          </SettingsProvider>
        </ShortcutProvider>
      </FakeContextProvider>,
    );

    expect(screen.getByText('Laptop 1')).toBeVisible();
    expect(screen.getByText('Laptop 2')).toBeVisible();
    expect(screen.queryAllByRole('progressbar')).toHaveLength(0);

    // Verify smarter pagination indicator
    expect(screen.getByText('1-25 of 42')).toBeVisible();
  });

  it('renders loading state', async () => {
    (useQuery as jest.Mock).mockReturnValue({
      data: undefined,
      isPending: true,
      isError: false,
    });

    render(
      <FakeContextProvider>
        <ShortcutProvider>
          <SettingsProvider>
            <TestWrapper />
          </SettingsProvider>
        </ShortcutProvider>
      </FakeContextProvider>,
    );

    expect(screen.getAllByRole('progressbar').length).toBeGreaterThan(0);
  });

  it('renders Columns toolbar button before table controls and toggles columns', async () => {
    const user = userEvent.setup();

    render(
      <FakeContextProvider>
        <ShortcutProvider>
          <SettingsProvider>
            <TestWrapper />
          </SettingsProvider>
        </ShortcutProvider>
      </FakeContextProvider>,
    );

    const columnsButton = screen.getByRole('button', { name: 'Columns' });
    const densityButton = screen.getByRole('button', {
      name: 'Toggle density',
    });
    const fullScreenButton = screen.getByRole('button', {
      name: 'Toggle full screen',
    });

    expect(columnsButton).toBeVisible();
    expect(
      screen.queryByRole('button', { name: /copy/i }),
    ).not.toBeInTheDocument();
    expect(
      columnsButton.compareDocumentPosition(densityButton) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      densityButton.compareDocumentPosition(fullScreenButton) &
        Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      screen.getByRole('columnheader', { name: /customer/i }),
    ).toBeVisible();

    await user.click(columnsButton);
    expect(await screen.findByPlaceholderText(/search/i)).toBeVisible();

    const customerCheckbox = await screen.findByRole('checkbox', {
      name: 'Customer',
    });
    expect(customerCheckbox).toBeChecked();

    await user.click(customerCheckbox);
    expect(
      screen.queryByRole('columnheader', { name: /customer/i }),
    ).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Reset defaults' }));
    expect(
      screen.getByRole('columnheader', { name: /customer/i }),
    ).toBeVisible();
  });
});
