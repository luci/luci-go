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

import dagre from '@dagrejs/dagre';
import { Edge, MarkerType, Node, Position } from '@xyflow/react';
import { CSSProperties } from 'react';

import { ValueData } from '@/proto/turboci/graph/orchestrator/v1/value_data.pb';

import { Check } from '../../proto/turboci/graph/orchestrator/v1/check.pb';
import { CheckKind } from '../../proto/turboci/graph/orchestrator/v1/check_kind.pb';
import { Edge as TurboCIEdge } from '../../proto/turboci/graph/orchestrator/v1/edge.pb';
import { Stage } from '../../proto/turboci/graph/orchestrator/v1/stage.pb';
import { WorkPlan as TurboCIGraphView } from '../../proto/turboci/graph/orchestrator/v1/workplan.pb';

import {
  AssignmentType,
  getStageAssignments,
  isStageAssignmentEdge,
  StageAssignment,
} from './assignment_utils';
import {
  CheckResultStatus,
  getCheckLabel,
  getCheckResultStatus,
  getStageLabel,
  getStageResultStatus,
  isStage,
  StageResultStatus,
} from './check_utils';
import { COLORS, getCheckColors, getStageColors, NodeColors } from './styles';

const dagreGraph = new dagre.graphlib.Graph();
dagreGraph.setDefaultEdgeLabel(() => ({}));

export type ChronicleNodeData = {
  label: string;
  fullLabel: string;
  view?: Check | Stage;
  groupId?: number;
  resultStatus?: CheckResultStatus | StageResultStatus;
  isCollapsed?: boolean;
  isGrouped?: boolean;
};

/**
 * Label prefix glyphs for Stage assignment types; plain strings are required
 * for Web Worker structured cloning.
 */
export const ASSIGNMENT_GLYPHS: Record<AssignmentType, string> = {
  [AssignmentType.EDITING]: '\u270E', // ✎
  [AssignmentType.EXECUTION]: '\u25B6', // ▶
};

export type ChronicleNode = Node<ChronicleNodeData>;

export enum GroupMode {
  EXPANDED = 'EXPANDED',
  COLLAPSE_SUCCESS_ONLY = 'COLLAPSE_SUCCESS_ONLY',
  COLLAPSE_ALL = 'COLLAPSE_ALL',
}

const GRAPH_CONFIG = {
  nodeWidth: 240,
  nodeHeight: 32,
  // Border width around nodes
  borderWidth: 1,
  // Horizontal spacing between nodes
  rankSep: 250,
  // Vertical spacing between nodes
  nodeSep: 25,
  // Outer padding around the graph bounding box
  marginX: 20,
  marginY: 20,
};

// We must explicit set all top/right/bottom/left border properties here instead
// of just setting "border" because React does not work well when mixing shorthand
// and non-shorthand CSS properties.
const COMMON_NODE_PROPERTIES: Partial<ChronicleNode> &
  Pick<ChronicleNode, 'position'> = {
  position: { x: 0, y: 0 }, // Position will be calculated by Dagre
  sourcePosition: Position.Right,
  targetPosition: Position.Left,
  draggable: false,
  initialWidth: GRAPH_CONFIG.nodeWidth,
  initialHeight: GRAPH_CONFIG.nodeHeight,
  zIndex: 2,
};

/** Visual encoding of an edge type, at rest and while highlighted. */
export interface EdgeAppearance {
  color: string;
  strokeDasharray?: string;
  highlight: { color: string; strokeDasharray?: string };
}

/**
 * Visual encoding of dependency edges (shared with the legend). The highlight
 * color matches the node highlight.
 */
export const DEPENDENCY_EDGE_APPEARANCE: EdgeAppearance = {
  color: '#B0BEC5',
  highlight: { color: '#007bff' },
};

/**
 * Visual encoding of assignment edges (shared with the legend). Highlighted
 * dash patterns are widened for the 3px highlighted stroke width because round
 * line caps extend each dash by the stroke width.
 */
export const ASSIGNMENT_EDGE_APPEARANCE: Record<
  AssignmentType,
  EdgeAppearance
> = {
  [AssignmentType.EXECUTION]: {
    color: '#7FB3D5',
    strokeDasharray: '6 4',
    highlight: { color: '#2E86C1', strokeDasharray: '7 7' },
  },
  [AssignmentType.EDITING]: {
    color: '#B39DDB',
    strokeDasharray: '1.5 4',
    // A zero-length dash with round caps renders as a dot.
    highlight: { color: '#7E57C2', strokeDasharray: '0 7' },
  },
};

const DEPENDENCY_EDGE_STYLE: Partial<Edge> = {
  markerEnd: {
    type: MarkerType.ArrowClosed,
    color: DEPENDENCY_EDGE_APPEARANCE.color,
  },
  style: {
    strokeWidth: 1.5,
    stroke: DEPENDENCY_EDGE_APPEARANCE.color,
    pointerEvents: 'none',
  },
  interactionWidth: 0,
  focusable: false,
};

function createAssignmentEdgeStyle(type: AssignmentType): Partial<Edge> {
  const { color, strokeDasharray } = ASSIGNMENT_EDGE_APPEARANCE[type];
  return {
    markerEnd: {
      type: MarkerType.ArrowClosed,
      color,
    },
    style: {
      strokeWidth: 1.5,
      stroke: color,
      strokeDasharray,
      strokeLinecap: 'round',
      pointerEvents: 'none',
    },
    interactionWidth: 0,
    focusable: false,
  };
}

const ASSIGNMENT_EDGE_STYLE_HIDDEN: Partial<Edge> = {
  style: { strokeWidth: 0, pointerEvents: 'none' },
  interactionWidth: 0,
  focusable: false,
};

// Common base styles for all nodes
const BASE_NODE_STYLE: CSSProperties = {
  fontSize: '12px',
  display: 'flex',
  alignItems: 'center',
  justifyContent: 'center',
  padding: '0 8px',
  boxSizing: 'border-box',
  width: GRAPH_CONFIG.nodeWidth,
  height: GRAPH_CONFIG.nodeHeight,
  margin: 0,
};

const BORDER_STYLE = `${GRAPH_CONFIG.borderWidth}px solid`;

