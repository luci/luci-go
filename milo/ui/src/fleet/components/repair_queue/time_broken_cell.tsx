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

import { Tooltip, Typography } from '@mui/material';

import { focusRingSx } from '@/fleet/theme/recipes';
import { fontSizes, radii } from '@/fleet/theme/tokens';
import { prettyDateTime } from '@/fleet/utils/dates';

import { formatTimeBroken } from './utils';

export interface TimeBrokenCellProps {
  readonly createdAt?: string;
}

export const TimeBrokenCell = ({ createdAt }: TimeBrokenCellProps) => {
  const formatted = formatTimeBroken(createdAt);
  if (formatted === '-') {
    return (
      <Typography variant="body2" noWrap sx={{ fontSize: fontSizes.label }}>
        -
      </Typography>
    );
  }

  const exactTime = prettyDateTime(createdAt);
  return (
    <Tooltip title={exactTime ? `Broken since ${exactTime}` : ''} arrow>
      <Typography
        variant="body2"
        noWrap
        tabIndex={0}
        sx={{
          ...focusRingSx,
          borderRadius: radii.sm,
          display: 'inline-block',
          fontSize: fontSizes.label,
          fontVariantNumeric: 'tabular-nums',
          cursor: 'default',
        }}
      >
        {formatted}
      </Typography>
    </Tooltip>
  );
};
