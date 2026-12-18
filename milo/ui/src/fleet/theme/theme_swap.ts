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

const NO_TRANSITIONS_CSS =
  '*, *::before, *::after { transition: none !important; }';

/**
 * Turns off CSS transitions for the frame in which the theme changes, so every
 * surface switches color at once.
 *
 * Without this, the page background and text snap instantly while MUI buttons,
 * chips, icon buttons and table headers fade over their own 150-300ms
 * transitions, which reads as a staggered switch.
 *
 * Call it before the new theme styles reach the DOM. The style is removed two
 * animation frames later: the first frame paints the new theme with
 * transitions off, and the second restores hover and focus transitions.
 * Returns a cleanup function that removes the style at once.
 */
export function suppressTransitionsForThemeSwap(doc: Document): () => void {
  const style = doc.createElement('style');
  style.dataset.fleetThemeSwap = '';
  style.textContent = NO_TRANSITIONS_CSS;
  doc.head.appendChild(style);

  const win = doc.defaultView;
  if (!win) {
    style.remove();
    return () => {};
  }
  let frame = win.requestAnimationFrame(() => {
    frame = win.requestAnimationFrame(() => style.remove());
  });
  return () => {
    win.cancelAnimationFrame(frame);
    style.remove();
  };
}
