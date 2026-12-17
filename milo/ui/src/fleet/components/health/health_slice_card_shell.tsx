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

import {
  DragIndicator,
  ErrorOutline,
  MoreVert,
  OpenInNew,
} from '@mui/icons-material';
import { Box, IconButton, LinearProgress, Typography } from '@mui/material';
import {
  DragEvent,
  KeyboardEvent,
  MouseEvent,
  ReactNode,
  useMemo,
  useRef,
} from 'react';
import { Link } from 'react-router';

import { EllipsisTooltip } from '@/fleet/components/ellipsis_tooltip';
import { focusRingSx, subMetricRowSx } from '@/fleet/theme/recipes';
import {
  elevations,
  fleetColors,
  fontSizes,
  iconSizes,
  radii,
  toneColors,
} from '@/fleet/theme/tokens';

import { HealthBreakdownViewModel } from './breakdown_view_model';
import { GenericSegmentedHealthBar } from './generic_segmented_health_bar';
import { HealthBreakdownPopover } from './health_breakdown_popover';
import { SavedHealthSliceLike } from './health_slice_dialog';
import { getHealthStatus } from './health_status_utils';

export interface HealthSliceCardShellProps<T extends SavedHealthSliceLike> {
  readonly slice: T;
  readonly testId: string;
  readonly isSelected: boolean;
  readonly isDefault: boolean;
  readonly isMenuOpen?: boolean;
  readonly isDragging?: boolean;
  readonly isDragOver?: boolean;
  readonly isAnyDragging?: boolean;
  readonly deviceListUrl: string;
  readonly openDevicesInNewTab?: boolean;
  readonly openDevicesTitle?: string;
  readonly menuAriaLabel?: string;
  readonly titleBadge?: ReactNode;
  readonly onSelect?: (slice: T) => void;
  readonly onOpenMenu: (event: MouseEvent<HTMLElement>, slice: T) => void;
  readonly onDragStart?: (slice: T, e: DragEvent<HTMLDivElement>) => void;
  readonly onDragOver?: (slice: T, e: DragEvent<HTMLDivElement>) => void;
  readonly onDragEnter?: (slice: T, e: DragEvent<HTMLDivElement>) => void;
  readonly onDragLeave?: (slice: T, e: DragEvent<HTMLDivElement>) => void;
  readonly onDrop?: (slice: T, e: DragEvent<HTMLDivElement>) => void;
  readonly onDragEnd?: (e: DragEvent<HTMLDivElement>) => void;
  readonly children: ReactNode;
}

/**
 * Shared 128px draggable card shell for saved health slices across ChromeOS
 * Health and Android/Pixel Activity Monitor.
 */
