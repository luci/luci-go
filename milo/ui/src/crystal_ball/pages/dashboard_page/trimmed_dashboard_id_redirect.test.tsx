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
import { MemoryRouter, Route, Routes, useLocation } from 'react-router';

import { TrimmedDashboardIdRedirect } from '@/crystal_ball/pages/dashboard_page/trimmed_dashboard_id_redirect';
import { CRYSTAL_BALL_ROUTES } from '@/crystal_ball/routes';

function CurrentLocation() {
  const location = useLocation();
  return (
    <div data-testid="location">
      {location.pathname + location.search + location.hash}
    </div>
  );
}

function renderAt(path: string) {
  render(
    <MemoryRouter initialEntries={[path]}>
      <Routes>
        <Route
          path={CRYSTAL_BALL_ROUTES.DASHBOARD_PATTERN}
          element={
            <>
              <CurrentLocation />
              <TrimmedDashboardIdRedirect>
                <div>dashboard content</div>
              </TrimmedDashboardIdRedirect>
            </>
          }
        />
      </Routes>
    </MemoryRouter>,
  );
}

describe('<TrimmedDashboardIdRedirect />', () => {
  it('renders children when the dashboard ID has no surrounding whitespace', () => {
    renderAt(`${CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL('a9fb7282b7934123')}?f=1`);

    expect(screen.getByText('dashboard content')).toBeInTheDocument();
    expect(screen.getByTestId('location')).toHaveTextContent(
      '/ui/crystal-ball/dashboards/a9fb7282b7934123?f=1',
    );
  });

  it('redirects to the trimmed dashboard ID and keeps the search and hash', () => {
    renderAt(
      `${CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL('a9fb7282b7934123%20')}?f=1#w`,
    );

    expect(screen.getByText('dashboard content')).toBeInTheDocument();
    expect(screen.getByTestId('location').textContent).toBe(
      '/ui/crystal-ball/dashboards/a9fb7282b7934123?f=1#w',
    );
  });

  it('redirects when the dashboard ID has leading whitespace', () => {
    renderAt(CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL('%20%0Aabc-123'));

    expect(screen.getByTestId('location').textContent).toBe(
      '/ui/crystal-ball/dashboards/abc-123',
    );
  });

  it('does not redirect when the dashboard ID is only whitespace', () => {
    renderAt(CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL('%20'));

    expect(screen.getByText('dashboard content')).toBeInTheDocument();
    expect(screen.getByTestId('location').textContent).toBe(
      '/ui/crystal-ball/dashboards/%20',
    );
  });

  it('keeps reserved characters in the dashboard ID encoded when redirecting', () => {
    renderAt(CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL('foo%2Fbar%3F%25%20'));

    expect(screen.getByText('dashboard content')).toBeInTheDocument();
    expect(screen.getByTestId('location').textContent).toBe(
      '/ui/crystal-ball/dashboards/foo%2Fbar%3F%25',
    );
  });
});
