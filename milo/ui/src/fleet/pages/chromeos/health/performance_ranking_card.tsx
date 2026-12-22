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

import { Box, Button, ListItem, Typography } from '@mui/material';
import { useMemo, useState } from 'react';

import {
  ActiveEntityTarget,
  EntityDetailsModal,
} from '@/fleet/components/entity_details_modal';
import {
  CohortRankingCard,
  RankingDeltaBadge,
  RankingSortSelectOption,
  RankingTabOption,
} from '@/fleet/components/health/cohort_ranking_card';
import { getHealthStatus } from '@/fleet/components/health/health_status_utils';
import {
  calculate24hDelta,
  DeltaCalculationResult,
  formatDeltaLabel,
  HEALTH_COMPARISON_TOOLTIP,
} from '@/fleet/components/health/ranking_utils';
import {
  CHROMEOS_PLATFORM,
  generateDeviceListURL,
} from '@/fleet/constants/paths';
import { getFilterKey } from '@/fleet/pages/device_list_page/chromeos/chromeos_fields';
import { subMetricRowSx } from '@/fleet/theme/recipes';
import {
  combineAipFiltersWithParentheses,
  getFilterQueryString,
} from '@/fleet/utils/search_param';
import { TrendlineGrouping } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import {
  convertProtoCountsToBreakdown,
  DeviceStateBreakdown,
  HealthStatePopover,
  SegmentedHealthBar,
} from './state_breakdown';
import {
  getHourAlignedTimeWindow,
  RANKING_HOURS_WINDOW,
} from './time_window_utils';
import { useFleetAvailabilityTrends } from './use_fleet_availability_trends';

export type RankingEntityTab = 'models' | 'pools';
export type RankingSortOption = 'availability' | 'drop';

export interface PerformanceRankingCardProps {
  filter?: string;
  onSelectModel?: (model: string) => void;
  onSelectPool?: (pool: string) => void;
}

export interface RankedCohortItem extends DeltaCalculationResult {
  readonly name: string;
  readonly stateBreakdown?: DeviceStateBreakdown;
}

const ENTITY_TABS: readonly RankingTabOption<RankingEntityTab>[] = [
  { value: 'models', label: 'Models' },
  { value: 'pools', label: 'Pools' },
];

const SORT_OPTIONS: readonly RankingSortSelectOption<RankingSortOption>[] = [
  { value: 'availability', label: 'Availability' },
  { value: 'drop', label: 'Health Drop' },
];

