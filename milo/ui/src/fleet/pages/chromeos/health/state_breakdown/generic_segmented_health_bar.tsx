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

import { Box } from '@mui/material';

import { focusRingSx } from '@/fleet/theme/recipes';
import { fleetColors, radii } from '@/fleet/theme/tokens';

import { HealthBreakdownViewModel } from './breakdown_view_model';
import { HealthBreakdownPopover } from './health_breakdown_popover';

export interface GenericSegmentedHealthBarProps {
  readonly viewModel: HealthBreakdownViewModel;
  readonly hasData?: boolean;
  readonly height?: number;
  readonly testId?: string;
  readonly popoverTestId?: string;
  readonly enterDelay?: number;
  readonly disabled?: boolean;
}

/**
 * Platform-agnostic proportional segmented health bar with padded hover/focus
 * hit target and integrated `HealthBreakdownPopover`.
 */
export const GenericSegmentedHealthBar = ({
  viewModel,
  hasData: hasDataProp,
  height = 4,
  testId,
  popoverTestId,
  enterDelay,
  disabled,
}: GenericSegmentedHealthBarProps) => {
  const hasData = hasDataProp ?? viewModel.total > 0;
  const activeSegments = viewModel.segments.filter((s) => s.count > 0);

  const ariaDescription =
    activeSegments.length > 0
      ? activeSegments
          .map((s) => `${s.label}: ${s.countText} (${s.pct}%)`)
          .join(', ')
      : 'No devices';

  return (
    <HealthBreakdownPopover
      viewModel={viewModel}
      hasData={hasData}
      enterDelay={enterDelay}
      disabled={disabled}
      popoverTestId={popoverTestId}
    >
      <Box
        data-testid={testId ?? `segmented-health-bar-${viewModel.title}`}
        tabIndex={0}
        role="progressbar"
        aria-valuenow={viewModel.ariaValueNow}
        aria-label={`${viewModel.title} device health state distribution: ${ariaDescription}`}
        sx={{
          display: 'flex',
          alignItems: 'center',
          width: '100%',
          py: 0.5,
          boxSizing: 'border-box',
          cursor: hasData ? 'pointer' : 'default',
          position: 'relative',
          bgcolor: 'transparent',
          ...focusRingSx,
          ...(hasData && {
            '&:hover .segmented-bar-track, &:focus-visible .segmented-bar-track':
              {
                transform: 'scaleY(1.75)',
                filter: 'brightness(1.08)',
              },
          }),
        }}
      >
        <Box
          className="segmented-bar-track"
          sx={{
            display: 'flex',
            width: '100%',
            height,
            borderRadius: radii.pill,
            overflow: 'hidden',
            isolation: 'isolate',
            pointerEvents: 'none',
            bgcolor: fleetColors.track,
            position: 'relative',
            transformOrigin: 'center',
            transition:
              'transform 0.15s cubic-bezier(0.4, 0, 0.2, 1), filter 0.15s ease',
          }}
        >
          {activeSegments.map((s, index) => (
            <Box
              key={s.key}
              data-testid={`bar-segment-${s.key}`}
              sx={{
                width: `${s.pct}%`,
                flex: `${s.count} 0 0%`,
                bgcolor: s.color,
                height: '100%',
                transition: 'width 0.3s ease',
                ...(index === 0 && {
                  borderTopLeftRadius: 'inherit',
                  borderBottomLeftRadius: 'inherit',
                }),
                ...(index === activeSegments.length - 1 && {
                  borderTopRightRadius: 'inherit',
                  borderBottomRightRadius: 'inherit',
                }),
              }}
            />
          ))}
        </Box>
      </Box>
    </HealthBreakdownPopover>
  );
};
