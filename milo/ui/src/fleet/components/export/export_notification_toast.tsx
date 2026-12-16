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

import CloseIcon from '@mui/icons-material/Close';
import {
  Alert,
  AlertColor,
  Button,
  IconButton,
  Snackbar,
  Stack,
} from '@mui/material';
import { SyntheticEvent } from 'react';

import {
  controlHeights,
  elevations,
  fleetColors,
  fontFamilies,
  fontSizes,
  iconSizes,
  radii,
  statusTones,
  StatusTone,
  toneColors,
  transparent,
} from '@/fleet/theme/tokens';

export interface ExportNotificationState {
  open: boolean;
  message: string;
  severity: AlertColor;
  autoHideDuration: number | null;
  actionUrl?: string;
}

/** GM3 tonal toast for CSV and Google Sheets export feedback. */
export function ExportNotificationToast({
  notification,
  onClose,
}: {
  notification: ExportNotificationState;
  onClose: (event: SyntheticEvent | Event, reason?: string) => void;
}) {
  const tone: StatusTone = notification.severity;
  const toneStyle = statusTones[tone];
  const toneBorder =
    tone === 'info' ? fleetColors.borderPrimary : toneColors[tone].border;

  return (
    <Snackbar
      open={notification.open}
      autoHideDuration={notification.autoHideDuration}
      onClose={onClose}
      anchorOrigin={{ vertical: 'bottom', horizontal: 'center' }}
      sx={{ bottom: { xs: 56, sm: 56 } }}
    >
      <Alert
        onClose={onClose}
        severity={notification.severity}
        sx={{
          width: '100%',
          alignItems: 'center',
          backgroundColor: toneStyle.bg,
          color: toneStyle.fg,
          border: '1px solid',
          borderColor: toneBorder,
          borderRadius: radii.md,
          boxShadow: elevations.card,
          fontFamily: fontFamilies.text,
          fontSize: fontSizes.label,
          fontWeight: 500,
          py: 0.75,
          px: 2,
          '& .MuiAlert-icon, & .MuiAlert-message, & .MuiAlert-action': {
            alignItems: 'center',
          },
          '& .MuiAlert-icon': {
            color: toneStyle.fg,
            fontSize: iconSizes.inline,
            mr: 1.25,
            py: 0,
          },
          '& .MuiAlert-message': { py: 0.25, display: 'flex' },
          '& .MuiAlert-action': { pl: 1.5, pt: 0, mr: -0.5 },
        }}
        action={
          notification.actionUrl ? (
            <Stack direction="row" alignItems="center" spacing={0.5}>
              <Button
                component="a"
                href={notification.actionUrl}
                target="_blank"
                rel="noopener noreferrer"
                variant="text"
                size="small"
                color="inherit"
                onClick={onClose}
                sx={{
                  minHeight: controlHeights.button,
                  px: 1,
                  fontFamily: fontFamilies.text,
                  fontSize: fontSizes.label,
                  fontWeight: 600,
                  whiteSpace: 'nowrap',
                  '&:hover': {
                    backgroundColor: transparent,
                    textDecoration: 'underline',
                  },
                }}
              >
                Open Sheet
              </Button>
              <IconButton
                aria-label="Close notification"
                size="small"
                color="inherit"
                onClick={onClose}
              >
                <CloseIcon sx={{ fontSize: iconSizes.inline }} />
              </IconButton>
            </Stack>
          ) : undefined
        }
      >
        {notification.message}
      </Alert>
    </Snackbar>
  );
}
