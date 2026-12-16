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

import { ANONYMOUS_IDENTITY } from '@/common/api/auth_state';
import { genericGiven } from '@/fleet/testing_tools/integration/fleet_integration_test';
import { fakeFleetConsoleBackend } from '@/fleet/testing_tools/mock_api/fake_fleet_console_backend';
import {
  AndroidHealthSlice,
  AndroidUtilizationGrouping,
  AndroidUtilizationSeries,
  AndroidWorkspace,
  androidWorkspaceFromJSON,
  CreateAndroidHealthSliceResponse,
  DeleteAndroidHealthSliceResponse,
  GetAndroidUtilizationTrendsResponse,
  GetDeviceDimensionsResponse,
  ListAndroidHealthSlicesResponse,
  ReorderAndroidHealthSlicesResponse,
  UpdateAndroidHealthSliceResponse,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

const HOUR_T0 = '2026-11-29T10:00:00Z';
const HOUR_T1 = '2026-11-30T10:00:00Z';

export const DEFAULT_OVERALL_SERIES: AndroidUtilizationSeries = {
  name: 'Overall',
  points: [
    {
      timestamp: HOUR_T0,
      breakdown: { testing: 50, idle: 30, fleetTask: 10, broken: 10 },
    },
    {
      timestamp: HOUR_T1,
      breakdown: { testing: 65, idle: 20, fleetTask: 10, broken: 5 },
    },
  ],
};

export const DEFAULT_RUN_TARGET_SERIES: readonly AndroidUtilizationSeries[] = [
  {
    name: 'android-board-a',
    points: [
      {
        timestamp: HOUR_T0,
        breakdown: { testing: 30, idle: 10, fleetTask: 5, broken: 5 },
      },
      {
        timestamp: HOUR_T1,
        breakdown: { testing: 40, idle: 5, fleetTask: 3, broken: 2 },
      },
    ],
  },
  {
    name: 'android-board-b',
    points: [
      {
        timestamp: HOUR_T1,
        breakdown: { testing: 25, idle: 15, fleetTask: 7, broken: 3 },
      },
    ],
  },
  {
    name: 'android-board-c',
    points: [
      {
        timestamp: HOUR_T0,
        breakdown: { testing: 20, idle: 20, fleetTask: 5, broken: 5 },
      },
      {
        timestamp: HOUR_T1,
        breakdown: { testing: 10, idle: 30, fleetTask: 5, broken: 5 },
      },
    ],
  },
];

export const DEFAULT_HOST_GROUP_SERIES: readonly AndroidUtilizationSeries[] = [
  {
    name: 'group-a',
    points: [
      {
        timestamp: HOUR_T0,
        breakdown: { testing: 40, idle: 10, fleetTask: 5, broken: 5 },
      },
      {
        timestamp: HOUR_T1,
        breakdown: { testing: 48, idle: 6, fleetTask: 4, broken: 2 },
      },
    ],
  },
];

interface TrendsFixtures {
  overall: readonly AndroidUtilizationSeries[];
  runTarget: readonly AndroidUtilizationSeries[];
  hostGroup: readonly AndroidUtilizationSeries[];
}

let sliceStore: AndroidHealthSlice[] = [];
let nextSliceId = 100;
let trendsFixtures: TrendsFixtures = {
  overall: [DEFAULT_OVERALL_SERIES],
  runTarget: DEFAULT_RUN_TARGET_SERIES,
  hostGroup: DEFAULT_HOST_GROUP_SERIES,
};

const parseWorkspace = (raw: unknown): AndroidWorkspace => {
  if (raw === undefined || raw === null) {
    return AndroidWorkspace.ANDROID_WORKSPACE_ANDROID;
  }
  return androidWorkspaceFromJSON(raw);
};

const installStatefulHandlers = () => {
  genericGiven.rpcResponse(
    'GetAndroidUtilizationTrends',
    (req: Record<string, unknown>) => {
      const grouping = req.grouping;
      let series = trendsFixtures.overall;
      if (
        grouping === 'ANDROID_UTILIZATION_GROUPING_RUN_TARGET' ||
        grouping ===
          AndroidUtilizationGrouping.ANDROID_UTILIZATION_GROUPING_RUN_TARGET
      ) {
        series = trendsFixtures.runTarget;
      } else if (
        grouping === 'ANDROID_UTILIZATION_GROUPING_HOST_GROUP' ||
        grouping ===
          AndroidUtilizationGrouping.ANDROID_UTILIZATION_GROUPING_HOST_GROUP
      ) {
        series = trendsFixtures.hostGroup;
      }
      return GetAndroidUtilizationTrendsResponse.toJSON(
        GetAndroidUtilizationTrendsResponse.fromPartial({
          series: [...series],
        }),
      );
    },
  );

  genericGiven.rpcResponse(
    'ListAndroidHealthSlices',
    (req: Record<string, unknown>) => {
      const ws = parseWorkspace(req.workspace);
      return ListAndroidHealthSlicesResponse.toJSON(
        ListAndroidHealthSlicesResponse.fromPartial({
          healthSlices: sliceStore.filter((s) => s.workspace === ws),
        }),
      );
    },
  );

  genericGiven.rpcResponse(
    'CreateAndroidHealthSlice',
    (req: Record<string, unknown>) => {
      const input = AndroidHealthSlice.fromJSON(req.healthSlice ?? {});
      const ws = input.workspace || AndroidWorkspace.ANDROID_WORKSPACE_ANDROID;
      const wsCount = sliceStore.filter((s) => s.workspace === ws).length;
      const created = AndroidHealthSlice.fromPartial({
        id: String(nextSliceId++),
        workspace: ws,
        name: input.name,
        filter: input.filter,
        displayOrder: wsCount,
      });
      sliceStore = [...sliceStore, created];
      return CreateAndroidHealthSliceResponse.toJSON(
        CreateAndroidHealthSliceResponse.fromPartial({ healthSlice: created }),
      );
    },
  );

  genericGiven.rpcResponse(
    'UpdateAndroidHealthSlice',
    (req: Record<string, unknown>) => {
      const input = AndroidHealthSlice.fromJSON(req.healthSlice ?? {});
      let updated: AndroidHealthSlice | undefined;
      sliceStore = sliceStore.map((s) => {
        if (s.id !== input.id) return s;
        updated = {
          ...s,
          name: input.name || s.name,
          filter: input.filter,
        };
        return updated;
      });
      return UpdateAndroidHealthSliceResponse.toJSON(
        UpdateAndroidHealthSliceResponse.fromPartial({ healthSlice: updated }),
      );
    },
  );

  genericGiven.rpcResponse(
    'DeleteAndroidHealthSlice',
    (req: Record<string, unknown>) => {
      const id = String(req.id ?? '');
      const ws = parseWorkspace(req.workspace);
      const others = sliceStore.filter((s) => s.workspace !== ws);
      const remaining = sliceStore
        .filter((s) => s.workspace === ws && s.id !== id)
        .map((s, idx) => ({ ...s, displayOrder: idx }));
      sliceStore = [...others, ...remaining];
      return DeleteAndroidHealthSliceResponse.toJSON({});
    },
  );

  genericGiven.rpcResponse(
    'ReorderAndroidHealthSlices',
    (req: Record<string, unknown>) => {
      const ws = parseWorkspace(req.workspace);
      const ids = Array.isArray(req.sliceIds) ? req.sliceIds.map(String) : [];
      const others = sliceStore.filter((s) => s.workspace !== ws);
      const wsSlices = sliceStore.filter((s) => s.workspace === ws);
      const byId = new Map(wsSlices.map((s) => [s.id, s]));
      const reordered: AndroidHealthSlice[] = [];
      for (const id of ids) {
        const found = byId.get(id);
        if (found) {
          reordered.push(found);
          byId.delete(id);
        }
      }
      for (const rest of byId.values()) {
        reordered.push(rest);
      }
      const normalized = reordered.map((s, idx) => ({
        ...s,
        displayOrder: idx,
      }));
      sliceStore = [...others, ...normalized];
      return ReorderAndroidHealthSlicesResponse.toJSON(
        ReorderAndroidHealthSlicesResponse.fromPartial({
          healthSlices: normalized,
        }),
      );
    },
  );
};

export const given = {
  ...genericGiven,

  unauthenticated() {
    genericGiven.authenticatedAs(ANONYMOUS_IDENTITY, '');
  },

  deviceDimensions(
    runTargets: readonly string[] = [
      'android-board-a',
      'android-board-b',
      'android-board-c',
    ],
  ) {
    genericGiven.rpcResponse(
      'GetDeviceDimensions',
      GetDeviceDimensionsResponse.toJSON(
        GetDeviceDimensionsResponse.fromPartial({
          baseDimensions: {
            run_target: {
              values: [...runTargets],
            },
            host_group: { values: ['group-a', 'pte_labs'] },
            lab_name: { values: ['lab-a', 'lab-b'] },
            hostname: { values: ['host-01'] },
            id: { values: ['dev-01'] },
            realm: { values: ['android:lab'] },
          },
          labels: {
            model: { values: ['android-board-a', 'android-board-b'] },
          },
        }),
      ),
    );
  },

  trendsError(message = 'Backend trends unavailable') {
    genericGiven.rpcError('GetAndroidUtilizationTrends', 13, message);
  },

  clearRpcError(method: string) {
    fakeFleetConsoleBackend.clearError(method);
  },
};

beforeEach(() => {
  nextSliceId = 100;
  sliceStore = [
    AndroidHealthSlice.fromPartial({
      id: '1',
      workspace: AndroidWorkspace.ANDROID_WORKSPACE_ANDROID,
      name: 'Presubmit Board A',
      filter: 'run_target = "android-board-a"',
      displayOrder: 0,
    }),
    AndroidHealthSlice.fromPartial({
      id: '2',
      workspace: AndroidWorkspace.ANDROID_WORKSPACE_ANDROID,
      name: 'Group A Lab',
      filter: 'host_group = "group-a"',
      displayOrder: 1,
    }),
    AndroidHealthSlice.fromPartial({
      id: '10',
      workspace: AndroidWorkspace.ANDROID_WORKSPACE_PIXEL,
      name: 'Pixel Primary',
      filter: 'run_target = "android-board-a"',
      displayOrder: 0,
    }),
  ];
  trendsFixtures = {
    overall: [DEFAULT_OVERALL_SERIES],
    runTarget: DEFAULT_RUN_TARGET_SERIES,
    hostGroup: DEFAULT_HOST_GROUP_SERIES,
  };
  given.deviceDimensions();
  installStatefulHandlers();
});
