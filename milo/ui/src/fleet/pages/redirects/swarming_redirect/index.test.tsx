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
import { useNavigate, useNavigationType } from 'react-router';

import {
  GetBrowserDeviceDimensionsResponse,
  GetDeviceDimensionsResponse,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';
import { mockFetchRaw, resetMockFetch } from '@/testing_tools/jest_utils';
import { mockFetchAuthState } from '@/testing_tools/mocks/authstate_mock';

import { SwarmingRedirect } from './index';

const FakeDeviceList = () => {
  const navigate = useNavigate();
  const navigationType = useNavigationType();
  return (
    <>
      <div>Fake Device List</div>
      <div data-testid="navigation-type">{navigationType}</div>
      <button type="button" onClick={() => navigate(-1)}>
        Back
      </button>
    </>
  );
};

describe('<SwarmingRedirect />', () => {
  beforeEach(() => {
    mockFetchAuthState();
    mockFetchRaw(
      (url) => url.includes('fleetconsole.FleetConsole/GetDeviceDimensions'),
      ")]}'\n" +
        JSON.stringify(
          GetDeviceDimensionsResponse.toJSON(
            GetDeviceDimensionsResponse.fromPartial({}),
          ),
        ),
      {
        headers: {
          'X-Prpc-Grpc-Code': '0',
          'Content-Type': 'application/json',
        },
      },
    );
    mockFetchRaw(
      (url) =>
        url.includes('fleetconsole.FleetConsole/GetBrowserDeviceDimensions'),
      ")]}'\n" +
        JSON.stringify(
          GetBrowserDeviceDimensionsResponse.toJSON(
            GetBrowserDeviceDimensionsResponse.fromPartial({}),
          ),
        ),
      {
        headers: {
          'X-Prpc-Grpc-Code': '0',
          'Content-Type': 'application/json',
        },
      },
    );
  });

  afterEach(() => {
    resetMockFetch();
  });

  it('replaces the history entry on redirect', async () => {
    const user = userEvent.setup();

    render(
      <FakeContextProvider
        mountedPath="/ui/fleet/redirects/swarming/*"
        routerOptions={{
          initialEntries: ['/previous', '/ui/fleet/redirects/swarming/botlist'],
          initialIndex: 1,
        }}
        siblingRoutes={[
          {
            path: '/previous',
            element: <>Previous Page</>,
          },
          {
            path: '/ui/fleet/labs/p/chromeos/devices',
            element: <FakeDeviceList />,
          },
        ]}
      >
        <SwarmingRedirect />
      </FakeContextProvider>,
    );

    await screen.findByText('Fake Device List', undefined, { timeout: 10000 });
    expect(screen.getByTestId('navigation-type')).toHaveTextContent('REPLACE');

    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(await screen.findByText('Previous Page')).toBeVisible();
  });
});
