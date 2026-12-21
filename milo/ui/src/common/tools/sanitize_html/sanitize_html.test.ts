// Copyright 2020 The LUCI Authors.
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

import { fixture, html } from '@open-wc/testing-helpers';
import { unsafeHTML } from 'lit/directives/unsafe-html.js';

import { initDefaultTrustedTypesPolicy, sanitizeHTML } from './sanitize_html';

initDefaultTrustedTypesPolicy();

const DIRTY_HTML = `
<div>
  <a href="https://www.google.com" target="_blank"></a>
  <a href="https://www.google.com"></a>
  <a href="https://www.google.com" target="_self"></a>
  <a href="https://www.google.com" target="_blank" rel="nofollow"></a>
  <a href="https://www.google.com" target="_blank" rel="noopener nofollow"></a>
  <form target="_blank"></form>
  <area target="_blank"></area>
</div>
`;

describe('sanitize_html', () => {
  let root: Element;
  let anchors: NodeListOf<HTMLAnchorElement>;
  beforeAll(async () => {
    root = await fixture(html`${unsafeHTML(sanitizeHTML(DIRTY_HTML))}`);
    anchors = root.querySelectorAll('a');
  });

  test('should set rel="noopener" when target attribute is set to _blank', () => {
    const anchor = anchors.item(0);
    expect(anchor.getAttribute('rel')).toStrictEqual('noopener');
  });

  test('should set rel="noopener" when target attribute is not set', () => {
    const anchor = anchors.item(1);
    expect(anchor.getAttribute('rel')).toStrictEqual('noopener');
  });

  test('should not set rel="noopener" when target attribute is set but not _blank', () => {
    const anchor = anchors.item(2);
    expect(anchor.getAttribute('rel')).toBeNull();
  });

  test('should append to the existing rel attribute', () => {
    const anchor = anchors.item(3);
    expect(anchor.getAttribute('rel')).toStrictEqual('nofollow noopener');
  });

  test('should not set rel="noopener" when it is already present', () => {
    const anchor = anchors.item(4);
    expect(anchor.getAttribute('rel')).toStrictEqual('noopener nofollow');
  });

  test('should set rel="noopener" on <form> and <area> as well', () => {
    const form = root.querySelector('form')!;
    expect(form.getAttribute('rel')).toStrictEqual('noopener');

    const area = root.querySelector('area')!;
    expect(area.getAttribute('rel')).toStrictEqual('noopener');
  });

  test('should strip <style> tags and their contents across HTML, SVG, MathML, template, and noscript', () => {
    const inputs = [
      '<div><style>body { display: none; }</style>hello</div>',
      '<div><STYLE>body { color: red; }</STYLE>hello</div>',
      '<svg><style>body { color: red; }</style><rect /></svg>',
      '<math><style>body { color: red; }</style></math>',
      '<template><style>body { color: red; }</style></template>',
      '<noscript><style>body { color: red; }</style></noscript>',
      '<style data-emotion="milo-associated-bugs-badge-react abc">body { color: red; }</style>',
      '<link rel="stylesheet" href="https://example.com/evil.css" />',
    ];
    for (const input of inputs) {
      const sanitized = sanitizeHTML(input);
      expect(sanitized.toLowerCase()).not.toContain('<style');
      expect(sanitized.toLowerCase()).not.toContain('<link');
      expect(sanitized).not.toContain('display: none');
      expect(sanitized).not.toContain('color: red');
    }
    expect(
      sanitizeHTML('<div><style>body { display: none; }</style>hello</div>'),
    ).toContain('hello');
  });

  test('should strip Emotion hydration attributes data-emotion and data-s', () => {
    const cases = [
      '<div data-emotion="css abc" data-s="" data-foo="ok">text</div>',
      '<div data-emotion="milo-associated-bugs-badge-react x" data-s data-foo="ok">text</div>',
      '<div DATA-EMOTION="css abc" DATA-S="1" data-foo="ok">text</div>',
    ];
    const parser = new DOMParser();
    for (const input of cases) {
      const sanitized = sanitizeHTML(input);
      const doc = parser.parseFromString(sanitized, 'text/html');
      const div = doc.querySelector('div')!;
      expect(div).not.toBeNull();
      expect(div.hasAttribute('data-emotion')).toBe(false);
      expect(div.hasAttribute('data-s')).toBe(false);
      expect(div.getAttribute('data-foo')).toStrictEqual('ok');
    }

    const trusted = sanitizeHTML(
      '<style data-emotion="css abc">body { color: red; }</style><div data-emotion="css abc" data-s>ok</div>',
      { RETURN_TRUSTED_TYPE: true },
    );
    const trustedHtml = String(trusted);
    expect(trustedHtml.toLowerCase()).not.toContain('<style');
    expect(trustedHtml).not.toContain('data-emotion');
    expect(trustedHtml).not.toContain('data-s');
    expect(trustedHtml).toContain('ok');
  });

  test('should preserve inline style attributes', () => {
    const sanitized = sanitizeHTML('<span style="color: red">text</span>');
    expect(sanitized).toContain('style="color: red"');
  });
});
