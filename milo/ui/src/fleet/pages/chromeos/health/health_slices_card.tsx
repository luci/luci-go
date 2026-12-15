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
  Alert,
  Box,
  CircularProgress,
  ClickAwayListener,
  Typography,
} from '@mui/material';
import {
  MouseEvent,
  ReactNode,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';

import { radii } from '@/fleet/theme/tokens';
import { HealthSlice } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { AddSliceCard } from './add_slice_card';
import { HealthFilterBar } from './health_filter_bar';
import {
  SavedHealthSliceDialog,
  SavedHealthSliceDialogCopy,
  SavedHealthSliceDraft,
  SavedHealthSliceLike,
} from './health_slice_dialog';
import { HealthSliceItem } from './health_slice_item';
import { HealthSliceMenu } from './health_slice_menu';
import { SlicesTrayDivider } from './slices_tray_divider';
import { useDefaultSlice, useHealthSlices } from './use_health_slices';
import { useSliceReorder } from './use_slice_reorder';
import { useSliceRibbonCrud } from './use_slice_ribbon_crud';

export interface RibbonCardRenderProps<T extends SavedHealthSliceLike> {
  readonly slice: T;
  readonly isDefault: boolean;
  readonly isMenuOpen: boolean;
  readonly isDragging: boolean;
  readonly isDragOver: boolean;
  readonly isAnyDragging: boolean;
  readonly onSelect: (slice: T) => void;
  readonly onOpenMenu: (event: MouseEvent<HTMLElement>, slice: T) => void;
  readonly onDragStart: (slice: T) => void;
  readonly onDragOver: (slice: T) => void;
  readonly onDragEnter: (slice: T) => void;
  readonly onDragLeave: (slice: T) => void;
  readonly onDrop: (slice: T) => void;
  readonly onDragEnd: () => void;
}

export interface HealthSlicesRibbonShellProps<T extends SavedHealthSliceLike> {
  readonly testId: string;
  readonly serverSlices: readonly T[];
  readonly hasLoaded: boolean;
  readonly isPending: boolean;
  readonly isError: boolean;
  readonly loadErrorMessage?: string;
  readonly defaultSliceId: string | null;
  readonly setDefaultSliceId: (id: string | null) => void;
  readonly onSelectSlice?: (slice: T) => void;
  readonly onPersistOrder: (
    orderedIds: readonly string[],
  ) => Promise<unknown> | void;
  readonly onSaveSlice: (
    draft: SavedHealthSliceDraft,
    isEditing: boolean,
    callbacks: { readonly onSuccess: () => void },
  ) => void;
  readonly onDeleteSlice: (
    sliceId: string,
    callbacks: {
      readonly onSuccess: () => void;
      readonly onError: (err: unknown) => void;
    },
  ) => void;
  readonly onResetMutations: () => void;
  readonly pendingDialogAction: 'save' | 'delete' | null;
  readonly dialogError: Error | null;
  readonly dialogCopy?: Partial<SavedHealthSliceDialogCopy>;
  readonly maxFilterLength?: number;
  readonly showNameCounter?: boolean;
  readonly renderDialogFilterBar: (args: {
    readonly open: boolean;
    readonly filter: string;
    readonly onFilterChange: (nextFilter: string) => void;
  }) => ReactNode;
  readonly renderCard: (props: RibbonCardRenderProps<T>) => ReactNode;
}

/**
 * Shared saved health slices ribbon shell used by ChromeOS Health and Android
 * Activity Monitor: manages overlay tray expansion, ResizeObserver height
 * preservation, scroll-to-collapse, drag/keyboard reordering, single shared
 * action menu, and CRUD dialog wiring while delegating platform-specific cards
 * and FilterBars.
 */
export const HealthSlicesRibbonShell = <T extends SavedHealthSliceLike>({
  testId,
  serverSlices,
  hasLoaded,
  isPending,
  isError,
  loadErrorMessage,
  defaultSliceId,
  setDefaultSliceId,
  onSelectSlice,
  onPersistOrder,
  onSaveSlice,
  onDeleteSlice,
  onResetMutations,
  pendingDialogAction,
  dialogError,
  dialogCopy,
  maxFilterLength,
  showNameCounter = false,
  renderDialogFilterBar,
  renderCard,
}: HealthSlicesRibbonShellProps<T>) => {
  const [ribbonError, setRibbonError] = useState<string | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editingSlice, setEditingSlice] = useState<T | null>(null);
  const [menuState, setMenuState] = useState<{
    anchorEl: HTMLElement | null;
    slice: T | null;
  }>({ anchorEl: null, slice: null });
  const [isExpanded, setIsExpanded] = useState(false);

  // Auto-purge stale pinned default slice if removed from server.
  useEffect(() => {
    if (!hasLoaded || !defaultSliceId) return;
    if (!serverSlices.some((s) => s.id === defaultSliceId)) {
      setDefaultSliceId(null);
    }
  }, [hasLoaded, defaultSliceId, serverSlices, setDefaultSliceId]);

  const trayRef = useRef<HTMLDivElement>(null);
  const [collapsedHeight, setCollapsedHeight] = useState<number | undefined>(
    undefined,
  );

  const handleReorderStart = useCallback(() => {
    setRibbonError(null);
  }, []);

  const handlePersistError = useCallback((err: unknown) => {
    setRibbonError(
      err instanceof Error
        ? `Failed to save slice order: ${err.message}`
        : 'Failed to save slice order.',
    );
  }, []);

  const handleExpandTray = useCallback(() => {
    setIsExpanded(true);
  }, []);

  const {
    orderedSlices,
    draggingSliceId,
    dragOverSliceId,
    setDragOverSliceId,
    isDraggingRef,
    handleMoveStep,
    handleDragStart,
    handleDragOver,
    handleDragEnter,
    handleDragLeave,
    handleDrop,
    handleDropAtEnd,
    handleDragEnd,
  } = useSliceReorder<T>({
    serverSlices,
    onPersistOrder,
    onReorderStart: handleReorderStart,
    onPersistError: handlePersistError,
    onExpandTray: handleExpandTray,
  });

  // Track collapsed height so opening the absolute overlay tray does not collapse in-flow layout.
  useEffect(() => {
    const el = trayRef.current;
    if (isExpanded || !el) return;
    const measure = () => {
      if (el.offsetHeight > 0) {
        setCollapsedHeight(el.offsetHeight);
      }
    };
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => observer.disconnect();
  }, [isExpanded, orderedSlices.length]);

  // Auto-collapse overlay tray when scrolling down the page.
  useEffect(() => {
    if (!isExpanded) return;
    const handleScroll = () => {
      if (isDraggingRef.current) return;
      setIsExpanded(false);
    };
    window.addEventListener('scroll', handleScroll, { passive: true });
    return () => {
      window.removeEventListener('scroll', handleScroll);
    };
  }, [isExpanded, isDraggingRef]);

  const openDialog = useCallback(
    (slice: T | null) => {
      onResetMutations();
      setRibbonError(null);
      setEditingSlice(slice);
      setDialogOpen(true);
    },
    [onResetMutations],
  );

  const handleOpenAdd = useCallback(() => openDialog(null), [openDialog]);

  const handleCloseDialog = useCallback(() => {
    setDialogOpen(false);
    setEditingSlice(null);
    onResetMutations();
  }, [onResetMutations]);

  const handleSave = useCallback(
    (draft: SavedHealthSliceDraft) => {
      onSaveSlice(draft, editingSlice !== null, {
        onSuccess: handleCloseDialog,
      });
    },
    [onSaveSlice, editingSlice, handleCloseDialog],
  );

  const handleDelete = useCallback(
    (sliceId: string, fromDialog: boolean) => {
      if (pendingDialogAction === 'delete') return;
      setRibbonError(null);
      onDeleteSlice(sliceId, {
        onSuccess: () => {
          if (defaultSliceId === sliceId) {
            setDefaultSliceId(null);
          }
          handleCloseDialog();
        },
        onError: (err) => {
          if (!fromDialog) {
            setRibbonError(
              err instanceof Error
                ? err.message
                : 'Failed to delete health slice.',
            );
          }
        },
      });
    },
    [
      pendingDialogAction,
      defaultSliceId,
      setDefaultSliceId,
      onDeleteSlice,
      handleCloseDialog,
    ],
  );

  const handleSelect = useCallback(
    (slice: T) => {
      if (isDraggingRef.current) return;
      onSelectSlice?.(slice);
      setIsExpanded(false);
    },
    [isDraggingRef, onSelectSlice],
  );

  const handleToggleDefault = useCallback(
    (slice: T) => {
      setDefaultSliceId(defaultSliceId === slice.id ? null : slice.id);
    },
    [defaultSliceId, setDefaultSliceId],
  );

  const handleOpenMenu = useCallback(
    (event: MouseEvent<HTMLElement>, slice: T) => {
      setMenuState({ anchorEl: event.currentTarget, slice });
    },
    [],
  );

  const handleCloseMenu = useCallback(() => {
    setMenuState({ anchorEl: null, slice: null });
  }, []);

  const handleClickAway = useCallback(() => {
    if (isDraggingRef.current) return;
    setIsExpanded(false);
  }, [isDraggingRef]);

  const menuIndex = menuState.slice
    ? orderedSlices.findIndex((s) => s.id === menuState.slice?.id)
    : -1;

  return (
    <Box data-testid={testId} sx={{ mb: 3, position: 'relative' }}>
      {ribbonError && (
        <Alert
          severity="error"
          onClose={() => setRibbonError(null)}
          sx={{ mb: 2 }}
        >
          {ribbonError}
        </Alert>
      )}

      {isPending ? (
        <Box sx={{ display: 'flex', alignItems: 'center', py: 2 }}>
          <CircularProgress size={20} sx={{ mr: 1.5 }} />
          <Typography variant="body2" color="text.secondary">
            Loading health slices...
          </Typography>
        </Box>
      ) : isError ? (
        <Alert severity="error" sx={{ mb: 2 }}>
          {loadErrorMessage ?? 'Failed to load health slices.'}
        </Alert>
      ) : (
        <Box
          sx={{
            position: 'relative',
            minHeight: isExpanded ? (collapsedHeight ?? 166) : undefined,
          }}
        >
          <ClickAwayListener
            onClickAway={isExpanded ? handleClickAway : () => {}}
          >
            <Box
              ref={trayRef}
              data-testid={isExpanded ? 'slices-overlay-tray' : undefined}
              sx={{
                position: isExpanded ? 'absolute' : 'relative',
                top: isExpanded ? '-13px' : '0px',
                left: isExpanded ? '-13px' : '0px',
                right: isExpanded ? '-13px' : '0px',
                zIndex: isExpanded ? 1200 : 1,
                bgcolor: isExpanded ? 'background.paper' : 'transparent',
                borderRadius: radii.md,
                p: isExpanded ? '12px' : '0px',
                border: isExpanded ? '1px solid' : 'none',
                borderColor: isExpanded ? 'divider' : 'transparent',
                boxShadow: isExpanded ? 12 : 0,
                transition: 'box-shadow 0.15s ease, border-color 0.15s ease',
              }}
            >
              <Box
                sx={{
                  display: 'grid',
                  gridTemplateColumns: {
                    xs: '1fr',
                    sm: 'repeat(2, 1fr)',
                    md: 'repeat(4, 1fr)',
                  },
                  gap: 1.5,
                  maxHeight: isExpanded ? '65vh' : 'none',
                  overflowY: isExpanded ? 'auto' : 'visible',
                  overflowX: 'visible',
                  p: 0,
                  scrollbarWidth: 'thin',
                  '& > :nth-child(n+5)': isExpanded
                    ? undefined
                    : { display: 'none !important' },
                  '@media (max-width: 899.95px)': isExpanded
                    ? {}
                    : {
                        '& > :nth-child(n+3)': { display: 'none !important' },
                      },
                  '@media (max-width: 599.95px)': isExpanded
                    ? {}
                    : {
                        '& > :nth-child(n+2)': { display: 'none !important' },
                      },
                }}
              >
                {orderedSlices.map((slice) =>
                  renderCard({
                    slice,
                    isDefault: defaultSliceId === slice.id,
                    isMenuOpen: menuState.slice?.id === slice.id,
                    isDragging: draggingSliceId === slice.id,
                    isDragOver: dragOverSliceId === slice.id,
                    isAnyDragging: Boolean(draggingSliceId),
                    onSelect: handleSelect,
                    onOpenMenu: handleOpenMenu,
                    onDragStart: handleDragStart,
                    onDragOver: handleDragOver,
                    onDragEnter: handleDragEnter,
                    onDragLeave: handleDragLeave,
                    onDrop: handleDrop,
                    onDragEnd: handleDragEnd,
                  }),
                )}

                {(isExpanded || orderedSlices.length <= 3) && (
                  <AddSliceCard
                    isDragOver={dragOverSliceId === '__ADD_SLICE__'}
                    onClick={handleOpenAdd}
                    onDragOver={(e) => {
                      if (!draggingSliceId) return;
                      e.preventDefault();
                      e.dataTransfer.dropEffect = 'move';
                      setDragOverSliceId('__ADD_SLICE__');
                    }}
                    onDragLeave={() => {
                      if (dragOverSliceId === '__ADD_SLICE__') {
                        setDragOverSliceId(null);
                      }
                    }}
                    onDrop={(e) => {
                      e.preventDefault();
                      handleDropAtEnd();
                    }}
                  />
                )}
              </Box>

              <SlicesTrayDivider
                slicesCount={orderedSlices.length}
                isExpanded={isExpanded}
                onAddSlice={handleOpenAdd}
                onExpand={handleExpandTray}
              />
            </Box>
          </ClickAwayListener>
        </Box>
      )}

      {menuState.slice && (
        <HealthSliceMenu
          anchorEl={menuState.anchorEl}
          slice={menuState.slice}
          isDefault={defaultSliceId === menuState.slice.id}
          onClose={handleCloseMenu}
          onEdit={openDialog}
          onToggleDefault={handleToggleDefault}
          onMoveLeft={(s) => handleMoveStep(s.id, 'left')}
          onMoveRight={(s) => handleMoveStep(s.id, 'right')}
          disableMoveLeft={menuIndex <= 0}
          disableMoveRight={
            menuIndex < 0 || menuIndex >= orderedSlices.length - 1
          }
          onDelete={(s) => handleDelete(s.id, false)}
        />
      )}

      {dialogOpen && (
        <SavedHealthSliceDialog
          key={editingSlice?.id ?? 'new'}
          open={dialogOpen}
          editingSlice={editingSlice}
          existingSlices={orderedSlices}
          onClose={handleCloseDialog}
          onSave={handleSave}
          onDelete={(id) => handleDelete(id, true)}
          pendingAction={pendingDialogAction}
          error={dialogError}
          copy={dialogCopy}
          maxFilterLength={maxFilterLength}
          showNameCounter={showNameCounter}
          renderFilterBar={renderDialogFilterBar}
        />
      )}
    </Box>
  );
};

