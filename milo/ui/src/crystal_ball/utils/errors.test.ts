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

import {
  formatApiError,
  getApiErrorCode,
  isNotFoundError,
  isNotFoundOrForbiddenError,
  retryUnlessNotFoundOrForbidden,
} from '@/crystal_ball/utils/errors';

describe('getApiErrorCode', () => {
  it('reads the HTTP status of a gapi response', () => {
    expect(getApiErrorCode({ status: 404 })).toBe(404);
  });

  it('falls back to the code in the error body', () => {
    expect(getApiErrorCode({ result: { error: { code: 403 } } })).toBe(403);
  });

  it.each([
    ['null', null],
    ['a string', 'boom'],
    ['an Error', new Error('boom')],
    ['a non-numeric status', { status: '404' }],
    ['a null result', { result: null }],
    ['a result without error', { result: {} }],
    ['a null error body', { result: { error: null } }],
    ['an error body without code', { result: { error: {} } }],
    ['a non-numeric code', { result: { error: { code: '403' } } }],
  ])('returns undefined for %s', (_, error) => {
    expect(getApiErrorCode(error)).toBeUndefined();
  });
});

describe('isNotFoundError', () => {
  it('is true only for 404', () => {
    expect(isNotFoundError({ status: 404 })).toBe(true);
    expect(isNotFoundError({ status: 403 })).toBe(false);
    expect(isNotFoundError(new Error('x'))).toBe(false);
  });
});

describe('isNotFoundOrForbiddenError', () => {
  it('is true for 403 and 404 only', () => {
    expect(isNotFoundOrForbiddenError({ status: 403 })).toBe(true);
    expect(isNotFoundOrForbiddenError({ status: 404 })).toBe(true);
    expect(isNotFoundOrForbiddenError({ status: 500 })).toBe(false);
    expect(isNotFoundOrForbiddenError(new Error('x'))).toBe(false);
  });
});

describe('formatApiError', () => {
  it('prefers the gapi error message', () => {
    expect(
      formatApiError({ result: { error: { message: 'Denied' } }, status: 403 }),
    ).toBe('Denied');
  });
});

describe('retryUnlessNotFoundOrForbidden', () => {
  it('retries other failures up to 3 times', () => {
    expect(retryUnlessNotFoundOrForbidden(0, { status: 503 })).toBe(true);
    expect(retryUnlessNotFoundOrForbidden(2, { status: 503 })).toBe(true);
    expect(retryUnlessNotFoundOrForbidden(3, { status: 503 })).toBe(false);
  });

  it('never retries 403 or 404', () => {
    expect(retryUnlessNotFoundOrForbidden(0, { status: 403 })).toBe(false);
    expect(retryUnlessNotFoundOrForbidden(0, { status: 404 })).toBe(false);
  });
});
