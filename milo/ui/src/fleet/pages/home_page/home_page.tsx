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

import ArticleOutlinedIcon from '@mui/icons-material/ArticleOutlined';
import ConstructionIcon from '@mui/icons-material/Construction';
import DevicesIcon from '@mui/icons-material/Devices';
import EmailOutlinedIcon from '@mui/icons-material/EmailOutlined';
import FeedbackIcon from '@mui/icons-material/Feedback';
import { Box, Button, Grid2, Typography } from '@mui/material';
import { useQuery } from '@tanstack/react-query';

import { useUserProfile } from '@/common/hooks/use_user_profile';
import { genFeedbackUrl } from '@/common/tools/utils';
import androidLogo from '@/fleet/assets/logos/android.png';
import browserLogo from '@/fleet/assets/logos/browser.png';
import chromeosLogo from '@/fleet/assets/logos/chromeos.png';
import pixelLogo from '@/fleet/assets/logos/pixel.png';
import { NotSignedInPage } from '@/fleet/components/logged_in_boundary';
import { FEEDBACK_BUGANIZER_BUG_ID } from '@/fleet/constants/feedback';
import { useFleetConsoleClient } from '@/fleet/hooks/prpc_clients';
import { FleetHelmet } from '@/fleet/layouts/fleet_helmet';
import { parseChromeosDeviceMetrics } from '@/fleet/utils/metrics';
import { TrackLeafRoutePageView } from '@/generic_libs/components/google_analytics';
import {
  CountAndroidDevicesRequest,
  CountBrowserDevicesRequest,
  CountDevicesRequest,
  ListRepairQueueRequest,
  Platform,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { workspaces } from '../../workspaces';

import { PlatformSummaryCard } from './platform_summary_card';

export const HomePage = () => {
  const client = useFleetConsoleClient();
  const { displayFirstName, isAnonymous } = useUserProfile();

  const chromeosQuery = useQuery({
    ...client.CountDevices.query(
      CountDevicesRequest.fromPartial({
        filter: '',
        platform: Platform.CHROMEOS,
      }),
    ),
    enabled: !isAnonymous,
  });

  const chromeosRepairQueueQuery = useQuery({
    ...client.ListRepairQueue.query(
      ListRepairQueueRequest.fromPartial({
        pageSize: 1,
      }),
    ),
    enabled: !isAnonymous,
  });

  const browserQuery = useQuery({
    ...client.CountBrowserDevices.query(
      CountBrowserDevicesRequest.fromPartial({
        filter: '',
      }),
    ),
    enabled: !isAnonymous,
  });

  const androidHealthQuery = useQuery({
    ...client.CountAndroidDevices.query(
      CountAndroidDevicesRequest.fromPartial({
        filter: workspaces.Android.baseFilter,
      }),
    ),
    enabled: !isAnonymous,
  });

  const pixelHealthQuery = useQuery({
    ...client.CountAndroidDevices.query(
      CountAndroidDevicesRequest.fromPartial({
        filter: workspaces.Pixel.baseFilter,
      }),
    ),
    enabled: !isAnonymous,
  });

  const chromeosTotal = chromeosQuery.data?.total ?? 0;
  const chromeosMetrics = parseChromeosDeviceMetrics(
    chromeosQuery.data?.deviceState,
    chromeosTotal,
  );
  const chromeosHealthy =
    chromeosTotal > 0
      ? Math.min(
          100,
          Math.max(0, (chromeosMetrics.healthy / chromeosTotal) * 100),
        )
      : undefined;
  const chromeosRepairQueueTotal =
    chromeosRepairQueueQuery.data?.totalSize ?? 0;
  const chromeosIsLoading = chromeosQuery.isPending;
  const chromeosIsError = chromeosQuery.isError;
  const chromeosRepairIsLoading = chromeosRepairQueueQuery.isPending;
  const chromeosRepairIsError = chromeosRepairQueueQuery.isError;

  const browserTotal = browserQuery.data?.total ?? 0;

  const androidTotal = androidHealthQuery.data?.totalDevices ?? 0;
  const androidInService =
    androidHealthQuery.data?.healthCategoryInService?.total ?? 0;
  const androidNeedManualRepair =
    androidHealthQuery.data?.healthCategoryNeedManualRepair?.total ?? 0;

  const androidHealthy =
    androidTotal > 0 && androidHealthQuery.data
      ? Math.min(100, Math.max(0, (androidInService / androidTotal) * 100))
      : undefined;

  const androidIsLoading = androidHealthQuery.isPending;
  const androidIsError = androidHealthQuery.isError;

  const pixelTotal = pixelHealthQuery.data?.totalDevices ?? 0;
  const pixelInService =
    pixelHealthQuery.data?.healthCategoryInService?.total ?? 0;
  const pixelNeedManualRepair =
    pixelHealthQuery.data?.healthCategoryNeedManualRepair?.total ?? 0;

  const pixelHealthy =
    pixelTotal > 0 && pixelHealthQuery.data
      ? Math.min(100, Math.max(0, (pixelInService / pixelTotal) * 100))
      : undefined;

  const pixelIsLoading = pixelHealthQuery.isPending;
  const pixelIsError = pixelHealthQuery.isError;

  return (
    <TrackLeafRoutePageView contentGroup="fleet-console-home">
      <FleetHelmet pageTitle="" />
      <Box
        sx={{
          p: 4,
          display: 'flex',
          flexDirection: 'column',
          minHeight: 'calc(100vh - 64px)',
        }}
      >
        <Box sx={{ maxWidth: 1300, mx: 'auto', width: '100%', mt: 8 }}>
          {/* Hero Section */}
          <Box sx={{ mb: 8, textAlign: 'center' }}>
            <Typography
              variant="h3"
              component="h1"
              gutterBottom
              sx={{ fontFamily: (t) => t.typography.h1.fontFamily }}
            >
              Welcome to Fleet Console (FCon)
              {displayFirstName ? `, ${displayFirstName}` : ''}!
            </Typography>
            <Typography
              variant="subtitle1"
              color="text.secondary"
              sx={{ mb: 4, maxWidth: 800, mx: 'auto' }}
            >
              The unified hardware management portal for ChromeOS, Browser, and
              Android testing devices.
            </Typography>
          </Box>

          {/* Fleet Summaries */}

          {isAnonymous ? (
            <NotSignedInPage />
          ) : (
            <Grid2 container spacing={4}>
              {/* ChromeOS Card */}
              <Grid2 size={{ xs: 12, md: 6, lg: 4 }}>
                <PlatformSummaryCard
                  title="ChromeOS"
                  logoSrc={chromeosLogo}
                  total={chromeosTotal}
                  healthyPercentage={chromeosHealthy}
                  isLoading={chromeosIsLoading}
                  isError={chromeosIsError}
                  linkTo="/ui/fleet/p/chromeos/devices"
                  linkText="View all devices"
                  linkIcon={<DevicesIcon />}
                  secondaryLinkTo="/ui/fleet/p/chromeos/repairs"
                  secondaryLinkText="View all repairs"
                  secondaryLinkIcon={<ConstructionIcon />}
                  secondTotalText="Need manual repair"
                  secondTotal={chromeosRepairQueueTotal}
                  isSecondaryLoading={chromeosRepairIsLoading}
                  isSecondaryError={chromeosRepairIsError}
                />
              </Grid2>
              {/* Browser Card */}
              <Grid2 size={{ xs: 12, md: 6, lg: 4 }}>
                <PlatformSummaryCard
                  title="Browser"
                  logoSrc={browserLogo}
                  total={browserTotal}
                  isLoading={browserQuery.isPending}
                  isError={browserQuery.isError}
                  linkTo="/ui/fleet/p/chromium/devices"
                  linkText="View all devices"
                  linkIcon={<DevicesIcon />}
                />
              </Grid2>
              {/* Android Card */}
              <Grid2 size={{ xs: 12, md: 6, lg: 4 }}>
                <PlatformSummaryCard
                  title="Android"
                  logoSrc={androidLogo}
                  total={androidTotal}
                  healthyPercentage={androidHealthy}
                  healthChipSuffix="In Service"
                  isLoading={androidIsLoading}
                  isError={androidIsError}
                  linkTo="/ui/fleet/p/android/devices"
                  linkText="View all devices"
                  linkIcon={<DevicesIcon />}
                  secondaryLinkTo="/ui/fleet/p/android/repairs"
                  secondaryLinkText="View all repairs"
                  secondaryLinkIcon={<ConstructionIcon />}
                  secondTotalText="Need manual repair"
                  secondTotal={androidNeedManualRepair}
                />
              </Grid2>
              {/* Pixel Card */}
              <Grid2 size={{ xs: 12, md: 6, lg: 4 }}>
                <PlatformSummaryCard
                  title="Pixel"
                  logoSrc={pixelLogo}
                  total={pixelTotal}
                  healthyPercentage={pixelHealthy}
                  healthChipSuffix="In Service"
                  isLoading={pixelIsLoading}
                  isError={pixelIsError}
                  linkTo="/ui/fleet/p/pixel/devices"
                  linkText="View all devices"
                  linkIcon={<DevicesIcon />}
                  secondaryLinkTo="/ui/fleet/p/pixel/repairs"
                  secondaryLinkText="View all repairs"
                  secondaryLinkIcon={<ConstructionIcon />}
                  secondTotalText="Need manual repair"
                  secondTotal={pixelNeedManualRepair}
                />
              </Grid2>
            </Grid2>
          )}

          {/* Useful Resources */}
          <Box sx={{ mt: 10, pt: 4, mb: 10 }}>
            <Box
              sx={{
                display: 'flex',
                flexDirection: 'row',
                flexWrap: 'wrap',
                gap: 2,
                alignItems: 'center',
                justifyContent: 'center',
              }}
            >
              <Button
                variant="toolbar"
                color="inherit"
                component="a"
                href="http://goto.google.com/fleet-console"
                target="_blank"
                rel="noreferrer"
                startIcon={<ArticleOutlinedIcon />}
              >
                Learn more
              </Button>
              <Button
                variant="toolbar"
                color="inherit"
                component="a"
                href={genFeedbackUrl({
                  bugComponent: FEEDBACK_BUGANIZER_BUG_ID,
                })}
                target="_blank"
                rel="noreferrer"
                startIcon={<FeedbackIcon />}
              >
                File feedback
              </Button>
              <Button
                variant="toolbar"
                color="inherit"
                component="a"
                href="http://g/fleet-console-users"
                target="_blank"
                rel="noreferrer"
                startIcon={<EmailOutlinedIcon />}
              >
                Subscribe to updates
              </Button>
            </Box>
          </Box>
        </Box>
      </Box>
    </TrackLeafRoutePageView>
  );
};

export default HomePage;
