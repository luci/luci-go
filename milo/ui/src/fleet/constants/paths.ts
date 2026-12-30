// Copyright 2025 The LUCI Authors.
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
  Platform,
  platformToJSON,
} from '../../proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { MACHINE_TYPE_PARAM_KEY } from './param_keys';

export const FLEET_CONSOLE_BASE_URL = '/ui/fleet';

export const PLATFORM_SUBROUTE = 'p/:platform';
export const DEVICES_SUBROUTE = 'devices';
export const REPAIRS_SUBROUTE = 'repairs';
export const WORKFORCE_SUBROUTE = 'workforce';
export const HISTORY_SUBROUTE = 'history';
export const ADMIN_TASKS_SUBROUTE = 'admin-tasks';
export const HEALTH_SUBROUTE = 'health';
export const REQUESTS_SUBROUTE = 'requests';
export const SITES_SUBROUTE = 'sites';

export const PLATFORM_PATH = `${FLEET_CONSOLE_BASE_URL}/${PLATFORM_SUBROUTE}`;
export const DEVICE_LIST_PATH = `${PLATFORM_PATH}/${DEVICES_SUBROUTE}`;
export const DEVICE_DETAILS_PATH = `${PLATFORM_PATH}/${DEVICES_SUBROUTE}/:id`;
export const REPAIRS_PATH = `${PLATFORM_PATH}/${REPAIRS_SUBROUTE}`;
export const REPAIRS_WORKFORCE_PATH = `${REPAIRS_PATH}/${WORKFORCE_SUBROUTE}`;
export const REPAIRS_HISTORY_PATH = `${REPAIRS_PATH}/${HISTORY_SUBROUTE}`;
export const ADMIN_TASKS_PATH = `${PLATFORM_PATH}/${ADMIN_TASKS_SUBROUTE}`;
export const HEALTH_PATH = `${PLATFORM_PATH}/${HEALTH_SUBROUTE}`;

export const REQUESTS_PATH = `${FLEET_CONSOLE_BASE_URL}/${REQUESTS_SUBROUTE}`;
export const SITES_PATH = `${FLEET_CONSOLE_BASE_URL}/${SITES_SUBROUTE}`;
export const SITES_DETAILS_PATH = `${SITES_PATH}/:siteId`;

export const generateSiteDetailsURL = (siteId: string) =>
  `${SITES_PATH}/${encodeURIComponent(siteId)}`;

export const CATALOG_PATH = `${FLEET_CONSOLE_BASE_URL}/catalog`;
export const CATALOG_DETAILS_PATH = `${CATALOG_PATH}/:id`;

export const generateCatalogDetailsURL = (id: string) => {
  return `${CATALOG_PATH}/${id}`;
};

export type ValidPlatform = Exclude<Platform, Platform.UNSPECIFIED>;

export const DEFAULT_PLATFORM: ValidPlatform = Platform.CHROMEOS;

export const platformToURL = (p: Platform) => {
  return platformToJSON(p).toLowerCase();
};

export const CHROMEOS_PLATFORM = platformToURL(Platform.CHROMEOS);
export const ANDROID_PLATFORM = platformToURL(Platform.ANDROID);
export const CHROMIUM_PLATFORM = platformToURL(Platform.CHROMIUM);
export const PIXEL_PLATFORM = platformToURL(Platform.PIXEL);

export const VALID_PLATFORMS: readonly ValidPlatform[] = [
  Platform.CHROMEOS,
  Platform.ANDROID,
  Platform.CHROMIUM,
  Platform.PIXEL,
];

export const isValidPlatform = (
  platform: Platform | undefined,
): platform is ValidPlatform =>
  platform !== undefined && platform !== Platform.UNSPECIFIED;

export const platformFromURL = (
  platform: string | null | undefined,
): ValidPlatform | undefined => {
  switch (platform) {
    case ANDROID_PLATFORM:
      return Platform.ANDROID;
    case CHROMEOS_PLATFORM:
      return Platform.CHROMEOS;
    case CHROMIUM_PLATFORM:
      return Platform.CHROMIUM;
    case PIXEL_PLATFORM:
      return Platform.PIXEL;
    default:
      return undefined;
  }
};

export const isRepairsSupportedPlatform = (platform: Platform): boolean =>
  platform === Platform.ANDROID ||
  platform === Platform.PIXEL ||
  platform === Platform.CHROMEOS;

export const isAdminTasksSupportedPlatform = (platform: Platform): boolean =>
  platform === Platform.CHROMEOS;

export const generateDeviceListURL = (platform: string) => {
  return `${FLEET_CONSOLE_BASE_URL}/p/${platform}/${DEVICES_SUBROUTE}`;
};

export const generateRepairsURL = (platform: string) => {
  return `${FLEET_CONSOLE_BASE_URL}/p/${platform}/${REPAIRS_SUBROUTE}`;
};

