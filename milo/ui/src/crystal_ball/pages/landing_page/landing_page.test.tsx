// Copyright 2025 The LUCI Authors.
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

import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from '@testing-library/react';

import type {
  CollectionDialogProps,
  CollectionListTableProps,
} from '@/crystal_ball/components';
import { TopBar } from '@/crystal_ball/components/layout/top_bar';
import { TopBarProvider } from '@/crystal_ball/components/layout/top_bar_provider';
import { COMMON_MESSAGES } from '@/crystal_ball/constants';
import {
  useCreateDashboardWorkflow,
  useDeleteDashboardState,
  useGenerateDashboardWorkflow,
  useListDashboardStatesInfinite,
  useSuggestMeasurementFilterValues,
  useUndeleteDashboardState,
  useStarDashboardState,
  useUnstarDashboardState,
} from '@/crystal_ball/hooks';
import { useCreateDashboardCollection } from '@/crystal_ball/hooks/use_dashboard_collection_api';
import { LandingPage } from '@/crystal_ball/pages/landing_page';
import { CRYSTAL_BALL_ROUTES } from '@/crystal_ball/routes';
import {
  createMockInfiniteQueryResult,
  createMockMutationResult,
  createMockQueryResult,
} from '@/crystal_ball/tests';
import {
  CreateDashboardCollectionRequest,
  DashboardCollection,
  DashboardCollectionTab,
  DashboardState,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

jest.mock('@/crystal_ball/hooks', () => ({
  useCreateDashboardState: jest.fn(),
  useCreateDashboardWorkflow: jest.fn(),
  useDeleteDashboardState: jest.fn(),
  useGenerateDashboardWorkflow: jest.fn(),
  useListDashboardStatesInfinite: jest.fn(),
  useSuggestMeasurementFilterValues: jest.fn(),
  useUndeleteDashboardState: jest.fn(),
  useStarDashboardState: jest.fn(),
  useUnstarDashboardState: jest.fn(),
}));

jest.mock('@/crystal_ball/hooks/use_dashboard_collection_api', () => ({
  ...jest.requireActual('@/crystal_ball/hooks/use_dashboard_collection_api'),
  useCreateDashboardCollection: jest.fn(),
}));

const mockCollectionDialog = jest.fn();
const mockCollectionListTable = jest.fn();
jest.mock('@/crystal_ball/components', () => ({
  ...jest.requireActual('@/crystal_ball/components'),
  CollectionDialog: (props: CollectionDialogProps) => {
    mockCollectionDialog(props);
    return props.open ? <div data-testid="collection-dialog" /> : null;
  },
  CollectionListTable: (props: CollectionListTableProps) => {
    mockCollectionListTable(props);
    return <div data-testid="collection-list">{props.tab}</div>;
  },
}));

const mockNavigate = jest.fn();
jest.mock('react-router', () => ({
  ...jest.requireActual('react-router'),
  useNavigate: () => mockNavigate,
}));

const mockDashboards: DashboardState[] = [
  DashboardState.fromPartial({
    name: 'dashboardStates/dashboard1',
    dashboardContent: {
      widgets: [],
      dataSpecs: {},
      globalFilters: [],
    },
    displayName: 'Generic Dashboard Alpha',
    description: 'A mock dashboard description',
    updateTime: '2025-01-01T00:00:00Z',
    createTime: '2025-01-01T00:00:00Z',
    revisionId: 'rev1',
    etag: 'etag1',
    uid: 'uid1',
    reconciling: false,
  }),
];

describe('<LandingPage />', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    jest.mocked(useListDashboardStatesInfinite).mockReturnValue(
      createMockInfiniteQueryResult({
        pages: [
          {
            dashboardStates: mockDashboards,
            nextPageToken: '',
            totalSize: mockDashboards.length,
          },
        ],
        pageParams: [null],
      }),
    );
    jest.mocked(useCreateDashboardWorkflow).mockReturnValue({
      createDashboard: jest.fn(),
      isPending: false,
      errorMsg: '',
      setErrorMsg: jest.fn(),
    });
    jest.mocked(useGenerateDashboardWorkflow).mockReturnValue({
      generateDashboard: jest.fn(),
      isPending: false,
      errorMsg: '',
      setErrorMsg: jest.fn(),
    });
    jest.mocked(useSuggestMeasurementFilterValues).mockReturnValue(
      createMockQueryResult({
        values: [],
        suggestions: [],
      }),
    );
    jest.mocked(useDeleteDashboardState).mockReturnValue(
      createMockMutationResult({
        mutateAsync: jest.fn(),
      }),
    );
    jest.mocked(useUndeleteDashboardState).mockReturnValue(
      createMockMutationResult({
        mutateAsync: jest.fn(),
      }),
    );
    jest.mocked(useStarDashboardState).mockReturnValue(
      createMockMutationResult({
        mutateAsync: jest.fn(),
      }),
    );
    jest.mocked(useUnstarDashboardState).mockReturnValue(
      createMockMutationResult({
        mutateAsync: jest.fn(),
      }),
    );
    jest
      .mocked(useCreateDashboardCollection)
      .mockReturnValue(createMockMutationResult({ mutateAsync: jest.fn() }));
  });

  it('should render the landing page', async () => {
    render(
      <FakeContextProvider
        routerOptions={{
          initialEntries: [CRYSTAL_BALL_ROUTES.LANDING],
        }}
        mountedPath={CRYSTAL_BALL_ROUTES.LANDING}
      >
        <TopBarProvider>
          <TopBar />
          <LandingPage />
        </TopBarProvider>
      </FakeContextProvider>,
    );

    expect(
      await screen.findByRole('heading', { name: COMMON_MESSAGES.DASHBOARDS }),
    ).toBeInTheDocument();

    expect(
      screen.getByRole('button', { name: /New Dashboard/i }),
    ).toBeInTheDocument();
  });

  test('opens Create Dashboard modal when clicking New Dashboard', async () => {
    render(
      <FakeContextProvider
        routerOptions={{
          initialEntries: [CRYSTAL_BALL_ROUTES.LANDING],
        }}
        mountedPath={CRYSTAL_BALL_ROUTES.LANDING}
      >
        <TopBarProvider>
          <TopBar />
          <LandingPage />
        </TopBarProvider>
      </FakeContextProvider>,
    );

    const newDashboardButton = screen.getByRole('button', {
      name: /New Dashboard/i,
    });
    fireEvent.click(newDashboardButton);

    expect(
      await screen.findByRole('dialog', { name: /Create New Dashboard/i }),
    ).toBeVisible();
  });

  test('opens Generate Dashboard modal when clicking Generate Dashboard', async () => {
    render(
      <FakeContextProvider
        routerOptions={{
          initialEntries: [CRYSTAL_BALL_ROUTES.LANDING],
        }}
        mountedPath={CRYSTAL_BALL_ROUTES.LANDING}
      >
        <TopBarProvider>
          <TopBar />
          <LandingPage />
        </TopBarProvider>
      </FakeContextProvider>,
    );

    const generateButton = screen.getByRole('button', {
      name: /Generate Dashboard/i,
    });
    fireEvent.click(generateButton);

    expect(
      await screen.findByRole('dialog', { name: /Generate Dashboard/i }),
    ).toBeVisible();
  });

  test('navigates to dashboard page when clicking a dashboard row', async () => {
    render(
      <FakeContextProvider
        routerOptions={{
          initialEntries: [CRYSTAL_BALL_ROUTES.LANDING],
        }}
        mountedPath={CRYSTAL_BALL_ROUTES.LANDING}
      >
        <TopBarProvider>
          <TopBar />
          <LandingPage />
        </TopBarProvider>
      </FakeContextProvider>,
    );

    const dashboardName = await screen.findByText(/Generic Dashboard Alpha/i);
    fireEvent.click(dashboardName);

    expect(mockNavigate).toHaveBeenCalledWith(
      CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL('dashboard1'),
    );
  });

  test('submits create dashboard form', async () => {
    const mockCreateDashboard = jest.fn(async (_data, onSuccess) => {
      onSuccess?.();
      mockNavigate(CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL('newly-created-id'));
    });
    jest.mocked(useCreateDashboardWorkflow).mockReturnValue({
      createDashboard: mockCreateDashboard,
      isPending: false,
      errorMsg: '',
      setErrorMsg: jest.fn(),
    });

    render(
      <FakeContextProvider
        routerOptions={{
          initialEntries: [CRYSTAL_BALL_ROUTES.LANDING],
        }}
        mountedPath={CRYSTAL_BALL_ROUTES.LANDING}
      >
        <TopBarProvider>
          <TopBar />
          <LandingPage />
        </TopBarProvider>
      </FakeContextProvider>,
    );

    fireEvent.click(screen.getByRole('button', { name: /New Dashboard/i }));

    const dialog = await screen.findByRole('dialog', {
      name: /Create New Dashboard/i,
    });
    expect(dialog).toBeVisible();

    const nameInput = screen.getByLabelText(/Dashboard Name/i);
    fireEvent.change(nameInput, { target: { value: 'New Test Dashboard' } });

    const descInput = screen.getByLabelText(/Description/i);
    fireEvent.change(descInput, { target: { value: 'Description here' } });

    fireEvent.click(screen.getByRole('button', { name: /Save/i }));

    await waitFor(() => {
      expect(mockCreateDashboard).toHaveBeenCalledWith(
        {
          displayName: 'New Test Dashboard',
          description: 'Description here',
        },
        expect.any(Function),
      );
    });

    // Verify modal closed and navigate called
    await waitFor(() => {
      expect(mockNavigate).toHaveBeenCalledWith(
        CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL('newly-created-id'),
      );
    });
  });

  test('submits generate dashboard form', async () => {
    const mockGenerateDashboard = jest.fn(async (_data, onSuccess) => {
      onSuccess?.();
    });
    jest.mocked(useGenerateDashboardWorkflow).mockReturnValue({
      generateDashboard: mockGenerateDashboard,
      isPending: false,
      errorMsg: '',
      setErrorMsg: jest.fn(),
    });

    render(
      <FakeContextProvider
        routerOptions={{
          initialEntries: [CRYSTAL_BALL_ROUTES.LANDING],
        }}
        mountedPath={CRYSTAL_BALL_ROUTES.LANDING}
      >
        <TopBarProvider>
          <TopBar />
          <LandingPage />
        </TopBarProvider>
      </FakeContextProvider>,
    );

    fireEvent.click(
      screen.getByRole('button', { name: /Generate Dashboard/i }),
    );

    const dialog = await screen.findByRole('dialog', {
      name: /Generate Dashboard/i,
    });
    expect(dialog).toBeVisible();

    const promptInput = screen.getByLabelText(
      /What kind of dashboard do you want?/i,
    );
    fireEvent.change(promptInput, { target: { value: 'Cold startup times' } });

    fireEvent.click(screen.getByRole('button', { name: /Generate/i }));

    await waitFor(() => {
      expect(mockGenerateDashboard).toHaveBeenCalledWith(
        {
          antsInvocationId: undefined,
          comparisonAntsInvocationId: undefined,
          metricKeys: [],
          prompt: 'Cold startup times',
        },
        expect.any(Function),
      );
    });
  });

  test('switches to Starred and Deleted Dashboards tabs and loads correct filtered dashboards', async () => {
    render(
      <FakeContextProvider
        routerOptions={{
          initialEntries: [CRYSTAL_BALL_ROUTES.LANDING],
        }}
        mountedPath={CRYSTAL_BALL_ROUTES.LANDING}
      >
        <TopBarProvider>
          <TopBar />
          <LandingPage />
        </TopBarProvider>
      </FakeContextProvider>,
    );

    // Initial render should call with active tab (filter is empty string)
    expect(useListDashboardStatesInfinite).toHaveBeenCalledWith(
      expect.objectContaining({ filter: '' }),
    );

    // Click the Starred Dashboards tab
    const starredTab = screen.getByRole('tab', { name: /Starred Dashboards/i });
    fireEvent.click(starredTab);

    // Should call useListDashboardStatesInfinite again with filter: "starred = true"
    await waitFor(() => {
      expect(useListDashboardStatesInfinite).toHaveBeenLastCalledWith(
        expect.objectContaining({ filter: 'starred = true' }),
      );
    });

    // Click the Deleted Dashboards tab
    const deletedTab = screen.getByRole('tab', { name: /Deleted Dashboards/i });
    fireEvent.click(deletedTab);

    // Should call useListDashboardStatesInfinite again with filter: "deleted = true"
    await waitFor(() => {
      expect(useListDashboardStatesInfinite).toHaveBeenLastCalledWith(
        expect.objectContaining({ filter: 'deleted = true' }),
      );
    });
  });

  describe('collections', () => {
    function renderLanding() {
      return render(
        <FakeContextProvider
          routerOptions={{ initialEntries: [CRYSTAL_BALL_ROUTES.LANDING] }}
          mountedPath={CRYSTAL_BALL_ROUTES.LANDING}
        >
          <TopBarProvider>
            <TopBar />
            <LandingPage />
          </TopBarProvider>
        </FakeContextProvider>,
      );
    }

    function lastDialogProps(): CollectionDialogProps {
      return mockCollectionDialog.mock.calls.slice(-1)[0][0];
    }

    const form = {
      description: 'Desc',
      displayName: 'Fresh',
      tabs: [
        DashboardCollectionTab.fromPartial({
          dashboardState: 'dashboardStates/d1',
        }),
      ],
    };

    it('lists active and deleted collections in their own tabs', () => {
      renderLanding();

      fireEvent.click(screen.getByRole('tab', { name: 'Collections' }));
      expect(screen.getByTestId('collection-list')).toHaveTextContent('active');

      fireEvent.click(screen.getByRole('tab', { name: 'Deleted Collections' }));
      expect(screen.getByTestId('collection-list')).toHaveTextContent(
        'deleted',
      );
    });

    it('opens a collection from the list', () => {
      renderLanding();
      fireEvent.click(screen.getByRole('tab', { name: 'Collections' }));

      act(() =>
        mockCollectionListTable.mock.calls.slice(-1)[0][0].onCollectionClick(
          DashboardCollection.fromPartial({
            name: 'dashboardCollections/c1',
          }),
        ),
      );

      expect(mockNavigate).toHaveBeenCalledWith(
        '/ui/crystal-ball/collections/c1',
      );
    });

    it('creates a collection and opens it', async () => {
      const mutateAsync = jest.fn().mockResolvedValue({
        response: DashboardCollection.fromPartial({
          name: 'dashboardCollections/new1',
        }),
      });
      jest
        .mocked(useCreateDashboardCollection)
        .mockReturnValue(createMockMutationResult({ mutateAsync }));
      renderLanding();

      fireEvent.click(
        await screen.findByRole('button', { name: /New Collection/i }),
      );
      expect(screen.getByTestId('collection-dialog')).toBeInTheDocument();
      expect(lastDialogProps().errorMsg).toBe('');

      await act(() => lastDialogProps().onSubmit(form));

      expect(mutateAsync).toHaveBeenCalledWith(
        CreateDashboardCollectionRequest.fromPartial({
          dashboardCollection: {
            collectionContent: { tabs: form.tabs },
            description: 'Desc',
            displayName: 'Fresh',
          },
        }),
      );
      expect(mockNavigate).toHaveBeenCalledWith(
        '/ui/crystal-ball/collections/new1',
      );
      expect(screen.queryByTestId('collection-dialog')).not.toBeInTheDocument();
    });

    it('keeps the dialog open with the error when creating fails', async () => {
      jest.mocked(useCreateDashboardCollection).mockReturnValue(
        createMockMutationResult({
          mutateAsync: jest.fn().mockRejectedValue(new Error('Too many tabs')),
        }),
      );
      renderLanding();
      fireEvent.click(
        await screen.findByRole('button', { name: /New Collection/i }),
      );

      await act(() => lastDialogProps().onSubmit(form));

      expect(lastDialogProps().errorMsg).toBe('Too many tabs');
      expect(screen.getByTestId('collection-dialog')).toBeInTheDocument();
      expect(mockNavigate).not.toHaveBeenCalled();
    });

    it('reports a created collection without a name', async () => {
      jest.mocked(useCreateDashboardCollection).mockReturnValue(
        createMockMutationResult({
          mutateAsync: jest.fn().mockResolvedValue({}),
        }),
      );
      renderLanding();
      fireEvent.click(
        await screen.findByRole('button', { name: /New Collection/i }),
      );

      await act(() => lastDialogProps().onSubmit(form));

      expect(lastDialogProps().errorMsg).toBe(
        'The collection was created but has no name',
      );
      expect(screen.getByTestId('collection-dialog')).toBeInTheDocument();
      expect(mockNavigate).not.toHaveBeenCalled();
    });

    it('creates one collection when Create is submitted twice', async () => {
      const mutateAsync = jest.fn().mockResolvedValue({
        response: DashboardCollection.fromPartial({
          name: 'dashboardCollections/new1',
        }),
      });
      jest
        .mocked(useCreateDashboardCollection)
        .mockReturnValue(createMockMutationResult({ mutateAsync }));
      renderLanding();
      fireEvent.click(
        await screen.findByRole('button', { name: /New Collection/i }),
      );

      const { onSubmit } = lastDialogProps();
      await act(async () => {
        await Promise.all([onSubmit(form), onSubmit(form)]);
      });

      expect(mutateAsync).toHaveBeenCalledTimes(1);
      expect(mockNavigate).toHaveBeenCalledTimes(1);
    });

    it('keeps the dialog open while the collection is being created', async () => {
      let finish: (value: object) => void = () => {};
      jest.mocked(useCreateDashboardCollection).mockReturnValue(
        createMockMutationResult({
          mutateAsync: jest.fn().mockReturnValue(
            new Promise<object>((resolve) => {
              finish = resolve;
            }),
          ),
        }),
      );
      renderLanding();
      fireEvent.click(
        await screen.findByRole('button', { name: /New Collection/i }),
      );

      let submitted: Promise<void> = Promise.resolve();
      act(() => {
        submitted = lastDialogProps().onSubmit(form);
      });
      act(() => lastDialogProps().onClose());
      expect(screen.getByTestId('collection-dialog')).toBeInTheDocument();

      await act(async () => {
        finish({
          response: DashboardCollection.fromPartial({
            name: 'dashboardCollections/new1',
          }),
        });
        await submitted;
      });
      expect(mockNavigate).toHaveBeenCalledWith(
        '/ui/crystal-ball/collections/new1',
      );
    });

    it('does not open the collection after the page is left', async () => {
      let finish: (value: object) => void = () => {};
      jest.mocked(useCreateDashboardCollection).mockReturnValue(
        createMockMutationResult({
          mutateAsync: jest.fn().mockReturnValue(
            new Promise<object>((resolve) => {
              finish = resolve;
            }),
          ),
        }),
      );
      const { unmount } = renderLanding();
      fireEvent.click(
        await screen.findByRole('button', { name: /New Collection/i }),
      );

      let submitted: Promise<void> = Promise.resolve();
      act(() => {
        submitted = lastDialogProps().onSubmit(form);
      });
      unmount();
      await act(async () => {
        finish({
          response: DashboardCollection.fromPartial({
            name: 'dashboardCollections/new1',
          }),
        });
        await submitted;
      });

      expect(mockNavigate).not.toHaveBeenCalled();
    });

    it('closes the new collection dialog', async () => {
      renderLanding();
      fireEvent.click(
        await screen.findByRole('button', { name: /New Collection/i }),
      );
      act(() => lastDialogProps().onClose());
      expect(screen.queryByTestId('collection-dialog')).not.toBeInTheDocument();
    });
  });
});
