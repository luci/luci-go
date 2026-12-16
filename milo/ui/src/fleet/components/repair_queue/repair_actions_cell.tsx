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

import AddIcon from '@mui/icons-material/Add';
import {
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  IconButton,
  Link,
  Tooltip,
} from '@mui/material';
import { MouseEvent, useState } from 'react';

import { generateChromeOsDeviceDetailsURL } from '@/fleet/constants/paths';
import { focusRingSx } from '@/fleet/theme/recipes';
import {
  borders,
  controlHeights,
  fleetColors,
  fontFamilies,
  fontSizes,
  iconSizes,
  radii,
} from '@/fleet/theme/tokens';
import { RepairQueueItem } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { isClaimedByCurrentUser } from './utils';

export interface RepairActionsCellProps {
  readonly row: RepairQueueItem;
  readonly currentUser?: string;
}

const ClaimedRepairActionsCell = ({
  row,
}: {
  readonly row: RepairQueueItem;
}) => {
  const [open, setOpen] = useState(false);

  const deviceId = (row.deviceId ?? '').trim();
  const hostLabel = deviceId || row.dutId || row.taskId;

  const handleOpen = (event: MouseEvent<HTMLElement>) => {
    event.stopPropagation();
    setOpen(true);
  };

  const handleClose = () => {
    setOpen(false);
  };

  return (
    <Box
      onClick={(e) => e.stopPropagation()}
      sx={{
        display: 'inline-flex',
        alignItems: 'center',
      }}
    >
      <Tooltip title="Repair actions" arrow>
        <IconButton
          size="small"
          aria-label={`Repair actions for ${hostLabel}`}
          data-testid={`open-repair-actions-modal-${row.taskId}`}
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
        <Dialog
          open
          onClose={handleClose}
          maxWidth="xl"
          fullWidth
          data-testid="repair-actions-modal"
          PaperProps={{
            sx: {
              width: '92vw',
              maxWidth: 1480,
              borderRadius: radii.md,
            },
          }}
        >
          <DialogTitle
            sx={{
              fontWeight: 700,
              fontSize: fontSizes.title,
              pb: 1,
              pt: 1.5,
              px: 2.5,
              display: 'flex',
              alignItems: 'center',
              gap: 1.25,
            }}
          >
            <span>Repair Actions</span>
            {deviceId ? (
              <Link
                href={generateChromeOsDeviceDetailsURL(deviceId)}
                target="_blank"
                rel="noopener noreferrer"
                underline="hover"
                data-testid="repair-actions-dut-link"
                sx={{
                  fontFamily: fontFamilies.mono,
                  fontWeight: 400,
                  fontSize: fontSizes.body,
                  color: 'primary.main',
                }}
              >
                {deviceId}
              </Link>
            ) : (
              <Box
                component="span"
                data-testid="repair-actions-dut-label"
                sx={{
                  fontFamily: fontFamilies.mono,
                  fontWeight: 400,
                  fontSize: fontSizes.body,
                  color: fleetColors.textSecondary,
                }}
              >
                {hostLabel}
              </Box>
            )}
          </DialogTitle>

          <DialogContent sx={{ px: 3, py: 2 }} />

          <DialogActions
            sx={{
              px: 2.5,
              py: 1.25,
              borderTop: borders.divider,
            }}
          >
            <Button
              disableElevation
              variant="contained"
              onClick={handleClose}
              data-testid="repair-actions-close-btn"
              sx={{ textTransform: 'none' }}
            >
              Close
            </Button>
          </DialogActions>
        </Dialog>
      )}
    </Box>
  );
};

/**
 * Claim-gated Repair Actions cell for the ChromeOS Manual Repair Queue.
 *
 * Unclaimed rows and rows claimed by other technicians stay empty. Rows
 * claimed by the current user mount `ClaimedRepairActionsCell` so unclaiming
 * unmounts the dialog state automatically.
 */
export const RepairActionsCell = ({
  row,
  currentUser = '',
}: RepairActionsCellProps) => {
  if (!isClaimedByCurrentUser(row.claimedBy, currentUser)) {
    return null;
  }
  return <ClaimedRepairActionsCell row={row} />;
};
