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

import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { GoogleOAuthPopupBlockedError } from '@/fleet/utils/google_oauth';

import { uploadCatalogPhotoToDropbox } from './catalog_drive_upload';
import {
  arePhotoListsEqual,
  MAX_PHOTOS_PER_ENTRY,
  normalizePhotoUrlInput,
  validatePhotoDimensions,
  validatePhotoUrlInput,
} from './catalog_edit_validation';
import { UnifiedProductCatalogEntry } from './types';

const EMPTY_PHOTOS: readonly string[] = [];

function updateDimensionErrorRecord(
  prev: Record<string, string>,
  uri: string,
  errorMsg: string | undefined,
): Record<string, string> {
  if (errorMsg ? prev[uri] === errorMsg : !prev[uri]) {
    return prev;
  }
  const next = { ...prev };
  if (errorMsg) {
    next[uri] = errorMsg;
  } else {
    delete next[uri];
  }
  return next;
}

export interface UseCatalogPhotoEditStateResult {
  readonly originalPhotos: readonly string[];
  readonly stagedPhotos: readonly string[];
  readonly hasPhotoChanges: boolean;
  readonly isPhotoEditorOpen: boolean;
  readonly isUploadingPhoto: boolean;
  readonly canRetryBlockedUpload: boolean;
  readonly photoUrlDraft: string;
  readonly photoInputError: string | undefined;
  readonly photoUploadError: string | undefined;
  readonly photoDimensionErrors: Record<string, string>;
  readonly activeDimensionErrorMessages: readonly string[];
  readonly handleOpenPhotoEditor: () => void;
  readonly handleClosePhotoEditor: () => void;
  readonly handlePhotoUrlDraftChange: (val: string) => void;
  readonly handleStagePhotoUrl: () => boolean;
  readonly handleUploadPhotoFile: (file: File) => Promise<boolean>;
  readonly handleRetryBlockedUpload: () => Promise<boolean>;
  readonly handleRemoveStagedPhoto: (idx: number) => void;
  readonly handleSetPrimaryPhoto: (idx: number) => void;
  readonly handleResetPhotos: () => void;
  readonly handlePhotoDimensionsEvaluated: (
    uri: string,
    width: number,
    height: number,
  ) => void;
}

