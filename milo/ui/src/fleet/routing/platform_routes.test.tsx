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
import { createMemoryRouter, RouterProvider } from 'react-router';

import { getFeatureFlagLocalStorageKey } from '@/common/feature_flags/context';
import { enableAndroidHealth } from '@/fleet/features';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { platformRoutes } from './platform_routes';

jest.mock('@/fleet/pages/chromeos/health', () => ({
  __esModule: true,
  default: () => (
    <div data-testid="chromeos-health-page">ChromeOS Health Page</div>
  ),
}));

jest.mock('@/fleet/pages/android/health', () => ({
  __esModule: true,
  default: ({ workspace }: { workspace: string }) => (
    <div data-testid={`android-health-page-${workspace.toLowerCase()}`}>
      {workspace} Health Page
    </div>
  ),
}));

jest.mock('@/fleet/pages/chromeos/repairs', () => ({
  __esModule: true,
  default: () => (
    <div data-testid="chromeos-repairs-page">ChromeOS Repairs Page</div>
  ),
}));

jest.mock('@/fleet/pages/chromeos/repairs/workforce_activity_view', () => ({
  __esModule: true,
  default: () => (
    <div data-testid="chromeos-workforce-page">ChromeOS Workforce Page</div>
  ),
}));

jest.mock(
  '@/fleet/pages/android/repair_queue/android_workforce_activity_view',
  () => ({
    __esModule: true,
    default: ({ workspace }: { workspace: string }) => (
      <div data-testid={`android-workforce-page-${workspace.toLowerCase()}`}>
        {workspace} Workforce Page
      </div>
    ),
  }),
);

