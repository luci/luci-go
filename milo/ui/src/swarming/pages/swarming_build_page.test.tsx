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

import { TaskRequestResponse } from '@/proto/go.chromium.org/luci/swarming/proto/api_v2/swarming.pb';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';
import { mockFetchRaw, resetMockFetch } from '@/testing_tools/jest_utils';
import { mockFetchAuthState } from '@/testing_tools/mocks/authstate_mock';

import { SwarmingBuildPage } from './swarming_build_page';

const FakeBuildPage = () => {
  const { buildId } = useParams();
  const navigate = useNavigate();
  const navigationType = useNavigationType();
  return (
    <>
      <div>Fake Build: {buildId}</div>
      <div data-testid="navigation-type">{navigationType}</div>
      <button type="button" onClick={() => navigate(-1)}>
        Back
      </button>
    </>
  );
};

describe('<SwarmingBuildPage />', () => {
  beforeEach(() => {
    mockFetchAuthState();
  });

  afterEach(() => {
    resetMockFetch();
  });

  it('replaces the history entry when redirecting to the build page', async () => {
    const user = userEvent.setup();
    mockFetchRaw(
      (url) => url.includes('swarming.v2.Tasks/GetRequest'),
      ")]}'\n" +
        JSON.stringify(
          TaskRequestResponse.toJSON(
            TaskRequestResponse.fromPartial({
              tags: ['buildbucket_build_id:12345678'],
            }),
          ),
        ),
      {
        headers: {
          'X-Prpc-Grpc-Code': '0',
          'Content-Type': 'application/json',
        },
      },
    );

    render(
      <FakeContextProvider
        mountedPath="/ui/swarming/task/:taskId"
        routerOptions={{
          initialEntries: ['/previous', '/ui/swarming/task/task-123'],
          initialIndex: 1,
        }}
        siblingRoutes={[
          {
            path: '/previous',
            element: <>Previous Page</>,
          },
          {
            path: '/ui/b/:buildId',
            element: <FakeBuildPage />,
          },
        ]}
      >
        <SwarmingBuildPage />
      </FakeContextProvider>,
    );

    await screen.findByText('Fake Build: 12345678', undefined, {
      timeout: 10000,
    });
    expect(screen.getByTestId('navigation-type')).toHaveTextContent('REPLACE');

    await user.click(screen.getByRole('button', { name: 'Back' }));
    expect(await screen.findByText('Previous Page')).toBeVisible();
  });
});
