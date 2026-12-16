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

import { TrendingDown, TrendingFlat, TrendingUp } from '@mui/icons-material';
import {
  Alert,
  Box,
  Card,
  CardContent,
  CardHeader,
  Divider,
  FormControl,
  List,
  MenuItem,
  Select,
  Skeleton,
  Tab,
  Tabs,
  Typography,
} from '@mui/material';
import { ReactNode } from 'react';

import { compactSelectSx, subMetricRowSx } from '@/fleet/theme/recipes';
import { elevations, fleetColors, radii } from '@/fleet/theme/tokens';

import { HealthTooltip } from './health_tooltip';

export interface RankingDeltaBadgeProps {
  readonly trend: 'up' | 'down' | 'flat';
  readonly label?: string;
  readonly tooltip: string;
  /** Semantic color override; defaults to success (up), error (down), or action (flat). */
  readonly color?: string;
  readonly testId?: string;
}

/**
 * Compact 24-hour trend badge (`TrendingUp` / `TrendingDown` / `TrendingFlat`)
 * with explanatory tooltip, shared by ChromeOS and Android cohort rankings.
 */
export const RankingDeltaBadge = ({
  trend,
  label,
  tooltip,
  color,
  testId,
}: RankingDeltaBadgeProps) => {
  const resolvedColor =
    color ??
    (trend === 'up'
      ? 'success.main'
      : trend === 'down'
        ? 'error.main'
        : 'text.secondary');

  return (
    <HealthTooltip title={tooltip}>
      <Box
        component="span"
        tabIndex={0}
        data-testid={testId}
        sx={{
          ...subMetricRowSx,
          display: 'inline-flex',
          alignItems: 'center',
          gap: 0.25,
          cursor: 'pointer',
          px: 0.5,
          py: 0.25,
          color: resolvedColor,
        }}
      >
        {trend === 'up' && (
          <TrendingUp sx={{ fontSize: 16, color: 'inherit' }} />
        )}
        {trend === 'down' && (
          <TrendingDown sx={{ fontSize: 16, color: 'inherit' }} />
        )}
        {trend === 'flat' && (
          <TrendingFlat color="action" sx={{ fontSize: 16 }} />
        )}
        {trend !== 'flat' && label && (
          <Typography
            variant="caption"
            sx={{
              color: 'inherit',
              fontWeight: 'bold',
              fontSize: '0.75rem',
              fontVariantNumeric: 'tabular-nums',
            }}
          >
            {label}
          </Typography>
        )}
      </Box>
    </HealthTooltip>
  );
};

export interface RankingTabOption<TTab extends string> {
  readonly value: TTab;
  readonly label: string;
}

export interface RankingSortSelectOption<TSort extends string> {
  readonly value: TSort;
  readonly label: string;
}

export interface CohortRankingCardProps<
  TTab extends string,
  TSort extends string,
> {
  readonly testId?: string;
  readonly tabs: readonly RankingTabOption<TTab>[];
  readonly activeTab: TTab;
  readonly onTabChange: (nextTab: TTab) => void;
  readonly tabsAriaLabel: string;
  readonly sortOptions: readonly RankingSortSelectOption<TSort>[];
  readonly sortBy: TSort;
  readonly onSortChange: (nextSort: TSort) => void;
  readonly sortAriaLabel?: string;
  readonly sortSelectTestId?: string;
  readonly sortMinWidth?: number;
  readonly minHeightXs?: number;
  readonly maxHeightLg?: number | 'none';
  readonly isLoading: boolean;
  readonly isError: boolean;
  readonly errorMessage: string;
  readonly isEmpty: boolean;
  readonly emptyMessage: string;
  readonly children: ReactNode;
  readonly afterContent?: ReactNode;
}

/**
 * Shared cohort ranking sidebar card shell used by ChromeOS Health
 * (`PerformanceRankingCard`) and Android Activity Monitor
 * (`UtilizationRankingCard`).
 */
