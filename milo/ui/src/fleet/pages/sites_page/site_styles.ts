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

import {
  actionRowSx,
  datePresetChipSx,
  focusRingSx,
  pillInputSx,
  surfaceCardClippedSx,
} from '@/fleet/theme/recipes';
import * as tk from '@/fleet/theme/tokens';

const c = tk.fleetColors;

export const tnumSx = { fontVariantNumeric: 'tabular-nums' } as const;
export const ctrlIconSx = { fontSize: tk.iconSizes.control } as const;

export const headerRowSx = {
  ...actionRowSx,
  justifyContent: 'space-between',
  gap: 1.5,
} as const;

export const detailBodySx = {
  px: 3,
  py: 2,
  display: 'flex',
  flexDirection: 'column',
  gap: 2,
} as const;

export const outlinedCardSx = {
  ...surfaceCardClippedSx,
  boxShadow: 'none',
} as const;

export const metricColSx = {
  display: 'flex',
  flexDirection: 'column',
  alignItems: 'flex-start',
  gap: 0.25,
  minWidth: 0,
} as const;

export const metricLabelSx = {
  fontSize: tk.fontSizes.caption,
  fontWeight: 400,
  color: c.textSecondary,
  lineHeight: 1.25,
  whiteSpace: 'nowrap',
} as const;

export const metricSubSx = {
  fontSize: tk.fontSizes.caption,
  color: c.textTertiary,
  lineHeight: 1.3,
  whiteSpace: 'nowrap',
  ...tnumSx,
} as const;

export const metricLinkSx = {
  display: 'inline-flex',
  alignItems: 'center',
  gap: 0.5,
  color: c.textPrimary,
  textDecorationColor: c.borderEmphasis,
  '&:hover': { color: c.primary, textDecorationColor: c.primary },
  ...focusRingSx,
  borderRadius: tk.radii.sm,
} as const;

export const getMetricNumSx = (dense: boolean) => ({
  fontFamily: tk.fontFamilies.display,
  fontSize: dense ? tk.fontSizes.headline : tk.fontSizes.display,
  fontWeight: 500,
  lineHeight: 1.15,
  letterSpacing: '-0.01em',
  color: c.textPrimary,
  ...tnumSx,
});

export const getSummaryRowSx = (
  idx: number,
  isInteractive: boolean,
  isSel: boolean,
  isPrevSel: boolean,
  py: number,
) => ({
  borderTop:
    idx > 0
      ? isSel || isPrevSel
        ? `1px solid ${c.borderPrimary}`
        : tk.borders.divider
      : 'none',
  bgcolor: isSel ? tk.toneColors.info.surface : c.surface,
  borderLeft: isInteractive
    ? isSel
      ? `3px solid ${c.primary}`
      : '3px solid transparent'
    : 'none',
  '&:hover': isInteractive
    ? { bgcolor: isSel ? tk.toneColors.info.surface : c.surfaceTonal }
    : undefined,
  px: 2.5,
  py,
  flex: 1,
  display: 'grid',
  gridTemplateColumns: {
    xs: '1fr',
    md: '184px minmax(0, 0.9fr) minmax(0, 1.3fr) minmax(0, 0.95fr) minmax(0, 1.05fr) 100px',
  },
  alignItems: 'center',
  columnGap: { xs: 1.5, md: 2 },
  rowGap: 1.25,
  minWidth: 0,
  cursor: isInteractive ? 'pointer' : 'default',
  transition: 'background-color 0.15s ease',
});

export const getRowIdentityColSx = (isSel: boolean) => ({
  display: 'flex',
  alignItems: 'center',
  gap: 1.5,
  minWidth: 0,
  pr: { md: 2 },
  borderRight: {
    xs: 'none',
    md: isSel ? `1px solid ${c.borderPrimary}` : tk.borders.divider,
  },
  alignSelf: 'stretch',
});

