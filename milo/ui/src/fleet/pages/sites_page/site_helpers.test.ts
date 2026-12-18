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
  HostingType,
  PhysicalSite,
  Platform,
  PlatformDeviceFilter,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import {
  ALL_SITE_PLATFORMS,
  applyPlatformDraftPatch,
  buildPlatformFilters,
  computeSitePlatformRollup,
  filterAndSortSites,
  findPhysicalSiteById,
  formatHealthTooltip,
  formatHealthyPercentage,
  formatHostingBadge,
  formatPlatformSelectionLabel,
  formatSiteUpdatedAt,
  getCampusMapsUrl,
  getLabstopUrl,
  getPlatformDevicesUrl,
  getPlatformOverviewBreakdown,
  getPlatformOverviewCapacity,
  getPlatformRepairsUrl,
  getSharedHostingBadge,
  getSiteDisplayTitle,
  getSnipItShortlinkLabel,
  isAndroidRepairQueueDefaultSite,
  isPdeioSite,
  isPteSite,
  normalizeSiteImageUrl,
  parseSiteImageUrlsInput,
  patchSitesUrlParams,
  PDEIO_SITE_PLATFORMS,
  platformFiltersToDraftMap,
  platformFiltersToMap,
  PTE_SITE_PLATFORMS,
  resolvePlatformRepairSites,
  resolveSitesPageUrlFilters,
} from './site_helpers';

