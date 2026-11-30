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

import { useQuery } from '@tanstack/react-query';

import { useBatchedMiloInternalClient } from '@/common/hooks/prpc_clients';
import { BatchCheckPermissionsRequest } from '@/proto/go.chromium.org/luci/milo/proto/v1/rpc.pb';

/**
 * Realm and permission used to check if a non-@google.com account (e.g.
 * @chromium.org or @webrtc.org) belongs to CRIA's `googlers` group, which
 * includes `google/googlers@chromium.org` and `google/googlers@webrtc.org`.
 *
 * In `chromium:@project`, `treestatus.status.get` is granted exclusively to
 * `group:googlers` (external committers only have `treestatus.status.getLimited`).
 *
 * TODO: Replace this indirect permission proxy with a direct server-side
 * Googler/group check (e.g. on auth state or a dedicated RPC) so it does not
 * depend on `role/treestatus.reader` remaining exclusive to `group:googlers`.
 */
export const GOOGLER_CHECK_REALM = 'chromium:@project';
export const GOOGLER_CHECK_PERMISSION = 'treestatus.status.get';

/**
 * Checks whether the current user belongs to CRIA's `googlers` group via a
 * cached `BatchCheckPermissions` query.
 *
 * Callers should only invoke this hook for `@chromium.org` / `@webrtc.org`
 * emails (`canBeGooglerLinkedEmail(email)`).
 */
export function useIsLinkedGoogler(): boolean {
  const client = useBatchedMiloInternalClient();
  // Query BatchCheckPermissions directly rather than via `usePermCheck` so
  // transient or environment RPC errors fail closed (`false`) instead of
  // throwing into the page's RecoverableErrorBoundary.
  const { data: isGoogler = false } = useQuery({
    ...client.BatchCheckPermissions.query(
      BatchCheckPermissionsRequest.fromPartial({
        realm: GOOGLER_CHECK_REALM,
        permissions: [GOOGLER_CHECK_PERMISSION],
      }),
    ),
    select: (data) => Boolean(data.results[GOOGLER_CHECK_PERMISSION]),
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    throwOnError: false,
  });
  return isGoogler;
}
