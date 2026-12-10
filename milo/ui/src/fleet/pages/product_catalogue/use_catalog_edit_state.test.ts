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

import { act, renderHook } from '@testing-library/react';

import { GoogleOAuthPopupBlockedError } from '@/fleet/utils/google_oauth';

import * as catalogDriveUpload from './catalog_drive_upload';
import { resolvePhotoPreviewSrc } from './catalog_edit_validation';
import { UnifiedProductCatalogEntry } from './types';
import { useCatalogEditState } from './use_catalog_edit_state';
import { useCatalogPhotoEditState } from './use_catalog_photo_edit_state';
import { useCatalogSpecEditState } from './use_catalog_spec_edit_state';

const MOCK_ENTRY: UnifiedProductCatalogEntry = {
  productCatalogId: 'ATB-006',
  productName: 'Android OmniLab Testbed',
  gpn: '1055297-01',
  descriptiveName: '16-slot enclosure',
  resourceType: 'TESTBED',
  fleetPlmStatus: 'GA',
  r11n: ['r11n-atb'],
  numberOfDevicesPerRack: 4,
  unitCost: '26645',
  productType: 'android-testbed',
  photoDataUris: ['https://example.com/photo1.png'],
};

describe('useCatalogSpecEditState', () => {
  it('tracks specification field edits, validation errors, and reset', () => {
    const { result } = renderHook(() =>
      useCatalogSpecEditState('ATB-006', MOCK_ENTRY),
    );

    expect(result.current.specDiffs).toHaveLength(0);
    expect(result.current.activeSpecDraft.unitCost).toBe('26645');

    act(() => {
      result.current.handleSpecFieldChange('unitCost', '-5');
    });
    expect(result.current.specErrorMessages).toHaveLength(1);

    act(() => {
      result.current.handleResetSpecs();
    });
    expect(result.current.specErrorMessages).toHaveLength(0);
    expect(result.current.displayEntry?.unitCost).toBe('26645');
  });
});

describe('useCatalogPhotoEditState', () => {
  it('stages, reorders, bounds-checks removal, and tracks dimension errors', () => {
    const { result } = renderHook(() =>
      useCatalogPhotoEditState('ATB-006', MOCK_ENTRY),
    );

    let staged = false;
    act(() => {
      result.current.handlePhotoUrlDraftChange('ftp://invalid');
    });
    act(() => {
      staged = result.current.handleStagePhotoUrl();
    });
    expect(staged).toBe(false);

    act(() => {
      result.current.handlePhotoUrlDraftChange('screen/9kLmN2pQrStUvWx');
    });
    act(() => {
      staged = result.current.handleStagePhotoUrl();
    });
    expect(staged).toBe(true);

    expect(result.current.stagedPhotos).toEqual([
      'https://example.com/photo1.png',
      'http://screen/9kLmN2pQrStUvWx',
    ]);
    expect(result.current.hasPhotoChanges).toBe(true);

    // Out-of-bounds removal should be a no-op.
    act(() => {
      result.current.handleRemoveStagedPhoto(-1);
      result.current.handleRemoveStagedPhoto(99);
    });
    expect(result.current.stagedPhotos).toHaveLength(2);

    act(() => {
      result.current.handleSetPrimaryPhoto(1);
    });
    expect(result.current.stagedPhotos[0]).toBe(
      'http://screen/9kLmN2pQrStUvWx',
    );
  });

  it('resolves SnipIt and Google Drive photo URLs to direct image preview endpoints', () => {
    expect(resolvePhotoPreviewSrc('http://screen/9kLmN2pQrStUvWx')).toBe(
      'https://screenshot.googleplex.com/image/9kLmN2pQrStUvWx.png',
    );
    expect(
      resolvePhotoPreviewSrc(
        'https://screenshot.googleplex.com/9kLmN2pQrStUvWx',
      ),
    ).toBe('https://screenshot.googleplex.com/image/9kLmN2pQrStUvWx.png');
    expect(
      resolvePhotoPreviewSrc(
        'https://drive.google.com/file/d/1AbCdEfGhIjKlMnOp/view?usp=sharing',
      ),
    ).toBe('https://drive.google.com/thumbnail?id=1AbCdEfGhIjKlMnOp&sz=w1200');
    expect(resolvePhotoPreviewSrc('https://example.com/photo1.png')).toBe(
      'https://example.com/photo1.png',
    );
  });
});

