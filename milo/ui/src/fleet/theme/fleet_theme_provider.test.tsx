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

import * as fs from 'fs';
import * as path from 'path';

import { fireEvent, render, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router';

import { SettingsMenu } from '../layouts/settings_menu';

import { FLEET_THEME_STORAGE_KEY } from './fleet_theme_context';
import { FleetThemeProvider } from './fleet_theme_provider';
import { ThemeToggleButton } from './theme_toggle_button';

const mockTrackEvent = jest.fn();

jest.mock('@/fleet/hooks/use_fleet_analytics', () => ({
  useFleetAnalytics: () => ({
    trackEvent: mockTrackEvent,
    trackExternalLinkClick: jest.fn(),
  }),
}));

jest.mock('@/common/components/version_control', () => ({
  VersionControlIcon: () => <span />,
  useSwitchVersion: () => jest.fn(),
  ROLLBACK_DURATION_WEEK: 2,
}));

jest.mock('@/common/components/version_info', () => ({
  VersionInfo: () => <li>Version: test</li>,
}));

function setPrefersDark(matches: boolean) {
  Object.defineProperty(window, 'matchMedia', {
    writable: true,
    configurable: true,
    value: jest.fn().mockImplementation((query: string) => ({
      matches: query === '(prefers-color-scheme: dark)' ? matches : false,
      media: query,
      onchange: null,
      addListener: jest.fn(),
      removeListener: jest.fn(),
      addEventListener: jest.fn(),
      removeEventListener: jest.fn(),
      dispatchEvent: jest.fn(),
    })),
  });
}

type Specificity = readonly [number, number, number];

const compareSpecificity = (x: Specificity, y: Specificity): number =>
  x[0] - y[0] || x[1] - y[1] || x[2] - y[2];

function selectorSpecificity(raw: string): Specificity {
  let a = 0;
  let b = 0;
  let c = 0;
  let s = raw.trim();
  const fnRe = /:(not|is|has|where)\(([^()]*)\)/g;
  while (fnRe.test(s)) {
    fnRe.lastIndex = 0;
    s = s.replace(fnRe, (_, fn: string, inner: string) => {
      if (fn === 'where') return ' ';
      let best: Specificity = [0, 0, 0];
      for (const part of inner.split(',')) {
        const sp = selectorSpecificity(part);
        if (compareSpecificity(sp, best) > 0) best = sp;
      }
      a += best[0];
      b += best[1];
      c += best[2];
      return ' ';
    });
  }
  s = s.replace(/::[a-zA-Z-]+/g, () => {
    c += 1;
    return '';
  });
  s = s.replace(/#[a-zA-Z0-9_-]+/g, () => {
    a += 1;
    return '';
  });
  s = s.replace(
    /\[[^\]]+\]|\.[a-zA-Z0-9_-]+|:[a-zA-Z-]+(?:\([^)]*\))?/g,
    () => {
      b += 1;
      return '';
    },
  );
  s = s.replace(/[>+~]/g, ' ');
  for (const token of s.split(/\s+/).filter(Boolean)) {
    if (token !== '*') c += 1;
  }
  return [a, b, c];
}

const isStyleRule = (rule: CSSRule): rule is CSSStyleRule =>
  rule.type === CSSRule.STYLE_RULE;

function collectCssRules(styles: Iterable<HTMLStyleElement>) {
  const rules: { selector: string; style: CSSStyleDeclaration }[] = [];
  for (const el of styles) {
    if (!el.sheet) continue;
    for (const rule of Array.from(el.sheet.cssRules)) {
      if (!isStyleRule(rule)) continue;
      for (const sel of rule.selectorText.split(',')) {
        rules.push({ selector: sel.trim(), style: rule.style });
      }
    }
  }
  return rules;
}

// Check both longhand and shorthand keys because jsdom's cssom does not expand
// shorthands (e.g. `background: white`, `border-right: 1px solid #ddd`).
const CSS_PROP_GROUPS: Record<string, readonly string[]> = {
  'background-color': ['background-color', 'background'],
  'border-right': ['border-right', 'border-right-color'],
  'border-left-color': ['border-left-color', 'border-left'],
};

