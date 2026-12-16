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

import { GrpcError, RpcCode } from '@chopsui/prpc-client';

import * as googleOAuth from '@/fleet/utils/google_oauth';

import {
  closePendingGoogleSheetTab,
  describeSheetsExportError,
  formatGoogleSheetTitle,
  GoogleSheetsExportError,
  MAX_GOOGLE_SHEETS_CSV_BYTES,
  navigateGoogleSheetTab,
  openPendingGoogleSheetTab,
  uploadCsvToGoogleSheets,
} from './google_sheets_export';

function readBlob(blob: Blob): Promise<string> {
  return new Promise((resolve) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result ?? ''));
    reader.readAsText(blob);
  });
}

describe('google_sheets_export', () => {
  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('formats human-readable Google Sheet titles with local timestamp', () => {
    const fixedDate = new Date(2026, 10, 18, 9, 5);
    expect(
      formatGoogleSheetTitle('fleet_console_chromeos_devices', 0, fixedDate),
    ).toBe('Fleet Console ChromeOS devices - 2026-11-18 09:05');
    expect(
      formatGoogleSheetTitle('fleet_console_android_devices', 3, fixedDate),
    ).toBe('Fleet Console Android devices (3 selected) - 2026-11-18 09:05');
    expect(formatGoogleSheetTitle('   ', 0, fixedDate)).toBe(
      'Fleet Console export - 2026-11-18 09:05',
    );
  });

  it('uploads CSV as a multipart converted Google Sheet and returns webViewLink', async () => {
    const fetchSpy = jest
      .spyOn(googleOAuth, 'fetchWithFleetGoogleOAuth')
      .mockResolvedValue(
        new Response(
          JSON.stringify({
            id: 'sheet-123',
            webViewLink:
              'https://docs.google.com/spreadsheets/d/sheet-123/edit',
          }),
        ),
      );

    const url = await uploadCsvToGoogleSheets(
      'id,state\ndut-1,ready',
      'Fleet Console ChromeOS devices - 2026-11-18 09:05',
    );

    expect(url).toBe('https://docs.google.com/spreadsheets/d/sheet-123/edit');
    const [reqUrl, init] = fetchSpy.mock.calls[0];
    expect(reqUrl).toContain(
      '/upload/drive/v3/files?uploadType=multipart&fields=id,webViewLink',
    );
    expect(init?.method).toBe('POST');
    expect(init?.body).toBeInstanceOf(Blob);
    if (!(init?.body instanceof Blob)) {
      throw new Error('Expected multipart Blob body');
    }
    const boundaryMatch = init.body.type.match(
      /^multipart\/related; boundary=(fcon-sheets-[0-9a-f-]+)$/,
    );
    expect(boundaryMatch).not.toBeNull();
    const boundary = boundaryMatch![1];
    const bodyText = await readBlob(init.body);
    expect(bodyText).toContain(
      '"mimeType":"application/vnd.google-apps.spreadsheet"',
    );
    expect(bodyText).toContain(
      `"name":"Fleet Console ChromeOS devices - 2026-11-18 09:05"`,
    );
    expect(bodyText).toContain(
      `\r\n--${boundary}\r\nContent-Type: text/csv; charset=UTF-8\r\n\r\nid,state\ndut-1,ready\r\n--${boundary}--`,
    );
  });

  it('falls back to spreadsheet ID when webViewLink is missing or non-Sheets', async () => {
    jest
      .spyOn(googleOAuth, 'fetchWithFleetGoogleOAuth')
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            id: 'sheet/abc',
            webViewLink: 'https://evil.example.com/phish',
          }),
        ),
      )
      .mockResolvedValueOnce(new Response(JSON.stringify({})));

    await expect(
      uploadCsvToGoogleSheets('id\ndut-1', 'Test Sheet'),
    ).resolves.toBe('https://docs.google.com/spreadsheets/d/sheet%2Fabc/edit');
    await expect(
      uploadCsvToGoogleSheets('id\ndut-1', 'Test Sheet'),
    ).rejects.toThrow(/No spreadsheet link/);
  });

  it('rejects empty or oversized multipart payloads before calling Drive', async () => {
    const fetchSpy = jest.spyOn(googleOAuth, 'fetchWithFleetGoogleOAuth');
    // Just under 5 MB raw CSV, but over 5 MB once multipart headers are added.
    const boundaryOverflowCsv = 'a'.repeat(MAX_GOOGLE_SHEETS_CSV_BYTES - 50);

    await expect(uploadCsvToGoogleSheets('   ', 'Empty')).rejects.toThrow(
      GoogleSheetsExportError,
    );
    await expect(
      uploadCsvToGoogleSheets(boundaryOverflowCsv, 'Too big'),
    ).rejects.toMatchObject({
      code: 'too_large',
      message: expect.stringMatching(/5 MB/),
    });
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it('classifies validation, popup-blocked, cancelled, 403 CAA, and generic errors cleanly', () => {
    expect(
      describeSheetsExportError(
        new GoogleSheetsExportError(
          'too_large',
          'Export exceeds the 5 MB Google Sheets limit. Narrow your filters or download as CSV.',
        ),
      ),
    ).toEqual({
      severity: 'warning',
      autoHideDuration: 8000,
      message:
        'Export exceeds the 5 MB Google Sheets limit. Narrow your filters or download as CSV.',
    });
    expect(
      describeSheetsExportError(new googleOAuth.GoogleOAuthPopupBlockedError()),
    ).toMatchObject({
      severity: 'warning',
      message: expect.stringMatching(/pop-up blocked/i),
    });
    expect(
      describeSheetsExportError(new Error('Google sign-in was cancelled.')),
    ).toMatchObject({
      severity: 'info',
      message: expect.stringMatching(/cancelled/i),
    });
    expect(
      describeSheetsExportError(
        new Error('Google API request failed: Insufficient Permission'),
      ),
    ).toMatchObject({
      severity: 'error',
      message: expect.stringMatching(/Context-Aware Access/i),
    });
    expect(describeSheetsExportError(new Error('Network down.'))).toMatchObject(
      {
        severity: 'error',
        message:
          "Couldn't create Google Sheet: Network down. Try again or export as CSV.",
      },
    );
  });

  it('formats GrpcError via getErrorMessage instead of OAuth/Drive regexes', () => {
    expect(
      describeSheetsExportError(
        new GrpcError(RpcCode.CANCELED, 'rpc cancelled'),
      ),
    ).toEqual({
      severity: 'error',
      autoHideDuration: 6000,
      message: 'The operation for Google Sheets export was cancelled.',
    });
    expect(
      describeSheetsExportError(
        new GrpcError(RpcCode.PERMISSION_DENIED, 'HTTP 403 access denied'),
      ),
    ).toEqual({
      severity: 'error',
      autoHideDuration: 6000,
      message: "You don't have permission to Google Sheets export.",
    });
    expect(
      describeSheetsExportError(
        new GrpcError(RpcCode.UNAVAILABLE, 'backend down'),
      ),
    ).toEqual({
      severity: 'error',
      autoHideDuration: 6000,
      message:
        'The service for Google Sheets export is currently unavailable. Please try again in a few moments.',
    });
  });

  it('opens a loading placeholder tab safely, navigates it, and detaches opener', () => {
    const fakeDoc = document.implementation.createHTMLDocument('');
    const replace = jest.fn();
    const close = jest.fn();
    const fakeTab = {
      document: fakeDoc,
      location: { replace },
      opener: window,
      closed: false,
      close,
    } as unknown as Window;
    const openSpy = jest.spyOn(window, 'open').mockReturnValue(fakeTab);

    const pending = openPendingGoogleSheetTab();
    expect(openSpy).toHaveBeenCalledWith('', '_blank');
    expect(pending).toBe(fakeTab);
    expect(fakeDoc.title).toBe('Creating Google Sheet...');
    expect(fakeDoc.body.textContent).toBe('Creating Google Sheet...');

    const sheetUrl = 'https://docs.google.com/spreadsheets/d/sheet-1/edit';
    expect(navigateGoogleSheetTab(pending, sheetUrl)).toBe(true);
    expect(replace).toHaveBeenCalledWith(sheetUrl);
    expect(fakeTab.opener).toBeNull();

    closePendingGoogleSheetTab(pending);
    expect(close).toHaveBeenCalledTimes(1);
  });

  it('returns false without reopening when user closed the pending tab', () => {
    const openSpy = jest.spyOn(window, 'open');
    const closedTab = {
      closed: true,
      location: { replace: jest.fn() },
      close: jest.fn(),
    } as unknown as Window;

    expect(
      navigateGoogleSheetTab(
        closedTab,
        'https://docs.google.com/spreadsheets/d/sheet-2/edit',
      ),
    ).toBe(false);
    expect(openSpy).not.toHaveBeenCalled();

    closePendingGoogleSheetTab(closedTab);
    expect(closedTab.close).not.toHaveBeenCalled();
  });

  it('returns false when navigating the pending tab throws', () => {
    const failingTab = {
      closed: false,
      opener: window,
      location: {
        replace: jest.fn(() => {
          throw new DOMException('Blocked cross-origin redirect');
        }),
      },
    } as unknown as Window;

    expect(
      navigateGoogleSheetTab(
        failingTab,
        'https://docs.google.com/spreadsheets/d/sheet-cross-origin/edit',
      ),
    ).toBe(false);
    expect(failingTab.opener).toBeNull();
  });

  it('skips window.open when no pending tab exists and user activation expired', () => {
    const openSpy = jest.spyOn(window, 'open');
    const originalDescriptor = Object.getOwnPropertyDescriptor(
      navigator,
      'userActivation',
    );
    Object.defineProperty(navigator, 'userActivation', {
      configurable: true,
      value: { isActive: false, hasBeenActive: true },
    });
    try {
      expect(
        navigateGoogleSheetTab(
          null,
          'https://docs.google.com/spreadsheets/d/sheet-3/edit',
        ),
      ).toBe(false);
      expect(openSpy).not.toHaveBeenCalled();
    } finally {
      if (originalDescriptor) {
        Object.defineProperty(navigator, 'userActivation', originalDescriptor);
      } else {
        delete (navigator as unknown as { userActivation?: unknown })
          .userActivation;
      }
    }
  });
});