const NODE_STYLES = {
  // Standalone Check
  check: (colors: NodeColors) => ({
    ...BASE_NODE_STYLE,
    background: colors.bg,
    color: colors.text,
    borderTop: createCssBorder(colors.border),
    borderRight: createCssBorder(colors.border),
    borderBottom: createCssBorder(colors.border),
    borderLeft: createCssBorder(colors.border),
    borderRadius: '4px',
  }),
  // Check attached below stage(s)
  checkGrouped: (colors: NodeColors) => ({
    ...BASE_NODE_STYLE,
    background: colors.bg,
    color: colors.text,
    // Visual connector to stage above. Uses stage border color.
    borderTop: createCssBorder(COLORS.stagePending.border),
    borderRight: createCssBorder(colors.border),
    borderBottom: createCssBorder(colors.border),
    borderLeft: createCssBorder(colors.border),
    borderRadius: '0 0 4px 4px', // Rounded bottom only
    // Ensure top border overlays stage bottom border area
    zIndex: 3,
    // Pull up by border width to overlap exactly
    marginTop: `-${GRAPH_CONFIG.borderWidth}px`,
  }),
  // Standalone Stage
  stage: (colors: NodeColors) => ({
    ...BASE_NODE_STYLE,
    background: colors.bg,
    color: colors.text,
    borderTop: createCssBorder(colors.border),
    borderRight: createCssBorder(colors.border),
    borderBottom: createCssBorder(colors.border),
    borderLeft: createCssBorder(colors.border),
    borderRadius: '4px',
    fontWeight: 'bold',
  }),
  // Single Stage attached above a Check
  stageGrouped: (colors: NodeColors) => ({
    ...BASE_NODE_STYLE,
    background: colors.bg,
    color: colors.text,
    borderTop: createCssBorder(colors.border),
    borderRight: createCssBorder(colors.border),
    borderBottom: 'none', // Overlapped by check
    borderLeft: createCssBorder(colors.border),
    borderRadius: '4px 4px 0 0',
    fontWeight: 'bold',
  }),
  // Top stage in a multi-stage stack
  stageGroupedTop: (colors: NodeColors) => ({
    ...BASE_NODE_STYLE,
    background: colors.bg,
    color: colors.text,
    borderTop: createCssBorder(colors.border),
    borderRight: createCssBorder(colors.border),
    borderBottom: 'none', // Overlapped by next node's top border
    borderLeft: createCssBorder(colors.border),
    borderRadius: '4px 4px 0 0',
    fontWeight: 'bold',
  }),
  // Middle stage in a multi-stage stack
  stageGroupedMiddle: (colors: NodeColors) => ({
    ...BASE_NODE_STYLE,
    background: colors.bg,
    color: colors.text,
    borderLeft: createCssBorder(colors.border),
    borderRight: createCssBorder(colors.border),
    borderTop: createCssBorder(colors.border), // 1px divider from stage above
    borderBottom: 'none', // Overlapped by node below
    borderRadius: '0',
    fontWeight: 'bold',
  }),
  // Bottom stage in a multi-stage stack (immediately above check)
  stageGroupedBottom: (colors: NodeColors) => ({
    ...BASE_NODE_STYLE,
    background: colors.bg,
    color: colors.text,
    borderLeft: createCssBorder(colors.border),
    borderRight: createCssBorder(colors.border),
    borderTop: createCssBorder(colors.border), // 1px divider from stage above
    borderBottom: 'none', // Overlapped by check border
    borderRadius: '0',
    fontWeight: 'bold',
  }),
  // Style for a collapsed group of similar nodes
  collapsedGroup: (colors: NodeColors) => ({
    ...BASE_NODE_STYLE,
    background: colors.bg,
    color: colors.text,
    borderTop: createCssBorder(colors.border),
    borderRight: createCssBorder(colors.border),
    borderBottom: createCssBorder(colors.border),
    borderLeft: createCssBorder(colors.border),
    borderRadius: '4px',
    fontWeight: 'bold',
  }),
};

// Effective height for stacking (height - 1px border overlap)
// Assumes box-sizing: border-box in CSS.
const EFFECTIVE_HEIGHT = GRAPH_CONFIG.nodeHeight - GRAPH_CONFIG.borderWidth;

// The maximum length for a graph node label before it is truncated.
const LABEL_TRUNCATE_MAX_LENGTH = 60;

/**
 * A group consisting of a check and the stages assigned to them.
 */
interface CheckAssignmentGroup {
  checkId: string;
  stageIds: string[];
}

/** Contains information to render an assignment group node in Dagre */
interface DagreAssignmentGroupData {
  width: number;
  height: number;
  groupInfo: CheckAssignmentGroup;
}

export interface GraphBuilderOptions {
  /**
   * Whether to draw assignment edges for stages that resolve to multiple
   * visible check or group nodes. Stages with a single resolved target
   * always have their assignment edge drawn.
   */
  showAssignmentEdges?: boolean;
  /**
   * Mapping of group IDs (nodes with same children/parent) to their grouping mode (collapsed/expanded)
   * If not specified, it defaults to COLLAPSE_SUCCESS_ONLY.
   */
  groupModes?: Map<number, GroupMode>;
}

// Helper to generate full border string for a given color
function createCssBorder(color: string) {
  return `${BORDER_STYLE} ${color}`;
}

function hashString(str: string): number {
  let hash = 0;
  for (let i = 0; i < str.length; i++) {
    const char = str.charCodeAt(i);
    hash = (hash << 5) - hash + char;
    hash = hash & hash;
  }
  return hash;
}

function truncateLabel(
  label: string,
  maxLength = LABEL_TRUNCATE_MAX_LENGTH,
): string {
  if (label.length <= maxLength) return label;
  return label.substring(0, maxLength) + '...';
}

const NEGLIGIBLE_WEIGHT = 1e-9;

interface PavaBlock {
  start: number;
  end: number;
  sumWZ: number;
  sumW: number;
}

interface NeighborEdge {
  id: string;
  weight: number;
}

interface ColumnLayoutData {
  ids: string[];
  minGaps: number[];
  offsets: number[];
  prevConnectedIdx: number[];
  nextConnectedIdx: number[];
  preds: NeighborEdge[][];
  succs: NeighborEdge[][];
}

