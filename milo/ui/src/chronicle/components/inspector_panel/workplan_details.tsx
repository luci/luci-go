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

import { Box } from '@mui/material';
import { useMemo } from 'react';

import { toString } from '@/chronicle/utils/id';
import { renderTimestamp } from '@/chronicle/utils/time_utils';
import { WorkPlan } from '@/proto/turboci/graph/orchestrator/v1/workplan.pb';

import { DetailRow } from './detail_row';
import { GenericJsonDetails } from './generic_json_details';
import { RenderMode } from './types';

export interface WorkplanDetailsProps {
  workplan: WorkPlan;
  renderMode?: RenderMode;
}

export function WorkplanDetails({
  workplan,
  renderMode,
}: WorkplanDetailsProps) {
  // Omit checks and stages from raw JSON so large workplans stay fast to render
  // and workplan-level metadata remains readable.
  const metadataJson = useMemo(
    () =>
      JSON.stringify({
        ...workplan,
        checks: undefined,
        stages: undefined,
      }),
    [workplan],
  );

  const isDynamicWorkflow =
    !workplan.workflowName && !!workplan.dynamicWorkflowName;
  const workflowLabel = isDynamicWorkflow
    ? 'Workflow Name (Dynamic)'
    : 'Workflow Name';
  const workflowValue = workplan.workflowName || workplan.dynamicWorkflowName;

  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
      {renderMode === RenderMode.Json ? (
        <GenericJsonDetails json={metadataJson} maxHeight="none" />
      ) : (
        <Box sx={{ display: 'flex', flexDirection: 'column', gap: 1 }}>
          <DetailRow
            label="ID"
            value={
              workplan.identifier ? toString(workplan.identifier) : undefined
            }
          />
          <DetailRow label="Realm" value={workplan.realm} />
          <DetailRow label={workflowLabel} value={workflowValue} />
          <DetailRow
            label="Version"
            value={renderTimestamp(workplan.version?.ts)}
          />
          <DetailRow label="Stages" value={String(workplan.stages.length)} />
          <DetailRow label="Checks" value={String(workplan.checks.length)} />
        </Box>
      )}
    </Box>
  );
}
