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

import { Column } from '@/crystal_ball/constants';
import {
  MeasurementFilterColumn,
  MeasurementFilterColumn_FilterScope,
  PerfFilter,
  PerfFilterDefault_FilterOperator,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

import {
  buildFilterString,
  formatColumnNameFallback,
  getColumnDisplayNameMap,
  getDimensionLabel,
  getFilterableColumns,
  trimValuesForOperator,
} from './filter_utils';

describe('buildFilterString', () => {
  const mockGlobalFilters: PerfFilter[] = [
    {
      id: 'global-1',
      column: Column.ATP_TEST_NAME,
      displayName: 'Global 1',
      dataSpecId: 'data-spec-id',
      textInput: {
        defaultValue: {
          values: ['globalValue1'],
          filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
        },
      },
    },
    {
      id: 'global-2',
      column: 'other_column',
      displayName: 'Global 2',
      dataSpecId: 'data-spec-id',
      textInput: {
        defaultValue: {
          values: ['globalValue2'],
          filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
        },
      },
    },
  ];

  const mockWidgetFilters: PerfFilter[] = [
    {
      id: 'widget-1',
      column: Column.ATP_TEST_NAME,
      displayName: 'Widget 1',
      dataSpecId: 'data-spec-id',
      textInput: {
        defaultValue: {
          values: ['widgetValue1'],
          filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
        },
      },
    },
    {
      id: 'widget-2',
      column: 'numeric_column',
      displayName: 'Widget 2',
      dataSpecId: 'data-spec-id',
      numberInput: {
        defaultValue: {
          values: ['123'],
          filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
        },
      },
    },
  ];

  it('processes filters correctly', () => {
    const atpFilters = [mockGlobalFilters[0], mockWidgetFilters[0]];
    const result = buildFilterString(atpFilters);
    expect(result).toBe(
      'atp_test_name = "globalValue1" AND atp_test_name = "widgetValue1"',
    );
  });

  it('includes all filters provided', () => {
    const result = buildFilterString([
      ...mockGlobalFilters,
      ...mockWidgetFilters,
    ]);
    expect(result).toBe(
      'atp_test_name = "globalValue1" AND other_column = "globalValue2" AND atp_test_name = "widgetValue1" AND numeric_column = 123',
    );
  });

  it('handles numeric filters without quotes', () => {
    const result = buildFilterString([mockWidgetFilters[1]]);
    expect(result).toBe('numeric_column = 123');
  });

  it('excludes current filter', () => {
    const atpFilters = [mockGlobalFilters[0], mockWidgetFilters[0]];
    const result = buildFilterString(atpFilters, 'global-1');
    expect(result).toBe('atp_test_name = "widgetValue1"');
  });

  it('returns empty string if no filters provided', () => {
    const result = buildFilterString([]);
    expect(result).toBe('');
  });

  it('eliminates duplicates', () => {
    const duplicateFilters: PerfFilter[] = [
      {
        id: 'dup-1',
        column: Column.ATP_TEST_NAME,
        displayName: 'Dup 1',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['value1'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
      {
        id: 'dup-2',
        column: Column.ATP_TEST_NAME,
        displayName: 'Dup 2',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['value1'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    const result = buildFilterString(duplicateFilters);
    expect(result).toBe('atp_test_name = "value1"');
  });

  it('handles STARTS_WITH operator', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: Column.ATP_TEST_NAME,
        displayName: 'Test',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['v2/android'],
            filterOperator: PerfFilterDefault_FilterOperator.STARTS_WITH,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toBe('atp_test_name = "v2/android*"');
  });

  it('handles NOT_EQUAL operator', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: Column.ATP_TEST_NAME,
        displayName: 'Test',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['v2/android'],
            filterOperator: PerfFilterDefault_FilterOperator.NOT_EQUAL,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toBe('atp_test_name != "v2/android"');
  });

  it('handles IN_PAST range filters', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: 'build_creation_timestamp',
        displayName: 'Time Range',
        dataSpecId: 'data-spec-id',
        range: {
          defaultValue: {
            values: ['3d'],
            filterOperator: PerfFilterDefault_FilterOperator.IN_PAST,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toMatch(
      /^build_creation_timestamp >= "\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}/,
    );
  });

  describe('IN_PAST timestamp stability', () => {
    const inPastFilters: PerfFilter[] = [
      {
        id: '1',
        column: 'build_creation_timestamp',
        displayName: 'Time Range',
        dataSpecId: 'data-spec-id',
        range: {
          defaultValue: {
            values: ['7d'],
            filterOperator: PerfFilterDefault_FilterOperator.IN_PAST,
          },
        },
      },
    ];

    beforeEach(() => {
      jest.useFakeTimers();
    });

    afterEach(() => {
      jest.useRealTimers();
    });

    it('truncates IN_PAST timestamps to the minute', () => {
      jest.setSystemTime(new Date('2026-11-08T12:34:56.789Z'));

      expect(buildFilterString(inPastFilters)).toBe(
        'build_creation_timestamp >= "2026-11-01T12:34:00Z"',
      );
    });

    it('produces identical IN_PAST filter strings within the same minute', () => {
      jest.setSystemTime(new Date('2026-11-08T12:34:01.000Z'));
      const first = buildFilterString(inPastFilters);
      jest.setSystemTime(new Date('2026-11-08T12:34:59.999Z'));
      const second = buildFilterString(inPastFilters);
      jest.setSystemTime(new Date('2026-11-08T12:35:00.000Z'));
      const nextMinute = buildFilterString(inPastFilters);

      expect(second).toBe(first);
      expect(nextMinute).not.toBe(first);
    });
  });

  it('handles BETWEEN range filters', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: 'build_creation_timestamp',
        displayName: 'Time Range',
        dataSpecId: 'data-spec-id',
        range: {
          defaultValue: {
            values: ['2026-03-01T00:00:00Z', '2026-03-04T00:00:00Z'],
            filterOperator: PerfFilterDefault_FilterOperator.BETWEEN,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toBe(
      'build_creation_timestamp >= "2026-03-01T00:00:00Z" AND build_creation_timestamp <= "2026-03-04T00:00:00Z"',
    );
  });

  it('handles IN operator with multiple values', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: Column.BUILD_TYPE,
        displayName: 'Build Type',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['Postsubmit', 'Presubmit'],
            filterOperator: PerfFilterDefault_FilterOperator.IN,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toBe(
      '(build_type = "Postsubmit" OR build_type = "Presubmit")',
    );
  });

  it('expands IN operator with a single value to an equality', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: 'build_target',
        displayName: 'Build Target',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['komodo-trunk_staging-userdebug'],
            filterOperator: PerfFilterDefault_FilterOperator.IN,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toBe('build_target = "komodo-trunk_staging-userdebug"');
  });

  it('combines IN filters with other filters using AND', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: 'build_target',
        displayName: 'Build Target',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['a', 'b"c'],
            filterOperator: PerfFilterDefault_FilterOperator.IN,
          },
        },
      },
      {
        id: '2',
        column: 'build_branch',
        displayName: 'Build Branch',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['git_main'],
            filterOperator: PerfFilterDefault_FilterOperator.IN,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toBe(
      '(build_target = "a" OR build_target = "b\\"c") AND build_branch = "git_main"',
    );
  });

  it('expands NOT_IN operator to inequalities joined by AND', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: Column.BUILD_TYPE,
        displayName: 'Build Type',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['Postsubmit', 'Presubmit'],
            filterOperator: PerfFilterDefault_FilterOperator.NOT_IN,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toBe(
      'build_type != "Postsubmit" AND build_type != "Presubmit"',
    );
  });

  it('does not quote values of numeric IN filters', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: 'build_id',
        displayName: 'Build ID',
        dataSpecId: 'data-spec-id',
        numberInput: {
          defaultValue: {
            values: ['100', '200'],
            filterOperator: PerfFilterDefault_FilterOperator.IN,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toBe('(build_id = 100 OR build_id = 200)');
  });

  it('escapes backslashes before double quotes in IN filter values', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: 'build_target',
        displayName: 'Build Target',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['foo\\', 'a\\"b'],
            filterOperator: PerfFilterDefault_FilterOperator.IN,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toBe(
      '(build_target = "foo\\\\" OR build_target = "a\\\\\\"b")',
    );
  });

  it('escapes backslashes before double quotes in single-value filters', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: 'build_target',
        displayName: 'Build Target',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['a\\"b'],
            filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toBe('build_target = "a\\\\\\"b"');
  });

  it('resolves IN_PAST on text input filters to an absolute timestamp', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: 'invocation_complete_timestamp',
        displayName: 'Invocation Complete',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['7d'],
            filterOperator: PerfFilterDefault_FilterOperator.IN_PAST,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toMatch(
      /^invocation_complete_timestamp >= "\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}/,
    );
    expect(result).not.toContain('7d');
  });

  it('omits IN_PAST text input filters with an invalid duration', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: 'invocation_complete_timestamp',
        displayName: 'Invocation Complete',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['last week'],
            filterOperator: PerfFilterDefault_FilterOperator.IN_PAST,
          },
        },
      },
    ];
    expect(buildFilterString(filters)).toBe('');
  });

  it('expands BETWEEN on text input filters into a range', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: 'invocation_complete_timestamp',
        displayName: 'Invocation Complete',
        dataSpecId: 'data-spec-id',
        textInput: {
          defaultValue: {
            values: ['2026-03-01T00:00:00Z', '2026-03-04T00:00:00Z'],
            filterOperator: PerfFilterDefault_FilterOperator.BETWEEN,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toBe(
      'invocation_complete_timestamp >= "2026-03-01T00:00:00Z" AND invocation_complete_timestamp <= "2026-03-04T00:00:00Z"',
    );
  });

  it('expands BETWEEN on number input filters into an unquoted range', () => {
    const filters: PerfFilter[] = [
      {
        id: '1',
        column: 'metric_value',
        displayName: 'Metric Value',
        dataSpecId: 'data-spec-id',
        numberInput: {
          defaultValue: {
            values: ['10', '20'],
            filterOperator: PerfFilterDefault_FilterOperator.BETWEEN,
          },
        },
      },
    ];
    const result = buildFilterString(filters);
    expect(result).toBe('metric_value >= 10 AND metric_value <= 20');
  });
});

