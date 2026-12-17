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

import { renderHook, waitFor } from '@testing-library/react';

import * as gapiQueryHooks from '@/common/hooks/gapi_query/gapi_query';
import { API_V1_BASE_PATH as BASE_PATH } from '@/crystal_ball/constants';
import {
  getDashboardCollectionQueryKey,
  listDashboardCollectionsQueryKey,
  TypedDashboardCollectionOperation,
  useCreateDashboardCollection,
  useDeleteDashboardCollection,
  useGetDashboardCollection,
  useListDashboardCollections,
  useListDashboardCollectionsInfinite,
  useUndeleteDashboardCollection,
  useUpdateDashboardCollection,
} from '@/crystal_ball/hooks';
import {
  createMockInfiniteQueryResult,
  createMockMutationResult,
  createMockQueryResult,
} from '@/crystal_ball/tests';
import {
  CreateDashboardCollectionRequest,
  DashboardCollection,
  DeleteDashboardCollectionRequest,
  GetDashboardCollectionRequest,
  ListDashboardCollectionsRequest,
  UndeleteDashboardCollectionRequest,
  UpdateDashboardCollectionRequest,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

jest.mock('@/common/hooks/gapi_query/gapi_query', () => ({
  useGapiMutation: jest.fn(),
  useGapiQuery: jest.fn(),
  useInfiniteGapiQuery: jest.fn(),
}));

const mockedUseGapiQuery = jest.mocked(gapiQueryHooks.useGapiQuery);
const mockedUseInfiniteGapiQuery = jest.mocked(
  gapiQueryHooks.useInfiniteGapiQuery,
);
const mockedUseGapiMutation = jest.mocked(gapiQueryHooks.useGapiMutation);

describe('use_dashboard_collection_api', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  const sampleCollection: DashboardCollection = DashboardCollection.fromPartial(
    {
      collectionContent: {
        tabs: [
          {
            dashboardState: 'dashboardStates/dash-1',
            displayName: 'Overview',
          },
        ],
      },
      description: 'Test collection description',
      displayName: 'Test Collection',
      etag: 'W/"1"',
      name: 'dashboardCollections/test-collection',
      publiclyViewable: true,
    },
  );

  const sampleOperation: TypedDashboardCollectionOperation = {
    done: true,
    name: 'operations/dashboardCollections/test-collection',
    response: sampleCollection,
  };

  describe('query keys', () => {
    it('returns listDashboardCollections query key prefix', () => {
      expect(listDashboardCollectionsQueryKey()).toEqual([
        'gapi',
        'GET',
        `${BASE_PATH}/dashboardCollections`,
      ]);
    });

    it('returns getDashboardCollection query key prefix', () => {
      expect(
        getDashboardCollectionQueryKey('dashboardCollections/test-collection'),
      ).toEqual([
        'gapi',
        'GET',
        `${BASE_PATH}/dashboardCollections/test-collection`,
      ]);
    });
  });

  describe('useCreateDashboardCollection', () => {
    const request = CreateDashboardCollectionRequest.fromPartial({
      dashboardCollection: sampleCollection,
      dashboardCollectionId: 'new-collection',
      requestId: 'req-create',
      validateOnly: true,
    });

    it('calls useGapiMutation with expected request payload', () => {
      mockedUseGapiMutation.mockReturnValue(
        createMockMutationResult({
          mutateAsync: jest.fn().mockResolvedValue(sampleOperation),
        }),
      );

      renderHook(() => useCreateDashboardCollection(), {
        wrapper: FakeContextProvider,
      });

      expect(mockedUseGapiMutation).toHaveBeenCalledTimes(1);
      const requestBuilder = mockedUseGapiMutation.mock.calls[0][0];
      expect(requestBuilder(request)).toEqual({
        body: request.dashboardCollection,
        method: 'POST',
        params: {
          dashboardCollectionId: 'new-collection',
          requestId: 'req-create',
          validateOnly: true,
        },
        path: `${BASE_PATH}/dashboardCollections`,
      });
    });

    it('passes through mutation options', () => {
      mockedUseGapiMutation.mockReturnValue(
        createMockMutationResult({
          mutateAsync: jest.fn().mockResolvedValue(sampleOperation),
        }),
      );
      const options = { mutationKey: ['create-collection'] };

      renderHook(() => useCreateDashboardCollection(options), {
        wrapper: FakeContextProvider,
      });

      expect(mockedUseGapiMutation).toHaveBeenCalledWith(
        expect.any(Function),
        options,
      );
    });
  });

  describe('useGetDashboardCollection', () => {
    const request = GetDashboardCollectionRequest.fromPartial({
      name: 'dashboardCollections/test-collection',
    });

    it('calls useGapiQuery with expected arguments', () => {
      mockedUseGapiQuery.mockReturnValue(
        createMockQueryResult(sampleCollection),
      );

      renderHook(() => useGetDashboardCollection(request), {
        wrapper: FakeContextProvider,
      });

      expect(mockedUseGapiQuery).toHaveBeenCalledTimes(1);
      expect(mockedUseGapiQuery).toHaveBeenCalledWith(
        {
          method: 'GET',
          path: `${BASE_PATH}/${request.name}`,
        },
        undefined,
      );
    });

    it('returns the mocked DashboardCollection and passes options', async () => {
      mockedUseGapiQuery.mockReturnValue(
        createMockQueryResult(sampleCollection),
      );
      const options = { enabled: true };

      const { result } = renderHook(
        () => useGetDashboardCollection(request, options),
        {
          wrapper: FakeContextProvider,
        },
      );

      await waitFor(() => expect(result.current.isSuccess).toBe(true));
      expect(result.current.data).toEqual(sampleCollection);
      expect(mockedUseGapiQuery).toHaveBeenCalledWith(
        expect.any(Object),
        options,
      );
    });
  });

  describe('useListDashboardCollections', () => {
    const request = ListDashboardCollectionsRequest.fromPartial({
      filter: 'display_name : "*Test*"',
      pageSize: 20,
      showDeleted: false,
    });

    it('calls useGapiQuery with expected arguments', () => {
      mockedUseGapiQuery.mockReturnValue(
        createMockQueryResult({
          dashboardCollections: [sampleCollection],
          nextPageToken: '',
          totalSize: 1,
        }),
      );

      renderHook(() => useListDashboardCollections(request), {
        wrapper: FakeContextProvider,
      });

      expect(mockedUseGapiQuery).toHaveBeenCalledTimes(1);
      expect(mockedUseGapiQuery).toHaveBeenCalledWith(
        {
          method: 'GET',
          params: request,
          path: `${BASE_PATH}/dashboardCollections`,
        },
        undefined,
      );
    });
  });

  describe('useListDashboardCollectionsInfinite', () => {
    const request = {
      filter: 'publicly_viewable = true',
      pageSize: 20,
      showDeleted: false,
    };

    it('calls useInfiniteGapiQuery with expected arguments', () => {
      mockedUseInfiniteGapiQuery.mockReturnValue(
        createMockInfiniteQueryResult({
          pageParams: [],
          pages: [
            {
              dashboardCollections: [sampleCollection],
              nextPageToken: '',
              totalSize: 1,
            },
          ],
        }),
      );

      renderHook(() => useListDashboardCollectionsInfinite(request), {
        wrapper: FakeContextProvider,
      });

      expect(mockedUseInfiniteGapiQuery).toHaveBeenCalledTimes(1);
      expect(mockedUseInfiniteGapiQuery).toHaveBeenCalledWith(
        {
          method: 'GET',
          params: request,
          path: `${BASE_PATH}/dashboardCollections`,
        },
        undefined,
      );
    });

    it('passes through infinite query options', () => {
      mockedUseInfiniteGapiQuery.mockReturnValue(
        createMockInfiniteQueryResult({ pageParams: [], pages: [] }),
      );
      const options = { gcTime: 50000 };

      renderHook(() => useListDashboardCollectionsInfinite(request, options), {
        wrapper: FakeContextProvider,
      });

      expect(mockedUseInfiniteGapiQuery).toHaveBeenCalledWith(
        expect.any(Object),
        options,
      );
    });
  });

  describe('useUpdateDashboardCollection', () => {
    const request = UpdateDashboardCollectionRequest.fromPartial({
      allowMissing: true,
      dashboardCollection: sampleCollection,
      requestId: 'req-update',
      updateMask: ['display_name', 'collection_content'],
      validateOnly: false,
    });

    it('calls useGapiMutation with expected request payload', () => {
      mockedUseGapiMutation.mockReturnValue(
        createMockMutationResult({
          mutateAsync: jest.fn().mockResolvedValue(sampleOperation),
        }),
      );

      renderHook(() => useUpdateDashboardCollection(), {
        wrapper: FakeContextProvider,
      });

      expect(mockedUseGapiMutation).toHaveBeenCalledTimes(1);
      const requestBuilder = mockedUseGapiMutation.mock.calls[0][0];
      expect(requestBuilder(request)).toEqual({
        body: request.dashboardCollection,
        method: 'PATCH',
        params: {
          allowMissing: true,
          requestId: 'req-update',
          updateMask: 'display_name,collection_content',
          validateOnly: false,
        },
        path: `${BASE_PATH}/${sampleCollection.name}`,
      });
    });

    it('handles undefined dashboardCollection without stringifying undefined', () => {
      mockedUseGapiMutation.mockReturnValue(
        createMockMutationResult({
          mutateAsync: jest.fn().mockResolvedValue(sampleOperation),
        }),
      );

      renderHook(() => useUpdateDashboardCollection(), {
        wrapper: FakeContextProvider,
      });

      const requestBuilder = mockedUseGapiMutation.mock.calls[0][0];
      expect(
        requestBuilder(UpdateDashboardCollectionRequest.fromPartial({})),
      ).toEqual({
        body: undefined,
        method: 'PATCH',
        params: {
          allowMissing: false,
          requestId: '',
          updateMask: undefined,
          validateOnly: false,
        },
        path: `${BASE_PATH}/`,
      });
    });

    it('passes through mutation options', () => {
      mockedUseGapiMutation.mockReturnValue(
        createMockMutationResult({
          mutateAsync: jest.fn().mockResolvedValue(sampleOperation),
        }),
      );
      const options = { mutationKey: ['update-collection'] };

      renderHook(() => useUpdateDashboardCollection(options), {
        wrapper: FakeContextProvider,
      });

      expect(mockedUseGapiMutation).toHaveBeenCalledWith(
        expect.any(Function),
        options,
      );
    });
  });

  describe('useDeleteDashboardCollection', () => {
    const request = DeleteDashboardCollectionRequest.fromPartial({
      etag: 'W/"1"',
      name: 'dashboardCollections/test-collection',
      requestId: 'req-delete',
      validateOnly: true,
    });

    it('calls useGapiMutation with expected request payload', () => {
      mockedUseGapiMutation.mockReturnValue(
        createMockMutationResult({
          mutateAsync: jest.fn().mockResolvedValue(sampleOperation),
        }),
      );

      renderHook(() => useDeleteDashboardCollection(), {
        wrapper: FakeContextProvider,
      });

      expect(mockedUseGapiMutation).toHaveBeenCalledTimes(1);
      const requestBuilder = mockedUseGapiMutation.mock.calls[0][0];
      expect(requestBuilder(request)).toEqual({
        method: 'DELETE',
        params: {
          etag: 'W/"1"',
          requestId: 'req-delete',
          validateOnly: true,
        },
        path: `${BASE_PATH}/${request.name}`,
      });
    });

    it('passes through mutation options', () => {
      mockedUseGapiMutation.mockReturnValue(
        createMockMutationResult({
          mutateAsync: jest.fn().mockResolvedValue(sampleOperation),
        }),
      );
      const options = { mutationKey: ['delete-collection'] };

      renderHook(() => useDeleteDashboardCollection(options), {
        wrapper: FakeContextProvider,
      });

      expect(mockedUseGapiMutation).toHaveBeenCalledWith(
        expect.any(Function),
        options,
      );
    });
  });

  describe('useUndeleteDashboardCollection', () => {
    const request = UndeleteDashboardCollectionRequest.fromPartial({
      etag: 'W/"2"',
      name: 'dashboardCollections/test-collection',
      requestId: 'req-undelete',
      validateOnly: true,
    });

    it('calls useGapiMutation with expected request payload', () => {
      mockedUseGapiMutation.mockReturnValue(
        createMockMutationResult({
          mutateAsync: jest.fn().mockResolvedValue(sampleOperation),
        }),
      );

      renderHook(() => useUndeleteDashboardCollection(), {
        wrapper: FakeContextProvider,
      });

      expect(mockedUseGapiMutation).toHaveBeenCalledTimes(1);
      const requestBuilder = mockedUseGapiMutation.mock.calls[0][0];
      expect(requestBuilder(request)).toEqual({
        body: {
          etag: 'W/"2"',
          requestId: 'req-undelete',
          validateOnly: true,
        },
        method: 'POST',
        params: {},
        path: `${BASE_PATH}/${request.name}:undelete`,
      });
    });

    it('passes through mutation options', () => {
      mockedUseGapiMutation.mockReturnValue(
        createMockMutationResult({
          mutateAsync: jest.fn().mockResolvedValue(sampleOperation),
        }),
      );
      const options = { mutationKey: ['undelete-collection'] };

      renderHook(() => useUndeleteDashboardCollection(options), {
        wrapper: FakeContextProvider,
      });

      expect(mockedUseGapiMutation).toHaveBeenCalledWith(
        expect.any(Function),
        options,
      );
    });
  });
});
