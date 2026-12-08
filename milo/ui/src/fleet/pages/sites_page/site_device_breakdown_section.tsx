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

import ClearIcon from '@mui/icons-material/Clear';
import SearchIcon from '@mui/icons-material/Search';
import {
  Alert,
  Box,
  Button,
  Chip,
  IconButton,
  InputAdornment,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material';
import { MaterialReactTable, MRT_SortingState } from 'material-react-table';
import { useMemo, useState } from 'react';

import { useFCDataTable } from '@/fleet/components/fc_data_table/use_fc_data_table';
import { StatusPill } from '@/fleet/components/status_pill/status_pill';
import { actionRowSx } from '@/fleet/theme/recipes';
import * as tk from '@/fleet/theme/tokens';
import { getErrorMessage } from '@/fleet/utils/errors';
import { Platform } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { buildSiteBreakdownColumns } from './site_breakdown_columns';
import {
  BreakdownDimensionSpec,
  getPlatformBreakdownConfig,
  SiteBreakdownRow,
} from './site_breakdown_helpers';
import * as sh from './site_helpers';
import * as st from './site_styles';
import { PLATFORM_LOGOS } from './use_physical_sites';
import {
  BREAKDOWN_MAX_PAGES,
  BREAKDOWN_PAGE_SIZE,
  useSiteDeviceBreakdown,
} from './use_site_device_breakdown';

interface SiteDeviceBreakdownSectionProps {
  readonly rollup: sh.SitePlatformRollupSummary;
  readonly activePlatform: Platform | null;
  readonly activeDimension: BreakdownDimensionSpec | null;
  readonly onSelectDimension: (dimensionId: string) => void;
}

const c = tk.fleetColors;
const DEFAULT_SORTING: MRT_SortingState = [{ id: 'total', desc: true }];
const MAX_BREAKDOWN_RECORDS = (
  BREAKDOWN_PAGE_SIZE * BREAKDOWN_MAX_PAGES
).toLocaleString();

export const SiteDeviceBreakdownSection = ({
  rollup,
  activePlatform,
  activeDimension,
  onSelectDimension,
}: SiteDeviceBreakdownSectionProps) => {
  const rows = rollup.rows;
  const activeRow = rows.find((r) => r.platform === activePlatform) ?? rows[0];
  const platform = activeRow?.platform ?? null;
  const cfg =
    platform !== null ? getPlatformBreakdownConfig(platform) : undefined;
  const dimension = activeDimension ?? cfg?.dimensions[0] ?? null;
  const scopeKey = `${platform ?? 'none'}:${dimension?.id ?? 'none'}`;
  const [searchState, setSearchState] = useState({ key: scopeKey, query: '' });
  const searchQuery = searchState.key === scopeKey ? searchState.query : '';
  const setSearchQuery = (query: string) =>
    setSearchState({ key: scopeKey, query });

  const [sortState, setSortState] = useState<{
    platform: Platform | null;
    sorting: MRT_SortingState;
  }>({ platform, sorting: DEFAULT_SORTING });
  const sorting =
    sortState.platform === platform ? sortState.sorting : DEFAULT_SORTING;

  const breakdown = useSiteDeviceBreakdown(
    platform,
    activeRow?.filter ?? '',
    dimension,
    activeRow?.total ?? null,
  );
  const filteredRows = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return q
      ? breakdown.rows.filter((r) => r.displayValue.toLowerCase().includes(q))
      : breakdown.rows;
  }, [breakdown.rows, searchQuery]);
  const columns = useMemo(
    () => buildSiteBreakdownColumns(cfg, dimension?.label ?? 'Group'),
    [cfg, dimension?.label],
  );
  const plural = dimension?.pluralLabel ?? 'groups';
  const table = useFCDataTable({
    ...st.breakdownTableOptions,
    columns,
    data: filteredRows as SiteBreakdownRow[],
    state: { isLoading: breakdown.isLoading, sorting },
    onSortingChange: (updater) =>
      setSortState((prev) => {
        const current =
          prev.platform === platform ? prev.sorting : DEFAULT_SORTING;
        return {
          platform,
          sorting: typeof updater === 'function' ? updater(current) : updater,
        };
      }),
    renderEmptyRowsFallback: () => (
      <Box sx={{ py: 4, textAlign: 'center' }}>
        <Typography variant="body2" color="text.secondary">
          {searchQuery.trim()
            ? `No ${plural} match "${searchQuery.trim()}".`
            : `No ${plural} found for this site.`}
        </Typography>
      </Box>
    ),
  });

  if (rows.length === 0) return null;

  const countLbl =
    searchQuery.trim() && breakdown.rows.length > 0
      ? `${filteredRows.length.toLocaleString()} of ${breakdown.rows.length.toLocaleString()} ${plural}`
      : `${breakdown.rows.length.toLocaleString()} ${plural}`;

  return (
    <Box data-testid="site-breakdown-section" sx={st.breakdownSectionCardSx}>
      <Box sx={{ ...st.sectionBarBaseSx, py: 1, bgcolor: c.surface }}>
        <Box sx={{ ...actionRowSx, gap: 1, flexWrap: 'wrap' }}>
          {rows.length > 1 && activeRow && (
            <Box
              sx={{
                ...actionRowSx,
                gap: 0.65,
                pr: 1.25,
                mr: 0.25,
                borderRight: tk.borders.divider,
              }}
            >
              {PLATFORM_LOGOS[activeRow.platform] && (
                <Box
                  component="img"
                  src={PLATFORM_LOGOS[activeRow.platform]}
                  alt=""
                  sx={st.smallLogoSx}
                />
              )}
              <Typography
                variant="caption"
                fontWeight={600}
                color="text.primary"
              >
                {activeRow.label}
              </Typography>
            </Box>
          )}
          <Typography
            variant="caption"
            color="text.secondary"
            fontWeight={500}
            sx={{ mr: 0.25 }}
          >
            Group by
          </Typography>
          <Box
            role="group"
            aria-label="Group devices by"
            sx={{ ...actionRowSx, gap: 0.75, flexWrap: 'wrap' }}
          >
            {(cfg?.dimensions ?? []).map((dim) => (
              <Chip
                key={dim.id}
                label={dim.label}
                variant="outlined"
                size="small"
                clickable
                aria-pressed={dim.id === dimension?.id}
                onClick={() => onSelectDimension(dim.id)}
                sx={st.dimensionChipSx}
              />
            ))}
          </Box>
          {!breakdown.isLoading && !breakdown.isError && (
            <>
              <Typography
                variant="caption"
                color="text.secondary"
                sx={{ ml: 0.5, ...st.tnumSx }}
              >
                {countLbl}
              </Typography>
              {breakdown.isTruncated && (
                <Tooltip
                  title={
                    `Showing the first ${MAX_BREAKDOWN_RECORDS} count records; the trailing ` +
                    'group is omitted to avoid partial counts. Refine the ' +
                    'site filter for complete results.'
                  }
                >
                  <Box component="span" tabIndex={0} sx={st.helpPillTriggerSx}>
                    <StatusPill tone="warning" size="compact">
                      Partial (first {MAX_BREAKDOWN_RECORDS} records)
                    </StatusPill>
                  </Box>
                </Tooltip>
              )}
            </>
          )}
        </Box>

        <TextField
          size="small"
          value={searchQuery}
          onChange={(e) => setSearchQuery(e.target.value)}
          placeholder={`Filter ${plural}...`}
          sx={{ width: { xs: '100%', sm: 220 } }}
          slotProps={{
            htmlInput: { 'aria-label': `Filter ${plural}` },
            input: {
              sx: st.breakdownSearchInputSx,
              startAdornment: (
                <InputAdornment position="start">
                  <SearchIcon
                    sx={{ ...st.ctrlIconSx, color: c.textTertiary }}
                  />
                </InputAdornment>
              ),
              endAdornment: searchQuery ? (
                <InputAdornment position="end">
                  <IconButton
                    size="small"
                    aria-label="Clear breakdown filter"
                    onClick={() => setSearchQuery('')}
                    edge="end"
                  >
                    <ClearIcon sx={st.ctrlIconSx} />
                  </IconButton>
                </InputAdornment>
              ) : undefined,
            },
          }}
        />
      </Box>

      {breakdown.isError ? (
        <Box sx={{ p: 2 }}>
          <Alert
            severity="error"
            action={
              <Button color="inherit" size="small" onClick={breakdown.refetch}>
                Retry
              </Button>
            }
          >
            {getErrorMessage(breakdown.error, 'load device breakdown')}
          </Alert>
        </Box>
      ) : (
        <MaterialReactTable table={table} />
      )}
    </Box>
  );
};
