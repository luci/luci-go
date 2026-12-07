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

/**
 * @fileoverview Android & Pixel Health fixtures and dynamic
 * pRPC request handlers for FleetConsoleMockAPI (used by Easy Mock prototypes
 * and schema-sync checks).
 */

export interface MockAndroidHealthSlice {
  id: string;
  workspace: string;
  name: string;
  filter: string;
  displayOrder: number;
}

interface CohortSpec {
  readonly name: string;
  readonly hostGroup: string;
  readonly labName: string;
  readonly fleetSize: number;
  readonly testingBase: number;
  readonly idleBase: number;
  readonly fleetTaskBase: number;
  readonly brokenBase: number;
  readonly amp: number;
  readonly phase: number;
  readonly testingDrift24h: number;
}

const ANDROID_RUN_TARGET_SPECS: readonly CohortSpec[] = [
  {
    name: 'demo-target-alpha',
    hostGroup: 'demo-group-delta',
    labName: 'demo-lab-alpha',
    fleetSize: 420,
    testingBase: 0.64,
    idleBase: 0.22,
    fleetTaskBase: 0.08,
    brokenBase: 0.06,
    amp: 0.05,
    phase: 0,
    testingDrift24h: 0.042,
  },
  {
    name: 'mock-target-beta',
    hostGroup: 'mock-group-beta',
    labName: 'mock-lab-beta',
    fleetSize: 360,
    testingBase: 0.56,
    idleBase: 0.25,
    fleetTaskBase: 0.1,
    brokenBase: 0.09,
    amp: 0.06,
    phase: 3,
    testingDrift24h: -0.031,
  },
  {
    name: 'sim-target-gamma',
    hostGroup: 'sim-group-gamma',
    labName: 'demo-lab-alpha',
    fleetSize: 290,
    testingBase: 0.71,
    idleBase: 0.18,
    fleetTaskBase: 0.06,
    brokenBase: 0.05,
    amp: 0.04,
    phase: 6,
    testingDrift24h: 0.018,
  },
  {
    name: 'demo-target-delta',
    hostGroup: 'mock-group-beta',
    labName: 'mock-lab-beta',
    fleetSize: 240,
    testingBase: 0.44,
    idleBase: 0.3,
    fleetTaskBase: 0.12,
    brokenBase: 0.14,
    amp: 0.07,
    phase: 9,
    testingDrift24h: -0.064,
  },
  {
    name: 'mock-target-epsilon',
    hostGroup: 'mock-group-epsilon',
    labName: 'sim-lab-epsilon',
    fleetSize: 190,
    testingBase: 0.59,
    idleBase: 0.24,
    fleetTaskBase: 0.09,
    brokenBase: 0.08,
    amp: 0.05,
    phase: 13,
    testingDrift24h: 0.025,
  },
  {
    name: 'sim-target-zeta',
    hostGroup: 'demo-group-delta',
    labName: 'sim-lab-epsilon',
    fleetSize: 140,
    testingBase: 0.38,
    idleBase: 0.41,
    fleetTaskBase: 0.11,
    brokenBase: 0.1,
    amp: 0.05,
    phase: 17,
    testingDrift24h: -0.012,
  },
];

const PIXEL_RUN_TARGET_SPECS: readonly CohortSpec[] = [
  {
    name: 'demo-pixel-alpha',
    hostGroup: 'pte_labs',
    labName: 'demo-lab-alpha',
    fleetSize: 280,
    testingBase: 0.69,
    idleBase: 0.19,
    fleetTaskBase: 0.07,
    brokenBase: 0.05,
    amp: 0.045,
    phase: 1,
    testingDrift24h: 0.034,
  },
  {
    name: 'mock-pixel-beta',
    hostGroup: 'pte_labs',
    labName: 'mock-lab-beta',
    fleetSize: 210,
    testingBase: 0.54,
    idleBase: 0.27,
    fleetTaskBase: 0.11,
    brokenBase: 0.08,
    amp: 0.06,
    phase: 5,
    testingDrift24h: -0.026,
  },
  {
    name: 'sim-pixel-gamma',
    hostGroup: 'pte_labs',
    labName: 'sim-lab-epsilon',
    fleetSize: 165,
    testingBase: 0.62,
    idleBase: 0.23,
    fleetTaskBase: 0.08,
    brokenBase: 0.07,
    amp: 0.05,
    phase: 10,
    testingDrift24h: 0.015,
  },
  {
    name: 'demo-pixel-delta',
    hostGroup: 'pte_labs',
    labName: 'demo-lab-alpha',
    fleetSize: 130,
    testingBase: 0.47,
    idleBase: 0.28,
    fleetTaskBase: 0.12,
    brokenBase: 0.13,
    amp: 0.065,
    phase: 14,
    testingDrift24h: -0.048,
  },
];

