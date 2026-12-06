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

import CheckIcon from '@mui/icons-material/Check';
import ErrorIcon from '@mui/icons-material/Error';
import OpenInNewIcon from '@mui/icons-material/OpenInNew';
import { Box, Link, Skeleton, Tooltip, Typography } from '@mui/material';
import { MouseEvent } from 'react';
import { Link as RouterLink } from 'react-router';

import { StatusPill } from '@/fleet/components/status_pill/status_pill';
import * as tk from '@/fleet/theme/tokens';
import {
  PhysicalSite,
  Platform,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import * as sh from './site_helpers';
import {
  MetricCell,
  PlatformCapacityCell,
} from './site_platform_summary_cells';
import { SitePhotoCarousel } from './site_shared';
import * as st from './site_styles';
import { PLATFORM_LOGOS } from './use_physical_sites';

interface SitePlatformSummaryProps {
  readonly site: PhysicalSite;
  readonly rollup: sh.SitePlatformRollupSummary;
  readonly onManagePhotos: (site: PhysicalSite) => void;
  readonly onAddFilters: () => void;
  readonly activePlatform?: Platform | null;
  readonly onSelectPlatform?: (platform: Platform) => void;
}

const c = tk.fleetColors;
const tone = tk.statusTones;
const stopRowClick = (e: MouseEvent) => e.stopPropagation();

const getHealthTone = (pct: number | null): tk.StatusTone =>
  pct === null
    ? 'neutral'
    : pct >= 85
      ? 'success'
      : pct >= 70
        ? 'warning'
        : 'error';

const DETAIL_PHOTO_WIDTH = 360;
const DETAIL_PHOTO_HEIGHT = 240;

export const SitePlatformSummary = ({
  site,
  rollup,
  onManagePhotos,
  onAddFilters,
  activePlatform = null,
  onSelectPlatform,
}: SitePlatformSummaryProps) => {
  const rowCount = rollup.rows.length;
  const isMulti = rowCount > 1;
  const isInteractive = isMulti && Boolean(onSelectPlatform);
  const isDense = rowCount >= 3;
  const totalDevices = rollup.totalDevices ?? 0;
  const iconPx = isDense ? tk.iconSizes.inline : tk.iconSizes.logo;
  const py = isDense ? 1.125 : isMulti ? 1.5 : 2;

  const renderPlatformRow = (row: sh.SitePlatformRollupRow, idx: number) => {
    const logo = PLATFORM_LOGOS[row.platform];
    const isSel = isInteractive && activePlatform === row.platform;
    const isPrevSel =
      isInteractive &&
      idx > 0 &&
      activePlatform === rollup.rows[idx - 1]?.platform;
    const isCros = row.platform === Platform.CHROMEOS;
    const b = sh.getPlatformOverviewBreakdown(row);
    const cap = sh.getPlatformOverviewCapacity(row);
    const rowTotal = row.total ?? 0;
    const totalText = row.total !== null ? row.total.toLocaleString() : '—';
    const sharePct =
      isMulti && totalDevices > 0 && row.total !== null
        ? sh.formatHealthyPercentage((rowTotal / totalDevices) * 100)
        : null;
    const healthyPct =
      row.healthyPercent !== null
        ? sh.formatHealthyPercentage(row.healthyPercent)
        : null;
    const statusLabel = row.isError
      ? 'metrics unavailable'
      : row.isHealthTbd
        ? 'Health TBD'
        : healthyPct
          ? `${healthyPct} ${isCros ? 'healthy' : 'in service'}`
          : '—';
    const repairCount = b?.repairCount ?? 0;
    const selectRow = () => onSelectPlatform?.(row.platform);

    return (
      <Box
        key={`${row.platform}-${row.filter}`}
        data-testid={`site-platform-row-${row.platform}`}
        onClick={isInteractive ? selectRow : undefined}
        sx={st.getSummaryRowSx(idx, isInteractive, isSel, isPrevSel, py)}
      >
        <Box sx={st.getRowIdentityColSx(isSel)}>
          {logo && (
            <Box component="img" src={logo} alt="" sx={st.platformLogoLgSx} />
          )}
          <Box sx={{ ...st.metricColSx, gap: 0.5 }}>
            {isInteractive ? (
              <Typography
                variant="subtitle1"
                component="h2"
                sx={{ m: 0, maxWidth: '100%' }}
              >
                <Box
                  component="button"
                  type="button"
                  aria-pressed={isSel}
                  aria-label={`${row.label}: ${totalText} devices, ${statusLabel}. Select to view breakdown below.`}
                  onClick={(e) => {
                    e.stopPropagation();
                    selectRow();
                  }}
                  sx={st.getRowSelectorBtnSx(isSel)}
                >
                  {row.label}
                </Box>
              </Typography>
            ) : (
              <Typography
                variant="subtitle1"
                component="h2"
                noWrap
                sx={st.getRowTitleSx(false)}
              >
                {row.label}
              </Typography>
            )}
            {row.isLoading ? (
              <Skeleton
                variant="rounded"
                width={84}
                height={tk.controlHeights.chipCompact}
              />
            ) : row.isError ? null : row.isHealthTbd ? (
              <Tooltip title="Browser health definition pending (b/570719011)">
                <Box component="span" tabIndex={0} sx={st.helpPillTriggerSx}>
                  <StatusPill tone="neutral" size="compact" dot={false}>
                    Health TBD
                  </StatusPill>
                </Box>
              </Tooltip>
            ) : (
              <StatusPill
                tone={getHealthTone(row.healthyPercent)}
                size="compact"
              >
                {statusLabel}
              </StatusPill>
            )}
          </Box>
        </Box>

        <MetricCell
          label="Total devices"
          value={totalText}
          dense={isDense}
          loading={row.isLoading}
          sub={sharePct ? `${sharePct} of site` : undefined}
        />

        {row.isError ? (
          <Typography
            variant="caption"
            color="error"
            sx={{ gridColumn: { md: 'span 3' }, alignSelf: 'center' }}
          >
            Failed to load metrics
          </Typography>
        ) : row.isHealthTbd ? (
          <Box sx={{ ...st.metricColSx, gridColumn: { md: 'span 3' } }}>
            <Typography component="span" sx={st.metricLabelSx}>
              Health status
            </Typography>
            <Typography
              variant="body2"
              sx={{ color: c.textSecondary, lineHeight: 1.35 }}
            >
              Unified health definition pending{' '}
              <Link
                href={sh.BROWSER_HEALTH_TRACKING_BUG_URL}
                target="_blank"
                rel="noreferrer"
                onClick={stopRowClick}
                underline="hover"
                aria-label="Browser health TBD (b/570719011)"
                sx={st.viewDevicesLinkSx}
              >
                (b/570719011)
                <OpenInNewIcon sx={{ fontSize: tk.fontSizes.caption }} />
              </Link>
            </Typography>
          </Box>
        ) : (
          <>
            <MetricCell
              label={b?.healthyLabel ?? (isCros ? 'Healthy' : 'In service')}
              value={(b?.healthyCount ?? 0).toLocaleString()}
              icon={
                <CheckIcon sx={{ fontSize: iconPx, color: tone.success.dot }} />
              }
              dense={isDense}
              loading={row.isLoading}
              sub={b?.healthySubText}
            />
            <MetricCell
              label="Manual repair"
              value={repairCount.toLocaleString()}
              icon={
                <ErrorIcon
                  sx={{
                    fontSize: iconPx,
                    color: repairCount > 0 ? tone.error.dot : c.textTertiary,
                  }}
                />
              }
              dense={isDense}
              loading={row.isLoading}
              to={b?.repairUrl}
              ariaLabel={`${repairCount.toLocaleString()} ${row.label} devices needing manual repair`}
              sub={b?.repairSubText ?? undefined}
            />
            <PlatformCapacityCell
              row={row}
              cap={cap}
              isDense={isDense}
              iconPx={iconPx}
            />
          </>
        )}

        <Box sx={st.rowActionColSx}>
          <Link
            component={RouterLink}
            to={row.url}
            onClick={stopRowClick}
            underline="hover"
            aria-label={`Open ${row.label} devices`}
            sx={st.viewDevicesLinkSx}
          >
            View devices
            <OpenInNewIcon sx={{ fontSize: tk.fontSizes.caption }} />
          </Link>
          {isInteractive && isSel && (
            <Typography variant="caption" sx={{ color: c.textTertiary }}>
              Showing below
            </Typography>
          )}
        </Box>
      </Box>
    );
  };

  return (
    <Box
      data-testid={`site-detail-hero-${site.id}`}
      sx={{
        display: 'grid',
        gridTemplateColumns: {
          xs: '1fr',
          lg: `${DETAIL_PHOTO_WIDTH}px minmax(0, 1fr)`,
        },
        gap: 1.5,
        alignItems: 'stretch',
      }}
    >
      <Box
        sx={{
          ...st.outlinedCardSx,
          display: 'flex',
          alignSelf: { lg: 'start' },
        }}
      >
        <SitePhotoCarousel
          key={site.id}
          site={site}
          onManagePhotos={onManagePhotos}
          sx={{
            width: '100%',
            height: { xs: 200, lg: DETAIL_PHOTO_HEIGHT },
            flex: 1,
          }}
        />
      </Box>
      <Box
        sx={{
          ...st.outlinedCardSx,
          display: 'flex',
          flexDirection: 'column',
          minHeight: { lg: DETAIL_PHOTO_HEIGHT },
          minWidth: 0,
        }}
      >
        {rowCount === 0 ? (
          <Box data-testid="site-platform-summary-empty" sx={st.summaryEmptySx}>
            <Typography variant="body2" color="text.secondary">
              No platform filters configured for this site yet.
            </Typography>
            <Link
              component="button"
              type="button"
              variant="body2"
              underline="hover"
              onClick={onAddFilters}
              sx={{ fontWeight: 500 }}
            >
              Add filters
            </Link>
          </Box>
        ) : (
          rollup.rows.map((row, idx) => renderPlatformRow(row, idx))
        )}
      </Box>
    </Box>
  );
};
