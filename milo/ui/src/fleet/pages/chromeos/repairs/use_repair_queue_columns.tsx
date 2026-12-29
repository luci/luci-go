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

import BugReportOutlinedIcon from '@mui/icons-material/BugReportOutlined';
import CircleIcon from '@mui/icons-material/Circle';
import { Box, Chip, Tooltip, Typography } from '@mui/material';
import { MRT_ColumnDef } from 'material-react-table';
import { useMemo } from 'react';

import { useFeatureFlag } from '@/common/feature_flags';
import { labelValuesToString } from '@/fleet/components/device_table/dimensions';
import { EllipsisTooltip } from '@/fleet/components/ellipsis_tooltip';
import { EntityCellLink } from '@/fleet/components/entity_details_modal';
import { AssigneeCell } from '@/fleet/components/repair_queue/assignee_cell';
import { HealthPairCell } from '@/fleet/components/repair_queue/health_metric_cell';
import { getRepairQueueRank } from '@/fleet/components/repair_queue/pinned_rows';
import { PriorityScoreCell } from '@/fleet/components/repair_queue/priority_score_cell';
import { RepairActionsCell } from '@/fleet/components/repair_queue/repair_actions_cell';
import { RepairQueueRankCell } from '@/fleet/components/repair_queue/repair_queue_rank_cell';
import { TimeBrokenCell } from '@/fleet/components/repair_queue/time_broken_cell';
import { AutorepairStatus } from '@/fleet/components/repair_queue/use_autorepair_status';
import { useCurrentUserEmail } from '@/fleet/components/repair_queue/use_current_user_email';
import {
  getBugUrl,
  parsePriorityRules,
} from '@/fleet/components/repair_queue/utils';
import { renderCellWithLink } from '@/fleet/components/table/cell_with_link';
import { generateChromeOsDeviceDetailsURL } from '@/fleet/constants/paths';
import { enableChromeOsRepairActions } from '@/fleet/features';
import { DutStateCell } from '@/fleet/pages/device_list_page/chromeos/dut_state_cell';
import { toneColors } from '@/fleet/theme/tokens';
import { FC_CellProps } from '@/fleet/types/table';
import { getErrorMessage } from '@/fleet/utils/errors';
import { RepairQueueItem } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { PeripheralsCell } from './peripheral_state_indicator';
import {
  useClaimRepairTask,
  useUnclaimRepairTask,
  useUpdateRepairActions,
} from './use_claim_repair_task';
import { useIrmIncidents } from './use_irm_incidents';
import { usePriorityRules } from './use_priority_rules';
import { useRepairQueueFilterBuilders } from './use_repair_queue_filter_builders';

export type RepairQueueRow = RepairQueueItem;
export type RepairQueueColumnDef = MRT_ColumnDef<RepairQueueRow>;

export const REPAIR_QUEUE_COLUMN_IDS = [
  'rank',
  'id',
  'label-pool',
  'label-model',
  'dut_state',
  'time_broken',
  'active_irm',
  'assignee',
  'peripherals',
  'pool_model_health',
  'priority_score',
] as const;

export interface UseRepairQueueColumnsOptions {
  pageIndex?: number;
  pageSize?: number;
  pinnedRowIndices?: ReadonlySet<number>;
  onError?: (message: string) => void;
  lab?: string;
  autorepairStatusByTaskId?: Readonly<Record<string, AutorepairStatus>>;
  onAutorepairTriggered?: (taskId: string, url?: string) => void;
}

const BaseDeviceIdCell = renderCellWithLink<RepairQueueRow>({
  linkGenerator: (value) => {
    const trimmed = (value ?? '').trim();
    if (!trimmed) {
      return '';
    }
    return generateChromeOsDeviceDetailsURL(trimmed);
  },
  newTab: true,
});

const DeviceIdCell = (props: FC_CellProps<RepairQueueRow>) => {
  const value = String(props.cell.getValue() ?? '').trim();
  if (!value) {
    return <EllipsisTooltip>-</EllipsisTooltip>;
  }
  return <BaseDeviceIdCell {...props} />;
};