describe('platformRoutes', () => {
  it('redirects /p/chromium to /devices', async () => {
    const router = createMemoryRouter(
      [
        {
          path: 'p/:platform',
          children: [
            platformRoutes[0],
            {
              path: 'devices',
              element: <div data-testid="devices-page">Devices Page</div>,
            },
          ],
        },
      ],
      {
        initialEntries: ['/p/chromium'],
      },
    );

    render(<RouterProvider router={router} />);

    expect(await screen.findByTestId('devices-page')).toBeInTheDocument();
  });

  it('redirects /p/chromeos to /devices', async () => {
    const router = createMemoryRouter(
      [
        {
          path: 'p/:platform',
          children: [
            platformRoutes[0],
            {
              path: 'devices',
              element: <div data-testid="devices-page">Devices Page</div>,
            },
          ],
        },
      ],
      {
        initialEntries: ['/p/chromeos'],
      },
    );

    render(<RouterProvider router={router} />);

    expect(await screen.findByTestId('devices-page')).toBeInTheDocument();
  });

  it('redirects /p/pixel to /devices', async () => {
    const router = createMemoryRouter(
      [
        {
          path: 'p/:platform',
          children: [
            platformRoutes[0],
            {
              path: 'devices',
              element: <div data-testid="devices-page">Devices Page</div>,
            },
          ],
        },
      ],
      {
        initialEntries: ['/p/pixel'],
      },
    );

    render(<RouterProvider router={router} />);

    expect(await screen.findByTestId('devices-page')).toBeInTheDocument();
  });

  it('redirects /p/android to /repairs', async () => {
    const router = createMemoryRouter(
      [
        {
          path: 'p/:platform',
          children: [
            platformRoutes[0],
            {
              path: 'repairs',
              element: <div data-testid="repairs-page">Repairs Page</div>,
            },
          ],
        },
      ],
      {
        initialEntries: ['/p/android'],
      },
    );

    render(<RouterProvider router={router} />);

    expect(await screen.findByTestId('repairs-page')).toBeInTheDocument();
  });

  describe('health route', () => {
    it('renders ChromeOS health page for ChromeOS platform', async () => {
      render(
        <FakeContextProvider
          siblingRoutes={[
            {
              path: 'p/:platform',
              children: platformRoutes,
            },
          ]}
          routerOptions={{
            initialEntries: ['/p/chromeos/health'],
          }}
        >
          <></>
        </FakeContextProvider>,
      );

      expect(
        await screen.findByTestId('chromeos-health-page'),
      ).toBeInTheDocument();
      expect(screen.queryByText('Page not found')).not.toBeInTheDocument();
    });

    it('renders Android and Pixel health pages when enabled', async () => {
      window.localStorage.setItem(
        getFeatureFlagLocalStorageKey(enableAndroidHealth),
        'on',
      );
      try {
        const { unmount } = render(
          <FakeContextProvider
            siblingRoutes={[
              {
                path: 'p/:platform',
                children: platformRoutes,
              },
            ]}
            routerOptions={{
              initialEntries: ['/p/android/health'],
            }}
          >
            <></>
          </FakeContextProvider>,
        );

        expect(
          await screen.findByTestId('android-health-page-android'),
        ).toBeInTheDocument();
        unmount();

        render(
          <FakeContextProvider
            siblingRoutes={[
              {
                path: 'p/:platform',
                children: platformRoutes,
              },
            ]}
            routerOptions={{
              initialEntries: ['/p/pixel/health'],
            }}
          >
            <></>
          </FakeContextProvider>,
        );

        expect(
          await screen.findByTestId('android-health-page-pixel'),
        ).toBeInTheDocument();
      } finally {
        window.localStorage.removeItem(
          getFeatureFlagLocalStorageKey(enableAndroidHealth),
        );
      }
    });

    it('renders PlatformNotAvailable for Android health when flag is disabled', async () => {
      window.localStorage.setItem(
        getFeatureFlagLocalStorageKey(enableAndroidHealth),
        'off',
      );
      try {
        render(
          <FakeContextProvider
            siblingRoutes={[
              {
                path: 'p/:platform',
                children: platformRoutes,
              },
            ]}
            routerOptions={{
              initialEntries: ['/p/android/health'],
            }}
          >
            <></>
          </FakeContextProvider>,
        );

        expect(
          await screen.findByText('Platform not available'),
        ).toBeInTheDocument();
        expect(
          screen.queryByTestId('android-health-page-android'),
        ).not.toBeInTheDocument();
      } finally {
        window.localStorage.removeItem(
          getFeatureFlagLocalStorageKey(enableAndroidHealth),
        );
      }
    });

    it('renders PlatformNotAvailable on unsupported platforms', async () => {
      render(
        <FakeContextProvider
          siblingRoutes={[
            {
              path: 'p/:platform',
              children: platformRoutes,
            },
          ]}
          routerOptions={{
            initialEntries: ['/p/chromium/health'],
          }}
        >
          <></>
        </FakeContextProvider>,
      );

      expect(
        await screen.findByText('Platform not available'),
      ).toBeInTheDocument();
      expect(
        screen.queryByTestId('chromeos-health-page'),
      ).not.toBeInTheDocument();
    });
  });

  describe('repairs and workforce routes', () => {
    beforeEach(() => {
      localStorage.clear();
      sessionStorage.clear();
    });

    it('renders ChromeOS repairs page', async () => {
      render(
        <FakeContextProvider
          siblingRoutes={[
            {
              path: 'p/:platform',
              children: platformRoutes,
            },
          ]}
          routerOptions={{
            initialEntries: ['/p/chromeos/repairs'],
          }}
        >
          <></>
        </FakeContextProvider>,
      );

      expect(
        await screen.findByTestId('chromeos-repairs-page'),
      ).toBeInTheDocument();
    });

    it('renders ChromeOS workforce page', async () => {
      render(
        <FakeContextProvider
          siblingRoutes={[
            {
              path: 'p/:platform',
              children: platformRoutes,
            },
          ]}
          routerOptions={{
            initialEntries: ['/p/chromeos/repairs/workforce'],
          }}
        >
          <></>
        </FakeContextProvider>,
      );

      expect(
        await screen.findByTestId('chromeos-workforce-page'),
      ).toBeInTheDocument();
    });

    const renderRoute = (path: string) =>
      render(
        <FakeContextProvider
          siblingRoutes={[{ path: 'p/:platform', children: platformRoutes }]}
          routerOptions={{ initialEntries: [path] }}
        >
          <></>
        </FakeContextProvider>,
      );

    it.each([
      ['/p/android/repairs/workforce', 'android-workforce-page-android'],
      ['/p/pixel/repairs/workforce', 'android-workforce-page-pixel'],
    ])('renders %s', async (path, testId) => {
      renderRoute(path);
      expect(await screen.findByTestId(testId)).toBeInTheDocument();
    });

    it('renders PlatformNotAvailable for Chromium workforce route', async () => {
      renderRoute('/p/chromium/repairs/workforce');
      expect(
        await screen.findByText('Platform not available'),
      ).toBeInTheDocument();
    });
  });
});