const INITIAL_ANDROID_HEALTH_SLICES: MockAndroidHealthSlice[] = [
  {
    id: '101',
    workspace: 'ANDROID_WORKSPACE_ANDROID',
    name: 'All Android',
    filter: '',
    displayOrder: 0,
  },
  {
    id: '102',
    workspace: 'ANDROID_WORKSPACE_ANDROID',
    name: 'Alpha Target',
    filter: 'run_target = "demo-target-alpha"',
    displayOrder: 1,
  },
  {
    id: '103',
    workspace: 'ANDROID_WORKSPACE_ANDROID',
    name: 'Lab Beta',
    filter: 'lab_name = "mock-lab-beta"',
    displayOrder: 2,
  },
  {
    id: '104',
    workspace: 'ANDROID_WORKSPACE_ANDROID',
    name: 'Group Delta',
    filter: 'host_group = "demo-group-delta"',
    displayOrder: 3,
  },
  {
    id: '201',
    workspace: 'ANDROID_WORKSPACE_PIXEL',
    name: 'All Pixel',
    filter: '',
    displayOrder: 0,
  },
  {
    id: '202',
    workspace: 'ANDROID_WORKSPACE_PIXEL',
    name: 'Pixel Alpha',
    filter: 'run_target = "demo-pixel-alpha"',
    displayOrder: 1,
  },
  {
    id: '203',
    workspace: 'ANDROID_WORKSPACE_PIXEL',
    name: 'Lab Alpha',
    filter: 'lab_name = "demo-lab-alpha"',
    displayOrder: 2,
  },
];

function normalizeWorkspace(raw: unknown): string {
  if (raw === 2 || raw === 'ANDROID_WORKSPACE_PIXEL' || raw === 'PIXEL') {
    return 'ANDROID_WORKSPACE_PIXEL';
  }
  return 'ANDROID_WORKSPACE_ANDROID';
}

function extractFilterValues(filterStr: string, key: string): string[] {
  const escaped = key.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const regex = new RegExp(
    `(?:labels\\.)?"?${escaped}"?\\s*(?:=|:)\\s*"?([a-zA-Z0-9_.:-]+)"?`,
    'gi',
  );
  const matches: string[] = [];
  let match: RegExpExecArray | null = regex.exec(filterStr);
  while (match !== null) {
    matches.push(match[1].toLowerCase());
    match = regex.exec(filterStr);
  }
  return matches;
}

interface UtilizationPointPayload {
  readonly timestamp: string;
  readonly breakdown: {
    readonly testing: number;
    readonly idle: number;
    readonly fleetTask: number;
    readonly broken: number;
  };
}

