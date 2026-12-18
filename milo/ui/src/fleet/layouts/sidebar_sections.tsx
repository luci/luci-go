// Copyright 2025 The LUCI Authors.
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

import ArticleIcon from '@mui/icons-material/Article';
import ConstructionIcon from '@mui/icons-material/Construction';
import DashboardIcon from '@mui/icons-material/Dashboard';
import DevicesIcon from '@mui/icons-material/Devices';
import DevicesOtherIcon from '@mui/icons-material/DevicesOther';
import HomeIcon from '@mui/icons-material/Home';
import LanIcon from '@mui/icons-material/Lan';
import LocationOnIcon from '@mui/icons-material/LocationOn';
import MonitorHeartIcon from '@mui/icons-material/MonitorHeart';
import TaskIcon from '@mui/icons-material/Task';
import TopicIcon from '@mui/icons-material/Topic';
import WarningIcon from '@mui/icons-material/Warning';
import React from 'react';

import { getFeatureFlagValue } from '@/common/feature_flags';
import { enableAndroidHealth, enablePhysicalSites } from '@/fleet/features';
import { Platform } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import {
  DEFAULT_PLATFORM,
  PIXEL_PLATFORM,
  SITES_PATH,
  generateAdminTasksURL,
  generateDeviceListURL,
  generateHealthURL,
  generateRepairsURL,
  isAdminTasksSupportedPlatform,
  isRepairsSupportedPlatform,
  isValidPlatform,
  platformToURL,
} from '../constants/paths';

export interface SidebarPage {
  readonly label: string;
  readonly url: string;
  readonly icon: React.ReactNode;
  readonly external?: boolean;
  readonly disabled?: boolean;
  readonly tooltip?: string;
  readonly badgeCount?: number;
  readonly badgeAriaLabel?: string;
}

export interface SidebarSection {
  readonly title: string;
  readonly pages: SidebarPage[];
}

export interface SidebarSectionFlags {
  readonly isAndroidHealthEnabled?: boolean;
}

export function generateSidebarSections(
  platform?: Platform,
  pendingAdminTasksCount?: number,
  flags?: SidebarSectionFlags,
  routePlatform?: Platform | null,
): SidebarSection[] {
  return [
    generateOverviewSection(routePlatform ?? undefined),
    generateLabHealthSection(platform, pendingAdminTasksCount, flags),
    generateResourceRequestsSection(),
    generateOtherToolsSection(),
  ];
}

function generateOverviewSection(platform?: Platform): SidebarSection {
  const showPhysicalSites = getFeatureFlagValue(enablePhysicalSites);
  const sitesUrl =
    platform === Platform.PIXEL
      ? `${SITES_PATH}?platform=${PIXEL_PLATFORM}`
      : SITES_PATH;
  return {
    title: 'Overview',
    pages: [
      {
        label: 'Home',
        url: '/ui/fleet/',
        icon: <HomeIcon />,
      },
      ...(showPhysicalSites
        ? [
            {
              label: 'Sites',
              url: sitesUrl,
              icon: <LocationOnIcon />,
            },
          ]
        : []),
      {
        label: 'Metrics',
        url: '/ui/fleet/labs/metrics',
        icon: <DashboardIcon />,
      },
    ],
  };
}

function generateLabHealthSection(
  platform?: Platform,
  pendingAdminTasksCount?: number,
  flags?: SidebarSectionFlags,
): SidebarSection {
  const resolvedPlatform = isValidPlatform(platform)
    ? platform
    : DEFAULT_PLATFORM;
  const resolvedPlatformUrl = platformToURL(resolvedPlatform);
  const isRepairsEnabled = isRepairsSupportedPlatform(resolvedPlatform);
  const isAdminTasksEnabled = isAdminTasksSupportedPlatform(resolvedPlatform);
  const isAndroidHealthEnabled =
    flags?.isAndroidHealthEnabled ?? getFeatureFlagValue(enableAndroidHealth);
  const isHealthEnabled =
    resolvedPlatform === Platform.CHROMEOS ||
    ((resolvedPlatform === Platform.ANDROID ||
      resolvedPlatform === Platform.PIXEL) &&
      isAndroidHealthEnabled);
  return {
    title: 'Lab Health',
    pages: [
      {
        label: 'Devices',
        url: generateDeviceListURL(resolvedPlatformUrl),
        icon: <DevicesIcon />,
      },
      {
        label: 'Repairs',
        url: generateRepairsURL(resolvedPlatformUrl),
        icon: <ConstructionIcon />,
        disabled: !isRepairsEnabled,
        tooltip: !isRepairsEnabled
          ? `Repairs for ${getPlatformName(resolvedPlatform)} are not available yet`
          : undefined,
      },
      ...(isAdminTasksEnabled
        ? [
            {
              label: 'Admin tasks',
              url: generateAdminTasksURL(resolvedPlatformUrl),
              icon: <TaskIcon />,
              badgeCount: pendingAdminTasksCount,
              badgeAriaLabel: `${pendingAdminTasksCount ?? 0} pending admin tasks`,
            },
          ]
        : []),
      ...(isHealthEnabled
        ? [
            {
              label: 'Health',
              url: generateHealthURL(resolvedPlatformUrl),
              icon: <MonitorHeartIcon />,
            },
          ]
        : []),
    ],
  };
}

function getPlatformName(platform?: Platform): string {
  switch (platform) {
    case Platform.CHROMEOS:
      return 'ChromeOS';
    case Platform.ANDROID:
      return 'Android';
    case Platform.CHROMIUM:
      return 'Chrome Browser';
    case Platform.PIXEL:
      return 'Pixel';
    default:
      return 'this platform';
  }
}

function generateResourceRequestsSection(): SidebarSection {
  return {
    title: 'Resource Requests',
    pages: [
      {
        label: 'Product Catalog',
        url: '/ui/fleet/labs/catalog',
        icon: <ArticleIcon />,
      },
      {
        label: 'Requester Insights',
        url: '/ui/fleet/labs/requests',
        icon: <DevicesOtherIcon />,
      },
      {
        label: 'Planner Insights',
        url: '/ui/fleet/labs/planners',
        icon: <DashboardIcon />,
      },
    ],
  };
}

function generateOtherToolsSection(): SidebarSection {
  return {
    title: 'Other Tools',
    pages: [
      {
        label: 'Incidents (IRM)',
        url: 'http://goto.google.com/fleetops-irm',
        icon: <WarningIcon />,
        external: true,
      },
      {
        label: 'Fleet Team',
        url: 'http://goto.google.com/fleet',
        icon: <TopicIcon />,
        external: true,
      },
      {
        label: 'Nlyte Fleet Space Inventory',
        url: 'https://data.corp.google.com/sites/fo_quick_links/nlyte_fleet_space_inventory/',
        icon: <LanIcon />,
        external: true,
      },
    ],
  };
}
