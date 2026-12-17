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

import '@testing-library/jest-dom';

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, screen, fireEvent, waitFor } from '@testing-library/react';
import { useState } from 'react';
import { MemoryRouter } from 'react-router';

jest.mock('react-router', () => ({
  ...jest.requireActual('react-router'),
  useParams: jest.fn(),
}));

jest.mock('@mui/material', () => ({
  ...jest.requireActual('@mui/material'),
  Collapse: ({ children }: { children: React.ReactNode }) => (
    <div>{children}</div>
  ),
}));

const mockShowSuccessToast = jest.fn();
const mockShowWarningToast = jest.fn();

jest.mock('@/crystal_ball/hooks', () => ({
  ...jest.requireActual('@/crystal_ball/hooks'),
  useEditorUiState: ({ initialValue = false }: UseEditorUiStateOptions) => {
    const [val, setVal] = useState(initialValue);
    return [val, setVal];
  },
  useToast: () => ({
    showSuccessToast: mockShowSuccessToast,
    showWarningToast: mockShowWarningToast,
    showErrorToast: jest.fn(),
  }),
}));

const mockedUseParams = jest.mocked(jest.requireMock('react-router').useParams);

import { Column, COMMON_MESSAGES } from '@/crystal_ball/constants';
import { FiltersClipboardProvider } from '@/crystal_ball/context';
import {
  EditorUiKeyPrefix,
  UseEditorUiStateOptions,
} from '@/crystal_ball/hooks';
import * as filterApiHooks from '@/crystal_ball/hooks/use_measurement_filter_api';
import { DataTestId } from '@/crystal_ball/tests';
import {
  MeasurementFilterColumn_ColumnDataType,
  PerfFilter,
  PerfFilterDefault_FilterOperator,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

import { FilterEditor } from './filter_editor';

jest.mock('@/crystal_ball/hooks/use_measurement_filter_api');
const mockedSuggestValues = jest.mocked(
  filterApiHooks.useSuggestMeasurementFilterValues,
);

const mockUUID = 'a-b-c-d-e';
const queryClient = new QueryClient({
  defaultOptions: {
    queries: { retry: false },
  },
});

function wrapWithProviders(ui: React.ReactElement) {
  return render(
    <MemoryRouter initialEntries={['/dashboard/test-dashboard']}>
      <QueryClientProvider client={queryClient}>
        <FiltersClipboardProvider>{ui}</FiltersClipboardProvider>
      </QueryClientProvider>
    </MemoryRouter>,
  );
}
beforeAll(() => {
  jest.spyOn(self.crypto, 'randomUUID').mockReturnValue(mockUUID);
});

afterAll(() => {
  jest.restoreAllMocks();
});

const defaultProps = {
  filters: [] as PerfFilter[],
  onUpdateFilters: jest.fn(),
  dataSpecId: 'test-spec-id',
  availableColumns: [
    {
      column: Column.ATP_TEST_NAME,
      displayName: 'ATP Test Name',
      primary: true,
      dataType: MeasurementFilterColumn_ColumnDataType.STRING,
      sampleValues: [],
      isMetricKey: false,
      applicableScopes: [],
    },
    {
      column: 'build_branch',
      displayName: 'Build Branch',
      primary: false,
      dataType: MeasurementFilterColumn_ColumnDataType.STRING,
      sampleValues: [],
      isMetricKey: false,
      applicableScopes: [],
    },
    {
      column: 'build_target',
      displayName: 'Build Target',
      primary: false,
      dataType: MeasurementFilterColumn_ColumnDataType.STRING,
      sampleValues: [],
      isMetricKey: false,
      applicableScopes: [],
    },
    {
      column: 'test_name',
      displayName: 'Test Name',
      primary: true,
      dataType: MeasurementFilterColumn_ColumnDataType.STRING,
      sampleValues: [],
      isMetricKey: false,
      applicableScopes: [],
    },
    {
      column: 'model',
      displayName: 'Model',
      primary: false,
      dataType: MeasurementFilterColumn_ColumnDataType.STRING,
      sampleValues: [],
      isMetricKey: false,
      applicableScopes: [],
    },
    {
      column: 'sku',
      displayName: 'Sku',
      primary: true,
      dataType: MeasurementFilterColumn_ColumnDataType.STRING,
      sampleValues: [],
      isMetricKey: false,
      applicableScopes: [],
    },
  ],
};

describe('FilterEditor', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockedUseParams.mockReturnValue({ dashboardId: 'test-dashboard' });
    defaultProps.onUpdateFilters.mockClear();
    mockedSuggestValues.mockClear();
    localStorage.clear();
    mockedSuggestValues.mockReturnValue({
      data: {
        values: ['suggest1', 'suggest2'],
        suggestions: [
          { value: 'suggest1', count: '1' },
          { value: 'suggest2', count: '1' },
        ],
      },
      isLoading: false,
      isError: false,
    } as unknown as ReturnType<
      typeof filterApiHooks.useSuggestMeasurementFilterValues
    >);
  });

  it('renders with no filters initially', () => {
    wrapWithProviders(<FilterEditor {...defaultProps} />);
    expect(screen.getByText('Filters')).toBeInTheDocument();
    expect(screen.getAllByText('No filters applied.')).toHaveLength(2);
    expect(screen.getByTestId('add-filter-button-top')).toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: /Remove filter/i }),
    ).not.toBeInTheDocument();
  });

  it('renders placeholder when expanded and empty', () => {
    wrapWithProviders(<FilterEditor {...defaultProps} />);
    fireEvent.click(screen.getByText('Filters')); // Expand
    expect(screen.getByText('No filters applied.')).toBeInTheDocument();
  });

  it('renders "Add" button even when collapsed', () => {
    wrapWithProviders(<FilterEditor {...defaultProps} />);
    expect(screen.getByTestId('add-filter-button-top')).toBeInTheDocument();
    expect(screen.getByTestId('add-filter-button-top')).toHaveTextContent(
      'Add',
    );
  });

  it('renders with initial filters', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
        textInput: {
          defaultValue: {
            values: ['initialValue'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );

    // Check chip label when collapsed
    expect(screen.getByText('Test Name = "initialValue"')).toBeInTheDocument();

    // Expand the accordion
    fireEvent.click(screen.getByText('Filters'));
    await waitFor(() => {
      expect(screen.getByLabelText(COMMON_MESSAGES.VALUE)).toBeInTheDocument();
    });

    expect(screen.getByLabelText(COMMON_MESSAGES.VALUE)).toHaveValue(
      'initialValue',
    );
    expect(screen.getByLabelText(COMMON_MESSAGES.COLUMN)).toHaveTextContent(
      'Test Name',
    );
    expect(screen.getByLabelText(COMMON_MESSAGES.OPERATOR)).toHaveTextContent(
      '=',
    );
  });

  it('renders chip label correctly for IN operator with multiple values', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
        textInput: {
          defaultValue: {
            values: ['val1', 'val2'],
            filterOperator: PerfFilterDefault_FilterOperator.IN,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );

    expect(
      screen.getByText('Test Name in ("val1", "val2")'),
    ).toBeInTheDocument();
  });

  it('adds a new filter when "Add" button is clicked when empty', async () => {
    wrapWithProviders(<FilterEditor {...defaultProps} />);

    // Button should be visible
    expect(screen.getByTestId('add-filter-button-top')).toBeInTheDocument();

    // Click "Add" button
    fireEvent.click(screen.getByTestId('add-filter-button-top'));

    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
    expect(updatedFilters.length).toBe(1);
    expect(updatedFilters[0]).toMatchObject({
      id: `filter-${mockUUID}`,
      column: Column.ATP_TEST_NAME,
      dataSpecId: 'test-spec-id',
      textInput: {
        defaultValue: {
          values: [''],
          filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
        },
      },
    });
  });

  it('adds a new filter when "Add" button is clicked and expands', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );

    // Button should be visible even when collapsed
    expect(screen.getByTestId('add-filter-button-top')).toBeInTheDocument();

    // Click "Add" button while collapsed
    fireEvent.click(screen.getByTestId('add-filter-button-top'));

    // Should add a filter
    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
    expect(updatedFilters.length).toBe(2);

    // Should expand accordion (Value input should become visible)
    await waitFor(() => {
      expect(screen.getByLabelText(COMMON_MESSAGES.VALUE)).toBeInTheDocument();
    });
  });

  it('removes a filter when delete icon is clicked', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );
    fireEvent.click(screen.getByText('Filters')); // Expand
    await waitFor(() => {
      expect(
        screen.getByRole('button', { name: /Remove filter/i }),
      ).toBeInTheDocument();
    });

    fireEvent.click(screen.getByRole('button', { name: /Remove filter/i }));

    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    expect(defaultProps.onUpdateFilters).toHaveBeenCalledWith([]);
  });

  it('updates filter column onChange', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
        textInput: {
          defaultValue: {
            values: ['test'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );
    fireEvent.click(screen.getByText('Filters')); // Expand
    await waitFor(() => {
      expect(screen.getByLabelText(COMMON_MESSAGES.COLUMN)).toBeInTheDocument();
    });

    // interact with the combobox
    fireEvent.mouseDown(screen.getByLabelText(COMMON_MESSAGES.COLUMN));
    await waitFor(() => {
      expect(screen.getByRole('option', { name: 'Sku' })).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole('option', { name: 'Sku' }));

    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
    expect(updatedFilters[0].column).toBe('sku');
  });

  it('updates filter operator onChange', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
        textInput: {
          defaultValue: {
            values: ['test'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );
    fireEvent.click(screen.getByText('Filters')); // Expand
    await waitFor(() => {
      expect(
        screen.getByLabelText(COMMON_MESSAGES.OPERATOR),
      ).toBeInTheDocument();
    });

    // interact with the combobox
    fireEvent.mouseDown(screen.getByLabelText(COMMON_MESSAGES.OPERATOR));
    await waitFor(() => {
      expect(
        screen.getByRole('option', { name: 'contains' }),
      ).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole('option', { name: 'contains' }));

    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
    expect(updatedFilters[0].textInput.defaultValue.filterOperator).toBe(
      PerfFilterDefault_FilterOperator.CONTAINS,
    );
  });

  /**
   * Opens the operator dropdown of the only filter and picks `optionName`.
   */
  const selectOperator = async (optionName: string) => {
    fireEvent.click(screen.getByText('Filters')); // Expand
    await waitFor(() => {
      expect(
        screen.getByLabelText(COMMON_MESSAGES.OPERATOR),
      ).toBeInTheDocument();
    });
    fireEvent.mouseDown(screen.getByLabelText(COMMON_MESSAGES.OPERATOR));
    await waitFor(() => {
      expect(
        screen.getByRole('option', { name: optionName }),
      ).toBeInTheDocument();
    });
    fireEvent.click(screen.getByRole('option', { name: optionName }));
  };

  it('keeps only the first value when switching from IN to =', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
        textInput: {
          defaultValue: {
            values: ['a', 'b', 'c'],
            filterOperator: PerfFilterDefault_FilterOperator.IN,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );

    await selectOperator('=');

    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
    expect(updatedFilters[0].textInput.defaultValue).toEqual({
      values: ['a'],
      filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
    });
  });

  it('drops hidden values of a saved = filter when switching to IN', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
        textInput: {
          defaultValue: {
            values: ['a', 'b', 'c'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );

    await selectOperator('in');

    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
    expect(updatedFilters[0].textInput.defaultValue).toEqual({
      values: ['a'],
      filterOperator: PerfFilterDefault_FilterOperator.IN,
    });
  });

  it('drops all values when switching to an operator that takes no value', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
        textInput: {
          defaultValue: {
            values: ['a'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );

    await selectOperator('is empty');

    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
    expect(updatedFilters[0].textInput.defaultValue).toEqual({
      values: [],
      filterOperator: PerfFilterDefault_FilterOperator.IS_EMPTY,
    });
  });

  it('trims a saved filter whose operator is a proto3 JSON enum string', async () => {
    // Dashboards come from the API as raw proto3 JSON, where enums are
    // strings rather than numbers.
    const initialFilters: PerfFilter[] = JSON.parse(`[{
      "id": "filter-1",
      "column": "test_name",
      "dataSpecId": "test-spec-id",
      "displayName": "Test Name",
      "textInput": {
        "defaultValue": {"values": ["a", "b", "c"], "filterOperator": "EQUAL"}
      }
    }]`);
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );

    await selectOperator('in');

    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
    expect(updatedFilters[0].textInput.defaultValue).toEqual({
      values: ['a'],
      filterOperator: PerfFilterDefault_FilterOperator.IN,
    });
  });

  it('handles a saved filter with omitted values and operator', async () => {
    // Raw proto3 JSON omits empty repeated fields and default enum values.
    const initialFilters: PerfFilter[] = JSON.parse(`[{
      "id": "filter-1",
      "column": "test_name",
      "dataSpecId": "test-spec-id",
      "displayName": "Test Name",
      "textInput": {"defaultValue": {}}
    }]`);
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );

    await selectOperator('in');

    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
    expect(updatedFilters[0].textInput.defaultValue).toEqual({
      values: [],
      filterOperator: PerfFilterDefault_FilterOperator.IN,
    });
  });

  it('trims number filter values when switching to a single-value operator', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'build_number',
        dataSpecId: 'test-spec-id',
        displayName: 'Build Number',
        numberInput: {
          defaultValue: {
            values: ['1', '2'],
            filterOperator: PerfFilterDefault_FilterOperator.IN,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor
        {...defaultProps}
        availableColumns={[
          ...defaultProps.availableColumns,
          {
            column: 'build_number',
            displayName: 'Build Number',
            primary: true,
            dataType: MeasurementFilterColumn_ColumnDataType.INT64,
            sampleValues: [],
            isMetricKey: false,
            applicableScopes: [],
          },
        ]}
        filters={initialFilters}
      />,
    );

    await selectOperator('>');

    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
    expect(updatedFilters[0].numberInput.defaultValue).toEqual({
      values: ['1'],
      filterOperator: PerfFilterDefault_FilterOperator.GREATER_THAN,
    });
  });

  it('updates filter value only onBlur', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
        textInput: {
          defaultValue: {
            values: ['initial'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );
    fireEvent.click(screen.getByText('Filters')); // Expand
    const valueInput = await screen.findByLabelText(COMMON_MESSAGES.VALUE);

    fireEvent.change(valueInput, { target: { value: 'newValue' } });
    // onUpdateFilters should not be called yet
    expect(defaultProps.onUpdateFilters).not.toHaveBeenCalled();
    expect(valueInput).toHaveValue('newValue');

    fireEvent.blur(valueInput);
    // Now onUpdateFilters should be called
    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
    expect(updatedFilters[0].textInput.defaultValue.values).toEqual([
      'newValue',
    ]);
  });

  it('does not call onUpdateFilters onBlur if value is unchanged', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
        textInput: {
          defaultValue: {
            values: ['initial'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );
    fireEvent.click(screen.getByText('Filters')); // Expand
    const valueInput = await screen.findByLabelText(COMMON_MESSAGES.VALUE);

    fireEvent.focus(valueInput);
    fireEvent.blur(valueInput);
    // onUpdateFilters should not be called as the value didn't change
    expect(defaultProps.onUpdateFilters).not.toHaveBeenCalled();
  });

  it('renders a spinner when isLoadingColumns is true', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
      },
    ];
    wrapWithProviders(
      <FilterEditor
        {...defaultProps}
        filters={initialFilters}
        isLoadingColumns={true}
      />,
    );
    fireEvent.click(screen.getByText('Filters')); // Expand
    await waitFor(() => {
      expect(screen.getByRole('progressbar')).toBeInTheDocument();
    });
  });

  it('groups and sorts columns correctly', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
        textInput: {
          defaultValue: {
            values: ['test'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );

    // Expand accordion
    fireEvent.click(screen.getByText('Filters'));

    // Wait for the column combobox to appear
    const columnSelect = await screen.findByLabelText(COMMON_MESSAGES.COLUMN);
    fireEvent.mouseDown(columnSelect);

    // Primary components should be visible and sorted alphabetically
    await waitFor(() => {
      expect(
        screen.getByRole('option', { name: 'ATP Test Name' }),
      ).toBeInTheDocument();
      expect(screen.getAllByRole('option').length).toBeGreaterThan(3);
    });

    const allOptions = screen.getAllByRole('option');
    // First 3 are primary
    expect(allOptions[0]).toHaveTextContent('ATP Test Name'); // Primary 1
    expect(allOptions[1]).toHaveTextContent('Sku'); // Primary 2
    expect(allOptions[2]).toHaveTextContent('Test Name'); // Primary 3
    // Then the divider
    expect(allOptions[3]).toHaveTextContent('');

    const optionsText = allOptions.map((opt) => opt.textContent);

    // First 3 are primary, remaining are secondary (in alphabetical order)
    expect(optionsText).toEqual([
      'ATP Test Name',
      'Sku',
      'Test Name',
      '',
      'Build Branch',
      'Build Target',
      'Model',
    ]);
  });

  it('includes global filters for atp_test_name in suggestions', async () => {
    const globalFilters: PerfFilter[] = [
      {
        id: 'global-filter-1',
        column: Column.ATP_TEST_NAME,
        dataSpecId: 'test-spec-id',
        displayName: 'Global Atp Test Name',
        textInput: {
          defaultValue: {
            values: ['globalValue'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
        textInput: {
          defaultValue: {
            values: ['initial'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor
        {...defaultProps}
        filters={initialFilters}
        globalFilters={globalFilters}
      />,
    );
    fireEvent.click(screen.getByText('Filters')); // Expand
    const valueInput = await screen.findByLabelText(COMMON_MESSAGES.VALUE);

    fireEvent.focus(valueInput);
    fireEvent.change(valueInput, { target: { value: 'newValue' } });

    await waitFor(() => {
      expect(mockedSuggestValues).toHaveBeenCalledWith(
        expect.objectContaining({
          filter: 'atp_test_name = "globalValue"',
        }),
        expect.objectContaining({ enabled: true }),
      );
    });
  });

  it('excludes current filter for atp_test_name from suggestions', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: Column.ATP_TEST_NAME,
        dataSpecId: 'test-spec-id',
        displayName: 'Atp Test Name',
        textInput: {
          defaultValue: {
            values: ['test-value'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );
    fireEvent.click(screen.getByText('Filters')); // Expand
    const valueInput = await screen.findByLabelText(COMMON_MESSAGES.VALUE);

    fireEvent.focus(valueInput);
    fireEvent.change(valueInput, { target: { value: 'newValue' } });

    await waitFor(() => {
      expect(mockedSuggestValues).toHaveBeenCalledWith(
        expect.objectContaining({
          filter: '', // Current filter should be excluded, so no filter string
        }),
        expect.objectContaining({ enabled: true }),
      );
    });
  });

  it('disables suggestions when column is not atp_test_name and filter is missing', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name', // Not atp_test_name
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name',
        textInput: {
          defaultValue: {
            values: ['initial'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );
    fireEvent.click(screen.getByText('Filters')); // Expand
    const valueInput = await screen.findByLabelText(COMMON_MESSAGES.VALUE);

    fireEvent.focus(valueInput);
    fireEvent.change(valueInput, { target: { value: 'newValue' } });

    await waitFor(() => {
      expect(mockedSuggestValues).toHaveBeenCalledWith(
        expect.any(Object),
        expect.objectContaining({ enabled: false }),
      );
    });
  });

  it('renders with custom title', () => {
    wrapWithProviders(<FilterEditor {...defaultProps} title="Custom Title" />);
    expect(screen.getByText('Custom Title')).toBeInTheDocument();
  });

  it('moves a filter up when dragged', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name 1',
      },
      {
        id: 'filter-2',
        column: 'model',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name 2',
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );
    fireEvent.click(screen.getByText('Filters')); // Expand

    const rows = await screen.findAllByTestId(DataTestId.FILTER_EDITOR_ROW);
    const handles = await screen.findAllByTestId(DataTestId.FILTER_DRAG_HANDLE);
    const sourceHandle = handles[1];
    const targetRow = rows[0];

    expect(sourceHandle).toBeTruthy();
    expect(targetRow).toBeTruthy();

    fireEvent.dragStart(sourceHandle!);
    fireEvent.drop(targetRow!);

    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    expect(defaultProps.onUpdateFilters).toHaveBeenLastCalledWith([
      expect.objectContaining({ id: 'filter-2' }),
      expect.objectContaining({ id: 'filter-1' }),
    ]);
  });

  it('moves a filter down when dragged', async () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name 1',
      },
      {
        id: 'filter-2',
        column: 'model',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name 2',
      },
    ];
    wrapWithProviders(
      <FilterEditor {...defaultProps} filters={initialFilters} />,
    );
    fireEvent.click(screen.getByText('Filters')); // Expand

    const rows = await screen.findAllByTestId(DataTestId.FILTER_EDITOR_ROW);
    const handles = await screen.findAllByTestId(DataTestId.FILTER_DRAG_HANDLE);
    const sourceHandle = handles[0];
    const targetRow = rows[1];

    expect(sourceHandle).toBeTruthy();
    expect(targetRow).toBeTruthy();

    fireEvent.dragStart(sourceHandle!);
    fireEvent.drop(targetRow!);

    expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
    expect(defaultProps.onUpdateFilters).toHaveBeenLastCalledWith([
      expect.objectContaining({ id: 'filter-2' }),
      expect.objectContaining({ id: 'filter-1' }),
    ]);
  });

  describe('Copy/Paste functionality', () => {
    const initialFilters: PerfFilter[] = [
      {
        id: 'filter-1',
        column: 'test_name',
        dataSpecId: 'test-spec-id',
        displayName: 'Test Name 1',
      },
    ];

    it('copies filters to localStorage', async () => {
      wrapWithProviders(
        <FilterEditor {...defaultProps} filters={initialFilters} />,
      );
      fireEvent.click(screen.getByText('Filters')); // Expand

      const copyButton = screen.getByRole('button', {
        name: 'Copy all filters',
      });
      fireEvent.click(copyButton);

      const stored = localStorage.getItem('crystal_ball_filters_clipboard');
      expect(stored).toBeTruthy();
      expect(JSON.parse(stored!)).toEqual(initialFilters);
    });

    it('disables paste button when clipboard is empty', async () => {
      wrapWithProviders(<FilterEditor {...defaultProps} />);
      const pasteButton = screen.getByRole('button', { name: 'Paste filters' });
      expect(pasteButton).toBeDisabled();
    });

    it('enables paste button and shows count when clipboard has items', async () => {
      localStorage.setItem(
        'crystal_ball_filters_clipboard',
        JSON.stringify(initialFilters),
      );
      wrapWithProviders(<FilterEditor {...defaultProps} />);

      const pasteButton = screen.getByRole('button', { name: 'Paste filters' });
      expect(pasteButton).not.toBeDisabled();

      const badge = screen.getByText('1');
      expect(badge).toBeInTheDocument();
    });

    it('pastes and appends filters', async () => {
      localStorage.setItem(
        'crystal_ball_filters_clipboard',
        JSON.stringify(initialFilters),
      );
      const existingFilters: PerfFilter[] = [
        {
          id: 'filter-existing',
          column: 'model',
          dataSpecId: 'test-spec-id',
          displayName: 'Existing Filter',
        },
      ];
      wrapWithProviders(
        <FilterEditor {...defaultProps} filters={existingFilters} />,
      );

      const pasteButton = screen.getByRole('button', { name: 'Paste filters' });
      fireEvent.click(pasteButton);

      const appendItem = screen.getByText('Append filters');
      fireEvent.click(appendItem);

      expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
      const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
      expect(updatedFilters).toHaveLength(2);
      expect(updatedFilters[0].id).toBe('filter-existing');
      expect(updatedFilters[1].column).toBe('test_name');
    });

    it('pastes and replaces filters via menu', async () => {
      localStorage.setItem(
        'crystal_ball_filters_clipboard',
        JSON.stringify(initialFilters),
      );
      const existingFilters: PerfFilter[] = [
        {
          id: 'filter-existing',
          column: 'model',
          dataSpecId: 'test-spec-id',
          displayName: 'Existing Filter',
        },
      ];
      wrapWithProviders(
        <FilterEditor {...defaultProps} filters={existingFilters} />,
      );

      const pasteButton = screen.getByRole('button', { name: 'Paste filters' });
      fireEvent.click(pasteButton);

      const replaceItem = screen.getByText('Replace all filters');
      fireEvent.click(replaceItem);

      expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
      const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
      expect(updatedFilters).toHaveLength(1);
      expect(updatedFilters[0].column).toBe('test_name');
    });

    it('clears clipboard via menu', async () => {
      localStorage.setItem(
        'crystal_ball_filters_clipboard',
        JSON.stringify(initialFilters),
      );
      wrapWithProviders(<FilterEditor {...defaultProps} />);

      const pasteButton = screen.getByRole('button', { name: 'Paste filters' });
      fireEvent.click(pasteButton);

      const clearItem = screen.getByText('Clear copied filters');
      fireEvent.click(clearItem);

      expect(localStorage.getItem('crystal_ball_filters_clipboard')).toBeNull();
      expect(mockShowSuccessToast).toHaveBeenCalledWith('Clipboard cleared');
    });

    it('filters out incompatible filters on paste', async () => {
      localStorage.setItem(
        'crystal_ball_filters_clipboard',
        JSON.stringify([
          ...initialFilters,
          {
            id: 'filter-invalid',
            column: 'non-existent-column',
            dataSpecId: 'test-spec-id',
            displayName: 'Invalid Filter',
          },
        ]),
      );
      wrapWithProviders(<FilterEditor {...defaultProps} />);

      const pasteButton = screen.getByRole('button', { name: 'Paste filters' });
      fireEvent.click(pasteButton);

      const appendItem = screen.getByText('Append filters');
      fireEvent.click(appendItem);

      expect(defaultProps.onUpdateFilters).toHaveBeenCalledTimes(1);
      const updatedFilters = defaultProps.onUpdateFilters.mock.calls[0][0];
      expect(updatedFilters).toHaveLength(1);
      expect(updatedFilters[0].column).toBe('test_name');
      expect(mockShowWarningToast).toHaveBeenCalledWith(
        '1 filter(s) pasted. 1 filter(s) ignored.',
      );
    });

    it('shares clipboard state between different instances', async () => {
      const initialFilters: PerfFilter[] = [
        {
          id: 'filter-1',
          column: 'test_name',
          dataSpecId: 'test-spec-id',
          displayName: 'Test Name 1',
        },
      ];

      function DoubleEditor() {
        const [filters1, setFilters1] = useState<PerfFilter[]>(initialFilters);
        const [filters2, setFilters2] = useState<PerfFilter[]>([]);
        return (
          <>
            <FilterEditor
              {...defaultProps}
              title="Editor 1"
              filters={filters1}
              onUpdateFilters={setFilters1}
              uiStateOptions={{ prefix: EditorUiKeyPrefix.GLOBAL_FILTERS }}
            />
            <FilterEditor
              {...defaultProps}
              title="Editor 2"
              filters={filters2}
              onUpdateFilters={setFilters2}
              uiStateOptions={{ prefix: EditorUiKeyPrefix.WIDGET_FILTERS }}
            />
          </>
        );
      }

      wrapWithProviders(<DoubleEditor />);

      fireEvent.click(screen.getByText('Editor 1'));

      const copyButton = screen.getAllByRole('button', {
        name: 'Copy all filters',
      })[0];
      fireEvent.click(copyButton);

      const pasteButtons = screen.getAllByRole('button', {
        name: 'Paste filters',
      });
      const pasteButton2 = pasteButtons[1];

      expect(pasteButton2).not.toBeDisabled();

      const badges = screen.getAllByText('1');
      expect(badges.length).toBeGreaterThanOrEqual(2);
    });

    it('clears all filters via confirm dialog', async () => {
      wrapWithProviders(
        <FilterEditor {...defaultProps} filters={initialFilters} />,
      );
      fireEvent.click(screen.getByText('Filters')); // Expand

      const clearButton = screen.getByRole('button', {
        name: 'Clear all filters',
      });
      fireEvent.click(clearButton);

      const confirmButton = screen.getByTestId('confirm-dialog-confirm');
      fireEvent.click(confirmButton);

      expect(defaultProps.onUpdateFilters).toHaveBeenCalledWith([]);
    });

    it('does not display statistical_key filter and preserves it when updating filters', async () => {
      const onUpdateFilters = jest.fn();
      const filtersWithStatKey = [
        ...initialFilters,
        PerfFilter.fromPartial({
          id: 'stat-key-filter',
          column: 'statistical_key',
          textInput: {
            defaultValue: {
              values: ['mean'],
              filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
            },
          },
        }),
      ];

      wrapWithProviders(
        <FilterEditor
          {...defaultProps}
          filters={filtersWithStatKey}
          onUpdateFilters={onUpdateFilters}
        />,
      );

      // Should not show statistical_key in chips or filter rows
      expect(screen.queryByText('STATISTICAL KEY')).not.toBeInTheDocument();
      expect(screen.queryByText('mean')).not.toBeInTheDocument();

      fireEvent.click(screen.getByText('Filters'));

      const clearButton = screen.getByRole('button', {
        name: 'Clear all filters',
      });
      fireEvent.click(clearButton);

      const confirmButton = screen.getByTestId('confirm-dialog-confirm');
      fireEvent.click(confirmButton);

      // Clears display filters but preserves statistical_key
      expect(onUpdateFilters).toHaveBeenCalledWith([
        expect.objectContaining({
          column: 'statistical_key',
          textInput: expect.objectContaining({
            defaultValue: expect.objectContaining({
              values: ['mean'],
            }),
          }),
        }),
      ]);
    });
  });
});
