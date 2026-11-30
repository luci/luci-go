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

import { useContext, useEffect } from 'react';

import { canBeGooglerLinkedEmail } from '@/common/api/auth_state';
import { useAuthState } from '@/common/components/auth_state_provider';
import { useIsLinkedGoogler } from '@/common/hooks/use_is_linked_googler';
import { StoreContext } from '@/common/store';

function LinkedGooglerStoreSyncer() {
  const { identity } = useAuthState();
  const isGoogler = useIsLinkedGoogler();
  const store = useContext(StoreContext);
  useEffect(() => {
    store?.authState.setIsGoogler(identity, isGoogler);
  }, [store, identity, isGoogler]);
  return null;
}

/**
 * Syncs CRIA `googlers` group membership to `store.authState.isGoogler` for
 * Googlers signed in with `@chromium.org` or `@webrtc.org` accounts so Lit
 * components can read `store.authState.isGoogler`.
 *
 * Mount once at the top level alongside `AuthStateProvider`.
 */
export function GooglerAuthStateSyncer() {
  const { email } = useAuthState();
  if (!canBeGooglerLinkedEmail(email)) {
    return null;
  }
  return <LinkedGooglerStoreSyncer />;
}
