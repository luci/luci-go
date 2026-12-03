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

import { ANONYMOUS_IDENTITY } from '@/common/api/auth_state';
import { isGooglerAuthState, isGooglerEmail } from '@/fleet/utils/auth';

describe('auth helpers', () => {
  it('validates Google corporate emails strictly', () => {
    expect(isGooglerEmail('alice@google.com')).toBe(true);
    expect(isGooglerEmail('  Alice.Dev+1@GOOGLE.COM ')).toBe(true);
    expect(isGooglerEmail('alice@chromium.org')).toBe(false);
    expect(isGooglerEmail('@google.com')).toBe(false);
    expect(isGooglerEmail('evil@example.com @google.com')).toBe(false);
    expect(isGooglerEmail('foo@evilgoogle.com')).toBe(false);
    expect(isGooglerEmail('a@google.com.evil.com')).toBe(false);
    expect(isGooglerEmail('a@sub.google.com')).toBe(false);
    expect(isGooglerEmail(null)).toBe(false);
    expect(isGooglerEmail(undefined)).toBe(false);
  });

  it('requires non-anonymous identity and @google.com email', () => {
    expect(
      isGooglerAuthState({
        identity: 'user:alice@google.com',
        email: 'alice@google.com',
      }),
    ).toBe(true);
    expect(isGooglerAuthState(null)).toBe(false);
    expect(isGooglerAuthState(undefined)).toBe(false);
    expect(
      isGooglerAuthState({
        identity: '',
        email: 'alice@google.com',
      }),
    ).toBe(false);
    expect(
      isGooglerAuthState({
        identity: 'user:alice@google.com',
        email: undefined,
      }),
    ).toBe(false);
    expect(
      isGooglerAuthState({
        identity: ANONYMOUS_IDENTITY,
        email: 'alice@google.com',
      }),
    ).toBe(false);
    expect(
      isGooglerAuthState({
        identity: 'user:partner@example.com',
        email: 'partner@example.com',
      }),
    ).toBe(false);
  });
});