/**
 * Solves weighted L2 isotonic regression with non-uniform minimum gaps using
 * the Pool Adjacent Violators Algorithm (PAVA) in O(N) time:
 *   minimize   sum_i w_i * (y_i - target_i)^2
 *   subject to y_i - y_{i-1} >= minGaps[i]  for all i >= 1
 *
 * `offsets` must be the prefix sum of `minGaps` (`offsets[0] = 0`,
 * `offsets[i] = offsets[i - 1] + minGaps[i]`).
 */
function solveIsotonicPava(
  targets: number[],
  weights: number[],
  minGaps: number[],
  offsets: number[],
): number[] {
  const n = targets.length;
  if (n === 0) return [];

  const blocks: PavaBlock[] = [];
  for (let i = 0; i < n; i++) {
    const w = weights[i] > 0 ? weights[i] : NEGLIGIBLE_WEIGHT;
    const desiredZ = targets[i] - offsets[i];
    blocks.push({ start: i, end: i, sumWZ: w * desiredZ, sumW: w });

    while (blocks.length >= 2) {
      const b2 = blocks[blocks.length - 1];
      const b1 = blocks[blocks.length - 2];
      if (b1.sumWZ / b1.sumW > b2.sumWZ / b2.sumW) {
        b1.end = b2.end;
        b1.sumWZ += b2.sumWZ;
        b1.sumW += b2.sumW;
        blocks.pop();
      } else {
        break;
      }
    }
  }

  const result = new Array<number>(n);
  for (const block of blocks) {
    const z = block.sumWZ / block.sumW;
    for (let i = block.start; i <= block.end; i++) {
      result[i] = z + offsets[i];
    }
  }

  // Clamp tiny floating-point rounding discrepancies across merged blocks.
  for (let i = 1; i < n; i++) {
    const minAllowed = result[i - 1] + minGaps[i];
    if (result[i] < minAllowed) {
      result[i] = minAllowed;
    }
  }
  return result;
}

/**
 * Replaces Dagre's vertical (y) coordinates with a compact layout that
 * preserves Dagre's column (rank) assignment and vertical intra-column
 * ordering, while eliminating vertical bloat from Dagre's intermediate
 * edge-label dummy ranks and rigid Brandes-Kopf block alignment.
 *
 * All edges present in `dagreGraph` (including hidden assignment edges) pull
 * connected nodes toward their neighbors' weighted centroid subject to
 * non-overlapping column order constraints.
 *
 * Note: This mutates only `node.y` in place, leaving `dagreGraph.graph().height`
 * and edge `points` at Dagre's pre-compaction values.
 */
