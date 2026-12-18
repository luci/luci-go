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

import OpenInNewIcon from '@mui/icons-material/OpenInNew';
import { Box, Link, Tooltip } from '@mui/material';

import { HighlightCharacter } from '@/fleet/components/highlight_character';
import { StatusPill } from '@/fleet/components/status_pill/status_pill';
import { actionRowSx } from '@/fleet/theme/recipes';
import * as tk from '@/fleet/theme/tokens';
import { fuzzySubstring } from '@/fleet/utils/fuzzy_sort';

import { getCampusMapsUrl, getLabstopUrl } from './site_helpers';

const pillInnerSx = {
  ...actionRowSx,
  gap: 0.5,
  fontFamily: tk.fontFamilies.mono,
  color: tk.fleetColors.primary,
} as const;

const linkPillInnerSx = {
  ...actionRowSx,
  gap: 0.5,
  color: tk.fleetColors.primary,
} as const;

export interface SiteCodeBadgeProps {
  readonly siteId: string;
  readonly searchQuery?: string;
}

export const SiteCodeBadge = ({ siteId, searchQuery }: SiteCodeBadgeProps) => {
  const trimmed = searchQuery?.trim() ?? '';
  const matchIdx = trimmed ? fuzzySubstring(trimmed, siteId)[1] : undefined;
  const campusMapsUrl = getCampusMapsUrl(siteId);
  const idBadge = (
    <HighlightCharacter
      variant="inherit"
      component="span"
      truncate="none"
      highlightVariant="background"
      highlightIndexes={matchIdx}
      sx={{ display: 'inline', fontFamily: tk.fontFamilies.mono }}
    >
      {siteId}
    </HighlightCharacter>
  );

  if (!campusMapsUrl) {
    return (
      <StatusPill tone="neutral" dot={false}>
        {idBadge}
      </StatusPill>
    );
  }
  return (
    <Tooltip title="Open in Campus Maps">
      <Link
        href={campusMapsUrl}
        target="_blank"
        rel="noopener noreferrer"
        underline="none"
        aria-label={`Open ${siteId} in Campus Maps`}
        sx={{ display: 'inline-flex', borderRadius: tk.radii.pill }}
      >
        <StatusPill tone="neutral" dot={false}>
          <Box component="span" sx={pillInnerSx}>
            {idBadge}
            <OpenInNewIcon sx={{ fontSize: tk.fontSizes.caption }} />
          </Box>
        </StatusPill>
      </Link>
    </Tooltip>
  );
};

export const SiteLabstopLink = ({ siteId }: { readonly siteId: string }) => {
  const labstopUrl = getLabstopUrl(siteId);
  if (!labstopUrl) return null;
  return (
    <Tooltip title="Open in Labstop">
      <Link
        href={labstopUrl}
        target="_blank"
        rel="noopener noreferrer"
        underline="none"
        aria-label={`Open ${siteId} in Labstop`}
        sx={{ display: 'inline-flex', borderRadius: tk.radii.pill }}
      >
        <StatusPill tone="neutral" dot={false}>
          <Box component="span" sx={linkPillInnerSx}>
            Labstop
            <OpenInNewIcon sx={{ fontSize: tk.fontSizes.caption }} />
          </Box>
        </StatusPill>
      </Link>
    </Tooltip>
  );
};
