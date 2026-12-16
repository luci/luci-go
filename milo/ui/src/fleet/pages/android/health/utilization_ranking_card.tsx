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
import { memo, useMemo, useState } from 'react';
import { Link } from 'react-router';

import { formatStateCount } from '@/fleet/components/health/breakdown_view_model';
import {
  CohortRankingCard,
  RankingDeltaBadge,
  RankingSortSelectOption,
  RankingTabOption,
} from '@/fleet/components/health/cohort_ranking_card';
import { GenericSegmentedHealthBar } from '@/fleet/components/health/generic_segmented_health_bar';
import { HealthBreakdownPopover } from '@/fleet/components/health/health_breakdown_popover';
import { getHealthStatus } from '@/fleet/components/health/health_status_utils';
import { focusRingSx, subMetricRowSx } from '@/fleet/theme/recipes';
import { controlHeights, fontSizes, radii } from '@/fleet/theme/tokens';
import { getErrorMessage } from '@/fleet/utils/errors';
import { AndroidPageWorkspace } from '@/fleet/workspaces';
import { AndroidUtilizationGrouping } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { buildAndroidHealthBreakdownViewModel } from './android_health_breakdown';
import { buildAndroidDevicesDrilldownUrl } from './android_health_filters';
import { useAndroidUtilizationTrends } from './use_android_utilization_trends';
import {
  AndroidHealthSnapshot,
  calculateUtilization24hDelta,
  DerivedMetricId,
  formatDeltaPp,
  formatPercent,
  getDeltaToneColor,
  RankedCohortRow,
  RankingSortOption,
  sortRankedCohortRows,
  summarizeAndroidHealthSnapshot,
  summarizeSeriesPoints,
} from './utilization_metrics';

type RankingEntityTab = 'run_target' | 'host_group';

const DELTA_COMPARISON_TOOLTIP =
  '24-hour change compares the latest observed hourly bucket against 24 hours earlier (±2h tolerance).';

const PIXEL_TABS: readonly RankingTabOption<RankingEntityTab>[] = [
  { value: 'run_target', label: 'Run Targets' },
];

const ANDROID_TABS: readonly RankingTabOption<RankingEntityTab>[] = [
  { value: 'run_target', label: 'Run Targets' },
  { value: 'host_group', label: 'Host Groups' },
];

type RankingCardSortOption = Exclude<
  RankingSortOption,
  'testing_hours' | 'delta_24h'
>;

type RankedAndroidCohortRow = RankedCohortRow & {
  readonly snapshot: AndroidHealthSnapshot;
};

const SORT_OPTIONS: readonly RankingSortSelectOption<RankingCardSortOption>[] =
  [
    { value: 'health_pct', label: 'Health %' },
    { value: 'health_drop', label: 'Health Drop' },
    { value: 'testing_pct', label: 'Testing %' },
    { value: 'in_service_testing_pct', label: 'In-Service Testing %' },
    { value: 'operational_pct', label: 'Operational Time %' },
    { value: 'idle_pct', label: 'Idle %' },
    { value: 'broken_pct', label: 'Broken %' },
  ];

const getDeltaMetric = (sortBy: RankingCardSortOption): DerivedMetricId => {
  switch (sortBy) {
    case 'testing_pct':
      return 'testing_pct';
    case 'in_service_testing_pct':
      return 'in_service_testing_pct';
    case 'operational_pct':
      return 'operational_pct';
    case 'idle_pct':
      return 'idle_pct';
    case 'broken_pct':
      return 'broken_pct';
    case 'health_pct':
    case 'health_drop':
      return 'health_pct';
  }
};

const getRowPrimaryMetricText = (
  snapshot: AndroidHealthSnapshot,
  sortBy: RankingCardSortOption,
): string => {
  switch (sortBy) {
    case 'testing_pct':
      return `${formatPercent(snapshot.testingPct)} Testing`;
    case 'in_service_testing_pct':
      return `${formatPercent(snapshot.inServiceTestingPct)} In-Service`;
    case 'operational_pct':
      return `${formatPercent(snapshot.operationalPct)} Operational`;
    case 'idle_pct':
      return `${formatPercent(snapshot.idlePct)} Idle`;
    case 'broken_pct':
      return `${formatPercent(snapshot.brokenPct)} Broken`;
    case 'health_pct':
    case 'health_drop':
      return `${formatPercent(snapshot.healthPct)} Health`;
  }
};

