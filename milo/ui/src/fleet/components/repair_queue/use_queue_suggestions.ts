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

import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useMemo } from 'react';

import { useFleetConsoleClient } from '@/fleet/hooks/prpc_clients';
import {
  DismissQueueSuggestionRequest,
  ListQueueSuggestionsRequest,
  Platform,
  QueueSuggestion,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

export const QUEUE_SUGGESTIONS_QUERY_KEY = ['ListQueueSuggestions'] as const;

export const getQueueSuggestionsQueryKey = (
  platform: Platform,
  siteId: string,
) => [...QUEUE_SUGGESTIONS_QUERY_KEY, platform, siteId] as const;

const EMPTY_SUGGESTIONS: readonly QueueSuggestion[] = [];

export interface UseQueueSuggestionsOptions {
  readonly platform: Platform;
  readonly siteId: string;
  readonly enabled?: boolean;
}

export const useQueueSuggestions = ({
  platform,
  siteId,
  enabled = true,
}: UseQueueSuggestionsOptions) => {
  const client = useFleetConsoleClient();
  const queryClient = useQueryClient();

  const queryKey = useMemo(
    () => getQueueSuggestionsQueryKey(platform, siteId),
    [platform, siteId],
  );

  const suggestionsQuery = useQuery({
    ...client.ListQueueSuggestions.query(
      ListQueueSuggestionsRequest.fromPartial({
        platform,
        siteId,
        includeResolved: false,
      }),
    ),
    queryKey,
    enabled,
  });

  const dismissMutation = useMutation({
    mutationFn: (id: string) =>
      client.DismissQueueSuggestion(
        DismissQueueSuggestionRequest.fromPartial({ id }),
      ),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: QUEUE_SUGGESTIONS_QUERY_KEY }),
  });

  return {
    platform,
    siteId,
    suggestions: suggestionsQuery.data?.suggestions ?? EMPTY_SUGGESTIONS,
    isLoading: suggestionsQuery.isLoading && enabled,
    isError: suggestionsQuery.isError,
    error: suggestionsQuery.error,
    dismissSuggestion: dismissMutation.mutateAsync,
    isDismissing: dismissMutation.isPending,
  };
};
