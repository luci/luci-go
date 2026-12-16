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

import { Box, Typography } from '@mui/material';
import { useCallback, useMemo } from 'react';

import { RecoverableErrorBoundary } from '@/common/components/error_handling';
import { FilterBar } from '@/fleet/components/filter_dropdown/filter_bar';
import { LoggedInBoundary } from '@/fleet/components/logged_in_boundary';
import { FILTERS_PARAM_KEY } from '@/fleet/constants/param_keys';
import { FleetHelmet } from '@/fleet/layouts/fleet_helmet';
import { HealthTooltip } from '@/fleet/pages/chromeos/health/health_tooltip';
import { focusRingSx } from '@/fleet/theme/recipes';
import { WarningNotifications } from '@/fleet/utils/use_warnings';
import { AndroidPageWorkspace } from '@/fleet/workspaces';
import { TrackLeafRoutePageView } from '@/generic_libs/components/google_analytics';
import { useSyncedSearchParams } from '@/generic_libs/hooks/synced_search_params';
import { AndroidHealthSlice } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { normalizeFilterForComparison } from './android_health_filters';
import { AndroidHealthSlicesRibbon } from './android_health_slices_ribbon';
import { FleetUtilizationTrendsCard } from './fleet_utilization_trends_card';
import { useAndroidHealthFilters } from './use_android_health_filters';
import {
  useDefaultAndroidSlice,
  useDefaultAndroidSliceSync,
} from './use_android_health_slices';
import { UTILIZATION_BUCKETS } from './utilization_metrics';
import { UtilizationRankingCard } from './utilization_ranking_card';

const FOUR_STATE_UTILIZATION_TOOLTIP_CONTENT = (
  <Box sx={{ p: 0.5 }}>
    <Typography
      variant="caption"
      display="block"
      sx={{ fontWeight: 'bold', mb: 0.5 }}
    >
      4-State Utilization Definitions:
    </Typography>
    {UTILIZATION_BUCKETS.map((bucket) => (
      <Typography
        key={bucket.key}
        variant="caption"
        display="block"
        sx={{ mb: 0.5 }}
      >
        • <b>{bucket.label}:</b> {bucket.description}
      </Typography>
    ))}
  </Box>
);

export interface AndroidHealthPageProps {
  readonly workspace: AndroidPageWorkspace;
}

const AndroidHealthPageContent = ({ workspace }: AndroidHealthPageProps) => {
  const [, setSearchParams] = useSyncedSearchParams();
  const sharedDefaultSlice = useDefaultAndroidSlice(workspace);

  useDefaultAndroidSliceSync(workspace, sharedDefaultSlice);

  const { filterValues, aip160, isLoading, warnings, setFiltersBatch } =
    useAndroidHealthFilters(workspace);

  const activeFilter = aip160();

  const filterCategoryDatas = useMemo(
    () => (filterValues ? Object.values(filterValues) : []),
    [filterValues],
  );

  const handleSelectSlice = useCallback(
    (slice: AndroidHealthSlice) => {
      const sliceFilter = slice.filter.trim();
      const normSlice = normalizeFilterForComparison(sliceFilter);
      setSearchParams((prev) => {
        const next = new URLSearchParams(prev);
        const currentNorm = normalizeFilterForComparison(
          next.get(FILTERS_PARAM_KEY),
        );
        if (normSlice && currentNorm === normSlice) {
          next.delete(FILTERS_PARAM_KEY);
        } else if (sliceFilter) {
          next.set(FILTERS_PARAM_KEY, sliceFilter);
        } else {
          next.delete(FILTERS_PARAM_KEY);
        }
        return next;
      });
    },
    [setSearchParams],
  );

  const handleFilterByCohort = useCallback(
    (cohortType: 'run_target' | 'host_group', cohortValue: string) => {
      setFiltersBatch({ [cohortType]: [cohortValue] });
    },
    [setFiltersBatch],
  );

  const filterPlaceholder =
    workspace === 'Pixel'
      ? 'Add a filter (e.g. "run_target" or "lab_name")'
      : 'Add a filter (e.g. "run_target" or "host_group")';

  return (
    <Box sx={{ p: 4, minHeight: '100vh' }}>
      <FleetHelmet pageTitle={`${workspace} Health`} />
      <Box sx={{ maxWidth: 1400, mx: 'auto' }}>
        <WarningNotifications warnings={warnings} />

        {/* Zone 1: Header (matches ChromeOS HealthPage) */}
        <Box sx={{ mb: 4 }}>
          <Typography
            variant="h4"
            component="h1"
            sx={{ fontWeight: 'bold', mb: 0.5 }}
          >
            {workspace} Health
          </Typography>
          <Typography variant="subtitle1" color="text.secondary">
            Track health and{' '}
            <HealthTooltip
              variant="standard"
              title={FOUR_STATE_UTILIZATION_TOOLTIP_CONTENT}
            >
              <Box
                component="span"
                tabIndex={0}
                data-testid="android-health-4state-help"
                sx={{
                  ...focusRingSx,
                  borderBottom: '1px dashed',
                  borderColor: 'text.secondary',
                  cursor: 'help',
                  color: 'text.primary',
                  fontWeight: 500,
                  transition: 'all 0.15s ease-in-out',
                  '&:hover, &:focus-visible': {
                    color: 'primary.main',
                    borderColor: 'primary.main',
                  },
                }}
              >
                4-state utilization
              </Box>
            </HealthTooltip>{' '}
            across {workspace} labs.
          </Typography>
        </Box>

        {/* Zone 2: Global Filter Bar */}
        <Box sx={{ mb: 3 }}>
          <FilterBar
            filterCategoryDatas={filterCategoryDatas}
            isLoading={isLoading || filterValues === undefined}
            searchPlaceholder={filterPlaceholder}
          />
        </Box>

        {/* Zone 3: Saved Health Slices Ribbon */}
        <AndroidHealthSlicesRibbon
          workspace={workspace}
          globalFilter={activeFilter}
          defaultSliceId={sharedDefaultSlice.defaultSliceId}
          setDefaultSliceId={sharedDefaultSlice.setDefaultSliceId}
          onSelectSlice={handleSelectSlice}
        />

        {/* Zone 4: Main Analytics Grid (8fr 4fr on desktop, matches ChromeOS HealthPage) */}
        <Box
          sx={{
            display: 'grid',
            gridTemplateColumns: { xs: '1fr', lg: '8fr 4fr' },
            gap: 4,
            mb: 4,
            alignItems: 'stretch',
          }}
        >
          <Box
            sx={{
              display: 'flex',
              flexDirection: 'column',
              minWidth: 0,
            }}
          >
            <FleetUtilizationTrendsCard
              workspace={workspace}
              filter={activeFilter}
            />
          </Box>
          <Box
            sx={{
              display: 'flex',
              flexDirection: 'column',
              minWidth: 0,
            }}
          >
            <UtilizationRankingCard
              workspace={workspace}
              filter={activeFilter}
              onFilterByCohort={handleFilterByCohort}
            />
          </Box>
        </Box>
      </Box>
    </Box>
  );
};

export function Component({ workspace }: AndroidHealthPageProps) {
  const contentGroup =
    workspace === 'Pixel'
      ? 'fleet-console-pixel-health'
      : 'fleet-console-android-health';

  return (
    <TrackLeafRoutePageView contentGroup={contentGroup}>
      <RecoverableErrorBoundary key={contentGroup}>
        <LoggedInBoundary>
          <AndroidHealthPageContent workspace={workspace} />
        </LoggedInBoundary>
      </RecoverableErrorBoundary>
    </TrackLeafRoutePageView>
  );
}
