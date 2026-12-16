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

import { MouseEvent, useMemo } from 'react';

import {
  HealthSliceCardShell,
  HealthSliceMetricBody,
} from '@/fleet/pages/chromeos/health/health_slice_card_shell';
import { combineAipFiltersWithParentheses } from '@/fleet/utils/search_param';
import { AndroidPageWorkspace } from '@/fleet/workspaces';
import {
  AndroidHealthSlice,
  AndroidUtilizationGrouping,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { buildAndroidHealthBreakdownViewModel } from './android_health_breakdown';
import { buildAndroidDevicesDrilldownUrl } from './android_health_filters';
import { useAndroidUtilizationTrends } from './use_android_utilization_trends';
import { summarizeAndroidHealthSnapshot } from './utilization_metrics';

export interface AndroidHealthSliceCardProps {
  readonly workspace: AndroidPageWorkspace;
  readonly slice: AndroidHealthSlice;
  readonly globalFilter: string;
  readonly isActive: boolean;
  readonly isDefault: boolean;
  readonly isMenuOpen?: boolean;
  readonly isDragging: boolean;
  readonly isDragOver: boolean;
  readonly isAnyDragging?: boolean;
  readonly onSelect: (slice: AndroidHealthSlice) => void;
  readonly onOpenMenu: (
    event: MouseEvent<HTMLElement>,
    slice: AndroidHealthSlice,
  ) => void;
  readonly onDragStart: (slice: AndroidHealthSlice) => void;
  readonly onDragOver: (slice: AndroidHealthSlice) => void;
  readonly onDragEnter: (slice: AndroidHealthSlice) => void;
  readonly onDragLeave: (slice: AndroidHealthSlice) => void;
  readonly onDrop: (slice: AndroidHealthSlice) => void;
  readonly onDragEnd: () => void;
}

export const AndroidHealthSliceCard = ({
  workspace,
  slice,
  globalFilter,
  isActive,
  isDefault,
  isMenuOpen = false,
  isDragging,
  isDragOver,
  isAnyDragging = false,
  onSelect,
  onOpenMenu,
  onDragStart,
  onDragOver,
  onDragEnter,
  onDragLeave,
  onDrop,
  onDragEnd,
}: AndroidHealthSliceCardProps) => {
  const effectiveFilter = useMemo(
    () => combineAipFiltersWithParentheses(globalFilter, slice.filter),
    [globalFilter, slice.filter],
  );

  const trendsQuery = useAndroidUtilizationTrends({
    workspace,
    grouping: AndroidUtilizationGrouping.ANDROID_UTILIZATION_GROUPING_OVERALL,
    filter: effectiveFilter,
  });

  const snapshot = useMemo(() => {
    const overallPoints = trendsQuery.data?.series?.[0]?.points ?? [];
    return summarizeAndroidHealthSnapshot(overallPoints);
  }, [trendsQuery.data]);

  const pct = useMemo(() => {
    if (!snapshot.hasData || snapshot.healthPct === undefined) return undefined;
    return snapshot.healthPct * 100;
  }, [snapshot.hasData, snapshot.healthPct]);

  const breakdownViewModel = useMemo(
    () =>
      buildAndroidHealthBreakdownViewModel({
        workspace,
        title: slice.name,
        globalFilter: effectiveFilter,
        snapshot,
      }),
    [workspace, slice.name, effectiveFilter, snapshot],
  );

  const devicesUrl = useMemo(
    () =>
      buildAndroidDevicesDrilldownUrl(workspace, {
        globalFilter: effectiveFilter,
      }),
    [workspace, effectiveFilter],
  );

  return (
    <HealthSliceCardShell
      slice={slice}
      testId={`android-health-slice-card-${slice.id}`}
      isSelected={isActive}
      isDefault={isDefault}
      isMenuOpen={isMenuOpen}
      isDragging={isDragging}
      isDragOver={isDragOver}
      isAnyDragging={isAnyDragging}
      deviceListUrl={devicesUrl}
      openDevicesInNewTab
      openDevicesTitle="Open matching devices"
      menuAriaLabel={`Slice actions for ${slice.name}`}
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
        metricLabel="Health"
        isLoading={trendsQuery.isPending}
        isError={trendsQuery.isError}
        errorLabel="Failed to load utilization"
        viewModel={breakdownViewModel}
        popoverTestId={`android-slice-popover-${slice.id}`}
        barTestId={`slice-health-bar-${slice.id}`}
      />
    </HealthSliceCardShell>
  );
};
