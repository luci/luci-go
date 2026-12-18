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

import { TimeBrokenCell } from './time_broken_cell';
import { formatTimeBroken } from './utils';

describe('formatTimeBroken', () => {
  const nowMs = Date.parse('2026-12-17T12:00:00Z');

  it('returns "-" when createdAt is missing or invalid', () => {
    expect(formatTimeBroken(undefined, nowMs)).toBe('-');
    expect(formatTimeBroken('', nowMs)).toBe('-');
    expect(formatTimeBroken('not-a-date', nowMs)).toBe('-');
  });

  it('formats durations under 1 minute as "< 1m"', () => {
    expect(formatTimeBroken('2026-12-17T11:59:40Z', nowMs)).toBe('< 1m');
    expect(formatTimeBroken('2026-12-17T12:05:00Z', nowMs)).toBe('< 1m');
  });

  it('formats minute-level durations', () => {
    expect(formatTimeBroken('2026-12-17T11:15:00Z', nowMs)).toBe('45m');
  });

  it('formats hour and minute durations under 24 hours', () => {
    expect(formatTimeBroken('2026-12-17T10:00:00Z', nowMs)).toBe('2h');
    expect(formatTimeBroken('2026-12-17T08:45:00Z', nowMs)).toBe('3h 15m');
  });

  it('formats day and hour durations at or above 24 hours', () => {
    expect(formatTimeBroken('2026-12-16T12:00:00Z', nowMs)).toBe('1d');
    expect(formatTimeBroken('2026-12-15T08:00:00Z', nowMs)).toBe('2d 4h');
  });
});

describe('TimeBrokenCell', () => {
  it('renders "-" when createdAt is absent', () => {
    render(<TimeBrokenCell />);
    expect(screen.getByText('-')).toBeInTheDocument();
  });

  it('renders formatted elapsed duration when createdAt is provided', () => {
    const twoHoursAgo = new Date(Date.now() - 2 * 60 * 60 * 1000).toISOString();
    render(<TimeBrokenCell createdAt={twoHoursAgo} />);
    expect(screen.getByText('2h')).toBeInTheDocument();
  });
});
