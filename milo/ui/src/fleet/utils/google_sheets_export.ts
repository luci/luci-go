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

import { GrpcError } from '@chopsui/prpc-client';

import { getErrorMessage } from '@/fleet/utils/errors';
import {
  fetchWithFleetGoogleOAuth,
  GoogleOAuthPopupBlockedError,
} from '@/fleet/utils/google_oauth';

// Drive uploadType=multipart enforces a 5 MB request-body cap.
export const MAX_GOOGLE_SHEETS_CSV_BYTES = 5 * 1024 * 1024;
const DRIVE_MULTIPART_UPLOAD_URL =
  'https://www.googleapis.com/upload/drive/v3/files?uploadType=multipart&fields=id,webViewLink';
const GOOGLE_SHEETS_MIME_TYPE = 'application/vnd.google-apps.spreadsheet';
const GOOGLE_SHEETS_URL_PREFIX = 'https://docs.google.com/spreadsheets/';

export class GoogleSheetsExportError extends Error {
  constructor(
    readonly code: 'empty' | 'too_large',
    message: string,
  ) {
    super(message);
    this.name = 'GoogleSheetsExportError';
  }
}

const TITLE_WORD_OVERRIDES: Readonly<Record<string, string>> = {
  android: 'Android',
  browser: 'Browser',
  chromeos: 'ChromeOS',
  console: 'Console',
  csv: 'CSV',
  dut: 'DUT',
  duts: 'DUTs',
  fleet: 'Fleet',
  id: 'ID',
  os: 'OS',
  pixel: 'Pixel',
};

export function formatGoogleSheetTitle(
  fileName: string,
  selectedCount = 0,
  now: Date = new Date(),
): string {
  const words = fileName
    .trim()
    .split(/[_\-\s]+/)
    .filter(Boolean)
    .map((raw, idx) => {
      const lower = raw.toLowerCase();
      return (
        TITLE_WORD_OVERRIDES[lower] ??
        (idx === 0 ? lower[0].toUpperCase() + lower.slice(1) : lower)
      );
    });
  const baseTitle = words.join(' ') || 'Fleet Console export';
  const scopeSuffix = selectedCount > 0 ? ` (${selectedCount} selected)` : '';
  const pad = (n: number) => String(n).padStart(2, '0');
  const stamp = `${now.getFullYear()}-${pad(now.getMonth() + 1)}-${pad(now.getDate())} ${pad(now.getHours())}:${pad(now.getMinutes())}`;
  return `${baseTitle}${scopeSuffix} - ${stamp}`;
}

/** Uploads CSV text to Google Drive as a converted Google Sheet and returns its URL. */
export async function uploadCsvToGoogleSheets(
  csvData: string,
  title: string,
): Promise<string> {
  if (!csvData.trim()) {
    throw new GoogleSheetsExportError('empty', 'No rows to export.');
  }
  const boundary = `fcon-sheets-${crypto.randomUUID()}`;
  const body = new Blob(
    [
      `--${boundary}\r\nContent-Type: application/json; charset=UTF-8\r\n\r\n`,
      JSON.stringify({ name: title, mimeType: GOOGLE_SHEETS_MIME_TYPE }),
      `\r\n--${boundary}\r\nContent-Type: text/csv; charset=UTF-8\r\n\r\n`,
      csvData,
      `\r\n--${boundary}--`,
    ],
    { type: `multipart/related; boundary=${boundary}` },
  );
  if (body.size > MAX_GOOGLE_SHEETS_CSV_BYTES) {
    throw new GoogleSheetsExportError(
      'too_large',
      'Export exceeds the 5 MB Google Sheets limit. Narrow your filters or download as CSV.',
    );
  }
  const response = await fetchWithFleetGoogleOAuth(DRIVE_MULTIPART_UPLOAD_URL, {
    method: 'POST',
    body,
  });
  const data: unknown = await response.json();
  const payload = (typeof data === 'object' && data !== null ? data : {}) as {
    id?: unknown;
    webViewLink?: unknown;
  };
  const webViewLink =
    typeof payload.webViewLink === 'string' ? payload.webViewLink.trim() : '';
  if (webViewLink.startsWith(GOOGLE_SHEETS_URL_PREFIX)) return webViewLink;
  const id = typeof payload.id === 'string' ? payload.id.trim() : '';
  if (id) return `${GOOGLE_SHEETS_URL_PREFIX}d/${encodeURIComponent(id)}/edit`;
  throw new Error('No spreadsheet link was returned.');
}

