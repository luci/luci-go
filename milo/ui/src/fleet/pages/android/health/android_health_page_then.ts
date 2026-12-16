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

import { genericThen } from '@/fleet/testing_tools/integration/fleet_integration_test';

export const then = {
  ...genericThen,

  async rankingOrderIs(expectedNames: readonly string[]) {
    await waitFor(() => {
      const card = screen.getByTestId('utilization-ranking-card');
      const rows = within(card).getAllByTestId(/^ranking-row-/);
      const actual = rows.map((el) =>
        el.getAttribute('data-testid')!.replace('ranking-row-', ''),
      );
      expect(actual).toEqual(expectedNames);
    });
  },

  async sliceOrderIs(expectedIds: readonly string[]) {
    await waitFor(() => {
      const ribbon = screen.getByTestId('android-health-slices-ribbon');
      const cards = within(ribbon).getAllByTestId(
        /^android-health-slice-card-/,
      );
      const actual = cards.map((el) =>
        el
          .getAttribute('data-testid')!
          .replace('android-health-slice-card-', ''),
      );
      expect(actual).toEqual(expectedIds);
    });
  },

  tabIsNotVisibleInCard(cardTestId: string, label: string) {
    const card = screen.getByTestId(cardTestId);
    expect(
      within(card).queryByRole('tab', { name: label }),
    ).not.toBeInTheDocument();
  },

  buttonIsNotVisibleInCard(cardTestId: string, label: string) {
    const card = screen.getByTestId(cardTestId);
    expect(
      within(card).queryByRole('button', { name: label }),
    ).not.toBeInTheDocument();
  },
};
