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

import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { act, renderHook, waitFor } from '@testing-library/react';
import { createElement, ReactNode } from 'react';

import {
  RepairActionEntry,
  RepairActionType,
  RepairQueueItem,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';
import {
  StateQuery,
  TaskResultResponse,
  TaskState,
} from '@/proto/go.chromium.org/luci/swarming/proto/api_v2/swarming.pb';
import * as swarmingPrpcClients from '@/swarming/hooks/prpc_clients';

import {
  deriveRowAutorepairStatus,
  getAutorepairTaskUrl,
  isAutorepairBuilderTask,
  OPTIMISTIC_TRIGGER_GRACE_MS,
  useAutorepairStatus,
} from './use_autorepair_status';

describe('use_autorepair_status helpers', () => {
  it('resolves Milo Buildbucket URLs from task names with Swarming fallback', () => {
    expect(
      getAutorepairTaskUrl(
        TaskResultResponse.fromPartial({
          taskId: '7c92efce5f2efe10',
          name: 'bb-8662340744973522833-chromeos/labpack_runner/repair',
        }),
        'ci.chromium.org',
        'chromeos-swarming.appspot.com',
      ),
    ).toBe(
      'https://ci.chromium.org/p/chromeos/builders/labpack_runner/repair/b8662340744973522833/infra',
    );

    expect(
      getAutorepairTaskUrl(
        TaskResultResponse.fromPartial({
          taskId: '7c92efce5f2efe10',
          name: 'custom-task-name',
        }),
        'ci.chromium.org',
        'chromeos-swarming.appspot.com',
      ),
    ).toBe('https://chromeos-swarming.appspot.com/task?id=7c92efce5f2efe10');
  });

  it('shows Autorepair running when an active PENDING or RUNNING autorepair task exists', () => {
    const pendingTask = TaskResultResponse.fromPartial({
      taskId: 'task-pending',
      name: 'bb-999-chromeos/labpack_runner/verify',
      state: TaskState.PENDING,
    });

    expect(
      deriveRowAutorepairStatus({
        activeTask: pendingTask,
        miloHost: 'ci.chromium.org',
      }),
    ).toEqual({
      status: 'running',
      url: 'https://ci.chromium.org/p/chromeos/builders/labpack_runner/verify/b999/infra',
    });
  });

  it('shows Autorepair failed for failed Fleet Console runs and clears once a newer manual action is logged', () => {
    const olderAction = [
      RepairActionEntry.fromPartial({
        actionType: RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_DUT_MANUAL,
        recordedAt: '2026-12-15T09:50:00Z',
      }),
    ];
    const failedFconTask = TaskResultResponse.fromPartial({
      taskId: 'task-fcon-fail',
      name: 'bb-200-chromeos/labpack_runner/verify',
      state: TaskState.COMPLETED,
      failure: true,
      completedTs: '2026-12-15T10:05:00Z',
    });

    expect(
      deriveRowAutorepairStatus({
        latestFconTask: failedFconTask,
        repairActions: olderAction,
        miloHost: 'ci.chromium.org',
      }),
    ).toEqual({
      status: 'failed',
      url: 'https://ci.chromium.org/p/chromeos/builders/labpack_runner/verify/b200/infra',
      failedAtMs: Date.parse('2026-12-15T10:05:00Z'),
    });

    const newerAction = [
      RepairActionEntry.fromPartial({
        actionType: RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_DUT_MANUAL,
        recordedAt: '2026-12-15T10:10:00Z',
      }),
    ];

    expect(
      deriveRowAutorepairStatus({
        latestFconTask: failedFconTask,
        repairActions: newerAction,
      }),
    ).toEqual({ status: 'idle' });
  });

  it('ignores passing and canceled Fleet Console runs', () => {
    const passedTask = TaskResultResponse.fromPartial({
      taskId: 'task-pass',
      state: TaskState.COMPLETED,
      failure: false,
      completedTs: '2026-12-15T10:05:00Z',
    });
    const canceledTask = TaskResultResponse.fromPartial({
      taskId: 'task-cancel',
      state: TaskState.CANCELED,
      abandonedTs: '2026-12-15T10:05:00Z',
    });

    expect(deriveRowAutorepairStatus({ latestFconTask: passedTask })).toEqual({
      status: 'idle',
    });
    expect(deriveRowAutorepairStatus({ latestFconTask: canceledTask })).toEqual(
      { status: 'idle' },
    );
  });

  it('holds optimistic Autorepair running within Scheduke grace window until a newer Fleet Console run finishes', () => {
    const triggeredAtMs = Date.parse('2026-12-15T10:20:00Z');
    const priorFailedTask = TaskResultResponse.fromPartial({
      taskId: 'task-prev',
      name: 'bb-101-chromeos/labpack_runner/verify',
      state: TaskState.COMPLETED,
      failure: true,
      completedTs: '2026-12-15T10:10:00Z',
    });

    expect(
      deriveRowAutorepairStatus({
        latestFconTask: priorFailedTask,
        optimisticTrigger: {
          url: 'https://chromeos-swarming.appspot.com/tasklist?f=scheduke-admin-task:dut-1',
          triggeredAtMs,
        },
        nowMs: triggeredAtMs + 10_000,
      }),
    ).toEqual({
      status: 'running',
      url: 'https://chromeos-swarming.appspot.com/tasklist?f=scheduke-admin-task:dut-1',
    });

    const newFailedTask = TaskResultResponse.fromPartial({
      taskId: 'task-after-trigger',
      name: 'bb-400-chromeos/labpack_runner/verify',
      state: TaskState.COMPLETED,
      failure: true,
      completedTs: '2026-12-15T10:21:00Z',
    });

    expect(
      deriveRowAutorepairStatus({
        latestFconTask: newFailedTask,
        optimisticTrigger: {
          url: 'https://chromeos-swarming.appspot.com/tasklist?f=scheduke-admin-task:dut-1',
          triggeredAtMs,
        },
        nowMs: triggeredAtMs + 70_000,
        miloHost: 'ci.chromium.org',
      }),
    ).toEqual({
      status: 'failed',
      url: 'https://ci.chromium.org/p/chromeos/builders/labpack_runner/verify/b400/infra',
      failedAtMs: Date.parse('2026-12-15T10:21:00Z'),
    });
  });

  it('recognizes autorepair builders while ignoring non-autorepair Swarming tasks', () => {
    expect(
      isAutorepairBuilderTask(
        TaskResultResponse.fromPartial({
          name: 'bb-100-chromeos/labpack_runner/repair',
          tags: ['dut_id:dut-1', 'builder:repair'],
        }),
      ),
    ).toBe(true);
    expect(
      isAutorepairBuilderTask(
        TaskResultResponse.fromPartial({
          name: 'bb-101-chromeos/labpack_runner/verify-latest',
        }),
      ),
    ).toBe(true);
    for (const builder of [
      'repair-clank',
      'repair-clank-latest',
      'verify-clank',
      'verify-clank-latest',
    ]) {
      expect(
        isAutorepairBuilderTask(
          TaskResultResponse.fromPartial({
            name: `bb-103-chromeos/labpack_runner/${builder}`,
            tags: ['dut_id:dut-clank', `builder:${builder}`],
          }),
        ),
      ).toBe(true);
      expect(
        isAutorepairBuilderTask(
          TaskResultResponse.fromPartial({
            name: `bb-104-chromeos/labpack_runner/${builder}`,
          }),
        ),
      ).toBe(true);
    }
    expect(
      isAutorepairBuilderTask(
        TaskResultResponse.fromPartial({
          name: 'bb-102-chromeos/test_runner/tast_cq',
          tags: ['dut_id:dut-1', 'builder:tast_cq'],
        }),
      ),
    ).toBe(false);
  });
});

const createTestWrapper = () => {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const wrapper = ({ children }: { children: ReactNode }) =>
    createElement(QueryClientProvider, { client: queryClient }, children);
  return { queryClient, wrapper };
};

describe('useAutorepairStatus hook', () => {
  afterEach(() => {
    jest.useRealTimers();
    jest.restoreAllMocks();
  });

  it('queries both active tasks (no lookback cap) and client:fleet-console tasks in 8-DUT batches', async () => {
    const requests: { tags: string[]; state: StateQuery; start?: string }[] =
      [];
    const fakeTasksClient = {
      ListTasks: jest.fn(
        async (req: { tags: string[]; state: StateQuery; start?: string }) => {
          requests.push({
            tags: [...req.tags],
            state: req.state,
            start: req.start,
          });
          return { items: [] };
        },
      ),
    };
    jest
      .spyOn(swarmingPrpcClients, 'useTasksClient')
      .mockReturnValue(
        fakeTasksClient as unknown as ReturnType<
          typeof swarmingPrpcClients.useTasksClient
        >,
      );

    const { queryClient, wrapper } = createTestWrapper();

    const rows = Array.from({ length: 10 }, (_, idx) =>
      RepairQueueItem.fromPartial({
        taskId: `task-${idx}`,
        dutId: `dut-${String(idx).padStart(2, '0')}`,
      }),
    );

    const { unmount } = renderHook(
      () => useAutorepairStatus(rows, { enabled: true }),
      { wrapper },
    );

    await waitFor(() =>
      expect(fakeTasksClient.ListTasks).toHaveBeenCalledTimes(4),
    );

    const activeReqs = requests.filter(
      (r) => r.state === StateQuery.QUERY_PENDING_RUNNING,
    );
    const fconReqs = requests.filter((r) => r.state === StateQuery.QUERY_ALL);

    expect(activeReqs.map((r) => r.tags)).toEqual([
      ['dut_id:dut-00|dut-01|dut-02|dut-03|dut-04|dut-05|dut-06|dut-07'],
      ['dut_id:dut-08|dut-09'],
    ]);
    expect(activeReqs.every((r) => r.start === undefined)).toBe(true);
    expect(fconReqs.map((r) => r.tags)).toEqual([
      [
        'client:fleet-console',
        'dut_id:dut-00|dut-01|dut-02|dut-03|dut-04|dut-05|dut-06|dut-07',
      ],
      ['client:fleet-console', 'dut_id:dut-08|dut-09'],
    ]);
    expect(fconReqs.every((r) => typeof r.start === 'string')).toBe(true);

    unmount();
    queryClient.clear();
  });

  it('automatically expires optimistic Autorepair running after OPTIMISTIC_TRIGGER_GRACE_MS', async () => {
    jest.useFakeTimers();
    jest.setSystemTime(new Date('2026-12-15T10:00:00Z'));

    const fakeTasksClient = {
      ListTasks: jest.fn().mockResolvedValue({ items: [] }),
    };
    jest
      .spyOn(swarmingPrpcClients, 'useTasksClient')
      .mockReturnValue(
        fakeTasksClient as unknown as ReturnType<
          typeof swarmingPrpcClients.useTasksClient
        >,
      );

    const { queryClient, wrapper } = createTestWrapper();

    const rows = [
      RepairQueueItem.fromPartial({
        taskId: 'task-1',
        dutId: 'dut-1',
      }),
    ];

    const { result, unmount } = renderHook(
      () => useAutorepairStatus(rows, { enabled: true }),
      { wrapper },
    );

    await act(async () => {
      await Promise.resolve();
    });

    act(() => {
      result.current.markAutorepairTriggered(
        'task-1',
        'https://chromeos-swarming.appspot.com/tasklist?f=admin-session:s1',
      );
    });

    expect(result.current.autorepairStatusByTaskId['task-1']).toEqual({
      status: 'running',
      url: 'https://chromeos-swarming.appspot.com/tasklist?f=admin-session:s1',
    });

    await act(async () => {
      jest.advanceTimersByTime(OPTIMISTIC_TRIGGER_GRACE_MS + 1);
    });

    expect(result.current.autorepairStatusByTaskId['task-1']).toEqual({
      status: 'idle',
    });

    unmount();
    queryClient.clear();
  });

  it('keeps pending and error states separate from idle per batch', async () => {
    let resolveFirst!: (val: { items: never[] }) => void;
    const firstPending = new Promise<{ items: never[] }>((resolve) => {
      resolveFirst = resolve;
    });
    const fakeTasksClient = {
      ListTasks: jest.fn((req: { tags: string[]; state: StateQuery }) => {
        if (req.state === StateQuery.QUERY_PENDING_RUNNING) {
          if (req.tags[0]?.includes('dut-00')) {
            return firstPending;
          }
          return Promise.reject(new Error('Swarming unavailable'));
        }
        return Promise.resolve({ items: [] });
      }),
    };
    jest
      .spyOn(swarmingPrpcClients, 'useTasksClient')
      .mockReturnValue(
        fakeTasksClient as unknown as ReturnType<
          typeof swarmingPrpcClients.useTasksClient
        >,
      );

    const { queryClient, wrapper } = createTestWrapper();
    const rows = Array.from({ length: 10 }, (_, idx) =>
      RepairQueueItem.fromPartial({
        taskId: `task-${idx}`,
        dutId: `dut-${String(idx).padStart(2, '0')}`,
      }),
    );

    const { result, unmount } = renderHook(
      () => useAutorepairStatus(rows, { enabled: true }),
      { wrapper },
    );

    expect(result.current.autorepairStatusByTaskId['task-0']).toEqual({
      status: 'pending',
    });
    await waitFor(() =>
      expect(result.current.autorepairStatusByTaskId['task-8']).toEqual({
        status: 'error',
      }),
    );

    resolveFirst({ items: [] });
    await waitFor(() =>
      expect(result.current.autorepairStatusByTaskId['task-0']).toEqual({
        status: 'idle',
      }),
    );

    unmount();
    queryClient.clear();
  });

  it('scopes markAutorepairTriggered query invalidation to only the chunk containing the triggered DUT', async () => {
    const requests: { tags: string[]; state: StateQuery }[] = [];
    const fakeTasksClient = {
      ListTasks: jest.fn(async (req: { tags: string[]; state: StateQuery }) => {
        requests.push({ tags: [...req.tags], state: req.state });
        return { items: [] };
      }),
    };
    jest
      .spyOn(swarmingPrpcClients, 'useTasksClient')
      .mockReturnValue(
        fakeTasksClient as unknown as ReturnType<
          typeof swarmingPrpcClients.useTasksClient
        >,
      );

    const { queryClient, wrapper } = createTestWrapper();

    const rows = Array.from({ length: 10 }, (_, idx) =>
      RepairQueueItem.fromPartial({
        taskId: `task-${idx}`,
        dutId: `dut-${String(idx).padStart(2, '0')}`,
      }),
    );

    const { result, unmount } = renderHook(
      () => useAutorepairStatus(rows, { enabled: true }),
      { wrapper },
    );

    await waitFor(() =>
      expect(fakeTasksClient.ListTasks).toHaveBeenCalledTimes(4),
    );
    requests.length = 0;

    act(() => {
      result.current.markAutorepairTriggered(
        'task-8',
        'https://chromeos-swarming.appspot.com/tasklist?f=admin-session:s8',
      );
    });

    await waitFor(() => expect(requests).toHaveLength(2));
    expect(requests).toEqual(
      expect.arrayContaining([
        {
          state: StateQuery.QUERY_PENDING_RUNNING,
          tags: ['dut_id:dut-08|dut-09'],
        },
        {
          state: StateQuery.QUERY_ALL,
          tags: ['client:fleet-console', 'dut_id:dut-08|dut-09'],
        },
      ]),
    );

    unmount();
    queryClient.clear();
  });
});
