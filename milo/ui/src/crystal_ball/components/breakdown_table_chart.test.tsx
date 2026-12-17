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

import { fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';

import {
  BREAKDOWN_AGGREGATION_LABELS,
  BREAKDOWN_AGGREGATIONS_LIST,
  COMMON_MESSAGES,
} from '@/crystal_ball/constants';
import {
  BreakdownSection,
  MeasurementFilterColumn,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

import { BreakdownTableChart } from './breakdown_table_chart';

describe('BreakdownTableChart', () => {
  const mockOnUpdateAggregations = jest.fn();
  const mockOnUpdateDefaultDimension = jest.fn();

  interface TestWrapperProps {
    sections: BreakdownSection[];
    initialDimension: string;
  }

  function TestWrapper({ sections, initialDimension }: TestWrapperProps) {
    const [defaultDimension, setDefaultDimension] = useState(initialDimension);
    return (
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        hasSeries={true}
        defaultDimension={defaultDimension}
        onUpdateDefaultDimension={setDefaultDimension}
      />
    );
  }

  it(`renders "${COMMON_MESSAGES.NO_DATA_FOUND}" when sections are empty and filters are valid`, () => {
    render(
      <BreakdownTableChart
        sections={[]}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
        hasAtpTestFilter={true}
      />,
    );
    expect(screen.getByText(COMMON_MESSAGES.NO_DATA_FOUND)).toBeInTheDocument();
  });

  it(`renders "${COMMON_MESSAGES.ATP_TEST_NAME_REQUIRED}" when ATP test filter is missing`, () => {
    render(
      <BreakdownTableChart
        sections={[]}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
        hasAtpTestFilter={false}
      />,
    );
    expect(
      screen.getByText(COMMON_MESSAGES.ATP_TEST_NAME_REQUIRED),
    ).toBeInTheDocument();
  });

  it(`renders "${COMMON_MESSAGES.EMPTY_METRIC_FIELD}" when a series has no metric field`, () => {
    render(
      <BreakdownTableChart
        sections={[]}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
        hasEmptyMetricField={true}
      />,
    );
    expect(
      screen.getByText(COMMON_MESSAGES.EMPTY_METRIC_FIELD),
    ).toBeInTheDocument();
  });

  it(`renders "${COMMON_MESSAGES.BREAKDOWN_SINGLE_SERIES_ONLY}" when there are several series, even if the first has no metric`, () => {
    render(
      <BreakdownTableChart
        sections={[]}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={false}
        hasEmptyMetricField={true}
        hasMultipleSeries={true}
      />,
    );
    expect(
      screen.getByText(COMMON_MESSAGES.BREAKDOWN_SINGLE_SERIES_ONLY),
    ).toBeInTheDocument();
  });

  const createSection = (
    s: Parameters<typeof BreakdownSection.fromPartial>[0],
  ): BreakdownSection => BreakdownSection.fromPartial(s);

  it('renders the tabs and table when data is provided', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'testname',
        rows: [{ dimension_value: 'test1', COUNT: 10, MIN: 1, MAX: 5 }],
      }),
    ];

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
      />,
    );

    expect(
      screen.getByRole('combobox', { name: 'Breakdown by category' }),
    ).toHaveTextContent(/TESTNAME/i);
    expect(screen.getByText('test1')).toBeInTheDocument();
  });

  it('correctly displays values for dimension columns that start with dim. or contain dots', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'dim.device_id',
        rows: [{ 'dim.device_id': 'pixel_7', COUNT: 10, MIN: 1, MAX: 5 }],
      }),
    ];

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
      />,
    );

    expect(screen.getByText('pixel_7')).toBeInTheDocument();
    expect(screen.queryByText('-')).not.toBeInTheDocument();
  });

  it('renders the friendly dimension name in column header from section.dimensionDisplayName', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'dim.device_id',
        dimensionDisplayName: 'Device Identifier',
        rows: [{ 'dim.device_id': 'pixel_7', COUNT: 10 }],
      }),
    ];

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
      />,
    );

    expect(
      screen.getByRole('columnheader', { name: /Device Identifier/ }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('combobox', { name: 'Breakdown by category' }),
    ).toHaveTextContent(/Device Identifier/);
    expect(
      screen.getAllByLabelText('dynamic dimension').length,
    ).toBeGreaterThanOrEqual(1);
  });

  it('matches filterColumns without dim. prefix when dimensionColumn has dim. prefix', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'dim.device_id',
        rows: [{ 'dim.device_id': 'pixel_7', COUNT: 10 }],
      }),
    ];

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
        filterColumns={[
          MeasurementFilterColumn.fromPartial({
            column: 'device_id',
            displayName: 'Device Identifier',
          }),
        ]}
      />,
    );

    expect(
      screen.getByRole('columnheader', { name: /Device Identifier/ }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('combobox', { name: 'Breakdown by category' }),
    ).toHaveTextContent(/Device Identifier/);
    expect(
      screen.getAllByLabelText('dynamic dimension').length,
    ).toBeGreaterThanOrEqual(1);
  });

  it('strips dim. prefix in fallback name when displayName is missing', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'dim.gpu_vendor',
        rows: [{ 'dim.gpu_vendor': 'adreno', COUNT: 10 }],
      }),
    ];

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
      />,
    );

    expect(
      screen.getByRole('columnheader', { name: /GPU VENDOR/ }),
    ).toBeInTheDocument();
    expect(
      screen.getAllByLabelText('dynamic dimension').length,
    ).toBeGreaterThanOrEqual(1);
  });

  it('renders the friendly dimension name in column header when filterColumns metadata is provided', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'testname',
        rows: [{ dimension_value: 'test1', COUNT: 10 }],
      }),
    ];

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
        filterColumns={[
          MeasurementFilterColumn.fromPartial({
            column: 'testname',
            displayName: 'Friendly Test Name',
          }),
        ]}
      />,
    );

    expect(
      screen.getByRole('columnheader', { name: /Friendly Test Name/ }),
    ).toBeInTheDocument();
  });

  it('renders the formatted raw name in column header when displayName is missing', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'build_target',
        rows: [{ dimension_value: 'target1', COUNT: 10 }],
      }),
    ];

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
        filterColumns={[
          MeasurementFilterColumn.fromPartial({
            column: 'build_target',
          }),
        ]}
      />,
    );

    expect(
      screen.getByRole('columnheader', { name: /BUILD TARGET/ }),
    ).toBeInTheDocument();
  });

  it('renders the default dimension when specified', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'testname',
        rows: [{ dimension_value: 'test1', COUNT: 10 }],
      }),
      createSection({
        dimensionColumn: 'buildbranch',
        rows: [{ dimension_value: 'branch1', COUNT: 20 }],
      }),
    ];

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
        defaultDimension="buildbranch"
      />,
    );

    expect(
      screen.getByRole('combobox', { name: 'Breakdown by category' }),
    ).toHaveTextContent(/BUILDBRANCH/i);
    expect(screen.getByText('branch1')).toBeInTheDocument();
    expect(screen.queryByText('test1')).not.toBeInTheDocument();
  });

  it('switches categories and displays corresponding data', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'testname',
        rows: [{ dimension_value: 'test1', COUNT: 10, MIN: 1, MAX: 5 }],
      }),
      createSection({
        dimensionColumn: 'buildbranch',
        rows: [{ dimension_value: 'branch1', COUNT: 20, MIN: 2, MAX: 6 }],
      }),
    ];

    render(<TestWrapper sections={sections} initialDimension="testname" />);

    expect(
      screen.getByRole('combobox', { name: 'Breakdown by category' }),
    ).toHaveTextContent(/TESTNAME/i);
    expect(screen.getByText('test1')).toBeInTheDocument();

    const select = screen.getByRole('combobox', {
      name: 'Breakdown by category',
    });
    fireEvent.mouseDown(select);

    const option = screen.getByRole('option', { name: /BUILDBRANCH/i });
    fireEvent.click(option);

    expect(
      screen.getByRole('combobox', { name: 'Breakdown by category' }),
    ).toHaveTextContent(/BUILDBRANCH/i);
    expect(screen.getByText('branch1')).toBeInTheDocument();
  });

  it('sorts dimension options alphabetically by display name', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'dim.zebra',
        dimensionDisplayName: 'Zebra Dimension',
        rows: [],
      }),
      createSection({
        dimensionColumn: 'alpha',
        dimensionDisplayName: 'Alpha Dimension',
        rows: [],
      }),
      createSection({
        dimensionColumn: 'dim.middle',
        dimensionDisplayName: 'Middle Dimension',
        rows: [],
      }),
    ];

    render(<TestWrapper sections={sections} initialDimension="alpha" />);

    const select = screen.getByRole('combobox', {
      name: 'Breakdown by category',
    });
    fireEvent.mouseDown(select);

    const options = screen.getAllByRole('option');
    expect(options.map((o) => o.textContent)).toEqual([
      expect.stringMatching(/Alpha Dimension/),
      expect.stringMatching(/Middle Dimension/),
      expect.stringMatching(/Zebra Dimension/),
    ]);
  });

  it('dynamically derives metric columns from data', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'testname',
        rows: [
          {
            dimension_value: 'test1',
            COUNT: 1,
            PASSES: 50,
            FAILURES: 5,
            CUSTOMSCORE: 9.9,
          },
        ],
      }),
    ];

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
      />,
    );

    expect(screen.getByText('PASSES')).toBeInTheDocument();
    expect(screen.getByText('FAILURES')).toBeInTheDocument();
    expect(screen.getByText('CUSTOMSCORE')).toBeInTheDocument();
  });

  it('resets pagination state to page 0 across category switches', () => {
    const rows1 = Array.from({ length: 15 }, (_, i) => ({
      dimension_value: `test${i}`,
      COUNT: 100 - i,
    }));
    const rows2 = Array.from({ length: 15 }, (_, i) => ({
      dimension_value: `branch${i}`,
      COUNT: 200 - i,
    }));

    const sections: BreakdownSection[] = [
      createSection({ dimensionColumn: 'testname', rows: rows1 }),
      createSection({ dimensionColumn: 'buildbranch', rows: rows2 }),
    ];

    render(<TestWrapper sections={sections} initialDimension="testname" />);

    expect(screen.getByText('test0')).toBeInTheDocument();

    const nextPageBtn = screen.getByRole('button', {
      name: /Go to next page/i,
    });
    fireEvent.click(nextPageBtn);
    expect(screen.getByText('test14')).toBeInTheDocument();

    const categorySelect = screen.getByRole('combobox', {
      name: 'Breakdown by category',
    });
    fireEvent.mouseDown(categorySelect);
    const option = screen.getByRole('option', { name: /BUILDBRANCH/i });
    fireEvent.click(option);

    expect(screen.getByText('branch0')).toBeInTheDocument();
    expect(screen.queryByText('branch14')).not.toBeInTheDocument();
  });

  it('handles missing dimensionColumn and missing rows gracefully', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: '',
        rows: [],
      }),
    ];

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
        hasAtpTestFilter={true}
      />,
    );

    expect(
      screen.getByRole('combobox', { name: 'Breakdown by category' }),
    ).toHaveTextContent(/UNKNOWN/i);
    expect(screen.getByText(COMMON_MESSAGES.NO_DATA_FOUND)).toBeInTheDocument();
  });

  it('handles null/undefined values in cells', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'testname',
        rows: [
          {
            dimension_value: undefined,
            COUNT: null,
            CUSTOM: 'invalid_number',
          },
        ],
      }),
    ];

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
      />,
    );

    const cells = screen.getAllByRole('cell');
    expect(cells[0]).toHaveTextContent('-');
    expect(cells[1]).toHaveTextContent('-');
    expect(cells[2]).toHaveTextContent('-');
    expect(cells[3]).toHaveTextContent('invalid_number');
  });

  it('allows opening the aggregates select dropdown', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'testname',
        rows: [{ dimension_value: 'test1', COUNT: 10, MIN: 1, MAX: 5 }],
      }),
    ];

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
      />,
    );

    const aggregatesSelect = screen.getByRole('combobox', {
      name: COMMON_MESSAGES.AGGREGATES,
    });
    fireEvent.mouseDown(aggregatesSelect);

    const listbox = screen.getByRole('listbox');
    expect(listbox).toBeInTheDocument();
  });

  it('calls onExport when export button is clicked', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'testname',
        rows: [{ dimension_value: 'test1', COUNT: 10 }],
      }),
    ];

    const mockOnExport = jest.fn();

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={jest.fn()}
        onUpdateDefaultDimension={jest.fn()}
        hasSeries={true}
        onExport={mockOnExport}
      />,
    );

    const exportButton = screen.getByRole('button', {
      name: COMMON_MESSAGES.EXPORT_TO_SHEETS,
    });
    expect(exportButton).toBeInTheDocument();

    fireEvent.click(exportButton);

    expect(mockOnExport).toHaveBeenCalledTimes(1);
  });

  it('displays all aggregation options', () => {
    const sections: BreakdownSection[] = [
      createSection({
        dimensionColumn: 'testname',
        rows: [{ dimension_value: 'test1', COUNT: 10, MIN: 1, MAX: 5 }],
      }),
    ];

    render(
      <BreakdownTableChart
        sections={sections}
        currentAggregations={[]}
        onUpdateAggregations={mockOnUpdateAggregations}
        onUpdateDefaultDimension={mockOnUpdateDefaultDimension}
        hasSeries={true}
      />,
    );

    const aggregatesSelect = screen.getByRole('combobox', {
      name: COMMON_MESSAGES.AGGREGATES,
    });
    fireEvent.mouseDown(aggregatesSelect);

    const expectedLabels = BREAKDOWN_AGGREGATIONS_LIST.map(
      (agg) => BREAKDOWN_AGGREGATION_LABELS[agg],
    );

    for (const label of expectedLabels) {
      expect(screen.getByRole('option', { name: label })).toBeInTheDocument();
    }
  });
});
