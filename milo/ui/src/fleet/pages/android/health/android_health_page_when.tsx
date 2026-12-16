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

import { screen, within } from '@testing-library/react';
import { ReactElement } from 'react';

import {
  genericWhen,
  getUser,
} from '@/fleet/testing_tools/integration/fleet_integration_test';
import { AndroidPageWorkspace } from '@/fleet/workspaces';

import { Component as AndroidHealthRouteComponent } from './android_health_page';

export const when = {
  ...genericWhen,

  pageIsRendered(workspace: AndroidPageWorkspace = 'Android') {
    return genericWhen.renderPage(
      <AndroidHealthRouteComponent workspace={workspace} />,
    );
  },

  elementIsRendered(element: ReactElement) {
    return genericWhen.renderPage(element);
  },

  async userSwitchesWorkspaceToPixel() {
    const btn = await screen.findByTestId('switch-workspace-to-pixel');
    await getUser().click(btn);
  },

  async userClicksSliceCard(sliceId: string) {
    const card = await screen.findByTestId(
      `android-health-slice-card-${sliceId}`,
    );
    const btn = within(card).getByRole('button', { name: /^Health slice /i });
    await getUser().click(btn);
  },

  async userOpensSliceMenu(sliceName: string) {
    const btn = await screen.findByRole('button', {
      name: `Slice actions for ${sliceName}`,
    });
    await getUser().click(btn);
  },

  async userClicksMenuItem(label: string | RegExp) {
    const item = await screen.findByRole('menuitem', { name: label });
    await getUser().click(item);
  },

  async userCreatesSlice(title: string) {
    const addBtn = await screen.findByTestId('add-slice-card');
    await getUser().click(addBtn);
    const titleInput = await screen.findByRole('textbox', {
      name: /slice title/i,
    });
    await getUser().type(titleInput, title);
    const saveBtn = screen.getByRole('button', { name: /save slice/i });
    await getUser().click(saveBtn);
  },

  async userSelectsTrendsTab(label: string) {
    const card = await screen.findByTestId('fleet-utilization-trends-card');
    const toggle = within(card).getByRole('button', { name: label });
    await getUser().click(toggle);
  },

  async userChangesRankingSort(label: string) {
    const card = await screen.findByTestId('utilization-ranking-card');
    const combobox = within(card).getByRole('combobox');
    await getUser().click(combobox);
    const option = await screen.findByRole('option', { name: label });
    await getUser().click(option);
  },

  async userClicksElement(el: HTMLElement) {
    await getUser().click(el);
  },

  async userClicksRankingBar(cohortName: string) {
    const bar = await screen.findByTestId(`ranking-bar-${cohortName}`);
    await getUser().click(bar);
  },

  async userClicksRankingCohortName(cohortName: string) {
    const row = await screen.findByTestId(`ranking-row-${cohortName}`);
    const btn = within(row).getByRole('button', { name: cohortName });
    await getUser().click(btn);
  },

  async userSelectsRankingTab(label: string) {
    const card = await screen.findByTestId('utilization-ranking-card');
    const tab = within(card).getByRole('tab', { name: label });
    await getUser().click(tab);
  },
};
