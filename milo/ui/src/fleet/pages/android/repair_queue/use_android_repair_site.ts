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

import { useCallback, useMemo } from 'react';

import { useFeatureFlag } from '@/common/feature_flags';
import {
  PAGE_TOKEN_PARAM_KEY,
  SITE_PARAM_KEY,
} from '@/fleet/constants/param_keys';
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
const P_ANDROID = rpc.Platform.ANDROID;

export const resolveAndroidRepairSiteOptions = (
  sites: readonly rpc.PhysicalSite[],
  broken: Readonly<Record<string, number | null>> = {},
) => [ALL, ...resolvePlatformRepairSites(sites, P_ANDROID, broken)];

export const useAndroidRepairSite = (ws: AndroidPageWorkspace = 'Android') => {
  const [params, setParams] = useSyncedSearchParams();
  const on = useFeatureFlag(enablePhysicalSites);
  const { sites, isLoading } = ps.usePhysicalSites({ enabled: on });
  const aSites = useMemo(
    () => (on ? resolvePlatformRepairSites(sites, P_ANDROID) : []),
    [on, sites],
  );
  const baseF = workspaces[ws].baseFilter;
  const broken = ps.usePlatformSiteBrokenCounts(aSites, P_ANDROID, baseF, on);
  const siteOptions = useMemo(
    () => (on ? resolveAndroidRepairSiteOptions(sites, broken) : [ALL]),
    [broken, on, sites],
  );
  const raw = on ? (params.get(SITE_PARAM_KEY)?.trim() ?? '') : '';
  const hit = raw
    ? siteOptions.find((o) => o.id.toLowerCase() === raw.toLowerCase())
    : ALL;
  const resolving = on && isLoading && Boolean(raw) && !hit;
  const active = hit ?? ALL;
  const setSiteId = useCallback(
    (id: string) =>
      setParams((prev) => {
        const next = new URLSearchParams(prev);
        if (id.trim()) next.set(SITE_PARAM_KEY, id.trim());
        else next.delete(SITE_PARAM_KEY);
        next.delete(PAGE_TOKEN_PARAM_KEY);
        return next;
      }),
    [setParams],
  );
  const siteId = resolving ? raw : active.id;
  return useMemo(
    () => ({
      siteId,
      isSitePending: resolving,
      siteOptions,
      setSiteId,
      isPhysicalSitesMode: on,
    }),
    [on, resolving, setSiteId, siteId, siteOptions],
  );
};
