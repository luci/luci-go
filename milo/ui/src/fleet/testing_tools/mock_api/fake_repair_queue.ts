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
  ClaimRepairTaskRequest,
  ClaimRepairTaskResponse,
  FleetConsole,
  ListRepairQueueRequest,
  ListRepairQueueResponse,
  Platform,
  RepairActionEntry,
  RepairQueueItem,
  UnclaimRepairTaskRequest,
  UnclaimRepairTaskResponse,
  UpdateRepairActionsRequest,
  UpdateRepairActionsResponse,
} from '../../../proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { createPhysicalSitesFake } from './fake_physical_sites';
import {
  Aip160Matcher,
  createPriorityRulesFake,
  rpc,
  RpcJsonHandler,
} from './fake_priority_rules';

export function createRepairQueueFake(deps: {
  priorityRules: ReturnType<typeof createPriorityRulesFake>;
  physicalSites?: ReturnType<typeof createPhysicalSitesFake>;
  matchesFilter: Aip160Matcher;
  getCurrentUserEmail: () => string;
}) {
  let items: RepairQueueItem[] = [];
  let explicitTotalSize: number | undefined;
  let explicitNextPageToken = '';

  const toFilterableItem = (
    item: RepairQueueItem,
  ): Record<string, unknown> => ({
    ...(RepairQueueItem.toJSON(item) as Record<string, unknown>),
    deviceSpec: {
      labels: {
        'label-pool': { values: item.pools },
      },
    },
  });

  const scoreItem = (
    item: RepairQueueItem,
    idx: number,
    lab = '',
  ): RepairQueueItem => {
    const rank = item.rank || idx + 1;
    if (deps.priorityRules.rules.size === 0) {
      return RepairQueueItem.create({ ...item, rank });
    }
    const { totalScore, matchedRuleIds } = deps.priorityRules.evaluateItemScore(
      toFilterableItem(item),
      lab,
    );
    return RepairQueueItem.create({
      ...item,
      rank,
      priorityScore: String(totalScore),
      matchedRuleIds,
    });
  };

  const pinCallerClaimedFirst = (
    rows: readonly RepairQueueItem[],
  ): RepairQueueItem[] => {
    const callerEmail = deps.getCurrentUserEmail();
    if (!callerEmail) {
      return [...rows];
    }
    const pinned: RepairQueueItem[] = [];
    const rest: RepairQueueItem[] = [];
    for (const row of rows) {
      (row.claimedBy === callerEmail ? pinned : rest).push(row);
    }
    return [...pinned, ...rest];
  };

  const service: Pick<
    FleetConsole,
    | 'ListRepairQueue'
    | 'ClaimRepairTask'
    | 'UnclaimRepairTask'
    | 'UpdateRepairActions'
  > = {
    async ListRepairQueue(req: ListRepairQueueRequest) {
      if ((req.filter ?? '').trim() !== '') {
        throw new Error('filtering is not supported in ListRepairQueue');
      }
      const reqLab = (req.siteId || req.lab || '').trim().toLowerCase();
      let filtered = [...items];
      const site = Array.from(deps.physicalSites?.sites.values() ?? []).find(
        (s) => s.id.toLowerCase() === reqLab,
      );
      const siteFilter =
        site?.platformFilters
          ?.find((f) => f.platform === Platform.CHROMEOS)
          ?.filter.trim() ?? '';
      if (siteFilter) {
        filtered = filtered.filter((item) =>
          deps.matchesFilter(toFilterableItem(item), siteFilter),
        );
      } else if (site) {
        filtered = [];
      }
      const scored = filtered.map((item, idx) => scoreItem(item, idx, reqLab));
      const ordered = pinCallerClaimedFirst(scored);
      const inProgressCount = ordered.filter((i) =>
        Boolean(i.claimedBy),
      ).length;
      const totalSize =
        !site && explicitTotalSize !== undefined
          ? explicitTotalSize
          : ordered.length;
      const startIndex = req.pageToken?.startsWith('token-')
        ? parseInt(req.pageToken.replace('token-', ''), 10) || 0
        : 0;
      const pageSize = req.pageSize > 0 ? req.pageSize : ordered.length;
      const paged = ordered.slice(startIndex, startIndex + pageSize);
      const computedNext =
        startIndex + pageSize < ordered.length
          ? `token-${startIndex + pageSize}`
          : '';
      const nextPageToken =
        !site && explicitNextPageToken ? explicitNextPageToken : computedNext;

      return ListRepairQueueResponse.create({
        repairQueueItems: paged,
        totalSize,
        nextPageToken,
        inProgressCount,
      });
    },

    async ClaimRepairTask(req: ClaimRepairTaskRequest) {
      const email = deps.getCurrentUserEmail() || 'user@example.com';
      const nowIso = new Date().toISOString();
      let updated: RepairQueueItem | undefined;
      items = items.map((item) => {
        if (item.taskId === req.taskId) {
          updated = RepairQueueItem.create({
            ...item,
            claimedBy: email,
            claimedAt: nowIso,
          });
          return updated;
        }
        return item;
      });
      return ClaimRepairTaskResponse.create({
        repairQueueItem:
          updated ??
          RepairQueueItem.create({
            taskId: req.taskId,
            claimedBy: email,
            claimedAt: nowIso,
          }),
      });
    },

    async UnclaimRepairTask(req: UnclaimRepairTaskRequest) {
      let updated: RepairQueueItem | undefined;
      items = items.map((item) => {
        if (item.taskId === req.taskId) {
          updated = RepairQueueItem.create({
            ...item,
            claimedBy: '',
            claimedAt: undefined,
          });
          return updated;
        }
        return item;
      });
      return UnclaimRepairTaskResponse.create({
        repairQueueItem:
          updated ??
          RepairQueueItem.create({ taskId: req.taskId, claimedBy: '' }),
      });
    },

    async UpdateRepairActions(req: UpdateRepairActionsRequest) {
      const nowIso = new Date().toISOString();
      const normalizedActions = (req.repairActions ?? []).map((entry) =>
        RepairActionEntry.create({
          actionType: entry.actionType,
          recordedAt: entry.recordedAt || nowIso,
        }),
      );
      let updated: RepairQueueItem | undefined;
      items = items.map((item) => {
        if (item.taskId === req.taskId) {
          updated = RepairQueueItem.create({
            ...item,
            repairActions: normalizedActions,
            repairDurationMinutes: req.repairDurationMinutes,
            repairNotes: req.repairNotes ?? '',
          });
          return updated;
        }
        return item;
      });
      return UpdateRepairActionsResponse.create({
        repairQueueItem:
          updated ??
          RepairQueueItem.create({
            taskId: req.taskId,
            repairActions: normalizedActions,
            repairDurationMinutes: req.repairDurationMinutes,
            repairNotes: req.repairNotes ?? '',
          }),
      });
    },
  };

  return {
    ...service,
    handlers: {
      ListRepairQueue: rpc(
        ListRepairQueueRequest,
        ListRepairQueueResponse,
        service.ListRepairQueue,
      ),
      ClaimRepairTask: rpc(
        ClaimRepairTaskRequest,
        ClaimRepairTaskResponse,
        service.ClaimRepairTask,
      ),
      UnclaimRepairTask: rpc(
        UnclaimRepairTaskRequest,
        UnclaimRepairTaskResponse,
        service.UnclaimRepairTask,
      ),
      UpdateRepairActions: rpc(
        UpdateRepairActionsRequest,
        UpdateRepairActionsResponse,
        service.UpdateRepairActions,
      ),
    } satisfies Record<string, RpcJsonHandler>,
    getSnapshot() {
      const scored = items.map((item, idx) => scoreItem(item, idx));
      const inProgressCount = scored.filter((i) => Boolean(i.claimedBy)).length;
      return ListRepairQueueResponse.create({
        repairQueueItems: scored,
        totalSize:
          explicitTotalSize !== undefined ? explicitTotalSize : scored.length,
        nextPageToken: explicitNextPageToken,
        inProgressCount,
      });
    },
    seed(res: Partial<ListRepairQueueResponse>) {
      items = (res.repairQueueItems ?? []).map((i) =>
        RepairQueueItem.create(i),
      );
      explicitTotalSize = res.totalSize;
      explicitNextPageToken = res.nextPageToken ?? '';
    },
  };
}
