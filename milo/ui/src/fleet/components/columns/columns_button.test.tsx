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

import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';

import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { ShortcutProvider } from '../shortcut_provider';

import { ColumnsButton } from './columns_button';

// Mock @tanstack/react-virtual as JSDOM does not perform layout measurement.
jest.mock('@tanstack/react-virtual', () => ({
  useVirtualizer: ({ count }: { count: number }) => ({
    getVirtualItems: () =>
      Array.from({ length: count }, (_, index) => ({
        index,
        start: index * 36,
        size: 36,
      })),
    getTotalSize: () => count * 36,
    scrollToIndex: () => {},
    measureElement: () => {},
  }),
}));

const SAMPLE_COLUMNS = [
  { id: 'col1', label: 'Alpha' },
  { id: 'col2', label: 'Beta' },
  { id: 'col3', label: 'Gamma' },
  { id: 'col4', label: 'Delta' },
];

function StatefulColumnsPicker({
  initialVisible = ['col2', 'col3'],
  defaultVisible = ['col1', 'col4'],
}: {
  initialVisible?: string[];
  defaultVisible?: string[];
}) {
  const [visibleColumns, setVisibleColumns] = useState(initialVisible);

  const toggleColumn = (id: string) => {
    setVisibleColumns((prev) =>
      prev.includes(id) ? prev.filter((item) => item !== id) : [...prev, id],
    );
  };

  return (
    <FakeContextProvider>
      <ShortcutProvider>
        <div>
          <button type="button">Outside target</button>
          <ColumnsButton
            allColumns={SAMPLE_COLUMNS}
            visibleColumns={visibleColumns}
            onToggleColumn={toggleColumn}
            selectOnlyColumn={(id) => setVisibleColumns([id])}
            resetDefaultColumns={() => setVisibleColumns(defaultVisible)}
          />
        </div>
      </ShortcutProvider>
    </FakeContextProvider>
  );
}

const getVisibleMenuRows = () =>
  screen.getAllByRole('menuitem').map((item) => {
    const checkbox = within(item).getByRole('checkbox');
    return {
      label: checkbox.getAttribute('aria-label'),
      checked: checkbox instanceof HTMLInputElement ? checkbox.checked : false,
    };
  });

