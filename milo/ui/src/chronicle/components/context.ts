// Copyright 2024 The LUCI Authors.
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

import { createContext } from 'react';

import { TurboCIEnvironment } from '@/common/hooks/grpc_query/turbo_ci/turbo_ci';
import { ValueData } from '@/proto/turboci/graph/orchestrator/v1/value_data.pb';
import { WorkPlan } from '@/proto/turboci/graph/orchestrator/v1/workplan.pb';

import { WorkflowType } from '../fake_turboci_graph';
import {
  fromString,
  root,
  toString as idToString,
  workplan,
} from '../utils/id';

export const DEMO_WORKPLAN_ID = 'demo';
export const DEMO_ENVIRONMENT_NAME = 'demo';

/**
 * Returns the canonical TurboCI identifier string (e.g. `L12345`) used to
 * represent selecting the WorkPlan itself in `selectedNodeId`.
 */
export function getWorkplanNodeId(workplanId: string): string {
  if (!workplanId) {
    return '';
  }
  try {
    const parsed = fromString(workplanId);
    const wpId = root(parsed).wp?.id;
    if (wpId) {
      return idToString(workplan(wpId));
    }
  } catch {
    // Ignore parse errors for bare (unprefixed) workplan IDs.
  }
  try {
    return idToString(workplan(workplanId));
  } catch {
    return `L${workplanId}`;
  }
}

export enum DetectionErrorType {
  Timeout = 'timeout',
  Error = 'error',
  NoAccess = 'no-access',
  InvalidScopes = 'invalid-scopes',
}

export interface FailedEnvironment {
  env: TurboCIEnvironment;
  errorType: DetectionErrorType;
}

export interface ChronicleContextType {
  workplanId: string;
  graph: WorkPlan | undefined;
  valueDataMap: Map<string, ValueData>;
  activeEnvironment: string | undefined;
  setActiveEnvironment: (environment: string | undefined) => void;

  // Workflow type for fake data generation only.
  workflowType: WorkflowType;
  setWorkflowType: (type: WorkflowType) => void;

  // Selected Check/Stage node ID from URL query param `nodeId` (undefined while
  // the WorkPlan itself is selected). Calling `setSelectedNodeId` replaces or
  // clears workplan selection as well.
  selectedNodeId: string | undefined;
  setSelectedNodeId: (id: string | undefined) => void;

  // Whether the WorkPlan itself is selected via the URL query param `nodeId`.
  isWorkplanSelected: boolean;
  setIsWorkplanSelected: (selected: boolean) => void;

  // Detection states
  detecting: boolean;
  setDetecting: (detecting: boolean) => void;
  detectionFailed: boolean;
  setDetectionFailed: (failed: boolean) => void;
  showEnvDialog: boolean;
  setShowEnvDialog: (show: boolean) => void;
  foundEnvironments: TurboCIEnvironment[];
  requestedEnvFailed: string | undefined;
  failedEnvironments: FailedEnvironment[];
  detectionCancelled: boolean;
  setDetectionCancelled: (cancelled: boolean) => void;
}

export const ChronicleContext = createContext<ChronicleContextType>({
  workplanId: '',
  graph: undefined,
  valueDataMap: new Map(),
  activeEnvironment: undefined,
  setActiveEnvironment: () => {},
  workflowType: WorkflowType.ANDROID,
  setWorkflowType: () => {},
  selectedNodeId: undefined,
  setSelectedNodeId: () => {},
  isWorkplanSelected: false,
  setIsWorkplanSelected: () => {},
  detecting: false,
  setDetecting: () => {},
  detectionFailed: false,
  setDetectionFailed: () => {},
  showEnvDialog: false,
  setShowEnvDialog: () => {},
  foundEnvironments: [],
  requestedEnvFailed: undefined,
  failedEnvironments: [],
  detectionCancelled: false,
  setDetectionCancelled: () => {},
});
