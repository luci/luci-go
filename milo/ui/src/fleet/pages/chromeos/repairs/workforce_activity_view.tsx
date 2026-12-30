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

import { useCallback, useMemo } from 'react';
import { useLocation, useNavigate } from 'react-router';

import { RecoverableErrorBoundary } from '@/common/components/error_handling';
import { useFeatureFlag } from '@/common/feature_flags';
import { LoggedInBoundary } from '@/fleet/components/logged_in_boundary';
import { SharedWorkforceActivityView } from '@/fleet/components/repair_queue/workforce_activity_view';
import {
  CompletedRepairsLink,
  TimeframeOption,
  timeframeToCutoff,
  WorkforceActivityData,
  WorkforceTechnician,
} from '@/fleet/components/repair_queue/workforce_helpers';
import {
  CHROMEOS_PLATFORM,
  generateRepairsHistoryURL,
  generateRepairsURL,
  platformToURL,
} from '@/fleet/constants/paths';
import { enableChromeOsRepairHistory } from '@/fleet/features';
import { useCurrentPlatform } from '@/fleet/hooks/usePlatform';
import { FleetHelmet } from '@/fleet/layouts/fleet_helmet';
import { getFilterQueryString } from '@/fleet/utils/search_param';
import { TrackLeafRoutePageView } from '@/generic_libs/components/google_analytics';
import { useSyncedSearchParams } from '@/generic_libs/hooks/synced_search_params';
import {
  GetWorkforceActivityRequest,
  GetWorkforceActivityRequest_Timeframe,
  GetWorkforceActivityResponse,
  UnclaimRepairTaskRequest,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { LabSelector } from './lab_selector';
import { useUnclaimRepairTask } from './use_claim_repair_task';
import { buildRepairLabQuery, RepairLab, useRepairLab } from './use_repair_lab';
import { useWorkforceActivity } from './use_workforce_activity';

const CHROMEOS_TIMEFRAME_TO_PROTO: Record<
  TimeframeOption,
  GetWorkforceActivityRequest_Timeframe
> = {
  '1D': GetWorkforceActivityRequest_Timeframe.TIMEFRAME_1D,
  '7D': GetWorkforceActivityRequest_Timeframe.TIMEFRAME_7D,
  '30D': GetWorkforceActivityRequest_Timeframe.TIMEFRAME_30D,
  YTD: GetWorkforceActivityRequest_Timeframe.TIMEFRAME_YTD,
};

const TIMEFRAME_PARAM = 'timeframe';

function parseTimeframeParam(value: string | null): TimeframeOption {
  switch (value) {
    case '1D':
    case '7D':
    case '30D':
    case 'YTD':
      return value;
    default:
      return '1D';
  }
}

export interface WorkforceActivityViewProps {
  onBackToQueue?: () => void;
  lab?: RepairLab;
}

export const WorkforceActivityView = ({
  onBackToQueue,
  lab: labProp,
}: WorkforceActivityViewProps) => {
  const location = useLocation();
  const navigate = useNavigate();
  const currentPlatform = useCurrentPlatform();
  const isRepairHistoryEnabled = useFeatureFlag(enableChromeOsRepairHistory);
  const {
    lab: contextLab,
    isPending: isLabPending,
    searchParamKey,
  } = useRepairLab();
  const lab = labProp ?? contextLab;
  const workforceEnabled = labProp !== undefined || !isLabPending;
  const [searchParams, setSearchParams] = useSyncedSearchParams();
  const timeframe = parseTimeframeParam(searchParams.get(TIMEFRAME_PARAM));
  const setTimeframe = useCallback(
    (next: TimeframeOption) => {
      setSearchParams(
        (prev) => {
          const updated = new URLSearchParams(prev);
          if (next === '1D') {
            updated.delete(TIMEFRAME_PARAM);
          } else {
            updated.set(TIMEFRAME_PARAM, next);
          }
          return updated;
        },
        { replace: true },
      );
    },
    [setSearchParams],
  );

  const request = useMemo(
    () =>
      GetWorkforceActivityRequest.fromPartial({
        // TODO(b/572906043): Drop legacy lab once backend site_id rollout settles.
        lab,
        siteId: lab,
        timeframe: CHROMEOS_TIMEFRAME_TO_PROTO[timeframe],
      }),
    [lab, timeframe],
  );
  const { data, dataUpdatedAt, isPending, isError, error } =
    useWorkforceActivity(request, {
      enabled: workforceEnabled,
    });
  const viewData = useMemo(
    () => (data ? toWorkforceActivityData(data) : undefined),
    [data],
  );
  const cutoff = useMemo(
    () =>
      timeframeToCutoff(
        timeframe,
        dataUpdatedAt ? new Date(dataUpdatedAt) : new Date(),
      ),
    [timeframe, dataUpdatedAt],
  );
  const getCompletedRepairsLink = useCallback(
    (tech: WorkforceTechnician): CompletedRepairsLink | undefined => {
      if (!isRepairHistoryEnabled || !tech.email) {
        return undefined;
      }
      const baseParams = new URLSearchParams();
      if (lab) {
        baseParams.set(searchParamKey, lab);
      }
      const query = getFilterQueryString(
        {
          claimed_by: [tech.email],
          closed_at: { min: cutoff },
        },
        baseParams,
      );
      const basePath = generateRepairsHistoryURL(
        currentPlatform ? platformToURL(currentPlatform) : CHROMEOS_PLATFORM,
      );
      return {
        to: `${basePath}${query}`,
        state: { returnTo: `${location.pathname}${location.search}` },
      };
    },
    [
      isRepairHistoryEnabled,
      lab,
      searchParamKey,
      cutoff,
      currentPlatform,
      location.pathname,
      location.search,
    ],
  );
  const { mutateAsync: unclaimTask, isPending: isUnclaimPending } =
    useUnclaimRepairTask();

  return (
    <SharedWorkforceActivityView
      data={viewData}
      isPending={isPending || !workforceEnabled}
      isError={isError}
      error={error}
      timeframe={timeframe}
      onTimeframeChange={setTimeframe}
      onBackToQueue={
        onBackToQueue ??
        (() =>
          navigate(
            generateRepairsURL(
              currentPlatform
                ? platformToURL(currentPlatform)
                : CHROMEOS_PLATFORM,
            ) + buildRepairLabQuery(lab, searchParamKey),
          ))
      }
      onUnclaimTask={(taskId) =>
        unclaimTask(UnclaimRepairTaskRequest.fromPartial({ taskId }))
      }
      isUnclaimPending={isUnclaimPending}
      getCompletedRepairsLink={getCompletedRepairsLink}
      headerActions={<LabSelector value={labProp} />}
    />
  );
};

export function Component() {
  return (
    <TrackLeafRoutePageView contentGroup="fleet-console-chromeos-repairs-workforce">
      <FleetHelmet pageTitle="ChromeOS Workforce Activity" />
      <RecoverableErrorBoundary key="fleet-chromeos-repairs-workforce">
        <LoggedInBoundary>
          <div
            css={{
              margin: '24px',
              paddingBottom: '40px',
            }}
          >
            <WorkforceActivityView />
          </div>
        </LoggedInBoundary>
      </RecoverableErrorBoundary>
    </TrackLeafRoutePageView>
  );
}

export default Component;

function toWorkforceActivityData(
  resp: GetWorkforceActivityResponse,
): WorkforceActivityData {
  return {
    activeRepairers: resp.activeRepairers,
    totalPriorityPointsCleared: resp.totalPriorityPointsCleared,
    avgQueuePickupRank: resp.avgQueuePickupRank,
    inProgressRepairs: resp.inProgressRepairs,
    avgRepairTime: resp.avgRepairTime,
    technicians: resp.technicians.map((tech) => ({
      id: tech.id,
      name: tech.name,
      email: tech.email,
      claimedDevices: tech.claimedDuts.map((dut) => ({
        deviceId: dut.dutId,
        score: dut.score,
        duration: dut.duration,
        taskId: dut.taskId,
      })),
      priorityScoreCleared: tech.priorityScoreCleared,
      avgPtsPerDevice: tech.avgPtsPerDut,
      avgQueuePickupRank: tech.avgQueuePickupRank,
      completedRepairs: tech.completedRepairs,
      avgDuration: tech.avgDuration,
    })),
  };
}
