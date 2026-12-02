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

import { act, cleanup, render, screen, waitFor } from '@testing-library/react';

import {
  QueryTestMetadataResponse,
  ResultDBClientImpl,
} from '@/proto/go.chromium.org/luci/resultdb/proto/v1/resultdb.pb';
import { TestMetadataDetail } from '@/proto/go.chromium.org/luci/resultdb/proto/v1/test_metadata.pb';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { NextTestIdBanner } from './next_test_id_banner';

describe('<NextTestIdBanner />', () => {
  afterEach(() => {
    cleanup();
    jest.restoreAllMocks();
  });

  it('should render warning banner without auto-redirecting when a newer test ID exists', async () => {
    const queryStub = jest.spyOn(
      ResultDBClientImpl.prototype,
      'QueryTestMetadata',
    );
    queryStub.mockResolvedValueOnce(
      QueryTestMetadataResponse.fromPartial({
        testMetadata: [
          TestMetadataDetail.fromPartial({
            project: 'chromium',
            testId: 'new_test_id',
            sourceRef: {
              gitiles: {
                host: 'chromium.googlesource.com',
                project: 'chromium/src',
                ref: 'refs/heads/main',
              },
            },
            testMetadata: {
              previousTestId: 'old_test_id',
            },
          }),
        ],
      }),
    );

    render(
      <FakeContextProvider>
        <NextTestIdBanner project="chromium" testId="old_test_id" />
      </FakeContextProvider>,
    );

    const link = await screen.findByText('View test history under current ID');
    expect(link).toBeInTheDocument();
    expect(link.getAttribute('href')).toBe(
      '/ui/test/chromium/new_test_id?redirected=true',
    );
  });

  it('should render nothing when no newer test ID exists', async () => {
    const queryStub = jest.spyOn(
      ResultDBClientImpl.prototype,
      'QueryTestMetadata',
    );
    queryStub.mockResolvedValueOnce(
      QueryTestMetadataResponse.fromPartial({ testMetadata: [] }),
    );

    render(
      <FakeContextProvider>
        <NextTestIdBanner project="chromium" testId="old_test_id" />
      </FakeContextProvider>,
    );

    await waitFor(() => expect(queryStub).toHaveBeenCalled());
    await act(async () => {});

    expect(
      screen.queryByText('View test history under current ID'),
    ).not.toBeInTheDocument();
  });
});
