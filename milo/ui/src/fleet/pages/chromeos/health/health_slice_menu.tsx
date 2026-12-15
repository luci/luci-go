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
  ArrowBack,
  ArrowForward,
  DeleteOutline,
  Edit,
  PushPin,
} from '@mui/icons-material';
import {
  Divider,
  ListItemIcon,
  ListItemText,
  Menu,
  MenuItem,
} from '@mui/material';

export interface SliceMenuTarget {
  readonly id: string;
  readonly name: string;
}

export interface HealthSliceMenuProps<T extends SliceMenuTarget> {
  readonly slice: T;
  readonly isDefault: boolean;
  readonly anchorEl: HTMLElement | null;
  readonly onClose: (e?: React.MouseEvent) => void;
  readonly onEdit: (slice: T) => void;
  readonly onToggleDefault?: (slice: T) => void;
  readonly onMoveLeft?: (slice: T) => void;
  readonly onMoveRight?: (slice: T) => void;
  readonly disableMoveLeft?: boolean;
  readonly disableMoveRight?: boolean;
  readonly onDelete?: (slice: T) => void;
}

export const HealthSliceMenu = <T extends SliceMenuTarget>({
  slice,
  isDefault,
  anchorEl,
  onClose,
  onEdit,
  onToggleDefault,
  onMoveLeft,
  onMoveRight,
  disableMoveLeft = false,
  disableMoveRight = false,
  onDelete,
}: HealthSliceMenuProps<T>) => (
  <Menu
    anchorEl={anchorEl}
    open={Boolean(anchorEl)}
    onClose={(e: React.MouseEvent) => {
      e?.stopPropagation?.();
      onClose(e);
    }}
    onClick={(e) => e.stopPropagation()}
  >
    <MenuItem
      onClick={(e) => {
        e.stopPropagation();
        onClose(e);
        onEdit(slice);
      }}
    >
      <ListItemIcon>
        <Edit fontSize="small" />
      </ListItemIcon>
      <ListItemText primaryTypographyProps={{ fontSize: '0.8125rem' }}>
        Edit slice
      </ListItemText>
    </MenuItem>

    {onToggleDefault && (
      <MenuItem
        onClick={(e) => {
          e.stopPropagation();
          onClose(e);
          onToggleDefault(slice);
        }}
      >
        <ListItemIcon>
          <PushPin
            fontSize="small"
            sx={{
              color: isDefault ? 'primary.main' : 'inherit',
              transform: isDefault ? 'none' : 'rotate(45deg)',
            }}
          />
        </ListItemIcon>
        <ListItemText primaryTypographyProps={{ fontSize: '0.8125rem' }}>
          {isDefault ? 'Remove as default' : 'Set as default view'}
        </ListItemText>
      </MenuItem>
    )}

    {(onMoveLeft || onMoveRight) && <Divider />}

    {onMoveLeft && (
      <MenuItem
        disabled={disableMoveLeft}
        onClick={(e) => {
          e.stopPropagation();
          onClose(e);
          onMoveLeft(slice);
        }}
      >
        <ListItemIcon>
          <ArrowBack fontSize="small" />
        </ListItemIcon>
        <ListItemText primaryTypographyProps={{ fontSize: '0.8125rem' }}>
          Move left
        </ListItemText>
      </MenuItem>
    )}

    {onMoveRight && (
      <MenuItem
        disabled={disableMoveRight}
        onClick={(e) => {
          e.stopPropagation();
          onClose(e);
          onMoveRight(slice);
        }}
      >
        <ListItemIcon>
          <ArrowForward fontSize="small" />
        </ListItemIcon>
        <ListItemText primaryTypographyProps={{ fontSize: '0.8125rem' }}>
          Move right
        </ListItemText>
      </MenuItem>
    )}

    {onDelete && <Divider />}

    {onDelete && (
      <MenuItem
        onClick={(e) => {
          e.stopPropagation();
          onClose(e);
          onDelete(slice);
        }}
        sx={{ color: 'error.main' }}
      >
        <ListItemIcon>
          <DeleteOutline fontSize="small" color="error" />
        </ListItemIcon>
        <ListItemText primaryTypographyProps={{ fontSize: '0.8125rem' }}>
          Delete slice
        </ListItemText>
      </MenuItem>
    )}
  </Menu>
);
