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

import { useCallback, useEffect, useRef, useState } from 'react';

export interface ReorderableSlice {
  readonly id: string;
}

export interface UseSliceReorderOptions<T extends ReorderableSlice> {
  readonly serverSlices: readonly T[];
  /**
   * Persists the new ordered slice IDs. Should perform only the RPC / mutation
   * call (no React state setters), because it may be invoked from the unmount
   * flush path when navigating away with a pending debounce.
   */
  readonly onPersistOrder: (
    orderedIds: readonly string[],
  ) => Promise<unknown> | void;
  /** Called only when a user-initiated reorder begins (never on unmount). */
  readonly onReorderStart?: () => void;
  /** Called if the latest in-flight persist rejects while still mounted. */
  readonly onPersistError?: (err: unknown) => void;
  readonly onExpandTray?: () => void;
  readonly debounceMs?: number;
}

/**
 * Manages optimistic local slice reordering (drag-and-drop + keyboard
 * Move left / Move right) with debounced server persistence, guarded against
 * mid-flight refetch snap-back, TanStack Query v5 overlapping-mutation
 * callback drops, and stale error rollbacks.
 */
export const useSliceReorder = <T extends ReorderableSlice>({
  serverSlices,
  onPersistOrder,
  onReorderStart,
  onPersistError,
  onExpandTray,
  debounceMs = 500,
}: UseSliceReorderOptions<T>) => {
  const [localSlices, setLocalSlices] = useState<readonly T[]>(serverSlices);
  const [draggingSliceId, setDraggingSliceId] = useState<string | null>(null);
  const [dragOverSliceId, setDragOverSliceId] = useState<string | null>(null);

  const isMountedRef = useRef(true);
  const isDraggingRef = useRef(false);
  const dragReleaseTimerRef = useRef<ReturnType<typeof setTimeout> | null>(
    null,
  );
  const debounceTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const pendingIdsRef = useRef<readonly string[] | null>(null);
  const latestOrderVersionRef = useRef(0);
  const inFlightCountRef = useRef(0);
  const skippedServerSyncRef = useRef(false);
  const serverSlicesRef = useRef(serverSlices);
  serverSlicesRef.current = serverSlices;

  const onPersistOrderRef = useRef(onPersistOrder);
  onPersistOrderRef.current = onPersistOrder;
  const onReorderStartRef = useRef(onReorderStart);
  onReorderStartRef.current = onReorderStart;
  const onPersistErrorRef = useRef(onPersistError);
  onPersistErrorRef.current = onPersistError;

  // Sync from server only when not actively dragging, debouncing, or mid-flight.
  useEffect(() => {
    if (
      !isDraggingRef.current &&
      !debounceTimerRef.current &&
      inFlightCountRef.current === 0
    ) {
      skippedServerSyncRef.current = false;
      setLocalSlices(serverSlices);
    } else {
      skippedServerSyncRef.current = true;
    }
  }, [serverSlices]);

  const dispatchPersist = useCallback(
    (ids: readonly string[], version: number) => {
      inFlightCountRef.current++;
      // Settle via the per-call Promise (mutateAsync) rather than per-call
      // mutate() callbacks, because TanStack Query v5 drops observer callbacks
      // when a second mutate() supersedes an in-flight mutation.
      let persistPromise: Promise<unknown>;
      try {
        persistPromise = Promise.resolve(onPersistOrderRef.current(ids));
      } catch (err: unknown) {
        persistPromise = Promise.reject(err);
      }

      persistPromise
        .then(
          () => {
            // Persisted successfully; reconciled in finally once all in-flight
            // requests finish.
          },
          (err: unknown) => {
            // Guard against a superseded failure rolling back a newer optimistic
            // reorder or flashing a stale error.
            if (
              isMountedRef.current &&
              version === latestOrderVersionRef.current &&
              !debounceTimerRef.current
            ) {
              skippedServerSyncRef.current = false;
              setLocalSlices(serverSlicesRef.current);
              onPersistErrorRef.current?.(err);
            }
          },
        )
        .finally(() => {
          inFlightCountRef.current = Math.max(0, inFlightCountRef.current - 1);
          if (
            isMountedRef.current &&
            inFlightCountRef.current === 0 &&
            !isDraggingRef.current &&
            !debounceTimerRef.current &&
            skippedServerSyncRef.current
          ) {
            skippedServerSyncRef.current = false;
            setLocalSlices(serverSlicesRef.current);
          }
        });
    },
    [],
  );

  const flushPendingOnUnmount = useCallback(() => {
    isMountedRef.current = false;
    if (dragReleaseTimerRef.current) {
      clearTimeout(dragReleaseTimerRef.current);
      dragReleaseTimerRef.current = null;
    }
    if (debounceTimerRef.current) {
      clearTimeout(debounceTimerRef.current);
      debounceTimerRef.current = null;
      if (pendingIdsRef.current) {
        const ids = pendingIdsRef.current;
        pendingIdsRef.current = null;
        dispatchPersist(ids, latestOrderVersionRef.current);
      }
    }
  }, [dispatchPersist]);

  // Track mount status, flush pending reorder, and clear drag-release timer on unmount.
  useEffect(() => {
    isMountedRef.current = true;
    return flushPendingOnUnmount;
  }, [flushPendingOnUnmount]);

  const commitOrder = useCallback(
    (newSlices: readonly T[]) => {
      onReorderStartRef.current?.();
      setLocalSlices(newSlices);
      const newIds = newSlices.map((s) => s.id);
      latestOrderVersionRef.current++;
      const version = latestOrderVersionRef.current;
      pendingIdsRef.current = newIds;

      if (debounceTimerRef.current) {
        clearTimeout(debounceTimerRef.current);
      }
      debounceTimerRef.current = setTimeout(() => {
        debounceTimerRef.current = null;
        pendingIdsRef.current = null;
        dispatchPersist(newIds, version);
      }, debounceMs);
    },
    [debounceMs, dispatchPersist],
  );

  const moveSliceByIndex = useCallback(
    (fromIdx: number, toIdx: number) => {
      if (
        fromIdx < 0 ||
        toIdx < 0 ||
        fromIdx >= localSlices.length ||
        toIdx >= localSlices.length ||
        fromIdx === toIdx
      ) {
        return;
      }
      const next = [...localSlices];
      const [moved] = next.splice(fromIdx, 1);
      next.splice(toIdx, 0, moved);
      commitOrder(next);
    },
    [localSlices, commitOrder],
  );

  const handleMoveStep = useCallback(
    (sliceId: string, direction: 'left' | 'right') => {
      const idx = localSlices.findIndex((s) => s.id === sliceId);
      if (idx === -1) return;
      moveSliceByIndex(idx, direction === 'left' ? idx - 1 : idx + 1);
    },
    [localSlices, moveSliceByIndex],
  );

  const handleDragStart = useCallback(
    (slice: T) => {
      if (dragReleaseTimerRef.current) {
        clearTimeout(dragReleaseTimerRef.current);
        dragReleaseTimerRef.current = null;
      }
      isDraggingRef.current = true;
      setDraggingSliceId(slice.id);
      if (localSlices.length >= 5) {
        onExpandTray?.();
      }
    },
    [localSlices.length, onExpandTray],
  );

  const handleDragTarget = useCallback(
    (slice: T) => {
      if (draggingSliceId && draggingSliceId !== slice.id) {
        setDragOverSliceId(slice.id);
      }
    },
    [draggingSliceId],
  );

  const handleDragLeave = useCallback(
    (slice: T) => {
      if (dragOverSliceId === slice.id) {
        setDragOverSliceId(null);
      }
    },
    [dragOverSliceId],
  );

  const finishDrag = useCallback(() => {
    setDraggingSliceId(null);
    setDragOverSliceId(null);
    if (dragReleaseTimerRef.current) {
      clearTimeout(dragReleaseTimerRef.current);
    }
    dragReleaseTimerRef.current = setTimeout(() => {
      dragReleaseTimerRef.current = null;
      isDraggingRef.current = false;
    }, 100);
  }, []);

  const handleDrop = useCallback(
    (targetSlice: T) => {
      if (draggingSliceId && draggingSliceId !== targetSlice.id) {
        moveSliceByIndex(
          localSlices.findIndex((s) => s.id === draggingSliceId),
          localSlices.findIndex((s) => s.id === targetSlice.id),
        );
      }
      finishDrag();
    },
    [draggingSliceId, localSlices, moveSliceByIndex, finishDrag],
  );

  const handleDropAtEnd = useCallback(() => {
    if (draggingSliceId) {
      moveSliceByIndex(
        localSlices.findIndex((s) => s.id === draggingSliceId),
        localSlices.length - 1,
      );
    }
    finishDrag();
  }, [draggingSliceId, localSlices, moveSliceByIndex, finishDrag]);

  return {
    orderedSlices: localSlices,
    setOrderedSlices: setLocalSlices,
    draggingSliceId,
    dragOverSliceId,
    setDragOverSliceId,
    isDraggingRef,
    handleMoveStep,
    handleDragStart,
    handleDragOver: handleDragTarget,
    handleDragEnter: handleDragTarget,
    handleDragLeave,
    handleDrop,
    handleDropAtEnd,
    handleDragEnd: finishDrag,
  };
};
