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

import { redirectionLoader } from './redirection_loader';

function loaderArgs(href: string) {
  const request = new Request(href);
  return {
    request,
    url: new URL(request.url),
    pattern: '/ui/labs/monitoring/:tree',
    params: {},
    context: '',
  };
}

describe('monitoring redirectionLoader', () => {
  afterEach(() => {
    jest.restoreAllMocks();
  });

  it('redirects /ui/labs/monitoring to /ui/monitoring', () => {
    const response = redirectionLoader(
      loaderArgs('https://ci.chromium.org/ui/labs/monitoring'),
    );
    expect(response.status).toBe(302);
    expect(response.headers.get('Location')).toEqual('/ui/monitoring');
  });

  it('redirects /ui/labs/monitoring/ with trailing slash', () => {
    const response = redirectionLoader(
      loaderArgs('https://ci.chromium.org/ui/labs/monitoring/'),
    );
    expect(response.status).toBe(302);
    expect(response.headers.get('Location')).toEqual('/ui/monitoring/');
  });

  it('redirects /ui/labs/monitoring/:tree to /ui/monitoring/:tree', () => {
    const response = redirectionLoader(
      loaderArgs('https://ci.chromium.org/ui/labs/monitoring/chromium'),
    );
    expect(response.status).toBe(302);
    expect(response.headers.get('Location')).toEqual('/ui/monitoring/chromium');
  });

  it('preserves query parameters and hash on redirect while stripping them from analytics', () => {
    const gtagSpy = jest.spyOn(self, 'gtag').mockImplementation(() => {});
    const response = redirectionLoader(
      loaderArgs(
        'https://ci.chromium.org/ui/labs/monitoring/android?alerts_tab=untriaged&q=foo#section',
      ),
    );
    expect(response.status).toBe(302);
    expect(response.headers.get('Location')).toEqual(
      '/ui/monitoring/android?alerts_tab=untriaged&q=foo#section',
    );
    expect(gtagSpy).toHaveBeenCalledWith('event', 'page_view', {
      page_location: 'https://ci.chromium.org/ui/labs/monitoring/android',
      content_group: 'redirect | monitoring',
    });
  });

  it('redirects /ui/labs/monitoringv2 to /ui/monitoring', () => {
    const response = redirectionLoader(
      loaderArgs('https://ci.chromium.org/ui/labs/monitoringv2'),
    );
    expect(response.status).toBe(302);
    expect(response.headers.get('Location')).toEqual('/ui/monitoring');
  });

  it('redirects /ui/labs/monitoringv2/:tree preserving query params', () => {
    const response = redirectionLoader(
      loaderArgs('https://ci.chromium.org/ui/labs/monitoringv2/chromium?q=bar'),
    );
    expect(response.status).toBe(302);
    expect(response.headers.get('Location')).toEqual(
      '/ui/monitoring/chromium?q=bar',
    );
  });

  it('handles case-insensitive route prefixes', () => {
    const response = redirectionLoader(
      loaderArgs('https://ci.chromium.org/UI/LABS/MONITORING/chromium'),
    );
    expect(response.status).toBe(302);
    expect(response.headers.get('Location')).toEqual('/ui/monitoring/chromium');
  });

  it('rejects non-matching paths and path traversal attempts', () => {
    expect(() =>
      redirectionLoader(
        loaderArgs('https://ci.chromium.org/ui/labs/monitoringfoo'),
      ),
    ).toThrow('invariant violated');

    expect(() =>
      redirectionLoader(
        loaderArgs('https://ci.chromium.org/ui/labs/monitoringv3/chromium'),
      ),
    ).toThrow('invariant violated');

    expect(() =>
      redirectionLoader(
        loaderArgs('https://ci.chromium.org/ui/labs/monitoring/../../evil'),
      ),
    ).toThrow('invariant violated');
  });

  it('always produces a same-origin relative redirect target', () => {
    const response = redirectionLoader(
      loaderArgs('https://ci.chromium.org/ui/labs/monitoring//evil.com'),
    );
    expect(response.status).toBe(302);
    const location = response.headers.get('Location');
    expect(location).toEqual('/ui/monitoring//evil.com');
    expect(new URL(location!, 'https://ci.chromium.org').origin).toEqual(
      'https://ci.chromium.org',
    );
  });
});
