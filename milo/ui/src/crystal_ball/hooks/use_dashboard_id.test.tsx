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

import { renderHook } from '@testing-library/react';
import { ReactNode } from 'react';
import { useParams } from 'react-router';

import { DashboardIdContext } from '@/crystal_ball/context/dashboard_id_context';
import { useDashboardId } from '@/crystal_ball/hooks/use_dashboard_id';

jest.mock('react-router', () => ({
  ...jest.requireActual('react-router'),
  useParams: jest.fn(),
}));

describe('useDashboardId', () => {
  it('prefers the ID provided by DashboardIdContext', () => {
    jest.mocked(useParams).mockReturnValue({ dashboardId: 'from-route' });
    const wrapper = ({ children }: { children: ReactNode }) => (
      <DashboardIdContext.Provider value="from-context">
        {children}
      </DashboardIdContext.Provider>
    );
    const { result } = renderHook(() => useDashboardId(), { wrapper });
    expect(result.current).toBe('from-context');
  });

  it('falls back to the route param', () => {
    jest.mocked(useParams).mockReturnValue({ dashboardId: 'from-route' });
    const { result } = renderHook(() => useDashboardId());
    expect(result.current).toBe('from-route');
  });

  it('is undefined when neither is set', () => {
    jest.mocked(useParams).mockReturnValue({});
    const { result } = renderHook(() => useDashboardId());
    expect(result.current).toBeUndefined();
  });
});
