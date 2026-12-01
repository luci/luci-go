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

import CheckCircleIcon from '@mui/icons-material/CheckCircle';
import UnfoldLessIcon from '@mui/icons-material/UnfoldLess';
import UnfoldLessDoubleIcon from '@mui/icons-material/UnfoldLessDouble';
import UnfoldMoreDoubleIcon from '@mui/icons-material/UnfoldMoreDouble';
import {
  Badge,
  Box,
  Checkbox,
  FormControl,
  FormControlLabel,
  IconButton,
  InputLabel,
  MenuItem,
  Paper,
  Select,
  Tooltip,
  Typography,
} from '@mui/material';
import { Panel as ReactFlowPanel } from '@xyflow/react';
import { useContext } from 'react';
import { useNavigate, useParams } from 'react-router';

import { TURBO_CI_ENVIRONMENTS } from '@/common/hooks/grpc_query/turbo_ci/turbo_ci';

import { WorkflowType } from '../fake_turboci_graph';

import {
  ChronicleContext,
  DEMO_ENVIRONMENT_NAME,
  DEMO_WORKPLAN_ID,
} from './context';
import { UseNodeSearchResult } from './hooks/use_node_search';
import { NodeSearchBox } from './node_search_box';

const SHOW_ASSIGNMENT_EDGES_TOOLTIP =
  'Draw assignment edges for stages targeting multiple visible checks or groups. ' +
  'Single-target assignment edges are always shown, and selecting a node reveals its hidden assignment edges.';

export interface GraphControlPanelProps {
  search: UseNodeSearchResult;
  showAssignmentEdges: boolean;
  onShowAssignmentEdgesChange: (checked: boolean) => void;
  autoFitSelection: boolean;
  onAutoFitSelectionChange: (checked: boolean) => void;
  showCriticalPath: boolean;
  onShowCriticalPathChange: (checked: boolean) => void;
  onCollapseAllSuccessful: () => void;
  onCollapseAll: () => void;
  onExpandAll: () => void;
  bottomClearancePx: number;
}

/**
 * Top-left control panel overlay in GraphView containing node search, environment/workflow
 * selectors, display toggles, and collapsible group actions.
 */
