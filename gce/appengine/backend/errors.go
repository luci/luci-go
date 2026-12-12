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
	"strings"

	"google.golang.org/api/googleapi"
)

// GCP Compute API error codes, reasons, and normalized metric failure reasons.
const (
	errCodeZoneResourcePoolExhausted            = "ZONE_RESOURCE_POOL_EXHAUSTED"
	errCodeZoneResourcePoolExhaustedWithDetails = "ZONE_RESOURCE_POOL_EXHAUSTED_WITH_DETAILS"
	// errCodeResourcePoolExhausted matches both generic pool exhaustion
	// ("RESOURCE_POOL_EXHAUSTED") and zone-scoped pool exhaustion
	// ("ZONE_RESOURCE_POOL_EXHAUSTED", "ZONE_RESOURCE_POOL_EXHAUSTED_WITH_DETAILS").
	// Note that errCodeResourceExhausted ("RESOURCE_EXHAUSTED") alone does not
	// match "RESOURCE_POOL_EXHAUSTED" because "_POOL_" separates "RESOURCE_" and
	// "EXHAUSTED".
	errCodeResourcePoolExhausted   = "RESOURCE_POOL_EXHAUSTED"
	errCodeResourceExhausted       = "RESOURCE_EXHAUSTED"
	errCodeQuotaExceeded           = "QUOTA_EXCEEDED"
	errReasonRateLimitExceeded     = "rateLimitExceeded"
	errReasonUserRateLimitExceeded = "userRateLimitExceeded"
	errReasonForbidden             = "forbidden"
	errReasonAccessNotConfigured   = "accessNotConfigured"
	errReasonHTTPError             = "HTTP_ERROR"
	errReasonOperationError        = "OPERATION_ERROR"
	errReasonNotFound              = "NOT_FOUND"
)

// Substrings matched against GCP Compute API error messages when classifying
// stockout and rate-limit failures.
const (
	errMsgZoneResourcePoolExhausted   = "does not have enough resources available"
	errMsgRateLimitExceeded           = "Rate Limit Exceeded"
	errMsgQueriesPerUserPer100Seconds = "Queries per user per 100 seconds"
)

// isRateLimitMessage reports whether s contains a GCE rate-limit phrase.
func isRateLimitMessage(s string) bool {
	return strings.Contains(s, errMsgQueriesPerUserPer100Seconds) ||
		strings.Contains(s, errMsgRateLimitExceeded) ||
		strings.Contains(s, errReasonRateLimitExceeded)
}

// rateLimitExceeded returns whether the given *googleapi.Error contains a rate
// limit error.
func rateLimitExceeded(err *googleapi.Error) bool {
	if err == nil {
		return false
	}
	for _, e := range err.Errors {
		switch {
		case isRateLimitMessage(e.Message):
			return true
		case e.Reason == errReasonUserRateLimitExceeded:
			return true
		case strings.Contains(e.Reason, errReasonRateLimitExceeded):
			return true
		}
	}
	return isRateLimitMessage(err.Message)
}

// isStockoutCode returns whether the given error code or reason string
// indicates a hard GCP capacity stockout.
func isStockoutCode(s string) bool {
	return strings.Contains(s, errCodeResourcePoolExhausted) ||
		strings.Contains(s, errCodeResourceExhausted)
}

// isStockoutMessage returns whether the given error message string indicates a
// hard GCP capacity stockout.
func isStockoutMessage(s string) bool {
	return isStockoutCode(s) ||
		strings.Contains(s, errMsgZoneResourcePoolExhausted)
}

// isStockoutGoogleAPIError returns whether the given *googleapi.Error indicates
// a hard GCP capacity stockout (an explicit ZONE_RESOURCE_POOL_EXHAUSTED,
// ZONE_RESOURCE_POOL_EXHAUSTED_WITH_DETAILS, RESOURCE_POOL_EXHAUSTED, or
// RESOURCE_EXHAUSTED error code or message) along with the normalized failure
// reason.
func isStockoutGoogleAPIError(gerr *googleapi.Error) (bool, string) {
	if gerr == nil {
		return false, errReasonHTTPError
	}
	reason := errReasonHTTPError
	if len(gerr.Errors) > 0 && gerr.Errors[0].Reason != "" {
		reason = gerr.Errors[0].Reason
	}
	if rateLimitExceeded(gerr) {
		return false, reason
	}
	for _, err := range gerr.Errors {
		if isStockoutCode(err.Reason) {
			return true, err.Reason
		}
		if isStockoutMessage(err.Message) {
			if reason == errReasonHTTPError {
				reason = errCodeZoneResourcePoolExhausted
			}
			return true, reason
		}
	}
	// Check the top-level error message in case GCP returns an HTTP error
	// response without populating the structured Errors slice. Do not treat bare
	// HTTP 503 responses without a stockout code or message as stockouts, as GCP
	// returns HTTP 503 (e.g. backendError) for transient internal errors that
	// must be retried in the same zone.
	if isStockoutMessage(gerr.Message) {
		if reason == errReasonHTTPError {
			reason = errCodeZoneResourcePoolExhausted
		}
		return true, reason
	}
	return false, reason
}

// isStockoutOperationErrors returns whether the operation errors include a hard
// GCP capacity stockout and the primary failure reason.
func isStockoutOperationErrors(opErrors []CommonOpError) (bool, string) {
	reason := errReasonOperationError
	for _, err := range opErrors {
		if err.Code != "" && reason == errReasonOperationError {
			reason = err.Code
		}
		if isStockoutCode(err.Code) {
			return true, err.Code
		}
		if isStockoutMessage(err.Message) {
			if reason == errReasonOperationError {
				reason = errCodeZoneResourcePoolExhausted
			}
			return true, reason
		}
	}
	return false, reason
}
