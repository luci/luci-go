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

import ChevronRightIcon from '@mui/icons-material/ChevronRight';
import OpenInNewIcon from '@mui/icons-material/OpenInNew';
import { Box, Link, Tooltip, Typography } from '@mui/material';
import { memo, useMemo } from 'react';
import { Link as RouterLink } from 'react-router';

import { useFeatureFlag } from '@/common/feature_flags';
import { FilterBar } from '@/fleet/components/filter_dropdown/filter_bar';
import { StatusPill } from '@/fleet/components/status_pill/status_pill';
import { enableAndroidRepairQueue } from '@/fleet/features';
import {
  actionRowSx,
  focusRingSx,
  subMetricRowSx,
} from '@/fleet/theme/recipes';
import * as tk from '@/fleet/theme/tokens';
import {
  HostingType,
  Platform,
  PlatformDeviceFilter,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import * as sh from './site_helpers';
import {
  HostingBadgePill,
  SitePlatformHostingControls,
} from './site_hosting_controls';
import * as ps from './use_physical_sites';

type RollupRow = sh.SitePlatformRollupSummary['rows'][number];
export type HealthStateLike = sh.HealthTooltipState;

const c = tk.fleetColors;
const bdr = tk.borders.divider;
const fs = tk.fontSizes.caption;
const tnumSx = { fontVariantNumeric: 'tabular-nums' } as const;
const rightSx = {
  textAlign: 'right',
  whiteSpace: 'nowrap',
  ...tnumSx,
} as const;
const cellFlexRightSx = {
  ...rightSx,
  display: 'inline-flex',
  justifyContent: 'flex-end',
  alignItems: 'center',
} as const;
const betweenSx = {
  ...actionRowSx,
  flexWrap: 'nowrap',
  justifyContent: 'space-between',
} as const;
const inlineSx = {
  ...actionRowSx,
  flexWrap: 'nowrap',
  gap: 0.75,
  minWidth: 0,
} as const;
const linkSx = { fontSize: fs, fontWeight: 500, ...tnumSx } as const;
const previewLinkSx = {
  ...linkSx,
  display: 'inline-flex',
  alignItems: 'center',
  gap: 0.375,
  whiteSpace: 'nowrap',
} as const;
const previewIconSx = { fontSize: fs } as const;
const colSx = { display: 'flex', flexDirection: 'column', gap: 0.75 } as const;
const logoSx = {
  width: 16,
  height: 16,
  objectFit: 'contain',
  flexShrink: 0,
} as const;
const cleanRowSx = {
  display: 'grid',
  gridTemplateColumns:
    'minmax(0, 1fr) minmax(56px, auto) minmax(52px, auto) 64px',
  alignItems: 'center',
  columnGap: 1.5,
  minHeight: 34,
  py: 0.5,
} as const;
const headerRowSx = {
  ...cleanRowSx,
  minHeight: 24,
  py: 0,
  pb: 0.625,
  borderBottom: bdr,
} as const;
const totalRowSx = {
  ...cleanRowSx,
  borderTop: tk.borders.default,
  pt: 0.75,
  mt: 0.25,
} as const;
const colHeadSx = {
  ...rightSx,
  color: c.textTertiary,
  fontWeight: 500,
} as const;
const BROKEN_COL_PAD = 1.25;
const TOTAL_COL_PAD = 0.75;
const mutedCellSx = {
  fontSize: fs,
  color: c.textTertiary,
  pr: BROKEN_COL_PAD,
} as const;
const mutedTotalCellSx = {
  fontSize: fs,
  color: c.textTertiary,
  pr: TOTAL_COL_PAD,
} as const;
const metricLinkSx = {
  ...subMetricRowSx,
  ...linkSx,
  display: 'inline-flex',
  py: 0.25,
} as const;
const totalLinkSx = { ...metricLinkSx, px: TOTAL_COL_PAD } as const;
const zeroBrokenLinkSx = {
  ...metricLinkSx,
  color: c.textTertiary,
  px: BROKEN_COL_PAD,
  '&:hover': { ...subMetricRowSx['&:hover'], color: c.primary },
} as const;
const brokenPillLinkSx = {
  ...focusRingSx,
  display: 'inline-flex',
  borderRadius: tk.radii.pill,
  '&:hover:not(:focus-visible)': {
    outline: `1px solid ${tk.statusTones.error.dot}`,
  },
} as const;
const pillChevronSx = {
  fontSize: tk.fontSizes.caption,
  ml: -0.5,
  mr: -0.5,
} as const;
const healthTooltipTriggerSx = {
  ...focusRingSx,
  display: 'inline-flex',
  cursor: 'help',
  borderRadius: tk.radii.sm,
} as const;
const emptyRowSx = { ...betweenSx, minHeight: 30, py: 0.375 } as const;
const filterCardSx = { ...colSx, py: 0.5, gap: 0.75 } as const;

// TODO(b/570719011): Replace Browser TBD links once a unified Browser health
// definition is established across Swarming and UFS.
const BrowserHealthTbdLink = () => (
  <Tooltip title="Browser health definition is TBD (b/570719011)">
    <Link
      href={sh.BROWSER_HEALTH_TRACKING_BUG_URL}
      target="_blank"
      rel="noreferrer"
      underline="hover"
      aria-label="Browser health TBD (b/570719011)"
      sx={{ fontSize: fs, fontWeight: 500, color: c.primary }}
    >
      TBD
    </Link>
  </Tooltip>
);

export const HealthIndicator = ({ state }: { state: HealthStateLike }) => {
  const pct = state.healthyPercent ?? state.overallHealthyPercent ?? null;
  const isTbd = Boolean(state.isHealthTbd ?? state.isAllHealthTbd);
  const isLoading = Boolean(state.isLoading ?? state.isAnyLoading);
  const isError = Boolean(state.isError ?? state.isAnyError);
  const st = tk.statusTones;
  if (isError || isLoading || (pct === null && !isTbd)) {
    const color = isError ? st.error.fg : c.textSecondary;
    const txt = isError ? 'Error' : isLoading ? '...' : '—';
    return (
      <Box component="span" sx={{ fontSize: fs, color }}>
        {txt}
      </Box>
    );
  }
  if (isTbd) return <BrowserHealthTbdLink />;
  const t = pct! >= 85 ? st.success : pct! >= 70 ? st.warning : st.error;
  const tooltip = sh.formatHealthTooltip(state);
  const sx = {
    ...inlineSx,
    justifyContent: 'flex-end',
    gap: 0.5,
    ...linkSx,
    color: t.fg,
    ...(tooltip ? healthTooltipTriggerSx : {}),
  };
  const dotSx = {
    width: 6,
    height: 6,
    borderRadius: tk.radii.pill,
    bgcolor: t.dot,
  };
  const indicator = (
    <Box component="span" tabIndex={tooltip ? 0 : undefined} sx={sx}>
      <Box component="span" aria-hidden="true" sx={dotSx} />
      {sh.formatHealthyPercentage(pct!)}
    </Box>
  );
  return tooltip ? (
    <Tooltip title={tooltip} placement="top" disableInteractive>
      {indicator}
    </Tooltip>
  ) : (
    indicator
  );
};

const BrokenCountCell = ({
  count,
  label,
  url,
  tooltip,
  isLoading,
}: {
  count: number | null;
  label: string;
  url: string | null;
  tooltip: string;
  isLoading: boolean;
}) => {
  if (isLoading || count === null || (count === 0 && !url)) {
    const txt = isLoading ? '...' : count === null ? '—' : '0';
    return (
      <Box component="span" sx={mutedCellSx}>
        {txt}
      </Box>
    );
  }
  if (!url) {
    return (
      <StatusPill tone="error" dot={false} size="compact">
        {count.toLocaleString()}
      </StatusPill>
    );
  }
  return (
    <Tooltip title={tooltip}>
      <Link
        component={RouterLink}
        to={url}
        aria-label={`${count.toLocaleString()} ${label} repairs`}
        underline={count === 0 ? 'hover' : 'none'}
        sx={count === 0 ? zeroBrokenLinkSx : brokenPillLinkSx}
      >
        {count === 0 ? (
          '0'
        ) : (
          <StatusPill tone="error" dot={false} size="compact">
            {count.toLocaleString()}
            <ChevronRightIcon aria-hidden="true" sx={pillChevronSx} />
          </StatusPill>
        )}
      </Link>
    </Tooltip>
  );
};

export interface SitePlatformRollupProps {
  readonly siteId?: string;
  readonly platformFilters: readonly PlatformDeviceFilter[] | undefined;
  readonly onAddFilters?: () => void;
}

export const SitePlatformRollup = (p: SitePlatformRollupProps) => {
  const { siteId, platformFilters, onAddFilters } = p;
  const showAndroidRepairs = useFeatureFlag(enableAndroidRepairQueue);
  const r = ps.useSitePlatformMetrics(platformFilters, siteId);
  if (r.rows.length === 0) {
    if (!onAddFilters) return null;
    return (
      <Box sx={emptyRowSx}>
        <Typography variant="caption" color="text.secondary" noWrap>
          No device filters configured
        </Typography>
        <Link
          component="button"
          type="button"
          variant="caption"
          underline="hover"
          onClick={onAddFilters}
          sx={linkSx}
        >
          Add filters
        </Link>
      </Box>
    );
  }
  const totCnt = r.isAnyError
    ? '—'
    : r.isAnyLoading
      ? '...'
      : (r.totalDevices?.toLocaleString() ?? '—');
  const totBroken = r.isAnyError
    ? '—'
    : r.isAnyLoading
      ? '...'
      : r.totalBroken !== null
        ? r.totalBroken.toLocaleString()
        : '—';
  const totalUnavailableTip = r.isAnyError
    ? 'Totals unavailable while a platform query failed'
    : '';

  return (
    <Box
      role="table"
      aria-label="Platform device health summary"
      sx={{ display: 'flex', flexDirection: 'column', width: '100%' }}
    >
      <Box role="row" sx={headerRowSx}>
        <Box role="columnheader" component="span" aria-label="Platform" />
        <Typography
          role="columnheader"
          variant="caption"
          sx={{ ...colHeadSx, pr: BROKEN_COL_PAD }}
        >
          Broken
        </Typography>
        <Typography
          role="columnheader"
          variant="caption"
          sx={{ ...colHeadSx, pr: TOTAL_COL_PAD }}
        >
          Total
        </Typography>
        <Typography role="columnheader" variant="caption" sx={colHeadSx}>
          Health
        </Typography>
      </Box>
      {r.rows.map((row, idx) => {
        const logo = ps.PLATFORM_LOGOS[row.platform];
        const hasTotal = row.isLoading || row.total !== null;
        const cnt = row.isLoading ? '...' : (row.total ?? 0).toLocaleString();
        const lbl = `${row.label} devices`;
        const rowBadge = r.sharedBadge
          ? null
          : sh.formatHostingBadge(row.hostingType, row.supportedBy);
        const repairsUrl =
          row.platform === Platform.ANDROID && !showAndroidRepairs
            ? null
            : row.repairsUrl;
        const repairsTooltip =
          row.platform === Platform.ANDROID &&
          !sh.isAndroidRepairQueueDefaultSite(siteId)
            ? `View ${row.label} repair metrics`
            : `View ${row.label} repair queue`;
        return (
          <Box
            role="row"
            key={`${row.platform}-${row.filter}`}
            data-testid={
              r.rows.length === 1 && idx === 0
                ? 'site-platform-rollup-total'
                : undefined
            }
            sx={{
              ...cleanRowSx,
              ...(idx > 0 ? { borderTop: bdr } : {}),
            }}
          >
            <Box role="cell" sx={inlineSx}>
              {logo && <Box component="img" src={logo} alt="" sx={logoSx} />}
              <Typography variant="caption" noWrap fontWeight={500}>
                {row.label}
              </Typography>
              {rowBadge && <HostingBadgePill badge={rowBadge} />}
            </Box>
            <Box role="cell" sx={cellFlexRightSx}>
              <BrokenCountCell
                count={row.brokenCount}
                label={row.label}
                url={repairsUrl}
                tooltip={repairsTooltip}
                isLoading={row.isLoading}
              />
            </Box>
            <Box role="cell" sx={cellFlexRightSx}>
              {hasTotal ? (
                <Tooltip title={`View ${lbl}`}>
                  <Link
                    component={RouterLink}
                    to={row.url}
                    aria-label={lbl}
                    underline="hover"
                    sx={totalLinkSx}
                  >
                    {cnt}
                  </Link>
                </Tooltip>
              ) : (
                <Box component="span" sx={mutedTotalCellSx}>
                  —
                </Box>
              )}
            </Box>
            <Box role="cell" sx={rightSx}>
              <HealthIndicator state={row} />
            </Box>
          </Box>
        );
      })}
      {r.rows.length > 1 && (
        <Box
          role="row"
          data-testid="site-platform-rollup-total"
          sx={totalRowSx}
        >
          <Box role="cell" sx={inlineSx}>
            <Typography variant="caption" fontWeight={600} noWrap>
              Total
            </Typography>
            {r.sharedBadge && <HostingBadgePill badge={r.sharedBadge} />}
          </Box>
          <Tooltip title={totalUnavailableTip}>
            <Typography
              role="cell"
              variant="caption"
              fontWeight={600}
              tabIndex={r.isAnyError ? 0 : undefined}
              sx={{
                ...rightSx,
                pr: BROKEN_COL_PAD,
                ...(r.isAnyError
                  ? { color: c.textTertiary, cursor: 'help' }
                  : {}),
              }}
            >
              {totBroken}
            </Typography>
          </Tooltip>
          <Tooltip title={totalUnavailableTip}>
            <Typography
              role="cell"
              variant="caption"
              fontWeight={600}
              tabIndex={r.isAnyError ? 0 : undefined}
              sx={{
                ...rightSx,
                pr: TOTAL_COL_PAD,
                ...(r.isAnyError
                  ? { color: c.textTertiary, cursor: 'help' }
                  : {}),
              }}
            >
              {totCnt}
            </Typography>
          </Tooltip>
          <Box role="cell" sx={rightSx}>
            <HealthIndicator state={r} />
          </Box>
        </Box>
      )}
    </Box>
  );
};

const EMPTY_DRAFT: sh.SitePlatformFilterDraft = {
  filter: '',
  hostingType: HostingType.HOSTING_TYPE_UNSPECIFIED,
  supportedBy: '',
};

interface FilterBarRowProps {
  readonly cfg: sh.SitePlatformConfig;
  readonly draft: sh.SitePlatformFilterDraft;
  readonly row?: RollupRow;
  readonly onChange: (
    platform: Platform,
    patch: Partial<sh.SitePlatformFilterDraft>,
  ) => void;
}

const SitePlatformFilterBarRow = memo(function SitePlatformFilterBarRow(
  p: FilterBarRowProps,
) {
  const { cfg, draft, row, onChange } = p;
  const fSt = ps.useSitePlatformFilterState(cfg.platform, draft.filter, (n) =>
    onChange(cfg.platform, { filter: n }),
  );
  const logo = ps.PLATFORM_LOGOS[cfg.platform];
  const cntTxt = row?.isError
    ? '—'
    : row?.isLoading
      ? '...'
      : row?.total !== null && row?.total !== undefined
        ? `${row.total.toLocaleString()} devices`
        : '—';
  const showHostingControls =
    Boolean(draft.filter.trim()) &&
    (cfg.platform === Platform.ANDROID ||
      draft.hostingType === HostingType.HOSTING_TYPE_SLAAS ||
      Boolean(draft.supportedBy.trim()));

  return (
    <Box data-testid={`site-filter-bar-${cfg.slug}`} sx={filterCardSx}>
      <Box sx={betweenSx}>
        <Box sx={inlineSx}>
          {logo && <Box component="img" src={logo} alt="" sx={logoSx} />}
          <Typography variant="caption" fontWeight={600}>
            {cfg.label}
          </Typography>
        </Box>
        {row ? (
          <Box sx={inlineSx}>
            <Link
              component={RouterLink}
              to={row.url}
              target="_blank"
              rel="noopener noreferrer"
              underline="hover"
              aria-label={
                !row.isError && !row.isLoading && row.total !== null
                  ? `${cntTxt} (${cfg.label}, opens in a new tab)`
                  : `View ${cfg.label} devices (opens in a new tab)`
              }
              sx={previewLinkSx}
            >
              {cntTxt}
              <OpenInNewIcon aria-hidden="true" sx={previewIconSx} />
            </Link>
            <HealthIndicator state={row} />
          </Box>
        ) : (
          <Typography variant="caption" color="text.secondary">
            No filter set
          </Typography>
        )}
      </Box>
      <FilterBar
        filterCategoryDatas={fSt.filterCategoryDatas}
        isLoading={fSt.isLoading}
        searchPlaceholder={cfg.placeholder}
        disableShortcut
      />
      {showHostingControls && (
        <SitePlatformHostingControls
          platformLabel={cfg.label}
          draft={draft}
          onChange={(patch) => onChange(cfg.platform, patch)}
        />
      )}
    </Box>
  );
});

export interface SitePlatformFilterEditorProps {
  readonly draftByPlatform: Partial<
    Record<Platform, sh.SitePlatformFilterDraft>
  >;
  readonly onChangeDraft: (
    platform: Platform,
    patch: Partial<sh.SitePlatformFilterDraft>,
  ) => void;
}

export const SitePlatformFilterEditor = memo(function SitePlatformFilterEditor(
  p: SitePlatformFilterEditorProps,
) {
  const { draftByPlatform, onChangeDraft } = p;
  const draft = useMemo(
    () => sh.buildPlatformFilters(draftByPlatform),
    [draftByPlatform],
  );
  const r = ps.useSitePlatformMetrics(draft);
  const totTxt = r.isAnyError
    ? '—'
    : r.isAnyLoading
      ? '...'
      : r.totalDevices !== null
        ? `${r.totalDevices.toLocaleString()} devices`
        : '—';

  return (
    <Box sx={{ ...colSx, gap: 1.25 }}>
      <Box sx={betweenSx}>
        <Typography variant="subtitle2">Device filters by platform</Typography>
        {r.rows.length > 0 && (
          <Box sx={inlineSx}>
            <Typography variant="caption" fontWeight={600} sx={tnumSx}>
              {`Total: ${totTxt}`}
            </Typography>
            <HealthIndicator state={r} />
          </Box>
        )}
      </Box>
      {sh.SUPPORTED_SITE_PLATFORMS.map((c) => (
        <SitePlatformFilterBarRow
          key={c.platform}
          cfg={c}
          draft={draftByPlatform[c.platform] ?? EMPTY_DRAFT}
          row={r.rows.find((x) => x.platform === c.platform)}
          onChange={onChangeDraft}
        />
      ))}
    </Box>
  );
});