export const PerformanceRankingCard = ({
  filter = '',
  onSelectModel,
  onSelectPool,
}: PerformanceRankingCardProps) => {
  const [entityTab, setEntityTab] = useState<RankingEntityTab>('models');
  const [sortBy, setSortBy] = useState<RankingSortOption>('drop');
  const [detailsTarget, setDetailsTarget] = useState<ActiveEntityTarget | null>(
    null,
  );

  const queryRequest = useMemo(() => {
    const { startTime, endTime } =
      getHourAlignedTimeWindow(RANKING_HOURS_WINDOW);
    return {
      grouping:
        entityTab === 'models'
          ? TrendlineGrouping.GROUP_BY_MODEL
          : TrendlineGrouping.GROUP_BY_POOL,
      startTime,
      endTime,
      filter,
    };
  }, [entityTab, filter]);

  // Uses GetFleetAvailabilityTrends until the dedicated QueryPerformanceRankings RPC lands.
  const { data, isLoading, isError } = useFleetAvailabilityTrends(queryRequest);

  const rankedItems = useMemo<readonly RankedCohortItem[]>(() => {
    if (!data?.series) return [];

    const list: RankedCohortItem[] = [];
    for (const s of data.series) {
      if (!s.name || s.name === 'Overall') continue;
      const points = s.points ?? [];
      const delta = calculate24hDelta(points);
      const activePoint =
        points.length > 0
          ? points.reduce(
              (freshest, point) =>
                (point.timestamp ?? '') > (freshest.timestamp ?? '')
                  ? point
                  : freshest,
              points[points.length - 1],
            )
          : undefined;
      const stateBreakdown = convertProtoCountsToBreakdown(
        activePoint?.stateCounts,
      );
      list.push({
        name: s.name,
        ...delta,
        stateBreakdown,
      });
    }

    if (sortBy === 'drop') {
      return list.sort((a, b) => b.healthDrop - a.healthDrop);
    }

    return list.sort((a, b) => a.availabilityPct - b.availabilityPct);
  }, [data?.series, sortBy]);

  const onSelectItem = entityTab === 'models' ? onSelectModel : onSelectPool;

  return (
    <CohortRankingCard
      tabs={ENTITY_TABS}
      activeTab={entityTab}
      onTabChange={setEntityTab}
      tabsAriaLabel="Performance ranking tabs"
      sortOptions={SORT_OPTIONS}
      sortBy={sortBy}
      onSortChange={setSortBy}
      sortAriaLabel="Sort by"
      isLoading={isLoading}
      isError={isError}
      errorMessage="Failed to load hardware performance ranking."
      isEmpty={rankedItems.length === 0}
      emptyMessage={
        entityTab === 'models'
          ? 'No models found matching current filters.'
          : 'No pools found matching current filters.'
      }
    >
      {rankedItems.map((item) => {
        const badgeTestId =
          item.trend === 'down'
            ? `drop-badge-${item.name}`
            : item.trend === 'up'
              ? `gain-badge-${item.name}`
              : `flat-badge-${item.name}`;
        const badgeLabel = formatDeltaLabel(item);
        const rowFilter = combineAipFiltersWithParentheses(
          filter,
          entityTab === 'models'
            ? `model = "${item.name}"`
            : `pool = "${item.name}"`,
        );

        return (
          <ListItem
            key={item.name}
            data-testid={`ranking-row-${item.name}`}
            onClick={() => onSelectItem?.(item.name)}
            sx={{
              py: 1.5,
              px: 2.5,
              borderBottom: '1px solid',
              borderColor: 'divider',
              '&:last-child': { borderBottom: 'none' },
              display: 'flex',
              flexDirection: 'column',
              alignItems: 'stretch',
              gap: 1,
              cursor: onSelectItem ? 'pointer' : 'default',
              '&:hover': onSelectItem ? { bgcolor: 'action.hover' } : undefined,
            }}
          >
            <Box
              sx={{
                display: 'flex',
                justifyContent: 'space-between',
                alignItems: 'center',
                gap: 1,
              }}
            >
              <Typography variant="body2" sx={{ fontWeight: 'bold' }}>
                {item.name}
              </Typography>
              <Box
                sx={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 0.75,
                  flexShrink: 0,
                }}
              >
                <Button
                  size="small"
                  variant="text"
                  color="inherit"
                  data-testid={`details-button-${item.name}`}
                  onClick={(e) => {
                    e.stopPropagation();
                    setDetailsTarget({
                      entityType: entityTab === 'models' ? 'model' : 'pool',
                      value: item.name,
                    });
                  }}
                  sx={{
                    color: 'text.secondary',
                    textTransform: 'none',
                    py: 0.1,
                    px: 0.75,
                    height: 20,
                    minWidth: 0,
                  }}
                >
                  Details
                </Button>
                <Button
                  size="small"
                  variant="outlined"
                  color="primary"
                  component="a"
                  href={
                    generateDeviceListURL(CHROMEOS_PLATFORM) +
                    getFilterQueryString(
                      {
                        [getFilterKey(
                          entityTab === 'models' ? 'label-model' : 'label-pool',
                        )]: [item.name],
                      },
                      undefined,
                    )
                  }
                  target="_blank"
                  rel="noreferrer"
                  onClick={(e) => e.stopPropagation()}
                  sx={{
                    textTransform: 'none',
                    fontSize: 10,
                    py: 0.1,
                    px: 0.8,
                    height: 20,
                    borderRadius: 1,
                  }}
                >
                  View devices
                </Button>
              </Box>
            </Box>
            <Box sx={{ width: '100%', mt: 0.25 }}>
              <Box
                sx={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 0.75,
                  mb: 0.5,
                }}
              >
                <HealthStatePopover
                  title={item.name}
                  breakdown={item.stateBreakdown}
                  availabilityPct={
                    entityTab === 'models' ? item.availabilityPct : undefined
                  }
                  healthPct={
                    entityTab === 'pools' ? item.availabilityPct : undefined
                  }
                  baseFilter={rowFilter}
                >
                  <Typography
                    variant="caption"
                    data-testid={`availability-label-${item.name}`}
                    tabIndex={0}
                    sx={{
                      ...subMetricRowSx,
                      fontWeight: 'bold',
                      color: `${getHealthStatus(item.availabilityPct).color}.main`,
                      fontSize: '0.72rem',
                      cursor: 'pointer',
                      px: 0.5,
                      py: 0.25,
                    }}
                  >
                    {item.availabilityPct.toFixed(1)}%{' '}
                    {entityTab === 'models' ? 'Available' : 'Healthy'}
                  </Typography>
                </HealthStatePopover>
                <RankingDeltaBadge
                  trend={item.trend}
                  label={badgeLabel}
                  tooltip={HEALTH_COMPARISON_TOOLTIP}
                  testId={badgeTestId}
                />
              </Box>
              <SegmentedHealthBar
                title={item.name}
                breakdown={item.stateBreakdown}
                height={4}
                availabilityPct={
                  entityTab === 'models' ? item.availabilityPct : undefined
                }
                healthPct={
                  entityTab === 'pools' ? item.availabilityPct : undefined
                }
                baseFilter={rowFilter}
                testId={`progress-bar-${item.name}`}
              />
            </Box>
          </ListItem>
        );
      })}
      {detailsTarget && (
        <EntityDetailsModal
          target={detailsTarget}
          onClose={() => setDetailsTarget(null)}
        />
      )}
    </CohortRankingCard>
  );
};
