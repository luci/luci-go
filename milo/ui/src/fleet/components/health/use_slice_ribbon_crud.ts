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

import { useCallback, useState } from 'react';

import type { SavedHealthSliceDraft } from './health_slice_dialog';

export interface SliceCrudMutation<TVariables> {
  readonly isPending: boolean;
  readonly error: Error | null;
  readonly mutate: (
    variables: TVariables,
    options?: {
      readonly onSuccess?: () => void;
      readonly onError?: (err: unknown) => void;
    },
  ) => void;
  readonly reset: () => void;
}

export interface SliceReorderMutation {
  readonly mutateAsync: (orderedIds: readonly string[]) => Promise<unknown>;
}

/**
 * Shared CRUD + reorder adapter for `HealthSlicesRibbonShell`, wiring create,
 * update, delete, and async reorder mutations with scoped dialog errors and
 * pending-action tracking.
 */
export const useSliceRibbonCrud = <TSavePayload>({
  createSliceMutation,
  updateSliceMutation,
  deleteSliceMutation,
  reorderSlicesMutation,
  toSavePayload,
}: {
  readonly createSliceMutation: SliceCrudMutation<TSavePayload>;
  readonly updateSliceMutation: SliceCrudMutation<TSavePayload>;
  readonly deleteSliceMutation: SliceCrudMutation<string>;
  readonly reorderSlicesMutation: SliceReorderMutation;
  readonly toSavePayload: (
    draft: SavedHealthSliceDraft,
    isEditing: boolean,
  ) => TSavePayload;
}) => {
  const [lastDialogAction, setLastDialogAction] = useState<
    'create' | 'update' | 'delete' | null
  >(null);

  const onPersistOrder = useCallback(
    (orderedIds: readonly string[]) =>
      reorderSlicesMutation.mutateAsync(orderedIds),
    [reorderSlicesMutation],
  );

  const onSaveSlice = useCallback(
    (
      draft: SavedHealthSliceDraft,
      isEditing: boolean,
      callbacks: { readonly onSuccess: () => void },
    ) => {
      setLastDialogAction(isEditing ? 'update' : 'create');
      const mutation = isEditing ? updateSliceMutation : createSliceMutation;
      mutation.mutate(toSavePayload(draft, isEditing), callbacks);
    },
    [createSliceMutation, updateSliceMutation, toSavePayload],
  );

  const onDeleteSlice = useCallback(
    (
      sliceId: string,
      callbacks: {
        readonly onSuccess: () => void;
        readonly onError: (err: unknown) => void;
      },
    ) => {
      setLastDialogAction('delete');
      deleteSliceMutation.mutate(sliceId, callbacks);
    },
    [deleteSliceMutation],
  );

  const onResetMutations = useCallback(() => {
    createSliceMutation.reset();
    updateSliceMutation.reset();
    deleteSliceMutation.reset();
    setLastDialogAction(null);
  }, [createSliceMutation, updateSliceMutation, deleteSliceMutation]);

  const pendingDialogAction: 'save' | 'delete' | null =
    createSliceMutation.isPending || updateSliceMutation.isPending
      ? 'save'
      : deleteSliceMutation.isPending
        ? 'delete'
        : null;

  const dialogError =
    lastDialogAction === 'create'
      ? createSliceMutation.error
      : lastDialogAction === 'update'
        ? updateSliceMutation.error
        : lastDialogAction === 'delete'
          ? deleteSliceMutation.error
          : null;

  return {
    onPersistOrder,
    onSaveSlice,
    onDeleteSlice,
    onResetMutations,
    pendingDialogAction,
    dialogError,
  };
};
