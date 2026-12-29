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

import ErrorOutlineIcon from '@mui/icons-material/ErrorOutline';
import OpenInNewIcon from '@mui/icons-material/OpenInNew';
import { Box, CircularProgress, Tooltip } from '@mui/material';
import { MouseEvent } from 'react';

import { StatusPill } from '@/fleet/components/status_pill/status_pill';
import { focusRingSx } from '@/fleet/theme/recipes';
import { elevations, radii, statusTones } from '@/fleet/theme/tokens';

import { AutorepairStatus } from './use_autorepair_status';

export interface AutorepairStatusPillProps {
  readonly status: AutorepairStatus;
  readonly size?: 'default' | 'compact';
  readonly testId?: string;
}

/**
 * Displays the latest ChromeOS autorepair status pill at the end of a repair
 * actions strip: an active `Autorepair running` spinner or a clickable
 * `Autorepair failed` link pointing to Buildbucket / Swarming logs.
 */
export function AutorepairStatusPill({
  status,
  size = 'default',
  testId,
}: AutorepairStatusPillProps) {
  if (status.status !== 'running' && status.status !== 'failed') {
    return null;
  }

  const isFailed = status.status === 'failed';
  const tone = isFailed ? 'error' : 'info';
  const hasUrl = Boolean(status.url);
  const label = isFailed ? 'Autorepair failed' : 'Autorepair running';

  const tooltipTitle = isFailed
    ? hasUrl
      ? 'Latest autorepair failed — click to view Buildbucket / Swarming logs'
      : 'Latest autorepair failed'
    : hasUrl
      ? 'Autorepair in progress — click to view logs'
      : 'Autorepair in progress';

  const iconSize = size === 'compact' ? 12 : 14;

  return (
    <Tooltip title={tooltipTitle} arrow>
      <Box
        component={hasUrl ? 'a' : 'span'}
        href={hasUrl ? status.url : undefined}
        target={hasUrl ? '_blank' : undefined}
        rel={hasUrl ? 'noopener noreferrer' : undefined}
        tabIndex={hasUrl ? undefined : 0}
        onClick={
          hasUrl
            ? (e: MouseEvent<HTMLElement>) => e.stopPropagation()
            : undefined
        }
        data-testid={testId ?? `autorepair-status-pill-${status.status}`}
        aria-label={hasUrl ? `${label} (opens in new tab)` : label}
        sx={{
          ...focusRingSx,
          display: 'inline-flex',
          alignItems: 'center',
          borderRadius: radii.pill,
          textDecoration: 'none',
          flexShrink: 0,
          cursor: hasUrl ? 'pointer' : 'help',
          ...(hasUrl && {
            '&:hover': {
              boxShadow: elevations.card,
            },
            '&:hover .pill-label': {
              textDecoration: 'underline',
            },
          }),
        }}
      >
        <StatusPill tone={tone} dot={false} size={size}>
          {isFailed ? (
            <ErrorOutlineIcon
              aria-hidden="true"
              sx={{ fontSize: iconSize, flexShrink: 0 }}
            />
          ) : (
            <CircularProgress
              aria-hidden="true"
              size={size === 'compact' ? 10 : 11}
              thickness={5}
              sx={{ color: statusTones.info.fg, flexShrink: 0 }}
            />
          )}
          <span className="pill-label">{label}</span>
          {isFailed && hasUrl && (
            <OpenInNewIcon
              aria-hidden="true"
              sx={{
                fontSize: size === 'compact' ? 11 : 12,
                flexShrink: 0,
              }}
            />
          )}
        </StatusPill>
      </Box>
    </Tooltip>
  );
}
