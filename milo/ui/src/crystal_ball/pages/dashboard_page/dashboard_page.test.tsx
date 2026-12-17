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
import { useParams } from 'react-router';

import { DashboardPage } from '@/crystal_ball/pages/dashboard_page/dashboard_page';

jest.mock('react-router', () => ({
  ...jest.requireActual('react-router'),
  useParams: jest.fn(),
}));

jest.mock('@/crystal_ball/pages/dashboard_page/dashboard_view', () => ({
  DashboardView: ({ dashboardId }: { dashboardId: string }) => (
    <div data-testid="dashboard-view">{`id=${dashboardId}`}</div>
  ),
}));

describe('<DashboardPage />', () => {
  it('passes the dashboardId route param to DashboardView', () => {
    jest.mocked(useParams).mockReturnValue({ dashboardId: 'abcd123' });
    render(<DashboardPage />);
    expect(screen.getByTestId('dashboard-view')).toHaveTextContent(
      'id=abcd123',
    );
  });

  it('passes an empty ID when the route param is missing', () => {
    jest.mocked(useParams).mockReturnValue({});
    render(<DashboardPage />);
    expect(screen.getByTestId('dashboard-view')).toHaveTextContent(/^id=$/);
  });
});
