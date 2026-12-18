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

import { Box, Divider, Typography } from '@mui/material';
import { type ReactNode, useMemo } from 'react';
import { useNavigate } from 'react-router';

import { useFeatureFlag } from '@/common/feature_flags';
import { usePriorityRulesPermission } from '@/fleet/components/actions/shared/use_admin_task_permission';
import { QueueSuggestionsBanner } from '@/fleet/components/repair_queue/queue_suggestions_banner';
import { RepairSiteSelector } from '@/fleet/components/repair_queue/repair_site_selector';
import { useQueueSuggestions } from '@/fleet/components/repair_queue/use_queue_suggestions';
import { WorkforceActivityButton } from '@/fleet/components/repair_queue/workforce_activity_button';
import { SITE_PARAM_KEY } from '@/fleet/constants/param_keys';
import { generateRepairsWorkforceURL } from '@/fleet/constants/paths';
import { enableAndroidWorkforceActivity } from '@/fleet/features';
import { actionRowSx, surfaceCardSx } from '@/fleet/theme/recipes';
import { AndroidPageWorkspace, workspaces } from '@/fleet/workspaces';
import {
  ListAndroidRepairQueueRequest,
  Platform,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { AndroidMyRepairTasksActions } from './android_my_repair_tasks_actions';
import { AndroidPriorityRulesPanel } from './android_priority_rules_panel';
import { AndroidRepairQueueTable } from './android_repair_queue_table';
import { toAndroidWorkspaceEnum } from './android_workspace';
import { useAndroidRepairQueue } from './use_android_repair_queue';
import { useAndroidRepairSite } from './use_android_repair_site';

export interface AndroidRepairDashboardProps {
  workspace: AndroidPageWorkspace;
  headerAction?: ReactNode;
}

export const AndroidRepairDashboard = ({
  workspace,
  headerAction,
}: AndroidRepairDashboardProps) => {
  const navigate = useNavigate();
  const isWorkforceEnabled = useFeatureFlag(enableAndroidWorkforceActivity);
  const st = useAndroidRepairSite(workspace);
  const queueRequest = useMemo(
    () =>
      ListAndroidRepairQueueRequest.fromPartial({
        pageSize: 100,
        workspace: toAndroidWorkspaceEnum(workspace),
        siteId: st.siteId,
      }),
    [workspace, st.siteId],
  );
  const { inProgressCount } = useAndroidRepairQueue(queueRequest, {
    enabled: isWorkforceEnabled && !st.isSitePending,
  });
  const { hasPermission } = usePriorityRulesPermission();
  const canEdit = hasPermission === true;
  const suggestionPlatform =
    workspace === 'Pixel' ? Platform.PIXEL : Platform.ANDROID;
  const { suggestions, dismissSuggestion } = useQueueSuggestions({
    platform: suggestionPlatform,
    siteId: st.siteId,
    enabled: !st.isSitePending,
  });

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
          <Typography variant="h4">
            {workspace} Manual Repair Dashboard
          </Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mt: 0.5 }}>
            Configure rules and assign points to prioritize devices in the
            repair queue.
          </Typography>
        </div>
        {(st.isPhysicalSitesMode || headerAction || isWorkforceEnabled) && (
          <Box sx={{ ...actionRowSx, gap: 1.5 }}>
            {st.isPhysicalSitesMode && (
              <RepairSiteSelector
                value={st.siteId}
                options={st.siteOptions}
                onChange={st.setSiteId}
                manageSitesTo={st.manageSitesTo}
                triggerTestId="android-repair-site-select"
                optionTestIdPrefix="android-repair-site-option"
                manageSitesTestId="android-repair-manage-sites-link"
              />
            )}
            {headerAction}
            {isWorkforceEnabled && (
              <WorkforceActivityButton
                inProgressCount={inProgressCount}
                onClick={() =>
                  navigate({
                    pathname: generateRepairsWorkforceURL(
                      workspaces[workspace].baseUrl,
                    ),
                    search: st.siteId
                      ? `?${new URLSearchParams({ [SITE_PARAM_KEY]: st.siteId })}`
                      : '',
                  })
                }
              />
            )}
          </Box>
        )}
      </Box>

      <QueueSuggestionsBanner
        key={`${workspace}:${st.siteId}`}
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
            flex: '1 1 540px',
            minWidth: 0,
            ...surfaceCardSx,
            px: 2.5,
            py: 2,
          }}
        >
          <AndroidPriorityRulesPanel
            workspace={workspace}
            siteId={st.siteId}
            isSitePending={st.isSitePending}
          />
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
        <AndroidMyRepairTasksActions
          workspace={workspace}
          siteId={st.siteId}
          isSitePending={st.isSitePending}
        />
      </Box>

      <div css={{ marginTop: 16 }}>
        <AndroidRepairQueueTable
          workspace={workspace}
          siteId={st.siteId}
          isSitePending={st.isSitePending}
        />
      </div>
    </div>
  );
};
