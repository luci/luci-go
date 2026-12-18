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

import { enableAndroidRepairQueue } from '@/fleet/features';
import {
  CountDevicesRequest,
  HostingType,
  Platform,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { given } from './sites_page_given';
import { then } from './sites_page_then';
import { when } from './sites_page_when';

describe('<SitesPage /> (Full Page Integration)', () => {
  it('renders an empty state when no physical sites exist', async () => {
    given.sites([]);

    when.pageIsRendered();

    then.mainLandmarkIsVisible();
    await then.textIsVisible('No physical sites registered yet.');
  });

  it('renders physical site cards with multi-platform rollup counts, weighted health, device links, and Campus Maps links', async () => {
    given.platformCounts({
      chromeos: { total: 300, ready: 270 },
      android: { totalDevices: 100, inService: 70 },
    });
    given.sites([
      { id: 'MTV', name: 'Mountain View MTV' },
      { id: 'LAB2', name: 'Central Lab' },
      { id: 'LAB1', name: 'Central Lab' },
      {
        id: 'US-PAO-EM25',
        name: 'Palo Alto EM25',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: '(labels."zone" = "ZONE_SFO36_OS")',
          },
          {
            platform: Platform.ANDROID,
            filter: '("lab_name" = "sjc-mdpt9")',
          },
        ],
      },
    ]);

    given.featureFlag(enableAndroidRepairQueue, false);
    when.pageIsRendered();

    await then.siteCardIsVisible('Central Lab', 'LAB1');
    await then.siteCardIsVisible('Central Lab', 'LAB2');
    await then.siteCardIsVisible('Mountain View MTV', 'MTV');
    await then.siteCardIsVisible('Palo Alto EM25', 'US-PAO-EM25');
    await then.siteCardHasCampusMapsLink(
      'US-PAO-EM25',
      'https://goto.google.com/where/?id=US-PAO-EM25',
    );
    await then.siteCardHasLink(
      'US-PAO-EM25',
      '^US-PAO-EM25$',
      '/ui/fleet/sites/US-PAO-EM25',
    );
    await then.siteCardHasLink(
      'US-PAO-EM25',
      'Open site: Palo Alto EM25',
      '/ui/fleet/sites/US-PAO-EM25',
    );
    await then.siteCardShowsRollupTotal('US-PAO-EM25', '400', '85.0%', '60');
    await then.siteCardHasLink(
      'US-PAO-EM25',
      'ChromeOS devices',
      '/ui/fleet/p/chromeos/devices?filters=%28labels.%22zone%22+%3D+%22ZONE_SFO36_OS%22%29',
      '300',
    );
    await then.siteCardHasLink(
      'US-PAO-EM25',
      '30 ChromeOS repairs',
      '/ui/fleet/p/chromeos/repairs?site=US-PAO-EM25',
      '30',
    );
    await then.siteCardHasLink(
      'US-PAO-EM25',
      'Android devices',
      '/ui/fleet/p/android/devices?filters=%28%22lab_name%22+%3D+%22sjc-mdpt9%22%29',
      '100',
    );
    then.siteCardDoesNotHaveLink('US-PAO-EM25', 'Android repairs');
    await then.siteCardIdOrderIs(['LAB1', 'LAB2', 'MTV', 'US-PAO-EM25']);
    await then.textIsVisible('4 sites');
  });

  it('links Android repairs when enabled, renders 0 broken links, and shows em-dash on count RPC errors', async () => {
    given.sites([
      {
        id: 'US-PAO-EM25',
        name: 'Palo Alto EM25',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: '(labels."zone" = "ZONE_SFO36_OS")',
          },
          {
            platform: Platform.ANDROID,
            filter: '("lab_name" = "sjc-mdpt9")',
          },
          {
            platform: Platform.CHROMIUM,
            filter: '(ufs_zone = "SFO36_BROWSER")',
          },
        ],
      },
    ]);
    given.platformCounts({
      chromeos: { total: 50, ready: 50 },
      android: { totalDevices: 100, inService: 80, needManualRepair: 12 },
    });
    given.rpcError('CountBrowserDevices', 13, 'Browser count unavailable');
    given.featureFlag(enableAndroidRepairQueue, true);

    when.pageIsRendered();

    await then.siteCardHasLink(
      'US-PAO-EM25',
      '0 ChromeOS repairs',
      '/ui/fleet/p/chromeos/repairs?site=US-PAO-EM25',
      '0',
    );
    await then.siteCardHasLink(
      'US-PAO-EM25',
      '12 Android repairs',
      '/ui/fleet/p/android/repairs?site=US-PAO-EM25',
      '12',
    );
    await then.siteCardRowShowsError('US-PAO-EM25', 'Browser');
    await then.siteCardRowShowsError('US-PAO-EM25', 'Total');
    then.siteCardDoesNotHaveLink('US-PAO-EM25', 'Browser devices');
  });

  it('links MDPT9 Android broken count to view=queue while keeping non-MDPT9 sites on default metrics', async () => {
    given.sites([
      {
        id: 'US-SJC-MDPT9',
        name: 'San Jose Meadow Point 9',
        platformFilters: [
          {
            platform: Platform.ANDROID,
            filter: '("lab_name" = "sjc-mdpt9")',
          },
        ],
      },
      {
        id: 'US-PAO-EM25',
        name: 'Palo Alto EM25',
        platformFilters: [
          {
            platform: Platform.ANDROID,
            filter: '("lab_name" = "em25")',
          },
        ],
      },
    ]);
    given.platformCounts({
      android: { totalDevices: 100, inService: 80, needManualRepair: 12 },
    });
    given.featureFlag(enableAndroidRepairQueue, true);

    when.pageIsRendered();

    await then.siteCardHasLink(
      'US-SJC-MDPT9',
      '12 Android repairs',
      '/ui/fleet/p/android/repairs?site=US-SJC-MDPT9&view=queue',
      '12',
    );
    await then.siteCardHasLink(
      'US-PAO-EM25',
      '12 Android repairs',
      '/ui/fleet/p/android/repairs?site=US-PAO-EM25',
      '12',
    );
  });

  it('filters physical site cards by name, building code, or platform chip and supports clearing the filter', async () => {
    given.sites([
      {
        id: 'MTV',
        name: 'Mountain View MTV',
        platformFilters: [
          { platform: Platform.ANDROID, filter: '("lab_name" = "mtv")' },
        ],
      },
      {
        id: 'EM25',
        name: 'Palo Alto EM25',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: '(labels."zone" = "ZONE_SFO36_OS")',
          },
        ],
      },
    ]);

    when.pageIsRendered();
    await then.siteCardIsVisible('Mountain View MTV', 'MTV');

    await when.userSelectsPlatformFilter('Android');
    await then.siteCardIsVisible('Palo Alto EM25', 'EM25');
    then.siteCardIsNotVisible('Mountain View MTV');

    await when.userSelectsPlatformFilter('Android');
    await then.siteCardIsVisible('Mountain View MTV', 'MTV');

    await when.userSearchesSites('EM25');

    await then.siteCardIsVisible('Palo Alto EM25', 'EM25');
    await then.siteCardHighlightsSearchMatch('EM25', 'EM25');
    then.siteCardIsNotVisible('Mountain View MTV');
    await then.textIsVisible('1 site');

    await when.userSearchesSites('nonexistent');

    await then.textIsVisible('No sites match "nonexistent".');
    await when.userClicksButton('Clear filter');

    await then.siteCardIsVisible('Mountain View MTV', 'MTV');
    await then.siteCardIsVisible('Palo Alto EM25', 'EM25');
  });

  it('creates a new physical site with platform filters via the unified FilterBar and refreshes the sorted card grid', async () => {
    given.sites([{ id: 'MTV', name: 'Mountain View MTV' }]);

    when.pageIsRendered();
    await then.siteCardIsVisible('Mountain View MTV', 'MTV');

    await when.userOpensAddSiteDialog();
    await when.userFillsSiteForm({
      id: 'EM25',
      name: 'Palo Alto EM25',
      chromeosFilter: 'labels.zone:ZONE_SFO36_OS',
    });
    await when.userSubmitsSiteForm();

    then.rpcWasCalledWith('CreatePhysicalSite', {
      physicalSite: {
        id: 'EM25',
        name: 'Palo Alto EM25',
        platformFilters: [
          {
            platform: 'CHROMEOS',
            filter: '(labels."zone" = "ZONE_SFO36_OS")',
          },
        ],
      },
    });
    await then.siteCardIsVisible('Palo Alto EM25', 'EM25');
    await then.siteCardOrderIs(['Palo Alto EM25', 'Mountain View MTV']);
  });

  it('navigates across multiple facility photos in the site card carousel', async () => {
    given.sites([
      {
        id: 'EM25',
        name: 'Palo Alto EM25',
        imageUrls: [
          'screen/ddNrsT8xfFq4nJa',
          'https://screenshot.googleplex.com/ddNrsT8xfFq4nJa.png',
          'https://example.com/lab-2.png',
        ],
      },
    ]);

    when.pageIsRendered();

    await then.siteCardShowsPhotoBadge('EM25', '1 / 2');
    await then.siteCardPreloadsAllFacilityPhotos('EM25', [
      'https://screenshot.googleplex.com/ddNrsT8xfFq4nJa.png',
      'https://example.com/lab-2.png',
    ]);
    await then.siteCardShowsFacilityPhoto(
      'EM25',
      'https://screenshot.googleplex.com/ddNrsT8xfFq4nJa.png',
    );

    await when.userClicksButton('Next photo for Palo Alto EM25');
    await then.siteCardShowsPhotoBadge('EM25', '2 / 2');
    await then.siteCardShowsFacilityPhoto(
      'EM25',
      'https://example.com/lab-2.png',
    );

    await when.userClicksButton('Previous photo for Palo Alto EM25');
    await then.siteCardShowsPhotoBadge('EM25', '1 / 2');
    await then.siteCardPreloadsAllFacilityPhotos('EM25', [
      'https://screenshot.googleplex.com/ddNrsT8xfFq4nJa.png',
      'https://example.com/lab-2.png',
    ]);
    await then.siteCardShowsFacilityPhoto(
      'EM25',
      'https://screenshot.googleplex.com/ddNrsT8xfFq4nJa.png',
    );
  });

  it('displays the facility photo placeholder when no photos exist or an image fails to load', async () => {
    given.sites([
      { id: 'MTV', name: 'Mountain View MTV' },
      {
        id: 'EM25',
        name: 'Palo Alto EM25',
        imageUrls: ['https://example.com/broken.png'],
      },
    ]);

    when.pageIsRendered();

    await then.siteCardShowsPhotoPlaceholder('MTV');
    await then.siteCardShowsFacilityPhoto(
      'EM25',
      'https://example.com/broken.png',
    );

    await when.facilityPhotoFailsToLoad('EM25');

    await then.siteCardShowsPhotoPlaceholder('EM25');
  });

  it('adds, removes, and validates facility photo links in the dedicated site photos dialog', async () => {
    given.sites([
      {
        id: 'EM25',
        name: 'Palo Alto EM25',
        imageUrls: [
          'screen/ddNrsT8xfFq4nJa',
          'https://example.com/keep-lab.png',
        ],
      },
    ]);

    when.pageIsRendered();
    await then.siteCardIsVisible('Palo Alto EM25', 'EM25');

    await when.userOpensManagePhotosDialog('Palo Alto EM25');
    await when.userRemovesPhotoInDialog('screen/ddNrsT8xfFq4nJa');

    await when.userTypesPhotoInput('screen/YLwMYTzGAfHLEXf, invalid-token');
    await then.textIsVisible(
      'Enter a SnipIt link (screen/ID) or https:// image URL.',
    );
    await then.dialogAddPhotoButtonIsDisabled();
    await then.siteFormSubmitIsDisabled();

    await when.userTypesPhotoInput('screen/YLwMYTzGAfHLEXf/');
    await when.userClicksAddPhotoInDialog();
    await when.userSubmitsSiteForm();

    then.rpcWasCalledWith('UpdatePhysicalSite', {
      physicalSite: {
        id: 'EM25',
        name: 'Palo Alto EM25',
        imageUrls: [
          'https://example.com/keep-lab.png',
          'https://screenshot.googleplex.com/YLwMYTzGAfHLEXf.png',
        ],
      },
    });
  });

  it('opens the edit dialog from Add filters on an unconfigured card and saves updated filters', async () => {
    given.sites([{ id: 'EM25', name: 'Palo Alto' }]);

    when.pageIsRendered();
    await then.siteCardIsVisible('Palo Alto', 'EM25');

    await when.userClicksAddFiltersOnCard('EM25');
    await then.siteIdInputIsDisabled();
    await when.userFillsSiteForm({
      name: 'Palo Alto EM25',
      androidFilter: 'lab_name:sjc-mdpt9',
    });
    await when.userSubmitsSiteForm();

    then.rpcWasCalledWith('UpdatePhysicalSite', {
      physicalSite: {
        id: 'EM25',
        name: 'Palo Alto EM25',
        platformFilters: [
          { platform: 'ANDROID', filter: '("lab_name" = "sjc-mdpt9")' },
        ],
      },
    });
    await then.siteCardIsVisible('Palo Alto EM25', 'EM25');
  });

  it('deletes a physical site after confirmation', async () => {
    given.sites([
      { id: 'MTV', name: 'Mountain View MTV' },
      { id: 'EM25', name: 'Palo Alto EM25' },
    ]);

    when.pageIsRendered();
    await then.siteCardIsVisible('Palo Alto EM25', 'EM25');

    await when.userOpensDeleteSiteDialog('Palo Alto EM25');
    await when.userConfirmsDeleteSite();

    then.rpcWasCalledWith('DeletePhysicalSite', { id: 'EM25' });
    await then.siteCardIsRemoved('Palo Alto EM25');
    await then.siteCardIsVisible('Mountain View MTV', 'MTV');
  });

  it('prevents duplicate site codes and surfaces server errors in the form dialog', async () => {
    given.sites([{ id: 'MTV', name: 'Mountain View MTV' }]);
    given.createSiteError('Site write rejected');

    when.pageIsRendered();
    await then.siteCardIsVisible('Mountain View MTV', 'MTV');

    await when.userOpensAddSiteDialog();
    await when.userFillsSiteForm({ id: 'MTV', name: 'Duplicate Code' });
    await then.textIsVisible('A site with this code already exists.');
    await then.siteFormSubmitIsDisabled();

    await when.userFillsSiteForm({ id: 'EM25', name: 'Palo Alto EM25' });
    await when.userSubmitsSiteForm();

    await then.textIsVisible(/Site write rejected/);
  });

  it('prompts for admin access when a user without admin task permission clicks Add or Delete site', async () => {
    given.sites([{ id: 'MTV', name: 'Mountain View MTV' }]);
    given.withoutAdminTaskPermission();

    when.pageIsRendered();
    await then.siteCardIsVisible('Mountain View MTV', 'MTV');

    await when.userClicksButton('Add site');
    await then.textIsVisible('Admin access required');
    await then.textIsVisible('fleet-console-admin-tasks-policy');
    await when.userClicksButton('Close');

    await when.userOpensEditSiteDialog('Mountain View MTV');
    await then.textIsVisible('Admin access required');
    await when.userClicksButton('Close');

    await when.userOpensDeleteSiteDialog('Mountain View MTV');
    await then.textIsVisible('Admin access required');
  });

  it('renders an error alert when ListPhysicalSites fails', async () => {
    given.listSitesError('Database connection unavailable');

    when.pageIsRendered();

    await then.textIsVisible(/Database connection unavailable/);
  });

  it('renders page Component wrapper and tracks analytics when enablePhysicalSites is enabled', async () => {
    given.physicalSitesEnabled();

    when.routeComponentIsRendered();

    await then.mainLandmarkIsRendered();
    then.trackedAnalyticsEvent('page_view', {
      appId: undefined,
      content_group: 'fleet-console-sites',
      page_location: 'http://localhost/',
      page_title: 'Sites | Fleet Console',
    });
  });

  it('renders PageNotFoundPage in Component wrapper when enablePhysicalSites is disabled', async () => {
    given.physicalSitesDisabled();

    when.routeComponentIsRendered();

    await then.textIsVisible('Page not found');
    then.mainLandmarkIsNotVisible();
  });

  it('renders sign-in prompt in Component wrapper when user is unauthenticated', async () => {
    given.physicalSitesEnabled();
    given.unauthenticated();

    when.routeComponentIsRendered();

    await then.textIsVisible('Sign in to Fleet Console');
    then.mainLandmarkIsNotVisible();
  });

  it('displays SLaaS badges and filters physical sites by hosting type', async () => {
    const H = HostingType;
    given.sites([
      {
        id: 'DEMO-CORE',
        name: 'Demo Core Lab',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: '(labels."zone" = "ZONE_DEMO_CORE")',
            hostingType: H.HOSTING_TYPE_DEDICATED,
          },
          {
            platform: Platform.ANDROID,
            filter: '("lab_name" = "demo-managed")',
            hostingType: H.HOSTING_TYPE_DEDICATED,
          },
        ],
      },
      {
        id: 'DEMO-MIXED',
        name: 'Demo Mixed Lab',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: '(labels."zone" = "ZONE_DEMO_MIXED")',
            hostingType: H.HOSTING_TYPE_DEDICATED,
          },
          {
            platform: Platform.ANDROID,
            filter: '("lab_name" = "slaas-demo")',
            hostingType: H.HOSTING_TYPE_SLAAS,
            supportedBy: 'OmniLab',
          },
        ],
      },
    ]);

    when.pageIsRendered();

    await then.siteCardIsVisible('Demo Core Lab', 'DEMO-CORE');
    await then.siteCardIsVisible('Demo Mixed Lab', 'DEMO-MIXED');
    await then.siteCardShowsHostingBadge('DEMO-MIXED', 'SLaaS · OmniLab');
    await then.siteCardDoesNotShowHostingBadge('DEMO-CORE', 'Managed');

    await when.userSelectsHostingFilter('SLaaS');
    await then.siteCardIsVisible('Demo Mixed Lab', 'DEMO-MIXED');
    then.siteCardIsNotVisible('Demo Core Lab');

    await when.userSelectsHostingFilter('Managed');
    await then.siteCardIsVisible('Demo Core Lab', 'DEMO-CORE');

    await when.userSelectsHostingFilter('All hosting');
    await then.siteCardIsVisible('Demo Core Lab', 'DEMO-CORE');

    await when.userOpensEditSiteDialog('Demo Core Lab');
    await then.platformSlaasControlIsHidden('chromeos');
    await then.textIsVisible('Managed lab by default');
    // Checking SLaaS on Android sets OmniLab as the supporting team.
    await when.userTogglesPlatformSlaas('android');
    await when.userSubmitsSiteForm();

    then.rpcWasCalledWith('UpdatePhysicalSite', {
      physicalSite: {
        id: 'DEMO-CORE',
        name: 'Demo Core Lab',
        platformFilters: [
          {
            platform: 'CHROMEOS',
            filter: '(labels."zone" = "ZONE_DEMO_CORE")',
            hostingType: 'HOSTING_TYPE_DEDICATED',
          },
          {
            platform: 'ANDROID',
            filter: '("lab_name" = "demo-managed")',
            hostingType: 'HOSTING_TYPE_SLAAS',
            supportedBy: 'OmniLab',
          },
        ],
      },
    });
    await then.siteCardShowsHostingBadge('DEMO-CORE', 'SLaaS · OmniLab');

    // Unchecking SLaaS resets to managed default and clears supportedBy.
    await when.userOpensEditSiteDialog('Demo Core Lab');
    await when.userTogglesPlatformSlaas('android');
    await when.userSubmitsSiteForm();

    then.rpcWasCalledWith('UpdatePhysicalSite', {
      physicalSite: {
        id: 'DEMO-CORE',
        name: 'Demo Core Lab',
        platformFilters: [
          {
            platform: 'CHROMEOS',
            filter: '(labels."zone" = "ZONE_DEMO_CORE")',
            hostingType: 'HOSTING_TYPE_DEDICATED',
          },
          {
            platform: 'ANDROID',
            filter: '("lab_name" = "demo-managed")',
            hostingType: 'HOSTING_TYPE_DEDICATED',
          },
        ],
      },
    });
    await then.siteCardDoesNotShowHostingBadge('DEMO-CORE', /SLaaS/i);
  });

  it('hides the Android SLaaS checkbox when the filter is cleared in the edit dialog', async () => {
    const H = HostingType;
    given.sites([
      {
        id: 'DEMO-SLAAS',
        name: 'Demo SLaaS Lab',
        platformFilters: [
          {
            platform: Platform.ANDROID,
            filter: '("lab_name" = "slaas-demo")',
            hostingType: H.HOSTING_TYPE_SLAAS,
            supportedBy: 'OmniLab',
          },
        ],
      },
    ]);

    when.pageIsRendered();
    await then.siteCardIsVisible('Demo SLaaS Lab', 'DEMO-SLAAS');
    await when.userOpensEditSiteDialog('Demo SLaaS Lab');
    await when.userRemovesPlatformFilterChip('android');

    await then.platformSlaasControlIsHidden('android');
  });

  it('opens device-count preview links in a new tab without discarding unsaved form state in Add and Edit modals', async () => {
    given.platformCounts({
      chromeos: { total: 19477, ready: 17714 },
      android: { totalDevices: 120, inService: 100 },
      browser: { total: 45 },
    });
    given.sites([
      {
        id: 'MTV',
        name: 'Mountain View MTV',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: '(labels."zone" = "ZONE_SFO36_OS")',
          },
        ],
      },
    ]);

    when.pageIsRendered();
    await then.siteCardIsVisible('Mountain View MTV', 'MTV');

    await when.userOpensAddSiteDialog();
    await when.userFillsSiteForm({
      id: 'EM25',
      name: 'Palo Alto EM25',
      chromeosFilter: 'labels.zone:ZONE_SFO36_OS',
      androidFilter: 'lab_name:sjc-mdpt9',
      browserFilter: 'ufs_zone:SFO36_BROWSER',
    });

    await then.dialogPlatformPreviewLinkOpensInNewTab(
      'chromeos',
      '19,477 devices (ChromeOS, opens in a new tab)',
      '/ui/fleet/p/chromeos/devices?filters=%28labels.%22zone%22+%3D+%22ZONE_SFO36_OS%22%29',
      '19,477 devices',
    );
    await then.dialogPlatformPreviewLinkOpensInNewTab(
      'android',
      '120 devices (Android, opens in a new tab)',
      '/ui/fleet/p/android/devices?filters=%28%22lab_name%22+%3D+%22sjc-mdpt9%22%29',
      '120 devices',
    );
    await then.dialogPlatformPreviewLinkOpensInNewTab(
      'chromium',
      '45 devices (Browser, opens in a new tab)',
      '/ui/fleet/p/chromium/devices?filters=%28ufs_zone+%3D+%22SFO36_BROWSER%22%29',
      '45 devices',
    );

    const intercepted = await when.userClicksDialogPlatformPreviewLink(
      'chromeos',
      '19,477 devices (ChromeOS, opens in a new tab)',
    );
    expect(intercepted).toBe(false);
    then.siteFormPreservesValues({ id: 'EM25', name: 'Palo Alto EM25' });

    await when.userClicksButton('Cancel');
    given.rpcError('CountBrowserDevices', 13, 'Browser count unavailable');

    await when.userOpensEditSiteDialog('Mountain View MTV');
    await then.dialogPlatformPreviewLinkOpensInNewTab(
      'chromeos',
      '19,477 devices (ChromeOS, opens in a new tab)',
      '/ui/fleet/p/chromeos/devices?filters=%28labels.%22zone%22+%3D+%22ZONE_SFO36_OS%22%29',
      '19,477 devices',
    );
    await when.userFillsSiteForm({ browserFilter: 'ufs_zone:ZONE_MTV96' });
    await then.dialogPlatformPreviewLinkOpensInNewTab(
      'chromium',
      'View Browser devices (opens in a new tab)',
      '/ui/fleet/p/chromium/devices?filters=%28ufs_zone+%3D+%22ZONE_MTV96%22%29',
      '—',
    );
  });

  it('shows accurate metric tooltips on hover for health percentages in the site form dialog', async () => {
    given.platformCounts({
      chromeos: { total: 300, ready: 255, needRepair: 15 },
      android: { totalDevices: 100, inService: 70 },
      browser: { total: 50 },
    });
    given.sites([
      {
        id: 'US-PAO-EM25',
        name: 'Palo Alto EM25',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: '(labels."zone" = "ZONE_SFO36_OS")',
          },
          {
            platform: Platform.ANDROID,
            filter: '("lab_name" = "sjc-mdpt9")',
          },
          {
            platform: Platform.CHROMIUM,
            filter: '(ufs_zone = "SFO36_BROWSER")',
          },
        ],
      },
    ]);

    when.pageIsRendered();
    await then.siteCardIsVisible('Palo Alto EM25', 'US-PAO-EM25');

    await when.userOpensEditSiteDialog('Palo Alto EM25');
    const crosPct = await when.userHoversDialogHealthIndicator(
      'chromeos',
      '90.0%',
    );
    then.isKeyboardFocusable(crosPct);
    await then.tooltipIsVisible(
      '90.0% healthy · 270 / 300 devices (ready or recovering)',
    );
    await when.userUnhovers(crosPct);
    await then.tooltipIsHidden();

    const androidPct = await when.userHoversDialogHealthIndicator(
      'android',
      '70.0%',
    );
    await then.tooltipIsVisible('70.0% in service · 70 / 100 devices');
    await when.userUnhovers(androidPct);
    await then.tooltipIsHidden();

    const totalPct = await when.userHoversDialogHealthIndicator(
      'total',
      '85.0%',
    );
    then.isKeyboardFocusable(totalPct);
    await then.tooltipIsVisible(
      '85.0% healthy or in service · 340 / 400 devices ' +
        '(ChromeOS ready or recovering, Android in service) · ' +
        'excludes Browser (health TBD)',
    );
    await when.userUnhovers(totalPct);
    await then.tooltipIsHidden();

    const browserTbd = await when.userHoversDialogHealthIndicator(
      'chromium',
      'TBD',
    );
    await then.tooltipIsVisible(
      'Browser health definition is TBD (b/570719011)',
    );
    await when.userUnhovers(browserTbd);
  });

  describe('dialog typing stability', () => {
    afterEach(() => {
      jest.restoreAllMocks();
    });

    it('does not re-render platform filter metrics while typing in Add or Edit site dialogs', async () => {
      given.platformCounts({
        chromeos: { total: 120, ready: 108 },
      });
      given.sites([
        {
          id: 'MTV',
          name: 'Mountain View MTV',
          platformFilters: [
            {
              platform: Platform.CHROMEOS,
              filter: '(labels."zone" = "ZONE_SFO36_OS")',
            },
          ],
        },
      ]);

      when.pageIsRendered();
      await then.siteCardIsVisible('Mountain View MTV', 'MTV');

      await when.userOpensAddSiteDialog();
      await then.textIsVisible('Add physical site');

      const countReqSpy = jest.spyOn(CountDevicesRequest, 'fromPartial');

      await when.userFillsSiteForm({
        id: 'EM99',
        name: 'Palo Alto Building 99',
      });
      expect(countReqSpy).not.toHaveBeenCalled();

      await when.userClicksButton('Cancel');

      await when.userOpensEditSiteDialog('Mountain View MTV');
      await then.textIsVisible('Edit physical site');
      countReqSpy.mockClear();

      await when.userFillsSiteForm({ name: 'Mountain View Main' });
      expect(countReqSpy).not.toHaveBeenCalled();

      await when.userSubmitsSiteForm();
      await then.siteCardIsVisible('Mountain View Main', 'MTV');
    });
  });

  it('defaults to PDEIO platforms, switches to PTE with Labstop links and Pixel-first form, and toggles multi-select chips', async () => {
    given.platformCounts({
      android: { totalDevices: 80, inService: 68, needManualRepair: 4 },
    });
    given.sites([
      {
        id: 'DEMO-CORE',
        name: 'Demo Core Lab',
        platformFilters: [
          {
            platform: Platform.ANDROID,
            filter: '("lab_name" = "demo-managed")',
          },
        ],
      },
      {
        id: 'US-TST-SITE1',
        name: 'Demo Pixel Lab',
        platformFilters: [
          {
            platform: Platform.PIXEL,
            filter: '("lab_name" = "custom-lab")',
          },
        ],
      },
    ]);
    given.featureFlag(enableAndroidRepairQueue, true);

    when.pageIsRendered();

    await then.siteCardIsVisible('Demo Core Lab', 'DEMO-CORE');
    then.siteCardIsNotVisible('Demo Pixel Lab');
    then.siteCardDoesNotHaveLabstopLink('DEMO-CORE');

    await when.userSelectsPlatformFilter('Pixel');
    await then.siteCardIsVisible('Demo Core Lab', 'DEMO-CORE');
    await then.siteCardIsVisible('Demo Pixel Lab', 'US-TST-SITE1');

    await when.userSelectsPlatformPreset('PTE');
    await then.siteCardIsVisible('Demo Pixel Lab', 'US-TST-SITE1');
    then.siteCardIsNotVisible('Demo Core Lab');
    then.hostingFilterIsHidden();
    await then.siteCardHasLabstopLink(
      'US-TST-SITE1',
      'https://goto.google.com/labstop/labs?building=US-TST-SITE1',
    );
    await then.siteCardHasLink(
      'US-TST-SITE1',
      '4 Pixel repairs',
      '/ui/fleet/p/pixel/repairs?site=US-TST-SITE1',
      '4',
    );

    await when.userOpensAddSiteDialog();
    await then.dialogPlatformFilterOrderIs([
      'pixel',
      'chromeos',
      'android',
      'chromium',
    ]);
    await when.userClicksButton('Cancel');

    await when.userSelectsPlatformPreset('All platforms');
    await then.siteCardIsVisible('Demo Core Lab', 'DEMO-CORE');
    await then.siteCardIsVisible('Demo Pixel Lab', 'US-TST-SITE1');

    await when.userSelectsPlatformFilter('Android');
    await then.siteCardIsVisible('Demo Pixel Lab', 'US-TST-SITE1');
    then.siteCardIsNotVisible('Demo Core Lab');
  });

  it('opens directly in PTE scope when navigated with ?platform=pixel', async () => {
    given.mountedPath('/ui/fleet/sites');
    given.initialUrl('/ui/fleet/sites?platform=pixel');
    given.sites([
      {
        id: 'DEMO-CORE',
        name: 'Demo Core Lab',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: '(labels."zone" = "ZONE_DEMO")',
          },
        ],
      },
      {
        id: 'DEMO-PIXEL',
        name: 'Demo Pixel Lab',
        platformFilters: [
          {
            platform: Platform.PIXEL,
            filter: '("lab_name" = "custom-lab")',
          },
        ],
      },
    ]);

    when.pageIsRendered();

    await then.siteCardIsVisible('Demo Pixel Lab', 'DEMO-PIXEL');
    then.siteCardIsNotVisible('Demo Core Lab');
    then.hostingFilterIsHidden();
    await then.siteCardHasLabstopLink(
      'DEMO-PIXEL',
      'https://goto.google.com/labstop/labs?search=DEMO-PIXEL&organization=PTE',
    );

    await when.userSearchesSites('nonexistent');
    then.siteCardIsNotVisible('Demo Pixel Lab');
    await when.userClicksButton('Clear filter');
    await then.siteCardIsVisible('Demo Pixel Lab', 'DEMO-PIXEL');
    then.siteCardIsNotVisible('Demo Core Lab');
  });

  it('shows metrics tooltip on MDPT9 Pixel repairs link without view=queue', async () => {
    given.mountedPath('/ui/fleet/sites');
    given.initialUrl('/ui/fleet/sites?platform=pixel');
    given.sites([
      {
        id: 'US-SJC-MDPT9',
        name: 'Demo Pixel MDPT9',
        platformFilters: [
          {
            platform: Platform.PIXEL,
            filter: '("lab_name" = "demo-pixel")',
          },
        ],
      },
    ]);
    given.platformCounts({
      android: { totalDevices: 100, inService: 80, needManualRepair: 4 },
    });
    given.featureFlag(enableAndroidRepairQueue, true);

    when.pageIsRendered();

    await then.siteCardHasLink(
      'US-SJC-MDPT9',
      '4 Pixel repairs',
      '/ui/fleet/p/pixel/repairs?site=US-SJC-MDPT9',
      '4',
    );
    await then.siteCardLinkHasTooltip(
      'US-SJC-MDPT9',
      '4 Pixel repairs',
      'View Pixel repair metrics',
    );
  });

  it('leads site cards with building code, renders metro as a secondary tag, and searches by metro', async () => {
    given.sites([
      {
        id: 'US-TST-SITE1',
        name: 'Demo Street One (TST99)',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: '(labels."zone" = "ZONE_TST99_OS")',
          },
        ],
      },
      {
        id: 'US-TST-SITE2',
        name: 'Demo Street Two',
        platformFilters: [
          {
            platform: Platform.ANDROID,
            filter: '("lab_name" = "demo-managed")',
          },
        ],
      },
    ]);

    when.pageIsRendered();

    await then.siteCardHasMetroTag('US-TST-SITE1', 'TST99');
    await then.textIsVisible('Demo Street One');

    await when.userSearchesSites('TST99');
    await then.siteCardHasMetroTag('US-TST-SITE1', 'TST99');
    then.siteCardIsNotVisible('Demo Street Two');
  });

  it('separates multiple metro tags with a dot when subtitle is absent', async () => {
    given.sites([
      {
        id: 'US-TST-SITE3',
        name: 'US-TST-SITE3',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter:
              '(labels."zone" = "ZONE_TST1_OS" OR labels."zone" = "ZONE_TST2_OS")',
          },
        ],
      },
    ]);

    when.pageIsRendered();

    await then.siteCardSeparatesMetroTags('US-TST-SITE3', ['TST1', 'TST2']);
  });
});
