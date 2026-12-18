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

import { SITE_PARAM_KEY } from '@/fleet/constants/param_keys';
import * as paths from '@/fleet/constants/paths';
import { ANDROID_REPAIR_VIEW_PARAM_KEY } from '@/fleet/pages/android/repairs/repair_view';
import { StatusTone } from '@/fleet/theme/tokens';
import { fuzzySubstring } from '@/fleet/utils/fuzzy_sort';
import { combineAipFiltersWithParentheses } from '@/fleet/utils/search_param';
import {
  HostingType,
  PhysicalSite,
  Platform,
  PlatformDeviceFilter,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

export const SNIPIT_UPLOAD_URL = 'https://screenshot.googleplex.com/';

// TODO(b/570719011): Replace Browser TBD health once a unified Browser health
// definition is established across Swarming and UFS.
export const BROWSER_HEALTH_TRACKING_BUG_URL = 'http://b/570719011';

export interface SitePlatformConfig {
  readonly platform: Platform;
  readonly label: string;
  readonly slug: string;
  readonly placeholder: string;
}

const P = Platform;
const mkCfg = (
  platform: Platform,
  label: string,
  slug: string,
  hint: string,
): SitePlatformConfig => ({
  platform,
  label,
  slug,
  placeholder: `Filter ${label} devices (${hint})...`,
});

export const SUPPORTED_SITE_PLATFORMS: readonly SitePlatformConfig[] = [
  mkCfg(P.CHROMEOS, 'ChromeOS', paths.CHROMEOS_PLATFORM, 'e.g. zone, pool'),
  mkCfg(P.ANDROID, 'Android', paths.ANDROID_PLATFORM, 'e.g. lab_name, pool'),
  mkCfg(P.CHROMIUM, 'Browser', paths.CHROMIUM_PLATFORM, 'e.g. zone, pool, os'),
  mkCfg(P.PIXEL, 'Pixel', paths.PIXEL_PLATFORM, 'e.g. lab_name, pool'),
];

const H = HostingType;

export const HOSTING_TYPE_OPTIONS: readonly {
  readonly value: HostingType;
  readonly label: string;
  readonly slug: string;
}[] = [
  { value: H.HOSTING_TYPE_DEDICATED, label: 'Managed', slug: 'dedicated' },
  { value: H.HOSTING_TYPE_SLAAS, label: 'SLaaS', slug: 'slaas' },
];
export const PDEIO_SITE_PLATFORMS: readonly Platform[] = [
  P.CHROMEOS,
  P.ANDROID,
  P.CHROMIUM,
];
export const PTE_SITE_PLATFORMS: readonly Platform[] = [P.PIXEL];
export const ALL_SITE_PLATFORMS: readonly Platform[] =
  SUPPORTED_SITE_PLATFORMS.map((c) => c.platform);
export const DEFAULT_SITE_PLATFORMS = PDEIO_SITE_PLATFORMS;
export type SitePlatformPresetId = 'pdeio' | 'pte' | 'all';
export const SITE_PLATFORM_PRESETS: readonly {
  readonly id: SitePlatformPresetId;
  readonly label: string;
  readonly description: string;
  readonly platforms: readonly Platform[];
}[] = [
  {
    id: 'pdeio',
    label: 'PDEIO',
    description: 'ChromeOS, Android, Browser',
    platforms: PDEIO_SITE_PLATFORMS,
  },
  {
    id: 'pte',
    label: 'PTE',
    description: 'Pixel',
    platforms: PTE_SITE_PLATFORMS,
  },
  {
    id: 'all',
    label: 'All platforms',
    description: 'ChromeOS, Android, Browser, Pixel',
    platforms: ALL_SITE_PLATFORMS,
  },
];
const PDEIO_PLATFORMS = new Set<Platform>(PDEIO_SITE_PLATFORMS);
type SiteFilters = Pick<PhysicalSite, 'platformFilters'>;
export const isPteSite = (s: SiteFilters) =>
  (s.platformFilters ?? []).some(
    (e) => e.platform === P.PIXEL && e.filter.trim(),
  );
export const isPdeioSite = (s: SiteFilters) => {
  const a = (s.platformFilters ?? []).filter((e) => e.filter.trim());
  return !a.length || a.some((e) => PDEIO_PLATFORMS.has(e.platform));
};
export const normalizeSelectedPlatforms = (
  platforms: readonly Platform[],
): readonly Platform[] => {
  const set = new Set(platforms);
  const ordered = ALL_SITE_PLATFORMS.filter((p) => set.has(p));
  return ordered.length ? ordered : DEFAULT_SITE_PLATFORMS;
};
const samePlatforms = (a: readonly Platform[], b: readonly Platform[]) =>
  a.length === b.length && a.every((p, i) => p === b[i]);
export const getMatchingPlatformPreset = (
  selected: readonly Platform[],
): SitePlatformPresetId | null => {
  const norm = normalizeSelectedPlatforms(selected);
  return (
    SITE_PLATFORM_PRESETS.find((p) => samePlatforms(norm, p.platforms))?.id ??
    null
  );
};
export const isPteOnlyPlatforms = (selected: readonly Platform[]) =>
  getMatchingPlatformPreset(selected) === 'pte';
export const isDefaultSitePlatforms = (selected: readonly Platform[]) =>
  getMatchingPlatformPreset(selected) === 'pdeio';
export const formatPlatformSelectionLabel = (
  selected: readonly Platform[],
): string => {
  const norm = normalizeSelectedPlatforms(selected);
  const preset = getMatchingPlatformPreset(norm);
  if (preset === 'pdeio') return 'Platform: PDEIO';
  if (preset === 'pte') return 'Platform: PTE';
  if (preset === 'all') return 'Platform: All';
  if (norm.length === 1) return `Platform: ${getPlatformLabel(norm[0])}`;
  return `Platform: ${norm.length} selected`;
};

export interface SitesUrlPatch {
  platforms?: readonly Platform[];
  togglePlatform?: Platform;
  hosting?: HostingType | null;
}
export function patchSitesUrlParams(
  prev: URLSearchParams,
  patch: SitesUrlPatch,
) {
  const p = new URLSearchParams(prev);
  const put = (k: string, v?: string | null) => (v ? p.set(k, v) : p.delete(k));
  let nextPlatforms = patch.platforms;
  if (patch.togglePlatform !== undefined) {
    const cur = resolveSitesPageUrlFilters(p).selectedPlatforms;
    const toggled = cur.includes(patch.togglePlatform)
      ? cur.filter((x) => x !== patch.togglePlatform)
      : [...cur, patch.togglePlatform];
    nextPlatforms = toggled.length ? toggled : DEFAULT_SITE_PLATFORMS;
  }
  if (nextPlatforms !== undefined) {
    const norm = normalizeSelectedPlatforms(nextPlatforms);
    const preset = getMatchingPlatformPreset(norm);
    const slugs = norm
      .map(
        (pl) => SUPPORTED_SITE_PLATFORMS.find((c) => c.platform === pl)?.slug,
      )
      .filter((s): s is string => Boolean(s));
    put(
      'platform',
      preset === 'pdeio' ? null : preset === 'all' ? 'all' : slugs.join(','),
    );
    if (preset === 'pte') p.delete('hosting');
  }
  if (patch.hosting !== undefined)
    put(
      'hosting',
      HOSTING_TYPE_OPTIONS.find((o) => o.value === patch.hosting)?.slug,
    );
  return p;
}
export function resolveSitesPageUrlFilters(params: URLSearchParams) {
  const tokens = params
    .getAll('platform')
    .flatMap((v) => v.split(','))
    .map((v) => v.trim().toLowerCase())
    .filter(Boolean);
  let selectedPlatforms: readonly Platform[] = DEFAULT_SITE_PLATFORMS;
  if (tokens.includes('all')) {
    selectedPlatforms = ALL_SITE_PLATFORMS;
  } else if (tokens.length > 0) {
    const matched = tokens
      .map((t) => SUPPORTED_SITE_PLATFORMS.find((c) => c.slug === t)?.platform)
      .filter((pl): pl is Platform => pl !== undefined);
    selectedPlatforms = normalizeSelectedPlatforms(matched);
  }
  const host =
    HOSTING_TYPE_OPTIONS.find(
      (o) => o.slug === params.get('hosting')?.trim().toLowerCase(),
    )?.value ?? null;
  return {
    selectedPlatforms,
    hostingFilter: isPteOnlyPlatforms(selectedPlatforms) ? null : host,
  };
}

export interface SitePlatformFilterDraft {
  readonly filter: string;
  readonly hostingType: HostingType;
  readonly supportedBy: string;
}

export interface HostingBadge {
  readonly label: string;
  readonly tooltip: string;
  readonly tone: StatusTone;
}

export function formatHostingBadge(
  hostingType?: HostingType,
  supportedBy?: string,
): HostingBadge | null {
  if (hostingType !== H.HOSTING_TYPE_SLAAS) return null;
  const team = supportedBy?.trim() ?? '';
  return {
    label: team ? `SLaaS · ${team}` : 'SLaaS',
    tooltip: team
      ? `Satellite-Lab-as-a-Service (supported by ${team})`
      : 'Satellite-Lab-as-a-Service',
    tone: 'special',
  };
}

export function getSharedHostingBadge(
  entries: readonly {
    readonly hostingType?: HostingType;
    readonly supportedBy?: string;
  }[],
): HostingBadge | null {
  if (entries.length < 2) return null;
  const first = formatHostingBadge(
    entries[0].hostingType,
    entries[0].supportedBy,
  );
  if (!first) return null;
  return entries.every((e) => {
    const b = formatHostingBadge(e.hostingType, e.supportedBy);
    return b?.label === first.label && b.tone === first.tone;
  })
    ? first
    : null;
}

function inferSuggestedHosting(
  platform: Platform,
  filter: string,
): Pick<SitePlatformFilterDraft, 'hostingType' | 'supportedBy'> | null {
  return platform === P.ANDROID && /\bslaas\b/i.test(filter)
    ? { hostingType: H.HOSTING_TYPE_SLAAS, supportedBy: 'OmniLab' }
    : null;
}

export function applyPlatformDraftPatch(
  prev: Partial<Record<Platform, SitePlatformFilterDraft>>,
  platform: Platform,
  patch: Partial<SitePlatformFilterDraft>,
): Partial<Record<Platform, SitePlatformFilterDraft>> {
  const cur = prev[platform] ?? {
    filter: '',
    hostingType: H.HOSTING_TYPE_UNSPECIFIED,
    supportedBy: '',
  };
  const auto =
    patch.filter !== undefined &&
    patch.hostingType === undefined &&
    cur.hostingType === H.HOSTING_TYPE_UNSPECIFIED
      ? inferSuggestedHosting(platform, patch.filter)
      : null;
  return { ...prev, [platform]: { ...cur, ...auto, ...patch } };
}

export interface RawPlatformCountInput {
  readonly platform: Platform;
  readonly filter: string;
  readonly hostingType?: HostingType;
  readonly supportedBy?: string;
  readonly total: number | null;
  readonly healthyCount: number | null;
  readonly brokenCount?: number | null;
  readonly readyCount?: number | null;
  readonly recoveringCount?: number | null;
  readonly needManualRepairCount?: number | null;
  readonly busyCount?: number | null;
  readonly idleCount?: number | null;
  readonly totalHosts?: number | null;
  readonly runningHosts?: number | null;
  readonly missingHosts?: number | null;
  readonly isHealthTbd?: boolean;
  readonly isLoading: boolean;
  readonly isError: boolean;
}

export function getCampusMapsUrl(siteId: string): string | null {
  const s = siteId.trim();
  if (!s) return null;
  const p = s.split('-').filter(Boolean);
  const bldg = p.length >= 3 ? p.slice(0, 3).join('-') : s;
  return `https://goto.google.com/where/?id=${encodeURIComponent(bldg)}`;
}

export const orderSitePlatforms = (focus?: Platform) =>
  !focus
    ? SUPPORTED_SITE_PLATFORMS
    : [...SUPPORTED_SITE_PLATFORMS].sort((a, b) =>
        a.platform === focus ? -1 : b.platform === focus ? 1 : 0,
      );

export function getLabstopUrl(siteId: string): string | null {
  const s = siteId.trim();
  if (!s) return null;
  const p = s.split('-').filter(Boolean);
  const q =
    p.length >= 3
      ? new URLSearchParams({ building: p.slice(0, 3).join('-') })
      : new URLSearchParams({ search: s, organization: 'PTE' });
  return `https://goto.google.com/labstop/labs?${q}`;
}

export function formatSiteUpdatedAt(updatedAt?: string): string | null {
  const d = updatedAt ? new Date(updatedAt) : null;
  return d && !Number.isNaN(d.getTime()) ? d.toISOString().slice(0, 10) : null;
}

export function getPlatformLabel(platform: Platform): string {
  return (
    SUPPORTED_SITE_PLATFORMS.find((p) => p.platform === platform)?.label ??
    'Unknown'
  );
}

export function getPlatformDevicesUrl(platform: Platform, filter: string) {
  const f = filter.trim();
  const slug = SUPPORTED_SITE_PLATFORMS.find(
    (p) => p.platform === platform,
  )?.slug;
  return f && slug
    ? `${paths.generateDeviceListURL(slug)}?${new URLSearchParams({ filters: f })}`
    : null;
}

// Physical Sites that link directly to the Android manual repair queue.
export const ANDROID_REPAIR_QUEUE_DEFAULT_SITE_IDS: ReadonlySet<string> =
  new Set(['US-SJC-MDPT9']);

export function isAndroidRepairQueueDefaultSite(
  siteId: string | null | undefined,
): boolean {
  const normalized = siteId?.trim().toUpperCase() ?? '';
  return (
    normalized !== '' && ANDROID_REPAIR_QUEUE_DEFAULT_SITE_IDS.has(normalized)
  );
}

export function getPlatformRepairsUrl(
  platform: Platform,
  siteId: string,
): string | null {
  const s = siteId.trim();
  if (!s) return null;
  const base = paths.generateRepairsURL;
  if (platform === P.CHROMEOS) {
    return `${base(paths.CHROMEOS_PLATFORM)}?${new URLSearchParams({ [SITE_PARAM_KEY]: s })}`;
  }
  if (platform === P.ANDROID) {
    const params = new URLSearchParams({ [SITE_PARAM_KEY]: s });
    if (isAndroidRepairQueueDefaultSite(s)) {
      params.set(ANDROID_REPAIR_VIEW_PARAM_KEY, 'queue');
    }
    return `${base(paths.ANDROID_PLATFORM)}?${params}`;
  }
  if (platform === P.PIXEL) {
    return `${base(paths.PIXEL_PLATFORM)}?${new URLSearchParams({ [SITE_PARAM_KEY]: s })}`;
  }
  return null;
}

export function getPlatformRepairsLink(
  row: Pick<SitePlatformRollupRow, 'platform' | 'label' | 'repairsUrl'>,
  siteId: string | null | undefined,
  showAndroidRepairs: boolean,
): { url: string | null; tooltip: string } {
  const isAndroidFamily =
    row.platform === P.ANDROID || row.platform === P.PIXEL;
  const opensMetrics =
    row.platform === P.PIXEL ||
    (row.platform === P.ANDROID && !isAndroidRepairQueueDefaultSite(siteId));
  return {
    url: isAndroidFamily && !showAndroidRepairs ? null : row.repairsUrl,
    tooltip: `View ${row.label} repair ${opensMetrics ? 'metrics' : 'queue'}`,
  };
}

export function formatHealthyPercentage(pct: number): string {
  return `${(Math.round(Math.min(Math.max(pct, 0), 100) * 10) / 10).toFixed(1)}%`;
}

const clampHealthyCount = (healthy: number, total: number) =>
  Math.min(Math.max(healthy, 0), total);

const isTrackableHealthRow = <
  T extends {
    readonly isHealthTbd?: boolean;
    readonly total: number | null;
    readonly healthyCount: number | null;
  },
>(
  row: T,
): row is T & { readonly total: number; readonly healthyCount: number } =>
  !row.isHealthTbd &&
  row.total !== null &&
  row.total > 0 &&
  row.healthyCount !== null;

function summarizeRollupHealth<
  T extends {
    readonly isHealthTbd?: boolean;
    readonly total: number | null;
    readonly healthyCount: number | null;
  },
>(rows: readonly T[]) {
  const trackedRows = rows.filter(isTrackableHealthRow);
  const total = trackedRows.reduce((s, r) => s + r.total, 0);
  const healthy = trackedRows.reduce(
    (s, r) => s + clampHealthyCount(r.healthyCount, r.total),
    0,
  );
  return { trackedRows, healthy, total };
}

export function computeSitePlatformRollup(
  inputs: readonly RawPlatformCountInput[],
  siteId = '',
) {
  const valid = inputs.flatMap((i) => {
    const url = getPlatformDevicesUrl(i.platform, i.filter);
    const repairsUrl = getPlatformRepairsUrl(i.platform, siteId);
    return url ? [{ ...i, filter: i.filter.trim(), url, repairsUrl }] : [];
  });
  const isAnyLoading = valid.some((r) => r.isLoading);
  const isAnyError = valid.some((r) => r.isError);
  const isComplete = !isAnyLoading && !isAnyError;
  const loaded = valid.filter((r) => r.total !== null);
  const tot =
    isComplete && loaded.length
      ? loaded.reduce((s, r) => s + (r.total ?? 0), 0)
      : null;
  const bRows = valid.filter(
    (r) => r.brokenCount !== undefined && r.brokenCount !== null,
  );
  const totalBroken =
    isComplete && bRows.length
      ? bRows.reduce((s, r) => s + (r.brokenCount ?? 0), 0)
      : null;
  const { healthy: hNum, total: hDen } = summarizeRollupHealth(valid);
  const pct = (n: number, d: number) => Math.min((n / d) * 100, 100);
  return {
    rows: valid.map((i) => {
      const hasS = valid.length >= 2 && tot && i.total !== null;
      const hasH = isTrackableHealthRow(i);
      return {
        ...i,
        brokenCount: i.brokenCount ?? null,
        label: getPlatformLabel(i.platform),
        sharePercent: hasS ? Math.round((i.total! / tot!) * 100) : null,
        healthyPercent: hasH ? pct(i.healthyCount!, i.total!) : null,
        isHealthTbd: Boolean(i.isHealthTbd),
      };
    }),
    totalDevices: tot,
    totalBroken,
    overallHealthyPercent: isComplete && hDen > 0 ? pct(hNum, hDen) : null,
    sharedBadge: getSharedHostingBadge(valid),
    isAllHealthTbd: valid.length > 0 && valid.every((r) => r.isHealthTbd),
    isAnyLoading,
    isAnyError,
  };
}

export type SitePlatformRollupSummary = ReturnType<
  typeof computeSitePlatformRollup
>;

export function platformFiltersToMap(
  filters: readonly PlatformDeviceFilter[] | undefined,
) {
  const map: Partial<Record<Platform, string>> = {};
  for (const e of filters ?? []) {
    if (e.filter.trim() && map[e.platform] === undefined) {
      map[e.platform] = e.filter.trim();
    }
  }
  return map;
}

export function platformFiltersToDraftMap(
  filters: readonly PlatformDeviceFilter[] | undefined,
): Partial<Record<Platform, SitePlatformFilterDraft>> {
  const map: Partial<Record<Platform, SitePlatformFilterDraft>> = {};
  for (const e of filters ?? []) {
    if (e.filter?.trim() && map[e.platform] === undefined) {
      map[e.platform] = {
        filter: e.filter.trim(),
        hostingType: e.hostingType ?? H.HOSTING_TYPE_UNSPECIFIED,
        supportedBy: e.supportedBy?.trim() ?? '',
      };
    }
  }
  return map;
}

export function buildPlatformFilters(
  byPlat: Partial<Record<Platform, string | SitePlatformFilterDraft>>,
): PlatformDeviceFilter[] {
  return SUPPORTED_SITE_PLATFORMS.flatMap(({ platform }) => {
    const raw = byPlat[platform];
    const filter = (typeof raw === 'string' ? raw : raw?.filter)?.trim() ?? '';
    if (!filter) return [];
    const draft = typeof raw === 'string' ? null : raw;
    return [
      PlatformDeviceFilter.fromPartial({
        platform,
        filter,
        hostingType: draft?.hostingType ?? H.HOSTING_TYPE_UNSPECIFIED,
        supportedBy: draft?.supportedBy?.trim() ?? '',
      }),
    ];
  });
}

const TRAILING_METRO_RE = /\s*\(([A-Z]{2,4}\d{1,3})\)\s*$/;
const ZONE_METRO_RE =
  /\bZONE_([A-Z]{2,4}\d{1,3})(?:_|\b)|\b([A-Z]{3}\d{1,3})_[A-Z]+\b/g;

export interface SiteDisplayTitle {
  readonly primaryTitle: string;
  readonly subtitle: string | null;
  readonly metroTags: readonly string[];
}

export function getSiteDisplayTitle(
  site: Pick<PhysicalSite, 'id' | 'name' | 'platformFilters'>,
): SiteDisplayTitle {
  const id = site.id.trim();
  const rawName = site.name.trim();
  const metros = new Set<string>();

  let cleanedName = rawName;
  const suffixMatch = TRAILING_METRO_RE.exec(cleanedName);
  if (suffixMatch) {
    metros.add(suffixMatch[1].toUpperCase());
    cleanedName = cleanedName.slice(0, suffixMatch.index).trim();
  }

  for (const entry of site.platformFilters ?? []) {
    if (entry.platform !== P.CHROMEOS && entry.platform !== P.CHROMIUM) {
      continue;
    }
    const filter = entry.filter?.trim() ?? '';
    if (!filter) continue;
    for (const match of filter.matchAll(ZONE_METRO_RE)) {
      const code = match[1] ?? match[2];
      if (code) metros.add(code.toUpperCase());
    }
  }

  const idTokens = new Set(id.toUpperCase().split('-').filter(Boolean));
  const metroTags = Array.from(metros)
    .filter((m) => !idTokens.has(m))
    .sort();

  const primaryTitle = id || cleanedName || 'Unnamed site';
  const subtitle =
    cleanedName && cleanedName.toLowerCase() !== primaryTitle.toLowerCase()
      ? cleanedName
      : null;

  return { primaryTitle, subtitle, metroTags };
}

export function filterAndSortSites(
  sites: readonly PhysicalSite[],
  searchQuery: string,
  platformFilter: Platform | readonly Platform[] | null = null,
  hostingFilter: HostingType | null = null,
): PhysicalSite[] {
  const sorted = [...sites].sort(
    (a, b) => a.id.localeCompare(b.id) || a.name.localeCompare(b.name),
  );
  const selectedSet =
    platformFilter === null
      ? null
      : new Set(
          Array.isArray(platformFilter) ? platformFilter : [platformFilter],
        );
  const keepsUnconfigured =
    hostingFilter === null &&
    (selectedSet === null ||
      PDEIO_SITE_PLATFORMS.every((p) => selectedSet.has(p)));
  const byFacets =
    selectedSet === null && hostingFilter === null
      ? sorted
      : sorted.filter((s) => {
          const active = (s.platformFilters ?? []).filter((e) =>
            e.filter.trim(),
          );
          if (active.length === 0) return keepsUnconfigured;
          return active.some((e) => {
            const eff = e.hostingType || H.HOSTING_TYPE_DEDICATED;
            return (
              (selectedSet === null || selectedSet.has(e.platform)) &&
              (hostingFilter === null || eff === hostingFilter)
            );
          });
        });
  const q = searchQuery.trim();
  return q
    ? byFacets.filter(
        (s) =>
          fuzzySubstring(q, s.name)[0] >= 0 ||
          fuzzySubstring(q, s.id)[0] >= 0 ||
          getSiteDisplayTitle(s).metroTags.some(
            (m) => fuzzySubstring(q, m)[0] >= 0,
          ) ||
          (s.platformFilters ?? []).some((e) => {
            if (!e.filter.trim()) return false;
            const b = formatHostingBadge(e.hostingType, e.supportedBy);
            return b !== null && fuzzySubstring(q, b.label)[0] >= 0;
          }),
      )
    : byFacets;
}

const SNIPIT_SHORTLINK_RE =
  /^(?:https?:\/\/)?(?:screen|screenshot|screenshot-v2)\/([A-Za-z0-9_-]+)\/?$/i;
const SNIPIT_GOOGLEPLEX_RE =
  /^https?:\/\/screenshot\.googleplex\.com\/([A-Za-z0-9_-]+?)(?:\.(?:png|jpe?g|webp|gif))?(?:[?#].*)?$/i;
const INLINE_SVG_DATA_URI_RE = /^data:image\/svg\+xml;charset=utf-8,\S+$/i;
const UNSAFE_SVG_URI_RE =
  /(?:%3c|<)\s*\/?\s*(?:script|foreignobject|iframe)\b|javascript:|on[a-z]+\s*(?:=|%3d)/i;

export function normalizeSiteImageUrl(input: string): string | null {
  const trimmed = input.trim();
  if (!trimmed) return null;
  const shortMatch = SNIPIT_SHORTLINK_RE.exec(trimmed);
  if (shortMatch) {
    return `https://screenshot.googleplex.com/${shortMatch[1]}.png`;
  }
  const gplexMatch = SNIPIT_GOOGLEPLEX_RE.exec(trimmed);
  if (gplexMatch) {
    return `https://screenshot.googleplex.com/${gplexMatch[1]}.png`;
  }
  if (
    INLINE_SVG_DATA_URI_RE.test(trimmed) &&
    !UNSAFE_SVG_URI_RE.test(trimmed)
  ) {
    return trimmed;
  }
  return /^https?:\/\/\S+$/i.test(trimmed) ? trimmed : null;
}

export function parseSiteImageUrlsInput(rawInput: string): string[] {
  const seen = new Set<string>();
  const urls: string[] = [];
  for (const part of rawInput.split(/[\n,]+/)) {
    const normalized = normalizeSiteImageUrl(part);
    if (normalized && !seen.has(normalized)) {
      seen.add(normalized);
      urls.push(normalized);
    }
  }
  return urls;
}

export function getSnipItShortlinkLabel(url: string): string {
  const trimmed = url.trim();
  const m = SNIPIT_GOOGLEPLEX_RE.exec(trimmed);
  if (m) return `screen/${m[1]}`;
  if (INLINE_SVG_DATA_URI_RE.test(trimmed)) {
    const hashIdx = trimmed.lastIndexOf('#');
    const slug = hashIdx >= 0 ? trimmed.slice(hashIdx + 1).trim() : '';
    return slug || 'Inline facility photo';
  }
  return trimmed;
}

export interface PlatformRepairSiteOption {
  readonly id: string;
  readonly displayName: string;
  readonly label: string;
  readonly filter: string;
  readonly brokenCount: number | null;
}

/**
 * Builds repair-selector options for sites matching `platform`, formatting
 * labels with optional broken-device counts and sorting by broken count
 * descending (with alphabetical tie-breaking by site name and ID).
 */
export function resolvePlatformRepairSites(
  sites: readonly PhysicalSite[],
  platform: Platform,
  brokenCounts: Readonly<Record<string, number | null>> = {},
): PlatformRepairSiteOption[] {
  return filterAndSortSites(sites, '', platform)
    .map((s) => {
      const filter = platformFiltersToMap(s.platformFilters)[platform] ?? '';
      const brokenCount = brokenCounts[s.id] ?? null;
      const displayName =
        s.name && !s.name.includes('(') && !s.name.includes(s.id)
          ? `${s.name} (${s.id})`
          : s.name || s.id;
      const label =
        brokenCount !== null
          ? `${displayName} · ${brokenCount} broken`
          : displayName;
      return { id: s.id, displayName, label, filter, brokenCount };
    })
    .sort((a, b) => (b.brokenCount ?? -1) - (a.brokenCount ?? -1));
}

export function findPhysicalSiteById(
  sites: readonly PhysicalSite[],
  siteId: string | undefined,
): PhysicalSite | undefined {
  const id = siteId?.trim();
  if (!id) return undefined;
  const lowerId = id.toLowerCase();
  return (
    sites.find((s) => s.id === id) ??
    sites.find((s) => s.id?.toLowerCase() === lowerId)
  );
}

export type SitePlatformRollupRow = SitePlatformRollupSummary['rows'][number];
export type HealthTooltipState = Partial<
  SitePlatformRollupSummary & SitePlatformRollupRow
>;

function formatHealthyMetric(
  percent: number,
  healthy: number,
  total: number,
  platforms: readonly Platform[],
): string {
  const pctText = formatHealthyPercentage(percent);
  const unit = total === 1 ? 'device' : 'devices';
  const counts = `${healthy.toLocaleString()} / ${total.toLocaleString()} ${unit}`;
  const hasCros = platforms.includes(P.CHROMEOS);
  const hasAndroid = platforms.includes(P.ANDROID);
  const hasOther = platforms.some((p) => p !== P.CHROMEOS && p !== P.ANDROID);
  if (hasCros && !hasAndroid && !hasOther) {
    return `${pctText} healthy · ${counts} (ready or recovering)`;
  }
  if (hasAndroid && !hasCros && !hasOther) {
    return `${pctText} in service · ${counts}`;
  }
  if (hasCros && hasAndroid && !hasOther) {
    return `${pctText} healthy or in service · ${counts} (ChromeOS ready or recovering, Android in service)`;
  }
  return `${pctText} ${hasAndroid ? 'healthy or in service' : 'healthy'} · ${counts}`;
}

/**
 * Formats a hover/focus tooltip explaining what a numeric site health
 * percentage measures and the exact counts behind it, or `null` when the state
 * lacks platform/count context (or is loading, errored, or TBD).
 */
export function formatHealthTooltip(state: HealthTooltipState): string | null {
  if (state.healthyPercent !== null && state.healthyPercent !== undefined) {
    if (
      state.isLoading ||
      state.isError ||
      state.isHealthTbd ||
      state.platform === undefined ||
      state.total === null ||
      state.total === undefined ||
      state.total <= 0 ||
      state.healthyCount === null ||
      state.healthyCount === undefined
    ) {
      return null;
    }
    const healthy = clampHealthyCount(state.healthyCount, state.total);
    return formatHealthyMetric(state.healthyPercent, healthy, state.total, [
      state.platform,
    ]);
  }
  if (
    state.overallHealthyPercent !== null &&
    state.overallHealthyPercent !== undefined
  ) {
    if (
      state.isAnyLoading ||
      state.isAnyError ||
      state.isAllHealthTbd ||
      !state.rows
    ) {
      return null;
    }
    const { trackedRows, healthy, total } = summarizeRollupHealth(state.rows);
    if (total <= 0) return null;
    const base = formatHealthyMetric(
      state.overallHealthyPercent,
      healthy,
      total,
      trackedRows.map((r) => r.platform),
    );
    const excluded = Array.from(
      new Set(state.rows.filter((r) => r.isHealthTbd).map((r) => r.label)),
    );
    return excluded.length > 0
      ? `${base} · excludes ${excluded.join(', ')} (health TBD)`
      : base;
  }
  return null;
}

interface PlatformOverviewBreakdown {
  readonly healthyLabel: string;
  readonly healthyCount: number;
  readonly healthySubText: string;
  readonly repairCount: number;
  readonly repairSubText: string | null;
  readonly repairUrl: string | null;
}

export interface PlatformOverviewCapacity {
  readonly kind: 'hosts' | 'lease';
  readonly label: string;
  readonly primaryCount: number;
  readonly totalHosts: number | null;
  readonly missingHosts: number;
  readonly primaryUrl: string | null;
  readonly secondaryText: string;
  readonly secondaryUrl: string | null;
}

const combinedPlatformUrl = (p: Platform, siteFilter: string, extra: string) =>
  getPlatformDevicesUrl(p, combineAipFiltersWithParentheses(siteFilter, extra));

export function getPlatformOverviewBreakdown(
  row: SitePlatformRollupRow,
): PlatformOverviewBreakdown | null {
  const isCros = row.platform === Platform.CHROMEOS;
  const isAndroidFamily =
    row.platform === Platform.ANDROID || row.platform === Platform.PIXEL;
  if (!isCros && !isAndroidFamily) return null;
  const healthyCount = row.healthyCount ?? 0;
  const ready = row.readyCount ?? 0;
  const recovering = row.recoveringCount ?? 0;
  const repairCount = row.needManualRepairCount ?? 0;
  const rowTotal = row.total ?? 0;
  const repairPct =
    rowTotal > 0 ? formatHealthyPercentage((repairCount / rowTotal) * 100) : '';
  const repairClause = isCros
    ? 'labels."dut_state" = "needs_manual_repair"'
    : '"health_category" = "HEALTH_CATEGORY_NEED_MANUAL_REPAIR"';
  return {
    healthyLabel: isCros ? 'Healthy' : 'In service',
    healthyCount,
    healthySubText: isCros
      ? `${ready.toLocaleString()} ready · ${recovering.toLocaleString()} recovering`
      : `${recovering.toLocaleString()} auto-maintenance`,
    repairCount,
    repairSubText: repairPct ? `${repairPct} of ${row.label}` : null,
    repairUrl:
      repairCount > 0
        ? combinedPlatformUrl(row.platform, row.filter, repairClause)
        : null,
  };
}

export function getPlatformOverviewCapacity(
  row: SitePlatformRollupRow,
): PlatformOverviewCapacity | null {
  if (
    (row.platform === Platform.ANDROID || row.platform === Platform.PIXEL) &&
    (row.totalHosts ?? 0) > 0
  ) {
    const total = row.totalHosts ?? 0;
    const missing = row.missingHosts ?? 0;
    const running = row.runningHosts ?? Math.max(0, total - missing);
    return {
      kind: 'hosts',
      label: 'Hosts running',
      primaryCount: running,
      totalHosts: total,
      missingHosts: missing,
      primaryUrl: combinedPlatformUrl(
        row.platform,
        row.filter,
        '"fc_machine_type" = "host" AND "state" = "LAB_RUNNING"',
      ),
      secondaryText:
        missing > 0
          ? `${missing.toLocaleString()} missing ${missing === 1 ? 'host' : 'hosts'}`
          : 'All hosts online',
      secondaryUrl:
        missing > 0
          ? combinedPlatformUrl(
              row.platform,
              row.filter,
              '"fc_machine_type" = "host" AND "state" = "LAB_MISSING"',
            )
          : null,
    };
  }
  const busy = row.busyCount ?? 0;
  const idle = row.idleCount ?? 0;
  if (busy + idle === 0) return null;
  const pct = row.total
    ? formatHealthyPercentage((busy / row.total) * 100)
    : '';
  return {
    kind: 'lease',
    label: 'Leased',
    primaryCount: busy,
    totalHosts: null,
    missingHosts: 0,
    primaryUrl: null,
    secondaryText: `${pct ? `${pct} · ` : ''}${idle.toLocaleString()} idle`,
    secondaryUrl: null,
  };
}
