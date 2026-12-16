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

import { render, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import { ANONYMOUS_IDENTITY, type AuthState } from '@/common/api/auth_state';
import * as googleOAuth from '@/fleet/utils/google_oauth';
import * as googleSheetsExport from '@/fleet/utils/google_sheets_export';
import { FakeAuthStateProvider } from '@/testing_tools/fakes/fake_auth_state_provider';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { FleetCSVExportButton } from './fleet_csv_export_button';

const GOOGLER_AUTH: AuthState = {
  identity: 'user:alice@google.com',
  email: 'alice@google.com',
};

const NON_GOOGLER_AUTH: AuthState = {
  identity: 'user:partner@example.com',
  email: 'partner@example.com',
};

const ANON_AUTH: AuthState = {
  identity: ANONYMOUS_IDENTITY,
};

function makeFakeTable(
  rowSelection: Record<string, boolean> = {},
  rows: Array<{ id: string }> = [{ id: 'dut-1' }, { id: 'dut-2' }],
) {
  return {
    getVisibleLeafColumns: () => [{ id: 'id', columnDef: { header: 'ID' } }],
    getRowModel: () => ({ rows }),
    getState: () => ({ rowSelection }),
  } as unknown as Parameters<typeof FleetCSVExportButton>[0]['table'];
}

function renderExportButton({
  auth = NON_GOOGLER_AUTH,
  rowSelection = {},
  rows = [{ id: 'dut-1' }, { id: 'dut-2' }],
  onExport = jest.fn().mockResolvedValue({ csvData: 'id,name\n1,foo' }),
}: {
  auth?: AuthState;
  rowSelection?: Record<string, boolean>;
  rows?: Array<{ id: string }>;
  onExport?: jest.Mock;
} = {}) {
  return {
    onExport,
    ...render(
      <FakeContextProvider>
        <FakeAuthStateProvider value={auth}>
          <FleetCSVExportButton
            table={makeFakeTable(rowSelection, rows)}
            filter="state:ready"
            fileName="fleet_console_chromeos_devices"
            onExport={onExport}
          />
        </FakeAuthStateProvider>
      </FakeContextProvider>,
    ),
  };
}

describe('FleetCSVExportButton', () => {
  beforeEach(() => {
    jest
      .spyOn(googleOAuth, 'hasCachedFleetGoogleAccessToken')
      .mockReturnValue(false);
    jest
      .spyOn(googleOAuth, 'preloadGoogleGisScript')
      .mockResolvedValue(undefined);
    jest
      .spyOn(googleOAuth, 'resolveFleetGoogleOAuthClientId')
      .mockReturnValue('test-client-id.apps.googleusercontent.com');
  });

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('hides Google Sheets options for non-Googlers and exports all CSV rows', async () => {
    const { onExport } = renderExportButton({ auth: NON_GOOGLER_AUTH });

    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    expect(screen.queryByText('Google Sheets')).not.toBeInTheDocument();
    await userEvent.click(
      await screen.findByRole('menuitem', { name: 'All matching rows (CSV)' }),
    );

    expect(onExport).toHaveBeenCalledWith(
      [{ name: 'id', displayName: 'ID' }],
      'state:ready',
      undefined,
    );
  });

  it('hides Google Sheets options for anonymous users', async () => {
    renderExportButton({ auth: ANON_AUTH });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));

    expect(screen.queryByText('Google Sheets')).not.toBeInTheDocument();
    expect(
      await screen.findByRole('menuitem', { name: 'All matching rows (CSV)' }),
    ).toBeVisible();
    expect(
      screen.getByRole('menuitem', { name: 'Current page (2) (CSV)' }),
    ).toBeVisible();
  });

  it('exports current page as CSV', async () => {
    const { onExport } = renderExportButton({ auth: NON_GOOGLER_AUTH });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    await userEvent.click(
      await screen.findByRole('menuitem', { name: 'Current page (2) (CSV)' }),
    );
    expect(onExport).toHaveBeenCalledWith(
      [{ name: 'id', displayName: 'ID' }],
      'state:ready',
      ['dut-1', 'dut-2'],
    );
  });

  it('disables Current page export when the page has no rows', async () => {
    renderExportButton({ auth: NON_GOOGLER_AUTH, rows: [] });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));

    expect(
      await screen.findByRole('menuitem', { name: 'Current page (CSV)' }),
    ).toHaveAttribute('aria-disabled', 'true');
  });

  it('exports selected rows as CSV when rows are checked', async () => {
    const { onExport } = renderExportButton({
      auth: NON_GOOGLER_AUTH,
      rowSelection: { 'dut-1': true },
    });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    await userEvent.click(
      await screen.findByRole('menuitem', { name: 'Selected rows (1) (CSV)' }),
    );
    expect(onExport).toHaveBeenCalledWith(
      [{ name: 'id', displayName: 'ID' }],
      'state:ready',
      ['dut-1'],
    );
  });

  it('shows grouped Google Sheets and CSV sections for Googlers, opens Sheet, and clears opener', async () => {
    const tokenSpy = jest
      .spyOn(googleOAuth, 'requestFleetGoogleAccessToken')
      .mockResolvedValue('tok-123');
    const uploadSpy = jest
      .spyOn(googleSheetsExport, 'uploadCsvToGoogleSheets')
      .mockResolvedValue(
        'https://docs.google.com/spreadsheets/d/sheet-abc/edit',
      );
    const openedTab = { opener: window } as unknown as Window;
    const openSpy = jest.spyOn(window, 'open').mockReturnValue(openedTab);

    const { onExport } = renderExportButton({ auth: GOOGLER_AUTH });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));

    expect(await screen.findByText('Google Sheets')).toBeVisible();
    expect(screen.getByText('CSV')).toBeVisible();

    const sheetsAllItem = screen.getByRole('menuitem', {
      name: 'All matching rows (Google Sheets)',
    });
    expect(
      screen.getByRole('menuitem', { name: 'All matching rows (CSV)' }),
    ).toBeVisible();
    expect(
      screen.getByRole('menuitem', {
        name: 'Current page (2) (Google Sheets)',
      }),
    ).toBeVisible();
    expect(
      screen.getByRole('menuitem', { name: 'Current page (2) (CSV)' }),
    ).toBeVisible();
    await userEvent.click(sheetsAllItem);

    await waitFor(() => {
      expect(tokenSpy).toHaveBeenCalledTimes(1);
      expect(onExport).toHaveBeenCalledWith(
        [{ name: 'id', displayName: 'ID' }],
        'state:ready',
        undefined,
      );
      expect(uploadSpy).toHaveBeenCalledWith(
        'id,name\n1,foo',
        expect.stringMatching(/^Fleet Console ChromeOS devices - /),
      );
      expect(openSpy).toHaveBeenCalledWith(
        'https://docs.google.com/spreadsheets/d/sheet-abc/edit',
        '_blank',
      );
    });
    expect(openedTab.opener).toBeNull();
    expect(await screen.findByText('Google Sheet created.')).toBeVisible();
    expect(screen.getByRole('link', { name: /open sheet/i })).toHaveAttribute(
      'href',
      'https://docs.google.com/spreadsheets/d/sheet-abc/edit',
    );
  });

  it('pre-opens a tab synchronously when an OAuth token is cached and navigates it after upload', async () => {
    jest
      .spyOn(googleOAuth, 'hasCachedFleetGoogleAccessToken')
      .mockReturnValue(true);
    jest
      .spyOn(googleOAuth, 'requestFleetGoogleAccessToken')
      .mockResolvedValue('cached-tok');
    const replace = jest.fn();
    const pendingTab = {
      document: document.implementation.createHTMLDocument(''),
      location: { replace },
      opener: window,
      closed: false,
      close: jest.fn(),
    } as unknown as Window;
    const openSpy = jest.spyOn(window, 'open').mockReturnValue(pendingTab);

    let resolveExport!: (val: { csvData: string }) => void;
    const onExport = jest.fn(
      () =>
        new Promise<{ csvData: string }>((resolve) => {
          resolveExport = resolve;
        }),
    );
    jest
      .spyOn(googleSheetsExport, 'uploadCsvToGoogleSheets')
      .mockResolvedValue(
        'https://docs.google.com/spreadsheets/d/sheet-cached/edit',
      );

    renderExportButton({ auth: GOOGLER_AUTH, onExport });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    await userEvent.click(
      await screen.findByRole('menuitem', {
        name: 'All matching rows (Google Sheets)',
      }),
    );

    // Tab must be opened synchronously before the async export completes.
    expect(openSpy).toHaveBeenCalledWith('', '_blank');
    expect(replace).not.toHaveBeenCalled();

    resolveExport({ csvData: 'id,name\n1,foo' });
    await waitFor(() => {
      expect(replace).toHaveBeenCalledWith(
        'https://docs.google.com/spreadsheets/d/sheet-cached/edit',
      );
    });
    expect(pendingTab.opener).toBeNull();
    expect(pendingTab.close).not.toHaveBeenCalled();
    expect(await screen.findByText('Google Sheet created.')).toBeVisible();
  });

  it('closes the pre-opened tab if cached-token Sheets export fails', async () => {
    jest
      .spyOn(googleOAuth, 'hasCachedFleetGoogleAccessToken')
      .mockReturnValue(true);
    jest
      .spyOn(googleOAuth, 'requestFleetGoogleAccessToken')
      .mockResolvedValue('cached-tok');
    const close = jest.fn();
    const pendingTab = {
      document: document.implementation.createHTMLDocument(''),
      location: { replace: jest.fn() },
      opener: window,
      closed: false,
      close,
    } as unknown as Window;
    jest.spyOn(window, 'open').mockReturnValue(pendingTab);
    jest
      .spyOn(googleSheetsExport, 'uploadCsvToGoogleSheets')
      .mockRejectedValue(new Error('Google API request failed: HTTP 403'));

    renderExportButton({ auth: GOOGLER_AUTH });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    await userEvent.click(
      await screen.findByRole('menuitem', {
        name: 'All matching rows (Google Sheets)',
      }),
    );

    expect(
      await screen.findByText(/Check Context-Aware Access/i),
    ).toBeVisible();
    expect(close).toHaveBeenCalledTimes(1);
  });

  it('shows a calm ready toast with Open Sheet action when browser blocks auto-opening and dismisses on click', async () => {
    jest
      .spyOn(googleOAuth, 'requestFleetGoogleAccessToken')
      .mockResolvedValue('tok-123');
    jest
      .spyOn(googleSheetsExport, 'uploadCsvToGoogleSheets')
      .mockResolvedValue(
        'https://docs.google.com/spreadsheets/d/sheet-xyz/edit',
      );
    jest.spyOn(window, 'open').mockReturnValue(null);

    renderExportButton({
      auth: GOOGLER_AUTH,
      rowSelection: { 'dut-1': true },
    });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    await userEvent.click(
      await screen.findByRole('menuitem', {
        name: 'Selected rows (1) (Google Sheets)',
      }),
    );

    expect(await screen.findByText('Google Sheet ready.')).toBeVisible();
    const openLink = screen.getByRole('link', { name: /open sheet/i });
    expect(openLink).toHaveAttribute(
      'href',
      'https://docs.google.com/spreadsheets/d/sheet-xyz/edit',
    );
    await userEvent.click(openLink);
    await waitFor(() => {
      expect(screen.queryByText('Google Sheet ready.')).not.toBeInTheDocument();
    });
  });

  it('closes a prior ready toast when a follow-up CSV export starts', async () => {
    jest
      .spyOn(googleOAuth, 'requestFleetGoogleAccessToken')
      .mockResolvedValue('tok-123');
    jest
      .spyOn(googleSheetsExport, 'uploadCsvToGoogleSheets')
      .mockResolvedValue(
        'https://docs.google.com/spreadsheets/d/sheet-prev/edit',
      );
    jest.spyOn(window, 'open').mockReturnValue(null);

    renderExportButton({ auth: GOOGLER_AUTH });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    await userEvent.click(
      await screen.findByRole('menuitem', {
        name: 'All matching rows (Google Sheets)',
      }),
    );
    expect(await screen.findByText('Google Sheet ready.')).toBeVisible();

    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    await userEvent.click(
      await screen.findByRole('menuitem', { name: 'All matching rows (CSV)' }),
    );
    await waitFor(() => {
      expect(screen.queryByText('Google Sheet ready.')).not.toBeInTheDocument();
    });
  });

  it('avoids triggering Chrome pop-up blocking on first export after OAuth consumes user activation', async () => {
    jest
      .spyOn(googleOAuth, 'requestFleetGoogleAccessToken')
      .mockResolvedValue('tok-fresh');
    jest
      .spyOn(googleSheetsExport, 'uploadCsvToGoogleSheets')
      .mockResolvedValue(
        'https://docs.google.com/spreadsheets/d/sheet-first/edit',
      );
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
      renderExportButton({ auth: GOOGLER_AUTH });
      await userEvent.click(screen.getByRole('button', { name: /export/i }));
      await userEvent.click(
        await screen.findByRole('menuitem', {
          name: 'All matching rows (Google Sheets)',
        }),
      );

      expect(await screen.findByText('Google Sheet ready.')).toBeVisible();
      expect(screen.getByRole('link', { name: /open sheet/i })).toHaveAttribute(
        'href',
        'https://docs.google.com/spreadsheets/d/sheet-first/edit',
      );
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

  it('shows calm info feedback without fetching rows when user cancels sign-in', async () => {
    jest
      .spyOn(googleOAuth, 'requestFleetGoogleAccessToken')
      .mockRejectedValue(new Error('Google sign-in was cancelled.'));

    const { onExport } = renderExportButton({ auth: GOOGLER_AUTH });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    await userEvent.click(
      await screen.findByRole('menuitem', {
        name: 'All matching rows (Google Sheets)',
      }),
    );

    expect(
      await screen.findByText(
        'Google Sheets export cancelled. Sign in to save to Drive.',
      ),
    ).toBeVisible();
    expect(onExport).not.toHaveBeenCalled();
  });

  it('surfaces pop-up blocked OAuth guidance in the snackbar', async () => {
    jest
      .spyOn(googleOAuth, 'requestFleetGoogleAccessToken')
      .mockRejectedValue(new googleOAuth.GoogleOAuthPopupBlockedError());

    const { onExport } = renderExportButton({ auth: GOOGLER_AUTH });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    await userEvent.click(
      await screen.findByRole('menuitem', {
        name: 'All matching rows (Google Sheets)',
      }),
    );

    expect(await screen.findByText(/Sign-in pop-up blocked/i)).toBeVisible();
    expect(onExport).not.toHaveBeenCalled();
  });

  it('surfaces 403 CAA guidance when Drive denies access', async () => {
    jest
      .spyOn(googleOAuth, 'requestFleetGoogleAccessToken')
      .mockResolvedValue('tok-123');
    jest
      .spyOn(googleSheetsExport, 'uploadCsvToGoogleSheets')
      .mockRejectedValue(new Error('Google API request failed: HTTP 403'));

    renderExportButton({ auth: GOOGLER_AUTH });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    await userEvent.click(
      await screen.findByRole('menuitem', {
        name: 'All matching rows (Google Sheets)',
      }),
    );

    expect(
      await screen.findByText(/Check Context-Aware Access/i),
    ).toBeVisible();
  });

  it('shows info feedback without uploading when export returns empty CSV', async () => {
    jest
      .spyOn(googleOAuth, 'requestFleetGoogleAccessToken')
      .mockResolvedValue('tok-123');
    const uploadSpy = jest.spyOn(googleSheetsExport, 'uploadCsvToGoogleSheets');
    const onExport = jest.fn().mockResolvedValue({ csvData: '   ' });

    renderExportButton({ auth: GOOGLER_AUTH, onExport });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    await userEvent.click(
      await screen.findByRole('menuitem', {
        name: 'All matching rows (Google Sheets)',
      }),
    );

    expect(await screen.findByText('No rows to export.')).toBeVisible();
    expect(uploadSpy).not.toHaveBeenCalled();
  });

  it('shows the 5 MB limit guidance directly without double-wrapping', async () => {
    jest
      .spyOn(googleOAuth, 'requestFleetGoogleAccessToken')
      .mockResolvedValue('tok-123');
    jest
      .spyOn(googleSheetsExport, 'uploadCsvToGoogleSheets')
      .mockRejectedValue(
        new googleSheetsExport.GoogleSheetsExportError(
          'too_large',
          'Export exceeds the 5 MB Google Sheets limit. Narrow your filters or download as CSV.',
        ),
      );

    renderExportButton({ auth: GOOGLER_AUTH });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    await userEvent.click(
      await screen.findByRole('menuitem', {
        name: 'All matching rows (Google Sheets)',
      }),
    );

    expect(
      await screen.findByText(
        'Export exceeds the 5 MB Google Sheets limit. Narrow your filters or download as CSV.',
      ),
    ).toBeVisible();
  });

  it('hides Google Sheets when OAuth client ID is not configured for the host', async () => {
    jest
      .spyOn(googleOAuth, 'resolveFleetGoogleOAuthClientId')
      .mockReturnValue('');

    renderExportButton({ auth: GOOGLER_AUTH });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));

    expect(screen.queryByText('Google Sheets')).not.toBeInTheDocument();
    expect(
      await screen.findByRole('menuitem', { name: 'All matching rows (CSV)' }),
    ).toBeVisible();
  });

  it('handles CSV export errors gracefully', async () => {
    const onExport = jest.fn().mockRejectedValue(new Error('API Error'));
    jest.spyOn(console, 'error').mockImplementation(() => {});

    renderExportButton({ auth: NON_GOOGLER_AUTH, onExport });
    await userEvent.click(screen.getByRole('button', { name: /export/i }));
    await userEvent.click(
      await screen.findByRole('menuitem', { name: 'All matching rows (CSV)' }),
    );

    expect(await screen.findByText(/Export failed:.*API Error/i)).toBeVisible();
  });
});