function compactVerticalPositions(
  dagreGraph: dagre.graphlib.Graph<DagreAssignmentGroupData>,
  nodeSep: number,
  marginY: number,
): void {
  const nodeIds = dagreGraph.nodes();
  if (nodeIds.length === 0) return;

  // Group nodes into columns by Dagre rank (falling back to x if unavailable),
  // preserving Dagre's crossing-minimized top-to-bottom ordering per column.
  const colsByKey = new Map<number, string[]>();
  for (const id of nodeIds) {
    const node = dagreGraph.node(id);
    const colKey = node.rank ?? Math.round(node.x * 100);
    let col = colsByKey.get(colKey);
    if (!col) {
      col = [];
      colsByKey.set(colKey, col);
    }
    col.push(id);
  }

  const sortedColKeys = Array.from(colsByKey.keys()).sort((a, b) => a - b);
  const posById = new Map<string, { colIdx: number; rowIdx: number }>();
  const ys = new Map<string, number>();

  // Precompute invariant per-column spacing metadata and initialize each column
  // tightly packed and centered around y = 0.
  const columns: ColumnLayoutData[] = sortedColKeys.map((key, colIdx) => {
    const ids = colsByKey
      .get(key)!
      .sort(
        (a, b) =>
          dagreGraph.node(a).y - dagreGraph.node(b).y ||
          (a < b ? -1 : a > b ? 1 : 0),
      );
    const n = ids.length;
    const minGaps = new Array<number>(n);
    const offsets = new Array<number>(n);
    const prevConnectedIdx = new Array<number>(n).fill(-1);
    const nextConnectedIdx = new Array<number>(n).fill(-1);
    const preds = new Array<NeighborEdge[]>(n);
    const succs = new Array<NeighborEdge[]>(n);

    minGaps[0] = 0;
    offsets[0] = 0;
    let minTop = Infinity;
    let maxBottom = -Infinity;
    let cursor = 0;

    for (let i = 0; i < n; i++) {
      const id = ids[i];
      posById.set(id, { colIdx, rowIdx: i });
      preds[i] = [];
      succs[i] = [];

      const h = dagreGraph.node(id).height;
      if (i > 0) {
        const prevH = dagreGraph.node(ids[i - 1]).height;
        const gap = (prevH + h) / 2 + nodeSep;
        minGaps[i] = gap;
        offsets[i] = offsets[i - 1] + gap;
        cursor += gap;
      }

      ys.set(id, cursor);
      minTop = Math.min(minTop, cursor - h / 2);
      maxBottom = Math.max(maxBottom, cursor + h / 2);
    }

    const centerShift = (minTop + maxBottom) / 2;
    for (const id of ids) {
      ys.set(id, ys.get(id)! - centerShift);
    }

    return {
      ids,
      minGaps,
      offsets,
      prevConnectedIdx,
      nextConnectedIdx,
      preds,
      succs,
    };
  });

  // Populate weighted cross-column neighbor lists directly on each column.
  for (const edge of dagreGraph.edges()) {
    const src = posById.get(edge.v);
    const tgt = posById.get(edge.w);
    if (!src || !tgt || src.colIdx === tgt.colIdx) {
      continue;
    }
    if (src.colIdx < tgt.colIdx) {
      const weight = 1 / (tgt.colIdx - src.colIdx);
      columns[src.colIdx].succs[src.rowIdx].push({ id: edge.w, weight });
      columns[tgt.colIdx].preds[tgt.rowIdx].push({ id: edge.v, weight });
    } else {
      const weight = 1 / (src.colIdx - tgt.colIdx);
      columns[src.colIdx].preds[src.rowIdx].push({ id: edge.w, weight });
      columns[tgt.colIdx].succs[tgt.rowIdx].push({ id: edge.v, weight });
    }
  }

  // Precompute nearest connected neighbors in each column for isolated nodes.
  for (const col of columns) {
    const n = col.ids.length;
    let lastConnected = -1;
    for (let i = 0; i < n; i++) {
      if (col.preds[i].length > 0 || col.succs[i].length > 0) {
        lastConnected = i;
      }
      col.prevConnectedIdx[i] = lastConnected;
    }
    lastConnected = -1;
    for (let i = n - 1; i >= 0; i--) {
      if (col.preds[i].length > 0 || col.succs[i].length > 0) {
        lastConnected = i;
      }
      col.nextConnectedIdx[i] = lastConnected;
    }
  }

  const updateColumn = (
    col: ColumnLayoutData,
    usePreds: boolean,
    useSuccs: boolean,
  ): number => {
    const n = col.ids.length;
    if (n === 0) return 0;

    const targets = new Array<number>(n);
    const weights = new Array<number>(n);
    for (let i = 0; i < n; i++) {
      const id = col.ids[i];
      let sumWY = 0;
      let sumW = 0;

      if (usePreds) {
        for (const edge of col.preds[i]) {
          sumWY += edge.weight * ys.get(edge.id)!;
          sumW += edge.weight;
        }
      }
      if (useSuccs) {
        for (const edge of col.succs[i]) {
          sumWY += edge.weight * ys.get(edge.id)!;
          sumW += edge.weight;
        }
      }

      if (sumW > 0) {
        targets[i] = sumWY / sumW;
        weights[i] = sumW;
      } else {
        let target = ys.get(id)!;
        if (col.preds[i].length === 0 && col.succs[i].length === 0) {
          // Truly isolated nodes (0 cross-column edges) tuck tightly adjacent
          // to connected nodes in their column rather than staying at stale y.
          const pIdx = col.prevConnectedIdx[i];
          const nIdx = col.nextConnectedIdx[i];
          const fromPrev =
            pIdx !== -1
              ? ys.get(col.ids[pIdx])! + (col.offsets[i] - col.offsets[pIdx])
              : undefined;
          const fromNext =
            nIdx !== -1
              ? ys.get(col.ids[nIdx])! - (col.offsets[nIdx] - col.offsets[i])
              : undefined;
          target =
            fromPrev !== undefined && fromNext !== undefined
              ? 0.5 * (fromPrev + fromNext)
              : (fromPrev ?? fromNext ?? target);
        }
        targets[i] = target;
        weights[i] = NEGLIGIBLE_WEIGHT;
      }
    }

    const newYs = solveIsotonicPava(targets, weights, col.minGaps, col.offsets);
    let maxDelta = 0;
    for (let i = 0; i < n; i++) {
      const id = col.ids[i];
      const prevY = ys.get(id)!;
      const nextY = newYs[i];
      maxDelta = Math.max(maxDelta, Math.abs(nextY - prevY));
      ys.set(id, nextY);
    }
    return maxDelta;
  };

  // Phase 1: Bidirectional sweeps quickly propagate positions across columns.
  const propagationSweeps = 6;
  for (let iter = 0; iter < propagationSweeps; iter++) {
    for (let c = 1; c < columns.length; c++) {
      updateColumn(columns[c], true, false);
    }
    for (let c = columns.length - 2; c >= 0; c--) {
      updateColumn(columns[c], false, true);
    }
  }

  // Phase 2: Two-sided Gauss-Seidel sweeps minimize the convex edge-length
  // objective to a stationary point.
  const maxPolishSweeps = 40;
  for (let iter = 0; iter < maxPolishSweeps; iter++) {
    let maxDelta = 0;
    for (let c = 0; c < columns.length; c++) {
      maxDelta = Math.max(maxDelta, updateColumn(columns[c], true, true));
    }
    for (let c = columns.length - 2; c >= 0; c--) {
      maxDelta = Math.max(maxDelta, updateColumn(columns[c], true, true));
    }
    if (maxDelta < 0.05) {
      break;
    }
  }

  // Shift all nodes so the top bounding-box edge sits at marginY (matching Dagre).
  let minTop = Infinity;
  for (const id of nodeIds) {
    minTop = Math.min(minTop, ys.get(id)! - dagreGraph.node(id).height / 2);
  }
  const shift = marginY - minTop;
  for (const id of nodeIds) {
    dagreGraph.node(id).y = ys.get(id)! + shift;
  }
}

function createCheckNode(
  check: Check,
  groupId: number,
  valueDataMap: Map<string, ValueData>,
): ChronicleNode {
  const fullLabel = getCheckLabel(check, valueDataMap);
  const resultStatus = getCheckResultStatus(check, valueDataMap);
  const colors = getCheckColors(resultStatus);
  return {
    id: check.identifier!.id!,
    data: {
      label: truncateLabel(fullLabel),
      fullLabel,
      view: check,
      groupId,
      resultStatus,
    },
    style: NODE_STYLES.check(colors),
    ...COMMON_NODE_PROPERTIES,
  };
}

function createStageNode(
  stage: Stage,
  valueDataMap: Map<string, ValueData>,
  assignments: readonly StageAssignment[],
): ChronicleNode {
  const fullLabel = getStageLabel(stage, valueDataMap);
  const resultStatus = getStageResultStatus(stage, valueDataMap);
  const colors = getStageColors(resultStatus);
  const assignmentTypes = new Set(assignments.map((a) => a.type));
  const glyphPrefix = [AssignmentType.EDITING, AssignmentType.EXECUTION]
    .filter((t) => assignmentTypes.has(t))
    .map((t) => ASSIGNMENT_GLYPHS[t])
    .join('');
  // Prefix the displayed label with glyph(s) describing how the stage works on
  // its check(s). `fullLabel` is intentionally left untouched as it is used
  // for searching.
  const label = glyphPrefix
    ? `${glyphPrefix} ${truncateLabel(fullLabel)}`
    : truncateLabel(fullLabel);
  return {
    id: stage.identifier!.id!,
    data: {
      label,
      fullLabel,
      view: stage,
      resultStatus,
    },
    style: NODE_STYLES.stage(colors),
    ...COMMON_NODE_PROPERTIES,
  };
}

