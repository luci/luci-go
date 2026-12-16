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

import { fireEvent, render, screen, within } from '@testing-library/react';

import { WorkPlan } from '@/proto/turboci/graph/orchestrator/v1/workplan.pb';

import { InspectorPanel } from './inspector_panel';
import { RenderMode } from './types';
import { WorkplanDetails } from './workplan_details';

describe('WorkplanDetails', () => {
  it('renders workplan metadata with static workflow name', () => {
    const workplan = WorkPlan.fromPartial({
      identifier: { id: '12345' },
      realm: 'android:ci',
      workflowName: 'android_presubmit',
      version: { ts: '2026-07-23T10:00:00Z' },
      stages: [
        { identifier: { id: 's1', isWorknode: false } },
        { identifier: { id: 's2', isWorknode: true } },
      ],
      checks: [{ identifier: { id: 'c1' } }],
    });

    render(<WorkplanDetails workplan={workplan} />);

    expect(
      within(screen.getByText('ID').parentElement!).getByText('L12345'),
    ).toBeInTheDocument();
    expect(
      within(screen.getByText('Realm').parentElement!).getByText('android:ci'),
    ).toBeInTheDocument();
    expect(
      within(screen.getByText('Workflow Name').parentElement!).getByText(
        'android_presubmit',
      ),
    ).toBeInTheDocument();
    expect(screen.getByText('Version')).toBeInTheDocument();
    expect(
      within(screen.getByText('Version').parentElement!).queryByText('N/A'),
    ).not.toBeInTheDocument();
    expect(
      within(screen.getByText('Stages').parentElement!).getByText('2'),
    ).toBeInTheDocument();
    expect(
      within(screen.getByText('Checks').parentElement!).getByText('1'),
    ).toBeInTheDocument();
  });

  it('labels dynamic workflow name clearly', () => {
    const workplan = WorkPlan.fromPartial({
      identifier: { id: '999' },
      realm: 'chromium:try',
      dynamicWorkflowName: 'custom-adhoc-workflow',
    });

    render(<WorkplanDetails workplan={workplan} />);

    expect(
      within(
        screen.getByText('Workflow Name (Dynamic)').parentElement!,
      ).getByText('custom-adhoc-workflow'),
    ).toBeInTheDocument();
  });

  it('renders N/A for missing optional fields and 0 for empty counts', () => {
    const workplan = WorkPlan.fromPartial({
      identifier: { id: 'empty-wp' },
      stages: [],
      checks: [],
    });

    render(<WorkplanDetails workplan={workplan} />);

    expect(
      within(screen.getByText('Realm').parentElement!).getByText('N/A'),
    ).toBeInTheDocument();
    expect(
      within(screen.getByText('Workflow Name').parentElement!).getByText('N/A'),
    ).toBeInTheDocument();
    expect(
      within(screen.getByText('Version').parentElement!).getByText('N/A'),
    ).toBeInTheDocument();
    expect(
      within(screen.getByText('Stages').parentElement!).getByText('0'),
    ).toBeInTheDocument();
    expect(
      within(screen.getByText('Checks').parentElement!).getByText('0'),
    ).toBeInTheDocument();
  });

  it('renders Raw JSON mode without checks and stages arrays', () => {
    const workplan = WorkPlan.fromPartial({
      identifier: { id: '42' },
      realm: 'android:ci',
      workflowName: 'presubmit',
      version: { ts: '2026-07-23T10:00:00Z' },
      stages: [{ identifier: { id: 'huge-stage', isWorknode: false } }],
      checks: [{ identifier: { id: 'huge-check' } }],
    });

    render(
      <WorkplanDetails workplan={workplan} renderMode={RenderMode.Json} />,
    );

    const pre = screen.getByText(/"workflowName": "presubmit"/);
    expect(pre).toBeInTheDocument();
    expect(pre.textContent).toContain('"realm": "android:ci"');
    expect(pre.textContent).not.toContain('huge-stage');
    expect(pre.textContent).not.toContain('huge-check');
  });

  it('renders inside InspectorPanel with Workplan Details title and Raw JSON toggle', () => {
    const workplan = WorkPlan.fromPartial({
      identifier: { id: '777' },
      realm: 'android:ci',
      workflowName: 'android_presubmit',
    });
    const onClose = jest.fn();

    render(
      <InspectorPanel nodeId="L777" viewData={workplan} onClose={onClose} />,
    );

    expect(screen.getByText('Workplan Details')).toBeInTheDocument();
    expect(screen.getByText('android:ci')).toBeInTheDocument();

    fireEvent.click(screen.getByLabelText('Raw JSON'));
    expect(
      screen.getByText(/"workflowName": "android_presubmit"/),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'close inspector' }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
