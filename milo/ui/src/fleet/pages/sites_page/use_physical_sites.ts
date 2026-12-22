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

import {
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { useCallback, useMemo } from 'react';

import androidLogo from '@/fleet/assets/logos/android.png';
import browserLogo from '@/fleet/assets/logos/browser.png';
import chromeosLogo from '@/fleet/assets/logos/chromeos.png';
import pixelLogo from '@/fleet/assets/logos/pixel.png';
import { normalizeFilterKey } from '@/fleet/components/filters/normalize_filter_key';
import { StringListFilterCategoryBuilder } from '@/fleet/components/filters/string_list_filter';
import * as uf from '@/fleet/components/filters/use_filters';
import { BLANK_VALUE } from '@/fleet/constants/filters';
import { useFleetConsoleClient } from '@/fleet/hooks/prpc_clients';
import { useBrowserDeviceDimensions } from '@/fleet/pages/device_list_page/browser/use_browser_device_dimensions';
import { useDeviceDimensions } from '@/fleet/pages/device_list_page/common/use_device_dimensions';
import { parseChromeosDeviceMetrics } from '@/fleet/utils/metrics';
import { combineAipFiltersWithParentheses } from '@/fleet/utils/search_param';
import { workspaces } from '@/fleet/workspaces';
import * as rpc from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import * as sh from './site_helpers';

export const PHYSICAL_SITES_QUERY_KEY = ['ListPhysicalSites'] as const;
const P = rpc.Platform;

export const PLATFORM_LOGOS: Partial<Record<rpc.Platform, string>> = {
  [P.CHROMEOS]: chromeosLogo,
  [P.ANDROID]: androidLogo,
  [P.PIXEL]: pixelLogo,
  [P.CHROMIUM]: browserLogo,
};

const fDef = (key: string, label: string, csv: string) => ({
  key,
  label,
  values: csv.split(','),
});

const BASELINE_FILTERS: Partial<
  Record<rpc.Platform, readonly ReturnType<typeof fDef>[]>
> = {
  [P.CHROMEOS]: [
    fDef('labels."zone"', 'Zone', 'ZONE_SFO36_OS,ZONE_MTV96_OS,ZONE_IAD65_OS'),
    fDef('labels."pool"', 'Pool', 'DUT_POOL_QUOTA,wificell,chameleon_audio'),
    fDef('labels."hive"', 'Hive', 'e,f,chromeos1,chromeos6,chromeos8'),
    fDef('labels."board"', 'Board', 'brya,dedede,corsola,nissa,volteer'),
  ],
  [P.ANDROID]: [
    fDef(
      '"lab_name"',
      'Lab name',
      'acs,acs-1265,atc,sjc,sjc-mdpt9,sjc-mdpt9-adapt,sjc-mdpt9-wear,slaas-aep,us-mtv-tv-1667',
    ),
    fDef('"run_target"', 'Run target', 'orion,husky,shiba,komodo,caiman'),
    fDef('"pool"', 'Pool', 'default,wear,presubmit,postsubmit'),
    fDef('"host_group"', 'Host group', 'crystalball_performance,adapt,wear,xr'),
    fDef('"hostname"', 'Hostname', 'mtv946,sfo36,iad65,sjc-mdpt9,pao-em25'),
  ],
  [P.CHROMIUM]: [
    fDef('ufs."zone"', 'Zone (UFS)', 'SFO36_BROWSER,ZONE_MTV96,ZONE_IAD65'),
    fDef('ufs_zone', 'Zone', 'SFO36_BROWSER,ZONE_MTV96,ZONE_IAD65,ZONE_ATL97'),
    fDef('sw."pool"', 'Pool (Swarming)', 'chromium.tests,chromium.tests.gpu'),
    fDef('ufs."os"', 'OS (UFS)', 'Linux,Windows,Mac'),
  ],
};

/**
 * Read-only query for PhysicalSite records (without CRUD mutations).
 * Pass `enabled: false` to avoid issuing ListPhysicalSites when gated off.
 */
export const usePhysicalSitesQuery = ({
  enabled = true,
}: { enabled?: boolean } = {}) => {
  const c = useFleetConsoleClient();
  const q = useQuery({
    ...(c.ListPhysicalSites?.query({}) ?? {
      queryFn: async () => ({ physicalSites: [] }),
    }),
    queryKey: PHYSICAL_SITES_QUERY_KEY,
    enabled,
    retry: false,
  });
  const sites = useMemo(() => q.data?.physicalSites ?? [], [q.data]);
  return { sites, isLoading: q.isLoading, isError: q.isError, error: q.error };
};

/**
 * Fetches PhysicalSite records and provides create/update/delete mutations.
 * Pass `enabled: false` to avoid issuing ListPhysicalSites when gated off.
 */
export const usePhysicalSites = (options?: { enabled?: boolean }) => {
  const c = useFleetConsoleClient();
  const qc = useQueryClient();
  const query = usePhysicalSitesQuery(options);
  const onSuccess = () =>
    qc.invalidateQueries({ queryKey: PHYSICAL_SITES_QUERY_KEY });
  const mkReq = rpc.CreatePhysicalSiteRequest.fromPartial;
  const upReq = rpc.UpdatePhysicalSiteRequest.fromPartial;
  const rmReq = rpc.DeletePhysicalSiteRequest.fromPartial;
  const createSiteMutation = useMutation({
    mutationFn: (physicalSite: rpc.PhysicalSite) =>
      c.CreatePhysicalSite(mkReq({ physicalSite })),
    onSuccess,
  });
  const updateSiteMutation = useMutation({
    mutationFn: (physicalSite: rpc.PhysicalSite) =>
      c.UpdatePhysicalSite(upReq({ physicalSite })),
    onSuccess,
  });
  const deleteSiteMutation = useMutation({
    mutationFn: (id: string) => c.DeletePhysicalSite(rmReq({ id })),
    onSuccess,
  });
  return {
    ...query,
    createSiteMutation,
    updateSiteMutation,
    deleteSiteMutation,
  };
};

type CountSt = Omit<
  sh.RawPlatformCountInput,
  'platform' | 'filter' | 'hostingType' | 'supportedBy'
>;
type CountExtras = Partial<
  Omit<CountSt, 'total' | 'healthyCount' | 'isLoading' | 'isError'>
>;
const mkSt = (
  total: number | null,
  healthyCount: number | null,
  q: { isLoading: boolean; isError: boolean },
  extras: CountExtras = {},
): CountSt => ({
  total,
  healthyCount,
  isHealthTbd: false,
  ...extras,
  isLoading: q.isLoading,
  isError: q.isError,
});

const toAndroidCountSt = (
  d: rpc.CountAndroidDevicesResponse | undefined,
  q: { isLoading: boolean; isError: boolean },
): CountSt => {
  const status = d?.healthCategoryInService?.statusCounts;
  return mkSt(
    d ? (d.totalDevices ?? 0) : null,
    d ? (d.healthCategoryInService?.total ?? 0) : null,
    q,
    {
      brokenCount: d ? (d.healthCategoryNeedManualRepair?.total ?? 0) : null,
      recoveringCount: d
        ? (d.healthCategoryInAutoRecovery?.total ?? 0) +
          (d.healthCategoryInTransition?.total ?? 0) +
          (d.healthCategoryUnspecified?.total ?? 0)
        : null,
      needManualRepairCount: d
        ? (d.healthCategoryNeedManualRepair?.total ?? 0)
        : null,
      busyCount: status ? (status.BUSY ?? 0) : null,
      idleCount: status ? (status.IDLE ?? 0) : null,
      totalHosts: d ? (d.totalHosts ?? 0) : null,
      runningHosts: d ? (d.labRunningHosts ?? null) : null,
      missingHosts: d ? (d.labMissingHosts ?? 0) : null,
    },
  );
};

export function useSitePlatformMetrics(
  platformFilters: readonly rpc.PlatformDeviceFilter[] | undefined,
  siteId = '',
): sh.SitePlatformRollupSummary {
  const c = useFleetConsoleClient();
  const findF = (p: rpc.Platform) =>
    platformFilters?.find((e) => e.platform === p)?.filter.trim() ?? '';
  const [crosF, androidF, pixelF, browserF] = [
    findF(P.CHROMEOS),
    findF(P.ANDROID),
    findF(P.PIXEL),
    findF(P.CHROMIUM),
  ];
  const crosQ = useQuery({
    ...c.CountDevices.query(
      rpc.CountDevicesRequest.fromPartial({
        filter: crosF,
        platform: P.CHROMEOS,
      }),
    ),
    enabled: Boolean(crosF),
  });
  const androidQueryFilter = androidF
    ? combineAipFiltersWithParentheses(workspaces.Android.baseFilter, androidF)
    : '';
  const androidQ = useQuery({
    ...c.CountAndroidDevices.query(
      rpc.CountAndroidDevicesRequest.fromPartial({
        filter: androidQueryFilter,
      }),
    ),
    enabled: Boolean(androidF),
  });
  const pixelQueryFilter = pixelF
    ? combineAipFiltersWithParentheses(workspaces.Pixel.baseFilter, pixelF)
    : '';
  const pixelQ = useQuery({
    ...c.CountAndroidDevices.query(
      rpc.CountAndroidDevicesRequest.fromPartial({
        filter: pixelQueryFilter,
      }),
    ),
    enabled: Boolean(pixelF),
  });
  const browserQ = useQuery({
    ...c.CountBrowserDevices.query(
      rpc.CountBrowserDevicesRequest.fromPartial({ filter: browserF }),
    ),
    enabled: Boolean(browserF),
  });
  const [cD, aD, pD, bD] = [
    crosQ.data,
    androidQ.data,
    pixelQ.data,
    browserQ.data,
  ];
  const qSt = [
    crosQ.isLoading,
    crosQ.isError,
    androidQ.isLoading,
    androidQ.isError,
    pixelQ.isLoading,
    pixelQ.isError,
    browserQ.isLoading,
    browserQ.isError,
  ].join('-');

  return useMemo(() => {
    const cTot = cD ? (cD.total ?? 0) : null;
    const cM =
      cD && cTot !== null
        ? parseChromeosDeviceMetrics(cD.deviceState, cTot)
        : null;
    const byPlat: Partial<Record<rpc.Platform, CountSt>> = {
      [P.CHROMEOS]: mkSt(cTot, cM ? cM.healthy : null, crosQ, {
        brokenCount: cM ? cM.unhealthy : null,
        readyCount: cM ? cM.ready : null,
        recoveringCount: cM ? cM.recovering : null,
        needManualRepairCount: cM ? cM.needManualRepair : null,
        busyCount: cD ? (cD.taskState?.busy ?? 0) : null,
        idleCount: cD ? (cD.taskState?.idle ?? 0) : null,
      }),
      [P.ANDROID]: toAndroidCountSt(aD, androidQ),
      [P.PIXEL]: toAndroidCountSt(pD, pixelQ),
      // TODO(b/570719011): Replace Browser TBD health once a unified Browser
      // health definition is established.
      [P.CHROMIUM]: mkSt(bD ? (bD.total ?? 0) : null, null, browserQ, {
        brokenCount: null,
        isHealthTbd: true,
      }),
    };
    return sh.computeSitePlatformRollup(
      (platformFilters ?? []).flatMap((e) => {
        const st = byPlat[e.platform];
        return e.filter.trim() && st
          ? [
              {
                platform: e.platform,
                filter: e.filter.trim(),
                hostingType: e.hostingType,
                supportedBy: e.supportedBy,
                ...st,
              },
            ]
          : [];
      }),
      siteId,
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [aD, bD, cD, pD, platformFilters, qSt, siteId]);
}

const mkBuilder = (label: string, values: readonly string[]) => {
  const uniq = [BLANK_VALUE, ...new Set(values.filter(Boolean))];
  return new StringListFilterCategoryBuilder()
    .setLabel(label)
    .setOptions(uniq.map((v) => ({ label: v, value: v })))
    .setIsLoading(true);
};

export function useSitePlatformFilterState(
  platform: rpc.Platform,
  filterValue: string,
  onChangeFilter: (nextAip160: string) => void,
): { filterCategoryDatas: uf.FilterCategory[]; isLoading: boolean } {
  const isAndroidFamily = platform === P.ANDROID || platform === P.PIXEL;
  const isDev = platform === P.CHROMEOS || isAndroidFamily;
  const dimensionsPlatform = isAndroidFamily ? P.ANDROID : platform;
  const devQ = useDeviceDimensions({
    platform: dimensionsPlatform,
    enabled: isDev,
  });
  const brwQ = useBrowserDeviceDimensions();

  const builders = useMemo(() => {
    const map: Record<string, StringListFilterCategoryBuilder> = {};
    const lists = new Map<string, { label: string; values: string[] }>();
    for (const d of BASELINE_FILTERS[dimensionsPlatform] ?? []) {
      lists.set(d.key, { label: d.label, values: [...d.values] });
    }
    const addMap = (
      obj: Record<string, { values?: readonly string[] }> | undefined,
      fmtK: (k: string) => string,
      sfx = '',
    ) => {
      for (const [raw, v] of Object.entries(obj ?? {})) {
        const vals = v.values ?? [];
        if (!vals.length) continue;
        const [key, norm] = [fmtK(raw), normalizeFilterKey(raw).toLowerCase()];
        const hit = Array.from(lists.keys()).find(
          (k) => normalizeFilterKey(k).toLowerCase() === norm,
        );
        if (hit) lists.get(hit)!.values.push(...vals);
        else lists.set(key, { label: `${raw}${sfx}`, values: [...vals] });
      }
    };
    if (isDev && devQ.data) {
      addMap(devQ.data.baseDimensions, (k) => `"${k}"`);
      addMap(devQ.data.labels, (k) => `labels."${k}"`);
    } else if (platform === P.CHROMIUM && brwQ.data) {
      addMap(brwQ.data.baseDimensions, (k) => k);
      addMap(brwQ.data.ufsLabels, (k) => `ufs."${k}"`, ' (UFS)');
      addMap(brwQ.data.swarmingLabels, (k) => `sw."${k}"`, ' (Swarming)');
    }
    for (const [k, { label, values }] of lists.entries()) {
      map[k] = mkBuilder(label, values);
    }
    if (filterValue.trim()) {
      const parsed = uf.constructFiltersFromAIP160(filterValue);
      for (const rawKey of parsed.isError ? [] : Object.keys(parsed.terms)) {
        const norm = normalizeFilterKey(rawKey).toLowerCase();
        const exists = Object.keys(map).some(
          (k) => normalizeFilterKey(k).toLowerCase() === norm,
        );
        if (!exists) map[rawKey] = mkBuilder(normalizeFilterKey(rawKey), []);
      }
    }
    return map;
  }, [brwQ.data, devQ.data, dimensionsPlatform, filterValue, isDev, platform]);

  const isLoading = platform === P.CHROMIUM ? brwQ.isLoading : devQ.isLoading;
  const st = uf.useFilterState(builders, filterValue || null, onChangeFilter, {
    areFilterValuesLoading: isLoading,
  });
  const filterCategoryDatas = useMemo(
    () => (st.filterValues ? Object.values(st.filterValues) : []),
    [st.filterValues],
  );
  return { filterCategoryDatas, isLoading };
}

/**
 * Queries broken (need-manual-repair) device counts for each site's platform
 * filter, deduplicating identical filters and mapping site IDs to counts
 * (or `null` while loading, disabled, or missing a filter).
 */
export function usePlatformSiteBrokenCounts(
  sites: readonly { readonly id: string; readonly filter: string }[],
  platform: rpc.Platform,
  baseFilter = '',
  enabled = true,
): Readonly<Record<string, number | null>> {
  const c = useFleetConsoleClient();
  const isAndroid = platform === P.ANDROID || platform === P.PIXEL;
  const uniqueFilters = useMemo(() => {
    if (!enabled) return [] as string[];
    const seen = new Set<string>();
    const out: string[] = [];
    for (const { filter } of sites) {
      const trimmed = filter.trim();
      if (trimmed && !seen.has(trimmed)) {
        seen.add(trimmed);
        out.push(trimmed);
      }
    }
    return out;
  }, [enabled, sites]);
  const queries = useMemo(
    () =>
      uniqueFilters.map((f) => {
        const filter = combineAipFiltersWithParentheses(baseFilter, f);
        return {
          ...((isAndroid
            ? c.CountAndroidDevices?.query(
                rpc.CountAndroidDevicesRequest.fromPartial({ filter }),
              )
            : c.CountDevices?.query(
                rpc.CountDevicesRequest.fromPartial({ filter, platform }),
              )) ?? {
            queryKey: ['SiteBrokenCount', platform, baseFilter, f],
            queryFn: async () => null,
          }),
          enabled,
        };
      }),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [baseFilter, enabled, isAndroid, platform, uniqueFilters],
  );
  type Res = readonly {
    data?: Partial<
      rpc.CountAndroidDevicesResponse & rpc.CountDevicesResponse
    > | null;
  }[];
  const combineCounts = useCallback(
    (res: Res) => {
      const byFilter = new Map<string, number | null>();
      uniqueFilters.forEach((f, i) => {
        const d = res[i]?.data;
        const cnt = isAndroid
          ? d?.healthCategoryNeedManualRepair?.total
          : d?.deviceState?.needManualRepair;
        byFilter.set(f, d ? (cnt ?? 0) : null);
      });
      return Object.fromEntries(
        sites.map(({ id, filter }) => {
          const trimmed = filter.trim();
          if (!enabled || !trimmed) return [id, null];
          return [id, byFilter.get(trimmed) ?? null];
        }),
      );
    },
    [enabled, isAndroid, sites, uniqueFilters],
  );
  return useQueries({ queries, combine: combineCounts });
}
