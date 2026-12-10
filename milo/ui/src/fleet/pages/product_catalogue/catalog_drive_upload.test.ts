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

import * as googleOAuth from '@/fleet/utils/google_oauth';

import {
  CATALOG_DRIVE_DROPBOX_FOLDER_ID,
  MAX_CATALOG_PHOTO_BYTES,
  uploadCatalogPhotoToDropbox,
} from './catalog_drive_upload';

function readBlob(blob: Blob): Promise<string> {
  return new Promise((resolve) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result ?? ''));
    reader.readAsText(blob);
  });
}

describe('uploadCatalogPhotoToDropbox', () => {
  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('uploads a staged photo into the Drop-Box folder and returns its Drive URL', async () => {
    const fetchSpy = jest
      .spyOn(googleOAuth, 'fetchWithFleetGoogleOAuth')
      .mockResolvedValue(
        new Response(JSON.stringify({ id: '1NewDriveFileId' })),
      );
    const file = new File(['img'], 'rack.jpg', { type: 'image/jpeg' });

    await expect(uploadCatalogPhotoToDropbox(file, 'ATB-006')).resolves.toBe(
      'https://drive.google.com/file/d/1NewDriveFileId/view',
    );

    const [url, init] = fetchSpy.mock.calls[0];
    expect(url).toContain('/upload/drive/v3/files?uploadType=multipart');
    expect(init?.method).toBe('POST');
    expect(init?.body).toBeInstanceOf(Blob);
    if (!(init?.body instanceof Blob)) {
      throw new Error('Expected multipart Blob body');
    }
    const boundaryMatch = init.body.type.match(
      /^multipart\/related; boundary=(fcon-catalog-[0-9a-f-]{8})$/,
    );
    expect(boundaryMatch).not.toBeNull();
    const boundary = boundaryMatch![1];

    const body = await readBlob(init.body);
    expect(
      body.startsWith(
        `--${boundary}\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n`,
      ),
    ).toBe(true);
    expect(body).toMatch(/"name":"staged-ATB-006-[0-9a-f-]{8}\.jpg"/);
    expect(body).toContain(`"parents":["${CATALOG_DRIVE_DROPBOX_FOLDER_ID}"]`);
    expect(body).toContain(
      `\r\n--${boundary}\r\nContent-Type: image/jpeg\r\n\r\nimg\r\n--${boundary}--`,
    );
    expect(body.endsWith(`\r\n--${boundary}--`)).toBe(true);
  });

  it('fails when Drive does not return a file ID', async () => {
    jest
      .spyOn(googleOAuth, 'fetchWithFleetGoogleOAuth')
      .mockResolvedValue(new Response(JSON.stringify({})));
    const file = new File(['img'], 'rack.png', { type: 'image/png' });

    await expect(uploadCatalogPhotoToDropbox(file, 'ATB-006')).rejects.toThrow(
      /no file ID/,
    );
  });

  it('rejects unsupported, empty, and oversized files before asking for a Google token', async () => {
    const fetchSpy = jest.spyOn(googleOAuth, 'fetchWithFleetGoogleOAuth');
    const svg = new File(['<svg/>'], 'bad.svg', { type: 'image/svg+xml' });
    const empty = new File([], 'empty.png', { type: 'image/png' });
    const oversized = new File(
      [new Uint8Array(MAX_CATALOG_PHOTO_BYTES + 1)],
      'huge.jpg',
      { type: 'image/jpeg' },
    );

    await expect(uploadCatalogPhotoToDropbox(svg, 'ATB-006')).rejects.toThrow(
      /PNG, JPG, or WebP/,
    );
    await expect(uploadCatalogPhotoToDropbox(empty, 'ATB-006')).rejects.toThrow(
      /empty/,
    );
    await expect(
      uploadCatalogPhotoToDropbox(oversized, 'ATB-006'),
    ).rejects.toThrow(/5 MB/);
    expect(fetchSpy).not.toHaveBeenCalled();
  });
});
