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

import { UseQueryResult } from '@tanstack/react-query';
import { act, fireEvent, render, screen, within } from '@testing-library/react';

import {
  CollectionDialog,
  CollectionDialogProps,
  displayNameContainsFilter,
  MAX_COLLECTION_TABS,
} from '@/crystal_ball/components/collection_dialog';
import {
  useGetDashboardState,
  useListDashboardStates,
} from '@/crystal_ball/hooks/use_dashboard_state_api';
import {
  createMockErrorResult,
  createMockPendingResult,
  createMockQueryResult,
} from '@/crystal_ball/tests';
import {
  DashboardCollection,
  DashboardCollectionTab,
  DashboardState,
  GetDashboardStateRequest,
  ListDashboardStatesResponse,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

jest.mock('@/crystal_ball/hooks/use_dashboard_state_api', () => ({
  useGetDashboardState: jest.fn(),
  useListDashboardStates: jest.fn(),
}));

const dashboards: Record<string, DashboardState> = {
  'dashboardStates/d1': DashboardState.fromPartial({
    name: 'dashboardStates/d1',
    displayName: 'Boot Latency',
  }),
  'dashboardStates/d2': DashboardState.fromPartial({
    name: 'dashboardStates/d2',
    displayName: 'Memory',
  }),
  'dashboardStates/d3': DashboardState.fromPartial({
    name: 'dashboardStates/d3',
    displayName: '',
  }),
};

const existing = DashboardCollection.fromPartial({
  name: 'dashboardCollections/c1',
  displayName: 'Perf Overview',
  description: 'Key dashboards',
  collectionContent: {
    tabs: [
      { dashboardState: 'dashboardStates/d1', displayName: 'Boot' },
      { dashboardState: 'dashboardStates/d2', displayName: '' },
    ],
  },
});

function renderDialog(props: Partial<CollectionDialogProps> = {}) {
  const onSubmit = jest.fn().mockResolvedValue(undefined);
  const onClose = jest.fn();
  const view = render(
    <CollectionDialog onClose={onClose} onSubmit={onSubmit} open {...props} />,
  );
  return { ...view, onClose, onSubmit };
}

function tabRows() {
  return screen.queryAllByTestId('collection-tab-row');
}

function submittedData(onSubmit: jest.Mock) {
  return onSubmit.mock.calls.slice(-1)[0][0];
}

describe('<CollectionDialog />', () => {
  beforeEach(() => {
    jest.useFakeTimers();
    jest.clearAllMocks();
    jest
      .mocked(useGetDashboardState)
      .mockImplementation(
        (
          request: GetDashboardStateRequest,
        ): UseQueryResult<DashboardState | undefined> =>
          request.name === 'dashboardStates/gone'
            ? createMockErrorResult(new Error('Not found'))
            : createMockQueryResult(dashboards[request.name]),
      );
    jest.mocked(useListDashboardStates).mockReturnValue(
      createMockQueryResult(
        ListDashboardStatesResponse.fromPartial({
          dashboardStates: Object.values(dashboards),
        }),
      ),
    );
  });

  afterEach(() => {
    jest.useRealTimers();
  });

  it('starts empty when creating', () => {
    renderDialog();
    expect(screen.getByText('Create New Collection')).toBeInTheDocument();
    expect(screen.getByLabelText(/Collection Name/)).toHaveValue('');
    expect(tabRows()).toHaveLength(0);
    expect(screen.getByText(/No dashboards yet/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Create' })).toBeDisabled();
  });

  it('prefills tabs for a new collection without treating it as an edit', () => {
    renderDialog({
      initialData: DashboardCollection.fromPartial({
        collectionContent: { tabs: [{ dashboardState: 'dashboardStates/d1' }] },
      }),
    });
    expect(screen.getByText('Create New Collection')).toBeInTheDocument();
    expect(tabRows()).toHaveLength(1);
  });

  it('prefills an existing collection when editing', () => {
    renderDialog({ initialData: existing });
    expect(screen.getByText('Edit Collection')).toBeInTheDocument();
    expect(screen.getByLabelText(/Collection Name/)).toHaveValue(
      'Perf Overview',
    );
    expect(screen.getByLabelText('Description')).toHaveValue('Key dashboards');
    expect(screen.getByText('Dashboards (2/50)')).toBeInTheDocument();
    expect(screen.getByLabelText('Tab 1 name')).toHaveValue('Boot');
    expect(screen.getByLabelText('Tab 2 name')).toHaveAttribute(
      'placeholder',
      'Memory',
    );
    expect(screen.getByText('Boot Latency (d1)')).toBeInTheDocument();
  });

  it('handles tabs from raw API JSON, which omits empty names', () => {
    // gapi returns proto3 JSON as-is, so default values are absent.
    const raw: DashboardCollection = JSON.parse(
      '{"name":"dashboardCollections/col1","collectionContent":{"tabs":[{"dashboardState":"dashboardStates/d1"}]}}',
    );
    renderDialog({ initialData: raw });
    expect(screen.getByLabelText('Tab 1 name')).toHaveValue('');
  });

  it('describes tabs whose dashboard is untitled or unavailable', () => {
    renderDialog({
      initialData: DashboardCollection.fromPartial({
        name: 'dashboardCollections/c1',
        collectionContent: {
          tabs: [
            { dashboardState: 'dashboardStates/d3' },
            { dashboardState: 'dashboardStates/gone' },
          ],
        },
      }),
    });
    expect(screen.getByLabelText('Tab 1 name')).toHaveAttribute(
      'placeholder',
      'd3',
    );
    expect(
      screen.getByText('Unavailable dashboard (gone)'),
    ).toBeInTheDocument();
  });

  it('submits the edited name, description, and tabs', async () => {
    const { onSubmit } = renderDialog({ initialData: existing });

    fireEvent.change(screen.getByLabelText(/Collection Name/), {
      target: { value: 'Renamed' },
    });
    fireEvent.change(screen.getByLabelText('Description'), {
      target: { value: 'Updated' },
    });
    fireEvent.change(screen.getByLabelText('Tab 2 name'), {
      target: { value: 'Mem' },
    });
    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    });

    expect(onSubmit).toHaveBeenCalledWith({
      description: 'Updated',
      displayName: 'Renamed',
      tabs: [
        DashboardCollectionTab.fromPartial({
          dashboardState: 'dashboardStates/d1',
          displayName: 'Boot',
        }),
        DashboardCollectionTab.fromPartial({
          dashboardState: 'dashboardStates/d2',
          displayName: 'Mem',
        }),
      ],
    });
  });

  it('requires a collection name', () => {
    renderDialog({ initialData: existing });
    fireEvent.change(screen.getByLabelText(/Collection Name/), {
      target: { value: '   ' },
    });
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
  });

  it('reorders and removes tabs', async () => {
    const { onSubmit } = renderDialog({ initialData: existing });

    expect(
      screen.getByRole('button', { name: 'Move tab 1 up' }),
    ).toBeDisabled();
    expect(
      screen.getByRole('button', { name: 'Move tab 2 down' }),
    ).toBeDisabled();

    fireEvent.click(screen.getByRole('button', { name: 'Move tab 2 up' }));
    expect(screen.getByLabelText('Tab 2 name')).toHaveValue('Boot');
    fireEvent.click(screen.getByRole('button', { name: 'Move tab 1 down' }));
    expect(screen.getByLabelText('Tab 1 name')).toHaveValue('Boot');

    fireEvent.click(screen.getByRole('button', { name: 'Remove tab 1' }));
    expect(tabRows()).toHaveLength(1);

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    });
    expect(submittedData(onSubmit).tabs).toEqual([
      DashboardCollectionTab.fromPartial({
        dashboardState: 'dashboardStates/d2',
      }),
    ]);
  });

  it('adds a dashboard picked from search and hides ones already added', async () => {
    const { onSubmit } = renderDialog({ initialData: existing });

    const input = screen.getByLabelText('Add a dashboard');
    fireEvent.change(input, { target: { value: 'mem' } });
    act(() => {
      jest.advanceTimersByTime(300);
    });

    expect(useListDashboardStates).toHaveBeenLastCalledWith({
      filter: 'display_name : "*mem*"',
      pageSize: 70,
      pageToken: '',
      showDeleted: false,
    });
    const listbox = screen.getByRole('listbox');
    expect(
      within(listbox)
        .getAllByRole('option')
        .map((o) => o.textContent),
    ).toEqual(['d3']);

    fireEvent.click(within(listbox).getByRole('option', { name: 'd3' }));
    expect(tabRows()).toHaveLength(3);
    expect(input).toHaveValue('');

    await act(async () => {
      fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    });
    expect(submittedData(onSubmit).tabs.at(-1)).toEqual(
      DashboardCollectionTab.fromPartial({
        dashboardState: 'dashboardStates/d3',
      }),
    );
  });

  it('trims the search text before filtering', () => {
    renderDialog();
    fireEvent.change(screen.getByLabelText('Add a dashboard'), {
      target: { value: '  mem  ' },
    });
    act(() => {
      jest.advanceTimersByTime(300);
    });
    expect(useListDashboardStates).toHaveBeenLastCalledWith(
      expect.objectContaining({ filter: 'display_name : "*mem*"' }),
    );
  });

  it('waits for typing to pause before searching', () => {
    renderDialog();
    fireEvent.change(screen.getByLabelText('Add a dashboard'), {
      target: { value: 'mem' },
    });
    act(() => {
      jest.advanceTimersByTime(299);
    });
    expect(useListDashboardStates).toHaveBeenLastCalledWith(
      expect.objectContaining({ filter: '' }),
    );
    act(() => {
      jest.advanceTimersByTime(1);
    });
    expect(useListDashboardStates).toHaveBeenLastCalledWith(
      expect.objectContaining({ filter: 'display_name : "*mem*"' }),
    );
  });

  it('shows search errors instead of an empty result', () => {
    jest
      .mocked(useListDashboardStates)
      .mockReturnValue(createMockErrorResult(new Error('Bad filter')));
    renderDialog();
    fireEvent.mouseDown(screen.getByLabelText('Add a dashboard'));
    expect(screen.getByText('Search failed: Bad filter')).toBeInTheDocument();
    expect(
      screen.queryByText('No matching dashboards'),
    ).not.toBeInTheDocument();
  });

  it('shows a loading indicator while searching', () => {
    jest
      .mocked(useListDashboardStates)
      .mockReturnValue(
        Object.assign(
          createMockQueryResult(
            ListDashboardStatesResponse.fromPartial({ dashboardStates: [] }),
          ),
          { isFetching: true },
        ),
      );
    renderDialog();
    fireEvent.mouseDown(screen.getByLabelText('Add a dashboard'));
    expect(screen.getByText('Loading…')).toBeInTheDocument();
  });

  it('shows at most 20 results', () => {
    jest.mocked(useListDashboardStates).mockReturnValue(
      createMockQueryResult(
        ListDashboardStatesResponse.fromPartial({
          dashboardStates: Array.from({ length: 30 }, (_, i) =>
            DashboardState.fromPartial({
              name: `dashboardStates/r${i}`,
              displayName: `R${i}`,
            }),
          ),
        }),
      ),
    );
    renderDialog();
    fireEvent.mouseDown(screen.getByLabelText('Add a dashboard'));
    expect(screen.getAllByRole('option')).toHaveLength(20);
  });

  it('ignores Escape and backdrop clicks while saving', () => {
    const { onClose } = renderDialog({
      initialData: existing,
      isPending: true,
    });
    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
    expect(onClose).not.toHaveBeenCalled();
  });

  it('closes on Escape when not saving', () => {
    const { onClose } = renderDialog({ initialData: existing });
    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
    expect(onClose).toHaveBeenCalled();
  });

  it('lists recent dashboards before anything is typed', () => {
    renderDialog();
    expect(useListDashboardStates).toHaveBeenLastCalledWith(
      expect.objectContaining({ filter: '' }),
    );
  });

  it('disables adding once the tab limit is reached', () => {
    renderDialog({
      initialData: DashboardCollection.fromPartial({
        name: 'dashboardCollections/c1',
        collectionContent: {
          tabs: Array.from({ length: MAX_COLLECTION_TABS }, (_, i) => ({
            dashboardState: `dashboardStates/x${i}`,
          })),
        },
      }),
    });
    expect(screen.getByLabelText('Add a dashboard')).toBeDisabled();
  });

  it('shows the error and the saving state from the parent', () => {
    jest
      .mocked(useListDashboardStates)
      .mockReturnValue(createMockPendingResult());
    renderDialog({
      errorMsg: 'Only the owner can edit',
      initialData: existing,
      isPending: true,
    });
    expect(screen.getByText('Only the owner can edit')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Saving...' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeDisabled();
  });

  it('calls onClose when cancelled', () => {
    const { onClose } = renderDialog({ initialData: existing });
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).toHaveBeenCalled();
  });

  it('resets the form each time it opens', () => {
    const { rerender, onClose, onSubmit } = renderDialog({
      initialData: existing,
    });
    fireEvent.change(screen.getByLabelText(/Collection Name/), {
      target: { value: 'Unsaved' },
    });

    const props = { initialData: existing, onClose, onSubmit };
    rerender(<CollectionDialog {...props} open={false} />);
    rerender(<CollectionDialog {...props} open />);

    expect(screen.getByLabelText(/Collection Name/)).toHaveValue(
      'Perf Overview',
    );
  });
});

describe('displayNameContainsFilter', () => {
  it.each([
    ['mem', String.raw`display_name : "*mem*"`],
    ['[Copy', String.raw`display_name : "*\\[Copy*"`],
    ['C++', String.raw`display_name : "*C\\+\\+*"`],
    ['a*b', String.raw`display_name : "*a\\x2ab*"`],
    ['a"b\\c', String.raw`display_name : "*a\"b\\\\c*"`],
  ])('builds a regex-safe filter for %s', (text, expected) => {
    expect(displayNameContainsFilter(text)).toBe(expected);
  });
});