export function GraphControlPanel({
  search,
  showAssignmentEdges,
  onShowAssignmentEdgesChange,
  autoFitSelection,
  onAutoFitSelectionChange,
  showCriticalPath,
  onShowCriticalPathChange,
  onCollapseAllSuccessful,
  onCollapseAll,
  onExpandAll,
  bottomClearancePx,
}: GraphControlPanelProps) {
  const { workplanId: urlWorkplanId } = useParams<{ workplanId: string }>();
  const navigate = useNavigate();
  const {
    workplanId,
    workflowType,
    setWorkflowType,
    selectedNodeId,
    setSelectedNodeId,
    activeEnvironment,
    setActiveEnvironment,
    foundEnvironments,
  } = useContext(ChronicleContext);

  const {
    searchQuery,
    matchedNodeIds,
    safeMatchIndex,
    isCurrentMatchSelected,
    isIndexReady,
    handleSearchChange,
    handleClearSearch,
    handleNextMatch,
    handlePrevMatch,
    stepToMatch,
    cancelPendingMatchNav,
  } = search;

  return (
    <ReactFlowPanel
      position="top-left"
      style={{
        bottom: bottomClearancePx,
        display: 'flex',
        flexDirection: 'column',
        pointerEvents: 'none',
      }}
    >
      <Paper
        elevation={2}
        sx={{
          display: 'flex',
          flexDirection: 'column',
          gap: 0,
          p: 1,
          borderRadius: 1,
          maxHeight: '100%',
          overflowY: 'auto',
          pointerEvents: 'auto',
          boxSizing: 'border-box',
          '& > *': { flexShrink: 0 },
        }}
      >
        <NodeSearchBox
          searchQuery={searchQuery}
          matchedNodeIds={matchedNodeIds}
          safeMatchIndex={safeMatchIndex}
          isCurrentMatchSelected={isCurrentMatchSelected}
          selectedNodeId={selectedNodeId}
          disabled={!isIndexReady}
          onSearchChange={handleSearchChange}
          onClearSearch={handleClearSearch}
          onNextMatch={handleNextMatch}
          onPrevMatch={handlePrevMatch}
          onStepToMatch={stepToMatch}
        />
        <FormControl fullWidth size="small" sx={{ mt: 1.5 }}>
          <InputLabel id="environment-select-label">Environment</InputLabel>
          <Select
            labelId="environment-select-label"
            id="environment-select"
            value={activeEnvironment || ''}
            label="Environment"
            sx={{ '& .MuiSelect-select': { py: 0.75 } }}
            onChange={(e) => {
              const environment = e.target.value;
              if (environment === DEMO_ENVIRONMENT_NAME) {
                const currentPath = window.location.pathname;
                const idToReplace = urlWorkplanId || workplanId;
                const newPath = currentPath.replace(
                  new RegExp(`/chronicle/${idToReplace}(?=/|$)`),
                  '/chronicle/' + DEMO_WORKPLAN_ID,
                );
                navigate(newPath);
              } else {
                setActiveEnvironment(environment);
              }
            }}
          >
            {[
              ...foundEnvironments.filter(
                (env) => env.environment !== DEMO_ENVIRONMENT_NAME,
              ),
              TURBO_CI_ENVIRONMENTS.find(
                (env) => env.environment === DEMO_ENVIRONMENT_NAME,
              ),
            ]
              .filter((env): env is NonNullable<typeof env> => Boolean(env))
              .map((env) => (
                <MenuItem key={env.host} value={env.environment}>
                  {env.environment}
                </MenuItem>
              ))}
          </Select>
        </FormControl>
        {workplanId === DEMO_WORKPLAN_ID && (
          <FormControl fullWidth size="small" sx={{ mt: 1.5 }}>
            <InputLabel id="workflow-type-select-label">
              Workflow Type
            </InputLabel>
            <Select
              labelId="workflow-type-select-label"
              id="workflow-type-select"
              value={workflowType}
              label="Workflow Type"
              sx={{ '& .MuiSelect-select': { py: 0.75 } }}
              onChange={(e) => setWorkflowType(e.target.value as WorkflowType)}
            >
              <MenuItem value={WorkflowType.ANDROID}>Android</MenuItem>
              <MenuItem value={WorkflowType.BROWSER}>Browser</MenuItem>
              <MenuItem value={WorkflowType.BROWSER_FUTURE}>
                Browser Future
              </MenuItem>
              <MenuItem value={WorkflowType.ANDROID_GIGANTIC_POSTSUBMIT}>
                Android Gigantic Postsubmit
              </MenuItem>
            </Select>
          </FormControl>
        )}
        <FormControlLabel
          sx={{ mx: 0, mt: 1 }}
          control={
            <Checkbox
              size="small"
              sx={{ p: 0.5 }}
              checked={showAssignmentEdges}
              onChange={(e) => onShowAssignmentEdgesChange(e.target.checked)}
            />
          }
          label={<Typography variant="body2">Show Assignment Edges</Typography>}
          title={SHOW_ASSIGNMENT_EDGES_TOOLTIP}
        />
        <FormControlLabel
          sx={{ mx: 0, mt: 0.25 }}
          control={
            <Checkbox
              size="small"
              sx={{ p: 0.5 }}
              checked={autoFitSelection}
              onChange={(e) => {
                const checked = e.target.checked;
                cancelPendingMatchNav();
                onAutoFitSelectionChange(checked);
                if (
                  checked &&
                  !selectedNodeId &&
                  isCurrentMatchSelected &&
                  matchedNodeIds.length > 0
                ) {
                  setSelectedNodeId(matchedNodeIds[safeMatchIndex]);
                }
              }}
            />
          }
          label={<Typography variant="body2">Fit View on Selection</Typography>}
        />
        <FormControlLabel
          sx={{ mx: 0, mt: 0.25 }}
          control={
            <Checkbox
              size="small"
              sx={{ p: 0.5 }}
              checked={showCriticalPath}
              onChange={(e) => onShowCriticalPathChange(e.target.checked)}
            />
          }
          label={<Typography variant="body2">Show Critical Path</Typography>}
        />
        <Box
          sx={{
            display: 'flex',
            justifyContent: 'space-around',
            mt: 0.75,
            pt: 0.75,
            borderTop: '1px solid',
            borderColor: 'divider',
          }}
        >
          <Tooltip title="Collapse successful">
            <IconButton
              size="small"
              aria-label="Collapse successful"
              onClick={onCollapseAllSuccessful}
            >
              <Badge
                overlap="circular"
                anchorOrigin={{ vertical: 'bottom', horizontal: 'right' }}
                badgeContent={
                  <CheckCircleIcon
                    sx={{
                      fontSize: 11,
                      color: 'success.main',
                      bgcolor: 'background.paper',
                      borderRadius: '50%',
                    }}
                  />
                }
              >
                <UnfoldLessIcon fontSize="small" />
              </Badge>
            </IconButton>
          </Tooltip>
          <Tooltip title="Collapse all">
            <IconButton
              size="small"
              aria-label="Collapse all"
              onClick={onCollapseAll}
            >
              <UnfoldLessDoubleIcon fontSize="small" />
            </IconButton>
          </Tooltip>
          <Tooltip title="Expand all">
            <IconButton
              size="small"
              aria-label="Expand all"
              onClick={onExpandAll}
            >
              <UnfoldMoreDoubleIcon fontSize="small" />
            </IconButton>
          </Tooltip>
        </Box>
      </Paper>
    </ReactFlowPanel>
  );
}