describe('site_helpers', () => {
  it('normalizes Campus Maps URLs to 3-segment building POI selection links', () => {
    expect(getCampusMapsUrl('US-PAO-EM25')).toBe(
      'https://goto.google.com/where/?id=US-PAO-EM25',
    );
    expect(getCampusMapsUrl('US-PAO-EM25-1')).toBe(
      'https://goto.google.com/where/?id=US-PAO-EM25',
    );
    expect(getCampusMapsUrl('IN-BLR-BCPC-9-9009')).toBe(
      'https://goto.google.com/where/?id=IN-BLR-BCPC',
    );
    expect(getCampusMapsUrl('EM25')).toBe(
      'https://goto.google.com/where/?id=EM25',
    );
    expect(getCampusMapsUrl('   ')).toBeNull();
  });

  it('formats updatedAt timestamps to ISO YYYY-MM-DD', () => {
    expect(formatSiteUpdatedAt('2026-11-05T20:15:00Z')).toBe('2026-11-05');
    expect(formatSiteUpdatedAt(undefined)).toBeNull();
    expect(formatSiteUpdatedAt('invalid-date')).toBeNull();
  });

  it('builds platform-specific device list URLs with encoded filters', () => {
    expect(
      getPlatformDevicesUrl(Platform.CHROMEOS, 'labels.zone = "ZONE_SFO36_OS"'),
    ).toBe(
      '/ui/fleet/p/chromeos/devices?filters=labels.zone+%3D+%22ZONE_SFO36_OS%22',
    );
    expect(
      getPlatformDevicesUrl(Platform.ANDROID, 'lab_name = "sjc-mdpt9"'),
    ).toBe('/ui/fleet/p/android/devices?filters=lab_name+%3D+%22sjc-mdpt9%22');
    expect(
      getPlatformDevicesUrl(Platform.CHROMIUM, 'ufs_zone = "SFO36_BROWSER"'),
    ).toBe(
      '/ui/fleet/p/chromium/devices?filters=ufs_zone+%3D+%22SFO36_BROWSER%22',
    );
    expect(getPlatformDevicesUrl(Platform.CHROMEOS, '   ')).toBeNull();
  });

  it('computes multi-platform device rollup totals, share percentages, and weighted health', () => {
    const rollup = computeSitePlatformRollup([
      {
        platform: Platform.CHROMEOS,
        filter: 'labels.zone = "ZONE_SFO36_OS"',
        total: 300,
        healthyCount: 270,
        brokenCount: 30,
        isLoading: false,
        isError: false,
      },
      {
        platform: Platform.ANDROID,
        filter: 'lab_name = "sjc-mdpt9"',
        total: 100,
        healthyCount: 70,
        brokenCount: 15,
        isLoading: false,
        isError: false,
      },
      {
        platform: Platform.CHROMIUM,
        filter: 'ufs_zone = "SFO36_BROWSER"',
        total: 100,
        healthyCount: null,
        brokenCount: null,
        isHealthTbd: true,
        isLoading: false,
        isError: false,
      },
    ]);

    expect(rollup.totalDevices).toBe(500);
    expect(rollup.totalBroken).toBe(45);
    // Weighted across ChromeOS (270/300) + Android (70/100) = 340/400 = 85.0%
    expect(rollup.overallHealthyPercent).toBe(85);
    expect(formatHealthyPercentage(rollup.overallHealthyPercent!)).toBe(
      '85.0%',
    );
    expect(rollup.isAllHealthTbd).toBe(false);
    expect(
      rollup.rows.map((r) => [
        r.label,
        r.sharePercent,
        r.healthyPercent,
        r.brokenCount,
      ]),
    ).toEqual([
      ['ChromeOS', 60, 90, 30],
      ['Android', 20, 70, 15],
      ['Browser', 20, null, null],
    ]);
  });

  it('withholds rollup totals when any platform is loading or errored', () => {
    const partialError = computeSitePlatformRollup([
      {
        platform: Platform.CHROMEOS,
        filter: 'labels.zone = "ZONE_SFO36_OS"',
        total: 300,
        healthyCount: 270,
        brokenCount: 30,
        isLoading: false,
        isError: false,
      },
      {
        platform: Platform.CHROMIUM,
        filter: 'ufs_zone = "SFO36_BROWSER"',
        total: null,
        healthyCount: null,
        brokenCount: null,
        isHealthTbd: true,
        isLoading: false,
        isError: true,
      },
    ]);
    expect(partialError.isAnyError).toBe(true);
    expect(partialError.totalDevices).toBeNull();
    expect(partialError.totalBroken).toBeNull();
    expect(partialError.overallHealthyPercent).toBeNull();
    expect(partialError.rows[0].total).toBe(300);
    expect(partialError.rows[0].brokenCount).toBe(30);

    const partialLoading = computeSitePlatformRollup([
      {
        platform: Platform.CHROMEOS,
        filter: 'labels.zone = "ZONE_SFO36_OS"',
        total: 300,
        healthyCount: 270,
        brokenCount: 30,
        isLoading: false,
        isError: false,
      },
      {
        platform: Platform.ANDROID,
        filter: 'lab_name = "sjc-mdpt9"',
        total: null,
        healthyCount: null,
        brokenCount: null,
        isLoading: true,
        isError: false,
      },
    ]);
    expect(partialLoading.isAnyLoading).toBe(true);
    expect(partialLoading.totalDevices).toBeNull();
    expect(partialLoading.totalBroken).toBeNull();
    expect(partialLoading.overallHealthyPercent).toBeNull();
  });

  it('formats accurate health tooltips for single platforms, rollups, and edge cases', () => {
    const rollup = computeSitePlatformRollup([
      {
        platform: Platform.CHROMEOS,
        filter: 'labels.zone = "ZONE_SFO36_OS"',
        total: 19477,
        healthyCount: 17714,
        isLoading: false,
        isError: false,
      },
      {
        platform: Platform.ANDROID,
        filter: 'lab_name = "sjc-mdpt9"',
        total: 100,
        healthyCount: 70,
        isLoading: false,
        isError: false,
      },
      {
        platform: Platform.CHROMIUM,
        filter: 'ufs_zone = "SFO36_BROWSER"',
        total: 6685,
        healthyCount: null,
        isHealthTbd: true,
        isLoading: false,
        isError: false,
      },
    ]);

    expect(formatHealthTooltip(rollup.rows[0])).toBe(
      '90.9% healthy · 17,714 / 19,477 devices (ready or recovering)',
    );
    expect(formatHealthTooltip(rollup.rows[1])).toBe(
      '70.0% in service · 70 / 100 devices',
    );
    expect(formatHealthTooltip(rollup.rows[2])).toBeNull();
    expect(formatHealthTooltip(rollup)).toBe(
      '90.8% healthy or in service · 17,784 / 19,577 devices ' +
        '(ChromeOS ready or recovering, Android in service) · ' +
        'excludes Browser (health TBD)',
    );

    const crosAndBrowser = computeSitePlatformRollup([
      {
        platform: Platform.CHROMEOS,
        filter: 'labels.zone = "ZONE_A"',
        total: 15409,
        healthyCount: 13976,
        isLoading: false,
        isError: false,
      },
      {
        platform: Platform.CHROMIUM,
        filter: 'ufs_zone = "ZONE_B"',
        total: 6685,
        healthyCount: null,
        isHealthTbd: true,
        isLoading: false,
        isError: false,
      },
    ]);
    expect(formatHealthTooltip(crosAndBrowser)).toBe(
      '90.7% healthy · 13,976 / 15,409 devices (ready or recovering) · excludes Browser (health TBD)',
    );

    const singleDevice = computeSitePlatformRollup([
      {
        platform: Platform.ANDROID,
        filter: 'lab_name = "tiny"',
        total: 1,
        healthyCount: 1,
        isLoading: false,
        isError: false,
      },
    ]);
    expect(formatHealthTooltip(singleDevice)).toBe(
      '100.0% in service · 1 / 1 device',
    );

    const zeroHealthy = computeSitePlatformRollup([
      {
        platform: Platform.CHROMEOS,
        filter: 'labels.zone = "DOWN"',
        total: 10,
        healthyCount: 0,
        isLoading: false,
        isError: false,
      },
    ]);
    expect(formatHealthTooltip(zeroHealthy.rows[0])).toBe(
      '0.0% healthy · 0 / 10 devices (ready or recovering)',
    );

    const clamped = computeSitePlatformRollup([
      {
        platform: Platform.CHROMEOS,
        filter: 'labels.zone = "OVER"',
        total: 100,
        healthyCount: 120,
        isLoading: false,
        isError: false,
      },
      {
        platform: Platform.ANDROID,
        filter: 'lab_name = "UNDER"',
        total: 100,
        healthyCount: -5,
        isLoading: false,
        isError: false,
      },
    ]);
    expect(formatHealthTooltip(clamped.rows[0])).toBe(
      '100.0% healthy · 100 / 100 devices (ready or recovering)',
    );
    expect(formatHealthTooltip(clamped.rows[1])).toBe(
      '0.0% in service · 0 / 100 devices',
    );
    expect(formatHealthTooltip(clamped)).toBe(
      '50.0% healthy or in service · 100 / 200 devices (ChromeOS ready or recovering, Android in service)',
    );

    const zeroTotal = computeSitePlatformRollup([
      {
        platform: Platform.CHROMEOS,
        filter: 'labels.zone = "EMPTY"',
        total: 0,
        healthyCount: 0,
        isLoading: false,
        isError: false,
      },
    ]);
    expect(formatHealthTooltip(zeroTotal.rows[0])).toBeNull();
    expect(formatHealthTooltip(zeroTotal)).toBeNull();

    // Missing platform/count context (e.g. breakdown table cell) returns null.
    expect(formatHealthTooltip({ healthyPercent: 90.9 })).toBeNull();
    expect(formatHealthTooltip({})).toBeNull();
  });

  it('round-trips non-empty platformFilters in canonical platform order', () => {
    const filters = [
      PlatformDeviceFilter.fromPartial({
        platform: Platform.CHROMIUM,
        filter: ' ufs_zone = "ATL97" ',
      }),
      PlatformDeviceFilter.fromPartial({
        platform: Platform.CHROMEOS,
        filter: ' labels.zone = "ZONE_SFO36_OS" ',
      }),
    ];
    const map = platformFiltersToMap(filters);
    expect(map).toEqual({
      [Platform.CHROMEOS]: 'labels.zone = "ZONE_SFO36_OS"',
      [Platform.CHROMIUM]: 'ufs_zone = "ATL97"',
    });
    expect(buildPlatformFilters(map)).toEqual([
      PlatformDeviceFilter.fromPartial({
        platform: Platform.CHROMEOS,
        filter: 'labels.zone = "ZONE_SFO36_OS"',
      }),
      PlatformDeviceFilter.fromPartial({
        platform: Platform.CHROMIUM,
        filter: 'ufs_zone = "ATL97"',
      }),
    ]);
  });

  it('filters sites by platform filter and fuzzy query', () => {
    const sites = [
      PhysicalSite.fromPartial({
        id: 'EM25',
        name: 'Palo Alto EM25',
        platformFilters: [
          { platform: Platform.CHROMEOS, filter: 'labels.zone = "EM25"' },
        ],
      }),
      PhysicalSite.fromPartial({
        id: 'MTV',
        name: 'Mountain View MTV',
        platformFilters: [
          { platform: Platform.ANDROID, filter: 'lab_name = "mtv"' },
        ],
      }),
    ];
    expect(
      filterAndSortSites(sites, '', Platform.CHROMEOS).map((s) => s.id),
    ).toEqual(['EM25']);
    expect(
      filterAndSortSites(sites, '', Platform.ANDROID).map((s) => s.id),
    ).toEqual(['MTV']);
  });

  it('resolves and sorts platform repair sites by broken count', () => {
    const repairSites = [
      PhysicalSite.fromPartial({
        id: 'SITE-ALPHA',
        name: 'Alpha Lab',
        platformFilters: [
          { platform: Platform.ANDROID, filter: 'lab_name = "alpha"' },
        ],
      }),
      PhysicalSite.fromPartial({
        id: 'SITE-BETA',
        name: 'Beta Lab (SITE-BETA)',
        platformFilters: [
          { platform: Platform.ANDROID, filter: 'lab_name = "beta"' },
        ],
      }),
    ];
    expect(
      resolvePlatformRepairSites(repairSites, Platform.ANDROID, {
        'SITE-ALPHA': 4,
        'SITE-BETA': 15,
      }),
    ).toEqual([
      {
        id: 'SITE-BETA',
        displayName: 'Beta Lab (SITE-BETA)',
        label: 'Beta Lab (SITE-BETA) · 15 broken',
        filter: 'lab_name = "beta"',
        brokenCount: 15,
      },
      {
        id: 'SITE-ALPHA',
        displayName: 'Alpha Lab (SITE-ALPHA)',
        label: 'Alpha Lab (SITE-ALPHA) · 4 broken',
        filter: 'lab_name = "alpha"',
        brokenCount: 4,
      },
    ]);

    // Omitted brokenCounts omits the suffix and keeps alphabetical order.
    expect(resolvePlatformRepairSites(repairSites, Platform.ANDROID)).toEqual([
      {
        id: 'SITE-ALPHA',
        displayName: 'Alpha Lab (SITE-ALPHA)',
        label: 'Alpha Lab (SITE-ALPHA)',
        filter: 'lab_name = "alpha"',
        brokenCount: null,
      },
      {
        id: 'SITE-BETA',
        displayName: 'Beta Lab (SITE-BETA)',
        label: 'Beta Lab (SITE-BETA)',
        filter: 'lab_name = "beta"',
        brokenCount: null,
      },
    ]);

    // Zero broken count formats explicitly and sorts ahead of null counts.
    expect(
      resolvePlatformRepairSites(repairSites, Platform.ANDROID, {
        'SITE-ALPHA': null,
        'SITE-BETA': 0,
      }).map((o) => [o.id, o.displayName, o.label, o.brokenCount]),
    ).toEqual([
      [
        'SITE-BETA',
        'Beta Lab (SITE-BETA)',
        'Beta Lab (SITE-BETA) · 0 broken',
        0,
      ],
      ['SITE-ALPHA', 'Alpha Lab (SITE-ALPHA)', 'Alpha Lab (SITE-ALPHA)', null],
    ]);

    // Tied broken counts preserve alphabetical order by site name and ID.
    expect(
      resolvePlatformRepairSites(repairSites, Platform.ANDROID, {
        'SITE-ALPHA': 5,
        'SITE-BETA': 5,
      }).map((o) => o.id),
    ).toEqual(['SITE-ALPHA', 'SITE-BETA']);
  });

  it('matches MDPT9 case-insensitively as the default Android repair queue site', () => {
    expect(isAndroidRepairQueueDefaultSite('US-SJC-MDPT9')).toBe(true);
    expect(isAndroidRepairQueueDefaultSite('us-sjc-mdpt9')).toBe(true);
    expect(isAndroidRepairQueueDefaultSite('  Us-Sjc-Mdpt9  ')).toBe(true);
    expect(isAndroidRepairQueueDefaultSite('US-PAO-EM25')).toBe(false);
    expect(isAndroidRepairQueueDefaultSite('')).toBe(false);
    expect(isAndroidRepairQueueDefaultSite(null)).toBe(false);
    expect(isAndroidRepairQueueDefaultSite(undefined)).toBe(false);
  });

  it('builds manual repair queue URLs for supported platforms', () => {
    expect(getPlatformRepairsUrl(Platform.CHROMEOS, 'SITE-ALPHA')).toBe(
      '/ui/fleet/p/chromeos/repairs?site=SITE-ALPHA',
    );
    expect(getPlatformRepairsUrl(Platform.ANDROID, 'SITE-BETA')).toBe(
      '/ui/fleet/p/android/repairs?site=SITE-BETA',
    );
    expect(getPlatformRepairsUrl(Platform.ANDROID, 'US-SJC-MDPT9')).toBe(
      '/ui/fleet/p/android/repairs?site=US-SJC-MDPT9&view=queue',
    );
    expect(getPlatformRepairsUrl(Platform.ANDROID, 'us-sjc-mdpt9')).toBe(
      '/ui/fleet/p/android/repairs?site=us-sjc-mdpt9&view=queue',
    );
    expect(getPlatformRepairsUrl(Platform.CHROMIUM, 'SITE-ALPHA')).toBeNull();
    expect(getPlatformRepairsUrl(Platform.ANDROID, '')).toBeNull();
    expect(getPlatformRepairsUrl(Platform.CHROMEOS, '   ')).toBeNull();
  });

  it('normalizes SnipIt shortlinks and URLs for facility photos', () => {
    expect(normalizeSiteImageUrl('screen/ddNrsT8xfFq4nJa')).toBe(
      'https://screenshot.googleplex.com/ddNrsT8xfFq4nJa.png',
    );
    expect(normalizeSiteImageUrl('screen/ddNrsT8xfFq4nJa/')).toBe(
      'https://screenshot.googleplex.com/ddNrsT8xfFq4nJa.png',
    );
    expect(normalizeSiteImageUrl('http://screen/ddNrsT8xfFq4nJa/')).toBe(
      'https://screenshot.googleplex.com/ddNrsT8xfFq4nJa.png',
    );
    expect(
      normalizeSiteImageUrl('https://screenshot.googleplex.com/abc123_XY'),
    ).toBe('https://screenshot.googleplex.com/abc123_XY.png');
    expect(normalizeSiteImageUrl('not-a-url')).toBeNull();
    expect(
      parseSiteImageUrlsInput('screen/imgOne, https://example.com/lab.jpg'),
    ).toEqual([
      'https://screenshot.googleplex.com/imgOne.png',
      'https://example.com/lab.jpg',
    ]);
    expect(
      getSnipItShortlinkLabel('https://screenshot.googleplex.com/imgOne.png'),
    ).toBe('screen/imgOne');

    const safeSvg =
      'data:image/svg+xml;charset=utf-8,%3Csvg%20xmlns%3D%22http%3A%2F%2Fwww.w3.org%2F2000%2Fsvg%22%2F%3E#mock-aisle.svg';
    expect(normalizeSiteImageUrl(safeSvg)).toBe(safeSvg);
    expect(getSnipItShortlinkLabel(safeSvg)).toBe('mock-aisle.svg');
    expect(
      getSnipItShortlinkLabel('data:image/svg+xml;charset=utf-8,%3Csvg%2F%3E'),
    ).toBe('Inline facility photo');
    expect(
      normalizeSiteImageUrl(
        'data:image/svg+xml;charset=utf-8,%3Csvg%3E%3Cscript%3Ealert(1)%3C%2Fscript%3E%3C%2Fsvg%3E',
      ),
    ).toBeNull();
    expect(
      normalizeSiteImageUrl(
        'data:image/svg+xml;charset=utf-8,%3Csvg%20onload%3Dalert(1)%2F%3E',
      ),
    ).toBeNull();
  });

  it('formats per-platform overview breakdown and host/lease capacity with deep links', () => {
    const rollup = computeSitePlatformRollup([
      {
        platform: Platform.CHROMEOS,
        filter: 'labels."ufs_zone" = "ZONE_TEST_OS"',
        total: 100,
        healthyCount: 90,
        readyCount: 80,
        recoveringCount: 10,
        needManualRepairCount: 6,
        busyCount: 40,
        idleCount: 60,
        isLoading: false,
        isError: false,
      },
      {
        platform: Platform.ANDROID,
        filter: '"lab_name" = "lab-wear-test"',
        total: 50,
        healthyCount: 45,
        recoveringCount: 2,
        needManualRepairCount: 3,
        totalHosts: 10,
        missingHosts: 1,
        isLoading: false,
        isError: false,
      },
    ]);
    const crosB = getPlatformOverviewBreakdown(rollup.rows[0]);
    expect(crosB).toMatchObject({
      healthyLabel: 'Healthy',
      healthyCount: 90,
      healthySubText: '80 ready · 10 recovering',
      repairCount: 6,
      repairSubText: '6.0% of ChromeOS',
    });
    expect(crosB?.repairUrl).toContain('needs_manual_repair');
    const crosCap = getPlatformOverviewCapacity(rollup.rows[0]);
    expect(crosCap).toMatchObject({
      kind: 'lease',
      label: 'Leased',
      primaryCount: 40,
      secondaryText: '40.0% · 60 idle',
    });

    const andB = getPlatformOverviewBreakdown(rollup.rows[1]);
    expect(andB).toMatchObject({
      healthyLabel: 'In service',
      healthyCount: 45,
      healthySubText: '2 auto-maintenance',
      repairCount: 3,
      repairSubText: '6.0% of Android',
    });
    const andCap = getPlatformOverviewCapacity(rollup.rows[1]);
    expect(andCap).toMatchObject({
      kind: 'hosts',
      label: 'Hosts running',
      primaryCount: 9,
      totalHosts: 10,
      missingHosts: 1,
      secondaryText: '1 missing host',
    });
    expect(andCap?.secondaryUrl).toContain('LAB_MISSING');
  });

  it('finds a physical site by exact or case-insensitive site ID', () => {
    const sites = [
      PhysicalSite.fromPartial({ id: 'US-PAO-EM25', name: 'Palo Alto EM25' }),
      PhysicalSite.fromPartial({ id: 'MTV', name: 'Mountain View MTV' }),
    ];
    expect(findPhysicalSiteById(sites, 'US-PAO-EM25')?.name).toBe(
      'Palo Alto EM25',
    );
    expect(findPhysicalSiteById(sites, 'us-pao-em25')?.id).toBe('US-PAO-EM25');
    expect(findPhysicalSiteById(sites, '  mtv  ')?.id).toBe('MTV');
    expect(findPhysicalSiteById(sites, 'UNKNOWN')).toBeUndefined();
    expect(findPhysicalSiteById(sites, undefined)).toBeUndefined();
    expect(
      findPhysicalSiteById(
        [{ name: 'Incomplete' } as unknown as PhysicalSite, ...sites],
        'us-pao-em25',
      )?.id,
    ).toBe('US-PAO-EM25');
  });

  it('formats SLaaS hosting badges and promotes shared multi-platform badges', () => {
    const H = HostingType;
    expect(formatHostingBadge(H.HOSTING_TYPE_UNSPECIFIED)).toBeNull();
    expect(formatHostingBadge(H.HOSTING_TYPE_DEDICATED)).toBeNull();
    expect(formatHostingBadge(H.HOSTING_TYPE_SLAAS, 'OmniLab')).toEqual({
      label: 'SLaaS · OmniLab',
      tooltip: 'Satellite-Lab-as-a-Service (supported by OmniLab)',
      tone: 'special',
    });

    // Mixed site returns null so only the SLaaS platform row shows a badge.
    expect(
      getSharedHostingBadge([
        { hostingType: H.HOSTING_TYPE_DEDICATED },
        { hostingType: H.HOSTING_TYPE_SLAAS, supportedBy: 'OmniLab' },
      ]),
    ).toBeNull();

    // Multi-platform site where all rows share SLaaS promotes once to Total.
    expect(
      getSharedHostingBadge([
        { hostingType: H.HOSTING_TYPE_SLAAS, supportedBy: 'OmniLab' },
        { hostingType: H.HOSTING_TYPE_SLAAS, supportedBy: 'OmniLab' },
      ])?.label,
    ).toBe('SLaaS · OmniLab');
  });

  it('filters sites by hosting type and supporting team search query', () => {
    const H = HostingType;
    const sites = [
      PhysicalSite.fromPartial({
        id: 'DEMO-CORE',
        name: 'Demo Core Lab',
        platformFilters: [
          { platform: Platform.CHROMEOS, filter: 'labels.zone = "ZONE_DEMO"' },
        ],
      }),
      PhysicalSite.fromPartial({
        id: 'DEMO-MIXED',
        name: 'Demo Mixed Lab',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: 'labels.zone = "ZONE_DEMO_2"',
            hostingType: H.HOSTING_TYPE_DEDICATED,
          },
          {
            platform: Platform.ANDROID,
            filter: '"lab_name" = "slaas-demo"',
            hostingType: H.HOSTING_TYPE_SLAAS,
            supportedBy: 'OmniLab',
          },
        ],
      }),
    ];
    expect(
      filterAndSortSites(sites, '', null, H.HOSTING_TYPE_SLAAS).map(
        (s) => s.id,
      ),
    ).toEqual(['DEMO-MIXED']);
    expect(
      filterAndSortSites(sites, '', Platform.CHROMEOS, H.HOSTING_TYPE_SLAAS),
    ).toEqual([]);
    expect(
      filterAndSortSites(sites, '', null, H.HOSTING_TYPE_DEDICATED).map(
        (s) => s.id,
      ),
    ).toEqual(['DEMO-CORE', 'DEMO-MIXED']);
    const withBlankSlaas = [
      ...sites,
      PhysicalSite.fromPartial({
        id: 'DEMO-BLANK',
        name: 'Demo Blank Lab',
        platformFilters: [
          {
            platform: Platform.ANDROID,
            filter: '   ',
            hostingType: H.HOSTING_TYPE_SLAAS,
            supportedBy: 'OmniLab',
          },
        ],
      }),
    ];
    expect(
      filterAndSortSites(withBlankSlaas, 'omnilab').map((s) => s.id),
    ).toEqual(['DEMO-MIXED']);
  });

  it('round-trips hostingType/supportedBy drafts and auto-suggests SLaaS for Android slaas filters', () => {
    const H = HostingType;
    const filters = [
      PlatformDeviceFilter.fromPartial({
        platform: Platform.ANDROID,
        filter: '"lab_name" = "slaas-demo"',
        hostingType: H.HOSTING_TYPE_SLAAS,
        supportedBy: ' OmniLab ',
      }),
    ];
    const drafts = platformFiltersToDraftMap(filters);
    expect(buildPlatformFilters(drafts)).toEqual([
      PlatformDeviceFilter.fromPartial({
        platform: Platform.ANDROID,
        filter: '"lab_name" = "slaas-demo"',
        hostingType: H.HOSTING_TYPE_SLAAS,
        supportedBy: 'OmniLab',
      }),
    ]);

    const suggested = applyPlatformDraftPatch({}, Platform.ANDROID, {
      filter: '"lab_name" = "slaas-demo"',
    });
    expect(suggested[Platform.ANDROID]).toEqual({
      filter: '"lab_name" = "slaas-demo"',
      hostingType: H.HOSTING_TYPE_SLAAS,
      supportedBy: 'OmniLab',
    });

    const nonSlaas = applyPlatformDraftPatch({}, Platform.ANDROID, {
      filter: '"lab_name" = "notslaas-demo"',
    });
    expect(nonSlaas[Platform.ANDROID]).toEqual({
      filter: '"lab_name" = "notslaas-demo"',
      hostingType: H.HOSTING_TYPE_UNSPECIFIED,
      supportedBy: '',
    });

    const omittedEnumDrafts = platformFiltersToDraftMap([
      {
        platform: Platform.ANDROID,
        filter: '"lab_name" = "legacy"',
        supportedBy: '',
      } as unknown as PlatformDeviceFilter,
    ]);
    expect(omittedEnumDrafts[Platform.ANDROID]?.hostingType).toBe(
      H.HOSTING_TYPE_UNSPECIFIED,
    );
    expect(
      applyPlatformDraftPatch(omittedEnumDrafts, Platform.ANDROID, {
        filter: '"lab_name" = "slaas-demo"',
      })[Platform.ANDROID]?.hostingType,
    ).toBe(H.HOSTING_TYPE_SLAAS);

    // Explicitly marking Dedicated prevents subsequent filter edits from
    // re-enabling SLaaS auto-suggestion.
    const explicitDedicated = applyPlatformDraftPatch(
      suggested,
      Platform.ANDROID,
      { hostingType: H.HOSTING_TYPE_DEDICATED, supportedBy: '' },
    );
    expect(
      applyPlatformDraftPatch(explicitDedicated, Platform.ANDROID, {
        filter: '"lab_name" = "slaas-demo-2"',
      })[Platform.ANDROID],
    ).toEqual({
      filter: '"lab_name" = "slaas-demo-2"',
      hostingType: H.HOSTING_TYPE_DEDICATED,
      supportedBy: '',
    });
  });

  it('builds Pixel device, repair, overview breakdown, and host capacity deep links', () => {
    expect(
      getPlatformDevicesUrl(Platform.PIXEL, '"lab_name" = "custom-lab"'),
    ).toBe(
      '/ui/fleet/p/pixel/devices?filters=%22lab_name%22+%3D+%22custom-lab%22',
    );
    expect(getPlatformRepairsUrl(Platform.PIXEL, 'DEMO-PIXEL')).toBe(
      '/ui/fleet/p/pixel/repairs?site=DEMO-PIXEL',
    );

    const rollup = computeSitePlatformRollup(
      [
        {
          platform: Platform.PIXEL,
          filter: '"lab_name" = "custom-lab"',
          total: 100,
          healthyCount: 85,
          brokenCount: 10,
          recoveringCount: 5,
          needManualRepairCount: 10,
          totalHosts: 20,
          runningHosts: 18,
          missingHosts: 2,
          isLoading: false,
          isError: false,
        },
      ],
      'DEMO-PIXEL',
    );
    expect(rollup.rows).toHaveLength(1);
    expect(rollup.rows[0].label).toBe('Pixel');
    expect(rollup.rows[0].repairsUrl).toBe(
      '/ui/fleet/p/pixel/repairs?site=DEMO-PIXEL',
    );

    const breakdown = getPlatformOverviewBreakdown(rollup.rows[0]);
    expect(breakdown).toMatchObject({
      healthyLabel: 'In service',
      healthyCount: 85,
      healthySubText: '5 auto-maintenance',
      repairCount: 10,
      repairSubText: '10.0% of Pixel',
    });
    expect(breakdown?.repairUrl).toContain(
      '/ui/fleet/p/pixel/devices?filters=',
    );

    const cap = getPlatformOverviewCapacity(rollup.rows[0]);
    expect(cap).toMatchObject({
      kind: 'hosts',
      primaryCount: 18,
      totalHosts: 20,
      missingHosts: 2,
      secondaryText: '2 missing hosts',
    });
    expect(cap?.primaryUrl).toContain('/ui/fleet/p/pixel/devices?filters=');
    expect(cap?.secondaryUrl).toContain('/ui/fleet/p/pixel/devices?filters=');
  });

  it('builds Labstop links using building code or PTE search fallback', () => {
    expect(getLabstopUrl('US-TST-SITE1')).toBe(
      'https://goto.google.com/labstop/labs?building=US-TST-SITE1',
    );
    expect(getLabstopUrl('US-TST-SITE1-1')).toBe(
      'https://goto.google.com/labstop/labs?building=US-TST-SITE1',
    );
    expect(getLabstopUrl('DEMO-PIXEL')).toBe(
      'https://goto.google.com/labstop/labs?search=DEMO-PIXEL&organization=PTE',
    );
    expect(getLabstopUrl('   ')).toBeNull();
  });

  it('filters sites by multi-select platforms and formats preset labels', () => {
    const pdeioOnly = PhysicalSite.fromPartial({
      id: 'DEMO-PDEIO',
      name: 'Demo PDEIO Lab',
      platformFilters: [
        { platform: Platform.ANDROID, filter: '"lab_name" = "custom-lab"' },
      ],
    });
    const pixelOnly = PhysicalSite.fromPartial({
      id: 'DEMO-PIXEL',
      name: 'Demo Pixel Lab',
      platformFilters: [
        { platform: Platform.PIXEL, filter: '"lab_name" = "custom-lab"' },
      ],
    });
    const hybrid = PhysicalSite.fromPartial({
      id: 'DEMO-HYBRID',
      name: 'Demo Hybrid Lab',
      platformFilters: [
        { platform: Platform.CHROMEOS, filter: 'labels.zone = "ZONE_DEMO"' },
        { platform: Platform.PIXEL, filter: '"lab_name" = "custom-lab"' },
      ],
    });
    const unconfigured = PhysicalSite.fromPartial({
      id: 'DEMO-EMPTY',
      name: 'Demo Empty Lab',
    });
    const sites = [pdeioOnly, pixelOnly, hybrid, unconfigured];

    expect(isPteSite(pixelOnly)).toBe(true);
    expect(isPdeioSite(pixelOnly)).toBe(false);
    expect(isPteSite(hybrid)).toBe(true);
    expect(isPdeioSite(hybrid)).toBe(true);
    expect(isPdeioSite(unconfigured)).toBe(true);

    expect(
      filterAndSortSites(sites, '', PDEIO_SITE_PLATFORMS).map((s) => s.id),
    ).toEqual(['DEMO-EMPTY', 'DEMO-HYBRID', 'DEMO-PDEIO']);
    expect(
      filterAndSortSites(sites, '', PTE_SITE_PLATFORMS).map((s) => s.id),
    ).toEqual(['DEMO-HYBRID', 'DEMO-PIXEL']);
    expect(
      filterAndSortSites(sites, '', ALL_SITE_PLATFORMS).map((s) => s.id),
    ).toEqual(['DEMO-EMPTY', 'DEMO-HYBRID', 'DEMO-PDEIO', 'DEMO-PIXEL']);
    expect(
      filterAndSortSites(sites, '', [Platform.ANDROID, Platform.PIXEL]).map(
        (s) => s.id,
      ),
    ).toEqual(['DEMO-HYBRID', 'DEMO-PDEIO', 'DEMO-PIXEL']);

    expect(formatPlatformSelectionLabel(PDEIO_SITE_PLATFORMS)).toBe(
      'Platform: PDEIO',
    );
    expect(formatPlatformSelectionLabel(PTE_SITE_PLATFORMS)).toBe(
      'Platform: PTE',
    );
    expect(formatPlatformSelectionLabel(ALL_SITE_PLATFORMS)).toBe(
      'Platform: All',
    );
    expect(formatPlatformSelectionLabel([Platform.CHROMEOS])).toBe(
      'Platform: ChromeOS',
    );
    expect(
      formatPlatformSelectionLabel([Platform.ANDROID, Platform.PIXEL]),
    ).toBe('Platform: 2 selected');
  });

  it('resolves and patches multi-select ?platform= URL params without ?org=', () => {
    expect(resolveSitesPageUrlFilters(new URLSearchParams())).toEqual({
      selectedPlatforms: PDEIO_SITE_PLATFORMS,
      hostingFilter: null,
    });
    expect(
      resolveSitesPageUrlFilters(
        new URLSearchParams('platform=pixel&hosting=slaas'),
      ),
    ).toEqual({
      selectedPlatforms: PTE_SITE_PLATFORMS,
      hostingFilter: null,
    });
    expect(
      resolveSitesPageUrlFilters(new URLSearchParams('platform=all')),
    ).toEqual({
      selectedPlatforms: ALL_SITE_PLATFORMS,
      hostingFilter: null,
    });
    expect(
      resolveSitesPageUrlFilters(
        new URLSearchParams('platform=chromeos,android&hosting=slaas'),
      ),
    ).toEqual({
      selectedPlatforms: [Platform.CHROMEOS, Platform.ANDROID],
      hostingFilter: HostingType.HOSTING_TYPE_SLAAS,
    });
    expect(
      resolveSitesPageUrlFilters(
        new URLSearchParams('platform=pixel&platform=android'),
      ).selectedPlatforms,
    ).toEqual([Platform.ANDROID, Platform.PIXEL]);

    expect(
      patchSitesUrlParams(new URLSearchParams(), {
        togglePlatform: Platform.PIXEL,
      }).toString(),
    ).toBe('platform=all');
    expect(
      patchSitesUrlParams(new URLSearchParams(), {
        togglePlatform: Platform.CHROMEOS,
      }).toString(),
    ).toBe('platform=android%2Cchromium');
    expect(
      patchSitesUrlParams(new URLSearchParams('platform=pixel'), {
        togglePlatform: Platform.PIXEL,
      }).toString(),
    ).toBe('');
    expect(
      patchSitesUrlParams(
        new URLSearchParams('platform=chromeos&hosting=slaas'),
        {
          platforms: PTE_SITE_PLATFORMS,
        },
      ).toString(),
    ).toBe('platform=pixel');
    expect(
      patchSitesUrlParams(
        new URLSearchParams('platform=chromeos&hosting=slaas'),
        { hosting: null },
      ).toString(),
    ).toBe('platform=chromeos');
  });

  it('leads site titles with building code, strips metro suffixes, derives filter metros, and matches metro search', () => {
    const withSuffixAndFilter = PhysicalSite.fromPartial({
      id: 'US-TST-SITE1',
      name: 'Demo Building 1 (TST99)',
      platformFilters: [
        {
          platform: Platform.CHROMEOS,
          filter: '(labels."zone" = "ZONE_TST99_OS")',
        },
      ],
    });
    expect(getSiteDisplayTitle(withSuffixAndFilter)).toEqual({
      primaryTitle: 'US-TST-SITE1',
      subtitle: 'Demo Building 1',
      metroTags: ['TST99'],
    });

    const filterOnlyMetro = PhysicalSite.fromPartial({
      id: 'US-TST-SITE2',
      name: 'Demo Building 2',
      platformFilters: [
        {
          platform: Platform.CHROMIUM,
          filter: '(ufs_zone = "TST42_BROWSER")',
        },
      ],
    });
    expect(getSiteDisplayTitle(filterOnlyMetro)).toEqual({
      primaryTitle: 'US-TST-SITE2',
      subtitle: 'Demo Building 2',
      metroTags: ['TST42'],
    });

    expect(
      filterAndSortSites([withSuffixAndFilter, filterOnlyMetro], 'TST42').map(
        (s) => s.id,
      ),
    ).toEqual(['US-TST-SITE2']);

    const pixelFilterNoise = PhysicalSite.fromPartial({
      id: 'US-TST-PTE1',
      name: 'Demo Pixel Lab',
      platformFilters: [
        {
          platform: Platform.PIXEL,
          filter:
            '("lab_name" = "dev1-lab" AND "pool" = "pte1" AND "model" = "pxl10")',
        },
      ],
    });
    expect(getSiteDisplayTitle(pixelFilterNoise).metroTags).toEqual([]);
  });
});
