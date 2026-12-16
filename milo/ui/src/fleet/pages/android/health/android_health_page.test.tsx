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
import { useState } from 'react';

import { AndroidPageWorkspace } from '@/fleet/workspaces';

import { Component as AndroidHealthRouteComponent } from './android_health_page';
import { given } from './android_health_page_given';
import { then } from './android_health_page_then';
import { when } from './android_health_page_when';
import { getAndroidDefaultSliceStorageKey } from './use_android_health_slices';

const WorkspaceSwitchHarness = ({
  initialWorkspace,
}: {
  readonly initialWorkspace: AndroidPageWorkspace;
}) => {
  const [ws, setWs] = useState<AndroidPageWorkspace>(initialWorkspace);
  return (
    <>
      <button
        type="button"
        data-testid="switch-workspace-to-pixel"
        onClick={() => setWs('Pixel')}
      >
        Switch to Pixel
      </button>
      <AndroidHealthRouteComponent workspace={ws} />
    </>
  );
};

describe('<AndroidHealthPage /> (Full Page Integration with Fake pRPC Backend)', () => {
  it('renders Android Health overview with slices, trends, and ranking', async () => {
    when.pageIsRendered('Android');

    await then.textIsVisible('Android Health');
    await then.textIsVisible('Fleet Utilization Trends');
    await then.textIsVisible('Presubmit Board A');
    await then.textIsVisible('Group A Lab');
    // Default sort is Health % ascending (lowest health first):
    // android-board-c (90.0%) < android-board-b (94.0%) < android-board-a (96.0%)
    await then.rankingOrderIs([
      'android-board-c',
      'android-board-b',
      'android-board-a',
    ]);

    // Slices headline Health % with status label (and no Peak on card face)
    const sliceCard = screen.getByTestId('android-health-slice-card-1');
    expect(within(sliceCard).getByTestId('slice-pct-1')).toHaveTextContent(
      '95.0%',
    );
    expect(
      within(sliceCard).getByTestId('slice-status-label-1'),
    ).toHaveTextContent('Healthy');
    expect(within(sliceCard).queryByText(/Peak/i)).not.toBeInTheDocument();

    // Clicking the slice status label opens the shared ChromeOS-aligned breakdown popover
    await when.userClicksElement(
      within(sliceCard).getByTestId('slice-status-label-1'),
    );
    const slicePopover = await screen.findByTestId('android-slice-popover-1');
    expect(
      within(slicePopover).getByText('Healthy (Operable Capacity)'),
    ).toBeInTheDocument();
    expect(
      within(slicePopover).getByText('Unhealthy (Action Required)'),
    ).toBeInTheDocument();
    expect(
      within(slicePopover).getByTestId('popover-footer-metrics'),
    ).toBeInTheDocument();
    expect(
      within(slicePopover).getByText('In-Service Testing'),
    ).toBeInTheDocument();
    expect(
      within(slicePopover).getByText('Operational Time'),
    ).toBeInTheDocument();

    // Verify 4-state tooltip trigger is keyboard-focusable
    const helpTrigger = screen.getByTestId('android-health-4state-help');
    expect(helpTrigger).toHaveAttribute('tabindex', '0');

    // Verify Android workspace includes By Host Group toggle & Run Targets / Host Groups tabs
    const trendsCard = screen.getByTestId('fleet-utilization-trends-card');
    expect(
      within(trendsCard).getByRole('button', { name: 'By Host Group' }),
    ).toBeInTheDocument();
    const rankingCard = screen.getByTestId('utilization-ranking-card');
    expect(
      within(rankingCard).getByRole('tab', { name: 'Run Targets' }),
    ).toBeInTheDocument();
    expect(
      within(rankingCard).getByRole('tab', { name: 'Host Groups' }),
    ).toBeInTheDocument();
  });

  it('scopes Pixel workspace by hiding Host Group tabs and targeting /ui/fleet/p/pixel/devices', async () => {
    when.pageIsRendered('Pixel');

    await then.textIsVisible('Pixel Health');
    await then.textIsVisible('Pixel Primary');
    then.textIsNotVisible('Presubmit Board A');
    await then.rankingOrderIs([
      'android-board-c',
      'android-board-b',
      'android-board-a',
    ]);

    then.buttonIsNotVisibleInCard(
      'fleet-utilization-trends-card',
      'By Host Group',
    );
    then.tabIsNotVisibleInCard('utilization-ranking-card', 'Host Groups');

    // Open breakdown popover and verify Pixel device drilldown URLs are NULL-safe
    await when.userClicksRankingBar('android-board-a');
    const popover = await screen.findByTestId(
      'utilization-breakdown-popover-android-board-a',
    );
    const idleLink = within(popover).getByTestId('state-row-idle');
    const href = idleLink.getAttribute('href') ?? '';
    expect(href.startsWith('/ui/fleet/p/pixel/devices?filters=')).toBe(true);
    expect(decodeURIComponent(href)).toContain('NOT state:*');
    expect(decodeURIComponent(href)).not.toContain('state != "BUSY"');

    const brokenLink = within(popover).getByTestId('state-row-broken');
    expect(decodeURIComponent(brokenLink.getAttribute('href') ?? '')).toContain(
      'NOT health_category:*',
    );
  });

  it('preserves Pixel pinned default slice when switching workspaces from Android to Pixel', async () => {
    window.localStorage.setItem(
      getAndroidDefaultSliceStorageKey('Pixel'),
      '10',
    );
    window.localStorage.setItem(
      getAndroidDefaultSliceStorageKey('Android'),
      '1',
    );

    when.elementIsRendered(
      <WorkspaceSwitchHarness initialWorkspace="Android" />,
    );
    await then.textIsVisible('Presubmit Board A');

    // Switch to Pixel workspace on the same mounted route component.
    await when.userSwitchesWorkspaceToPixel();
    await then.textIsVisible('Pixel Primary');

    // Pixel's pinned default slice in localStorage MUST NOT be wiped.
    expect(
      window.localStorage.getItem(getAndroidDefaultSliceStorageKey('Pixel')),
    ).toBe('10');
  });

  it('toggles global filter when clicking a saved slice card', async () => {
    when.pageIsRendered('Android');

    await when.userClicksSliceCard('1');
    await waitFor(() => {
      then.searchParamIs('filters', 'run_target = "android-board-a"');
    });

    await when.userClicksSliceCard('1');
    await waitFor(() => {
      then.searchParamIs('filters', null);
    });
  });

  it('surfaces a clear error alert on slice cards when utilization RPC fails (never masks as No data)', async () => {
    given.trendsError('Database unavailable');

    when.pageIsRendered('Android');

    const sliceCard = await screen.findByTestId('android-health-slice-card-1');
    expect(
      await within(sliceCard).findByText('Failed to load utilization'),
    ).toBeInTheDocument();
    expect(within(sliceCard).queryByText(/no data/i)).not.toBeInTheDocument();
  });

  it('supports creating a slice and keyboard reordering slices via Move right', async () => {
    when.pageIsRendered('Android');

    await then.sliceOrderIs(['1', '2']);

    await when.userCreatesSlice('New Nightly Slice');
    await then.textIsVisible('New Nightly Slice');

    await when.userOpensSliceMenu('Presubmit Board A');
    await when.userClicksMenuItem('Move right');

    await then.sliceOrderIs(['2', '1', '100']);

    await waitFor(
      () => {
        then.rpcWasCalledWith('ReorderAndroidHealthSlices', {
          sliceIds: ['2', '1', '100'],
        });
      },
      { timeout: 2000 },
    );
  });

  it('allows retrying slice deletion in the dialog after a transient server error', async () => {
    when.pageIsRendered('Android');

    await when.userOpensSliceMenu('Group A Lab');
    await when.userClicksMenuItem('Edit slice');

    // Fail first delete attempt.
    given.rpcError('DeleteAndroidHealthSlice', 13, 'Temporary DB error');
    await when.userClicksButton(/delete slice/i);
    await then.textIsVisible(/temporary db error/i);

    // Clear error and retry delete — must succeed (not deadlocked by ref).
    given.clearRpcError('DeleteAndroidHealthSlice');
    await when.userClicksButton(/delete slice/i);

    await then.sliceOrderIs(['1']);
  });

  it('switches to By Run Target cohort chart and sorts Ranking by Health Drop with missing deltas last', async () => {
    when.pageIsRendered('Android');

    await when.userSelectsTrendsTab('By Run Target');
    expect(
      await screen.findByTestId('cohort-multi-line-chart'),
    ).toBeInTheDocument();
    expect(
      await screen.findByTestId('trends-series-selector'),
    ).toBeInTheDocument();

    // android-board-c (0pp health delta), android-board-a (+6pp health delta), android-board-b (no 24h delta -> MUST be last)
    await when.userChangesRankingSort('Health Drop');
    await then.rankingOrderIs([
      'android-board-c',
      'android-board-a',
      'android-board-b',
    ]);
  });

  it('filters dashboard when clicking a cohort name in Utilization Ranking and sends workspace + filter to trends RPC', async () => {
    given.initialUrl(
      '/?filters=' +
        encodeURIComponent(
          '(lab_name = "lab-a") AND (NOT run_target = "android-board-b")',
        ),
    );
    when.pageIsRendered('Android');

    await when.userClicksRankingCohortName('android-board-a');
    await waitFor(() => {
      then.searchParamIs(
        'filters',
        '(run_target = "android-board-a") AND (lab_name = "lab-a")',
      );
    });

    await waitFor(() => {
      then.rpcWasCalledWith('GetAndroidUtilizationTrends', {
        workspace: 'ANDROID_WORKSPACE_ANDROID',
        filter: '(run_target = "android-board-a") AND (lab_name = "lab-a")',
      });
    });
  });

  it('retains a historical cohort filter when clicked even if absent from live GetDeviceDimensions', async () => {
    // android-board-c exists in 72h utilization trends, but has 0 live devices in GetDeviceDimensions.
    given.deviceDimensions(['android-board-a', 'android-board-b']);
    when.pageIsRendered('Android');

    await when.userClicksRankingCohortName('android-board-c');
    await waitFor(() => {
      then.searchParamIs('filters', '(run_target = "android-board-c")');
    });

    await waitFor(() => {
      then.rpcWasCalledWith('GetAndroidUtilizationTrends', {
        workspace: 'ANDROID_WORKSPACE_ANDROID',
        filter: '(run_target = "android-board-c")',
      });
    });
    expect(screen.queryByText(/Invalid option/i)).not.toBeInTheDocument();
  });

  it('opens ChromeOS-aligned breakdown popover on ranking metric or bar click, and loads Host Groups ranking', async () => {
    when.pageIsRendered('Android');

    // Clicking the ranking metric label opens the shared breakdown popover with new-tab links
    await when.userClicksElement(
      await screen.findByTestId('ranking-metric-android-board-a'),
    );
    const popover = await screen.findByTestId(
      'utilization-breakdown-popover-android-board-a',
    );
    expect(popover).toBeInTheDocument();
    expect(
      within(popover).getByText('Healthy (Operable Capacity)'),
    ).toBeInTheDocument();
    expect(
      within(popover).getByText('Unhealthy (Action Required)'),
    ).toBeInTheDocument();
    const headerLink = within(popover).getByRole('link', {
      name: /android-board-a/i,
    });
    expect(headerLink).toHaveAttribute('target', '_blank');

    // Toggling the trigger closes the popover
    await when.userClicksElement(
      screen.getByTestId('ranking-metric-android-board-a'),
    );
    await then.waitUntilRemoved(() =>
      screen.queryByTestId('utilization-breakdown-popover-android-board-a'),
    );

    // Switch ranking tab to Host Groups -> renders host groups
    await when.userSelectsRankingTab('Host Groups');
    await then.rankingOrderIs(['group-a']);
    then.rpcWasCalledWith('GetAndroidUtilizationTrends', {
      workspace: 'ANDROID_WORKSPACE_ANDROID',
      grouping: 'ANDROID_UTILIZATION_GROUPING_HOST_GROUP',
    });
  });

  it('requires authentication when user is anonymous', async () => {
    given.mountedPath('/ui/fleet/p/android/health');
    given.initialUrl('/ui/fleet/p/android/health');
    given.unauthenticated();

    when.pageIsRendered('Android');

    await then.textIsVisible('Sign in to Fleet Console');
    then.textIsNotVisible('Android Health');
  });
});
