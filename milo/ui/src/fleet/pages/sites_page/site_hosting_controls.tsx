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

import ArrowDropDownIcon from '@mui/icons-material/ArrowDropDown';
import CheckIcon from '@mui/icons-material/Check';
import {
  Box,
  Checkbox,
  FormControlLabel,
  Menu,
  MenuItem,
  Select,
  Tooltip,
  Typography,
} from '@mui/material';
import { useState } from 'react';

import { StatusPill } from '@/fleet/components/status_pill/status_pill';
import { actionRowSx, focusRingSx } from '@/fleet/theme/recipes';
import * as tk from '@/fleet/theme/tokens';
import {
  HostingType,
  Platform,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import {
  formatPlatformSelectionLabel,
  getMatchingPlatformPreset,
  HOSTING_TYPE_OPTIONS,
  HostingBadge,
  SITE_PLATFORM_PRESETS,
  SitePlatformFilterDraft,
} from './site_helpers';

const H = HostingType;
const c = tk.fleetColors;
const editorRowSx = { ...actionRowSx, gap: 1.25, pt: 0.25 } as const;
const slaasCheckboxLabelSx = {
  m: 0,
  '& .MuiCheckbox-root': { p: 0.5 },
  '& .MuiFormControlLabel-label': {
    fontSize: tk.fontSizes.caption,
    fontWeight: 500,
  },
} as const;
const badgeWrapSx = {
  ...focusRingSx,
  display: 'inline-flex',
  cursor: 'help',
  flexShrink: 1,
  minWidth: 0,
  maxWidth: '100%',
  overflow: 'hidden',
  borderRadius: tk.radii.pill,
} as const;
const badgeLabelSx = {
  overflow: 'hidden',
  textOverflow: 'ellipsis',
  minWidth: 0,
} as const;
const hostingSelectBaseSx = {
  height: 28,
  borderRadius: tk.radii.pill,
  fontSize: tk.fontSizes.caption,
  color: c.textPrimary,
  '& .MuiSelect-select': {
    py: 0,
    pl: 1.5,
    pr: 3.25,
    display: 'flex',
    alignItems: 'center',
  },
  '& fieldset': { borderColor: c.border },
  '&:hover fieldset': { borderColor: c.borderHover },
  '& .MuiSelect-icon': { color: c.textSecondary },
} as const;
const hostingSelectActiveSx = {
  ...hostingSelectBaseSx,
  backgroundColor: c.primaryContainer,
  color: c.primary,
  fontWeight: 500,
  '& fieldset': { borderColor: c.primary },
  '&:hover fieldset': { borderColor: c.primary },
  '& .MuiSelect-icon': { color: c.primary },
} as const;

export const HostingBadgePill = ({
  badge,
}: {
  readonly badge: HostingBadge;
}) => (
  <Tooltip title={badge.tooltip}>
    <Box component="span" tabIndex={0} sx={badgeWrapSx}>
      <StatusPill tone={badge.tone} dot={false} size="compact">
        <Box component="span" sx={badgeLabelSx}>
          {badge.label}
        </Box>
      </StatusPill>
    </Box>
  </Tooltip>
);

const presetBtnSx = (active: boolean) => ({
  ...focusRingSx,
  display: 'inline-flex',
  alignItems: 'center',
  gap: 0.25,
  height: 28,
  pl: 1.5,
  pr: 0.75,
  borderRadius: tk.radii.pill,
  border: `1px solid ${active ? c.primary : c.border}`,
  backgroundColor: active ? c.primaryContainer : 'transparent',
  color: active ? c.primary : c.textPrimary,
  fontSize: tk.fontSizes.caption,
  fontFamily: 'inherit',
  fontWeight: active ? 500 : 400,
  cursor: 'pointer',
  whiteSpace: 'nowrap',
  transition: 'background-color 0.15s ease, border-color 0.15s ease',
  '&:hover': {
    backgroundColor: active ? c.primaryContainerHover : c.primaryContainer,
    borderColor: active ? c.primary : c.borderHover,
  },
});
const presetItemSx = {
  display: 'flex',
  alignItems: 'center',
  justifyContent: 'space-between',
  gap: 2,
  minWidth: 220,
} as const;
const presetArrowSx = { fontSize: 18 } as const;
const presetCheckSx = { fontSize: 16, color: c.primary } as const;

export const SitePlatformPresetFilter = ({
  value,
  onChange,
}: {
  readonly value: readonly Platform[];
  readonly onChange: (next: readonly Platform[]) => void;
}) => {
  const [anchorEl, setAnchorEl] = useState<HTMLElement | null>(null);
  const activePreset = getMatchingPlatformPreset(value);
  const label = formatPlatformSelectionLabel(value);
  return (
    <>
      <Box
        component="button"
        type="button"
        aria-haspopup="menu"
        aria-expanded={Boolean(anchorEl)}
        onClick={(e) => setAnchorEl(e.currentTarget)}
        sx={presetBtnSx(activePreset !== 'pdeio')}
      >
        {label}
        <ArrowDropDownIcon aria-hidden="true" sx={presetArrowSx} />
      </Box>
      <Menu
        anchorEl={anchorEl}
        open={Boolean(anchorEl)}
        onClose={() => setAnchorEl(null)}
      >
        {SITE_PLATFORM_PRESETS.map((opt) => (
          <MenuItem
            key={opt.id}
            selected={opt.id === activePreset}
            onClick={() => {
              setAnchorEl(null);
              onChange(opt.platforms);
            }}
            sx={presetItemSx}
          >
            <Box>
              <Typography variant="body2" fontWeight={500}>
                {opt.label}
              </Typography>
              <Typography variant="caption" color="text.secondary">
                {opt.description}
              </Typography>
            </Box>
            {opt.id === activePreset && <CheckIcon sx={presetCheckSx} />}
          </MenuItem>
        ))}
      </Menu>
    </>
  );
};

export interface SiteHostingFilterProps {
  readonly value: HostingType | null;
  readonly onChange: (next: HostingType | null) => void;
}

export const SiteHostingFilter = ({
  value,
  onChange,
}: SiteHostingFilterProps) => {
  const activeLabel = HOSTING_TYPE_OPTIONS.find(
    (o) => o.value === value,
  )?.label;
  return (
    <Select
      size="small"
      displayEmpty
      value={value === null ? '' : String(value)}
      onChange={(e) => {
        const matched = HOSTING_TYPE_OPTIONS.find(
          (o) => String(o.value) === e.target.value,
        );
        onChange(matched ? matched.value : null);
      }}
      renderValue={() =>
        activeLabel ? `Hosting: ${activeLabel}` : 'Hosting: All'
      }
      inputProps={{ 'aria-label': 'Filter sites by hosting type' }}
      sx={value === null ? hostingSelectBaseSx : hostingSelectActiveSx}
    >
      <MenuItem value="">All hosting</MenuItem>
      {HOSTING_TYPE_OPTIONS.map((opt) => (
        <MenuItem key={opt.value} value={String(opt.value)}>
          {opt.label}
        </MenuItem>
      ))}
    </Select>
  );
};

export interface SitePlatformHostingControlsProps {
  readonly platformLabel: string;
  readonly draft: SitePlatformFilterDraft;
  readonly onChange: (patch: Partial<SitePlatformFilterDraft>) => void;
}

export const SitePlatformHostingControls = ({
  platformLabel,
  draft,
  onChange,
}: SitePlatformHostingControlsProps) => {
  const isSlaas = draft.hostingType === H.HOSTING_TYPE_SLAAS;
  const handleToggle = (checked: boolean) =>
    onChange(
      checked
        ? { hostingType: H.HOSTING_TYPE_SLAAS, supportedBy: 'OmniLab' }
        : { hostingType: H.HOSTING_TYPE_DEDICATED, supportedBy: '' },
    );

  return (
    <Box sx={editorRowSx}>
      <FormControlLabel
        sx={slaasCheckboxLabelSx}
        control={
          <Checkbox
            size="small"
            checked={isSlaas}
            onChange={(_, checked) => handleToggle(checked)}
            inputProps={{ 'aria-label': `Mark ${platformLabel} as SLaaS` }}
          />
        }
        label="SLaaS (OmniLab supported)"
      />
      {!isSlaas && (
        <Typography variant="caption" color="text.secondary">
          Managed lab by default
        </Typography>
      )}
    </Box>
  );
};
