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
import { toAndroidWorkspaceEnum } from '@/fleet/pages/android/repair_queue/android_workspace';
import { AndroidPageWorkspace } from '@/fleet/workspaces';
import {
  AndroidUtilizationGrouping,
  GetAndroidUtilizationTrendsRequest,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

export interface UseAndroidUtilizationTrendsOptions {
  readonly workspace: AndroidPageWorkspace;
  readonly grouping: AndroidUtilizationGrouping;
  readonly filter?: string;
  readonly enabled?: boolean;
}

export const useAndroidUtilizationTrends = ({
  workspace,
  grouping,
  filter = '',
  enabled = true,
}: UseAndroidUtilizationTrendsOptions) => {
  const client = useFleetConsoleClient();
  const workspaceEnum = toAndroidWorkspaceEnum(workspace);
  const trimmedFilter = filter.trim();

  // Omit startTime/endTime so every 5-min background refetch evaluates the
  // backend's rolling 72h window [nowHour - 71h, nowHour] instead of freezing
  // on the mount hour.
  const request = useMemo(
    () =>
      GetAndroidUtilizationTrendsRequest.fromPartial({
        workspace: workspaceEnum,
        grouping,
        filter: trimmedFilter,
      }),
    [workspaceEnum, grouping, trimmedFilter],
  );

  return useQuery({
    ...client.GetAndroidUtilizationTrends.query(request),
    enabled,
    staleTime: 60 * 1000,
    refetchInterval: 5 * 60 * 1000,
  });
};