describe('formatColumnNameFallback and getColumnDisplayNameMap', () => {
  it('strips dim. prefix in formatColumnNameFallback', () => {
    expect(formatColumnNameFallback('dim.device_id')).toBe('DEVICE ID');
    expect(formatColumnNameFallback('build_target')).toBe('BUILD TARGET');
  });

  it('maps both dim. and non-dim. column names in getColumnDisplayNameMap', () => {
    const map = getColumnDisplayNameMap([
      MeasurementFilterColumn.fromPartial({
        column: 'device_id',
        displayName: 'Device Identifier',
      }),
      MeasurementFilterColumn.fromPartial({
        column: 'dim.gpu_vendor',
        displayName: 'GPU Vendor',
      }),
    ]);

    expect(map['device_id']).toBe('Device Identifier');
    expect(map['dim.device_id']).toBe('Device Identifier');
    expect(map['gpu_vendor']).toBe('GPU Vendor');
    expect(map['dim.gpu_vendor']).toBe('GPU Vendor');
  });

  it('resolves dimension labels with getDimensionLabel respecting precedence', () => {
    const map = {
      'dim.device_id': 'Device Identifier',
      gpu_vendor: 'GPU Vendor',
    };

    // 1. Explicit display name takes highest precedence
    expect(getDimensionLabel('dim.device_id', 'Custom Name', map)).toBe(
      'Custom Name',
    );

    // 2. Direct map lookup
    expect(getDimensionLabel('dim.device_id', undefined, map)).toBe(
      'Device Identifier',
    );

    // 3. Stripped dim. prefix lookup
    expect(getDimensionLabel('dim.gpu_vendor', undefined, map)).toBe(
      'GPU Vendor',
    );

    // 4. Fallback formatting
    expect(getDimensionLabel('dim.unknown_col', undefined, map)).toBe(
      'UNKNOWN COL',
    );
    expect(getDimensionLabel('build_branch', undefined, undefined)).toBe(
      'BUILD BRANCH',
    );
  });
});

