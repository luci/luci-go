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

import { useEffect, useState } from 'react';
import { useNavigate, useParams } from 'react-router';

import { getFeatureFlagValue } from '@/common/feature_flags';
import {
  enableAndroidHealth,
  enableAndroidRepairQueue,
  enableAndroidWorkforceActivity,
} from '@/fleet/features';
import { Platform } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { LAST_PLATFORM_LOCAL_STORAGE_KEY } from '../constants/local_storage_keys';
import {
  DEFAULT_PLATFORM,
  ValidPlatform,
  generateAnotherPlatformCorrespondingURL,
  isValidPlatform,
  platformFromURL,
  platformToURL,
} from '../constants/paths';
import { safeLocalStorageGet, safeLocalStorageSet } from '../utils/storage';

export type PlatformDetails = {
  setPlatform: (p: Platform) => void;
  platform: Platform;
};

export const platformRenderString = (p?: Platform) => {
  switch (p) {
    case Platform.ANDROID:
      return 'Android';
    case Platform.CHROMEOS:
      return 'Chrome OS';
    case Platform.CHROMIUM:
      return 'Chrome Browser';
    case Platform.PIXEL:
      return 'Pixel';
    case Platform.UNSPECIFIED:
      return 'Unspecified';
    case undefined:
      return undefined;
  }
};

export function usePlatform(): PlatformDetails {
  const platform = useCurrentPlatform();
  const navigate = useNavigate();

  // Assume any page which has a platform route param is in the platform scope.
  if (platform === undefined) {
    throw Error('Platform not available in this page');
  }

  const setPlatform = (newPlatform: Platform) => {
    const isAndroidWorkforceEnabled =
      getFeatureFlagValue(enableAndroidRepairQueue) &&
      getFeatureFlagValue(enableAndroidWorkforceActivity);
    const isAndroidHealthEnabled = getFeatureFlagValue(enableAndroidHealth);
    navigate(
      generateAnotherPlatformCorrespondingURL(platform, newPlatform, {
        isAndroidWorkforceEnabled,
        isAndroidHealthEnabled,
      }),
    );
  };

  return {
    platform: platform,
    setPlatform,
  };
}

export function useCurrentPlatform() {
  const { platform } = useParams();
  if (platform === undefined) {
    return undefined;
  }
  return platformFromURL(platform) ?? Platform.UNSPECIFIED;
}

export function useIsInPlatformScope() {
  return isValidPlatform(useCurrentPlatform());
}

function readStoredPlatform(): ValidPlatform | undefined {
  return platformFromURL(safeLocalStorageGet(LAST_PLATFORM_LOCAL_STORAGE_KEY));
}

/**
 * Returns the platform targeted by global navigation (sidebar links and
 * shortcuts). Prefers the active route platform when valid, remembers the last
 * valid platform for this tab in memory and seeds reloads/new tabs from
 * localStorage (last-write-wins across tabs), falling back to
 * {@link DEFAULT_PLATFORM} on cold start.
 */
export function useNavigationPlatform(): ValidPlatform {
  const currentPlatform = useCurrentPlatform();
  const validCurrentPlatform = isValidPlatform(currentPlatform)
    ? currentPlatform
    : undefined;
  const [rememberedPlatform, setRememberedPlatform] = useState<
    ValidPlatform | undefined
  >(() => validCurrentPlatform ?? readStoredPlatform());

  if (
    validCurrentPlatform !== undefined &&
    validCurrentPlatform !== rememberedPlatform
  ) {
    setRememberedPlatform(validCurrentPlatform);
  }

  useEffect(() => {
    if (validCurrentPlatform === undefined) {
      return;
    }
    const serialized = platformToURL(validCurrentPlatform);
    if (safeLocalStorageGet(LAST_PLATFORM_LOCAL_STORAGE_KEY) !== serialized) {
      safeLocalStorageSet(LAST_PLATFORM_LOCAL_STORAGE_KEY, serialized);
    }
  }, [validCurrentPlatform]);

  return validCurrentPlatform ?? rememberedPlatform ?? DEFAULT_PLATFORM;
}
