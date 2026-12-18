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

import { useImperativeHandle, useRef, useState } from 'react';

import * as ast from '@/fleet/utils/aip160/ast/ast';

import {
  DurationRangeFilter,
  DurationRangeFilterValue,
} from '../filter_dropdown/duration_range_filter';
import { OptionComponentHandle } from '../filter_dropdown/filter_dropdown';
import { Footer } from '../options_dropdown/footer';

import { filterDropdownKeyDown } from './filter_dropdown_keydown';
import {
  BuildResult,
  FilterCategory,
  FilterCategoryBuilder,
} from './use_filters';

/**
 * Formats a duration in minutes into a compact human-readable label using
 * hours and minutes (e.g. `0m`, `45m`, `2h`, `2h 30m`).
 */
export const formatDurationMinutes = (totalMinutes: number): string => {
  const rounded = Math.max(0, Math.round(totalMinutes));
  const hours = Math.floor(rounded / 60);
  const minutes = rounded % 60;
  if (hours === 0) {
    return `${minutes}m`;
  }
  if (minutes === 0) {
    return `${hours}h`;
  }
  return `${hours}h ${minutes}m`;
};

export class DurationRangeFilterCategory implements FilterCategory {
  public value: DurationRangeFilterValue;
  public label: string;
  public key: string;
  public helperText?: string;
  private reRender: () => void;

  private constructor(
    label: string,
    key: string,
    value: DurationRangeFilterValue,
    reRender: (newFilter: DurationRangeFilterCategory) => void,
    helperText?: string,
  ) {
    this.label = label;
    this.key = key;
    this.value = value;
    this.helperText = helperText;
    this.reRender = () => {
      reRender(this);
    };
  }

  public static create(
    label: string,
    key: string,
    reRender: (newFilter: DurationRangeFilterCategory) => void,
    terms: (ast.Term & { simple: ast.Restriction })[] | null,
    helperText?: string,
  ): BuildResult<DurationRangeFilterCategory> {
    const value: DurationRangeFilterValue = {};
    const warnings: string[] = [];

    if (terms !== null) {
      for (const term of terms) {
        if (term.negated) {
          warnings.push('Negated duration filters are not supported');
          continue;
        }
        if (term.simple.arg?.kind !== 'Comparable') {
          warnings.push('Unsupported duration filter value');
          continue;
        }
        const valStr = ast.memberToString(term.simple.arg.member);
        const num = parseFloat(valStr);
        if (Number.isNaN(num) || num < 0) {
          warnings.push(`Invalid duration value "${valStr}"`);
          continue;
        }

        const comparator = term.simple.comparator;
        if (comparator === '>=') {
          value.minMinutes = Math.round(num);
        } else if (comparator === '<=') {
          value.maxMinutes = Math.round(num);
        } else if (comparator === '=') {
          const rounded = Math.round(num);
          value.minMinutes = rounded;
          value.maxMinutes = rounded;
        } else {
          warnings.push(`Unsupported comparator "${comparator}" for duration`);
        }
      }
    }

    const filter = new DurationRangeFilterCategory(
      label,
      key,
      value,
      reRender,
      helperText,
    );
    return { isError: false, value: filter, warnings };
  }

  public setReRender(reRender: (newFilter: FilterCategory) => void) {
    this.reRender = () => {
      reRender(this);
    };
  }

  public toAIP160(): string {
    const parts: string[] = [];
    const safeKey = this.key.trim();
    if (this.value.minMinutes !== undefined) {
      parts.push(`${safeKey} >= ${this.value.minMinutes}`);
    }
    if (this.value.maxMinutes !== undefined) {
      parts.push(`${safeKey} <= ${this.value.maxMinutes}`);
    }
    return parts.join(' AND ');
  }

  public render(
    _childrenSearchQuery: string,
    _onNavigateUp: (e: React.KeyboardEvent) => void,
    onApply: () => void,
    onClose: () => void,
    ref?: React.Ref<OptionComponentHandle>,
  ) {
    return (
      <DurationRangeOptionComponent
        key={'duration_range_filter' + this.key}
        value={this.value}
        helperText={this.helperText}
        onApply={(newValue) => {
          this.value = newValue;
          onApply();
          this.reRender();
        }}
        onClose={onClose}
        ref={ref}
      />
    );
  }

  public getChipLabel() {
    const { minMinutes, maxMinutes } = this.value;
    if (minMinutes !== undefined && maxMinutes !== undefined) {
      if (minMinutes === maxMinutes) {
        return `${this.label} = ${formatDurationMinutes(minMinutes)}`;
      }
      return `${formatDurationMinutes(minMinutes)} <= ${this.label} <= ${formatDurationMinutes(maxMinutes)}`;
    }
    if (minMinutes !== undefined) {
      return `${this.label} >= ${formatDurationMinutes(minMinutes)}`;
    }
    if (maxMinutes !== undefined) {
      return `${this.label} <= ${formatDurationMinutes(maxMinutes)}`;
    }
    return this.label;
  }

  public isActive() {
    return (
      this.value.minMinutes !== undefined || this.value.maxMinutes !== undefined
    );
  }

  public clear() {
    this.value = {};
    this.reRender();
  }

  public getChildrenSearchScore(_searchQuery: string) {
    return 0;
  }
}

const DurationRangeOptionComponent = function DurationRangeOptionComponent({
  value,
  helperText,
  onApply,
  onClose,
  ref,
}: {
  value: DurationRangeFilterValue;
  helperText?: string;
  onApply: (value: DurationRangeFilterValue) => void;
  onClose: () => void;
  ref?: React.Ref<unknown>;
}) {
  const [tempValue, setTempValue] = useState(value);
  const [isValid, setIsValid] = useState(true);
  const innerRef = useRef<OptionComponentHandle>(null);

  useImperativeHandle(ref, () => ({
    focus: () => {
      innerRef.current?.focus();
    },
  }));

  const handleApply = () => {
    if (!isValid) {
      return;
    }
    onApply(tempValue);
  };

  return (
    <div
      role="presentation"
      onKeyDown={(e) => {
        filterDropdownKeyDown(e, handleApply, onClose);
      }}
    >
      <DurationRangeFilter
        ref={innerRef}
        value={tempValue}
        onChange={setTempValue}
        onValidityChange={setIsValid}
        helperText={helperText}
      />
      <Footer
        onCancelClick={onClose}
        onApplyClick={handleApply}
        applyDisabled={!isValid}
      />
    </div>
  );
};

export class DurationRangeFilterCategoryBuilder
  implements FilterCategoryBuilder<DurationRangeFilterCategory>
{
  public label: string | undefined;
  public helperText: string | undefined;

  constructor() {}

  public setLabel(label: string) {
    this.label = label;
    return this;
  }

  public setHelperText(helperText: string | undefined) {
    this.helperText = helperText;
    return this;
  }

  public isFilledIn(): boolean {
    return this.label !== undefined;
  }

  public build(
    key: string,
    reRender: (newFilter: DurationRangeFilterCategory) => void,
    terms: (ast.Term & { simple: ast.Restriction })[] | null,
  ): BuildResult<DurationRangeFilterCategory> {
    if (this.label === undefined) {
      return {
        isError: true,
        error: 'DurationRangeFilterCategoryBuilder is not filled in',
      };
    }

    return DurationRangeFilterCategory.create(
      this.label,
      key,
      reRender,
      terms,
      this.helperText,
    );
  }
}
