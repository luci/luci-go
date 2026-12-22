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

import { useQuery } from '@tanstack/react-query';
import { useMemo } from 'react';

import { useFleetConsoleClient } from '@/fleet/hooks/prpc_clients';
import {
  ListSupportRiskIncidentsRequest,
  SupportRiskIncident,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

export const getIncidentEffectiveModel = (
  incident: Pick<SupportRiskIncident, 'model' | 'heuristicModel'>,
): string => incident.model.trim() || incident.heuristicModel.trim();

export const useSupportRiskIncidents = (
  request: ListSupportRiskIncidentsRequest = {},
  options?: { readonly enabled?: boolean },
) => {
  const client = useFleetConsoleClient();
  return useQuery({
    ...client.ListSupportRiskIncidents.query(request),
    enabled: options?.enabled ?? true,
  });
};

export const useModelSupportRiskIncidents = (model?: string) => {
  const normalized = model?.trim().toLowerCase() ?? '';
  const query = useSupportRiskIncidents({}, { enabled: Boolean(normalized) });

  const incidents = useMemo(
    () =>
      normalized
        ? (query.data?.incidents ?? []).filter(
            (inc) =>
              getIncidentEffectiveModel(inc).toLowerCase() === normalized,
          )
        : [],
    [normalized, query.data?.incidents],
  );

  const hasExplicitSupportRisk = useMemo(
    () =>
      Boolean(normalized) &&
      incidents.some((inc) => inc.model.trim().toLowerCase() === normalized),
    [incidents, normalized],
  );

  return { ...query, incidents, hasExplicitSupportRisk };
};
