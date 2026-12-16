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

import { useMemo } from 'react';

import { SavedHealthSliceDraft } from '@/fleet/components/health/health_slice_dialog';
import { HealthSlicesRibbonShell } from '@/fleet/components/health/health_slices_ribbon_shell';
import { useSliceRibbonCrud } from '@/fleet/components/health/use_slice_ribbon_crud';
import { HealthSlice } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { HealthFilterBar } from './health_filter_bar';
import { HealthSliceItem } from './health_slice_item';
import { useDefaultSlice, useHealthSlices } from './use_health_slices';

export interface HealthSlicesCardProps {
  /** The active AIP-160 filter expression from the global Filter Bar. */
  readonly globalFilter?: string;
  /** Callback fired when a slice is clicked to filter the entire dashboard. */
  readonly onSelectSlice?: (slice: HealthSlice) => void;
}

const toChromeOSSlicePayload = (
  draft: SavedHealthSliceDraft,
  isEditing: boolean,
): HealthSlice =>
  HealthSlice.fromPartial({
    id: isEditing ? draft.id : undefined,
    name: draft.name,
    filter: draft.filter,
  });

export const HealthSlicesCard = ({
  globalFilter = '',
  onSelectSlice,
}: HealthSlicesCardProps) => {
  const {
    slicesQuery,
    createSliceMutation,
    updateSliceMutation,
    deleteSliceMutation,
    reorderSlicesMutation,
  } = useHealthSlices();
  const serverSlices = useMemo(
    () => slicesQuery.data?.healthSlices ?? [],
    [slicesQuery.data],
  );
  const { defaultSliceId, setDefaultSliceId } = useDefaultSlice();

  const crud = useSliceRibbonCrud({
    createSliceMutation,
    updateSliceMutation,
    deleteSliceMutation,
    reorderSlicesMutation,
    toSavePayload: toChromeOSSlicePayload,
  });

  return (
    <HealthSlicesRibbonShell
      testId="health-slices-card"
      serverSlices={serverSlices}
      hasLoaded={Boolean(slicesQuery.data?.healthSlices)}
      isPending={slicesQuery.isPending}
      isError={slicesQuery.isError}
      loadErrorMessage={
        slicesQuery.error
          ? `Failed to load health slices: ${slicesQuery.error.message}`
          : undefined
      }
      defaultSliceId={defaultSliceId}
      setDefaultSliceId={setDefaultSliceId}
      onSelectSlice={onSelectSlice}
      {...crud}
      renderDialogFilterBar={({ open, filter, onFilterChange }) => (
        <HealthFilterBar
          aip160={open ? filter : undefined}
          onFilterChange={onFilterChange}
          searchPlaceholder="Filter slice by model, pool, board..."
          disableShortcut
        />
      )}
      renderCard={(cardProps) => (
        <HealthSliceItem
          key={cardProps.slice.id}
          testId={`health-slice-item-${cardProps.slice.id}`}
          globalFilter={globalFilter}
          isSelected={globalFilter.trim() === cardProps.slice.filter.trim()}
          {...cardProps}
        />
      )}
    />
  );
};

export const HealthSlicesRibbon = HealthSlicesCard;