describe('<ColumnsButton />', () => {
  it('renders "Columns" tooltip by default', () => {
    render(
      <FakeContextProvider>
        <ShortcutProvider>
          <ColumnsButton
            allColumns={[]}
            visibleColumns={[]}
            onToggleColumn={() => {}}
          />
        </ShortcutProvider>
      </FakeContextProvider>,
    );
    expect(screen.getByText('Columns')).toBeVisible();
  });

  it('renders custom trigger if provided', () => {
    render(
      <FakeContextProvider>
        <ShortcutProvider>
          <ColumnsButton
            allColumns={[]}
            visibleColumns={[]}
            onToggleColumn={() => {}}
            renderTrigger={(props, ref) => (
              <button ref={ref} onClick={props.onClick}>
                Custom
              </button>
            )}
          />
        </ShortcutProvider>
      </FakeContextProvider>,
    );
    expect(screen.getByText('Custom')).toBeVisible();
    expect(
      screen.queryByLabelText('Customize columns'),
    ).not.toBeInTheDocument();
  });

  it('keeps rows in place when toggling checkboxes and re-sorts after closing with Escape', async () => {
    const user = userEvent.setup();
    render(<StatefulColumnsPicker />);

    await user.click(screen.getByRole('button', { name: 'Columns' }));
    expect(getVisibleMenuRows()).toEqual([
      { label: 'Beta', checked: true },
      { label: 'Gamma', checked: true },
      { label: 'Alpha', checked: false },
      { label: 'Delta', checked: false },
    ]);

    await user.click(screen.getByRole('menuitem', { name: /Delta/ }));
    await user.click(screen.getByRole('menuitem', { name: /Beta/ }));

    expect(getVisibleMenuRows()).toEqual([
      { label: 'Beta', checked: false },
      { label: 'Gamma', checked: true },
      { label: 'Alpha', checked: false },
      { label: 'Delta', checked: true },
    ]);

    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menuitem')).not.toBeInTheDocument();

    await user.click(screen.getByRole('button', { name: 'Columns' }));
    expect(getVisibleMenuRows()).toEqual([
      { label: 'Gamma', checked: true },
      { label: 'Delta', checked: true },
      { label: 'Alpha', checked: false },
      { label: 'Beta', checked: false },
    ]);
  });

  it('re-sorts on reopen after closing via backdrop click or the Columns button', async () => {
    const user = userEvent.setup();
    render(<StatefulColumnsPicker />);

    const trigger = screen.getByRole('button', { name: 'Columns' });
    await user.click(trigger);
    await user.click(screen.getByRole('menuitem', { name: /Alpha/ }));
    expect(getVisibleMenuRows().map((r) => r.label)).toEqual([
      'Beta',
      'Gamma',
      'Alpha',
      'Delta',
    ]);

    // Pre-existing: OptionsDropdown stops click propagation inside MUI
    // ClickAwayListener, leaving syntheticEventRef set after an internal click
    // so the first outside click clears it and the second closes the popover.
    await act(async () => {
      await new Promise((resolve) => setTimeout(resolve, 0));
    });
    const outside = screen.getByRole('button', { name: 'Outside target' });
    await user.click(outside);
    await user.click(outside);
    expect(screen.queryByRole('menuitem')).not.toBeInTheDocument();

    await user.click(trigger);
    expect(getVisibleMenuRows().map((r) => r.label)).toEqual([
      'Alpha',
      'Beta',
      'Gamma',
      'Delta',
    ]);

    await user.click(screen.getByRole('menuitem', { name: /Beta/ }));
    expect(getVisibleMenuRows().map((r) => r.label)).toEqual([
      'Alpha',
      'Beta',
      'Gamma',
      'Delta',
    ]);

    await user.click(trigger);
    expect(screen.queryByRole('menuitem')).not.toBeInTheDocument();

    await user.click(trigger);
    expect(getVisibleMenuRows().map((r) => r.label)).toEqual([
      'Alpha',
      'Gamma',
      'Beta',
      'Delta',
    ]);
  });

  it('keeps rows in place after clicking Only or Reset defaults until reopened', async () => {
    const user = userEvent.setup();
    render(<StatefulColumnsPicker />);

    const trigger = screen.getByRole('button', { name: 'Columns' });
    await user.click(trigger);

    const deltaRow = screen.getByRole('menuitem', { name: /Delta/ });
    await user.hover(deltaRow);
    // JSDOM does not apply CSS :hover styles that clear visibility: hidden on "Only".
    await user.click(within(deltaRow).getByText('Only'));
    expect(getVisibleMenuRows()).toEqual([
      { label: 'Beta', checked: false },
      { label: 'Gamma', checked: false },
      { label: 'Alpha', checked: false },
      { label: 'Delta', checked: true },
    ]);

    await user.click(screen.getByRole('button', { name: 'Reset defaults' }));
    expect(getVisibleMenuRows()).toEqual([
      { label: 'Beta', checked: false },
      { label: 'Gamma', checked: false },
      { label: 'Alpha', checked: true },
      { label: 'Delta', checked: true },
    ]);

    await user.click(trigger);
    await user.click(trigger);
    expect(getVisibleMenuRows()).toEqual([
      { label: 'Alpha', checked: true },
      { label: 'Delta', checked: true },
      { label: 'Beta', checked: false },
      { label: 'Gamma', checked: false },
    ]);
  });

  it('preserves the open-session order when clearing search after toggling a match', async () => {
    const user = userEvent.setup();
    render(<StatefulColumnsPicker />);

    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const searchInput = screen.getByPlaceholderText(/search/i);

    await user.type(searchInput, 'Delta');
    expect(getVisibleMenuRows()).toEqual([{ label: 'Delta', checked: false }]);

    await user.click(screen.getByRole('menuitem', { name: /Delta/ }));
    expect(getVisibleMenuRows()).toEqual([{ label: 'Delta', checked: true }]);

    await user.clear(searchInput);
    expect(getVisibleMenuRows()).toEqual([
      { label: 'Beta', checked: true },
      { label: 'Gamma', checked: true },
      { label: 'Alpha', checked: false },
      { label: 'Delta', checked: true },
    ]);

    await user.keyboard('{Escape}');
    await user.click(screen.getByRole('button', { name: 'Columns' }));
    expect(getVisibleMenuRows()).toEqual([
      { label: 'Beta', checked: true },
      { label: 'Gamma', checked: true },
      { label: 'Delta', checked: true },
      { label: 'Alpha', checked: false },
    ]);
  });

  it('keeps keyboard focus and list order stable when toggling a row with Enter', async () => {
    const user = userEvent.setup();
    render(<StatefulColumnsPicker />);

    await user.click(screen.getByRole('button', { name: 'Columns' }));
    const searchInput = screen.getByPlaceholderText(/search/i);
    await waitFor(() => expect(searchInput).toHaveFocus());

    await user.keyboard('{ArrowDown}');
    await waitFor(() =>
      expect(screen.getByRole('menuitem', { name: /Beta/ })).toHaveFocus(),
    );

    await user.keyboard('{ArrowDown}');
    await waitFor(() =>
      expect(screen.getByRole('menuitem', { name: /Gamma/ })).toHaveFocus(),
    );

    await user.keyboard('{ArrowDown}');
    const alphaRow = screen.getByRole('menuitem', { name: /Alpha/ });
    await waitFor(() => expect(alphaRow).toHaveFocus());

    await user.keyboard('{Enter}');
    expect(getVisibleMenuRows()).toEqual([
      { label: 'Beta', checked: true },
      { label: 'Gamma', checked: true },
      { label: 'Alpha', checked: true },
      { label: 'Delta', checked: false },
    ]);
    expect(alphaRow).toHaveFocus();

    await user.keyboard('{ArrowDown}');
    await waitFor(() =>
      expect(screen.getByRole('menuitem', { name: /Delta/ })).toHaveFocus(),
    );
  });

  // TODO: Add tests to make sure we don't regress on scroll behavior for these columns in the future.
  // Testing live node references and scroll updates requires a real browser environment (like Cypress or Playwright)
  // as JSDOM does not perform layout or handle actual scrolls.
});
