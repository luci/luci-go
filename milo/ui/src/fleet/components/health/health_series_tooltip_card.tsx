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

import { Box, Divider, Typography } from '@mui/material';

import { radii, toneColors } from '@/fleet/theme/tokens';

import { BreakdownFooterMetric } from './breakdown_view_model';
import {
  HealthTooltipCard,
  HealthTooltipFooterMetrics,
} from './health_tooltip_card';

export interface HealthSeriesTooltipColumnLabels {
  readonly label?: string;
  readonly primary: string;
  readonly secondary?: string;
  readonly tertiary?: string;
}

export interface HealthSeriesTooltipRow {
  readonly key: string;
  readonly color?: string;
  readonly label: string;
  /** Primary numeric column (e.g. 'Now' on 1-col, 'Devices' on 2-col, 'Start' on 3-col). */
  readonly valueText: string;
  /** Optional second numeric column (e.g. 'Now' on 2-col, 'End' on 3-col). */
  readonly secondaryText?: string;
  /** Optional third numeric column (e.g. 'Change' '+1.4 pp' on drag-to-compare). */
  readonly tertiaryText?: string;
  /** Optional semantic color for the tertiary column (e.g. 'success.main' / 'error.main'). */
  readonly tertiaryColor?: string;
  readonly isHighlighted?: boolean;
  readonly isDimmed?: boolean;
}

export interface HealthSeriesTooltipAnnotation {
  readonly title: string;
  readonly description: string;
}

export interface HealthSeriesTooltipCardProps {
  readonly title: string;
  readonly subtitle?: string;
  readonly badge?: string;
  readonly annotation?: HealthSeriesTooltipAnnotation;
  readonly columnLabels?: HealthSeriesTooltipColumnLabels;
  readonly rows: readonly HealthSeriesTooltipRow[];
  readonly hiddenAbove?: number;
  readonly hiddenBelow?: number;
  readonly emptyMessage?: string;
  readonly footerMetrics?: readonly BreakdownFooterMetric[];
  readonly testId?: string;
  readonly rowTestIdPrefix?: string;
  readonly width?: number | string;
  readonly compact?: boolean;
}

const MoreSeriesRow = ({
  count,
  testId,
}: {
  readonly count: number;
  readonly testId: string;
}) =>
  count > 0 ? (
    <Typography
      variant="caption"
      data-testid={testId}
      sx={{
        gridColumn: '1 / -1',
        px: 1,
        py: 0.25,
        color: 'text.secondary',
        fontStyle: 'italic',
        fontSize: 11,
      }}
    >
      +{count} more series
    </Typography>
  ) : null;

/**
 * Shared multi-series / range-comparison chart tooltip card built on
 * `HealthTooltipCard` and CSS Grid + `subgrid`, matching the structured column
 * header and tabular-nums alignment of `HealthBreakdownPopoverContent`.
 */
