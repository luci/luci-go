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
import { fireEvent, render, screen } from '@testing-library/react';

import { useGetDashboardState } from '@/crystal_ball/hooks/use_dashboard_state_api';
import {
  ShareCollectionDialog,
  ShareCollectionDialogProps,
} from '@/crystal_ball/pages/collection_page/share_collection_dialog';
import {
  createMockErrorResult,
  createMockPendingResult,
  createMockQueryResult,
} from '@/crystal_ball/tests';
import { retryUnlessNotFoundOrForbidden } from '@/crystal_ball/utils';
import {
  DashboardCollection,
  DashboardState,
  GetDashboardStateRequest,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

jest.mock('@/crystal_ball/hooks/use_dashboard_state_api', () => ({
  useGetDashboardState: jest.fn(),
}));

const dashboards: Record<string, DashboardState> = {
  'dashboardStates/pub': DashboardState.fromPartial({
    name: 'dashboardStates/pub',
    displayName: 'Public One',
    isPublic: true,
  }),
  'dashboardStates/priv': DashboardState.fromPartial({
    name: 'dashboardStates/priv',
    displayName: 'Private One',
    isPublic: false,
  }),
  'dashboardStates/priv2': DashboardState.fromPartial({
    name: 'dashboardStates/priv2',
    displayName: '',
    isPublic: false,
  }),
  'dashboardStates/gone': DashboardState.fromPartial({
    name: 'dashboardStates/gone',
    displayName: 'Gone One',
    isPublic: true,
    deleteTime: '2026-12-01T00:00:00Z',
  }),
};

const errors: Record<string, Error> = {
  'dashboardStates/forbidden': Object.assign(new Error('Denied'), {
    status: 403,
  }),
  'dashboardStates/flaky': Object.assign(new Error('Unavailable'), {
    status: 503,
  }),
};

const collection = DashboardCollection.fromPartial({
  name: 'dashboardCollections/c1',
  publiclyViewable: false,
  collectionContent: {
    tabs: [
      { dashboardState: 'dashboardStates/pub' },
      { dashboardState: 'dashboardStates/priv' },
      { dashboardState: 'dashboardStates/priv2', displayName: 'Named Tab' },
      { dashboardState: 'dashboardStates/loading' },
    ],
  },
});

function renderDialog(props: Partial<ShareCollectionDialogProps> = {}) {
  const onApply = jest.fn();
  const onClose = jest.fn();
  const element = (p: Partial<ShareCollectionDialogProps>) => (
    <ShareCollectionDialog
      collection={collection}
      onApply={onApply}
      onClose={onClose}
      open
      {...p}
    />
  );
  const view = render(element(props));
  return {
    ...view,
    onApply,
    onClose,
    rerenderWith: (p: Partial<ShareCollectionDialogProps>) =>
      view.rerender(element(p)),
  };
}

describe('<ShareCollectionDialog />', () => {
  beforeEach(() => {
    jest.clearAllMocks();
    Object.assign(navigator, { clipboard: { writeText: jest.fn() } });
    jest
      .mocked(useGetDashboardState)
      .mockImplementation(
        (
          request: GetDashboardStateRequest,
        ): UseQueryResult<DashboardState | undefined> =>
          errors[request.name]
            ? createMockErrorResult(errors[request.name])
            : dashboards[request.name]
              ? createMockQueryResult(dashboards[request.name])
              : createMockPendingResult(),
      );
  });

  it('shows and copies the collection link', () => {
    renderDialog();
    const url = `${window.location.origin}/ui/crystal-ball/collections/c1`;
    expect(screen.getByLabelText('Link to this collection')).toHaveValue(url);

    fireEvent.click(screen.getByRole('button', { name: 'Copy link' }));

    expect(navigator.clipboard.writeText).toHaveBeenCalledWith(url);
  });

  it('applies the new visibility only after it changes', () => {
    const { onApply } = renderDialog();
    const apply = screen.getByRole('button', { name: 'Apply Changes' });
    expect(apply).toBeDisabled();

    fireEvent.click(screen.getByRole('checkbox'));
    expect(apply).toBeEnabled();
    fireEvent.click(apply);

    expect(onApply).toHaveBeenCalledWith(true);
  });

  it('lists private dashboards when making the collection public', () => {
    renderDialog();
    expect(screen.queryByText(/These dashboards/)).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole('checkbox'));

    const items = screen.getAllByRole('listitem').map((li) => li.textContent);
    expect(items).toEqual(['Private One', 'Named Tab', 'loading (checking…)']);
    expect(useGetDashboardState).toHaveBeenCalledWith(
      { name: 'dashboardStates/pub' },
      { retry: retryUnlessNotFoundOrForbidden },
    );
  });

  it('labels a private dashboard by ID when it has no names', () => {
    renderDialog({
      collection: DashboardCollection.fromPartial({
        ...collection,
        publiclyViewable: true,
        collectionContent: {
          tabs: [{ dashboardState: 'dashboardStates/priv2' }],
        },
      }),
    });
    expect(screen.getByRole('listitem')).toHaveTextContent('priv2');
  });

  it('skips the warning for a collection without tabs', () => {
    renderDialog({
      collection: DashboardCollection.fromPartial({
        name: 'dashboardCollections/c1',
        publiclyViewable: true,
      }),
    });
    expect(screen.queryByText(/These dashboards/)).not.toBeInTheDocument();
  });

  it('starts from the stored visibility each time it opens', () => {
    const { rerenderWith } = renderDialog();
    fireEvent.click(screen.getByRole('checkbox'));
    expect(screen.getByRole('checkbox')).toBeChecked();

    rerenderWith({ open: false });
    rerenderWith({ open: true });

    expect(screen.getByRole('checkbox')).not.toBeChecked();
  });

  it('shows errors and locks the dialog while saving', () => {
    const { onClose } = renderDialog({
      errorMsg: 'Only the owner can share',
      isPending: true,
    });
    expect(screen.getByText('Only the owner can share')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Saving...' })).toBeDisabled();
    expect(screen.getByRole('button', { name: 'Cancel' })).toBeDisabled();
    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
    expect(onClose).not.toHaveBeenCalled();
  });

  it('closes on Cancel', () => {
    const { onClose } = renderDialog();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));
    expect(onClose).toHaveBeenCalled();
  });

  it('lists dashboards it cannot confirm are public, with the reason', () => {
    renderDialog({
      collection: DashboardCollection.fromPartial({
        name: 'dashboardCollections/col1',
        publiclyViewable: true,
        collectionContent: {
          tabs: [
            { dashboardState: 'dashboardStates/forbidden', displayName: 'A' },
            { dashboardState: 'dashboardStates/flaky', displayName: 'B' },
            { dashboardState: 'dashboardStates/gone' },
          ],
        },
      }),
    });
    expect(screen.getAllByRole('listitem').map((li) => li.textContent)).toEqual(
      [
        "A (you can't see this dashboard)",
        "B (couldn't check this dashboard)",
        'Gone One (deleted)',
      ],
    );
  });

  it('treats a visibility omitted from raw API JSON as private', () => {
    // gapi returns proto3 JSON as-is, so `publiclyViewable: false` is absent.
    const raw: DashboardCollection = JSON.parse(
      '{"name":"dashboardCollections/col1"}',
    );
    renderDialog({ collection: raw });
    const toggle = screen.getByRole('checkbox');
    const apply = screen.getByRole('button', { name: 'Apply Changes' });
    expect(toggle).not.toBeChecked();

    fireEvent.click(toggle);
    expect(apply).toBeEnabled();
    fireEvent.click(toggle);
    expect(apply).toBeDisabled();
  });

  it('locks the switch while saving', () => {
    renderDialog({ isPending: true });
    expect(screen.getByRole('checkbox')).toBeDisabled();
  });

  it('starts over when shown for a different collection', () => {
    const { rerenderWith } = renderDialog();
    fireEvent.click(screen.getByRole('checkbox'));
    expect(screen.getByRole('checkbox')).toBeChecked();

    rerenderWith({
      collection: DashboardCollection.fromPartial({
        ...collection,
        name: 'dashboardCollections/col2',
      }),
    });

    expect(screen.getByRole('checkbox')).not.toBeChecked();
  });
});
