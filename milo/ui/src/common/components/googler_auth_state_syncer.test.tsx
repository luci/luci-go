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

import { render } from '@testing-library/react';
import { destroy } from 'mobx-state-tree';
import { act } from 'react';

import { GOOGLER_CHECK_PERMISSION } from '@/common/hooks/use_is_linked_googler';
import { Store, StoreProvider } from '@/common/store';
import {
  BatchCheckPermissionsResponse,
  MiloInternalClientImpl,
} from '@/proto/go.chromium.org/luci/milo/proto/v1/rpc.pb';
import { FakeAuthStateProvider } from '@/testing_tools/fakes/fake_auth_state_provider';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';
import { createMockAuthState } from '@/testing_tools/mocks/authstate_mock';

import { GooglerAuthStateSyncer } from './googler_auth_state_syncer';

describe('<GooglerAuthStateSyncer />', () => {
  beforeEach(() => {
    jest.useFakeTimers();
  });

  afterEach(() => {
    jest.useRealTimers();
    jest.restoreAllMocks();
  });

  it('does not issue BatchCheckPermissions for non-linkable emails', async () => {
    const batchCheckPermissionsMock = jest.spyOn(
      MiloInternalClientImpl.prototype,
      'BatchCheckPermissions',
    );
    const store = Store.create({
      authState: {
        value: {
          identity: 'user:googler@google.com',
          email: 'googler@google.com',
        },
      },
    });

    try {
      render(
        <StoreProvider value={store}>
          <FakeContextProvider>
            <FakeAuthStateProvider
              value={{
                ...createMockAuthState(),
                identity: 'user:googler@google.com',
                email: 'googler@google.com',
              }}
            >
              <GooglerAuthStateSyncer />
            </FakeAuthStateProvider>
          </FakeContextProvider>
        </StoreProvider>,
      );

      await act(() => jest.runAllTimersAsync());
      expect(batchCheckPermissionsMock).not.toHaveBeenCalled();
      expect(store.authState.isGoogler).toBe(true);
    } finally {
      destroy(store);
    }
  });

  it('syncs CRIA googlers status to StoreProvider and handles identity switches without racing', async () => {
    const store = Store.create({
      authState: {
        value: {
          identity: 'user:external@example.com',
          email: 'external@example.com',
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
              <GooglerAuthStateSyncer />
            </FakeAuthStateProvider>
          </FakeContextProvider>
        </StoreProvider>,
      );

      // Child effect records override for `user:googler@chromium.org` before
      // AuthStateProvider's parent effect calls `setValue(...)`.
      await act(() => jest.runAllTimersAsync());
      // Override for the new identity should not apply while store still holds the old identity.
      expect(store.authState.isGoogler).toBe(false);

      // Now parent effect updates `store.authState.value` to the new identity.
      store.authState.setValue({
        identity: 'user:googler@chromium.org',
        email: 'googler@chromium.org',
      });
      expect(store.authState.isGoogler).toBe(true);

      // Switching to a different identity clears the previous identity's override.
      store.authState.setValue({
        identity: 'user:other@chromium.org',
        email: 'other@chromium.org',
      });
      expect(store.authState.isGoogler).toBe(false);
    } finally {
      destroy(store);
    }
  });
});
