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

import { render, screen } from '@testing-library/react';
import { MemoryRouter, Route, Routes } from 'react-router';

import { DashboardIdGuard } from '@/crystal_ball/pages/dashboard_page/dashboard_id_guard';
import { TrimmedDashboardIdRedirect } from '@/crystal_ball/pages/dashboard_page/trimmed_dashboard_id_redirect';
import { CRYSTAL_BALL_ROUTES } from '@/crystal_ball/routes';

function renderAt(
  path: string,
  pattern: string = CRYSTAL_BALL_ROUTES.DASHBOARD_PATTERN,
) {
  render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route
          path={pattern}
          element={
            <DashboardIdGuard>
              <div>dashboard content</div>
            </DashboardIdGuard>
          }
        />
      </Routes>
    </MemoryRouter>,
  );
}

describe('<DashboardIdGuard />', () => {
  it('renders children for a well-formed dashboard ID', () => {
    renderAt(CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL('a9fb7282b7934123'));

    expect(screen.getByText('dashboard content')).toBeInTheDocument();
    expect(screen.queryByText('Invalid dashboard ID')).not.toBeInTheDocument();
  });

  it.each([
    ['an encoded query string', 'abcd%3Ffields=name'],
    ['an encoded fragment', 'abcd%23x'],
    ['an encoded path separator', 'abcd%2FdataSpecs%2Fx'],
    ['an uppercase letter', 'Abcd'],
  ])('rejects a dashboard ID with %s', (_, id) => {
    renderAt(CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL(id));

    expect(screen.getByText('Invalid dashboard ID')).toBeInTheDocument();
    expect(screen.queryByText('dashboard content')).not.toBeInTheDocument();
  });

  it('rejects a route without a dashboard ID', () => {
    renderAt('/no-id', '/no-id');

    expect(screen.getByText('Invalid dashboard ID')).toBeInTheDocument();
    expect(screen.queryByText('dashboard content')).not.toBeInTheDocument();
  });

  it('lets TrimmedDashboardIdRedirect fix whitespace before validating', () => {
    render(
      <MemoryRouter
        initialEntries={[CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL('abcd%20')]}
      >
        <Routes>
          <Route
            path={CRYSTAL_BALL_ROUTES.DASHBOARD_PATTERN}
            element={
              <TrimmedDashboardIdRedirect>
                <DashboardIdGuard>
                  <div>dashboard content</div>
                </DashboardIdGuard>
              </TrimmedDashboardIdRedirect>
            }
          />
        </Routes>
      </MemoryRouter>,
    );

    expect(screen.getByText('dashboard content')).toBeInTheDocument();
  });
});
