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
import { Typography } from '@mui/material';
import { useQuery } from '@tanstack/react-query';

import { SingleMetric } from '@/fleet/components/summary_header/single_metric';
import { MetricsContainer } from '@/fleet/constants/css_snippets';
import { useFleetConsoleClient } from '@/fleet/hooks/prpc_clients';
import { ResourceRequest_Status } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { useRriFilters } from './use_rri_filters';

type StatusFilterKey =
  | 'fulfillment_status'
  | 'material_sourcing_status'
  | 'build_status'
  | 'qa_status'
  | 'config_status';

export function RriSummaryHeader() {
  const client = useFleetConsoleClient();

  const { filterValues, aipString } = useRriFilters();

  const { data, isLoading, isError } = useQuery(
    client.CountResourceRequests.query({
      filter: aipString,
    }),
  );

  if (isError) {
    return <Typography variant="h4">Error</Typography>; // TODO: b/397421370 improve this
  }

  const applyStatusFilter =
    (key: StatusFilterKey, status: ResourceRequest_Status) => () => {
      const filter = filterValues?.[key];
      if (!filter) return;
      filter.isExcluded = false;
      filter.setSelectedOptions([ResourceRequest_Status[status]]);
    };

  return (
    <MetricsContainer>
      <Typography variant="h4">All Requests</Typography>
      <div css={{ marginTop: 24 }}>
        <Typography variant="subhead1">Request status</Typography>
        <div
          css={{
            display: 'flex',
            justifyContent: 'space-around',
            marginTop: 5,
          }}
        >
          <SingleMetric
            name="In Progress"
            value={data?.inProgress}
            total={data?.total}
            loading={isLoading}
            handleClick={applyStatusFilter(
              'fulfillment_status',
              ResourceRequest_Status.IN_PROGRESS,
            )}
          />
          <SingleMetric
            name="Completed"
            value={data?.completed}
            total={data?.total}
            loading={isLoading}
            handleClick={applyStatusFilter(
              'fulfillment_status',
              ResourceRequest_Status.COMPLETE,
            )}
          />
          <SingleMetric
            name="Material Sourcing"
            value={data?.materialSourcing}
            total={data?.total}
            loading={isLoading}
            handleClick={applyStatusFilter(
              'material_sourcing_status',
              ResourceRequest_Status.IN_PROGRESS,
            )}
          />
          <SingleMetric
            name="Build"
            value={data?.build}
            total={data?.total}
            loading={isLoading}
            handleClick={applyStatusFilter(
              'build_status',
              ResourceRequest_Status.IN_PROGRESS,
            )}
          />
          <SingleMetric
            name="QA"
            value={data?.qa}
            total={data?.total}
            loading={isLoading}
            handleClick={applyStatusFilter(
              'qa_status',
              ResourceRequest_Status.IN_PROGRESS,
            )}
          />
          <SingleMetric
            name="Config"
            value={data?.config}
            total={data?.total}
            loading={isLoading}
            handleClick={applyStatusFilter(
              'config_status',
              ResourceRequest_Status.IN_PROGRESS,
            )}
          />
        </div>
      </div>
    </MetricsContainer>
  );
}
