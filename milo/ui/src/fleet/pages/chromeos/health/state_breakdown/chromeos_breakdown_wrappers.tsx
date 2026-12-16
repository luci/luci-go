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

import { HTMLAttributes, ReactElement, useMemo } from 'react';

import { GenericSegmentedHealthBar } from '@/fleet/components/health/generic_segmented_health_bar';
import { HealthBreakdownPopover } from '@/fleet/components/health/health_breakdown_popover';
import { HealthBreakdownPopoverContent } from '@/fleet/components/health/health_breakdown_popover_content';

import {
  buildChromeOsBreakdownViewModel,
  ChromeOsBreakdownViewModelInput,
  EMPTY_CHROMEOS_BREAKDOWN,
} from './chromeos_breakdown_adapter';
import { DeviceStateBreakdown } from './compute_breakdown_stats';

export type HealthStatePopoverContentProps = ChromeOsBreakdownViewModelInput;

export const HealthStatePopoverContent = ({
  title,
  breakdown = EMPTY_CHROMEOS_BREAKDOWN,
  availabilityPct,
  healthPct,
  baseFilter,
}: HealthStatePopoverContentProps) => {
  const viewModel = useMemo(
    () =>
      buildChromeOsBreakdownViewModel({
        title,
        breakdown,
        availabilityPct,
        healthPct,
        baseFilter,
      }),
    [title, breakdown, availabilityPct, healthPct, baseFilter],
  );

  return <HealthBreakdownPopoverContent viewModel={viewModel} />;
};

export interface HealthStatePopoverProps {
  readonly title: string;
  readonly breakdown?: DeviceStateBreakdown | undefined;
  readonly availabilityPct?: number;
  readonly healthPct?: number;
  readonly baseFilter?: string;
  readonly children: ReactElement<HTMLAttributes<HTMLElement>>;
  readonly disabled?: boolean;
  readonly enterDelay?: number;
  readonly transitionDuration?: number;
}

export const HealthStatePopover = ({
  title,
  breakdown = EMPTY_CHROMEOS_BREAKDOWN,
  availabilityPct,
  healthPct,
  baseFilter,
  children,
  disabled = false,
  enterDelay = 120,
  transitionDuration,
}: HealthStatePopoverProps) => {
  const viewModel = useMemo(
    () =>
      buildChromeOsBreakdownViewModel({
        title,
        breakdown,
        availabilityPct,
        healthPct,
        baseFilter,
      }),
    [title, breakdown, availabilityPct, healthPct, baseFilter],
  );

  const hasData =
    viewModel.total > 0 ||
    availabilityPct !== undefined ||
    healthPct !== undefined;

  return (
    <HealthBreakdownPopover
      viewModel={viewModel}
      hasData={hasData}
      disabled={disabled}
      enterDelay={enterDelay}
      transitionDuration={transitionDuration}
    >
      {children}
    </HealthBreakdownPopover>
  );
};

export interface SegmentedHealthBarProps {
  readonly title: string;
  readonly breakdown?: DeviceStateBreakdown | undefined;
  readonly height?: number;
  readonly availabilityPct?: number;
  readonly healthPct?: number;
  readonly baseFilter?: string;
  readonly testId?: string;
  readonly enterDelay?: number;
}

export const SegmentedHealthBar = ({
  title,
  breakdown,
  height = 4,
  availabilityPct,
  healthPct,
  baseFilter,
  testId,
  enterDelay,
}: SegmentedHealthBarProps) => {
  const safeBreakdown = breakdown ?? EMPTY_CHROMEOS_BREAKDOWN;
  const viewModel = useMemo(
    () =>
      buildChromeOsBreakdownViewModel({
        title,
        breakdown: safeBreakdown,
        availabilityPct,
        healthPct,
        baseFilter,
      }),
    [title, safeBreakdown, availabilityPct, healthPct, baseFilter],
  );

  const hasData =
    viewModel.total > 0 ||
    availabilityPct !== undefined ||
    healthPct !== undefined;

  return (
    <GenericSegmentedHealthBar
      viewModel={viewModel}
      hasData={hasData}
      height={height}
      testId={testId}
      enterDelay={enterDelay}
    />
  );
};