function createCollapsedGroupNode(
  id: string,
  label: string,
  groupId: number,
  status?: CheckResultStatus,
): ChronicleNode {
  const colors = getCheckColors(status);
  return {
    id,
    data: {
      label: truncateLabel(label),
      fullLabel: label,
      isCollapsed: true,
      groupId,
      resultStatus: status,
    },
    style: NODE_STYLES.collapsedGroup(colors),
    ...COMMON_NODE_PROPERTIES,
  };
}

/**
 * Analyzes the graph to identify groups of checks based on topology.
 *
 * Checks are grouped together if they have identical set of parents and children.
 *
 * @param graphView The TurboCI GraphView to analyze.
 * @returns Lookup maps for topology groups.
 */
export function getTopologyGroups(graphView: TurboCIGraphView): {
  groupIdToChecks: Map<number, Check[]>;
  nodeToGroupId: Map<string, number>;
  parentToGroupIds: Map<string, number[]>;
} {
  const groupIdToChecks = new Map<number, Check[]>();
  const nodeToGroupId = new Map<string, number>();
  const parentToGroupIds = new Map<string, number[]>();

  const parentToChildren = new Map<string, string[]>();

  // Populate parentToChildren map
  graphView.checks.forEach((check) => {
    const childId = check.identifier?.id;
    if (childId) {
      check.dependencies?.edges?.forEach((edge) => {
        const parentId =
          edge.check?.identifier?.id || edge.stage?.identifier?.id;
        if (parentId) {
          if (!parentToChildren.has(parentId)) {
            parentToChildren.set(parentId, []);
          }
          parentToChildren.get(parentId)!.push(childId);
        }
      });
    }
  });

  // Group checks by their parents and children
  graphView.checks.forEach((check) => {
    const checkId = check.identifier!.id!;
    const deps = check.dependencies?.edges || [];
    const parentIds = deps
      .map((e) => e.check?.identifier?.id || e.stage?.identifier?.id)
      .filter((id): id is string => !!id)
      .sort();

    const childIds = (parentToChildren.get(checkId) || []).sort();

    // Create a unique signature based on sorted parent and child IDs.
    const signature = `P:${parentIds.join('|')};C:${childIds.join('|')}`;
    const hash = hashString(signature);

    if (!groupIdToChecks.has(hash)) {
      groupIdToChecks.set(hash, []);
    }
    groupIdToChecks.get(hash)!.push(check);
    nodeToGroupId.set(checkId, hash);
  });

  // Create mapping between parents and their collapsible child group IDs.
  for (const [hash, checks] of groupIdToChecks.entries()) {
    // Filter out groups with only one or zero items
    if (checks.length > 1) {
      // We only need to check one node in the group because they all share parents.
      const exampleCheck = checks[0];
      const deps = exampleCheck.dependencies?.edges || [];
      deps.forEach((edge) => {
        const parentId =
          edge.check?.identifier?.id || edge.stage?.identifier?.id;
        if (parentId) {
          if (!parentToGroupIds.has(parentId)) {
            parentToGroupIds.set(parentId, []);
          }
          const groups = parentToGroupIds.get(parentId)!;
          if (!groups.includes(hash)) {
            groups.push(hash);
          }
        }
      });
    }
  }

  return { groupIdToChecks, nodeToGroupId, parentToGroupIds };
}

/**
 * Builds the React Flow graph from the TurboCI GraphView.
 * Groups stages to their assigned checks and positions them together.
 */
export class TurboCIGraphBuilder {
  private nodes: ChronicleNode[] = [];
  private edges: Edge[] = [];
  private edgeIds: Set<string> = new Set();
  private assignmentGroups: CheckAssignmentGroup[] = [];
  // Maps a Node ID (Stage or Check) to the ID of the group it belongs to.
  // We use the check ID as the ID of the group.
  private nodeToGroupIdMap: Map<string, string> = new Map();
  // Maps a Check ID to the ID of the visual node representing it.
  private checkIdToVisualNodeIdMap: Map<string, string> = new Map();
  private allNodeIds: Set<string> = new Set();
  // Memoized Stage -> Check assignments (explicit + derived), keyed by stage ID.
  private assignmentsByStageId = new Map<string, StageAssignment[]>();
  // IDs of stages that some other node (check or stage) depends on.
  private stagesWithDependents: Set<string> = new Set();

  constructor(
    private readonly graphView: TurboCIGraphView,
    private valueDataMap: Map<string, ValueData>,
  ) {}

  public build(options: GraphBuilderOptions = {}): {
    nodes: ChronicleNode[];
    edges: Edge[];
  } {
    this.nodes = [];
    this.edges = [];
    this.edgeIds.clear();
    this.assignmentGroups = [];
    this.nodeToGroupIdMap.clear();
    this.checkIdToVisualNodeIdMap.clear();
    this.allNodeIds.clear();
    this.assignmentsByStageId.clear();
    this.stagesWithDependents.clear();

    this.indexStageDependents();
    this.createBaseNodes(options.groupModes || new Map());
    this.identifyAssignmentGroups(options);
    this.createEdges();
    this.applyDagreLayout();

    return { nodes: this.nodes, edges: this.edges };
  }

  /**
   * Returns the checks the stage works on (explicit assignments merged with
   * assignments derived from non-final Check dependency edges).
   */
  private getAssignments(stage: Stage): StageAssignment[] {
    const stageId = stage.identifier?.id;
    if (!stageId) {
      return getStageAssignments(stage);
    }
    let assignments = this.assignmentsByStageId.get(stageId);
    if (!assignments) {
      assignments = getStageAssignments(stage);
      this.assignmentsByStageId.set(stageId, assignments);
    }
    return assignments;
  }

  /** Records which stages are depended upon by other nodes in the graph. */
  private indexStageDependents() {
    const collect = (edges: readonly TurboCIEdge[] | undefined) => {
      edges?.forEach((edge) => {
        const stageId = edge.stage?.identifier?.id;
        if (stageId) this.stagesWithDependents.add(stageId);
      });
    };
    this.graphView.checks.forEach((c) => collect(c.dependencies?.edges));
    this.graphView.stages.forEach((s) => collect(s.dependencies?.edges));
  }

