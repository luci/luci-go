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
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  List,
  ListItemButton,
  ListItemText,
  Typography,
} from '@mui/material';
import { useQueryClient } from '@tanstack/react-query';
import { useEffect, useMemo, useRef, useState } from 'react';
import { Link as RouterLink } from 'react-router';

import {
  CollectionDialog,
  CollectionFormData,
  MAX_COLLECTION_TABS,
} from '@/crystal_ball/components';
import {
  getDashboardCollectionQueryKey,
  listDashboardCollectionsQueryKey,
  useCreateDashboardCollection,
  useListDashboardCollections,
  useUpdateDashboardCollection,
} from '@/crystal_ball/hooks/use_dashboard_collection_api';
import { CRYSTAL_BALL_ROUTES } from '@/crystal_ball/routes';
import { extractIdFromName, formatApiError } from '@/crystal_ball/utils';
import {
  CreateDashboardCollectionRequest,
  DashboardCollection,
  DashboardCollectionTab,
  UpdateDashboardCollectionRequest,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

/**
 * Most collections listed in the picker. The server caps pages at this size.
 */
const MAX_LISTED_COLLECTIONS = 1000;

/**
 * Props for {@link AddToCollectionDialog}.
 */
export interface AddToCollectionDialogProps {
  /** Resource name of the dashboard to add, `dashboardStates/{id}`. */
  readonly dashboardName: string;
  /** Called when the dialog is dismissed. */
  readonly onClose: () => void;
  /** Whether the dialog is open. */
  readonly open: boolean;
}

function collectionLabel(collection: DashboardCollection): string {
  return collection.displayName || extractIdFromName(collection.name);
}

function tabsOf(collection: DashboardCollection) {
  return collection.collectionContent?.tabs ?? [];
}

function collectionStatus(
  collection: DashboardCollection,
  dashboardName: string,
): { disabled: boolean; text: string } {
  const tabs = tabsOf(collection);
  if (tabs.some((t) => t.dashboardState === dashboardName)) {
    return { disabled: true, text: 'Already in this collection' };
  }
  if (tabs.length >= MAX_COLLECTION_TABS) {
    return { disabled: true, text: 'Collection is full' };
  }
  return {
    disabled: false,
    text: `${tabs.length} dashboard${tabs.length === 1 ? '' : 's'}`,
  };
}

/**
 * Dialog that adds a dashboard as a new tab to one of the caller's
 * collections, or to a new collection.
 */
export function AddToCollectionDialog({
  dashboardName,
  onClose,
  open,
}: AddToCollectionDialogProps) {
  const queryClient = useQueryClient();
  const [creating, setCreating] = useState(false);
  const [added, setAdded] = useState<DashboardCollection | null>(null);
  const [errorMsg, setErrorMsg] = useState('');
  // Spans the whole save, including cache updates, unlike the mutations'
  // isPending. The ref also blocks a second click before the re-render.
  const [isSubmitting, setIsSubmitting] = useState(false);
  const submittingRef = useRef(false);
  // Bumped each time the dialog opens, so a save that finishes after the
  // dialog was closed and reopened doesn't write into the new session.
  const sessionRef = useRef(0);

  useEffect(() => {
    if (!open) return;
    sessionRef.current += 1;
    setCreating(false);
    setAdded(null);
    setErrorMsg('');
  }, [open]);

  const {
    data,
    error: listError,
    isLoading,
  } = useListDashboardCollections(
    {
      filter: '',
      pageSize: MAX_LISTED_COLLECTIONS,
      pageToken: '',
      showDeleted: false,
    },
    { enabled: open },
  );
  const collections = data?.dashboardCollections ?? [];

  const { mutateAsync: updateCollection, isPending: isUpdating } =
    useUpdateDashboardCollection();
  const { mutateAsync: createCollection, isPending: isCreating } =
    useCreateDashboardCollection();

  const isBusy = isSubmitting || isUpdating || isCreating;

  // Stable references, so CollectionDialog doesn't reset its form on every
  // re-render.
  const { newTab, newCollection } = useMemo(() => {
    const tab = DashboardCollectionTab.fromPartial({
      dashboardState: dashboardName,
    });
    return {
      newCollection: DashboardCollection.fromPartial({
        collectionContent: { tabs: [tab] },
      }),
      newTab: tab,
    };
  }, [dashboardName]);

  /**
   * Puts the saved collection in the cache, so a CollectionPage opened from
   * "Open Collection" starts from it rather than from a stale cached copy.
   */
  const cacheSaved = (name: string, saved: DashboardCollection | undefined) => {
    // gapi query keys extend this prefix, hence setQueriesData.
    const queryKey = getDashboardCollectionQueryKey(name);
    if (saved) {
      queryClient.setQueriesData({ queryKey }, saved);
    } else {
      void queryClient.invalidateQueries({ queryKey, refetchType: 'all' });
    }
    void queryClient.invalidateQueries({
      queryKey: listDashboardCollectionsQueryKey(),
    });
  };

  /**
   * Runs a save with the dialog marked busy, ignoring it if one is already
   * running, and drops its result if the dialog was reopened meanwhile.
   */
  const runSave = async (
    save: () => Promise<DashboardCollection>,
    onSaved: (saved: DashboardCollection) => void,
  ) => {
    if (submittingRef.current) return;
    submittingRef.current = true;
    setIsSubmitting(true);
    setErrorMsg('');
    const session = sessionRef.current;
    try {
      const saved = await save();
      if (session === sessionRef.current) onSaved(saved);
    } catch (e) {
      if (session === sessionRef.current) setErrorMsg(formatApiError(e));
    } finally {
      submittingRef.current = false;
      setIsSubmitting(false);
    }
  };

  const addTo = (collection: DashboardCollection) =>
    runSave(async () => {
      const op = await updateCollection(
        UpdateDashboardCollectionRequest.fromPartial({
          dashboardCollection: {
            collectionContent: { tabs: [...tabsOf(collection), newTab] },
            etag: collection.etag,
            name: collection.name,
          },
          updateMask: ['collectionContent'],
        }),
      );
      cacheSaved(collection.name, op.response);
      return op.response ?? collection;
    }, setAdded);

  const create = (form: CollectionFormData) =>
    runSave(
      async () => {
        const op = await createCollection(
          CreateDashboardCollectionRequest.fromPartial({
            dashboardCollection: {
              collectionContent: { tabs: [...form.tabs] },
              description: form.description,
              displayName: form.displayName,
            },
          }),
        );
        if (!op.response?.name) {
          throw new Error('The collection was created but has no name');
        }
        cacheSaved(op.response.name, op.response);
        return op.response;
      },
      (saved) => {
        setCreating(false);
        setAdded(saved);
      },
    );

  if (creating) {
    return (
      <CollectionDialog
        errorMsg={errorMsg}
        initialData={newCollection}
        isPending={isBusy}
        onClose={() => {
          if (isBusy) return;
          setErrorMsg('');
          setCreating(false);
        }}
        onSubmit={create}
        open={open}
      />
    );
  }

  return (
    <Dialog
      fullWidth
      maxWidth="xs"
      onClose={isBusy ? undefined : onClose}
      open={open}
    >
      <DialogTitle>Add to Collection</DialogTitle>
      <DialogContent>
        {added ? (
          <Alert severity="success">Added to {collectionLabel(added)}.</Alert>
        ) : (
          <>
            {errorMsg && (
              <Alert severity="error" sx={{ mb: 2 }}>
                {errorMsg}
              </Alert>
            )}
            {isLoading && (
              <Box sx={{ display: 'flex', justifyContent: 'center', p: 2 }}>
                <CircularProgress />
              </Box>
            )}
            {listError && (
              <Alert severity="error">
                Failed to load your collections: {formatApiError(listError)}
              </Alert>
            )}
            {!isLoading && !listError && collections.length === 0 && (
              <Typography color="text.secondary" variant="body2">
                You don&apos;t have any collections yet.
              </Typography>
            )}
            {collections.length > 0 && (
              <List aria-label="Your collections" dense>
                {collections.map((collection) => {
                  const status = collectionStatus(collection, dashboardName);
                  return (
                    <ListItemButton
                      disabled={status.disabled || isBusy}
                      key={collection.name}
                      onClick={() => addTo(collection)}
                    >
                      <ListItemText
                        primary={collectionLabel(collection)}
                        secondary={status.text}
                      />
                    </ListItemButton>
                  );
                })}
              </List>
            )}
          </>
        )}
      </DialogContent>
      <DialogActions>
        {added ? (
          <>
            <Button
              component={RouterLink}
              onClick={onClose}
              to={CRYSTAL_BALL_ROUTES.COLLECTION_DETAIL(
                extractIdFromName(added.name),
                extractIdFromName(dashboardName),
              )}
            >
              Open Collection
            </Button>
            <Button onClick={onClose} variant="contained">
              Done
            </Button>
          </>
        ) : (
          <>
            <Button
              disabled={isBusy}
              onClick={() => {
                setErrorMsg('');
                setCreating(true);
              }}
              sx={{ mr: 'auto' }}
            >
              New Collection…
            </Button>
            <Button disabled={isBusy} onClick={onClose}>
              Cancel
            </Button>
          </>
        )}
      </DialogActions>
    </Dialog>
  );
}
