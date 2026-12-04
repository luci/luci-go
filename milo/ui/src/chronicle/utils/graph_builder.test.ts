// Copyright 2025 The LUCI Authors.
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
  Check as CheckId,
  Stage as StageId,
  WorkPlan,
} from '@/proto/turboci/graph/ids/v1/identifier.pb';
import { Check } from '@/proto/turboci/graph/orchestrator/v1/check.pb';
import { CheckKind } from '@/proto/turboci/graph/orchestrator/v1/check_kind.pb';
import { CheckState } from '@/proto/turboci/graph/orchestrator/v1/check_state.pb';
import { Dependencies } from '@/proto/turboci/graph/orchestrator/v1/dependencies.pb';
import { Stage } from '@/proto/turboci/graph/orchestrator/v1/stage.pb';
import { StageConcludedReason } from '@/proto/turboci/graph/orchestrator/v1/stage_concluded_reason.pb';
import { StageState } from '@/proto/turboci/graph/orchestrator/v1/stage_state.pb';
import { ValueData } from '@/proto/turboci/graph/orchestrator/v1/value_data.pb';
import { ValueRef } from '@/proto/turboci/graph/orchestrator/v1/value_ref.pb';
import { WorkPlan as TurboCIGraphWorkPlan } from '@/proto/turboci/graph/orchestrator/v1/workplan.pb';

import { FakeGraphGenerator, WorkflowType } from '../fake_turboci_graph';

import { AssignmentType, getStageAssignments } from './assignment_utils';
import {
  CheckResultStatus,
  StageResultStatus,
  TYPE_URL_BUILD_OPTIONS,
  TYPE_URL_BUILD_RESULT,
  TYPE_URL_BUILD_RESULTS,
  isStage,
} from './check_utils';
import {
  ASSIGNMENT_EDGE_APPEARANCE,
  ASSIGNMENT_GLYPHS,
  ChronicleNode,
  GroupMode,
  TurboCIGraphBuilder,
  getTopologyGroups,
} from './graph_builder';
import { TYPE_URL_WORKNODE_BRIDGE } from './legacy_worknode';

const WORKPLAN: WorkPlan = { id: 'test-plan' };

/** Creates a general Identifier pointing to a Check. */
function createCheckIdentifier(id: string): CheckId {
  return { workPlan: WORKPLAN, id };
}

/** Creates a general Identifier pointing to a Stage. */
function createStageIdentifier(id: string): StageId {
  return { workPlan: WORKPLAN, id };
}

/** Creates a partial CheckView for testing. */
function createCheck(
  id: string,
  valueDataMap: Map<string, ValueData>,
  kind: CheckKind = CheckKind.CHECK_KIND_BUILD,
  checkDependencies: CheckId[] = [],
  stageDependencies: StageId[] = [],
  isSuccess?: boolean,
  typeUrl: string = TYPE_URL_BUILD_RESULTS,
): Check {
  const deps: Dependencies = {
    edges: [
      ...checkDependencies.map((c) => ({ check: { identifier: c } })),
      ...stageDependencies.map((s) => ({ stage: { identifier: s } })),
    ],
    resolutionEvents: {},
  };

  const checkId: CheckId = { workPlan: WORKPLAN, id };

  const results = [];
  if (isSuccess !== undefined) {
    const json = JSON.stringify({ success: isSuccess });
    const DIGEST = 'digest-' + json;
    results.push({
      data: [
        ValueRef.fromPartial({
          typeUrl,
          digest: DIGEST,
        }),
      ],
    });
    valueDataMap.set(DIGEST, {
      json: {
        typeUrl,
        value: json,
      },
    });
  }

  return {
    identifier: checkId,
    kind: kind,
    dependencies: deps,
    options: [],
    results,
    stateHistory: [],
    edits: [],
    attributes: [],
    // other fields like realm/version/state can be undefined
  } as Check;
}

/** A dependency on a check that is satisfied once the check reaches `onState`. */
interface ConditionalCheckDependency {
  check: CheckId;
  onState: CheckState;
}

/** Creates a partial StageView for testing. */
function createStage(
  id: string,
  // IDs of checks this stage executes (written as WAITING check edges).
  assignedToCheckIds: string[] = [],
  checkDependencies: CheckId[] = [],
  stageDependencies: StageId[] = [],
  // Check dependencies with an explicit `on_state`. PLANNING/WAITING edges are
  // interpreted as (editing/execution) assignments by the builder.
  conditionalCheckDependencies: ConditionalCheckDependency[] = [],
): Stage {
  const deps: Dependencies = {
    edges: [
      ...checkDependencies.map((c) => ({ check: { identifier: c } })),
      ...stageDependencies.map((s) => ({ stage: { identifier: s } })),
      ...conditionalCheckDependencies.map((d) => ({
        check: { identifier: d.check, condition: { onState: d.onState } },
      })),
      ...assignedToCheckIds.map((checkIdStr) => ({
        check: {
          identifier: { workPlan: WORKPLAN, id: checkIdStr },
          condition: { onState: CheckState.CHECK_STATE_WAITING },
        },
      })),
    ],
    resolutionEvents: {},
  };

  const stageId: StageId = { workPlan: WORKPLAN, id };

  return {
    identifier: stageId,
    dependencies: deps,
    assignments: [],
    attempts: [],
    stateHistory: [],
    edits: [],
    attributes: [],
    // other fields can be undefined
  } as Stage;
}

