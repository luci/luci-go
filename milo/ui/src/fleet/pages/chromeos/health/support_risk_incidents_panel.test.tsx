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

import { getBugUrl } from '@/fleet/components/repair_queue/utils';
import {
  ListSupportRiskIncidentsResponse,
  SupportRiskIncident,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { SupportRiskIncidentsPanel } from './support_risk_incidents_panel';
import * as UseSupportRiskIncidentsModule from './use_support_risk_incidents';

describe('SupportRiskIncidentsPanel', () => {
  const mockIncidents: SupportRiskIncident[] = [
    {
      id: '1',
      model: 'brya',
      buganizerId: '1001',
      title: 'Brya trackpad failure batch',
      heuristicModel: '',
    },
    {
      id: '2',
      model: 'brask',
      buganizerId: '1002',
      title: 'Brask USB controller glitch',
      heuristicModel: '',
    },
  ];

  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('renders active incidents list with model names and issue titles', () => {
    jest
      .spyOn(UseSupportRiskIncidentsModule, 'useSupportRiskIncidents')
      .mockReturnValue({
        data: { incidents: mockIncidents } as ListSupportRiskIncidentsResponse,
        isLoading: false,
        isError: false,
        error: null,
      } as unknown as UseQueryResult<ListSupportRiskIncidentsResponse, Error>);

    const onShowModel = jest.fn();

    render(
      <FakeContextProvider>
        <SupportRiskIncidentsPanel onShowModel={onShowModel} />
      </FakeContextProvider>,
    );

    expect(
      screen.getByText('Active Support Risk Incidents'),
    ).toBeInTheDocument();

    const firstLink = screen.getByRole('link', {
      name: 'b/1001 - Brya trackpad failure batch',
    });
    expect(firstLink).toHaveAttribute(
      'href',
      'https://b.corp.google.com/issues/1001',
    );
    expect(firstLink).toHaveAttribute('target', '_blank');
    expect(firstLink).toHaveAttribute('rel', 'noopener noreferrer');
    expect(screen.getByText('brya')).toBeInTheDocument();

    const secondLink = screen.getByRole('link', {
      name: 'b/1002 - Brask USB controller glitch',
    });
    expect(secondLink).toHaveAttribute(
      'href',
      'https://b.corp.google.com/issues/1002',
    );
    expect(screen.getByText('brask')).toBeInTheDocument();

    const filterButtons = screen.getAllByRole('button', {
      name: /^filter by model$/i,
    });
    expect(filterButtons).toHaveLength(2);

    fireEvent.click(filterButtons[0]);
    expect(onShowModel).toHaveBeenCalledWith('brya');
  });

  it('shows em-dash and disables Filter by model when model is empty', async () => {
    jest
      .spyOn(UseSupportRiskIncidentsModule, 'useSupportRiskIncidents')
      .mockReturnValue({
        data: {
          incidents: [
            {
              id: '4',
              model: '   ',
              buganizerId: '1004',
              title: 'Incident without model',
              heuristicModel: '',
            },
          ],
        } as ListSupportRiskIncidentsResponse,
        isLoading: false,
        isError: false,
        error: null,
      } as unknown as UseQueryResult<ListSupportRiskIncidentsResponse, Error>);

    const onShowModel = jest.fn();

    render(
      <FakeContextProvider>
        <SupportRiskIncidentsPanel onShowModel={onShowModel} />
      </FakeContextProvider>,
    );

    expect(screen.getByText('—')).toBeInTheDocument();
    const filterButton = screen.getByRole('button', {
      name: /^filter by model$/i,
    });
    expect(filterButton).toBeDisabled();
    fireEvent.click(filterButton);
    expect(onShowModel).not.toHaveBeenCalled();

    fireEvent.mouseOver(filterButton.parentElement!);
    expect(
      await screen.findByText('No model set on this bug'),
    ).toBeInTheDocument();
  });

  it('renders clean empty state when there are no active incidents', () => {
    jest
      .spyOn(UseSupportRiskIncidentsModule, 'useSupportRiskIncidents')
      .mockReturnValue({
        data: { incidents: [] } as ListSupportRiskIncidentsResponse,
        isLoading: false,
        isError: false,
        error: null,
      } as unknown as UseQueryResult<ListSupportRiskIncidentsResponse, Error>);

    render(
      <FakeContextProvider>
        <SupportRiskIncidentsPanel />
      </FakeContextProvider>,
    );

    expect(
      screen.getByText('Active Support Risk Incidents'),
    ).toBeInTheDocument();
    expect(
      screen.getByText('No active Support Risk incidents.'),
    ).toBeInTheDocument();
  });

  it('renders loading state when query is pending', () => {
    jest
      .spyOn(UseSupportRiskIncidentsModule, 'useSupportRiskIncidents')
      .mockReturnValue({
        data: undefined,
        isLoading: true,
        isError: false,
        error: null,
      } as unknown as UseQueryResult<ListSupportRiskIncidentsResponse, Error>);

    render(
      <FakeContextProvider>
        <SupportRiskIncidentsPanel />
      </FakeContextProvider>,
    );

    expect(screen.getByLabelText('Loading incidents')).toBeInTheDocument();
  });

  it('renders error alert when query fails', () => {
    jest
      .spyOn(UseSupportRiskIncidentsModule, 'useSupportRiskIncidents')
      .mockReturnValue({
        data: undefined,
        isLoading: false,
        isError: true,
        error: new Error('Network error'),
      } as unknown as UseQueryResult<ListSupportRiskIncidentsResponse, Error>);

    render(
      <FakeContextProvider>
        <SupportRiskIncidentsPanel />
      </FakeContextProvider>,
    );

    expect(
      screen.getByText('Failed to load support risk incidents.'),
    ).toBeInTheDocument();
  });

  it('shows auto-matched badge and override tooltip for heuristic matches', async () => {
    const heuristicIncidents: SupportRiskIncident[] = [
      {
        id: '10',
        model: '',
        buganizerId: '500000001',
        title:
          '[Support Risk] [Demo-Board-Alpha.Demo-Model-One] At Risk for EOL Support',
        heuristicModel: 'demo-model-one',
      },
      {
        id: '11',
        model: 'sim-model-nine',
        buganizerId: '500000002',
        title:
          '[Support Risk] mock-board-epsilon.mock-model-two At Risk for EOL Support',
        heuristicModel: 'mock-model-two',
      },
      {
        id: '12',
        model: '',
        buganizerId: '500000003',
        title: '[Support Risk] Missing model',
        heuristicModel: '',
      },
    ];

    jest
      .spyOn(UseSupportRiskIncidentsModule, 'useSupportRiskIncidents')
      .mockReturnValue({
        data: {
          incidents: heuristicIncidents,
        } as ListSupportRiskIncidentsResponse,
        isLoading: false,
        isError: false,
        error: null,
      } as unknown as UseQueryResult<ListSupportRiskIncidentsResponse, Error>);

    const onShowModel = jest.fn();

    render(
      <FakeContextProvider>
        <SupportRiskIncidentsPanel onShowModel={onShowModel} />
      </FakeContextProvider>,
    );

    const badges = screen.getAllByTestId('heuristic-model-badge');
    expect(badges).toHaveLength(1);
    expect(badges[0]).toHaveTextContent('Auto-matched');

    fireEvent.mouseOver(badges[0]);
    expect(await screen.findByText('Auto-matched model')).toBeInTheDocument();
    expect(
      screen.getByText(/Inferred from the bug title/i),
    ).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'b/500000001' })).toHaveAttribute(
      'href',
      getBugUrl('500000001'),
    );

    const filterButtons = screen.getAllByRole('button', {
      name: /^filter by model$/i,
    });
    expect(filterButtons).toHaveLength(3);
    expect(filterButtons[0]).toBeEnabled();
    expect(filterButtons[1]).toBeEnabled();
    expect(filterButtons[2]).toBeDisabled();

    fireEvent.click(filterButtons[0]);
    expect(onShowModel).toHaveBeenCalledWith('demo-model-one');

    fireEvent.click(filterButtons[1]);
    expect(onShowModel).toHaveBeenCalledWith('sim-model-nine');
  });
});
