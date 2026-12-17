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

import { UseQueryResult, QueryKey } from '@tanstack/react-query';

import { useGapiQuery } from '@/common/hooks/gapi_query/gapi_query';
import { WrapperQueryOptions } from '@/common/types/query_wrapper_options';
import { API_V1_BASE_PATH as BASE_PATH } from '@/crystal_ball/constants';
import { normalizeRequestFilters, toResourcePath } from '@/crystal_ball/utils';
import {
  FetchDashboardWidgetDataRequest,
  FetchDashboardWidgetDataResponse,
  FetchWidgetRawSamplesRequest,
  FetchWidgetRawSamplesResponse,
  PerfDashboardContent,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

function hasDashboardContent(
  obj: unknown,
): obj is { dashboardContent?: PerfDashboardContent } {
  return typeof obj === 'object' && obj !== null && 'dashboardContent' in obj;
}

const defaultQueryKeyHashFn = (queryKey: QueryKey) => {
  const prefix = queryKey[0];
  const method = queryKey[1];
  const path = queryKey[2];
  const params = queryKey[3];
  const body = queryKey[4];

  if (hasDashboardContent(body)) {
    const normalizedBody = normalizeRequestFilters(body);
    return JSON.stringify([prefix, method, path, params, normalizedBody]);
  }
  return JSON.stringify(queryKey);
};

/**
 * Hook for FetchDashboardWidgetData.
 * Uses a stub REST path as the exact service endpoint mapping is unknown.
 *
 * Window focus refetching is disabled by default. A single widget request can
 * fan out into many backend F1 queries, so refetching every widget on the
 * dashboard whenever the tab regains focus creates large load bursts for data
 * that rarely changes in that time. Callers can still opt in via `options`.
 * @param request - The fetch request payload containing widget and data spec.
 * @param options - Optional query options.
 * @returns The dashboard widget data response.
 */
export const useFetchDashboardWidgetData = (
  request: FetchDashboardWidgetDataRequest,
  options?: WrapperQueryOptions<FetchDashboardWidgetDataResponse>,
): UseQueryResult<FetchDashboardWidgetDataResponse> => {
  const path = request.name
    ? `${BASE_PATH}/${toResourcePath(request.name)}:fetchDashboardWidgetData`
    : `${BASE_PATH}/dashboardStates:fetchDashboardWidgetData`;

  const { name: _name, ...body } = request;

  return useGapiQuery<FetchDashboardWidgetDataResponse>(
    {
      path,
      method: 'POST',
      body,
    },
    {
      refetchOnWindowFocus: false,
      ...options,
      queryKeyHashFn: options?.queryKeyHashFn ?? defaultQueryKeyHashFn,
    },
  );
};

/**
 * Hook for FetchWidgetRawSamples.
 * @param request - The fetch request payload containing widget and selection context.
 * @param options - Optional query options.
 * @returns The raw samples response.
 */
export const useFetchWidgetRawSamples = (
  request: FetchWidgetRawSamplesRequest,
  options?: WrapperQueryOptions<FetchWidgetRawSamplesResponse>,
): UseQueryResult<FetchWidgetRawSamplesResponse> => {
  const path = request.name
    ? `${BASE_PATH}/${toResourcePath(request.name)}:fetchWidgetRawSamples`
    : `${BASE_PATH}/dashboardStates:fetchWidgetRawSamples`;

  const { name: _name, ...body } = request;

  return useGapiQuery<FetchWidgetRawSamplesResponse>(
    {
      path,
      method: 'POST',
      body,
    },
    {
      ...options,
      queryKeyHashFn: options?.queryKeyHashFn ?? defaultQueryKeyHashFn,
    },
  );
};
