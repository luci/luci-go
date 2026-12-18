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

import AddIcon from '@mui/icons-material/Add';
import CheckIcon from '@mui/icons-material/Check';
import ClearIcon from '@mui/icons-material/Clear';
import SearchIcon from '@mui/icons-material/Search';
import {
  Alert,
  Box,
  Button,
  Chip,
  CircularProgress,
  IconButton,
  InputAdornment,
  TextField,
  Typography,
} from '@mui/material';
import { useMemo, useState } from 'react';

import { RecoverableErrorBoundary } from '@/common/components/error_handling';
import { useFeatureFlag } from '@/common/feature_flags';
import { LoggedInBoundary } from '@/fleet/components/logged_in_boundary';
import { StatusPill } from '@/fleet/components/status_pill/status_pill';
import { enablePhysicalSites } from '@/fleet/features';
import { FleetHelmet } from '@/fleet/layouts/fleet_helmet';
import { PageNotFoundPage } from '@/fleet/pages/not_found_page';
import {
  actionRowSx,
  canvasBackdropSx,
  datePresetChipSx,
  iconButtonSx,
  pageHeaderSx,
  pillInputSx,
  surfaceCardSx,
} from '@/fleet/theme/recipes';
import { borders, fleetColors, iconSizes } from '@/fleet/theme/tokens';
import { getErrorMessage } from '@/fleet/utils/errors';
import { TrackLeafRoutePageView } from '@/generic_libs/components/google_analytics';
import { useSyncedSearchParams } from '@/generic_libs/hooks/synced_search_params';
import { Platform } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { SiteCard } from './site_card';
import * as sh from './site_helpers';
import {
  SiteHostingFilter,
  SitePlatformPresetFilter,
} from './site_hosting_controls';
import { SiteCrudDialogs } from './site_shared';
import { PLATFORM_LOGOS, usePhysicalSites } from './use_physical_sites';
import { useSiteCrudDialogs } from './use_site_crud_dialogs';

const headerWrapSx = {
  display: 'flex',
  flexDirection: 'column',
  gap: 1.5,
} as const;
const headerTopRowSx = {
  ...actionRowSx,
  justifyContent: 'space-between',
  flexWrap: 'wrap',
  gap: 1.5,
} as const;
const filterBarSx = {
  ...actionRowSx,
  justifyContent: 'space-between',
  flexWrap: 'wrap',
  gap: 1.25,
} as const;
const filterDividerSx = {
  width: '1px',
  height: 20,
  backgroundColor: fleetColors.border,
  mx: 0.25,
} as const;
const gridSx = {
  display: 'grid',
  gridTemplateColumns: {
    xs: '1fr',
    md: 'repeat(2, minmax(0, 1fr))',
    lg: 'repeat(3, minmax(0, 1fr))',
  },
  gap: 2.5,
} as const;
const emptyMatchSx = {
  ...surfaceCardSx,
  p: 4,
  textAlign: 'center',
  display: 'flex',
  flexDirection: 'column',
  alignItems: 'center',
  gap: 1.25,
} as const;
const searchIconSx = {
  fontSize: iconSizes.inline,
  color: fleetColors.textTertiary,
} as const;
const filterAriaProps = { 'aria-label': 'Filter physical sites' } as const;
const ctrlIconSx = { fontSize: iconSizes.control } as const;
const chipLogoSx = { width: 14, height: 14, ml: 0.75 } as const;
const chipLabelInnerSx = {
  display: 'inline-flex',
  alignItems: 'center',
  gap: 0.5,
} as const;
const chipCheckSx = { fontSize: 13 } as const;

