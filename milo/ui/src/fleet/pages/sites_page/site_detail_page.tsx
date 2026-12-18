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

import ArrowBackIcon from '@mui/icons-material/ArrowBack';
import EditOutlinedIcon from '@mui/icons-material/EditOutlined';
import {
  Alert,
  Box,
  Button,
  IconButton,
  Tooltip,
  Typography,
} from '@mui/material';
import { Link as RouterLink, useNavigate, useParams } from 'react-router';

import CentralizedProgress from '@/clusters/components/centralized_progress/centralized_progress';
import { RecoverableErrorBoundary } from '@/common/components/error_handling';
import { useFeatureFlag } from '@/common/feature_flags';
import AlertWithFeedback from '@/fleet/components/feedback/alert_with_feedback';
import { LoggedInBoundary } from '@/fleet/components/logged_in_boundary';
import { PIXEL_PLATFORM, SITES_PATH } from '@/fleet/constants/paths';
import { enablePhysicalSites } from '@/fleet/features';
import { FleetHelmet } from '@/fleet/layouts/fleet_helmet';
import { PageNotFoundPage } from '@/fleet/pages/not_found_page';
import { actionRowSx, iconButtonSx, pageHeaderSx } from '@/fleet/theme/recipes';
import * as tk from '@/fleet/theme/tokens';
import { getErrorMessage } from '@/fleet/utils/errors';
import { TrackLeafRoutePageView } from '@/generic_libs/components/google_analytics';

import { SiteDeviceBreakdownSection } from './site_device_breakdown_section';
import {
  findPhysicalSiteById,
  formatSiteUpdatedAt,
  getSiteDisplayTitle,
  isPdeioSite,
  isPteSite,
} from './site_helpers';
import {
  SiteCampusMapsLink,
  SiteLabstopLink,
  SiteMetroTag,
} from './site_links';
import { SitePlatformSummary } from './site_platform_summary';
import { SiteCrudDialogs, SiteMoreMenu } from './site_shared';
import * as st from './site_styles';
import { usePhysicalSites, useSitePlatformMetrics } from './use_physical_sites';
import { useSiteCrudDialogs } from './use_site_crud_dialogs';
import { useSiteBreakdownUrlState } from './use_site_device_breakdown';

export const SiteDetailPage = () => {
  const { siteId = '' } = useParams();
  const navigate = useNavigate();
  const api = usePhysicalSites();
  const site = findPhysicalSiteById(api.sites, siteId);
  const backToSitesUrl =
    site && isPteSite(site) && !isPdeioSite(site)
      ? `${SITES_PATH}?platform=${PIXEL_PLATFORM}`
      : SITES_PATH;
  const crud = useSiteCrudDialogs(api, {
    onDeleted: () => navigate(backToSitesUrl, { replace: true }),
  });
  const rollup = useSitePlatformMetrics(site?.platformFilters, site?.id);
  const displayTitle = site ? getSiteDisplayTitle(site) : null;
  const updated = formatSiteUpdatedAt(site?.updatedAt);
  const breakdownNav = useSiteBreakdownUrlState(site?.platformFilters);

  return (
    <Box
      component="main"
      sx={{
        backgroundColor: tk.fleetColors.canvas,
        minHeight: '100%',
        pb: 3,
      }}
    >
      <Box
        sx={{
          ...pageHeaderSx,
          py: 1.5,
          borderBottom: tk.borders.default,
        }}
      >
        <Box sx={st.headerRowSx}>
          <Box sx={{ ...actionRowSx, gap: 1, minWidth: 0 }}>
            <Tooltip title="Back to physical sites">
              <IconButton
                component={RouterLink}
                to={backToSitesUrl}
                aria-label="Back to physical sites"
                sx={iconButtonSx}
              >
                <ArrowBackIcon fontSize="small" />
              </IconButton>
            </Tooltip>
            <Typography
              variant="h5"
              component="h1"
              noWrap
              sx={
                site
                  ? { fontFamily: tk.fontFamilies.mono, fontWeight: 600 }
                  : undefined
              }
            >
              {displayTitle
                ? displayTitle.primaryTitle
                : siteId || 'Site details'}
            </Typography>
            {displayTitle?.subtitle && (
              <Typography variant="body2" color="text.secondary" noWrap>
                {displayTitle.subtitle}
              </Typography>
            )}
            {displayTitle?.metroTags.map((metro) => (
              <SiteMetroTag key={metro} metro={metro} />
            ))}
            {site && <SiteCampusMapsLink siteId={site.id} />}
            {site && isPteSite(site) && <SiteLabstopLink siteId={site.id} />}
            {updated && (
              <Typography variant="caption" color="text.secondary">
                {`Updated ${updated}`}
              </Typography>
            )}
            {site &&
              rollup.rows.length > 1 &&
              rollup.totalDevices !== null &&
              !rollup.isAnyLoading && (
                <Typography
                  variant="caption"
                  color="text.secondary"
                  data-testid="site-total-devices"
                  sx={st.tnumSx}
                >
                  {`· ${rollup.totalDevices.toLocaleString()} total devices`}
                </Typography>
              )}
          </Box>
          {site && (
            <Box sx={{ ...actionRowSx, gap: 0.75, flexShrink: 0 }}>
              <Button
                variant="toolbar"
                color="inherit"
                startIcon={<EditOutlinedIcon sx={st.ctrlIconSx} />}
                aria-label={`Edit ${site.name}`}
                onClick={() => crud.openForm(site)}
              >
                Edit site
              </Button>
              <SiteMoreMenu site={site} onDelete={crud.openDeleteDialog} />
            </Box>
          )}
        </Box>
      </Box>

      <Box sx={st.detailBodySx}>
        {api.isError ? (
          <Alert severity="error">
            {getErrorMessage(api.error, 'load physical site')}
          </Alert>
        ) : api.isLoading ? (
          <Box sx={{ display: 'flex', justifyContent: 'center', py: 6 }}>
            <CentralizedProgress />
          </Box>
        ) : !site ? (
          <AlertWithFeedback
            title={`Physical site "${siteId}" was not found.`}
            bugErrorMessage={`Physical site not found: ${siteId}`}
          />
        ) : (
          <>
            <SitePlatformSummary
              site={site}
              rollup={rollup}
              onManagePhotos={crud.openPhotosDialog}
              onAddFilters={() => crud.openForm(site)}
              activePlatform={breakdownNav.activePlatform}
              onSelectPlatform={breakdownNav.selectPlatform}
            />
            <SiteDeviceBreakdownSection
              rollup={rollup}
              activePlatform={breakdownNav.activePlatform}
              activeDimension={breakdownNav.activeDimension}
              onSelectDimension={breakdownNav.selectDimension}
            />
          </>
        )}
      </Box>
      <SiteCrudDialogs sites={api.sites} crud={crud} />
    </Box>
  );
};

export function Component() {
  const showPhysicalSites = useFeatureFlag(enablePhysicalSites);
  const { siteId } = useParams();
  if (!showPhysicalSites) return <PageNotFoundPage />;
  return (
    <TrackLeafRoutePageView contentGroup="fleet-console-site-detail">
      <FleetHelmet pageTitle={siteId ? `${siteId} · Sites` : 'Site details'} />
      <RecoverableErrorBoundary key="fleet-site-detail-page">
        <LoggedInBoundary>
          <SiteDetailPage />
        </LoggedInBoundary>
      </RecoverableErrorBoundary>
    </TrackLeafRoutePageView>
  );
}
