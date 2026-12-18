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

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Link, MemoryRouter, Route, Routes, useLocation } from 'react-router';

import { ANONYMOUS_IDENTITY, AuthState } from '@/common/api/auth_state';
import { VersionControlProvider } from '@/common/components/version_control/version_control_provider';
import * as FeatureFlagsModule from '@/common/feature_flags';
import { FeatureFlagsProvider } from '@/common/feature_flags/provider';
import { SIDE_BAR_OPEN_CACHE_KEY } from '@/common/layouts/base_layout';
import { ShortcutProvider } from '@/fleet/components/shortcut_provider';
import { LAST_PLATFORM_LOCAL_STORAGE_KEY } from '@/fleet/constants/local_storage_keys';
import { SettingsProvider } from '@/fleet/context';
import { enableAndroidHealth, enablePhysicalSites } from '@/fleet/features';
import { FleetThemeProvider } from '@/fleet/theme/fleet_theme_provider';
import { SingletonStoreProvider } from '@/generic_libs/hooks/singleton';
import {
  TaskListResponse,
  TasksClientImpl,
} from '@/proto/go.chromium.org/luci/swarming/proto/api_v2/swarming.pb';
import { FakeAuthStateProvider } from '@/testing_tools/fakes/fake_auth_state_provider';
import { createMockAuthState } from '@/testing_tools/mocks/authstate_mock';

import { FleetLayoutContent } from './fleet_layout';

function LocationDisplay() {
  const location = useLocation();
  return <div data-testid="location">{location.pathname}</div>;
}

function renderLayout(
  initialEntry: string,
  authState: AuthState = { identity: ANONYMOUS_IDENTITY },
) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <SingletonStoreProvider>
        <VersionControlProvider>
          <FakeAuthStateProvider value={authState}>
            <FeatureFlagsProvider>
              <MemoryRouter initialEntries={[initialEntry]}>
                <FleetThemeProvider>
                  <SettingsProvider>
                    <ShortcutProvider>
                      <Routes>
                        <Route
                          path="/ui/fleet"
                          element={<FleetLayoutContent />}
                        >
                          <Route
                            index
                            element={
                              <>
                                <div>Home</div>
                                <Link to="/ui/fleet/p/android/devices">
                                  Go Android
                                </Link>
                                <LocationDisplay />
                              </>
                            }
                          />
                          <Route
                            path="sites"
                            element={
                              <>
                                <div>Sites</div>
                                <LocationDisplay />
                              </>
                            }
                          />
                          <Route
                            path="p/:platform/*"
                            element={
                              <>
                                <Link to="/ui/fleet/p/invalid/devices">
                                  Invalid route
                                </Link>
                                <LocationDisplay />
                              </>
                            }
                          />
                        </Route>
                      </Routes>
                    </ShortcutProvider>
                  </SettingsProvider>
                </FleetThemeProvider>
              </MemoryRouter>
            </FeatureFlagsProvider>
          </FakeAuthStateProvider>
        </VersionControlProvider>
      </SingletonStoreProvider>
    </QueryClientProvider>,
  );
}

