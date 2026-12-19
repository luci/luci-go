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

import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ReactNode } from 'react';
import { MemoryRouter } from 'react-router';

import { COMMON_MESSAGES } from '@/crystal_ball/constants';
import { CRYSTAL_BALL_ROUTES } from '@/crystal_ball/routes';

import { TopBar } from './top_bar';
import { useTopBarConfig } from './top_bar_context';
import { TopBarProvider } from './top_bar_provider';

jest.mock('@/common/components/auth_state_provider', () => ({
  useAuthState: jest
    .fn()
    .mockReturnValue({ identity: 'user:test@example.com' }),
}));

// Helper component to set context values
function ConfigSetter({
  title = null,
  actions = null,
  menuItems = null,
}: {
  title?: ReactNode;
  actions?: ReactNode;
  menuItems?: ReactNode;
}) {
  useTopBarConfig(title, actions, menuItems);
  return null;
}

describe('TopBar', () => {
  const renderTopBar = (
    initialEntries: string[] = [CRYSTAL_BALL_ROUTES.LANDING],
    title?: ReactNode,
    actions?: ReactNode,
    menuItems?: ReactNode,
  ) => {
    return render(
      <TopBarProvider>
        <MemoryRouter initialEntries={initialEntries}>
          <TopBar />
          <ConfigSetter title={title} actions={actions} menuItems={menuItems} />
        </MemoryRouter>
      </TopBarProvider>,
    );
  };

  it('does not render app-level branding', () => {
    renderTopBar([CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL('123')]);
    expect(screen.queryByText(COMMON_MESSAGES.CRYSTAL_BALL)).toBeNull();
    expect(screen.queryByTitle('Home')).toBeNull();
  });

  it('renders page title when provided', () => {
    renderTopBar([CRYSTAL_BALL_ROUTES.LANDING], 'My Page Title');
    expect(screen.getByText('My Page Title')).toBeInTheDocument();
  });

  it('renders actions when provided', () => {
    const actionButton = <button>My Action</button>;
    renderTopBar([CRYSTAL_BALL_ROUTES.LANDING], undefined, actionButton);
    expect(screen.getByText('My Action')).toBeInTheDocument();
  });

  it('renders menu items when provided', () => {
    const customMenuItem = <li>Custom Menu Item</li>;
    renderTopBar(
      [CRYSTAL_BALL_ROUTES.LANDING],
      undefined,
      undefined,
      customMenuItem,
    );

    const menuButton = screen.getByLabelText('show more');
    fireEvent.click(menuButton);

    expect(screen.getByText('Custom Menu Item')).toBeInTheDocument();
  });

  it('closes the menu after an item is clicked', async () => {
    renderTopBar(
      [CRYSTAL_BALL_ROUTES.LANDING],
      undefined,
      undefined,
      <li>Custom Menu Item</li>,
    );

    fireEvent.click(screen.getByLabelText('show more'));
    fireEvent.click(screen.getByText('Custom Menu Item'));

    await waitFor(() => {
      expect(screen.queryByText('Custom Menu Item')).not.toBeInTheDocument();
    });
  });
});
