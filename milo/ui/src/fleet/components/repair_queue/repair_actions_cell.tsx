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

import AccessTimeIcon from '@mui/icons-material/AccessTime';
import AddIcon from '@mui/icons-material/Add';
import CloseIcon from '@mui/icons-material/Close';
import NotesIcon from '@mui/icons-material/Notes';
import { Box, ButtonBase, IconButton, Tooltip } from '@mui/material';
import { MouseEvent, useMemo, useState } from 'react';

import { focusRingSx } from '@/fleet/theme/recipes';
import {
  borders,
  controlHeights,
  elevations,
  fleetColors,
  fontFamilies,
  fontSizes,
  iconSizes,
  radii,
  toneColors,
} from '@/fleet/theme/tokens';
import {
  RepairActionEntry,
  UpdateRepairActionsRequest,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { AutorepairStatusPill } from './autorepair_status_pill';
import { RepairActionIcon } from './repair_action_icon';
import { REPAIR_ACTION_BY_TYPE } from './repair_actions';
import {
  RepairActionsDialog,
  RepairActionsUpdate,
} from './repair_actions_dialog';
import {
  AutorepairStatus,
  IDLE_AUTOREPAIR_STATUS,
} from './use_autorepair_status';
import { isClaimedByCurrentUser } from './utils';

/**
 * The fields of a repair task that RepairActionsCell reads.
 * Structurally compatible with both RepairQueueItem and RepairHistoryItem.
 */
export interface RepairActionsItem {
  readonly taskId?: string;
  readonly id?: string;
  readonly deviceId?: string;
  readonly dutId?: string;
  readonly claimedBy?: string;
  readonly repairActions?: readonly RepairActionEntry[];
  readonly repairDurationMinutes?: number;
  readonly repairNotes?: string;
}

export interface RepairActionsCellProps {
  readonly row: RepairActionsItem;
  readonly currentUser?: string;
  readonly autorepairStatus?: AutorepairStatus;
  readonly onUpdateActions?: (req: UpdateRepairActionsRequest) => void;
  readonly onAutorepairTriggered?: (taskId: string, url?: string) => void;
  readonly isPending?: boolean;
}

interface ClaimedRepairActionsTriggerProps {
  readonly taskId: string;
  readonly deviceId: string;
  readonly hostLabel: string;
  readonly actions: readonly RepairActionEntry[];
  readonly durationMinutes?: number;
  readonly notes: string;
  readonly autorepairStatus: AutorepairStatus;
  readonly isPending: boolean;
  readonly onUpdate: (update: RepairActionsUpdate) => void;
  readonly onAutorepairTriggered?: (url?: string) => void;
}

const ClaimedRepairActionsTrigger = ({
  taskId,
  deviceId,
  hostLabel,
  actions,
  durationMinutes,
  notes,
  autorepairStatus,
  isPending,
  onUpdate,
  onAutorepairTriggered,
}: ClaimedRepairActionsTriggerProps) => {
  const [open, setOpen] = useState(false);

  const handleOpen = (event: MouseEvent<HTMLElement>) => {
    event.stopPropagation();
    setOpen(true);
  };

  const handleClose = () => {
    setOpen(false);
  };

  return (
    <>
      <Tooltip title="Repair actions" arrow>
        <IconButton
          size="small"
          aria-label={`Repair actions for ${hostLabel}`}
          data-testid={`open-repair-actions-modal-${taskId}`}
          onClick={handleOpen}
          sx={{
            ...focusRingSx,
            width: controlHeights.button,
            height: controlHeights.button,
            p: 0.3,
            borderRadius: radii.sm,
            border: `1.5px dashed ${fleetColors.borderEmphasis}`,
            backgroundColor: fleetColors.surface,
            color: fleetColors.textSecondary,
            opacity: 0.78,
            flexShrink: 0,
            '&:hover': {
              opacity: 1,
              borderColor: 'primary.main',
              backgroundColor: fleetColors.primaryContainer,
              color: 'primary.main',
            },
          }}
        >
          <AddIcon sx={{ fontSize: iconSizes.inline }} />
        </IconButton>
      </Tooltip>

      {open && (
        <RepairActionsDialog
          open
          deviceId={deviceId}
          hostLabel={hostLabel}
          actions={actions}
          durationMinutes={durationMinutes}
          notes={notes}
          autorepairStatus={autorepairStatus}
          isPending={isPending}
          onUpdate={onUpdate}
          onAutorepairTriggered={onAutorepairTriggered}
          onClose={handleClose}
        />
      )}
    </>
  );
};

/**
 * Claim-gated Repair Actions cell for the ChromeOS Manual Repair Queue.
 *
 * - Empty unclaimed or other-technician rows stay empty.
 * - Unclaimed rows or rows claimed by another technician that have logged
 *   actions show them read-only for shift-handoff context.
 * - Rows claimed by the current user show logged action icons (with 1-click
 *   hover undo) and mount `ClaimedRepairActionsTrigger` so unclaiming resets
 *   the dialog state automatically.
 */
export const RepairActionsCell = ({
  row,
  currentUser = '',
  autorepairStatus = IDLE_AUTOREPAIR_STATUS,
  onUpdateActions,
  onAutorepairTriggered,
  isPending = false,
}: RepairActionsCellProps) => {
  const actions = useMemo(() => row.repairActions ?? [], [row.repairActions]);
  const durationMinutes = row.repairDurationMinutes;
  const notes = row.repairNotes ?? '';

  const isMine = isClaimedByCurrentUser(row.claimedBy, currentUser);
  const hasMetadata = durationMinutes !== undefined || notes.trim().length > 0;
  const hasAutorepairStatus =
    autorepairStatus.status === 'running' ||
    autorepairStatus.status === 'failed';
  if (!isMine && actions.length === 0 && !hasMetadata && !hasAutorepairStatus) {
    return null;
  }

  const taskId = row.taskId ?? row.id ?? '';
  const deviceId = (row.deviceId ?? '').trim();
  const hostLabel = deviceId || row.dutId || taskId;

  const handleUpdate = (update: RepairActionsUpdate) => {
    onUpdateActions?.(
      UpdateRepairActionsRequest.fromPartial({
        taskId,
        repairActions: update.repairActions,
        repairDurationMinutes: update.repairDurationMinutes,
        repairNotes: update.repairNotes,
      }),
    );
  };

  const handleRemoveAt = (index: number) => {
    handleUpdate({
      repairActions: actions.filter((_, idx) => idx !== index),
      repairDurationMinutes: durationMinutes,
      repairNotes: notes,
    });
  };

  return (
    <Box
      onClick={(e) => e.stopPropagation()}
      sx={{
        display: 'inline-flex',
        alignItems: 'center',
        flexWrap: 'wrap',
        gap: 0.75,
      }}
    >
      {actions.map((entry, idx) => {
        const def = REPAIR_ACTION_BY_TYPE[entry.actionType];
        if (!def) {
          return null;
        }
        const key = `${entry.actionType}-${idx}`;
        const tooltipText = isMine
          ? `#${idx + 1} ${def.shortTitle} — ${def.label} (click to undo)`
          : `#${idx + 1} ${def.shortTitle} — ${def.label}`;

        if (!isMine) {
          return (
            <Tooltip key={key} title={tooltipText} arrow>
              <Box
                component="span"
                data-testid={`row-repair-action-readonly-${row.taskId}-${idx}`}
                aria-label={`Logged step ${idx + 1}: ${def.shortTitle}`}
                sx={{
                  display: 'inline-flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  width: controlHeights.button,
                  height: controlHeights.button,
                  borderRadius: radii.sm,
                  backgroundColor: fleetColors.surfaceTonal,
                }}
              >
                <RepairActionIcon actionType={entry.actionType} size="sm" />
              </Box>
            </Tooltip>
          );
        }

        return (
          <Tooltip key={key} title={tooltipText} arrow>
            <span>
              <ButtonBase
                disabled={isPending}
                onClick={() => handleRemoveAt(idx)}
                aria-label={`Undo step ${idx + 1}: ${def.shortTitle}`}
                data-testid={`row-repair-action-${row.taskId}-${idx}`}
                sx={{
                  ...focusRingSx,
                  position: 'relative',
                  display: 'inline-flex',
                  alignItems: 'center',
                  justifyContent: 'center',
                  width: controlHeights.button,
                  height: controlHeights.button,
                  borderRadius: radii.sm,
                  backgroundColor: fleetColors.surface,
                  boxShadow: elevations.card,
                  '& .undo-overlay': {
                    opacity: 0,
                    transition: 'opacity 120ms ease',
                  },
                  '&:hover .undo-overlay, &:focus-visible .undo-overlay': {
                    opacity: 1,
                  },
                }}
              >
                <RepairActionIcon actionType={entry.actionType} size="sm" />
                <Box
                  component="span"
                  className="undo-overlay"
                  aria-hidden="true"
                  sx={{
                    position: 'absolute',
                    inset: 0,
                    display: 'inline-flex',
                    alignItems: 'center',
                    justifyContent: 'center',
                    borderRadius: radii.sm,
                    backgroundColor: toneColors.error.container,
                    color: toneColors.error.accent,
                  }}
                >
                  <CloseIcon sx={{ fontSize: iconSizes.control }} />
                </Box>
              </ButtonBase>
            </span>
          </Tooltip>
        );
      })}

      {hasAutorepairStatus && (
        <AutorepairStatusPill
          status={autorepairStatus}
          size="compact"
          testId={`autorepair-status-pill-${autorepairStatus.status}-${row.taskId}`}
        />
      )}

      {durationMinutes !== undefined && (
        <Tooltip title={`Time spent: ${durationMinutes} min`} arrow>
          <Box
            component="span"
            tabIndex={0}
            data-testid={`row-repair-duration-${taskId}`}
            sx={{
              ...focusRingSx,
              display: 'inline-flex',
              alignItems: 'center',
              gap: 0.4,
              px: 0.85,
              height: controlHeights.chip,
              borderRadius: radii.pill,
              backgroundColor: fleetColors.surfaceTonal,
              border: borders.default,
              color: fleetColors.textSecondary,
              fontFamily: fontFamilies.mono,
              fontSize: fontSizes.caption,
              fontWeight: 600,
              flexShrink: 0,
            }}
          >
            <AccessTimeIcon sx={{ fontSize: iconSizes.control }} />
            <span>{durationMinutes}m</span>
          </Box>
        </Tooltip>
      )}

      {notes.trim().length > 0 && (
        <Tooltip title={notes.trim()} arrow>
          <Box
            component="span"
            tabIndex={0}
            role="img"
            data-testid={`row-repair-notes-${taskId}`}
            aria-label={`Repair note: ${notes.trim()}`}
            sx={{
              ...focusRingSx,
              display: 'inline-flex',
              alignItems: 'center',
              justifyContent: 'center',
              width: controlHeights.button,
              height: controlHeights.button,
              borderRadius: radii.sm,
              backgroundColor: fleetColors.surfaceTonal,
              border: borders.default,
              color: fleetColors.textSecondary,
              flexShrink: 0,
            }}
          >
            <NotesIcon sx={{ fontSize: iconSizes.inline }} />
          </Box>
        </Tooltip>
      )}

      {isMine && (
        <ClaimedRepairActionsTrigger
          taskId={taskId}
          deviceId={deviceId}
          hostLabel={hostLabel}
          actions={actions}
          durationMinutes={durationMinutes}
          notes={notes}
          autorepairStatus={autorepairStatus}
          isPending={isPending}
          onUpdate={handleUpdate}
          onAutorepairTriggered={(url) => onAutorepairTriggered?.(taskId, url)}
        />
      )}
    </Box>
  );
};