describe('<FleetLayoutContent /> platform persistence', () => {
  beforeEach(() => {
    localStorage.clear();
    localStorage.setItem(SIDE_BAR_OPEN_CACHE_KEY, 'true');
    jest
      .spyOn(FeatureFlagsModule, 'getFeatureFlagValue')
      .mockImplementation((flag) => flag === enablePhysicalSites);
    jest
      .spyOn(FeatureFlagsModule, 'useFeatureFlag')
      .mockImplementation((flag) => flag === enablePhysicalSites);
  });

  afterEach(() => {
    jest.restoreAllMocks();
    localStorage.clear();
  });

  it('defaults Devices, Repairs, Admin tasks, Health, and shortcuts consistently to ChromeOS on cold start', async () => {
    const user = userEvent.setup();
    renderLayout('/ui/fleet/');

    expect(screen.getByRole('link', { name: 'Devices' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/chromeos/devices',
    );
    expect(screen.getByRole('link', { name: 'Repairs' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/chromeos/repairs',
    );
    expect(screen.getByRole('link', { name: 'Admin tasks' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/chromeos/admin-tasks',
    );
    expect(screen.getByRole('link', { name: 'Health' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/chromeos/health',
    );
    expect(
      screen.queryByRole('button', { name: 'Switch platform' }),
    ).not.toBeInTheDocument();

    await user.keyboard('gr');
    expect(screen.getByTestId('location')).toHaveTextContent(
      '/ui/fleet/p/chromeos/repairs',
    );
  });

  it('remembers Chrome Browser on Home, keeps Repairs and g r disabled with tooltip, and hides platform selector', async () => {
    const user = userEvent.setup();
    renderLayout('/ui/fleet/p/chromium/devices');

    expect(
      screen.getByRole('button', { name: 'Switch platform' }),
    ).toHaveTextContent('Chrome Browser');

    await user.click(screen.getByRole('link', { name: 'Home' }));
    expect(screen.getByTestId('location')).toHaveTextContent(/^\/ui\/fleet\/$/);

    // Top-bar platform selector stays hidden on Home.
    expect(
      screen.queryByRole('button', { name: 'Switch platform' }),
    ).not.toBeInTheDocument();

    expect(screen.getByRole('link', { name: 'Devices' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/chromium/devices',
    );
    const repairsLink = screen.getByRole('link', { name: 'Repairs' });
    expect(repairsLink).toHaveAttribute('aria-disabled', 'true');
    expect(
      screen.queryByRole('link', { name: 'Admin tasks' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('link', { name: 'Health' }),
    ).not.toBeInTheDocument();

    const tooltipTrigger = repairsLink.parentElement;
    if (!tooltipTrigger) {
      throw new Error('Expected Repairs tooltip trigger wrapper');
    }
    await user.hover(tooltipTrigger);
    expect(await screen.findByRole('tooltip')).toHaveTextContent(
      'Repairs for Chrome Browser are not available yet',
    );

    // g r stays unregistered for remembered Chrome Browser; g d navigates back to Chrome Browser Devices.
    await user.keyboard('gr');
    expect(screen.getByTestId('location')).toHaveTextContent(/^\/ui\/fleet\/$/);

    await user.keyboard('gd');
    expect(screen.getByTestId('location')).toHaveTextContent(
      '/ui/fleet/p/chromium/devices',
    );
  });

  it('remembers Android across Home, Sites, shortcuts, and a fresh mount (reload)', async () => {
    const user = userEvent.setup();
    const { unmount } = renderLayout('/ui/fleet/p/android/devices');

    await user.click(screen.getByRole('link', { name: 'Sites' }));
    expect(screen.getByTestId('location')).toHaveTextContent('/ui/fleet/sites');
    expect(screen.getByRole('link', { name: 'Devices' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/android/devices',
    );
    expect(screen.getByRole('link', { name: 'Repairs' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/android/repairs',
    );
    expect(
      screen.queryByRole('link', { name: 'Admin tasks' }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole('button', { name: 'Switch platform' }),
    ).not.toBeInTheDocument();

    unmount();
    renderLayout('/ui/fleet/');

    expect(screen.getByRole('link', { name: 'Devices' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/android/devices',
    );
    expect(screen.getByRole('link', { name: 'Repairs' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/android/repairs',
    );

    await user.keyboard('gr');
    expect(screen.getByTestId('location')).toHaveTextContent(
      '/ui/fleet/p/android/repairs',
    );
  });

  it('shows Android Health on Home when remembered platform is Android and enableAndroidHealth is on', async () => {
    const user = userEvent.setup();
    jest
      .spyOn(FeatureFlagsModule, 'useFeatureFlag')
      .mockImplementation(
        (flag) => flag === enableAndroidHealth || flag === enablePhysicalSites,
      );

    renderLayout('/ui/fleet/p/android/devices');
    await user.click(screen.getByRole('link', { name: 'Home' }));

    expect(screen.getByRole('link', { name: 'Health' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/android/health',
    );
    expect(
      screen.queryByRole('link', { name: 'Admin tasks' }),
    ).not.toBeInTheDocument();
  });

  it('gates signed-in pending admin tasks Swarming RPCs to ChromeOS on Home', async () => {
    const listTasksSpy = jest
      .spyOn(TasksClientImpl.prototype, 'ListTasks')
      .mockResolvedValue(
        TaskListResponse.fromPartial({
          items: [{ taskId: 'task-1' }, { taskId: 'task-2' }],
        }),
      );
    const signedInAuth: AuthState = {
      ...createMockAuthState(),
      email: 'googler@google.com',
    };

    localStorage.setItem(LAST_PLATFORM_LOCAL_STORAGE_KEY, 'android');
    const { unmount } = renderLayout('/ui/fleet/', signedInAuth);
    expect(
      screen.queryByRole('link', { name: /Admin tasks/i }),
    ).not.toBeInTheDocument();
    expect(listTasksSpy).not.toHaveBeenCalled();
    unmount();

    localStorage.setItem(LAST_PLATFORM_LOCAL_STORAGE_KEY, 'chromeos');
    renderLayout('/ui/fleet/', signedInAuth);
    await waitFor(() => {
      expect(listTasksSpy).toHaveBeenCalledTimes(1);
    });
    expect(
      await screen.findByLabelText('2 pending admin tasks'),
    ).toBeInTheDocument();
  });

  it('remembers the last platform in memory when localStorage throws', async () => {
    const user = userEvent.setup();
    jest.spyOn(Storage.prototype, 'getItem').mockImplementation((key) => {
      if (key === SIDE_BAR_OPEN_CACHE_KEY) {
        return 'true';
      }
      throw new Error('storage blocked');
    });
    jest.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('storage blocked');
    });

    renderLayout('/ui/fleet/p/pixel/devices');
    await user.click(screen.getByRole('link', { name: 'Home' }));

    expect(screen.getByRole('link', { name: 'Devices' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/pixel/devices',
    );
    expect(screen.getByRole('link', { name: 'Repairs' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/pixel/repairs',
    );
  });

  it('preserves the remembered platform when visiting an invalid platform route', async () => {
    const user = userEvent.setup();
    renderLayout('/ui/fleet/p/android/devices');

    await user.click(screen.getByRole('link', { name: 'Invalid route' }));
    expect(screen.getByTestId('location')).toHaveTextContent(
      '/ui/fleet/p/invalid/devices',
    );
    expect(localStorage.getItem(LAST_PLATFORM_LOCAL_STORAGE_KEY)).toBe(
      'android',
    );
    expect(
      screen.queryByRole('button', { name: 'Switch platform' }),
    ).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Devices' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/android/devices',
    );
    expect(screen.getByRole('link', { name: 'Repairs' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/android/repairs',
    );
  });

  it('updates remembered platform when switching platforms within the same mounted tab', async () => {
    const user = userEvent.setup();
    renderLayout('/ui/fleet/');

    expect(screen.getByRole('link', { name: 'Devices' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/chromeos/devices',
    );

    await user.click(screen.getByRole('link', { name: 'Go Android' }));
    expect(screen.getByTestId('location')).toHaveTextContent(
      /^\/ui\/fleet\/p\/android\/devices$/,
    );
    expect(localStorage.getItem(LAST_PLATFORM_LOCAL_STORAGE_KEY)).toBe(
      'android',
    );

    await user.click(screen.getByRole('link', { name: 'Home' }));
    expect(screen.getByTestId('location')).toHaveTextContent(/^\/ui\/fleet\/$/);
    expect(screen.getByRole('link', { name: 'Devices' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/android/devices',
    );
    expect(screen.getByRole('link', { name: 'Repairs' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/android/repairs',
    );
  });

  it('scopes Overview Sites to ?platform=pixel only on /p/pixel/ routes and resets on Home and Sites', async () => {
    const user = userEvent.setup();
    const { unmount } = renderLayout('/ui/fleet/p/pixel/devices');

    expect(screen.getByRole('link', { name: 'Sites' })).toHaveAttribute(
      'href',
      '/ui/fleet/sites?platform=pixel',
    );

    await user.click(screen.getByRole('link', { name: 'Sites' }));
    expect(screen.getByTestId('location')).toHaveTextContent('/ui/fleet/sites');
    expect(screen.getByRole('link', { name: 'Sites' })).toHaveAttribute(
      'href',
      '/ui/fleet/sites',
    );
    expect(screen.getByRole('link', { name: 'Devices' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/pixel/devices',
    );
    expect(screen.getByRole('link', { name: 'Repairs' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/pixel/repairs',
    );

    await user.click(screen.getByRole('link', { name: 'Home' }));
    expect(localStorage.getItem(LAST_PLATFORM_LOCAL_STORAGE_KEY)).toBe('pixel');
    expect(screen.getByRole('link', { name: 'Sites' })).toHaveAttribute(
      'href',
      '/ui/fleet/sites',
    );

    unmount();
    renderLayout('/ui/fleet/');
    expect(screen.getByRole('link', { name: 'Devices' })).toHaveAttribute(
      'href',
      '/ui/fleet/p/pixel/devices',
    );
    expect(screen.getByRole('link', { name: 'Sites' })).toHaveAttribute(
      'href',
      '/ui/fleet/sites',
    );
  });
});