interface UtilizationRankingRowProps {
  readonly row: RankedAndroidCohortRow;
  readonly workspace: AndroidPageWorkspace;
  readonly filter: string;
  readonly effectiveTab: RankingEntityTab;
  readonly sortBy: RankingCardSortOption;
  readonly deltaMetric: DerivedMetricId;
  readonly onFilterByCohort: (
    cohortType: 'run_target' | 'host_group',
    cohortValue: string,
  ) => void;
}

const UtilizationRankingRow = memo(
  ({
    row,
    workspace,
    filter,
    effectiveTab,
    sortBy,
    deltaMetric,
    onFilterByCohort,
  }: UtilizationRankingRowProps) => {
    const { snapshot } = row;
    const deltaColor = getDeltaToneColor(row.delta, deltaMetric);
    const isHealthPrimary = sortBy === 'health_pct' || sortBy === 'health_drop';
    const healthColor =
      isHealthPrimary && snapshot.hasData && snapshot.healthPct !== undefined
        ? `${getHealthStatus(snapshot.healthPct * 100).color}.main`
        : 'text.primary';

    const devicesUrl = useMemo(
      () =>
        buildAndroidDevicesDrilldownUrl(workspace, {
          globalFilter: filter,
          cohortType: effectiveTab,
          cohortValue: row.name,
        }),
      [workspace, filter, effectiveTab, row.name],
    );

    const breakdownViewModel = useMemo(
      () =>
        buildAndroidHealthBreakdownViewModel({
          workspace,
          title: row.name,
          globalFilter: filter,
          cohortType: effectiveTab,
          cohortValue: row.name,
          snapshot,
        }),
      [workspace, row.name, filter, effectiveTab, snapshot],
    );

    const popoverTestId = `utilization-breakdown-popover-${row.name}`;

    return (
      <ListItem
        data-testid={`ranking-row-${row.name}`}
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
          '&:hover': { bgcolor: 'action.hover' },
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
          <Box
            component="button"
            type="button"
            onClick={() => onFilterByCohort(effectiveTab, row.name)}
            sx={{
              ...focusRingSx,
              background: 'none',
              border: 'none',
              padding: 0,
              margin: 0,
              cursor: 'pointer',
              minWidth: 0,
              flex: 1,
              textAlign: 'left',
              color: 'text.primary',
              borderRadius: radii.sm,
              '&:hover': {
                color: 'primary.main',
                textDecoration: 'underline',
              },
            }}
          >
            <Typography
              variant="body2"
              noWrap
              title={`Filter dashboard by ${row.name}`}
              sx={{ fontWeight: 'bold', color: 'inherit' }}
            >
              {row.name}
            </Typography>
          </Box>

          <Button
            size="small"
            variant="outlined"
            color="primary"
            component={Link}
            to={devicesUrl}
            target="_blank"
            rel="noopener noreferrer"
            aria-label={`View devices for ${row.name}`}
            sx={{
              textTransform: 'none',
              fontSize: fontSizes.caption,
              py: 0,
              px: 1,
              height: controlHeights.chipCompact,
              minHeight: controlHeights.chipCompact,
              borderRadius: radii.sm,
              flexShrink: 0,
            }}
          >
            View devices
          </Button>
        </Box>

        <Box sx={{ width: '100%', mt: 0.25 }}>
          <Box
            sx={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              gap: 0.75,
              mb: 0.5,
            }}
          >
            <Box
              sx={{
                display: 'flex',
                alignItems: 'center',
                gap: 0.75,
                minWidth: 0,
              }}
            >
              <HealthBreakdownPopover
                viewModel={breakdownViewModel}
                popoverTestId={popoverTestId}
              >
                <Box
                  component="button"
                  type="button"
                  disabled={!snapshot.hasData}
                  data-testid={`ranking-metric-${row.name}`}
                  sx={{
                    ...subMetricRowSx,
                    border: 'none',
                    background: 'transparent',
                    fontFamily: 'inherit',
                    lineHeight: 1.66,
                    fontWeight: 'bold',
                    fontSize: fontSizes.caption,
                    fontVariantNumeric: 'tabular-nums',
                    color: healthColor,
                    cursor: snapshot.hasData ? 'pointer' : 'default',
                    px: 0.5,
                    py: 0.25,
                    ml: -0.5,
                  }}
                >
                  {getRowPrimaryMetricText(snapshot, sortBy)}
                </Box>
              </HealthBreakdownPopover>

              {row.delta.hasDelta && (
                <RankingDeltaBadge
                  trend={row.delta.trend}
                  label={formatDeltaPp(row.delta)}
                  color={deltaColor}
                  tooltip={DELTA_COMPARISON_TOOLTIP}
                />
              )}
            </Box>

            <Typography
              variant="caption"
              color="text.secondary"
              sx={{
                fontSize: fontSizes.caption,
                fontVariantNumeric: 'tabular-nums',
                flexShrink: 0,
              }}
            >
              {formatStateCount(snapshot.deviceCounts.total)}{' '}
              {snapshot.deviceCounts.total === 1 ? 'device' : 'devices'}
            </Typography>
          </Box>

          <GenericSegmentedHealthBar
            viewModel={breakdownViewModel}
            height={4}
            testId={`ranking-bar-${row.name}`}
            popoverTestId={popoverTestId}
          />
        </Box>
      </ListItem>
    );
  },
);
UtilizationRankingRow.displayName = 'UtilizationRankingRow';

