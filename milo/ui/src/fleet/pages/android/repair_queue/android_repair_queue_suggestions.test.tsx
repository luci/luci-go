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

import { given } from './android_repair_dashboard_given';
import { when } from './android_repair_dashboard_when';

const aPendingAndroidSuggestion = (overrides?: Partial<QueueSuggestion>) =>
  QueueSuggestion.create({
    id: '20',
    platform: Platform.ANDROID,
    siteId: '',
    title: 'pixel8 devices skipped in top-10',
    message: '12 pixel8 devices skipped over 2 days.',
    status: QueueSuggestionStatus.QUEUE_SUGGESTION_STATUS_PENDING,
    actions: [
      {
        label: 'File IRM in Buganizer',
        openLink: {
          url: 'https://b.corp.google.com/issues/new?title=pixel8',
        },
      },
    ],
    ...overrides,
  });

describe('<AndroidRepairDashboard /> (Queue Suggestions)', () => {
  jest.setTimeout(25000);

  it('shows Android and site-wide suggestions while hiding ChromeOS-only suggestions', async () => {
    given.userCanEditPriorityRules(true);
    given.queueSuggestions([
      aPendingAndroidSuggestion(),
      aPendingAndroidSuggestion({
        id: '21',
        platform: Platform.UNSPECIFIED,
        title: 'Building power maintenance',
      }),
      aPendingAndroidSuggestion({
        id: '22',
        platform: Platform.CHROMEOS,
        title: 'ChromeOS drallion360 only',
      }),
    ]);

    when.dashboardIsRendered();

    expect(
      await screen.findByText('pixel8 devices skipped in top-10'),
    ).toBeInTheDocument();
    expect(screen.getByText('Building power maintenance')).toBeInTheDocument();
    expect(
      screen.queryByText('ChromeOS drallion360 only'),
    ).not.toBeInTheDocument();
  });

  it('dismisses an Android suggestion when Dismiss is clicked', async () => {
    given.userCanEditPriorityRules(true);
    given.queueSuggestions([aPendingAndroidSuggestion()]);

    when.dashboardIsRendered();
    await screen.findByText('pixel8 devices skipped in top-10');

    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Dismiss' }));

    await waitFor(() => {
      expect(
        screen.queryByText('pixel8 devices skipped in top-10'),
      ).not.toBeInTheDocument();
    });
  });
});
