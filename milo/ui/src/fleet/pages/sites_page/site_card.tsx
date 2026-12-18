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

import ArrowForwardIcon from '@mui/icons-material/ArrowForward';
import EditOutlinedIcon from '@mui/icons-material/EditOutlined';
import PlaceOutlinedIcon from '@mui/icons-material/PlaceOutlined';
import { Box, IconButton, Link, Tooltip, Typography } from '@mui/material';
import { Link as RouterLink } from 'react-router';

import { HighlightCharacter } from '@/fleet/components/highlight_character';
import { generateSiteDetailsURL } from '@/fleet/constants/paths';
import {
  actionRowSx,
  focusRingSx,
  iconButtonSx,
  surfaceCardClippedSx,
} from '@/fleet/theme/recipes';
import * as tk from '@/fleet/theme/tokens';
import { fuzzySubstring } from '@/fleet/utils/fuzzy_sort';
import { PhysicalSite } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import {
  formatSiteUpdatedAt,
  getSiteDisplayTitle,
  isPteSite,
} from './site_helpers';
import {
  SiteCampusMapsLink,
  SiteLabstopLink,
  SiteMetroTag,
} from './site_links';
import { SitePlatformRollup } from './site_platform_rollup';
import { SiteMoreMenu, SitePhotoCarousel } from './site_shared';

export interface SiteCardProps {
  readonly site: PhysicalSite;
  readonly searchQuery?: string;
  readonly onEdit?: (site: PhysicalSite) => void;
  readonly onManagePhotos?: (site: PhysicalSite) => void;
  readonly onDelete?: (site: PhysicalSite) => void;
}

const ctrlIconSx = { fontSize: tk.iconSizes.control } as const;
const tipProps = { disableInteractive: true } as const;
const rowBetweenSx = {
  ...actionRowSx,
  justifyContent: 'space-between',
  flexWrap: 'nowrap',
  gap: 1,
} as const;
const colFlex = { display: 'flex', flexDirection: 'column' } as const;
const cardSx = { ...surfaceCardClippedSx, ...colFlex } as const;
const cardBodySx = { p: 2.25, ...colFlex, gap: 1.5, flex: 1 } as const;
const footerSx = { ...rowBetweenSx, mt: 'auto', pt: 1.5 } as const;
const titleRowSx = {
  ...actionRowSx,
  gap: 1,
  flex: 1,
  minWidth: 0,
  flexWrap: 'nowrap',
} as const;
const titleLinkSx = {
  display: 'block',
  minWidth: 0,
  ...focusRingSx,
  borderRadius: tk.radii.sm,
} as const;
const openSiteLinkSx = {
  display: 'inline-flex',
  alignItems: 'center',
  gap: 0.5,
  whiteSpace: 'nowrap',
  fontSize: tk.fontSizes.caption,
  fontWeight: 500,
  flexShrink: 0,
  ...focusRingSx,
  borderRadius: tk.radii.sm,
} as const;
const placeIconSx = {
  fontSize: tk.iconSizes.inline,
  color: tk.fleetColors.primary,
  flexShrink: 0,
} as const;
const cardCarouselSx = { borderBottom: tk.borders.divider } as const;

