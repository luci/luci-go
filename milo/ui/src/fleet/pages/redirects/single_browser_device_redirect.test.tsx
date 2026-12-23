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
import userEvent from '@testing-library/user-event';
import { useNavigate, useNavigationType, useParams } from 'react-router';

import { DEVICE_DETAILS_PATH } from '@/fleet/constants/paths';
import {
  MOCK_BROWSER_DEVICE_1,
  MOCK_BROWSER_DEVICE_2,
  mockErrorListingBrowserDevices,
  mockListBrowserDevices,
} from '@/fleet/testing_tools/mocks/browser_devices_mock';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';
import { resetMockFetch } from '@/testing_tools/jest_utils';
import { mockFetchAuthState } from '@/testing_tools/mocks/authstate_mock';

import { SingleBrowserDeviceRedirect } from './single_browser_device_redirect';

const FakeDeviceDetails = () => {
  const { id } = useParams();
  const navigate = useNavigate();
  const navigationType = useNavigationType();
  return (
    <>
      <div>Fake Device details: {id}</div>
      <div data-testid="navigation-type">{navigationType}</div>
      <button type="button" onClick={() => navigate(-1)}>
        Back
      </button>
    </>
  );
};

describe('<SingleBrowserDeviceRedirect />', () => {
  beforeEach(() => {
    mockFetchAuthState();
  });

  afterEach(() => {
    resetMockFetch();
  });

  it('redirects to first device in search', async () => {
    mockListBrowserDevices(
      [MOCK_BROWSER_DEVICE_1, MOCK_BROWSER_DEVICE_2],
      'id = "test-device-1"',
    );

    // Create a fake device detail page to test route navigation.
    render(
      <FakeContextProvider
        mountedPath="/ui/fleet/redirects/singlebrowserdevice"
        routerOptions={{
          initialEntries: [
            '/ui/fleet/redirects/singlebrowserdevice?filter=id%20%3D%20%22test-device-1%22',
          ],
        }}
        siblingRoutes={[
          {
            path: DEVICE_DETAILS_PATH,
            element: <FakeDeviceDetails />,
          },
        ]}
      >
        <SingleBrowserDeviceRedirect />
      </FakeContextProvider>,
    );

    await screen.findByText('Fake Device details: test-device-1', undefined, {
      timeout: 10000,
    });

    expect(
      screen.getByText('Fake Device details: test-device-1'),
    ).toBeVisible();
  });

  it('warns when filter query is missing or empty', async () => {
    render(
      <FakeContextProvider
        mountedPath="/ui/fleet/redirects/singlebrowserdevice"
        routerOptions={{
          initialEntries: ['/ui/fleet/redirects/singlebrowserdevice'],
        }}
      >
        <SingleBrowserDeviceRedirect />
      </FakeContextProvider>,
    );

    await screen.findByTestId('single-browser-device-redirect');

    expect(screen.getByText(/Missing filter query/)).toBeVisible();
    expect(
      screen.getByText(
        /A filter parameter is required to redirect to a device/,
      ),
    ).toBeVisible();
  });

  it('warns when no devices match', async () => {
    mockListBrowserDevices([], 'id = "nonexistent"');

    render(
      <FakeContextProvider
        mountedPath="/ui/fleet/redirects/singlebrowserdevice"
        routerOptions={{
          initialEntries: [
            '/ui/fleet/redirects/singlebrowserdevice?filter=id%20%3D%20%22nonexistent%22',
          ],
        }}
      >
        <SingleBrowserDeviceRedirect />
      </FakeContextProvider>,
    );

    await screen.findByTestId('single-browser-device-redirect');

    expect(screen.getByText(/No devices matched the search/)).toBeVisible();
  });

  it('warns when error', async () => {
    mockErrorListingBrowserDevices();

    render(
      <FakeContextProvider
        mountedPath="/ui/fleet/redirects/singlebrowserdevice"
        routerOptions={{
          initialEntries: [
            '/ui/fleet/redirects/singlebrowserdevice?filter=id%20%3D%20%22test-device-1%22',
          ],
        }}
      >
        <SingleBrowserDeviceRedirect />
      </FakeContextProvider>,
    );

    await screen.findByTestId('single-browser-device-redirect');

    expect(screen.getByText(/Redirection failed/)).toBeVisible();
  });

  it('redirects when using legacy q parameter', async () => {
    mockListBrowserDevices([MOCK_BROWSER_DEVICE_1], 'id = "test-device-1"');

    render(
      <FakeContextProvider
        mountedPath="/ui/fleet/redirects/singlebrowserdevice"
        routerOptions={{
          initialEntries: [
            '/ui/fleet/redirects/singlebrowserdevice?q=test-device-1',
          ],
        }}
        siblingRoutes={[
          {
            path: DEVICE_DETAILS_PATH,
            element: <FakeDeviceDetails />,
          },
        ]}
      >
        <SingleBrowserDeviceRedirect />
      </FakeContextProvider>,
    );

    await screen.findByText('Fake Device details: test-device-1', undefined, {
      timeout: 10000,
    });
    expect(
      screen.getByText('Fake Device details: test-device-1'),
    ).toBeVisible();
  });

  it('replaces the history entry on redirect', async () => {
    const user = userEvent.setup();
    mockListBrowserDevices([MOCK_BROWSER_DEVICE_1], 'id = "test-device-1"');

    render(
      <FakeContextProvider
        mountedPath="/ui/fleet/redirects/singlebrowserdevice"
        routerOptions={{
          initialEntries: [
            '/previous',
            '/ui/fleet/redirects/singlebrowserdevice?filter=id%20%3D%20%22test-device-1%22',
          ],
          initialIndex: 1,
        }}
        siblingRoutes={[
          {
            path: '/previous',
            element: <>Previous Page</>,
          },
          {
            path: DEVICE_DETAILS_PATH,
            element: <FakeDeviceDetails />,
          },
        ]}
      >
        <SingleBrowserDeviceRedirect />
      </FakeContextProvider>,
    );

    await screen.findByText('Fake Device details: test-device-1', undefined, {
      timeout: 10000,
    });
    expect(screen.getByTestId('navigation-type')).toHaveTextContent('REPLACE');

    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(await screen.findByText('Previous Page')).toBeVisible();
  });
});
