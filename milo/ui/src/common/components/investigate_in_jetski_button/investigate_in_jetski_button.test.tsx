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

import { fireEvent, render, screen } from '@testing-library/react';
import { destroy } from 'mobx-state-tree';
import { act, useState } from 'react';
import { useNavigate } from 'react-router';

import {
  GOOGLER_CHECK_PERMISSION,
  GOOGLER_CHECK_REALM,
} from '@/common/hooks/use_is_linked_googler';
import { Store, StoreProvider } from '@/common/store';
import {
  BatchCheckPermissionsResponse,
  MiloInternalClientImpl,
} from '@/proto/go.chromium.org/luci/milo/proto/v1/rpc.pb';
import { FakeAuthStateProvider } from '@/testing_tools/fakes/fake_auth_state_provider';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';
import { createMockAuthState } from '@/testing_tools/mocks/authstate_mock';

import { InvestigateInJetskiButton } from './investigate_in_jetski_button';
import { canonicalizeTargetUrl, constructJetskiInvestigateUrl } from './utils';

function TabNavigationHarness() {
  const navigate = useNavigate();
  return (
    <div>
      <InvestigateInJetskiButton
        promptPrefix="Investigate this LUCI test invocation"
        allowedQueryParams={['testId', 'v']}
      />
      <button
        type="button"
        onClick={() =>
          navigate('/invocations/inv-1/artifacts?testId=foo&evil=1#frag')
        }
      >
        Switch tab
      </button>
    </div>
  );
}