export const HealthSeriesTooltipCard = ({
  title,
  subtitle,
  badge,
  annotation,
  columnLabels,
  rows,
  hiddenAbove = 0,
  hiddenBelow = 0,
  emptyMessage,
  footerMetrics,
  testId = 'trends-chart-tooltip',
  rowTestIdPrefix = 'trends-tooltip',
  width,
  compact = true,
}: HealthSeriesTooltipCardProps) => {
  const hasSecondary =
    Boolean(columnLabels?.secondary) ||
    rows.some((r) => r.secondaryText !== undefined);
  const hasTertiary =
    Boolean(columnLabels?.tertiary) ||
    rows.some((r) => r.tertiaryText !== undefined);

  const gridTemplateColumns = [
    'minmax(0, 1fr)',
    'max-content',
    ...(hasSecondary ? ['max-content'] : []),
    ...(hasTertiary ? ['max-content'] : []),
  ].join(' ');

  const defaultWidth = hasTertiary ? 344 : hasSecondary ? 304 : 272;

  return (
    <HealthTooltipCard
      title={title}
      subtitle={subtitle}
      titleBadge={badge}
      testId={testId}
      compact={compact}
      width={width ?? defaultWidth}
      stopPropagation={false}
    >
      {annotation && (
        <Box
          data-testid="trends-tooltip-annotation"
          sx={{
            mb: 1,
            p: 0.75,
            bgcolor: 'action.hover',
            borderRadius: radii.sm,
            borderLeft: `3px solid ${toneColors.neutral.borderStrong}`,
          }}
        >
          <Typography
            variant="caption"
            sx={{
              fontWeight: 700,
              display: 'block',
              color: 'text.primary',
            }}
          >
            {annotation.title}
          </Typography>
          <Typography
            variant="caption"
            sx={{ color: 'text.secondary', display: 'block', fontSize: 11 }}
          >
            {annotation.description}
          </Typography>
        </Box>
      )}

      {rows.length === 0 && emptyMessage ? (
        <Typography
          variant="caption"
          sx={{ color: 'text.secondary', display: 'block', px: 0.5 }}
        >
          {emptyMessage}
        </Typography>
      ) : (
        <>
          {columnLabels && <Divider sx={{ mb: 0.75 }} />}
          <Box
            data-testid="series-tooltip-grid"
            sx={{
              display: 'grid',
              gridTemplateColumns,
              columnGap: 1.5,
              rowGap: 0.25,
              alignItems: 'center',
            }}
          >
            {columnLabels && (
              <Box
                sx={{
                  gridColumn: '1 / -1',
                  display: 'grid',
                  gridTemplateColumns: 'subgrid',
                  alignItems: 'center',
                  px: 1,
                  mb: 0.25,
                }}
              >
                <Typography
                  variant="caption"
                  sx={{
                    fontSize: 10,
                    fontWeight: 600,
                    color: 'text.secondary',
                    textTransform: 'uppercase',
                    letterSpacing: 0.4,
                  }}
                >
                  {columnLabels.label ?? ''}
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
                  {columnLabels.primary}
                </Typography>
                {hasSecondary && (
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
                    {columnLabels.secondary ?? ''}
                  </Typography>
                )}
                {hasTertiary && (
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
                    {columnLabels.tertiary ?? ''}
                  </Typography>
                )}
              </Box>
            )}

            <MoreSeriesRow
              count={hiddenAbove}
              testId={`${rowTestIdPrefix}-more-above`}
            />
            {rows.map((row) => {
              const highlighted = Boolean(row.isHighlighted);
              const isPrimaryMainMetric = !hasSecondary && !hasTertiary;
              const isSecondaryMainMetric = hasSecondary && !hasTertiary;
              return (
                <Box
                  key={row.key}
                  data-testid={
                    highlighted
                      ? `${rowTestIdPrefix}-hovered-row`
                      : `${rowTestIdPrefix}-row`
                  }
                  sx={{
                    gridColumn: '1 / -1',
                    display: 'grid',
                    gridTemplateColumns: 'subgrid',
                    alignItems: 'center',
                    px: 1,
                    py: 0.25,
                    borderRadius: radii.sm,
                    bgcolor: highlighted ? 'action.hover' : 'transparent',
                    opacity: row.isDimmed ? 0.55 : 1,
                  }}
                >
                  <Box
                    sx={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 1,
                      minWidth: 0,
                    }}
                  >
                    {row.color && (
                      <Box
                        sx={{
                          width: highlighted ? 9 : 8,
                          height: highlighted ? 9 : 8,
                          borderRadius: '50%',
                          bgcolor: row.color,
                          flexShrink: 0,
                        }}
                      />
                    )}
                    <Typography
                      variant="caption"
                      noWrap
                      title={row.label}
                      sx={{
                        fontSize: 12,
                        fontWeight: highlighted ? 700 : 500,
                        color: highlighted ? 'text.primary' : 'text.secondary',
                      }}
                    >
                      {row.label}
                    </Typography>
                  </Box>

                  <Typography
                    variant="caption"
                    sx={{
                      fontSize: isPrimaryMainMetric ? 12 : 11,
                      fontWeight: isPrimaryMainMetric
                        ? highlighted
                          ? 700
                          : 600
                        : highlighted
                          ? 600
                          : 500,
                      fontVariantNumeric: 'tabular-nums',
                      color:
                        highlighted || isPrimaryMainMetric
                          ? 'text.primary'
                          : 'text.secondary',
                      textAlign: 'right',
                      whiteSpace: 'nowrap',
                    }}
                  >
                    {row.valueText}
                  </Typography>

                  {hasSecondary && (
                    <Typography
                      variant="caption"
                      sx={{
                        fontSize: isSecondaryMainMetric ? 12 : 11,
                        fontWeight: isSecondaryMainMetric
                          ? highlighted
                            ? 700
                            : 600
                          : highlighted
                            ? 600
                            : 500,
                        fontVariantNumeric: 'tabular-nums',
                        color:
                          isSecondaryMainMetric || highlighted
                            ? 'text.primary'
                            : 'text.secondary',
                        textAlign: 'right',
                        whiteSpace: 'nowrap',
                      }}
                    >
                      {row.secondaryText ?? '—'}
                    </Typography>
                  )}

                  {hasTertiary && (
                    <Typography
                      variant="caption"
                      sx={{
                        fontSize: 11,
                        fontWeight: 700,
                        fontVariantNumeric: 'tabular-nums',
                        color:
                          row.tertiaryColor ??
                          (highlighted ? 'text.primary' : 'text.secondary'),
                        textAlign: 'right',
                        whiteSpace: 'nowrap',
                      }}
                    >
                      {row.tertiaryText ?? '—'}
                    </Typography>
                  )}
                </Box>
              );
            })}
            <MoreSeriesRow
              count={hiddenBelow}
              testId={`${rowTestIdPrefix}-more-below`}
            />
          </Box>
        </>
      )}

      {footerMetrics && footerMetrics.length > 0 && (
        <HealthTooltipFooterMetrics metrics={footerMetrics} compact={compact} />
      )}
    </HealthTooltipCard>
  );
};
