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

import { OpenInNew } from '@mui/icons-material';
import { Box, Divider, Typography } from '@mui/material';
import { Fragment } from 'react';

import { fleetColors, radii } from '@/fleet/theme/tokens';

import {
  BreakdownSegment,
  HealthBreakdownViewModel,
} from './breakdown_view_model';
import {
  HealthTooltipCard,
  HealthTooltipFooterMetrics,
} from './health_tooltip_card';

export interface HealthBreakdownPopoverContentProps {
  readonly viewModel: HealthBreakdownViewModel;
  readonly testId?: string;
  readonly compact?: boolean;
  readonly width?: number | string;
}

const formatPctCell = (pct: number): string => `${pct.toFixed(1)}%`;

const BreakdownStateRow = ({
  item,
  showTertiaryColumn,
  hasLinkColumn,
  compact,
  isComparison,
}: {
  readonly item: BreakdownSegment;
  readonly showTertiaryColumn: boolean;
  readonly hasLinkColumn: boolean;
  readonly compact: boolean;
  readonly isComparison: boolean;
}) => {
  const isLink = Boolean(item.url);
  const highlighted = Boolean(item.isHighlighted);
  const tertiaryDisplay =
    item.tertiaryText ??
    (item.peakPct !== undefined ? formatPctCell(item.peakPct) : '—');

  const rowContent = (
    <>
      <Box
        sx={{
          display: 'flex',
          alignItems: 'center',
          gap: 1,
          minWidth: 0,
        }}
      >
        <Box
          sx={{
            width: highlighted ? 9 : 8,
            height: highlighted ? 9 : 8,
            borderRadius: '50%',
            bgcolor: item.color,
            flexShrink: 0,
          }}
        />
        <Typography
          variant="body2"
          noWrap
          sx={{
            fontSize: 12,
            fontWeight: highlighted ? 700 : 500,
            color: 'text.primary',
          }}
        >
          {item.label}
        </Typography>
      </Box>

      <Typography
        variant="caption"
        sx={{
          fontWeight: isComparison ? 500 : 700,
          fontSize: isComparison ? 11 : 12,
          fontVariantNumeric: 'tabular-nums',
          color: isComparison ? 'text.secondary' : 'text.primary',
          textAlign: 'right',
        }}
      >
        {item.countText}
      </Typography>

      <Typography
        variant="caption"
        sx={{
          fontSize: 11,
          fontWeight: isComparison ? 600 : 400,
          fontVariantNumeric: 'tabular-nums',
          color: isComparison ? 'text.primary' : 'text.secondary',
          textAlign: 'right',
        }}
      >
        {formatPctCell(item.pct)}
      </Typography>

      {showTertiaryColumn && (
        <Typography
          variant="caption"
          sx={{
            fontSize: 11,
            fontWeight: isComparison ? 700 : 400,
            fontVariantNumeric: 'tabular-nums',
            color: item.tertiaryColor ?? 'text.secondary',
            textAlign: 'right',
            whiteSpace: 'nowrap',
          }}
        >
          {tertiaryDisplay}
        </Typography>
      )}

      {hasLinkColumn &&
        (isLink ? (
          <OpenInNew
            className="state-link-icon"
            sx={{
              fontSize: 12,
              opacity: 0.35,
              justifySelf: 'end',
              transition: 'all 0.15s ease',
            }}
          />
        ) : (
          <Box />
        ))}
    </>
  );

  const baseSx = {
    gridColumn: '1 / -1',
    display: 'grid',
    gridTemplateColumns: 'subgrid',
    alignItems: 'center',
    py: compact ? 0.25 : 0.5,
    px: 1,
    borderRadius: radii.sm,
    textDecoration: 'none',
    color: 'inherit',
    bgcolor: highlighted ? 'action.hover' : 'transparent',
    opacity: item.isDimmed ? 0.55 : 1,
  };

  if (isLink) {
    return (
      <Box
        component="a"
        href={item.url}
        target="_blank"
        rel="noreferrer"
        title={item.linkTitle ?? 'Open device list in new tab'}
        data-testid={`state-row-${item.key}`}
        sx={{
          ...baseSx,
          transition: 'background-color 0.15s ease',
          '&:hover': {
            bgcolor: 'action.hover',
            '& .state-link-icon': {
              opacity: 1,
              color: 'primary.main',
            },
          },
        }}
      >
        {rowContent}
      </Box>
    );
  }

  return (
    <Box data-testid={`state-row-${item.key}`} sx={baseSx}>
      {rowContent}
    </Box>
  );
};

