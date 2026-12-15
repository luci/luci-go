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

import { useCallback, useEffect, useRef, useState } from 'react';

import { FILTERS_PARAM_KEY } from '@/fleet/constants/param_keys';
import {
  safeLocalStorageGet,
  safeLocalStorageRemove,
  safeLocalStorageSet,
} from '@/fleet/utils/storage';
import { useSyncedSearchParams } from '@/generic_libs/hooks/synced_search_params';

export interface DefaultSliceLike {
  readonly id: string;
  readonly filter: string;
}

/**
 * Manages the pinned default slice ID for a given `localStorage` key.
 * Reads synchronously when `storageKey` changes so workspace transitions
 * (e.g. Android <-> Pixel) never observe the previous workspace's slice ID.
 */
export const useDefaultSliceStorage = (storageKey: string) => {
  const [state, setState] = useState<{ key: string; value: string | null }>(
    () => ({
      key: storageKey,
      value: safeLocalStorageGet(storageKey),
    }),
  );

  const defaultSliceId =
    state.key === storageKey ? state.value : safeLocalStorageGet(storageKey);

  useEffect(() => {
    if (state.key !== storageKey) {
      setState({ key: storageKey, value: safeLocalStorageGet(storageKey) });
    }
  }, [state.key, storageKey]);

  const setDefaultSliceId = useCallback(
    (id: string | null) => {
      setState({ key: storageKey, value: id });
      if (id === null) {
        safeLocalStorageRemove(storageKey);
      } else {
        safeLocalStorageSet(storageKey, id);
      }
    },
    [storageKey],
  );

  return { defaultSliceId, setDefaultSliceId };
};

/**
 * Automatically applies the pinned default slice filter to `?filters=` once per
 * `scopeKey` when landing with no active `?filters=` query param, and purges
 * stale IDs if the pinned slice was deleted on the server.
 */
export const useDefaultSliceSyncEffect = ({
  scopeKey,
  slices,
  defaultSliceId,
  setDefaultSliceId,
}: {
  readonly scopeKey: string;
  readonly slices: readonly DefaultSliceLike[] | undefined;
  readonly defaultSliceId: string | null;
  readonly setDefaultSliceId: (id: string | null) => void;
}) => {
  const [searchParams, setSearchParams] = useSyncedSearchParams();
  const appliedScopeRef = useRef<string | null>(null);

  useEffect(() => {
    if (appliedScopeRef.current === scopeKey) return;
    if (!defaultSliceId) {
      appliedScopeRef.current = scopeKey;
      return;
    }
    if (slices === undefined) return;

    appliedScopeRef.current = scopeKey;
    const defaultSlice = slices.find((s) => s.id === defaultSliceId);
    if (!defaultSlice) {
      setDefaultSliceId(null);
      return;
    }

    const defaultFilter = defaultSlice.filter.trim();
    if (!searchParams.has(FILTERS_PARAM_KEY) && defaultFilter) {
      setSearchParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          next.set(FILTERS_PARAM_KEY, defaultFilter);
          return next;
        },
        { replace: true },
      );
    }
  }, [
    scopeKey,
    slices,
    defaultSliceId,
    setDefaultSliceId,
    searchParams,
    setSearchParams,
  ]);
};
