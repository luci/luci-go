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
  Box,
  Button,
  ButtonBase,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  InputAdornment,
  Link,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material';
import { KeyboardEvent, useEffect, useMemo, useRef, useState } from 'react';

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

import { AutorepairStatusPill } from './autorepair_status_pill';
import { RepairActionIcon, RepairOperationLegend } from './repair_action_icon';
import {
  REPAIR_ACTION_BY_TYPE,
  REPAIR_ACTION_SECTIONS,
} from './repair_actions';
import { RunAutorepairFooterAction } from './run_autorepair_footer_action';
import {
  AutorepairStatus,
  IDLE_AUTOREPAIR_STATUS,
} from './use_autorepair_status';

const DURATION_PRESET_MINUTES = [5, 10, 15, 30, 60] as const;
const MAX_DURATION_MINUTES = 1440;
const MAX_NOTES_LENGTH = 500;

const isPresetDuration = (minutes: number): boolean =>
  DURATION_PRESET_MINUTES.includes(
    minutes as (typeof DURATION_PRESET_MINUTES)[number],
  );

const formatCustomDuration = (minutes?: number): string =>
  minutes !== undefined && !isPresetDuration(minutes) ? String(minutes) : '';

const parseCustomDuration = (raw: string): number | undefined | 'invalid' => {
  const trimmed = raw.trim();
  if (!trimmed) {
    return undefined;
  }
  if (!/^\d+$/.test(trimmed)) {
    return 'invalid';
  }
  const parsed = Number.parseInt(trimmed, 10);
  if (parsed <= 0) {
    return 'invalid';
  }
  return Math.min(parsed, MAX_DURATION_MINUTES);
};

const actionsEqual = (
  a: readonly RepairActionEntry[],
  b: readonly RepairActionEntry[],
): boolean =>
  a.length === b.length &&
  a.every(
    (entry, idx) =>
      entry.actionType === b[idx].actionType &&
      entry.recordedAt === b[idx].recordedAt,
  );

export interface RepairActionsUpdate {
  readonly repairActions: readonly RepairActionEntry[];
  readonly repairDurationMinutes?: number;
  readonly repairNotes: string;
}

export interface RepairActionsDialogProps {
  readonly open: boolean;
  readonly deviceId: string;
  readonly hostLabel: string;
  readonly actions: readonly RepairActionEntry[];
  readonly durationMinutes?: number;
  readonly notes?: string;
  readonly autorepairStatus?: AutorepairStatus;
  readonly isPending: boolean;
  readonly onUpdate: (update: RepairActionsUpdate) => void;
  readonly onAutorepairTriggered?: (url?: string) => void;
  readonly onClose: () => void;
}

/**
 * Modal for recording and undoing manual ChromeOS repair actions on a claimed
 * repair task. Displays the ordered Done sequence strip above the 8-section
 * action tile grid, optional hands-on time and shift-handoff notes, and a
 * direct `Run Autorepair` trigger in the footer.
 */
