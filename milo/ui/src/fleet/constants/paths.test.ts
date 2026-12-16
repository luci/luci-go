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

import { Platform } from '../../proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import {
  VALID_PLATFORMS,
  generateAnotherPlatformCorrespondingURL,
  getCurrentFleetPathname,
  getCurrentFleetPathnameWithParams,
  isAdminTasksSupportedPlatform,
  isRepairsSupportedPlatform,
  platformFromURL,
  platformToURL,
} from './paths';

describe('generateAnotherPlatformCorrespondingURL', () => {
  const setUrl = (url: string) => {
    window.history.replaceState(null, '', url);
  };

  it('routes to device list when on a devices route', () => {
    setUrl('/ui/fleet/p/chromeos/devices');
    const result = generateAnotherPlatformCorrespondingURL(
      Platform.CHROMEOS,
      Platform.ANDROID,
    );
    expect(result).toBe('/ui/fleet/p/android/devices');
  });

  it('preserves repairs workforce route when switching between ChromeOS, Android, and Pixel if enabled', () => {
    setUrl('/ui/fleet/p/android/repairs/workforce');
    expect(
      generateAnotherPlatformCorrespondingURL(
        Platform.ANDROID,
        Platform.CHROMEOS,
      ),
    ).toBe('/ui/fleet/p/chromeos/repairs/workforce');
    expect(
      generateAnotherPlatformCorrespondingURL(
        Platform.ANDROID,
        Platform.PIXEL,
        { isAndroidWorkforceEnabled: true },
      ),
    ).toBe('/ui/fleet/p/pixel/repairs/workforce');

    setUrl('/ui/fleet/p/chromeos/repairs/workforce');
    expect(
      generateAnotherPlatformCorrespondingURL(
        Platform.CHROMEOS,
        Platform.ANDROID,
        { isAndroidWorkforceEnabled: true },
      ),
    ).toBe('/ui/fleet/p/android/repairs/workforce');
    expect(
      generateAnotherPlatformCorrespondingURL(
        Platform.CHROMEOS,
        Platform.CHROMIUM,
        { isAndroidWorkforceEnabled: true },
      ),
    ).toBe('/ui/fleet/p/chromium/repairs');
  });

  it('falls back to standard repairs for Android and Pixel when Android workforce flag is disabled', () => {
    setUrl('/ui/fleet/p/chromeos/repairs/workforce');
    expect(
      generateAnotherPlatformCorrespondingURL(
        Platform.CHROMEOS,
        Platform.ANDROID,
      ),
    ).toBe('/ui/fleet/p/android/repairs');
    expect(
      generateAnotherPlatformCorrespondingURL(
        Platform.CHROMEOS,
        Platform.PIXEL,
        { isAndroidWorkforceEnabled: false },
      ),
    ).toBe('/ui/fleet/p/pixel/repairs');
  });

  it('routes to standard repairs when on repairs route without workforce', () => {
    setUrl('/ui/fleet/p/chromeos/repairs');
    const result = generateAnotherPlatformCorrespondingURL(
      Platform.CHROMEOS,
      Platform.ANDROID,
    );
    expect(result).toBe('/ui/fleet/p/android/repairs');
  });

  it('routes to admin-tasks for ChromeOS and devices list for non-ChromeOS', () => {
    setUrl('/ui/fleet/p/android/admin-tasks');
    const crosResult = generateAnotherPlatformCorrespondingURL(
      Platform.ANDROID,
      Platform.CHROMEOS,
    );
    expect(crosResult).toBe('/ui/fleet/p/chromeos/admin-tasks');

    setUrl('/ui/fleet/p/chromeos/admin-tasks');
    const androidResult = generateAnotherPlatformCorrespondingURL(
      Platform.CHROMEOS,
      Platform.ANDROID,
    );
    expect(androidResult).toBe('/ui/fleet/p/android/devices');
  });

  it('handles subroutes with query parameters correctly', () => {
    setUrl('/ui/fleet/p/chromeos/admin-tasks?tab=recent');
    const androidResult = generateAnotherPlatformCorrespondingURL(
      Platform.CHROMEOS,
      Platform.ANDROID,
    );
    expect(androidResult).toBe('/ui/fleet/p/android/devices');
  });

  it('routes to health for ChromeOS and preserves health for Android/Pixel when flag enabled', () => {
    setUrl('/ui/fleet/p/android/health');
    expect(
      generateAnotherPlatformCorrespondingURL(
        Platform.ANDROID,
        Platform.CHROMEOS,
      ),
    ).toBe('/ui/fleet/p/chromeos/health');
    expect(
      generateAnotherPlatformCorrespondingURL(
        Platform.ANDROID,
        Platform.PIXEL,
        { isAndroidHealthEnabled: true },
      ),
    ).toBe('/ui/fleet/p/pixel/health');

    setUrl('/ui/fleet/p/chromeos/health');
    expect(
      generateAnotherPlatformCorrespondingURL(
        Platform.CHROMEOS,
        Platform.ANDROID,
      ),
    ).toBe('/ui/fleet/p/android/devices');
    expect(
      generateAnotherPlatformCorrespondingURL(
        Platform.CHROMEOS,
        Platform.ANDROID,
        { isAndroidHealthEnabled: true },
      ),
    ).toBe('/ui/fleet/p/android/health');
    expect(
      generateAnotherPlatformCorrespondingURL(
        Platform.CHROMEOS,
        Platform.CHROMIUM,
        { isAndroidHealthEnabled: true },
      ),
    ).toBe('/ui/fleet/p/chromium/devices');
  });

  it('falls back to replacing platform in pathname for unknown subroutes', () => {
    setUrl('/ui/fleet/p/chromeos/custom-view');
    const result = generateAnotherPlatformCorrespondingURL(
      Platform.CHROMEOS,
      Platform.ANDROID,
    );
    expect(result).toBe('/ui/fleet/p/android/custom-view');
  });

  it('platformToURL converts platform correctly', () => {
    expect(platformToURL(Platform.CHROMEOS)).toBe('chromeos');
    expect(platformToURL(Platform.ANDROID)).toBe('android');
    expect(platformToURL(Platform.CHROMIUM)).toBe('chromium');
    expect(platformToURL(Platform.PIXEL)).toBe('pixel');
  });

  it('platformFromURL round-trips valid platforms and rejects invalid ones', () => {
    for (const platform of VALID_PLATFORMS) {
      expect(platformFromURL(platformToURL(platform))).toBe(platform);
    }
    expect(platformFromURL('unspecified')).toBeUndefined();
    expect(platformFromURL('invalid')).toBeUndefined();
    expect(platformFromURL('')).toBeUndefined();
    expect(platformFromURL(null)).toBeUndefined();
    expect(platformFromURL(undefined)).toBeUndefined();
  });

  it('reports platform capability support for repairs and admin tasks', () => {
    expect(isRepairsSupportedPlatform(Platform.CHROMEOS)).toBe(true);
    expect(isRepairsSupportedPlatform(Platform.ANDROID)).toBe(true);
    expect(isRepairsSupportedPlatform(Platform.PIXEL)).toBe(true);
    expect(isRepairsSupportedPlatform(Platform.CHROMIUM)).toBe(false);
    expect(isRepairsSupportedPlatform(Platform.UNSPECIFIED)).toBe(false);

    expect(isAdminTasksSupportedPlatform(Platform.CHROMEOS)).toBe(true);
    expect(isAdminTasksSupportedPlatform(Platform.ANDROID)).toBe(false);
    expect(isAdminTasksSupportedPlatform(Platform.PIXEL)).toBe(false);
    expect(isAdminTasksSupportedPlatform(Platform.CHROMIUM)).toBe(false);
    expect(isAdminTasksSupportedPlatform(Platform.UNSPECIFIED)).toBe(false);
  });

  it('resolves hash-routed prototype URLs for platform switching and back-links', () => {
    setUrl(
      '/asset/7daae9f6-8f77-5f12-948f-85e8fbe051d6/#/ui/fleet/p/chromeos/health?filters=labels.%22label-board%22+%3D+%22brya%22',
    );
    expect(getCurrentFleetPathname()).toBe('/ui/fleet/p/chromeos/health');
    expect(getCurrentFleetPathnameWithParams()).toBe(
      '/ui/fleet/p/chromeos/health?filters=labels.%22label-board%22+%3D+%22brya%22',
    );
    expect(
      generateAnotherPlatformCorrespondingURL(
        Platform.CHROMEOS,
        Platform.ANDROID,
      ),
    ).toBe('/ui/fleet/p/android/devices');

    setUrl('/asset/7daae9f6/#/ui/fleet/p/chromeos/custom-view');
    expect(
      generateAnotherPlatformCorrespondingURL(
        Platform.CHROMEOS,
        Platform.ANDROID,
      ),
    ).toBe('/ui/fleet/p/android/custom-view');
  });
});
