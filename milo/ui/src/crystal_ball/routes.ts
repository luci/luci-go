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

import { createElement } from 'react';
import type { RouteObject } from 'react-router';

import type { LayoutHandle } from '@/common/layouts/base_layout';
import { Layout } from '@/crystal_ball/components/layout/layout';
import { COMMON_MESSAGES } from '@/crystal_ball/constants';

export const CRYSTAL_BALL_BASE_PATH = '/ui/crystal-ball';

export const CRYSTAL_BALL_ROUTES = {
  LANDING: CRYSTAL_BALL_BASE_PATH,
  DASHBOARD_PATTERN: `${CRYSTAL_BALL_BASE_PATH}/dashboards/:dashboardId`,
  DASHBOARD_DETAIL: (dashboardId: string) =>
    `${CRYSTAL_BALL_BASE_PATH}/dashboards/${dashboardId}`,
  COLLECTION_PATTERN: `${CRYSTAL_BALL_BASE_PATH}/collections/:collectionId`,
  COLLECTION_DETAIL: (collectionId: string, tabDashboardId?: string) =>
    `${CRYSTAL_BALL_BASE_PATH}/collections/${encodeURIComponent(collectionId)}` +
    (tabDashboardId ? `?tab=${encodeURIComponent(tabDashboardId)}` : ''),
} as const;

export const crystalBallRoutes: RouteObject[] = [
  {
    element: createElement(Layout),
    handle: {
      appHomeLink: CRYSTAL_BALL_BASE_PATH,
      appName: COMMON_MESSAGES.CRYSTAL_BALL,
      hideAppMenu: true,
      hideFeatureFlags: true,
      hideGlobalFeedback: true,
      hideProject: true,
      hideSidebar: true,
    } satisfies LayoutHandle,
    children: [
      {
        path: '',
        lazy: () => import('@/crystal_ball/pages/landing_page'),
      },
      {
        path: 'dashboards/:dashboardId',
        lazy: () => import('@/crystal_ball/pages/dashboard_page'),
      },
      {
        path: 'collections/:collectionId',
        lazy: () => import('@/crystal_ball/pages/collection_page'),
      },
    ],
  },
];
