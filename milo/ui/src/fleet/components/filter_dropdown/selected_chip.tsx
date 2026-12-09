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

import ArrowDropDownIcon from '@mui/icons-material/ArrowDropDown';
import { ChipProps, ClickAwayListener, Tooltip } from '@mui/material';
import { useState, forwardRef } from 'react';

import { keyboardListNavigationHandler } from '@/fleet/utils';

import { UnrecognizedFilterCategory } from '../filters/unrecognized_filter';
import { FilterCategory } from '../filters/use_filters';
import { OptionsDropdown } from '../options_dropdown/options_dropdown';

import { FilterChip } from './filter_chip';

export interface SelectedChipProps {
  enableSearchInput?: boolean;
  onApply: () => void;
  filterCategory: FilterCategory;
}

export const SelectedChip = forwardRef<
  HTMLDivElement,
  ChipProps & SelectedChipProps
>(function SelectedChip(
  {
    onApply,
    onDelete,
    enableSearchInput = true,
    onKeyDown,
    filterCategory,
    ...chipProps
  },
  ref,
) {
  const [anchorEl, setAnchorEl] = useState<HTMLElement | null>(null);

  if (filterCategory instanceof UnrecognizedFilterCategory) {
    return (
      <Tooltip title={filterCategory.warningMessage} arrow placement="top">
        <FilterChip
          ref={ref}
          maxWidth={300}
          warning
          label={filterCategory.getChipLabel()}
          onClick={(event) => {
            event.stopPropagation();
          }}
          onMouseDown={(e) => {
            if (e.button === 1 && onDelete) {
              onDelete(e);
              e.stopPropagation();
            }
          }}
          sx={{
            margin: '2px',
            ':hover': {
              cursor: 'default',
            },
          }}
          onDelete={onDelete}
          onKeyDown={(e) => {
            e.stopPropagation();
            onKeyDown?.(e);
          }}
          {...chipProps}
        />
      </Tooltip>
    );
  }

  return (
    <>
      <FilterChip
        ref={ref}
        maxWidth={300}
        onClick={(event) => {
          event.stopPropagation();
          if (anchorEl) {
            setAnchorEl(null);
            return;
          }
          setAnchorEl(event.currentTarget);
        }}
        onMouseDown={(e) => {
          if (e.button === 1) {
            if (onDelete) {
              onDelete(e);
              e.stopPropagation();
            }
          }
        }}
        label={
          <p style={{ display: 'flex', alignItems: 'center' }}>
            <span
              style={{
                overflow: 'hidden',
                textOverflow: 'ellipsis',
              }}
            >
              {filterCategory.label}
            </span>
            <ArrowDropDownIcon />
          </p>
        }
        sx={{
          margin: '2px',
          ':hover': {
            cursor: 'pointer', // without it probably the textfield overrides the cursor
          },
        }}
        onDelete={onDelete}
        onKeyDown={(e) => {
          e.stopPropagation();
          keyboardListNavigationHandler(e, () => {
            setAnchorEl(e.currentTarget);
            e.preventDefault();
            e.stopPropagation();
          });
          onKeyDown?.(e);
        }}
        {...chipProps}
      />
      <ClickAwayListener
        onClickAway={() => {
          setAnchorEl(null);
        }}
      >
        <OptionsDropdown
          footerButtons={[]}
          anchorEl={anchorEl}
          open={!!anchorEl}
          anchorOrigin={{
            vertical: 'bottom',
            horizontal: 'left',
          }}
          hideBackdrop
          disableEnforceFocus
          disableRestoreFocus
          sx={{
            marginTop: '7px', // aligns similarly to the main filter bar dropdown. Would be nice to make it more robust in the future
            pointerEvents: 'none', // prevents the portal from capturing clicks and allows to click on the search bar
          }}
          slotProps={{
            list: {
              sx: {
                pointerEvents: 'auto', // restores the click
              },
            },
          }}
          enableSearchInput={enableSearchInput}
          renderChild={(searchQuery, onNavigateUp) =>
            filterCategory.render(
              searchQuery,
              onNavigateUp,
              () => {
                onApply();
                setAnchorEl(null);
              },
              () => {
                setAnchorEl(null);
              },
            )
          }
          onApply={() => {
            anchorEl?.focus();
            setAnchorEl(null);
            onApply();
          }}
          onClose={(_, reason) => {
            if (reason === 'escapeKeyDown') {
              anchorEl?.focus();
            }
            setAnchorEl(null);
          }}
        />
      </ClickAwayListener>
    </>
  );
});