export const CohortRankingCard = <TTab extends string, TSort extends string>({
  testId,
  tabs,
  activeTab,
  onTabChange,
  tabsAriaLabel,
  sortOptions,
  sortBy,
  onSortChange,
  sortAriaLabel = 'Sort by',
  sortSelectTestId,
  sortMinWidth = 110,
  minHeightXs = 560,
  maxHeightLg = 'none',
  isLoading,
  isError,
  errorMessage,
  isEmpty,
  emptyMessage,
  children,
  afterContent,
}: CohortRankingCardProps<TTab, TSort>) => (
  <Card
    variant="outlined"
    data-testid={testId}
    sx={{
      display: 'flex',
      flexDirection: 'column',
      flexGrow: 1,
      height: '100%',
      minHeight: { xs: minHeightXs, lg: 0 },
      maxHeight: { xs: 560, lg: maxHeightLg },
      boxSizing: 'border-box',
      borderRadius: radii.md,
      bgcolor: fleetColors.surface,
      boxShadow: elevations.card,
    }}
  >
    <CardHeader
      title={
        <Box
          sx={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            width: '100%',
            gap: 1,
            flexWrap: 'wrap',
          }}
        >
          <Tabs
            value={activeTab}
            onChange={(_, val: TTab | null) => {
              if (val !== null) onTabChange(val);
            }}
            aria-label={tabsAriaLabel}
            sx={{ minHeight: 36 }}
          >
            {tabs.map((tab) => (
              <Tab
                key={tab.value}
                value={tab.value}
                label={tab.label}
                sx={{
                  textTransform: 'none',
                  fontWeight: 600,
                  minWidth: 0,
                  minHeight: 36,
                  px: 1.25,
                  py: 0.5,
                }}
              />
            ))}
          </Tabs>
          <Box sx={{ display: 'flex', alignItems: 'center', gap: 0.75 }}>
            <Typography
              variant="caption"
              color="text.secondary"
              sx={{
                fontWeight: 600,
                fontSize: '0.8125rem',
                whiteSpace: 'nowrap',
              }}
            >
              Sort by:
            </Typography>
            <FormControl size="small" sx={{ minWidth: sortMinWidth }}>
              <Select<TSort>
                inputProps={{ 'aria-label': sortAriaLabel }}
                size="small"
                value={sortBy}
                onChange={(e) => onSortChange(e.target.value as TSort)}
                data-testid={sortSelectTestId}
                sx={compactSelectSx}
              >
                {sortOptions.map((opt) => (
                  <MenuItem
                    key={opt.value}
                    value={opt.value}
                    sx={{ fontSize: '0.8125rem', py: 0.5, minHeight: 30 }}
                  >
                    {opt.label}
                  </MenuItem>
                ))}
              </Select>
            </FormControl>
          </Box>
        </Box>
      }
      sx={{ py: 1, px: 2 }}
    />
    <Divider />
    <CardContent
      sx={{
        p: 0,
        overflowY: 'auto',
        flexGrow: 1,
        minHeight: 0,
        scrollbarWidth: 'thin',
        '&::-webkit-scrollbar': { width: '6px' },
        '&::-webkit-scrollbar-thumb': {
          backgroundColor: 'divider',
          borderRadius: radii.sm,
        },
        '&:last-child': { pb: 0 },
      }}
    >
      {isLoading && (
        <Box sx={{ p: 2 }}>
          {[0, 1, 2].map((i) => (
            <Box key={i} sx={{ mb: i < 2 ? 2 : 0 }}>
              <Skeleton variant="text" height={36} />
              <Skeleton
                variant="rectangular"
                height={8}
                sx={{ borderRadius: radii.sm }}
              />
            </Box>
          ))}
        </Box>
      )}

      {isError && (
        <Alert severity="error" sx={{ m: 2 }}>
          {errorMessage}
        </Alert>
      )}

      {!isLoading && !isError && isEmpty && (
        <Box sx={{ p: 4, textAlign: 'center' }}>
          <Typography variant="body2" color="text.secondary">
            {emptyMessage}
          </Typography>
        </Box>
      )}

      {!isLoading && !isError && !isEmpty && (
        <List dense disablePadding>
          {children}
        </List>
      )}
    </CardContent>
    {afterContent}
  </Card>
);
