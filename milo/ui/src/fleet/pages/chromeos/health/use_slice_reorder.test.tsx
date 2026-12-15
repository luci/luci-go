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
  QueryClient,
  QueryClientProvider,
  useMutation,
} from '@tanstack/react-query';
import { act, renderHook } from '@testing-library/react';
import { ReactNode } from 'react';

import { SavedHealthSliceLike } from './health_slice_dialog';
import { useSliceReorder } from './use_slice_reorder';

interface TestSlice extends SavedHealthSliceLike {
  readonly displayOrder: number;
}

interface Deferred<T> {
  readonly promise: Promise<T>;
  readonly resolve: (value: T) => void;
  readonly reject: (err: Error) => void;
}

const createDeferred = <T,>(): Deferred<T> => {
  let resolve!: (value: T) => void;
  let reject!: (err: Error) => void;
  const promise = new Promise<T>((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
};

const makeSlice = (id: string, name: string, order: number): TestSlice => ({
  id,
  name,
  filter: `run_target = "${id}"`,
  displayOrder: order,
});

const INITIAL_SLICES: readonly TestSlice[] = [
  makeSlice('1', 'Alpha', 0),
  makeSlice('2', 'Beta', 1),
  makeSlice('3', 'Gamma', 2),
];

const createWrapper = () => {
  const queryClient = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  return function QueryWrapper({ children }: { children: ReactNode }) {
    return (
      <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
    );
  };
};

describe('useSliceReorder', () => {
  beforeEach(() => {
    jest.useFakeTimers();
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('does not snap back to stale serverSlices when onPersistOrder resolves before refetch', async () => {
    const deferred = createDeferred<void>();
    const onPersistOrder = jest.fn(() => deferred.promise);

    const { result } = renderHook(
      ({ serverSlices }: { serverSlices: readonly TestSlice[] }) =>
        useSliceReorder({
          serverSlices,
          onPersistOrder,
          debounceMs: 500,
        }),
      {
        wrapper: createWrapper(),
        initialProps: { serverSlices: INITIAL_SLICES },
      },
    );

    act(() => {
      result.current.handleMoveStep('1', 'right');
    });
    await act(async () => {
      jest.advanceTimersByTime(500);
      await Promise.resolve();
    });
    expect(onPersistOrder).toHaveBeenCalledWith(['2', '1', '3']);

    // Resolve without updating serverSlices yet: optimistic order must stick.
    await act(async () => {
      deferred.resolve();
      await Promise.resolve();
    });
    expect(result.current.orderedSlices.map((s) => s.id)).toEqual([
      '2',
      '1',
      '3',
    ]);
  });

  it('keeps syncing serverSlices after overlapping TanStack Query mutateAsync calls settle', async () => {
    const calls: {
      ids: readonly string[];
      deferred: Deferred<void>;
    }[] = [];
    const onPersistError = jest.fn();

    const { result, rerender } = renderHook(
      ({ serverSlices }: { serverSlices: readonly TestSlice[] }) => {
        const mutation = useMutation({
          mutationFn: (ids: readonly string[]) => {
            const deferred = createDeferred<void>();
            calls.push({ ids, deferred });
            return deferred.promise;
          },
        });
        return useSliceReorder({
          serverSlices,
          onPersistOrder: (ids) => mutation.mutateAsync(ids),
          onPersistError,
          debounceMs: 500,
        });
      },
      {
        wrapper: createWrapper(),
        initialProps: { serverSlices: INITIAL_SLICES },
      },
    );

    // First reorder: Alpha moves right -> [2, 1, 3].
    act(() => {
      result.current.handleMoveStep('1', 'right');
    });
    await act(async () => {
      jest.advanceTimersByTime(500);
      await Promise.resolve();
    });
    expect(calls).toHaveLength(1);
    expect(calls[0].ids).toEqual(['2', '1', '3']);

    // While first mutation is still in flight, perform a second reorder -> [2, 3, 1].
    act(() => {
      result.current.handleMoveStep('1', 'right');
    });
    await act(async () => {
      jest.advanceTimersByTime(500);
      await Promise.resolve();
    });
    expect(calls).toHaveLength(2);
    expect(calls[1].ids).toEqual(['2', '3', '1']);

    // Settle both overlapping mutations (even out of order: second finishes first).
    await act(async () => {
      calls[1].deferred.resolve();
      await Promise.resolve();
    });
    await act(async () => {
      calls[0].deferred.resolve();
      await Promise.resolve();
    });

    // Server now delivers a newly created 4th slice in the reordered list;
    // ribbon must NOT be stuck with a leaked inFlightCountRef.
    const updatedServerSlices = [
      makeSlice('2', 'Beta', 0),
      makeSlice('3', 'Gamma', 1),
      makeSlice('1', 'Alpha', 2),
      makeSlice('4', 'Delta', 3),
    ];
    rerender({ serverSlices: updatedServerSlices });

    expect(result.current.orderedSlices.map((s) => s.id)).toEqual([
      '2',
      '3',
      '1',
      '4',
    ]);
    expect(onPersistError).not.toHaveBeenCalled();
  });

  it('rolls back only on the latest failed reorder, ignoring superseded failures', async () => {
    const calls: {
      ids: readonly string[];
      deferred: Deferred<void>;
    }[] = [];
    const onPersistError = jest.fn();

    const { result } = renderHook(
      ({ serverSlices }: { serverSlices: readonly TestSlice[] }) => {
        const mutation = useMutation({
          mutationFn: (ids: readonly string[]) => {
            const deferred = createDeferred<void>();
            calls.push({ ids, deferred });
            return deferred.promise;
          },
        });
        return useSliceReorder({
          serverSlices,
          onPersistOrder: (ids) => mutation.mutateAsync(ids),
          onPersistError,
          debounceMs: 500,
        });
      },
      {
        wrapper: createWrapper(),
        initialProps: { serverSlices: INITIAL_SLICES },
      },
    );

    // Dispatch first reorder -> [2, 1, 3].
    act(() => {
      result.current.handleMoveStep('1', 'right');
    });
    await act(async () => {
      jest.advanceTimersByTime(500);
      await Promise.resolve();
    });

    // Dispatch second reorder while first is pending -> [2, 3, 1].
    act(() => {
      result.current.handleMoveStep('1', 'right');
    });
    await act(async () => {
      jest.advanceTimersByTime(500);
      await Promise.resolve();
    });

    // Superseded first call fails: must NOT clobber newer optimistic order or report error.
    await act(async () => {
      calls[0].deferred.reject(new Error('stale timeout'));
      await Promise.resolve();
    });
    expect(result.current.orderedSlices.map((s) => s.id)).toEqual([
      '2',
      '3',
      '1',
    ]);
    expect(onPersistError).not.toHaveBeenCalled();

    // Latest call fails: rolls back to serverSlices and notifies error handler.
    await act(async () => {
      calls[1].deferred.reject(new Error('permission denied'));
      await Promise.resolve();
    });
    expect(result.current.orderedSlices.map((s) => s.id)).toEqual([
      '1',
      '2',
      '3',
    ]);
    expect(onPersistError).toHaveBeenCalledWith(expect.any(Error));
  });

  it('flushes pending reorder on unmount without calling onReorderStart or state setters', () => {
    const onPersistOrder = jest.fn(() => Promise.resolve());
    const onReorderStart = jest.fn();

    const { result, unmount } = renderHook(
      () =>
        useSliceReorder({
          serverSlices: INITIAL_SLICES,
          onPersistOrder,
          onReorderStart,
          debounceMs: 500,
        }),
      { wrapper: createWrapper() },
    );

    act(() => {
      result.current.handleMoveStep('1', 'right');
    });
    expect(onReorderStart).toHaveBeenCalledTimes(1);
    expect(onPersistOrder).not.toHaveBeenCalled();

    unmount();
    expect(onPersistOrder).toHaveBeenCalledTimes(1);
    expect(onPersistOrder).toHaveBeenCalledWith(['2', '1', '3']);
    // Unmount flush must NOT re-trigger onReorderStart (which clears React state).
    expect(onReorderStart).toHaveBeenCalledTimes(1);
  });
});
