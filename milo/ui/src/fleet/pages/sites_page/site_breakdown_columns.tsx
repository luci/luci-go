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

import { Box, Link, Tooltip, Typography } from '@mui/material';
import { Link as RouterLink } from 'react-router';

import { FC_ColumnDef } from '@/fleet/components/fc_data_table/use_fc_data_table';
import * as tk from '@/fleet/theme/tokens';

import {
  PlatformBreakdownConfig,
  SiteBreakdownRow,
} from './site_breakdown_helpers';
import * as sh from './site_helpers';
import { HealthIndicator } from './site_platform_rollup';
import * as st from './site_styles';

type CellArgs = { readonly row: { readonly original: SiteBreakdownRow } };

const c = tk.fleetColors;

const renderGroupCell = ({ row: { original: r } }: CellArgs) =>
  r.devicesUrl && r.value ? (
    <Link
      component={RouterLink}
      to={r.devicesUrl}
      underline="hover"
      sx={st.monoCodeSx}
    >
      {r.displayValue}
    </Link>
  ) : (
    <Typography
      component="span"
      variant="body2"
      color="text.secondary"
      sx={{ ...st.monoCodeSx, fontStyle: 'italic' }}
    >
      {r.displayValue}
    </Typography>
  );

const renderTotalCell = ({ row: { original: r } }: CellArgs) => (
  <Box component="span" sx={st.inlineBaselineSx}>
    <Box component="span" sx={{ fontWeight: 600 }}>
      {r.total.toLocaleString()}
    </Box>
    {r.sharePercent !== null && (
      <Typography
        component="span"
        variant="caption"
        color="text.secondary"
        sx={st.tnumSx}
      >
        {sh.formatHealthyPercentage(r.sharePercent)}
      </Typography>
    )}
  </Box>
);

const renderHealthCell = ({ row: { original: r } }: CellArgs) => (
  <HealthIndicator state={{ healthyPercent: r.healthyPercent }} />
);

const renderCount = (n: number | null, muted = false) => (
  <Box
    component="span"
    sx={muted ? { color: c.textSecondary, ...st.tnumSx } : st.tnumSx}
  >
    {(n ?? 0).toLocaleString()}
  </Box>
);
const renderPrimaryCell = ({ row: { original: r } }: CellArgs) =>
  renderCount(r.primaryHealthyCount);
const renderRecovCell = ({ row: { original: r } }: CellArgs) =>
  renderCount(r.recoveringCount, true);

const renderRepairCell = ({ row: { original: r } }: CellArgs) => {
  const n = r.repairCount ?? 0;
  const txt = n.toLocaleString();
  if (n > 0 && r.repairUrl) {
    return (
      <Link
        component={RouterLink}
        to={r.repairUrl}
        underline="hover"
        aria-label={`${txt} manual repair in ${r.displayValue}`}
        sx={{ color: tk.statusTones.error.fg, fontWeight: 600, ...st.tnumSx }}
      >
        {txt}
      </Link>
    );
  }
  const color = n > 0 ? tk.statusTones.error.fg : c.textTertiary;
  return (
    <Box component="span" sx={{ color, ...st.tnumSx }}>
      {txt}
    </Box>
  );
};

const renderBrowserTbdCell = () => (
  <Tooltip title="Browser health definition pending (see b/570719011 in the Browser row above)">
    <Box
      component="span"
      tabIndex={0}
      sx={{
        ...st.helpPillTriggerSx,
        fontSize: tk.fontSizes.caption,
        color: c.textTertiary,
      }}
    >
      TBD
    </Box>
  </Tooltip>
);

const numCol = (
  id: keyof SiteBreakdownRow,
  header: string,
  size: number,
  Cell: FC_ColumnDef<SiteBreakdownRow>['Cell'],
): FC_ColumnDef<SiteBreakdownRow> => ({
  accessorKey: id,
  id,
  header,
  size,
  ...st.rightAlignColProps,
  Cell,
});

export function buildSiteBreakdownColumns(
  cfg: PlatformBreakdownConfig | undefined,
  dimensionLabel: string,
): FC_ColumnDef<SiteBreakdownRow>[] {
  const base: FC_ColumnDef<SiteBreakdownRow>[] = [
    {
      accessorKey: 'displayValue',
      id: 'displayValue',
      header: dimensionLabel,
      size: 280,
      Cell: renderGroupCell,
    },
    numCol('total', 'Devices', 130, renderTotalCell),
  ];
  if (!cfg || cfg.isHealthTbd) {
    // TODO(b/570719011): Add Browser health columns once unified Browser health lands.
    return [
      ...base,
      {
        id: 'health',
        header: 'Health',
        enableSorting: false,
        size: 110,
        ...st.rightAlignColProps,
        Cell: renderBrowserTbdCell,
      },
    ];
  }
  return [
    ...base,
    numCol('healthyPercent', 'Health', 110, renderHealthCell),
    numCol(
      'primaryHealthyCount',
      cfg.primaryHealthyLabel ?? 'Ready',
      105,
      renderPrimaryCell,
    ),
    numCol(
      'recoveringCount',
      cfg.recoveringLabel ?? 'Recovering',
      110,
      renderRecovCell,
    ),
    numCol(
      'repairCount',
      cfg.repairLabel ?? 'Manual repair',
      120,
      renderRepairCell,
    ),
  ];
}