describe('TurboCIGraphBuilder', () => {
  it('should return empty arrays for an empty graph', () => {
    const valueDataMap: Map<string, ValueData> = new Map();

    const graph: TurboCIGraphWorkPlan = {
      id: '',
      checks: [],
      stages: [],
    } as unknown as TurboCIGraphWorkPlan;
    const builder = new TurboCIGraphBuilder(graph, valueDataMap);
    const { nodes, edges } = builder.build();

    expect(nodes).toEqual([]);
    expect(edges).toEqual([]);
  });

  describe('Node Creation and Labeling', () => {
    it('should create nodes with correct labels based on CheckKind', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('C1', valueDataMap, CheckKind.CHECK_KIND_SOURCE),
          createCheck('C2', valueDataMap, CheckKind.CHECK_KIND_BUILD),
          createCheck('C3', valueDataMap, CheckKind.CHECK_KIND_TEST),
          createCheck('C4', valueDataMap, CheckKind.CHECK_KIND_ANALYSIS),
          createCheck('C5', valueDataMap, CheckKind.CHECK_KIND_UNKNOWN),
        ],
        stages: [createStage('S1')],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build();

      expect(nodes.find((n) => n.id === 'C1')?.data.label).toBe(
        'Source Check: C1',
      );
      expect(nodes.find((n) => n.id === 'C2')?.data.label).toBe(
        'Build Check: C2',
      );
      expect(nodes.find((n) => n.id === 'C3')?.data.label).toBe(
        'Test Check: C3',
      );
      expect(nodes.find((n) => n.id === 'C4')?.data.label).toBe(
        'Analysis Check: C4',
      );
      expect(nodes.find((n) => n.id === 'C5')?.data.label).toBe('Check: C5');
      expect(nodes.find((n) => n.id === 'S1')?.data.label).toBe('Stage: S1');
    });

    it('should create standalone nodes', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [createCheck('C_Node', valueDataMap)],
        stages: [createStage('S_Node')],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build();
      const cNode = nodes.find((n) => n.id === 'C_Node');
      const sNode = nodes.find((n) => n.id === 'S_Node');

      expect(cNode).toBeDefined();
      expect(sNode).toBeDefined();

      expect(cNode?.data.isGrouped).toBe(false);
      expect(sNode?.data.isGrouped).toBe(false);
      expect(cNode?.style?.justifyContent).toBe('center');
      expect(cNode?.style?.padding).toBe('0 8px');
      expect(sNode?.style?.justifyContent).toBe('center');
      expect(sNode?.style?.padding).toBe('0 8px');
    });

    it('should set default zIndex on nodes to 2', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [createCheck('C_Node', valueDataMap)],
        stages: [createStage('S_Node')],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build();
      const cNode = nodes.find((n) => n.id === 'C_Node')!;
      const sNode = nodes.find((n) => n.id === 'S_Node')!;

      expect(cNode.zIndex).toBe(2);
      expect(sNode.zIndex).toBe(2);
    });

    it('should truncate long labels in data.label and preserve untruncated label in data.fullLabel', () => {
      const valueDataMap: Map<string, ValueData> = new Map();
      const longName =
        'very-long-build-target-name-that-exceeds-sixty-characters-in-total-length';
      const digest = 'digest-long-build';
      valueDataMap.set(digest, {
        json: {
          value: JSON.stringify({
            target: { namespace: 'ci', name: longName },
          }),
        },
      });

      const checkWithLongLabel: Check = {
        identifier: { workPlan: WORKPLAN, id: 'C_LONG' },
        kind: CheckKind.CHECK_KIND_BUILD,
        options: [{ typeUrl: TYPE_URL_BUILD_OPTIONS, digest }],
        results: [],
        dependencies: { edges: [], resolutionEvents: {} },
        stateHistory: [],
        edits: [],
      } as unknown as Check;

      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [checkWithLongLabel],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build();
      const node = nodes.find((n) => n.id === 'C_LONG');

      expect(node).toBeDefined();
      expect(node?.data.fullLabel).toBe(`Build ci:${longName}`);
      expect(node?.data.label.endsWith('...')).toBe(true);
      expect(node?.data.label.length).toBe(63); // 60 characters + '...'
      expect(node?.data.label).toBe(
        `Build ci:${longName}`.substring(0, 60) + '...',
      );
    });
  });

  describe('Edges', () => {
    it('should create edges from dependency to dependent (Source -> Target)', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const c1Ident = createCheckIdentifier('C1');
      // S1 depends on C1
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [createCheck('C1', valueDataMap)],
        stages: [createStage('S1', [], [c1Ident])],
      } as unknown as TurboCIGraphWorkPlan;

      const { edges, nodes } = new TurboCIGraphBuilder(
        graph,
        valueDataMap,
      ).build();

      expect(nodes).toHaveLength(2);
      expect(edges).toHaveLength(1);
      expect(edges[0].id).toBe('dep-C1-S1');
      expect(edges[0].source).toBe('C1'); // The dependency
      expect(edges[0].target).toBe('S1'); // The dependent
      expect(edges[0].style?.pointerEvents).toBe('none');
      expect(edges[0].interactionWidth).toBe(0);
      expect(edges[0].focusable).toBe(false);
    });

    it('should handle stage-to-stage dependencies', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const s1Ident = createStageIdentifier('S1');
      // S2 depends on S1
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [],
        stages: [createStage('S1'), createStage('S2', [], [s1Ident])],
      } as unknown as TurboCIGraphWorkPlan;

      const { edges } = new TurboCIGraphBuilder(graph, valueDataMap).build();

      expect(edges).toHaveLength(1);
      expect(edges[0].source).toBe('S1');
      expect(edges[0].target).toBe('S2');
    });

    it('should not create edges if the target identifier does not exist in the graph', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const ghostIdent = createCheckIdentifier('Ghost');
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('C1', valueDataMap, CheckKind.CHECK_KIND_BUILD, [
            ghostIdent,
          ]),
        ],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes, edges } = new TurboCIGraphBuilder(
        graph,
        valueDataMap,
      ).build();
      expect(nodes).toHaveLength(1);
      expect(edges).toHaveLength(0);
    });
  });

  describe('Grouping and Layout', () => {
    it('should group a stage assigned to a check and suppress internal edges', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const c1Ident = createCheckIdentifier('C1');
      // S1 assigned to C1, and also declares a dependency on C1.
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [createCheck('C1', valueDataMap)],
        stages: [createStage('S1', ['C1'], [c1Ident])],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes, edges } = new TurboCIGraphBuilder(
        graph,
        valueDataMap,
      ).build();

      // 1. No visual edges created within a group, despite the dependency
      expect(edges).toHaveLength(0);

      const s1 = nodes.find((n) => n.id === 'S1')!;
      const c1 = nodes.find((n) => n.id === 'C1')!;

      // 2. Marked as grouped
      expect(s1.data.isGrouped).toBe(true);
      expect(c1.data.isGrouped).toBe(true);

      // 3. Layout: Vertically stacked (same X due to Dagre meta-node)
      expect(s1.position.x).toBe(c1.position.x);
      // Stage is placed above check in Y axis
      expect(s1.position.y).toBeLessThan(c1.position.y);
    });

    it('should stack multiple stages alphabetically on a check', () => {
      // IDs: Stage_Z, Stage_A assigned to C1.
      // Builder sorts stage IDs.
      // Expected Visual Stack (Top down): Stage_A -> Stage_Z -> C1
      const valueDataMap: Map<string, ValueData> = new Map();

      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [createCheck('C1', valueDataMap)],
        stages: [
          createStage('Stage_Z', ['C1']),
          createStage('Stage_A', ['C1']),
        ],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build();

      const sA = nodes.find((n) => n.id === 'Stage_A')!;
      const sZ = nodes.find((n) => n.id === 'Stage_Z')!;
      const c1 = nodes.find((n) => n.id === 'C1')!;

      // All aligned horizontally
      expect(sA.position.x).toBe(sZ.position.x);
      expect(sZ.position.x).toBe(c1.position.x);

      // Vertical order based on alphabetical ID sort (A above Z above C1)
      expect(sA.position.y).toBeLessThan(sZ.position.y);
      expect(sZ.position.y).toBeLessThan(c1.position.y);
    });

    it('should handle a stack of 3+ stages correctly (Top, Middle, Bottom styles)', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [createCheck('C1', valueDataMap)],
        stages: [
          createStage('S_B', ['C1']), // Will be Middle
          createStage('S_C', ['C1']), // Will be Bottom
          createStage('S_A', ['C1']), // Will be Top
        ],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build();

      const middleNode = nodes.find((n) => n.id === 'S_B')!;

      // Verify positioning logic holds
      const top = nodes.find((n) => n.id === 'S_A')!;
      const bottom = nodes.find((n) => n.id === 'S_C')!;
      const c1 = nodes.find((n) => n.id === 'C1')!;
      expect(top.position.y).toBeLessThan(middleNode.position.y);
      expect(middleNode.position.y).toBeLessThan(bottom.position.y);

      // Middle and bottom stages draw a 1px top border to visually separate stacked stages
      expect(top.style?.borderBottom).toBe('none');
      expect(middleNode.style?.borderTop).toContain('1px solid');
      expect(middleNode.style?.borderBottom).toBe('none');
      expect(bottom.style?.borderTop).toContain('1px solid');
      expect(bottom.style?.borderBottom).toBe('none');

      // Stacked stages inherit COMMON_NODE_PROPERTIES.zIndex = 2; grouped check sits at zIndex 3.
      expect(top.style?.zIndex).toBeUndefined();
      expect(middleNode.style?.zIndex).toBeUndefined();
      expect(bottom.style?.zIndex).toBeUndefined();
      expect(c1.style?.zIndex).toBe(3);
    });

    it('should treat stages assigned to multiple checks as standalone but create edges for them', () => {
      // Builder logic filters out stages with assignments.length !== 1 from groups.
      const valueDataMap: Map<string, ValueData> = new Map();

      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('C1', valueDataMap),
          createCheck('C2', valueDataMap),
        ],
        stages: [createStage('S_Multi', ['C1', 'C2'])],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes, edges } = new TurboCIGraphBuilder(
        graph,
        valueDataMap,
      ).build({
        showAssignmentEdges: true,
      });
      const sMulti = nodes.find((n) => n.id === 'S_Multi')!;
      const c1 = nodes.find((n) => n.id === 'C1')!;

      expect(sMulti.data.isGrouped).toBeFalsy();
      expect(sMulti.data.label).toBe(
        `${ASSIGNMENT_GLYPHS[AssignmentType.EXECUTION]} Stage: S_Multi`,
      );
      expect(c1.data.isGrouped).toBeFalsy();

      expect(edges).toHaveLength(2);
      expect(edges[0].id).toBe('assignment-S_Multi-C1');
      expect(edges[0].zIndex).toBe(0);
      expect(edges[0].data?.isAssignment).toBeTruthy();
      // Explicit assignments default to goal state FINAL => execution.
      expect(edges[0].data?.assignmentType).toBe(AssignmentType.EXECUTION);
      expect(edges[0].style?.strokeWidth).toBe(1.5);
      expect(edges[0].style?.strokeDasharray).toBe(
        ASSIGNMENT_EDGE_APPEARANCE[AssignmentType.EXECUTION].strokeDasharray,
      );
      expect(edges[0].style?.pointerEvents).toBe('none');
      expect(edges[0].interactionWidth).toBe(0);
      expect(edges[0].focusable).toBe(false);
      expect(edges[1].id).toBe('assignment-S_Multi-C2');
      expect(edges[1].zIndex).toBe(0);
      expect(edges[1].data?.isAssignment).toBeTruthy();
      expect(edges[1].data?.assignmentType).toBe(AssignmentType.EXECUTION);
      expect(edges[1].style?.strokeWidth).toBe(1.5);
      expect(edges[1].style?.pointerEvents).toBe('none');
      expect(edges[1].interactionWidth).toBe(0);
      expect(edges[1].focusable).toBe(false);
    });

    it('draws invisible assignment edges when showAssignmentEdges is false', () => {
      // Builder logic filters out stages with assignments.length !== 1 from groups.
      const valueDataMap: Map<string, ValueData> = new Map();

      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('C1', valueDataMap),
          createCheck('C2', valueDataMap),
        ],
        stages: [createStage('S_Multi', ['C1', 'C2'])],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes, edges } = new TurboCIGraphBuilder(
        graph,
        valueDataMap,
      ).build({
        showAssignmentEdges: false,
      });
      const sMulti = nodes.find((n) => n.id === 'S_Multi')!;
      const c1 = nodes.find((n) => n.id === 'C1')!;

      expect(sMulti.data.isGrouped).toBeFalsy();
      expect(c1.data.isGrouped).toBeFalsy();

      expect(edges).toHaveLength(2);
      expect(edges[0].id).toBe('assignment-S_Multi-C1');
      expect(edges[0].zIndex).toBe(0);
      expect(edges[0].data?.isAssignment).toBeTruthy();
      expect(edges[0].style?.strokeWidth).toBe(0);
      expect(edges[0].style?.pointerEvents).toBe('none');
      expect(edges[0].interactionWidth).toBe(0);
      expect(edges[0].focusable).toBe(false);
      expect(edges[1].id).toBe('assignment-S_Multi-C2');
      expect(edges[1].zIndex).toBe(0);
      expect(edges[1].data?.isAssignment).toBeTruthy();
      expect(edges[1].style?.strokeWidth).toBe(0);
      expect(edges[1].style?.pointerEvents).toBe('none');
      expect(edges[1].interactionWidth).toBe(0);
      expect(edges[1].focusable).toBe(false);
    });

    it('should treat stages assigned to zero checks as standalone', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [],
        stages: [createStage('S_None')],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build();
      const sNone = nodes.find((n) => n.id === 'S_None')!;
      expect(sNone.data.isGrouped).toBeFalsy();
      expect(sNone.data.label).toBe('Stage: S_None');
    });
  });

  describe('Derived assignments and lifecycle layout', () => {
    const EXEC_GLYPH = ASSIGNMENT_GLYPHS[AssignmentType.EXECUTION];
    const EDIT_GLYPH = ASSIGNMENT_GLYPHS[AssignmentType.EDITING];

    const stageWithEdges = (
      id: string,
      conditionalEdges: ConditionalCheckDependency[],
      stageDeps: StageId[] = [],
    ): Stage => createStage(id, [], [], stageDeps, conditionalEdges);

    const passingCheck = (
      id: string,
      vdm: Map<string, ValueData>,
      deps: CheckId[],
      kind = CheckKind.CHECK_KIND_TEST,
    ): Check => createCheck(id, vdm, kind, deps, [], true);

    const buildGraph = (
      makeChecks: (valueDataMap: Map<string, ValueData>) => Check[],
      stages: Stage[],
      options?: Parameters<TurboCIGraphBuilder['build']>[0],
    ) => {
      const valueDataMap = new Map<string, ValueData>();
      const graph = {
        id: '',
        checks: makeChecks(valueDataMap),
        stages,
      } as unknown as TurboCIGraphWorkPlan;
      return {
        graph,
        valueDataMap,
        ...new TurboCIGraphBuilder(graph, valueDataMap).build(options),
      };
    };

    it('stacks stages with WAITING dependencies onto their checks as execution assignments', () => {
      const kickoffCheckId = createCheckIdentifier('KickoffCheck');
      const buildCheckId = createCheckIdentifier('BuildCheck');
      const exonerationCheckId = createCheckIdentifier('exoneration-check-1');
      const atpTestStageId = createStageIdentifier('atp-test-1');

      const { nodes, edges } = buildGraph(
        (vdm) => [
          createCheck('KickoffCheck', vdm, CheckKind.CHECK_KIND_SOURCE),
          createCheck('BuildCheck', vdm, CheckKind.CHECK_KIND_BUILD, [
            kickoffCheckId,
          ]),
          createCheck(
            'exoneration-check-1',
            vdm,
            CheckKind.CHECK_KIND_ANALYSIS,
          ),
        ],
        [
          stageWithEdges('KickoffStage', [
            { check: kickoffCheckId, onState: CheckState.CHECK_STATE_WAITING },
          ]),
          stageWithEdges('S_Exec', [
            { check: buildCheckId, onState: CheckState.CHECK_STATE_WAITING },
          ]),
          createStage('atp-test-1', [], [buildCheckId]),
          stageWithEdges(
            'debug-ai-stage-1',
            [
              {
                check: exonerationCheckId,
                onState: CheckState.CHECK_STATE_WAITING,
              },
            ],
            [atpTestStageId],
          ),
        ],
      );

      const kickoffStage = nodes.find((n) => n.id === 'KickoffStage')!;
      const kickoffCheck = nodes.find((n) => n.id === 'KickoffCheck')!;
      const execStage = nodes.find((n) => n.id === 'S_Exec')!;
      const buildCheck = nodes.find((n) => n.id === 'BuildCheck')!;
      const atpStage = nodes.find((n) => n.id === 'atp-test-1')!;
      const debugAiStage = nodes.find((n) => n.id === 'debug-ai-stage-1')!;
      const exonerationCheck = nodes.find(
        (n) => n.id === 'exoneration-check-1',
      )!;

      expect(kickoffStage.data.isGrouped).toBe(true);
      expect(kickoffCheck.data.isGrouped).toBe(true);
      expect(kickoffStage.data.label).toBe(`${EXEC_GLYPH} Stage: KickoffStage`);
      expect(kickoffStage.position.x).toBe(kickoffCheck.position.x);
      expect(kickoffStage.position.y).toBeLessThan(kickoffCheck.position.y);

      expect(execStage.data.isGrouped).toBe(true);
      expect(buildCheck.data.isGrouped).toBe(true);
      expect(execStage.data.label).toBe(`${EXEC_GLYPH} Stage: S_Exec`);
      expect(execStage.data.fullLabel).toBe('Stage: S_Exec');
      expect(execStage.position.x).toBe(buildCheck.position.x);
      expect(execStage.position.y).toBeLessThan(buildCheck.position.y);

      expect(debugAiStage.data.isGrouped).toBe(true);
      expect(exonerationCheck.data.isGrouped).toBe(true);
      expect(debugAiStage.data.label).toBe(
        `${EXEC_GLYPH} Stage: debug-ai-stage-1`,
      );
      expect(debugAiStage.position.x).toBe(exonerationCheck.position.x);
      expect(debugAiStage.position.y).toBeLessThan(exonerationCheck.position.y);
      expect(buildCheck.position.x).toBeLessThan(atpStage.position.x);
      expect(atpStage.position.x).toBeLessThan(exonerationCheck.position.x);

      expect(edges.map((e) => e.id).sort()).toEqual([
        'dep-BuildCheck-atp-test-1',
        'dep-KickoffCheck-BuildCheck',
        'dep-atp-test-1-debug-ai-stage-1',
      ]);
    });

    it('keeps 1-to-1 PLANNING edges unstacked upstream with visible editing edges', () => {
      const c1Ident = createCheckIdentifier('C1');

      const { nodes, edges } = buildGraph(
        (vdm) => [createCheck('C1', vdm)],
        [
          stageWithEdges('S_Plan', [
            { check: c1Ident, onState: CheckState.CHECK_STATE_PLANNING },
          ]),
          stageWithEdges('S_Exec', [
            { check: c1Ident, onState: CheckState.CHECK_STATE_WAITING },
          ]),
        ],
        { showAssignmentEdges: false },
      );

      const plan = nodes.find((n) => n.id === 'S_Plan')!;
      const exec = nodes.find((n) => n.id === 'S_Exec')!;
      const c1 = nodes.find((n) => n.id === 'C1')!;

      expect(plan.data.isGrouped).toBe(false);
      expect(exec.data.isGrouped).toBe(true);
      expect(c1.data.isGrouped).toBe(true);
      expect(plan.position.x).toBeLessThan(c1.position.x);
      expect(exec.position.x).toBe(c1.position.x);
      expect(exec.position.y).toBeLessThan(c1.position.y);
      expect(plan.data.label).toBe(`${EDIT_GLYPH} Stage: S_Plan`);
      expect(exec.data.label).toBe(`${EXEC_GLYPH} Stage: S_Exec`);

      expect(edges.map((e) => e.id)).toEqual(['assignment-S_Plan-C1']);
      for (const edge of edges) {
        expect(edge.data?.assignmentType).toBe(AssignmentType.EDITING);
        expect(edge.style?.strokeWidth).toBe(1.5);
        expect(edge.style?.stroke).toBe(
          ASSIGNMENT_EDGE_APPEARANCE[AssignmentType.EDITING].color,
        );
        expect(edge.style?.strokeDasharray).toBe(
          ASSIGNMENT_EDGE_APPEARANCE[AssignmentType.EDITING].strokeDasharray,
        );
        expect(edge.markerEnd).toBeDefined();
      }
    });

    it('never auto-hides stages with EDITING assignments while hiding leaf execution-only stages on collapsed checks', () => {
      const b1Ident = createCheckIdentifier('B1');
      const t1Ident = createCheckIdentifier('T1');
      const t2Ident = createCheckIdentifier('T2');

      const { nodes, edges } = buildGraph(
        (vdm) => [
          createCheck('B1', vdm),
          passingCheck('T1', vdm, [b1Ident]),
          passingCheck('T2', vdm, [b1Ident]),
        ],
        [
          stageWithEdges('S_Plan_T1', [
            { check: t1Ident, onState: CheckState.CHECK_STATE_PLANNING },
          ]),
          stageWithEdges('S_Mixed_Collapsed', [
            { check: t1Ident, onState: CheckState.CHECK_STATE_PLANNING },
            { check: t2Ident, onState: CheckState.CHECK_STATE_WAITING },
          ]),
          stageWithEdges('S_Exec_T1', [
            { check: t1Ident, onState: CheckState.CHECK_STATE_WAITING },
          ]),
        ],
        { showAssignmentEdges: false },
      );

      expect(nodes.find((n) => n.id === 'T1')).toBeUndefined();
      expect(nodes.find((n) => n.id === 'S_Plan_T1')).toBeDefined();
      expect(nodes.find((n) => n.id === 'S_Mixed_Collapsed')).toBeDefined();
      expect(nodes.find((n) => n.id === 'S_Exec_T1')).toBeUndefined();
      expect(
        edges.some((e) => e.source === 'S_Exec_T1' || e.target === 'S_Exec_T1'),
      ).toBe(false);

      const planEdge = edges.find((e) =>
        e.id.startsWith('assignment-S_Plan_T1-'),
      )!;
      expect(planEdge.style?.strokeWidth).toBe(1.5);
      expect(planEdge.data?.assignmentType).toBe(AssignmentType.EDITING);
    });

    it('excludes WorkNodeBridge from derived assignments and preserves left-to-right Postsubmit layout both expanded and collapsed', () => {
      const kickoffCheckId = createCheckIdentifier('KickoffCheck');

      const createBridgeStage = (id: string, check: CheckId): Stage =>
        Stage.fromPartial({
          identifier: { workPlan: WORKPLAN, id, isWorknode: true },
          args: { typeUrl: TYPE_URL_WORKNODE_BRIDGE },
          dependencies: {
            edges: [
              {
                check: {
                  identifier: check,
                  condition: { onState: CheckState.CHECK_STATE_WAITING },
                },
              },
            ],
          },
        });

      const collapsed = buildGraph(
        (vdm) => [
          createCheck('KickoffCheck', vdm, CheckKind.CHECK_KIND_SOURCE),
          ...[1, 2].map((i) =>
            passingCheck(
              `TargetBuild_${i}`,
              vdm,
              [kickoffCheckId],
              CheckKind.CHECK_KIND_BUILD,
            ),
          ),
        ],
        [
          stageWithEdges('KickoffStage', [
            { check: kickoffCheckId, onState: CheckState.CHECK_STATE_WAITING },
          ]),
          ...[1, 2].flatMap((i) => {
            const check = createCheckIdentifier(`TargetBuild_${i}`);
            return [
              stageWithEdges(`ManageTargetBuild_${i}`, [
                { check, onState: CheckState.CHECK_STATE_WAITING },
              ]),
              createBridgeStage(`WorkNodeBridge_${i}`, check),
              createStage(
                `SUBMITTED_BUILD_${i}`,
                [],
                [],
                [
                  {
                    workPlan: WORKPLAN,
                    id: `WorkNodeBridge_${i}`,
                    isWorknode: true,
                  },
                ],
              ),
            ];
          }),
        ],
      );

      const { groupIdToChecks } = getTopologyGroups(collapsed.graph);
      const buildGroupId = Array.from(groupIdToChecks.keys()).find(
        (k) => groupIdToChecks.get(k)!.length === 2,
      )!;

      // 1. Expanded: ManageTargetBuild stacks onto TargetBuild, WorkNodeBridge stays plain downstream stage.
      const expanded = new TurboCIGraphBuilder(
        collapsed.graph,
        collapsed.valueDataMap,
      ).build({
        groupModes: new Map([[buildGroupId, GroupMode.EXPANDED]]),
      });

      const expManage1 = expanded.nodes.find(
        (n) => n.id === 'ManageTargetBuild_1',
      )!;
      const expBuild1 = expanded.nodes.find((n) => n.id === 'TargetBuild_1')!;
      const expBridge1 = expanded.nodes.find(
        (n) => n.id === 'WorkNodeBridge_1',
      )!;
      const expSubmitted1 = expanded.nodes.find(
        (n) => n.id === 'SUBMITTED_BUILD_1',
      )!;

      expect(expManage1.data.isGrouped).toBe(true);
      expect(expManage1.data.label).toContain(EXEC_GLYPH);
      expect(expBridge1.data.isGrouped).toBe(false);
      expect(expBridge1.data.label).not.toContain(EXEC_GLYPH);
      expect(expBuild1.position.x).toBeLessThan(expBridge1.position.x);
      expect(expBridge1.position.x).toBeLessThan(expSubmitted1.position.x);
      expect(
        expanded.edges.find(
          (e) => e.id === 'dep-TargetBuild_1-WorkNodeBridge_1',
        ),
      ).toBeDefined();

      // 2. Collapsed (default COLLAPSE_SUCCESS_ONLY): ManageTargetBuild hides, while
      // WorkNodeBridge stays right of the collapsed pill without jumping to Rank 0.
      const collapsedPillId = `collapsed-group-${buildGroupId}-success`;
      const colKickoff = collapsed.nodes.find((n) => n.id === 'KickoffCheck')!;
      const colPill = collapsed.nodes.find((n) => n.id === collapsedPillId)!;
      const colBridge1 = collapsed.nodes.find(
        (n) => n.id === 'WorkNodeBridge_1',
      )!;
      const colSubmitted1 = collapsed.nodes.find(
        (n) => n.id === 'SUBMITTED_BUILD_1',
      )!;

      expect(
        collapsed.nodes.find((n) => n.id === 'ManageTargetBuild_1'),
      ).toBeUndefined();
      expect(colBridge1.data.label).not.toContain(EXEC_GLYPH);
      expect(colKickoff.position.x).toBeLessThan(colPill.position.x);
      expect(colPill.position.x).toBeLessThan(colBridge1.position.x);
      expect(colBridge1.position.x).toBeLessThan(colSubmitted1.position.x);
      expect(
        collapsed.edges.find(
          (e) => e.id === `dep-${collapsedPillId}-WorkNodeBridge_1`,
        ),
      ).toBeDefined();
    });

    it('draws the single surviving assignment edge when filtering leaves one target check visible', () => {
      const c1Ident = createCheckIdentifier('C1');
      const c2Ident = createCheckIdentifier('C2');

      const { nodes, edges } = buildGraph(
        (vdm) => [createCheck('C1', vdm)],
        [
          stageWithEdges('S_Multi', [
            { check: c1Ident, onState: CheckState.CHECK_STATE_WAITING },
            { check: c2Ident, onState: CheckState.CHECK_STATE_WAITING },
          ]),
        ],
        { showAssignmentEdges: false },
      );

      expect(nodes.find((n) => n.id === 'S_Multi')?.data.isGrouped).toBe(false);
      expect(edges).toHaveLength(1);
      expect(edges[0].id).toBe('assignment-S_Multi-C1');
      expect(edges[0].style?.strokeWidth).toBe(1.5);
      expect(edges[0].markerEnd).toBeDefined();
    });

    it('distinguishes editing and execution edges for a stage with mixed assignments', () => {
      const c1Ident = createCheckIdentifier('C1');
      const c2Ident = createCheckIdentifier('C2');

      const { nodes, edges } = buildGraph(
        (vdm) => [createCheck('C1', vdm), createCheck('C2', vdm)],
        [
          stageWithEdges('S_Mixed', [
            { check: c1Ident, onState: CheckState.CHECK_STATE_PLANNING },
            { check: c2Ident, onState: CheckState.CHECK_STATE_WAITING },
          ]),
        ],
        { showAssignmentEdges: true },
      );

      const s = nodes.find((n) => n.id === 'S_Mixed')!;
      expect(s.data.label).toBe(`${EDIT_GLYPH}${EXEC_GLYPH} Stage: S_Mixed`);

      const edit = edges.find((e) => e.id === 'assignment-S_Mixed-C1')!;
      const exec = edges.find((e) => e.id === 'assignment-S_Mixed-C2')!;
      expect(edit.data?.assignmentType).toBe(AssignmentType.EDITING);
      expect(exec.data?.assignmentType).toBe(AssignmentType.EXECUTION);
      expect(edit.style?.stroke).toBe(
        ASSIGNMENT_EDGE_APPEARANCE[AssignmentType.EDITING].color,
      );
      expect(exec.style?.stroke).toBe(
        ASSIGNMENT_EDGE_APPEARANCE[AssignmentType.EXECUTION].color,
      );
    });

    it('keeps FINAL and unconditioned check dependencies as plain dependency edges', () => {
      const c1Ident = createCheckIdentifier('C1');
      const c2Ident = createCheckIdentifier('C2');

      const { nodes, edges } = buildGraph(
        (vdm) => [createCheck('C1', vdm), createCheck('C2', vdm)],
        [
          createStage(
            'S_Dep',
            [],
            [c2Ident],
            [],
            [{ check: c1Ident, onState: CheckState.CHECK_STATE_FINAL }],
          ),
        ],
        { showAssignmentEdges: true },
      );

      const s = nodes.find((n) => n.id === 'S_Dep')!;
      expect(s.data.isGrouped).toBe(false);
      expect(s.data.label).toBe('Stage: S_Dep');

      expect(edges.map((e) => e.id).sort()).toEqual([
        'dep-C1-S_Dep',
        'dep-C2-S_Dep',
      ]);
      edges.forEach((e) => expect(e.data?.isAssignment).toBeUndefined());
    });

    it('de-duplicates repeated WAITING edges to the same check', () => {
      const c1Ident = createCheckIdentifier('C1');

      const { nodes, edges } = buildGraph(
        (vdm) => [createCheck('C1', vdm)],
        [
          createStage(
            'S1',
            ['C1'],
            [],
            [],
            [{ check: c1Ident, onState: CheckState.CHECK_STATE_WAITING }],
          ),
        ],
        { showAssignmentEdges: true },
      );

      expect(nodes.find((n) => n.id === 'S1')?.data.isGrouped).toBe(true);
      expect(nodes.find((n) => n.id === 'C1')?.data.isGrouped).toBe(true);
      expect(edges).toHaveLength(0);
    });

    it('keeps execution stages with dependents visible on collapsed groups and deduplicates per-pill edges', () => {
      const b1Ident = createCheckIdentifier('B1');
      const b2Ident = createCheckIdentifier('B2');
      const t1Ident = createCheckIdentifier('T1');
      const t2Ident = createCheckIdentifier('T2');
      const u1Ident = createCheckIdentifier('U1');

      const { graph, nodes, edges } = buildGraph(
        (vdm) => [
          createCheck('B1', vdm),
          createCheck('B2', vdm),
          passingCheck('T1', vdm, [b1Ident]),
          passingCheck('T2', vdm, [b1Ident]),
          passingCheck('U1', vdm, [b2Ident]),
          passingCheck('U2', vdm, [b2Ident]),
        ],
        [
          // Kept-visible execution stage whose two checks collapse into ONE pill:
          // assignmentTypeByTargetId.size === 1 => single edge is drawn by default.
          stageWithEdges('S_BothSameGroup', [
            { check: t1Ident, onState: CheckState.CHECK_STATE_WAITING },
            { check: t2Ident, onState: CheckState.CHECK_STATE_WAITING },
          ]),
          createStage(
            'S_Down1',
            [],
            [],
            [createStageIdentifier('S_BothSameGroup')],
          ),
          // Mixed PLANNING + WAITING targeting checks in the SAME collapsed pill:
          // deduplicates to one EXECUTION edge (EXECUTION wins over EDITING) and draws it.
          stageWithEdges('S_MixedSameGroup', [
            { check: t1Ident, onState: CheckState.CHECK_STATE_PLANNING },
            { check: t2Ident, onState: CheckState.CHECK_STATE_WAITING },
          ]),
          // Stage targeting checks across TWO collapsed pills (size === 2):
          // edges stay hidden when showAssignmentEdges is false.
          stageWithEdges('S_TwoGroups', [
            { check: t1Ident, onState: CheckState.CHECK_STATE_PLANNING },
            { check: u1Ident, onState: CheckState.CHECK_STATE_PLANNING },
          ]),
        ],
      );

      const { groupIdToChecks } = getTopologyGroups(graph);
      let groupTId = 0;
      groupIdToChecks.forEach((checks, id) => {
        if (checks.some((c) => c.identifier?.id === 'T1')) groupTId = id;
      });
      const collapsedTId = `collapsed-group-${groupTId}-success`;

      const sBoth = nodes.find((n) => n.id === 'S_BothSameGroup')!;
      expect(sBoth.data.isGrouped).toBe(false);
      expect(sBoth.data.label).toBe(`${EXEC_GLYPH} Stage: S_BothSameGroup`);
      expect(
        edges.find((e) => e.id === 'dep-S_BothSameGroup-S_Down1'),
      ).toBeDefined();

      const sameGroupEdges = edges.filter((e) =>
        e.id.startsWith('assignment-S_BothSameGroup-'),
      );
      expect(sameGroupEdges).toHaveLength(1);
      expect(sameGroupEdges[0].id).toBe(
        `assignment-S_BothSameGroup-${collapsedTId}`,
      );
      expect(sameGroupEdges[0].style?.strokeWidth).toBe(1.5);
      expect(sameGroupEdges[0].data?.assignmentType).toBe(
        AssignmentType.EXECUTION,
      );

      const mixedSameGroupEdges = edges.filter((e) =>
        e.id.startsWith('assignment-S_MixedSameGroup-'),
      );
      expect(mixedSameGroupEdges).toHaveLength(1);
      expect(mixedSameGroupEdges[0].style?.strokeWidth).toBe(1.5);
      expect(mixedSameGroupEdges[0].data?.assignmentType).toBe(
        AssignmentType.EXECUTION,
      );

      const twoGroupEdges = edges.filter((e) =>
        e.id.startsWith('assignment-S_TwoGroups-'),
      );
      expect(twoGroupEdges).toHaveLength(2);
      twoGroupEdges.forEach((e) => {
        expect(e.style?.strokeWidth).toBe(0);
      });
    });
  });

  describe('Inter-Group Dependencies', () => {
    it('should draw edges between nodes in different groups', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const b1Ident = createCheckIdentifier('B1');
      // Graph: B1 -> S1 -> T1
      // Expected node order in X axis: B1, S1, T1
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('B1', valueDataMap),
          // T1 assigned to S1 below instead of explicitly modeling the dep on T1 side.
          createCheck('T1', valueDataMap, CheckKind.CHECK_KIND_TEST),
        ],
        stages: [createStage('S1', ['T1'], [b1Ident])],
      } as unknown as TurboCIGraphWorkPlan;

      const { edges, nodes } = new TurboCIGraphBuilder(
        graph,
        valueDataMap,
      ).build();

      expect(nodes).toHaveLength(3);
      // Dagre lays out B1 -> S1 -> T1.
      // ReactFlow edge connects actual nodes B1 -> S1 and S1 -> T1.
      expect(edges).toHaveLength(1);
      expect(edges[0].source).toBe('B1');
      expect(edges[0].target).toBe('S1');

      const b1 = nodes.find((n) => n.id === 'B1')!;
      const s1 = nodes.find((n) => n.id === 'S1')!;
      const t1 = nodes.find((n) => n.id === 'T1')!;

      // Source should be to the left of target based on 'rankdir: LR'
      expect(b1.position.x).toBeLessThan(s1.position.x);
      expect(s1.position.x).toBe(t1.position.x); // Stacked
    });

    it('should draw edges from a stage in one group to a stage in another', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const s1Ident = createStageIdentifier('S1');
      // Group 1: [S1 -> C1]
      // Group 2: [S2 -> C2]
      // Dependency: S2 depends on S1.
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('C1', valueDataMap),
          createCheck('C2', valueDataMap),
        ],
        stages: [
          createStage('S1', ['C1']),
          createStage('S2', ['C2'], [], [s1Ident]),
        ],
      } as unknown as TurboCIGraphWorkPlan;

      const { edges } = new TurboCIGraphBuilder(graph, valueDataMap).build();

      expect(edges).toHaveLength(1);
      expect(edges[0].source).toBe('S1');
      expect(edges[0].target).toBe('S2');
    });

    it('should draw edges from a standalone node to a node inside a group', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const cStandaloneIdent = createCheckIdentifier('C_Standalone');
      // Standalone: C_Standalone
      // Group: [S1 assigned to C1]
      // Dependency: S1 depends on C_Standalone
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('C_Standalone', valueDataMap),
          createCheck('C1', valueDataMap),
        ],
        stages: [createStage('S1', ['C1'], [cStandaloneIdent])],
      } as unknown as TurboCIGraphWorkPlan;

      const { edges, nodes } = new TurboCIGraphBuilder(
        graph,
        valueDataMap,
      ).build();

      // Dagre lays out C_Standalone -> Group(C1)
      const cStandalone = nodes.find((n) => n.id === 'C_Standalone')!;
      const s1 = nodes.find((n) => n.id === 'S1')!;

      // Source should be to the left of target based on 'rankdir: LR'
      expect(cStandalone.position.x).toBeLessThan(s1.position.x);

      expect(edges).toHaveLength(1);
      expect(edges[0].source).toBe('C_Standalone');
      expect(edges[0].target).toBe('S1');
    });
  });

  describe('Node Collapsing', () => {
    it('should assign identical groupId to nodes with identical topology', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const b1Ident = createCheckIdentifier('B1');
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('B1', valueDataMap, CheckKind.CHECK_KIND_BUILD),
          createCheck(
            'T1',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ),
          createCheck(
            'T2',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ),
        ],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { groupIdToChecks } = getTopologyGroups(graph);
      // We expect one group containing T1 and T2 (size 2)
      // And one group containing B1 (size 1)
      const groupT = Array.from(groupIdToChecks.values()).find(
        (checks) => checks.length === 2,
      );
      expect(groupT).toBeDefined();

      const ids = groupT!.map((c) => c.identifier!.id!).sort();
      expect(ids).toEqual(['T1', 'T2']);

      // Force expansion to verify groupId on nodes
      const groupId = Array.from(groupIdToChecks.keys()).find(
        (k) => groupIdToChecks.get(k) === groupT,
      )!;
      const groupModes = new Map([[groupId, GroupMode.EXPANDED]]);
      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build({
        groupModes,
      });

      const t1 = nodes.find((n) => n.id === 'T1')!;
      const t2 = nodes.find((n) => n.id === 'T2')!;

      expect(t1.data.groupId).toBeDefined();
      expect(t1.data.groupId).toBe(groupId);
      expect(t2.data.groupId).toBe(groupId);
    });

    it('should assign identical groupId to nodes with identical topology using backwards-compatible TYPE_URL_BUILD_RESULT', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const b1Ident = createCheckIdentifier('B1');
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('B1', valueDataMap, CheckKind.CHECK_KIND_BUILD),
          createCheck(
            'T1',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
            TYPE_URL_BUILD_RESULT,
          ),
          createCheck(
            'T2',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
            TYPE_URL_BUILD_RESULT,
          ),
        ],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { groupIdToChecks } = getTopologyGroups(graph);
      const groupT = Array.from(groupIdToChecks.values()).find(
        (checks) => checks.length === 2,
      );
      expect(groupT).toBeDefined();

      const groupId = Array.from(groupIdToChecks.keys()).find(
        (k) => groupIdToChecks.get(k) === groupT,
      )!;
      const groupModes = new Map([[groupId, GroupMode.EXPANDED]]);
      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build({
        groupModes,
      });
      const t1 = nodes.find((n) => n.id === 'T1');
      expect(t1?.data.resultStatus).toBe(CheckResultStatus.SUCCESS);
    });

    it('should assign identical groupId to nodes with identical topology regardless of status', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const b1Ident = createCheckIdentifier('B1');
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('B1', valueDataMap, CheckKind.CHECK_KIND_BUILD),
          createCheck(
            'T1',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ), // Success
          createCheck(
            'T2',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            false,
          ), // Failed
        ],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { groupIdToChecks } = getTopologyGroups(graph);
      // T1 and T2 should be in the same group because they share the same parent B1
      const groupT = Array.from(groupIdToChecks.values()).find(
        (checks) => checks.length === 2,
      );
      expect(groupT).toBeDefined();
      const ids = groupT!.map((c) => c.identifier!.id!).sort();
      expect(ids).toEqual(['T1', 'T2']);
    });

    it('should assign different groupIds for unique dependency sets', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const b1Ident = createCheckIdentifier('B1');
      const b2Ident = createCheckIdentifier('B2');

      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('B1', valueDataMap),
          createCheck('B2', valueDataMap),
          createCheck(
            'T1',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ),
          createCheck(
            'T2',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b2Ident],
            [],
            true,
          ),
        ],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      // Ensure nodes are expanded to check IDs
      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build();
      const t1 = nodes.find((n) => n.id === 'T1')!;
      const t2 = nodes.find((n) => n.id === 'T2')!;

      expect(t1.data.groupId).toBeDefined();
      expect(t2.data.groupId).toBeDefined();
      expect(t1.data.groupId).not.toBe(t2.data.groupId);
    });

    it('should collapse successful nodes by default (COLLAPSE_SUCCESS_ONLY)', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const b1Ident = createCheckIdentifier('B1');
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('B1', valueDataMap),
          createCheck(
            'T1',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ),
          createCheck(
            'T2',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ),
        ],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      // Default behavior is COLLAPSE_SUCCESS_ONLY
      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build();

      // T1 and T2 should be gone
      expect(nodes.find((n) => n.id === 'T1')).toBeUndefined();
      expect(nodes.find((n) => n.id === 'T2')).toBeUndefined();

      // Find the group ID
      const { groupIdToChecks } = getTopologyGroups(graph);
      const groupId = Array.from(groupIdToChecks.keys()).find(
        (k) => groupIdToChecks.get(k)!.length === 2,
      )!;

      // Group node should exist
      const groupNodeId = `collapsed-group-${groupId}-success`;
      const groupNode = nodes.find((n) => n.id === groupNodeId);
      expect(groupNode).toBeDefined();
      expect(groupNode?.data.isCollapsed).toBe(true);
    });

    it('should generate correct labels for collapsed groups', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const b1Ident = createCheckIdentifier('B1');
      const b2Ident = createCheckIdentifier('B2');
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('B1', valueDataMap),
          createCheck('B2', valueDataMap),
          // Group 1: 2 Success Builds
          createCheck(
            'SB1',
            valueDataMap,
            CheckKind.CHECK_KIND_BUILD,
            [b1Ident],
            [],
            true,
          ),
          createCheck(
            'SB2',
            valueDataMap,
            CheckKind.CHECK_KIND_BUILD,
            [b1Ident],
            [],
            true,
          ),
          // Group 2: 2 Failed Tests
          createCheck(
            'FT1',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b2Ident],
            [],
            false,
          ),
          createCheck(
            'FT2',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b2Ident],
            [],
            false,
          ),
        ],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { groupIdToChecks } = getTopologyGroups(graph);
      let failGroupId: number;
      let successGroupId: number;

      groupIdToChecks.forEach((checks, id) => {
        if (checks.some((c) => c.identifier?.id === 'FT1')) failGroupId = id;
        if (checks.some((c) => c.identifier?.id === 'SB1')) successGroupId = id;
      });

      // We explicitly collapse the failed group to check the label for mixed/failed groups.
      // The successful group collapses by default.
      const groupModes = new Map([[failGroupId!, GroupMode.COLLAPSE_ALL]]);

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build({
        groupModes,
      });

      const successNode = nodes.find(
        (n) => n.id === `collapsed-group-${successGroupId}-success`,
      );
      const failNode = nodes.find(
        (n) => n.id === `collapsed-group-${failGroupId}`,
      );

      expect(successNode?.data.label).toBe('2 successful builds');
      expect(successNode?.data.fullLabel).toBe('2 successful builds');
      expect(failNode?.data.label).toBe('2 failed tests');
      expect(failNode?.data.fullLabel).toBe('2 failed tests');
    });

    it('should map parents to child group IDs', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const b1Ident = createCheckIdentifier('B1');
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('B1', valueDataMap),
          // Group 1: Successful T1, T2
          createCheck(
            'T1',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ),
          createCheck(
            'T2',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ),
        ],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { parentToGroupIds, groupIdToChecks } = getTopologyGroups(graph);
      expect(parentToGroupIds.has('B1')).toBe(true);

      const groupIds = parentToGroupIds.get('B1')!;
      expect(groupIds.length).toBe(1);

      const checks = groupIdToChecks.get(groupIds[0])!;
      expect(checks.length).toBe(2);
    });

    it('should redirect edges from collapsed nodes', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      // S1 depends on T1. T1 is collapsed with T2.
      // S1 should depend on the Group Node.

      const b1Ident = createCheckIdentifier('B1');
      const t1Ident = createCheckIdentifier('T1');

      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('B1', valueDataMap),
          createCheck(
            'T1',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ),
          createCheck(
            'T2',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ),
        ],
        stages: [createStage('S_Downstream', [], [t1Ident])],
      } as unknown as TurboCIGraphWorkPlan;

      const { groupIdToChecks } = getTopologyGroups(graph);
      const groupId = Array.from(groupIdToChecks.keys()).find(
        (k) => groupIdToChecks.get(k)!.length === 2,
      )!;

      // Default behavior collapses T1/T2 into a success group
      const { edges } = new TurboCIGraphBuilder(graph, valueDataMap).build();

      const groupNodeId = `collapsed-group-${groupId}-success`;
      const edge = edges.find(
        (e) => e.source === groupNodeId && e.target === 'S_Downstream',
      );
      expect(edge).toBeDefined();
    });

    it('should NOT collapse nodes with identical parents but different children', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const b1Ident = createCheckIdentifier('B1');
      const t1Ident = createCheckIdentifier('T1');
      const t2Ident = createCheckIdentifier('T2');

      // T1 and T2 have the same parent (B1), but T1 -> C_Child1 and T2 -> C_Child2.
      // They should NOT collapse.
      const graph: TurboCIGraphWorkPlan = {
        id: '',
        checks: [
          createCheck('B1', valueDataMap),
          createCheck(
            'T1',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ),
          createCheck(
            'T2',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ),
          createCheck(
            'C_Child1',
            valueDataMap,
            CheckKind.CHECK_KIND_ANALYSIS,
            [t1Ident],
            [],
            true,
          ),
          createCheck(
            'C_Child2',
            valueDataMap,
            CheckKind.CHECK_KIND_ANALYSIS,
            [t2Ident],
            [],
            true,
          ),
        ],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { groupIdToChecks } = getTopologyGroups(graph);
      // T1 and T2 should NOT be in the same group because they have different children
      const groupT = Array.from(groupIdToChecks.values()).find(
        (checks) => checks.length === 2,
      );
      expect(groupT).toBeUndefined();
    });

    it('should collapse nodes with identical parents AND identical children', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const b1Ident = createCheckIdentifier('B1');
      const t1Ident = createCheckIdentifier('T1');
      const t2Ident = createCheckIdentifier('T2');

      // T1 and T2 have same parent (B1) and both feed into C_Common.
      // They SHOULD collapse.
      const graph: TurboCIGraphWorkPlan = {
        checks: [
          createCheck('B1', valueDataMap),
          createCheck(
            'T1',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ),
          createCheck(
            'T2',
            valueDataMap,
            CheckKind.CHECK_KIND_TEST,
            [b1Ident],
            [],
            true,
          ),
          createCheck('C_Common', valueDataMap, CheckKind.CHECK_KIND_BUILD, [
            t1Ident,
            t2Ident,
          ]),
        ],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { groupIdToChecks } = getTopologyGroups(graph);
      const groupT = Array.from(groupIdToChecks.values()).find(
        (checks) => checks.length === 2,
      );
      expect(groupT).toBeDefined();
    });
  });

  describe('Layout Determinism', () => {
    it('should produce identical node coordinates regardless of input array order', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      // 1. Define identifiers for dependencies
      const c1Ident = createCheckIdentifier('C1');
      const c2Ident = createCheckIdentifier('C2');
      const s1Ident = createStageIdentifier('S1');

      // 2. Create mock checks and stages
      const checkA = createCheck('C1', valueDataMap);
      const checkB = createCheck(
        'C2',
        valueDataMap,
        CheckKind.CHECK_KIND_BUILD,
        [s1Ident],
      );
      const checkC = createCheck(
        'C3',
        valueDataMap,
        CheckKind.CHECK_KIND_TEST,
        [c1Ident],
      );

      const stageA = createStage('S1', ['C1']);
      const stageB = createStage('S2', [], [c2Ident]);

      const checks = [checkA, checkB, checkC];
      const stages = [stageA, stageB];

      // 3. Construct Graph 1 (Order A)
      const graph1: TurboCIGraphWorkPlan = {
        id: 'test-plan',
        checks: [...checks],
        stages: [...stages],
      } as unknown as TurboCIGraphWorkPlan;

      // 4. Construct Graph 2 (Shuffled Order B)
      const graph2: TurboCIGraphWorkPlan = {
        id: 'test-plan',
        checks: [checkB, checkC, checkA],
        stages: [stageB, stageA],
      } as unknown as TurboCIGraphWorkPlan;

      // 5. Build layouts
      const layout1 = new TurboCIGraphBuilder(graph1, valueDataMap).build();
      const layout2 = new TurboCIGraphBuilder(graph2, valueDataMap).build();

      // Helper to extract coordinates and sort them by ID for comparison
      const getPositions = (nodes: ChronicleNode[]) =>
        nodes
          .map((n) => ({ id: n.id, x: n.position.x, y: n.position.y }))
          .sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));

      const pos1 = getPositions(layout1.nodes);
      const pos2 = getPositions(layout2.nodes);

      // 6. Assert that coordinates are identical
      expect(pos1).toEqual(pos2);
    });
  });

  describe('Stage color styling', () => {
    it('applies success/failure colors to stages based on resolved status', () => {
      const valueDataMap: Map<string, ValueData> = new Map();

      const stage1: Stage = {
        identifier: { id: 'S1' },
        state: StageState.STAGE_STATE_FINAL,
        concludedReason:
          StageConcludedReason.STAGE_CONCLUDED_REASON_ATTEMPT_COMPLETE,
        assignments: [],
        dependencies: { edges: [] },
      } as unknown as Stage;

      const stage2: Stage = {
        identifier: { id: 'S2' },
        state: StageState.STAGE_STATE_FINAL,
        concludedReason:
          StageConcludedReason.STAGE_CONCLUDED_REASON_NO_RETRIES_LEFT,
        assignments: [],
        dependencies: { edges: [] },
      } as unknown as Stage;

      const graph: TurboCIGraphWorkPlan = {
        id: 'test-plan',
        checks: [],
        stages: [stage1, stage2],
      } as unknown as TurboCIGraphWorkPlan;

      const layout = new TurboCIGraphBuilder(graph, valueDataMap).build();
      const s1Node = layout.nodes.find((n) => n.id === 'S1');
      const s2Node = layout.nodes.find((n) => n.id === 'S2');

      expect(s1Node?.data.resultStatus).toBe(StageResultStatus.SUCCESS);
      expect(s1Node?.style?.background).toBe('var(--success-bg-color)');

      expect(s2Node?.data.resultStatus).toBe(StageResultStatus.FAILURE);
      expect(s2Node?.style?.background).toBe('var(--failure-bg-color)');
    });

    it('correctly styles legacy worknode stages with non-S IDs and workOutput failure', () => {
      const stage: Stage = {
        identifier: {
          id: '54800030922427515',
          isWorknode: true,
        },
        state: StageState.STAGE_STATE_FINAL,
        concludedReason:
          StageConcludedReason.STAGE_CONCLUDED_REASON_ATTEMPT_COMPLETE,
        legacy: {
          worknode: {
            digest: 'digest-fail',
          },
        },
        assignments: [],
        dependencies: { edges: [] },
      } as unknown as Stage;

      const valueDataMap = new Map<string, ValueData>([
        [
          'digest-fail',
          ValueData.fromPartial({
            json: {
              value: JSON.stringify({
                workExecutorType: 'PENDING_CHANGE_BUILD',
                workParameters: {},
                workOutput: {
                  success: false,
                  displayMessage: 'Skipped by PresubmitResultWatcher',
                },
              }),
            },
          }),
        ],
      ]);

      const graph: TurboCIGraphWorkPlan = {
        id: 'test-plan',
        checks: [],
        stages: [stage],
      } as unknown as TurboCIGraphWorkPlan;

      const layout = new TurboCIGraphBuilder(graph, valueDataMap).build();
      const node = layout.nodes.find((n) => n.id === '54800030922427515');

      expect(node?.data.resultStatus).toBe(StageResultStatus.FAILURE);
      expect(node?.style?.background).toBe('var(--failure-bg-color)');
      expect(node?.style?.borderTop).toBe('1px solid var(--failure-color)');
    });
  });

  describe('Compact Vertical Layout', () => {
    const NODE_HEIGHT = 32;
    const EFFECTIVE_NODE_HEIGHT = 31;
    const NODE_SEP = 25;
    const MARGIN_Y = 20;

    const createExpandedGroupModes = (
      graph: TurboCIGraphWorkPlan,
    ): Map<number, GroupMode> => {
      const { groupIdToChecks } = getTopologyGroups(graph);
      return new Map<number, GroupMode>(
        Array.from(groupIdToChecks.keys()).map((id) => [
          id,
          GroupMode.EXPANDED,
        ]),
      );
    };

    const getAssignmentGroupKey = (node: ChronicleNode): string | undefined => {
      if (!node.data.isGrouped || !node.data.view) return undefined;
      return isStage(node.data.view)
        ? getStageAssignments(node.data.view)[0]?.checkId
        : node.id;
    };

    const assertValidColumnSpacing = (nodes: ChronicleNode[]) => {
      const cols = new Map<number, ChronicleNode[]>();
      for (const node of nodes) {
        expect(Number.isFinite(node.position.x)).toBe(true);
        expect(Number.isFinite(node.position.y)).toBe(true);
        const x = node.position.x;
        const col = cols.get(x);
        if (col) {
          col.push(node);
        } else {
          cols.set(x, [node]);
        }
      }

      for (const colNodes of cols.values()) {
        colNodes.sort((a, b) => a.position.y - b.position.y);
        for (let i = 1; i < colNodes.length; i++) {
          const prev = colNodes[i - 1];
          const curr = colNodes[i];
          const dy = curr.position.y - prev.position.y;
          const prevGroupKey = getAssignmentGroupKey(prev);
          const currGroupKey = getAssignmentGroupKey(curr);
          const isSameGroupStack =
            prevGroupKey !== undefined && prevGroupKey === currGroupKey;
          if (isSameGroupStack) {
            expect(dy).toBeCloseTo(EFFECTIVE_NODE_HEIGHT, 4);
          } else {
            expect(dy).toBeGreaterThanOrEqual(NODE_HEIGHT + NODE_SEP - 1e-4);
          }
        }
      }
    };

    const getBoundingHeight = (nodes: ChronicleNode[]) => {
      const minTop = Math.min(...nodes.map((n) => n.position.y));
      const maxBot = Math.max(...nodes.map((n) => n.position.y + NODE_HEIGHT));
      return { minTop, height: maxBot - minTop };
    };

    it('keeps dense cross-connected bipartite graphs compact without overlaps', () => {
      const valueDataMap = new Map<string, ValueData>();
      const numPerCol = 20;

      // Expand every node into distinct topology by giving each L1 node a unique child
      // so collapsing does not merge them, testing dense all-to-all cross connections.
      const layer0 = Array.from({ length: numPerCol }, (_, i) =>
        createCheck(`L0_${i}`, valueDataMap, CheckKind.CHECK_KIND_BUILD),
      );
      const l0Idents = layer0.map((c) => c.identifier!);
      const layer1 = Array.from({ length: numPerCol }, (_, i) =>
        createCheck(
          `L1_${i}`,
          valueDataMap,
          CheckKind.CHECK_KIND_TEST,
          l0Idents,
        ),
      );

      const graph: TurboCIGraphWorkPlan = {
        id: 'dense-bipartite',
        checks: [...layer0, ...layer1],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build({
        groupModes: createExpandedGroupModes(graph),
      });

      assertValidColumnSpacing(nodes);
      const { minTop, height } = getBoundingHeight(nodes);
      expect(minTop).toBeCloseTo(MARGIN_Y, 4);
      // 20 nodes * 32px + 19 * 25px = 1115px (previously > 8000px with Dagre dummy-rank bloat).
      expect(height).toBeCloseTo(
        numPerCol * NODE_HEIGHT + (numPerCol - 1) * NODE_SEP,
        2,
      );
    });

    it('keeps multi-layer cross-connected DAGs with skip-rank edges compact', () => {
      const valueDataMap = new Map<string, ValueData>();
      const layers = 4;
      const nodesPerLayer = 15;
      const checks: Check[] = [];

      for (let l = 0; l < layers; l++) {
        for (let i = 0; i < nodesPerLayer; i++) {
          const deps: CheckId[] = [];
          if (l > 0) {
            for (let k = 0; k < 5; k++) {
              deps.push(
                createCheckIdentifier(`N_${l - 1}_${(i + k) % nodesPerLayer}`),
              );
            }
          }
          if (l > 1) {
            deps.push(createCheckIdentifier(`N_${l - 2}_${i}`));
          }
          checks.push(
            createCheck(
              `N_${l}_${i}`,
              valueDataMap,
              CheckKind.CHECK_KIND_BUILD,
              deps,
            ),
          );
        }
      }

      const graph: TurboCIGraphWorkPlan = {
        id: 'multi-layer-skip',
        checks,
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build({
        groupModes: createExpandedGroupModes(graph),
      });

      assertValidColumnSpacing(nodes);
      const { minTop, height } = getBoundingHeight(nodes);
      expect(minTop).toBeCloseTo(MARGIN_Y, 4);
      const tightColHeight =
        nodesPerLayer * NODE_HEIGHT + (nodesPerLayer - 1) * NODE_SEP;
      expect(height).toBeLessThanOrEqual(tightColHeight * 1.15);
    });

    it('centers parents and sinks against fan-out / fan-in children', () => {
      const valueDataMap = new Map<string, ValueData>();
      const root = createCheck(
        'Root',
        valueDataMap,
        CheckKind.CHECK_KIND_SOURCE,
      );
      const children = Array.from({ length: 11 }, (_, i) =>
        createCheck(`Child_${i}`, valueDataMap, CheckKind.CHECK_KIND_TEST, [
          root.identifier!,
        ]),
      );
      const sink = createCheck(
        'Sink',
        valueDataMap,
        CheckKind.CHECK_KIND_ANALYSIS,
        children.map((c) => c.identifier!),
      );

      const graph: TurboCIGraphWorkPlan = {
        id: 'diamond-fanout',
        checks: [root, ...children, sink],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build({
        groupModes: createExpandedGroupModes(graph),
      });

      assertValidColumnSpacing(nodes);
      const rootNode = nodes.find((n) => n.id === 'Root')!;
      const sinkNode = nodes.find((n) => n.id === 'Sink')!;
      const childYs = children
        .map((c) => nodes.find((n) => n.id === c.identifier!.id)!.position.y)
        .sort((a, b) => a - b);
      const expectedMidY = (childYs[0] + childYs[childYs.length - 1]) / 2;

      expect(rootNode.position.y).toBeCloseTo(expectedMidY, 1);
      expect(sinkNode.position.y).toBeCloseTo(expectedMidY, 1);
    });

    it('preserves multi-stage assignment stacks without overlaps in dense columns', () => {
      const valueDataMap = new Map<string, ValueData>();
      const l0 = Array.from({ length: 6 }, (_, i) =>
        createCheck(`B_${i}`, valueDataMap, CheckKind.CHECK_KIND_BUILD),
      );
      const l1 = Array.from({ length: 8 }, (_, i) =>
        createCheck(
          `T_${i}`,
          valueDataMap,
          CheckKind.CHECK_KIND_TEST,
          l0.slice(0, 4).map((c) => c.identifier!),
        ),
      );
      // Add multi-stage stacks to several checks in both columns
      const stages = [
        createStage('S_B0_a', ['B_0']),
        createStage('S_B0_b', ['B_0']),
        createStage('S_T2_a', ['T_2']),
        createStage('S_T2_b', ['T_2']),
        createStage('S_T2_c', ['T_2']),
      ];

      const graph: TurboCIGraphWorkPlan = {
        id: 'grouped-dense',
        checks: [...l0, ...l1],
        stages,
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build({
        groupModes: createExpandedGroupModes(graph),
      });

      assertValidColumnSpacing(nodes);
      const sT2a = nodes.find((n) => n.id === 'S_T2_a')!;
      const sT2b = nodes.find((n) => n.id === 'S_T2_b')!;
      const sT2c = nodes.find((n) => n.id === 'S_T2_c')!;
      const cT2 = nodes.find((n) => n.id === 'T_2')!;
      expect(sT2b.position.y - sT2a.position.y).toBeCloseTo(
        EFFECTIVE_NODE_HEIGHT,
        4,
      );
      expect(sT2c.position.y - sT2b.position.y).toBeCloseTo(
        EFFECTIVE_NODE_HEIGHT,
        4,
      );
      expect(cT2.position.y - sT2c.position.y).toBeCloseTo(
        EFFECTIVE_NODE_HEIGHT,
        4,
      );
    });

    it('uses hidden assignment edges identically to visible ones to keep assigned checks grouped', () => {
      const valueDataMap = new Map<string, ValueData>();
      const shared0 = createCheck(
        'Shared_0',
        valueDataMap,
        CheckKind.CHECK_KIND_BUILD,
      );
      const shared1 = createCheck(
        'Shared_1',
        valueDataMap,
        CheckKind.CHECK_KIND_BUILD,
      );
      const sharedDeps = [shared0.identifier!, shared1.identifier!];

      const groupA = Array.from({ length: 5 }, (_, i) =>
        createCheck(
          `Test_A_${i}`,
          valueDataMap,
          CheckKind.CHECK_KIND_TEST,
          sharedDeps,
        ),
      );
      const groupB = Array.from({ length: 5 }, (_, i) =>
        createCheck(
          `Test_B_${i}`,
          valueDataMap,
          CheckKind.CHECK_KIND_TEST,
          sharedDeps,
        ),
      );
      const planA = createStage(
        'S_Plan_A',
        groupA.map((c) => c.identifier!.id!),
      );
      const planB = createStage(
        'S_Plan_B',
        groupB.map((c) => c.identifier!.id!),
      );

      const graph: TurboCIGraphWorkPlan = {
        id: 'hidden-assignments',
        checks: [shared0, shared1, ...groupA, ...groupB],
        stages: [planA, planB],
      } as unknown as TurboCIGraphWorkPlan;

      const groupModes = createExpandedGroupModes(graph);
      const hiddenLayout = new TurboCIGraphBuilder(graph, valueDataMap).build({
        showAssignmentEdges: false,
        groupModes,
      });
      const visibleLayout = new TurboCIGraphBuilder(graph, valueDataMap).build({
        showAssignmentEdges: true,
        groupModes,
      });

      const extractPos = (nodes: ChronicleNode[]) =>
        nodes
          .map((n) => ({ id: n.id, x: n.position.x, y: n.position.y }))
          .sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));

      expect(extractPos(hiddenLayout.nodes)).toEqual(
        extractPos(visibleLayout.nodes),
      );
      assertValidColumnSpacing(hiddenLayout.nodes);

      // Each assignment stage should cluster its 5 assigned checks contiguously.
      const aYs = groupA
        .map(
          (c) =>
            hiddenLayout.nodes.find((n) => n.id === c.identifier!.id)!.position
              .y,
        )
        .sort((a, b) => a - b);
      const bYs = groupB
        .map(
          (c) =>
            hiddenLayout.nodes.find((n) => n.id === c.identifier!.id)!.position
              .y,
        )
        .sort((a, b) => a - b);
      const spanA = aYs[aYs.length - 1] - aYs[0];
      const spanB = bYs[bYs.length - 1] - bYs[0];
      expect(spanA).toBeCloseTo(4 * (NODE_HEIGHT + NODE_SEP), 2);
      expect(spanB).toBeCloseTo(4 * (NODE_HEIGHT + NODE_SEP), 2);
    });

    it('packs disconnected components and isolated nodes cleanly without large voids', () => {
      const valueDataMap = new Map<string, ValueData>();
      const topSrc = createCheck('TopSrc', valueDataMap);
      const fanout = Array.from({ length: 12 }, (_, i) =>
        createCheck(`Fan_${i}`, valueDataMap, CheckKind.CHECK_KIND_TEST, [
          topSrc.identifier!,
        ]),
      );
      const disconnectedA = createCheck('Disconnected_A', valueDataMap);
      const disconnectedB = createCheck(
        'Disconnected_B',
        valueDataMap,
        CheckKind.CHECK_KIND_TEST,
        [disconnectedA.identifier!],
      );
      const isolated1 = createCheck('Isolated_1', valueDataMap);
      const isolated2 = createCheck('Isolated_2', valueDataMap);

      const graph: TurboCIGraphWorkPlan = {
        id: 'disconnected-isolated',
        checks: [
          topSrc,
          ...fanout,
          disconnectedA,
          disconnectedB,
          isolated1,
          isolated2,
        ],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build({
        groupModes: createExpandedGroupModes(graph),
      });

      assertValidColumnSpacing(nodes);
      const { minTop, height } = getBoundingHeight(nodes);
      expect(minTop).toBeCloseTo(MARGIN_Y, 4);

      const fanYs = fanout
        .map((c) => nodes.find((n) => n.id === c.identifier!.id)!.position.y)
        .sort((a, b) => a - b);
      const disconnectedBY = nodes.find((n) => n.id === 'Disconnected_B')!
        .position.y;
      expect(fanYs[fanYs.length - 1] - fanYs[0]).toBeCloseTo(
        11 * (NODE_HEIGHT + NODE_SEP),
        2,
      );
      const gapToDisconnected = Math.min(
        Math.abs(disconnectedBY - fanYs[0]),
        Math.abs(disconnectedBY - fanYs[fanYs.length - 1]),
      );
      expect(gapToDisconnected).toBeCloseTo(NODE_HEIGHT + NODE_SEP, 2);

      // Tight height is 13 rows in Col 1 (12 fanout + Disconnected_B),
      // plus at most 2 isolated nodes in Col 0.
      expect(height).toBeLessThanOrEqual(15 * NODE_HEIGHT + 14 * NODE_SEP + 1);
    });

    it('handles single-column disconnected graphs', () => {
      const valueDataMap = new Map<string, ValueData>();
      const singleColChecks = Array.from({ length: 4 }, (_, i) =>
        createCheck(`Standalone_${i}`, valueDataMap),
      );
      const singleColGraph: TurboCIGraphWorkPlan = {
        id: 'single-column',
        checks: singleColChecks,
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;
      const { nodes } = new TurboCIGraphBuilder(
        singleColGraph,
        valueDataMap,
      ).build({
        groupModes: createExpandedGroupModes(singleColGraph),
      });

      assertValidColumnSpacing(nodes);
      const { minTop } = getBoundingHeight(nodes);
      expect(minTop).toBeCloseTo(MARGIN_Y, 4);
      const sortedYs = nodes.map((n) => n.position.y).sort((a, b) => a - b);
      for (let i = 1; i < sortedYs.length; i++) {
        expect(sortedYs[i] - sortedYs[i - 1]).toBeCloseTo(
          NODE_HEIGHT + NODE_SEP,
          4,
        );
      }
    });

    it('handles cyclic edges reversed by Dagre without overlaps', () => {
      const valueDataMap = new Map<string, ValueData>();
      // Cycle C -> A -> B -> C plus tail C -> D.
      const checkA = createCheck(
        'Cycle_A',
        valueDataMap,
        CheckKind.CHECK_KIND_BUILD,
        [createCheckIdentifier('Cycle_C')],
      );
      const checkB = createCheck(
        'Cycle_B',
        valueDataMap,
        CheckKind.CHECK_KIND_TEST,
        [checkA.identifier!],
      );
      const checkC = createCheck(
        'Cycle_C',
        valueDataMap,
        CheckKind.CHECK_KIND_ANALYSIS,
        [checkB.identifier!],
      );
      const checkD = createCheck(
        'Tail_D',
        valueDataMap,
        CheckKind.CHECK_KIND_ANALYSIS,
        [checkC.identifier!],
      );

      const graph: TurboCIGraphWorkPlan = {
        id: 'cyclic-graph',
        checks: [checkA, checkB, checkC, checkD],
        stages: [],
      } as unknown as TurboCIGraphWorkPlan;

      const { nodes } = new TurboCIGraphBuilder(graph, valueDataMap).build({
        groupModes: createExpandedGroupModes(graph),
      });

      expect(nodes).toHaveLength(4);
      assertValidColumnSpacing(nodes);
      expect(getBoundingHeight(nodes).minTop).toBeCloseTo(MARGIN_Y, 4);
    });

    it('lays out complex Android workflow compactly and without overlaps', () => {
      const gen = new FakeGraphGenerator({
        workPlanIdStr: 'android-layout-check',
        workflowType: WorkflowType.ANDROID,
      });
      const { workplan, valueDataMap } = gen.generate();

      const defaultLayout = new TurboCIGraphBuilder(
        workplan,
        valueDataMap,
      ).build();
      assertValidColumnSpacing(defaultLayout.nodes);
      expect(getBoundingHeight(defaultLayout.nodes).minTop).toBeCloseTo(
        MARGIN_Y,
        4,
      );

      const expandedLayout = new TurboCIGraphBuilder(
        workplan,
        valueDataMap,
      ).build({ groupModes: createExpandedGroupModes(workplan) });
      assertValidColumnSpacing(expandedLayout.nodes);
      const { minTop, height } = getBoundingHeight(expandedLayout.nodes);
      expect(minTop).toBeCloseTo(MARGIN_Y, 4);
      // Previously ~6600px with Dagre edge-label inflation; compacted is ~4623px.
      expect(height).toBeLessThan(5000);
    });
  });
});