function synthesizePointsForSpecs(
  specs: readonly CohortSpec[],
  endMs: number,
  pointsCount: number,
): UtilizationPointPayload[] {
  const hourMs = 3600 * 1000;
  const baseMs = endMs - (pointsCount - 1) * hourMs;
  const pts: UtilizationPointPayload[] = [];

  for (let i = 0; i < pointsCount; i++) {
    let testing = 0;
    let idle = 0;
    let fleetTask = 0;
    let broken = 0;

    for (const s of specs) {
      const wave =
        Math.sin((i + s.phase) / 3.8) * s.amp +
        Math.cos((i + s.phase) / 9.2) * (s.amp * 0.45);
      const drift =
        i >= pointsCount - 25
          ? s.testingDrift24h * ((i - (pointsCount - 25)) / 24)
          : 0;
      const tShare = Math.min(
        0.88,
        Math.max(0.15, s.testingBase + wave + drift),
      );
      const bWave = Math.sin((i + s.phase + 2) / 6.5) * 0.018;
      const bShare = Math.min(
        0.32,
        Math.max(0.02, s.brokenBase - drift * 0.35 + bWave),
      );
      const ftShare = Math.min(
        0.22,
        Math.max(0.03, s.fleetTaskBase + bWave * 0.5),
      );
      const iShare = Math.max(0.03, 1 - tShare - bShare - ftShare);
      const norm = tShare + iShare + ftShare + bShare;

      testing += (s.fleetSize * tShare) / norm;
      idle += (s.fleetSize * iShare) / norm;
      fleetTask += (s.fleetSize * ftShare) / norm;
      broken += (s.fleetSize * bShare) / norm;
    }

    const rTesting = Number(testing.toFixed(2));
    const rIdle = Number(idle.toFixed(2));
    const rFleetTask = Number(fleetTask.toFixed(2));
    const rBroken = Number(broken.toFixed(2));

    pts.push({
      timestamp: new Date(baseMs + i * hourMs).toISOString(),
      breakdown: {
        testing: rTesting,
        idle: rIdle,
        fleetTask: rFleetTask,
        broken: rBroken,
      },
    });
  }
  return pts;
}

/**
 * Generates realistic GetAndroidUtilizationTrendsResponse mock data responding
 * to `workspace`, `grouping`, `filter`, `startTime`, and `endTime`.
 */
export function buildMockAndroidUtilizationTrends(
  reqPayload: Record<string, unknown>,
) {
  const workspace = normalizeWorkspace(reqPayload?.workspace);
  const rawGrouping = reqPayload?.grouping;
  const isRunTarget =
    rawGrouping === 'ANDROID_UTILIZATION_GROUPING_RUN_TARGET' ||
    rawGrouping === 2;
  const isHostGroup =
    rawGrouping === 'ANDROID_UTILIZATION_GROUPING_HOST_GROUP' ||
    rawGrouping === 3;
  const filterStr =
    typeof reqPayload?.filter === 'string' ? reqPayload.filter.trim() : '';

  const hourMs = 3600 * 1000;
  const endMs =
    typeof reqPayload?.endTime === 'string' &&
    !Number.isNaN(Date.parse(reqPayload.endTime))
      ? Math.floor(Date.parse(reqPayload.endTime) / hourMs) * hourMs
      : Math.floor(Date.now() / hourMs) * hourMs;
  const startMs =
    typeof reqPayload?.startTime === 'string' &&
    !Number.isNaN(Date.parse(reqPayload.startTime))
      ? Math.floor(Date.parse(reqPayload.startTime) / hourMs) * hourMs
      : Number.NaN;
  const pointsCount =
    !Number.isNaN(startMs) && endMs > startMs
      ? Math.min(336, Math.max(1, Math.round((endMs - startMs) / hourMs)))
      : 72;

  const baseSpecs =
    workspace === 'ANDROID_WORKSPACE_PIXEL'
      ? PIXEL_RUN_TARGET_SPECS
      : ANDROID_RUN_TARGET_SPECS;

  const runTargetFilters = extractFilterValues(filterStr, 'run_target');
  const hostGroupFilters = extractFilterValues(filterStr, 'host_group');
  const labFilters = extractFilterValues(filterStr, 'lab_name');

  const matchedSpecs = baseSpecs.filter((s) => {
    if (
      runTargetFilters.length > 0 &&
      !runTargetFilters.includes(s.name.toLowerCase())
    ) {
      return false;
    }
    if (
      hostGroupFilters.length > 0 &&
      !hostGroupFilters.includes(s.hostGroup.toLowerCase())
    ) {
      return false;
    }
    if (
      labFilters.length > 0 &&
      !labFilters.includes(s.labName.toLowerCase())
    ) {
      return false;
    }
    return true;
  });

  if (matchedSpecs.length === 0) {
    return { series: [] };
  }

  if (isRunTarget) {
    return {
      series: matchedSpecs.map((s) => ({
        name: s.name,
        points: synthesizePointsForSpecs([s], endMs, pointsCount),
      })),
    };
  }

  if (isHostGroup) {
    const byGroup = new Map<string, CohortSpec[]>();
    for (const s of matchedSpecs) {
      const list = byGroup.get(s.hostGroup) ?? [];
      list.push(s);
      byGroup.set(s.hostGroup, list);
    }
    return {
      series: Array.from(byGroup.entries()).map(([groupName, groupSpecs]) => ({
        name: groupName,
        points: synthesizePointsForSpecs(groupSpecs, endMs, pointsCount),
      })),
    };
  }

  return {
    series: [
      {
        name: 'Overall',
        points: synthesizePointsForSpecs(matchedSpecs, endMs, pointsCount),
      },
    ],
  };
}

