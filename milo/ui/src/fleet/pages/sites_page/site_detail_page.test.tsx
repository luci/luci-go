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
import { fakeFleetConsoleBackend } from '@/fleet/testing_tools/mock_api/fake_fleet_console_backend';
import { Platform } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import {
  Component as SiteDetailRouteComponent,
  SiteDetailPage,
} from './site_detail_page';
import { BROWSER_HEALTH_TRACKING_BUG_URL } from './site_helpers';
import { given } from './sites_page_given';
import { then } from './sites_page_then';
import { when } from './sites_page_when';

const renderDetailPage = (
  siteId: string,
  useRouteComponent = false,
  search = '',
) => {
  given.mountedPath(SITES_DETAILS_PATH);
  given.initialUrl(`${generateSiteDetailsURL(siteId)}${search}`);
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
      screen.getByRole('heading', { level: 1, name: 'US-PAO-EM25' }),
    ).toBeInTheDocument();
    expect(screen.getByText('Palo Alto EM25')).toBeInTheDocument();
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

  it('renders grouped pool/board/model breakdown, sorts and filters groups, and switches to Browser via scorecard row', async () => {
    given.rpcResponse('CountDevices', {
      total: 100,
      taskState: { busy: 20, idle: 80 },
      deviceState: { ready: 85, needRepair: 5, needManualRepair: 10 },
      records: [
        {
          dimensions: {
            'labels."label-pool"': 'pool-a',
            'labels."dut_state"': 'ready',
          },
          count: '65',
        },
        {
          dimensions: {
            'labels."label-pool"': 'pool-a',
            'labels."dut_state"': 'needs_manual_repair',
          },
          count: '10',
        },
        {
          dimensions: {
            'labels."label-pool"': 'pool-b',
            'labels."dut_state"': 'ready',
          },
          count: '20',
        },
        {
          dimensions: {
            'labels."label-pool"': 'pool-b',
            'labels."dut_state"': 'needs_repair',
          },
          count: '5',
        },
      ],
    });
    given.rpcResponse('CountBrowserDevices', {
      total: 40,
      records: [
        { dimensions: { 'sw."pool"': 'browser-pool-a' }, count: '30' },
        { dimensions: { 'sw."pool"': 'browser-pool-b' }, count: '10' },
      ],
    });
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
    const section = await screen.findByTestId('site-breakdown-section');
    await waitFor(() => {
      expect(
        within(section).getByRole('link', { name: 'pool-a' }),
      ).toBeInTheDocument();
      expect(
        within(section).getByRole('link', { name: 'pool-b' }),
      ).toBeInTheDocument();
    });
    expect(
      within(section).getByRole('link', {
        name: '10 manual repair in pool-a',
      }),
    ).toHaveAttribute(
      'href',
      '/ui/fleet/p/chromeos/devices?filters=' +
        '%28%28%28labels.%22ufs_zone%22+%3D+%22ZONE_TEST_OS%22%29%29+AND+' +
        '%28labels.%22label-pool%22+%3D+%22pool-a%22%29%29+AND+' +
        '%28labels.%22dut_state%22+%3D+%22needs_manual_repair%22%29',
    );

    // Client-side sort by Devices ascending (verifies manualSorting: false).
    await getUser().click(within(section).getByText('Devices'));
    await waitFor(() => {
      const poolLinks = within(section)
        .getAllByRole('link')
        .map((el) => el.textContent)
        .filter((t) => t === 'pool-a' || t === 'pool-b');
      expect(poolLinks).toEqual(['pool-b', 'pool-a']);
    });

    // Filter pools client-side.
    await getUser().type(
      within(section).getByLabelText('Filter pools'),
      'pool-b',
    );
    expect(
      within(section).queryByRole('link', { name: 'pool-a' }),
    ).not.toBeInTheDocument();
    expect(
      within(section).getByRole('link', { name: 'pool-b' }),
    ).toBeInTheDocument();

    // Switch Group by -> Board and verify backend groupBy request.
    await getUser().click(
      within(section).getByRole('button', { name: 'Board' }),
    );
    await waitFor(() => {
      then.rpcWasCalledWith('CountDevices', {
        groupBy: ['labels."label-board"', 'labels."dut_state"'],
      });
    });

    // Click accessible Browser selector button in top scorecard and verify
    // Browser breakdown + default total-descending sort reset + muted TBD cells.
    const browserSelector = within(hero).getByRole('button', {
      name: /Browser: 40 devices/i,
    });
    expect(browserSelector).toHaveAttribute('aria-pressed', 'false');
    await getUser().click(browserSelector);
    expect(browserSelector).toHaveAttribute('aria-pressed', 'true');
    await waitFor(() => {
      const browserPoolLinks = within(section)
        .getAllByRole('link')
        .map((el) => el.textContent)
        .filter((t) => t === 'browser-pool-a' || t === 'browser-pool-b');
      expect(browserPoolLinks).toEqual(['browser-pool-a', 'browser-pool-b']);
      expect(within(section).getAllByText('TBD').length).toBeGreaterThan(0);
      expect(within(section).getByText('75.0%')).toBeInTheDocument();
    });
    expect(
      within(hero).getByRole('link', { name: 'Open Browser devices' }),
    ).toHaveAttribute(
      'href',
      '/ui/fleet/p/chromium/devices?filters=%28ufs.%22zone%22+%3D+%22TEST_BROWSER%22%29',
    );
  }, 30000);

  it('renders single-platform Android host group breakdown and switches to Run target', async () => {
    given.rpcResponse('CountAndroidDevices', {
      totalDevices: 50,
      totalHosts: 10,
      labMissingHosts: 1,
      healthCategoryInService: { total: 45 },
      healthCategoryNeedManualRepair: { total: 5 },
      records: [
        {
          dimensions: {
            'labels."host_group"': 'host-group-a',
            '"health_category"': 'HEALTH_CATEGORY_IN_SERVICE',
          },
          count: '45',
        },
        {
          dimensions: {
            'labels."host_group"': 'host-group-a',
            '"health_category"': 'HEALTH_CATEGORY_NEED_MANUAL_REPAIR',
          },
          count: '5',
        },
      ],
    });
    given.sites([
      {
        id: 'SITE-ANDROID-BREAKDOWN',
        name: 'Android Lab',
        platformFilters: [
          { platform: Platform.ANDROID, filter: '("lab_name" = "lab-a")' },
        ],
      },
    ]);

    renderDetailPage('SITE-ANDROID-BREAKDOWN');

    const section = await screen.findByTestId('site-breakdown-section');
    await waitFor(() => {
      expect(
        within(section).getByRole('link', { name: 'host-group-a' }),
      ).toBeInTheDocument();
      expect(
        within(section).getByRole('link', {
          name: '5 manual repair in host-group-a',
        }),
      ).toBeInTheDocument();
    });
    expect(within(section).queryByRole('tab')).not.toBeInTheDocument();

    await getUser().click(
      within(section).getByRole('button', { name: 'Run target' }),
    );
    await waitFor(() => {
      then.rpcWasCalledWith('CountAndroidDevices', {
        groupBy: ['"run_target"', '"health_category"'],
      });
    });
  }, 30000);

  it('shows more than 10 breakdown groups on the first page by default (100 rows per page)', async () => {
    const poolRecords = Array.from({ length: 12 }, (_, idx) => ({
      dimensions: {
        'labels."label-pool"': `pool-${String(idx + 1).padStart(2, '0')}`,
        'labels."dut_state"': 'ready',
      },
      count: String(100 - idx),
    }));
    given.rpcResponse('CountDevices', {
      total: 1134,
      taskState: { busy: 100, idle: 1034 },
      deviceState: { ready: 1134, needRepair: 0, needManualRepair: 0 },
      records: poolRecords,
    });
    given.sites([
      {
        id: 'US-PAO-EM25',
        name: 'Palo Alto EM25',
        platformFilters: [
          {
            platform: Platform.CHROMEOS,
            filter: '(labels."ufs_zone" = "ZONE_TEST_OS")',
          },
        ],
      },
    ]);

    renderDetailPage('US-PAO-EM25');

    const section = await screen.findByTestId('site-breakdown-section');
    await waitFor(() => {
      expect(
        within(section).getByRole('link', { name: 'pool-01' }),
      ).toBeInTheDocument();
      expect(
        within(section).getByRole('link', { name: 'pool-12' }),
      ).toBeInTheDocument();
    });
  }, 30000);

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

  it('handles breakdown RPC error with Retry, empty/zero-match states, and truncated badge', async () => {
    given.rpcError('CountDevices', 13, 'Breakdown query failed');
    given.rpcResponse('CountBrowserDevices', {
      total: 25,
      records: [
        { dimensions: { 'sw."os"': 'Linux' }, count: '20' },
        { dimensions: { 'sw."os"': 'Mac' }, count: '5' },
      ],
    });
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
    const section = await screen.findByTestId('site-breakdown-section');
    await waitFor(() => {
      expect(within(section).getByRole('alert')).toHaveTextContent(
        /Breakdown query failed/i,
      );
    });

    // Retry after fixing backend error renders the empty state when no groups return.
    fakeFleetConsoleBackend.clearError('CountDevices');
    given.rpcResponse('CountDevices', {
      total: 0,
      taskState: { busy: 0, idle: 0 },
      deviceState: { ready: 0, needRepair: 0, needManualRepair: 0 },
      records: [],
    });
    await getUser().click(
      within(section).getByRole('button', { name: 'Retry' }),
    );
    await waitFor(() => {
      expect(
        within(section).getByText('No pools found for this site.'),
      ).toBeInTheDocument();
    });

    // Zero-match filter state when groups exist but search excludes them.
    given.rpcResponse('CountDevices', {
      total: 5000,
      taskState: { busy: 100, idle: 4900 },
      deviceState: { ready: 5000, needRepair: 0, needManualRepair: 0 },
      records: [
        {
          dimensions: {
            'labels."label-pool"': 'pool-a',
            'labels."dut_state"': 'ready',
          },
          count: '10',
        },
        {
          dimensions: {
            'labels."label-pool"': 'pool-z',
            'labels."dut_state"': 'ready',
          },
          count: '5',
        },
      ],
      nextPageToken: 'always-more',
    });
    await getUser().click(
      within(section).getByRole('button', { name: 'Board' }),
    );
    await getUser().click(
      within(section).getByRole('button', { name: 'Pool' }),
    );
    await waitFor(() => {
      expect(
        within(section).getByText('Partial (first 5,000 records)'),
      ).toBeInTheDocument();
    });

    await getUser().type(
      within(section).getByLabelText('Filter pools'),
      'zzz-no-match',
    );
    expect(
      within(section).getByText('No pools match "zzz-no-match".'),
    ).toBeInTheDocument();
  }, 30000);

  it('honors ?platform= and ?groupBy= query params on initial render', async () => {
    given.rpcResponse('CountDevices', {
      total: 10,
      taskState: { busy: 0, idle: 10 },
      deviceState: { ready: 10, needRepair: 0, needManualRepair: 0 },
      records: [],
    });
    given.rpcResponse('CountBrowserDevices', {
      total: 25,
      records: [
        { dimensions: { 'sw."os"': 'Linux' }, count: '20' },
        { dimensions: { 'sw."os"': 'Mac' }, count: '5' },
      ],
    });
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

    renderDetailPage('US-PAO-EM25', false, '?platform=chromium&groupBy=os');

    const section = await screen.findByTestId('site-breakdown-section');
    await waitFor(() => {
      expect(
        within(section).getByRole('button', { name: 'OS' }),
      ).toHaveAttribute('aria-pressed', 'true');
      expect(
        within(section).getByRole('link', { name: 'Linux' }),
      ).toBeInTheDocument();
      expect(
        within(section).getByRole('link', { name: 'Mac' }),
      ).toBeInTheDocument();
    });
  }, 30000);

  it('renders Pixel Labstop link and routes Back to PTE scope for Pixel-only sites', async () => {
    given.rpcResponse('CountAndroidDevices', {
      totalDevices: 40,
      totalHosts: 8,
      labRunningHosts: 8,
      labMissingHosts: 0,
      healthCategoryInService: { total: 36 },
      healthCategoryInAutoRecovery: { total: 2 },
      healthCategoryNeedManualRepair: { total: 2 },
    });
    given.sites([
      {
        id: 'US-TST-SITE1',
        name: 'Demo Pixel Lab',
        platformFilters: [
          { platform: Platform.PIXEL, filter: '("lab_name" = "custom-lab")' },
        ],
      },
    ]);

    renderDetailPage('US-TST-SITE1');

    await screen.findByTestId('site-detail-hero-US-TST-SITE1');
    expect(
      screen.getByRole('link', { name: 'Open US-TST-SITE1 in Labstop' }),
    ).toHaveAttribute(
      'href',
      'https://goto.google.com/labstop/labs?building=US-TST-SITE1',
    );
    expect(
      screen.getByRole('link', { name: 'Back to physical sites' }),
    ).toHaveAttribute('href', '/ui/fleet/sites?platform=pixel');
  });
});