export const SiteCard = (props: SiteCardProps) => {
  const { site, searchQuery, onEdit, onManagePhotos, onDelete } = props;
  const trimmedQuery = searchQuery?.trim() ?? '';
  const { primaryTitle, subtitle, metroTags } = getSiteDisplayTitle(site);
  const titleMatchIdx = trimmedQuery
    ? fuzzySubstring(trimmedQuery, primaryTitle)[1]
    : undefined;
  const subtitleMatchIdx =
    trimmedQuery && subtitle
      ? fuzzySubstring(trimmedQuery, subtitle)[1]
      : undefined;
  const formattedUpdatedAt = formatSiteUpdatedAt(site.updatedAt);
  const detailsUrl = generateSiteDetailsURL(site.id);

  return (
    <Box
      component="article"
      aria-label={site.name}
      data-testid={`site-card-${site.id}`}
      sx={cardSx}
    >
      <SitePhotoCarousel
        site={site}
        onManagePhotos={onManagePhotos}
        sx={cardCarouselSx}
      />

      <Box sx={cardBodySx}>
        <Box sx={{ ...rowBetweenSx, alignItems: 'flex-start', minHeight: 32 }}>
          <Box sx={{ ...titleRowSx, alignItems: 'flex-start' }}>
            <PlaceOutlinedIcon sx={{ ...placeIconSx, mt: 0.375 }} />
            <Box sx={{ minWidth: 0, flex: 1 }}>
              <Tooltip title={primaryTitle} enterDelay={500}>
                <Link
                  component={RouterLink}
                  to={detailsUrl}
                  underline="hover"
                  color="inherit"
                  sx={titleLinkSx}
                >
                  <HighlightCharacter
                    variant="subtitle1"
                    component="h2"
                    aria-label={primaryTitle}
                    highlightVariant="background"
                    highlightIndexes={titleMatchIdx}
                    sx={{
                      fontWeight: 600,
                      fontFamily: tk.fontFamilies.mono,
                    }}
                  >
                    {primaryTitle}
                  </HighlightCharacter>
                </Link>
              </Tooltip>
              {(subtitle || metroTags.length > 0) && (
                <Box sx={{ ...actionRowSx, gap: 0.75, minWidth: 0 }}>
                  {subtitle && (
                    <Tooltip title={subtitle} enterDelay={500}>
                      <Box tabIndex={0} sx={{ minWidth: 0 }}>
                        <HighlightCharacter
                          variant="caption"
                          component="p"
                          highlightVariant="background"
                          highlightIndexes={subtitleMatchIdx}
                          sx={{
                            color: tk.fleetColors.textSecondary,
                            display: 'block',
                          }}
                        >
                          {subtitle}
                        </HighlightCharacter>
                      </Box>
                    </Tooltip>
                  )}
                  {metroTags.map((metro, idx) => (
                    <Box
                      key={metro}
                      component="span"
                      sx={{
                        display: 'inline-flex',
                        alignItems: 'center',
                        gap: 0.75,
                      }}
                    >
                      {(subtitle || idx > 0) && (
                        <Typography
                          component="span"
                          variant="caption"
                          color="text.disabled"
                          aria-hidden="true"
                        >
                          ·
                        </Typography>
                      )}
                      <SiteMetroTag metro={metro} />
                    </Box>
                  ))}
                </Box>
              )}
            </Box>
          </Box>
          {(onEdit || onDelete) && (
            <Box sx={{ ...actionRowSx, gap: 0.25, flexShrink: 0 }}>
              {onEdit && (
                <Tooltip {...tipProps} title="Edit site">
                  <IconButton
                    size="small"
                    aria-label={`Edit ${site.name}`}
                    onClick={() => onEdit(site)}
                    sx={iconButtonSx}
                  >
                    <EditOutlinedIcon sx={ctrlIconSx} />
                  </IconButton>
                </Tooltip>
              )}
              {onDelete && <SiteMoreMenu site={site} onDelete={onDelete} />}
            </Box>
          )}
        </Box>

        <SitePlatformRollup
          siteId={site.id}
          platformFilters={site.platformFilters}
          onAddFilters={onEdit ? () => onEdit(site) : undefined}
        />

        <Box sx={footerSx}>
          <Box sx={{ ...actionRowSx, gap: 0.75, minWidth: 0 }}>
            <SiteCampusMapsLink siteId={site.id} />
            {isPteSite(site) && <SiteLabstopLink siteId={site.id} />}
            {formattedUpdatedAt && (
              <Typography variant="caption" color="text.secondary" noWrap>
                {`Updated ${formattedUpdatedAt}`}
              </Typography>
            )}
          </Box>
          <Link
            component={RouterLink}
            to={detailsUrl}
            underline="hover"
            aria-label={`Open site: ${site.name}`}
            sx={openSiteLinkSx}
          >
            Open site
            <ArrowForwardIcon sx={{ fontSize: tk.fontSizes.caption }} />
          </Link>
        </Box>
      </Box>
    </Box>
  );
};