/**
 * Handles stateful Android/Pixel health slice listing and mutations in
 * FleetConsoleMockAPI (isolated by workspace).
 */
function getWorkspaceSlices(
  reqPayload: Record<string, unknown>,
  fixtures: Record<string, unknown>,
) {
  const store = (fixtures.ListAndroidHealthSlices as {
    healthSlices?: MockAndroidHealthSlice[];
  }) || { healthSlices: INITIAL_ANDROID_HEALTH_SLICES };
  const allSlices: MockAndroidHealthSlice[] = Array.isArray(store.healthSlices)
    ? [...store.healthSlices]
    : [...INITIAL_ANDROID_HEALTH_SLICES];

  const reqSlice = (reqPayload.healthSlice ||
    {}) as Partial<MockAndroidHealthSlice>;
  const workspace = normalizeWorkspace(
    reqPayload.workspace ?? reqSlice.workspace,
  );
  const wsSlices = allSlices
    .filter((s) => normalizeWorkspace(s.workspace) === workspace)
    .sort((a, b) => a.displayOrder - b.displayOrder);
  const otherSlices = allSlices.filter(
    (s) => normalizeWorkspace(s.workspace) !== workspace,
  );
  return { allSlices, reqSlice, workspace, wsSlices, otherSlices };
}

export function listMockAndroidHealthSlices(
  reqPayload: Record<string, unknown>,
  fixtures: Record<string, unknown>,
): Record<string, unknown> {
  const { wsSlices } = getWorkspaceSlices(reqPayload, fixtures);
  return { healthSlices: wsSlices };
}

export function applyAndroidHealthSliceMutation(
  method: string,
  reqPayload: Record<string, unknown>,
  fixtures: Record<string, unknown>,
): Record<string, unknown> | null {
  if (
    method !== 'CreateAndroidHealthSlice' &&
    method !== 'UpdateAndroidHealthSlice' &&
    method !== 'DeleteAndroidHealthSlice' &&
    method !== 'ReorderAndroidHealthSlices'
  ) {
    return null;
  }

  const { allSlices, reqSlice, workspace, wsSlices, otherSlices } =
    getWorkspaceSlices(reqPayload, fixtures);

  if (method === 'CreateAndroidHealthSlice') {
    const maxId = allSlices.reduce((acc, s) => {
      const num = Number.parseInt(s.id, 10);
      return Number.isFinite(num) ? Math.max(acc, num) : acc;
    }, 300);
    const created: MockAndroidHealthSlice = {
      id: String(maxId + 1),
      workspace,
      name: (reqSlice.name || 'New Slice').trim(),
      filter: (reqSlice.filter || '').trim(),
      displayOrder: wsSlices.length,
    };
    const nextWs = [...wsSlices, created];
    fixtures.ListAndroidHealthSlices = {
      healthSlices: [...otherSlices, ...nextWs],
    };
    return { healthSlice: created };
  }

  if (method === 'UpdateAndroidHealthSlice') {
    const id = String(reqSlice.id || '');
    let updated: MockAndroidHealthSlice | undefined;
    const nextWs = wsSlices.map((s) => {
      if (s.id !== id) return s;
      updated = {
        ...s,
        name: (reqSlice.name ?? s.name).trim(),
        filter: (reqSlice.filter ?? s.filter).trim(),
      };
      return updated;
    });
    fixtures.ListAndroidHealthSlices = {
      healthSlices: [...otherSlices, ...nextWs],
    };
    return { healthSlice: updated ?? wsSlices[0] };
  }

  if (method === 'DeleteAndroidHealthSlice') {
    const id = String(reqPayload.id || '');
    const nextWs = wsSlices
      .filter((s) => s.id !== id)
      .map((s, idx) => ({ ...s, displayOrder: idx }));
    fixtures.ListAndroidHealthSlices = {
      healthSlices: [...otherSlices, ...nextWs],
    };
    return {};
  }

  // ReorderAndroidHealthSlices
  const sliceIds = Array.isArray(reqPayload.sliceIds)
    ? (reqPayload.sliceIds as string[])
    : [];
  const byId = new Map(wsSlices.map((s) => [s.id, s]));
  const reordered: MockAndroidHealthSlice[] = [];
  for (const id of sliceIds) {
    const found = byId.get(id);
    if (found) {
      reordered.push({ ...found, displayOrder: reordered.length });
      byId.delete(id);
    }
  }
  for (const remaining of byId.values()) {
    reordered.push({ ...remaining, displayOrder: reordered.length });
  }
  fixtures.ListAndroidHealthSlices = {
    healthSlices: [...otherSlices, ...reordered],
  };
  return { healthSlices: reordered };
}

