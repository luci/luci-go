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

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback, useMemo } from 'react';

import { useFleetConsoleClient } from '@/fleet/hooks/prpc_clients';
import { toAndroidWorkspaceEnum } from '@/fleet/pages/android/repair_queue/android_workspace';
import {
  useDefaultSliceStorage,
  useDefaultSliceSyncEffect,
} from '@/fleet/pages/chromeos/health/use_default_slice';
import { AndroidPageWorkspace } from '@/fleet/workspaces';
import {
  AndroidHealthSlice,
  CreateAndroidHealthSliceRequest,
  DeleteAndroidHealthSliceRequest,
  ListAndroidHealthSlicesRequest,
  ReorderAndroidHealthSlicesRequest,
  UpdateAndroidHealthSliceRequest,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

export const getAndroidDefaultSliceStorageKey = (
  workspace: AndroidPageWorkspace,
): string => `fleet.${workspace.toLowerCase()}.health.default_slice_id`;

export const useDefaultAndroidSlice = (workspace: AndroidPageWorkspace) =>
  useDefaultSliceStorage(getAndroidDefaultSliceStorageKey(workspace));

const useAndroidHealthSlicesQueryOptions = (
  workspace: AndroidPageWorkspace,
) => {
  const client = useFleetConsoleClient();
  const workspaceEnum = toAndroidWorkspaceEnum(workspace);
  return useMemo(
    () =>
      client.ListAndroidHealthSlices.query(
        ListAndroidHealthSlicesRequest.fromPartial({
          workspace: workspaceEnum,
        }),
      ),
    [client, workspaceEnum],
  );
};

export const useAndroidHealthSlicesQuery = (
  workspace: AndroidPageWorkspace,
) => {
  const listQueryOptions = useAndroidHealthSlicesQueryOptions(workspace);
  return useQuery(listQueryOptions);
};

/**
 * Applies the pinned default slice filter to `?filters=` when opening the
 * workspace with no `?filters=` query parameter. Automatically clears the
 * stored ID if the pinned slice no longer exists on the server.
 */
export const useDefaultAndroidSliceSync = (
  workspace: AndroidPageWorkspace,
  {
    defaultSliceId,
    setDefaultSliceId,
  }: {
    readonly defaultSliceId: string | null;
    readonly setDefaultSliceId: (id: string | null) => void;
  },
) => {
  const slicesQuery = useAndroidHealthSlicesQuery(workspace);
  useDefaultSliceSyncEffect({
    scopeKey: workspace,
    slices: slicesQuery.data?.healthSlices,
    defaultSliceId,
    setDefaultSliceId,
  });
};

export const useAndroidHealthSlices = (workspace: AndroidPageWorkspace) => {
  const client = useFleetConsoleClient();
  const queryClient = useQueryClient();
  const workspaceEnum = toAndroidWorkspaceEnum(workspace);
  const listQueryOptions = useAndroidHealthSlicesQueryOptions(workspace);
  const queryKey = listQueryOptions.queryKey;
  const slicesQuery = useQuery(listQueryOptions);

  const invalidate = useCallback(
    () => queryClient.invalidateQueries({ queryKey }),
    [queryClient, queryKey],
  );

  const createSliceMutation = useMutation({
    mutationFn: (slice: Partial<AndroidHealthSlice>) =>
      client.CreateAndroidHealthSlice(
        CreateAndroidHealthSliceRequest.fromPartial({
          healthSlice: {
            ...slice,
            id: '0',
            workspace: workspaceEnum,
          },
        }),
      ),
    onSettled: invalidate,
  });

  const updateSliceMutation = useMutation({
    mutationFn: (slice: Partial<AndroidHealthSlice>) =>
      client.UpdateAndroidHealthSlice(
        UpdateAndroidHealthSliceRequest.fromPartial({
          healthSlice: {
            ...slice,
            workspace: workspaceEnum,
          },
        }),
      ),
    onSettled: invalidate,
  });

  const deleteSliceMutation = useMutation({
    mutationFn: (id: string) =>
      client.DeleteAndroidHealthSlice(
        DeleteAndroidHealthSliceRequest.fromPartial({
          id,
          workspace: workspaceEnum,
        }),
      ),
    onSettled: invalidate,
  });

  const reorderSlicesMutation = useMutation({
    mutationFn: (sliceIds: readonly string[]) =>
      client.ReorderAndroidHealthSlices(
        ReorderAndroidHealthSlicesRequest.fromPartial({
          workspace: workspaceEnum,
          sliceIds: [...sliceIds],
        }),
      ),
    onSuccess: (data) => {
      queryClient.setQueryData(queryKey, data);
    },
    onSettled: invalidate,
  });

  return {
    slicesQuery,
    createSliceMutation,
    updateSliceMutation,
    deleteSliceMutation,
    reorderSlicesMutation,
  };
};
