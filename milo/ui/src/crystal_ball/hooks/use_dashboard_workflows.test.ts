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

import { act, renderHook } from '@testing-library/react';

import * as useDashboardStateApi from '@/crystal_ball/hooks/use_dashboard_state_api';
import { useGenerateDashboardWorkflow } from '@/crystal_ball/hooks/use_dashboard_workflows';
import { CRYSTAL_BALL_ROUTES } from '@/crystal_ball/routes';
import { createMockMutationResult } from '@/crystal_ball/tests';
import { DashboardState } from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

const mockNavigate = jest.fn();
jest.mock('react-router', () => ({
  ...jest.requireActual('react-router'),
  useNavigate: () => mockNavigate,
}));

jest.mock('@/crystal_ball/hooks/use_dashboard_state_api', () => ({
  ...jest.requireActual('@/crystal_ball/hooks/use_dashboard_state_api'),
  useCreateDashboardState: jest.fn(),
  useGenerateDashboardState: jest.fn(),
}));

describe('useGenerateDashboardWorkflow', () => {
  beforeEach(() => {
    jest.clearAllMocks();
  });

  it('allowlists generated fields and resets isPublic and server metadata to defaults', async () => {
    const mockGenerateAsync = jest.fn().mockResolvedValue({
      dashboardState: DashboardState.fromPartial({
        name: 'dashboardStates/server-forged',
        displayName: 'Generated Dashboard',
        description: 'Generated description',
        uid: 'forged-uid',
        etag: 'forged-etag',
        annotations: { forged: 'value' },
        createTime: '2026-01-01T00:00:00Z',
        updateTime: '2026-01-01T00:00:00Z',
        deleteTime: '2026-01-01T00:00:00Z',
        purgeTime: '2026-01-01T00:00:00Z',
        reconciling: true,
        revisionId: 'rev-999',
        revisionCreateTime: '2026-01-01T00:00:00Z',
        isPublic: true,
        starred: true,
      }),
    });
    const mockCreateAsync = jest.fn().mockResolvedValue({
      response: { name: 'dashboardStates/gen123' },
    });

    jest
      .mocked(useDashboardStateApi.useGenerateDashboardState)
      .mockReturnValue(
        createMockMutationResult({ mutateAsync: mockGenerateAsync }),
      );
    jest
      .mocked(useDashboardStateApi.useCreateDashboardState)
      .mockReturnValue(
        createMockMutationResult({ mutateAsync: mockCreateAsync }),
      );

    const { result } = renderHook(() => useGenerateDashboardWorkflow());

    await act(async () => {
      await result.current.generateDashboard({
        metricKeys: ['cpu_usage'],
        prompt: 'Create a CPU dashboard',
      });
    });

    expect(mockCreateAsync).toHaveBeenCalledWith(
      expect.objectContaining({
        dashboardState: expect.objectContaining({
          name: '',
          displayName: 'Generated Dashboard',
          description: 'Generated description',
          uid: '',
          etag: '',
          annotations: {},
          createTime: undefined,
          updateTime: undefined,
          deleteTime: undefined,
          purgeTime: undefined,
          reconciling: false,
          revisionId: '',
          revisionCreateTime: undefined,
          isPublic: false,
          starred: false,
        }),
      }),
    );
    expect(mockNavigate).toHaveBeenCalledWith(
      CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL('gen123'),
    );
  });
});
