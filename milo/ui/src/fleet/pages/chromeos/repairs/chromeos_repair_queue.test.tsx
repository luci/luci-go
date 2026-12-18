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
  aPriorityRule,
  aRepairQueueItem,
} from '@/fleet/testing_tools/builders/repair_queue_item_builder';
import {
  PhysicalSite,
  Platform,
  RepairActionType,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { given } from './chromeos_repair_dashboard_given';
import { then } from './chromeos_repair_dashboard_then';
import { when } from './chromeos_repair_dashboard_when';

describe('<ChromeOSRepairDashboard /> (Repair Queue & Claiming)', () => {
  jest.setTimeout(25000);

  it('renders page header, priority rules panel, active IRM table, and prioritized queue rows from fake pRPC backend', async () => {
    given.priorityRules([
      aPriorityRule('rule-1', 'model = "volteer"', '650'),
      aPriorityRule('rule-2', 'model = "brya"', '500'),
    ]);
    given.irmIncidents([
      {
        id: 'irm-1',
        masterBugId: '458449804',
        title: 'Fleet-wide lab servo outage',
      },
      {
        id: 'irm-2',
        masterBugId: '',
        title: '',
      },
    ]);
    given.repairQueue([
      aRepairQueueItem(1)
        .withDutId('chromeos15-row2-rack3-host4')
        .withPool('DUT_POOL_QUOTA')
        .withModel('volteer')
        .withHealth(0.824, 0.95)
        .withScore(650)
        .withActiveIrmIds(['458449804', '458449804'])
        .unclaimed(),
      aRepairQueueItem(2)
        .withDutId('chromeos15-row2-rack3-host5')
        .withPool('faft-cr50')
        .withModel('brya')
        .withHealth(0.45, 0.7)
        .withScore(500)
        .claimedBy('user@example.com'),
      aRepairQueueItem(3).withDeviceId('').withPool('missing-id-pool'),
    ]);

    when.dashboardIsRendered();

    then.dashboardHeadersAreVisible();
    then.tableColumnsAre([
      'Rank',
      'ID',
      'Pool',
      'Model',
      'State',
      'Time Broken',
      'Active IRM',
      'Assignee',
      'Repair Actions',
      'Peripherals',
      'Pool / Model Health',
      'Priority Score',
    ]);
    await then.irmIncidentIsVisible('458449804', 'Fleet-wide lab servo outage');
    await then.irmIncidentWithoutBugFallbackIsVisible();
    await then.repairTaskMatches('chromeos15-row2-rack3-host4', {
      rank: 1,
      taskLink: '/ui/fleet/p/chromeos/devices/chromeos15-row2-rack3-host4',
      pool: 'DUT_POOL_QUOTA',
      model: 'volteer',
      health: '82% / 95%',
      score: '+650 pts',
      claimable: true,
    });
    await then.repairTaskMatches('chromeos15-row2-rack3-host5', {
      rank: 2,
      score: '+500 pts',
      claimed: true,
    });
    await then.repairTaskHasPeripherals('chromeos15-row2-rack3-host4', [
      'Servo: OK',
      'Wi-Fi: BROKEN',
      'Bluetooth: MISSING',
    ]);
    await then.repairTaskHasSingleIrmBadge(
      'chromeos15-row2-rack3-host4',
      '458449804',
    );
    await then.repairTaskHasMissingIdFallback('missing-id-pool');
  });

  it('claims an unclaimed task and unclaims a claimed task end-to-end against fake pRPC backend', async () => {
    given.repairQueue([
      aRepairQueueItem(1).withDutId('chromeos15-row2-rack3-host4').unclaimed(),
      aRepairQueueItem(2)
        .withDutId('chromeos15-row2-rack3-host5')
        .claimedBy('user@example.com'),
    ]);

    when.dashboardIsRendered();
    await when.userClaimsTask('chromeos15-row2-rack3-host4');
    await then.repairTaskIsClaimed('chromeos15-row2-rack3-host4');

    await when.userUnclaimsTask('chromeos15-row2-rack3-host5');
    await then.repairTaskIsUnclaimed('chromeos15-row2-rack3-host5');
  });

  it('synchronizes authenticated identity between UI and fake pRPC backend when claiming a task', async () => {
    given.authenticatedAs('user:alice@google.com', 'alice@google.com');
    given.repairQueue([
      aRepairQueueItem(1).withDutId('chromeos15-row2-rack3-host4').unclaimed(),
    ]);

    when.dashboardIsRendered();
    await when.userClaimsTask('chromeos15-row2-rack3-host4');
    await then.repairTaskIsClaimed('chromeos15-row2-rack3-host4');
  });

  it('optimistically updates claim state in flight and rolls back when ClaimRepairTask pRPC call fails', async () => {
    const claimRpc = given.deferredRpc('ClaimRepairTask');
    given.repairQueue([
      aRepairQueueItem(1).withDutId('chromeos15-row2-rack3-host4').unclaimed(),
    ]);

    when.dashboardIsRendered();
    await when.userClaimsTask('chromeos15-row2-rack3-host4');
    await then.repairTaskIsClaimed('chromeos15-row2-rack3-host4');

    await claimRpc.rejectWithError(14, 'Backend unavailable');
    await then.repairTaskIsUnclaimed('chromeos15-row2-rack3-host4');
  });

  it('displays empty state banners when repair queue and active IRM table have no items', async () => {
    given.emptyRepairQueue();
    given.emptyIrmIncidents();

    when.dashboardIsRendered();
    await then.tableIsEmpty();
    await then.irmTableIsEmpty();
  });

  it('displays error alerts when ListRepairQueue, ListPriorityRules, or ListIrmIncidents pRPC calls fail', async () => {
    given.repairQueueError(14, 'Backend service is currently unreachable');
    given.priorityRulesError(14, 'Priority rules service unavailable');
    given.irmIncidentsError(14, 'IRM service unavailable');

    when.dashboardIsRendered();
    await then.repairQueueShowsError();
    await then.priorityRulesShowsError();
    await then.irmTableShowsError();
    then.workforceActivityHasNoInProgressPill();
  });

  it('navigates from Page 1 to Page 2 via user pagination action and displays global ranks (51, 52)', async () => {
    given.initialUrl('/?limit=50');
    given.repairQueue(
      Array.from({ length: 52 }, (_, idx) =>
        aRepairQueueItem(idx + 1).withDutId(
          `chromeos15-row2-rack3-host${idx + 1}`,
        ),
      ),
    );

    when.dashboardIsRendered();
    await then.repairTaskHasRank('chromeos15-row2-rack3-host1', 1);

    await when.userGoesToNextPage();
    await then.repairTaskHasRank('chromeos15-row2-rack3-host51', 51);
    await then.repairTaskHasRank('chromeos15-row2-rack3-host52', 52);
  });

  it('renders Workforce Activity button with In-Progress chip and navigates', async () => {
    given.repairQueue([
      aRepairQueueItem(1).unclaimed(),
      aRepairQueueItem(2).claimedBy('user@example.com'),
    ]);

    when.dashboardIsRendered();
    await then.workforceActivityShowsInProgress(1);

    await when.userOpensWorkforceActivity();
    then.navigatedTo('/ui/fleet/p/chromeos/repairs/workforce');
  });

  it('automatically polls backend every 10s (refetchInterval) and reflects updated repair queue & IRM incidents', async () => {
    jest.useFakeTimers();
    given.irmIncidents([
      {
        id: 'irm-1',
        masterBugId: '458449804',
        title: 'Initial lab servo incident',
      },
    ]);
    given.repairQueue([
      aRepairQueueItem(1).withDutId('chromeos15-row2-rack3-host4').unclaimed(),
    ]);

    when.dashboardIsRendered();
    await then.repairTaskIsUnclaimed('chromeos15-row2-rack3-host4');
    await then.irmIncidentIsVisible('458449804', 'Initial lab servo incident');

    // Simulate backend state changes while the user has the dashboard open.
    given.repairQueue([
      aRepairQueueItem(1)
        .withDutId('chromeos15-row2-rack3-host4')
        .claimedBy('other-engineer@google.com'),
    ]);
    given.irmIncidents([
      {
        id: 'irm-1',
        masterBugId: '458449804',
        title: 'Initial lab servo incident',
      },
      {
        id: 'irm-2',
        masterBugId: '542600013',
        title: 'Newly opened chameleon outage',
      },
    ]);

    // Advance TanStack Query's 10s refetchInterval timer without any manual rerender.
    await when.timePasses(10_000);

    await then.repairTaskIsClaimedByOther(
      'chromeos15-row2-rack3-host4',
      'other-engineer@google.com',
    );
    await then.irmIncidentIsVisible(
      '542600013',
      'Newly opened chameleon outage',
    );
  });

  it('allows taking over a repair task claimed by another engineer without incrementing In-Progress', async () => {
    given.repairQueue([
      aRepairQueueItem(1)
        .withDutId('chromeos15-row2-rack3-host4')
        .claimedBy('other-engineer@google.com'),
    ]);

    when.dashboardIsRendered();
    await then.workforceActivityShowsInProgress(1);
    await then.repairTaskIsClaimedByOther(
      'chromeos15-row2-rack3-host4',
      'other-engineer@google.com',
    );

    await when.userReassignsTaskFrom(
      'chromeos15-row2-rack3-host4',
      'other-engineer@google.com',
    );
    await then.repairTaskIsClaimed('chromeos15-row2-rack3-host4');
    await then.workforceActivityShowsInProgress(1);
  });

  it('displays priority score breakdown popover with matched, negative, unknown, and empty rules', async () => {
    given.priorityRules([
      aPriorityRule('rule-1', 'model = "volteer"', '650'),
      aPriorityRule('rule-neg', 'pool = "faft-cr50"', '-50'),
    ]);
    given.repairQueue([
      aRepairQueueItem(1)
        .withDutId('chromeos15-row2-rack3-host4')
        .withModel('volteer')
        .withPool('faft-cr50'),
      aRepairQueueItem(2)
        .withDutId('chromeos15-row2-rack3-host5')
        .withModel('brya')
        .withPool('DUT_POOL_QUOTA'),
    ]);

    when.dashboardIsRendered();
    await when.userHoversScoreCell('chromeos15-row2-rack3-host4');
    await then.scoreBreakdownShowsRule('rule-1', /2 rules matched/i);
    await then.scoreBreakdownShowsRule('rule-neg', /2 rules matched/i);
    await then.scoreBreakdownShowsTotal('= 600 pts');

    await when.userHoversScoreCell('chromeos15-row2-rack3-host5');
    await then.scoreBreakdownShowsEmpty();

    // Deleting a rule removes it from rulesById immediately; while the queue
    // refetch is still in flight, hovering falls back to `Rule #<id>`.
    const pendingQueueRefetch = given.deferredRpc('ListRepairQueue');
    await when.userDeletesRule('rule-neg');
    await when.userHoversScoreCell('chromeos15-row2-rack3-host4');
    await then.scoreBreakdownShowsUnknownRule('rule-neg');
    await pendingQueueRefetch.resolveWith({
      repairQueueItems: [],
      totalSize: 0,
      nextPageToken: '',
    });
  });

  it('restores lab from localStorage, switches active lab via LabSelector, syncs URL & storage, and clears cursor', async () => {
    given.initialUrl('/?cursor=page2token');
    given.storedRepairLab('IAD65');
    given.repairQueue([
      aRepairQueueItem(1).withDutId('chromeos15-row2-rack3-host4'),
    ]);

    when.dashboardIsRendered();
    await then.selectedLabIs('IAD65');

    await when.userSelectsLab('EM25');
    await then.selectedLabIs('EM25');
    then.searchParamIs('lab', 'EM25');
    then.searchParamIs('cursor', null);
    then.storedRepairLabIs('EM25');
    then.rpcWasCalledWith('ListRepairQueue', { lab: 'EM25' });
  });

  it('renders in-flight repair health badges (+10% / +5%) and Active IRM bug chips in queue rows', async () => {
    given.irmIncidents([
      {
        id: 'irm-1',
        masterBugId: '458449804',
        title: 'Fleet-wide lab servo outage',
      },
    ]);
    given.repairQueue([
      aRepairQueueItem(1)
        .withDutId('chromeos15-row2-rack3-host4')
        .withHealth(0.82, 0.95)
        .withInRepairHealth(0.1, 0.05)
        .withActiveIrmIds(['458449804']),
    ]);

    when.dashboardIsRendered();
    await then.repairTaskMatches('chromeos15-row2-rack3-host4', {
      rank: 1,
      health: '82% (+10%)/95% (+5%)',
      activeIrmBugId: '458449804',
    });
  });

  it('pins caller-claimed tasks to top with objective Rank and My tasks link', async () => {
    given.authenticatedAs(
      'user:operator1@example.com',
      'operator1@example.com',
    );
    given.repairQueue([
      aRepairQueueItem(1)
        .withDutId('demo-cros-r2-rk1-h2')
        .withPool('mock-pool-canary')
        .withModel('demo-model-one')
        .withScore(900)
        .unclaimed(),
      aRepairQueueItem(2)
        .withDutId('chromeos6-row1-rack2-host3')
        .withPool('mock-pool-canary')
        .withModel('demo-model-one')
        .withScore(600)
        .claimedBy('other@example.com'),
      aRepairQueueItem(3)
        .withDutId('host-1')
        .withPool('mock-pool-canary')
        .withModel('sim-model-nine')
        .withScore(100)
        .claimedBy('operator1@example.com'),
    ]);

    when.dashboardIsRendered();

    // Caller's task (objective rank 3) is pinned above higher-priority unclaimed/other tasks.
    await then.rowOrderIs([
      'host-1',
      'demo-cros-r2-rk1-h2',
      'chromeos6-row1-rack2-host3',
    ]);
    await then.repairTaskIsPinnedWithRank('host-1', 3);
    await then.repairTaskIsNotPinned('demo-cros-r2-rk1-h2', 1);
    await then.repairTaskIsNotPinned('chromeos6-row1-rack2-host3', 2);
    await then.myTasksActionLinksToDevices(
      1,
      ['host-1'],
      ['demo-cros-r2-rk1-h2', 'chromeos6-row1-rack2-host3'],
    );

    // Claiming an unclaimed task pins it to the top and adds it to "My tasks (2)".
    await when.userClaimsTask('demo-cros-r2-rk1-h2');
    await then.rowOrderIs([
      'demo-cros-r2-rk1-h2',
      'host-1',
      'chromeos6-row1-rack2-host3',
    ]);
    await then.repairTaskIsPinnedWithRank('demo-cros-r2-rk1-h2', 1);
    await then.repairTaskIsPinnedWithRank('host-1', 3);
    await then.myTasksActionLinksToDevices(
      2,
      ['demo-cros-r2-rk1-h2', 'host-1'],
      ['chromeos6-row1-rack2-host3'],
    );

    // Unclaiming both tasks unpins them and hides the "My tasks" action.
    await when.userUnclaimsTask('demo-cros-r2-rk1-h2');
    await when.userUnclaimsTask('host-1');
    await then.repairTaskIsNotPinned('demo-cros-r2-rk1-h2', 1);
    await then.repairTaskIsNotPinned('host-1', 3);
    then.myTasksActionIsHidden();
  });

  it('keeps remaining pinned rows styled during in-flight unclaim and ignores blank deviceIds in My tasks count', async () => {
    given.authenticatedAs(
      'user:operator1@example.com',
      'operator1@example.com',
    );
    const unclaimRpc = given.deferredRpc('UnclaimRepairTask');
    given.repairQueue([
      aRepairQueueItem(1)
        .withDutId('demo-cros-r2-rk1-h2')
        .withPool('mock-pool-canary')
        .withModel('demo-model-one')
        .withScore(900)
        .claimedBy('operator1@example.com'),
      aRepairQueueItem(2)
        .withDutId('host-1')
        .withPool('mock-pool-canary')
        .withModel('sim-model-nine')
        .withScore(500)
        .claimedBy('operator1@example.com'),
      aRepairQueueItem(3)
        .withDeviceId('   ')
        .withPool('missing-id-pool')
        .withModel('demo-model-one')
        .withScore(300)
        .claimedBy('operator1@example.com'),
      aRepairQueueItem(4)
        .withDutId('host-2')
        .withPool('mock-pool-canary')
        .withModel('demo-model-one')
        .withScore(800)
        .unclaimed(),
    ]);

    when.dashboardIsRendered();

    await then.repairTaskIsPinnedWithRank('demo-cros-r2-rk1-h2', 1);
    await then.repairTaskIsPinnedWithRank('host-1', 2);
    // Blank-deviceId task is omitted from both the count and the device-list URL.
    await then.myTasksActionLinksToDevices(
      2,
      ['demo-cros-r2-rk1-h2', 'host-1'],
      ['host-2'],
    );

    // Unclaim the first pinned row while UnclaimRepairTask is held in flight:
    // row 0 unpins immediately, while row 1 (host-1) keeps its pinned styling.
    await when.userUnclaimsTask('demo-cros-r2-rk1-h2');
    await then.repairTaskIsNotPinned('demo-cros-r2-rk1-h2', 1);
    await then.repairTaskIsPinnedWithRank('host-1', 2);
    await then.myTasksActionLinksToDevices(
      1,
      ['host-1'],
      ['demo-cros-r2-rk1-h2', 'host-2'],
    );

    // Rejecting the RPC rolls row 0 back to pinned cleanly.
    await unclaimRpc.rejectWithError(14, 'Backend unavailable');
    await then.repairTaskIsPinnedWithRank('demo-cros-r2-rk1-h2', 1);
    await then.repairTaskIsPinnedWithRank('host-1', 2);
  });

  it('forwards explicit lab prop on ChromeOSRepairTable to ListRepairQueue, ListPriorityRules, and ClaimRepairTask', async () => {
    given.initialUrl('/?lab=IAD65');
    given.priorityRules([
      aPriorityRule('rule-em25', 'model = "volteer"', '80', 'EM25'),
    ]);
    given.repairQueue([
      aRepairQueueItem(1)
        .withDutId('chromeos6-row1-rack2-host3')
        .withModel('volteer')
        .unclaimed(),
    ]);

    when.repairTableIsRenderedWithLab('EM25');
    await then.repairTaskMatches('chromeos6-row1-rack2-host3', {
      rank: 1,
      score: '+80 pts',
    });
    then.rpcWasCalledWith('ListRepairQueue', { lab: 'EM25', siteId: 'EM25' });
    then.rpcWasCalledWith('ListPriorityRules', { lab: 'EM25', siteId: 'EM25' });

    await when.userHoversScoreCell('chromeos6-row1-rack2-host3');
    await then.scoreBreakdownShowsRule(
      'rule-em25',
      /1 rule matched/i,
      /volteer/i,
    );

    await when.userClaimsTask('chromeos6-row1-rack2-host3');
    await then.repairTaskIsClaimed('chromeos6-row1-rack2-host3');
    then.rpcWasCalledWith('ClaimRepairTask', { siteId: 'EM25' });
  });

  describe('PhysicalSites scoping', () => {
    const ALPHA_FILTER = 'model = "mock-model-alpha"';
    const BETA_FILTER = 'model = "mock-model-beta"';
    const MOCK_SITES = [
      {
        id: 'SITE-ALPHA',
        name: 'Alpha Test Lab',
        platformFilters: [
          { platform: Platform.CHROMEOS, filter: ALPHA_FILTER },
        ],
      },
      {
        id: 'SITE-BETA',
        name: 'Beta Test Lab',
        platformFilters: [{ platform: Platform.CHROMEOS, filter: BETA_FILTER }],
      },
      {
        id: 'SITE-ANDROID-ONLY',
        name: 'Android Only Lab',
        platformFilters: [
          { platform: Platform.ANDROID, filter: 'lab_name = "mock-android"' },
        ],
      },
    ];
    const mockQueueItems = () => [
      aRepairQueueItem(1)
        .withDutId('demo-dut-alpha-1')
        .withModel('mock-model-alpha')
        .unclaimed(),
      aRepairQueueItem(2)
        .withDutId('demo-dut-beta-1')
        .withModel('mock-model-beta')
        .unclaimed(),
    ];

    it('resolves ?lab= case-insensitively, scopes queue/rules/claim without raw filters, and carries ?site= to workforce', async () => {
      given.initialUrl(
        '/?lab=site-beta&filters=model+%3D+%22mock-model-alpha%22',
      );
      given.physicalSites(MOCK_SITES);
      given.priorityRules([
        aPriorityRule('rule-all', BETA_FILTER, '50', ''),
        aPriorityRule('rule-alpha', ALPHA_FILTER, '300', 'SITE-ALPHA'),
        aPriorityRule('rule-beta', BETA_FILTER, '150', 'SITE-BETA'),
      ]);
      given.repairQueue(mockQueueItems());

      when.dashboardIsRendered();

      await then.selectedLabIs('SITE-BETA');
      await then.repairTaskMatches('demo-dut-beta-1', {
        rank: 1,
        score: '+150 pts',
      });
      then.textIsNotVisible('demo-dut-alpha-1');
      await then.ruleExists('rule-beta');
      await then.ruleDoesNotExist('rule-all');
      then.everyRpcCallPayloadIs('ListRepairQueue', {
        pageSize: 100,
        lab: 'SITE-BETA',
        siteId: 'SITE-BETA',
      });

      await when.userClaimsTask('demo-dut-beta-1');
      await then.repairTaskIsClaimed('demo-dut-beta-1');
      then.rpcWasCalledWith('ClaimRepairTask', { siteId: 'SITE-BETA' });

      await when.userOpensWorkforceActivity();
      then.navigatedTo('/ui/fleet/p/chromeos/repairs/workforce');
      then.searchParamIs('site', 'SITE-BETA');
      then.searchParamIs('lab', null);
    });

    it('defaults to All sites without touching localStorage, sorts sites by broken count, and isolates rules when switching', async () => {
      given.storedRepairLab('MTV');
      given.physicalSites(MOCK_SITES);
      given.siteBrokenCounts({ [ALPHA_FILTER]: 2, [BETA_FILTER]: 12 });
      given.priorityRules([
        aPriorityRule('rule-all', ALPHA_FILTER, '50', ''),
        aPriorityRule('rule-alpha', ALPHA_FILTER, '300', 'SITE-ALPHA'),
      ]);
      given.repairQueue(mockQueueItems());

      when.dashboardIsRendered();

      await then.selectedLabIs('');
      await then.repairTaskMatches('demo-dut-alpha-1', {
        rank: 1,
        score: '+50 pts',
      });
      await then.repairTaskMatches('demo-dut-beta-1', { rank: 2 });
      then.everyRpcCallPayloadIs('ListRepairQueue', { pageSize: 100 });
      then.everyRpcCallPayloadIs('ListPriorityRules', {});

      await when.userOpensLabSelector();
      await then.labOptionsAre([
        { id: '', label: 'All sites' },
        { id: 'SITE-BETA', label: /Beta Test Lab \(SITE-BETA\).*12 broken/ },
        { id: 'SITE-ALPHA', label: /Alpha Test Lab \(SITE-ALPHA\).*2 broken/ },
      ]);
      await then.manageSitesLinkPointsTo('/ui/fleet/sites');

      await when.userClicksLabOption('SITE-ALPHA');
      await then.selectedLabIs('SITE-ALPHA');
      then.searchParamIs('site', 'SITE-ALPHA');
      then.searchParamIs('lab', null);
      then.storedRepairLabIs('MTV');
      await then.repairTaskMatches('demo-dut-alpha-1', {
        rank: 1,
        score: '+300 pts',
      });
      then.textIsNotVisible('demo-dut-beta-1');

      await when.userSelectsLab('');
      await then.selectedLabIs('');
      then.searchParamIs('site', null);
      then.searchParamIs('lab', null);
      then.storedRepairLabIs('MTV');
      await then.repairTaskMatches('demo-dut-alpha-1', {
        rank: 1,
        score: '+50 pts',
      });
      await then.repairTaskMatches('demo-dut-beta-1', { rank: 2 });
    });

    it('loads default All sites without waterfall and stays on All sites when no ChromeOS sites exist', async () => {
      const sitesRpc = given.deferredPhysicalSites();
      given.repairQueue(mockQueueItems());

      when.dashboardIsRendered();

      await then.repairTaskMatches('demo-dut-alpha-1', { rank: 1 });
      await sitesRpc.resolveWith({ physicalSites: [] });

      await then.selectedLabIs('');
      await when.userOpensLabSelector();
      await then.labOptionsAre([{ id: '', label: 'All sites' }]);
    });

    it('holds downstream RPCs and hides In-Progress pill while resolving deep-linked ?site=', async () => {
      given.initialUrl('/?site=site-alpha');
      const sitesRpc = given.deferredPhysicalSites();
      given.repairQueue(mockQueueItems());

      when.dashboardIsRendered();

      then.workforceActivityHasNoInProgressPill();
      then.rpcWasNotCalled('ListRepairQueue');
      then.rpcWasNotCalled('ListPriorityRules');

      await sitesRpc.resolveWith({
        physicalSites: MOCK_SITES.map((s) =>
          PhysicalSite.toJSON(PhysicalSite.fromPartial(s)),
        ),
      });
      await then.selectedLabIs('SITE-ALPHA');
      await then.repairTaskMatches('demo-dut-alpha-1', { rank: 1 });
    });

    it('preserves URL site param when ListPhysicalSites fails instead of falling back to MTV', async () => {
      given.initialUrl('/?lab=US-PAO-EM25');
      given.physicalSitesError(14, 'PhysicalSites unavailable');
      given.repairQueue([
        aRepairQueueItem(1)
          .withDutId('demo-dut-em25-1')
          .withModel('mock-model-alpha'),
      ]);

      when.dashboardIsRendered();

      await then.selectedLabIs('US-PAO-EM25');
      await then.repairTaskMatches('demo-dut-em25-1', { rank: 1 });
      then.rpcWasCalledWith('ListRepairQueue', {
        lab: 'US-PAO-EM25',
        siteId: 'US-PAO-EM25',
      });
      then.rpcWasCalledWith('ListPriorityRules', {
        lab: 'US-PAO-EM25',
        siteId: 'US-PAO-EM25',
      });
      then.searchParamIs('lab', 'US-PAO-EM25');

      await when.userOpensLabSelector();
      await then.labOptionsAre([{ id: '', label: 'All sites' }]);
      await then.manageSitesLinkPointsTo('/ui/fleet/sites');
    });
  });

  describe('Repair Actions modal', () => {
    it('gates Repair Actions by claim owner and shows read-only handoff icons on other technicians rows', async () => {
      given.authenticatedAs('user:tech@google.com', 'tech@google.com');
      given.repairActionsEnabled();
      given.repairQueue([
        aRepairQueueItem(1)
          .withDutId('chromeos15-row2-rack3-host4')
          .unclaimed()
          .withRepairActions([
            RepairActionType.REPAIR_ACTION_TYPE_LABSTATION_REBOOT_POWERCYCLE,
          ]),
        aRepairQueueItem(2)
          .withDutId('chromeos15-row2-rack3-host5')
          .claimedBy('other@google.com')
          .withRepairActions([
            RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_DUT_MANUAL,
            RepairActionType.REPAIR_ACTION_TYPE_SERVO_HARDWARE_SWAP,
          ]),
        aRepairQueueItem(3)
          .withDutId('chromeos15-row2-rack3-host6')
          .claimedBy('tech@google.com'),
      ]);

      when.dashboardIsRendered();

      then.tableColumnsAre([
        'Rank',
        'ID',
        'Pool',
        'Model',
        'State',
        'Time Broken',
        'Active IRM',
        'Assignee',
        'Repair Actions',
        'Peripherals',
        'Pool / Model Health',
        'Priority Score',
      ]);
      await then.repairActionsButtonIsNotVisible('chromeos15-row2-rack3-host4');
      await then.rowHasReadOnlyRepairActions('chromeos15-row2-rack3-host4', [
        'Reboot Labstn',
      ]);
      await then.repairActionsButtonIsNotVisible('chromeos15-row2-rack3-host5');
      await then.rowHasReadOnlyRepairActions('chromeos15-row2-rack3-host5', [
        'Cycle DUT',
        'Swap Servo',
      ]);
      await then.repairActionsButtonIsVisible('chromeos15-row2-rack3-host6');

      await when.userOpensRepairActionsModal('chromeos15-row2-rack3-host6');
      await then.repairActionsModalIsOpen('chromeos15-row2-rack3-host6');

      await when.userCancelsRepairActionsModal();
      await then.repairActionsModalIsClosed();
    });

    it('logs repeated actions, shows repeat badges and Done strip, and supports 1-click undo from both modal and table row', async () => {
      given.authenticatedAs('user:tech@google.com', 'tech@google.com');
      given.repairActionsEnabled();
      given.repairQueue([
        aRepairQueueItem(1)
          .withDutId('chromeos15-row2-rack3-host6')
          .claimedBy('tech@google.com'),
      ]);

      when.dashboardIsRendered();
      await when.userOpensRepairActionsModal('chromeos15-row2-rack3-host6');

      await when.userClicksRepairActionTile(
        RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_DUT_MANUAL,
      );
      await when.userClicksRepairActionTile(
        RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_DUT_MANUAL,
      );
      await when.userClicksRepairActionTile(
        RepairActionType.REPAIR_ACTION_TYPE_SERVO_POWER_CYCLE_REPLUG,
      );

      await then.repairActionTileShowsRepeatCount(
        RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_DUT_MANUAL,
        2,
      );
      await then.modalDoneStepsAre(['Cycle DUT', 'Cycle DUT', 'Replug Servo']);

      await when.userUndoesModalDoneStep(1);
      await then.modalDoneStepsAre(['Cycle DUT', 'Replug Servo']);
      await then.repairActionTileShowsRepeatCount(
        RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_DUT_MANUAL,
        1,
      );

      await when.userSavesRepairActionsModal();
      await then.repairActionsModalIsClosed();
      await then.rowHasEditableRepairActions('chromeos15-row2-rack3-host6', [
        'Cycle DUT',
        'Replug Servo',
      ]);

      await when.userUndoesRowRepairAction('chromeos15-row2-rack3-host6', 0);
      await then.rowHasEditableRepairActions('chromeos15-row2-rack3-host6', [
        'Replug Servo',
      ]);
    });

    it('optimistically saves repair actions on Save and rolls back when UpdateRepairActions fails', async () => {
      given.authenticatedAs('user:tech@google.com', 'tech@google.com');
      given.repairActionsEnabled();
      const updateRpc = given.deferredRpc('UpdateRepairActions');
      given.repairQueue([
        aRepairQueueItem(1)
          .withDutId('chromeos15-row2-rack3-host6')
          .claimedBy('tech@google.com'),
      ]);

      when.dashboardIsRendered();
      await when.userOpensRepairActionsModal('chromeos15-row2-rack3-host6');
      await when.userClicksRepairActionTile(
        RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_DUT_MANUAL,
      );
      await then.modalDoneStepsAre(['Cycle DUT']);

      await when.userSavesRepairActionsModal();
      await then.repairActionsModalIsClosed();
      await then.rowHasEditableRepairActions('chromeos15-row2-rack3-host6', [
        'Cycle DUT',
      ]);

      await updateRpc.rejectWithError(7, 'Permission denied');
      await then.rowHasEditableRepairActions('chromeos15-row2-rack3-host6', []);
    });

    it('discards unsaved modal edits on Cancel without calling UpdateRepairActions', async () => {
      given.authenticatedAs('user:tech@google.com', 'tech@google.com');
      given.repairActionsEnabled();
      given.repairQueue([
        aRepairQueueItem(1)
          .withDutId('chromeos15-row2-rack3-host6')
          .claimedBy('tech@google.com'),
      ]);

      when.dashboardIsRendered();
      await when.userOpensRepairActionsModal('chromeos15-row2-rack3-host6');
      await when.userClicksRepairActionTile(
        RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_DUT_MANUAL,
      );
      await when.userSelectsRepairDurationPreset(30);
      await when.userTypesRepairNotes('Unsaved draft note');
      await then.modalDoneStepsAre(['Cycle DUT']);

      await when.userCancelsRepairActionsModal();
      await then.repairActionsModalIsClosed();
      await then.rowHasEditableRepairActions('chromeos15-row2-rack3-host6', []);
    });

    it('persists custom multi-digit minutes (150, 25) and shift-handoff notes without wiping or blurring', async () => {
      given.authenticatedAs('user:tech@google.com', 'tech@google.com');
      given.repairActionsEnabled();
      given.repairQueue([
        aRepairQueueItem(1)
          .withDutId('chromeos15-row2-rack3-host5')
          .unclaimed()
          .withRepairDurationMinutes(30)
          .withRepairNotes('Left waiting on replacement battery'),
        aRepairQueueItem(2)
          .withDutId('chromeos15-row2-rack3-host6')
          .claimedBy('tech@google.com'),
      ]);

      when.dashboardIsRendered();
      await then.rowShowsRepairDuration('chromeos15-row2-rack3-host5', '30m');
      await then.rowShowsRepairNote(
        'chromeos15-row2-rack3-host5',
        'Left waiting on replacement battery',
      );

      // Typing "150" passes through preset "15" on the second keystroke and
      // must not wipe the input or lose focus mid-typing.
      await when.userOpensRepairActionsModal('chromeos15-row2-rack3-host6');
      await when.userTypesCustomRepairDuration('150{Enter}');
      await when.userSavesRepairActionsModal();
      await then.repairActionsModalIsClosed();
      await then.rowShowsRepairDuration('chromeos15-row2-rack3-host6', '150m');

      // Non-preset multi-digit value ("25") must also survive without blurring.
      await when.userOpensRepairActionsModal('chromeos15-row2-rack3-host6');
      await when.userTypesCustomRepairDuration('25');
      await when.userTypesRepairNotes('Swapped servo');
      await when.userSavesRepairActionsModal();
      await then.repairActionsModalIsClosed();

      await then.rowShowsRepairDuration('chromeos15-row2-rack3-host6', '25m');
      await then.rowShowsRepairNote(
        'chromeos15-row2-rack3-host6',
        'Swapped servo',
      );

      // Invalid custom duration characters (e.g. "25e") must not silently wipe
      // the saved duration.
      await when.userOpensRepairActionsModal('chromeos15-row2-rack3-host6');
      await when.userTypesCustomRepairDuration('25e');
      await when.userSavesRepairActionsModal();
      await then.repairActionsModalIsClosed();
      await then.rowShowsRepairDuration('chromeos15-row2-rack3-host6', '25m');
    });

    it('commits notes atomically when clicking a preset and action tile right after editing', async () => {
      given.authenticatedAs('user:tech@google.com', 'tech@google.com');
      given.repairActionsEnabled();
      given.repairQueue([
        aRepairQueueItem(1)
          .withDutId('chromeos15-row2-rack3-host6')
          .claimedBy('tech@google.com'),
      ]);

      when.dashboardIsRendered();
      await when.userOpensRepairActionsModal('chromeos15-row2-rack3-host6');
      await when.userTypesRepairNotes('Fixed USB-C');
      await when.userSelectsRepairDurationPreset(15);
      await when.userClicksRepairActionTile(
        RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_DUT_MANUAL,
      );
      await then.modalDoneStepsAre(['Cycle DUT']);
      await when.userSavesRepairActionsModal();
      await then.repairActionsModalIsClosed();

      await then.rowShowsRepairDuration('chromeos15-row2-rack3-host6', '15m');
      await then.rowShowsRepairNote(
        'chromeos15-row2-rack3-host6',
        'Fixed USB-C',
      );
      await then.rowHasEditableRepairActions('chromeos15-row2-rack3-host6', [
        'Cycle DUT',
      ]);
    });
  });
});