  private createBaseNodes(groupModes: Map<number, GroupMode>) {
    // 1. Place checks into groups by hashing their parent and child dependencies
    const { groupIdToChecks } = getTopologyGroups(this.graphView);

    // 2. Process groupings to decide what to collapse
    groupIdToChecks.forEach((checks, groupId) => {
      // Default to COLLAPSE_SUCCESS_ONLY if not specified.
      const mode = groupModes.get(groupId) || GroupMode.COLLAPSE_SUCCESS_ONLY;

      if (mode === GroupMode.COLLAPSE_ALL && checks.length > 1) {
        this.createCollapsedAllNode(groupId, checks);
      } else if (mode === GroupMode.COLLAPSE_SUCCESS_ONLY) {
        // createSuccessOnlyNodes will create individual nodes for failed checks.
        this.createSuccessOnlyNodes(groupId, checks);
      } else {
        this.createIndividualNodes(groupId, checks);
      }
    });

    // 3. Create Stage Nodes
    this.graphView.stages.forEach((stage) => {
      const stageId = stage.identifier?.id;
      // Stages hidden if executing a collapsed check.
      if (!stageId || this.shouldHideStage(stage)) {
        return;
      }
      this.nodes.push(
        createStageNode(stage, this.valueDataMap, this.getAssignments(stage)),
      );
      this.allNodeIds.add(stageId);
    });
  }

  /**
   * Returns true when `stage` has no dependents and only `EXECUTION`
   * assignments on collapsed checks. Collapsing a group of checks folds away
   * the stages that execute them. `EDITING` stages stay visible because they
   * are separate upstream nodes whose edge re-targets to the collapsed group.
   */
  private shouldHideStage(stage: Stage): boolean {
    const stageId = stage.identifier?.id;
    if (!stageId || this.stagesWithDependents.has(stageId)) {
      return false;
    }

    const assignments = this.getAssignments(stage);
    if (assignments.length === 0) {
      return false;
    }

    return assignments.every(
      (a) =>
        a.type === AssignmentType.EXECUTION &&
        !!this.checkIdToVisualNodeIdMap
          .get(a.checkId)
          ?.startsWith('collapsed-group-'),
    );
  }

  private createCollapsedAllNode(groupId: number, checks: Check[]) {
    const nodeId = `collapsed-group-${groupId}`;
    // Map all constituent checks to this group node ID
    checks.forEach((c) =>
      this.checkIdToVisualNodeIdMap.set(c.identifier!.id!, nodeId),
    );

    let hasSuccess = false;
    let hasFailure = false;
    let successCount = 0;

    checks.forEach((c) => {
      const s = getCheckResultStatus(c, this.valueDataMap);
      if (s === CheckResultStatus.SUCCESS) {
        hasSuccess = true;
        successCount++;
      } else if (s === CheckResultStatus.FAILURE) hasFailure = true;
    });

    let status = CheckResultStatus.UNKNOWN;
    if (hasSuccess && hasFailure) status = CheckResultStatus.MIXED;
    else if (hasSuccess && !hasFailure) status = CheckResultStatus.SUCCESS;
    else if (!hasSuccess && hasFailure) status = CheckResultStatus.FAILURE;

    let label = '';
    const kind = checks[0].kind;
    const typeStr =
      kind === CheckKind.CHECK_KIND_BUILD
        ? 'builds'
        : kind === CheckKind.CHECK_KIND_TEST
          ? 'tests'
          : 'checks';

    if (status === CheckResultStatus.MIXED) {
      label = `${successCount}/${checks.length} succeeded ${typeStr}`;
    } else if (status === CheckResultStatus.SUCCESS) {
      label = `${checks.length} successful ${typeStr}`;
    } else if (status === CheckResultStatus.FAILURE) {
      label = `${checks.length} failed ${typeStr}`;
    } else {
      label = `${checks.length} ${typeStr}`;
    }

    this.nodes.push(createCollapsedGroupNode(nodeId, label, groupId, status));
    this.allNodeIds.add(nodeId);
  }

  private createSuccessOnlyNodes(groupId: number, checks: Check[]) {
    const successes: Check[] = [];
    const failures: Check[] = [];

    checks.forEach((c) => {
      if (
        getCheckResultStatus(c, this.valueDataMap) === CheckResultStatus.SUCCESS
      ) {
        successes.push(c);
      } else {
        failures.push(c);
      }
    });

    this.createIndividualNodes(groupId, failures);

    if (successes.length > 1) {
      const nodeId = `collapsed-group-${groupId}-success`;
      successes.forEach((c) =>
        this.checkIdToVisualNodeIdMap.set(c.identifier!.id!, nodeId),
      );

      const kind = successes[0].kind;
      const typeStr =
        kind === CheckKind.CHECK_KIND_BUILD
          ? 'builds'
          : kind === CheckKind.CHECK_KIND_TEST
            ? 'tests'
            : 'checks';
      const label = `${successes.length} successful ${typeStr}`;

      this.nodes.push(
        createCollapsedGroupNode(
          nodeId,
          label,
          groupId,
          CheckResultStatus.SUCCESS,
        ),
      );
      this.allNodeIds.add(nodeId);
    } else {
      this.createIndividualNodes(groupId, successes);
    }
  }

  private createIndividualNodes(groupId: number, checks: Check[]) {
    checks.forEach((c) => {
      const checkId = c.identifier!.id!;
      this.checkIdToVisualNodeIdMap.set(checkId, checkId);
      this.nodes.push(createCheckNode(c, groupId, this.valueDataMap));
      this.allNodeIds.add(checkId);
    });
  }

