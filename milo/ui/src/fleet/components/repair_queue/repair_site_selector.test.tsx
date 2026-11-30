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

import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router';

import { RepairSiteSelector } from './repair_site_selector';

describe('<RepairSiteSelector />', () => {
  it('renders All sites option, site displayName and broken counts, and Manage sites link', () => {
    const onChange = jest.fn();
    render(
      <MemoryRouter>
        <RepairSiteSelector
          value=""
          onChange={onChange}
          allSitesBrokenCount={14}
          allSitesSubtitle="Across all physical sites"
          options={[
            {
              id: 'SITE-ALPHA',
              displayName: 'Alpha Lab (SITE-ALPHA)',
              brokenCount: 14,
            },
            {
              id: 'SITE-BETA',
              displayName: 'Beta Lab (SITE-BETA)',
              brokenCount: 0,
            },
          ]}
        />
      </MemoryRouter>,
    );

    const trigger = screen.getByTestId('repair-site-select');
    expect(trigger).toHaveTextContent('All sites');
    expect(trigger).toHaveAttribute('aria-haspopup', 'menu');
    expect(trigger).toHaveAttribute('aria-expanded', 'false');

    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute('aria-expanded', 'true');

    const allOption = screen.getByTestId('repair-site-option-all');
    expect(allOption).toHaveTextContent('All sites');
    expect(allOption).toHaveTextContent('Across all physical sites');
    expect(allOption).toHaveTextContent('14 broken');

    expect(
      screen.getByTestId('repair-site-option-SITE-ALPHA'),
    ).toHaveTextContent('Alpha Lab (SITE-ALPHA)14 broken');
    expect(
      screen.getByTestId('repair-site-option-SITE-BETA'),
    ).toHaveTextContent('Beta Lab (SITE-BETA)0 broken');
    expect(screen.getByTestId('repair-manage-sites-link')).toHaveAttribute(
      'href',
      '/ui/fleet/sites',
    );

    fireEvent.click(screen.getByTestId('repair-site-option-SITE-ALPHA'));
    expect(onChange).toHaveBeenCalledWith('SITE-ALPHA');
  });

  it('shows selectedPrefix when a site is active and can hide All sites or Manage sites', () => {
    const onChange = jest.fn();
    render(
      <MemoryRouter>
        <RepairSiteSelector
          value="MTV"
          selectedPrefix="Lab"
          includeAllSites={false}
          showManageSitesLink={false}
          onChange={onChange}
          options={[
            { id: '', displayName: 'All sites' },
            { id: 'MTV', displayName: 'MTV (Mountain View)' },
            { id: 'EM25', displayName: 'EM25 (Palo Alto)' },
          ]}
        />
      </MemoryRouter>,
    );

    const trigger = screen.getByTestId('repair-site-select');
    expect(trigger).toHaveTextContent('Lab: MTV');

    fireEvent.click(trigger);
    expect(
      screen.queryByTestId('repair-site-option-all'),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByTestId('repair-manage-sites-link'),
    ).not.toBeInTheDocument();

    fireEvent.click(screen.getByTestId('repair-site-option-EM25'));
    expect(onChange).toHaveBeenCalledWith('EM25');
  });
});