export const SitesPage = () => {
  const api = usePhysicalSites();
  const { sites, isLoading, isError, error } = api;
  const crud = useSiteCrudDialogs(api);
  const [searchParams, setSearchParams] = useSyncedSearchParams();
  const [searchQuery, setSearchQuery] = useState('');
  const { selectedPlatforms, hostingFilter } = useMemo(
    () => sh.resolveSitesPageUrlFilters(searchParams),
    [searchParams],
  );
  const isPteOnly = sh.isPteOnlyPlatforms(selectedPlatforms);
  const patchUrl = (patch: Parameters<typeof sh.patchSitesUrlParams>[1]) =>
    setSearchParams((p) => sh.patchSitesUrlParams(p, patch));
  const hasFacet = Boolean(searchQuery.trim() || hostingFilter !== null);
  const filteredSites = useMemo(
    () =>
      sh.filterAndSortSites(
        sites,
        searchQuery,
        selectedPlatforms,
        hostingFilter,
      ),
    [hostingFilter, searchQuery, selectedPlatforms, sites],
  );

  const searchSlotProps = {
    input: {
      sx: { ...pillInputSx, minWidth: 260 },
      startAdornment: (
        <InputAdornment position="start">
          <SearchIcon sx={searchIconSx} />
        </InputAdornment>
      ),
      endAdornment: searchQuery ? (
        <InputAdornment position="end">
          <IconButton
            size="small"
            aria-label="Clear site filter"
            onClick={() => setSearchQuery('')}
            sx={iconButtonSx}
          >
            <ClearIcon sx={ctrlIconSx} />
          </IconButton>
        </InputAdornment>
      ) : undefined,
    },
  };
  const countTxt = `${filteredSites.length} ${filteredSites.length === 1 ? 'site' : 'sites'}`;

  return (
    <Box component="main" sx={{ ...canvasBackdropSx, minHeight: '100%' }}>
      <Box sx={{ ...pageHeaderSx, borderBottom: borders.default }}>
        <Box sx={headerWrapSx}>
          <Box sx={headerTopRowSx}>
            <Box sx={actionRowSx}>
              <Typography variant="h5" component="h1">
                Physical sites
              </Typography>
              {!isLoading && !isError && (
                <StatusPill tone="neutral" dot={false}>
                  {countTxt}
                </StatusPill>
              )}
            </Box>
            <Button
              variant="contained"
              startIcon={<AddIcon sx={ctrlIconSx} />}
              onClick={() => crud.openForm(null)}
            >
              Add site
            </Button>
          </Box>
          <Box sx={filterBarSx}>
            <Box sx={{ ...actionRowSx, flexWrap: 'wrap', gap: 1 }}>
              <Box
                role="group"
                aria-label="Filter sites by platform"
                sx={{ ...actionRowSx, flexWrap: 'wrap', gap: 0.75 }}
              >
                <SitePlatformPresetFilter
                  value={selectedPlatforms}
                  onChange={(platforms) => patchUrl({ platforms })}
                />
                {sh.SUPPORTED_SITE_PLATFORMS.map((cfg) => {
                  const selected = selectedPlatforms.includes(cfg.platform);
                  const logo = PLATFORM_LOGOS[cfg.platform];
                  return (
                    <Chip
                      key={cfg.platform}
                      variant="outlined"
                      size="small"
                      icon={
                        logo ? (
                          <Box
                            component="img"
                            src={logo}
                            alt=""
                            sx={chipLogoSx}
                          />
                        ) : undefined
                      }
                      label={
                        <Box component="span" sx={chipLabelInnerSx}>
                          {cfg.label}
                          {selected && (
                            <CheckIcon aria-hidden="true" sx={chipCheckSx} />
                          )}
                        </Box>
                      }
                      aria-pressed={selected}
                      onClick={() => patchUrl({ togglePlatform: cfg.platform })}
                      sx={{ ...datePresetChipSx, px: 1 }}
                    />
                  );
                })}
              </Box>
              {!isPteOnly && (
                <>
                  <Box aria-hidden="true" sx={filterDividerSx} />
                  <SiteHostingFilter
                    value={hostingFilter}
                    onChange={(hosting) => patchUrl({ hosting })}
                  />
                </>
              )}
            </Box>
            <TextField
              size="small"
              placeholder="Filter by site name or code..."
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
              inputProps={filterAriaProps}
              slotProps={searchSlotProps}
            />
          </Box>
        </Box>
      </Box>

      <Box sx={{ p: 3, display: 'flex', flexDirection: 'column', gap: 2.5 }}>
        {isError ? (
          <Alert severity="error">
            {getErrorMessage(error, 'load physical sites')}
          </Alert>
        ) : isLoading ? (
          <Box sx={{ display: 'flex', justifyContent: 'center', py: 6 }}>
            <CircularProgress size={28} aria-label="Loading physical sites" />
          </Box>
        ) : sites.length === 0 ? (
          <Box sx={emptyMatchSx}>
            <Typography variant="subtitle1" fontWeight={600}>
              No physical sites registered yet.
            </Typography>
            <Typography variant="body2" color="text.secondary">
              Add a lab or datacenter to track device counts and health across
              platforms.
            </Typography>
          </Box>
        ) : filteredSites.length === 0 ? (
          <Box sx={emptyMatchSx}>
            <Typography variant="body1" color="text.secondary">
              {searchQuery.trim()
                ? `No sites match "${searchQuery.trim()}".`
                : hostingFilter !== null
                  ? 'No sites match the selected filters.'
                  : isPteOnly
                    ? 'No Pixel sites registered yet.'
                    : sh.isDefaultSitePlatforms(selectedPlatforms)
                      ? 'No PDEIO sites registered yet.'
                      : 'No sites match the selected platform filter.'}
            </Typography>
            <Button
              variant="toolbar"
              color="inherit"
              onClick={() => {
                if (!hasFacet) {
                  patchUrl({ platforms: sh.ALL_SITE_PLATFORMS });
                  return;
                }
                setSearchQuery('');
                patchUrl({ hosting: null });
              }}
            >
              {hasFacet ? 'Clear filter' : 'Show all sites'}
            </Button>
          </Box>
        ) : (
          <Box sx={gridSx}>
            {filteredSites.map((site) => (
              <SiteCard
                key={site.id}
                site={site}
                searchQuery={searchQuery}
                onEdit={crud.openForm}
                onManagePhotos={crud.openPhotosDialog}
                onDelete={crud.openDeleteDialog}
              />
            ))}
          </Box>
        )}
      </Box>

      <SiteCrudDialogs
        sites={sites}
        crud={crud}
        defaultFocusPlatform={isPteOnly ? Platform.PIXEL : undefined}
      />
    </Box>
  );
};

export function Component() {
  const showPhysicalSites = useFeatureFlag(enablePhysicalSites);
  if (!showPhysicalSites) return <PageNotFoundPage />;
  return (
    <TrackLeafRoutePageView contentGroup="fleet-console-sites">
      <FleetHelmet pageTitle="Sites" />
      <RecoverableErrorBoundary key="fleet-sites-page">
        <LoggedInBoundary>
          <SitesPage />
        </LoggedInBoundary>
      </RecoverableErrorBoundary>
    </TrackLeafRoutePageView>
  );
}
