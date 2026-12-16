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

import {
  DRIVE_FILE_OAUTH_SCOPE,
  fetchWithFleetGoogleOAuth,
  GoogleOAuthPopupBlockedError,
  hasCachedFleetGoogleAccessToken,
  preloadGoogleGisScript,
  requestFleetGoogleAccessToken,
  resetFleetGoogleOAuthCacheForTesting,
  resolveFleetGoogleOAuthClientId,
  TOKEN_EXPIRY_BUFFER_MS,
} from './google_oauth';

type TokenCallback = (resp: {
  access_token?: string;
  expires_in?: string | number;
  error?: string;
}) => void;

interface GisConfig {
  callback: TokenCallback;
  error_callback?: (err: { type?: string }) => void;
}

function installGis(onRequest: (cfg: GisConfig) => void) {
  const initTokenClient = jest.fn((cfg: GisConfig) => ({
    requestAccessToken: () => onRequest(cfg),
  }));
  (self as unknown as { google?: unknown }).google = {
    accounts: { oauth2: { initTokenClient } },
  };
  return initTokenClient;
}

function setClientId(oauthClientId: string | undefined) {
  Object.defineProperty(self, 'SETTINGS', {
    configurable: true,
    value: {
      ...ORIGINAL_SETTINGS,
      fleetConsole: { ...ORIGINAL_SETTINGS.fleetConsole, oauthClientId },
    },
  });
}

const ORIGINAL_SETTINGS = SETTINGS;

