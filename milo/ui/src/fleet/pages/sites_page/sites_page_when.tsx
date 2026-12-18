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

import { fireEvent, screen, within } from '@testing-library/react';

import {
  fleetFilterBar,
  genericWhen,
  getUser,
} from '@/fleet/testing_tools/integration/fleet_integration_test';

import { Component as SitesRouteComponent, SitesPage } from './sites_page';

export const when = {
  ...genericWhen,

  pageIsRendered() {
    return genericWhen.renderPage(<SitesPage />);
  },

  routeComponentIsRendered() {
    return genericWhen.renderPage(<SitesRouteComponent />);
  },

  async userSearchesSites(query: string) {
    const input = await screen.findByRole('textbox', {
      name: 'Filter physical sites',
    });
    const user = getUser();
    await user.clear(input);
    if (query) {
      await user.type(input, query);
    }
  },

  async userSelectsPlatformFilter(label: string) {
    const group = await screen.findByRole('group', {
      name: 'Filter sites by platform',
    });
    const chip = within(group).getByRole('button', { name: label });
    await getUser().click(chip);
  },

  async userSelectsPlatformPreset(
    presetLabel: 'PDEIO' | 'PTE' | 'All platforms',
  ) {
    const group = await screen.findByRole('group', {
      name: 'Filter sites by platform',
    });
    const trigger = within(group).getByRole('button', { name: /^Platform:/ });
    const user = getUser();
    await user.click(trigger);
    const item = await screen.findByRole('menuitem', {
      name: new RegExp(`^${presetLabel}\\b`),
    });
    await user.click(item);
  },

  async userSelectsHostingFilter(optionLabel: string) {
    const combo = await screen.findByRole('combobox', {
      name: 'Filter sites by hosting type',
    });
    const user = getUser();
    await user.click(combo);
    const option = await screen.findByRole('option', { name: optionLabel });
    await user.click(option);
  },

  async userTogglesPlatformSlaas(
    platformSlug: 'chromeos' | 'android' | 'chromium',
  ) {
    const dialog = await screen.findByRole('dialog');
    const row = within(dialog).getByTestId(`site-filter-bar-${platformSlug}`);
    const checkbox = within(row).getByRole('checkbox', { name: /SLaaS/i });
    await getUser().click(checkbox);
  },

  async userRemovesPlatformFilterChip(
    platformSlug: 'chromeos' | 'android' | 'chromium',
  ) {
    const dialog = await screen.findByRole('dialog');
    const row = within(dialog).getByTestId(`site-filter-bar-${platformSlug}`);
    const removeIcon = within(row).getByTestId('CancelIcon');
    await getUser().click(removeIcon);
  },

  async userOpensAddSiteDialog() {
    await genericWhen.userClicksButton('Add site');
  },

  async userFillsSiteForm(fields: {
    id?: string;
    name?: string;
    chromeosFilter?: string;
    androidFilter?: string;
    browserFilter?: string;
    pixelFilter?: string;
  }) {
    const dialog = await screen.findByRole('dialog');
    const user = getUser();
    if (fields.id !== undefined) {
      const idInput = within(dialog).getByLabelText(/Site code \(ID\)/i);
      await user.clear(idInput);
      if (fields.id) await user.type(idInput, fields.id);
    }
    if (fields.name !== undefined) {
      const nameInput = within(dialog).getByLabelText(/Display name/i);
      await user.clear(nameInput);
      if (fields.name) await user.type(nameInput, fields.name);
    }
    if (fields.chromeosFilter) {
      const bar = within(dialog).getByTestId('site-filter-bar-chromeos');
      await fleetFilterBar.applyFilter(user, fields.chromeosFilter, {
        container: bar,
      });
    }
    if (fields.androidFilter) {
      const bar = within(dialog).getByTestId('site-filter-bar-android');
      await fleetFilterBar.applyFilter(user, fields.androidFilter, {
        container: bar,
      });
    }
    if (fields.browserFilter) {
      const bar = within(dialog).getByTestId('site-filter-bar-chromium');
      await fleetFilterBar.applyFilter(user, fields.browserFilter, {
        container: bar,
      });
    }
    if (fields.pixelFilter) {
      const bar = within(dialog).getByTestId('site-filter-bar-pixel');
      await fleetFilterBar.applyFilter(user, fields.pixelFilter, {
        container: bar,
      });
    }
  },

  async userSubmitsSiteForm() {
    const dialog = await screen.findByRole('dialog');
    const submitBtn = within(dialog).getByRole('button', {
      name: /Add site|Save changes|Save photos/i,
    });
    await getUser().click(submitBtn);
  },

  async userOpensEditSiteDialog(siteName: string) {
    await genericWhen.userClicksButton(`Edit ${siteName}`);
  },

  async userOpensManagePhotosDialog(siteName: string) {
    await genericWhen.userClicksButton(`Manage photos for ${siteName}`);
  },

  async userClicksAddFiltersOnCard(siteId: string) {
    const card = await screen.findByTestId(`site-card-${siteId}`);
    const addBtn = within(card).getByRole('button', { name: 'Add filters' });
    await getUser().click(addBtn);
  },

  async userOpensDeleteSiteDialog(siteName: string) {
    await genericWhen.userClicksButton(`More actions for ${siteName}`);
    const menuItem = await screen.findByRole('menuitem', {
      name: `Delete ${siteName}`,
    });
    await getUser().click(menuItem);
  },

  async userConfirmsDeleteSite() {
    const dialog = await screen.findByRole('dialog');
    const deleteBtn = within(dialog).getByRole('button', {
      name: 'Delete site',
    });
    await getUser().click(deleteBtn);
  },

  async facilityPhotoFailsToLoad(siteId: string) {
    const carousel = await screen.findByTestId(`site-photo-carousel-${siteId}`);
    const img = within(carousel).getByRole('img');
    fireEvent.error(img);
  },

  async userTypesPhotoInput(value: string) {
    const dialog = await screen.findByRole('dialog');
    const photoInput = within(dialog).getByLabelText(
      /SnipIt screenshot link or URL/i,
    );
    const user = getUser();
    await user.clear(photoInput);
    if (value) {
      await user.type(photoInput, value);
    }
  },

  async userClicksAddPhotoInDialog() {
    const dialog = await screen.findByRole('dialog');
    await getUser().click(
      within(dialog).getByRole('button', { name: 'Add photo' }),
    );
  },

  async userRemovesPhotoInDialog(label: string) {
    const dialog = await screen.findByRole('dialog');
    await getUser().click(
      within(dialog).getByRole('button', { name: `Remove photo ${label}` }),
    );
  },

  async userClicksDialogPlatformPreviewLink(
    platformSlug: 'chromeos' | 'android' | 'chromium',
    linkName: string,
  ) {
    const dialog = await screen.findByRole('dialog');
    const row = within(dialog).getByTestId(`site-filter-bar-${platformSlug}`);
    const link = within(row).getByRole('link', { name: linkName });
    let wasDefaultPrevented = false;
    const guardJsdomNavigation = (e: MouseEvent) => {
      wasDefaultPrevented = e.defaultPrevented;
      e.preventDefault();
    };
    window.addEventListener('click', guardJsdomNavigation);
    try {
      await getUser().click(link);
    } finally {
      window.removeEventListener('click', guardJsdomNavigation);
    }
    return wasDefaultPrevented;
  },

  async userHoversDialogHealthIndicator(
    target: 'total' | 'chromeos' | 'android' | 'chromium',
    text: string,
  ) {
    const dialog = await screen.findByRole('dialog');
    const container =
      target === 'total'
        ? within(dialog).getByText(/^Total:/).parentElement!
        : within(dialog).getByTestId(`site-filter-bar-${target}`);
    const indicator = await within(container).findByText(text);
    await getUser().hover(indicator);
    return indicator;
  },

  async userUnhovers(el: HTMLElement) {
    await getUser().unhover(el);
  },
};
