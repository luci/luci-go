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

import { Alert, AlertTitle, Snackbar } from '@mui/material';
import { MaterialReactTable } from 'material-react-table';
import { useMemo, useState } from 'react';

import { usePagerContext } from '@/common/components/params_pager';
import { useFeatureFlag } from '@/common/feature_flags';
import { FleetBottomToolbar } from '@/fleet/components/fc_data_table/fleet_bottom_toolbar';
import {
  FC_TableOptions,
  useFCDataTable,
} from '@/fleet/components/fc_data_table/use_fc_data_table';
import {
  getPinnedRepairRowProps,
  usePinnedRepairRows,
} from '@/fleet/components/repair_queue/pinned_rows';
import { useAutorepairStatus } from '@/fleet/components/repair_queue/use_autorepair_status';
import { useCurrentUserEmail } from '@/fleet/components/repair_queue/use_current_user_email';
import { enableChromeOsRepairActions } from '@/fleet/features';
import { useMrtColumnSizing } from '@/fleet/hooks/use_mrt_column_sizing';
import { useMrtSortingState } from '@/fleet/hooks/use_mrt_sorting_state';
import { usePager } from '@/fleet/hooks/use_pager';
import { getErrorMessage } from '@/fleet/utils/errors';
import { ListRepairQueueRequest } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { useRepairLab } from './use_repair_lab';
import { useRepairQueue } from './use_repair_queue';
import {
  RepairQueueColumnDef,
  RepairQueueRow,
  useRepairQueueColumns,
} from './use_repair_queue_columns';

const CHROMEOS_REPAIRS_LOCAL_STORAGE_KEY = 'fleet_chromeos_repairs_table';
const EMPTY_CHROMEOS_QUEUE_ITEMS: readonly RepairQueueRow[] = [];
const getChromeOsRepairQueueRowId = (row: RepairQueueRow) => row.taskId;

interface ChromeOSRepairTableProps {
  columns?: RepairQueueColumnDef[];
  lab?: string;
}

export const ChromeOSRepairTable = ({
  columns: propColumns,
  lab: labProp,
}: ChromeOSRepairTableProps) => {
  const { lab: contextLab, isPending: isLabPending } = useRepairLab();
  const lab = labProp ?? contextLab;
  const isSitePending = labProp === undefined && isLabPending;

  const pagerCtx = usePagerContext({
    pageSizeOptions: [10, 25, 50, 100],
    defaultPageSize: 100,
  });

  const { pageSize, pageToken, pageIndex } = usePager(pagerCtx);

  const [errorMessage, setErrorMessage] = useState<string | null>(null);
  const currentUser = useCurrentUserEmail();

  const request = useMemo(
    () =>
      ListRepairQueueRequest.fromPartial({
        pageSize,
        pageToken,
        // TODO(b/572906043): Drop legacy lab once backend site_id rollout settles.
        lab,
        siteId: lab,
      }),
    [pageSize, pageToken, lab],
  );

  const queueQuery = useRepairQueue(request, {
    enabled: !isSitePending,
  });

  const {
    repairQueueItems = EMPTY_CHROMEOS_QUEUE_ITEMS,
    nextPageToken = '',
    totalSize = 0,
  } = queueQuery.data || {};

  const pinnedRowIndices = usePinnedRepairRows(
    repairQueueItems,
    currentUser,
    getChromeOsRepairQueueRowId,
  );

  const isRepairActionsEnabled = useFeatureFlag(enableChromeOsRepairActions);
  const { autorepairStatusByTaskId, markAutorepairTriggered } =
    useAutorepairStatus(repairQueueItems, {
      enabled: isRepairActionsEnabled,
    });

  const { columns: defaultColumns } = useRepairQueueColumns({
    pageIndex,
    pageSize,
    pinnedRowIndices,
    onError: setErrorMessage,
    lab: labProp,
    autorepairStatusByTaskId,
    onAutorepairTriggered: markAutorepairTriggered,
  });
  const columns = propColumns || defaultColumns;

  const [sorting, onSortingChange] = useMrtSortingState(columns, pagerCtx);

  const { columnSizing, onColumnSizingChange } = useMrtColumnSizing(
    CHROMEOS_REPAIRS_LOCAL_STORAGE_KEY,
  );

  const tableOptions: FC_TableOptions<RepairQueueRow> = useMemo(
    () => ({
      columns,
      data: repairQueueItems,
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
      getRowId: getChromeOsRepairQueueRowId,
      onSortingChange,
      enableSorting: false,
      enablePagination: false,
      enableTopToolbar: false,
      state: {
        sorting,
        columnSizing,
        columnOrder: columns.map((col) => col.id || ''),
        isLoading:
          isSitePending ||
          (queueQuery.isPending && !queueQuery.isPlaceholderData),
        showProgressBars: isSitePending || queueQuery.isFetching,
      },
      manualFiltering: true,
      manualPagination: true,
      onColumnSizingChange,
      muiTableBodyRowProps: ({ row }) =>
        getPinnedRepairRowProps(
          row.index,
          pinnedRowIndices,
          repairQueueItems.length,
        ),
    }),
    [
      columns,
      repairQueueItems,
      totalSize,
      nextPageToken,
      pagerCtx,
      onSortingChange,
      sorting,
      columnSizing,
      isSitePending,
      queueQuery.isPending,
      queueQuery.isPlaceholderData,
      queueQuery.isFetching,
      onColumnSizingChange,
      pinnedRowIndices,
    ],
  );

  const table = useFCDataTable({
    ...tableOptions,
    error: queueQuery.error
      ? getErrorMessage(queueQuery.error, 'fetch repair queue')
      : undefined,
  });

  if (queueQuery.isError && !queueQuery.data) {
    return (
      <Alert severity="error">
        <AlertTitle>Error Loading Repair Queue</AlertTitle>
        {getErrorMessage(queueQuery.error, 'fetch repair queue')}
      </Alert>
    );
  }

  return (
    <>
      <MaterialReactTable table={table} />
      <Snackbar
        open={Boolean(errorMessage)}
        autoHideDuration={6000}
        onClose={() => setErrorMessage(null)}
        anchorOrigin={{ vertical: 'bottom', horizontal: 'center' }}
      >
        <Alert
          onClose={() => setErrorMessage(null)}
          severity="error"
          sx={{ width: '100%' }}
        >
          {errorMessage}
        </Alert>
      </Snackbar>
    </>
  );
};
