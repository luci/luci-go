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

import LightbulbOutlinedIcon from '@mui/icons-material/LightbulbOutlined';
import OpenInNewIcon from '@mui/icons-material/OpenInNew';
import {
  Alert,
  Box,
  Button,
  Chip,
  Stack,
  Tooltip,
  Typography,
} from '@mui/material';
import { useState } from 'react';

import { fontSizes, radii, toneColors } from '@/fleet/theme/tokens';
import { isSafeLinkUrl } from '@/fleet/utils/url';
import { QueueSuggestion } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

export interface QueueSuggestionsBannerProps {
  readonly suggestions: readonly QueueSuggestion[];
  readonly onDismiss: (id: string) => Promise<unknown>;
  readonly canDismiss?: boolean;
  readonly isPermissionLoading?: boolean;
}

export const QueueSuggestionsBanner = ({
  suggestions,
  onDismiss,
  canDismiss = true,
  isPermissionLoading = false,
}: QueueSuggestionsBannerProps) => {
  const [busyIds, setBusyIds] = useState<ReadonlySet<string>>(() => new Set());
  const [errorMessage, setErrorMessage] = useState<string | null>(null);

  if (suggestions.length === 0) {
    return null;
  }

  const handleDismissClick = async (suggestion: QueueSuggestion) => {
    setErrorMessage(null);
    setBusyIds((prev) => new Set(prev).add(suggestion.id));
    try {
      await onDismiss(suggestion.id);
    } catch (err: unknown) {
      const msg =
        err instanceof Error ? err.message : 'Failed to dismiss suggestion';
      setErrorMessage(msg);
    } finally {
      setBusyIds((prev) => {
        const next = new Set(prev);
        next.delete(suggestion.id);
        return next;
      });
    }
  };

  return (
    <Box sx={{ mb: 2.5 }} data-testid="queue-suggestions-banner">
      {errorMessage && (
        <Alert
          severity="error"
          onClose={() => setErrorMessage(null)}
          sx={{ py: 0.5, mb: 1.5 }}
        >
          {errorMessage}
        </Alert>
      )}

      <Box
        sx={{
          display: 'flex',
          flexWrap: 'wrap',
          gap: 2,
          alignItems: 'stretch',
        }}
      >
        {suggestions.map((suggestion) => {
          const isRowBusy = busyIds.has(suggestion.id);
          const dismissButton = (
            <Button
              size="small"
              variant="text"
              color="inherit"
              disabled={!canDismiss || isRowBusy}
              onClick={
                canDismiss ? () => handleDismissClick(suggestion) : undefined
              }
              sx={{ textTransform: 'none', color: 'text.secondary' }}
            >
              Dismiss
            </Button>
          );
          // Extensible renderer: currently supports openLink; future
          // action types (e.g. createPriorityRule, linkIrm) can be
          // handled here as new branches.
          const linkActions = suggestion.actions.flatMap((action, index) => {
            const url = action.openLink?.url;
            if (!url || !isSafeLinkUrl(url)) {
              return [];
            }
            return [
              {
                key: `${suggestion.id}-action-${index}`,
                label: action.label,
                url,
              },
            ];
          });

          return (
            <Box
              key={suggestion.id}
              data-testid={`queue-suggestion-${suggestion.id}`}
              sx={{
                flex: '1 1 420px',
                minWidth: 0,
                display: 'flex',
                flexDirection: 'column',
                justifyContent: 'space-between',
                p: 1.5,
                borderRadius: radii.md,
                border: '1px solid',
                borderColor: toneColors.info.border,
                bgcolor: toneColors.info.surface,
              }}
            >
              <Box
                sx={{
                  display: 'flex',
                  alignItems: 'flex-start',
                  gap: 1,
                  minWidth: 0,
                }}
              >
                <LightbulbOutlinedIcon
                  fontSize="small"
                  sx={{ color: toneColors.info.main, mt: 0.2, flexShrink: 0 }}
                />
                <Box sx={{ minWidth: 0 }}>
                  <Box
                    sx={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 1,
                      flexWrap: 'wrap',
                    }}
                  >
                    <Typography variant="subtitle2" sx={{ fontWeight: 600 }}>
                      {suggestion.title}
                    </Typography>
                    <Chip
                      label="Suggested action"
                      size="small"
                      variant="outlined"
                      sx={{
                        height: 20,
                        fontSize: fontSizes.caption,
                        borderColor: toneColors.info.border,
                        color: toneColors.info.main,
                      }}
                    />
                  </Box>
                  <Typography
                    variant="body2"
                    color="text.secondary"
                    sx={{ mt: 0.25 }}
                  >
                    {suggestion.message}
                  </Typography>
                </Box>
              </Box>

              <Stack
                direction="row"
                spacing={1}
                useFlexGap
                flexWrap="wrap"
                sx={{ mt: 1.25, ml: 3.5 }}
              >
                {linkActions.map((action, visibleIndex) => (
                  <Button
                    key={action.key}
                    size="small"
                    variant={visibleIndex === 0 ? 'contained' : 'outlined'}
                    disableElevation
                    component="a"
                    href={action.url}
                    target="_blank"
                    rel="noopener noreferrer"
                    endIcon={<OpenInNewIcon fontSize="inherit" />}
                    sx={{ textTransform: 'none' }}
                  >
                    {action.label}
                  </Button>
                ))}

                {!canDismiss && !isPermissionLoading ? (
                  <Tooltip title="Only lab leads can dismiss suggestions">
                    <Box component="span" tabIndex={0}>
                      {dismissButton}
                    </Box>
                  </Tooltip>
                ) : (
                  dismissButton
                )}
              </Stack>
            </Box>
          );
        })}
      </Box>
    </Box>
  );
};