export const HealthSliceCardShell = <T extends SavedHealthSliceLike>({
  slice,
  testId,
  isSelected,
  isDefault,
  isMenuOpen = false,
  isDragging = false,
  isDragOver = false,
  isAnyDragging = false,
  deviceListUrl,
  openDevicesInNewTab = false,
  openDevicesTitle,
  menuAriaLabel,
  titleBadge,
  onSelect,
  onOpenMenu,
  onDragStart,
  onDragOver,
  onDragEnter,
  onDragLeave,
  onDrop,
  onDragEnd,
  children,
}: HealthSliceCardShellProps<T>) => {
  const wasDraggedRef = useRef(false);
  const resolvedOpenDevicesTitle =
    openDevicesTitle ??
    (openDevicesInNewTab ? 'Open device list in new tab' : 'Open device list');

  const handleTitleKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      onSelect?.(slice);
    }
  };

  return (
    <Box
      data-testid={testId}
      draggable={Boolean(onDragStart)}
      onDragStart={(e) => {
        wasDraggedRef.current = true;
        e.dataTransfer.setData('text/plain', slice.id);
        e.dataTransfer.effectAllowed = 'move';
        onDragStart?.(slice, e);
      }}
      onDragOver={(e) => {
        e.preventDefault();
        e.stopPropagation();
        e.dataTransfer.dropEffect = 'move';
        onDragOver?.(slice, e);
      }}
      onDragEnter={(e) => {
        e.preventDefault();
        e.stopPropagation();
        onDragEnter?.(slice, e);
      }}
      onDragLeave={(e) => {
        e.stopPropagation();
        onDragLeave?.(slice, e);
      }}
      onDrop={(e) => {
        e.preventDefault();
        e.stopPropagation();
        onDrop?.(slice, e);
      }}
      onDragEnd={(e) => {
        onDragEnd?.(e);
        setTimeout(() => {
          wasDraggedRef.current = false;
        }, 100);
      }}
      onClick={() => {
        if (wasDraggedRef.current) {
          wasDraggedRef.current = false;
          return;
        }
        onSelect?.(slice);
      }}
      sx={{
        position: 'relative',
        zIndex: isDragOver ? 10 : 1,
        p: 1.75,
        borderRadius: radii.md,
        bgcolor: isDragOver
          ? fleetColors.primaryContainer
          : isSelected
            ? fleetColors.infoCard
            : fleetColors.surface,
        border: '1px solid',
        borderColor: isDragOver
          ? 'primary.main'
          : isSelected
            ? 'primary.main'
            : 'divider',
        outline: isDragOver ? `2px dashed ${fleetColors.primary}` : 'none',
        outlineOffset: isDragOver ? '2px' : 0,
        opacity: isDragging ? 0.35 : 1,
        transform: 'none',
        boxShadow: isDragOver ? 4 : isSelected ? 1 : elevations.card,
        display: 'flex',
        flexDirection: 'column',
        justifyContent: 'space-between',
        width: '100%',
        minWidth: 0,
        minHeight: 128,
        height: 128,
        boxSizing: 'border-box',
        userSelect: 'none',
        cursor: onDragStart ? 'grab' : onSelect ? 'pointer' : 'default',
        '&:active': {
          cursor: onDragStart ? 'grabbing' : undefined,
        },
        transition: 'all 0.15s ease-in-out',
        '& *': isAnyDragging ? { pointerEvents: 'none' } : undefined,
        '&:hover .slice-card-actions': {
          opacity: 1,
        },
        '&:hover': onSelect
          ? {
              borderColor: isSelected ? 'primary.dark' : 'primary.main',
              bgcolor: isSelected
                ? fleetColors.primaryContainer
                : 'action.hover',
              boxShadow: isSelected ? 2 : elevations.card,
            }
          : {},
      }}
    >
      {/* Top Row: Title with Drag Handle, optional badge & Action Controls */}
      <Box
        sx={{
          display: 'flex',
          alignItems: 'flex-start',
          justifyContent: 'space-between',
          gap: 0.75,
        }}
      >
        <Box
          role="button"
          tabIndex={0}
          aria-pressed={isSelected}
          aria-label={`Health slice ${slice.name}`}
          onKeyDown={handleTitleKeyDown}
          sx={{
            ...focusRingSx,
            display: 'flex',
            flexDirection: 'column',
            minWidth: 0,
            flex: 1,
            cursor: onSelect ? 'pointer' : 'default',
            borderRadius: radii.sm,
          }}
        >
          <Box
            sx={{
              display: 'flex',
              alignItems: 'center',
              gap: 0.5,
              minWidth: 0,
            }}
          >
            {Boolean(onDragStart) && (
              <DragIndicator
                sx={{
                  fontSize: 16,
                  color: isSelected ? 'primary.main' : 'text.disabled',
                  opacity: 0.6,
                  cursor: 'grab',
                  flexShrink: 0,
                  '&:hover': {
                    opacity: 1,
                    color: 'primary.main',
                  },
                }}
              />
            )}
            <EllipsisTooltip tooltip={slice.name}>
              <Typography
                component="span"
                sx={{
                  display: 'block',
                  fontWeight: 700,
                  fontSize: 14,
                  lineHeight: 1.3,
                  color: isSelected ? 'primary.dark' : 'text.primary',
                  userSelect: 'none',
                  overflow: 'hidden',
                  textOverflow: 'ellipsis',
                  whiteSpace: 'nowrap',
                  '&:hover': onSelect
                    ? { textDecoration: 'underline' }
                    : undefined,
                }}
              >
                {slice.name}
              </Typography>
            </EllipsisTooltip>

            {titleBadge && (
              <Box sx={{ flexShrink: 0, ml: '2px' }}>{titleBadge}</Box>
            )}
          </Box>

          {isDefault && (
            <Typography
              variant="caption"
              data-testid={`slice-default-badge-${slice.id}`}
              sx={{
                fontSize: 11,
                fontWeight: 500,
                color: 'text.disabled',
                lineHeight: 1,
                mt: 0.5,
                pl: onDragStart ? 2.5 : 0,
              }}
            >
              Default view
            </Typography>
          )}
        </Box>

        <Box
          className="slice-card-actions"
          sx={{
            display: 'flex',
            alignItems: 'center',
            gap: 0.25,
            flexShrink: 0,
            opacity: isMenuOpen ? 1 : 0.45,
            transition: 'opacity 0.15s ease-in-out',
          }}
        >
          {openDevicesInNewTab ? (
            <IconButton
              component="a"
              href={deviceListUrl}
              target="_blank"
              rel="noreferrer"
              size="small"
              aria-label={`Open devices for ${slice.name}`}
              title={resolvedOpenDevicesTitle}
              onClick={(e) => e.stopPropagation()}
              onMouseDown={(e) => e.stopPropagation()}
              sx={{
                p: 0.25,
                color: 'text.secondary',
                '&:hover': { color: 'primary.main', bgcolor: 'action.hover' },
              }}
            >
              <OpenInNew sx={{ fontSize: 16 }} />
            </IconButton>
          ) : (
            <IconButton
              component={Link}
              to={deviceListUrl}
              size="small"
              aria-label={`Open devices for ${slice.name}`}
              title={resolvedOpenDevicesTitle}
              onClick={(e) => e.stopPropagation()}
              onMouseDown={(e) => e.stopPropagation()}
              sx={{
                p: 0.25,
                color: 'text.secondary',
                '&:hover': { color: 'primary.main', bgcolor: 'action.hover' },
              }}
            >
              <OpenInNew sx={{ fontSize: 16 }} />
            </IconButton>
          )}

          <IconButton
            size="small"
            aria-label={menuAriaLabel ?? `More options for ${slice.name}`}
            title="More options"
            onClick={(e) => {
              e.stopPropagation();
              onOpenMenu(e, slice);
            }}
            onMouseDown={(e) => e.stopPropagation()}
            sx={{
              p: 0.25,
              color: 'text.secondary',
              '&:hover': { color: 'primary.main', bgcolor: 'action.hover' },
            }}
          >
            <MoreVert sx={{ fontSize: 17 }} />
          </IconButton>
        </Box>
      </Box>

      {/* Bottom Metric Section */}
      <Box sx={{ width: '100%' }}>{children}</Box>
    </Box>
  );
};

