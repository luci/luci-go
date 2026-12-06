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

import { useState } from 'react';

import { useAdminTaskPermission } from '@/fleet/components/actions/shared/use_admin_task_permission';
import { PhysicalSite } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { usePhysicalSites } from './use_physical_sites';

export type PhysicalSitesApi = ReturnType<typeof usePhysicalSites>;

export interface UseSiteCrudDialogsOptions {
  readonly onDeleted?: (id: string) => void;
}

/**
 * Shared state and admin-permission-gated handlers for creating, editing,
 * managing facility photos, and deleting PhysicalSites.
 */
export function useSiteCrudDialogs(
  api: PhysicalSitesApi,
  options?: UseSiteCrudDialogsOptions,
) {
  const { createSiteMutation, updateSiteMutation, deleteSiteMutation } = api;
  const { hasPermission, fetchPermissions } = useAdminTaskPermission();
  const [isFormOpen, setIsFormOpen] = useState(false);
  const [editingSite, setEditingSite] = useState<PhysicalSite | null>(null);
  const [photosSite, setPhotosSite] = useState<PhysicalSite | null>(null);
  const [deletingSite, setDeletingSite] = useState<PhysicalSite | null>(null);
  const [isAdminDialogOpen, setIsAdminDialogOpen] = useState(false);

  const runWithAdmin = async (action: () => void) => {
    if (hasPermission === true) return action();
    if (hasPermission === false) return setIsAdminDialogOpen(true);
    try {
      const res = await fetchPermissions();
      if (res.hasPermission) action();
      else setIsAdminDialogOpen(true);
    } catch {
      setIsAdminDialogOpen(true);
    }
  };

  const openForm = (site: PhysicalSite | null) =>
    void runWithAdmin(() => {
      createSiteMutation.reset();
      updateSiteMutation.reset();
      setEditingSite(site);
      setIsFormOpen(true);
    });

  const closeForm = () => {
    setIsFormOpen(false);
    setEditingSite(null);
  };

  const handleSaveSite = async (site: PhysicalSite) => {
    try {
      if (editingSite) await updateSiteMutation.mutateAsync(site);
      else await createSiteMutation.mutateAsync(site);
      closeForm();
    } catch {
      // Surfaced inside SiteFormDialog.
    }
  };

  const openPhotosDialog = (site: PhysicalSite) =>
    void runWithAdmin(() => {
      updateSiteMutation.reset();
      setPhotosSite(site);
    });

  const closePhotosDialog = () => {
    if (!updateSiteMutation.isPending) setPhotosSite(null);
  };

  const handleSavePhotos = async (site: PhysicalSite) => {
    try {
      await updateSiteMutation.mutateAsync(site);
      setPhotosSite(null);
    } catch {
      // Surfaced inside SitePhotosDialog.
    }
  };

  const openDeleteDialog = (site: PhysicalSite) =>
    void runWithAdmin(() => {
      deleteSiteMutation.reset();
      setDeletingSite(site);
    });

  const closeDeleteDialog = () => {
    if (!deleteSiteMutation.isPending) setDeletingSite(null);
  };

  const handleConfirmDelete = async (id: string) => {
    try {
      await deleteSiteMutation.mutateAsync(id);
      setDeletingSite(null);
      options?.onDeleted?.(id);
    } catch {
      // Surfaced inside DeleteSiteDialog.
    }
  };

  return {
    isFormOpen,
    editingSite,
    photosSite,
    deletingSite,
    isAdminDialogOpen,
    isSaving: createSiteMutation.isPending || updateSiteMutation.isPending,
    isSavingPhotos: updateSiteMutation.isPending,
    isDeleting: deleteSiteMutation.isPending,
    saveError: editingSite
      ? updateSiteMutation.error
      : createSiteMutation.error,
    photosError: updateSiteMutation.error,
    deleteError: deleteSiteMutation.error,
    openForm,
    closeForm,
    handleSaveSite,
    openPhotosDialog,
    closePhotosDialog,
    handleSavePhotos,
    openDeleteDialog,
    closeDeleteDialog,
    handleConfirmDelete,
    closeAdminDialog: () => setIsAdminDialogOpen(false),
  };
}

export type SiteCrudDialogsState = ReturnType<typeof useSiteCrudDialogs>;
