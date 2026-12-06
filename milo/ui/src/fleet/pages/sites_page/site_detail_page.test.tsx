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

import { screen, waitFor, within } from '@testing-library/react';

import {
  generateSiteDetailsURL,
  SITES_DETAILS_PATH,
} from '@/fleet/constants/paths';
import { getUser } from '@/fleet/testing_tools/integration/fleet_integration_test';
import { Platform } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import {
  Component as SiteDetailRouteComponent,
  SiteDetailPage,
} from './site_detail_page';
import { BROWSER_HEALTH_TRACKING_BUG_URL } from './site_helpers';
import { given } from './sites_page_given';
import { then } from './sites_page_then';
import { when } from './sites_page_when';

const renderDetailPage = (siteId: string, useRouteComponent = false) => {
  given.mountedPath(SITES_DETAILS_PATH);
  given.initialUrl(generateSiteDetailsURL(siteId));
  return when.renderPage(
    useRouteComponent ? <SiteDetailRouteComponent /> : <SiteDetailPage />,
  );
};

describe('<SiteDetailPage /> (Full Page Integration)', () => {
  it('renders unified stacked platform scorecard, Browser TBD bug link, and unblended site total', async () => {
    given.rpcResponse('CountDevices', {
      total: 300,
      taskState: { busy: 60, idle: 240 },
      deviceState: { ready: 255, needRepair: 15, needManualRepair: 30 },
    });
    given.rpcResponse('CountBrowserDevices', {
      total: 100,
    });
    given.sites([
      {
        id: 'US-PAO-EM25',
        name: 'Palo Alto EM25',
        imageUrls: ['screen/ddNrsT8xfFq4nJa', 'https://example.com/lab-2.png'],
        updatedAt: '2026-11-10T21:36:59Z',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: '(labels."ufs_zone" = "ZONE_TEST_OS")',
          },
          {
            platform: Platform.CHROMIUM,
            filter: '(ufs."zone" = "TEST_BROWSER")',
          },
        ],
      },
    ]);

    renderDetailPage('US-PAO-EM25');

    const hero = await screen.findByTestId(
      'site-detail-hero-US-PAO-EM25',
      undefined,
      { timeout: 5000 },
    );
    expect(
      screen.getByRole('heading', { level: 1, name: 'Palo Alto EM25' }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'Back to physical sites' }),
    ).toHaveAttribute('href', '/ui/fleet/sites');
    expect(screen.getByText('Updated 2026-11-10')).toBeInTheDocument();
    expect(
      screen.getByRole('link', {
        name: 'Open US-PAO-EM25 in Campus Maps',
      }),
    ).toHaveAttribute('href', 'https://goto.google.com/where/?id=US-PAO-EM25');

    await waitFor(() => {
      const crosRow = within(hero).getByTestId(
        `site-platform-row-${Platform.CHROMEOS}`,
      );
      expect(crosRow).toHaveTextContent('300');
      expect(crosRow).toHaveTextContent('75.0% of site');
      expect(crosRow).toHaveTextContent('90.0% healthy');
      expect(crosRow).toHaveTextContent('270');
      expect(crosRow).toHaveTextContent('255 ready · 15 recovering');
      expect(
        within(crosRow).getByRole('link', {
          name: '30 ChromeOS devices needing manual repair',
        }),
      ).toBeInTheDocument();
      expect(crosRow).toHaveTextContent('60');
      expect(crosRow).toHaveTextContent('20.0% · 240 idle');

      const browserRow = within(hero).getByTestId(
        `site-platform-row-${Platform.CHROMIUM}`,
      );
      expect(browserRow).toHaveTextContent('100');
      expect(browserRow).toHaveTextContent('25.0% of site');
      expect(browserRow).toHaveTextContent('Health TBD');
      const tbdLink = within(browserRow).getByRole('link', {
        name: 'Browser health TBD (b/570719011)',
      });
      expect(tbdLink).toHaveAttribute('href', BROWSER_HEALTH_TRACKING_BUG_URL);

      const totalCaption = screen.getByTestId('site-total-devices');
      expect(totalCaption).toHaveTextContent('400 total devices');
      expect(totalCaption).not.toHaveTextContent('%');
    });

    expect(
      within(hero).getByRole('link', { name: 'Open ChromeOS devices' }),
    ).toHaveAttribute(
      'href',
      '/ui/fleet/p/chromeos/devices?filters=%28labels.%22ufs_zone%22+%3D+%22ZONE_TEST_OS%22%29',
    );
    await then.siteCardShowsPhotoBadge('US-PAO-EM25', '1 / 2');
  });

  it('renders Android host running and missing host deep-links on the scorecard', async () => {
    given.rpcResponse('CountAndroidDevices', {
      totalDevices: 50,
      totalHosts: 10,
      labRunningHosts: 8,
      labMissingHosts: 2,
      healthCategoryInService: { total: 42 },
      healthCategoryInAutoRecovery: { total: 3 },
      healthCategoryNeedManualRepair: { total: 5 },
    });
    given.sites([
      {
        id: 'SITE-ANDROID',
        name: 'Android Lab',
        platformFilters: [
          { platform: Platform.ANDROID, filter: '("lab_name" = "lab-a")' },
        ],
      },
    ]);

    renderDetailPage('SITE-ANDROID');

    const hero = await screen.findByTestId('site-detail-hero-SITE-ANDROID');
    await waitFor(() => {
      const row = within(hero).getByTestId(
        `site-platform-row-${Platform.ANDROID}`,
      );
      expect(row).toHaveTextContent('84.0% in service');
      expect(row).toHaveTextContent('42');
      expect(row).toHaveTextContent('3 auto-maintenance');
      expect(
        within(row).getByRole('link', {
          name: '5 Android devices needing manual repair',
        }),
      ).toHaveAttribute(
        'href',
        '/ui/fleet/p/android/devices?filters=' +
          '%28%28%22lab_name%22+%3D+%22lab-a%22%29%29+AND+' +
          '%28%22health_category%22+%3D+%22HEALTH_CATEGORY_NEED_MANUAL_REPAIR%22%29',
      );
      expect(
        within(row).getByRole('link', { name: '8 / 10 hosts running' }),
      ).toHaveAttribute(
        'href',
        '/ui/fleet/p/android/devices?filters=' +
          '%28%28%22lab_name%22+%3D+%22lab-a%22%29%29+AND+' +
          '%28%22fc_machine_type%22+%3D+%22host%22+AND+%22state%22+%3D+%22LAB_RUNNING%22%29',
      );
      expect(
        within(row).getByRole('link', { name: '2 missing hosts' }),
      ).toHaveAttribute(
        'href',
        '/ui/fleet/p/android/devices?filters=' +
          '%28%28%22lab_name%22+%3D+%22lab-a%22%29%29+AND+' +
          '%28%22fc_machine_type%22+%3D+%22host%22+AND+%22state%22+%3D+%22LAB_MISSING%22%29',
      );
    });
  });

  it('shows empty platform filters prompt in the scorecard card when unconfigured', async () => {
    given.sites([{ id: 'EMPTY-SITE', name: 'Unconfigured Site' }]);
    renderDetailPage('EMPTY-SITE');

    await then.textIsVisible(
      'No platform filters configured for this site yet.',
    );
    await getUser().click(screen.getByRole('button', { name: 'Add filters' }));
    await then.textIsVisible('Edit physical site');
  });

  it('edits site details, updates facility photos, and deletes the site via shared dialogs', async () => {
    given.sites([
      {
        id: 'EM25',
        name: 'Palo Alto EM25',
        imageUrls: ['screen/ddNrsT8xfFq4nJa'],
      },
    ]);

    renderDetailPage('EM25');
    await screen.findByTestId('site-detail-hero-EM25');

    await when.userOpensEditSiteDialog('Palo Alto EM25');
    await when.userFillsSiteForm({ name: 'Palo Alto Lab EM25' });
    await when.userSubmitsSiteForm();

    then.rpcWasCalledWith('UpdatePhysicalSite', {
      physicalSite: {
        id: 'EM25',
        name: 'Palo Alto Lab EM25',
        imageUrls: ['https://screenshot.googleplex.com/ddNrsT8xfFq4nJa.png'],
      },
    });
    await then.textIsVisible('Palo Alto Lab EM25');

    await when.userOpensManagePhotosDialog('Palo Alto Lab EM25');
    await when.userTypesPhotoInput('screen/YLwMYTzGAfHLEXf');
    await when.userClicksAddPhotoInDialog();
    await when.userSubmitsSiteForm();

    then.rpcWasCalledWith('UpdatePhysicalSite', {
      physicalSite: {
        id: 'EM25',
        name: 'Palo Alto Lab EM25',
        imageUrls: [
          'https://screenshot.googleplex.com/ddNrsT8xfFq4nJa.png',
          'https://screenshot.googleplex.com/YLwMYTzGAfHLEXf.png',
        ],
      },
    });

    await when.userOpensDeleteSiteDialog('Palo Alto Lab EM25');
    await when.userConfirmsDeleteSite();

    then.rpcWasCalledWith('DeletePhysicalSite', { id: 'EM25' });
    await waitFor(() => {
      then.navigatedTo('/ui/fleet/sites');
    });
  }, 30000);

  it('renders a not-found state with back link when the site ID does not exist', async () => {
    given.sites([{ id: 'MTV', name: 'Mountain View MTV' }]);

    renderDetailPage('MISSING-SITE');

    await then.textIsVisible('Physical site "MISSING-SITE" was not found.');
    expect(
      screen.getByRole('link', { name: 'Back to physical sites' }),
    ).toHaveAttribute('href', '/ui/fleet/sites');
  });

  it('renders PageNotFoundPage when enablePhysicalSites is disabled', async () => {
    given.physicalSitesDisabled();

    renderDetailPage('EM25', true);

    await then.textIsVisible('Page not found');
    then.mainLandmarkIsNotVisible();
  });

  it('renders route Component wrapper and tracks analytics when enabled', async () => {
    given.physicalSitesEnabled();
    given.sites([{ id: 'EM25', name: 'Palo Alto EM25' }]);

    renderDetailPage('EM25', true);

    await screen.findByTestId('site-detail-hero-EM25');
    then.trackedAnalyticsEvent('page_view', {
      appId: undefined,
      content_group: 'fleet-console-site-detail',
      page_location: 'http://localhost/ui/fleet/sites/EM25',
      page_title: 'EM25 · Sites | Fleet Console',
    });
  });

  it('renders an error alert when ListPhysicalSites fails', async () => {
    given.listSitesError('Physical sites backend unavailable');

    renderDetailPage('EM25');

    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent(/Physical sites backend unavailable/i);
  });

  it('renders per-platform error state without a neutral status pill when one count RPC fails', async () => {
    given.rpcError('CountDevices', 13, 'ChromeOS count failed');
    given.rpcResponse('CountBrowserDevices', { total: 42 });
    given.sites([
      {
        id: 'US-PAO-EM25',
        name: 'Palo Alto EM25',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: '(labels."ufs_zone" = "ZONE_TEST_OS")',
          },
          {
            platform: Platform.CHROMIUM,
            filter: '(ufs."zone" = "TEST_BROWSER")',
          },
        ],
      },
    ]);

    renderDetailPage('US-PAO-EM25');

    const hero = await screen.findByTestId('site-detail-hero-US-PAO-EM25');
    await waitFor(() => {
      const crosRow = within(hero).getByTestId(
        `site-platform-row-${Platform.CHROMEOS}`,
      );
      expect(crosRow).toHaveTextContent('Failed to load metrics');
      expect(crosRow).not.toHaveTextContent('healthy');

      const browserRow = within(hero).getByTestId(
        `site-platform-row-${Platform.CHROMIUM}`,
      );
      expect(browserRow).toHaveTextContent('42');
      expect(browserRow).toHaveTextContent('Health TBD');
    });
  });

  it('renders zero-device site metrics cleanly without dividing by zero', async () => {
    given.rpcResponse('CountDevices', {
      total: 0,
      taskState: { busy: 0, idle: 0 },
      deviceState: { ready: 0, needRepair: 0, needManualRepair: 0 },
    });
    given.sites([
      {
        id: 'EMPTY-COUNT',
        name: 'Zero Device Lab',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: '(labels."ufs_zone" = "ZONE_EMPTY")',
          },
        ],
      },
    ]);

    renderDetailPage('EMPTY-COUNT');

    const hero = await screen.findByTestId('site-detail-hero-EMPTY-COUNT');
    await waitFor(() => {
      const crosRow = within(hero).getByTestId(
        `site-platform-row-${Platform.CHROMEOS}`,
      );
      expect(crosRow).toHaveTextContent('0');
      expect(crosRow).not.toHaveTextContent('NaN');
    });
  });
});
