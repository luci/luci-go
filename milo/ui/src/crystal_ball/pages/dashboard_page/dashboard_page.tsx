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

import { useParams } from 'react-router';

import { RequireLogin } from '@/crystal_ball/components';
import { DashboardIdGuard } from '@/crystal_ball/pages/dashboard_page/dashboard_id_guard';
import { DashboardView } from '@/crystal_ball/pages/dashboard_page/dashboard_view';
import { TrimmedDashboardIdRedirect } from '@/crystal_ball/pages/dashboard_page/trimmed_dashboard_id_redirect';

/**
 * Dashboard page that renders the dashboard identified by the
 * `:dashboardId` route param.
 */
export function DashboardPage() {
  const { dashboardId } = useParams();
  return <DashboardView dashboardId={dashboardId ?? ''} />;
}

/**
 * Component export for Dashboard Page.
 */
export function Component() {
  return (
    <RequireLogin>
      <TrimmedDashboardIdRedirect>
        <DashboardIdGuard>
          <DashboardPage />
        </DashboardIdGuard>
      </TrimmedDashboardIdRedirect>
    </RequireLogin>
  );
}
