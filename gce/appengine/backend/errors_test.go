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

package backend

import (
	"net/http"
	"testing"

	"google.golang.org/api/googleapi"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestErrors(t *testing.T) {
	t.Parallel()

	t.Run("isStockoutGoogleAPIError", func(t *testing.T) {
		t.Run("nil error", func(t *testing.T) {
			stockout, reason := isStockoutGoogleAPIError(nil)
			assert.Loosely(t, stockout, should.BeFalse)
			assert.Loosely(t, reason, should.Equal(errReasonHTTPError))
		})

		t.Run("HTTP 503 Service Unavailable without stockout code is not stockout", func(t *testing.T) {
			stockout, reason := isStockoutGoogleAPIError(&googleapi.Error{
				Code: http.StatusServiceUnavailable,
			})
			assert.Loosely(t, stockout, should.BeFalse)
			assert.Loosely(t, reason, should.Equal(errReasonHTTPError))
		})

		t.Run("HTTP 503 backendError is not stockout", func(t *testing.T) {
			stockout, reason := isStockoutGoogleAPIError(&googleapi.Error{
				Code:    http.StatusServiceUnavailable,
				Message: "Internal error. Please try again or contact Google Support.",
				Errors: []googleapi.ErrorItem{
					{
						Reason:  "backendError",
						Message: "Internal error. Please try again or contact Google Support.",
					},
				},
			})
			assert.Loosely(t, stockout, should.BeFalse)
			assert.Loosely(t, reason, should.Equal("backendError"))
		})

		t.Run("explicit stockout reason", func(t *testing.T) {
			stockout, reason := isStockoutGoogleAPIError(&googleapi.Error{
				Code: http.StatusConflict,
				Errors: []googleapi.ErrorItem{
					{Reason: errCodeZoneResourcePoolExhausted},
				},
			})
			assert.Loosely(t, stockout, should.BeTrue)
			assert.Loosely(t, reason, should.Equal(errCodeZoneResourcePoolExhausted))
		})

		t.Run("RESOURCE_POOL_EXHAUSTED reason without ZONE prefix", func(t *testing.T) {
			stockout, reason := isStockoutGoogleAPIError(&googleapi.Error{
				Code: http.StatusConflict,
				Errors: []googleapi.ErrorItem{
					{Reason: errCodeResourcePoolExhausted},
				},
			})
			assert.Loosely(t, stockout, should.BeTrue)
			assert.Loosely(t, reason, should.Equal(errCodeResourcePoolExhausted))
		})

		t.Run("stockout message without explicit reason", func(t *testing.T) {
			stockout, reason := isStockoutGoogleAPIError(&googleapi.Error{
				Code: http.StatusBadRequest,
				Errors: []googleapi.ErrorItem{
					{Message: "The zone 'projects/p/zones/z' does not have enough resources available to fulfill the request."},
				},
			})
			assert.Loosely(t, stockout, should.BeTrue)
			assert.Loosely(t, reason, should.Equal(errCodeZoneResourcePoolExhausted))
		})

		t.Run("top-level stockout message without Errors slice", func(t *testing.T) {
			stockout, reason := isStockoutGoogleAPIError(&googleapi.Error{
				Code:    http.StatusServiceUnavailable,
				Message: "The zone 'projects/p/zones/z' does not have enough resources available to fulfill the request.",
			})
			assert.Loosely(t, stockout, should.BeTrue)
			assert.Loosely(t, reason, should.Equal(errCodeZoneResourcePoolExhausted))
		})

		t.Run("rate limit error is not stockout", func(t *testing.T) {
			stockout, reason := isStockoutGoogleAPIError(&googleapi.Error{
				Code: http.StatusServiceUnavailable,
				Errors: []googleapi.ErrorItem{
					{Reason: errReasonRateLimitExceeded, Message: errMsgRateLimitExceeded},
				},
			})
			assert.Loosely(t, stockout, should.BeFalse)
			assert.Loosely(t, reason, should.Equal(errReasonRateLimitExceeded))
		})

		t.Run("non-stockout HTTP error", func(t *testing.T) {
			stockout, reason := isStockoutGoogleAPIError(&googleapi.Error{
				Code: http.StatusForbidden,
				Errors: []googleapi.ErrorItem{
					{Reason: errCodeQuotaExceeded},
				},
			})
			assert.Loosely(t, stockout, should.BeFalse)
			assert.Loosely(t, reason, should.Equal(errCodeQuotaExceeded))
		})
	})

	t.Run("rateLimitExceeded", func(t *testing.T) {
		t.Run("nil_error", func(t *testing.T) {
			assert.Loosely(t, rateLimitExceeded(nil), should.BeFalse)
		})

		t.Run("user_rate_limit_exceeded", func(t *testing.T) {
			gerr := &googleapi.Error{
				Code: http.StatusForbidden,
				Errors: []googleapi.ErrorItem{
					{Reason: errReasonUserRateLimitExceeded},
				},
			}
			assert.Loosely(t, rateLimitExceeded(gerr), should.BeTrue)
		})

		t.Run("top_level_message", func(t *testing.T) {
			gerr := &googleapi.Error{
				Code:    http.StatusForbidden,
				Message: errMsgRateLimitExceeded,
			}
			assert.Loosely(t, rateLimitExceeded(gerr), should.BeTrue)
		})
	})

	t.Run("isStockoutOperationErrors", func(t *testing.T) {
		t.Run("ZONE_RESOURCE_POOL_EXHAUSTED code", func(t *testing.T) {
			stockout, reason := isStockoutOperationErrors([]CommonOpError{
				{Code: errCodeZoneResourcePoolExhausted, Message: errMsgZoneResourcePoolExhausted},
			})
			assert.Loosely(t, stockout, should.BeTrue)
			assert.Loosely(t, reason, should.Equal(errCodeZoneResourcePoolExhausted))
		})

		t.Run("ZONE_RESOURCE_POOL_EXHAUSTED_WITH_DETAILS code", func(t *testing.T) {
			stockout, reason := isStockoutOperationErrors([]CommonOpError{
				{Code: errCodeZoneResourcePoolExhaustedWithDetails, Message: errMsgZoneResourcePoolExhausted},
			})
			assert.Loosely(t, stockout, should.BeTrue)
			assert.Loosely(t, reason, should.Equal(errCodeZoneResourcePoolExhaustedWithDetails))
		})

		t.Run("RESOURCE_POOL_EXHAUSTED code without ZONE prefix", func(t *testing.T) {
			stockout, reason := isStockoutOperationErrors([]CommonOpError{
				{Code: errCodeResourcePoolExhausted, Message: "Resource pool exhausted."},
			})
			assert.Loosely(t, stockout, should.BeTrue)
			assert.Loosely(t, reason, should.Equal(errCodeResourcePoolExhausted))
		})

		t.Run("stockout message only", func(t *testing.T) {
			stockout, reason := isStockoutOperationErrors([]CommonOpError{
				{Message: "The zone does not have enough resources available."},
			})
			assert.Loosely(t, stockout, should.BeTrue)
			assert.Loosely(t, reason, should.Equal(errCodeZoneResourcePoolExhausted))
		})

		t.Run("non-stockout operation error", func(t *testing.T) {
			stockout, reason := isStockoutOperationErrors([]CommonOpError{
				{Code: errCodeQuotaExceeded, Message: "Quota 'CPUS' exceeded."},
			})
			assert.Loosely(t, stockout, should.BeFalse)
			assert.Loosely(t, reason, should.Equal(errCodeQuotaExceeded))
		})
	})
}
