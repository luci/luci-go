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

import { fireEvent, render, screen } from '@testing-library/react';

import { AssignmentType } from '../utils/assignment_utils';
import { ASSIGNMENT_GLYPHS } from '../utils/graph_builder';

import { GraphLegend } from './graph_legend';

describe('GraphLegend', () => {
  it('starts hidden and toggles the legend card open and closed', () => {
    render(<GraphLegend />);

    const showButton = screen.getByRole('button', {
      name: 'Show graph legend',
    });
    expect(showButton).toHaveAttribute('aria-expanded', 'false');
    expect(screen.getByText('Legend')).toBeInTheDocument();
    expect(
      screen.queryByRole('region', { name: 'Graph legend' }),
    ).not.toBeInTheDocument();

    fireEvent.click(showButton);

    expect(
      screen.getByRole('region', { name: 'Graph legend' }),
    ).toBeInTheDocument();
    expect(screen.getByText('Dependency')).toBeInTheDocument();
    expect(
      screen.getByText(
        `${ASSIGNMENT_GLYPHS[AssignmentType.EDITING]} Stage plans check`,
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText(
        `${ASSIGNMENT_GLYPHS[AssignmentType.EXECUTION]} Stage executes check`,
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByTitle(
        "The stage produces the check's results once the check is WAITING.",
      ),
    ).toBeInTheDocument();
    expect(
      screen.getByText(/Stages stacked on top of a check execute that check\./),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole('button', { name: 'Hide graph legend' }));
    expect(
      screen.queryByRole('region', { name: 'Graph legend' }),
    ).not.toBeInTheDocument();
    expect(
      screen.getByRole('button', { name: 'Show graph legend' }),
    ).toHaveAttribute('aria-expanded', 'false');
  });
});
