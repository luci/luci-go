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

import { createStaticTrustedURL } from '@/generic_libs/tools/utils';

export const DRIVE_FILE_OAUTH_SCOPE =
  'https://www.googleapis.com/auth/drive.file';
export const TOKEN_EXPIRY_BUFFER_MS = 120_000;

const GIS_SCRIPT_URL = 'https://accounts.google.com/gsi/client' as const;
const DEFAULT_TTL_SEC = 3600;

export class GoogleOAuthPopupBlockedError extends Error {
  constructor(message = 'Sign-in pop-up was blocked.') {
    super(message);
    this.name = 'GoogleOAuthPopupBlockedError';
  }
}

// Subset of the official @types/google.accounts token client types.
interface GisTokenResponse {
  readonly access_token?: string;
  readonly expires_in?: string | number;
  readonly error?: string;
  readonly error_description?: string;
}
interface GisOAuth2 {
  initTokenClient(config: {
    readonly client_id: string;
    readonly scope: string;
    readonly hd?: string;
    readonly callback: (resp: GisTokenResponse) => void;
    readonly error_callback?: (err: { readonly type?: string }) => void;
  }): { requestAccessToken(): void };
}

let cachedToken: { token: string; expiresAtMs: number } | null = null;
let gisScriptPromise: Promise<void> | null = null;
let gisScriptUrl: ReturnType<typeof createStaticTrustedURL> | null = null;
let inFlightTokenPromise: Promise<string> | null = null;

function getGisOAuth2(): GisOAuth2 | undefined {
  return (self as unknown as { google?: { accounts?: { oauth2?: GisOAuth2 } } })
    .google?.accounts?.oauth2;
}

export function resolveFleetGoogleOAuthClientId(): string {
  return SETTINGS.fleetConsole?.oauthClientId?.trim() ?? '';
}

export function resetFleetGoogleOAuthCacheForTesting(): void {
  cachedToken = null;
  gisScriptPromise = null;
  inFlightTokenPromise = null;
}

/** Loads Google Identity Services once; a failed load can be retried. */
export function preloadGoogleGisScript(): Promise<void> {
  if (getGisOAuth2()) return Promise.resolve();
  gisScriptPromise ??= new Promise<void>((resolve, reject) => {
    gisScriptUrl ??= createStaticTrustedURL(
      'luci-ui-fleet-google-gis',
      GIS_SCRIPT_URL,
    );
    const script = document.createElement('script');
    script.async = true;
    (script as unknown as { src: unknown }).src = gisScriptUrl;
    const fail = (msg: string) => {
      script.remove();
      reject(new Error(msg));
    };
    script.onload = () =>
      getGisOAuth2() ? resolve() : fail('Google sign-in failed to initialize.');
    script.onerror = () => fail('Failed to load Google sign-in.');
    document.head.appendChild(script);
  }).catch((err) => {
    gisScriptPromise = null;
    throw err;
  });
  return gisScriptPromise;
}

function promptForToken(clientId: string): Promise<string> {
  const oauth2 = getGisOAuth2();
  if (!oauth2) {
    return Promise.reject(new Error('Google sign-in is unavailable.'));
  }
  return new Promise<string>((resolve, reject) => {
    oauth2
      .initTokenClient({
        client_id: clientId,
        scope: DRIVE_FILE_OAUTH_SCOPE,
        hd: 'google.com',
        callback: (resp) => {
          if (!resp.access_token) {
            const msg = resp.error_description || resp.error;
            reject(new Error(msg || 'Google sign-in was declined.'));
            return;
          }
          const ttlSec = Number(resp.expires_in) || DEFAULT_TTL_SEC;
          cachedToken = {
            token: resp.access_token,
            expiresAtMs: Date.now() + ttlSec * 1000,
          };
          resolve(resp.access_token);
        },
        error_callback: (err) => {
          reject(
            err?.type === 'popup_failed_to_open'
              ? new GoogleOAuthPopupBlockedError()
              : new Error('Google sign-in was cancelled.'),
          );
        },
      })
      .requestAccessToken();
  });
}

export function hasCachedFleetGoogleAccessToken(): boolean {
  return Boolean(
    cachedToken &&
      cachedToken.expiresAtMs > Date.now() + TOKEN_EXPIRY_BUFFER_MS,
  );
}

/** Returns a cached or freshly prompted Drive access token for the user. */
export function requestFleetGoogleAccessToken(
  options: { readonly forceRefresh?: boolean } = {},
): Promise<string> {
  if (options.forceRefresh) cachedToken = null;
  if (hasCachedFleetGoogleAccessToken() && cachedToken) {
    return Promise.resolve(cachedToken.token);
  }
  if (inFlightTokenPromise) return inFlightTokenPromise;

  const clientId = resolveFleetGoogleOAuthClientId();
  if (!clientId) {
    return Promise.reject(
      new Error('Google sign-in is not configured for this environment.'),
    );
  }
  const p: Promise<string> = (
    getGisOAuth2()
      ? promptForToken(clientId)
      : preloadGoogleGisScript().then(() => promptForToken(clientId))
  ).finally(() => {
    if (inFlightTokenPromise === p) inFlightTokenPromise = null;
  });
  inFlightTokenPromise = p;
  return p;
}

/**
 * Calls a Google API with the user's Drive token, refreshing the token once if
 * Google returns 401.
 */
export async function fetchWithFleetGoogleOAuth(
  url: string,
  init: RequestInit = {},
): Promise<Response> {
  const send = async (forceRefresh: boolean) => {
    const headers = new Headers(init.headers);
    const token = await requestFleetGoogleAccessToken({ forceRefresh });
    headers.set('Authorization', `Bearer ${token}`);
    return fetch(url, { ...init, headers });
  };
  let res = await send(false);
  if (res.status === 401) res = await send(true);
  if (res.ok) return res;

  const body = (await res.json().catch(() => null)) as {
    error?: { message?: string };
  } | null;
  throw new Error(
    `Google API request failed: ${body?.error?.message || `HTTP ${res.status}`}`,
  );
}
