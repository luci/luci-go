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

import { useCallback, useMemo, useSyncExternalStore } from 'react';

import { useFeatureFlag } from '@/common/feature_flags';
import { RepairSiteOption } from '@/fleet/components/repair_queue/repair_site_selector';
import { PAGE_TOKEN_PARAM_KEY } from '@/fleet/constants/param_keys';
import { enablePhysicalSites } from '@/fleet/features';
import {
  filterAndSortSites,
  resolvePlatformRepairSites,
} from '@/fleet/pages/sites_page/site_helpers';
import {
  usePhysicalSitesQuery,
  usePlatformSiteBrokenCounts,
} from '@/fleet/pages/sites_page/use_physical_sites';
import { useSyncedSearchParams } from '@/generic_libs/hooks/synced_search_params';
import {
  PhysicalSite,
  Platform,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

export const REPAIR_LABS = ['MTV', 'EM25', 'IAD65'] as const;
export type RepairLab = (typeof REPAIR_LABS)[number] | (string & {});
export const DEFAULT_REPAIR_LAB = 'MTV';
export const REPAIR_LAB_SEARCH_PARAM = 'lab';
export const REPAIR_SITE_SEARCH_PARAM = 'site';
export const REPAIR_LAB_LOCAL_STORAGE_KEY = 'fleet-console:selected-repair-lab';

export const LEGACY_REPAIR_LAB_OPTIONS: readonly RepairSiteOption[] = [
  { id: 'MTV', displayName: 'MTV (Mountain View)' },
  { id: 'EM25', displayName: 'EM25 (Palo Alto)' },
  { id: 'IAD65', displayName: 'IAD65 (Ashburn)' },
];

const isLegacyLab = (val: string) =>
  (REPAIR_LABS as readonly string[]).includes(val);

const storedLabListeners = new Set<() => void>();

const subscribeStoredLab = (listener: () => void) => {
  storedLabListeners.add(listener);
  const onStorage = (e: StorageEvent) => {
    if (e.key === null || e.key === REPAIR_LAB_LOCAL_STORAGE_KEY) {
      listener();
    }
  };
  window.addEventListener('storage', onStorage);
  return () => {
    storedLabListeners.delete(listener);
    window.removeEventListener('storage', onStorage);
  };
};

const notifyStoredLabListeners = () => {
  for (const listener of storedLabListeners) {
    listener();
  }
};

const readStoredLab = (): string => {
  try {
    return localStorage.getItem(REPAIR_LAB_LOCAL_STORAGE_KEY)?.trim() ?? '';
  } catch {
    return '';
  }
};

const matchSiteId = (sites: readonly PhysicalSite[], raw: string): string =>
  sites.find((s) => s.id.toLowerCase() === raw.toLowerCase())?.id ?? '';

export const buildRepairLabQuery = (
  lab: RepairLab,
  paramKey: 'lab' | 'site' = REPAIR_LAB_SEARCH_PARAM,
): string => (lab ? `?${paramKey}=${encodeURIComponent(lab)}` : '');

interface ResolveRepairLabInput {
  readonly isPhysicalSitesMode: boolean;
  readonly isLoading: boolean;
  readonly isError: boolean;
  readonly hasSites: boolean;
  readonly chromeosSites: readonly PhysicalSite[];
  readonly rawSite: string | null;
  readonly rawLab: string | null;
  readonly storedLab: string;
}

const resolveRepairLabState = ({
  isPhysicalSitesMode,
  isLoading,
  isError,
  hasSites,
  chromeosSites,
  rawSite,
  rawLab,
  storedLab,
}: ResolveRepairLabInput) => {
  const paramLab = rawSite !== null ? rawSite.trim() : (rawLab?.trim() ?? '');
  const hasParam = rawSite !== null || rawLab !== null;
  const isPending = isPhysicalSitesMode && isLoading && !hasSites;
  const isSitesError = isPhysicalSitesMode && isError && !hasSites;
  const isLegacyFallback =
    !isPhysicalSitesMode ||
    (!isPending && !isSitesError && !chromeosSites.length);
  const searchParamKey: 'lab' | 'site' = isLegacyFallback
    ? REPAIR_LAB_SEARCH_PARAM
    : REPAIR_SITE_SEARCH_PARAM;
  const aliasParamKey: 'lab' | 'site' = isLegacyFallback
    ? REPAIR_SITE_SEARCH_PARAM
    : REPAIR_LAB_SEARCH_PARAM;

  let lab: RepairLab;
  if (isPending) {
    lab = hasParam ? paramLab : '';
  } else if (isSitesError) {
    lab = hasParam ? paramLab : storedLab;
  } else if (isLegacyFallback) {
    lab =
      paramLab && isLegacyLab(paramLab)
        ? paramLab
        : isLegacyLab(storedLab)
          ? storedLab
          : DEFAULT_REPAIR_LAB;
  } else {
    const candidate = hasParam ? paramLab : storedLab;
    lab = candidate ? matchSiteId(chromeosSites, candidate) : '';
  }

  return { lab, isPending, isLegacyFallback, searchParamKey, aliasParamKey };
};

export const useRepairLab = () => {
  const [searchParams, setSearchParams] = useSyncedSearchParams();
  const isPhysicalSitesMode = useFeatureFlag(enablePhysicalSites);
  const { sites, isLoading, isError } = usePhysicalSitesQuery({
    enabled: isPhysicalSitesMode,
  });
  const chromeosSites = useMemo(
    () =>
      isPhysicalSitesMode
        ? filterAndSortSites(sites, '', Platform.CHROMEOS)
        : [],
    [isPhysicalSitesMode, sites],
  );

  const rawSite = searchParams.get(REPAIR_SITE_SEARCH_PARAM);
  const rawLab = searchParams.get(REPAIR_LAB_SEARCH_PARAM);
  const storedLab = useSyncExternalStore(
    subscribeStoredLab,
    readStoredLab,
    () => '',
  );
  const { lab, isPending, isLegacyFallback, searchParamKey, aliasParamKey } =
    useMemo(
      () =>
        resolveRepairLabState({
          isPhysicalSitesMode,
          isLoading,
          isError,
          hasSites: sites.length > 0,
          chromeosSites,
          rawSite,
          rawLab,
          storedLab,
        }),
      [
        chromeosSites,
        isError,
        isLoading,
        isPhysicalSitesMode,
        rawLab,
        rawSite,
        sites.length,
        storedLab,
      ],
    );

  const setLab = useCallback(
    (newLab: RepairLab) => {
      const trimmed = newLab.trim();
      try {
        if (trimmed) {
          localStorage.setItem(REPAIR_LAB_LOCAL_STORAGE_KEY, trimmed);
        } else {
          localStorage.removeItem(REPAIR_LAB_LOCAL_STORAGE_KEY);
        }
      } catch {
        // Ignore localStorage errors.
      }
      notifyStoredLabListeners();
      setSearchParams((prev) => {
        const next = new URLSearchParams(prev);
        if (trimmed) {
          next.set(searchParamKey, trimmed);
        } else {
          next.delete(searchParamKey);
        }
        next.delete(aliasParamKey);
        next.delete(PAGE_TOKEN_PARAM_KEY);
        return next;
      });
    },
    [aliasParamKey, searchParamKey, setSearchParams],
  );

  return {
    lab,
    setLab,
    isPhysicalSitesMode,
    isLegacyFallback,
    searchParamKey,
    isPending,
  };
};

export const useRepairLabOptions = (
  enabled: boolean,
): readonly RepairSiteOption[] => {
  const { sites } = usePhysicalSitesQuery({ enabled });
  const base = useMemo(
    () => (enabled ? resolvePlatformRepairSites(sites, Platform.CHROMEOS) : []),
    [enabled, sites],
  );
  const broken = usePlatformSiteBrokenCounts(
    base,
    Platform.CHROMEOS,
    '',
    enabled,
  );
  return useMemo(
    () =>
      enabled
        ? resolvePlatformRepairSites(sites, Platform.CHROMEOS, broken)
        : [],
    [broken, enabled, sites],
  );
};
