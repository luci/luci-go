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

import {
  Add as AddIcon,
  AutoAwesome,
  CollectionsBookmark as CollectionsIcon,
} from '@mui/icons-material';
import { Button, Box, Tab, Tabs } from '@mui/material';
import { useQueryClient } from '@tanstack/react-query';
import { useState, useMemo, useCallback, useEffect, useRef } from 'react';
import { useNavigate } from 'react-router';

import {
  CollectionDialog,
  CollectionFormData,
  CollectionListTable,
  DashboardDialog,
  DashboardListTable,
  GenerateDashboardDialog,
  RequireLogin,
  useTopBarConfig,
} from '@/crystal_ball/components';
import { COMMON_MESSAGES } from '@/crystal_ball/constants';
import {
  useCreateDashboardWorkflow,
  useGenerateDashboardWorkflow,
} from '@/crystal_ball/hooks';
import {
  listDashboardCollectionsQueryKey,
  useCreateDashboardCollection,
} from '@/crystal_ball/hooks/use_dashboard_collection_api';
import { CRYSTAL_BALL_ROUTES } from '@/crystal_ball/routes';
import { extractIdFromName, formatApiError } from '@/crystal_ball/utils';
import {
  CreateDashboardCollectionRequest,
  DashboardCollection,
  DashboardState,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

const COLLECTIONS_TAB = 3;
const DELETED_COLLECTIONS_TAB = 4;

/**
 * A landing page component that displays a list of dashboards.
 */
export function LandingPage() {
  const navigate = useNavigate();

  const [currentTab, setCurrentTab] = useState(0);
  const [isDialogsOpen, setIsDialogsOpen] = useState(false);
  const [isGenerateDialogOpen, setIsGenerateDialogOpen] = useState(false);
  const [isCollectionDialogOpen, setIsCollectionDialogOpen] = useState(false);
  const [collectionErrorMsg, setCollectionErrorMsg] = useState('');
  const queryClient = useQueryClient();
  const { mutateAsync: createCollection, isPending: isCreatingCollection } =
    useCreateDashboardCollection();

  const {
    createDashboard,
    isPending: isCreating,
    errorMsg: createErrorMsg,
    setErrorMsg: setCreateErrorMsg,
  } = useCreateDashboardWorkflow();

  const {
    generateDashboard,
    isPending: isGenerating,
    errorMsg: generateErrorMsg,
    setErrorMsg: setGenerateErrorMsg,
  } = useGenerateDashboardWorkflow();

  const handleTabChange = (_event: React.SyntheticEvent, newValue: number) => {
    setCurrentTab(newValue);
  };

  const a11yProps = (index: number) => ({
    id: `dashboard-tab-${index}`,
    'aria-controls': `dashboard-tabpanel-${index}`,
  });

  const handleOpenDialog = useCallback(() => {
    setCreateErrorMsg('');
    setIsDialogsOpen(true);
  }, [setCreateErrorMsg]);

  const handleCloseDialog = useCallback(
    () => setIsDialogsOpen(false),
    [setIsDialogsOpen],
  );

  const handleOpenGenerateDialog = useCallback(() => {
    setGenerateErrorMsg('');
    setIsGenerateDialogOpen(true);
  }, [setGenerateErrorMsg]);

  const handleCloseGenerateDialog = useCallback(
    () => setIsGenerateDialogOpen(false),
    [setIsGenerateDialogOpen],
  );

  const handleCreate = async (data: {
    displayName: string;
    description: string;
  }) => {
    await createDashboard(data, handleCloseDialog);
  };

  const creatingCollectionRef = useRef(false);
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const handleOpenCollectionDialog = useCallback(() => {
    setCollectionErrorMsg('');
    setIsCollectionDialogOpen(true);
  }, []);

  const handleCreateCollection = async (data: CollectionFormData) => {
    // `isPending` only updates on the next render; a second click in the same
    // frame would create a duplicate collection.
    if (creatingCollectionRef.current) return;
    creatingCollectionRef.current = true;
    setCollectionErrorMsg('');
    try {
      const op = await createCollection(
        CreateDashboardCollectionRequest.fromPartial({
          dashboardCollection: {
            collectionContent: { tabs: [...data.tabs] },
            description: data.description,
            displayName: data.displayName,
          },
        }),
      );
      void queryClient.invalidateQueries({
        queryKey: listDashboardCollectionsQueryKey(),
      });
      const name = op.response?.name;
      if (!name) {
        throw new Error('The collection was created but has no name');
      }
      // Don't redirect someone who already left the landing page.
      if (!mountedRef.current) return;
      setIsCollectionDialogOpen(false);
      navigate(CRYSTAL_BALL_ROUTES.COLLECTION_DETAIL(extractIdFromName(name)));
    } catch (e) {
      if (mountedRef.current) setCollectionErrorMsg(formatApiError(e));
    } finally {
      creatingCollectionRef.current = false;
    }
  };

  const handleCloseCollectionDialog = () => {
    if (!creatingCollectionRef.current) setIsCollectionDialogOpen(false);
  };

  const handleCollectionClick = (collection: DashboardCollection) => {
    navigate(
      CRYSTAL_BALL_ROUTES.COLLECTION_DETAIL(extractIdFromName(collection.name)),
    );
  };

  const handleDashboardClick = (dashboard: DashboardState) => {
    if (dashboard.name) {
      const dashboardId = extractIdFromName(dashboard.name);
      navigate(CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL(dashboardId));
    }
  };

  const actions = useMemo(
    () => (
      <Box sx={{ display: 'flex', gap: 2 }}>
        <Button
          variant="outlined"
          startIcon={<CollectionsIcon />}
          onClick={handleOpenCollectionDialog}
        >
          New Collection
        </Button>
        <Button
          variant="outlined"
          startIcon={<AutoAwesome />}
          onClick={handleOpenGenerateDialog}
        >
          Generate Dashboard
        </Button>
        <Button
          variant="contained"
          startIcon={<AddIcon />}
          onClick={handleOpenDialog}
        >
          New Dashboard
        </Button>
      </Box>
    ),
    [handleOpenCollectionDialog, handleOpenDialog, handleOpenGenerateDialog],
  );

  useTopBarConfig(COMMON_MESSAGES.DASHBOARDS, actions);

  const getTabName = (index: number): 'active' | 'starred' | 'deleted' => {
    switch (index) {
      case 1:
        return 'starred';
      case 2:
        return 'deleted';
      case 0:
      default:
        return 'active';
    }
  };

  return (
    <Box sx={{ p: 3 }}>
      <Box sx={{ borderBottom: 1, borderColor: 'divider', mb: 2 }}>
        <Tabs
          value={currentTab}
          onChange={handleTabChange}
          aria-label="dashboard list tabs"
        >
          <Tab label="Active Dashboards" {...a11yProps(0)} />
          <Tab label="Starred Dashboards" {...a11yProps(1)} />
          <Tab label="Deleted Dashboards" {...a11yProps(2)} />
          <Tab label="Collections" {...a11yProps(COLLECTIONS_TAB)} />
          <Tab
            label="Deleted Collections"
            {...a11yProps(DELETED_COLLECTIONS_TAB)}
          />
        </Tabs>
      </Box>
      <Box
        role="tabpanel"
        id={`dashboard-tabpanel-${currentTab}`}
        aria-labelledby={`dashboard-tab-${currentTab}`}
      >
        {currentTab >= COLLECTIONS_TAB ? (
          <CollectionListTable
            key={currentTab}
            onCollectionClick={handleCollectionClick}
            tab={currentTab === DELETED_COLLECTIONS_TAB ? 'deleted' : 'active'}
          />
        ) : (
          <DashboardListTable
            onDashboardClick={handleDashboardClick}
            tab={getTabName(currentTab)}
          />
        )}
      </Box>
      <DashboardDialog
        open={isDialogsOpen}
        onClose={handleCloseDialog}
        onSubmit={handleCreate}
        isPending={isCreating}
        errorMsg={createErrorMsg}
      />
      <CollectionDialog
        errorMsg={collectionErrorMsg}
        isPending={isCreatingCollection}
        onClose={handleCloseCollectionDialog}
        onSubmit={handleCreateCollection}
        open={isCollectionDialogOpen}
      />
      <GenerateDashboardDialog
        errorMsg={generateErrorMsg}
        isPending={isGenerating}
        onClose={handleCloseGenerateDialog}
        onSubmit={async (data) => {
          await generateDashboard(data, handleCloseGenerateDialog);
        }}
        open={isGenerateDialogOpen}
      />
    </Box>
  );
}

/**
 * Component export for Landing Page.
 */
export function Component() {
  return (
    <RequireLogin>
      <LandingPage />
    </RequireLogin>
  );
}