// eslint-disable-next-line react-refresh/only-export-components
export const useRepairQueueColumns = ({
  pageIndex = 0,
  pageSize = 100,
  pinnedRowIndices,
  onError,
  lab,
  autorepairStatusByTaskId,
  onAutorepairTriggered,
}: UseRepairQueueColumnsOptions = {}) => {
  const { mutate: claimTask, isPending: isClaimPending } = useClaimRepairTask({
    siteId: lab,
    onError: (err) => {
      onError?.(getErrorMessage(err, 'claim repair task'));
    },
  });
  const { mutate: unclaimTask, isPending: isUnclaimPending } =
    useUnclaimRepairTask({
      onError: (err) => {
        onError?.(getErrorMessage(err, 'unclaim repair task'));
      },
    });
  const { mutate: updateRepairActions, isPending: isUpdateActionsPending } =
    useUpdateRepairActions({
      onError: (err) => {
        onError?.(getErrorMessage(err, 'update repair actions'));
      },
    });
  const isPending = isClaimPending || isUnclaimPending;

  const currentUser = useCurrentUserEmail();
  const isRepairActionsEnabled = useFeatureFlag(enableChromeOsRepairActions);

  const { filterBuilders } = useRepairQueueFilterBuilders();

  const { rules } = usePriorityRules(lab);
  const rulesById = useMemo(
    () => parsePriorityRules(rules, filterBuilders),
    [rules, filterBuilders],
  );

  const { data: irmData } = useIrmIncidents();
  const irmTitleByBugId = useMemo(() => {
    const map = new Map<string, string>();
    for (const inc of irmData?.irmIncidents ?? []) {
      const bugId = inc.masterBugId?.trim();
      if (bugId) {
        map.set(bugId, inc.title?.trim() || `Incident ${bugId}`);
      }
    }
    return map;
  }, [irmData]);

  const columns: RepairQueueColumnDef[] = useMemo(() => {
    return [
      {
        id: 'rank',
        header: 'Rank',
        size: 56,
        minSize: 52,
        maxSize: 76,
        enableSorting: false,
        Cell: ({ row }: FC_CellProps<RepairQueueRow>) => (
          <RepairQueueRankCell
            rank={getRepairQueueRank(
              row.original.rank,
              pageIndex,
              pageSize,
              row.index,
            )}
            isPinned={Boolean(pinnedRowIndices?.has(row.index))}
          />
        ),
      },
      {
        id: 'id',
        header: 'ID',
        accessorFn: (row) => row.deviceId || '',
        size: 100,
        minSize: 70,
        maxSize: 700,
        enableSorting: false,
        Cell: DeviceIdCell,
      },
      {
        id: 'label-pool',
        header: 'Pool',
        accessorFn: (row) => labelValuesToString(row.pools || []),
        size: 90,
        minSize: 70,
        maxSize: 700,
        enableSorting: false,
        Cell: ({ row }: FC_CellProps<RepairQueueRow>) => (
          <EntityCellLink entityType="pool" value={row.original.pools} />
        ),
      },
      {
        id: 'label-model',
        header: 'Model',
        accessorKey: 'model',
        size: 85,
        minSize: 70,
        maxSize: 700,
        enableSorting: false,
        Cell: ({ cell }: FC_CellProps<RepairQueueRow>) => (
          <EntityCellLink entityType="model" value={cell.getValue<string>()} />
        ),
      },
      {
        id: 'dut_state',
        header: 'State',
        accessorKey: 'state',
        size: 80,
        minSize: 70,
        maxSize: 700,
        enableSorting: false,
        Cell: ({ cell }: FC_CellProps<RepairQueueRow>) => (
          <DutStateCell state={cell.getValue<string>()} />
        ),
      },
      {
        id: 'time_broken',
        header: 'Time Broken',
        accessorFn: (row) => row.createdAt ?? '',
        size: 75,
        minSize: 65,
        maxSize: 160,
        enableSorting: false,
        meta: {
          infoTooltip:
            'Elapsed time since this device entered the manual repair queue.',
        },
        Cell: ({ row }: FC_CellProps<RepairQueueRow>) => (
          <TimeBrokenCell createdAt={row.original.createdAt} />
        ),
      },
      {
        id: 'active_irm',
        header: 'Active IRM',
        size: 110,
        minSize: 80,
        maxSize: 400,
        enableSorting: false,
        Cell: ({ row }: FC_CellProps<RepairQueueRow>) => {
          const activeIrmIds = Array.from(
            new Set(
              (row.original.activeIrmIds || [])
                .map((id) => id.trim())
                .filter(Boolean),
            ),
          );
          if (activeIrmIds.length === 0) {
            return (
              <Typography
                variant="body2"
                color="text.secondary"
                sx={{ fontSize: '13px' }}
              >
                -
              </Typography>
            );
          }
          return (
            <Box
              sx={{
                display: 'flex',
                flexWrap: 'wrap',
                gap: 0.5,
                alignItems: 'center',
              }}
            >
              {activeIrmIds.map((bugId) => {
                const title = irmTitleByBugId.get(bugId) ?? `b/${bugId}`;
                return (
                  <Tooltip key={bugId} title={title} enterDelay={100}>
                    <Chip
                      component="a"
                      href={getBugUrl(bugId)}
                      target="_blank"
                      rel="noopener noreferrer"
                      onClick={(e) => e.stopPropagation()}
                      icon={<BugReportOutlinedIcon />}
                      label={`b/${bugId}`}
                      clickable
                      size="small"
                      color="error"
                      variant="outlined"
                      sx={{ fontWeight: 600 }}
                    />
                  </Tooltip>
                );
              })}
            </Box>
          );
        },
      },
      {
        id: 'assignee',
        header: 'Assignee',
        size: 70,
        minSize: 60,
        maxSize: 700,
        enableSorting: false,
        muiTableHeadCellProps: {
          align: 'center',
        },
        muiTableBodyCellProps: {
          align: 'center',
        },
        accessorFn: (row) => row.claimedBy ?? '',
        Cell: ({ row }: FC_CellProps<RepairQueueRow>) => (
          <AssigneeCell
            claimedBy={row.original.claimedBy}
            taskId={row.original.taskId}
            etag={row.original.etag}
            currentUser={currentUser}
            isPending={isPending}
            claimTask={claimTask}
            unclaimTask={unclaimTask}
          />
        ),
      },
      ...(isRepairActionsEnabled
        ? [
            {
              id: 'repair_actions',
              header: 'Repair Actions',
              size: 195,
              minSize: 120,
              maxSize: 480,
              enableSorting: false,
              Cell: ({ row }: FC_CellProps<RepairQueueRow>) => (
                <RepairActionsCell
                  row={row.original}
                  currentUser={currentUser}
                  autorepairStatus={
                    autorepairStatusByTaskId?.[row.original.taskId]
                  }
                  onUpdateActions={updateRepairActions}
                  onAutorepairTriggered={onAutorepairTriggered}
                  isPending={isUpdateActionsPending}
                />
              ),
            },
          ]
        : []),
      {
        id: 'peripherals',
        header: 'Peripherals',
        size: 110,
        minSize: 70,
        maxSize: 700,
        enableSorting: false,
        meta: {
          infoTooltip: (
            <Box sx={{ maxWidth: 360 }}>
              <Typography variant="subtitle2" sx={{ fontWeight: 600, mb: 0.5 }}>
                Peripheral Health States
              </Typography>
              <Typography
                variant="body2"
                color="text.secondary"
                sx={{ mb: 1.5 }}
              >
                Displays configured peripherals (Wi-Fi, Bluetooth, Servo,
                Chameleon, Audiobox) for each DUT:
              </Typography>
              <Box
                sx={{
                  display: 'flex',
                  flexDirection: 'column',
                  gap: 1,
                }}
              >
                <Box sx={{ display: 'flex', alignItems: 'center', gap: 1 }}>
                  <CircleIcon
                    sx={{ color: toneColors.success.accent, fontSize: 14 }}
                  />
                  <Typography variant="body2">
                    <strong>Green</strong> &mdash; Healthy &amp; responsive (OK)
                  </Typography>
                </Box>
                <Box sx={{ display: 'flex', alignItems: 'center', gap: 1 }}>
                  <CircleIcon
                    sx={{ color: toneColors.error.main, fontSize: 14 }}
                  />
                  <Typography variant="body2">
                    <strong>Red</strong> &mdash; Hardware failure (BROKEN)
                  </Typography>
                </Box>
                <Box sx={{ display: 'flex', alignItems: 'center', gap: 1 }}>
                  <CircleIcon
                    sx={{ color: toneColors.caution.main, fontSize: 14 }}
                  />
                  <Typography variant="body2">
                    <strong>Orange</strong> &mdash; Disconnected / unplugged
                    (MISSING)
                  </Typography>
                </Box>
              </Box>
            </Box>
          ),
        },
        Cell: ({ row }: FC_CellProps<RepairQueueRow>) => (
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
        id: 'pool_model_health',
        header: 'Pool / Model Health',
        size: 85,
        minSize: 70,
        maxSize: 700,
        enableSorting: false,
        meta: {
          infoTooltip:
            'Percentage of healthy devices in the assigned pool(s) and model. ' +
            'For devices with multiple pools, the lowest percentage is shown.',
        },
        Cell: ({ row }: FC_CellProps<RepairQueueRow>) => (
          <HealthPairCell
            primaryLabel="Pool"
            primaryHealthPct={row.original.poolHealthPct}
            primaryInRepairPct={row.original.poolInRepairPct}
            secondaryLabel="Model"
            secondaryHealthPct={row.original.modelHealthPct}
            secondaryInRepairPct={row.original.modelInRepairPct}
          />
        ),
      },
      {
        id: 'priority_score',
        header: 'Priority Score',
        size: 65,
        minSize: 60,
        maxSize: 180,
        enableSorting: false,
        meta: {
          infoTooltip:
            'Devices are ranked in real time by summing active rule weights. Higher score = higher priority.',
        },
        Cell: ({ row }: FC_CellProps<RepairQueueRow>) => (
          <PriorityScoreCell item={row.original} rulesById={rulesById} />
        ),
      },
    ];
  }, [
    claimTask,
    unclaimTask,
    updateRepairActions,
    onAutorepairTriggered,
    autorepairStatusByTaskId,
    currentUser,
    isPending,
    isUpdateActionsPending,
    isRepairActionsEnabled,
    pageIndex,
    pageSize,
    pinnedRowIndices,
    rulesById,
    irmTitleByBugId,
  ]);

  return { columns };
};
