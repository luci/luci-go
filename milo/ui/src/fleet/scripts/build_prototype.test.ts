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

import * as fs from 'node:fs';
import * as os from 'node:os';
import * as path from 'node:path';

import {
  buildPrototypeIndexHtml,
  buildPrototypeMetadata,
  enablePrototypeDevEnvironment,
  formatUntrackedFileDiff,
  generatePrototypeSourceArtifacts,
  isExcludedFromPrototypePatch,
  parseCliArgs,
  slimUfsFleetClient,
  stripCrossOriginAttributes,
  stripProtoBinaryWireMethods,
  validateOutDir,
} from './build_prototype';
import {
  installPrototypeNavigationInterceptor,
  normalizePrototypeRoute,
  resolveInitialPrototypeUrl,
  rewritePrototypeHref,
  rewritePrototypeNavigationUrl,
} from './prototype_routing';

describe('build_prototype utilities', () => {
  afterEach(() => {
    window.history.replaceState(null, '', '/');
    jest.restoreAllMocks();
  });

  it('renders prototype_index.html with inlined boot settings and no external CDN scripts', () => {
    const html = buildPrototypeIndexHtml('/ui/fleet/catalog');

    expect(html).toContain('window.__FCON_EASY_MOCK__ = true;');
    expect(html).toContain('<script id="fcon-inline-settings">');
    expect(html).toContain('var defaultRoute = "/ui/fleet/catalog";');
    expect(html).toContain('var defaultLiveData = false;');
    expect(html).toContain('chromeos-swarming.appspot.com');
    expect(html).toContain('chrome-swarming.appspot.com');
    expect(html).toContain('src="/src/main.tsx"');
    expect(html).not.toContain('__FCON_DEFAULT_ROUTE__');
    expect(html).not.toContain('__FCON_DEFAULT_LIVE_DATA__');
    expect(html).not.toContain('Content-Security-Policy');
    expect(html).not.toContain('googletagmanager.com');
    expect(html).not.toContain('apis.google.com');

    const liveHtml = buildPrototypeIndexHtml(
      '/ui/fleet/catalog',
      process.cwd(),
      true,
    );
    expect(liveHtml).toContain('var defaultLiveData = true;');
  });

  it('strips crossorigin attributes emitted by vite:build-html', () => {
    const bundledHtml = [
      '<script type="module" crossorigin src="./assets/fleet.js"></script>',
      '<link rel="stylesheet" crossorigin="anonymous" href="./assets/fleet.css">',
    ].join('');

    const cleaned = stripCrossOriginAttributes(bundledHtml);

    expect(cleaned).not.toContain('crossorigin');
    expect(cleaned).toContain('src="./assets/fleet.js"');
  });

  it('strips unused protobuf binary encode and decode methods while preserving JSON methods', () => {
    const samplePb = [
      'export const Device: MessageFns<Device> = {',
      '  encode(message: Device, writer: BinaryWriter = new BinaryWriter()): BinaryWriter {',
      '    return writer;',
      '  },',
      '  decode(input: BinaryReader | Uint8Array, length?: number): Device {',
      '    return { id: "" };',
      '  },',
      '  fromJSON(object: any): Device {',
      '    return { id: String(object.id ?? "") };',
      '  },',
      '  toJSON(message: Device): unknown {',
      '    return { id: message.id };',
      '  },',
      '};',
      'export interface MessageFns<T> {',
      '  encode(message: T, writer?: BinaryWriter): BinaryWriter;',
      '  decode(input: BinaryReader | Uint8Array, length?: number): T;',
      '  fromJSON(object: any): T;',
      '}',
    ].join('\n');

    const slimmed = stripProtoBinaryWireMethods(samplePb);

    expect(slimmed).toContain('encode(): any { return null; }');
    expect(slimmed).toContain('decode(): any { return null; }');
    expect(slimmed).toContain('fromJSON(object: any): Device');
    expect(slimmed).toContain('export interface MessageFns<T>');
    expect(slimmed).not.toContain('new BinaryWriter()');
  });

  it('preserves message boundaries when a message lacks fromJSON', () => {
    const multiPb = [
      'export const MsgWithoutFromJSON = {',
      '  encode(): void {},',
      '  decode(): void {},',
      '};',
      'export const MsgWithFromJSON = {',
      '  encode(): void {},',
      '  decode(): void {},',
      '  fromJSON(object: any) { return object; },',
      '};',
    ].join('\n');

    const slimmed = stripProtoBinaryWireMethods(multiPb);

    expect(slimmed).toContain('export const MsgWithoutFromJSON = {');
    expect(slimmed).toContain('export const MsgWithFromJSON = {');
  });

  it('replaces FleetClientImpl with a dynamic Proxy client forwarding UFS RPC methods', () => {
    const sampleFleetPb = [
      'export const FleetServiceName = "unifiedfleet.api.v1.rpc.Fleet";',
      'export class FleetClientImpl implements Fleet {',
      '  static readonly DEFAULT_SERVICE = FleetServiceName;',
      '  GetMachine() { return HeavyType.fromJSON({}); }',
      '}',
      'interface Rpc {',
      '  request(service: string, method: string, data: unknown): Promise<unknown>;',
      '}',
    ].join('\n');

    const slimmed = slimUfsFleetClient(sampleFleetPb);

    expect(slimmed).not.toContain('HeavyType.fromJSON');
    expect(slimmed).toContain('new Proxy(this');
    expect(slimmed).toContain('interface Rpc {');
  });

  it('forces dev feature-flag environment for static prototype bundles', () => {
    const sampleCtx = [
      'export function getCurrentEnvironment(): FeatureEnvironment {',
      "  if (typeof window !== 'undefined') {",
      "    if (window.location.hostname === 'localhost') return 'dev';",
      '  }',
      "  return 'prod';",
      '}',
    ].join('\n');
    const patched = enablePrototypeDevEnvironment(sampleCtx);
    expect(patched).toBe(
      "export function getCurrentEnvironment(): FeatureEnvironment {\n  return 'dev';\n}",
    );
  });

  it('formats untracked new files with 40-char blob SHAs and excludes builder scripts from patches', () => {
    const patch = formatUntrackedFileDiff(
      'src/fleet/pages/sample_widget.tsx',
      'export const SampleWidget = () => <div>Hello</div>;\n',
    );
    const noNewlinePatch = formatUntrackedFileDiff(
      'src/fleet/pages/no_eof_newline.tsx',
      'export const NoEofNewline = 1;',
    );

    expect(patch).toContain(
      'diff --git a/src/fleet/pages/sample_widget.tsx b/src/fleet/pages/sample_widget.tsx',
    );
    expect(patch).toMatch(
      /index 0000000000000000000000000000000000000000\.\.[0-9a-f]{40}/,
    );
    expect(patch).not.toContain('\\ No newline at end of file');
    expect(noNewlinePatch).toContain(
      '+export const NoEofNewline = 1;\n\\ No newline at end of file\n',
    );
    expect(
      isExcludedFromPrototypePatch('src/fleet/scripts/build_prototype.ts'),
    ).toBe(true);
    expect(
      isExcludedFromPrototypePatch('src/fleet/scripts/prototype_index.html'),
    ).toBe(true);
    expect(
      isExcludedFromPrototypePatch('src/fleet/scripts/prototype_app.tsx'),
    ).toBe(true);
    expect(
      isExcludedFromPrototypePatch('src/fleet/pages/home_page/home_page.tsx'),
    ).toBe(false);
  });

  it('writes changes.patch and metadata for prototype source artifacts', () => {
    const uiRoot = path.resolve(
      process.cwd(),
      fs.existsSync(path.join(process.cwd(), 'src', 'App.tsx'))
        ? '.'
        : 'milo/ui',
    );
    const tmpOut = fs.mkdtempSync(path.join(os.tmpdir(), 'fcon-proto-test-'));

    try {
      const meta = buildPrototypeMetadata(
        {
          slug: 'sample-proto',
          title: 'Sample Prototype',
          description: 'Verification test',
          route: '/ui/fleet/p/chromeos/devices',
        },
        '2026-10-04T00:00:00.000Z',
      );
      const artifacts = generatePrototypeSourceArtifacts(uiRoot, tmpOut, meta);

      expect(artifacts.baseCommitSha).not.toBe('');
      expect(artifacts.patchContent).toContain('# Base-Commit:');
      expect(fs.existsSync(path.join(tmpOut, 'changes.patch'))).toBe(true);
    } finally {
      fs.rmSync(tmpOut, { recursive: true, force: true });
    }
  });

  it('validates --out-dir safety and parses CLI flags', () => {
    expect(() => validateOutDir('/workspace/ui', '/workspace/ui')).toThrow(
      /Refusing to clean unsafe --out-dir/,
    );
    expect(() => validateOutDir('/workspace/ui', '/workspace')).toThrow(
      /Refusing to clean unsafe --out-dir/,
    );
    expect(() =>
      validateOutDir('/workspace/ui', '/workspace/ui/src/fleet'),
    ).toThrow(/Refusing to clean unsafe --out-dir/);
    validateOutDir('/workspace/ui', '/workspace/ui/.tmp/dist_proto');

    const opts = parseCliArgs(
      ['--slug', 'demo-mock', '--title', 'Demo Title', '--live-data'],
      '/workspace/ui',
    );

    expect(opts.slug).toBe('demo-mock');
    expect(opts.title).toBe('Demo Title');
    expect(opts.liveData).toBe(true);
    expect(opts.outDir).toBe('/workspace/ui/.tmp/dist_proto');
  });

  it('normalizes and rewrites internal Fleet Console links to hash routes across edge cases', () => {
    const hostUrl =
      'https://example.com/asset/7daae9f6-8f77-5f12-948f-85e8fbe051d6/?fcon_data=live#/ui/fleet/p/chromeos/health?filters=labels.%22label-board%22+%3D+%22brya%22';

    expect(
      normalizePrototypeRoute(
        '/ui/fleet/p/chromeos/devices?filters=%28labels.%22label-model%22+%3D+%22nissa%22%29',
      ),
    ).toBe(
      '/ui/fleet/p/chromeos/devices?filters=%28labels.%22label-model%22+%3D+%22nissa%22%29',
    );
    expect(normalizePrototypeRoute('ui/fleet/p/chromeos/devices')).toBe(
      '/ui/fleet/p/chromeos/devices',
    );
    expect(normalizePrototypeRoute('/fleet/p/chromeos/repairs')).toBe(
      '/ui/fleet/p/chromeos/repairs',
    );
    expect(normalizePrototypeRoute('/ui/fleet/labs/requests')).toBe(
      '/ui/fleet/requests',
    );
    expect(normalizePrototypeRoute('/ui/fleet/labs/devices')).toBe(
      '/ui/fleet/p/chromeos/devices',
    );
    expect(normalizePrototypeRoute('/auth/openid/login')).toBeNull();

    // Root-relative and same-origin absolute /ui/fleet/... links rewrite to #/ui/fleet/...
    expect(
      rewritePrototypeHref(
        '/ui/fleet/p/chromeos/devices?filters=%28labels.%22label-model%22+%3D+%22nissa%22%29',
        hostUrl,
      ),
    ).toBe(
      '#/ui/fleet/p/chromeos/devices?filters=%28labels.%22label-model%22+%3D+%22nissa%22%29',
    );
    expect(
      rewritePrototypeHref(
        'https://example.com/ui/fleet/p/chromeos/devices?filters=%28labels.%22label-model%22+%3D+%22nissa%22%29',
        hostUrl,
      ),
    ).toBe(
      '#/ui/fleet/p/chromeos/devices?filters=%28labels.%22label-model%22+%3D+%22nissa%22%29',
    );

    // Host query param switches (?fcon_data=mock) and external origins are preserved
    expect(
      rewritePrototypeHref(
        'https://example.com/asset/7daae9f6-8f77-5f12-948f-85e8fbe051d6/?fcon_data=mock#/ui/fleet/p/chromeos/health',
        hostUrl,
      ),
    ).toBe(
      'https://example.com/asset/7daae9f6-8f77-5f12-948f-85e8fbe051d6/?fcon_data=mock#/ui/fleet/p/chromeos/health',
    );
    expect(
      rewritePrototypeHref(
        'https://ci.chromium.org/ui/fleet/p/chromeos/devices',
        hostUrl,
      ),
    ).toBe('https://ci.chromium.org/ui/fleet/p/chromeos/devices');
    expect(rewritePrototypeHref('#section-anchor', hostUrl)).toBe(
      '#section-anchor',
    );

    // Programmatic navigation preserves asset pathname and host search params
    expect(
      rewritePrototypeNavigationUrl(
        '/ui/fleet/p/chromeos/devices?filters=%28labels.%22label-model%22+%3D+%22nissa%22%29',
        hostUrl,
      ),
    ).toBe(
      'https://example.com/asset/7daae9f6-8f77-5f12-948f-85e8fbe051d6/?fcon_data=live#/ui/fleet/p/chromeos/devices?filters=%28labels.%22label-model%22+%3D+%22nissa%22%29',
    );

    // Initial URL resolution forwards non-host query params into the hash route
    const resolved = resolveInitialPrototypeUrl(
      'https://example.com/asset/7daae9f6/?fcon_data=live&route=/ui/fleet/labs/devices&filters=model%3Dnissa',
    );
    expect(resolved.route).toBe(
      '/ui/fleet/p/chromeos/devices?filters=model%3Dnissa',
    );
    expect(resolved.cleanHref).toBe(
      'https://example.com/asset/7daae9f6/?fcon_data=live#/ui/fleet/p/chromeos/devices?filters=model%3Dnissa',
    );
  });

  it('intercepts anchor setAttribute, href setter, window.open, and history.pushState in DOM', () => {
    window.history.replaceState(
      null,
      '',
      '/asset/7daae9f6/#/ui/fleet/p/chromeos/health?filters=labels.%22label-board%22+%3D+%22brya%22',
    );
    const cleanup = installPrototypeNavigationInterceptor(window);
    try {
      const anchor = document.createElement('a');
      anchor.setAttribute(
        'href',
        '/ui/fleet/p/chromeos/devices?filters=%28labels.%22label-model%22+%3D+%22nissa%22%29',
      );
      anchor.setAttribute('target', '_blank');
      document.body.appendChild(anchor);

      expect(anchor.getAttribute('href')).toBe(
        '#/ui/fleet/p/chromeos/devices?filters=%28labels.%22label-model%22+%3D+%22nissa%22%29',
      );

      anchor.href = '/ui/fleet/labs/requests';
      anchor.dispatchEvent(new MouseEvent('mousedown', { bubbles: true }));
      expect(anchor.getAttribute('href')).toBe('#/ui/fleet/requests');

      window.history.pushState(null, '', '/ui/fleet/p/chromeos/repairs');
      expect(window.location.pathname).toBe('/asset/7daae9f6/');
      expect(window.location.hash).toBe('#/ui/fleet/p/chromeos/repairs');

      anchor.remove();
    } finally {
      cleanup();
    }
  });
});