export interface HealthSlicesCardProps {
  /** The active AIP-160 filter expression from the global Filter Bar. */
  readonly globalFilter?: string;
  /** Callback fired when a slice is clicked to filter the entire dashboard. */
  readonly onSelectSlice?: (slice: HealthSlice) => void;
}

const toChromeOSSlicePayload = (
  draft: SavedHealthSliceDraft,
  isEditing: boolean,
): HealthSlice =>
  HealthSlice.fromPartial({
    id: isEditing ? draft.id : undefined,
    name: draft.name,
    filter: draft.filter,
  });

export const HealthSlicesCard = ({
  globalFilter = '',
  onSelectSlice,
}: HealthSlicesCardProps) => {
  const {
    slicesQuery,
    createSliceMutation,
    updateSliceMutation,
    deleteSliceMutation,
    reorderSlicesMutation,
  } = useHealthSlices();
  const serverSlices = useMemo(
    () => slicesQuery.data?.healthSlices ?? [],
    [slicesQuery.data],
  );
  const { defaultSliceId, setDefaultSliceId } = useDefaultSlice();

  const crud = useSliceRibbonCrud({
    createSliceMutation,
    updateSliceMutation,
    deleteSliceMutation,
    reorderSlicesMutation,
    toSavePayload: toChromeOSSlicePayload,
  });

  return (
    <HealthSlicesRibbonShell
      testId="health-slices-card"
      serverSlices={serverSlices}
      hasLoaded={Boolean(slicesQuery.data?.healthSlices)}
      isPending={slicesQuery.isPending}
      isError={slicesQuery.isError}
      loadErrorMessage={
        slicesQuery.error
          ? `Failed to load health slices: ${slicesQuery.error.message}`
          : undefined
      }
      defaultSliceId={defaultSliceId}
      setDefaultSliceId={setDefaultSliceId}
      onSelectSlice={onSelectSlice}
      {...crud}
      renderDialogFilterBar={({ open, filter, onFilterChange }) => (
        <HealthFilterBar
          aip160={open ? filter : undefined}
          onFilterChange={onFilterChange}
          searchPlaceholder="Filter slice by model, pool, board..."
          disableShortcut
        />
      )}
      renderCard={(cardProps) => (
        <HealthSliceItem
          key={cardProps.slice.id}
          testId={`health-slice-item-${cardProps.slice.id}`}
          globalFilter={globalFilter}
          isSelected={globalFilter.trim() === cardProps.slice.filter.trim()}
          {...cardProps}
        />
      )}
    />
  );
};

export const HealthSlicesRibbon = HealthSlicesCard;
