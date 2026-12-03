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

import { ANONYMOUS_IDENTITY, type AuthState } from '@/common/api/auth_state';

const GOOGLE_CORP_EMAIL_RE = /^[a-z0-9._+-]+@google\.com$/;

/**
 * Returns true if the given email belongs to a Google corporate account.
 */
export function isGooglerEmail(email: string | null | undefined): boolean {
  if (!email) {
    return false;
  }
  return GOOGLE_CORP_EMAIL_RE.test(email.trim().toLowerCase());
}

/**
 * Returns true if the auth state represents a signed-in Googler.
 */
export function isGooglerAuthState(
  authState: Pick<AuthState, 'identity' | 'email'> | null | undefined,
): boolean {
  if (!authState?.identity || authState.identity === ANONYMOUS_IDENTITY) {
    return false;
  }
  return isGooglerEmail(authState.email);
}