  private identifyAssignmentGroups(options: GraphBuilderOptions) {
    const stageIdsByCheckId = new Map<string, Set<string>>();

    this.graphView.stages.forEach((stage) => {
      const stageId = stage.identifier?.id;
      if (!stageId || !this.allNodeIds.has(stageId)) {
        return;
      }

      const assignments = this.getAssignments(stage);
      if (assignments.length === 0) {
        return;
      }

      // Stack a stage onto its check only when its sole assignment is an
      // EXECUTION assignment to an individually rendered check. Planning
      // (EDITING) stages stay standalone in their upstream rank.
      if (
        assignments.length === 1 &&
        assignments[0].type === AssignmentType.EXECUTION
      ) {
        const { checkId } = assignments[0];
        const visualTargetId = this.checkIdToVisualNodeIdMap.get(checkId);
        if (visualTargetId === checkId && this.allNodeIds.has(visualTargetId)) {
          let stageIds = stageIdsByCheckId.get(visualTargetId);
          if (!stageIds) {
            stageIds = new Set();
            stageIdsByCheckId.set(visualTargetId, stageIds);
          }
          stageIds.add(stageId);
          return;
        }
      }

      // Unstacked stages with assignments (1-to-1 EDITING stages, 1-to-N
      // stages, and kept-visible EXECUTION stages on collapsed checks) are
      // connected to their resolved targets via assignment edges.
      this.addAssignmentEdges(
        stageId,
        assignments,
        Boolean(options.showAssignmentEdges),
      );
    });

    // Create assignment groups
    stageIdsByCheckId.forEach((stageIdSet, visualCheckId) => {
      if (stageIdSet.size > 0) {
        const sortedStageIds = Array.from(stageIdSet).sort();
        this.assignmentGroups.push({
          checkId: visualCheckId,
          stageIds: sortedStageIds,
        });
        // Map nodes to this group
        this.nodeToGroupIdMap.set(visualCheckId, visualCheckId);
        sortedStageIds.forEach((sId) =>
          this.nodeToGroupIdMap.set(sId, visualCheckId),
        );
      }
    });
  }

  /**
   * Adds assignment edges from `sourceNodeId` to resolved target nodes,
   * deduplicating per collapsed target (`EXECUTION` over `EDITING`) and showing
   * edges when `showAssignmentEdges` is on or only one target is visible.
   */
  private addAssignmentEdges(
    sourceNodeId: string,
    assignments: readonly StageAssignment[],
    showAssignmentEdges: boolean,
  ) {
    const assignmentTypeByTargetId = new Map<string, AssignmentType>();
    for (const assignment of assignments) {
      const targetId = this.checkIdToVisualNodeIdMap.get(assignment.checkId);
      if (!targetId || !this.allNodeIds.has(targetId)) {
        continue;
      }
      if (assignmentTypeByTargetId.get(targetId) !== AssignmentType.EXECUTION) {
        assignmentTypeByTargetId.set(targetId, assignment.type);
      }
    }

    const isVisible =
      showAssignmentEdges || assignmentTypeByTargetId.size === 1;

    for (const [targetId, type] of assignmentTypeByTargetId) {
      const edgeId = `assignment-${sourceNodeId}-${targetId}`;
      if (this.edgeIds.has(edgeId)) {
        continue;
      }
      this.edgeIds.add(edgeId);

      // Keep hidden assignment edges in the graph with strokeWidth 0 so Dagre
      // clusters assigned checks and `edge.data.assignmentType` drives
      // highlight styling when a connected node is selected.
      this.edges.push({
        id: edgeId,
        source: sourceNodeId,
        target: targetId,
        zIndex: 0,
        data: { isAssignment: true, assignmentType: type },
        ...(isVisible
          ? createAssignmentEdgeStyle(type)
          : ASSIGNMENT_EDGE_STYLE_HIDDEN),
      });
    }
  }

  private addDependencyEdges(
    sourceNodeId: string,
    depEdges: readonly TurboCIEdge[] | undefined,
  ) {
    if (!depEdges) return;

    // Remap source to collapsed group if applicable
    let actualSourceId = sourceNodeId;
    if (this.checkIdToVisualNodeIdMap.has(sourceNodeId)) {
      actualSourceId = this.checkIdToVisualNodeIdMap.get(sourceNodeId)!;
    }

    depEdges.forEach((edge) => {
      let targetId = edge?.check?.identifier?.id || edge?.stage?.identifier?.id;

      if (!targetId) return;

      // Remap target to collapsed group if applicable
      if (this.checkIdToVisualNodeIdMap.has(targetId)) {
        targetId = this.checkIdToVisualNodeIdMap.get(targetId)!;
      }

      // Only create edge if target exists in graph
      if (
        targetId &&
        this.allNodeIds.has(targetId) &&
        this.allNodeIds.has(sourceNodeId)
      ) {
        // Do not create visual edges between nodes in the same group
        const sourceGroup = this.nodeToGroupIdMap.get(actualSourceId);
        const targetGroup = this.nodeToGroupIdMap.get(targetId);

        if (sourceGroup && targetGroup && sourceGroup === targetGroup) {
          return;
        }

        const edgeId = `dep-${targetId}-${actualSourceId}`;
        // Check if we already added this edge (deduplication for collapsed nodes)
        if (this.edgeIds.has(edgeId)) return;

        this.edgeIds.add(edgeId);

        // Edge goes from Dependency (target) -> Dependent (source)
        this.edges.push({
          id: edgeId,
          source: targetId,
          target: actualSourceId,
          zIndex: 1,
          ...DEPENDENCY_EDGE_STYLE,
        });
      }
    });
  }

  private createEdges() {
    this.graphView.stages.forEach((stage) => {
      const stageId = stage.identifier?.id;
      if (!stageId || !this.allNodeIds.has(stageId)) return;
      // Dependency edges that encode an assignment for this stage are
      // already represented by a stacked group or an assignment edge, so
      // don't draw them a second time as regular dependencies.
      this.addDependencyEdges(
        stageId,
        stage.dependencies?.edges.filter(
          (edge) => !isStageAssignmentEdge(stage, edge),
        ),
      );
    });

    this.graphView.checks.forEach((check) => {
      const rawCheckId = check.identifier!.id!;
      const visualSourceId = this.checkIdToVisualNodeIdMap.get(rawCheckId);
      if (!visualSourceId) return;

      this.addDependencyEdges(visualSourceId, check.dependencies?.edges);
    });
  }

