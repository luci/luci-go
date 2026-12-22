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
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import userEvent from '@testing-library/user-event';

import * as UseDefaultQuotaModule from '@/fleet/pages/chromeos/health/use_default_quota';
import * as UseFleetAvailabilityTrendsModule from '@/fleet/pages/chromeos/health/use_fleet_availability_trends';
import * as UseModelQuotaOverridesModule from '@/fleet/pages/chromeos/health/use_model_quota_overrides';
import * as UseSupportRiskIncidentsModule from '@/fleet/pages/chromeos/health/use_support_risk_incidents';
import {
  GetFleetAvailabilityTrendsResponse,
  ListSupportRiskIncidentsResponse,
  ModelQuotaOverride,
  SupportRiskIncident,
  TrendlineMetricType,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { EntityCellLink } from './entity_cell_link';

function mockQuota(options?: {
  defaultQuota?: number;
  overrides?: readonly ModelQuotaOverride[];
  canEdit?: boolean;
  deleteImpl?: () => Promise<unknown>;
}) {
  const setMutateAsync = jest.fn().mockResolvedValue({});
  const deleteMutateAsync = jest.fn(
    options?.deleteImpl ?? (() => Promise.resolve({})),
  );
  jest.spyOn(UseDefaultQuotaModule, 'useDefaultQuota').mockReturnValue({
    quotaQuery: {
      data: { defaultQuota: options?.defaultQuota ?? 50 },
      isLoading: false,
      isError: false,
    },
    setQuotaMutation: { mutateAsync: jest.fn(), isPending: false },
    canEdit: options?.canEdit ?? true,
    isPermissionLoading: false,
  } as unknown as ReturnType<typeof UseDefaultQuotaModule.useDefaultQuota>);

  jest
    .spyOn(UseModelQuotaOverridesModule, 'useModelQuotaOverrides')
    .mockReturnValue({
      overridesQuery: {
        data: { overrides: options?.overrides ?? [] },
        isLoading: false,
        isError: false,
      },
      setOverrideMutation: { mutateAsync: setMutateAsync, isPending: false },
      deleteOverrideMutation: {
        mutateAsync: deleteMutateAsync,
        isPending: false,
      },
      canEdit: options?.canEdit ?? true,
      isPermissionLoading: false,
    } as unknown as ReturnType<
      typeof UseModelQuotaOverridesModule.useModelQuotaOverrides
    >);

  return { setMutateAsync, deleteMutateAsync };
}

function mockTrends(data: Partial<GetFleetAvailabilityTrendsResponse> = {}) {
  return jest
    .spyOn(UseFleetAvailabilityTrendsModule, 'useFleetAvailabilityTrends')
    .mockReturnValue({
      data: {
        metricType: TrendlineMetricType.AVAILABILITY,
        series: [],
        ...data,
      } as GetFleetAvailabilityTrendsResponse,
      isLoading: false,
      isError: false,
      error: null,
    } as unknown as UseQueryResult<GetFleetAvailabilityTrendsResponse, Error>);
}

function mockIncidents(
  incidents: readonly SupportRiskIncident[] = [],
  options?: { isLoading?: boolean },
) {
  return jest
    .spyOn(UseSupportRiskIncidentsModule, 'useSupportRiskIncidents')
    .mockReturnValue({
      data: options?.isLoading
        ? undefined
        : ({ incidents } as ListSupportRiskIncidentsResponse),
      isLoading: options?.isLoading ?? false,
      isError: false,
      error: null,
    } as unknown as UseQueryResult<ListSupportRiskIncidentsResponse, Error>);
}

describe('EntityDetailsModal', () => {
  afterEach(() => {
    cleanup();
    jest.restoreAllMocks();
  });

  it('shows Health card, risk incidents, Health/Devices actions, and DLM/Swarming links for model', async () => {
    const user = userEvent.setup();
    mockQuota();
    mockTrends({
      series: [
        {
          name: 'redrix',
          points: [
            { timestamp: '2026-10-29T00:00:00Z', value: 0.8 },
            {
              timestamp: '2026-10-30T00:00:00Z',
              value: 0.85,
              stateCounts: {
                ready: 17,
                needRepair: 1,
                repairFailed: 0,
                needManualRepair: 2,
                needsReplacement: 0,
                reserved: 0,
                needsDeploy: 0,
              },
            },
          ],
        },
      ],
    });
    mockIncidents([
      {
        id: 'inc-1',
        model: 'redrix',
        heuristicModel: '',
        buganizerId: '7679308',
        title: 'Redrix risk',
      },
    ]);

    render(
      <FakeContextProvider>
        <EntityCellLink entityType="model" value="redrix" />
      </FakeContextProvider>,
    );

    await user.click(
      screen.getByRole('button', { name: /view model details for redrix/i }),
    );

    expect(screen.getByTestId('slice-pct-entity-modal')).toHaveAttribute(
      'aria-label',
      '85.0%',
    );
    expect(screen.getByText('20 total enrolled')).toBeInTheDocument();
    expect(screen.getByTestId('entity-expected-count-value')).toHaveTextContent(
      '20',
    );
    expect(screen.getByText('b/7679308 - Redrix risk')).toBeInTheDocument();

    const actions = screen.getByTestId('entity-modal-actions-bar');
    expect(
      within(actions).getByTestId('entity-action-show-health'),
    ).toBeInTheDocument();
    expect(
      within(actions).getByTestId('entity-action-view-devices'),
    ).toBeInTheDocument();

    expect(
      screen.getByTestId('entity-preset-link-partner-dlm-model'),
    ).toHaveAttribute('href', 'http://goto.google.com/dlm-model/redrix');
    expect(
      screen.getByTestId('entity-preset-link-swarming-botlist-model'),
    ).toHaveAttribute(
      'href',
      'https://chromeos-swarming.appspot.com/botlist?f=label-model%3Aredrix',
    );
  });

  it('saves and resets inline expected count and surfaces reset errors', async () => {
    const user = userEvent.setup();
    const { setMutateAsync, deleteMutateAsync } = mockQuota({
      overrides: [
        { id: 'ov-1', model: 'redrix', overriddenExpectedQuantity: 40 },
      ],
      deleteImpl: () => Promise.reject(new Error('Permission denied')),
    });
    mockTrends();
    mockIncidents();

    render(
      <FakeContextProvider>
        <EntityCellLink entityType="model" value="redrix" />
      </FakeContextProvider>,
    );

    await user.click(
      screen.getByRole('button', { name: /view model details for redrix/i }),
    );
    await user.click(screen.getByTestId('entity-reset-expected-count'));
    await waitFor(() =>
      expect(deleteMutateAsync).toHaveBeenCalledWith('redrix'),
    );
    expect(screen.getByRole('alert')).toHaveTextContent('Permission denied');

    await user.click(screen.getByTestId('entity-edit-expected-count'));
    const input = screen.getByLabelText('Expected count');
    await user.clear(input);
    await user.type(input, '25');
    await user.click(screen.getByTestId('entity-save-expected-count'));
    await waitFor(() =>
      expect(setMutateAsync).toHaveBeenCalledWith({
        model: 'redrix',
        overriddenExpectedQuantity: 25,
      }),
    );
  });

  it('skips risk incidents RPC and omits DLM link for pool', async () => {
    const user = userEvent.setup();
    mockTrends();
    const incidentsSpy = mockIncidents();

    render(
      <FakeContextProvider>
        <EntityCellLink entityType="pool" value="wificell" />
      </FakeContextProvider>,
    );

    await user.click(
      screen.getByRole('button', { name: /view pool details for wificell/i }),
    );

    expect(incidentsSpy).toHaveBeenCalledWith({}, { enabled: false });
    expect(
      screen.queryByTestId('entity-preset-link-partner-dlm-pool'),
    ).not.toBeInTheDocument();
    expect(
      screen.getByTestId('entity-preset-link-swarming-botlist-pool'),
    ).toHaveAttribute(
      'href',
      'https://chromeos-swarming.appspot.com/botlist?f=label-pool%3Awificell',
    );
  });

  it('keeps expected count loading until support risk incidents settle when no override exists', async () => {
    const user = userEvent.setup();
    mockQuota({ defaultQuota: 50, overrides: [] });
    mockTrends();
    mockIncidents([], { isLoading: true });

    render(
      <FakeContextProvider>
        <EntityCellLink entityType="model" value="redrix" />
      </FakeContextProvider>,
    );

    await user.click(
      screen.getByRole('button', { name: /view model details for redrix/i }),
    );

    expect(
      screen.queryByTestId('entity-expected-count-value'),
    ).not.toBeInTheDocument();
    expect(screen.queryByText('Global default')).not.toBeInTheDocument();
  });
});