describe('getFilterableColumns', () => {
  it('excludes statistical_key, isMetricKey, and global time range columns', () => {
    const columns = [
      MeasurementFilterColumn.fromPartial({
        column: 'build_target',
        displayName: 'Build Target',
        applicableScopes: [MeasurementFilterColumn_FilterScope.WIDGET],
      }),
      MeasurementFilterColumn.fromPartial({
        column: 'statistical_key',
        displayName: 'Statistical Key',
        applicableScopes: [MeasurementFilterColumn_FilterScope.WIDGET],
      }),
      MeasurementFilterColumn.fromPartial({
        column: 'build_creation_timestamp',
        displayName: 'Time Range',
        applicableScopes: [MeasurementFilterColumn_FilterScope.WIDGET],
      }),
      MeasurementFilterColumn.fromPartial({
        column: 'metric_key',
        displayName: 'Metric Key',
        isMetricKey: true,
        applicableScopes: [MeasurementFilterColumn_FilterScope.WIDGET],
      }),
      MeasurementFilterColumn.fromPartial({
        column: 'dim.device_id',
        displayName: 'Device Identifier',
        applicableScopes: [MeasurementFilterColumn_FilterScope.WIDGET],
      }),
    ];

    const result = getFilterableColumns(columns);
    expect(result.map((c) => c.column)).toEqual([
      'build_target',
      'dim.device_id',
    ]);
  });
});