export const HealthBreakdownPopoverContent = ({
  viewModel,
  testId,
  compact = false,
  width,
}: HealthBreakdownPopoverContentProps) => {
  const {
    title,
    titleUrl,
    titleLinkTitle = 'Open device list in new tab',
    titleBadge,
    subtitle,
    total,
    headerMetrics,
    segments,
    categories,
    footerMetrics,
    showPeakColumn = false,
    hideZeroStates = true,
    columnLabels,
    variant = 'snapshot',
    emptyTitle = 'No devices enrolled',
    emptySubtitle = 'There are no devices registered in this cohort.',
  } = viewModel;
  const isComparison = variant === 'comparison';

  const hasAnyLink = categories.some((c) =>
    c.items.some((i) => Boolean(i.url)),
  );
  const showTertiaryColumn = showPeakColumn || Boolean(columnLabels?.tertiary);
  const resolvedColumnLabels =
    columnLabels ??
    (showPeakColumn
      ? { primary: 'Devices', secondary: 'Now', tertiary: '72h Pk' }
      : undefined);

  // Single CSS Grid shared across column headers, category summaries, and
  // state rows via subgrid so columns align vertically down to the pixel
  // across every row regardless of number width.
  const gridTemplateColumns = [
    'minmax(0, 1fr)',
    'max-content',
    'max-content',
    ...(showTertiaryColumn ? ['max-content'] : []),
    ...(hasAnyLink ? ['14px'] : []),
  ].join(' ');

  const defaultWidth = compact
    ? showTertiaryColumn
      ? 384
      : 344
    : showTertiaryColumn
      ? 440
      : 380;

  const headerRight =
    headerMetrics.length > 0 ? (
      <Box
        sx={{
          display: 'flex',
          gap: 1.5,
          alignItems: 'flex-start',
          flexShrink: 0,
        }}
      >
        {headerMetrics.map((metric, idx) => (
          <Fragment key={metric.label}>
            {idx > 0 && (
              <Divider
                orientation="vertical"
                flexItem
                sx={{ alignSelf: 'stretch', my: 0.25 }}
              />
            )}
            <Box sx={{ textAlign: 'right' }}>
              <Typography
                variant="h6"
                sx={{
                  fontWeight: 800,
                  lineHeight: 1,
                  fontVariantNumeric: 'tabular-nums',
                  color: metric.color ?? 'text.primary',
                }}
              >
                {metric.valueText}
              </Typography>
              <Typography
                variant="caption"
                sx={{
                  fontSize: 10,
                  color: 'text.secondary',
                  fontWeight: 600,
                  display: 'block',
                  mt: 0.25,
                }}
              >
                {metric.label}
              </Typography>
            </Box>
          </Fragment>
        ))}
      </Box>
    ) : undefined;

  return (
    <HealthTooltipCard
      title={title}
      titleUrl={titleUrl}
      titleLinkTitle={titleLinkTitle}
      titleBadge={titleBadge}
      subtitle={subtitle}
      headerRight={headerRight}
      testId={testId}
      compact={compact}
      width={width ?? defaultWidth}
    >
      {/* Mini Color Spectrum Bar */}
      <Box
        data-testid="popover-spectrum-bar"
        sx={{
          display: 'flex',
          height: 6,
          borderRadius: radii.pill,
          overflow: 'hidden',
          width: '100%',
          bgcolor: fleetColors.track,
          mb: compact ? 1 : showTertiaryColumn ? 1.25 : 2,
        }}
      >
        {segments
          .filter((s) => s.count > 0)
          .map((s) => (
            <Box
              key={s.key}
              title={`${s.label}: ${s.countText} (${formatPctCell(s.pct)})`}
              sx={{
                width: `${s.pct}%`,
                bgcolor: s.color,
                height: '100%',
              }}
            />
          ))}
      </Box>

      {/* Detailed Categorized States or Empty State */}
      {total === 0 ? (
        <Box
          data-testid="popover-empty-state"
          sx={{
            py: 2.5,
            px: 2,
            textAlign: 'center',
            bgcolor: 'action.hover',
            borderRadius: radii.sm,
            mt: 0.5,
          }}
        >
          <Typography
            variant="body2"
            sx={{ fontWeight: 600, color: 'text.secondary' }}
          >
            {emptyTitle}
          </Typography>
          <Typography
            variant="caption"
            sx={{ color: 'text.disabled', display: 'block', mt: 0.5 }}
          >
            {emptySubtitle}
          </Typography>
        </Box>
      ) : (
        <Box
          data-testid="popover-breakdown-grid"
          sx={{
            display: 'grid',
            gridTemplateColumns,
            columnGap: 1.5,
            rowGap: 0.25,
            alignItems: 'center',
          }}
        >
          {/* Optional Column Labels */}
          {resolvedColumnLabels && (
            <Box
              sx={{
                gridColumn: '1 / -1',
                display: 'grid',
                gridTemplateColumns: 'subgrid',
                alignItems: 'center',
                px: 1,
                mb: 0.5,
              }}
            >
              <Box />
              <Typography
                variant="caption"
                sx={{
                  fontSize: 10,
                  fontWeight: 600,
                  color: 'text.secondary',
                  textTransform: 'uppercase',
                  letterSpacing: 0.4,
                  textAlign: 'right',
                }}
              >
                {resolvedColumnLabels.primary}
              </Typography>
              <Typography
                variant="caption"
                sx={{
                  fontSize: 10,
                  fontWeight: 600,
                  color: 'text.secondary',
                  textTransform: 'uppercase',
                  letterSpacing: 0.4,
                  textAlign: 'right',
                }}
              >
                {resolvedColumnLabels.secondary}
              </Typography>
              {showTertiaryColumn && (
                <Typography
                  variant="caption"
                  sx={{
                    fontSize: 10,
                    fontWeight: 600,
                    color: 'text.secondary',
                    textTransform: 'uppercase',
                    letterSpacing: 0.4,
                    textAlign: 'right',
                  }}
                >
                  {resolvedColumnLabels.tertiary ?? ''}
                </Typography>
              )}
              {hasAnyLink && <Box />}
            </Box>
          )}

          {categories.map((cat, catIdx) => {
            const activeStates = hideZeroStates
              ? cat.items.filter(
                  (st) => st.count > 0 || st.tertiaryText !== undefined,
                )
              : cat.items;
            const catTertiaryDisplay =
              cat.tertiaryText ??
              (cat.peakPct !== undefined ? formatPctCell(cat.peakPct) : '—');
            return (
              <Fragment key={cat.key}>
                {/* Category Header Row */}
                <Box
                  sx={{
                    gridColumn: '1 / -1',
                    display: 'grid',
                    gridTemplateColumns: 'subgrid',
                    alignItems: 'center',
                    px: 1,
                    mt: catIdx > 0 ? (compact ? 0.75 : 1.25) : 0,
                    mb: activeStates.length > 0 ? 0.25 : 0,
                  }}
                >
                  <Typography
                    variant="caption"
                    noWrap
                    sx={{
                      fontWeight: 700,
                      textTransform: 'uppercase',
                      fontSize: 10.5,
                      letterSpacing: 0.5,
                      color: cat.color,
                    }}
                  >
                    {cat.label}
                  </Typography>
                  <Typography
                    variant="caption"
                    sx={{
                      fontWeight: 700,
                      fontVariantNumeric: 'tabular-nums',
                      color: 'text.secondary',
                      fontSize: 11,
                      textAlign: 'right',
                    }}
                  >
                    {cat.countText}
                  </Typography>
                  <Typography
                    variant="caption"
                    sx={{
                      fontWeight: 700,
                      fontVariantNumeric: 'tabular-nums',
                      color: isComparison ? 'text.primary' : 'text.secondary',
                      fontSize: 11,
                      textAlign: 'right',
                    }}
                  >
                    {formatPctCell(cat.pct)}
                  </Typography>
                  {showTertiaryColumn && (
                    <Typography
                      variant="caption"
                      sx={{
                        fontWeight: 700,
                        fontVariantNumeric: 'tabular-nums',
                        color: cat.tertiaryColor ?? 'text.secondary',
                        fontSize: 11,
                        textAlign: 'right',
                        whiteSpace: 'nowrap',
                      }}
                    >
                      {catTertiaryDisplay}
                    </Typography>
                  )}
                  {hasAnyLink && <Box />}
                </Box>

                {/* Exact State Rows */}
                {activeStates.map((st) => (
                  <BreakdownStateRow
                    key={st.key}
                    item={st}
                    showTertiaryColumn={showTertiaryColumn}
                    hasLinkColumn={hasAnyLink}
                    compact={compact}
                    isComparison={isComparison}
                  />
                ))}
              </Fragment>
            );
          })}
        </Box>
      )}

      {/* Optional Footer Derived Metrics (space-between) */}
      {total > 0 && footerMetrics && footerMetrics.length > 0 && (
        <HealthTooltipFooterMetrics metrics={footerMetrics} compact={compact} />
      )}
    </HealthTooltipCard>
  );
};