describe('useCatalogEditState', () => {
  it('composes photo and spec edit state and resets on entry switch', () => {
    const { result, rerender } = renderHook(
      ({ id, entry }) => useCatalogEditState(id, entry),
      { initialProps: { id: 'ATB-006', entry: MOCK_ENTRY } },
    );

    expect(result.current.dirtyCount).toBe(0);

    act(() => {
      result.current.handleSpecFieldChange('unitCost', '30000');
    });
    expect(result.current.dirtyCount).toBe(1);
    expect(result.current.displayEntry?.unitCost).toBe('30000');

    // Switching catalog entry id resets staged overrides.
    rerender({ id: 'ATB-007', entry: MOCK_ENTRY });
    expect(result.current.dirtyCount).toBe(0);
    expect(result.current.displayEntry?.unitCost).toBe('26645');
  });
});

afterEach(() => {
  jest.restoreAllMocks();
});

describe('useCatalogPhotoEditState photo upload', () => {
  const PNG = new File(['img'], 'rack.png', { type: 'image/png' });

  it('adds the uploaded Drive photo and clears the uploading state', async () => {
    jest
      .spyOn(catalogDriveUpload, 'uploadCatalogPhotoToDropbox')
      .mockResolvedValue('https://drive.google.com/file/d/1Uploaded/view');
    const { result } = renderHook(() =>
      useCatalogPhotoEditState('ATB-006', MOCK_ENTRY),
    );

    let uploaded = false;
    await act(async () => {
      uploaded = await result.current.handleUploadPhotoFile(PNG);
    });

    expect(uploaded).toBe(true);
    expect(result.current.stagedPhotos).toEqual([
      'https://example.com/photo1.png',
      'https://drive.google.com/file/d/1Uploaded/view',
    ]);
    expect(result.current.isUploadingPhoto).toBe(false);
  });

  it('tracks upload errors separately from URL input errors', async () => {
    jest
      .spyOn(catalogDriveUpload, 'uploadCatalogPhotoToDropbox')
      .mockRejectedValue(new Error('Sign-in pop-up was blocked.'));
    const { result } = renderHook(() =>
      useCatalogPhotoEditState('ATB-006', MOCK_ENTRY),
    );

    await act(async () => {
      await result.current.handleUploadPhotoFile(PNG);
    });

    expect(result.current.photoUploadError).toBe('Sign-in pop-up was blocked.');
    expect(result.current.photoInputError).toBeUndefined();
    expect(result.current.stagedPhotos).toEqual(MOCK_ENTRY.photoDataUris);
  });

  it('drops an upload that finishes after switching entries, returning, resetting, or unmounting', async () => {
    let finish!: (url: string) => void;
    jest
      .spyOn(catalogDriveUpload, 'uploadCatalogPhotoToDropbox')
      .mockImplementation(
        () =>
          new Promise((resolve) => {
            finish = resolve;
          }),
      );
    const { result, rerender, unmount } = renderHook(
      ({ id }) => useCatalogPhotoEditState(id, MOCK_ENTRY),
      { initialProps: { id: 'ATB-006' } },
    );

    // Switching away and back to the same entry invalidates the prior session.
    let pending!: Promise<boolean>;
    act(() => {
      pending = result.current.handleUploadPhotoFile(PNG);
    });
    rerender({ id: 'ATB-007' });
    rerender({ id: 'ATB-006' });
    await act(async () => {
      finish('https://drive.google.com/file/d/1Late/view');
      expect(await pending).toBe(false);
    });
    expect(result.current.stagedPhotos).toEqual(MOCK_ENTRY.photoDataUris);
    expect(result.current.isUploadingPhoto).toBe(false);

    // Resetting photos cancels any in-flight upload and clears isUploadingPhoto.
    act(() => {
      pending = result.current.handleUploadPhotoFile(PNG);
    });
    expect(result.current.isUploadingPhoto).toBe(true);
    act(() => {
      result.current.handleResetPhotos();
    });
    expect(result.current.isUploadingPhoto).toBe(false);
    await act(async () => {
      finish('https://drive.google.com/file/d/1Reset/view');
      expect(await pending).toBe(false);
    });
    expect(result.current.stagedPhotos).toEqual(MOCK_ENTRY.photoDataUris);

    // Unmounting drops late uploads without touching component state.
    act(() => {
      pending = result.current.handleUploadPhotoFile(PNG);
    });
    unmount();
    finish('https://drive.google.com/file/d/1Unmounted/view');
    await expect(pending).resolves.toBe(false);
  });

  it('guards against rapid re-entrant uploads and concurrent max-photo fills', async () => {
    let finish!: (url: string) => void;
    const uploadSpy = jest
      .spyOn(catalogDriveUpload, 'uploadCatalogPhotoToDropbox')
      .mockReturnValue(new Promise((resolve) => (finish = resolve)));
    const { result } = renderHook(() =>
      useCatalogPhotoEditState('ATB-006', MOCK_ENTRY),
    );

    let first!: Promise<boolean>;
    let second!: Promise<boolean>;
    act(() => {
      first = result.current.handleUploadPhotoFile(PNG);
      second = result.current.handleUploadPhotoFile(PNG);
    });
    expect(uploadSpy).toHaveBeenCalledTimes(1);
    await expect(second).resolves.toBe(false);

    // Fill the remaining slots via URL while upload is in flight.
    for (const n of [2, 3, 4]) {
      act(() => {
        result.current.handlePhotoUrlDraftChange(
          `https://example.com/photo${n}.png`,
        );
      });
      act(() => {
        result.current.handleStagePhotoUrl();
      });
    }
    expect(result.current.stagedPhotos).toHaveLength(4);

    await act(async () => {
      finish('https://drive.google.com/file/d/1Overflow/view');
      expect(await first).toBe(false);
    });
    expect(result.current.stagedPhotos).toHaveLength(4);
    expect(result.current.photoUploadError).toMatch(/Maximum of 4/);
  });

  it('retains a blocked upload file for click-triggered retry and clears on reset or switch', async () => {
    const uploadSpy = jest
      .spyOn(catalogDriveUpload, 'uploadCatalogPhotoToDropbox')
      .mockRejectedValueOnce(new GoogleOAuthPopupBlockedError())
      .mockResolvedValueOnce('https://drive.google.com/file/d/1Retried/view')
      .mockRejectedValueOnce(new GoogleOAuthPopupBlockedError());
    const { result, rerender } = renderHook(
      ({ id }) => useCatalogPhotoEditState(id, MOCK_ENTRY),
      { initialProps: { id: 'ATB-006' } },
    );

    await act(async () => {
      await result.current.handleUploadPhotoFile(PNG);
    });
    expect(result.current.canRetryBlockedUpload).toBe(true);
    expect(result.current.photoUploadError).toBe('Sign-in pop-up was blocked.');

    let retried = false;
    await act(async () => {
      retried = await result.current.handleRetryBlockedUpload();
    });
    expect(retried).toBe(true);
    expect(uploadSpy).toHaveBeenNthCalledWith(2, PNG, 'ATB-006');
    expect(result.current.canRetryBlockedUpload).toBe(false);
    expect(result.current.photoUploadError).toBeUndefined();
    expect(result.current.stagedPhotos).toContain(
      'https://drive.google.com/file/d/1Retried/view',
    );

    // Entry switch and reset clear any pending retry file.
    await act(async () => {
      await result.current.handleUploadPhotoFile(PNG);
    });
    expect(result.current.canRetryBlockedUpload).toBe(true);
    act(() => {
      result.current.handleResetPhotos();
    });
    expect(result.current.canRetryBlockedUpload).toBe(false);

    rerender({ id: 'ATB-007' });
    expect(result.current.canRetryBlockedUpload).toBe(false);
  });
});