export interface UtilizationRankingCardProps {
  readonly workspace: AndroidPageWorkspace;
  readonly filter: string;
  readonly onFilterByCohort: (
    cohortType: 'run_target' | 'host_group',
    cohortValue: string,
  ) => void;
}

export const UtilizationRankingCard = ({
  workspace,
  filter,
  onFilterByCohort,
}: UtilizationRankingCardProps) => {
  const [entityTab, setEntityTab] = useState<RankingEntityTab>('run_target');
  const [sortBy, setSortBy] = useState<RankingCardSortOption>('health_pct');

  // Derive effective tab synchronously so switching to Pixel never fires a
  // spurious HOST_GROUP RPC before an effect can reset state.
  const effectiveTab: RankingEntityTab =
    workspace === 'Pixel' && entityTab === 'host_group'
      ? 'run_target'
      : entityTab;

  const tabs = workspace === 'Pixel' ? PIXEL_TABS : ANDROID_TABS;

  const grouping =
    effectiveTab === 'run_target'
      ? AndroidUtilizationGrouping.ANDROID_UTILIZATION_GROUPING_RUN_TARGET
      : AndroidUtilizationGrouping.ANDROID_UTILIZATION_GROUPING_HOST_GROUP;

  const trendsQuery = useAndroidUtilizationTrends({
    workspace,
    grouping,
    filter,
  });

  const deltaMetric = getDeltaMetric(sortBy);

  const preparedRows = useMemo<readonly RankedAndroidCohortRow[]>(() => {
    const series = trendsQuery.data?.series ?? [];
    const built: RankedAndroidCohortRow[] = [];
    for (const s of series) {
      if (!s.name || s.name === 'Overall') continue;
      built.push({
        name: s.name,
        summary: summarizeSeriesPoints(s.points),
        snapshot: summarizeAndroidHealthSnapshot(s.points),
        delta: calculateUtilization24hDelta(s.points, deltaMetric),
      });
    }
    return built;
  }, [trendsQuery.data?.series, deltaMetric]);

  const rankedRows = useMemo(
    () => sortRankedCohortRows(preparedRows, sortBy),
    [preparedRows, sortBy],
  );

  return (
    <CohortRankingCard
      testId="utilization-ranking-card"
      tabs={tabs}
      activeTab={effectiveTab}
      onTabChange={setEntityTab}
      tabsAriaLabel="Ranking entity grouping"
      sortOptions={SORT_OPTIONS}
      sortBy={sortBy}
      onSortChange={setSortBy}
      sortAriaLabel="Sort cohorts by"
      sortSelectTestId="ranking-sort-select"
      sortMinWidth={118}
      minHeightXs={520}
      maxHeightLg={580}
      isLoading={trendsQuery.isPending}
      isError={trendsQuery.isError}
      errorMessage={
        trendsQuery.isError
          ? getErrorMessage(trendsQuery.error, 'loading cohort ranking')
          : ''
      }
      isEmpty={rankedRows.length === 0}
      emptyMessage={
        effectiveTab === 'run_target'
          ? 'No run targets found matching current filters.'
          : 'No host groups found matching current filters.'
      }
    >
      {rankedRows.map((row) => (
        <UtilizationRankingRow
          key={row.name}
          row={row}
          workspace={workspace}
          filter={filter}
          effectiveTab={effectiveTab}
          sortBy={sortBy}
          deltaMetric={deltaMetric}
          onFilterByCohort={onFilterByCohort}
        />
      ))}
    </CohortRankingCard>
  );
};