function hasProp(style: CSSStyleDeclaration, prop: string): boolean {
  const keys = CSS_PROP_GROUPS[prop] ?? [prop];
  return keys.some((k) => style.getPropertyValue(k) !== '');
}

function hasImportantProp(style: CSSStyleDeclaration, prop: string): boolean {
  const keys = CSS_PROP_GROUPS[prop] ?? [prop];
  return keys.some((k) => style.getPropertyPriority(k) !== '');
}

describe('FleetThemeProvider and theme controls', () => {
  beforeEach(() => {
    window.localStorage.clear();
    window.sessionStorage.clear();
    delete document.documentElement.dataset.fleetTheme;
    mockTrackEvent.mockClear();
    window.gtag = jest.fn();
    setPrefersDark(false);
  });

  afterEach(() => {
    for (const el of document.head.querySelectorAll(
      'style[data-test-codemirror]',
    )) {
      el.remove();
    }
    jest.restoreAllMocks();
  });

  it('defaults to browser preference (light) without writing localStorage and tracks default session once', () => {
    render(
      <MemoryRouter>
        <FleetThemeProvider>
          <ThemeToggleButton />
        </FleetThemeProvider>
      </MemoryRouter>,
    );

    expect(document.documentElement.dataset.fleetTheme).toBe('light');
    expect(window.localStorage.getItem(FLEET_THEME_STORAGE_KEY)).toBeNull();
    expect(mockTrackEvent).toHaveBeenCalledWith('theme_session_active', {
      theme: 'light',
      themeChoice: 'default',
      themeResolved: 'light',
    });
    expect(window.gtag).toHaveBeenCalledWith('set', 'user_properties', {
      fleet_theme: 'light',
      fleet_theme_choice: 'default',
    });
  });

  it('defaults to browser preference (dark) synchronously without writing localStorage', () => {
    setPrefersDark(true);

    render(
      <MemoryRouter>
        <FleetThemeProvider>
          <ThemeToggleButton />
        </FleetThemeProvider>
      </MemoryRouter>,
    );

    expect(document.documentElement.dataset.fleetTheme).toBe('dark');
    expect(window.localStorage.getItem(FLEET_THEME_STORAGE_KEY)).toBeNull();
    expect(mockTrackEvent).toHaveBeenCalledWith('theme_session_active', {
      theme: 'dark',
      themeChoice: 'default',
      themeResolved: 'dark',
    });
    expect(window.gtag).toHaveBeenCalledWith('set', 'user_properties', {
      fleet_theme: 'dark',
      fleet_theme_choice: 'default',
    });
  });

  it('toggles light <-> dark from ThemeToggleButton and logs matching theme telemetry', () => {
    render(
      <MemoryRouter>
        <FleetThemeProvider>
          <ThemeToggleButton />
        </FleetThemeProvider>
      </MemoryRouter>,
    );

    fireEvent.click(
      screen.getByRole('button', { name: 'Switch to dark mode' }),
    );

    expect(document.documentElement.dataset.fleetTheme).toBe('dark');
    expect(window.localStorage.getItem(FLEET_THEME_STORAGE_KEY)).toBe('dark');
    expect(mockTrackEvent).toHaveBeenCalledWith('theme_changed', {
      componentName: 'header_toggle',
      theme: 'dark',
      themeChoice: 'dark',
      themeResolved: 'dark',
    });

    fireEvent.click(
      screen.getByRole('button', { name: 'Switch to light mode' }),
    );
    expect(document.documentElement.dataset.fleetTheme).toBe('light');
    expect(window.localStorage.getItem(FLEET_THEME_STORAGE_KEY)).toBe('light');
  });

  it('switches every surface in one frame by pausing CSS transitions until the new theme paints', () => {
    const frames: FrameRequestCallback[] = [];
    jest
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((cb: FrameRequestCallback) => frames.push(cb));
    const runNextFrame = () => frames.shift()?.(performance.now());
    const transitionsPaused = () =>
      Array.from(document.head.querySelectorAll('style')).some((s) =>
        /transition:\s*none !important/.test(s.textContent ?? ''),
      );

    render(
      <MemoryRouter>
        <FleetThemeProvider>
          <ThemeToggleButton />
        </FleetThemeProvider>
      </MemoryRouter>,
    );
    // The first render is not a switch, so hover and focus transitions stay.
    expect(transitionsPaused()).toBe(false);

    fireEvent.click(
      screen.getByRole('button', { name: 'Switch to dark mode' }),
    );
    expect(transitionsPaused()).toBe(true);
    runNextFrame(); // The new theme paints with transitions off.
    expect(transitionsPaused()).toBe(true);
    runNextFrame();
    expect(transitionsPaused()).toBe(false);
  });

  it('cancels pending frame cleanup and keeps transitions paused across rapid toggles', () => {
    const callbacks = new Map<number, FrameRequestCallback>();
    let nextId = 1;
    jest
      .spyOn(window, 'requestAnimationFrame')
      .mockImplementation((cb: FrameRequestCallback) => {
        const id = nextId++;
        callbacks.set(id, cb);
        return id;
      });
    const cancelSpy = jest
      .spyOn(window, 'cancelAnimationFrame')
      .mockImplementation((id: number) => {
        callbacks.delete(id);
      });
    const runNextFrame = () => {
      const next = callbacks.entries().next();
      if (!next.done) {
        callbacks.delete(next.value[0]);
        next.value[1](performance.now());
      }
    };
    const pauseStyles = () =>
      Array.from(document.head.querySelectorAll('style')).filter((s) =>
        /transition:\s*none !important/.test(s.textContent ?? ''),
      );

    render(
      <MemoryRouter>
        <FleetThemeProvider>
          <ThemeToggleButton />
        </FleetThemeProvider>
      </MemoryRouter>,
    );

    fireEvent.click(
      screen.getByRole('button', { name: 'Switch to dark mode' }),
    );
    expect(pauseStyles()).toHaveLength(1);
    runNextFrame(); // First toggle paints; inner rAF scheduled.
    expect(pauseStyles()).toHaveLength(1);

    // Toggle back before the second rAF finishes: cancels old rAF and replaces style.
    fireEvent.click(
      screen.getByRole('button', { name: 'Switch to light mode' }),
    );
    expect(cancelSpy).toHaveBeenCalledTimes(1);
    expect(pauseStyles()).toHaveLength(1);

    runNextFrame(); // Second toggle paints.
    expect(pauseStyles()).toHaveLength(1);
    runNextFrame(); // Second toggle cleanup restores transitions.
    expect(pauseStyles()).toHaveLength(0);
  });

  it('exposes keyboard-reachable menuitemradio choices in SettingsMenu with Auto selected by default', () => {
    setPrefersDark(true);

    render(
      <MemoryRouter>
        <FleetThemeProvider>
          <SettingsMenu />
        </FleetThemeProvider>
      </MemoryRouter>,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Open menu' }));
    const autoItem = screen.getByRole('menuitemradio', {
      name: /Auto \(system\)/i,
    });
    const lightItem = screen.getByRole('menuitemradio', { name: /^Light$/i });
    expect(autoItem.getAttribute('aria-checked')).toBe('true');
    expect(lightItem.getAttribute('aria-checked')).toBe('false');

    fireEvent.click(lightItem);
    expect(document.documentElement.dataset.fleetTheme).toBe('light');
    expect(window.localStorage.getItem(FLEET_THEME_STORAGE_KEY)).toBe('light');

    fireEvent.click(screen.getByRole('button', { name: 'Open menu' }));
    fireEvent.click(
      screen.getByRole('menuitemradio', { name: /Auto \(system\)/i }),
    );

    expect(document.documentElement.dataset.fleetTheme).toBe('dark');
    expect(window.localStorage.getItem(FLEET_THEME_STORAGE_KEY)).toBe('auto');
    expect(mockTrackEvent).toHaveBeenCalledWith('theme_changed', {
      componentName: 'settings_menu',
      theme: 'dark',
      themeChoice: 'auto',
      themeResolved: 'dark',
    });
  });

  it('handles blocked sessionStorage gracefully without crashing', () => {
    jest
      .spyOn(Storage.prototype, 'getItem')
      .mockImplementation((key: string) => {
        if (key === 'fleet-console-theme-session-tracked') {
          throw new DOMException('Blocked', 'SecurityError');
        }
        return null;
      });

    expect(() =>
      render(
        <MemoryRouter>
          <FleetThemeProvider>
            <ThemeToggleButton />
          </FleetThemeProvider>
        </MemoryRouter>,
      ),
    ).not.toThrow();
    expect(document.documentElement.dataset.fleetTheme).toBe('light');
  });

  it('keeps CodeMirror dark overrides strictly more specific than bundled stylesheets and clears them in light mode', () => {
    const codemirrorDir = path.dirname(
      require.resolve('codemirror/package.json'),
    );
    const bundledStyle = document.createElement('style');
    bundledStyle.dataset.testCodemirror = 'true';
    bundledStyle.textContent = [
      fs.readFileSync(path.join(codemirrorDir, 'lib/codemirror.css'), 'utf8'),
      fs.readFileSync(
        path.join(codemirrorDir, 'addon/fold/foldgutter.css'),
        'utf8',
      ),
    ].join('\n');
    document.head.appendChild(bundledStyle);

    setPrefersDark(true);
    const { container } = render(
      <MemoryRouter>
        <FleetThemeProvider>
          <ThemeToggleButton />
          <div className="CodeMirror cm-s-default">
            <div className="CodeMirror-gutters">
              <div className="CodeMirror-linenumber">1</div>
              <div className="CodeMirror-guttermarker-subtle" />
            </div>
            <div className="CodeMirror-scrollbar-filler" />
            <div className="CodeMirror-gutter-filler" />
            <div className="CodeMirror-cursor" />
            <div className="CodeMirror-selected" />
            <span className="CodeMirror-foldmarker">↔</span>
            <span className="CodeMirror-matchingbracket">{'{'}</span>
            <span className="CodeMirror-nonmatchingbracket">{']'}</span>
            <div className="CodeMirror-code">
              <pre className="CodeMirror-line">
                <span>
                  <span className="cm-property cm-string">&quot;key&quot;</span>
                </span>
              </pre>
              <span className="cm-string">&quot;val&quot;</span>
              <span className="cm-number">42</span>
              <span className="cm-atom">true</span>
              <span className="cm-keyword">null</span>
              <span className="cm-comment">{'// comment'}</span>
            </div>
          </div>
        </FleetThemeProvider>
      </MemoryRouter>,
    );

    const bundledRules = collectCssRules([bundledStyle]);
    const darkRules = collectCssRules(
      document.head.querySelectorAll<HTMLStyleElement>(
        'style[data-emotion^="css-global"]',
      ),
    ).filter((r) => r.selector.includes('CodeMirror'));
    expect(darkRules.length).toBeGreaterThan(0);

    // Specificity alone wins — no `!important` on dark overrides.
    for (const r of darkRules) {
      for (let i = 0; i < r.style.length; i += 1) {
        expect(r.style.getPropertyPriority(r.style[i])).toBe('');
      }
    }

    const mustQuery = (sel: string): HTMLElement => {
      const el = container.querySelector<HTMLElement>(sel);
      if (!el) throw new Error(`Missing test element: ${sel}`);
      return el;
    };

    // jsdom resolves getComputedStyle by source order only (ignoring selector
    // specificity), so assert the CSS specificity invariant directly.
    const expectDarkOutSpecifiesBundled = (
      el: HTMLElement,
      prop: string,
      minOtherSpec: Specificity = [0, 0, 0],
    ) => {
      const matchesWithProp = (
        rules: { selector: string; style: CSSStyleDeclaration }[],
      ) =>
        rules.filter(
          (r) =>
            !r.selector.includes('::') &&
            el.matches(r.selector) &&
            hasProp(r.style, prop),
        );

      const bundledMatches = matchesWithProp(bundledRules);
      expect(bundledMatches.length).toBeGreaterThan(0);
      let maxBundled = minOtherSpec;
      for (const r of bundledMatches) {
        expect(hasImportantProp(r.style, prop)).toBe(false);
        const sp = selectorSpecificity(r.selector);
        if (compareSpecificity(sp, maxBundled) > 0) maxBundled = sp;
      }

      const darkMatches = matchesWithProp(darkRules);
      expect(darkMatches.length).toBeGreaterThan(0);
      const bestDarkSpec = darkMatches.reduce<Specificity>(
        (best, cur) => {
          const sp = selectorSpecificity(cur.selector);
          return compareSpecificity(sp, best) > 0 ? sp : best;
        },
        [0, 0, 0],
      );
      expect(compareSpecificity(bestDarkSpec, maxBundled)).toBeGreaterThan(0);
    };

    const cm = mustQuery('.CodeMirror');
    const gutters = mustQuery('.CodeMirror-gutters');
    const selected = mustQuery('.CodeMirror-selected');
    const foldMarker = mustQuery('.CodeMirror-foldmarker');
    // Snapshot of `CodeMirrorEditor` Container's `& .cm-*` rules
    // (src/generic_libs/components/code_mirror_editor.tsx:37-42).
    const containerTokenSpec: Specificity = [0, 3, 0];

    const checks: [HTMLElement, string, Specificity?][] = [
      [cm, 'background-color'],
      [cm, 'color'],
      [gutters, 'background-color'],
      [gutters, 'border-right'],
      [mustQuery('.CodeMirror-linenumber'), 'color'],
      [mustQuery('.CodeMirror-guttermarker-subtle'), 'color'],
      [mustQuery('.CodeMirror-scrollbar-filler'), 'background-color'],
      [mustQuery('.CodeMirror-gutter-filler'), 'background-color'],
      [mustQuery('.CodeMirror-cursor'), 'border-left-color'],
      [selected, 'background-color'],
      [foldMarker, 'color'],
      [foldMarker, 'text-shadow'],
      [mustQuery('.CodeMirror-matchingbracket'), 'color'],
      [mustQuery('.CodeMirror-nonmatchingbracket'), 'color'],
      [mustQuery('.cm-property.cm-string'), 'color', containerTokenSpec],
      [mustQuery('.cm-string:not(.cm-property)'), 'color', containerTokenSpec],
      [mustQuery('.cm-number'), 'color'],
      [mustQuery('.cm-atom'), 'color'],
      [mustQuery('.cm-keyword'), 'color'],
      [mustQuery('.cm-comment'), 'color'],
    ];
    for (const [el, prop, minSpec] of checks) {
      expectDarkOutSpecifiesBundled(el, prop, minSpec);
    }

    cm.classList.add('CodeMirror-focused');
    expectDarkOutSpecifiesBundled(selected, 'background-color');

    // Selection pseudo-element overrides match the real `.CodeMirror-line`
    // hierarchy and out-specify codemirror.css's `::selection` rules.
    const lineTargets = [
      mustQuery('.CodeMirror-line'),
      mustQuery('.CodeMirror-line > span'),
      mustQuery('.CodeMirror-line > span > span'),
    ];
    const bundledSelection = bundledRules.filter(
      (r) =>
        r.selector.startsWith('.CodeMirror-line') &&
        r.selector.endsWith('::selection'),
    );
    expect(bundledSelection.length).toBeGreaterThan(0);
    for (const bp of bundledSelection) {
      const baseBundled = bp.selector.slice(0, -'::selection'.length);
      const target = lineTargets.find((el) => el.matches(baseBundled));
      if (!target) {
        throw new Error(`No fixture element for ${bp.selector}`);
      }
      const darkSelectionMatches = darkRules.filter(
        (dr) =>
          dr.selector.endsWith('::selection') &&
          hasProp(dr.style, 'background-color') &&
          target.matches(dr.selector.slice(0, -'::selection'.length)),
      );
      expect(darkSelectionMatches.length).toBeGreaterThan(0);
      const bestDarkSel = darkSelectionMatches.reduce<Specificity>(
        (best, cur) => {
          const sp = selectorSpecificity(cur.selector);
          return compareSpecificity(sp, best) > 0 ? sp : best;
        },
        [0, 0, 0],
      );
      expect(
        compareSpecificity(bestDarkSel, selectorSpecificity(bp.selector)),
      ).toBeGreaterThan(0);
    }

    fireEvent.click(
      screen.getByRole('button', { name: 'Switch to light mode' }),
    );
    const remainingDarkRules = collectCssRules(
      document.head.querySelectorAll<HTMLStyleElement>(
        'style[data-emotion^="css-global"]',
      ),
    ).filter((r) => r.selector.includes('CodeMirror'));
    expect(remainingDarkRules).toEqual([]);
  });
});
