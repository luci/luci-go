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

import {
  DismissQueueSuggestionRequest,
  DismissQueueSuggestionResponse,
  FleetConsole,
  ListQueueSuggestionsRequest,
  ListQueueSuggestionsResponse,
  Platform,
  QueueSuggestion,
  QueueSuggestionStatus,
} from '../../../proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { rpc, RpcJsonHandler } from './fake_priority_rules';

const normalizeSite = (raw?: string) => {
  const norm = (raw ?? '').trim().toLowerCase();
  return norm === 'all' ? '' : norm;
};

export function createQueueSuggestionsFake() {
  let suggestions: QueueSuggestion[] = [];

  const service: Pick<
    FleetConsole,
    'ListQueueSuggestions' | 'DismissQueueSuggestion'
  > = {
    async ListQueueSuggestions(req: ListQueueSuggestionsRequest) {
      const siteId = normalizeSite(req.siteId);
      const filtered = suggestions.filter((s) => {
        const sSite = normalizeSite(s.siteId);
        if (siteId === '' ? sSite !== '' : sSite !== siteId && sSite !== '') {
          return false;
        }
        if (
          req.platform !== Platform.UNSPECIFIED &&
          s.platform !== Platform.UNSPECIFIED &&
          s.platform !== req.platform
        ) {
          return false;
        }
        if (
          !req.includeResolved &&
          s.status !== QueueSuggestionStatus.QUEUE_SUGGESTION_STATUS_PENDING
        ) {
          return false;
        }
        return true;
      });
      return ListQueueSuggestionsResponse.create({ suggestions: filtered });
    },

    async DismissQueueSuggestion(req: DismissQueueSuggestionRequest) {
      const existing = suggestions.find((s) => s.id === req.id);
      if (!existing) {
        throw new Error(`Queue suggestion ${req.id} not found`);
      }
      const updated: QueueSuggestion = {
        ...existing,
        status: QueueSuggestionStatus.QUEUE_SUGGESTION_STATUS_DISMISSED,
      };
      suggestions = suggestions.map((s) => (s.id === req.id ? updated : s));
      return DismissQueueSuggestionResponse.create({ suggestion: updated });
    },
  };

  return {
    ...service,
    handlers: {
      ListQueueSuggestions: rpc(
        ListQueueSuggestionsRequest,
        ListQueueSuggestionsResponse,
        service.ListQueueSuggestions,
      ),
      DismissQueueSuggestion: rpc(
        DismissQueueSuggestionRequest,
        DismissQueueSuggestionResponse,
        service.DismissQueueSuggestion,
      ),
    } satisfies Record<string, RpcJsonHandler>,
    seed(initial: readonly QueueSuggestion[]) {
      suggestions = initial.map((s) => QueueSuggestion.create(s));
    },
    getSuggestions(): readonly QueueSuggestion[] {
      return suggestions;
    },
  };
}
