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

import { Delete } from '@mui/icons-material';
import {
  Alert,
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  TextField,
  Typography,
} from '@mui/material';
import {
  ReactNode,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';

import { fleetColors, toneColors } from '@/fleet/theme/tokens';

export interface SavedHealthSliceLike {
  readonly id: string;
  readonly name: string;
  readonly filter: string;
}

export interface SavedHealthSliceDraft {
  readonly id?: string;
  readonly name: string;
  readonly filter: string;
}

export interface SavedHealthSliceDialogCopy {
  readonly createTitle: string;
  readonly editTitle: string;
  readonly titleLabel: string;
  readonly titlePlaceholder: string;
  readonly duplicateError: string;
  readonly filtersLabel: string;
  readonly note: string;
  readonly saveLabel: string;
  readonly deleteLabel: string;
}

export interface SavedHealthSliceDialogProps<T extends SavedHealthSliceLike> {
  readonly open: boolean;
  readonly editingSlice: T | null;
  readonly existingSlices: readonly T[];
  readonly onClose: () => void;
  readonly onSave: (draft: SavedHealthSliceDraft) => void;
  readonly onDelete?: (sliceId: string) => void;
  readonly pendingAction?: 'save' | 'delete' | null;
  readonly error?: Error | null;
  readonly maxNameLength?: number;
  readonly showNameCounter?: boolean;
  readonly maxFilterLength?: number;
  readonly copy?: Partial<SavedHealthSliceDialogCopy>;
  readonly renderFilterBar: (args: {
    readonly open: boolean;
    readonly filter: string;
    readonly onFilterChange: (nextFilter: string) => void;
  }) => ReactNode;
}

const DEFAULT_DIALOG_COPY: SavedHealthSliceDialogCopy = {
  createTitle: 'Add New Health Slice',
  editTitle: 'Edit Health Slice',
  titleLabel: 'Slice Title',
  titlePlaceholder: 'e.g. Labstations',
  duplicateError: 'A slice with this name already exists.',
  filtersLabel: 'Slice Filters:',
  note: 'Note: Slice filters combine with any active global Filter Bar criteria at the top of the page.',
  saveLabel: 'Save Slice',
  deleteLabel: 'Delete Slice',
};

/**
 * Shared create/edit/delete dialog for saved health slices across ChromeOS
 * Health and Android Activity Monitor. Guards against Escape/backdrop dismissal
 * and double-click deletes while a mutation is in flight, while resetting the
 * delete guard so retries succeed after transient server errors.
 */
export const SavedHealthSliceDialog = <T extends SavedHealthSliceLike>({
  open,
  editingSlice,
  existingSlices,
  onClose,
  onSave,
  onDelete,
  pendingAction = null,
  error,
  maxNameLength = 100,
  showNameCounter = false,
  maxFilterLength,
  copy,
  renderFilterBar,
}: SavedHealthSliceDialogProps<T>) => {
  const resolvedCopy = useMemo<SavedHealthSliceDialogCopy>(
    () => ({ ...DEFAULT_DIALOG_COPY, ...copy }),
    [copy],
  );
  const [title, setTitle] = useState(editingSlice?.name ?? '');
  const [filter, setFilter] = useState(editingSlice?.filter ?? '');
  const deleteClickedRef = useRef(false);
  const isBusy = pendingAction !== null;

  useEffect(() => {
    if (open) {
      setTitle(editingSlice?.name ?? '');
      setFilter(editingSlice?.filter ?? '');
      deleteClickedRef.current = false;
    }
  }, [open, editingSlice]);

  // Re-enable delete retry if a delete attempt fails and mutation settles.
  useEffect(() => {
    if (!isBusy) {
      deleteClickedRef.current = false;
    }
  }, [isBusy]);

  const trimmedTitle = title.trim();
  const trimmedFilter = filter.trim();
  const filterTooLong =
    maxFilterLength !== undefined && trimmedFilter.length > maxFilterLength;

  const isDuplicateTitle = useMemo(() => {
    const target = trimmedTitle.toLowerCase();
    return existingSlices.some(
      (s) =>
        s.id !== editingSlice?.id && s.name.trim().toLowerCase() === target,
    );
  }, [trimmedTitle, existingSlices, editingSlice]);

  const canSave =
    trimmedTitle !== '' && !isDuplicateTitle && !filterTooLong && !isBusy;

  const handleDialogClose = useCallback(() => {
    if (isBusy) return;
    onClose();
  }, [isBusy, onClose]);

  const handleSave = useCallback(() => {
    if (!canSave) return;
    onSave({
      id: editingSlice?.id || undefined,
      name: trimmedTitle,
      filter: trimmedFilter,
    });
  }, [canSave, editingSlice, trimmedTitle, trimmedFilter, onSave]);

  const handleDelete = useCallback(() => {
    if (isBusy || deleteClickedRef.current) return;
    if (editingSlice?.id && onDelete) {
      deleteClickedRef.current = true;
      onDelete(editingSlice.id);
    }
  }, [isBusy, editingSlice, onDelete]);

  return (
    <Dialog
      open={open}
      onClose={handleDialogClose}
      disableEscapeKeyDown={isBusy}
      maxWidth="md"
      fullWidth
      TransitionProps={{ timeout: 0 }}
    >
      <DialogTitle sx={{ fontWeight: 'bold', pb: 1 }}>
        {editingSlice ? resolvedCopy.editTitle : resolvedCopy.createTitle}
      </DialogTitle>
      <DialogContent
        sx={{
          display: 'flex',
          flexDirection: 'column',
          gap: 2.5,
          pt: '16px !important',
          minHeight: 220,
        }}
      >
        <TextField
          label={resolvedCopy.titleLabel}
          required
          fullWidth
          size="small"
          disabled={isBusy}
          placeholder={resolvedCopy.titlePlaceholder}
          value={title}
          onChange={(e) => setTitle(e.target.value)}
          error={isDuplicateTitle}
          helperText={
            isDuplicateTitle
              ? resolvedCopy.duplicateError
              : showNameCounter
                ? `${trimmedTitle.length}/${maxNameLength}`
                : undefined
          }
          inputProps={{
            'aria-label': resolvedCopy.titleLabel,
            maxLength: maxNameLength,
          }}
        />

        <Box>
          <Box
            sx={{
              display: 'flex',
              alignItems: 'center',
              justifyContent: 'space-between',
              mb: 1,
            }}
          >
            <Typography variant="subtitle2" sx={{ fontWeight: 'bold' }}>
              {resolvedCopy.filtersLabel}
            </Typography>
            {maxFilterLength !== undefined && (
              <Typography
                variant="caption"
                sx={{
                  color: filterTooLong
                    ? toneColors.error.main
                    : fleetColors.textTertiary,
                  fontVariantNumeric: 'tabular-nums',
                }}
              >
                {trimmedFilter.length}/{maxFilterLength} characters
              </Typography>
            )}
          </Box>
          {renderFilterBar({ open, filter, onFilterChange: setFilter })}
          {filterTooLong && maxFilterLength !== undefined && (
            <Typography
              variant="caption"
              role="alert"
              sx={{ color: toneColors.error.main, mt: 0.75, display: 'block' }}
            >
              Filter exceeds the {maxFilterLength}-character maximum.
            </Typography>
          )}
        </Box>

        <Typography variant="caption" color="text.secondary">
          {resolvedCopy.note}
        </Typography>

        {error && <Alert severity="error">{error.message}</Alert>}
      </DialogContent>
      <DialogActions sx={{ px: 3, pb: 2.5 }}>
        {editingSlice?.id && onDelete && (
          <Button
            color="error"
            startIcon={<Delete />}
            onClick={handleDelete}
            disabled={isBusy}
            sx={{ mr: 'auto', textTransform: 'none' }}
          >
            {pendingAction === 'delete'
              ? 'Deleting...'
              : resolvedCopy.deleteLabel}
          </Button>
        )}
        <Button
          onClick={handleDialogClose}
          disabled={isBusy}
          sx={{ textTransform: 'none' }}
        >
          Cancel
        </Button>
        <Button
          variant="contained"
          onClick={handleSave}
          disabled={!canSave}
          sx={{ textTransform: 'none', fontWeight: 'bold' }}
        >
          {pendingAction === 'save' ? 'Saving...' : resolvedCopy.saveLabel}
        </Button>
      </DialogActions>
    </Dialog>
  );
};
