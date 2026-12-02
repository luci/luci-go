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
  CreatePriorityRuleRequest,
  DeletePriorityRuleRequest,
  ListPriorityRulesResponse,
  PriorityRule,
  UpdatePriorityRuleRequest,
} from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { useRepairLab } from './use_repair_lab';
import { REPAIR_QUEUE_QUERY_KEY } from './use_repair_queue';

export const PRIORITY_RULES_QUERY_KEY = ['ListPriorityRules'] as const;

export const getPriorityRulesQueryKey = (lab: string) =>
  [...PRIORITY_RULES_QUERY_KEY, lab] as const;

const EMPTY_RULES: readonly PriorityRule[] = [];

export const usePriorityRules = (labProp?: string) => {
  const { lab: contextLab, isPending: isLabPending } = useRepairLab();
  const lab = labProp ?? contextLab;
  const enabled = labProp !== undefined || !isLabPending;
  const client = useFleetConsoleClient();
  const queryClient = useQueryClient();

  const queryKey = useMemo(() => getPriorityRulesQueryKey(lab), [lab]);

  const rulesQuery = useQuery({
    // TODO(b/572906043): Drop legacy lab once backend site_id rollout settles.
    ...client.ListPriorityRules.query({ lab, siteId: lab }),
    queryKey,
    enabled,
  });

  const invalidateRepairQueueQueries = () => {
    queryClient.invalidateQueries({
      queryKey: REPAIR_QUEUE_QUERY_KEY,
    });
  };

  const createRuleMutation = useMutation({
    mutationFn: (req: CreatePriorityRuleRequest) => {
      const priorityRule = req.priorityRule
        ? {
            ...req.priorityRule,
            // TODO(b/572906043): Drop legacy lab once backend site_id rollout settles.
            lab: req.priorityRule.lab || lab,
            siteId: req.priorityRule.siteId || req.priorityRule.lab || lab,
          }
        : undefined;
      return client.CreatePriorityRule({ ...req, priorityRule });
    },
    onSettled: () => {
      queryClient.invalidateQueries({ queryKey });
      invalidateRepairQueueQueries();
    },
  });

  const updateRuleMutation = useMutation({
    mutationFn: (req: UpdatePriorityRuleRequest) =>
      client.UpdatePriorityRule(req),
    onMutate: async (updatedReq) => {
      await queryClient.cancelQueries({ queryKey });
      const previousData =
        queryClient.getQueryData<ListPriorityRulesResponse>(queryKey);
      if (previousData) {
        queryClient.setQueryData<ListPriorityRulesResponse>(queryKey, {
          ...previousData,
          priorityRules: previousData.priorityRules.map((rule) => {
            if (rule.id === updatedReq.id) {
              return {
                ...rule,
                expressionAip160:
                  updatedReq.expressionAip160 !== undefined
                    ? updatedReq.expressionAip160
                    : rule.expressionAip160,
                weight:
                  updatedReq.weight !== undefined
                    ? updatedReq.weight
                    : rule.weight,
                lab: rule.lab || lab,
                siteId: rule.siteId || rule.lab || lab,
              };
            }
            return rule;
          }),
        });
      }
      return { previousData };
    },
    onError: (_err, _variables, context) => {
      if (context?.previousData) {
        queryClient.setQueryData(queryKey, context.previousData);
      }
    },
    onSettled: () => {
      queryClient.invalidateQueries({ queryKey });
      invalidateRepairQueueQueries();
    },
  });

  const deleteRuleMutation = useMutation({
    mutationFn: (req: DeletePriorityRuleRequest) =>
      client.DeletePriorityRule(req),
    onMutate: async (deleteReq) => {
      await queryClient.cancelQueries({ queryKey });
      const previousData =
        queryClient.getQueryData<ListPriorityRulesResponse>(queryKey);
      if (previousData) {
        queryClient.setQueryData<ListPriorityRulesResponse>(queryKey, {
          ...previousData,
          priorityRules: previousData.priorityRules.filter(
            (rule) => rule.id !== deleteReq.id,
          ),
        });
      }
      return { previousData };
    },
    onError: (_err, _variables, context) => {
      if (context?.previousData) {
        queryClient.setQueryData(queryKey, context.previousData);
      }
    },
    onSettled: () => {
      queryClient.invalidateQueries({ queryKey });
      invalidateRepairQueueQueries();
    },
  });

  return {
    lab,
    rules: rulesQuery.data?.priorityRules ?? EMPTY_RULES,
    isLoading: rulesQuery.isLoading || !enabled,
    isError: rulesQuery.isError,
    error: rulesQuery.error,
    refetch: rulesQuery.refetch,
    createRule: createRuleMutation.mutateAsync,
    isCreating: createRuleMutation.isPending,
    createError: createRuleMutation.error,
    updateRule: updateRuleMutation.mutateAsync,
    isUpdating: updateRuleMutation.isPending,
    updateError: updateRuleMutation.error,
    deleteRule: deleteRuleMutation.mutateAsync,
    isDeleting: deleteRuleMutation.isPending,
    deleteError: deleteRuleMutation.error,
  };
};
