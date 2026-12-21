// Copyright 2024 The LUCI Authors.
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

import createCache from '@emotion/cache';
import { cleanup, render, screen } from '@testing-library/react';

import { OutputClusterEntry } from '@/analysis/types';

import { AssociatedBugsBadge } from './associated_bugs_badge';

const cluster1: OutputClusterEntry = {
  clusterId: {
    algorithm: 'rule',
    id: 'cluster1',
  },
  bug: {
    system: 'buganizer',
    id: '1234',
    linkText: 'b/1234',
    url: 'http://b/1234',
  },
};

const cluster2: OutputClusterEntry = {
  clusterId: {
    algorithm: 'rule',
    id: 'cluster2',
  },
  bug: {
    system: 'buganizer',
    id: '5678',
    linkText: 'b/5678',
    url: 'http://b/5678',
  },
};

const cluster3: OutputClusterEntry = {
  clusterId: {
    algorithm: 'rule',
    id: 'cluster3',
  },
  bug: {
    system: 'buganizer',
    id: '1234',
    linkText: 'b/1234',
    url: 'http://b/1234',
  },
};

describe('<AssociatedBugsBadge />', () => {
  afterEach(() => {
    cleanup();
  });

  it('should remove duplicated bugs', async () => {
    render(
      <AssociatedBugsBadge
        project="proj"
        clusters={[cluster1, cluster2, cluster3]}
      />,
    );

    const badges = screen.getAllByTestId('associated-bugs-badge');
    expect(badges).toHaveLength(2);
    expect(badges[0]).toHaveTextContent('b/1234');
    expect(badges[1]).toHaveTextContent('b/5678');
  });

  it('should not create a body Emotion cache or adopt document styles when cache is omitted', () => {
    const container = document.createElement('div');
    const foreignStyle = document.createElement('style');
    foreignStyle.setAttribute(
      'data-emotion',
      'milo-associated-bugs-badge-react injected',
    );
    foreignStyle.textContent = 'body { color: red; }';
    container.appendChild(foreignStyle);
    document.body.appendChild(container);

    try {
      const { rerender } = render(
        <AssociatedBugsBadge project="proj" clusters={[cluster1]} />,
      );
      rerender(
        <AssociatedBugsBadge project="proj" clusters={[cluster1, cluster2]} />,
      );

      // The foreign style tag must remain in its original container and never
      // be reparented directly into document.body.
      expect(foreignStyle.parentNode).toBe(container);
      expect(
        document.body.querySelectorAll(
          ':scope > style[data-emotion^="milo-associated-bugs-badge-react"]',
        ),
      ).toHaveLength(0);
    } finally {
      container.remove();
    }
  });

  it('should inject styles into an explicit cache container when provided', () => {
    const styleContainer = document.createElement('div');
    document.body.appendChild(styleContainer);
    const cache = createCache({
      key: 'milo-associated-bugs-badge-test',
      container: styleContainer,
    });

    try {
      render(
        <AssociatedBugsBadge
          project="proj"
          clusters={[cluster1]}
          cache={cache}
        />,
      );

      expect(
        styleContainer.querySelectorAll(
          'style[data-emotion="milo-associated-bugs-badge-test"]',
        ).length,
      ).toBeGreaterThan(0);
    } finally {
      styleContainer.remove();
    }
  });
});
