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

/* eslint-disable react-refresh/only-export-components */
import { lazy, ReactElement } from 'react';
import { Navigate, RouteObject } from 'react-router';

import { useFeatureFlag } from '@/common/feature_flags';
import {
  enableAndroidHealth,
  enableChromeOsRepairHistory,
} from '@/fleet/features';
import { Platform } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { initiateSurvey } from '../utils/survey';

import { PlatformDependentPage } from './platform_dependent_page';
export type PageComponentMap = Partial<
  Record<Platform, React.ComponentType | ReactElement>
>;

const AndroidDevicesPage = lazy(
  () => import('@/fleet/pages/device_list_page/android'),
);

const AndroidRepairsPage = lazy(() => import('@/fleet/pages/android/repairs'));

const ChromeOsRepairsPage = lazy(
  () => import('@/fleet/pages/chromeos/repairs'),
);

const WorkforceActivityPage = lazy(
  () => import('@/fleet/pages/chromeos/repairs/workforce_activity_view'),
);

const ChromeOsRepairHistoryPage = lazy(
  () => import('@/fleet/pages/chromeos/repairs/repair_history_view'),
);

const AndroidWorkforceActivityPage = lazy(
  () =>
    import(
      '@/fleet/pages/android/repair_queue/android_workforce_activity_view'
    ),
);

const ChromeOsHealthPage = lazy(() => import('@/fleet/pages/chromeos/health'));

const AndroidHealthPage = lazy(() => import('@/fleet/pages/android/health'));

const AndroidDeviceDetailsPage = lazy(() =>
  import(
    '@/fleet/pages/device_details_page/android/android_device_details_page'
  ).then((module) => ({
    default: module.Component,
  })),
);

const RepairsRouteElement = () => {
  return (
    <PlatformDependentPage
      pageComponentMap={{
        [Platform.ANDROID]: <AndroidRepairsPage workspace="Android" />,
        [Platform.PIXEL]: <AndroidRepairsPage workspace="Pixel" />,
        [Platform.CHROMEOS]: ChromeOsRepairsPage,
      }}
    />
  );
};

const WorkforceRouteElement = () => {
  return (
    <PlatformDependentPage
      pageComponentMap={{
        [Platform.ANDROID]: (
          <AndroidWorkforceActivityPage workspace="Android" />
        ),
        [Platform.PIXEL]: <AndroidWorkforceActivityPage workspace="Pixel" />,
        [Platform.CHROMEOS]: WorkforceActivityPage,
      }}
    />
  );
};

const RepairHistoryRouteElement = () => {
  const isRepairHistoryEnabled = useFeatureFlag(enableChromeOsRepairHistory);
  if (!isRepairHistoryEnabled) {
    return <Navigate to=".." replace />;
  }
  return (
    <PlatformDependentPage
      pageComponentMap={{
        [Platform.CHROMEOS]: ChromeOsRepairHistoryPage,
      }}
    />
  );
};

const HealthRouteElement = () => {
  const isAndroidHealthEnabled = useFeatureFlag(enableAndroidHealth);
  return (
    <PlatformDependentPage
      pageComponentMap={{
        [Platform.CHROMEOS]: ChromeOsHealthPage,
        ...(isAndroidHealthEnabled
          ? {
              [Platform.ANDROID]: (
                <AndroidHealthPage key="Android" workspace="Android" />
              ),
              [Platform.PIXEL]: (
                <AndroidHealthPage key="Pixel" workspace="Pixel" />
              ),
            }
          : {}),
      }}
    />
  );
};

export const platformRoutes: RouteObject[] = [
  {
    path: '',
    element: (
      <PlatformDependentPage
        pageComponentMap={{
          [Platform.ANDROID]: <Navigate to={'repairs'} />,
          [Platform.PIXEL]: <Navigate to={'devices'} />,
          [Platform.CHROMEOS]: <Navigate to={'devices'} />,
          [Platform.CHROMIUM]: <Navigate to={'devices'} />,
        }}
      />
    ),
  },

  {
    path: 'repairs',
    children: [
      {
        index: true,
        element: <RepairsRouteElement />,
      },
      {
        path: 'workforce',
        element: <WorkforceRouteElement />,
      },
      {
        path: 'history',
        element: <RepairHistoryRouteElement />,
      },
    ],
  },

  {
    path: 'devices',
    loader: async () => {
      // Fire-and-forget. Don't block the page load.
      initiateSurvey(SETTINGS.fleetConsole.hats);
      return null;
    },

    children: [
      {
        index: true,
        element: (
          <PlatformDependentPage
            pageComponentMap={{
              [Platform.ANDROID]: <AndroidDevicesPage workspace="Android" />,
              [Platform.PIXEL]: <AndroidDevicesPage workspace="Pixel" />,
              [Platform.CHROMEOS]: lazy(
                () => import('@/fleet/pages/device_list_page/chromeos'),
              ),
              [Platform.CHROMIUM]: lazy(
                () => import('@/fleet/pages/device_list_page/browser'),
              ),
            }}
          />
        ),
      },
      {
        path: ':id',
        element: (
          <PlatformDependentPage
            pageComponentMap={{
              [Platform.CHROMEOS]: lazy(
                () => import('@/fleet/pages/device_details_page'),
              ),
              [Platform.ANDROID]: (
                <AndroidDeviceDetailsPage workspace="Android" />
              ),
              [Platform.PIXEL]: <AndroidDeviceDetailsPage workspace="Pixel" />,
              [Platform.CHROMIUM]: lazy(() =>
                import(
                  '@/fleet/pages/device_details_page/browser/browser_device_details_page'
                ).then((module) => ({
                  default: module.Component,
                })),
              ),
            }}
          />
        ),
      },
    ],
  },

  {
    path: 'admin-tasks',
    element: (
      <PlatformDependentPage
        pageComponentMap={{
          [Platform.CHROMEOS]: lazy(
            () => import('@/fleet/pages/admin_tasks_page'),
          ),
        }}
      />
    ),
  },

  {
    path: 'health',
    element: <HealthRouteElement />,
  },
];
