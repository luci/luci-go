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
import {
  retryUnlessNotFoundOrForbidden,
  toResourcePath,
} from '@/crystal_ball/utils';
import {
  CreateDashboardStateRequest,
  DashboardState,
  DashboardStateOperationMetadata,
  DeleteDashboardStateRequest,
  GenerateDashboardStateRequest,
  GenerateDashboardStateResponse,
  GetDashboardStateRequest,
  GetDashboardStateRevisionRequest,
  ListDashboardStateRevisionsRequest,
  ListDashboardStateRevisionsResponse,
  ListDashboardStatesRequest,
  ListDashboardStatesResponse,
  RollbackDashboardStateRequest,
  StarDashboardRequest,
  SummarizeDashboardStateRequest,
  SummarizeDashboardStateResponse,
  SummarizeDashboardWidgetRequest,
  SummarizeDashboardWidgetResponse,
  UndeleteDashboardStateRequest,
  UnstarDashboardRequest,
  UpdateDashboardStateRequest,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';
import { Operation } from '@/proto/google/longrunning/operations.pb';

/**
 * Returns the query key prefix for ListDashboardStates.
 * Useful for cache invalidation.
 */
export const listDashboardStatesQueryKey = () => [
  'gapi',
  'GET',
  `${BASE_PATH}/dashboardStates`,
];

/**
 * Returns the query key prefix for GetDashboardState.
 * Useful for cache invalidation.
 */
export const getDashboardStateQueryKey = (name: string) => [
  'gapi',
  'GET',
  `${BASE_PATH}/${toResourcePath(name)}`,
];

/**
 * A strictly typed version of Operation where the loosely
 * typed `response` field is explicitly cast to `DashboardState`
 * and metadata is cast to `DashboardStateOperationMetadata`.
 */
export interface TypedDashboardStateOperation
  extends Omit<Operation, 'response' | 'metadata'> {
  response?: DashboardState;
  metadata?: DashboardStateOperationMetadata;
}

/**
 * Hook for CreateDashboardState.
 * @param options - Optional mutation options.
 * @returns A Long Running Operation mutation result.
 */
export const useCreateDashboardState = (
  options?: UseMutationOptions<
    TypedDashboardStateOperation,
    Error,
    CreateDashboardStateRequest
  >,
): UseMutationResult<
  TypedDashboardStateOperation,
  Error,
  CreateDashboardStateRequest
> => {
  return useGapiMutation<
    CreateDashboardStateRequest,
    TypedDashboardStateOperation
  >(
    (request) => ({
      path: `${BASE_PATH}/dashboardStates`,
      method: 'POST',
      body: request.dashboardState,
      params: {
        dashboardStateId: request.dashboardStateId,
        validateOnly: request.validateOnly,
        requestId: request.requestId,
      },
    }),
    options,
  );
};

/**
 * Hook for GetDashboardState.
 *
 * 403 and 404 responses (no access to a private dashboard, or a dashboard
 * that does not exist) are not retried, so the error is shown right away.
 * Pass `retry` in `options` to override this.
 * @param request - The get request payload.
 * @param options - Optional query options.
 * @returns The DashboardState.
 */
export const useGetDashboardState = (
  request: GetDashboardStateRequest,
  options?: WrapperQueryOptions<DashboardState | undefined>,
): UseQueryResult<DashboardState | undefined> => {
  return useGapiQuery<DashboardState | undefined>(
    {
      path: `${BASE_PATH}/${toResourcePath(request.name)}`,
      method: 'GET',
    },
    { retry: retryUnlessNotFoundOrForbidden, ...options },
  );
};

/**
 * Hook for ListDashboardStates.
 * @param request - The list request payload.
 * @param options - Optional query options.
 * @returns A list of DashboardStates.
 */
export const useListDashboardStates = (
  request: ListDashboardStatesRequest,
  options?: WrapperQueryOptions<ListDashboardStatesResponse>,
): UseQueryResult<ListDashboardStatesResponse> => {
  return useGapiQuery<ListDashboardStatesResponse>(
    {
      path: `${BASE_PATH}/dashboardStates`,
      method: 'GET',
      params: request,
    },
    options,
  );
};

/**
 * Hook for ListDashboardStates (infinite query version).
 * @param request - The list request payload without pageToken.
 * @param options - Optional query options.
 * @returns An infinite query result for DashboardStates.
 */
export const useListDashboardStatesInfinite = (
  request: Omit<ListDashboardStatesRequest, 'pageToken'>,
  options?: WrapperInfiniteQueryOptions<ListDashboardStatesResponse>,
) => {
  return useInfiniteGapiQuery<ListDashboardStatesResponse>(
    {
      path: `${BASE_PATH}/dashboardStates`,
      method: 'GET',
      params: request,
    },
    options,
  );
};

/**
 * Hook for UpdateDashboardState.
 * @param request - The update request payload.
 * @param options - Optional query options.
 * @returns A Long Running Operation.
 */
export const useUpdateDashboardState = (
  options?: UseMutationOptions<
    TypedDashboardStateOperation,
    Error,
    UpdateDashboardStateRequest
  >,
): UseMutationResult<
  TypedDashboardStateOperation,
  Error,
  UpdateDashboardStateRequest
> => {
  return useGapiMutation<
    UpdateDashboardStateRequest,
    TypedDashboardStateOperation
  >(
    (request) => ({
      path: `${BASE_PATH}/${toResourcePath(request.dashboardState?.name ?? '')}`,
      method: 'PATCH',
      body: request.dashboardState,
      params: {
        updateMask: request.updateMask?.join(','),
        validateOnly: request.validateOnly,
        requestId: request.requestId,
      },
    }),
    options,
  );
};

/**
 * Hook for DeleteDashboardState.
 * @param options - Optional query options.
 * @returns A Long Running Operation.
 */
export const useDeleteDashboardState = (
  options?: UseMutationOptions<
    TypedDashboardStateOperation,
    Error,
    DeleteDashboardStateRequest
  >,
): UseMutationResult<
  TypedDashboardStateOperation,
  Error,
  DeleteDashboardStateRequest
> => {
  return useGapiMutation<
    DeleteDashboardStateRequest,
    TypedDashboardStateOperation
  >(
    (request) => ({
      path: `${BASE_PATH}/${toResourcePath(request.name)}`,
      method: 'DELETE',
      params: {
        etag: request.etag,
        validateOnly: request.validateOnly,
        allowMissing: request.allowMissing,
        requestId: request.requestId,
      },
    }),
    options,
  );
};

/**
 * Hook for UndeleteDashboardState.
 * @param options - Optional mutation options.
 * @returns A mutation hook to undelete a dashboard state.
 */
export const useUndeleteDashboardState = (
  options?: UseMutationOptions<
    TypedDashboardStateOperation,
    Error,
    UndeleteDashboardStateRequest
  >,
): UseMutationResult<
  TypedDashboardStateOperation,
  Error,
  UndeleteDashboardStateRequest
> => {
  return useGapiMutation<
    UndeleteDashboardStateRequest,
    TypedDashboardStateOperation
  >(
    (request) => ({
      path: `${BASE_PATH}/${toResourcePath(request.name)}:undelete`,
      method: 'POST',
      body: {
        etag: request.etag,
        validateOnly: request.validateOnly,
        requestId: request.requestId,
      },
      params: {},
    }),
    options,
  );
};

/**
 * Hook for ListDashboardStateRevisions.
 * @param request - The list revisions request payload.
 * @param options - Optional query options.
 * @returns A list of DashboardState revisions.
 */
export const useListDashboardStateRevisions = (
  request: ListDashboardStateRevisionsRequest,
  options?: WrapperQueryOptions<ListDashboardStateRevisionsResponse>,
): UseQueryResult<ListDashboardStateRevisionsResponse> => {
  return useGapiQuery<ListDashboardStateRevisionsResponse>(
    {
      path: `${BASE_PATH}/${toResourcePath(request.name)}/revisions`,
      method: 'GET',
      params: {
        pageSize: request.pageSize,
        pageToken: request.pageToken,
      },
    },
    options,
  );
};

/**
 * Hook for GetDashboardStateRevision.
 * @param request - The get revision request payload.
 * @param options - Optional query options.
 * @returns The DashboardState representing the revision.
 */
export const useGetDashboardStateRevision = (
  request: GetDashboardStateRevisionRequest,
  options?: WrapperQueryOptions<DashboardState>,
): UseQueryResult<DashboardState> => {
  return useGapiQuery<DashboardState>(
    {
      path: `${BASE_PATH}/${toResourcePath(request.name)}`,
      method: 'GET',
    },
    options,
  );
};

/**
 * Hook for RollbackDashboardState.
 * Rolls a DashboardState back to a previous revision, creating a new revision
 * in its history.
 * @param options - Optional mutation options.
 * @returns A mutation hook to roll back a dashboard state. Resolves to the
 *   DashboardState after rollback.
 */
export const useRollbackDashboardState = (
  options?: UseMutationOptions<
    DashboardState,
    Error,
    RollbackDashboardStateRequest
  >,
): UseMutationResult<DashboardState, Error, RollbackDashboardStateRequest> => {
  return useGapiMutation<RollbackDashboardStateRequest, DashboardState>(
    (request) => ({
      path: `${BASE_PATH}/${toResourcePath(request.name)}:rollback`,
      method: 'POST',
      body: {
        etag: request.etag,
        revisionId: request.revisionId,
        validateOnly: request.validateOnly,
      },
      params: {},
    }),
    options,
  );
};

/**
 * Hook for GenerateDashboardState.
 * @param options - Optional mutation options.
 * @returns A mutation result to generate a dashboard state.
 */
export const useGenerateDashboardState = (
  options?: UseMutationOptions<
    GenerateDashboardStateResponse,
    Error,
    GenerateDashboardStateRequest
  >,
): UseMutationResult<
  GenerateDashboardStateResponse,
  Error,
  GenerateDashboardStateRequest
> => {
  return useGapiMutation<
    GenerateDashboardStateRequest,
    GenerateDashboardStateResponse
  >(
    (request) => ({
      path: `${BASE_PATH}:generateDashboardState`,
      method: 'POST',
      body: request,
    }),
    options,
  );
};

/**
 * Hook for StarDashboard.
 * @param options - Optional mutation options.
 * @returns A mutation hook to star a dashboard state.
 */
export const useStarDashboardState = (
  options?: UseMutationOptions<DashboardState, Error, StarDashboardRequest>,
): UseMutationResult<DashboardState, Error, StarDashboardRequest> => {
  return useGapiMutation<StarDashboardRequest, DashboardState>(
    (request) => ({
      path: `${BASE_PATH}/${toResourcePath(request.name)}:star`,
      method: 'POST',
      body: {},
    }),
    options,
  );
};

/**
 * Hook for UnstarDashboard.
 * @param options - Optional mutation options.
 * @returns A mutation hook to unstar a dashboard state.
 */
export const useUnstarDashboardState = (
  options?: UseMutationOptions<DashboardState, Error, UnstarDashboardRequest>,
): UseMutationResult<DashboardState, Error, UnstarDashboardRequest> => {
  return useGapiMutation<UnstarDashboardRequest, DashboardState>(
    (request) => ({
      path: `${BASE_PATH}/${toResourcePath(request.name)}:unstar`,
      method: 'POST',
      body: {},
    }),
    options,
  );
};

/**
 * Hook for SummarizeDashboardState.
 * @param options - Optional mutation options.
 * @returns A mutation result to summarize a dashboard state.
 */
export const useSummarizeDashboardState = (
  options?: UseMutationOptions<
    SummarizeDashboardStateResponse,
    Error,
    SummarizeDashboardStateRequest
  >,
): UseMutationResult<
  SummarizeDashboardStateResponse,
  Error,
  SummarizeDashboardStateRequest
> => {
  return useGapiMutation<
    SummarizeDashboardStateRequest,
    SummarizeDashboardStateResponse
  >((request) => {
    const { name, ...body } = request;
    return {
      path: name
        ? `${BASE_PATH}/${toResourcePath(name)}:summarize`
        : `${BASE_PATH}:summarizeDashboardState`,
      method: 'POST',
      body,
    };
  }, options);
};

/**
 * Hook for SummarizeDashboardWidget.
 * @param options - Optional mutation options.
 * @returns A mutation result to summarize a dashboard widget.
 */
export const useSummarizeDashboardWidget = (
  options?: UseMutationOptions<
    SummarizeDashboardWidgetResponse,
    Error,
    SummarizeDashboardWidgetRequest
  >,
): UseMutationResult<
  SummarizeDashboardWidgetResponse,
  Error,
  SummarizeDashboardWidgetRequest
> => {
  return useGapiMutation<
    SummarizeDashboardWidgetRequest,
    SummarizeDashboardWidgetResponse
  >((request) => {
    const { name, ...body } = request;
    return {
      path: name
        ? `${BASE_PATH}/${toResourcePath(name)}:summarizeDashboardWidget`
        : `${BASE_PATH}:summarizeDashboardWidget`,
      method: 'POST',
      body,
    };
  }, options);
};