export const RepairActionsDialog = ({
  open,
  deviceId,
  hostLabel,
  actions,
  durationMinutes,
  notes = '',
  autorepairStatus = IDLE_AUTOREPAIR_STATUS,
  isPending,
  onUpdate,
  onAutorepairTriggered,
  onClose,
}: RepairActionsDialogProps) => {
  const [actionsDraft, setActionsDraft] =
    useState<readonly RepairActionEntry[]>(actions);
  const [durationMinutesDraft, setDurationMinutesDraft] = useState<
    number | undefined
  >(durationMinutes);
  const [customDurationDraft, setCustomDurationDraft] = useState(() =>
    formatCustomDuration(durationMinutes),
  );
  const [notesDraft, setNotesDraft] = useState(notes);
  const [scheduleError, setScheduleError] = useState<string | null>(null);
  const prevOpenRef = useRef(open);

  useEffect(() => {
    if (open && !prevOpenRef.current) {
      setActionsDraft(actions);
      setDurationMinutesDraft(durationMinutes);
      setCustomDurationDraft(formatCustomDuration(durationMinutes));
      setNotesDraft(notes);
    }
    prevOpenRef.current = open;
  }, [open, actions, durationMinutes, notes]);

  useEffect(() => {
    if (!open) {
      setScheduleError(null);
    }
  }, [open]);

  const countsByType = useMemo(() => {
    const counts = new Map<RepairActionType, number>();
    for (const entry of actionsDraft) {
      counts.set(entry.actionType, (counts.get(entry.actionType) ?? 0) + 1);
    }
    return counts;
  }, [actionsDraft]);

  const resolveEffectiveDuration = (): number | undefined => {
    const parsed = parseCustomDuration(customDurationDraft);
    if (parsed === undefined) {
      return durationMinutesDraft !== undefined &&
        isPresetDuration(durationMinutesDraft)
        ? durationMinutesDraft
        : undefined;
    }
    if (parsed === 'invalid') {
      return durationMinutesDraft;
    }
    return parsed;
  };

  const normalizeCustomDuration = () => {
    const nextDuration = resolveEffectiveDuration();
    setDurationMinutesDraft(nextDuration);
    setCustomDurationDraft(formatCustomDuration(nextDuration));
    return nextDuration;
  };

  const handleAddAction = (actionType: RepairActionType) => {
    setActionsDraft((prev) => [
      ...prev,
      RepairActionEntry.fromPartial({
        actionType,
        recordedAt: new Date().toISOString(),
      }),
    ]);
  };

  const handleRemoveAt = (index: number) => {
    setActionsDraft((prev) => prev.filter((_, idx) => idx !== index));
  };

  const handleTogglePreset = (minutes: number) => {
    const current = resolveEffectiveDuration();
    const nextDuration = current === minutes ? undefined : minutes;
    setDurationMinutesDraft(nextDuration);
    setCustomDurationDraft('');
  };

  const handleCustomDurationKeyDown = (
    event: KeyboardEvent<HTMLInputElement>,
  ) => {
    if (event.key === 'Enter') {
      event.preventDefault();
      normalizeCustomDuration();
    }
  };

  const handleSave = () => {
    const nextDuration = resolveEffectiveDuration();
    const nextNotes = notesDraft.trim();
    const hasChanges =
      !actionsEqual(actionsDraft, actions) ||
      nextDuration !== durationMinutes ||
      nextNotes !== notes;

    if (hasChanges) {
      onUpdate({
        repairActions: actionsDraft,
        repairDurationMinutes: nextDuration,
        repairNotes: nextNotes,
      });
    }
    onClose();
  };

  const effectiveDuration = resolveEffectiveDuration();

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
          <Box
            sx={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 1,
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
            <AutorepairStatusPill
              status={autorepairStatus}
              testId={
                autorepairStatus.status === 'idle'
                  ? undefined
                  : `modal-autorepair-status-pill-${autorepairStatus.status}`
              }
            />
          </Box>

          {actionsDraft.length === 0 ? (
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
              {actionsDraft.map((entry, idx) => {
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
                        onClick={() => handleRemoveAt(idx)}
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
                      title={`${action.label} — Click to append as Step #${actionsDraft.length + 1}`}
                      arrow
                    >
                      <Box component="span" sx={{ display: 'flex' }}>
                        <ButtonBase
                          onClick={() => handleAddAction(action.actionType)}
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

        {/* Bottom Metadata Bar: Time Spent (Presets + Custom) & Shift-Handoff Notes */}
        <Box
          data-testid="repair-actions-metadata-bar"
          sx={{
            p: 1.5,
            borderRadius: radii.md,
            backgroundColor: fleetColors.surfaceTonal,
            display: 'flex',
            flexDirection: { xs: 'column', lg: 'row' },
            alignItems: { xs: 'stretch', lg: 'center' },
            gap: 2,
          }}
        >
          <Box
            sx={{
              display: 'flex',
              alignItems: 'center',
              flexWrap: 'wrap',
              gap: 0.75,
              flexShrink: 0,
            }}
          >
            <Typography
              variant="caption"
              sx={{
                fontSize: fontSizes.caption,
                fontWeight: 600,
                color: fleetColors.textTertiary,
                mr: 0.5,
                whiteSpace: 'nowrap',
              }}
            >
              Time spent
            </Typography>
            {DURATION_PRESET_MINUTES.map((minutes) => {
              const selected = effectiveDuration === minutes;
              return (
                <ButtonBase
                  key={minutes}
                  onClick={() => handleTogglePreset(minutes)}
                  data-testid={`repair-duration-preset-${minutes}`}
                  aria-pressed={selected}
                  sx={{
                    ...focusRingSx,
                    px: 1.25,
                    py: 0.45,
                    borderRadius: radii.pill,
                    fontSize: fontSizes.caption,
                    fontWeight: 600,
                    backgroundColor: selected
                      ? fleetColors.primary
                      : fleetColors.surface,
                    color: selected
                      ? fleetColors.onPrimary
                      : fleetColors.textPrimary,
                    border: selected
                      ? `1px solid ${fleetColors.primary}`
                      : borders.default,
                    '&:hover': {
                      borderColor: fleetColors.primary,
                    },
                  }}
                >
                  {minutes}m
                </ButtonBase>
              );
            })}
            <TextField
              size="small"
              type="text"
              placeholder="Custom"
              value={customDurationDraft}
              onChange={(e) => setCustomDurationDraft(e.target.value)}
              onKeyDown={handleCustomDurationKeyDown}
              onBlur={normalizeCustomDuration}
              inputProps={{
                inputMode: 'numeric',
                pattern: '[0-9]*',
                'aria-label': 'Custom time spent in minutes',
                'data-testid': 'repair-duration-custom-input',
              }}
              InputProps={{
                endAdornment: (
                  <InputAdornment position="end">
                    <Typography
                      variant="caption"
                      sx={{
                        fontSize: fontSizes.caption,
                        color: fleetColors.textTertiary,
                      }}
                    >
                      min
                    </Typography>
                  </InputAdornment>
                ),
              }}
              sx={{
                width: 112,
                ml: 0.5,
                '& .MuiOutlinedInput-root': {
                  borderRadius: radii.sm,
                  backgroundColor: fleetColors.surface,
                  fontSize: fontSizes.caption,
                },
                '& .MuiOutlinedInput-input': {
                  py: 0.65,
                  px: 1,
                },
              }}
            />
          </Box>

          <Box
            sx={{
              display: { xs: 'none', lg: 'block' },
              width: '1px',
              height: 28,
              backgroundColor: fleetColors.divider,
              flexShrink: 0,
            }}
          />

          <Box
            sx={{
              display: 'flex',
              alignItems: 'center',
              gap: 1,
              flex: 1,
              minWidth: 0,
            }}
          >
            <Typography
              component="label"
              htmlFor="repair-actions-notes-input"
              variant="caption"
              sx={{
                fontSize: fontSizes.caption,
                fontWeight: 600,
                color: fleetColors.textTertiary,
                whiteSpace: 'nowrap',
              }}
            >
              Notes
            </Typography>
            <TextField
              id="repair-actions-notes-input"
              size="small"
              fullWidth
              value={notesDraft}
              placeholder="Optional notes for shift handoff (e.g. swapped servo_v4p1, cable frayed)..."
              onChange={(e) => setNotesDraft(e.target.value)}
              inputProps={{
                maxLength: MAX_NOTES_LENGTH,
                'data-testid': 'repair-actions-notes-input',
              }}
              InputProps={{
                endAdornment: (
                  <InputAdornment position="end">
                    <Typography
                      variant="caption"
                      sx={{
                        fontSize: fontSizes.caption,
                        color: fleetColors.textTertiary,
                        fontFamily: fontFamilies.mono,
                      }}
                    >
                      {notesDraft.length}/{MAX_NOTES_LENGTH}
                    </Typography>
                  </InputAdornment>
                ),
              }}
              sx={{
                '& .MuiOutlinedInput-root': {
                  borderRadius: radii.sm,
                  backgroundColor: fleetColors.surface,
                  fontSize: fontSizes.label,
                },
                '& .MuiOutlinedInput-input': {
                  py: 0.65,
                },
              }}
            />
          </Box>
        </Box>
      </DialogContent>

      {scheduleError && (
        <Alert
          severity="error"
          onClose={() => setScheduleError(null)}
          data-testid="repair-actions-schedule-error"
          sx={{ mx: 2.5, my: 1, py: 0.25 }}
        >
          {scheduleError}
        </Alert>
      )}

      <DialogActions
        sx={{
          px: 2.5,
          py: 1.25,
          borderTop: borders.divider,
          justifyContent: 'space-between',
          flexWrap: 'wrap',
          gap: 1.25,
        }}
      >
        <RunAutorepairFooterAction
          deviceId={deviceId}
          autorepairStatus={autorepairStatus}
          onError={setScheduleError}
          onTriggered={onAutorepairTriggered}
        />

        <Box sx={{ display: 'flex', alignItems: 'center', gap: 1 }}>
          <Button
            onClick={onClose}
            data-testid="repair-actions-cancel-btn"
            sx={{ textTransform: 'none' }}
          >
            Cancel
          </Button>
          <Button
            disableElevation
            variant="contained"
            disabled={isPending}
            onClick={handleSave}
            data-testid="repair-actions-save-btn"
            sx={{ textTransform: 'none' }}
          >
            Save
          </Button>
        </Box>
      </DialogActions>
    </Dialog>
  );
};
