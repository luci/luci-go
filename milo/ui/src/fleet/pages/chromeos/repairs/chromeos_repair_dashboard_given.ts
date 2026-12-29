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

import { RepairIrmIncident } from '@/fleet/components/repair_queue/active_irm_table';
import { extractDutIdFromTask } from '@/fleet/components/repair_queue/use_autorepair_status';
import {
  enableChromeOsRepairActions,
  enablePhysicalSites,
} from '@/fleet/features';
import {
  REPAIR_LAB_LOCAL_STORAGE_KEY,
  RepairLab,
} from '@/fleet/pages/chromeos/repairs/use_repair_lab';
import {
  DEFAULT_REPAIR_QUEUE_DIMENSIONS,
  RepairQueueItemBuilder,
} from '@/fleet/testing_tools/builders/repair_queue_item_builder';
import { genericGiven } from '@/fleet/testing_tools/integration/fleet_integration_test';
import { fakeFleetConsoleBackend } from '@/fleet/testing_tools/mock_api/fake_fleet_console_backend';
import { PartialPhysicalSite } from '@/fleet/testing_tools/mock_api/fake_physical_sites';
import {
  IrmIncident,
  PriorityRule,
  QueueSuggestion,
  ScheduleAutorepairResponse,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';
import {
  StateQuery,
  TaskListResponse,
  TaskResultResponse,
  TasksRequest,
  TaskState,
} from '@/proto/go.chromium.org/luci/swarming/proto/api_v2/swarming.pb';

const setupRepairDashboardTest = () => {
  beforeEach(() => {
    genericGiven.featureFlag(enablePhysicalSites, false);
    fakeFleetConsoleBackend.setStaticResponse(
      'GetDeviceDimensions',
      DEFAULT_REPAIR_QUEUE_DIMENSIONS,
    );
    fakeFleetConsoleBackend.setStaticResponse('ListTasks', { items: [] });
    fakeFleetConsoleBackend.priorityRules.seed([]);
    fakeFleetConsoleBackend.queueSuggestions.seed([]);
    fakeFleetConsoleBackend.irm.seed([]);
    fakeFleetConsoleBackend.physicalSites.seed([]);
  });
};

setupRepairDashboardTest();

export const given = {
  ...genericGiven,

  userCanEditPriorityRules(canEdit: boolean) {
    genericGiven.permission(canEdit);
  },

  userCanRunAdminTasks(canRun: boolean) {
    fakeFleetConsoleBackend.permissions.setGroupPermission(
      'mdb/fleet-console-admin-tasks-policy',
      canRun,
    );
  },

  swarmingAutorepairTasks(tasks: readonly TaskResultResponse[]) {
    fakeFleetConsoleBackend.setStaticResponse(
      'ListTasks',
      (payload: Record<string, unknown>) => {
        const req = TasksRequest.fromJSON(payload);
        const dutTag = req.tags.find((t) => t.startsWith('dut_id:'));
        const allowedDutIds = new Set(
          dutTag
            ? dutTag
                .slice('dut_id:'.length)
                .split('|')
                .map((id) => id.trim())
                .filter(Boolean)
            : [],
        );
        const activeOnly = req.state === StateQuery.QUERY_PENDING_RUNNING;
        const requiresFconClient = req.tags.includes('client:fleet-console');
        const filtered = tasks.filter((task) => {
          const dutId = extractDutIdFromTask(task);
          if (allowedDutIds.size > 0 && (!dutId || !allowedDutIds.has(dutId))) {
            return false;
          }
          if (
            requiresFconClient &&
            !(task.tags ?? []).includes('client:fleet-console')
          ) {
            return false;
          }
          if (activeOnly) {
            return (
              task.state === TaskState.RUNNING ||
              task.state === TaskState.PENDING
            );
          }
          return true;
        });
        return TaskListResponse.toJSON(
          TaskListResponse.fromPartial({ items: filtered }),
        );
      },
    );
  },

  scheduleAutorepairResponse(resp: Partial<ScheduleAutorepairResponse>) {
    fakeFleetConsoleBackend.setStaticResponse(
      'ScheduleAutorepair',
      ScheduleAutorepairResponse.toJSON(
        ScheduleAutorepairResponse.fromPartial(resp),
      ),
    );
  },

  repairQueue(builders: RepairQueueItemBuilder[]) {
    const items = builders.map((b) => b.build());
    fakeFleetConsoleBackend.repairQueue.seed({
      repairQueueItems: items,
      totalSize: items.length,
      nextPageToken: '',
    });
  },

  emptyRepairQueue() {
    fakeFleetConsoleBackend.repairQueue.seed({
      repairQueueItems: [],
      totalSize: 0,
      nextPageToken: '',
    });
  },

  repairQueueError(grpcCode: number, message: string) {
    genericGiven.rpcError('ListRepairQueue', grpcCode, message);
  },

  claimError(grpcCode: number, message: string) {
    genericGiven.rpcError('ClaimRepairTask', grpcCode, message);
  },

  updateRepairActionsError(grpcCode: number, message: string) {
    genericGiven.rpcError('UpdateRepairActions', grpcCode, message);
  },

  priorityRules(rules: PriorityRule[]) {
    fakeFleetConsoleBackend.priorityRules.seed(rules);
  },

  priorityRulesError(grpcCode: number, message: string) {
    genericGiven.rpcError('ListPriorityRules', grpcCode, message);
  },

  queueSuggestions(suggestions: readonly QueueSuggestion[]) {
    fakeFleetConsoleBackend.queueSuggestions.seed(suggestions);
  },

  storedRepairLab(lab: RepairLab) {
    window.localStorage.setItem(REPAIR_LAB_LOCAL_STORAGE_KEY, lab);
  },

  irmIncidents(incidents: readonly RepairIrmIncident[]) {
    fakeFleetConsoleBackend.irm.seed(
      incidents.map((i) => IrmIncident.create(i)),
    );
  },

  emptyIrmIncidents() {
    fakeFleetConsoleBackend.irm.seed([]);
  },

  irmIncidentsError(grpcCode: number, message: string) {
    genericGiven.rpcError('ListIrmIncidents', grpcCode, message);
  },

  physicalSites(sites: readonly PartialPhysicalSite[]) {
    genericGiven.featureFlag(enablePhysicalSites, true);
    fakeFleetConsoleBackend.physicalSites.seed(sites);
  },

  repairActionsEnabled(enabled = true) {
    genericGiven.featureFlag(enableChromeOsRepairActions, enabled);
  },

  physicalSitesError(grpcCode: number, message: string) {
    genericGiven.featureFlag(enablePhysicalSites, true);
    genericGiven.rpcError('ListPhysicalSites', grpcCode, message);
  },

  deferredPhysicalSites() {
    genericGiven.featureFlag(enablePhysicalSites, true);
    return genericGiven.deferredRpc('ListPhysicalSites');
  },

  siteBrokenCounts(byFilter: Record<string, number>) {
    fakeFleetConsoleBackend.setStaticResponse(
      'CountDevices',
      (req: Record<string, unknown>) => ({
        deviceState: {
          needManualRepair: byFilter[String(req.filter ?? '')] ?? 0,
        },
      }),
    );
  },
};
