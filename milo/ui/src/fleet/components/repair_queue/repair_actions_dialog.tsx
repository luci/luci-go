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
  Box,
  Button,
  ButtonBase,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Link,
  Tooltip,
  Typography,
} from '@mui/material';
import { useMemo } from 'react';

import { generateChromeOsDeviceDetailsURL } from '@/fleet/constants/paths';
import { focusRingSx } from '@/fleet/theme/recipes';
import {
  borders,
  elevations,
  fleetColors,
  fontFamilies,
  fontSizes,
  iconSizes,
  radii,
  toneColors,
  transparent,
} from '@/fleet/theme/tokens';
import {
  RepairActionEntry,
  RepairActionType,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { RepairActionIcon, RepairOperationLegend } from './repair_action_icon';
import {
  REPAIR_ACTION_BY_TYPE,
  REPAIR_ACTION_SECTIONS,
} from './repair_actions';

export interface RepairActionsDialogProps {
  readonly open: boolean;
  readonly deviceId: string;
  readonly hostLabel: string;
  readonly actions: readonly RepairActionEntry[];
  readonly isPending: boolean;
  readonly onAddAction: (actionType: RepairActionType) => void;
  readonly onRemoveAt: (index: number) => void;
  readonly onClose: () => void;
}

/**
 * Modal for recording and undoing manual ChromeOS repair actions on a claimed
 * repair task. Displays the ordered Done sequence strip above the 8-section
 * action tile grid.
 */
export const RepairActionsDialog = ({
  open,
  deviceId,
  hostLabel,
  actions,
  isPending,
  onAddAction,
  onRemoveAt,
  onClose,
}: RepairActionsDialogProps) => {
  const countsByType = useMemo(() => {
    const counts = new Map<RepairActionType, number>();
    for (const entry of actions) {
      counts.set(entry.actionType, (counts.get(entry.actionType) ?? 0) + 1);
    }
    return counts;
  }, [actions]);

  return (
    <Dialog
      open={open}
      onClose={onClose}
      maxWidth="xl"
      fullWidth
      data-testid="repair-actions-modal"
      PaperProps={{
        sx: {
          width: '92vw',
          maxWidth: 1480,
          borderRadius: radii.md,
          backgroundColor: fleetColors.surface,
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
          justifyContent: 'space-between',
          flexWrap: 'wrap',
          gap: 1.25,
        }}
      >
        <Box sx={{ display: 'flex', alignItems: 'center', gap: 1.25 }}>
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
        </Box>

        <RepairOperationLegend />
      </DialogTitle>

      <DialogContent
        sx={{
          display: 'flex',
          flexDirection: 'column',
          gap: 1.75,
          px: 3,
          pt: 1.25,
          pb: 1.5,
        }}
      >
        <Box
          data-testid="repair-actions-done-strip"
          sx={{
            p: 1.75,
            borderRadius: radii.md,
            backgroundColor: fleetColors.surfaceTonal,
            display: 'flex',
            flexDirection: 'column',
            gap: 0.75,
          }}
        >
          <Typography
            variant="caption"
            sx={{
              fontSize: fontSizes.caption,
              fontWeight: 600,
              color: fleetColors.textTertiary,
              lineHeight: 1.2,
              px: 0.25,
            }}
          >
            Done
          </Typography>

          {actions.length === 0 ? (
            <Typography
              variant="body2"
              data-testid="repair-actions-done-empty"
              sx={{
                fontSize: fontSizes.label,
                color: fleetColors.textTertiary,
                px: 0.25,
                py: 0.5,
              }}
            >
              No actions logged yet — click any tile below to record a step.
            </Typography>
          ) : (
            <Box
              sx={{
                display: 'flex',
                alignItems: 'center',
                flexWrap: 'wrap',
                gap: 1.25,
              }}
            >
              {actions.map((entry, idx) => {
                const def = REPAIR_ACTION_BY_TYPE[entry.actionType];
                if (!def) {
                  return null;
                }
                return (
                  <Tooltip
                    key={`${entry.actionType}-${idx}`}
                    title={`Step #${idx + 1}: ${def.label} — Click to undo`}
                    arrow
                  >
                    <span>
                      <ButtonBase
                        disabled={isPending}
                        onClick={() => onRemoveAt(idx)}
                        aria-label={`Undo step ${idx + 1}: ${def.shortTitle}`}
                        data-testid={`repair-action-done-step-${idx}`}
                        sx={{
                          ...focusRingSx,
                          position: 'relative',
                          display: 'inline-flex',
                          flexDirection: 'column',
                          alignItems: 'center',
                          justifyContent: 'center',
                          minWidth: 88,
                          px: 1.25,
                          py: 1,
                          borderRadius: radii.sm,
                          backgroundColor: fleetColors.surface,
                          border: `1.5px solid ${transparent}`,
                          boxShadow: elevations.card,
                          '&:hover': {
                            backgroundColor: toneColors.error.container,
                            borderColor: toneColors.error.accent,
                          },
                          '&:hover .done-step-content': {
                            opacity: 0.2,
                          },
                          '&:hover .done-step-remove, &:focus-visible .done-step-remove':
                            {
                              opacity: 1,
                            },
                        }}
                      >
                        <Box
                          component="span"
                          sx={{
                            position: 'absolute',
                            top: 4,
                            left: 6,
                            fontSize: fontSizes.caption,
                            fontWeight: 700,
                            color: fleetColors.textSecondary,
                            fontFamily: fontFamilies.mono,
                          }}
                        >
                          #{idx + 1}
                        </Box>
                        <Box
                          className="done-step-content"
                          sx={{
                            display: 'flex',
                            flexDirection: 'column',
                            alignItems: 'center',
                            mt: 0.5,
                          }}
                        >
                          <RepairActionIcon
                            actionType={entry.actionType}
                            size="md"
                          />
                          <Typography
                            variant="caption"
                            sx={{
                              mt: 0.6,
                              fontWeight: 700,
                              fontSize: fontSizes.caption,
                              color: fleetColors.textPrimary,
                              lineHeight: 1.15,
                              whiteSpace: 'nowrap',
                            }}
                          >
                            {def.shortTitle}
                          </Typography>
                        </Box>
                        <Box
                          component="span"
                          className="done-step-remove"
                          aria-hidden="true"
                          sx={{
                            position: 'absolute',
                            inset: 0,
                            display: 'inline-flex',
                            alignItems: 'center',
                            justifyContent: 'center',
                            color: toneColors.error.accent,
                            opacity: 0,
                            pointerEvents: 'none',
                          }}
                        >
                          <CloseIcon sx={{ fontSize: iconSizes.logo }} />
                        </Box>
                      </ButtonBase>
                    </span>
                  </Tooltip>
                );
              })}
            </Box>
          )}
        </Box>

        <Box
          sx={{
            display: 'grid',
            gridTemplateColumns: {
              xs: '1fr',
              sm: 'repeat(2, 1fr)',
              lg: 'repeat(4, 1fr)',
            },
            gap: 1.1,
          }}
        >
          {REPAIR_ACTION_SECTIONS.map((section) => (
            <Box
              key={section.title}
              sx={{
                p: 1.1,
                borderRadius: radii.md,
                backgroundColor: fleetColors.surfaceTonal,
              }}
            >
              <Typography
                variant="subtitle1"
                component="h3"
                sx={{
                  display: 'block',
                  fontWeight: 700,
                  fontSize: fontSizes.label,
                  color: fleetColors.textPrimary,
                  mb: 0.65,
                }}
              >
                {section.title}
              </Typography>

              <Box
                sx={{
                  display: 'grid',
                  gridTemplateColumns: 'repeat(3, 1fr)',
                  gap: 0.85,
                }}
              >
                {section.actions.map((action) => {
                  const count = countsByType.get(action.actionType) ?? 0;
                  return (
                    <Tooltip
                      key={action.actionType}
                      title={`${action.label} — Click to append as Step #${actions.length + 1}`}
                      arrow
                    >
                      <Box component="span" sx={{ display: 'flex' }}>
                        <ButtonBase
                          disabled={isPending}
                          onClick={() => onAddAction(action.actionType)}
                          aria-label={action.shortTitle}
                          data-testid={`repair-action-tile-${action.actionType}`}
                          sx={{
                            ...focusRingSx,
                            width: '100%',
                            position: 'relative',
                            display: 'flex',
                            flexDirection: 'column',
                            alignItems: 'center',
                            justifyContent: 'center',
                            p: 0.85,
                            minHeight: 68,
                            borderRadius: radii.sm,
                            backgroundColor: fleetColors.surface,
                            boxShadow: elevations.card,
                            textAlign: 'center',
                            '&:hover': {
                              backgroundColor: fleetColors.panelMuted,
                            },
                          }}
                        >
                          {count > 0 && (
                            <Box
                              component="span"
                              data-testid={`repair-action-tile-count-${action.actionType}`}
                              sx={{
                                position: 'absolute',
                                top: 3,
                                right: 5,
                                px: 0.55,
                                py: 0.1,
                                borderRadius: radii.pill,
                                backgroundColor: fleetColors.primary,
                                color: fleetColors.onPrimary,
                                fontSize: fontSizes.caption,
                                fontWeight: 700,
                                lineHeight: 1.2,
                              }}
                            >
                              ×{count}
                            </Box>
                          )}
                          <RepairActionIcon
                            actionType={action.actionType}
                            size="md"
                          />
                          <Typography
                            variant="body2"
                            component="span"
                            sx={{
                              mt: 0.55,
                              fontWeight: 700,
                              fontSize: fontSizes.caption,
                              color: fleetColors.textPrimary,
                              lineHeight: 1.15,
                            }}
                          >
                            {action.shortTitle}
                          </Typography>
                        </ButtonBase>
                      </Box>
                    </Tooltip>
                  );
                })}
              </Box>
            </Box>
          ))}
        </Box>
      </DialogContent>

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
          onClick={onClose}
          data-testid="repair-actions-close-btn"
          sx={{ textTransform: 'none' }}
        >
          Done
        </Button>
      </DialogActions>
    </Dialog>
  );
};
