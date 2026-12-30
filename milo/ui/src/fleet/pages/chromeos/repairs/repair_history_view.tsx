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

import ArrowBackIcon from '@mui/icons-material/ArrowBack';
import { Alert, Box, Button, Typography } from '@mui/material';
import { MaterialReactTable, MRT_ColumnDef } from 'material-react-table';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { useLocation, useNavigate } from 'react-router';

import { RecoverableErrorBoundary } from '@/common/components/error_handling';
import {
  emptyPageTokenUpdater,
  usePagerContext,
} from '@/common/components/params_pager';
import { labelValuesToString } from '@/fleet/components/device_table/dimensions';
import { EllipsisTooltip } from '@/fleet/components/ellipsis_tooltip';
import { FleetBottomToolbar } from '@/fleet/components/fc_data_table/fleet_bottom_toolbar';
import {
  FC_TableOptions,
  useFCDataTable,
} from '@/fleet/components/fc_data_table/use_fc_data_table';
import { FilterBar } from '@/fleet/components/filter_dropdown/filter_bar';
import { DateFilterCategoryDataBuilder } from '@/fleet/components/filters/date_filter';
import { StringListFilterCategoryBuilder } from '@/fleet/components/filters/string_list_filter';
import { useFilters } from '@/fleet/components/filters/use_filters';
import { LoggedInBoundary } from '@/fleet/components/logged_in_boundary';
import { AssigneeCell } from '@/fleet/components/repair_queue/assignee_cell';
import { HealthPairCell } from '@/fleet/components/repair_queue/health_metric_cell';
import { RepairActionsCell } from '@/fleet/components/repair_queue/repair_actions_cell';
import { formatPoints } from '@/fleet/components/repair_queue/utils';
import { renderCellWithLink } from '@/fleet/components/table/cell_with_link';
import {
  CHROMEOS_PLATFORM,
  generateChromeOsDeviceDetailsURL,
  generateRepairsURL,
  platformToURL,
  WORKFORCE_SUBROUTE,
} from '@/fleet/constants/paths';
import { useCurrentPlatform } from '@/fleet/hooks/usePlatform';
import { usePager } from '@/fleet/hooks/use_pager';
import { FleetHelmet } from '@/fleet/layouts/fleet_helmet';
import { formatDutStateLabel } from '@/fleet/pages/device_list_page/chromeos/dut_state';
import { DutStateCell } from '@/fleet/pages/device_list_page/chromeos/dut_state_cell';
import { useChromeOSFields } from '@/fleet/pages/device_list_page/chromeos/use_chromeos_available_columns';
import { fleetColors, fontSizes, iconSizes } from '@/fleet/theme/tokens';
import { FC_CellProps } from '@/fleet/types/table';
import { prettyDateTime, prettySeconds } from '@/fleet/utils/dates';
import { getErrorMessage } from '@/fleet/utils/errors';
import { WarningNotifications } from '@/fleet/utils/use_warnings';
import { TrackLeafRoutePageView } from '@/generic_libs/components/google_analytics';
import {
  ListRepairHistoryRequest,
  RepairHistoryItem,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { LabSelector } from './lab_selector';
import { PeripheralsCell } from './peripheral_state_indicator';
import { useRepairHistory } from './use_repair_history';
import { buildRepairLabQuery, useRepairLab } from './use_repair_lab';

const EMPTY_HISTORY_ITEMS: readonly RepairHistoryItem[] = [];
const getRepairHistoryRowId = (row: RepairHistoryItem) => row.id;

const DeviceIdCell = renderCellWithLink<RepairHistoryItem>({
  linkGenerator: (value) => generateChromeOsDeviceDetailsURL(value.trim()),
  newTab: true,
  emptyFallback: <EllipsisTooltip>-</EllipsisTooltip>,
});

function computeDurationSeconds(item: RepairHistoryItem): number | null {
  const closedMs = item.closedAt ? new Date(item.closedAt).getTime() : NaN;
  const startIso = item.claimedAt || item.createdAt;
  const startMs = startIso ? new Date(startIso).getTime() : NaN;
  if (Number.isNaN(closedMs) || Number.isNaN(startMs)) {
    return null;
  }
  return Math.max(0, Math.round((closedMs - startMs) / 1000));
}

export function RepairHistoryView() {
  const location = useLocation();
  const navigate = useNavigate();
  const currentPlatform = useCurrentPlatform();
  const { lab, isPending: isLabPending, searchParamKey } = useRepairLab();
  const locationReturnTo =
    typeof location.state === 'object' &&
    location.state !== null &&
    'returnTo' in location.state &&
    typeof location.state.returnTo === 'string' &&
    location.state.returnTo.startsWith('/')
      ? location.state.returnTo
      : undefined;
  const initialReturnToRef = useRef(locationReturnTo);
  const returnTo = locationReturnTo ?? initialReturnToRef.current;
  const isReturningToWorkforce = Boolean(
    returnTo?.split('?')[0].endsWith(`/${WORKFORCE_SUBROUTE}`),
  );
  const pagerCtx = usePagerContext({
    pageSizeOptions: [25, 50, 100],
    defaultPageSize: 50,
  });
  const { pageSize, pageToken } = usePager(pagerCtx);
  const { getValues, isLoading: isFieldsLoading } = useChromeOSFields();

  const [knownOptions, setKnownOptions] = useState<{
    devices: string[];
    models: string[];
    pools: string[];
    assignees: string[];
    states: string[];
  }>({
    devices: [],
    models: [],
    pools: [],
    assignees: [],
    states: [],
  });

  const filterCategoryBuilders = useMemo(() => {
    const mergeSorted = (
      base: readonly string[],
      extra: readonly string[],
    ): string[] => Array.from(new Set([...base, ...extra])).sort();
    const toOpts = (vals: string[], labelFn?: (v: string) => string) =>
      vals.map((v) => ({ value: v, label: labelFn ? labelFn(v) : v }));

    return {
      device_id: new StringListFilterCategoryBuilder()
        .setLabel('Device ID')
        .setOptions(toOpts(mergeSorted(getValues('id'), knownOptions.devices)))
        .setIsLoading(isFieldsLoading)
        .setAllowUnknownOptions(true),
      model: new StringListFilterCategoryBuilder()
        .setLabel('Model')
        .setOptions(
          toOpts(mergeSorted(getValues('label-model'), knownOptions.models)),
        )
        .setIsLoading(isFieldsLoading)
        .setAllowUnknownOptions(true),
      pools: new StringListFilterCategoryBuilder()
        .setLabel('Pool')
        .setOptions(
          toOpts(mergeSorted(getValues('label-pool'), knownOptions.pools)),
        )
        .setIsLoading(isFieldsLoading)
        .setAllowUnknownOptions(true),
      claimed_by: new StringListFilterCategoryBuilder()
        .setLabel('Assignee')
        .setOptions(
          toOpts(knownOptions.assignees, (v) => v.replace(/^user:/, '')),
        )
        .setAllowUnknownOptions(true),
      dut_state: new StringListFilterCategoryBuilder()
        .setLabel('State')
        .setOptions(
          toOpts(
            mergeSorted(getValues('dut_state'), knownOptions.states),
            (v) => formatDutStateLabel(v.toUpperCase()),
          ),
        )
        .setIsLoading(isFieldsLoading)
        .setAllowUnknownOptions(true),
      closed_at: new DateFilterCategoryDataBuilder()
        .setLabel('Closed')
        .disableFuture(),
    };
  }, [getValues, isFieldsLoading, knownOptions]);

  const handleFilterChange = useCallback(
    (searchParams: URLSearchParams) =>
      emptyPageTokenUpdater(pagerCtx)(searchParams),
    [pagerCtx],
  );

  const { filterValues, aip160, warnings } = useFilters(
    filterCategoryBuilders,
    {
      onFilterChange: handleFilterChange,
    },
  );
  const filterString = aip160();

  const request = useMemo(
    () =>
      ListRepairHistoryRequest.fromPartial({
        pageSize,
        pageToken,
        filter: filterString,
        siteId: lab,
      }),
    [pageSize, pageToken, filterString, lab],
  );

  const historyQuery = useRepairHistory(request, { enabled: !isLabPending });
  const items = historyQuery.data?.items ?? EMPTY_HISTORY_ITEMS;
  const totalSize = historyQuery.data?.totalSize ?? 0;
  const nextPageToken = historyQuery.data?.nextPageToken ?? '';

  useEffect(() => {
    if (items.length === 0) return;
    setKnownOptions((prev) => {
      const devices = new Set(prev.devices);
      const models = new Set(prev.models);
      const pools = new Set(prev.pools);
      const assignees = new Set(prev.assignees);
      const states = new Set(prev.states);
      let changed = false;

      const add = (set: Set<string>, v?: string) => {
        if (v && !set.has(v)) {
          set.add(v);
          changed = true;
        }
      };

      for (const item of items) {
        add(devices, item.deviceId);
        add(models, item.model);
        for (const p of item.pools) add(pools, p);
        add(assignees, item.claimedBy);
        add(states, item.dutState);
      }

      if (!changed) return prev;
      return {
        devices: Array.from(devices).sort(),
        models: Array.from(models).sort(),
        pools: Array.from(pools).sort(),
        assignees: Array.from(assignees).sort(),
        states: Array.from(states).sort(),
      };
    });
  }, [items]);

  const filterCategoryDatas = useMemo(
    () => (filterValues ? Object.values(filterValues) : []),
    [filterValues],
  );

  const columns = useMemo<MRT_ColumnDef<RepairHistoryItem>[]>(
    () => [
      {
        id: 'id',
        header: 'ID',
        size: 190,
        accessorFn: (row) => row.deviceId || '',
        Cell: DeviceIdCell,
      },
      {
        id: 'pool',
        header: 'Pool',
        size: 140,
        accessorFn: (row) => labelValuesToString(row.pools || []),
        Cell: ({ cell }: FC_CellProps<RepairHistoryItem>) => (
          <EllipsisTooltip>{cell.getValue<string>() || '-'}</EllipsisTooltip>
        ),
      },
      {
        id: 'model',
        header: 'Model',
        size: 110,
        accessorKey: 'model',
        Cell: ({ cell }: FC_CellProps<RepairHistoryItem>) => (
          <EllipsisTooltip>{cell.getValue<string>() || '-'}</EllipsisTooltip>
        ),
      },
      {
        id: 'dut_state',
        header: 'State',
        size: 160,
        accessorKey: 'dutState',
        Cell: ({ row }: FC_CellProps<RepairHistoryItem>) => (
          <DutStateCell state={row.original.dutState} />
        ),
      },
      {
        id: 'assignee',
        header: 'Assignee',
        size: 80,
        muiTableHeadCellProps: { align: 'center' },
        muiTableBodyCellProps: { align: 'center' },
        accessorKey: 'claimedBy',
        Cell: ({ row }: FC_CellProps<RepairHistoryItem>) => (
          <AssigneeCell claimedBy={row.original.claimedBy} readOnly />
        ),
      },
      {
        id: 'peripherals',
        header: 'Peripherals',
        size: 120,
        Cell: ({ row }: FC_CellProps<RepairHistoryItem>) => (
          <PeripheralsCell
            wifiState={row.original.wifiState}
            bluetoothState={row.original.bluetoothState}
            servoState={row.original.servoState}
            chameleonState={row.original.chameleonState}
            audioboxJackpluggerState={row.original.audioboxJackpluggerState}
          />
        ),
      },
      {
        id: 'repair_actions',
        header: 'Repair Actions',
        size: 140,
        Cell: ({ row }: FC_CellProps<RepairHistoryItem>) => (
          <RepairActionsCell row={row.original} />
        ),
      },
      {
        id: 'pool_model_health',
        header: 'Pool / Model Health',
        size: 150,
        Cell: ({ row }: FC_CellProps<RepairHistoryItem>) => (
          <HealthPairCell
            primaryLabel="Pool"
            primaryHealthPct={row.original.poolHealthPct}
            secondaryLabel="Model"
            secondaryHealthPct={row.original.modelHealthPct}
          />
        ),
      },
      {
        id: 'priority_score',
        header: 'Priority Score',
        size: 120,
        accessorFn: (row) => Number(row.historicalPriorityScore || 0),
        Cell: ({ row }: FC_CellProps<RepairHistoryItem>) => (
          <Typography
            component="span"
            variant="body2"
            sx={{ fontSize: fontSizes.label, fontWeight: 600 }}
          >
            {formatPoints(row.original.historicalPriorityScore || '0')}
          </Typography>
        ),
      },
      {
        id: 'duration',
        header: 'Duration',
        size: 120,
        accessorFn: (row) => computeDurationSeconds(row),
        Cell: ({ row }: FC_CellProps<RepairHistoryItem>) => {
          const durationSeconds = computeDurationSeconds(row.original);
          return (
            <EllipsisTooltip>
              {durationSeconds === null ? '-' : prettySeconds(durationSeconds)}
            </EllipsisTooltip>
          );
        },
      },
      {
        id: 'closed_at',
        header: 'Closed',
        size: 180,
        accessorKey: 'closedAt',
        Cell: ({ row }: FC_CellProps<RepairHistoryItem>) => (
          <EllipsisTooltip>
            {prettyDateTime(row.original.closedAt) || '-'}
          </EllipsisTooltip>
        ),
      },
    ],
    [],
  );

  const tableOptions: FC_TableOptions<RepairHistoryItem> = useMemo(
    () => ({
      columns,
      data: items,
      enableRowSelection: false,
      enableColumnActions: false,
      enableHiding: false,
      defaultColumn: {
        enableColumnActions: false,
        enableColumnFilter: false,
        enableHiding: false,
      },
      positionToolbarAlertBanner: 'none',
      renderBottomToolbarCustomActions: ({ table }) => (
        <FleetBottomToolbar
          table={table}
          totalSize={totalSize}
          nextPageToken={nextPageToken}
          pagerCtx={pagerCtx}
        />
      ),
      getRowId: getRepairHistoryRowId,
      enableSorting: false,
      enablePagination: false,
      enableTopToolbar: false,
      manualPagination: true,
      state: {
        isLoading: historyQuery.isPending && !historyQuery.isPlaceholderData,
        showProgressBars: historyQuery.isFetching,
      },
      renderEmptyRowsFallback: () => (
        <Box sx={{ py: 6, textAlign: 'center' }}>
          <Typography variant="body2" sx={{ color: fleetColors.textSecondary }}>
            No closed repair tasks found.
          </Typography>
        </Box>
      ),
    }),
    [
      columns,
      items,
      totalSize,
      nextPageToken,
      pagerCtx,
      historyQuery.isPending,
      historyQuery.isPlaceholderData,
      historyQuery.isFetching,
    ],
  );

  const table = useFCDataTable({
    ...tableOptions,
    error: historyQuery.error
      ? getErrorMessage(historyQuery.error, 'load repair history')
      : undefined,
  });

  return (
    <Box sx={{ m: 3, pb: 5 }}>
      <Box
        sx={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'flex-start',
          flexWrap: 'wrap',
          gap: 2,
          mb: 2,
        }}
      >
        <div>
          <Typography variant="h4">ChromeOS Repair History</Typography>
          <Typography
            variant="body2"
            sx={{ mt: 0.5, color: fleetColors.textSecondary }}
          >
            Closed manual repair tasks ordered by most recently resolved.
          </Typography>
        </div>

        <Box
          sx={{
            display: 'flex',
            alignItems: 'center',
            gap: 1.5,
            flexWrap: 'wrap',
          }}
        >
          <LabSelector />
          <Button
            variant="toolbar"
            startIcon={<ArrowBackIcon sx={{ fontSize: iconSizes.control }} />}
            onClick={() =>
              navigate(
                returnTo ??
                  generateRepairsURL(
                    currentPlatform
                      ? platformToURL(currentPlatform)
                      : CHROMEOS_PLATFORM,
                  ) + buildRepairLabQuery(lab, searchParamKey),
              )
            }
          >
            {isReturningToWorkforce
              ? 'Workforce Activity'
              : 'Manual Repair Queue'}
          </Button>
        </Box>
      </Box>

      <Box sx={{ mb: 2 }}>
        <FilterBar
          filterCategoryDatas={filterCategoryDatas}
          searchPlaceholder='Add a filter (e.g. "device_id:..." or "model:barla")'
        />
        <WarningNotifications warnings={warnings} />
      </Box>

      {historyQuery.isError && (
        <Alert severity="error" sx={{ mb: 2 }}>
          {getErrorMessage(historyQuery.error, 'load repair history')}
        </Alert>
      )}

      <MaterialReactTable table={table} />
    </Box>
  );
}

export function Component() {
  return (
    <TrackLeafRoutePageView contentGroup="fleet-console-repair-history">
      <FleetHelmet pageTitle="ChromeOS Repair History" />
      <RecoverableErrorBoundary key="fleet-repair-history">
        <LoggedInBoundary>
          <RepairHistoryView />
        </LoggedInBoundary>
      </RecoverableErrorBoundary>
    </TrackLeafRoutePageView>
  );
}

export default Component;
