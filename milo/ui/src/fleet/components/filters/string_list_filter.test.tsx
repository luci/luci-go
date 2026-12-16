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

import * as ast from '@/fleet/utils/aip160/ast/ast';

import {
  StringListFilterCategory,
  StringListFilterCategoryBuilder,
} from './string_list_filter';

describe('StringListFilterCategory', () => {
  it('should get selected options', () => {
    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [
        { value: 'pixel', label: 'Pixel' },
        { value: 'nexus', label: 'Nexus' },
      ],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    category.setSelectedOptions(['pixel']);
    expect(category.getSelectedOptions()).toEqual(['pixel']);
  });

  it('should handle internal quotes in keys', () => {
    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [{ value: 'device \\"pro\\" model', label: 'Pro Model' }],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    category.setSelectedOptions(['device \\"pro\\" model']);
    expect(category.getSelectedOptions()).toEqual(['device \\"pro\\" model']);
  });

  it('should clear all options when an empty array is passed', () => {
    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [
        { value: 'pixel', label: 'Pixel' },
        { value: 'nexus', label: 'Nexus' },
      ],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    category.setSelectedOptions(['pixel']);
    expect(category.getSelectedOptions()).toEqual(['pixel']);

    category.setSelectedOptions([]);
    expect(category.getSelectedOptions()).toEqual([]);
  });

  it('should generate correct AIP-160 string when excluded', () => {
    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [
        { value: 'pixel', label: 'Pixel' },
        { value: 'nexus', label: 'Nexus' },
      ],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    category.setSelectedOptions(['pixel']);
    category.isExcluded = true;
    expect(category.toAIP160()).toEqual('model != "pixel"');

    category.setSelectedOptions(['pixel', 'nexus']);
    expect(category.toAIP160()).toEqual(
      'model != "pixel" AND model != "nexus"',
    );
  });

  it('should parse negated filter string correctly', () => {
    const mockTerm = {
      kind: 'Term',
      negated: true,
      simple: {
        kind: 'Restriction',
        comparator: '=',
        arg: {
          kind: 'Comparable',
          member: {
            value: { value: 'pixel', quoted: false },
            fields: [],
          },
        },
      },
    } as unknown as ast.Term & { simple: ast.Restriction };

    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [
        { value: 'pixel', label: 'Pixel' },
        { value: 'nexus', label: 'Nexus' },
      ],
      [],
      () => {},
      [mockTerm],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    expect(category.isExcluded).toBe(true);
    expect(category.getSelectedOptions()).toEqual(['pixel']);
  });

  it('should generate correct AIP-160 string for Blank', () => {
    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [
        { value: 'pixel', label: 'Pixel' },
        { value: '(Blank)', label: 'Blank' },
      ],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    category.setSelectedOptions(['(Blank)']);
    expect(category.toAIP160()).toEqual('NOT model:*');

    category.isExcluded = true;
    expect(category.toAIP160()).toEqual('model:*');
  });

  it('should parse Blank filter in Exclude mode correctly', () => {
    const mockTerm = {
      kind: 'Term',
      negated: false,
      simple: {
        kind: 'Restriction',
        comparator: ':',
        arg: {
          kind: 'Comparable',
          member: {
            value: { value: '*', quoted: false },
            fields: [],
          },
        },
      },
    } as unknown as ast.Term & { simple: ast.Restriction };

    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [
        { value: 'pixel', label: 'Pixel' },
        { value: '(Blank)', label: 'Blank' },
      ],
      [],
      () => {},
      [mockTerm],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    expect(category.isExcluded).toBe(true);
    expect(category.getSelectedOptions()).toEqual(['(Blank)']);
  });

  it('should select only exact-case option values and reject non-existent casing variants', () => {
    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [
        { value: 'MOCK-MODEL-TWO', label: 'MOCK-MODEL-TWO' },
        { value: 'mock-model-two', label: 'mock-model-two' },
        { value: 'repair_failed', label: 'Repair Failed' },
      ],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    expect(
      category.setSelectedOptions(['MOCK-MODEL-TWO', 'repair_failed']),
    ).toBeUndefined();
    expect(category.getSelectedOptions()).toEqual([
      'MOCK-MODEL-TWO',
      'repair_failed',
    ]);

    expect(category.setSelectedOptions(['mock-model-two'])).toBeUndefined();
    expect(category.getSelectedOptions()).toEqual(['mock-model-two']);
    expect(category.toAIP160()).toBe('(model = "mock-model-two")');

    expect(category.setSelectedOptions(['Mock-Model-Two'])).toBe(
      'Invalid option: Mock-Model-Two',
    );
    expect(category.getSelectedOptions()).toEqual([]);
  });

  it('should quote values containing colons', () => {
    const result = StringListFilterCategory.create(
      'Host Group',
      'host_group',
      [{ value: 'atc:crystalball', label: 'Crystalball' }],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    category.setSelectedOptions(['atc:crystalball']);
    expect(category.toAIP160()).toEqual('(host_group = "atc:crystalball")');
  });

  it('should quote values containing spaces', () => {
    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [{ value: 'pixel pro', label: 'Pixel Pro' }],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    category.setSelectedOptions(['pixel pro']);
    expect(category.toAIP160()).toEqual('(model = "pixel pro")');
  });

  it('should quote values containing parentheses', () => {
    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [{ value: 'pixel(gen1)', label: 'Pixel Gen1' }],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    category.setSelectedOptions(['pixel(gen1)']);
    expect(category.toAIP160()).toEqual('(model = "pixel(gen1)")');
  });

  it('should escape newlines and tabs in values when generating AIP-160', () => {
    const result = StringListFilterCategory.create(
      'Product Name',
      'product_name',
      [
        {
          value: 'Cable Matters \t\nUSB-C to Ethernet Adapter',
          label: 'Cable Matters',
        },
      ],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    category.setSelectedOptions([
      'Cable Matters \t\nUSB-C to Ethernet Adapter',
    ]);
    expect(category.toAIP160()).toEqual(
      '(product_name = "Cable Matters \\t\\nUSB-C to Ethernet Adapter")',
    );
  });

  it('should ignore unknown values', () => {
    const mockTerm = {
      kind: 'Term',
      negated: false,
      simple: {
        kind: 'Restriction',
        comparator: '=',
        arg: {
          kind: 'Comparable',
          member: {
            value: { value: 'unknown', quoted: false },
            fields: [],
          },
        },
      },
    } as unknown as ast.Term & { simple: ast.Restriction };

    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [{ value: 'pixel', label: 'Pixel' }],
      [],
      () => {},
      [mockTerm],
      '=',
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;
    expect(category.getOptions()['unknown']).toBeUndefined();
    expect(category.getSelectedOptions()).toEqual([]);
  });

  it('should return error in setSelectedOptions for unknown values', () => {
    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [{ value: 'pixel', label: 'Pixel' }],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    const error = category.setSelectedOptions(['unknown']);
    expect(error).toEqual('Invalid option: unknown');
  });

  it('should display "Select matches (count)" when filtered', () => {
    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [
        { value: 'pixel', label: 'Pixel' },
        { value: 'nexus', label: 'Nexus' },
      ],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    const element = category.render(
      'pix',
      () => {},
      () => {},
      () => {},
    );
    render(element);

    expect(screen.getByText('Select matches (1)')).toBeInTheDocument();
  });

  it('matches raw and sentence-case labels in search and selection', () => {
    const result = StringListFilterCategory.create(
      'Dut State',
      'labels."dut_state"',
      [
        { value: 'READY', label: 'Ready' },
        { value: 'NEEDS_REPAIR', label: 'Needs repair' },
        { value: 'NEEDS_MANUAL_REPAIR', label: 'Needs manual repair' },
      ],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    // Searching by raw enum name with underscore matches the sentence-case option
    expect(category.getChildrenSearchScore('NEEDS_REPAIR')).toBeGreaterThan(0);
    expect(category.getChildrenSearchScore('needs_repair')).toBeGreaterThan(0);
    expect(category.getChildrenSearchScore('Needs repair')).toBeGreaterThan(0);

    // Selecting by raw enum value emits raw AIP-160 value
    expect(category.setSelectedOptions(['NEEDS_REPAIR'])).toBeUndefined();
    expect(category.getSelectedOptions()).toEqual(['NEEDS_REPAIR']);
    expect(category.toAIP160()).toEqual(
      '(labels."dut_state" = "NEEDS_REPAIR")',
    );
  });

  it('should not crash when OptionComponent receives new options', () => {
    // 1. Create first category
    const result1 = StringListFilterCategory.create(
      'Model',
      'model',
      [{ value: 'pixel', label: 'Pixel' }],
      [],
      () => {},
      null,
    );
    expect(result1.isError).toBe(false);
    if (result1.isError) return;
    const cat1 = result1.value;

    const { rerender } = render(
      cat1.render(
        '',
        () => {},
        () => {},
        () => {},
      ),
    );

    // 2. Create second category with same key but new options (simulating an async update)
    const result2 = StringListFilterCategory.create(
      'Model',
      'model',
      [
        { value: 'pixel', label: 'Pixel' },
        { value: 'nexus', label: 'Nexus' },
      ],
      [],
      () => {},
      null,
    );
    expect(result2.isError).toBe(false);
    if (result2.isError) return;
    const cat2 = result2.value;

    // 3. Rerender with new category (react reuses OptionComponent)
    rerender(
      cat2.render(
        '',
        () => {},
        () => {},
        () => {},
      ),
    );

    // 4. Click Select All
    const selectAllButton = screen.getByText('Select All');
    selectAllButton.click();

    // 5. Click apply
    const applyButton = screen.getByText('Apply');
    applyButton.click();

    // 6. Access chip label (this should crash if bug is present)
    expect(() => cat2.getChipLabel()).not.toThrow();
  });

  it('should optimistically accept options from terms without warning when isLoading is true', () => {
    const term = {
      kind: 'Term' as const,
      negated: false,
      simple: {
        kind: 'Restriction' as const,
        comparator: '=' as const,
        comparable: {
          kind: 'Comparable' as const,
          member: {
            kind: 'Member' as const,
            value: { value: 'model', quoted: false },
            fields: [],
          },
        },
        arg: {
          kind: 'Comparable' as const,
          member: {
            kind: 'Member' as const,
            value: { value: 'volteer', quoted: true },
            fields: [],
          },
        },
      },
    } as unknown as ast.Term & { simple: ast.Restriction };

    const result = StringListFilterCategory.create(
      'Model',
      'model',
      [], // options still empty while loading
      [],
      () => {},
      [term],
      '=',
      true, // isLoading: true
    );

    expect(result.isError).toBe(false);
    if (result.isError) return;
    expect(result.warnings).toEqual([]);
    expect(result.value.getSelectedOptions()).toEqual(['volteer']);
    expect(result.value.toAIP160()).toBe('(model = "volteer")');
  });

  it('should pass isLoading from StringListFilterCategoryBuilder to create', () => {
    const builder = new StringListFilterCategoryBuilder()
      .setLabel('Model')
      .setOptions([])
      .setIsLoading(true);

    const term = {
      kind: 'Term' as const,
      negated: false,
      simple: {
        kind: 'Restriction' as const,
        comparator: '=' as const,
        comparable: {
          kind: 'Comparable' as const,
          member: {
            kind: 'Member' as const,
            value: { value: 'model', quoted: false },
            fields: [],
          },
        },
        arg: {
          kind: 'Comparable' as const,
          member: {
            kind: 'Member' as const,
            value: { value: 'brya', quoted: true },
            fields: [],
          },
        },
      },
    } as unknown as ast.Term & { simple: ast.Restriction };

    const result = builder.build('model', () => {}, [term]);
    expect(result.isError).toBe(false);
    if (result.isError) return;
    expect(result.warnings).toEqual([]);
    expect(result.value.getSelectedOptions()).toEqual(['brya']);
  });

  it('preserves unknown option values when allowUnknownOptions is enabled', () => {
    const builder = new StringListFilterCategoryBuilder()
      .setLabel('Cluster')
      .setOptions([{ label: 'presubmit', value: 'presubmit' }])
      .setAllowUnknownOptions(true);

    const term = {
      kind: 'Term' as const,
      negated: false,
      simple: {
        kind: 'Restriction' as const,
        comparator: '=' as const,
        comparable: {
          kind: 'Comparable' as const,
          member: {
            kind: 'Member' as const,
            value: { value: 'cluster', quoted: false },
            fields: [],
          },
        },
        arg: {
          kind: 'Comparable' as const,
          member: {
            kind: 'Member' as const,
            value: { value: 'removed_pool', quoted: true },
            fields: [],
          },
        },
      },
    } as unknown as ast.Term & { simple: ast.Restriction };

    const result = builder.build('cluster', () => {}, [term]);
    expect(result.isError).toBe(false);
    if (result.isError) return;
    expect(result.warnings).toEqual([]);
    expect(result.value.getSelectedOptions()).toEqual(['removed_pool']);
    expect(result.value.toAIP160()).toBe('(cluster = "removed_pool")');
  });

  it('inserts unknown selected options and clears isExcluded when allowUnknown is true', () => {
    const result = StringListFilterCategory.create(
      'Run Target',
      'run_target',
      [{ value: 'board-a', label: 'board-a' }],
      [],
      () => {},
      [],
    );
    expect(result.isError).toBe(false);
    if (result.isError) return;
    const category = result.value;

    category.isExcluded = true;
    expect(
      category.setSelectedOptions(['historical-board'], true, true),
    ).toBeUndefined();
    expect(category.isExcluded).toBe(false);
    expect(category.getSelectedOptions()).toEqual(['historical-board']);
    expect(category.toAIP160()).toBe('(run_target = "historical-board")');
  });
});