describe('trimValuesForOperator', () => {
  const values = ['a', 'b', 'c'];

  it('keeps all values for IN', () => {
    expect(
      trimValuesForOperator(PerfFilterDefault_FilterOperator.IN, values),
    ).toEqual(['a', 'b', 'c']);
  });

  it('keeps all values for NOT_IN', () => {
    expect(
      trimValuesForOperator(PerfFilterDefault_FilterOperator.NOT_IN, values),
    ).toEqual(['a', 'b', 'c']);
  });

  it('keeps the first two values for BETWEEN', () => {
    expect(
      trimValuesForOperator(PerfFilterDefault_FilterOperator.BETWEEN, values),
    ).toEqual(['a', 'b']);
  });

  it('keeps only the first value for single-value operators', () => {
    expect(
      trimValuesForOperator(PerfFilterDefault_FilterOperator.EQUAL, values),
    ).toEqual(['a']);
    expect(
      trimValuesForOperator(PerfFilterDefault_FilterOperator.CONTAINS, values),
    ).toEqual(['a']);
  });

  it('leaves an empty list empty', () => {
    expect(
      trimValuesForOperator(PerfFilterDefault_FilterOperator.EQUAL, []),
    ).toEqual([]);
  });

  it('drops all values for operators that take no value', () => {
    for (const operator of [
      PerfFilterDefault_FilterOperator.IS_EMPTY,
      PerfFilterDefault_FilterOperator.IS_FALSE,
      PerfFilterDefault_FilterOperator.IS_NOT_EMPTY,
      PerfFilterDefault_FilterOperator.IS_NOT_NULL,
      PerfFilterDefault_FilterOperator.IS_NULL,
      PerfFilterDefault_FilterOperator.IS_TRUE,
    ]) {
      expect(trimValuesForOperator(operator, values)).toEqual([]);
    }
  });

  it('treats missing values as an empty list', () => {
    expect(trimValuesForOperator(PerfFilterDefault_FilterOperator.IN)).toEqual(
      [],
    );
  });
});
