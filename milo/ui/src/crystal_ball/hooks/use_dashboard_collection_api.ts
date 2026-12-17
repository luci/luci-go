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
  UseMutationOptions,
  UseMutationResult,
  UseQueryResult,
} from '@tanstack/react-query';

import {
  useGapiMutation,
  useGapiQuery,
  useInfiniteGapiQuery,
} from '@/common/hooks/gapi_query/gapi_query';
import {
  WrapperInfiniteQueryOptions,
  WrapperQueryOptions,
} from '@/common/types/query_wrapper_options';
import { API_V1_BASE_PATH as BASE_PATH } from '@/crystal_ball/constants';
import { toResourcePath } from '@/crystal_ball/utils';
import {
  CreateDashboardCollectionRequest,
  DashboardCollection,
  DashboardCollectionOperationMetadata,
  DeleteDashboardCollectionRequest,
  GetDashboardCollectionRequest,
  ListDashboardCollectionsRequest,
  ListDashboardCollectionsResponse,
  UndeleteDashboardCollectionRequest,
  UpdateDashboardCollectionRequest,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';
import { Operation } from '@/proto/google/longrunning/operations.pb';

/**
 * Returns the query key prefix for ListDashboardCollections.
 * Useful for cache invalidation.
 */
export const listDashboardCollectionsQueryKey = () => [
  'gapi',
  'GET',
  `${BASE_PATH}/dashboardCollections`,
];

/**
 * Returns the query key prefix for GetDashboardCollection.
 * Useful for cache invalidation.
 */
export const getDashboardCollectionQueryKey = (name: string) => [
  'gapi',
  'GET',
  `${BASE_PATH}/${toResourcePath(name)}`,
];

/**
 * A strictly typed version of Operation where the loosely typed `response`
 * field is narrowed to `DashboardCollection` and `metadata` is narrowed to
 * `DashboardCollectionOperationMetadata`.
 */
export interface TypedDashboardCollectionOperation
  extends Omit<Operation, 'metadata' | 'response'> {
  metadata?: DashboardCollectionOperationMetadata;
  response?: DashboardCollection;
}

/**
 * Hook for CreateDashboardCollection.
 * @param options - Optional mutation options.
 * @returns A Long Running Operation mutation result.
 */
export const useCreateDashboardCollection = (
  options?: UseMutationOptions<
    TypedDashboardCollectionOperation,
    Error,
    CreateDashboardCollectionRequest
  >,
): UseMutationResult<
  TypedDashboardCollectionOperation,
  Error,
  CreateDashboardCollectionRequest
> => {
  return useGapiMutation<
    CreateDashboardCollectionRequest,
    TypedDashboardCollectionOperation
  >(
    (request) => ({
      body: request.dashboardCollection,
      method: 'POST',
      params: {
        dashboardCollectionId: request.dashboardCollectionId,
        requestId: request.requestId,
        validateOnly: request.validateOnly,
      },
      path: `${BASE_PATH}/dashboardCollections`,
    }),
    options,
  );
};

/**
 * Hook for GetDashboardCollection.
 * @param request - The get request payload.
 * @param options - Optional query options.
 * @returns The DashboardCollection.
 */
export const useGetDashboardCollection = (
  request: GetDashboardCollectionRequest,
  options?: WrapperQueryOptions<DashboardCollection | undefined>,
): UseQueryResult<DashboardCollection | undefined> => {
  return useGapiQuery<DashboardCollection | undefined>(
    {
      method: 'GET',
      path: `${BASE_PATH}/${toResourcePath(request.name)}`,
    },
    options,
  );
};

/**
 * Hook for ListDashboardCollections.
 * @param request - The list request payload.
 * @param options - Optional query options.
 * @returns A page of DashboardCollections created by the caller.
 */
export const useListDashboardCollections = (
  request: ListDashboardCollectionsRequest,
  options?: WrapperQueryOptions<ListDashboardCollectionsResponse>,
): UseQueryResult<ListDashboardCollectionsResponse> => {
  return useGapiQuery<ListDashboardCollectionsResponse>(
    {
      method: 'GET',
      params: request,
      path: `${BASE_PATH}/dashboardCollections`,
    },
    options,
  );
};

/**
 * Hook for ListDashboardCollections (infinite query version).
 * @param request - The list request payload without pageToken.
 * @param options - Optional query options.
 * @returns An infinite query result for DashboardCollections.
 */
export const useListDashboardCollectionsInfinite = (
  request: Omit<ListDashboardCollectionsRequest, 'pageToken'>,
  options?: WrapperInfiniteQueryOptions<ListDashboardCollectionsResponse>,
) => {
  return useInfiniteGapiQuery<ListDashboardCollectionsResponse>(
    {
      method: 'GET',
      params: request,
      path: `${BASE_PATH}/dashboardCollections`,
    },
    options,
  );
};

/**
 * Hook for UpdateDashboardCollection.
 * @param options - Optional mutation options.
 * @returns A Long Running Operation mutation result.
 */
export const useUpdateDashboardCollection = (
  options?: UseMutationOptions<
    TypedDashboardCollectionOperation,
    Error,
    UpdateDashboardCollectionRequest
  >,
): UseMutationResult<
  TypedDashboardCollectionOperation,
  Error,
  UpdateDashboardCollectionRequest
> => {
  return useGapiMutation<
    UpdateDashboardCollectionRequest,
    TypedDashboardCollectionOperation
  >(
    (request) => ({
      body: request.dashboardCollection,
      method: 'PATCH',
      params: {
        allowMissing: request.allowMissing,
        requestId: request.requestId,
        updateMask: request.updateMask?.join(','),
        validateOnly: request.validateOnly,
      },
      path: `${BASE_PATH}/${toResourcePath(request.dashboardCollection?.name ?? '')}`,
    }),
    options,
  );
};

/**
 * Hook for DeleteDashboardCollection.
 * @param options - Optional mutation options.
 * @returns A Long Running Operation mutation result.
 */
export const useDeleteDashboardCollection = (
  options?: UseMutationOptions<
    TypedDashboardCollectionOperation,
    Error,
    DeleteDashboardCollectionRequest
  >,
): UseMutationResult<
  TypedDashboardCollectionOperation,
  Error,
  DeleteDashboardCollectionRequest
> => {
  return useGapiMutation<
    DeleteDashboardCollectionRequest,
    TypedDashboardCollectionOperation
  >(
    (request) => ({
      method: 'DELETE',
      params: {
        etag: request.etag,
        requestId: request.requestId,
        validateOnly: request.validateOnly,
      },
      path: `${BASE_PATH}/${toResourcePath(request.name)}`,
    }),
    options,
  );
};

/**
 * Hook for UndeleteDashboardCollection.
 * @param options - Optional mutation options.
 * @returns A Long Running Operation mutation result.
 */
export const useUndeleteDashboardCollection = (
  options?: UseMutationOptions<
    TypedDashboardCollectionOperation,
    Error,
    UndeleteDashboardCollectionRequest
  >,
): UseMutationResult<
  TypedDashboardCollectionOperation,
  Error,
  UndeleteDashboardCollectionRequest
> => {
  return useGapiMutation<
    UndeleteDashboardCollectionRequest,
    TypedDashboardCollectionOperation
  >(
    (request) => ({
      body: {
        etag: request.etag,
        requestId: request.requestId,
        validateOnly: request.validateOnly,
      },
      method: 'POST',
      params: {},
      path: `${BASE_PATH}/${toResourcePath(request.name)}:undelete`,
    }),
    options,
  );
};
