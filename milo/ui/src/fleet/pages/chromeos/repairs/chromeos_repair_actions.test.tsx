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

import { aRepairQueueItem } from '@/fleet/testing_tools/builders/repair_queue_item_builder';
import { RepairActionType } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';
import {
  TaskResultResponse,
  TaskState,
} from '@/proto/go.chromium.org/luci/swarming/proto/api_v2/swarming.pb';

import { given } from './chromeos_repair_dashboard_given';
import { then } from './chromeos_repair_dashboard_then';
import { when } from './chromeos_repair_dashboard_when';

describe('<ChromeOSRepairDashboard /> (Repair Actions & Autorepair)', () => {
  jest.setTimeout(25000);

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
  });

  it('preserves saved custom duration when entering invalid characters or clearing before invalid input', async () => {
    given.authenticatedAs('user:tech@google.com', 'tech@google.com');
    given.repairActionsEnabled();
    given.repairQueue([
      aRepairQueueItem(1)
        .withDutId('chromeos15-row2-rack3-host6')
        .claimedBy('tech@google.com')
        .withRepairDurationMinutes(25),
    ]);

    when.dashboardIsRendered();
    await when.userOpensRepairActionsModal('chromeos15-row2-rack3-host6');
    await when.userTypesCustomRepairDuration('25e');
    await when.userSavesRepairActionsModal();
    await then.repairActionsModalIsClosed();
    await then.rowShowsRepairDuration('chromeos15-row2-rack3-host6', '25m');

    await when.userOpensRepairActionsModal('chromeos15-row2-rack3-host6');
    await when.userTypesCustomRepairDuration('0');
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
    await then.rowShowsRepairNote('chromeos15-row2-rack3-host6', 'Fixed USB-C');
    await then.rowHasEditableRepairActions('chromeos15-row2-rack3-host6', [
      'Cycle DUT',
    ]);
  });

  it('shows active Autorepair running from Swarming while ignoring stale unclaimed failures', async () => {
    const staleFailIso = new Date(Date.now() - 60 * 60 * 1000).toISOString();
    given.authenticatedAs('user:tech@google.com', 'tech@google.com');
    given.repairActionsEnabled();
    given.repairQueue([
      aRepairQueueItem(1).withDutId('dut-active').unclaimed(),
      aRepairQueueItem(2).withDutId('dut-stale-fail').unclaimed(),
    ]);
    given.swarmingAutorepairTasks([
      TaskResultResponse.fromPartial({
        taskId: 'swarm-active-1',
        name: 'bb-8662340744973522833-chromeos/labpack_runner/repair',
        state: TaskState.RUNNING,
        tags: ['dut_id:dut-active', 'builder:repair'],
      }),
      TaskResultResponse.fromPartial({
        taskId: 'swarm-stale-fail',
        name: 'bb-1111111111111111111-chromeos/labpack_runner/repair',
        state: TaskState.COMPLETED,
        failure: true,
        completedTs: staleFailIso,
        tags: ['dut_id:dut-stale-fail', 'builder:repair'],
      }),
    ]);

    when.dashboardIsRendered();
    await then.rowShowsAutorepairPill(
      'dut-active',
      'running',
      'https://ci.chromium.org/p/chromeos/builders/labpack_runner/repair/b8662340744973522833/infra',
    );
    await then.rowHasNoAutorepairPill('dut-stale-fail');
  });

  it('shows Autorepair failed only for Fleet Console-triggered runs across all rows and clears once a newer action is logged', async () => {
    const failedIso = new Date(Date.now() - 5 * 60 * 1000).toISOString();
    given.authenticatedAs('user:tech@google.com', 'tech@google.com');
    given.repairActionsEnabled();
    given.repairQueue([
      aRepairQueueItem(1)
        .withDutId('dut-non-fcon-fail')
        .claimedBy('other-tech@google.com'),
      aRepairQueueItem(2).withDutId('dut-unclaimed-fcon-fail').unclaimed(),
      aRepairQueueItem(3)
        .withDutId('chromeos15-row2-rack3-host6')
        .claimedBy('tech@google.com'),
    ]);
    given.swarmingAutorepairTasks([
      TaskResultResponse.fromPartial({
        taskId: 'swarm-auto-fail',
        name: 'bb-1111111111111111111-chromeos/labpack_runner/repair',
        state: TaskState.COMPLETED,
        failure: true,
        completedTs: failedIso,
        tags: ['dut_id:dut-non-fcon-fail', 'builder:repair'],
      }),
      TaskResultResponse.fromPartial({
        taskId: 'swarm-unclaimed-fcon-fail',
        name: 'bb-2222222222222222222-chromeos/labpack_runner/verify',
        state: TaskState.COMPLETED,
        failure: true,
        completedTs: failedIso,
        tags: [
          'dut_id:dut-unclaimed-fcon-fail',
          'builder:verify',
          'client:fleet-console',
        ],
      }),
      TaskResultResponse.fromPartial({
        taskId: 'swarm-my-fcon-fail',
        name: 'bb-8662400959142133249-chromeos/labpack_runner/verify',
        state: TaskState.COMPLETED,
        failure: true,
        completedTs: failedIso,
        tags: [
          'dut_id:chromeos15-row2-rack3-host6',
          'builder:verify',
          'client:fleet-console',
        ],
      }),
    ]);

    when.dashboardIsRendered();
    const unclaimedFailUrl =
      'https://ci.chromium.org/p/chromeos/builders/labpack_runner/verify/b2222222222222222222/infra';
    const myFailUrl =
      'https://ci.chromium.org/p/chromeos/builders/labpack_runner/verify/b8662400959142133249/infra';

    await then.rowHasNoAutorepairPill('dut-non-fcon-fail');
    await then.rowShowsAutorepairPill(
      'dut-unclaimed-fcon-fail',
      'failed',
      unclaimedFailUrl,
    );
    await then.rowShowsAutorepairPill(
      'chromeos15-row2-rack3-host6',
      'failed',
      myFailUrl,
    );

    await when.userOpensRepairActionsModal('chromeos15-row2-rack3-host6');
    await then.modalShowsAutorepairPill('failed', myFailUrl);

    // Logging a newer manual action supersedes the prior autorepair failure.
    await when.userClicksRepairActionTile(
      RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_DUT_MANUAL,
    );
    await when.userSavesRepairActionsModal();
    await then.repairActionsModalIsClosed();
    await then.rowHasNoAutorepairPill('chromeos15-row2-rack3-host6');
  });

  it('schedules Run autorepair immediately, reflects running state in the button, and persists after Cancel', async () => {
    const claimedIso = new Date(Date.now() - 10 * 60 * 1000).toISOString();
    given.authenticatedAs('user:tech@google.com', 'tech@google.com');
    given.repairActionsEnabled();
    given.userCanRunAdminTasks(true);
    given.repairQueue([
      aRepairQueueItem(1)
        .withDutId('C479373')
        .withDeviceId('satlab-0wgtfqin-host1')
        .claimedBy('tech@google.com', claimedIso),
    ]);
    given.scheduleAutorepairResponse({
      sessionId: 'sess-repair-1',
      results: [
        {
          unitName: 'satlab-0wgtfqin-host1',
          taskUrl:
            'https://chromeos-swarming.appspot.com/tasklist?f=scheduke-admin-task:satlab-0wgtfqin-host1-1',
        },
      ],
    });

    when.dashboardIsRendered();
    await when.userOpensRepairActionsModal('satlab-0wgtfqin-host1');
    await when.userClicksRunAutorepairInModal();

    const expectedSchedukeUrl =
      'https://chromeos-swarming.appspot.com/tasklist?f=scheduke-admin-task:satlab-0wgtfqin-host1-1';
    await then.modalShowsAutorepairPill('running', expectedSchedukeUrl);
    await then.modalRunAutorepairIsRunning();
    await then.modalHasNoDoneSteps();
    then.scheduleAutorepairCalledWith('satlab-0wgtfqin-host1', []);

    await when.userCancelsRepairActionsModal();
    await then.rowShowsAutorepairPill(
      'satlab-0wgtfqin-host1',
      'running',
      expectedSchedukeUrl,
    );
  });

  it('gates Run autorepair on admin permission and surfaces scheduling or empty-result errors', async () => {
    const claimedIso = new Date(Date.now() - 10 * 60 * 1000).toISOString();
    given.authenticatedAs('user:tech@google.com', 'tech@google.com');
    given.repairActionsEnabled();
    given.userCanRunAdminTasks(false);
    given.repairQueue([
      aRepairQueueItem(1)
        .withDutId('chromeos15-row2-rack3-host6')
        .claimedBy('tech@google.com', claimedIso),
    ]);

    when.dashboardIsRendered();
    await when.userOpensRepairActionsModal('chromeos15-row2-rack3-host6');
    await when.userClicksRunAutorepairInModal();
    await then.adminAccessRequiredDialogIsShown();
    then.scheduleAutorepairNotCalled();

    // Grant permission and simulate a per-DUT scheduling error.
    given.userCanRunAdminTasks(true);
    given.scheduleAutorepairResponse({
      sessionId: 'sess-err-1',
      results: [
        {
          unitName: 'chromeos15-row2-rack3-host6',
          errorMessage: 'UFS host not found',
        },
      ],
    });
    await when.userClicksButton('Close');
    await when.userClicksRunAutorepairInModal();
    await then.modalShowsScheduleError('UFS host not found');
    await then.modalHasNoAutorepairPill();
    then.scheduleAutorepairCalledWith('chromeos15-row2-rack3-host6', []);

    // Empty results should surface an error rather than triggering Autorepair running.
    given.scheduleAutorepairResponse({
      sessionId: 'sess-empty-1',
      results: [],
    });
    await when.userClicksRunAutorepairInModal();
    await then.modalShowsScheduleError(
      'Autorepair request returned no results for chromeos15-row2-rack3-host6.',
    );
    await then.modalHasNoAutorepairPill();
  });

  it('disables Run autorepair when device hostname is missing', async () => {
    const claimedIso = new Date(Date.now() - 10 * 60 * 1000).toISOString();
    given.authenticatedAs('user:tech@google.com', 'tech@google.com');
    given.repairActionsEnabled();
    given.repairQueue([
      aRepairQueueItem(1)
        .withDutId('asset-no-host')
        .withDeviceId('')
        .claimedBy('tech@google.com', claimedIso),
    ]);

    when.dashboardIsRendered();
    await when.userOpensRepairActionsModal('asset-no-host');
    await then.modalRunAutorepairIsDisabled();
  });
});
