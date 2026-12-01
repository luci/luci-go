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

import CloseIcon from '@mui/icons-material/Close';
import HelpOutlineIcon from '@mui/icons-material/HelpOutline';
import { Box, ButtonBase, IconButton, Paper, Typography } from '@mui/material';
import { useState } from 'react';

import { AssignmentType } from '../utils/assignment_utils';
import {
  ASSIGNMENT_EDGE_APPEARANCE,
  ASSIGNMENT_GLYPHS,
  DEPENDENCY_EDGE_APPEARANCE,
} from '../utils/graph_builder';

const editing = ASSIGNMENT_EDGE_APPEARANCE[AssignmentType.EDITING];
const execution = ASSIGNMENT_EDGE_APPEARANCE[AssignmentType.EXECUTION];

const LEGEND_ITEMS = [
  {
    label: 'Dependency',
    description: 'The target node depends on the source node.',
    color: DEPENDENCY_EDGE_APPEARANCE.color,
    strokeDasharray: DEPENDENCY_EDGE_APPEARANCE.strokeDasharray,
  },
  {
    label: `${ASSIGNMENT_GLYPHS[AssignmentType.EDITING]} Stage plans check`,
    description:
      'The stage edits the check (options, dependencies) while the check is PLANNING.',
    color: editing.color,
    strokeDasharray: editing.strokeDasharray,
  },
  {
    label: `${ASSIGNMENT_GLYPHS[AssignmentType.EXECUTION]} Stage executes check`,
    description:
      "The stage produces the check's results once the check is WAITING.",
    color: execution.color,
    strokeDasharray: execution.strokeDasharray,
  },
] as const;

/**
 * Collapsible legend explaining the visual encoding of the graph: dependency
 * edges and the two kinds of Stage -> Check assignments (editing/planning vs.
 * execution). Starts hidden behind a compact toggle pill.
 */
export function GraphLegend() {
  const [open, setOpen] = useState(false);

  if (!open) {
    return (
      <Paper elevation={2} sx={{ borderRadius: 1 }}>
        <ButtonBase
          onClick={() => setOpen(true)}
          aria-expanded={false}
          aria-label="Show graph legend"
          sx={{
            display: 'flex',
            alignItems: 'center',
            gap: 0.5,
            px: 1,
            py: 0.5,
            borderRadius: 1,
          }}
        >
          <HelpOutlineIcon sx={{ fontSize: 16, color: 'text.secondary' }} />
          <Typography variant="caption" sx={{ fontWeight: 'bold' }}>
            Legend
          </Typography>
        </ButtonBase>
      </Paper>
    );
  }

  return (
    <Paper
      elevation={2}
      role="region"
      aria-label="Graph legend"
      sx={{
        display: 'flex',
        flexDirection: 'column',
        gap: 0.5,
        p: 1,
        borderRadius: 1,
        maxWidth: 260,
      }}
    >
      <Box
        sx={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          gap: 1,
        }}
      >
        <Typography variant="caption" sx={{ fontWeight: 'bold' }}>
          Legend
        </Typography>
        <IconButton
          size="small"
          onClick={() => setOpen(false)}
          aria-expanded={true}
          aria-label="Hide graph legend"
          sx={{ p: 0.25 }}
        >
          <CloseIcon sx={{ fontSize: 16 }} />
        </IconButton>
      </Box>
      {LEGEND_ITEMS.map(({ label, description, color, strokeDasharray }) => (
        <Box
          key={label}
          sx={{ display: 'flex', alignItems: 'center', gap: 1 }}
          title={description}
        >
          <svg
            width={40}
            height={12}
            aria-hidden="true"
            style={{ flexShrink: 0 }}
          >
            <line
              x1={1}
              y1={6}
              x2={31}
              y2={6}
              stroke={color}
              strokeWidth={1.5}
              strokeDasharray={strokeDasharray}
              strokeLinecap="round"
            />
            <polygon points="31,1.5 39,6 31,10.5" fill={color} />
          </svg>
          <Typography variant="caption" sx={{ lineHeight: 1.3 }}>
            {label}
          </Typography>
        </Box>
      ))}
      <Typography
        variant="caption"
        color="text.secondary"
        sx={{ lineHeight: 1.3 }}
      >
        Stages stacked on top of a check execute that check. Select a node to
        reveal its assignment edges.
      </Typography>
    </Paper>
  );
}
