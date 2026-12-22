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

import EditOutlinedIcon from '@mui/icons-material/EditOutlined';
import {
  Alert,
  Box,
  Button,
  Divider,
  Skeleton,
  Stack,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material';
import { useEffect, useState } from 'react';

import { formatStateCount } from '@/fleet/components/health/breakdown_view_model';
import { StatusPill } from '@/fleet/components/status_pill/status_pill';
import { useDefaultQuota } from '@/fleet/pages/chromeos/health/use_default_quota';
import { useModelQuotaOverrides } from '@/fleet/pages/chromeos/health/use_model_quota_overrides';
import { validateQuota } from '@/fleet/pages/chromeos/health/validation_utils';
import { iconSizes, StatusTone } from '@/fleet/theme/tokens';

export const ModelExpectedCountRow = ({
  model,
  enrolledCount,
  hasActiveSupportRisk,
  isIncidentsLoading,
  isSnapshotLoading,
}: {
  readonly model: string;
  readonly enrolledCount?: number;
  readonly hasActiveSupportRisk: boolean;
  readonly isIncidentsLoading: boolean;
  readonly isSnapshotLoading: boolean;
}) => {
  const {
    overridesQuery,
    setOverrideMutation,
    deleteOverrideMutation,
    canEdit,
    isPermissionLoading,
  } = useModelQuotaOverrides();
  const { quotaQuery } = useDefaultQuota();

  const [isEditing, setIsEditing] = useState(false);
  const [draft, setDraft] = useState('');
  const [validationError, setValidationError] = useState('');
  const [mutationError, setMutationError] = useState<string | null>(null);

  useEffect(() => {
    setIsEditing(false);
    setDraft('');
    setValidationError('');
    setMutationError(null);
  }, [model]);

  const override = overridesQuery.data?.overrides.find(
    (item) => item.model.trim().toLowerCase() === model.trim().toLowerCase(),
  );
  const isLoading =
    overridesQuery.isLoading ||
    quotaQuery.isLoading ||
    (override === undefined &&
      (isIncidentsLoading || (hasActiveSupportRisk && isSnapshotLoading)));
  const isMutating =
    setOverrideMutation.isPending || deleteOverrideMutation.isPending;

  let effectiveCount = quotaQuery.data?.defaultQuota;
  let sourceLabel = 'Global default';
  let sourceTone: StatusTone = 'neutral';
  if (override !== undefined) {
    effectiveCount = override.overriddenExpectedQuantity;
    sourceLabel = 'Custom override';
    sourceTone = 'info';
  } else if (hasActiveSupportRisk) {
    effectiveCount = enrolledCount;
    sourceLabel = 'Support risk baseline';
    sourceTone = 'warning';
  }

  const editLabel = override !== undefined ? 'Edit' : 'Set expected count';

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    const err = validateQuota(draft);
    if (err) {
      setValidationError(err);
      return;
    }
    setMutationError(null);
    try {
      await setOverrideMutation.mutateAsync({
        model: model.trim(),
        overriddenExpectedQuantity: Number(draft),
      });
      setIsEditing(false);
    } catch (err) {
      setMutationError(
        err instanceof Error ? err.message : 'Failed to save expected count.',
      );
    }
  };

  const handleReset = async () => {
    setMutationError(null);
    try {
      await deleteOverrideMutation.mutateAsync(model.trim());
      setIsEditing(false);
    } catch (err) {
      setMutationError(
        err instanceof Error ? err.message : 'Failed to reset expected count.',
      );
    }
  };

  const resetBtn =
    override !== undefined ? (
      <Button
        variant="toolbar"
        color="inherit"
        onClick={() => void handleReset()}
        disabled={isMutating}
        data-testid="entity-reset-expected-count"
      >
        Reset
      </Button>
    ) : null;

  return (
    <>
      <Divider sx={{ my: 1.5 }} />
      {isLoading ? (
        <Skeleton
          variant="text"
          width={180}
          height={24}
          data-testid="entity-expected-count-loading"
        />
      ) : (
        <Stack spacing={1.25}>
          {!isEditing ? (
            <Box
              data-testid="entity-expected-count-row"
              sx={{
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'space-between',
                flexWrap: 'wrap',
                gap: 1,
              }}
            >
              <Box sx={{ display: 'flex', alignItems: 'center', gap: 1 }}>
                <Typography variant="body2" color="text.secondary">
                  Expected count:
                </Typography>
                <Typography
                  variant="body2"
                  data-testid="entity-expected-count-value"
                  sx={{ fontWeight: 700 }}
                >
                  {effectiveCount !== undefined
                    ? formatStateCount(effectiveCount)
                    : '—'}
                </Typography>
                <StatusPill tone={sourceTone} dot={false} size="compact">
                  {sourceLabel}
                </StatusPill>
              </Box>

              <Box sx={{ display: 'flex', gap: 0.75 }}>
                {canEdit ? (
                  <>
                    {resetBtn}
                    <Button
                      variant="toolbar"
                      color="inherit"
                      startIcon={
                        <EditOutlinedIcon
                          sx={{ fontSize: iconSizes.control }}
                        />
                      }
                      onClick={() => {
                        const initial = effectiveCount ?? enrolledCount;
                        setDraft(initial !== undefined ? String(initial) : '');
                        setValidationError('');
                        setMutationError(null);
                        setIsEditing(true);
                      }}
                      disabled={isMutating}
                      data-testid="entity-edit-expected-count"
                    >
                      {editLabel}
                    </Button>
                  </>
                ) : (
                  !isPermissionLoading && (
                    <Tooltip title="FLOPs Lead permission required to modify expected count.">
                      <span>
                        <Button
                          variant="toolbar"
                          color="inherit"
                          disabled
                          startIcon={
                            <EditOutlinedIcon
                              sx={{ fontSize: iconSizes.control }}
                            />
                          }
                          data-testid="entity-edit-expected-count"
                        >
                          {editLabel}
                        </Button>
                      </span>
                    </Tooltip>
                  )
                )}
              </Box>
            </Box>
          ) : (
            <Box
              component="form"
              onSubmit={(e) => void handleSave(e)}
              data-testid="entity-expected-count-form"
              sx={{ display: 'flex', alignItems: 'flex-start', gap: 1 }}
            >
              <TextField
                size="small"
                type="number"
                label="Expected count"
                value={draft}
                onChange={(e) => {
                  setDraft(e.target.value);
                  setValidationError(validateQuota(e.target.value));
                }}
                error={Boolean(validationError)}
                helperText={
                  validationError ||
                  (enrolledCount
                    ? `Enrolled physical DUTs: ${formatStateCount(enrolledCount)}`
                    : undefined)
                }
                disabled={isMutating}
                slotProps={{
                  htmlInput: { min: 1, 'aria-label': 'Expected count' },
                }}
                sx={{ flex: 1 }}
              />
              <Box sx={{ display: 'flex', gap: 0.75, pt: 0.5 }}>
                {resetBtn}
                <Button
                  variant="toolbar"
                  color="inherit"
                  onClick={() => setIsEditing(false)}
                  disabled={isMutating}
                >
                  Cancel
                </Button>
                <Button
                  variant="toolbar"
                  type="submit"
                  disabled={
                    Boolean(validationError) || !draft.trim() || isMutating
                  }
                  data-testid="entity-save-expected-count"
                >
                  Save
                </Button>
              </Box>
            </Box>
          )}
          {mutationError && <Alert severity="error">{mutationError}</Alert>}
        </Stack>
      )}
    </>
  );
};