describe('<InvestigateInJetskiButton />', () => {
  beforeEach(() => {
    jest.useFakeTimers();
  });

  afterEach(() => {
    jest.useRealTimers();
    jest.restoreAllMocks();
  });

  it('canonicalizes target URLs by stripping hashes and disallowed query params', () => {
    expect(
      canonicalizeTargetUrl(
        'https://ci.chromium.org/ui/b/123?q=fail&injected=ignore#fragment',
      ),
    ).toBe('https://ci.chromium.org/ui/b/123?q=fail&injected=ignore');

    expect(
      canonicalizeTargetUrl(
        'https://ci.chromium.org/ui/b/123?q=fail&injected=ignore#fragment',
        ['q'],
      ),
    ).toBe('https://ci.chromium.org/ui/b/123?q=fail');

    expect(
      canonicalizeTargetUrl(
        'https://ci.chromium.org/ui/b/123?injected=ignore#fragment',
        [],
      ),
    ).toBe('https://ci.chromium.org/ui/b/123');
  });

  it('constructs the expected Jetski deep link URL', () => {
    const url = constructJetskiInvestigateUrl(
      'https://ci.chromium.org/ui/b/87654321#ignore-me',
      'Investigate this LUCI build',
    );
    expect(url).toBe(
      'https://jetski.corp.google.com/?q=Investigate%20this%20LUCI%20build%3A%20https%3A%2F%2Fci.chromium.org%2Fui%2Fb%2F87654321',
    );
  });

  it('does not render for non-Googlers', () => {
    const batchCheckPermissionsMock = jest.spyOn(
      MiloInternalClientImpl.prototype,
      'BatchCheckPermissions',
    );

    render(
      <FakeAuthStateProvider
        value={{
          ...createMockAuthState(),
          identity: 'user:external@example.com',
          email: 'external@example.com',
        }}
      >
        <InvestigateInJetskiButton targetUrl="https://ci.chromium.org/ui/b/123" />
      </FakeAuthStateProvider>,
    );

    expect(
      screen.queryByTestId('investigate-in-jetski-button'),
    ).not.toBeInTheDocument();
    expect(batchCheckPermissionsMock).not.toHaveBeenCalled();
  });

  it('renders for @google.com Googlers without making a permission RPC', () => {
    const batchCheckPermissionsMock = jest.spyOn(
      MiloInternalClientImpl.prototype,
      'BatchCheckPermissions',
    );

    render(
      <FakeAuthStateProvider
        value={{
          ...createMockAuthState(),
          identity: 'user:googler@google.com',
          email: 'googler@google.com',
        }}
      >
        <InvestigateInJetskiButton
          targetUrl="https://ci.chromium.org/ui/test-investigate/invocations/build-123"
          promptPrefix="Investigate this LUCI test"
        />
      </FakeAuthStateProvider>,
    );

    const button = screen.getByTestId('investigate-in-jetski-button');
    expect(button).toBeInTheDocument();
    expect(button).toHaveTextContent('Investigate in Jetski');
    expect(button).toHaveAttribute(
      'href',
      'https://jetski.corp.google.com/?q=Investigate%20this%20LUCI%20test%3A%20https%3A%2F%2Fci.chromium.org%2Fui%2Ftest-investigate%2Finvocations%2Fbuild-123',
    );
    expect(button).toHaveAttribute('target', '_blank');
    expect(batchCheckPermissionsMock).not.toHaveBeenCalled();
  });

  it('falls back to window.location.href when targetUrl is omitted outside a router', () => {
    render(
      <FakeAuthStateProvider
        value={{
          ...createMockAuthState(),
          identity: 'user:googler@google.com',
          email: 'googler@google.com',
        }}
      >
        <InvestigateInJetskiButton promptPrefix="Investigate this LUCI URL" />
      </FakeAuthStateProvider>,
    );

    const button = screen.getByTestId('investigate-in-jetski-button');
    expect(button).toHaveAttribute(
      'href',
      constructJetskiInvestigateUrl(
        window.location.href,
        'Investigate this LUCI URL',
      ),
    );
  });

  it('updates href on React Router navigation and strips disallowed params/hashes', () => {
    render(
      <FakeContextProvider
        mountedPath="/invocations/inv-1/tests"
        routerOptions={{
          initialEntries: ['/invocations/inv-1/tests'],
        }}
        siblingRoutes={[
          {
            path: '/invocations/inv-1/artifacts',
            element: (
              <FakeAuthStateProvider
                value={{
                  ...createMockAuthState(),
                  identity: 'user:googler@google.com',
                  email: 'googler@google.com',
                }}
              >
                <TabNavigationHarness />
              </FakeAuthStateProvider>
            ),
          },
        ]}
      >
        <FakeAuthStateProvider
          value={{
            ...createMockAuthState(),
            identity: 'user:googler@google.com',
            email: 'googler@google.com',
          }}
        >
          <TabNavigationHarness />
        </FakeAuthStateProvider>
      </FakeContextProvider>,
    );

    const buttonBefore = screen.getByTestId('investigate-in-jetski-button');
    expect(buttonBefore).toHaveAttribute(
      'href',
      constructJetskiInvestigateUrl(
        `${window.location.origin}/invocations/inv-1/tests`,
        'Investigate this LUCI test invocation',
      ),
    );

    fireEvent.click(screen.getByText('Switch tab'));

    const buttonAfter = screen.getByTestId('investigate-in-jetski-button');
    expect(buttonAfter).toHaveAttribute(
      'href',
      constructJetskiInvestigateUrl(
        `${window.location.origin}/invocations/inv-1/artifacts?testId=foo`,
        'Investigate this LUCI test invocation',
      ),
    );
  });

  it('does not render for external @chromium.org users', async () => {
    const batchCheckPermissionsMock = jest
      .spyOn(MiloInternalClientImpl.prototype, 'BatchCheckPermissions')
      .mockImplementation(async () =>
        BatchCheckPermissionsResponse.fromPartial({
          results: { [GOOGLER_CHECK_PERMISSION]: false },
        }),
      );

    render(
      <FakeContextProvider>
        <FakeAuthStateProvider
          value={{
            ...createMockAuthState(),
            identity: 'user:external@chromium.org',
            email: 'external@chromium.org',
          }}
        >
          <InvestigateInJetskiButton targetUrl="https://ci.chromium.org/ui/b/123" />
        </FakeAuthStateProvider>
      </FakeContextProvider>,
    );

    await act(() => jest.runAllTimersAsync());
    expect(batchCheckPermissionsMock).toHaveBeenCalledWith(
      expect.objectContaining({
        realm: GOOGLER_CHECK_REALM,
        permissions: [GOOGLER_CHECK_PERMISSION],
      }),
    );
    expect(
      screen.queryByTestId('investigate-in-jetski-button'),
    ).not.toBeInTheDocument();
  });

  it('renders for @chromium.org accounts belonging to Googlers', async () => {
    const batchCheckPermissionsMock = jest
      .spyOn(MiloInternalClientImpl.prototype, 'BatchCheckPermissions')
      .mockImplementation(async () =>
        BatchCheckPermissionsResponse.fromPartial({
          results: { [GOOGLER_CHECK_PERMISSION]: true },
        }),
      );

    render(
      <FakeContextProvider>
        <FakeAuthStateProvider
          value={{
            ...createMockAuthState(),
            identity: 'user:googler@chromium.org',
            email: 'googler@chromium.org',
          }}
        >
          <InvestigateInJetskiButton targetUrl="https://ci.chromium.org/ui/b/123" />
        </FakeAuthStateProvider>
      </FakeContextProvider>,
    );

    await act(() => jest.runAllTimersAsync());
    expect(batchCheckPermissionsMock).toHaveBeenCalledWith(
      expect.objectContaining({
        realm: GOOGLER_CHECK_REALM,
        permissions: [GOOGLER_CHECK_PERMISSION],
      }),
    );
    expect(
      screen.getByTestId('investigate-in-jetski-button'),
    ).toBeInTheDocument();
  });

  it('renders for @webrtc.org accounts belonging to Googlers', async () => {
    jest
      .spyOn(MiloInternalClientImpl.prototype, 'BatchCheckPermissions')
      .mockImplementation(async () =>
        BatchCheckPermissionsResponse.fromPartial({
          results: { [GOOGLER_CHECK_PERMISSION]: true },
        }),
      );

    render(
      <FakeContextProvider>
        <FakeAuthStateProvider
          value={{
            ...createMockAuthState(),
            identity: 'user:googler@webrtc.org',
            email: 'googler@webrtc.org',
          }}
        >
          <InvestigateInJetskiButton targetUrl="https://ci.chromium.org/ui/b/123" />
        </FakeAuthStateProvider>
      </FakeContextProvider>,
    );

    await act(() => jest.runAllTimersAsync());
    expect(
      screen.getByTestId('investigate-in-jetski-button'),
    ).toBeInTheDocument();
  });

  it('fails closed without throwing when BatchCheckPermissions rejects', async () => {
    jest
      .spyOn(MiloInternalClientImpl.prototype, 'BatchCheckPermissions')
      .mockRejectedValue(new Error('network error'));

    render(
      <FakeContextProvider>
        <FakeAuthStateProvider
          value={{
            ...createMockAuthState(),
            identity: 'user:googler@chromium.org',
            email: 'googler@chromium.org',
          }}
        >
          <>
            <div data-testid="host-page">Host content</div>
            <InvestigateInJetskiButton targetUrl="https://ci.chromium.org/ui/b/123" />
          </>
        </FakeAuthStateProvider>
      </FakeContextProvider>,
    );

    await act(() => jest.runAllTimersAsync());
    expect(screen.getByTestId('host-page')).toBeInTheDocument();
    expect(
      screen.queryByTestId('investigate-in-jetski-button'),
    ).not.toBeInTheDocument();
  });

  it('caches BatchCheckPermissions across remounts and window focus, and refetches on identity change', async () => {
    const batchCheckPermissionsMock = jest
      .spyOn(MiloInternalClientImpl.prototype, 'BatchCheckPermissions')
      .mockImplementation(async () =>
        BatchCheckPermissionsResponse.fromPartial({
          results: { [GOOGLER_CHECK_PERMISSION]: true },
        }),
      );

    function RemountAndIdentityHarness() {
      const [mounted, setMounted] = useState(true);
      const [email, setEmail] = useState('googler@chromium.org');
      return (
        <FakeAuthStateProvider
          value={{
            ...createMockAuthState(),
            identity: `user:${email}`,
            email,
          }}
        >
          <div>
            {mounted && (
              <InvestigateInJetskiButton targetUrl="https://ci.chromium.org/ui/b/123" />
            )}
            <button type="button" onClick={() => setMounted((v) => !v)}>
              Toggle mount
            </button>
            <button
              type="button"
              onClick={() => setEmail('other@chromium.org')}
            >
              Switch identity
            </button>
          </div>
        </FakeAuthStateProvider>
      );
    }

    render(
      <FakeContextProvider>
        <RemountAndIdentityHarness />
      </FakeContextProvider>,
    );

    await act(() => jest.runAllTimersAsync());
    expect(batchCheckPermissionsMock).toHaveBeenCalledTimes(1);
    expect(
      screen.getByTestId('investigate-in-jetski-button'),
    ).toBeInTheDocument();

    // Unmount and remount the button: should reuse cached result without another RPC.
    fireEvent.click(screen.getByText('Toggle mount'));
    expect(
      screen.queryByTestId('investigate-in-jetski-button'),
    ).not.toBeInTheDocument();
    fireEvent.click(screen.getByText('Toggle mount'));
    await act(() => jest.runAllTimersAsync());
    expect(
      screen.getByTestId('investigate-in-jetski-button'),
    ).toBeInTheDocument();
    expect(batchCheckPermissionsMock).toHaveBeenCalledTimes(1);

    // Window focus should not trigger a refetch.
    fireEvent(window, new Event('focus'));
    await act(() => jest.runAllTimersAsync());
    expect(batchCheckPermissionsMock).toHaveBeenCalledTimes(1);

    // Switching identity should trigger a fresh RPC.
    fireEvent.click(screen.getByText('Switch identity'));
    await act(() => jest.runAllTimersAsync());
    expect(batchCheckPermissionsMock).toHaveBeenCalledTimes(2);
  });

  it('does not mutate StoreContext as a side effect', async () => {
    const store = Store.create({
      authState: {
        value: {
          identity: 'user:googler@chromium.org',
          email: 'googler@chromium.org',
        },
      },
    });
    jest
      .spyOn(MiloInternalClientImpl.prototype, 'BatchCheckPermissions')
      .mockImplementation(async () =>
        BatchCheckPermissionsResponse.fromPartial({
          results: { [GOOGLER_CHECK_PERMISSION]: true },
        }),
      );

    try {
      render(
        <StoreProvider value={store}>
          <FakeContextProvider>
            <FakeAuthStateProvider
              value={{
                ...createMockAuthState(),
                identity: 'user:googler@chromium.org',
                email: 'googler@chromium.org',
              }}
            >
              <InvestigateInJetskiButton targetUrl="https://ci.chromium.org/ui/b/123" />
            </FakeAuthStateProvider>
          </FakeContextProvider>
        </StoreProvider>,
      );

      await act(() => jest.runAllTimersAsync());
      expect(
        screen.getByTestId('investigate-in-jetski-button'),
      ).toBeInTheDocument();
      // Store syncing is handled exclusively by top-level GooglerAuthStateSyncer.
      expect(store.authState.isGoogler).toBe(false);
    } finally {
      destroy(store);
    }
  });
});
