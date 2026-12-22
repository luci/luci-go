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
import ContentCopyIcon from '@mui/icons-material/ContentCopy';
import DevicesOutlinedIcon from '@mui/icons-material/DevicesOutlined';
import MonitorHeartOutlinedIcon from '@mui/icons-material/MonitorHeartOutlined';
import OpenInNewIcon from '@mui/icons-material/OpenInNew';
import WarningAmberRoundedIcon from '@mui/icons-material/WarningAmberRounded';
import {
  Box,
  Button,
  Dialog,
  DialogContent,
  DialogTitle,
  Divider,
  IconButton,
  Link as MuiLink,
  Stack,
  Tooltip,
  Typography,
} from '@mui/material';
import { useEffect, useState } from 'react';
import { useNavigate } from 'react-router';

import { healthToDeviceFilter } from '@/fleet/adapters/filter_adapters';
import { formatStateCount } from '@/fleet/components/health/breakdown_view_model';
import { RankingDeltaBadge } from '@/fleet/components/health/cohort_ranking_card';
import { HealthSliceMetricBody } from '@/fleet/components/health/health_slice_card_shell';
import {
  formatDeltaLabel,
  HEALTH_COMPARISON_TOOLTIP,
} from '@/fleet/components/health/ranking_utils';
import { getBugUrl } from '@/fleet/components/repair_queue/utils';
import { StatusPill } from '@/fleet/components/status_pill/status_pill';
import { FILTERS_PARAM_KEY } from '@/fleet/constants/param_keys';
import {
  CHROMEOS_PLATFORM,
  generateDeviceListURL,
  generateHealthURL,
} from '@/fleet/constants/paths';
import {
  HEALTH_FILTER_CONFIGS,
  HealthFilterConfigKey,
} from '@/fleet/pages/chromeos/health/filter_constants';
import { RANKING_HOURS_WINDOW } from '@/fleet/pages/chromeos/health/time_window_utils';
import { useChromeOsHealthSnapshot } from '@/fleet/pages/chromeos/health/use_chromeos_health_snapshot';
import { useModelSupportRiskIncidents } from '@/fleet/pages/chromeos/health/use_support_risk_incidents';
import type { ChromeOSFilterKey } from '@/fleet/pages/device_list_page/chromeos/chromeos_fields';
import {
  actionRowSx,
  focusRingSx,
  iconButtonSx,
  surfaceCardSx,
} from '@/fleet/theme/recipes';
import {
  borders,
  fleetColors,
  fontSizes,
  iconSizes,
  radii,
} from '@/fleet/theme/tokens';
import { DEVICE_TASKS_SWARMING_HOST } from '@/fleet/utils/builds';
import { formatAipClause } from '@/fleet/utils/search_param';

import { ModelExpectedCountRow } from './model_expected_count_row';

export type ChromeOsEntityType = 'model' | 'board' | 'pool';

export interface ActiveEntityTarget {
  readonly entityType: ChromeOsEntityType;
  readonly value: string;
}

type EntityHealthFilterKey =
  | (typeof HEALTH_FILTER_CONFIGS)[HealthFilterConfigKey]['key']
  | ChromeOSFilterKey;

const HEALTH_FILTER_KEY: Record<ChromeOsEntityType, EntityHealthFilterKey> = {
  model: HEALTH_FILTER_CONFIGS.MODEL.key,
  pool: HEALTH_FILTER_CONFIGS.POOL.key,
  board: 'labels."label-board"',
};

