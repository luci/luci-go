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

import { useQueries, useQueryClient } from '@tanstack/react-query';
import _ from 'lodash';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import {
  DEVICE_TASKS_MILO_HOST,
  DEVICE_TASKS_SWARMING_HOST,
  getBuildUrlFromTask,
} from '@/fleet/utils/builds';
import { getTaskURL } from '@/fleet/utils/swarming';
import {
  RepairActionEntry,
  RepairQueueItem,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';
import {
  SortQuery,
  StateQuery,
  TaskResultResponse,
  TaskState,
  TasksWithPerfRequest,
} from '@/proto/go.chromium.org/luci/swarming/proto/api_v2/swarming.pb';
import { useTasksClient } from '@/swarming/hooks/prpc_clients';

export const AUTOREPAIR_ACTIVE_QUERY_KEY = 'repair-queue-autorepair-active';
export const AUTOREPAIR_FCON_QUERY_KEY = 'repair-queue-autorepair-fcon';

const FLEET_CONSOLE_CLIENT_TAG = 'client:fleet-console';
const AUTOREPAIR_BUILDERS = new Set([
  'repair',
  'verify',
  'repair-latest',
  'verify-latest',
  'repair-clank',
  'verify-clank',
  'repair-clank-latest',
  'verify-clank-latest',
]);

// Swarming caps ListTasks tag combinations (product of `|` terms) at 8.
const DUT_CHUNK_SIZE = 8;
const TASK_FETCH_LIMIT = 100;
const FCON_LOOKBACK_MS = 24 * 60 * 60 * 1000;
const POLL_INTERVAL_MS = 30_000;
export const OPTIMISTIC_TRIGGER_GRACE_MS = 2 * 60 * 1000;

export type AutorepairStatus =
  | { readonly status: 'idle' }
  | { readonly status: 'pending' }
  | { readonly status: 'error' }
  | { readonly status: 'running'; readonly url?: string }
  | {
      readonly status: 'failed';
      readonly url?: string;
      readonly failedAtMs?: number;
    };

export const IDLE_AUTOREPAIR_STATUS: AutorepairStatus = Object.freeze({
  status: 'idle',
});

export const PENDING_AUTOREPAIR_STATUS: AutorepairStatus = Object.freeze({
  status: 'pending',
});

export const ERROR_AUTOREPAIR_STATUS: AutorepairStatus = Object.freeze({
  status: 'error',
});

export type AutorepairBatchQueryState = 'pending' | 'error' | 'ready';

const EMPTY_AUTOREPAIR_STATUS_BY_TASK_ID: Readonly<
  Record<string, AutorepairStatus>
> = Object.freeze({});

export interface OptimisticAutorepairTrigger {
  readonly url?: string;
  readonly triggeredAtMs: number;
}

function parseTimestampMs(iso?: string): number | undefined {
  if (!iso) {
    return undefined;
  }
  const ms = Date.parse(iso);
  return Number.isFinite(ms) ? ms : undefined;
}

export function extractDutIdFromTask(
  task: Pick<TaskResultResponse, 'tags'>,
): string | undefined {
  const dutTag = task.tags?.find((t) => t.startsWith('dut_id:'));
  return dutTag?.slice('dut_id:'.length).trim() || undefined;
}

export function isAutorepairBuilderTask(
  task: Pick<TaskResultResponse, 'name' | 'tags'>,
): boolean {
  for (const tag of task.tags ?? []) {
    if (
      tag.startsWith('builder:') &&
      AUTOREPAIR_BUILDERS.has(tag.slice('builder:'.length).trim())
    ) {
      return true;
    }
  }
  const slashIdx = task.name?.lastIndexOf('/') ?? -1;
  return (
    slashIdx >= 0 &&
    Boolean(task.name) &&
    AUTOREPAIR_BUILDERS.has(task.name!.slice(slashIdx + 1).trim())
  );
}

function isActiveTask(task: Pick<TaskResultResponse, 'state'>): boolean {
  return task.state === TaskState.RUNNING || task.state === TaskState.PENDING;
}

function getTaskFinishedMs(
  task: Pick<TaskResultResponse, 'completedTs' | 'abandonedTs'>,
): number | undefined {
  return (
    parseTimestampMs(task.completedTs) ?? parseTimestampMs(task.abandonedTs)
  );
}

function isFailedTask(
  task: Pick<TaskResultResponse, 'state' | 'failure' | 'internalFailure'>,
): boolean {
  if (task.state === TaskState.COMPLETED) {
    return Boolean(task.failure || task.internalFailure);
  }
  return (
    task.state === TaskState.TIMED_OUT ||
    task.state === TaskState.BOT_DIED ||
    task.state === TaskState.CLIENT_ERROR ||
    task.state === TaskState.EXPIRED ||
    task.state === TaskState.NO_RESOURCE
  );
}

export function getAutorepairTaskUrl(
  task: Pick<TaskResultResponse, 'taskId' | 'name' | 'tags'>,
  miloHost: string = DEVICE_TASKS_MILO_HOST,
  swarmingHost: string = DEVICE_TASKS_SWARMING_HOST,
): string | undefined {
  return (
    getBuildUrlFromTask(task, miloHost) ??
    (task.taskId ? getTaskURL(task.taskId, swarmingHost) : undefined)
  );
}

function getLatestActionMs(
  repairActions?: readonly RepairActionEntry[],
): number | undefined {
  let maxMs: number | undefined;
  for (const entry of repairActions ?? []) {
    const ms = parseTimestampMs(entry.recordedAt);
    if (ms !== undefined && (maxMs === undefined || ms > maxMs)) {
      maxMs = ms;
    }
  }
  return maxMs;
}

/**
 * Combines live active Swarming tasks, the latest Fleet Console-triggered
 * (`client:fleet-console`) completed task, logged manual actions, and in-session
 * optimistic triggers into the single autorepair status pill for a queue row.
 */
export function deriveRowAutorepairStatus({
  activeTask,
  activeQueryState = 'ready',
  latestFconTask,
  repairActions,
  optimisticTrigger,
  nowMs = Date.now(),
  miloHost = DEVICE_TASKS_MILO_HOST,
  swarmingHost = DEVICE_TASKS_SWARMING_HOST,
}: {
  readonly activeTask?: TaskResultResponse;
  readonly activeQueryState?: AutorepairBatchQueryState;
  readonly latestFconTask?: TaskResultResponse;
  readonly repairActions?: readonly RepairActionEntry[];
  readonly optimisticTrigger?: OptimisticAutorepairTrigger;
  readonly nowMs?: number;
  readonly miloHost?: string;
  readonly swarmingHost?: string;
}): AutorepairStatus {
  if (activeTask && isActiveTask(activeTask)) {
    return {
      status: 'running',
      url:
        getAutorepairTaskUrl(activeTask, miloHost, swarmingHost) ??
        optimisticTrigger?.url,
    };
  }

  const latestFconFinishedMs = latestFconTask
    ? getTaskFinishedMs(latestFconTask)
    : undefined;

  if (
    optimisticTrigger &&
    nowMs - optimisticTrigger.triggeredAtMs <= OPTIMISTIC_TRIGGER_GRACE_MS &&
    (latestFconFinishedMs === undefined ||
      latestFconFinishedMs <= optimisticTrigger.triggeredAtMs)
  ) {
    return { status: 'running', url: optimisticTrigger.url };
  }

  if (activeQueryState === 'pending') {
    return PENDING_AUTOREPAIR_STATUS;
  }

  if (activeQueryState === 'error') {
    return ERROR_AUTOREPAIR_STATUS;
  }

  const latestActionMs = getLatestActionMs(repairActions);
  if (
    latestFconTask &&
    latestFconFinishedMs !== undefined &&
    isFailedTask(latestFconTask) &&
    (latestActionMs === undefined || latestFconFinishedMs > latestActionMs)
  ) {
    return {
      status: 'failed',
      url: getAutorepairTaskUrl(latestFconTask, miloHost, swarmingHost),
      failedAtMs: latestFconFinishedMs,
    };
  }

  return IDLE_AUTOREPAIR_STATUS;
}

interface AutorepairBatchQueryResult {
  readonly byDutId: Record<string, TaskResultResponse>;
  readonly stateByDutId: Record<string, AutorepairBatchQueryState>;
}

// Each DUT belongs to one chunk and ListTasks returns QUERY_CREATED_TS
// descending, so the first matching task per DUT is the newest.
function indexBatchResultsByDutId(
  dutChunks: readonly (readonly string[])[],
  results: readonly {
    readonly data?: readonly TaskResultResponse[];
    readonly isPending?: boolean;
    readonly isError?: boolean;
  }[],
  predicate: (task: TaskResultResponse) => boolean,
): AutorepairBatchQueryResult {
  const byDutId: Record<string, TaskResultResponse> = {};
  const stateByDutId: Record<string, AutorepairBatchQueryState> = {};

  for (let i = 0; i < dutChunks.length; i++) {
    const chunk = dutChunks[i];
    const result = results[i];
    const chunkState: AutorepairBatchQueryState = result?.isError
      ? 'error'
      : !result || result.isPending
        ? 'pending'
        : 'ready';
    for (const dutId of chunk) {
      stateByDutId[dutId] = chunkState;
    }
    for (const task of result?.data ?? []) {
      if (!predicate(task)) {
        continue;
      }
      const dutId = extractDutIdFromTask(task);
      if (dutId && !(dutId in byDutId)) {
        byDutId[dutId] = task;
      }
    }
  }
  return { byDutId, stateByDutId };
}

function useAutorepairBatchQueries({
  dutChunks,
  queryKeyPrefix,
  extraTags,
  state,
  lookbackMs,
  predicate,
  tasksClient,
}: {
  readonly dutChunks: readonly (readonly string[])[];
  readonly queryKeyPrefix: string;
  readonly extraTags: readonly string[];
  readonly state: StateQuery;
  readonly lookbackMs?: number;
  readonly predicate: (task: TaskResultResponse) => boolean;
  readonly tasksClient: ReturnType<typeof useTasksClient>;
}): AutorepairBatchQueryResult {
  const queries = useMemo(
    () =>
      dutChunks.map((chunk) => {
        const dutIdsTag = `dut_id:${chunk.join('|')}`;
        return {
          queryKey: [queryKeyPrefix, dutIdsTag],
          queryFn: async (): Promise<readonly TaskResultResponse[]> => {
            const response = await tasksClient.ListTasks(
              TasksWithPerfRequest.fromPartial({
                tags: [...extraTags, dutIdsTag],
                state,
                sort: SortQuery.QUERY_CREATED_TS,
                start:
                  lookbackMs !== undefined
                    ? new Date(Date.now() - lookbackMs).toISOString()
                    : undefined,
                limit: TASK_FETCH_LIMIT,
              }),
            );
            return response.items ?? [];
          },
          staleTime: POLL_INTERVAL_MS,
          refetchInterval: POLL_INTERVAL_MS,
        };
      }),
    [dutChunks, extraTags, lookbackMs, queryKeyPrefix, state, tasksClient],
  );

  const combine = useCallback(
    (
      results: readonly {
        readonly data?: readonly TaskResultResponse[];
        readonly isPending?: boolean;
        readonly isError?: boolean;
      }[],
    ) => indexBatchResultsByDutId(dutChunks, results, predicate),
    [dutChunks, predicate],
  );

  return useQueries({ queries, combine });
}

export interface UseAutorepairStatusResult {
  readonly autorepairStatusByTaskId: Readonly<Record<string, AutorepairStatus>>;
  readonly markAutorepairTriggered: (taskId: string, url?: string) => void;
}

const isActiveAutorepairTask = (t: TaskResultResponse) =>
  isActiveTask(t) && isAutorepairBuilderTask(t);

const isCompletedAutorepairTask = (t: TaskResultResponse) =>
  !isActiveTask(t) && isAutorepairBuilderTask(t);

const EMPTY_TAGS: readonly string[] = [];
const FCON_TAGS: readonly string[] = [FLEET_CONSOLE_CLIENT_TAG];

/**
 * Fetches ChromeOS autorepair Swarming status in fixed 8-DUT batches:
 * - Active tasks (`PENDING` / `RUNNING`) across visible DUTs (no lookback cap,
 *   since Scheduke tasks have 40h deadlines).
 * - Recent Fleet Console tasks (`client:fleet-console` over the last 24h) so
 *   `Autorepair failed` surfaces until superseded by a newer logged repair
 *   action.
 */
export function useAutorepairStatus(
  rows: readonly RepairQueueItem[],
  options?: {
    readonly enabled?: boolean;
    readonly swarmingHost?: string;
    readonly miloHost?: string;
  },
): UseAutorepairStatusResult {
  const {
    enabled = true,
    swarmingHost = DEVICE_TASKS_SWARMING_HOST,
    miloHost = DEVICE_TASKS_MILO_HOST,
  } = options ?? {};

  const queryClient = useQueryClient();
  const tasksClient = useTasksClient(swarmingHost);
  const [optimisticByTaskId, setOptimisticByTaskId] = useState<
    Readonly<Record<string, OptimisticAutorepairTrigger>>
  >({});

  const dutChunks = useMemo(() => {
    if (!enabled) {
      return [];
    }
    const dutIds = _.uniq(
      rows.map((r) => (r.dutId ?? '').trim()).filter(Boolean),
    ).sort();
    return _.chunk(dutIds, DUT_CHUNK_SIZE);
  }, [enabled, rows]);

  const { byDutId: activeByDutId, stateByDutId: activeStateByDutId } =
    useAutorepairBatchQueries({
      dutChunks,
      queryKeyPrefix: AUTOREPAIR_ACTIVE_QUERY_KEY,
      extraTags: EMPTY_TAGS,
      state: StateQuery.QUERY_PENDING_RUNNING,
      predicate: isActiveAutorepairTask,
      tasksClient,
    });

  const { byDutId: completedFconByDutId } = useAutorepairBatchQueries({
    dutChunks,
    queryKeyPrefix: AUTOREPAIR_FCON_QUERY_KEY,
    extraTags: FCON_TAGS,
    state: StateQuery.QUERY_ALL,
    lookbackMs: FCON_LOOKBACK_MS,
    predicate: isCompletedAutorepairTask,
    tasksClient,
  });

  const autorepairStatusByTaskId = useMemo(() => {
    if (!enabled) {
      return EMPTY_AUTOREPAIR_STATUS_BY_TASK_ID;
    }
    const nowMs = Date.now();
    const out: Record<string, AutorepairStatus> = {};
    for (const row of rows) {
      const dutId = (row.dutId ?? '').trim();
      out[row.taskId] = deriveRowAutorepairStatus({
        activeTask: dutId ? activeByDutId[dutId] : undefined,
        activeQueryState: dutId ? activeStateByDutId[dutId] : 'ready',
        latestFconTask: dutId ? completedFconByDutId[dutId] : undefined,
        repairActions: row.repairActions,
        optimisticTrigger: optimisticByTaskId[row.taskId],
        nowMs,
        miloHost,
        swarmingHost,
      });
    }
    return out;
  }, [
    activeByDutId,
    activeStateByDutId,
    completedFconByDutId,
    enabled,
    miloHost,
    optimisticByTaskId,
    rows,
    swarmingHost,
  ]);

  useEffect(() => {
    const entries = Object.values(optimisticByTaskId);
    if (entries.length === 0) {
      return undefined;
    }
    const nowMs = Date.now();
    const earliestExpiryMs = Math.min(
      ...entries.map((t) => t.triggeredAtMs + OPTIMISTIC_TRIGGER_GRACE_MS + 1),
    );
    const delayMs = Math.max(0, earliestExpiryMs - nowMs);
    const timer = setTimeout(() => {
      const cutoff = Date.now() - OPTIMISTIC_TRIGGER_GRACE_MS;
      setOptimisticByTaskId((prev) => {
        const next: Record<string, OptimisticAutorepairTrigger> = {};
        let changed = false;
        for (const [taskId, trigger] of Object.entries(prev)) {
          if (trigger.triggeredAtMs >= cutoff) {
            next[taskId] = trigger;
          } else {
            changed = true;
          }
        }
        return changed ? next : prev;
      });
    }, delayMs);
    return () => clearTimeout(timer);
  }, [optimisticByTaskId]);

  const dutIdByTaskId = useMemo(() => {
    const map = new Map<string, string>();
    for (const row of rows) {
      const dutId = (row.dutId ?? '').trim();
      if (dutId) {
        map.set(row.taskId, dutId);
      }
    }
    return map;
  }, [rows]);
  const dutIdByTaskIdRef = useRef(dutIdByTaskId);
  useEffect(() => {
    dutIdByTaskIdRef.current = dutIdByTaskId;
  }, [dutIdByTaskId]);

  const markAutorepairTriggered = useCallback(
    (taskId: string, url?: string) => {
      setOptimisticByTaskId((prev) => ({
        ...prev,
        [taskId]: { url, triggeredAtMs: Date.now() },
      }));
      const dutId = dutIdByTaskIdRef.current.get(taskId);
      if (!dutId) {
        return;
      }
      void queryClient.invalidateQueries({
        predicate: ({ queryKey }) => {
          const [prefix, dutIdsTag] = queryKey;
          if (
            prefix !== AUTOREPAIR_ACTIVE_QUERY_KEY &&
            prefix !== AUTOREPAIR_FCON_QUERY_KEY
          ) {
            return false;
          }
          if (
            typeof dutIdsTag !== 'string' ||
            !dutIdsTag.startsWith('dut_id:')
          ) {
            return false;
          }
          return dutIdsTag.slice('dut_id:'.length).split('|').includes(dutId);
        },
      });
    },
    [queryClient],
  );

  return useMemo(
    () => ({
      autorepairStatusByTaskId,
      markAutorepairTriggered,
    }),
    [autorepairStatusByTaskId, markAutorepairTriggered],
  );
}
