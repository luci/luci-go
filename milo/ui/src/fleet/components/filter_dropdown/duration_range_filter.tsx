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

import { InputAdornment, TextField, Typography } from '@mui/material';
import {
  forwardRef,
  useEffect,
  useImperativeHandle,
  useRef,
  useState,
} from 'react';

export interface DurationRangeFilterValue {
  /** Minimum elapsed duration in minutes (inclusive). */
  minMinutes?: number;
  /** Maximum elapsed duration in minutes (inclusive). */
  maxMinutes?: number;
}

export interface DurationRangeFilterProps {
  value: DurationRangeFilterValue;
  onChange: (value: DurationRangeFilterValue) => void;
  onValidityChange?: (isValid: boolean) => void;
  helperText?: string;
}

interface DurationParts {
  hours: string;
  minutes: string;
}

const minutesToParts = (totalMinutes: number | undefined): DurationParts => {
  if (totalMinutes === undefined || !Number.isFinite(totalMinutes)) {
    return { hours: '', minutes: '' };
  }
  const rounded = Math.max(0, Math.round(totalMinutes));
  const hours = Math.floor(rounded / 60);
  const minutes = rounded % 60;
  return {
    hours: hours > 0 || minutes === 0 ? String(hours) : '',
    minutes: minutes > 0 ? String(minutes) : '',
  };
};

const parseNonNegativeInt = (raw: string): number | null | 'invalid' => {
  const trimmed = raw.trim();
  if (trimmed === '') {
    return null;
  }
  if (!/^\d+$/.test(trimmed)) {
    return 'invalid';
  }
  return Number.parseInt(trimmed, 10);
};

const partsToMinutes = (
  parts: DurationParts,
): { value: number | undefined; valid: boolean } => {
  const hours = parseNonNegativeInt(parts.hours);
  const minutes = parseNonNegativeInt(parts.minutes);

  if (hours === 'invalid' || minutes === 'invalid') {
    return { value: undefined, valid: false };
  }
  if (minutes !== null && minutes >= 60) {
    return { value: undefined, valid: false };
  }
  if (hours === null && minutes === null) {
    return { value: undefined, valid: true };
  }
  return {
    value: (hours ?? 0) * 60 + (minutes ?? 0),
    valid: true,
  };
};

