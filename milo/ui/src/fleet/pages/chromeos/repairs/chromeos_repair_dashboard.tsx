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

import HistoryIcon from '@mui/icons-material/History';
import { Box, Button, Divider, Typography } from '@mui/material';
import { useMemo } from 'react';
import { useLocation, useNavigate } from 'react-router';

import { RecoverableErrorBoundary } from '@/common/components/error_handling';
import { useFeatureFlag } from '@/common/feature_flags';
import { usePriorityRulesPermission } from '@/fleet/components/actions/shared/use_admin_task_permission';
import { LoggedInBoundary } from '@/fleet/components/logged_in_boundary';
import { MyRepairTasksActions } from '@/fleet/components/repair_queue/my_repair_tasks_actions';
import { QueueSuggestionsBanner } from '@/fleet/components/repair_queue/queue_suggestions_banner';
import { useQueueSuggestions } from '@/fleet/components/repair_queue/use_queue_suggestions';
import { WorkforceActivityButton } from '@/fleet/components/repair_queue/workforce_activity_button';
import {
  CHROMEOS_PLATFORM,
  generateRepairsHistoryURL,
  generateRepairsWorkforceURL,
  platformToURL,
} from '@/fleet/constants/paths';
import { enableChromeOsRepairHistory } from '@/fleet/features';
import { useCurrentPlatform } from '@/fleet/hooks/usePlatform';
import { FleetHelmet } from '@/fleet/layouts/fleet_helmet';
import { surfaceCardSx } from '@/fleet/theme/recipes';
import { iconSizes } from '@/fleet/theme/tokens';
import { TrackLeafRoutePageView } from '@/generic_libs/components/google_analytics';
import {
  ListRepairQueueRequest,
  Platform,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { ActiveIrmTable } from './active_irm_table';
import { ChromeOSRepairTable } from './chromeos_repair_table';
import { LabSelector } from './lab_selector';
import { PriorityRulesPanel } from './priority_rules_panel';
import { buildRepairLabQuery, useRepairLab } from './use_repair_lab';
import { useRepairQueue } from './use_repair_queue';

export const ChromeOSRepairDashboard = () => {
  const location = useLocation();
  const navigate = useNavigate();
  const currentPlatform = useCurrentPlatform();
  const isRepairHistoryEnabled = useFeatureFlag(enableChromeOsRepairHistory);
  const { lab, isPending, searchParamKey } = useRepairLab();

  const request = useMemo(
    () =>
      ListRepairQueueRequest.fromPartial({
        pageSize: 100,
        pageToken: '',
        // TODO(b/572906043): Drop legacy lab once backend site_id rollout settles.
        lab,
        siteId: lab,
      }),
    [lab],
  );

  const queueQuery = useRepairQueue(request, { enabled: !isPending });
  const { hasPermission } = usePriorityRulesPermission();
  const canEdit = hasPermission === true;
  const { suggestions, dismissSuggestion } = useQueueSuggestions({
    platform: Platform.CHROMEOS,
    siteId: lab,
    enabled: !isPending,
  });

  const inProgressCount =
    !isPending &&
    !queueQuery.isError &&
    !queueQuery.isPlaceholderData &&
    queueQuery.data
      ? queueQuery.data.inProgressCount
      : null;

  return (
    <div
      css={{
        margin: '24px',
        paddingBottom: '40px',
      }}
    >
      <Box
        sx={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'flex-start',
          flexWrap: 'wrap',
          gap: 2,
          mb: 2,
        }}
      >
        <div>
          <Typography variant="h4">ChromeOS Manual Repair Dashboard</Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
            Configure rules and assign points to prioritize devices in the
            repair queue.
          </Typography>
        </div>

        <Box
          sx={{
            display: 'flex',
            alignItems: 'center',
            gap: 2,
            flexWrap: 'wrap',
          }}
        >
          <LabSelector />
          <WorkforceActivityButton
            inProgressCount={inProgressCount}
            onClick={() =>
              navigate(
                generateRepairsWorkforceURL(
                  currentPlatform
                    ? platformToURL(currentPlatform)
                    : CHROMEOS_PLATFORM,
                ) + buildRepairLabQuery(lab, searchParamKey),
              )
            }
          />
          {isRepairHistoryEnabled && (
            <Button
              variant="toolbar"
              startIcon={<HistoryIcon sx={{ fontSize: iconSizes.control }} />}
              onClick={() =>
                navigate(
                  generateRepairsHistoryURL(
                    currentPlatform
                      ? platformToURL(currentPlatform)
                      : CHROMEOS_PLATFORM,
                  ) + buildRepairLabQuery(lab, searchParamKey),
                  {
                    state: {
                      returnTo: `${location.pathname}${location.search}`,
                    },
                  },
                )
              }
            >
              Repair history
            </Button>
          )}
        </Box>
      </Box>

      <QueueSuggestionsBanner
        key={lab}
        suggestions={suggestions}
        onDismiss={dismissSuggestion}
        canDismiss={canEdit}
        isPermissionLoading={hasPermission === null}
      />

      <Box
        sx={{
          display: 'flex',
          flexWrap: 'wrap',
          alignItems: 'flex-start',
          width: '100%',
          gap: 3,
        }}
      >
        <Box
          sx={{
            flex: '1.2 1 520px',
            minWidth: 0,
            ...surfaceCardSx,
            px: 2.5,
            py: 2,
          }}
        >
          <PriorityRulesPanel />
        </Box>
        <Box
          sx={{
            flex: '1 1 480px',
            minWidth: 0,
            ...surfaceCardSx,
            px: 2.5,
            py: 2,
          }}
        >
          <ActiveIrmTable />
        </Box>
      </Box>

      <Divider sx={{ mt: 4, mb: 4 }} />

      <Box
        sx={{
          display: 'flex',
          justifyContent: 'space-between',
          alignItems: 'flex-end',
          flexWrap: 'wrap',
          gap: 2,
        }}
      >
        <div>
          <Typography variant="h6">Prioritized Manual Repair Queue</Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
            Devices ranked by total priority score. Hover over a score to view
            matching rules.
          </Typography>
        </div>
        <MyRepairTasksActions
          items={isPending ? undefined : queueQuery.data?.repairQueueItems}
          platformBaseUrl={CHROMEOS_PLATFORM}
        />
      </Box>

      <div css={{ marginTop: 16 }}>
        <ChromeOSRepairTable />
      </div>
    </div>
  );
};

export const ChromeOsRepairDashboard = ChromeOSRepairDashboard;

export function Component() {
  return (
    <TrackLeafRoutePageView contentGroup="fleet-console-chromeos-repairs">
      <FleetHelmet pageTitle="ChromeOS Repairs" />
      <RecoverableErrorBoundary key="fleet-chromeos-repairs">
        <LoggedInBoundary>
          <ChromeOSRepairDashboard />
        </LoggedInBoundary>
      </RecoverableErrorBoundary>
    </TrackLeafRoutePageView>
  );
}