describe('google_oauth', () => {
  beforeEach(() => {
    resetFleetGoogleOAuthCacheForTesting();
    setClientId('client-123.apps.googleusercontent.com');
  });

  afterEach(() => {
    resetFleetGoogleOAuthCacheForTesting();
    Object.defineProperty(self, 'SETTINGS', {
      configurable: true,
      value: ORIGINAL_SETTINGS,
    });
    delete (self as unknown as { google?: unknown }).google;
    document
      .querySelectorAll('script[src="https://accounts.google.com/gsi/client"]')
      .forEach((el) => el.remove());
    jest.restoreAllMocks();
  });

  it('reads the trimmed client ID and treats a missing one as unconfigured', async () => {
    setClientId('  trimmed-id  ');
    expect(resolveFleetGoogleOAuthClientId()).toBe('trimmed-id');

    setClientId(undefined);
    expect(resolveFleetGoogleOAuthClientId()).toBe('');
    await expect(requestFleetGoogleAccessToken()).rejects.toThrow(
      /not configured/,
    );
  });

  it('removes broken GIS script tags and retries after load or init errors', async () => {
    const selector = 'script[src="https://accounts.google.com/gsi/client"]';
    const first = preloadGoogleGisScript();
    document.querySelector<HTMLScriptElement>(selector)!.onerror!(
      new Event('error'),
    );
    await expect(first).rejects.toThrow(/Failed to load/);
    expect(document.querySelectorAll(selector)).toHaveLength(0);

    const second = preloadGoogleGisScript();
    document.querySelector<HTMLScriptElement>(selector)!.onload!(
      new Event('load'),
    );
    await expect(second).rejects.toThrow(/failed to initialize/);
    expect(document.querySelectorAll(selector)).toHaveLength(0);

    const third = preloadGoogleGisScript();
    installGis(() => {});
    document.querySelector<HTMLScriptElement>(selector)!.onload!(
      new Event('load'),
    );
    await expect(third).resolves.toBeUndefined();
  });

  it('requests a google.com token once and reuses it until near expiry', async () => {
    let nowMs = 1_000_000;
    jest.spyOn(Date, 'now').mockImplementation(() => nowMs);
    let seq = 0;
    const initTokenClient = installGis((cfg) =>
      cfg.callback({ access_token: `tok-${++seq}`, expires_in: '1800' }),
    );

    expect(hasCachedFleetGoogleAccessToken()).toBe(false);
    await expect(requestFleetGoogleAccessToken()).resolves.toBe('tok-1');
    expect(hasCachedFleetGoogleAccessToken()).toBe(true);
    expect(initTokenClient).toHaveBeenCalledWith(
      expect.objectContaining({
        client_id: 'client-123.apps.googleusercontent.com',
        scope: DRIVE_FILE_OAUTH_SCOPE,
        hd: 'google.com',
      }),
    );

    nowMs += 1_800_000 - TOKEN_EXPIRY_BUFFER_MS - 1000;
    expect(hasCachedFleetGoogleAccessToken()).toBe(true);
    await expect(requestFleetGoogleAccessToken()).resolves.toBe('tok-1');

    nowMs += 2000;
    expect(hasCachedFleetGoogleAccessToken()).toBe(false);
    await expect(requestFleetGoogleAccessToken()).resolves.toBe('tok-2');
    await expect(
      requestFleetGoogleAccessToken({ forceRefresh: true }),
    ).resolves.toBe('tok-3');
  });

  it('deduplicates concurrent token requests across GIS script loading', async () => {
    const selector = 'script[src="https://accounts.google.com/gsi/client"]';
    const first = requestFleetGoogleAccessToken();
    const second = requestFleetGoogleAccessToken();

    const initTokenClient = installGis((cfg) =>
      cfg.callback({ access_token: 'shared-tok', expires_in: '1800' }),
    );
    document.querySelector<HTMLScriptElement>(selector)!.onload!(
      new Event('load'),
    );

    await expect(Promise.all([first, second])).resolves.toEqual([
      'shared-tok',
      'shared-tok',
    ]);
    expect(initTokenClient).toHaveBeenCalledTimes(1);
  });

  it('rejects when the user closes or blocks the sign-in pop-up', async () => {
    installGis((cfg) => cfg.error_callback?.({ type: 'popup_failed_to_open' }));
    await expect(requestFleetGoogleAccessToken()).rejects.toThrow(
      GoogleOAuthPopupBlockedError,
    );

    installGis((cfg) => cfg.callback({ error: 'access_denied' }));
    await expect(requestFleetGoogleAccessToken()).rejects.toThrow(
      'access_denied',
    );
  });

  it('requests a token synchronously when GIS is already preloaded', async () => {
    let promptedSynchronously = false;
    installGis((cfg) => {
      promptedSynchronously = true;
      cfg.callback({ access_token: 'sync-tok' });
    });

    const tokenPromise = requestFleetGoogleAccessToken();
    expect(promptedSynchronously).toBe(true);
    await expect(tokenPromise).resolves.toBe('sync-tok');
  });

  it('retries a 401 once with a fresh token without changing caller headers', async () => {
    let seq = 0;
    installGis((cfg) => cfg.callback({ access_token: `tok-${++seq}` }));
    const fetchSpy = jest
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce({ ok: false, status: 401 } as Response)
      .mockResolvedValueOnce({ ok: true, status: 200 } as Response);
    const callerHeaders = new Headers({ 'X-Custom': '1' });

    const res = await fetchWithFleetGoogleOAuth('https://example.test/api', {
      headers: callerHeaders,
    });

    expect(res.ok).toBe(true);
    const retryHeaders = fetchSpy.mock.calls[1][1]?.headers as Headers;
    expect(retryHeaders.get('Authorization')).toBe('Bearer tok-2');
    expect(retryHeaders.get('X-Custom')).toBe('1');
    expect(callerHeaders.has('Authorization')).toBe(false);
  });

  it('throws the Google API error message for other failures', async () => {
    installGis((cfg) => cfg.callback({ access_token: 'tok' }));
    jest.spyOn(globalThis, 'fetch').mockResolvedValueOnce({
      ok: false,
      status: 403,
      json: async () => ({ error: { message: 'Access denied by policy' } }),
    } as Response);

    await expect(
      fetchWithFleetGoogleOAuth('https://example.test/api'),
    ).rejects.toThrow('Google API request failed: Access denied by policy');
  });
});
