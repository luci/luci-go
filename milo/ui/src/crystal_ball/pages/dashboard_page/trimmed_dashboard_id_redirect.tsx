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

import { ReactNode } from 'react';
import { Navigate, useLocation, useParams } from 'react-router';

import { CRYSTAL_BALL_ROUTES } from '@/crystal_ball/routes';

/**
 * Props for {@link TrimmedDashboardIdRedirect}.
 */
export interface TrimmedDashboardIdRedirectProps {
  readonly children: ReactNode;
}

/**
 * Redirects a dashboard URL whose ID has surrounding whitespace to the URL with
 * the trimmed ID, and renders `children` otherwise (including when the ID is
 * only whitespace).
 *
 * Dashboard links pasted with a trailing space (`.../dashboards/<id>%20`) used
 * to send `dashboardStates/<id> ` to the API, which rejects it as an invalid ID,
 * so the page failed to load. Redirecting before the page renders also keeps
 * the untrimmed ID out of every other request and link built from the route.
 */
export function TrimmedDashboardIdRedirect({
  children,
}: TrimmedDashboardIdRedirectProps) {
  const { dashboardId } = useParams();
  const location = useLocation();
  const trimmedDashboardId = dashboardId?.trim();
  // A whitespace-only ID trims to '', which matches no route; render the page
  // instead so it shows the backend's invalid-ID error.
  if (trimmedDashboardId && trimmedDashboardId !== dashboardId) {
    return (
      <Navigate
        replace
        to={{
          hash: location.hash,
          // useParams() returns the decoded segment, so re-encode it to keep
          // characters like '/', '?', '#' and '%' inside the ID.
          pathname: CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL(
            encodeURIComponent(trimmedDashboardId),
          ),
          search: location.search,
        }}
      />
    );
  }
  return <>{children}</>;
}