export interface SheetsExportErrorNotice {
  readonly message: string;
  readonly severity: 'info' | 'warning' | 'error';
  readonly autoHideDuration: number;
}

/** Synchronously opens a themed placeholder tab during a click gesture. */
export function openPendingGoogleSheetTab(): Window | null {
  const tab = window.open('', '_blank');
  if (!tab) return null;
  try {
    const doc = tab.document;
    doc.title = 'Creating Google Sheet...';
    if (doc.body) {
      const host = window.getComputedStyle(document.body);
      Object.assign(doc.body.style, {
        margin: '0',
        minHeight: '100vh',
        display: 'flex',
        alignItems: 'center',
        justifyContent: 'center',
        backgroundColor: host.backgroundColor,
        color: host.color,
        fontFamily: host.fontFamily,
      });
      const message = doc.createElement('p');
      message.textContent = 'Creating Google Sheet...';
      doc.body.appendChild(message);
    }
  } catch {
    // Ignore restricted or stub Window handles in tests and browsers.
  }
  return tab;
}

function detachOpener(tab: Window): void {
  try {
    tab.opener = null;
  } catch {
    // Ignore if cross-origin opener access is already severed.
  }
}

export function navigateGoogleSheetTab(
  pendingTab: Window | null,
  sheetUrl: string,
): boolean {
  if (pendingTab) {
    if (pendingTab.closed) return false;
    detachOpener(pendingTab);
    try {
      pendingTab.location.replace(sheetUrl);
      return true;
    } catch {
      return false;
    }
  }
  // Skip window.open once activation expires (e.g. after GIS OAuth).
  if (
    typeof navigator !== 'undefined' &&
    navigator.userActivation?.isActive === false
  ) {
    return false;
  }
  const openedTab = window.open(sheetUrl, '_blank');
  if (!openedTab) return false;
  detachOpener(openedTab);
  return true;
}

/** Closes a pre-opened loading tab when an export fails or produces no rows. */
export function closePendingGoogleSheetTab(pendingTab: Window | null): void {
  if (!pendingTab || pendingTab.closed) return;
  try {
    pendingTab.close();
  } catch {
    // Ignore if already closed.
  }
}

const makeNotice = (
  message: string,
  severity: SheetsExportErrorNotice['severity'],
  autoHideDuration = 6000,
): SheetsExportErrorNotice => ({ message, severity, autoHideDuration });

export function describeSheetsExportError(
  error: unknown,
): SheetsExportErrorNotice {
  if (error instanceof GoogleSheetsExportError) {
    const isEmpty = error.code === 'empty';
    return makeNotice(
      error.message,
      isEmpty ? 'info' : 'warning',
      isEmpty ? 4000 : 8000,
    );
  }
  if (error instanceof GoogleOAuthPopupBlockedError) {
    return makeNotice(
      'Sign-in pop-up blocked. Allow pop-ups for this site and try again.',
      'warning',
    );
  }
  if (error instanceof GrpcError) {
    return makeNotice(getErrorMessage(error, 'Google Sheets export'), 'error');
  }
  const msg = error instanceof Error ? error.message.trim() : '';
  if (/cancel|declined|access_denied/i.test(msg)) {
    return makeNotice(
      'Google Sheets export cancelled. Sign in to save to Drive.',
      'info',
      4000,
    );
  }
  if (
    /\b403\b|forbidden|policy|insufficient permission|access denied/i.test(msg)
  ) {
    return makeNotice(
      'Google Drive access denied (HTTP 403). Check Context-Aware Access or export as CSV.',
      'error',
      10000,
    );
  }
  const detail = msg || getErrorMessage(error, 'Google Sheets export');
  return makeNotice(
    `Couldn't create Google Sheet: ${detail.replace(/\.+$/, '')}. Try again or export as CSV.`,
    'error',
  );
}
