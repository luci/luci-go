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

import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import {
  Platform,
  QueueSuggestion,
  QueueSuggestionStatus,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { given } from './chromeos_repair_dashboard_given';
import { then } from './chromeos_repair_dashboard_then';
import { when } from './chromeos_repair_dashboard_when';

const aPendingSuggestion = (overrides?: Partial<QueueSuggestion>) =>
  QueueSuggestion.create({
    id: '10',
    platform: Platform.CHROMEOS,
    siteId: 'MTV',
    title: 'drallion360 repeatedly skipped in top-10',
    message: '14 drallion360 devices skipped over 3 days.',
    status: QueueSuggestionStatus.QUEUE_SUGGESTION_STATUS_PENDING,
    actions: [
      {
        label: 'File IRM in Buganizer',
        openLink: {
          url: 'https://b.corp.google.com/issues/new?title=drallion360',
        },
      },
    ],
    ...overrides,
  });

describe('<ChromeOSRepairDashboard /> (Queue Suggestions)', () => {
  jest.setTimeout(25000);

  it('renders pending suggestion link actions opening in a new tab', async () => {
    given.userCanEditPriorityRules(true);
    given.queueSuggestions([aPendingSuggestion()]);

    when.dashboardIsRendered();

    expect(
      await screen.findByText('drallion360 repeatedly skipped in top-10'),
    ).toBeInTheDocument();
    expect(screen.getByText('Suggested action')).toBeInTheDocument();

    const irmLink = screen.getByRole('link', { name: 'File IRM in Buganizer' });
    expect(irmLink).toHaveAttribute(
      'href',
      'https://b.corp.google.com/issues/new?title=drallion360',
    );
    expect(irmLink).toHaveAttribute('target', '_blank');
  });

  it('dismisses a suggestion globally when Dismiss is clicked', async () => {
    given.userCanEditPriorityRules(true);
    given.queueSuggestions([aPendingSuggestion()]);

    when.dashboardIsRendered();
    await screen.findByText('drallion360 repeatedly skipped in top-10');

    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Dismiss' }));

    await waitFor(() => {
      expect(
        screen.queryByText('drallion360 repeatedly skipped in top-10'),
      ).not.toBeInTheDocument();
    });
  });

  it('shows suggestions with a disabled Dismiss button for users without edit permission', async () => {
    given.userCanEditPriorityRules(false);
    given.queueSuggestions([
      aPendingSuggestion({
        id: '12',
        title: 'drallion360 repeatedly skipped in top-10',
      }),
    ]);

    when.dashboardIsRendered();

    expect(
      await screen.findByText('drallion360 repeatedly skipped in top-10'),
    ).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'File IRM in Buganizer' }),
    ).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Dismiss' })).toBeDisabled();
    then.rpcWasNotCalled('DismissQueueSuggestion');
  });
});
