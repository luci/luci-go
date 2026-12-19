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
import { act, fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter, useParams } from 'react-router';

import type { CollectionDialogProps } from '@/crystal_ball/components';
import { useTopBarConfig } from '@/crystal_ball/components/layout/top_bar_context';
import { COMMON_MESSAGES } from '@/crystal_ball/constants';
import { ToastProvider } from '@/crystal_ball/context';
import {
  getDashboardCollectionQueryKey,
  listDashboardCollectionsQueryKey,
  TypedDashboardCollectionOperation,
  useGetDashboardCollection,
  useUpdateDashboardCollection,
} from '@/crystal_ball/hooks/use_dashboard_collection_api';
import { useGetDashboardState } from '@/crystal_ball/hooks/use_dashboard_state_api';
import {
  COLLECTION_TAB_PARAM,
  CollectionPage,
} from '@/crystal_ball/pages/collection_page';
import type { DashboardViewProps } from '@/crystal_ball/pages/dashboard_page/dashboard_view';
import {
  createMockErrorResult,
  createMockMutationResult,
  createMockPendingResult,
  createMockQueryResult,
} from '@/crystal_ball/tests';
import { retryUnlessNotFoundOrForbidden } from '@/crystal_ball/utils';
import {
  DashboardCollection,
  DashboardCollectionTab,
  DashboardState,
  GetDashboardStateRequest,
  UpdateDashboardCollectionRequest,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

jest.mock('react-router', () => ({
  ...jest.requireActual('react-router'),
  useParams: jest.fn(),
}));

jest.mock('@/crystal_ball/hooks/use_dashboard_collection_api', () => ({
  ...jest.requireActual('@/crystal_ball/hooks/use_dashboard_collection_api'),
  useGetDashboardCollection: jest.fn(),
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

jest.mock('@/crystal_ball/hooks/use_dashboard_state_api', () => ({
  useGetDashboardState: jest.fn(),
}));

jest.mock('@/crystal_ball/components/layout/top_bar_context', () => ({
  useTopBarConfig: jest.fn(),
}));

const mockSetSearchParams = jest.fn();
let mockSearchParams = new URLSearchParams();
jest.mock('@/generic_libs/hooks/synced_search_params', () => ({
  ...jest.requireActual('@/generic_libs/hooks/synced_search_params'),
  useSyncedSearchParams: () => [mockSearchParams, mockSetSearchParams],
}));

const mockDashboardView = jest.fn();
jest.mock('@/crystal_ball/pages/dashboard_page/dashboard_view', () => ({
  DashboardView: (props: DashboardViewProps) => {
    mockDashboardView(props);
    return (
      <div data-testid="dashboard-view">
        {props.embedding?.breadcrumb}
        {props.embedding?.tabStrip}
      </div>
    );
  },
}));

const PENDING: { readonly isPending: true } = { isPending: true };

const collection = DashboardCollection.fromPartial({
  name: 'dashboardCollections/col1',
  displayName: 'Perf Overview',
  description: 'Key perf dashboards',
  etag: 'etag-1',
  collectionContent: {
    tabs: [
      { dashboardState: 'dashboardStates/d1', displayName: 'Boot' },
      { dashboardState: 'dashboardStates/d2', displayName: '' },
      { dashboardState: 'dashboardStates/d3', displayName: '' },
      { dashboardState: 'dashboardStates/d4', displayName: 'Gone' },
    ],
  },
});

const dashboardStateResults: Record<
  string,
  () => UseQueryResult<DashboardState | undefined>
> = {
  'dashboardStates/d2': () =>
    createMockQueryResult(
      DashboardState.fromPartial({
        name: 'dashboardStates/d2',
        displayName: 'Memory',
      }),
    ),
  'dashboardStates/d4': () =>
    createMockErrorResult(
      Object.assign(new Error('Permission denied'), { status: 403 }),
    ),
  'dashboardStates/deleted': () =>
    createMockQueryResult(
      DashboardState.fromPartial({
        name: 'dashboardStates/deleted',
        displayName: 'Old',
        deleteTime: '2026-12-01T00:00:00Z',
      }),
    ),
  'dashboardStates/flaky': () =>
    createMockErrorResult(
      Object.assign(new Error('Unavailable'), { status: 503 }),
    ),
};

function lastDashboardViewProps(): DashboardViewProps {
  return mockDashboardView.mock.calls.slice(-1)[0][0];
}

function lastSearchParamsUpdate(): {
  params: URLSearchParams;
  options: unknown;
} {
  const [updater, options] = mockSetSearchParams.mock.calls.slice(-1)[0];
  return { params: updater(mockSearchParams), options };
}

function lastDialogProps(): CollectionDialogProps {
  return mockCollectionDialog.mock.calls.slice(-1)[0][0];
}

function renderPage() {
  return render(
    <MemoryRouter>
      <ToastProvider>
        <CollectionPage />
      </ToastProvider>
    </MemoryRouter>,
  );
}

describe('<CollectionPage />', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    mockSearchParams = new URLSearchParams();
    jest.mocked(useParams).mockReturnValue({ collectionId: 'col1' });
    jest
      .mocked(useUpdateDashboardCollection)
      .mockReturnValue(createMockMutationResult({ mutateAsync: jest.fn() }));
    jest
      .mocked(useGetDashboardState)
      .mockImplementation(
        (request: GetDashboardStateRequest) =>
          dashboardStateResults[request.name]?.() ??
          createMockPendingResult<DashboardState | undefined>(),
      );
  });

  it('requests the collection named by the route', () => {
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockPendingResult());
    renderPage();
    expect(useGetDashboardCollection).toHaveBeenCalledWith(
      { name: 'dashboardCollections/col1' },
      {
        enabled: true,
        refetchOnReconnect: false,
        refetchOnWindowFocus: false,
        retry: retryUnlessNotFoundOrForbidden,
      },
    );
  });

  it('shows a spinner while the collection loads', () => {
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockPendingResult());
    renderPage();
    expect(screen.getByRole('progressbar')).toBeInTheDocument();
    expect(useTopBarConfig).toHaveBeenLastCalledWith(COMMON_MESSAGES.LOADING);
  });

  it('shows the error when the collection fails to load', () => {
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockErrorResult(new Error('Not allowed')));
    renderPage();
    expect(
      screen.getByText(
        `${COMMON_MESSAGES.FAILED_TO_LOAD_COLLECTION}Not allowed`,
      ),
    ).toBeInTheDocument();
    expect(useTopBarConfig).toHaveBeenLastCalledWith('col1');
  });

  it('shows not found when the collection is missing', () => {
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(undefined));
    renderPage();
    expect(
      screen.getByText(COMMON_MESSAGES.COLLECTION_NOT_FOUND),
    ).toBeInTheDocument();
  });

  it('shows an empty state when the collection has no tabs', () => {
    jest.mocked(useGetDashboardCollection).mockReturnValue(
      createMockQueryResult(
        DashboardCollection.fromPartial({
          name: 'dashboardCollections/col1',
          displayName: 'Empty One',
          collectionContent: { tabs: [] },
        }),
      ),
    );
    renderPage();
    expect(
      screen.getByText(COMMON_MESSAGES.COLLECTION_EMPTY),
    ).toBeInTheDocument();
    expect(mockDashboardView).not.toHaveBeenCalled();
    expect(mockSetSearchParams).not.toHaveBeenCalled();
    const title = jest.mocked(useTopBarConfig).mock.calls.slice(-1)[0][0];
    render(<>{title}</>);
    expect(screen.getByText('Empty One')).toBeInTheDocument();
  });

  it('shows the first tab and records it in the URL when no tab is set', () => {
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();

    expect(lastDashboardViewProps().dashboardId).toBe('d1');
    const { params, options } = lastSearchParamsUpdate();
    expect(params.get(COLLECTION_TAB_PARAM)).toBe('d1');
    expect(options).toEqual({ replace: true });
  });

  it('shows the tab named by ?tab= without rewriting the URL', () => {
    mockSearchParams = new URLSearchParams('tab=d2');
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();

    expect(lastDashboardViewProps().dashboardId).toBe('d2');
    expect(mockSetSearchParams).not.toHaveBeenCalled();
  });

  it('falls back to the first tab when ?tab= is not in the collection', () => {
    mockSearchParams = new URLSearchParams('tab=unknown');
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();

    expect(lastDashboardViewProps().dashboardId).toBe('d1');
    expect(lastSearchParamsUpdate().params.get(COLLECTION_TAB_PARAM)).toBe(
      'd1',
    );
  });

  it('labels tabs by tab name, then dashboard title, then dashboard ID', () => {
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();

    const tabs = screen.getAllByRole('tab');
    expect(tabs.map((t) => t.textContent)).toEqual([
      'Boot',
      'Memory',
      'd3',
      'Gone',
    ]);
    expect(tabs[0]).toHaveAttribute('aria-selected', 'true');
  });

  it('crosses out tabs whose dashboard cannot be loaded', () => {
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();

    expect(screen.getByText('Gone')).toHaveStyle({
      textDecoration: 'line-through',
    });
    // The tab keeps its own name; the reason is its description.
    expect(
      screen.getByRole('tab', { name: 'Gone' }),
    ).toHaveAccessibleDescription(COMMON_MESSAGES.COLLECTION_TAB_UNAVAILABLE);
    expect(screen.getByText('Boot')).not.toHaveStyle({
      textDecoration: 'line-through',
    });
  });

  it('updates ?tab= when another tab is clicked', () => {
    mockSearchParams = new URLSearchParams('tab=d1');
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();

    fireEvent.click(screen.getByRole('tab', { name: 'Memory' }));

    const { params, options } = lastSearchParamsUpdate();
    expect(params.get(COLLECTION_TAB_PARAM)).toBe('d2');
    expect(options).toEqual({ replace: false });
  });

  it('links the breadcrumb to the collection and passes a fallback title', () => {
    mockSearchParams = new URLSearchParams('tab=d3');
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();

    expect(screen.getByRole('link', { name: 'Perf Overview' })).toHaveAttribute(
      'href',
      '/ui/crystal-ball/collections/col1?tab=d1',
    );
    expect(lastDashboardViewProps().embedding?.fallbackTitle).toBe('d3');
  });

  it('uses the tab name as the fallback title when set', () => {
    mockSearchParams = new URLSearchParams('tab=d1');
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();

    expect(lastDashboardViewProps().embedding?.fallbackTitle).toBe('Boot');
  });

  it('describes the breadcrumb with the collection description', () => {
    mockSearchParams = new URLSearchParams('tab=d1');
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();

    expect(
      screen.getByRole('link', { name: 'Perf Overview' }),
    ).toHaveAccessibleDescription('Key perf dashboards');
  });

  it('uses the collection ID as the title when it has no display name', () => {
    mockSearchParams = new URLSearchParams('tab=d1');
    jest.mocked(useGetDashboardCollection).mockReturnValue(
      createMockQueryResult(
        DashboardCollection.fromPartial({
          ...collection,
          displayName: '',
        }),
      ),
    );
    renderPage();

    expect(screen.getByRole('link', { name: 'col1' })).toBeInTheDocument();
  });

  it('shows not found when the collection lookup returns 404', () => {
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(
        createMockErrorResult(
          Object.assign(new Error('Not found'), { status: 404 }),
        ),
      );
    renderPage();
    expect(
      screen.getByText(COMMON_MESSAGES.COLLECTION_NOT_FOUND),
    ).toBeInTheDocument();
    expect(
      screen.queryByText(/Failed to load collection/),
    ).not.toBeInTheDocument();
  });

  it('shows a deleted state for a soft-deleted collection', () => {
    jest.mocked(useGetDashboardCollection).mockReturnValue(
      createMockQueryResult(
        DashboardCollection.fromPartial({
          ...collection,
          deleteTime: '2026-12-01T00:00:00Z',
        }),
      ),
    );
    renderPage();
    expect(
      screen.getByText(COMMON_MESSAGES.COLLECTION_DELETED),
    ).toBeInTheDocument();
    expect(mockDashboardView).not.toHaveBeenCalled();
    expect(mockSetSearchParams).not.toHaveBeenCalled();
  });

  it('crosses out tabs whose dashboard was soft-deleted', () => {
    jest.mocked(useGetDashboardCollection).mockReturnValue(
      createMockQueryResult(
        DashboardCollection.fromPartial({
          name: 'dashboardCollections/col1',
          collectionContent: {
            tabs: [
              { dashboardState: 'dashboardStates/d1', displayName: 'Boot' },
              { dashboardState: 'dashboardStates/deleted' },
            ],
          },
        }),
      ),
    );
    renderPage();
    expect(screen.getByText('Old')).toHaveStyle({
      textDecoration: 'line-through',
    });
  });

  it('flags tabs that failed to load without crossing them out', () => {
    jest.mocked(useGetDashboardCollection).mockReturnValue(
      createMockQueryResult(
        DashboardCollection.fromPartial({
          name: 'dashboardCollections/col1',
          collectionContent: {
            tabs: [
              { dashboardState: 'dashboardStates/d1', displayName: 'Boot' },
              { dashboardState: 'dashboardStates/flaky', displayName: 'Flaky' },
            ],
          },
        }),
      ),
    );
    renderPage();
    expect(screen.getByText('Flaky')).not.toHaveStyle({
      textDecoration: 'line-through',
    });
    expect(
      screen.getByRole('tab', { name: 'Flaky' }),
    ).toHaveAccessibleDescription(COMMON_MESSAGES.COLLECTION_TAB_LOAD_FAILED);
  });

  it('opens the editor from the tab strip', () => {
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();
    expect(screen.queryByTestId('collection-dialog')).not.toBeInTheDocument();

    fireEvent.click(
      screen.getByRole('button', { name: COMMON_MESSAGES.EDIT_COLLECTION }),
    );

    expect(screen.getByTestId('collection-dialog')).toBeInTheDocument();
    expect(lastDialogProps().initialData).toBe(collection);
    expect(lastDialogProps().errorMsg).toBe('');
  });

  it('opens the editor from the empty state', () => {
    jest.mocked(useGetDashboardCollection).mockReturnValue(
      createMockQueryResult(
        DashboardCollection.fromPartial({
          name: 'dashboardCollections/col1',
          collectionContent: { tabs: [] },
        }),
      ),
    );
    renderPage();

    fireEvent.click(
      screen.getByRole('button', { name: COMMON_MESSAGES.EDIT_COLLECTION }),
    );

    expect(screen.getByTestId('collection-dialog')).toBeInTheDocument();
  });

  it('saves edits with the etag, caches the result, and closes the editor', async () => {
    const saved = DashboardCollection.fromPartial({
      ...collection,
      displayName: 'New Name',
      etag: 'etag-2',
    });
    const mutateAsync = jest.fn().mockResolvedValue({ response: saved });
    jest
      .mocked(useUpdateDashboardCollection)
      .mockReturnValue(createMockMutationResult({ mutateAsync }));
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();
    fireEvent.click(
      screen.getByRole('button', { name: COMMON_MESSAGES.EDIT_COLLECTION }),
    );

    const tabs = [
      DashboardCollectionTab.fromPartial({
        dashboardState: 'dashboardStates/d2',
        displayName: 'Mem',
      }),
    ];
    await act(() =>
      lastDialogProps().onSubmit({
        description: 'New description',
        displayName: 'New Name',
        tabs,
      }),
    );

    expect(mutateAsync).toHaveBeenCalledWith(
      UpdateDashboardCollectionRequest.fromPartial({
        dashboardCollection: {
          ...collection,
          collectionContent: { tabs },
          description: 'New description',
          displayName: 'New Name',
          etag: 'etag-1',
        },
        updateMask: ['displayName', 'description', 'collectionContent'],
      }),
    );
    expect(mockSetQueriesData).toHaveBeenCalledWith(
      { queryKey: getDashboardCollectionQueryKey('dashboardCollections/col1') },
      saved,
    );
    expect(mockInvalidateQueries).toHaveBeenCalledWith({
      queryKey: listDashboardCollectionsQueryKey(),
    });
    expect(mockInvalidateQueries).not.toHaveBeenCalledWith({
      queryKey: getDashboardCollectionQueryKey('dashboardCollections/col1'),
    });
    expect(screen.queryByTestId('collection-dialog')).not.toBeInTheDocument();
    expect(screen.getByText('Collection saved')).toBeInTheDocument();
  });

  it('refetches the collection when the save returns no result', async () => {
    jest.mocked(useUpdateDashboardCollection).mockReturnValue(
      createMockMutationResult({
        mutateAsync: jest.fn().mockResolvedValue({}),
      }),
    );
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();
    fireEvent.click(
      screen.getByRole('button', { name: COMMON_MESSAGES.EDIT_COLLECTION }),
    );

    await act(() =>
      lastDialogProps().onSubmit({
        description: '',
        displayName: 'X',
        tabs: [],
      }),
    );

    expect(mockSetQueriesData).not.toHaveBeenCalled();
    expect(mockInvalidateQueries).toHaveBeenCalledWith({
      queryKey: getDashboardCollectionQueryKey('dashboardCollections/col1'),
    });
  });

  it('clears a previous save error when retrying or reopening', async () => {
    let resolveSave: (value: unknown) => void = () => {};
    const mutateAsync = jest
      .fn()
      .mockRejectedValueOnce(new Error('Etag mismatch'))
      .mockImplementationOnce(
        () =>
          new Promise((resolve) => {
            resolveSave = resolve;
          }),
      );
    jest
      .mocked(useUpdateDashboardCollection)
      .mockReturnValue(createMockMutationResult({ mutateAsync }));
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();
    const editButton = screen.getByRole('button', {
      name: COMMON_MESSAGES.EDIT_COLLECTION,
    });
    fireEvent.click(editButton);
    const form = { description: '', displayName: 'X', tabs: [] };

    await act(() => lastDialogProps().onSubmit(form));
    expect(lastDialogProps().errorMsg).toBe('Etag mismatch');

    act(() => {
      void lastDialogProps().onSubmit(form);
    });
    expect(lastDialogProps().errorMsg).toBe('');
    await act(async () => resolveSave({}));

    mutateAsync.mockRejectedValueOnce(new Error('Denied'));
    fireEvent.click(editButton);
    await act(() => lastDialogProps().onSubmit(form));
    expect(lastDialogProps().errorMsg).toBe('Denied');
    act(() => lastDialogProps().onClose());
    fireEvent.click(editButton);
    expect(lastDialogProps().errorMsg).toBe('');
  });

  it('passes the saving state to the editor and keeps it open meanwhile', () => {
    jest
      .mocked(useUpdateDashboardCollection)
      .mockReturnValue(
        Object.assign(
          createMockMutationResult<
            TypedDashboardCollectionOperation,
            UpdateDashboardCollectionRequest
          >({ mutateAsync: jest.fn() }),
          PENDING,
        ),
      );
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();
    fireEvent.click(
      screen.getByRole('button', { name: COMMON_MESSAGES.EDIT_COLLECTION }),
    );

    expect(lastDialogProps().isPending).toBe(true);
    act(() => lastDialogProps().onClose());
    expect(screen.getByTestId('collection-dialog')).toBeInTheDocument();
  });

  it('clears ?tab= once the collection has no tabs', () => {
    mockSearchParams = new URLSearchParams('tab=d1');
    jest.mocked(useGetDashboardCollection).mockReturnValue(
      createMockQueryResult(
        DashboardCollection.fromPartial({
          name: 'dashboardCollections/col1',
          collectionContent: { tabs: [] },
        }),
      ),
    );
    renderPage();

    const { params, options } = lastSearchParamsUpdate();
    expect(params.has(COLLECTION_TAB_PARAM)).toBe(false);
    expect(options).toEqual({ replace: true });
  });

  it('keeps ?tab= while the collection is loading', () => {
    mockSearchParams = new URLSearchParams('tab=d1');
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockPendingResult());
    renderPage();
    expect(mockSetSearchParams).not.toHaveBeenCalled();
  });

  it('keeps the editor open with the error when saving fails', async () => {
    const mutateAsync = jest
      .fn()
      .mockRejectedValue(new Error('Only the owner can edit'));
    jest
      .mocked(useUpdateDashboardCollection)
      .mockReturnValue(createMockMutationResult({ mutateAsync }));
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();
    fireEvent.click(
      screen.getByRole('button', { name: COMMON_MESSAGES.EDIT_COLLECTION }),
    );

    await act(() =>
      lastDialogProps().onSubmit({
        description: '',
        displayName: 'X',
        tabs: [],
      }),
    );

    expect(screen.getByTestId('collection-dialog')).toBeInTheDocument();
    expect(lastDialogProps().errorMsg).toBe('Only the owner can edit');
    expect(mockInvalidateQueries).not.toHaveBeenCalled();
  });

  it('closes the editor when the dialog is dismissed', () => {
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();
    fireEvent.click(
      screen.getByRole('button', { name: COMMON_MESSAGES.EDIT_COLLECTION }),
    );

    act(() => lastDialogProps().onClose());

    expect(screen.queryByTestId('collection-dialog')).not.toBeInTheDocument();
  });

  it('treats an invalid collection ID as not found without querying', () => {
    jest.mocked(useParams).mockReturnValue({
      collectionId: '../dashboardStates/d1',
    });
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(undefined));
    renderPage();

    expect(useGetDashboardCollection).toHaveBeenCalledWith(
      { name: 'dashboardCollections/../dashboardStates/d1' },
      expect.objectContaining({ enabled: false }),
    );
    expect(
      screen.getByText(COMMON_MESSAGES.COLLECTION_NOT_FOUND),
    ).toBeInTheDocument();
  });

  it('does not retry tab lookups that are forbidden or missing', () => {
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();
    expect(useGetDashboardState).toHaveBeenCalledWith(
      { name: 'dashboardStates/d1' },
      { enabled: true, retry: retryUnlessNotFoundOrForbidden },
    );
  });

  it('keeps the dashboard when a background refetch fails', () => {
    mockSearchParams = new URLSearchParams('tab=d1');
    jest.mocked(useGetDashboardCollection).mockReturnValue(
      Object.assign(createMockQueryResult(collection), {
        error: new Error('Unavailable'),
      }),
    );
    renderPage();
    expect(screen.getByTestId('dashboard-view')).toBeInTheDocument();
    expect(
      screen.queryByText(/Failed to load collection/),
    ).not.toBeInTheDocument();
  });

  it('shows not found when a refetch returns 404', () => {
    jest.mocked(useGetDashboardCollection).mockReturnValue(
      Object.assign(createMockQueryResult(collection), {
        error: Object.assign(new Error('Gone'), { status: 404 }),
      }),
    );
    renderPage();
    expect(
      screen.getByText(COMMON_MESSAGES.COLLECTION_NOT_FOUND),
    ).toBeInTheDocument();
    expect(mockSetSearchParams).not.toHaveBeenCalled();
  });

  it('tells DashboardView which navigations keep the current tab', () => {
    mockSearchParams = new URLSearchParams('tab=d1');
    jest
      .mocked(useGetDashboardCollection)
      .mockReturnValue(createMockQueryResult(collection));
    renderPage();
    const isSame = lastDashboardViewProps().embedding?.isSameDashboard;
    const at = (pathname: string, search: string) => ({
      hash: '',
      key: 'k',
      pathname,
      search,
      state: null,
    });
    const path = '/ui/crystal-ball/collections/col1';

    expect(isSame?.(at(path, '?tab=d1'))).toBe(true);
    expect(isSame?.(at(path, ''))).toBe(true);
    expect(isSame?.(at(path, '?tab=unknown'))).toBe(true);
    expect(isSame?.(at(path, '?tab=d2'))).toBe(false);
    expect(isSame?.(at('/ui/crystal-ball/collections/col9', '?tab=d1'))).toBe(
      false,
    );
    // The router also matches a trailing slash and other casing.
    expect(isSame?.(at(`${path}/`, '?tab=d1'))).toBe(true);
    expect(isSame?.(at('/ui/crystal-ball/Collections/col1', '?tab=d1'))).toBe(
      true,
    );
    expect(isSame?.(at('/ui/crystal-ball/dashboards/d1', ''))).toBe(false);
  });
});
