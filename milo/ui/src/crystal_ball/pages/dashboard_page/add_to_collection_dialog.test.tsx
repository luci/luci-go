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

import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { MemoryRouter } from 'react-router';

import type { CollectionDialogProps } from '@/crystal_ball/components';
import {
  getDashboardCollectionQueryKey,
  listDashboardCollectionsQueryKey,
  TypedDashboardCollectionOperation,
  useCreateDashboardCollection,
  useListDashboardCollections,
  useUpdateDashboardCollection,
} from '@/crystal_ball/hooks/use_dashboard_collection_api';
import {
  AddToCollectionDialog,
  AddToCollectionDialogProps,
} from '@/crystal_ball/pages/dashboard_page/add_to_collection_dialog';
import {
  createMockErrorResult,
  createMockMutationResult,
  createMockPendingResult,
  createMockQueryResult,
} from '@/crystal_ball/tests';
import {
  CreateDashboardCollectionRequest,
  DashboardCollection,
  DashboardCollectionTab,
  ListDashboardCollectionsResponse,
  UpdateDashboardCollectionRequest,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

jest.mock('@/crystal_ball/hooks/use_dashboard_collection_api', () => ({
  ...jest.requireActual('@/crystal_ball/hooks/use_dashboard_collection_api'),
  useCreateDashboardCollection: jest.fn(),
  useListDashboardCollections: jest.fn(),
  useUpdateDashboardCollection: jest.fn(),
}));

const mockInvalidateQueries = jest.fn().mockResolvedValue(undefined);
const mockSetQueriesData = jest.fn();
jest.mock('@tanstack/react-query', () => ({
  ...jest.requireActual('@tanstack/react-query'),
  useQueryClient: () => ({
    invalidateQueries: mockInvalidateQueries,
    setQueriesData: mockSetQueriesData,
  }),
}));

const mockCollectionDialog = jest.fn();
jest.mock('@/crystal_ball/components', () => ({
  ...jest.requireActual('@/crystal_ball/components'),
  CollectionDialog: (props: CollectionDialogProps) => {
    mockCollectionDialog(props);
    return props.open ? <div data-testid="collection-dialog" /> : null;
  },
}));

const PENDING: { readonly isPending: true } = { isPending: true };
const DASHBOARD = 'dashboardStates/d9';
const newTab = DashboardCollectionTab.fromPartial({
  dashboardState: DASHBOARD,
});

const twoTabs = DashboardCollection.fromPartial({
  name: 'dashboardCollections/c1',
  displayName: 'Perf Overview',
  etag: 'etag-1',
  collectionContent: {
    tabs: [
      { dashboardState: 'dashboardStates/d1', displayName: 'Boot' },
      { dashboardState: 'dashboardStates/d2' },
    ],
  },
});
const oneTab = DashboardCollection.fromPartial({
  name: 'dashboardCollections/c2',
  displayName: '',
  collectionContent: { tabs: [{ dashboardState: 'dashboardStates/d1' }] },
});
const alreadyIn = DashboardCollection.fromPartial({
  name: 'dashboardCollections/c3',
  displayName: 'Has It',
  collectionContent: { tabs: [{ dashboardState: DASHBOARD }] },
});
const full = DashboardCollection.fromPartial({
  name: 'dashboardCollections/c4',
  displayName: 'Full',
  collectionContent: {
    tabs: Array.from({ length: 50 }, (_, i) => ({
      dashboardState: `dashboardStates/x${i}`,
    })),
  },
});

function mockList(collections: DashboardCollection[]) {
  jest.mocked(useListDashboardCollections).mockReturnValue(
    createMockQueryResult(
      ListDashboardCollectionsResponse.fromPartial({
        dashboardCollections: collections,
      }),
    ),
  );
}

function lastDialogProps(): CollectionDialogProps {
  return mockCollectionDialog.mock.calls.slice(-1)[0][0];
}

function renderDialog(props: Partial<AddToCollectionDialogProps> = {}) {
  const onClose = jest.fn();
  const element = (p: Partial<AddToCollectionDialogProps>) => (
    <MemoryRouter>
      <AddToCollectionDialog
        dashboardName={DASHBOARD}
        onClose={onClose}
        open
        {...p}
      />
    </MemoryRouter>
  );
  const view = render(element(props));
  return {
    ...view,
    onClose,
    rerenderWith: (p: Partial<AddToCollectionDialogProps>) =>
      view.rerender(element(p)),
  };
}

describe('<AddToCollectionDialog />', () => {
  let updateMutate: jest.Mock;
  let createMutate: jest.Mock;

  beforeEach(() => {
    jest.clearAllMocks();
    updateMutate = jest.fn().mockResolvedValue({});
    createMutate = jest.fn().mockResolvedValue({});
    jest
      .mocked(useUpdateDashboardCollection)
      .mockReturnValue(createMockMutationResult({ mutateAsync: updateMutate }));
    jest
      .mocked(useCreateDashboardCollection)
      .mockReturnValue(createMockMutationResult({ mutateAsync: createMutate }));
    mockList([twoTabs, oneTab, alreadyIn, full]);
  });

  it("lists the caller's collections only while open", () => {
    const { rerenderWith } = renderDialog();
    expect(useListDashboardCollections).toHaveBeenLastCalledWith(
      { filter: '', pageSize: 1000, pageToken: '', showDeleted: false },
      { enabled: true },
    );
    rerenderWith({ open: false });
    expect(useListDashboardCollections).toHaveBeenLastCalledWith(
      expect.anything(),
      { enabled: false },
    );
  });

  it('shows each collection with its tab count or why it is unavailable', () => {
    renderDialog();
    const items = within(
      screen.getByRole('list', { name: 'Your collections' }),
    ).getAllByRole('button');
    expect(items.map((i) => i.textContent)).toEqual([
      'Perf Overview2 dashboards',
      'c21 dashboard',
      'Has ItAlready in this collection',
      'FullCollection is full',
    ]);
    expect(items[0]).not.toHaveAttribute('aria-disabled');
    expect(items[2]).toHaveAttribute('aria-disabled', 'true');
    expect(items[3]).toHaveAttribute('aria-disabled', 'true');
  });

  it('shows a message when the caller has no collections', () => {
    mockList([]);
    renderDialog();
    expect(
      screen.getByText("You don't have any collections yet."),
    ).toBeInTheDocument();
  });

  it('shows a spinner while loading', () => {
    jest
      .mocked(useListDashboardCollections)
      .mockReturnValue(createMockPendingResult());
    renderDialog();
    expect(screen.getByRole('progressbar')).toBeInTheDocument();
    expect(screen.queryByText(/any collections yet/)).not.toBeInTheDocument();
  });

  it('shows list errors', () => {
    jest
      .mocked(useListDashboardCollections)
      .mockReturnValue(createMockErrorResult(new Error('Boom')));
    renderDialog();
    expect(
      screen.getByText('Failed to load your collections: Boom'),
    ).toBeInTheDocument();
    expect(screen.queryByText(/any collections yet/)).not.toBeInTheDocument();
  });

  it('appends the dashboard to the picked collection', async () => {
    const saved = DashboardCollection.fromPartial({
      ...twoTabs,
      displayName: 'Perf Overview v2',
    });
    updateMutate.mockResolvedValue({ response: saved });
    const { onClose } = renderDialog();

    await act(async () => {
      fireEvent.click(screen.getByText('Perf Overview'));
    });

    expect(updateMutate).toHaveBeenCalledWith(
      UpdateDashboardCollectionRequest.fromPartial({
        dashboardCollection: {
          collectionContent: {
            tabs: [...(twoTabs.collectionContent?.tabs ?? []), newTab],
          },
          etag: 'etag-1',
          name: 'dashboardCollections/c1',
        },
        updateMask: ['collectionContent'],
      }),
    );
    expect(mockSetQueriesData).toHaveBeenCalledWith(
      { queryKey: getDashboardCollectionQueryKey('dashboardCollections/c1') },
      saved,
    );
    expect(mockInvalidateQueries).toHaveBeenCalledWith({
      queryKey: listDashboardCollectionsQueryKey(),
    });
    expect(screen.getByText('Added to Perf Overview v2.')).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'Open Collection' }),
    ).toHaveAttribute('href', '/ui/crystal-ball/collections/c1?tab=d9');

    fireEvent.click(screen.getByRole('button', { name: 'Done' }));
    expect(onClose).toHaveBeenCalled();
  });

  it('names the collection by ID when the update returns nothing', async () => {
    renderDialog();
    await act(async () => {
      fireEvent.click(screen.getByText('c2'));
    });
    expect(screen.getByText('Added to c2.')).toBeInTheDocument();
    expect(mockSetQueriesData).not.toHaveBeenCalled();
    expect(mockInvalidateQueries).toHaveBeenCalledWith({
      queryKey: getDashboardCollectionQueryKey('dashboardCollections/c2'),
      refetchType: 'all',
    });
  });

  it('closes when the collection link is followed', async () => {
    const { onClose } = renderDialog();
    await act(async () => {
      fireEvent.click(screen.getByText('c2'));
    });
    fireEvent.click(screen.getByRole('link', { name: 'Open Collection' }));
    expect(onClose).toHaveBeenCalled();
  });

  it('keeps the list and shows the error when adding fails', async () => {
    updateMutate.mockRejectedValue(new Error('Etag mismatch'));
    renderDialog();
    await act(async () => {
      fireEvent.click(screen.getByText('Perf Overview'));
    });
    expect(screen.getByText('Etag mismatch')).toBeInTheDocument();
    expect(screen.getByText('Perf Overview')).toBeInTheDocument();
    expect(mockInvalidateQueries).not.toHaveBeenCalled();
  });

  it('disables the list while adding', () => {
    jest
      .mocked(useUpdateDashboardCollection)
      .mockReturnValue(
        Object.assign(
          createMockMutationResult<
            TypedDashboardCollectionOperation,
            UpdateDashboardCollectionRequest
          >({ mutateAsync: updateMutate }),
          PENDING,
        ),
      );
    renderDialog();
    expect(
      screen.getByText('Perf Overview').closest('[role=button]'),
    ).toHaveAttribute('aria-disabled', 'true');
    expect(
      screen.getByRole('button', { name: 'New Collection…' }),
    ).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeDisabled();
  });

  it('creates a new collection holding the dashboard', async () => {
    createMutate.mockResolvedValue({
      response: DashboardCollection.fromPartial({
        name: 'dashboardCollections/new1',
        displayName: 'Fresh',
      }),
    });
    renderDialog();

    fireEvent.click(screen.getByRole('button', { name: 'New Collection…' }));
    expect(screen.getByTestId('collection-dialog')).toBeInTheDocument();
    expect(lastDialogProps().initialData).toEqual(
      DashboardCollection.fromPartial({
        collectionContent: { tabs: [newTab] },
      }),
    );

    await act(() =>
      lastDialogProps().onSubmit({
        description: 'Desc',
        displayName: 'Fresh',
        tabs: [newTab],
      }),
    );

    expect(createMutate).toHaveBeenCalledWith(
      CreateDashboardCollectionRequest.fromPartial({
        dashboardCollection: {
          collectionContent: { tabs: [newTab] },
          description: 'Desc',
          displayName: 'Fresh',
        },
      }),
    );
    expect(mockSetQueriesData).toHaveBeenCalledWith(
      { queryKey: getDashboardCollectionQueryKey('dashboardCollections/new1') },
      expect.objectContaining({ name: 'dashboardCollections/new1' }),
    );
    expect(screen.queryByTestId('collection-dialog')).not.toBeInTheDocument();
    expect(screen.getByText('Added to Fresh.')).toBeInTheDocument();
    expect(
      screen.getByRole('link', { name: 'Open Collection' }),
    ).toHaveAttribute('href', '/ui/crystal-ball/collections/new1?tab=d9');
  });

  it('shows create errors in the collection dialog', async () => {
    createMutate.mockResolvedValue({});
    renderDialog();
    fireEvent.click(screen.getByRole('button', { name: 'New Collection…' }));

    await act(() =>
      lastDialogProps().onSubmit({
        description: '',
        displayName: 'X',
        tabs: [newTab],
      }),
    );

    expect(screen.getByTestId('collection-dialog')).toBeInTheDocument();
    expect(lastDialogProps().errorMsg).toBe(
      'The collection was created but has no name',
    );
  });

  it('returns to the list when the collection dialog is closed', () => {
    renderDialog();
    fireEvent.click(screen.getByRole('button', { name: 'New Collection…' }));

    act(() => lastDialogProps().onClose());

    expect(screen.queryByTestId('collection-dialog')).not.toBeInTheDocument();
    expect(screen.getByText('Perf Overview')).toBeInTheDocument();
  });

  it('starts over each time it opens', async () => {
    const { rerenderWith } = renderDialog();
    await act(async () => {
      fireEvent.click(screen.getByText('c2'));
    });
    expect(screen.getByText('Added to c2.')).toBeInTheDocument();

    rerenderWith({ open: false });
    rerenderWith({ open: true });

    expect(screen.queryByText('Added to c2.')).not.toBeInTheDocument();
    expect(screen.getByText('Perf Overview')).toBeInTheDocument();
  });

  it('calls onClose when cancelled', () => {
    const { onClose } = renderDialog();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).toHaveBeenCalled();
  });

  it('stays busy until a save finishes and ignores repeat clicks', async () => {
    let resolveUpdate: (value: unknown) => void = () => {};
    updateMutate.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveUpdate = resolve;
        }),
    );
    const { onClose } = renderDialog();

    act(() => {
      fireEvent.click(screen.getByText('Perf Overview'));
    });
    act(() => {
      fireEvent.click(screen.getByText('c2'));
    });

    expect(updateMutate).toHaveBeenCalledTimes(1);
    expect(
      screen.getByRole('button', { name: 'New Collection…' }),
    ).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeDisabled();
    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
    expect(onClose).not.toHaveBeenCalled();

    await act(async () => resolveUpdate({}));
    expect(screen.getByText('Added to Perf Overview.')).toBeInTheDocument();
  });

  it('drops a save result after the dialog is reopened', async () => {
    let resolveUpdate: (value: unknown) => void = () => {};
    updateMutate.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveUpdate = resolve;
        }),
    );
    const { rerenderWith } = renderDialog();
    act(() => {
      fireEvent.click(screen.getByText('Perf Overview'));
    });

    rerenderWith({ open: false });
    rerenderWith({ open: true });
    await act(async () => resolveUpdate({}));

    expect(screen.queryByText(/Added to/)).not.toBeInTheDocument();
    expect(screen.getByText('Perf Overview')).toBeInTheDocument();
  });

  it('drops a save error after the dialog is reopened', async () => {
    let rejectUpdate: (reason: unknown) => void = () => {};
    updateMutate.mockImplementation(
      () =>
        new Promise((_, reject) => {
          rejectUpdate = reject;
        }),
    );
    const { rerenderWith } = renderDialog();
    act(() => {
      fireEvent.click(screen.getByText('Perf Overview'));
    });

    rerenderWith({ open: false });
    rerenderWith({ open: true });
    await act(async () => rejectUpdate(new Error('Too late')));

    expect(screen.queryByText('Too late')).not.toBeInTheDocument();
  });

  it('keeps the new-collection form stable across re-renders', () => {
    const { rerenderWith } = renderDialog();
    fireEvent.click(screen.getByRole('button', { name: 'New Collection…' }));
    const first = lastDialogProps().initialData;

    rerenderWith({});

    expect(lastDialogProps().initialData).toBe(first);
  });

  it('keeps the collection dialog open and busy while creating', async () => {
    let resolveCreate: (value: unknown) => void = () => {};
    createMutate.mockImplementation(
      () =>
        new Promise((resolve) => {
          resolveCreate = resolve;
        }),
    );
    renderDialog();
    fireEvent.click(screen.getByRole('button', { name: 'New Collection…' }));

    act(() => {
      void lastDialogProps().onSubmit({
        description: '',
        displayName: 'Fresh',
        tabs: [newTab],
      });
    });
    expect(lastDialogProps().isPending).toBe(true);
    act(() => lastDialogProps().onClose());
    expect(screen.getByTestId('collection-dialog')).toBeInTheDocument();

    await act(async () =>
      resolveCreate({
        response: DashboardCollection.fromPartial({
          name: 'dashboardCollections/new1',
          displayName: 'Fresh',
        }),
      }),
    );
    expect(screen.getByText('Added to Fresh.')).toBeInTheDocument();
  });
});