export const generateRepairsWorkforceURL = (platform: string) => {
  return `${FLEET_CONSOLE_BASE_URL}/p/${platform}/${REPAIRS_SUBROUTE}/${WORKFORCE_SUBROUTE}`;
};

export const generateRepairsHistoryURL = (platform: string) => {
  return `${FLEET_CONSOLE_BASE_URL}/p/${platform}/${REPAIRS_SUBROUTE}/${HISTORY_SUBROUTE}`;
};

export const generateAdminTasksURL = (platform: string) => {
  return `${FLEET_CONSOLE_BASE_URL}/p/${platform}/${ADMIN_TASKS_SUBROUTE}`;
};

export const generateHealthURL = (platform: string) => {
  return `${FLEET_CONSOLE_BASE_URL}/p/${platform}/${HEALTH_SUBROUTE}`;
};

export const generateDeviceDetailsURL = (
  platform: string,
  id: string,
  machineType?: string,
) => {
  const baseUrl = `${FLEET_CONSOLE_BASE_URL}/p/${platform}/${DEVICES_SUBROUTE}/${id}`;
  if (!machineType) {
    return baseUrl;
  }
  return `${baseUrl}?${new URLSearchParams({
    [MACHINE_TYPE_PARAM_KEY]: machineType,
  }).toString()}`;
};

export const getCurrentFleetPathnameWithParams = () =>
  location.hash.startsWith('#/ui/')
    ? location.hash.slice(1)
    : location.pathname + location.search;
export const getCurrentFleetPathname = () =>
  getCurrentFleetPathnameWithParams().split(/[?#]/)[0];

export interface CorrespondingURLOptions {
  isAndroidWorkforceEnabled?: boolean;
  isAndroidHealthEnabled?: boolean;
}

export const generateAnotherPlatformCorrespondingURL = (
  platform: Platform,
  newPlatform: Platform,
  options?: CorrespondingURLOptions,
) => {
  const currentPathname = getCurrentFleetPathname();
  const targetPlatformUrl = platformToURL(newPlatform);

  if (
    currentPathname.includes(`/${DEVICES_SUBROUTE}/`) ||
    currentPathname.endsWith(`/${DEVICES_SUBROUTE}`)
  ) {
    return generateDeviceListURL(targetPlatformUrl);
  }

  if (
    currentPathname.includes(`/${REPAIRS_SUBROUTE}/`) ||
    currentPathname.endsWith(`/${REPAIRS_SUBROUTE}`)
  ) {
    const targetSupportsWorkforce =
      newPlatform === Platform.CHROMEOS ||
      ((newPlatform === Platform.ANDROID || newPlatform === Platform.PIXEL) &&
        Boolean(options?.isAndroidWorkforceEnabled));
    if (
      targetSupportsWorkforce &&
      currentPathname.includes(`/${WORKFORCE_SUBROUTE}`)
    ) {
      return generateRepairsWorkforceURL(targetPlatformUrl);
    }
    return generateRepairsURL(targetPlatformUrl);
  }

  if (
    currentPathname.includes(`/${ADMIN_TASKS_SUBROUTE}/`) ||
    currentPathname.endsWith(`/${ADMIN_TASKS_SUBROUTE}`)
  ) {
    if (newPlatform === Platform.CHROMEOS) {
      return generateAdminTasksURL(targetPlatformUrl);
    }
    return generateDeviceListURL(targetPlatformUrl);
  }

  if (
    currentPathname.includes(`/${HEALTH_SUBROUTE}/`) ||
    currentPathname.endsWith(`/${HEALTH_SUBROUTE}`)
  ) {
    if (
      newPlatform === Platform.CHROMEOS ||
      ((newPlatform === Platform.ANDROID || newPlatform === Platform.PIXEL) &&
        Boolean(options?.isAndroidHealthEnabled))
    ) {
      return generateHealthURL(targetPlatformUrl);
    }
    return generateDeviceListURL(targetPlatformUrl);
  }

  return currentPathname.replace(
    'p/' + platformToURL(platform),
    'p/' + targetPlatformUrl,
  );
};

export const generateChromeOsDeviceDetailsURL = (id: string) => {
  return generateDeviceDetailsURL(CHROMEOS_PLATFORM, id);
};

export const generateAndroidDeviceDetailsURL = (
  id: string,
  machineType?: string,
) => {
  return generateDeviceDetailsURL(ANDROID_PLATFORM, id, machineType);
};

export const generateBrowserDeviceDetailsURL = (id: string) => {
  return generateDeviceDetailsURL(CHROMIUM_PLATFORM, id);
};

export const generatePixelDeviceDetailsURL = (
  id: string,
  machineType?: string,
) => {
  return generateDeviceDetailsURL(PIXEL_PLATFORM, id, machineType);
};
