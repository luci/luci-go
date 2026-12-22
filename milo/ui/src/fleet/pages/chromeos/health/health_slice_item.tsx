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

import { DragEvent, MouseEvent, useMemo } from 'react';

import { healthToDeviceFilter } from '@/fleet/adapters/filter_adapters';
import {
  HealthSliceCardShell,
  HealthSliceMetricBody,
} from '@/fleet/components/health/health_slice_card_shell';
import { FILTERS_PARAM_KEY } from '@/fleet/constants/param_keys';
import { combineAipFiltersWithParentheses } from '@/fleet/utils/search_param';
import { HealthSlice } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { BaselineChip } from './baseline_chip';
import { useChromeOsHealthSnapshot } from './use_chromeos_health_snapshot';

export interface HealthSliceItemProps {
  readonly slice: HealthSlice;
  readonly globalFilter?: string;
  readonly isSelected?: boolean;
  readonly isDefault?: boolean;
  readonly isMenuOpen?: boolean;
  readonly isDragging?: boolean;
  readonly isDragOver?: boolean;
  readonly isAnyDragging?: boolean;
  readonly onSelect?: (slice: HealthSlice) => void;
  readonly onOpenMenu: (
    event: MouseEvent<HTMLElement>,
    slice: HealthSlice,
  ) => void;
  readonly onDragStart?: (
    slice: HealthSlice,
    e: DragEvent<HTMLDivElement>,
  ) => void;
  readonly onDragOver?: (
    slice: HealthSlice,
    e: DragEvent<HTMLDivElement>,
  ) => void;
  readonly onDragEnter?: (
    slice: HealthSlice,
    e: DragEvent<HTMLDivElement>,
  ) => void;
  readonly onDragLeave?: (
    slice: HealthSlice,
    e: DragEvent<HTMLDivElement>,
  ) => void;
  readonly onDrop?: (slice: HealthSlice, e: DragEvent<HTMLDivElement>) => void;
  readonly onDragEnd?: (e: DragEvent<HTMLDivElement>) => void;
  readonly testId?: string;
}

export const HealthSliceItem = ({
  slice,
  globalFilter,
  isSelected: explicitIsSelected,
  isDefault = false,
  isMenuOpen = false,
  isDragging = false,
  isDragOver = false,
  isAnyDragging = false,
  onSelect,
  onOpenMenu,
  onDragStart,
  onDragOver,
  onDragEnter,
  onDragLeave,
  onDrop,
  onDragEnd,
  testId,
}: HealthSliceItemProps) => {
  const sliceFilter = slice.filter;
  const effectiveFilter = useMemo(
    () => combineAipFiltersWithParentheses(globalFilter, sliceFilter),
    [globalFilter, sliceFilter],
  );

  const isSelected = useMemo(() => {
    if (explicitIsSelected !== undefined) return explicitIsSelected;
    return (globalFilter ?? '').trim() === (sliceFilter ?? '').trim();
  }, [explicitIsSelected, globalFilter, sliceFilter]);

  const { pct, isAvailability, breakdownViewModel, isLoading, isError } =
    useChromeOsHealthSnapshot({
      filter: effectiveFilter,
      title: slice.name,
    });

  const deviceListUrl = `/ui/fleet/p/chromeos/devices${
    effectiveFilter
      ? `?${FILTERS_PARAM_KEY}=${encodeURIComponent(healthToDeviceFilter(effectiveFilter))}`
      : ''
  }`;

  return (
    <HealthSliceCardShell
      slice={slice}
      testId={testId ?? `health-slice-item-${slice.id}`}
      isSelected={isSelected}
      isDefault={isDefault}
      isMenuOpen={isMenuOpen}
      isDragging={isDragging}
      isDragOver={isDragOver}
      isAnyDragging={isAnyDragging}
      deviceListUrl={deviceListUrl}
      openDevicesInNewTab
      titleBadge={
        <BaselineChip
          isAvailability={isAvailability}
          testId={`slice-baseline-chip-${slice.id}`}
        />
      }
      onSelect={onSelect}
      onOpenMenu={onOpenMenu}
      onDragStart={onDragStart}
      onDragOver={onDragOver}
      onDragEnter={onDragEnter}
      onDragLeave={onDragLeave}
      onDrop={onDrop}
      onDragEnd={onDragEnd}
    >
      <HealthSliceMetricBody
        sliceId={slice.id}
        pct={pct}
        metricLabel={isAvailability ? 'Availability' : 'Health'}
        isLoading={isLoading}
        isError={isError}
        viewModel={breakdownViewModel}
        hasPopoverData={breakdownViewModel.total > 0 || pct !== undefined}
        barTestId={`slice-health-bar-${slice.id}`}
      />
    </HealthSliceCardShell>
  );
};