export function buildMockAndroidDeviceDimensions() {
  const allSpecs = [...ANDROID_RUN_TARGET_SPECS, ...PIXEL_RUN_TARGET_SPECS];
  const uniq = (values: readonly string[]) => Array.from(new Set(values));
  return {
    baseDimensions: {
      run_target: { values: uniq(allSpecs.map((s) => s.name)) },
      host_group: { values: uniq(allSpecs.map((s) => s.hostGroup)) },
      lab_name: { values: uniq(allSpecs.map((s) => s.labName)) },
      hostname: {
        values: [
          'sim-android-host-001.mock-lab-beta.fake',
          'sim-android-host-002.demo-lab-alpha.fake',
          'sim-android-host-003.sim-lab-epsilon.fake',
        ],
      },
      id: { values: ['DEMO-AND-0001', 'DEMO-AND-0002', 'DEMO-AND-0003'] },
      realm: { values: ['demo:fleet/mock-realm-android'] },
      state: { values: ['BUSY', 'IDLE', 'DIRTY', 'INIT', 'MISSING', 'FAILED'] },
      health_category: {
        values: [
          'HEALTH_CATEGORY_IN_SERVICE',
          'HEALTH_CATEGORY_IN_AUTO_RECOVERY',
          'HEALTH_CATEGORY_IN_TRANSITION',
          'HEALTH_CATEGORY_NEED_MANUAL_REPAIR',
        ],
      },
    },
    labels: {
      pool: { values: ['mock-pool-presubmit', 'mock-pool-postsubmit'] },
      model: { values: ['mock-model-two', 'demo-model-one'] },
    },
  };
}

export const ANDROID_HEALTH_DEFAULT_FIXTURES = {
  GetAndroidUtilizationTrends: buildMockAndroidUtilizationTrends({
    workspace: 'ANDROID_WORKSPACE_ANDROID',
    grouping: 'ANDROID_UTILIZATION_GROUPING_OVERALL',
  }),
  ListAndroidHealthSlices: {
    healthSlices: INITIAL_ANDROID_HEALTH_SLICES,
  },
  CreateAndroidHealthSlice: {
    healthSlice: INITIAL_ANDROID_HEALTH_SLICES[0],
  },
  UpdateAndroidHealthSlice: {
    healthSlice: INITIAL_ANDROID_HEALTH_SLICES[0],
  },
  DeleteAndroidHealthSlice: {},
  ReorderAndroidHealthSlices: {
    healthSlices: INITIAL_ANDROID_HEALTH_SLICES.filter(
      (s) => s.workspace === 'ANDROID_WORKSPACE_ANDROID',
    ),
  },
};