export const platformLogoLgSx = {
  width: 28,
  height: 28,
  objectFit: 'contain',
  flexShrink: 0,
} as const;

export const getRowTitleSx = (isSel: boolean) => ({
  fontFamily: tk.fontFamilies.display,
  fontSize: tk.fontSizes.title,
  fontWeight: 500,
  lineHeight: 1.2,
  color: isSel ? c.primary : c.textPrimary,
  m: 0,
});

export const getRowSelectorBtnSx = (isSel: boolean) => ({
  ...getRowTitleSx(isSel),
  background: 'none',
  border: 'none',
  p: 0,
  cursor: 'pointer',
  textAlign: 'left',
  maxWidth: '100%',
  overflow: 'hidden',
  textOverflow: 'ellipsis',
  whiteSpace: 'nowrap',
  borderRadius: tk.radii.sm,
  '&:hover': { color: c.primary },
  ...focusRingSx,
});

export const helpPillTriggerSx = {
  display: 'inline-flex',
  cursor: 'help',
  borderRadius: tk.radii.pill,
  ...focusRingSx,
} as const;

export const rowActionColSx = {
  display: 'flex',
  flexDirection: 'column',
  alignItems: { xs: 'flex-start', md: 'flex-end' },
  justifyContent: 'center',
  alignSelf: 'stretch',
  gap: 0.375,
  flexShrink: 0,
  whiteSpace: 'nowrap',
} as const;

export const viewDevicesLinkSx = {
  display: 'inline-flex',
  alignItems: 'center',
  gap: 0.375,
  fontSize: tk.fontSizes.caption,
  fontWeight: 500,
  color: c.primary,
} as const;

export const summaryEmptySx = {
  flex: 1,
  px: 3,
  py: 2.5,
  display: 'flex',
  alignItems: 'center',
  justifyContent: 'space-between',
  gap: 2,
  flexWrap: 'wrap',
} as const;

export const monoCodeSx = {
  fontFamily: tk.fontFamilies.mono,
  fontSize: tk.fontSizes.caption,
  fontWeight: 500,
} as const;

export const smallLogoSx = {
  width: 16,
  height: 16,
  objectFit: 'contain',
  flexShrink: 0,
} as const;

export const rightAlignColProps = {
  muiTableHeadCellProps: { align: 'right' as const },
  muiTableBodyCellProps: { align: 'right' as const },
};

export const sectionBarBaseSx = {
  ...actionRowSx,
  justifyContent: 'space-between',
  borderBottom: tk.borders.divider,
  px: 2,
  gap: 1.5,
  flexWrap: 'wrap',
} as const;

export const breakdownSectionCardSx = {
  ...outlinedCardSx,
  display: 'flex',
  flexDirection: 'column',
} as const;

export const breakdownSearchInputSx = {
  ...pillInputSx,
  minHeight: tk.controlHeights.button,
  height: tk.controlHeights.button,
  boxShadow: 'none',
} as const;

export const dimensionChipSx = {
  ...datePresetChipSx,
  '& .MuiChip-label, & .MuiChip-labelSmall': {
    px: 1.25,
  },
} as const;

export const inlineBaselineSx = {
  display: 'inline-flex',
  alignItems: 'baseline',
  gap: 0.75,
  ...tnumSx,
} as const;

export const breakdownTableOptions = {
  enableTopToolbar: false,
  enableColumnActions: false,
  enableColumnFilters: false,
  enableColumnResizing: false,
  enableGlobalFilter: false,
  enableSorting: true,
  manualSorting: false,
  enablePagination: true,
  enableRowVirtualization: false,
  enableBottomToolbar: true,
  initialState: {
    pagination: { pageSize: 100, pageIndex: 0 },
  },
  muiTableContainerProps: { sx: { maxHeight: 'none' } },
  muiTablePaperProps: {
    elevation: 0,
    sx: { boxShadow: 'none', borderRadius: 0, border: 'none' },
  },
};
