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

import WarningIcon from '@mui/icons-material/Warning';
import { Box, Link, Skeleton, Typography } from '@mui/material';
import { MouseEvent, ReactNode } from 'react';
import { Link as RouterLink } from 'react-router';

import * as tk from '@/fleet/theme/tokens';
import { Platform } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import * as sh from './site_helpers';
import * as st from './site_styles';

const c = tk.fleetColors;
const tone = tk.statusTones;
const stopRowClick = (e: MouseEvent) => e.stopPropagation();

interface MetricCellProps {
  readonly label: string;
  readonly value: ReactNode;
  readonly icon?: ReactNode;
  readonly sub?: ReactNode;
  readonly to?: string | null;
  readonly ariaLabel?: string;
  readonly dense?: boolean;
  readonly loading?: boolean;
}

export const MetricCell = ({
  label,
  value,
  icon,
  sub,
  to,
  ariaLabel,
  dense = false,
  loading = false,
}: MetricCellProps) => {
  const numSx = st.getMetricNumSx(dense);
  return (
    <Box sx={st.metricColSx}>
      <Typography component="span" sx={st.metricLabelSx}>
        {label}
      </Typography>
      {loading ? (
        <Skeleton width={dense ? 56 : 72} height={dense ? 26 : 32} />
      ) : to ? (
        <Link
          component={RouterLink}
          to={to}
          onClick={stopRowClick}
          underline="hover"
          aria-label={ariaLabel}
          sx={st.metricLinkSx}
        >
          {icon}
          <Box component="span" sx={numSx}>
            {value}
          </Box>
        </Link>
      ) : (
        <Box sx={{ display: 'inline-flex', alignItems: 'center', gap: 0.5 }}>
          {icon}
          <Box component="span" sx={numSx}>
            {value}
          </Box>
        </Box>
      )}
      {!loading && sub && (
        <Typography component="div" sx={st.metricSubSx}>
          {sub}
        </Typography>
      )}
    </Box>
  );
};

interface PlatformCapacityCellProps {
  readonly row: sh.SitePlatformRollupRow;
  readonly cap: sh.PlatformOverviewCapacity | null;
  readonly isDense: boolean;
  readonly iconPx: number;
}

export const PlatformCapacityCell = ({
  row,
  cap,
  isDense,
  iconPx,
}: PlatformCapacityCellProps) => {
  if (
    cap?.kind === 'hosts' ||
    ((row.platform === Platform.ANDROID || row.platform === Platform.PIXEL) &&
      row.isLoading)
  ) {
    const missing = cap?.missingHosts ?? 0;
    const aria = cap
      ? `${cap.primaryCount.toLocaleString()} / ${(cap.totalHosts ?? 0).toLocaleString()} hosts running`
      : undefined;
    return (
      <MetricCell
        label="Hosts running"
        value={
          <>
            {(cap?.primaryCount ?? 0).toLocaleString()}
            <Box
              component="span"
              sx={{
                fontSize: tk.fontSizes.label,
                fontWeight: 400,
                color: c.textTertiary,
              }}
            >
              {` / ${(cap?.totalHosts ?? 0).toLocaleString()}`}
            </Box>
          </>
        }
        icon={
          missing > 0 ? (
            <WarningIcon sx={{ fontSize: iconPx, color: tone.warning.dot }} />
          ) : undefined
        }
        dense={isDense}
        loading={row.isLoading}
        to={cap?.primaryUrl}
        ariaLabel={aria}
        sub={
          cap && missing > 0 && cap.secondaryUrl ? (
            <Link
              component={RouterLink}
              to={cap.secondaryUrl}
              onClick={stopRowClick}
              underline="hover"
              aria-label={cap.secondaryText}
              sx={{ color: tone.error.fg, fontWeight: 500 }}
            >
              {cap.secondaryText}
            </Link>
          ) : (
            cap?.secondaryText
          )
        }
      />
    );
  }
  if (
    cap?.kind === 'lease' ||
    (row.platform === Platform.CHROMEOS && row.isLoading)
  ) {
    return (
      <MetricCell
        label="Leased"
        value={(cap?.primaryCount ?? 0).toLocaleString()}
        dense={isDense}
        loading={row.isLoading}
        sub={cap?.secondaryText}
      />
    );
  }
  return <Box />;
};