export interface HealthSliceMetricBodyProps {
  readonly sliceId: string;
  readonly pct: number | undefined;
  readonly metricLabel: string;
  readonly isLoading: boolean;
  readonly isError?: boolean;
  readonly errorLabel?: string;
  readonly viewModel: HealthBreakdownViewModel;
  readonly hasPopoverData?: boolean;
  readonly popoverTestId?: string;
  readonly barTestId?: string;
  readonly enterDelay?: number;
}

/**
 * Shared bottom metric section for saved health slice cards across ChromeOS
 * Health and Android/Pixel Health: KPI percentage, status trigger with
 * breakdown popover, loading bar, error banner, and segmented health bar.
 */
export const HealthSliceMetricBody = ({
  sliceId,
  pct,
  metricLabel,
  isLoading,
  isError = false,
  errorLabel = 'Failed to load health data',
  viewModel,
  hasPopoverData,
  popoverTestId,
  barTestId,
  enterDelay,
}: HealthSliceMetricBodyProps) => {
  const formattedPct = useMemo(() => {
    if (pct === undefined || Number.isNaN(pct)) return undefined;
    const [intPart, decPart] = pct.toFixed(1).split('.');
    return { intPart, decPart };
  }, [pct]);

  const healthMeta = pct !== undefined ? getHealthStatus(pct) : undefined;

  if (isError) {
    return (
      <Box
        role="alert"
        sx={{
          display: 'flex',
          alignItems: 'center',
          gap: 0.75,
          py: 0.5,
          px: 1,
          borderRadius: radii.sm,
          backgroundColor: toneColors.error.container,
          color: toneColors.error.onContainer,
        }}
      >
        <ErrorOutline sx={{ fontSize: iconSizes.control, flexShrink: 0 }} />
        <Typography
          variant="caption"
          sx={{
            color: 'inherit',
            fontSize: fontSizes.caption,
            lineHeight: 1.3,
          }}
        >
          {errorLabel}
        </Typography>
      </Box>
    );
  }

  return (
    <>
      <Box
        sx={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          mb: 1,
          gap: 1,
        }}
      >
        <Box
          sx={{
            display: 'inline-flex',
            alignItems: 'baseline',
            gap: 0.75,
            minWidth: 0,
          }}
        >
          <Typography
            variant="h5"
            component="span"
            data-testid={`slice-pct-${sliceId}`}
            aria-label={pct !== undefined ? `${pct.toFixed(1)}%` : undefined}
            sx={{
              fontWeight: 800,
              lineHeight: 1,
              fontSize: fontSizes.headline,
              fontVariantNumeric: 'tabular-nums',
              color:
                healthMeta !== undefined
                  ? `${healthMeta.color}.main`
                  : 'text.secondary',
            }}
          >
            {formattedPct !== undefined ? (
              <>
                {formattedPct.intPart}
                <Box
                  component="span"
                  sx={{ fontSize: '0.75em', fontWeight: 700 }}
                >
                  .{formattedPct.decPart}%
                </Box>
              </>
            ) : isLoading ? (
              '...'
            ) : (
              '—'
            )}
          </Typography>
          <Typography
            variant="caption"
            sx={{
              fontWeight: 600,
              color: 'text.secondary',
              whiteSpace: 'nowrap',
            }}
          >
            {metricLabel}
          </Typography>
        </Box>

        <HealthBreakdownPopover
          viewModel={viewModel}
          hasData={hasPopoverData}
          popoverTestId={popoverTestId}
          enterDelay={enterDelay}
        >
          <Typography
            variant="caption"
            data-testid={`slice-status-label-${sliceId}`}
            tabIndex={0}
            sx={{
              ...subMetricRowSx,
              fontWeight: 700,
              fontSize: fontSizes.caption,
              color:
                healthMeta !== undefined
                  ? `${healthMeta.color}.main`
                  : 'text.secondary',
              whiteSpace: 'nowrap',
              cursor: 'pointer',
              px: 0.5,
              py: 0.25,
            }}
          >
            {pct === undefined
              ? isLoading
                ? 'Loading...'
                : 'No data'
              : (healthMeta?.status ?? 'No data')}
          </Typography>
        </HealthBreakdownPopover>
      </Box>

      {isLoading ? (
        <LinearProgress
          variant="indeterminate"
          color={healthMeta?.color ?? 'primary'}
          sx={{ height: 4, borderRadius: radii.sm }}
        />
      ) : (
        <GenericSegmentedHealthBar
          viewModel={viewModel}
          hasData={hasPopoverData}
          height={4}
          testId={barTestId ?? `slice-health-bar-${sliceId}`}
          popoverTestId={popoverTestId}
          enterDelay={enterDelay}
        />
      )}
    </>
  );
};
