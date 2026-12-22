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
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogContentText,
  DialogTitle,
  MenuItem,
  Typography,
} from '@mui/material';
import { useQueryClient } from '@tanstack/react-query';
import {
  MaterialReactTable,
  MRT_Cell,
  useMaterialReactTable,
  type MRT_ColumnDef,
  type MRT_Row,
} from 'material-react-table';
import { useMemo, useRef, useState } from 'react';

import { useToast } from '@/crystal_ball/hooks';
import {
  getDashboardCollectionQueryKey,
  listDashboardCollectionsQueryKey,
  useDeleteDashboardCollection,
  useListDashboardCollectionsInfinite,
  useUndeleteDashboardCollection,
} from '@/crystal_ball/hooks/use_dashboard_collection_api';
import {
  extractIdFromName,
  formatApiError,
  formatRelativeTime,
  getApiErrorCode,
  isNotFoundError,
} from '@/crystal_ball/utils';
import {
  DashboardCollection,
  DeleteDashboardCollectionRequest,
  UndeleteDashboardCollectionRequest,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';
import { Timestamp } from '@/proto/google/protobuf/timestamp.pb';

const PAGE_SIZE = 20;

/**
 * Props for {@link CollectionListTable}.
 */
export interface CollectionListTableProps {
  /** Called when an active collection's row is clicked. */
  readonly onCollectionClick?: (collection: DashboardCollection) => void;
  /** Whether to list active or soft-deleted collections. */
  readonly tab: 'active' | 'deleted';
}

function collectionLabel(collection: DashboardCollection): string {
  return collection.displayName || extractIdFromName(collection.name);
}

/**
 * Builds a ListDashboardCollections filter for display names containing
 * `text`. The server matches `:` case-insensitively with `*` as a wildcard.
 */
function displayNameContainsFilter(text: string): string {
  const quoted = `*${text}*`.replace(/[\\"]/g, '\\$&');
  return `display_name : "${quoted}"`;
}

/**
 * Whether a delete or restore failed because the listed collection is out of
 * date: its etag no longer matches, or it is already gone.
 */
function isStaleCollectionError(e: unknown): boolean {
  return getApiErrorCode(e) === 409 || isNotFoundError(e);
}

/**
 * Confirms deleting a collection.
 */
function DeleteCollectionDialog({
  collection,
  isDeleting,
  onClose,
  onConfirm,
}: {
  collection: DashboardCollection | null;
  isDeleting: boolean;
  onClose: () => void;
  onConfirm: () => void;
}) {
  return (
    <Dialog onClose={isDeleting ? undefined : onClose} open={!!collection}>
      <DialogTitle>Delete Collection</DialogTitle>
      <DialogContent>
        <DialogContentText>
          Are you sure you want to delete{' '}
          <strong>{collection ? collectionLabel(collection) : ''}</strong>? Its
          dashboards aren&apos;t deleted. Deleted collections are kept for 30
          days.
        </DialogContentText>
      </DialogContent>
      <DialogActions>
        <Button color="inherit" disabled={isDeleting} onClick={onClose}>
          Cancel
        </Button>
        <Button color="error" disabled={isDeleting} onClick={onConfirm}>
          {isDeleting ? 'Deleting...' : 'Delete'}
        </Button>
      </DialogActions>
    </Dialog>
  );
}

/**
 * Table of the caller's dashboard collections, with search, "Load More"
 * paging, and delete or restore actions.
 */
export function CollectionListTable({
  onCollectionClick,
  tab,
}: CollectionListTableProps) {
  const [search, setSearch] = useState('');
  const [toDelete, setToDelete] = useState<DashboardCollection | null>(null);
  const queryClient = useQueryClient();
  // Toasts are shown by the layout, so they outlive this table when the
  // landing page switches tabs.
  const { showErrorToast, showSuccessToast } = useToast();
  // `isPending` only updates on the next render, so these block a second
  // click in the same frame.
  const deletingRef = useRef(false);
  const restoringRef = useRef(false);

  const query = useListDashboardCollectionsInfinite({
    filter: search ? displayNameContainsFilter(search) : '',
    pageSize: PAGE_SIZE,
    showDeleted: tab === 'deleted',
  });
  const collections = useMemo(
    () => query.data?.pages.flatMap((p) => p.dashboardCollections ?? []) ?? [],
    [query.data],
  );

  const { mutateAsync: deleteCollection, isPending: isDeleting } =
    useDeleteDashboardCollection();
  const { mutateAsync: undeleteCollection, isPending: isRestoring } =
    useUndeleteDashboardCollection();

  const refresh = (name: string) => {
    void queryClient.invalidateQueries({
      queryKey: listDashboardCollectionsQueryKey(),
    });
    void queryClient.invalidateQueries({
      queryKey: getDashboardCollectionQueryKey(name),
      refetchType: 'all',
    });
  };

  const handleDelete = async () => {
    if (!toDelete || deletingRef.current) return;
    const target = toDelete;
    deletingRef.current = true;
    try {
      await deleteCollection(
        DeleteDashboardCollectionRequest.fromPartial({
          etag: target.etag,
          name: target.name,
        }),
      );
      showSuccessToast('Collection deleted');
      refresh(target.name);
    } catch (e) {
      showErrorToast(e, 'Failed to delete collection');
      // Reload so a retry uses the current etag, or the row goes away.
      if (isStaleCollectionError(e)) refresh(target.name);
    } finally {
      deletingRef.current = false;
    }
    setToDelete((current) => (current?.name === target.name ? null : current));
  };

  const handleRestore = async (collection: DashboardCollection) => {
    if (restoringRef.current) return;
    restoringRef.current = true;
    try {
      await undeleteCollection(
        UndeleteDashboardCollectionRequest.fromPartial({
          etag: collection.etag,
          name: collection.name,
        }),
      );
      showSuccessToast('Collection restored');
      refresh(collection.name);
    } catch (e) {
      showErrorToast(e, 'Failed to restore collection');
      // Reload so a retry uses the current etag, or the row goes away.
      if (isStaleCollectionError(e)) refresh(collection.name);
    } finally {
      restoringRef.current = false;
    }
  };

  const columns = useMemo<MRT_ColumnDef<DashboardCollection>[]>(
    () => [
      {
        accessorKey: 'name',
        header: 'Collection',
        muiTableBodyCellProps: { sx: { width: '100%' } },
        muiTableHeadCellProps: { sx: { width: '100%' } },
        Cell: (args: { row: MRT_Row<DashboardCollection> }) => (
          <Box>
            <Typography fontWeight="bold" variant="subtitle1">
              {collectionLabel(args.row.original)}
            </Typography>
            <Typography color="text.secondary" variant="body2">
              {args.row.original.description}
            </Typography>
          </Box>
        ),
      },
      {
        id: 'dashboards',
        // The API returns raw proto JSON, which omits an empty `tabs` list.
        accessorFn: (collection: DashboardCollection) =>
          (collection.collectionContent?.tabs ?? []).length,
        header: 'Dashboards',
        muiTableBodyCellProps: { sx: { whiteSpace: 'nowrap' } },
        muiTableHeadCellProps: { sx: { whiteSpace: 'nowrap' } },
      },
      {
        id: 'visibility',
        accessorFn: (collection: DashboardCollection) =>
          collection.publiclyViewable,
        header: 'Visibility',
        Cell: (args: { row: MRT_Row<DashboardCollection> }) => (
          <Chip
            label={args.row.original.publiclyViewable ? 'Public' : 'Private'}
            size="small"
            variant="outlined"
          />
        ),
      },
      {
        id: 'timestamp',
        accessorFn: (collection: DashboardCollection) =>
          tab === 'deleted' ? collection.deleteTime : collection.updateTime,
        header: tab === 'deleted' ? 'Deleted' : 'Last Modified',
        muiTableBodyCellProps: { sx: { whiteSpace: 'nowrap' } },
        muiTableHeadCellProps: { sx: { whiteSpace: 'nowrap' } },
        Cell: (args: { cell: MRT_Cell<DashboardCollection> }) => (
          <Typography color="text.secondary" variant="body2">
            {formatRelativeTime(args.cell.getValue<string | Timestamp>())}
          </Typography>
        ),
      },
    ],
    [tab],
  );

  const table = useMaterialReactTable({
    columns,
    data: collections,
    displayColumnDefOptions: { 'mrt-row-actions': { header: 'Actions' } },
    enableBottomToolbar: query.hasNextPage,
    enableColumnActions: false,
    enableColumnFilters: false,
    enableGlobalFilter: true,
    enableHiding: false,
    enablePagination: false,
    enableRowActions: true,
    enableSorting: false,
    initialState: { showGlobalFilter: true },
    manualFiltering: true,
    muiSearchTextFieldProps: {
      placeholder: 'Search collections...',
      size: 'small',
      variant: 'outlined',
    },
    muiTableBodyRowProps: (args: { row: MRT_Row<DashboardCollection> }) => {
      const isClickable = tab !== 'deleted' && !!onCollectionClick;
      return {
        onClick: isClickable
          ? () => onCollectionClick(args.row.original)
          : undefined,
        sx: { cursor: isClickable ? 'pointer' : 'default' },
      };
    },
    muiTablePaperProps: {
      elevation: 0,
      sx: { border: (theme) => `1px solid ${theme.palette.divider}` },
    },
    onGlobalFilterChange: (value: string | undefined) => setSearch(value ?? ''),
    positionActionsColumn: 'last',
    positionGlobalFilter: 'left',
    renderBottomToolbarCustomActions: () =>
      query.hasNextPage ? (
        <Box
          sx={{
            display: 'flex',
            justifyContent: 'center',
            p: 1,
            width: '100%',
          }}
        >
          <Button
            disabled={query.isFetching}
            onClick={() => void query.fetchNextPage()}
            variant="text"
          >
            {query.isFetching ? 'Loading...' : 'Load More'}
          </Button>
        </Box>
      ) : null,
    renderEmptyRowsFallback: () => (
      <Box
        sx={{
          color: query.isError ? 'error.main' : 'text.secondary',
          p: 2,
          textAlign: 'center',
        }}
      >
        <Typography>
          {query.isError
            ? formatApiError(query.error)
            : 'No collections to display'}
        </Typography>
      </Box>
    ),
    renderRowActionMenuItems: (args) => [
      tab === 'deleted' ? (
        <MenuItem
          disabled={isRestoring}
          key="restore"
          onClick={(e) => {
            e.stopPropagation();
            void handleRestore(args.row.original);
            args.closeMenu();
          }}
        >
          Restore Collection
        </MenuItem>
      ) : (
        <MenuItem
          disabled={isDeleting}
          key="delete"
          onClick={(e) => {
            e.stopPropagation();
            setToDelete(args.row.original);
            args.closeMenu();
          }}
          sx={{ color: 'error.main' }}
        >
          Delete Collection
        </MenuItem>
      ),
    ],
    state: {
      columnOrder: [
        'name',
        'dashboards',
        'visibility',
        'timestamp',
        'mrt-row-actions',
      ],
      globalFilter: search,
      isLoading: query.isLoading && collections.length === 0,
      showAlertBanner: false,
      showProgressBars: query.isFetching,
    },
  });

  return (
    <>
      {tab === 'deleted' && (
        <Alert severity="warning" sx={{ mb: 2 }}>
          Deleted collections will be permanently purged after 30 days.
        </Alert>
      )}
      {/* With rows on screen the table has no empty state to show this in. */}
      {query.isError && collections.length > 0 && (
        <Alert severity="error" sx={{ mb: 2 }}>
          {formatApiError(query.error, 'Failed to load collections')}
        </Alert>
      )}
      <MaterialReactTable table={table} />
      <DeleteCollectionDialog
        collection={toDelete}
        isDeleting={isDeleting}
        onClose={() => {
          if (!isDeleting && !deletingRef.current) setToDelete(null);
        }}
        onConfirm={() => void handleDelete()}
      />
    </>
  );
}