export const DurationRangeFilter = forwardRef(function DurationRangeFilter(
  { value, onChange, onValidityChange, helperText }: DurationRangeFilterProps,
  ref,
) {
  const minHoursRef = useRef<HTMLInputElement>(null);

  useImperativeHandle(ref, () => ({
    focus: () => {
      minHoursRef.current?.focus();
    },
  }));

  const [minParts, setMinParts] = useState<DurationParts>(() =>
    minutesToParts(value.minMinutes),
  );
  const [maxParts, setMaxParts] = useState<DurationParts>(() =>
    minutesToParts(value.maxMinutes),
  );

  useEffect(() => {
    setMinParts((prev) =>
      partsToMinutes(prev).value === value.minMinutes
        ? prev
        : minutesToParts(value.minMinutes),
    );
    setMaxParts((prev) =>
      partsToMinutes(prev).value === value.maxMinutes
        ? prev
        : minutesToParts(value.maxMinutes),
    );
  }, [value.minMinutes, value.maxMinutes]);

  const parsedMin = partsToMinutes(minParts);
  const parsedMax = partsToMinutes(maxParts);
  const isOrderValid =
    parsedMin.value === undefined ||
    parsedMax.value === undefined ||
    parsedMin.value <= parsedMax.value;
  const isValid = parsedMin.valid && parsedMax.valid && isOrderValid;

  useEffect(() => {
    onValidityChange?.(isValid);
  }, [isValid, onValidityChange]);

  const emitChange = (nextMin: DurationParts, nextMax: DurationParts) => {
    const minRes = partsToMinutes(nextMin);
    const maxRes = partsToMinutes(nextMax);
    if (
      minRes.valid &&
      maxRes.valid &&
      (minRes.value === undefined ||
        maxRes.value === undefined ||
        minRes.value <= maxRes.value)
    ) {
      onChange({ minMinutes: minRes.value, maxMinutes: maxRes.value });
    }
  };

  const handleMinChange = (patch: Partial<DurationParts>) => {
    const next = { ...minParts, ...patch };
    setMinParts(next);
    emitChange(next, maxParts);
  };

  const handleMaxChange = (patch: Partial<DurationParts>) => {
    const next = { ...maxParts, ...patch };
    setMaxParts(next);
    emitChange(minParts, next);
  };

  const errorMessage =
    !parsedMin.valid || !parsedMax.valid
      ? 'Hours must be >= 0 and minutes must be 0–59.'
      : !isOrderValid
        ? 'Min duration must be less than or equal to Max.'
        : undefined;

  return (
    // eslint-disable-next-line jsx-a11y/no-noninteractive-element-interactions
    <div
      role="group"
      aria-label="Duration range filter"
      tabIndex={-1}
      css={{
        display: 'flex',
        flexDirection: 'column',
        gap: 12,
        width: 300,
        padding: '12px 16px',
        outline: 'none',
      }}
      onKeyDown={(e) => {
        if (
          e.key === 'Escape' ||
          (e.key === 'Enter' && (e.ctrlKey || e.metaKey))
        ) {
          return;
        }
        e.stopPropagation();
      }}
    >
      <div css={{ display: 'flex', alignItems: 'center', gap: 8 }}>
        <Typography
          variant="caption"
          color="text.secondary"
          sx={{ width: 32, flexShrink: 0, fontWeight: 500 }}
        >
          Min
        </Typography>
        <TextField
          error={!parsedMin.valid || !isOrderValid}
          value={minParts.hours}
          placeholder="0"
          type="number"
          size="small"
          inputRef={minHoursRef}
          slotProps={{
            htmlInput: {
              min: 0,
              step: 1,
              'aria-label': 'Min hours',
            },
            input: {
              endAdornment: <InputAdornment position="end">h</InputAdornment>,
            },
          }}
          onChange={(e) => handleMinChange({ hours: e.target.value })}
        />
        <TextField
          error={!parsedMin.valid || !isOrderValid}
          value={minParts.minutes}
          placeholder="0"
          type="number"
          size="small"
          slotProps={{
            htmlInput: {
              min: 0,
              max: 59,
              step: 1,
              'aria-label': 'Min minutes',
            },
            input: {
              endAdornment: <InputAdornment position="end">m</InputAdornment>,
            },
          }}
          onChange={(e) => handleMinChange({ minutes: e.target.value })}
        />
      </div>

      <div css={{ display: 'flex', alignItems: 'center', gap: 8 }}>
        <Typography
          variant="caption"
          color="text.secondary"
          sx={{ width: 32, flexShrink: 0, fontWeight: 500 }}
        >
          Max
        </Typography>
        <TextField
          error={!parsedMax.valid || !isOrderValid}
          value={maxParts.hours}
          placeholder="0"
          type="number"
          size="small"
          slotProps={{
            htmlInput: {
              min: 0,
              step: 1,
              'aria-label': 'Max hours',
            },
            input: {
              endAdornment: <InputAdornment position="end">h</InputAdornment>,
            },
          }}
          onChange={(e) => handleMaxChange({ hours: e.target.value })}
        />
        <TextField
          error={!parsedMax.valid || !isOrderValid}
          value={maxParts.minutes}
          placeholder="0"
          type="number"
          size="small"
          slotProps={{
            htmlInput: {
              min: 0,
              max: 59,
              step: 1,
              'aria-label': 'Max minutes',
            },
            input: {
              endAdornment: <InputAdornment position="end">m</InputAdornment>,
            },
          }}
          onChange={(e) => handleMaxChange({ minutes: e.target.value })}
        />
      </div>

      {errorMessage && (
        <Typography variant="caption" color="error">
          {errorMessage}
        </Typography>
      )}
      {!errorMessage && helperText && (
        <Typography variant="caption" color="text.secondary">
          {helperText}
        </Typography>
      )}
    </div>
  );
});
