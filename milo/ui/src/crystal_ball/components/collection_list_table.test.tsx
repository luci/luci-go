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

import { fireEvent, render, screen, waitFor } from '@testing-library/react';

import {
  CollectionListTable,
  CollectionListTableProps,
} from '@/crystal_ball/components/collection_list_table';
import { ToastProvider } from '@/crystal_ball/context';
import {
  getDashboardCollectionQueryKey,
  listDashboardCollectionsQueryKey,
  TypedDashboardCollectionOperation,
  useDeleteDashboardCollection,
  useListDashboardCollectionsInfinite,
  useUndeleteDashboardCollection,
} from '@/crystal_ball/hooks/use_dashboard_collection_api';
import {
  createMockInfiniteQueryResult,
  createMockMutationResult,
} from '@/crystal_ball/tests';
import {
  DashboardCollection,
  DeleteDashboardCollectionRequest,
  ListDashboardCollectionsResponse,
  UndeleteDashboardCollectionRequest,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

jest.mock('@/crystal_ball/hooks/use_dashboard_collection_api', () => ({
  ...jest.requireActual('@/crystal_ball/hooks/use_dashboard_collection_api'),
  useDeleteDashboardCollection: jest.fn(),
  useListDashboardCollectionsInfinite: jest.fn(),
  useUndeleteDashboardCollection: jest.fn(),
}));

const mockInvalidateQueries = jest.fn();
jest.mock('@tanstack/react-query', () => ({
  ...jest.requireActual('@tanstack/react-query'),
  useQueryClient: () => ({ invalidateQueries: mockInvalidateQueries }),
}));

const collections = [
  DashboardCollection.fromPartial({
    name: 'dashboardCollections/c1',
    displayName: 'Perf Overview',
    description: 'Key dashboards',
    etag: 'etag-1',
    publiclyViewable: true,
    updateTime: '2026-12-01T00:00:00Z',
    collectionContent: {
      tabs: [
        { dashboardState: 'dashboardStates/d1' },
        { dashboardState: 'dashboardStates/d2' },
      ],
    },
  }),
  DashboardCollection.fromPartial({
    name: 'dashboardCollections/c2',
    displayName: '',
    etag: 'etag-2',
    publiclyViewable: false,
    deleteTime: '2026-12-02T00:00:00Z',
  }),
];

function listResult(items: readonly DashboardCollection[] = collections) {
  return createMockInfiniteQueryResult<ListDashboardCollectionsResponse>({
    pageParams: [''],
    pages: [
      ListDashboardCollectionsResponse.fromPartial({
        dashboardCollections: [...items],
      }),
    ],
  });
}

interface ListOverrides {
  readonly error?: Error;
  readonly fetchNextPage?: jest.Mock;
  readonly hasNextPage?: boolean;
  readonly isError?: boolean;
  readonly isFetching?: boolean;
  readonly items?: readonly DashboardCollection[];
}

function mockList({ items, ...overrides }: ListOverrides = {}) {
  jest
    .mocked(useListDashboardCollectionsInfinite)
    .mockReturnValue(Object.assign(listResult(items), overrides));
}

// Toasts are rendered by ToastProvider, which the layout provides in the app.
function renderTable(props: CollectionListTableProps) {
  return render(
    <ToastProvider>
      <CollectionListTable {...props} />
    </ToastProvider>,
  );
}

async function clickRowAction(rowIndex: number, label: string) {
  fireEvent.click(
    screen.getAllByRole('button', { name: /Row Actions/i })[rowIndex],
  );
  fireEvent.click(await screen.findByText(label));
}

describe('<CollectionListTable />', () => {
  let deleteMutate: jest.Mock;
  let undeleteMutate: jest.Mock;

  beforeEach(() => {
    jest.clearAllMocks();
    deleteMutate = jest.fn().mockResolvedValue({});
    undeleteMutate = jest.fn().mockResolvedValue({});
    jest
      .mocked(useDeleteDashboardCollection)
      .mockReturnValue(createMockMutationResult({ mutateAsync: deleteMutate }));
    jest
      .mocked(useUndeleteDashboardCollection)
      .mockReturnValue(
        createMockMutationResult({ mutateAsync: undeleteMutate }),
      );
    mockList();
  });

  it('lists active collections with their details', () => {
    renderTable({ tab: 'active' });

    expect(useListDashboardCollectionsInfinite).toHaveBeenLastCalledWith({
      filter: '',
      pageSize: 20,
      showDeleted: false,
    });
    expect(screen.getByText('Perf Overview')).toBeInTheDocument();
    expect(screen.getByText('Key dashboards')).toBeInTheDocument();
    expect(screen.getByText('c2')).toBeInTheDocument();
    expect(screen.getByText('2')).toBeInTheDocument();
    expect(screen.getByText('0')).toBeInTheDocument();
    expect(screen.getByText('Public')).toBeInTheDocument();
    expect(screen.getByText('Private')).toBeInTheDocument();
    expect(screen.getByText('Last Modified')).toBeInTheDocument();
  });

  it('counts no dashboards when raw API JSON omits the tab list', () => {
    // gapi returns proto3 JSON as-is, so an empty `tabs` list is absent.
    const raw: DashboardCollection = JSON.parse(
      '{"name":"dashboardCollections/col9","displayName":"Empty","collectionContent":{}}',
    );
    mockList({ items: [raw] });
    renderTable({ tab: 'active' });
    expect(screen.getByText('Empty')).toBeInTheDocument();
    expect(screen.getByText('0')).toBeInTheDocument();
  });

  it('lists deleted collections with a purge warning', () => {
    renderTable({ tab: 'deleted' });
    expect(useListDashboardCollectionsInfinite).toHaveBeenLastCalledWith(
      expect.objectContaining({ showDeleted: true }),
    );
    expect(screen.getByText(/permanently purged after 30 days/)).toBeVisible();
    expect(screen.getByText('Deleted')).toBeInTheDocument();
  });

  it('opens active collections on click', () => {
    const onCollectionClick = jest.fn();
    renderTable({ onCollectionClick, tab: 'active' });
    fireEvent.click(screen.getByText('Perf Overview'));
    expect(onCollectionClick).toHaveBeenCalledWith(collections[0]);
  });

  it('does not open deleted collections on click', () => {
    const onCollectionClick = jest.fn();
    renderTable({ onCollectionClick, tab: 'deleted' });
    fireEvent.click(screen.getByText('Perf Overview'));
    expect(onCollectionClick).not.toHaveBeenCalled();
  });

  it('filters by display name, quoting the search text', async () => {
    renderTable({ tab: 'active' });
    fireEvent.change(screen.getByPlaceholderText('Search collections...'), {
      target: { value: 'a"b\\c' },
    });
    await waitFor(() => {
      expect(useListDashboardCollectionsInfinite).toHaveBeenLastCalledWith(
        expect.objectContaining({
          filter: String.raw`display_name : "*a\"b\\c*"`,
        }),
      );
    });
  });

  it('loads more pages', () => {
    const fetchNextPage = jest.fn();
    mockList({ fetchNextPage, hasNextPage: true });
    renderTable({ tab: 'active' });
    fireEvent.click(screen.getByRole('button', { name: 'Load More' }));
    expect(fetchNextPage).toHaveBeenCalled();
  });

  it('shows a loading label while fetching more', () => {
    mockList({ hasNextPage: true, isFetching: true });
    renderTable({ tab: 'active' });
    expect(screen.getByRole('button', { name: 'Loading...' })).toBeDisabled();
  });

  it('shows list errors and an empty state', () => {
    mockList({ error: new Error('Boom'), isError: true, items: [] });
    const { unmount } = renderTable({ tab: 'active' });
    expect(screen.getByText('Boom')).toBeInTheDocument();
    unmount();

    mockList({ items: [] });
    renderTable({ tab: 'active' });
    expect(screen.getByText('No collections to display')).toBeInTheDocument();
  });

  it('shows a list error next to rows that are already loaded', () => {
    // For example, when loading another page fails.
    mockList({ error: new Error('Boom'), isError: true });
    renderTable({ tab: 'active' });
    expect(screen.getByRole('alert')).toHaveTextContent('Boom');
    expect(screen.getByText('Perf Overview')).toBeInTheDocument();
  });

  it('deletes a collection after confirmation', async () => {
    renderTable({ tab: 'active' });
    await clickRowAction(0, 'Delete Collection');
    expect(screen.getByText(/Its dashboards aren't deleted/)).toBeVisible();
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));

    await waitFor(() => {
      expect(screen.getByText('Collection deleted')).toBeVisible();
    });
    expect(deleteMutate).toHaveBeenCalledWith(
      DeleteDashboardCollectionRequest.fromPartial({
        etag: 'etag-1',
        name: 'dashboardCollections/c1',
      }),
    );
    expect(mockInvalidateQueries).toHaveBeenCalledWith({
      queryKey: listDashboardCollectionsQueryKey(),
    });
    expect(mockInvalidateQueries).toHaveBeenCalledWith({
      queryKey: getDashboardCollectionQueryKey('dashboardCollections/c1'),
      refetchType: 'all',
    });
  });

  it('reports delete failures', async () => {
    deleteMutate.mockRejectedValue(new Error('Not owner'));
    renderTable({ tab: 'active' });
    await clickRowAction(0, 'Delete Collection');
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    expect(await screen.findByText('Not owner')).toBeVisible();
  });

  it('cancels a delete', async () => {
    renderTable({ tab: 'active' });
    await clickRowAction(1, 'Delete Collection');
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
    );
    expect(deleteMutate).not.toHaveBeenCalled();
  });

  it('sends one delete when Delete is clicked twice', async () => {
    renderTable({ tab: 'active' });
    await clickRowAction(0, 'Delete Collection');
    const confirm = screen.getByRole('button', { name: 'Delete' });
    fireEvent.click(confirm);
    fireEvent.click(confirm);

    await waitFor(() => {
      expect(screen.getByText('Collection deleted')).toBeVisible();
    });
    expect(deleteMutate).toHaveBeenCalledTimes(1);
  });

  it('keeps the confirmation open while a delete is in flight', async () => {
    let finish: (value: object) => void = () => {};
    deleteMutate.mockReturnValue(
      new Promise<object>((resolve) => {
        finish = resolve;
      }),
    );
    renderTable({ tab: 'active' });
    await clickRowAction(0, 'Delete Collection');
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(screen.getByRole('dialog')).toBeInTheDocument();

    finish({});
    await waitFor(() =>
      expect(screen.queryByRole('dialog')).not.toBeInTheDocument(),
    );
  });

  it('reloads the list when a delete fails on a stale etag', async () => {
    deleteMutate.mockRejectedValue(
      Object.assign(new Error('Etag mismatch'), { status: 409 }),
    );
    renderTable({ tab: 'active' });
    await clickRowAction(0, 'Delete Collection');
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));

    expect(await screen.findByText('Etag mismatch')).toBeVisible();
    expect(mockInvalidateQueries).toHaveBeenCalledWith({
      queryKey: listDashboardCollectionsQueryKey(),
    });
  });

  it('does not reload the list for other delete failures', async () => {
    deleteMutate.mockRejectedValue(new Error('Not owner'));
    renderTable({ tab: 'active' });
    await clickRowAction(0, 'Delete Collection');
    fireEvent.click(screen.getByRole('button', { name: 'Delete' }));

    expect(await screen.findByText('Not owner')).toBeVisible();
    expect(mockInvalidateQueries).not.toHaveBeenCalled();
  });

  it('shows the delete in progress', async () => {
    const pending: { readonly isPending: true } = { isPending: true };
    jest
      .mocked(useDeleteDashboardCollection)
      .mockReturnValue(
        Object.assign(
          createMockMutationResult<
            TypedDashboardCollectionOperation,
            DeleteDashboardCollectionRequest
          >({ mutateAsync: deleteMutate }),
          pending,
        ),
      );
    renderTable({ tab: 'active' });
    await clickRowAction(0, 'Delete Collection');
    expect(screen.getByRole('button', { name: 'Deleting...' })).toBeDisabled();
  });

  it('restores a deleted collection', async () => {
    renderTable({ tab: 'deleted' });
    await clickRowAction(1, 'Restore Collection');

    await waitFor(() => {
      expect(screen.getByText('Collection restored')).toBeVisible();
    });
    expect(undeleteMutate).toHaveBeenCalledWith(
      UndeleteDashboardCollectionRequest.fromPartial({
        etag: 'etag-2',
        name: 'dashboardCollections/c2',
      }),
    );
  });

  it('reports restore failures', async () => {
    undeleteMutate.mockRejectedValue(new Error('Purged'));
    renderTable({ tab: 'deleted' });
    await clickRowAction(1, 'Restore Collection');
    expect(await screen.findByText('Purged')).toBeVisible();
    expect(mockInvalidateQueries).not.toHaveBeenCalled();
  });

  it('reloads the list when a restore fails because the collection is gone', async () => {
    undeleteMutate.mockRejectedValue(
      Object.assign(new Error('Purged'), { status: 404 }),
    );
    renderTable({ tab: 'deleted' });
    await clickRowAction(1, 'Restore Collection');

    expect(await screen.findByText('Purged')).toBeVisible();
    expect(mockInvalidateQueries).toHaveBeenCalledWith({
      queryKey: listDashboardCollectionsQueryKey(),
    });
  });

  it('sends one restore while another is in flight', async () => {
    let finish: (value: object) => void = () => {};
    undeleteMutate.mockReturnValue(
      new Promise<object>((resolve) => {
        finish = resolve;
      }),
    );
    renderTable({ tab: 'deleted' });
    await clickRowAction(1, 'Restore Collection');
    await clickRowAction(0, 'Restore Collection');
    expect(undeleteMutate).toHaveBeenCalledTimes(1);

    finish({});
    await waitFor(() => {
      expect(screen.getByText('Collection restored')).toBeVisible();
    });
  });

  it('keeps the result toast when the table unmounts mid-restore', async () => {
    let finish: (value: object) => void = () => {};
    undeleteMutate.mockReturnValue(
      new Promise<object>((resolve) => {
        finish = resolve;
      }),
    );
    // As on the landing page, where switching tabs remounts the table.
    const { rerender } = render(
      <ToastProvider>
        <CollectionListTable key="deleted" tab="deleted" />
      </ToastProvider>,
    );
    await clickRowAction(1, 'Restore Collection');
    rerender(
      <ToastProvider>
        <CollectionListTable key="active" tab="active" />
      </ToastProvider>,
    );

    finish({});
    await waitFor(() => {
      expect(screen.getByText('Collection restored')).toBeVisible();
    });
  });
});
