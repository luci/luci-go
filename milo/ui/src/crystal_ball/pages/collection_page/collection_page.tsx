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

import { Edit as EditIcon } from '@mui/icons-material';
import {
  Alert,
  Box,
  Button,
  CircularProgress,
  Link,
  Tab,
  TabProps,
  Tabs,
  Tooltip,
  Typography,
} from '@mui/material';
import { useQueryClient } from '@tanstack/react-query';
import { ReactNode, useCallback, useEffect, useMemo, useState } from 'react';
import { Link as RouterLink, matchPath, useParams } from 'react-router';

import {
  CollectionDialog,
  CollectionFormData,
  RequireLogin,
  useTopBarConfig,
} from '@/crystal_ball/components';
import { COMMON_MESSAGES } from '@/crystal_ball/constants';
import { useToast } from '@/crystal_ball/hooks';
import {
  getDashboardCollectionQueryKey,
  listDashboardCollectionsQueryKey,
  useGetDashboardCollection,
  useUpdateDashboardCollection,
} from '@/crystal_ball/hooks/use_dashboard_collection_api';
import { useGetDashboardState } from '@/crystal_ball/hooks/use_dashboard_state_api';
import {
  DashboardView,
  DashboardViewEmbedding,
} from '@/crystal_ball/pages/dashboard_page/dashboard_view';
import { CRYSTAL_BALL_ROUTES } from '@/crystal_ball/routes';
import {
  extractIdFromName,
  formatApiError,
  isNotFoundError,
  isNotFoundOrForbiddenError,
  retryUnlessNotFoundOrForbidden,
} from '@/crystal_ball/utils';
import {
  searchParamUpdater,
  useSyncedSearchParams,
} from '@/generic_libs/hooks/synced_search_params';
import {
  DashboardCollectionTab,
  UpdateDashboardCollectionRequest,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

/**
 * Search param holding the ID of the selected tab's dashboard.
 */
export const COLLECTION_TAB_PARAM = 'tab';

/**
 * Format of a collection ID, matching the server's validation. Anything else
 * can't name a collection, so it isn't sent to the API.
 */
const COLLECTION_ID_PATTERN = /^[a-z][a-z0-9-]{2,61}[a-z0-9]$/;

/**
 * A collection tab. Its label falls back to the dashboard's own title, then
 * its ID. The label is crossed out when the dashboard was deleted or the
 * caller can't see it, and flagged when it failed to load for another reason.
 * The reason is a tooltip on the tab itself, so it is the tab's accessible
 * description and the tab keeps its own name.
 *
 * `Tabs` passes selection props to its direct children, so the rest of the
 * props are forwarded to the `Tab`.
 */
function CollectionTab({
  tab,
  ...tabProps
}: TabProps & { tab: DashboardCollectionTab }) {
  const { data: dashboardState, error } = useGetDashboardState(
    { name: tab.dashboardState },
    { enabled: !!tab.dashboardState, retry: retryUnlessNotFoundOrForbidden },
  );
  const label =
    tab.displayName ||
    dashboardState?.displayName ||
    extractIdFromName(tab.dashboardState);
  // Soft-deleted dashboards are still returned, with `deleteTime` set.
  const unavailable =
    !!dashboardState?.deleteTime || isNotFoundOrForbiddenError(error);
  if (unavailable) {
    return (
      <Tooltip describeChild title={COMMON_MESSAGES.COLLECTION_TAB_UNAVAILABLE}>
        <Tab
          {...tabProps}
          label={
            <Box
              component="span"
              sx={{ color: 'text.disabled', textDecoration: 'line-through' }}
            >
              {label}
            </Box>
          }
          sx={{ textTransform: 'none' }}
        />
      </Tooltip>
    );
  }
  if (error) {
    return (
      <Tooltip describeChild title={COMMON_MESSAGES.COLLECTION_TAB_LOAD_FAILED}>
        <Tab
          {...tabProps}
          label={
            <Box component="span" sx={{ color: 'warning.main' }}>
              {label}
            </Box>
          }
          sx={{ textTransform: 'none' }}
        />
      </Tooltip>
    );
  }
  return <Tab {...tabProps} label={label} sx={{ textTransform: 'none' }} />;
}

/**
 * Tabs for the dashboards in a collection, one per tab entry.
 */
function CollectionTabStrip({
  activeId,
  onEdit,
  onSelect,
  tabs,
}: {
  activeId: string;
  onEdit: () => void;
  onSelect: (dashboardId: string) => void;
  tabs: readonly DashboardCollectionTab[];
}) {
  return (
    <Box
      sx={{
        alignItems: 'center',
        borderBottom: 1,
        borderColor: 'divider',
        display: 'flex',
        gap: 1,
        px: 2,
      }}
    >
      <Tabs
        aria-label="Collection dashboards"
        onChange={(_, dashboardId: string) => onSelect(dashboardId)}
        scrollButtons="auto"
        sx={{ flex: 1, minWidth: 0 }}
        value={activeId}
        variant="scrollable"
      >
        {tabs.map((tab) => {
          const dashboardId = extractIdFromName(tab.dashboardState);
          return (
            <CollectionTab key={dashboardId} tab={tab} value={dashboardId} />
          );
        })}
      </Tabs>
      <EditCollectionButton onClick={onEdit} />
    </Box>
  );
}

function EditCollectionButton({ onClick }: { onClick: () => void }) {
  return (
    <Button
      onClick={onClick}
      size="small"
      startIcon={<EditIcon />}
      sx={{ flexShrink: 0, textTransform: 'none' }}
    >
      {COMMON_MESSAGES.EDIT_COLLECTION}
    </Button>
  );
}

/**
 * Collection-level loading, error, and empty states. Owns the TopBar because
 * no DashboardView is mounted.
 */
function CollectionStatus({
  children,
  title,
}: {
  children: ReactNode;
  title: ReactNode;
}) {
  useTopBarConfig(title);
  return <Box sx={{ p: 3 }}>{children}</Box>;
}

/**
 * Renders a dashboard collection as tabs, one per dashboard. The selected tab
 * is kept in the `?tab=` search param, and only that tab's dashboard is
 * mounted.
 */
export function CollectionPage() {
  const { collectionId = '' } = useParams();
  const [searchParams, setSearchParams] = useSyncedSearchParams();
  const queryClient = useQueryClient();
  const { showSuccessToast } = useToast();
  const [editOpen, setEditOpen] = useState(false);
  const [editError, setEditError] = useState('');
  const { mutateAsync: updateCollection, isPending: isSaving } =
    useUpdateDashboardCollection();

  const isValidId = COLLECTION_ID_PATTERN.test(collectionId);

  const {
    data: collection,
    error,
    isLoading,
  } = useGetDashboardCollection(
    { name: `dashboardCollections/${collectionId}` },
    {
      enabled: isValidId,
      // A background refetch that drops the active tab would unmount its
      // dashboard, and any unsaved edits, without asking.
      refetchOnReconnect: false,
      refetchOnWindowFocus: false,
      retry: retryUnlessNotFoundOrForbidden,
    },
  );

  // Only a loaded, live collection has tabs to show; this keeps `?tab=` alone
  // on the not-found and deleted screens. A failed background refetch keeps
  // the loaded collection's tabs.
  const isShowable =
    !!collection && !collection.deleteTime && !isNotFoundError(error);
  const tabs = useMemo(
    () => (isShowable ? (collection?.collectionContent?.tabs ?? []) : []),
    [collection, isShowable],
  );
  const requestedId = searchParams.get(COLLECTION_TAB_PARAM);
  const activeTab =
    tabs.find((t) => extractIdFromName(t.dashboardState) === requestedId) ??
    tabs.at(0);
  const activeId = activeTab ? extractIdFromName(activeTab.dashboardState) : '';

  const selectTab = useCallback(
    (dashboardId: string, replace = false) =>
      setSearchParams(searchParamUpdater(COLLECTION_TAB_PARAM, dashboardId), {
        replace,
      }),
    [setSearchParams],
  );

  // Keep the URL pointing at the tab that's shown, for example when `?tab=` is
  // missing or names a dashboard that isn't in the collection.
  useEffect(() => {
    // Leave deep links alone until the collection has loaded.
    if (!collection) return;
    if (activeId && activeId !== requestedId) {
      selectTab(activeId, true);
    } else if (!activeId && requestedId) {
      setSearchParams(searchParamUpdater(COLLECTION_TAB_PARAM, null), {
        replace: true,
      });
    }
  }, [activeId, collection, requestedId, selectTab, setSearchParams]);

  const openEditor = useCallback(() => {
    setEditError('');
    setEditOpen(true);
  }, []);

  const handleSave = useCallback(
    async (data: CollectionFormData) => {
      if (!collection) return;
      setEditError('');
      try {
        const op = await updateCollection(
          UpdateDashboardCollectionRequest.fromPartial({
            dashboardCollection: {
              ...collection,
              collectionContent: { tabs: [...data.tabs] },
              description: data.description,
              displayName: data.displayName,
            },
            updateMask: ['displayName', 'description', 'collectionContent'],
          }),
        );
        // Write the saved collection into the cache right away, so the page
        // and the next edit use the new etag without waiting for a refetch.
        // gapi query keys extend this prefix, hence setQueriesData.
        const collectionKey = getDashboardCollectionQueryKey(collection.name);
        if (op.response) {
          queryClient.setQueriesData({ queryKey: collectionKey }, op.response);
        } else {
          void queryClient.invalidateQueries({ queryKey: collectionKey });
        }
        void queryClient.invalidateQueries({
          queryKey: listDashboardCollectionsQueryKey(),
        });
        showSuccessToast('Collection saved');
        setEditOpen(false);
      } catch (e) {
        setEditError(formatApiError(e));
      }
    },
    [collection, queryClient, showSuccessToast, updateCollection],
  );

  const title = collection?.displayName || collectionId;
  // Link the breadcrumb to the first tab explicitly, so following it doesn't
  // trigger a second navigation to fill in `?tab=`.
  const firstTab = tabs.at(0);
  const firstTabId = firstTab ? extractIdFromName(firstTab.dashboardState) : '';
  const description = collection?.description ?? '';
  const embedding = useMemo<DashboardViewEmbedding>(
    () => ({
      breadcrumb: (
        <Tooltip describeChild title={description}>
          <Link
            color="inherit"
            component={RouterLink}
            to={CRYSTAL_BALL_ROUTES.COLLECTION_DETAIL(collectionId, firstTabId)}
            underline="hover"
            variant="h6"
          >
            {title}
          </Link>
        </Tooltip>
      ),
      fallbackTitle: activeTab?.displayName || activeId,
      isSameDashboard: (location) => {
        // Match the route rather than the exact path, so a trailing slash or
        // different casing still counts as this collection.
        const match = matchPath(
          CRYSTAL_BALL_ROUTES.COLLECTION_PATTERN,
          location.pathname,
        );
        if (match?.params.collectionId !== collectionId) {
          return false;
        }
        const tab = new URLSearchParams(location.search).get(
          COLLECTION_TAB_PARAM,
        );
        const shown = tabs.some(
          (t) => extractIdFromName(t.dashboardState) === tab,
        )
          ? tab
          : firstTabId;
        return shown === activeId;
      },
      tabStrip: (
        <CollectionTabStrip
          activeId={activeId}
          onEdit={openEditor}
          onSelect={selectTab}
          tabs={tabs}
        />
      ),
    }),
    [
      activeId,
      activeTab,
      collectionId,
      description,
      firstTabId,
      openEditor,
      selectTab,
      tabs,
      title,
    ],
  );

  if (isLoading) {
    return (
      <CollectionStatus title={COMMON_MESSAGES.LOADING}>
        <Box sx={{ display: 'flex', justifyContent: 'center' }}>
          <CircularProgress />
        </Box>
      </CollectionStatus>
    );
  }

  if (!isValidId || isNotFoundError(error)) {
    return (
      <CollectionStatus title={collectionId}>
        <Alert severity="warning">{COMMON_MESSAGES.COLLECTION_NOT_FOUND}</Alert>
      </CollectionStatus>
    );
  }

  // With a collection already loaded, a failed background refetch keeps the
  // page (and any unsaved dashboard edits) as is.
  if (!collection && error) {
    return (
      <CollectionStatus title={collectionId}>
        <Alert severity="error">
          {COMMON_MESSAGES.FAILED_TO_LOAD_COLLECTION}
          {formatApiError(error)}
        </Alert>
      </CollectionStatus>
    );
  }

  if (!collection) {
    return (
      <CollectionStatus title={collectionId}>
        <Alert severity="warning">{COMMON_MESSAGES.COLLECTION_NOT_FOUND}</Alert>
      </CollectionStatus>
    );
  }

  // Soft-deleted collections are still returned, with `deleteTime` set.
  if (collection.deleteTime) {
    return (
      <CollectionStatus title={<Typography variant="h6">{title}</Typography>}>
        <Alert severity="warning">{COMMON_MESSAGES.COLLECTION_DELETED}</Alert>
      </CollectionStatus>
    );
  }

  const editor = (
    <CollectionDialog
      errorMsg={editError}
      initialData={collection}
      isPending={isSaving}
      onClose={() => {
        if (!isSaving) setEditOpen(false);
      }}
      onSubmit={handleSave}
      open={editOpen}
    />
  );

  if (!activeId) {
    return (
      <CollectionStatus title={<Typography variant="h6">{title}</Typography>}>
        <Alert
          action={<EditCollectionButton onClick={openEditor} />}
          severity="info"
        >
          {COMMON_MESSAGES.COLLECTION_EMPTY}
        </Alert>
        {editor}
      </CollectionStatus>
    );
  }

  return (
    <>
      <DashboardView
        key={activeId}
        dashboardId={activeId}
        embedding={embedding}
      />
      {editor}
    </>
  );
}

/**
 * Component export for Collection Page.
 */
export function Component() {
  return (
    <RequireLogin>
      <CollectionPage />
    </RequireLogin>
  );
}
