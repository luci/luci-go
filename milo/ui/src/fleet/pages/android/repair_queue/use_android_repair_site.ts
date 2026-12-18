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

import { useCallback, useMemo, useSyncExternalStore } from 'react';

import { useFeatureFlag } from '@/common/feature_flags';
import {
  PAGE_TOKEN_PARAM_KEY,
  SITE_PARAM_KEY,
} from '@/fleet/constants/param_keys';
import { PIXEL_PLATFORM, SITES_PATH } from '@/fleet/constants/paths';
import { enablePhysicalSites } from '@/fleet/features';
import {
  PlatformRepairSiteOption,
  resolvePlatformRepairSites,
} from '@/fleet/pages/sites_page/site_helpers';
import * as ps from '@/fleet/pages/sites_page/use_physical_sites';
import { AndroidPageWorkspace, workspaces } from '@/fleet/workspaces';
import { useSyncedSearchParams } from '@/generic_libs/hooks/synced_search_params';
import * as rpc from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

const ALL: PlatformRepairSiteOption = {
  id: '',
  displayName: 'All sites',
  label: 'All sites',
  filter: '',
  brokenCount: null,
};
const workspaceSitePlatform = (ws: AndroidPageWorkspace): rpc.Platform =>
  ws === 'Pixel' ? rpc.Platform.PIXEL : rpc.Platform.ANDROID;
const STORAGE_KEY_PREFIX = 'fleet-console:selected-repair-site:';

export const getAndroidRepairSiteStorageKey = (
  ws: AndroidPageWorkspace,
): string => `${STORAGE_KEY_PREFIX}${ws.toLowerCase()}`;

const storedSiteListeners = new Set<() => void>();

const subscribeStoredSite = (listener: () => void) => {
  storedSiteListeners.add(listener);
  const onStorage = (e: StorageEvent) => {
    if (e.key === null || e.key.startsWith(STORAGE_KEY_PREFIX)) {
      listener();
    }
  };
  window.addEventListener('storage', onStorage);
  return () => {
    storedSiteListeners.delete(listener);
    window.removeEventListener('storage', onStorage);
  };
};

const notifyStoredSiteListeners = () => {
  for (const listener of storedSiteListeners) {
    listener();
  }
};

const readStoredSite = (storageKey: string): string => {
  try {
    return localStorage.getItem(storageKey)?.trim() ?? '';
  } catch {
    return '';
  }
};

export const resolveAndroidRepairSiteOptions = (
  sites: readonly rpc.PhysicalSite[],
  broken: Readonly<Record<string, number | null>> = {},
  ws: AndroidPageWorkspace = 'Android',
) => [
  ALL,
  ...resolvePlatformRepairSites(sites, workspaceSitePlatform(ws), broken),
];

export const useAndroidRepairSite = (ws: AndroidPageWorkspace = 'Android') => {
  const [params, setParams] = useSyncedSearchParams();
  const on = useFeatureFlag(enablePhysicalSites);
  const storageKey = getAndroidRepairSiteStorageKey(ws);
  const storedSite = useSyncExternalStore(
    subscribeStoredSite,
    () => readStoredSite(storageKey),
    () => '',
  );
  const { sites, isLoading, isError } = ps.usePhysicalSites({ enabled: on });
  const sitePlatform = workspaceSitePlatform(ws);
  const aSites = useMemo(
    () => (on ? resolvePlatformRepairSites(sites, sitePlatform) : []),
    [on, sitePlatform, sites],
  );
  const baseF = workspaces[ws].baseFilter;
  const broken = ps.usePlatformSiteBrokenCounts(
    aSites,
    sitePlatform,
    baseF,
    on,
  );
  const siteOptions = useMemo(
    () => (on ? resolveAndroidRepairSiteOptions(sites, broken, ws) : [ALL]),
    [broken, on, sites, ws],
  );
  const rawParam = params.get(SITE_PARAM_KEY);
  const hasParam = on && rawParam !== null;
  const paramSite = hasParam ? rawParam.trim() : '';
  const candidate = on ? (hasParam ? paramSite : storedSite) : '';
  const hit = candidate
    ? siteOptions.find((o) => o.id.toLowerCase() === candidate.toLowerCase())
    : ALL;
  const resolving =
    on && isLoading && !sites.length && Boolean(candidate) && !hit;
  const isSitesError = on && isError && !sites.length;
  const siteId = resolving || isSitesError ? candidate : (hit ?? ALL).id;
  const setSiteId = useCallback(
    (id: string) => {
      const trimmed = id.trim();
      try {
        if (trimmed) {
          localStorage.setItem(storageKey, trimmed);
        } else {
          localStorage.removeItem(storageKey);
        }
      } catch {
        // Ignore localStorage errors.
      }
      notifyStoredSiteListeners();
      setParams((prev) => {
        const next = new URLSearchParams(prev);
        if (trimmed) next.set(SITE_PARAM_KEY, trimmed);
        else next.delete(SITE_PARAM_KEY);
        next.delete(PAGE_TOKEN_PARAM_KEY);
        return next;
      });
    },
    [setParams, storageKey],
  );
  return useMemo(
    () => ({
      siteId,
      isSitePending: resolving,
      siteOptions,
      setSiteId,
      isPhysicalSitesMode: on,
      manageSitesTo:
        ws === 'Pixel'
          ? `${SITES_PATH}?platform=${PIXEL_PLATFORM}`
          : SITES_PATH,
    }),
    [on, resolving, setSiteId, siteId, siteOptions, ws],
  );
};