export const EntityDetailsModal = ({
  target,
  onClose,
}: {
  readonly target: ActiveEntityTarget;
  readonly onClose: () => void;
}) => {
  const navigate = useNavigate();
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    setCopied(false);
  }, [target.entityType, target.value]);

  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(false), 2000);
    return () => window.clearTimeout(timer);
  }, [copied]);

  const { entityType, value } = target;
  const healthFilter = formatAipClause(HEALTH_FILTER_KEY[entityType], [value]);

  const {
    pct,
    delta,
    stats,
    isAvailability,
    breakdownViewModel,
    isLoading,
    isError,
  } = useChromeOsHealthSnapshot({
    filter: healthFilter,
    title: value,
    hoursWindow: RANKING_HOURS_WINDOW,
  });

  const {
    incidents: matchingIncidents,
    hasExplicitSupportRisk,
    isLoading: isIncidentsLoading,
  } = useModelSupportRiskIncidents(entityType === 'model' ? value : undefined);

  const devicesFilter = encodeURIComponent(healthToDeviceFilter(healthFilter));
  const healthUrl = `${generateHealthURL(CHROMEOS_PLATFORM)}?${FILTERS_PARAM_KEY}=${encodeURIComponent(healthFilter)}`;
  const devicesUrl = `${generateDeviceListURL(CHROMEOS_PLATFORM)}?${FILTERS_PARAM_KEY}=${devicesFilter}`;

  const externalLinks = [
    ...(entityType !== 'pool'
      ? [
          {
            id: `partner-dlm-${entityType}`,
            label: 'Partner DLM',
            url: `http://goto.google.com/dlm-${entityType}/${encodeURIComponent(value)}`,
            subtitle: `go/dlm-${entityType}/${value}`,
          },
        ]
      : []),
    {
      id: `swarming-botlist-${entityType}`,
      label: 'Swarming bot list',
      url: `https://${DEVICE_TASKS_SWARMING_HOST}/botlist?${new URLSearchParams({ f: `label-${entityType}:${value}` }).toString()}`,
      subtitle: DEVICE_TASKS_SWARMING_HOST,
    },
  ];

  return (
    <Dialog
      open
      onClose={onClose}
      onClick={(e) => e.stopPropagation()}
      maxWidth="sm"
      fullWidth
      TransitionProps={{ timeout: 0 }}
      aria-label={`${entityType} details for ${value}`}
      data-testid="entity-details-modal"
    >
      <DialogTitle
        sx={{
          display: 'flex',
          alignItems: 'flex-start',
          justifyContent: 'space-between',
          gap: 2,
          pb: 1.5,
        }}
      >
        <Box sx={{ minWidth: 0 }}>
          <Typography variant="overline" color="text.secondary" display="block">
            {entityType.toUpperCase()}
          </Typography>
          <Box sx={{ display: 'flex', alignItems: 'center', gap: 0.5 }}>
            <Typography
              variant="h5"
              component="span"
              sx={{ wordBreak: 'break-word' }}
            >
              {value}
            </Typography>
            <Tooltip title={copied ? 'Copied' : 'Copy name'}>
              <IconButton
                aria-label={`Copy ${entityType} name`}
                onClick={() => {
                  void navigator.clipboard
                    ?.writeText(value)
                    .then(() => setCopied(true))
                    .catch(() => {});
                }}
                sx={iconButtonSx}
              >
                <ContentCopyIcon sx={{ fontSize: iconSizes.control }} />
              </IconButton>
            </Tooltip>
          </Box>
        </Box>
        <IconButton
          aria-label="Close details"
          onClick={onClose}
          sx={iconButtonSx}
        >
          <CloseIcon sx={{ fontSize: iconSizes.inline }} />
        </IconButton>
      </DialogTitle>

      <Divider />

      <DialogContent sx={{ py: 2.5 }}>
        <Stack spacing={2.5}>
          <Box
            sx={{ ...surfaceCardSx, p: 2 }}
            data-testid="entity-health-snapshot"
          >
            <Box
              sx={{
                display: 'flex',
                alignItems: 'flex-start',
                justifyContent: 'space-between',
                gap: 1,
                mb: 1.5,
              }}
            >
              <Box sx={{ minWidth: 0 }}>
                <Typography sx={{ fontWeight: 700, fontSize: fontSizes.body }}>
                  {value}
                </Typography>
                {stats.total > 0 && (
                  <Typography variant="caption" color="text.secondary">
                    {`${formatStateCount(stats.total)} total enrolled`}
                  </Typography>
                )}
              </Box>
              {delta && (
                <RankingDeltaBadge
                  trend={delta.trend}
                  label={formatDeltaLabel(delta)}
                  tooltip={HEALTH_COMPARISON_TOOLTIP}
                  testId={`entity-modal-delta-${delta.trend}`}
                />
              )}
            </Box>

            {!isLoading && !isError && !delta ? (
              <Typography variant="body2" color="text.secondary">
                {`No 24-hour health telemetry recorded for this ${entityType}.`}
              </Typography>
            ) : (
              <HealthSliceMetricBody
                sliceId="entity-modal"
                pct={pct}
                metricLabel={isAvailability ? 'Availability' : 'Health'}
                isLoading={isLoading}
                isError={isError}
                viewModel={breakdownViewModel}
                hasPopoverData={
                  breakdownViewModel.total > 0 || pct !== undefined
                }
                barTestId="entity-modal-health-bar"
              />
            )}

            {entityType === 'model' && (
              <ModelExpectedCountRow
                model={value}
                enrolledCount={stats.total > 0 ? stats.total : undefined}
                hasActiveSupportRisk={hasExplicitSupportRisk}
                isIncidentsLoading={isIncidentsLoading}
                isSnapshotLoading={isLoading}
              />
            )}
          </Box>

          {matchingIncidents.length > 0 && (
            <Box data-testid="entity-support-risk-section">
              <Box
                sx={{ display: 'flex', alignItems: 'center', gap: 1, mb: 1 }}
              >
                <Typography variant="subtitle2">
                  Support risk incidents
                </Typography>
                <StatusPill tone="warning" size="compact">
                  {`${matchingIncidents.length} active`}
                </StatusPill>
              </Box>
              <Stack spacing={0.75}>
                {matchingIncidents.map((incident) => (
                  <Box
                    key={incident.id}
                    sx={{
                      display: 'flex',
                      alignItems: 'flex-start',
                      gap: 1.25,
                      px: 1.5,
                      py: 1,
                      border: borders.divider,
                      borderRadius: radii.sm,
                      bgcolor: fleetColors.surface,
                    }}
                  >
                    <WarningAmberRoundedIcon
                      color="warning"
                      sx={{ fontSize: iconSizes.inline, mt: 0.25 }}
                    />
                    <MuiLink
                      href={getBugUrl(incident.buganizerId)}
                      target="_blank"
                      rel="noopener noreferrer"
                      underline="hover"
                      sx={{
                        ...focusRingSx,
                        display: 'inline-flex',
                        alignItems: 'center',
                        gap: 0.5,
                        fontWeight: 600,
                        fontSize: fontSizes.label,
                        color: fleetColors.primary,
                      }}
                    >
                      <span>{`b/${incident.buganizerId} - ${incident.title}`}</span>
                      <OpenInNewIcon sx={{ fontSize: fontSizes.caption }} />
                    </MuiLink>
                  </Box>
                ))}
              </Stack>
            </Box>
          )}

          <Box data-testid="entity-modal-actions-bar">
            <Typography variant="subtitle2" sx={{ mb: 1 }}>
              Fleet Console actions
            </Typography>
            <Box sx={actionRowSx}>
              <Button
                variant="toolbar"
                startIcon={<MonitorHeartOutlinedIcon />}
                onClick={() => {
                  onClose();
                  navigate(healthUrl);
                }}
                data-testid="entity-action-show-health"
              >
                Show health
              </Button>
              <Button
                variant="toolbar"
                color="inherit"
                startIcon={<DevicesOutlinedIcon />}
                onClick={() => {
                  onClose();
                  navigate(devicesUrl);
                }}
                data-testid="entity-action-view-devices"
              >
                View devices
              </Button>
            </Box>
          </Box>

          <Box data-testid="entity-preset-links-section">
            <Typography variant="subtitle2" sx={{ mb: 1 }}>
              External links
            </Typography>
            <Stack spacing={0.75}>
              {externalLinks.map((link) => (
                <Box
                  key={link.id}
                  component="a"
                  href={link.url}
                  target="_blank"
                  rel="noopener noreferrer"
                  data-testid={`entity-preset-link-${link.id}`}
                  sx={{
                    ...focusRingSx,
                    display: 'flex',
                    flexDirection: 'column',
                    px: 1.5,
                    py: 1,
                    border: borders.divider,
                    borderRadius: radii.sm,
                    bgcolor: fleetColors.surface,
                    textDecoration: 'none',
                    color: 'inherit',
                    '&:hover': { bgcolor: fleetColors.surfaceTonal },
                  }}
                >
                  <Box sx={{ display: 'flex', alignItems: 'center', gap: 0.5 }}>
                    <Typography
                      variant="body2"
                      noWrap
                      sx={{ color: fleetColors.primary, fontWeight: 500 }}
                    >
                      {link.label}
                    </Typography>
                    <OpenInNewIcon
                      sx={{
                        fontSize: fontSizes.caption,
                        color: fleetColors.primary,
                      }}
                    />
                  </Box>
                  <Typography variant="caption" noWrap color="text.secondary">
                    {link.subtitle}
                  </Typography>
                </Box>
              ))}
            </Stack>
          </Box>
        </Stack>
      </DialogContent>
    </Dialog>
  );
};
