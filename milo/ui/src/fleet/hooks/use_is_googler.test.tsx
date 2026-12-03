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

import { renderHook } from '@testing-library/react';
import { type ReactNode } from 'react';

import { ANONYMOUS_IDENTITY, type AuthState } from '@/common/api/auth_state';
import { FakeAuthStateProvider } from '@/testing_tools/fakes/fake_auth_state_provider';

import { useIsGoogler } from './use_is_googler';

function renderUseIsGoogler(value: AuthState) {
  return renderHook(() => useIsGoogler(), {
    wrapper: ({ children }: { children: ReactNode }) => (
      <FakeAuthStateProvider value={value}>
        <>{children}</>
      </FakeAuthStateProvider>
    ),
  });
}

describe('useIsGoogler', () => {
  it('returns true only for authenticated @google.com accounts', () => {
    expect(
      renderUseIsGoogler({
        identity: 'user:alice@google.com',
        email: 'alice@google.com',
      }).result.current,
    ).toBe(true);

    expect(
      renderUseIsGoogler({
        identity: ANONYMOUS_IDENTITY,
        email: 'alice@google.com',
      }).result.current,
    ).toBe(false);

    expect(
      renderUseIsGoogler({
        identity: 'user:partner@example.com',
        email: 'partner@example.com',
      }).result.current,
    ).toBe(false);
  });
});