export const useCatalogPhotoEditState = (
  id: string,
  entry?: UnifiedProductCatalogEntry,
): UseCatalogPhotoEditStateResult => {
  const originalPhotos = useMemo(
    () => entry?.photoDataUris ?? EMPTY_PHOTOS,
    [entry?.photoDataUris],
  );

  const [isPhotoEditorOpen, setIsPhotoEditorOpen] = useState(false);
  const [isUploadingPhoto, setIsUploadingPhoto] = useState(false);
  const [blockedUploadFile, setBlockedUploadFile] = useState<File | null>(null);
  const [stagedPhotosOverride, setStagedPhotosOverride] = useState<
    readonly string[] | undefined
  >(undefined);
  const [photoUrlDraft, setPhotoUrlDraft] = useState('');
  const [photoInputError, setPhotoInputError] = useState<string | undefined>(
    undefined,
  );
  const [photoUploadError, setPhotoUploadError] = useState<string | undefined>(
    undefined,
  );
  const [photoDimensionErrors, setPhotoDimensionErrors] = useState<
    Record<string, string>
  >({});

  // Monotonic session token and synchronous lock for in-flight Drive uploads.
  // Invalidated on reset, entry change, or unmount so stale uploads are dropped.
  const uploadSessionRef = useRef(0);
  const isUploadingRef = useRef(false);

  const handleResetPhotos = useCallback(() => {
    uploadSessionRef.current += 1;
    isUploadingRef.current = false;
    setIsUploadingPhoto(false);
    setBlockedUploadFile(null);
    setStagedPhotosOverride(undefined);
    setPhotoUrlDraft('');
    setPhotoInputError(undefined);
    setPhotoUploadError(undefined);
    setPhotoDimensionErrors({});
  }, []);

  useEffect(() => {
    uploadSessionRef.current += 1;
    isUploadingRef.current = false;
    setStagedPhotosOverride(undefined);
    setPhotoUrlDraft('');
    setPhotoInputError(undefined);
    setPhotoUploadError(undefined);
    setPhotoDimensionErrors({});
    setIsPhotoEditorOpen(false);
    setIsUploadingPhoto(false);
    setBlockedUploadFile(null);
    return () => {
      uploadSessionRef.current += 1;
      isUploadingRef.current = false;
    };
  }, [id]);
  const stagedPhotos = stagedPhotosOverride ?? originalPhotos;
  const stagedPhotosRef = useRef(stagedPhotos);
  stagedPhotosRef.current = stagedPhotos;
  const hasPhotoChanges =
    entry !== undefined && !arePhotoListsEqual(originalPhotos, stagedPhotos);

  const activeDimensionErrorMessages = useMemo(
    () =>
      stagedPhotos
        .filter(
          (uri) =>
            Boolean(photoDimensionErrors[uri]) && !originalPhotos.includes(uri),
        )
        .map((uri) => photoDimensionErrors[uri]),
    [originalPhotos, photoDimensionErrors, stagedPhotos],
  );

  const handleOpenPhotoEditor = useCallback(() => {
    setIsPhotoEditorOpen(true);
  }, []);

  const handleClosePhotoEditor = useCallback(() => {
    setIsPhotoEditorOpen(false);
  }, []);

  const handlePhotoUrlDraftChange = useCallback((val: string) => {
    setPhotoUrlDraft(val);
    setPhotoInputError(undefined);
  }, []);

  const handleStagePhotoUrl = useCallback((): boolean => {
    const err = validatePhotoUrlInput(photoUrlDraft, stagedPhotos);
    if (err) {
      setPhotoInputError(err);
      return false;
    }
    setStagedPhotosOverride([
      ...stagedPhotos,
      normalizePhotoUrlInput(photoUrlDraft),
    ]);
    setPhotoUrlDraft('');
    setPhotoInputError(undefined);
    return true;
  }, [photoUrlDraft, stagedPhotos]);

  const handleUploadPhotoFile = useCallback(
    async (file: File): Promise<boolean> => {
      if (isUploadingRef.current) return false;
      if (stagedPhotosRef.current.length >= MAX_PHOTOS_PER_ENTRY) {
        setBlockedUploadFile(null);
        setPhotoUploadError(
          `Maximum of ${MAX_PHOTOS_PER_ENTRY} reference photos per catalog entry.`,
        );
        return false;
      }
      isUploadingRef.current = true;
      const sessionId = ++uploadSessionRef.current;
      setIsUploadingPhoto(true);
      setBlockedUploadFile(null);
      setPhotoUploadError(undefined);
      try {
        const driveUrl = await uploadCatalogPhotoToDropbox(
          file,
          entry?.productCatalogId || id,
        );
        if (uploadSessionRef.current !== sessionId) return false;
        if (stagedPhotosRef.current.length >= MAX_PHOTOS_PER_ENTRY) {
          setPhotoUploadError(
            `Maximum of ${MAX_PHOTOS_PER_ENTRY} reference photos per catalog entry.`,
          );
          return false;
        }
        setStagedPhotosOverride((prev) => {
          const current = prev ?? originalPhotos;
          if (current.length >= MAX_PHOTOS_PER_ENTRY) return prev;
          return [...current, driveUrl];
        });
        return true;
      } catch (err) {
        if (uploadSessionRef.current === sessionId) {
          setPhotoUploadError(
            err instanceof Error ? err.message : 'Drive photo upload failed.',
          );
          if (err instanceof GoogleOAuthPopupBlockedError) {
            setBlockedUploadFile(file);
          }
        }
        return false;
      } finally {
        if (uploadSessionRef.current === sessionId) {
          isUploadingRef.current = false;
          setIsUploadingPhoto(false);
        }
      }
    },
    [entry?.productCatalogId, id, originalPhotos],
  );

  const handleRetryBlockedUpload = useCallback((): Promise<boolean> => {
    if (!blockedUploadFile) return Promise.resolve(false);
    return handleUploadPhotoFile(blockedUploadFile);
  }, [blockedUploadFile, handleUploadPhotoFile]);

  const handleRemoveStagedPhoto = useCallback(
    (idx: number) => {
      if (idx < 0 || idx >= stagedPhotos.length) return;
      const removedUri = stagedPhotos[idx];
      setStagedPhotosOverride(stagedPhotos.filter((_, i) => i !== idx));
      setPhotoInputError(undefined);
      setPhotoUploadError(undefined);
      setBlockedUploadFile(null);
      if (removedUri) {
        setPhotoDimensionErrors((prev) =>
          updateDimensionErrorRecord(prev, removedUri, undefined),
        );
      }
    },
    [stagedPhotos],
  );

  const handleSetPrimaryPhoto = useCallback(
    (idx: number) => {
      if (idx <= 0 || idx >= stagedPhotos.length) return;
      const target = stagedPhotos[idx];
      const rest = stagedPhotos.filter((_, i) => i !== idx);
      setStagedPhotosOverride([target, ...rest]);
    },
    [stagedPhotos],
  );

  const handlePhotoDimensionsEvaluated = useCallback(
    (uri: string, width: number, height: number) => {
      const dimErr = validatePhotoDimensions(width, height);
      setPhotoDimensionErrors((prev) =>
        updateDimensionErrorRecord(prev, uri, dimErr),
      );
    },
    [],
  );

  const canRetryBlockedUpload = blockedUploadFile !== null;

  return useMemo(
    () => ({
      originalPhotos,
      stagedPhotos,
      hasPhotoChanges,
      isPhotoEditorOpen,
      isUploadingPhoto,
      canRetryBlockedUpload,
      photoUrlDraft,
      photoInputError,
      photoUploadError,
      photoDimensionErrors,
      activeDimensionErrorMessages,
      handleOpenPhotoEditor,
      handleClosePhotoEditor,
      handlePhotoUrlDraftChange,
      handleStagePhotoUrl,
      handleUploadPhotoFile,
      handleRetryBlockedUpload,
      handleRemoveStagedPhoto,
      handleSetPrimaryPhoto,
      handleResetPhotos,
      handlePhotoDimensionsEvaluated,
    }),
    [
      originalPhotos,
      stagedPhotos,
      hasPhotoChanges,
      isPhotoEditorOpen,
      isUploadingPhoto,
      canRetryBlockedUpload,
      photoUrlDraft,
      photoInputError,
      photoUploadError,
      photoDimensionErrors,
      activeDimensionErrorMessages,
      handleOpenPhotoEditor,
      handleClosePhotoEditor,
      handlePhotoUrlDraftChange,
      handleStagePhotoUrl,
      handleUploadPhotoFile,
      handleRetryBlockedUpload,
      handleRemoveStagedPhoto,
      handleSetPrimaryPhoto,
      handleResetPhotos,
      handlePhotoDimensionsEvaluated,
    ],
  );
};
