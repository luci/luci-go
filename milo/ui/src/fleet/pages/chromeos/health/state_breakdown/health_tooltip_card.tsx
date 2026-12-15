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
import { Box, Divider, Paper, Typography } from '@mui/material';
import { ReactNode } from 'react';

import { radii, toneColors } from '@/fleet/theme/tokens';

import { HealthTooltip } from '../health_tooltip';

import { BreakdownFooterMetric } from './breakdown_view_model';

export interface HealthTooltipCardProps {
  readonly title: string;
  readonly titleUrl?: string;
  readonly titleLinkTitle?: string;
  readonly titleBadge?: string;
  readonly subtitle?: string;
  readonly headerRight?: ReactNode;
  readonly testId?: string;
  readonly compact?: boolean;
  readonly width?: number | string;
  readonly stopPropagation?: boolean;
  readonly children: ReactNode;
}

/**
 * Shared hovercard / tooltip surface used across Fleet Console Health breakdown
 * popovers and trend chart tooltips so elevation, borders, typography, and
 * header chrome stay visually identical across ChromeOS, Android, and Pixel.
 */
export const HealthTooltipCard = ({
  title,
  titleUrl,
  titleLinkTitle = 'Open device list in new tab',
  titleBadge,
  subtitle,
  headerRight,
  testId,
  compact = false,
  width,
  stopPropagation = true,
  children,
}: HealthTooltipCardProps) => (
  <Paper
    elevation={4}
    data-testid={testId}
    onClick={stopPropagation ? (e) => e.stopPropagation() : undefined}
    onMouseDown={stopPropagation ? (e) => e.stopPropagation() : undefined}
    sx={{
      p: compact ? 1.5 : 2,
      width,
      maxWidth: '92vw',
      borderRadius: radii.md,
      bgcolor: 'background.paper',
      border: '1px solid',
      borderColor: 'divider',
      boxSizing: 'border-box',
    }}
  >
    <Box
      sx={{
        display: 'flex',
        alignItems: 'flex-start',
        justifyContent: 'space-between',
        mb: compact ? 1 : 1.5,
        gap: 1.5,
      }}
    >
      <Box sx={{ minWidth: 0 }}>
        <Box
          sx={{
            display: 'flex',
            alignItems: 'center',
            gap: 0.75,
            flexWrap: 'wrap',
          }}
        >
          {titleUrl ? (
            <Typography
              variant={compact ? 'subtitle2' : 'subtitle1'}
              component="a"
              href={titleUrl}
              target="_blank"
              rel="noreferrer"
              title={titleLinkTitle}
              sx={{
                fontWeight: 700,
                lineHeight: 1.2,
                color: 'text.primary',
                textDecoration: 'none',
                display: 'inline-flex',
                alignItems: 'center',
                gap: 0.5,
                '&:hover': {
                  color: 'primary.main',
                  '& .title-link-icon': {
                    opacity: 1,
                    color: 'primary.main',
                  },
                },
              }}
            >
              {title}
              <OpenInNew
                className="title-link-icon"
                sx={{
                  fontSize: 14,
                  opacity: 0.5,
                  transition: 'all 0.15s ease',
                }}
              />
            </Typography>
          ) : (
            <Typography
              variant={compact ? 'subtitle2' : 'subtitle1'}
              sx={{
                fontWeight: 700,
                lineHeight: 1.2,
                color: 'text.primary',
              }}
            >
              {title}
            </Typography>
          )}

          {titleBadge && (
            <Typography
              variant="caption"
              sx={{
                fontSize: 10,
                fontWeight: 700,
                lineHeight: 1.2,
                px: 0.75,
                py: 0.25,
                borderRadius: radii.pill,
                bgcolor: toneColors.info.container,
                color: toneColors.info.main,
                flexShrink: 0,
              }}
            >
              {titleBadge}
            </Typography>
          )}
        </Box>

        {subtitle && (
          <Typography
            variant="caption"
            color="text.secondary"
            sx={{ display: 'block', mt: 0.25 }}
          >
            {subtitle}
          </Typography>
        )}
      </Box>

      {headerRight}
    </Box>

    {children}
  </Paper>
);

export interface HealthTooltipFooterMetricsProps {
  readonly metrics: readonly BreakdownFooterMetric[];
  readonly compact?: boolean;
  readonly testId?: string;
}

/**
 * Shared footer derived-metrics bar (`justify-content: space-between`, with the
 * rightmost metric flush-right aligned) reused across breakdown popovers and
 * trend comparison tooltips.
 */
export const HealthTooltipFooterMetrics = ({
  metrics,
  compact = false,
  testId = 'popover-footer-metrics',
}: HealthTooltipFooterMetricsProps) => {
  if (metrics.length === 0) return null;
  return (
    <>
      <Divider sx={{ my: compact ? 1 : 1.5 }} />
      <Box
        data-testid={testId}
        sx={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'flex-start',
          gap: 2,
          px: 1,
        }}
      >
        {metrics.map((metric, idx) => {
          const isRightAligned =
            metrics.length > 1 && idx === metrics.length - 1;
          return (
            <Box
              key={metric.label}
              sx={{
                minWidth: 0,
                textAlign: isRightAligned ? 'right' : 'left',
              }}
            >
              {metric.tooltip ? (
                <HealthTooltip title={metric.tooltip} placement="top">
                  <Typography
                    variant="caption"
                    tabIndex={0}
                    sx={{
                      fontSize: 10.5,
                      fontWeight: 600,
                      color: 'text.secondary',
                      display: 'inline-block',
                      textDecoration: 'underline dotted',
                      textUnderlineOffset: '3px',
                      cursor: 'help',
                    }}
                  >
                    {metric.label}
                  </Typography>
                </HealthTooltip>
              ) : (
                <Typography
                  variant="caption"
                  sx={{
                    fontSize: 10.5,
                    fontWeight: 600,
                    color: 'text.secondary',
                    display: 'block',
                  }}
                >
                  {metric.label}
                </Typography>
              )}
              <Box
                sx={{
                  display: 'flex',
                  alignItems: 'baseline',
                  justifyContent: isRightAligned ? 'flex-end' : 'flex-start',
                  gap: 0.75,
                  mt: 0.25,
                  flexWrap: 'wrap',
                }}
              >
                <Typography
                  variant="body2"
                  sx={{
                    fontWeight: 700,
                    fontVariantNumeric: 'tabular-nums',
                    color: 'text.primary',
                  }}
                >
                  {metric.valueText}
                </Typography>
                {metric.secondaryText && (
                  <Typography
                    variant="caption"
                    sx={{
                      fontSize: 11,
                      fontVariantNumeric: 'tabular-nums',
                      color: 'text.secondary',
                    }}
                  >
                    {metric.secondaryText}
                  </Typography>
                )}
              </Box>
            </Box>
          );
        })}
      </Box>
    </>
  );
};
