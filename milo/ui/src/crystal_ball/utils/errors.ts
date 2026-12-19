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

/**
 * Parses and formats an API error into a human-readable string.
 * @param error - The raw error thrown by the API or query hook.
 * @param defaultMessage - The message to return if parsing fails.
 * @returns A formatted error string.
 */
export function formatApiError(
  error: unknown,
  defaultMessage = 'An unknown error occurred.',
): string {
  if (!error) return defaultMessage;

  if (typeof error === 'object' && error !== null) {
    const gapiError = error as { result?: { error?: { message?: string } } };
    if (gapiError.result?.error?.message) {
      return gapiError.result.error.message;
    }

    const rawError = error as { error?: { message?: string } };
    if (rawError.error?.message) {
      return rawError.error.message;
    }

    if (error instanceof Error) {
      try {
        const parsed = JSON.parse(error.message);
        if (parsed?.error?.message) {
          return parsed.error.message;
        }
      } catch {
        // Not JSON, ignore
      }
      return error.message;
    }
  }

  return String(error);
}

/**
 * Returns the HTTP status code of a failed API call, or undefined when the
 * error doesn't carry one (for example, a network failure).
 * @param error - The raw error thrown by the API or query hook.
 */
export function getApiErrorCode(error: unknown): number | undefined {
  if (typeof error !== 'object' || error === null) return undefined;
  if ('status' in error && typeof error.status === 'number') {
    return error.status;
  }
  if (
    'result' in error &&
    typeof error.result === 'object' &&
    error.result !== null &&
    'error' in error.result &&
    typeof error.result.error === 'object' &&
    error.result.error !== null &&
    'code' in error.result.error &&
    typeof error.result.error.code === 'number'
  ) {
    return error.result.error.code;
  }
  return undefined;
}

/**
 * Whether an API call failed because the resource doesn't exist.
 */
export function isNotFoundError(error: unknown): boolean {
  return getApiErrorCode(error) === 404;
}

/**
 * Whether an API call failed because the resource doesn't exist or the caller
 * can't see it, as opposed to a transient failure.
 */
export function isNotFoundOrForbiddenError(error: unknown): boolean {
  const code = getApiErrorCode(error);
  return code === 403 || code === 404;
}

/**
 * React Query `retry` option that retries failed API calls up to 3 times,
 * except for 403 and 404, which won't succeed on retry.
 */
export function retryUnlessNotFoundOrForbidden(
  failureCount: number,
  error: unknown,
): boolean {
  return !isNotFoundOrForbiddenError(error) && failureCount < 3;
}