  private applyDagreLayout() {
    const dagreGraph = new dagre.graphlib.Graph<DagreAssignmentGroupData>();
    dagreGraph.setDefaultEdgeLabel(() => ({}));
    dagreGraph.setGraph({
      rankdir: 'LR',
      nodesep: GRAPH_CONFIG.nodeSep,
      ranksep: GRAPH_CONFIG.rankSep,
      marginx: GRAPH_CONFIG.marginX,
      marginy: GRAPH_CONFIG.marginY,
    });

    const nodesByDagreId = new Map<string, string>();

    // Sort assignment groups, nodes, and edges to ensure deterministic layout
    this.assignmentGroups.sort((a, b) =>
      a.checkId < b.checkId ? -1 : a.checkId > b.checkId ? 1 : 0,
    );
    this.nodes.sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));
    this.edges.sort((a, b) => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0));

    // 1. Create Dagre nodes for assignment groups
    this.assignmentGroups.forEach((groupInfo) => {
      const { checkId, stageIds } = groupInfo;
      // ID for the meta-node in Dagre
      const metaId = `group-${checkId}`;

      const totalNodesInStack = stageIds.length + 1; // Stages + Check

      // Calculate total height of the stack based on effective heights.
      // Base height + (N-1) overlaps.
      const stackHeight =
        GRAPH_CONFIG.nodeHeight + (totalNodesInStack - 1) * EFFECTIVE_HEIGHT;

      dagreGraph.setNode(metaId, {
        width: GRAPH_CONFIG.nodeWidth,
        height: stackHeight,
        groupInfo,
      });

      // Map actual RF nodes to this dagre meta-node
      nodesByDagreId.set(checkId, metaId);
      stageIds.forEach((stageId) => {
        nodesByDagreId.set(stageId, metaId);
      });
    });

    // 2. Add standalone nodes to Dagre
    this.nodes.forEach((node) => {
      if (!nodesByDagreId.has(node.id)) {
        dagreGraph.setNode(node.id, {
          width: GRAPH_CONFIG.nodeWidth,
          height: GRAPH_CONFIG.nodeHeight,
        });
        nodesByDagreId.set(node.id, node.id);
      }
    });

    // 3. Add edges to Dagre (mapping original node IDs to group IDs if necessary)
    this.edges.forEach((edge) => {
      const dagreSource = nodesByDagreId.get(edge.source);
      const dagreTarget = nodesByDagreId.get(edge.target);
      // Avoid self-loops in Dagre if nodes belong to same group
      if (dagreSource && dagreTarget && dagreSource !== dagreTarget) {
        dagreGraph.setEdge(dagreSource, dagreTarget);
      }
    });

    // 4. Run Dagre Layout and compact vertical coordinates.
    // Dagre does not expose per-node `order` in its public output, so we run
    // full `dagre.layout` to recover crossing-minimized intra-column order from
    // `node.y`, then overwrite `node.y` in place via `compactVerticalPositions`.
    // Note: `dagreGraph.graph().height` and edge `points` remain at Dagre's
    // pre-compaction values and must not be read downstream; React Flow routes
    // edges and derives viewport bounds from the compacted node positions.
    dagre.layout(dagreGraph);
    compactVerticalPositions(
      dagreGraph,
      GRAPH_CONFIG.nodeSep,
      GRAPH_CONFIG.marginY,
    );

    // 5. Apply calculated positions and styles to nodes
    this.nodes = this.nodes.map((node) => {
      const dagreId = nodesByDagreId.get(node.id);
      if (!dagreId) return node; // Should not happen

      // dagreNode can be a simple node or one containing DagreAssignmentGroupData
      const dagreNode: dagre.Node<DagreAssignmentGroupData> =
        dagreGraph.node(dagreId);

      // Top-left of the node/meta-node bounding box
      const baseX = dagreNode.x - dagreNode.width / 2;
      const baseY = dagreNode.y - dagreNode.height / 2;

      if (dagreNode.groupInfo) {
        // Node belongs to a group; calculate position within stack.
        this.layoutGroupedNode(node, baseX, baseY, dagreNode.groupInfo);
      } else {
        // Standalone node
        this.layoutStandaloneNode(node, baseX, baseY);
      }

      return node;
    });
  }

  private layoutStandaloneNode(node: ChronicleNode, x: number, y: number) {
    node.data = { ...node.data, isGrouped: false };
    node.position = { x, y };

    // Don't overwrite style if already styled as collapsed group.
    if (node.data.isCollapsed) {
      return;
    }

    if (isStage(node.data.view)) {
      const colors = getStageColors(
        node.data.resultStatus as StageResultStatus,
      );
      node.style = NODE_STYLES.stage(colors);
    } else {
      const colors = getCheckColors(
        node.data.resultStatus as CheckResultStatus,
      );
      node.style = NODE_STYLES.check(colors);
    }
  }

  private layoutGroupedNode(
    node: ChronicleNode,
    baseX: number,
    baseY: number,
    group: CheckAssignmentGroup,
  ) {
    node.data = { ...node.data, isGrouped: true };
    const { stageIds, checkId } = group;
    const numStages = stageIds.length;

    if (node.id === checkId) {
      // Check goes at the bottom of the stack
      // Y offset is N * EFFECTIVE_HEIGHT
      const colors = getCheckColors(
        node.data.resultStatus as CheckResultStatus,
      );
      node.position = {
        x: baseX,
        y: baseY + numStages * EFFECTIVE_HEIGHT,
      };
      node.style = NODE_STYLES.checkGrouped(colors);
    } else {
      // It's a stage
      const stageIndex = stageIds.indexOf(node.id);
      if (stageIndex !== -1) {
        node.position = {
          x: baseX,
          y: baseY + stageIndex * EFFECTIVE_HEIGHT,
        };
        const colors = getStageColors(
          node.data.resultStatus as StageResultStatus,
        );
        node.style = this.getGroupedStageStyle(stageIndex, numStages, colors);
      }
    }
  }

  private getGroupedStageStyle(
    index: number,
    totalStages: number,
    colors: NodeColors = COLORS.stagePending,
  ) {
    if (totalStages === 1) {
      return NODE_STYLES.stageGrouped(colors);
    } else if (index === 0) {
      return NODE_STYLES.stageGroupedTop(colors);
    } else if (index === totalStages - 1) {
      return NODE_STYLES.stageGroupedBottom(colors);
    } else {
      return NODE_STYLES.stageGroupedMiddle(colors);
    }
  }
}
