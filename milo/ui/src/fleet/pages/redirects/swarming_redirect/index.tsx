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

import { Alert, AlertTitle, Link } from '@mui/material';
import { useQuery } from '@tanstack/react-query';
import { Navigate, useParams } from 'react-router';

import { RecoverableErrorBoundary } from '@/common/components/error_handling';
import { genFeedbackUrl } from '@/common/tools/utils';
import { FEEDBACK_BUGANIZER_BUG_ID } from '@/fleet/constants/feedback';
import { useFleetConsoleClient } from '@/fleet/hooks/prpc_clients';
import { FleetHelmet } from '@/fleet/layouts/fleet_helmet';
import { DEVICE_TASKS_SWARMING_HOST } from '@/fleet/utils/builds';
import { TrackLeafRoutePageView } from '@/generic_libs/components/google_analytics';
import { useSyncedSearchParams } from '@/generic_libs/hooks/synced_search_params';
import { Platform } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';
import { useBotsClient } from '@/swarming/hooks/prpc_clients';

import { useBrowserDeviceDimensions } from '../../device_list_page/browser/use_browser_device_dimensions';
import { useDeviceDimensions } from '../../device_list_page/common/use_device_dimensions';

import { getRedirectAddress } from './get_redirect_address';

export function SwarmingRedirect() {
  const params = useParams();
  const [searchParams] = useSyncedSearchParams();

  const platform = searchParams.get('platform') || 'chromeos';
  const isBrowser = platform === 'chromium';

  const chromeosDimensions = useDeviceDimensions({
    platform: Platform.CHROMEOS,
  });
  const browserDimensions = useBrowserDeviceDimensions();

  const dimensionQuery = isBrowser ? browserDimensions : chromeosDimensions;

  const swarmingClient = useBotsClient(DEVICE_TASKS_SWARMING_HOST);
  const fleetConsoleClient = useFleetConsoleClient();

  const q = useQuery({
    queryKey: [
      params['*'],
      searchParams,
      swarmingClient,
      fleetConsoleClient,
      platform,
    ],
    queryFn: () =>
      getRedirectAddress(
        params['*'],
        searchParams,
        swarmingClient,
        fleetConsoleClient,
        Object.keys(dimensionQuery.data?.baseDimensions || {}),
        platform,
      ),
    enabled: dimensionQuery.isSuccess,
  });

  if (q.isPending) return 'Redirecting...';

  if (q.isError || dimensionQuery.isError)
    return (
      <Alert severity="error">
        <AlertTitle>Error with redirection</AlertTitle>
        <p>{q.error instanceof Error ? q.error.message : 'Unknown error'}</p>
        <p>
          If you believe that this should have worked, let us know by submitting
          your{' '}
          <Link
            href={genFeedbackUrl({
              bugComponent: FEEDBACK_BUGANIZER_BUG_ID,
              errMsg: `Error with redirection`,
            })}
            target="_blank"
          >
            feedback
          </Link>
          !
        </p>
      </Alert>
    );

  return <Navigate to={q.data} replace />;
}

export function Component() {
  return (
    <TrackLeafRoutePageView contentGroup="fleet-console-swarming-redirect">
      <FleetHelmet pageTitle="Swarming redirect" />
      <RecoverableErrorBoundary
        // See the documentation for `<LoginPage />` for why we handle error
        // this way.
        key="fleet-swarming-redirect-page"
      >
        <SwarmingRedirect />
      </RecoverableErrorBoundary>
    </TrackLeafRoutePageView>
  );
}
