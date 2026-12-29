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

import { FILTERS_PARAM_KEY } from '@/fleet/constants/param_keys';
import {
  REPAIR_LAB_LOCAL_STORAGE_KEY,
  RepairLab,
} from '@/fleet/pages/chromeos/repairs/use_repair_lab';
import {
  fleetFeedback,
  fleetTable,
  genericThen,
} from '@/fleet/testing_tools/integration/fleet_integration_test';
import { fakeFleetConsoleBackend } from '@/fleet/testing_tools/mock_api/fake_fleet_console_backend';
import { RepairActionType } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

export interface ExpectedRepairTaskRow {
  rank?: string | number;
  taskLink?: string;
  pool?: string;
  model?: string;
  health?: string | RegExp;
  score?: string;
  activeIrmBugId?: string;
  claimable?: boolean;
  claimed?: boolean;
}

export const then = {
  ...genericThen,

  dashboardHeadersAreVisible() {
    genericThen.headingIsVisible('ChromeOS Manual Repair Dashboard', 4);
    genericThen.headingIsVisible(/Priority Scoring Rules/i, 6);
    genericThen.headingIsVisible('Prioritized Manual Repair Queue', 6);
  },

  async repairTaskMatches(dutId: string, expected: ExpectedRepairTaskRow) {
    const row = await fleetTable.findRowByText(dutId);
    const rowScope = fleetTable.withinRow(row);
    if (expected.rank !== undefined) {
      fleetTable.expectCellText(row, 'Rank', String(expected.rank));
    }
    if (expected.taskLink !== undefined) {
      expect(rowScope.getByRole('link', { name: dutId })).toHaveAttribute(
        'href',
        expected.taskLink,
      );
    }
    if (expected.pool !== undefined) {
      fleetTable.expectCellText(row, 'Pool', expected.pool);
    }
    if (expected.model !== undefined) {
      fleetTable.expectCellText(row, 'Model', expected.model);
    }
    if (expected.health !== undefined) {
      fleetTable.expectCellText(row, 'Pool / Model Health', expected.health);
    }
    if (expected.activeIrmBugId !== undefined) {
      fleetTable.expectCellText(
        row,
        'Active IRM',
        `b/${expected.activeIrmBugId}`,
      );
    }
    if (expected.score !== undefined) {
      fleetTable.expectCellText(row, 'Priority Score', expected.score);
    }
    if (expected.claimable) {
      expect(rowScope.getByRole('button', { name: 'Claim' })).toBeEnabled();
    }
    if (expected.claimed === true) {
      expect(
        await rowScope.findByLabelText('Assigned to you (click to unclaim)'),
      ).toBeInTheDocument();
    }
    if (expected.claimed === false) {
      expect(
        await rowScope.findByRole('button', { name: 'Claim' }),
      ).toBeInTheDocument();
      expect(
        rowScope.queryByLabelText('Assigned to you (click to unclaim)'),
      ).not.toBeInTheDocument();
    }
  },

  async repairTaskIsClaimed(dutId: string) {
    const row = await fleetTable.findRowByText(dutId);
    const rowScope = fleetTable.withinRow(row);
    expect(
      await rowScope.findByLabelText('Assigned to you (click to unclaim)'),
    ).toBeInTheDocument();
    expect(
      rowScope.queryByRole('button', { name: 'Claim' }),
    ).not.toBeInTheDocument();
  },

  async repairTaskIsUnclaimed(dutId: string) {
    const row = await fleetTable.findRowByText(dutId);
    const rowScope = fleetTable.withinRow(row);
    expect(
      await rowScope.findByRole('button', { name: 'Claim' }),
    ).toBeInTheDocument();
    expect(
      rowScope.queryByLabelText('Assigned to you (click to unclaim)'),
    ).not.toBeInTheDocument();
  },

  async repairTaskIsClaimedByOther(dutId: string, email: string) {
    const row = await fleetTable.findRowByText(dutId);
    const rowScope = fleetTable.withinRow(row);
    expect(
      await rowScope.findByLabelText(
        `Assigned to ${email} (click to assign to yourself)`,
      ),
    ).toBeInTheDocument();
  },

  async scoreBreakdownShowsRule(
    ruleId: string,
    expectedSummaryText: string | RegExp,
    expectedRuleText?: string | RegExp,
  ) {
    const matchedRule = await screen.findByTestId(`matched-rule-${ruleId}`);
    expect(matchedRule).toBeInTheDocument();
    expect(
      within(matchedRule).queryByText(`Rule #${ruleId}`),
    ).not.toBeInTheDocument();
    if (expectedRuleText !== undefined) {
      expect(
        within(matchedRule).getByText(expectedRuleText),
      ).toBeInTheDocument();
    }
    expect(await screen.findByText(expectedSummaryText)).toBeInTheDocument();
  },

  async scoreBreakdownShowsTotal(expectedTotalText: string) {
    expect(await screen.findByText('Total score')).toBeInTheDocument();
    expect(await screen.findByText(expectedTotalText)).toBeInTheDocument();
  },

  async scoreBreakdownShowsEmpty() {
    expect(
      await screen.findByText('No matched priority rules (0 pts)'),
    ).toBeInTheDocument();
  },

  async scoreBreakdownShowsUnknownRule(ruleId: string) {
    expect(await screen.findByText(`Rule #${ruleId}`)).toBeInTheDocument();
  },

  async repairTaskHasRank(dutId: string, rank: string | number) {
    const row = await fleetTable.findRowByText(dutId);
    fleetTable.expectCellText(row, 'Rank', String(rank));
  },

  async repairTaskIsPinnedWithRank(dutId: string, rank: number) {
    const row = await fleetTable.findRowByText(dutId);
    expect(row).toHaveAttribute('data-pinned', 'true');
    expect(
      within(row).getByLabelText(`Rank ${rank}, pinned to top`),
    ).toBeInTheDocument();
  },

  async repairTaskIsNotPinned(dutId: string, rank: number) {
    const row = await fleetTable.findRowByText(dutId);
    expect(row).not.toHaveAttribute('data-pinned', 'true');
    expect(
      within(row).queryByLabelText(`Rank ${rank}, pinned to top`),
    ).not.toBeInTheDocument();
    fleetTable.expectCellText(row, 'Rank', String(rank));
  },

  async rowOrderIs(expectedDutIds: readonly string[]) {
    for (const dutId of expectedDutIds) {
      await fleetTable.findRowByText(dutId);
    }
    const rows = expectedDutIds.map((dutId) =>
      screen.getByText(dutId).closest('tr'),
    );
    for (let i = 0; i < rows.length - 1; i++) {
      const current = rows[i];
      const next = rows[i + 1];
      expect(current).not.toBeNull();
      expect(next).not.toBeNull();
      expect(
        Boolean(
          current &&
            next &&
            current.compareDocumentPosition(next) &
              Node.DOCUMENT_POSITION_FOLLOWING,
        ),
      ).toBe(true);
    }
  },

  myTasksActionIsHidden() {
    expect(screen.queryByText(/^My tasks \(/)).not.toBeInTheDocument();
    expect(
      screen.queryByRole('link', { name: /Show devices/i }),
    ).not.toBeInTheDocument();
  },

  async myTasksActionLinksToDevices(
    expectedCount: number,
    includedIds: readonly string[],
    excludedIds: readonly string[] = [],
  ) {
    expect(
      await screen.findByText(`My tasks (${expectedCount}):`),
    ).toBeInTheDocument();
    const button = screen.getByRole('link', { name: /Show devices/i });
    expect(button).toHaveAttribute('target', '_blank');
    const href = button.getAttribute('href') ?? '';
    expect(href.startsWith('/ui/fleet/p/chromeos/devices?')).toBe(true);
    const filter =
      new URL(href, 'https://example.com').searchParams.get(
        FILTERS_PARAM_KEY,
      ) ?? '';
    for (const id of includedIds) {
      expect(filter).toContain(`"${id}"`);
    }
    for (const id of excludedIds) {
      expect(filter).not.toContain(id);
    }
  },

  async repairTaskHasPeripherals(
    dutId: string,
    expectedLabels: readonly string[],
  ) {
    const row = await fleetTable.findRowByText(dutId);
    const cell = fleetTable.getCell(row, 'Peripherals');
    for (const label of expectedLabels) {
      expect(within(cell).getByLabelText(label)).toBeInTheDocument();
    }
  },

  async repairTaskHasMissingIdFallback(rowText: string) {
    const row = await fleetTable.findRowByText(rowText);
    fleetTable.expectCellText(row, 'ID', '-');
    const idCell = fleetTable.getCell(row, 'ID');
    expect(within(idCell).queryByRole('link')).not.toBeInTheDocument();
  },

  async repairTaskHasSingleIrmBadge(dutId: string, bugId: string) {
    const row = await fleetTable.findRowByText(dutId);
    const cell = fleetTable.getCell(row, 'Active IRM');
    expect(within(cell).getAllByText(`b/${bugId}`)).toHaveLength(1);
  },

  async ruleExists(ruleId: string) {
    expect(
      await screen.findByTestId(`priority-rule-row-${ruleId}`),
    ).toBeInTheDocument();
  },

  async ruleDoesNotExist(ruleId: string) {
    await waitFor(() => {
      expect(
        screen.queryByTestId(`priority-rule-row-${ruleId}`),
      ).not.toBeInTheDocument();
    });
  },

  async ruleHasWeight(ruleId: string, weight: number) {
    await waitFor(() => {
      expect(
        screen.queryByTestId(`rule-apply-button-${ruleId}`),
      ).not.toBeInTheDocument();
    });
    expect(screen.getByTestId(`rule-weight-input-${ruleId}`)).toHaveValue(
      weight,
    );
  },

  async ruleHasWeightInputValue(ruleId: string, weight: number) {
    await waitFor(() => {
      expect(screen.getByTestId(`rule-weight-input-${ruleId}`)).toHaveValue(
        weight,
      );
    });
  },

  async ruleHasFilterText(ruleId: string, expectedText: string | RegExp) {
    await waitFor(() => {
      expect(
        screen.queryByTestId(`rule-apply-button-${ruleId}`),
      ).not.toBeInTheDocument();
    });
    const ruleRow = await screen.findByTestId(`priority-rule-row-${ruleId}`);
    expect(within(ruleRow).getByText(expectedText)).toBeInTheDocument();
  },

  async addRuleButtonIsDisabledWithLimit(maxRules = 15) {
    const addButton = await screen.findByTestId('add-priority-rule-button');
    expect(addButton).toBeDisabled();
    expect(addButton).toHaveTextContent(`Limit of ${maxRules} rules reached`);
  },

  async ruleEditingIsDisabled(ruleId: string) {
    expect(
      await screen.findByTestId(`priority-rule-row-${ruleId}`),
    ).toBeInTheDocument();
    expect(
      screen.queryByTestId('add-priority-rule-button'),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByTestId(`rule-delete-button-${ruleId}`),
    ).not.toBeInTheDocument();
    expect(screen.getByTestId(`rule-weight-input-${ruleId}`)).toBeDisabled();
  },

  async irmIncidentIsVisible(
    bugId: string,
    title: string,
    options?: {
      filterLabel?: string | RegExp;
      affectedCount?: number;
      isHeuristicPlatform?: boolean;
    },
  ) {
    const table = await screen.findByTestId('active-irm-table-container');
    const chip = await within(table).findByRole('link', {
      name: `b/${bugId}`,
    });
    expect(chip).toHaveAttribute(
      'href',
      `https://b.corp.google.com/issues/${bugId}`,
    );
    expect(await within(table).findByText(title)).toBeInTheDocument();
    const row = chip.closest('tr');
    if (row && options?.filterLabel !== undefined) {
      expect(within(row).getByTestId('irm-filters-btn')).toHaveTextContent(
        options.filterLabel,
      );
    }
    if (row && options?.affectedCount !== undefined) {
      expect(within(row).getByTestId('irm-affected-count')).toHaveTextContent(
        String(options.affectedCount),
      );
    }
    if (row && options?.isHeuristicPlatform !== undefined) {
      const badge = within(row).queryByTestId('irm-heuristic-platform-badge');
      if (options.isHeuristicPlatform) {
        expect(badge).toBeInTheDocument();
        expect(badge).toHaveTextContent('Auto-matched');
      } else {
        expect(badge).not.toBeInTheDocument();
      }
    }
  },

  async irmIncidentIsNotVisible(bugId: string) {
    const table = await screen.findByTestId('active-irm-table-container');
    await waitFor(() => {
      expect(
        within(table).queryByRole('link', { name: `b/${bugId}` }),
      ).not.toBeInTheDocument();
    });
  },

  async irmHeuristicPlatformTooltipIsVisible(bugId: string) {
    await waitFor(() => {
      const tooltips = screen.getAllByRole('tooltip');
      const matching = tooltips.find((t) =>
        t.textContent?.includes('Auto-matched platform'),
      );
      expect(matching).toBeDefined();
      expect(matching).toHaveTextContent(/Inferred from the bug title/i);
      expect(matching).toHaveTextContent(/Platform/i);
      const bugLink = within(matching!).getByRole('link', {
        name: `b/${bugId}`,
      });
      expect(bugLink).toHaveAttribute(
        'href',
        `https://b.corp.google.com/issues/${bugId}`,
      );
    });
  },

  async selectedLabIs(lab: RepairLab) {
    await waitFor(() => {
      expect(screen.getByTestId('repair-lab-select')).toHaveTextContent(
        lab ? `Lab: ${lab}` : 'All sites',
      );
    });
  },

  async labOptionsAre(
    expected: readonly { id: string; label: string | RegExp }[],
  ) {
    await waitFor(() => {
      const items = screen
        .getAllByRole('menuitem')
        .filter((el) =>
          el.getAttribute('data-testid')?.startsWith('repair-lab-option-'),
        );
      expect(items.map((el) => el.getAttribute('data-testid'))).toEqual(
        expected.map((e) => `repair-lab-option-${e.id || 'all'}`),
      );
      expected.forEach((e, i) => {
        expect(items[i]).toHaveTextContent(e.label);
      });
    });
  },

  async manageSitesLinkPointsTo(expectedHref: string) {
    const link = await screen.findByTestId('repair-manage-sites-link');
    expect(link).toHaveAttribute('href', expectedHref);
  },

  storedRepairLabIs(lab: RepairLab) {
    expect(window.localStorage.getItem(REPAIR_LAB_LOCAL_STORAGE_KEY)).toBe(
      lab || null,
    );
  },

  everyRpcCallPayloadIs(
    method: string,
    expectedPayload: Record<string, unknown>,
  ) {
    const payloads = fakeFleetConsoleBackend
      .getCalls(method)
      .map((c) => c.payload);
    expect(payloads.length).toBeGreaterThan(0);
    for (const payload of payloads) {
      expect(payload).toEqual(expectedPayload);
    }
  },

  async irmIncidentWithoutBugFallbackIsVisible() {
    expect(await screen.findByText('N/A')).toBeInTheDocument();
    expect(await screen.findByText('—')).toBeInTheDocument();
  },

  async priorityRulesShowsError(
    expectedText: string | RegExp = /Priority rules service unavailable/i,
  ) {
    const alert = await screen.findByText(expectedText);
    expect(alert.closest('[role="alert"]')).toBeInTheDocument();
  },

  async irmTableIsEmpty() {
    expect(await screen.findByTestId('active-irm-empty')).toHaveTextContent(
      'No active IRM incidents',
    );
  },

  async irmTableShowsError() {
    const alert = await screen.findByTestId('active-irm-error');
    expect(
      within(alert).getByText(
        /The service for loading active IRM incidents is currently unavailable/i,
      ),
    ).toBeInTheDocument();
  },

  async repairQueueShowsError() {
    await fleetFeedback.expectErrorAlert(
      'Error Loading Repair Queue',
      /The service for fetch repair queue is currently unavailable/i,
    );
  },

  async workforceActivityShowsInProgress(count: number) {
    const activityBtn = await screen.findByRole('button', {
      name: /Workforce Activity/i,
    });
    expect(
      await within(activityBtn).findByText(`${count} In-Progress`),
    ).toBeInTheDocument();
  },

  workforceActivityHasNoInProgressPill() {
    const activityBtn = screen.getByRole('button', {
      name: /Workforce Activity/i,
    });
    expect(
      within(activityBtn).queryByText(/In-Progress/i),
    ).not.toBeInTheDocument();
  },

  async irmIncidentIsSyncing(bugId: string) {
    const table = await screen.findByTestId('active-irm-table-container');
    const link = await within(table).findByRole('link', {
      name: `b/${bugId}`,
    });
    const row = link.closest('tr');
    if (!row) {
      throw new Error(`Could not locate table row for IRM bug b/${bugId}`);
    }
    expect(
      await within(row).findByTestId('irm-sync-spinner'),
    ).toBeInTheDocument();
    expect(within(row).getByTestId('irm-filters-btn')).toBeDisabled();
  },

  async irmMutationErrorIsVisible(expectedText?: string | RegExp) {
    const alert = await screen.findByTestId('active-irm-mutation-error');
    expect(alert).toBeInTheDocument();
    if (expectedText !== undefined) {
      expect(alert).toHaveTextContent(expectedText);
    }
  },

  async irmFilterTooltipContains(expectedExpressions: readonly string[]) {
    for (const expr of expectedExpressions) {
      expect(await screen.findByText(expr)).toBeInTheDocument();
    }
  },

  async validationErrorIsVisible(expectedMessage: string | RegExp) {
    const errorEl = await screen.findByText(expectedMessage);
    expect(errorEl.closest('[role="alert"]')).toBeInTheDocument();
  },

  async irmFilterValidationErrorIsVisible(expectedMessage: string | RegExp) {
    const alert = await screen.findByTestId('irm-filter-error');
    expect(alert).toHaveTextContent(expectedMessage);
  },

  async irmIncidentHasNoFiltersReadOnly(bugId: string) {
    const table = await screen.findByTestId('active-irm-table-container');
    const link = await within(table).findByRole('link', {
      name: `b/${bugId}`,
    });
    const row = link.closest('tr');
    if (!row) {
      throw new Error(`Could not locate table row for IRM bug b/${bugId}`);
    }
    expect(await within(row).findByTestId('irm-no-filters')).toHaveTextContent(
      'None',
    );
    expect(
      within(row).queryByTestId('irm-filters-btn'),
    ).not.toBeInTheDocument();
  },

  async irmFilterDialogIsReadOnly() {
    const dialog = await screen.findByTestId('irm-filter-dialog');
    expect(
      within(dialog).getByText('View Incident Filters'),
    ).toBeInTheDocument();
    expect(within(dialog).getByTestId('irm-filter-close')).toBeInTheDocument();
    expect(
      within(dialog).queryByTestId('irm-filter-save'),
    ).not.toBeInTheDocument();
    expect(
      within(dialog).queryByTestId('irm-filter-add-row'),
    ).not.toBeInTheDocument();
    expect(
      within(dialog).queryByTestId('irm-filter-all-btn'),
    ).not.toBeInTheDocument();
  },

  async draftRuleRowIsVisible() {
    expect(
      await screen.findByTestId(/^priority-rule-row-draft-/),
    ).toBeInTheDocument();
  },

  draftRuleRowIsNotVisible() {
    expect(
      screen.queryByTestId(/^priority-rule-row-draft-/),
    ).not.toBeInTheDocument();
  },

  async ruleRowShowsApplyCancel(ruleId: string) {
    expect(
      await screen.findByTestId(`rule-apply-button-${ruleId}`),
    ).toBeInTheDocument();
    expect(
      await screen.findByTestId(`rule-cancel-button-${ruleId}`),
    ).toBeInTheDocument();
    expect(
      screen.queryByTestId(`rule-delete-button-${ruleId}`),
    ).not.toBeInTheDocument();
  },

  async ruleRowShowsDeleteIcon(ruleId: string) {
    expect(
      await screen.findByTestId(`rule-delete-button-${ruleId}`),
    ).toBeInTheDocument();
    expect(
      screen.queryByTestId(`rule-apply-button-${ruleId}`),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByTestId(`rule-cancel-button-${ruleId}`),
    ).not.toBeInTheDocument();
  },

  async ruleRowShowsConfirmDelete(ruleId: string) {
    expect(
      await screen.findByTestId(`rule-confirm-delete-button-${ruleId}`),
    ).toBeInTheDocument();
    expect(
      await screen.findByTestId(`rule-cancel-button-${ruleId}`),
    ).toBeInTheDocument();
  },

  async irmDialogShowsMatchAllRow() {
    const dialog = await screen.findByTestId('irm-filter-dialog');
    expect(
      within(dialog).getByText('Matches all devices across the fleet'),
    ).toBeInTheDocument();
    expect(within(dialog).getByTestId('irm-filter-add-row')).toBeDisabled();
    expect(within(dialog).getByTestId('irm-filter-all-btn')).toBeDisabled();
  },

  async irmDialogAddButtonsAreEnabled() {
    const dialog = await screen.findByTestId('irm-filter-dialog');
    expect(within(dialog).getByTestId('irm-filter-add-row')).toBeEnabled();
    expect(within(dialog).getByTestId('irm-filter-all-btn')).toBeEnabled();
  },

  irmDialogIsClosed() {
    expect(screen.queryByTestId('irm-filter-dialog')).not.toBeInTheDocument();
  },

  async repairActionsButtonIsVisible(dutId: string) {
    const row = await fleetTable.findRowByText(dutId);
    expect(
      fleetTable
        .withinRow(row)
        .getByRole('button', { name: `Repair actions for ${dutId}` }),
    ).toBeInTheDocument();
  },

  async repairActionsButtonIsNotVisible(dutId: string) {
    const row = await fleetTable.findRowByText(dutId);
    expect(
      fleetTable
        .withinRow(row)
        .queryByRole('button', { name: `Repair actions for ${dutId}` }),
    ).not.toBeInTheDocument();
  },

  async repairActionsModalIsOpen(dutId: string) {
    const dialog = await screen.findByTestId('repair-actions-modal');
    expect(dialog).toBeInTheDocument();
    const dutLink = within(dialog).getByTestId('repair-actions-dut-link');
    expect(dutLink).toHaveTextContent(dutId);
    expect(dutLink).toHaveAttribute(
      'href',
      `/ui/fleet/p/chromeos/devices/${dutId}`,
    );
  },

  async repairActionsModalIsClosed() {
    await waitFor(
      () => {
        expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
      },
      { timeout: 5000 },
    );
  },

  async modalDoneStepsAre(expectedShortTitles: readonly string[]) {
    const dialog = await screen.findByTestId('repair-actions-modal');
    await waitFor(() => {
      const chips = within(dialog).getAllByTestId(/^repair-action-done-step-/);
      expect(chips).toHaveLength(expectedShortTitles.length);
      expectedShortTitles.forEach((title, idx) => {
        expect(chips[idx]).toHaveTextContent(`#${idx + 1}`);
        expect(chips[idx]).toHaveTextContent(title);
      });
    });
  },

  async modalHasNoDoneSteps() {
    const dialog = await screen.findByTestId('repair-actions-modal');
    await waitFor(() => {
      expect(
        within(dialog).getByTestId('repair-actions-done-empty'),
      ).toBeInTheDocument();
      expect(
        within(dialog).queryByTestId(/^repair-action-done-step-/),
      ).not.toBeInTheDocument();
    });
  },

  async repairActionTileShowsRepeatCount(
    actionType: RepairActionType,
    count: number,
  ) {
    const dialog = await screen.findByTestId('repair-actions-modal');
    expect(
      await within(dialog).findByTestId(
        `repair-action-tile-count-${actionType}`,
      ),
    ).toHaveTextContent(`×${count}`);
  },

  async repairActionTileHasNoRepeatCount(actionType: RepairActionType) {
    const dialog = await screen.findByTestId('repair-actions-modal');
    await waitFor(() => {
      expect(
        within(dialog).queryByTestId(`repair-action-tile-count-${actionType}`),
      ).not.toBeInTheDocument();
    });
  },

  async rowHasEditableRepairActions(
    dutId: string,
    expectedShortTitles: readonly string[],
  ) {
    const row = await fleetTable.findRowByText(dutId);
    const cell = fleetTable.getCell(row, 'Repair Actions');
    await waitFor(() => {
      const items = within(cell).queryAllByTestId(
        /^row-repair-action-(?!readonly)/,
      );
      expect(items).toHaveLength(expectedShortTitles.length);
      expectedShortTitles.forEach((title, idx) => {
        expect(items[idx]).toHaveAttribute(
          'aria-label',
          `Undo step ${idx + 1}: ${title}`,
        );
      });
    });
  },

  async rowHasReadOnlyRepairActions(
    dutId: string,
    expectedShortTitles: readonly string[],
  ) {
    const row = await fleetTable.findRowByText(dutId);
    const cell = fleetTable.getCell(row, 'Repair Actions');
    await waitFor(() => {
      const items = within(cell).queryAllByTestId(
        /^row-repair-action-readonly-/,
      );
      expect(items).toHaveLength(expectedShortTitles.length);
      expectedShortTitles.forEach((title, idx) => {
        expect(items[idx]).toHaveAttribute(
          'aria-label',
          `Logged step ${idx + 1}: ${title}`,
        );
      });
      expect(
        within(cell).queryByTestId(/^row-repair-action-(?!readonly)/),
      ).not.toBeInTheDocument();
    });
  },

  async rowShowsRepairDuration(dutId: string, expectedLabel: string) {
    const row = await fleetTable.findRowByText(dutId);
    const cell = fleetTable.getCell(row, 'Repair Actions');
    expect(
      await within(cell).findByTestId(/^row-repair-duration-/),
    ).toHaveTextContent(expectedLabel);
  },

  async rowShowsRepairNote(dutId: string, expectedNote: string) {
    const row = await fleetTable.findRowByText(dutId);
    const cell = fleetTable.getCell(row, 'Repair Actions');
    const noteBadge = await within(cell).findByTestId(/^row-repair-notes-/);
    expect(noteBadge).toHaveAttribute('role', 'img');
    expect(noteBadge).toHaveAttribute('tabindex', '0');
    expect(noteBadge).toHaveAttribute(
      'aria-label',
      `Repair note: ${expectedNote}`,
    );
  },

  async rowShowsAutorepairPill(
    dutId: string,
    expectedStatus: 'running' | 'failed',
    expectedUrl?: string,
  ) {
    const row = await fleetTable.findRowByText(dutId);
    const cell = fleetTable.getCell(row, 'Repair Actions');
    const pill = await within(cell).findByTestId(
      new RegExp(`^autorepair-status-pill-${expectedStatus}-`),
    );
    expect(pill).toHaveTextContent(
      expectedStatus === 'running' ? 'Autorepair running' : 'Autorepair failed',
    );
    if (expectedUrl !== undefined) {
      expect(pill).toHaveAttribute('href', expectedUrl);
    }
  },

  async rowHasNoAutorepairPill(dutId: string) {
    const row = await fleetTable.findRowByText(dutId);
    const cell = fleetTable.getCell(row, 'Repair Actions');
    await waitFor(() => {
      expect(
        within(cell).queryByTestId(/^autorepair-status-pill-/),
      ).not.toBeInTheDocument();
    });
  },

  async modalShowsAutorepairPill(
    expectedStatus: 'running' | 'failed',
    expectedUrl?: string,
  ) {
    const dialog = await screen.findByTestId('repair-actions-modal');
    const pill = await within(dialog).findByTestId(
      `modal-autorepair-status-pill-${expectedStatus}`,
    );
    expect(pill).toHaveTextContent(
      expectedStatus === 'running' ? 'Autorepair running' : 'Autorepair failed',
    );
    if (expectedUrl !== undefined) {
      expect(pill).toHaveAttribute('href', expectedUrl);
    }
  },

  async modalHasNoAutorepairPill() {
    const dialog = await screen.findByTestId('repair-actions-modal');
    await waitFor(() => {
      expect(
        within(dialog).queryByTestId(/^modal-autorepair-status-pill-/),
      ).not.toBeInTheDocument();
    });
  },

  async modalShowsScheduleError(expectedMessage: string) {
    const dialog = await screen.findByTestId('repair-actions-modal');
    expect(
      await within(dialog).findByTestId('repair-actions-schedule-error'),
    ).toHaveTextContent(expectedMessage);
  },

  async modalRunAutorepairIsDisabled() {
    const dialog = await screen.findByTestId('repair-actions-modal');
    await waitFor(() => {
      const autorepairBtn = within(dialog).getByTestId(
        'modal-run-autorepair-btn',
      );
      expect(autorepairBtn).toHaveTextContent('Run autorepair');
      expect(autorepairBtn).toBeDisabled();
    });
  },

  async modalRunAutorepairIsRunning() {
    const dialog = await screen.findByTestId('repair-actions-modal');
    await waitFor(() => {
      const autorepairBtn = within(dialog).getByTestId(
        'modal-run-autorepair-btn',
      );
      expect(autorepairBtn).toHaveTextContent('Autorepair running');
      expect(autorepairBtn).toBeDisabled();
    });
  },

  async adminAccessRequiredDialogIsShown() {
    expect(
      await screen.findByText('Admin access required'),
    ).toBeInTheDocument();
  },

  scheduleAutorepairCalledWith(
    expectedUnitName: string,
    expectedFlags: readonly (string | number)[] = [],
  ) {
    const calls = fakeFleetConsoleBackend.getCalls('ScheduleAutorepair');
    expect(calls.length).toBeGreaterThan(0);
    const last = calls[calls.length - 1].payload as {
      unitNames?: string[];
      flags?: (string | number)[];
    };
    expect(last.unitNames).toEqual([expectedUnitName]);
    expect(last.flags ?? []).toEqual(expectedFlags);
  },

  scheduleAutorepairNotCalled() {
    expect(fakeFleetConsoleBackend.getCalls('ScheduleAutorepair')).toHaveLength(
      0,
    );
  },
};
