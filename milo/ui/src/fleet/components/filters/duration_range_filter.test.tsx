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

import { render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import {
  DurationRangeFilterCategoryBuilder,
  formatDurationMinutes,
} from './duration_range_filter';
import { buildFilters } from './use_filters';

describe('formatDurationMinutes', () => {
  it('formats minutes, hours, and combined durations', () => {
    expect(formatDurationMinutes(0)).toBe('0m');
    expect(formatDurationMinutes(45)).toBe('45m');
    expect(formatDurationMinutes(60)).toBe('1h');
    expect(formatDurationMinutes(150)).toBe('2h 30m');
  });
});

describe('DurationRangeFilterCategory', () => {
  const builders = {
    time_broken_minutes: new DurationRangeFilterCategoryBuilder().setLabel(
      'Time Broken',
    ),
  };

  it('parses min and max AIP-160 terms and formats chip label', () => {
    const { filters, hasParseError } = buildFilters(
      builders,
      () => {},
      'time_broken_minutes >= 90 AND time_broken_minutes <= 360',
      false,
    );
    expect(hasParseError).toBe(false);
    const cat = filters?.time_broken_minutes;
    expect(cat?.isActive()).toBe(true);
    expect(cat?.value).toEqual({ minMinutes: 90, maxMinutes: 360 });
    expect(cat?.getChipLabel()).toBe('1h 30m <= Time Broken <= 6h');
    expect(cat?.toAIP160()).toBe(
      'time_broken_minutes >= 90 AND time_broken_minutes <= 360',
    );
  });

  it('handles min-only, max-only, and equality filters', () => {
    const minOnly = buildFilters(
      builders,
      () => {},
      'time_broken_minutes >= 45',
      false,
    ).filters?.time_broken_minutes;
    expect(minOnly?.getChipLabel()).toBe('Time Broken >= 45m');
    expect(minOnly?.toAIP160()).toBe('time_broken_minutes >= 45');

    const maxOnly = buildFilters(
      builders,
      () => {},
      'time_broken_minutes <= 120',
      false,
    ).filters?.time_broken_minutes;
    expect(maxOnly?.getChipLabel()).toBe('Time Broken <= 2h');
    expect(maxOnly?.toAIP160()).toBe('time_broken_minutes <= 120');

    const exact = buildFilters(
      builders,
      () => {},
      'time_broken_minutes = 75',
      false,
    ).filters?.time_broken_minutes;
    expect(exact?.getChipLabel()).toBe('Time Broken = 1h 15m');
  });

  it('records warnings for invalid numbers or unsupported comparators', () => {
    const negRes = buildFilters(
      builders,
      () => {},
      'time_broken_minutes >= -5',
      false,
    );
    expect(negRes.warnings.length).toBeGreaterThan(0);
    expect(negRes.filters?.time_broken_minutes.isActive()).toBe(false);

    const strictRes = buildFilters(
      builders,
      () => {},
      'time_broken_minutes > 60',
      false,
    );
    expect(strictRes.warnings.length).toBeGreaterThan(0);
    expect(strictRes.filters?.time_broken_minutes.isActive()).toBe(false);
  });

  it('applies hours + minutes inputs from the dropdown UI', async () => {
    const user = userEvent.setup();
    const { filters } = buildFilters(builders, () => {}, '', false);
    const cat = filters!.time_broken_minutes;
    const onApply = jest.fn();

    render(
      <>
        {cat.render(
          '',
          () => {},
          onApply,
          () => {},
        )}
      </>,
    );

    await user.type(screen.getByLabelText('Min hours'), '1');
    await user.type(screen.getByLabelText('Min minutes'), '30');
    await user.type(screen.getByLabelText('Max hours'), '4');
    await user.type(screen.getByLabelText('Max minutes'), '15');

    await user.click(screen.getByRole('button', { name: 'Apply' }));

    expect(onApply).toHaveBeenCalledTimes(1);
    expect(cat.value).toEqual({ minMinutes: 90, maxMinutes: 255 });
    expect(cat.toAIP160()).toBe(
      'time_broken_minutes >= 90 AND time_broken_minutes <= 255',
    );
  });

  it('keeps 0 in the minutes input without jumping to hours', async () => {
    const user = userEvent.setup();
    const { filters } = buildFilters(builders, () => {}, '', false);
    const cat = filters!.time_broken_minutes;

    render(
      <>
        {cat.render(
          '',
          () => {},
          () => {},
          () => {},
        )}
      </>,
    );

    const minHours = screen.getByLabelText('Min hours');
    const minMinutes = screen.getByLabelText('Min minutes');
    await user.type(minMinutes, '0');

    expect(minMinutes).toHaveValue(0);
    expect(minHours).toHaveValue(null);
  });

  it('closes on Escape even when an input is focused', async () => {
    const user = userEvent.setup();
    const { filters } = buildFilters(builders, () => {}, '', false);
    const cat = filters!.time_broken_minutes;
    const onClose = jest.fn();

    render(
      <>
        {cat.render(
          '',
          () => {},
          () => {},
          onClose,
        )}
      </>,
    );

    const minHours = screen.getByLabelText('Min hours');
    await user.click(minHours);
    await user.keyboard('{Escape}');

    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('disables Apply on invalid minutes >= 60 and min > max', async () => {
    const user = userEvent.setup();
    const { filters } = buildFilters(builders, () => {}, '', false);
    const cat = filters!.time_broken_minutes;

    render(
      <>
        {cat.render(
          '',
          () => {},
          () => {},
          () => {},
        )}
      </>,
    );

    const applyBtn = screen.getByRole('button', { name: 'Apply' });
    const minMinutes = screen.getByLabelText('Min minutes');
    await user.type(minMinutes, '75');
    expect(
      screen.getByText('Hours must be >= 0 and minutes must be 0–59.'),
    ).toBeInTheDocument();
    expect(applyBtn).toBeDisabled();

    await user.clear(minMinutes);
    await user.type(screen.getByLabelText('Min hours'), '5');
    await user.type(screen.getByLabelText('Max hours'), '2');
    expect(
      screen.getByText('Min duration must be less than or equal to Max.'),
    ).toBeInTheDocument();
    expect(applyBtn).toBeDisabled();
  });
});
