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

import { Alert, Box } from '@mui/material';
import { ReactNode } from 'react';
import { useParams } from 'react-router';

import { isValidDashboardStateId } from '@/crystal_ball/utils';

/**
 * Props for {@link DashboardIdGuard}.
 */
export interface DashboardIdGuardProps {
  readonly children: ReactNode;
}

/**
 * Renders `children` only if the `:dashboardId` route parameter is a
 * well-formed dashboard state ID, and an error otherwise.
 *
 * React Router percent-decodes route parameters, so a link such as
 * `.../dashboards/<id>%3Ffields=name` yields the ID `<id>?fields=name`.
 * Rejecting such IDs before the dashboard page mounts keeps them out of every
 * API request and link that the page and its widgets build from the route.
 */
export function DashboardIdGuard({ children }: DashboardIdGuardProps) {
  const { dashboardId } = useParams();
  if (dashboardId === undefined || !isValidDashboardStateId(dashboardId)) {
    return (
      <Box sx={{ p: 3 }}>
        <Alert severity="error">Invalid dashboard ID</Alert>
      </Box>
    );
  }
  return <>{children}</>;
}
