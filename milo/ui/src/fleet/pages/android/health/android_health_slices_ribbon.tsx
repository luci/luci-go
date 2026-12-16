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

import { Alert } from '@mui/material';
import { useMemo } from 'react';

import { FilterBar } from '@/fleet/components/filter_dropdown/filter_bar';
import {
  SavedHealthSliceDialogCopy,
  SavedHealthSliceDraft,
} from '@/fleet/pages/chromeos/health/health_slice_dialog';
import { HealthSlicesRibbonShell } from '@/fleet/pages/chromeos/health/health_slices_card';
import { useSliceRibbonCrud } from '@/fleet/pages/chromeos/health/use_slice_ribbon_crud';
import { getErrorMessage } from '@/fleet/utils/errors';
import { AndroidPageWorkspace } from '@/fleet/workspaces';
import { AndroidHealthSlice } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { normalizeFilterForComparison } from './android_health_filters';
import { AndroidHealthSliceCard } from './android_health_slice_card';
import { useAndroidHealthFilterState } from './use_android_health_filters';
import { useAndroidHealthSlices } from './use_android_health_slices';

const MAX_SLICE_FILTER_LEN = 2000;

interface AndroidSliceDialogFilterBarProps {
  readonly workspace: AndroidPageWorkspace;
  readonly open: boolean;
  readonly filter: string;
  readonly onFilterChange: (nextFilter: string) => void;
}

const AndroidSliceDialogFilterBar = ({
  workspace,
  open,
  filter,
  onFilterChange,
}: AndroidSliceDialogFilterBarProps) => {
  const {
    filterCategoryDatas,
    isLoading: filtersLoading,
    warnings,
  } = useAndroidHealthFilterState(
    workspace,
    open ? filter : undefined,
    onFilterChange,
  );

  const searchPlaceholder =
    workspace === 'Pixel'
      ? 'Filter slice by run_target, lab_name, hostname...'
      : 'Filter slice by run_target, host_group, lab_name...';

  return (
    <>
      <FilterBar
        filterCategoryDatas={filterCategoryDatas}
        isLoading={filtersLoading}
        searchPlaceholder={searchPlaceholder}
        disableShortcut
      />
      {warnings.length > 0 && (
        <Alert severity="warning" sx={{ mt: 1.5 }}>
          {warnings.join(' ')}
        </Alert>
      )}
    </>
  );
};

const toAndroidSlicePayload = (
  draft: SavedHealthSliceDraft,
): Partial<AndroidHealthSlice> => draft;

export interface AndroidHealthSlicesRibbonProps {
  readonly workspace: AndroidPageWorkspace;
  readonly globalFilter: string;
  readonly defaultSliceId: string | null;
  readonly setDefaultSliceId: (id: string | null) => void;
  readonly onSelectSlice: (slice: AndroidHealthSlice) => void;
}

export const AndroidHealthSlicesRibbon = ({
  workspace,
  globalFilter,
  defaultSliceId,
  setDefaultSliceId,
  onSelectSlice,
}: AndroidHealthSlicesRibbonProps) => {
  const {
    slicesQuery,
    createSliceMutation,
    updateSliceMutation,
    deleteSliceMutation,
    reorderSlicesMutation,
  } = useAndroidHealthSlices(workspace);

  const serverSlices = useMemo(
    () => slicesQuery.data?.healthSlices ?? [],
    [slicesQuery.data],
  );

  const normalizedGlobal = useMemo(
    () => normalizeFilterForComparison(globalFilter),
    [globalFilter],
  );

  const crud = useSliceRibbonCrud({
    createSliceMutation,
    updateSliceMutation,
    deleteSliceMutation,
    reorderSlicesMutation,
    toSavePayload: toAndroidSlicePayload,
  });

  const dialogCopy = useMemo<Partial<SavedHealthSliceDialogCopy>>(
    () => ({
      titlePlaceholder:
        workspace === 'Pixel'
          ? 'e.g. Pixel presubmit'
          : 'e.g. Android presubmit',
      note:
        `Note: Slice filters combine with any active global Filter Bar criteria at ` +
        `the top of the page. Leave empty to match the entire ${workspace} workspace.`,
    }),
    [workspace],
  );

  return (
    <HealthSlicesRibbonShell
      testId="android-health-slices-ribbon"
      serverSlices={serverSlices}
      hasLoaded={Boolean(slicesQuery.data)}
      isPending={slicesQuery.isPending}
      isError={slicesQuery.isError}
      loadErrorMessage={
        slicesQuery.isError
          ? getErrorMessage(slicesQuery.error, 'loading saved health slices')
          : undefined
      }
      defaultSliceId={defaultSliceId}
      setDefaultSliceId={setDefaultSliceId}
      onSelectSlice={onSelectSlice}
      {...crud}
      dialogCopy={dialogCopy}
      maxFilterLength={MAX_SLICE_FILTER_LEN}
      showNameCounter
      renderDialogFilterBar={({ open, filter, onFilterChange }) => (
        <AndroidSliceDialogFilterBar
          workspace={workspace}
          open={open}
          filter={filter}
          onFilterChange={onFilterChange}
        />
      )}
      renderCard={(cardProps) => (
        <AndroidHealthSliceCard
          key={cardProps.slice.id}
          workspace={workspace}
          globalFilter={globalFilter}
          isActive={
            normalizeFilterForComparison(cardProps.slice.filter) ===
            normalizedGlobal
          }
          {...cardProps}
        />
      )}
    />
  );
};
