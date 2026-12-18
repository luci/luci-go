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
  genericThen,
  getUser,
} from '@/fleet/testing_tools/integration/fleet_integration_test';

export const then = {
  ...genericThen,

  mainLandmarkIsVisible() {
    expect(screen.getByRole('main')).toBeInTheDocument();
  },

  async mainLandmarkIsRendered() {
    expect(await screen.findByRole('main')).toBeInTheDocument();
  },

  mainLandmarkIsNotVisible() {
    expect(screen.queryByRole('main')).not.toBeInTheDocument();
  },

  async siteCardIsVisible(name: string, id: string) {
    const card = await screen.findByTestId(`site-card-${id}`);
    expect(card).toHaveAttribute('aria-label', name);
    expect(within(card).getByRole('heading', { name: id })).toBeInTheDocument();
    expect(card).toHaveTextContent(name);
  },

  async siteCardHasMetroTag(id: string, metro: string) {
    const card = await screen.findByTestId(`site-card-${id}`);
    expect(within(card).getByText(metro)).toBeInTheDocument();
  },

  async siteCardSeparatesMetroTags(id: string, metros: readonly string[]) {
    const card = await screen.findByTestId(`site-card-${id}`);
    for (const metro of metros) {
      expect(within(card).getByText(metro)).toBeInTheDocument();
    }
    expect(within(card).getAllByText('·')).toHaveLength(metros.length - 1);
  },

  async siteCardHighlightsSearchMatch(
    id: string,
    expectedHighlightedSubstring: string,
  ) {
    const card = await screen.findByTestId(`site-card-${id}`);
    const heading = within(card).getByRole('heading');
    const spans = Array.from(heading.querySelectorAll('span'));
    const highlightedText = spans
      .filter((s) => {
        const bg = window.getComputedStyle(s).backgroundColor;
        return bg !== '' && bg !== 'transparent' && !bg.endsWith(', 0)');
      })
      .map((s) => s.textContent)
      .join('');
    expect(highlightedText).toBe(expectedHighlightedSubstring);
  },

  async siteCardHasLink(
    id: string,
    linkName: string,
    expectedHref: string,
    expectedText?: string,
  ) {
    const card = await screen.findByTestId(`site-card-${id}`);
    const link = await within(card).findByRole('link', {
      name: new RegExp(linkName, 'i'),
    });
    expect(link).toHaveAttribute('href', expectedHref);
    if (expectedText) {
      expect(link).toHaveTextContent(expectedText);
    }
  },

  async siteCardLinkHasTooltip(
    id: string,
    linkName: string,
    expectedTooltip: string,
  ) {
    const card = await screen.findByTestId(`site-card-${id}`);
    const link = await within(card).findByRole('link', {
      name: new RegExp(linkName, 'i'),
    });
    await getUser().hover(link);
    expect(
      await screen.findByRole('tooltip', { name: expectedTooltip }),
    ).toBeInTheDocument();
  },

  siteCardDoesNotHaveLink(id: string, linkName: string) {
    const card = screen.getByTestId(`site-card-${id}`);
    expect(
      within(card).queryByRole('link', { name: new RegExp(linkName, 'i') }),
    ).not.toBeInTheDocument();
  },

  async siteCardRowShowsError(id: string, platformLabel: string) {
    const card = await screen.findByTestId(`site-card-${id}`);
    await waitFor(() => {
      const rows = within(card).getAllByRole('row');
      const row = rows.find((r) =>
        within(r)
          .queryAllByRole('cell')
          .some((c) => c.textContent?.trim() === platformLabel),
      ) as HTMLElement;
      expect(row).toBeDefined();
      const cells = within(row).getAllByRole('cell');
      expect(cells.map((c) => c.textContent?.trim())).toEqual([
        platformLabel,
        '—',
        '—',
        'Error',
      ]);
    });
  },

  async siteCardHasCampusMapsLink(id: string, expectedHref: string) {
    const card = await screen.findByTestId(`site-card-${id}`);
    const link = within(card).getByRole('link', {
      name: `Open ${id} in Campus Maps`,
    });
    expect(link).toHaveAttribute('href', expectedHref);
    expect(link).toHaveAttribute('target', '_blank');
  },

  async siteCardHasLabstopLink(id: string, expectedHref: string) {
    const card = await screen.findByTestId(`site-card-${id}`);
    const link = within(card).getByRole('link', {
      name: `Open ${id} in Labstop`,
    });
    expect(link).toHaveAttribute('href', expectedHref);
    expect(link).toHaveAttribute('target', '_blank');
  },

  siteCardDoesNotHaveLabstopLink(id: string) {
    const card = screen.getByTestId(`site-card-${id}`);
    expect(
      within(card).queryByRole('link', { name: `Open ${id} in Labstop` }),
    ).not.toBeInTheDocument();
  },

  hostingFilterIsHidden() {
    expect(
      screen.queryByRole('combobox', { name: 'Filter sites by hosting type' }),
    ).not.toBeInTheDocument();
  },

  async dialogPlatformFilterOrderIs(expectedSlugs: readonly string[]) {
    const dialog = await screen.findByRole('dialog');
    const bars = within(dialog).getAllByTestId(/^site-filter-bar-/);
    expect(
      bars.map((el) =>
        el.getAttribute('data-testid')?.replace('site-filter-bar-', ''),
      ),
    ).toEqual(expectedSlugs);
  },

  async siteCardShowsRollupTotal(
    id: string,
    expectedTotal: string,
    expectedHealth: string,
    expectedBroken?: string,
  ) {
    const card = await screen.findByTestId(`site-card-${id}`);
    const totalRow = await within(card).findByTestId(
      'site-platform-rollup-total',
    );
    await waitFor(() => {
      expect(within(totalRow).getByText(expectedTotal)).toBeInTheDocument();
      expect(within(totalRow).getByText(expectedHealth)).toBeInTheDocument();
      if (expectedBroken) {
        expect(within(totalRow).getByText(expectedBroken)).toBeInTheDocument();
      }
    });
  },

  async siteCardIsRemoved(name: string) {
    await waitFor(() => {
      expect(screen.queryByRole('article', { name })).not.toBeInTheDocument();
    });
  },

  siteCardIsNotVisible(name: string) {
    expect(screen.queryByRole('article', { name })).not.toBeInTheDocument();
  },

  async siteCardOrderIs(expectedNames: string[]) {
    if (expectedNames.length > 0) {
      await screen.findByRole('article', { name: expectedNames[0] });
    }
    const articles = screen.getAllByRole('article');
    expect(articles.map((el) => el.getAttribute('aria-label'))).toEqual(
      expectedNames,
    );
  },

  async siteCardIdOrderIs(expectedIds: string[]) {
    if (expectedIds.length > 0) {
      await screen.findByTestId(`site-card-${expectedIds[0]}`);
    }
    const articles = screen.getAllByRole('article');
    expect(articles.map((el) => el.getAttribute('data-testid'))).toEqual(
      expectedIds.map((id) => `site-card-${id}`),
    );
  },

  async siteIdInputIsDisabled() {
    const dialog = await screen.findByRole('dialog');
    const idInput = within(dialog).getByLabelText(/Site code \(ID\)/i);
    expect(idInput).toBeDisabled();
  },

  async siteFormSubmitIsDisabled() {
    const dialog = await screen.findByRole('dialog');
    const submitBtn = within(dialog).getByRole('button', {
      name: /Add site|Save changes|Save photos/i,
    });
    expect(submitBtn).toBeDisabled();
  },

  async siteCardShowsFacilityPhoto(id: string, expectedSrc: string) {
    const carousel = await screen.findByTestId(`site-photo-carousel-${id}`);
    const img = within(carousel).getByRole('img');
    expect(img).toHaveAttribute('src', expectedSrc);
  },

  async siteCardPreloadsAllFacilityPhotos(
    id: string,
    expectedSrcs: readonly string[],
  ) {
    const carousel = await screen.findByTestId(`site-photo-carousel-${id}`);
    const allImgs = Array.from(carousel.querySelectorAll('img'));
    expect(allImgs.map((el) => el.getAttribute('src'))).toEqual(expectedSrcs);
    for (const img of allImgs) {
      expect(img).not.toHaveAttribute('loading', 'lazy');
    }
  },

  async siteCardShowsPhotoBadge(id: string, expectedBadge: string) {
    const carousel = await screen.findByTestId(`site-photo-carousel-${id}`);
    expect(within(carousel).getByText(expectedBadge)).toBeInTheDocument();
  },

  async siteCardShowsPhotoPlaceholder(id: string) {
    const placeholder = await screen.findByTestId(
      `site-photo-placeholder-${id}`,
    );
    expect(
      within(placeholder).getByText('No facility photo'),
    ).toBeInTheDocument();
  },

  async siteCardShowsHostingBadge(id: string, expectedLabel: string) {
    const card = await screen.findByTestId(`site-card-${id}`);
    expect(within(card).getByText(expectedLabel)).toBeInTheDocument();
  },

  async siteCardDoesNotShowHostingBadge(id: string, label: string | RegExp) {
    const card = await screen.findByTestId(`site-card-${id}`);
    expect(within(card).queryByText(label)).not.toBeInTheDocument();
  },

  async platformSlaasControlIsHidden(
    platformSlug: 'chromeos' | 'android' | 'chromium',
  ) {
    const dialog = await screen.findByRole('dialog');
    const row = within(dialog).getByTestId(`site-filter-bar-${platformSlug}`);
    expect(
      within(row).queryByRole('checkbox', { name: /SLaaS/i }),
    ).not.toBeInTheDocument();
  },

  async dialogAddPhotoButtonIsDisabled() {
    const dialog = await screen.findByRole('dialog');
    const addBtn = within(dialog).getByRole('button', { name: 'Add photo' });
    expect(addBtn).toBeDisabled();
  },

  async dialogPlatformPreviewLinkOpensInNewTab(
    platformSlug: 'chromeos' | 'android' | 'chromium',
    expectedName: string,
    expectedHref: string,
    expectedText: string,
  ) {
    const dialog = await screen.findByRole('dialog');
    const row = within(dialog).getByTestId(`site-filter-bar-${platformSlug}`);
    const link = await within(row).findByRole('link', { name: expectedName });
    expect(link).toHaveAttribute('href', expectedHref);
    expect(link).toHaveAttribute('target', '_blank');
    expect(link).toHaveAttribute('rel', 'noopener noreferrer');
    expect(link).toHaveTextContent(expectedText);
  },

  siteFormPreservesValues(expected: { id: string; name: string }) {
    const dialog = screen.getByRole('dialog');
    expect(within(dialog).getByLabelText(/Site code \(ID\)/i)).toHaveValue(
      expected.id,
    );
    expect(within(dialog).getByLabelText(/Display name/i)).toHaveValue(
      expected.name,
    );
  },

  isKeyboardFocusable(el: HTMLElement) {
    expect(el).toHaveAttribute('tabindex', '0');
  },

  async tooltipIsVisible(expectedText: string) {
    expect(await screen.findByRole('tooltip')).toHaveTextContent(expectedText);
  },

  async tooltipIsHidden() {
    await waitFor(() => {
      expect(screen.queryByRole('tooltip')).not.toBeInTheDocument();
    });
  },
};
