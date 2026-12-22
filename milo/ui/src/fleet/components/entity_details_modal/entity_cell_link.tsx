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

import { Link as MuiLink } from '@mui/material';
import { MRT_Column, MRT_RowData } from 'material-react-table';
import React, { useState } from 'react';

import { sortLabelValues } from '@/fleet/components/device_table/dimensions';
import { EllipsisTooltip } from '@/fleet/components/ellipsis_tooltip';
import { CellWithTooltip } from '@/fleet/components/table/cell_with_tooltip';
import { DIMENSION_SEPARATOR } from '@/fleet/constants/dimension_separator';
import { BLANK_VALUE } from '@/fleet/constants/filters';
import { focusRingSx } from '@/fleet/theme/recipes';
import { FC_CellProps } from '@/fleet/types/table';

import { ChromeOsEntityType, EntityDetailsModal } from './entity_details_modal';

export const EntityTriggerButton = ({
  entityType,
  value,
  bold = false,
}: {
  readonly entityType: ChromeOsEntityType;
  readonly value: string;
  readonly bold?: boolean;
}) => {
  const [open, setOpen] = useState(false);
  return (
    <>
      <MuiLink
        component="button"
        type="button"
        underline="hover"
        aria-label={`View ${entityType} details for ${value}`}
        onClick={(e) => {
          e.stopPropagation();
          setOpen(true);
        }}
        sx={{
          ...focusRingSx,
          font: 'inherit',
          fontWeight: bold ? 600 : undefined,
          verticalAlign: 'baseline',
          textAlign: 'left',
          cursor: 'pointer',
        }}
      >
        {value}
      </MuiLink>
      {open && (
        <EntityDetailsModal
          target={{ entityType, value }}
          onClose={() => setOpen(false)}
        />
      )}
    </>
  );
};

const parseValues = (raw: unknown): readonly string[] => {
  const parts = Array.isArray(raw)
    ? raw.map((item) => String(item ?? ''))
    : String(raw ?? '').split(DIMENSION_SEPARATOR);
  return sortLabelValues(parts.map((p) => p.trim()).filter(Boolean));
};

export const EntityCellLink = <R extends MRT_RowData = MRT_RowData>({
  entityType,
  value,
  column,
}: {
  readonly entityType: ChromeOsEntityType;
  readonly value: unknown;
  readonly column?: MRT_Column<R, unknown>;
}) => {
  const values = parseValues(value);
  if (values.length === 0) {
    return column ? <CellWithTooltip column={column} value="" /> : null;
  }

  const display = values.join(DIMENSION_SEPARATOR);
  const links = values.map((item, idx) => (
    <React.Fragment key={`${item}-${idx}`}>
      {idx > 0 && DIMENSION_SEPARATOR}
      {item === BLANK_VALUE || item === '-' ? (
        <span>{item}</span>
      ) : (
        <EntityTriggerButton entityType={entityType} value={item} />
      )}
    </React.Fragment>
  ));

  return column ? (
    <CellWithTooltip column={column} value={links} tooltipTitle={display} />
  ) : (
    <EllipsisTooltip tooltip={display}>{links}</EllipsisTooltip>
  );
};

// eslint-disable-next-line react-refresh/only-export-components
export function renderEntityCell<R extends MRT_RowData>(
  entityType: ChromeOsEntityType,
): (props: FC_CellProps<R>) => React.ReactElement {
  const Cell = (props: FC_CellProps<R>) => (
    <EntityCellLink<R>
      entityType={entityType}
      value={props.cell.getValue()}
      column={props.column}
    />
  );
  Cell.displayName = `renderEntityCell(${entityType})`;
  return Cell;
}
