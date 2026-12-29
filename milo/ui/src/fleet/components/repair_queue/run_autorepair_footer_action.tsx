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

import BuildOutlinedIcon from '@mui/icons-material/BuildOutlined';
import RefreshIcon from '@mui/icons-material/Refresh';
import { Box, Button, CircularProgress, Tooltip } from '@mui/material';
import { useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';

import { useFleetConsoleClient } from '@/fleet/hooks/prpc_clients';
import { useFleetAnalytics } from '@/fleet/hooks/use_fleet_analytics';
import { focusRingSx } from '@/fleet/theme/recipes';
import { iconSizes, radii } from '@/fleet/theme/tokens';
import { FLEET_BUILDS_SWARMING_HOST } from '@/fleet/utils/builds';
import { getErrorMessage } from '@/fleet/utils/errors';

import { createScheduleAutorepairRequest } from '../actions/autorepair/shared';
import { AdminAccessRequiredDialog } from '../actions/shared/admin_access_required_dialog';
import { useAdminTaskPermission } from '../actions/shared/use_admin_task_permission';

import {
  AUTOREPAIR_ACTIVE_QUERY_KEY,
  AutorepairStatus,
  IDLE_AUTOREPAIR_STATUS,
} from './use_autorepair_status';

export interface RunAutorepairFooterActionProps {
  readonly deviceId: string;
  readonly autorepairStatus?: AutorepairStatus;
  readonly onError: (message: string | null) => void;
  readonly onTriggered?: (url?: string) => void;
}

/**
 * Permission-guarded footer button for triggering ChromeOS autorepair directly
 * from the Repair Actions modal.
 */
export const RunAutorepairFooterAction = ({
  deviceId,
  autorepairStatus = IDLE_AUTOREPAIR_STATUS,
  onError,
  onTriggered,
}: RunAutorepairFooterActionProps) => {
  const { trackEvent } = useFleetAnalytics();
  const queryClient = useQueryClient();
  const fleetConsoleClient = useFleetConsoleClient();
  const { fetchPermissions } = useAdminTaskPermission({ enabled: false });
  const [isScheduling, setIsScheduling] = useState(false);
  const [adminAccessDialogOpen, setAdminAccessDialogOpen] = useState(false);

  const targetUnitName = deviceId.trim();
  const isRunning = autorepairStatus.status === 'running';
  const isStatusPending = autorepairStatus.status === 'pending';
  const isStatusError = autorepairStatus.status === 'error';
  const isDisabled =
    !targetUnitName || isScheduling || isRunning || isStatusPending;
  const tooltipTitle = !targetUnitName
    ? 'Hostname unavailable for autorepair'
    : isRunning
      ? 'Autorepair is already running'
      : isStatusPending
        ? 'Checking autorepair status...'
        : isStatusError
          ? 'Failed to check autorepair status — click to retry'
          : '';

  const handleRetryStatusCheck = () => {
    void queryClient.invalidateQueries({
      queryKey: [AUTOREPAIR_ACTIVE_QUERY_KEY],
    });
  };

  const handleScheduleAutorepair = async () => {
    if (isDisabled) {
      return;
    }
    onError(null);
    setIsScheduling(true);
    trackEvent('repair_actions_run_autorepair', {
      componentName: 'repair_actions_modal',
    });
    try {
      const permission = await fetchPermissions();
      if (!permission.hasPermission) {
        setAdminAccessDialogOpen(true);
        return;
      }
      const resp = await fleetConsoleClient.ScheduleAutorepair(
        createScheduleAutorepairRequest([targetUnitName], []),
      );
      const result = resp.results?.[0];
      if (!result) {
        onError(
          `Autorepair request returned no results for ${targetUnitName}.`,
        );
        return;
      }
      if (result.errorMessage) {
        onError(result.errorMessage);
        return;
      }
      const fallbackUrl =
        result.taskUrl ||
        (resp.sessionId
          ? `https://${FLEET_BUILDS_SWARMING_HOST}/tasklist?f=admin-session:${encodeURIComponent(resp.sessionId)}`
          : undefined);
      onTriggered?.(fallbackUrl);
    } catch (err) {
      onError(getErrorMessage(err, 'schedule autorepair'));
    } finally {
      setIsScheduling(false);
    }
  };

  return (
    <Box
      sx={{
        display: 'flex',
        alignItems: 'center',
        flexWrap: 'wrap',
        gap: 1,
      }}
    >
      <Tooltip title={tooltipTitle} arrow>
        <Box
          component="span"
          tabIndex={isDisabled && tooltipTitle ? 0 : undefined}
          sx={{
            ...focusRingSx,
            display: 'inline-flex',
            borderRadius: radii.pill,
          }}
        >
          <Button
            size="small"
            variant="outlined"
            color={isStatusError ? 'error' : 'primary'}
            disabled={isDisabled}
            onClick={() =>
              isStatusError
                ? handleRetryStatusCheck()
                : void handleScheduleAutorepair()
            }
            startIcon={
              isScheduling || isRunning || isStatusPending ? (
                <CircularProgress size={14} thickness={5} />
              ) : isStatusError ? (
                <RefreshIcon sx={{ fontSize: iconSizes.control }} />
              ) : (
                <BuildOutlinedIcon sx={{ fontSize: iconSizes.control }} />
              )
            }
            data-testid="modal-run-autorepair-btn"
          >
            {isRunning
              ? 'Autorepair running'
              : isStatusPending
                ? 'Checking status...'
                : isStatusError
                  ? 'Retry status check'
                  : 'Run autorepair'}
          </Button>
        </Box>
      </Tooltip>
      <AdminAccessRequiredDialog
        open={adminAccessDialogOpen}
        onClose={() => setAdminAccessDialogOpen(false)}
      />
    </Box>
  );
};
