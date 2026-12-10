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

import { fetchWithFleetGoogleOAuth } from '@/fleet/utils/google_oauth';

export const CATALOG_DRIVE_DROPBOX_FOLDER_ID =
  '1NLvK8j2ZcOIdl3U9Ye1YO6LCVUMP9Jo0';
// Drive uploadType=multipart enforces a 5 MB payload cap.
export const MAX_CATALOG_PHOTO_BYTES = 5 * 1024 * 1024;
const DRIVE_UPLOAD_URL =
  'https://www.googleapis.com/upload/drive/v3/files?uploadType=multipart&supportsAllDrives=true&fields=id';
// The catalog sync converts these to WebP and resizes them.
const EXTENSION_BY_MIME: Readonly<Record<string, string>> = {
  'image/png': 'png',
  'image/jpeg': 'jpg',
  'image/webp': 'webp',
};

/**
 * Uploads a photo to the catalog Drive Drop-Box as `staged-<ID>-<random>` and
 * returns its Drive URL. The sync ignores staged files until a saved catalog
 * edit references them.
 */
export async function uploadCatalogPhotoToDropbox(
  file: File,
  productCatalogId: string,
): Promise<string> {
  const ext = EXTENSION_BY_MIME[file.type];
  if (!ext) throw new Error('Select a PNG, JPG, or WebP image.');
  if (file.size === 0) throw new Error('Selected image file is empty.');
  if (file.size > MAX_CATALOG_PHOTO_BYTES) {
    throw new Error('Select an image smaller than 5 MB.');
  }

  const suffix = crypto.randomUUID().slice(0, 8);
  const boundary = `fcon-catalog-${suffix}`;
  const metadata = JSON.stringify({
    name: `staged-${productCatalogId}-${suffix}.${ext}`,
    parents: [CATALOG_DRIVE_DROPBOX_FOLDER_ID],
  });
  const body = new Blob(
    [
      `--${boundary}\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n`,
      metadata,
      `\r\n--${boundary}\r\nContent-Type: ${file.type}\r\n\r\n`,
      file,
      `\r\n--${boundary}--`,
    ],
    { type: `multipart/related; boundary=${boundary}` },
  );

  const res = await fetchWithFleetGoogleOAuth(DRIVE_UPLOAD_URL, {
    method: 'POST',
    body,
  });
  const data: unknown = await res.json();
  const id =
    typeof data === 'object' &&
    data !== null &&
    'id' in data &&
    typeof data.id === 'string'
      ? data.id
      : undefined;
  if (!id) throw new Error('Drive upload returned no file ID.');
  return `https://drive.google.com/file/d/${id}/view`;
}
