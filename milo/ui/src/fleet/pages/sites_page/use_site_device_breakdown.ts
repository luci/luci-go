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
import { useCallback, useMemo } from 'react';

import { platformToURL } from '@/fleet/constants/paths';
import { useFleetConsoleClient } from '@/fleet/hooks/prpc_clients';
import { useSyncedSearchParams } from '@/generic_libs/hooks/synced_search_params';
import {
  CountAndroidDevicesRequest,
  CountBrowserDevicesRequest,
  CountDevicesRequest,
  CountRecord,
  Platform,
  PlatformDeviceFilter,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import * as bh from './site_breakdown_helpers';

export const BREAKDOWN_PAGE_SIZE = 1000;
export const BREAKDOWN_MAX_PAGES = 5;

interface UseSiteDeviceBreakdownResult {
  readonly rows: readonly bh.SiteBreakdownRow[];
  readonly isTruncated: boolean;
  readonly isLoading: boolean;
  readonly isError: boolean;
  readonly error: unknown;
  readonly refetch: () => void;
}

export function useSiteBreakdownUrlState(
  platformFilters: readonly PlatformDeviceFilter[] | undefined,
) {
  const [params, setParams] = useSyncedSearchParams();
  const activePlatform = bh.resolveBreakdownPlatform(
    platformFilters,
    params.get('platform'),
  );
  const activeDimension =
    activePlatform !== null
      ? bh.resolveBreakdownDimension(activePlatform, params.get('groupBy'))
      : null;

  const selectPlatform = useCallback(
    (next: Platform) => {
      if (next === activePlatform) return;
      const slug = bh.getPlatformBreakdownConfig(next)
        ? platformToURL(next)
        : undefined;
      setParams((prev) => {
        const u = new URLSearchParams(prev);
        if (slug) u.set('platform', slug);
        else u.delete('platform');
        u.delete('groupBy');
        return u;
      });
    },
    [activePlatform, setParams],
  );

  const selectDimension = useCallback(
    (id: string) => {
      if (id === activeDimension?.id) return;
      setParams((prev) => {
        const u = new URLSearchParams(prev);
        u.set('groupBy', id);
        return u;
      });
    },
    [activeDimension?.id, setParams],
  );

  return useMemo(
    () => ({
      activePlatform,
      activeDimension,
      selectPlatform,
      selectDimension,
    }),
    [activeDimension, activePlatform, selectDimension, selectPlatform],
  );
}

export function useSiteDeviceBreakdown(
  platform: Platform | null,
  siteFilter: string,
  dimension: bh.BreakdownDimensionSpec | null,
  platformTotal: number | null,
): UseSiteDeviceBreakdownResult {
  const client = useFleetConsoleClient();
  const cfg =
    platform !== null ? bh.getPlatformBreakdownConfig(platform) : undefined;
  const filter =
    platform !== null ? bh.buildBreakdownQueryFilter(platform, siteFilter) : '';
  const groupBy = useMemo(
    () =>
      !dimension || !cfg
        ? []
        : cfg.stateGroupByKey
          ? [dimension.groupByKey, cfg.stateGroupByKey]
          : [dimension.groupByKey],
    [cfg, dimension],
  );
  const enabled = Boolean(
    platform !== null && cfg && dimension && filter && groupBy.length > 0,
  );

  const query = useQuery({
    queryKey: ['SiteDeviceBreakdown', platform, filter, groupBy.join('|')],
    enabled,
    queryFn: async ({ signal }) => {
      const records: CountRecord[] = [];
      let pageToken = '';
      let isTruncated = false;
      let responseTotal: number | null = null;
      for (let page = 0; page < BREAKDOWN_MAX_PAGES; page += 1) {
        if (signal?.aborted) break;
        const pageParams = {
          filter,
          groupBy,
          pageSize: BREAKDOWN_PAGE_SIZE,
          pageToken,
        };
        let pageRecords: readonly CountRecord[] = [];
        let nextPageToken = '';
        if (platform === Platform.CHROMEOS) {
          const res = await client.CountDevices(
            CountDevicesRequest.fromPartial({
              ...pageParams,
              platform: Platform.CHROMEOS,
            }),
          );
          if (page === 0) responseTotal = res.total;
          pageRecords = res.records ?? [];
          nextPageToken = res.nextPageToken ?? '';
        } else if (
          platform === Platform.ANDROID ||
          platform === Platform.PIXEL
        ) {
          const res = await client.CountAndroidDevices(
            CountAndroidDevicesRequest.fromPartial(pageParams),
          );
          if (page === 0) responseTotal = res.totalDevices;
          pageRecords = res.records ?? [];
          nextPageToken = res.nextPageToken ?? '';
        } else if (platform === Platform.CHROMIUM) {
          const res = await client.CountBrowserDevices(
            CountBrowserDevicesRequest.fromPartial(pageParams),
          );
          if (page === 0) responseTotal = res.total;
          pageRecords = res.records ?? [];
          nextPageToken = res.nextPageToken ?? '';
        } else {
          break;
        }
        if (signal?.aborted) break;
        records.push(...pageRecords);
        pageToken = nextPageToken;
        if (!pageToken) break;
        if (page === BREAKDOWN_MAX_PAGES - 1) isTruncated = true;
      }
      return { records, isTruncated, responseTotal };
    },
  });

  const { data, error, isError, isLoading, refetch: queryRefetch } = query;
  const rows = useMemo(
    () =>
      !enabled || platform === null || !dimension || !data
        ? []
        : bh.aggregateBreakdownRecords(
            platform,
            dimension,
            siteFilter,
            data.records,
            platformTotal,
            {
              responseTotal: data.responseTotal,
              isTruncated: data.isTruncated,
            },
          ),
    [data, dimension, enabled, platform, platformTotal, siteFilter],
  );
  const refetch = useCallback(() => {
    void queryRefetch();
  }, [queryRefetch]);
  const isTruncated = Boolean(data?.isTruncated);
  const effectiveLoading = enabled && isLoading;
  const effectiveError = enabled && isError;

  return useMemo(
    () => ({
      rows,
      isTruncated,
      isLoading: effectiveLoading,
      isError: effectiveError,
      error,
      refetch,
    }),
    [effectiveError, effectiveLoading, error, isTruncated, refetch, rows],
  );
}
