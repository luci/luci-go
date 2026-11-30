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

package format

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"golang.org/x/net/html"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/structpb"

	"go.chromium.org/luci/client/cmd/luci/base"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"
)

// HierarchyAggregations holds test verdict counts at each level of the ResultDB
// test hierarchy for inline display alongside Invocation and Test ID components.
type HierarchyAggregations struct {
	Invocation *rdbpb.TestAggregation_VerdictCounts
	Module     *rdbpb.TestAggregation_VerdictCounts
	Coarse     *rdbpb.TestAggregation_VerdictCounts
	Fine       *rdbpb.TestAggregation_VerdictCounts
}

// GetInvocation returns the invocation-level verdict counts, or nil if receiver is nil.
func (h *HierarchyAggregations) GetInvocation() *rdbpb.TestAggregation_VerdictCounts {
	if h == nil {
		return nil
	}
	return h.Invocation
}

// GetModule returns the module-level verdict counts, or nil if receiver is nil.
func (h *HierarchyAggregations) GetModule() *rdbpb.TestAggregation_VerdictCounts {
	if h == nil {
		return nil
	}
	return h.Module
}

// GetCoarse returns the coarse-level verdict counts, or nil if receiver is nil.
func (h *HierarchyAggregations) GetCoarse() *rdbpb.TestAggregation_VerdictCounts {
	if h == nil {
		return nil
	}
	return h.Coarse
}

// GetFine returns the fine-level verdict counts, or nil if receiver is nil.
func (h *HierarchyAggregations) GetFine() *rdbpb.TestAggregation_VerdictCounts {
	if h == nil {
		return nil
	}
	return h.Fine
}

// VerdictCountsTotal returns the sum of all verdict counts in vc, or 0 if vc is nil.
func VerdictCountsTotal(vc *rdbpb.TestAggregation_VerdictCounts) int64 {
	if vc == nil {
		return 0
	}
	return int64(vc.Failed) + int64(vc.ExecutionErrored) + int64(vc.Precluded) +
		int64(vc.Flaky) + int64(vc.Exonerated) + int64(vc.Passed) + int64(vc.Skipped)
}

func appendUnexpectedVerdictCountParts(parts []string, vc *rdbpb.TestAggregation_VerdictCounts) []string {
	if vc == nil {
		return parts
	}
	if vc.Failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", vc.Failed))
	}
	if vc.ExecutionErrored > 0 {
		parts = append(parts, fmt.Sprintf("%d execution_errored", vc.ExecutionErrored))
	}
	if vc.Precluded > 0 {
		parts = append(parts, fmt.Sprintf("%d precluded", vc.Precluded))
	}
	if vc.Flaky > 0 {
		parts = append(parts, fmt.Sprintf("%d flaky", vc.Flaky))
	}
	if vc.Exonerated > 0 {
		parts = append(parts, fmt.Sprintf("%d exonerated", vc.Exonerated))
	}
	return parts
}

// FormatVerdictCountsInline formats verdict counts as a compact inline bracketed
// summary, e.g. "[245 failed, 218 passed, 7 skipped]". Returns "" if vc is nil
// or all counts are zero.
func FormatVerdictCountsInline(vc *rdbpb.TestAggregation_VerdictCounts) string {
	if VerdictCountsTotal(vc) == 0 {
		return ""
	}
	parts := appendUnexpectedVerdictCountParts(nil, vc)
	hasFailures := len(parts) > 0
	if vc.Passed > 0 || hasFailures {
		parts = append(parts, fmt.Sprintf("%d passed", vc.Passed))
	}
	if vc.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", vc.Skipped))
	}
	if len(parts) == 0 {
		return ""
	}
	return fmt.Sprintf("[%s]", strings.Join(parts, ", "))
}

// FormatUnexpectedVerdictCountsInline formats non-passing verdict counts
// (failed, execution_errored, precluded, flaky, exonerated) as a compact inline
// bracketed summary for callers that only query unexpected verdicts (such as
// legacy invocations). When moreAvailable is true and at least one count is
// non-zero, ", more available" is appended. Returns "" if vc is nil or all
// non-passing counts are zero.
func FormatUnexpectedVerdictCountsInline(vc *rdbpb.TestAggregation_VerdictCounts, moreAvailable bool) string {
	parts := appendUnexpectedVerdictCountParts(nil, vc)
	if len(parts) == 0 {
		return ""
	}
	if moreAvailable {
		parts = append(parts, "more available")
	}
	return fmt.Sprintf("[%s]", strings.Join(parts, ", "))
}

// FormatVerdictCountsSummary formats verdict counts with a total count suffix,
// e.g. "[245 failed, 218 passed, 7 skipped] (470 total)", or "0 tests ran" if
// all counts are zero. Returns "" if vc is nil.
func FormatVerdictCountsSummary(vc *rdbpb.TestAggregation_VerdictCounts) string {
	if vc == nil {
		return ""
	}
	total := VerdictCountsTotal(vc)
	if total == 0 {
		return "0 tests ran"
	}
	return fmt.Sprintf("%s (%d total)", FormatVerdictCountsInline(vc), total)
}

// IsLegacyTestVariantExonerated reports whether a legacy TestVariant is
// exonerated according to v2 status_override, deprecated v1 status, or
// attached exoneration records.
func IsLegacyTestVariantExonerated(tv *rdbpb.TestVariant) bool {
	if tv == nil {
		return false
	}
	return tv.Status == rdbpb.TestVariantStatus_EXONERATED ||
		tv.StatusOverride == rdbpb.TestVerdict_EXONERATED ||
		len(tv.Exonerations) > 0
}

// LegacyTestVariantStatusV2 returns the v2 TestVerdict_Status of a legacy
// TestVariant, falling back to mapping deprecated v1 TestVariantStatus when
// StatusV2 is unspecified.
func LegacyTestVariantStatusV2(tv *rdbpb.TestVariant) rdbpb.TestVerdict_Status {
	if tv == nil {
		return rdbpb.TestVerdict_STATUS_UNSPECIFIED
	}
	if tv.StatusV2 != rdbpb.TestVerdict_STATUS_UNSPECIFIED {
		return tv.StatusV2
	}
	switch tv.Status {
	case rdbpb.TestVariantStatus_UNEXPECTED:
		return rdbpb.TestVerdict_FAILED
	case rdbpb.TestVariantStatus_FLAKY:
		return rdbpb.TestVerdict_FLAKY
	case rdbpb.TestVariantStatus_UNEXPECTEDLY_SKIPPED:
		return rdbpb.TestVerdict_EXECUTION_ERRORED
	case rdbpb.TestVariantStatus_EXPECTED:
		return rdbpb.TestVerdict_PASSED
	default:
		return rdbpb.TestVerdict_STATUS_UNSPECIFIED
	}
}

// FormatModuleStatusCountsSummary formats module status counts as a bracketed
// summary with a total count suffix, e.g. "[1 failed, 1 flaky, 18 succeeded] (20 total)".
// Returns "" if mc is nil or all counts are zero.
func FormatModuleStatusCountsSummary(mc *rdbpb.TestAggregation_ModuleStatusCounts) string {
	if mc == nil {
		return ""
	}
	hasProblems := mc.Failed > 0 || mc.Flaky > 0 || mc.Cancelled > 0
	total := mc.Failed + mc.Flaky + mc.Cancelled + mc.Running + mc.Pending + mc.Succeeded + mc.Skipped
	if total == 0 {
		return ""
	}
	var parts []string
	if mc.Failed > 0 {
		parts = append(parts, fmt.Sprintf("%d failed", mc.Failed))
	}
	if mc.Flaky > 0 {
		parts = append(parts, fmt.Sprintf("%d flaky", mc.Flaky))
	}
	if mc.Cancelled > 0 {
		parts = append(parts, fmt.Sprintf("%d cancelled", mc.Cancelled))
	}
	if mc.Running > 0 {
		parts = append(parts, fmt.Sprintf("%d running", mc.Running))
	}
	if mc.Pending > 0 {
		parts = append(parts, fmt.Sprintf("%d pending", mc.Pending))
	}
	if mc.Succeeded > 0 || hasProblems {
		parts = append(parts, fmt.Sprintf("%d succeeded", mc.Succeeded))
	}
	if mc.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d skipped", mc.Skipped))
	}
	return fmt.Sprintf("[%s] (%d total)", strings.Join(parts, ", "), total)
}

// FetchArtifactContent downloads the artifact content from fetchURL using an HTTP request with context.
func FetchArtifactContent(ctx context.Context, httpClient *http.Client, fetchURL string, out io.Writer) error {
	req, err := http.NewRequestWithContext(ctx, "GET", fetchURL, nil)
	if err != nil {
		return errors.Fmt("failed to create HTTP request: %w", err)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return errors.Fmt("HTTP GET failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.Fmt("HTTP GET failed with status %d: %s", resp.StatusCode, resp.Status)
	}
	_, err = io.Copy(out, resp.Body)
	return err
}

// FetchArtifact fetches the full content of an artifact by its ResultDB resource name.
func FetchArtifact(ctx context.Context, rdbClient rdbpb.ResultDBClient, httpClient *http.Client, artName string) ([]byte, error) {
	art, err := rdbClient.GetArtifact(ctx, &rdbpb.GetArtifactRequest{Name: artName})
	if err != nil {
		return nil, errors.Fmt("GetArtifact RPC failed: %w", err)
	}
	if art.FetchUrl == "" {
		return nil, errors.Fmt("artifact %q has no fetch URL", artName)
	}
	var buf bytes.Buffer
	if err := FetchArtifactContent(ctx, httpClient, art.FetchUrl, &buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// PrintTestID prints the structured or flat test identifier of a test result to stdout.
func PrintTestID(ctx context.Context, schemasClient rdbpb.SchemasClient, res *rdbpb.TestResult) {
	PrintTestIDWithAggregations(ctx, schemasClient, res, nil)
}

// FprintTestID prints the structured or flat test identifier of a test result to out.
func FprintTestID(out io.Writer, ctx context.Context, schemasClient rdbpb.SchemasClient, res *rdbpb.TestResult) {
	FprintTestIDWithAggregations(out, ctx, schemasClient, res, nil)
}

// PrintTestIDWithAggregations prints the structured or flat test identifier of a
// test result, optionally annotating the module, coarse, and fine hierarchy levels
// with inline verdict counts from aggs.
func PrintTestIDWithAggregations(ctx context.Context, schemasClient rdbpb.SchemasClient, res *rdbpb.TestResult, aggs *HierarchyAggregations) {
	FprintTestIDWithAggregations(os.Stdout, ctx, schemasClient, res, aggs)
}

// FprintTestIDWithAggregations prints the structured or flat test identifier of a
// test result to out, optionally annotating the module, coarse, and fine hierarchy
// levels with inline verdict counts from aggs.
func FprintTestIDWithAggregations(out io.Writer, ctx context.Context, schemasClient rdbpb.SchemasClient, res *rdbpb.TestResult, aggs *HierarchyAggregations) {
	appendCounts := func(val string, vc *rdbpb.TestAggregation_VerdictCounts) string {
		if c := FormatVerdictCountsInline(vc); c != "" {
			return val + " " + c
		}
		return val
	}

	st := res.TestIdStructured
	if st != nil && st.ModuleScheme != "" && st.ModuleScheme != "legacy" {
		fmt.Fprintln(out, "Test ID:")
		var scheme *rdbpb.Scheme
		var err error
		if schemasClient != nil {
			// Suppress pRPC Warning logs when callers pass an unregistered or
			// custom scheme (e.g. -scheme tradefed); falls back to generic labels.
			probeCtx := logging.SetLevel(ctx, logging.Error)
			scheme, err = schemasClient.GetScheme(probeCtx, &rdbpb.GetSchemeRequest{Name: "schema/schemes/" + st.ModuleScheme})
		}
		if err == nil && scheme != nil {
			modLabel := "Module"
			if scheme.HumanReadableName != "" {
				modLabel = fmt.Sprintf("Module (%s)", scheme.HumanReadableName)
			}
			fmt.Fprintf(out, "  %s: %s\n", modLabel, appendCounts(st.ModuleName, aggs.GetModule()))
			if st.CoarseName != "" {
				label := "Coarse"
				if scheme.Coarse != nil && scheme.Coarse.HumanReadableName != "" {
					label = scheme.Coarse.HumanReadableName
				}
				fmt.Fprintf(out, "  %s: %s\n", label, appendCounts(st.CoarseName, aggs.GetCoarse()))
			}
			if st.FineName != "" {
				label := "Fine"
				if scheme.Fine != nil && scheme.Fine.HumanReadableName != "" {
					label = scheme.Fine.HumanReadableName
				}
				fmt.Fprintf(out, "  %s: %s\n", label, appendCounts(st.FineName, aggs.GetFine()))
			}
			if st.CaseName != "" {
				label := "Case"
				if scheme.Case != nil && scheme.Case.HumanReadableName != "" {
					label = scheme.Case.HumanReadableName
				}
				fmt.Fprintf(out, "  %s: %s\n", label, st.CaseName)
			}
		} else {
			modVal := fmt.Sprintf("%s (scheme: %s)", st.ModuleName, st.ModuleScheme)
			fmt.Fprintf(out, "  Module:    %s\n", appendCounts(modVal, aggs.GetModule()))
			if st.CoarseName != "" {
				fmt.Fprintf(out, "  Coarse:    %s\n", appendCounts(st.CoarseName, aggs.GetCoarse()))
			}
			if st.FineName != "" {
				fmt.Fprintf(out, "  Fine:      %s\n", appendCounts(st.FineName, aggs.GetFine()))
			}
			if st.CaseName != "" {
				fmt.Fprintf(out, "  Case:      %s\n", st.CaseName)
			}
		}
	} else {
		fmt.Fprintf(out, "Test ID:   %s\n", res.TestId)
	}
}

// maxInlineArtifactBytes is the maximum size (64 KiB) of an embedded
// <text-artifact> in summary_html that will be fetched and expanded inline
// automatically.
const maxInlineArtifactBytes = 64 * 1024

// FormatSummaryHTML converts a test result's summary_html into plain text,
// automatically expanding small embedded <text-artifact> tags inline when
// rdbClient and httpClient are provided.
func FormatSummaryHTML(ctx context.Context, rdbClient rdbpb.ResultDBClient, httpClient *http.Client, resName, htmlStr string) string {
	summary, _ := FormatSummaryHTMLWithExpanded(ctx, rdbClient, httpClient, resName, htmlStr)
	return summary
}

// FormatSummaryHTMLWithExpanded converts a test result's summary_html into
// plain text and returns the set of direct test-result artifact IDs whose full
// contents were expanded inline.
func FormatSummaryHTMLWithExpanded(ctx context.Context, rdbClient rdbpb.ResultDBClient, httpClient *http.Client, resName, htmlStr string) (string, map[string]bool) {
	var expanded map[string]bool
	re := regexp.MustCompile(`<text-artifact\s+([^>]+)>`)
	htmlStr = re.ReplaceAllStringFunc(htmlStr, func(tag string) string {
		match := re.FindStringSubmatch(tag)
		if len(match) < 2 {
			return tag
		}
		attrs := match[1]
		idRe := regexp.MustCompile(`artifact-id="([^"]+)"`)
		idMatch := idRe.FindStringSubmatch(attrs)
		if len(idMatch) < 2 {
			return tag
		}
		artID := idMatch[1]
		if rdbClient == nil || httpClient == nil {
			return fmt.Sprintf("[Embedded Artifact: %s - use 'luci artifact get' to view]", artID)
		}
		isInvLevel := strings.Contains(attrs, "inv-level")
		encodedArtID := url.PathEscape(artID)
		var artName string
		if isInvLevel {
			idx := strings.Index(resName, "/tests/")
			if idx != -1 {
				artName = resName[:idx] + "/artifacts/" + encodedArtID
			} else {
				artName = resName + "/artifacts/" + encodedArtID
			}
		} else {
			artName = resName + "/artifacts/" + encodedArtID
		}
		art, err := rdbClient.GetArtifact(ctx, &rdbpb.GetArtifactRequest{Name: artName})
		if err != nil || art == nil || art.FetchUrl == "" {
			return fmt.Sprintf("[Failed to fetch embedded artifact: %s]", artID)
		}
		if art.SizeBytes > maxInlineArtifactBytes {
			return fmt.Sprintf("[Embedded Artifact: %s (%s) - use 'luci artifact get' to view]", artID, FormatSize(art.SizeBytes))
		}
		var buf bytes.Buffer
		if err := FetchArtifactContent(ctx, httpClient, art.FetchUrl, &buf); err != nil {
			return fmt.Sprintf("[Failed to fetch embedded artifact: %s]", artID)
		}
		if !isInvLevel {
			if expanded == nil {
				expanded = make(map[string]bool)
			}
			expanded[artID] = true
		}
		return fmt.Sprintf("\n--- Embedded Artifact: %s ---\n%s\n--- End Artifact ---", artID, buf.String())
	})
	htmlStr = strings.ReplaceAll(htmlStr, "<br>", "\n")
	htmlStr = strings.ReplaceAll(htmlStr, "<br/>", "\n")
	htmlStr = strings.ReplaceAll(htmlStr, "<br />", "\n")
	htmlStr = strings.ReplaceAll(htmlStr, "</p>", "\n")
	return StripHTML(htmlStr), expanded
}

// TruncateUTF8Prefix truncates s to at most maxBytes bytes without splitting a
// multi-byte UTF-8 rune, preserving non-UTF-8 byte runs as-is.
func TruncateUTF8Prefix(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && maxBytes-cut < utf8.UTFMax-1 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	if cut == maxBytes || !utf8.RuneStart(s[cut]) {
		return s[:maxBytes]
	}
	if _, width := utf8.DecodeRuneInString(s[cut:]); cut+width > maxBytes {
		return s[:cut]
	}
	if s[cut] >= 0xC2 && s[cut] <= 0xF4 && !utf8.FullRuneInString(s[cut:]) {
		return s[:cut]
	}
	return s[:maxBytes]
}

// TruncateOutputBytes middle-truncates s to at most maxBytes UTF-8 bytes when
// len(s) > maxBytes, preserving the leading ~60% (headers and primary error)
// and trailing ~40% (bottom stack frames) with an inline marker containing hint.
func TruncateOutputBytes(s string, maxBytes int, hint string) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	omit := len(s) - maxBytes
	for range 3 {
		marker := fmt.Sprintf("\n... (%d bytes truncated; %s) ...\n", omit, hint)
		if len(marker) >= maxBytes {
			return TruncateUTF8Prefix(s, maxBytes)
		}
		avail := maxBytes - len(marker)
		headLen := (avail * 3) / 5
		for headLen > 0 && !utf8.RuneStart(s[headLen]) {
			headLen--
		}
		if nl := strings.LastIndexByte(s[:headLen], '\n'); nl >= headLen/2 {
			headLen = nl
		}
		tailLen := avail - headLen
		tailStart := len(s) - tailLen
		for tailStart < len(s) && !utf8.RuneStart(s[tailStart]) {
			tailStart++
		}
		if nl := strings.IndexByte(s[tailStart:], '\n'); nl >= 0 && nl < tailLen/2 {
			tailStart += nl + 1
		}
		newOmit := tailStart - headLen
		if newOmit == omit {
			return s[:headLen] + marker + s[tailStart:]
		}
		omit = newOmit
	}
	marker := fmt.Sprintf("\n... (%d bytes truncated; %s) ...\n", omit, hint)
	if len(marker) >= maxBytes {
		return TruncateUTF8Prefix(s, maxBytes)
	}
	avail := maxBytes - len(marker)
	headLen := (avail * 3) / 5
	for headLen > 0 && !utf8.RuneStart(s[headLen]) {
		headLen--
	}
	tailStart := len(s) - (avail - headLen)
	for tailStart < len(s) && !utf8.RuneStart(s[tailStart]) {
		tailStart++
	}
	return s[:headLen] + marker + s[tailStart:]
}

func PrintAdditionalMetadata(res *rdbpb.TestResult) {
	FprintAdditionalMetadata(os.Stdout, res)
}

func FprintAdditionalMetadata(out io.Writer, res *rdbpb.TestResult) {
	if tm := res.TestMetadata; tm != nil {
		if loc := tm.Location; loc != nil {
			fmt.Fprintf(out, "Location:  repo: %s, file: %s", loc.Repo, loc.FileName)
			if loc.Line > 0 {
				fmt.Fprintf(out, ", line: %d", loc.Line)
			}
			fmt.Fprintln(out)
		}
		if bc := tm.BugComponent; bc != nil {
			if bc.GetIssueTracker() != nil {
				fmt.Fprintf(out, "Bug Component: issue tracker %d\n", bc.GetIssueTracker().ComponentId)
			} else if bc.GetMonorail() != nil {
				fmt.Fprintf(out, "Bug Component: monorail %s/%s\n", bc.GetMonorail().Project, bc.GetMonorail().Value)
			}
		}
		if tm.PreviousTestId != "" {
			fmt.Fprintf(out, "Prev ID:   %s\n", tm.PreviousTestId)
		}
		if tm.Properties != nil {
			b, _ := protojson.MarshalOptions{Multiline: true, Indent: "  "}.Marshal(tm.Properties)
			fmt.Fprintf(out, "Metadata Properties:\n%s\n", string(b))
		}
	}
	if len(res.Tags) > 0 {
		fmt.Fprintln(out, "Tags:")
		for _, tag := range res.Tags {
			fmt.Fprintf(out, "  %s: %s\n", tag.Key, tag.Value)
		}
	}
	if res.Properties != nil {
		b, _ := protojson.MarshalOptions{Multiline: true, Indent: "  "}.Marshal(res.Properties)
		fmt.Fprintf(out, "Properties:\n%s\n", string(b))
	}
}

func ParseInvocationContext(resultName string) string {
	parts := strings.Split(resultName, "/")
	if len(parts) < 2 {
		return ""
	}
	invID := parts[1]
	if strings.HasPrefix(invID, "build-") {
		return fmt.Sprintf("build %s", strings.TrimPrefix(invID, "build-"))
	}
	if strings.HasPrefix(invID, "task-") {
		taskParts := strings.Split(strings.TrimPrefix(invID, "task-"), "-")
		if len(taskParts) > 0 {
			return fmt.Sprintf("task %s", taskParts[len(taskParts)-1])
		}
		return fmt.Sprintf("task %s", strings.TrimPrefix(invID, "task-"))
	}
	return fmt.Sprintf("invocation %s", invID)
}

// FormatTestResultBreadcrumb returns a compact human-readable breadcrumb for a test result.
// e.g. "Result 0c30c334-01920 in task 7a07b808bfa95b11"
func FormatTestResultBreadcrumb(resultName string) string {
	invLabel := ParseInvocationContext(resultName)
	var resultID string
	if idx := strings.Index(resultName, "/results/"); idx != -1 {
		rest := resultName[idx+len("/results/"):]
		if slashIdx := strings.Index(rest, "/"); slashIdx != -1 {
			resultID = rest[:slashIdx]
		} else {
			resultID = rest
		}
	}
	if resultID != "" && invLabel != "" {
		return fmt.Sprintf("Result %s in %s", resultID, invLabel)
	}
	if resultID != "" {
		return fmt.Sprintf("Result %s", resultID)
	}
	if invLabel != "" {
		return invLabel
	}
	return resultName
}

// FormatWorkUnitBreadcrumb returns a compact human-readable breadcrumb for a work unit.
// e.g. "Work Unit run-tests in build 8673802696052024673"
func FormatWorkUnitBreadcrumb(wuName string) string {
	invLabel := ParseInvocationContext(wuName)
	var wuID string
	if idx := strings.Index(wuName, "/workUnits/"); idx != -1 {
		rest := wuName[idx+len("/workUnits/"):]
		if slashIdx := strings.Index(rest, "/"); slashIdx != -1 {
			wuID = rest[:slashIdx]
		} else {
			wuID = rest
		}
	}
	if wuID != "" && invLabel != "" {
		return fmt.Sprintf("Work Unit %s in %s", wuID, invLabel)
	}
	if wuID != "" {
		return fmt.Sprintf("Work Unit %s", wuID)
	}
	if invLabel != "" {
		return invLabel
	}
	return wuName
}

// FormatInvocationBreadcrumb returns a compact human-readable breadcrumb for an invocation.
// e.g. "build 8673802696052024673" or "invocation u-root-2026-..."
func FormatInvocationBreadcrumb(invName string) string {
	invLabel := ParseInvocationContext(invName)
	if invLabel != "" {
		return invLabel
	}
	return invName
}

// ParentGroup holds grouping info for test results or artifacts.
type ParentGroup struct {
	Label string // e.g. "Task 7a07b808bfa95b11", "Work Unit run-tests", "build-867380...", "u-foo"
	ID    string // canonical parent resource name or ID
}

// GetParentGroup determines the immediate parent task, work unit, or legacy invocation.
// The label uses "Task" ONLY when the parent is actually a Swarming task; otherwise it
// uses "Work Unit <id>" or the legacy invocation ID.
func GetParentGroup(name string) ParentGroup {
	if strings.Contains(name, "/workUnits/") {
		idx := strings.Index(name, "/workUnits/")
		rest := name[idx+len("/workUnits/"):]
		wuID := rest
		if slash := strings.Index(rest, "/"); slash != -1 {
			wuID = rest[:slash]
		}
		parentName := name[:idx+len("/workUnits/")+len(wuID)]
		return ParentGroup{
			Label: fmt.Sprintf("Work Unit %s", wuID),
			ID:    parentName,
		}
	}

	if strings.HasPrefix(name, "invocations/") {
		parts := strings.Split(name, "/")
		if len(parts) >= 2 {
			invID := parts[1]
			parentName := "invocations/" + invID
			if strings.HasPrefix(invID, "task-") {
				taskParts := strings.Split(strings.TrimPrefix(invID, "task-"), "-")
				taskID := taskParts[len(taskParts)-1]
				return ParentGroup{
					Label: fmt.Sprintf("Task %s", taskID),
					ID:    parentName,
				}
			}
			return ParentGroup{
				Label: invID,
				ID:    parentName,
			}
		}
	}

	return ParentGroup{
		Label: name,
		ID:    name,
	}
}

func FormatVariant(v *rdbpb.Variant) string {
	if v == nil {
		return ""
	}
	keys := make([]string, 0, len(v.GetDef()))
	for k := range v.GetDef() {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, v.GetDef()[k]))
	}
	return strings.Join(parts, " ")
}

func FormatDuration(d *durationpb.Duration) string {
	if d == nil {
		return "N/A"
	}
	return d.AsDuration().String()
}

func StripHTML(s string) string {
	var b strings.Builder
	z := html.NewTokenizer(strings.NewReader(s))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt == html.TextToken {
			b.Write(z.Text())
		}
	}
	return strings.TrimSpace(html.UnescapeString(b.String()))
}

func FormatSize(sizeBytes int64) string {
	if sizeBytes < 0 {
		return "0 B"
	}
	const unit = 1024
	if sizeBytes < unit {
		return fmt.Sprintf("%d B", sizeBytes)
	}
	div, exp := int64(unit), 0
	for n := sizeBytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	prefixes := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	if exp < len(prefixes) {
		return fmt.Sprintf("%.1f %s (%d bytes)", float64(sizeBytes)/float64(div), prefixes[exp], sizeBytes)
	}
	return fmt.Sprintf("%d bytes", sizeBytes)
}

// FormatCompactSize formats a byte count as a compact human-readable string
// (e.g. "671 B", "45.1 KiB", "18.4 MiB") without the raw byte count suffix.
func FormatCompactSize(sizeBytes int64) string {
	if sizeBytes < 0 {
		return "0 B"
	}
	const unit = 1024
	if sizeBytes < unit {
		return fmt.Sprintf("%d B", sizeBytes)
	}
	div, exp := int64(unit), 0
	for n := sizeBytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	prefixes := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	if exp < len(prefixes) {
		return fmt.Sprintf("%.1f %s", float64(sizeBytes)/float64(div), prefixes[exp])
	}
	return fmt.Sprintf("%d B", sizeBytes)
}

// PrintFailureReason prints the failure reason error message(s) and stack trace(s).
func PrintFailureReason(fr *rdbpb.FailureReason, indent string) {
	FprintFailureReason(os.Stdout, fr, indent)
}

// FprintFailureReason prints the failure reason error message(s) and stack trace(s) to out.
func FprintFailureReason(out io.Writer, fr *rdbpb.FailureReason, indent string) {
	if fr == nil {
		return
	}
	if len(fr.Errors) == 0 {
		if fr.PrimaryErrorMessage != "" {
			fmt.Fprintf(out, "%sError:     %s\n", indent, fr.PrimaryErrorMessage)
		}
		return
	}

	for i, errItem := range fr.Errors {
		errMsg := errItem.Message
		if errMsg == "" && i == 0 && fr.PrimaryErrorMessage != "" {
			errMsg = fr.PrimaryErrorMessage
		}

		if errMsg != "" {
			var prefix string
			if len(fr.Errors) > 1 {
				prefix = fmt.Sprintf("%sError #%d: ", indent, i+1)
			} else {
				prefix = fmt.Sprintf("%sError:     ", indent)
			}

			lines := strings.Split(strings.TrimRight(errMsg, "\n"), "\n")
			if len(lines) == 1 {
				fmt.Fprintf(out, "%s%s\n", prefix, lines[0])
			} else {
				fmt.Fprintf(out, "%s\n", strings.TrimRight(prefix, " "))
				for _, l := range lines {
					fmt.Fprintf(out, "%s  %s\n", indent, l)
				}
			}
		}

		if errItem.Trace != "" {
			traceIndent := indent + "  "
			fmt.Fprintf(out, "%sStack Trace:\n", indent)
			for _, l := range strings.Split(strings.TrimRight(errItem.Trace, "\n"), "\n") {
				fmt.Fprintf(out, "%s%s\n", traceIndent, l)
			}
		}
	}
}

// TruncateFirstLine returns the first non-empty line of text, trimmed to maxLen characters with "..." if longer.
// It also returns whether the input text was truncated (e.g. had more lines or exceeded maxLen).
func TruncateFirstLine(s string, maxLen int) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", false
	}
	truncated := false
	if idx := strings.Index(s, "\n"); idx != -1 {
		s = strings.TrimSpace(s[:idx])
		truncated = true
	}
	if maxLen > 0 {
		runes := []rune(s)
		if len(runes) > maxLen {
			s = string(runes[:maxLen]) + "..."
			truncated = true
		}
	}
	return s, truncated
}

// FormatFailureReasonFirstLine extracts the first line of a failure reason for compact summary display,
// and returns whether the failure reason contains more details (such as a stack trace or additional lines/errors).
func FormatFailureReasonFirstLine(fr *rdbpb.FailureReason, maxLen int) (string, bool) {
	if fr == nil {
		return "", false
	}
	msg := fr.PrimaryErrorMessage
	hasMore := len(fr.Errors) > 1
	if len(fr.Errors) > 0 {
		if fr.Errors[0].Message != "" {
			msg = fr.Errors[0].Message
		}
		if fr.Errors[0].Trace != "" {
			hasMore = true
		}
	}
	if msg == "" && len(fr.Errors) > 0 && fr.Errors[0].Trace != "" {
		msg = fr.Errors[0].Trace
	}
	res, truncated := TruncateFirstLine(msg, maxLen)
	return res, truncated || hasMore
}

// artifactTypeSortOrder defines priority tiers for common debugging artifact
// types, matching Huckle ATI's getRecommendedDebugArtifacts / compareArtifacts
// ordering so the most useful diagnostic logs appear at the top.
var artifactTypeSortOrder = map[string]int{
	"LOGCAT":     0,
	"BUGREPORT":  1,
	"BUGREPORTZ": 1,
	"SCREENSHOT": 2,
	"HOST_LOG":   3,
}

const (
	otherTypedArtifactPriority = 100
	untypedArtifactPriority    = 101
)

func artifactDisplayName(art *rdbpb.Artifact) string {
	if id := art.GetArtifactId(); id != "" {
		return id
	}
	return art.GetName()
}

func isGenericFormatArtifactType(artType string) bool {
	switch artType {
	case "", "TEXT", "PNG", "JPEG", "JPG", "WEBP", "ZIP", "GZIP":
		return true
	default:
		return false
	}
}

// effectiveArtifactTypeAndPriority returns the normalized artifact type and
// priority tier for sorting. When ArtifactType is empty or a generic file-format
// type (e.g. TEXT, PNG, ZIP), it falls back to filename-based inference so
// PNG-typed screenshots or TEXT-typed host logs are promoted to their diagnostic
// priority tier without overriding specific domain types like CUTTLEFISH_LOG.
func effectiveArtifactTypeAndPriority(art *rdbpb.Artifact) (string, int) {
	artType := strings.ToUpper(strings.TrimSpace(art.GetArtifactType()))
	if p, ok := artifactTypeSortOrder[artType]; ok {
		return artType, p
	}

	if isGenericFormatArtifactType(artType) {
		lowerName := strings.ToLower(artifactDisplayName(art))
		switch {
		case strings.Contains(lowerName, "logcat"):
			return "LOGCAT", artifactTypeSortOrder["LOGCAT"]
		case strings.Contains(lowerName, "bugreport"):
			return "BUGREPORT", artifactTypeSortOrder["BUGREPORT"]
		case strings.Contains(lowerName, "screenshot"):
			return "SCREENSHOT", artifactTypeSortOrder["SCREENSHOT"]
		case strings.Contains(lowerName, "host_log") || strings.Contains(lowerName, "hostlog"):
			return "HOST_LOG", artifactTypeSortOrder["HOST_LOG"]
		}
	}

	if artType != "" {
		return artType, otherTypedArtifactPriority
	}
	return "", untypedArtifactPriority
}

func isTestResultArtifact(art *rdbpb.Artifact) bool {
	return strings.Contains(art.GetName(), "/tests/")
}

func isHighPriorityDiagnosticArtifact(art *rdbpb.Artifact) bool {
	_, prio := effectiveArtifactTypeAndPriority(art)
	return prio < otherTypedArtifactPriority
}

func isLowerAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

// containsToken reports whether lowercased s contains lowercased tok bounded by
// non-alphanumeric ASCII characters (or string start/end).
func containsToken(s, tok string) bool {
	for off := 0; tok != "" && off+len(tok) <= len(s); {
		i := strings.Index(s[off:], tok)
		if i < 0 {
			return false
		}
		st, end := off+i, off+i+len(tok)
		if (st == 0 || !isLowerAlphaNum(s[st-1])) && (end == len(s) || !isLowerAlphaNum(s[end])) {
			return true
		}
		off = st + 1
	}
	return false
}

func matchesTestToken(lowerBase, tok string) bool {
	return len(tok) >= 6 && tok != "hosttest" && tok != "devicetest" && containsToken(lowerBase, tok)
}

func matchesTargetTestOrResult(art *rdbpb.Artifact, targetTestID, targetResultID string) bool {
	lowerBase := strings.ToLower(path.Base(artifactDisplayName(art)))
	if len(targetResultID) >= 6 && containsToken(lowerBase, strings.ToLower(targetResultID)) {
		return true
	}
	if targetTestID == "" {
		return false
	}
	id := strings.ToLower(targetTestID)
	if before, method, ok := strings.Cut(id, "#"); ok {
		if i := strings.LastIndexAny(before, ".:/!"); i >= 0 {
			before = before[i+1:]
		}
		if i := strings.IndexAny(method, "[("); i > 0 {
			method = method[:i]
		}
		if before != "" && method != "" {
			for _, sep := range []string{"#", ".", "_", "-"} {
				if containsToken(lowerBase, before+sep+method) {
					return true
				}
			}
		}
		return matchesTestToken(lowerBase, before) || matchesTestToken(lowerBase, method)
	}
	for {
		i := strings.LastIndexAny(id, ":/!")
		if i < 0 || len(id[i+1:]) >= 4 {
			if i >= 0 {
				id = id[i+1:]
			}
			break
		}
		id = id[:i]
	}
	return matchesTestToken(lowerBase, id) || matchesTestToken(lowerBase, strings.ReplaceAll(id, ".", "_"))
}

// FilterRecommendedDebugArtifacts returns a new slice containing only the
// recommended diagnostic artifacts from artifacts, sorted with target-test/result
// matches first followed by Huckle ATI artifact priority ordering.
func FilterRecommendedDebugArtifacts(artifacts []*rdbpb.Artifact, targetTestID, targetResultID string) []*rdbpb.Artifact {
	var targetMatches, diagnostic []*rdbpb.Artifact
	checkTarget := targetTestID != "" || targetResultID != ""
	for _, art := range artifacts {
		if checkTarget && matchesTargetTestOrResult(art, targetTestID, targetResultID) {
			targetMatches = append(targetMatches, art)
		} else if isHighPriorityDiagnosticArtifact(art) {
			diagnostic = append(diagnostic, art)
		}
	}
	SortArtifacts(targetMatches)
	SortArtifacts(diagnostic)
	return append(targetMatches, diagnostic...)
}

// SortArtifacts sorts artifacts in place using Huckle ATI's priority ordering:
//  1. Priority artifact types first: LOGCAT (0) -> BUGREPORT/BUGREPORTZ (1) ->
//     SCREENSHOT (2) -> HOST_LOG (3) -> non-diagnostic test-result artifacts ->
//     other typed work-unit artifacts (100, sorted alphabetically by
//     ArtifactType) -> untyped work-unit artifacts (101). Untyped artifacts with
//     recognizable names (logcat, bugreport, screenshot*.png, host_log) are
//     promoted to their corresponding priority tier.
//  2. Within the same type tier, test-result-scoped artifacts come before
//     work-unit-scoped artifacts (since test-level logs are more targeted).
//  3. Alphabetical by ArtifactId (case-insensitive, with case-sensitive and
//     resource Name tie-breakers for determinism).
func SortArtifacts(artifacts []*rdbpb.Artifact) {
	sort.SliceStable(artifacts, func(i, j int) bool {
		a, b := artifacts[i], artifacts[j]
		typeA, prioA := effectiveArtifactTypeAndPriority(a)
		typeB, prioB := effectiveArtifactTypeAndPriority(b)
		trA, trB := isTestResultArtifact(a), isTestResultArtifact(b)
		if prioA >= otherTypedArtifactPriority && prioB >= otherTypedArtifactPriority && trA != trB {
			return trA
		}
		if prioA != prioB {
			return prioA < prioB
		}
		if prioA == otherTypedArtifactPriority && typeA != typeB {
			return typeA < typeB
		}
		if trA != trB {
			return trA
		}
		nameA, nameB := artifactDisplayName(a), artifactDisplayName(b)
		lowerA, lowerB := strings.ToLower(nameA), strings.ToLower(nameB)
		if lowerA != lowerB {
			return lowerA < lowerB
		}
		if nameA != nameB {
			return nameA < nameB
		}
		return a.GetName() < b.GetName()
	})
}

// FormatArtifactFetchHint returns a copy-pasteable CLI command template for
// fetching an artifact from the same parent or invocation as sampleArtifactName.
// Returns "" if sampleArtifactName does not belong to a root or legacy invocation.
func FormatArtifactFetchHint(sampleArtifactName string, invocationWide bool) string {
	isRoot := strings.HasPrefix(sampleArtifactName, "rootInvocations/")
	isLegacy := strings.HasPrefix(sampleArtifactName, "invocations/")
	if !isRoot && !isLegacy {
		return ""
	}
	meta := base.ExtractArtifactMetadata(sampleArtifactName)
	if meta.InvocationID == "" {
		return ""
	}
	quotedInv := base.ShellQuoteIfNeeded(meta.InvocationID)
	if invocationWide {
		return fmt.Sprintf("luci artifact <get|head|tail> -invocationid=%s -artifactid=<ARTIFACT_ID> [FLAGS]", quotedInv)
	}
	if meta.TestID != "" && meta.ResultID != "" {
		if meta.WorkUnitID != "" {
			return fmt.Sprintf("luci test-result artifact <get|head|tail> -invocationid=%s -workunitid=%s -testid=%s -resultid=%s -artifactid=<ARTIFACT_ID>",
				quotedInv,
				base.ShellQuoteIfNeeded(meta.WorkUnitID),
				base.ShellQuoteIfNeeded(meta.TestID),
				base.ShellQuoteIfNeeded(meta.ResultID))
		}
		return fmt.Sprintf("luci test-result artifact <get|head|tail> -invocationid=%s -testid=%s -resultid=%s -artifactid=<ARTIFACT_ID>",
			quotedInv,
			base.ShellQuoteIfNeeded(meta.TestID),
			base.ShellQuoteIfNeeded(meta.ResultID))
	}
	if meta.WorkUnitID != "" {
		return fmt.Sprintf("luci work-unit artifact <get|head|tail> -invocationid=%s -workunitid=%s -artifactid=<ARTIFACT_ID>",
			quotedInv,
			base.ShellQuoteIfNeeded(meta.WorkUnitID))
	}
	if isLegacy {
		return fmt.Sprintf("luci artifact <get|head|tail> -invocationid=%s -artifactid=<ARTIFACT_ID>", quotedInv)
	}
	return ""
}

// FormatReadyArtifactGetCommand returns a literal, shell-quoted
// `luci ... artifact get` command targeting artifactName with concrete owning
// ID and artifact ID flags filled in. Returns "" if artifactName does not belong
// to a root or legacy invocation or does not specify an invocation and artifact ID.
func FormatReadyArtifactGetCommand(artifactName string) string {
	isRoot := strings.HasPrefix(artifactName, "rootInvocations/")
	isLegacy := strings.HasPrefix(artifactName, "invocations/")
	if !isRoot && !isLegacy {
		return ""
	}
	meta := base.ExtractArtifactMetadata(artifactName)
	if meta.InvocationID == "" || meta.ArtifactID == "" {
		return ""
	}
	quotedInv := base.ShellQuoteIfNeeded(meta.InvocationID)
	quotedArt := base.ShellQuoteIfNeeded(meta.ArtifactID)
	flags := meta.FormatFlags()
	if flags != "" {
		flags = " " + flags
	}
	if meta.TestID != "" && meta.ResultID != "" {
		return fmt.Sprintf("luci test-result artifact get -invocationid=%s%s -artifactid=%s", quotedInv, flags, quotedArt)
	}
	if meta.WorkUnitID != "" || isLegacy {
		return fmt.Sprintf("luci artifact get -invocationid=%s%s -artifactid=%s", quotedInv, flags, quotedArt)
	}
	return ""
}

// PrintArtifactList prints a formatted 1-line-per-artifact table to stdout,
// sorted by Huckle ATI artifact priority.
func PrintArtifactList(artifacts []*rdbpb.Artifact) {
	PrintArtifactListTo(os.Stdout, artifacts)
}

// PrintArtifactListTo prints a formatted 1-line-per-artifact table to out,
// sorted by Huckle ATI artifact priority.
func PrintArtifactListTo(out io.Writer, artifacts []*rdbpb.Artifact) {
	printArtifactList(out, artifacts, false)
}

// PrintInvocationArtifactList prints an invocation-wide 1-line-per-artifact
// table to stdout, including copy-pasteable target flags for each row.
func PrintInvocationArtifactList(artifacts []*rdbpb.Artifact) {
	PrintInvocationArtifactListTo(os.Stdout, artifacts)
}

// PrintInvocationArtifactListTo prints an invocation-wide 1-line-per-artifact
// table to out, including copy-pasteable target flags for each row.
func PrintInvocationArtifactListTo(out io.Writer, artifacts []*rdbpb.Artifact) {
	printArtifactList(out, artifacts, true)
}

// PrintArtifactTableTo prints the compact 1-line-per-artifact table rows for
// artifacts in their given order, without sorting or printing a footer hint.
func PrintArtifactTableTo(out io.Writer, artifacts []*rdbpb.Artifact, includeMetadata bool) {
	printArtifactTable(out, artifacts, includeMetadata, false)
}

func printArtifactTable(out io.Writer, artifacts []*rdbpb.Artifact, includeMetadata, includeLegacyInvFlag bool) {
	if len(artifacts) == 0 {
		return
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	if includeMetadata {
		fmt.Fprintln(tw, "  ARTIFACT ID\tTYPE\tSIZE\tCONTENT-TYPE\tFLAGS")
	} else {
		fmt.Fprintln(tw, "  ARTIFACT ID\tTYPE\tSIZE\tCONTENT-TYPE")
	}
	for _, art := range artifacts {
		artType := art.GetArtifactType()
		if artType == "" {
			artType = "-"
		}
		sizeStr := "-"
		if art.GetSizeBytes() > 0 {
			sizeStr = FormatCompactSize(art.GetSizeBytes())
		}
		contentType := art.GetContentType()
		if contentType == "" {
			contentType = "-"
		}
		if includeMetadata {
			meta := base.ExtractArtifactMetadata(art.GetName())
			flags := meta.FormatFlags()
			if includeLegacyInvFlag && meta.InvocationID != "" {
				invFlag := "-invocationid=" + base.ShellQuoteIfNeeded(meta.InvocationID)
				if flags != "" {
					flags = invFlag + " " + flags
				} else {
					flags = invFlag
				}
			}
			if flags == "" {
				flags = "-"
			}
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\t%s\n", art.GetArtifactId(), artType, sizeStr, contentType, flags)
		} else {
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", art.GetArtifactId(), artType, sizeStr, contentType)
		}
	}
	_ = tw.Flush()
}

func printArtifactList(out io.Writer, artifacts []*rdbpb.Artifact, includeMetadata bool) {
	if len(artifacts) == 0 {
		fmt.Fprintf(out, "  (no artifacts)\n\n")
		return
	}

	sorted := make([]*rdbpb.Artifact, len(artifacts))
	copy(sorted, artifacts)
	SortArtifacts(sorted)

	PrintArtifactTableTo(out, sorted, includeMetadata)
	fmt.Fprintln(out)

	if hint := FormatArtifactFetchHint(sorted[0].GetName(), includeMetadata); hint != "" {
		fmt.Fprintf(out, "To fetch an artifact:\n  %s\n\n", hint)
	}
}

// FormatRootInvocationState formats the state and finalization state of a RootInvocation.
func FormatRootInvocationState(rootInv *rdbpb.RootInvocation) string {
	if rootInv == nil {
		return ""
	}
	var stateStr string
	if rootInv.GetState() != rdbpb.RootInvocation_STATE_UNSPECIFIED {
		stateStr = rootInv.GetState().String()
	}
	var finStr string
	if rootInv.GetFinalizationState() != rdbpb.RootInvocation_FINALIZATION_STATE_UNSPECIFIED {
		finStr = rootInv.GetFinalizationState().String()
	}
	if stateStr != "" && finStr != "" {
		return fmt.Sprintf("%s (%s)", stateStr, finStr)
	}
	if stateStr != "" {
		return stateStr
	}
	return finStr
}

// FormatBuildDescriptor formats a BuildDescriptor (such as an AndroidBuildDescriptor or URL)
// into a concise single-line string.
func FormatBuildDescriptor(bd *rdbpb.BuildDescriptor) string {
	if bd == nil {
		return ""
	}
	if ab := bd.GetAndroidBuild(); ab != nil {
		var parts []string
		if ab.GetBranch() != "" {
			parts = append(parts, fmt.Sprintf("branch=%s", ab.GetBranch()))
		}
		if ab.GetBuildTarget() != "" {
			parts = append(parts, fmt.Sprintf("build_target=%s", ab.GetBuildTarget()))
		}
		if ab.GetBuildId() != "" {
			parts = append(parts, fmt.Sprintf("build_id=%s", ab.GetBuildId()))
		}
		if ab.GetDataRealm() != "" && ab.GetDataRealm() != "prod" {
			parts = append(parts, fmt.Sprintf("data_realm=%s", ab.GetDataRealm()))
		}
		if len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	}
	return bd.GetUrl()
}

// FormatExtraBuilds formats a slice of extra BuildDescriptors into a semicolon-separated string.
func FormatExtraBuilds(builds []*rdbpb.BuildDescriptor) string {
	if len(builds) == 0 {
		return ""
	}
	var formatted []string
	for _, b := range builds {
		if s := FormatBuildDescriptor(b); s != "" {
			formatted = append(formatted, s)
		}
	}
	return strings.Join(formatted, "; ")
}

// FormatSources formats a ResultDB Sources message (submitted_android_build, gitiles_commit,
// changelists, and is_dirty) into a concise human-readable string.
func FormatSources(src *rdbpb.Sources) string {
	if src == nil {
		return ""
	}
	var parts []string
	if sab := src.GetSubmittedAndroidBuild(); sab != nil {
		var sub []string
		if sab.GetBranch() != "" {
			sub = append(sub, fmt.Sprintf("branch=%s", sab.GetBranch()))
		}
		if sab.GetBuildId() > 0 {
			sub = append(sub, fmt.Sprintf("build_id=%d", sab.GetBuildId()))
		}
		if sab.GetDataRealm() != "" && sab.GetDataRealm() != "prod" {
			sub = append(sub, fmt.Sprintf("data_realm=%s", sab.GetDataRealm()))
		}
		if len(sub) > 0 {
			parts = append(parts, fmt.Sprintf("submitted_android_build(%s)", strings.Join(sub, " ")))
		}
	}
	if gc := src.GetGitilesCommit(); gc != nil {
		var sub []string
		if gc.GetHost() != "" {
			sub = append(sub, fmt.Sprintf("host=%s", gc.GetHost()))
		}
		if gc.GetProject() != "" {
			sub = append(sub, fmt.Sprintf("project=%s", gc.GetProject()))
		}
		if gc.GetRef() != "" {
			sub = append(sub, fmt.Sprintf("ref=%s", gc.GetRef()))
		}
		if gc.GetCommitHash() != "" {
			sub = append(sub, fmt.Sprintf("commit_hash=%s", gc.GetCommitHash()))
		}
		if gc.GetPosition() > 0 {
			sub = append(sub, fmt.Sprintf("position=%d", gc.GetPosition()))
		}
		if len(sub) > 0 {
			parts = append(parts, fmt.Sprintf("gitiles_commit(%s)", strings.Join(sub, " ")))
		}
	}
	for _, cl := range src.GetChangelists() {
		var sub []string
		if cl.GetHost() != "" {
			sub = append(sub, fmt.Sprintf("host=%s", cl.GetHost()))
		}
		if cl.GetProject() != "" {
			sub = append(sub, fmt.Sprintf("project=%s", cl.GetProject()))
		}
		if cl.GetChange() > 0 {
			sub = append(sub, fmt.Sprintf("change=%d", cl.GetChange()))
		}
		if cl.GetPatchset() > 0 {
			sub = append(sub, fmt.Sprintf("patchset=%d", cl.GetPatchset()))
		}
		if len(sub) > 0 {
			parts = append(parts, fmt.Sprintf("changelist(%s)", strings.Join(sub, " ")))
		}
	}
	if src.GetIsDirty() {
		parts = append(parts, "is_dirty=true")
	}
	return strings.Join(parts, "; ")
}

// FormatRootInvocationDefinition formats a RootInvocationDefinition (system, name, and properties).
func FormatRootInvocationDefinition(def *rdbpb.RootInvocationDefinition) string {
	if def == nil {
		return ""
	}
	var parts []string
	if def.GetSystem() != "" {
		parts = append(parts, fmt.Sprintf("system=%s", def.GetSystem()))
	}
	if def.GetName() != "" {
		parts = append(parts, fmt.Sprintf("name=%s", def.GetName()))
	}
	if props := def.GetProperties().GetDef(); len(props) > 0 {
		keys := make([]string, 0, len(props))
		for k := range props {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var propParts []string
		for _, k := range keys {
			propParts = append(propParts, fmt.Sprintf("%s=%s", k, props[k]))
		}
		parts = append(parts, fmt.Sprintf("[%s]", strings.Join(propParts, " ")))
	}
	return strings.Join(parts, " ")
}

// FormatProducerResource formats a ProducerResource into a human-readable string.
func FormatProducerResource(pr *rdbpb.ProducerResource) string {
	if pr == nil {
		return ""
	}
	var parts []string
	if pr.GetSystem() != "" {
		parts = append(parts, fmt.Sprintf("system=%s", pr.GetSystem()))
	}
	if pr.GetName() != "" {
		parts = append(parts, fmt.Sprintf("name=%s", pr.GetName()))
	}
	if pr.GetUrl() != "" {
		parts = append(parts, fmt.Sprintf("(%s)", pr.GetUrl()))
	}
	return strings.Join(parts, " ")
}

// FetchRootInvocationAggregation queries the invocation-level TestAggregation
// for rootInvocations/<invID>, normalizing invID first. Returns nil if client
// is nil, invID is empty, the RPC fails, or no aggregation is returned.
func FetchRootInvocationAggregation(ctx context.Context, client rdbpb.ResultDBClient, invID string) *rdbpb.TestAggregation {
	normInv := base.NormalizeInvocation(invID)
	if client == nil || normInv == "" {
		return nil
	}
	rpcCtx := logging.SetLevel(ctx, logging.Error)
	resp, err := client.QueryTestAggregations(rpcCtx, &rdbpb.QueryTestAggregationsRequest{
		Parent: "rootInvocations/" + normInv,
		Predicate: &rdbpb.TestAggregationPredicate{
			AggregationLevel: rdbpb.AggregationLevel_INVOCATION,
		},
		PageSize: 1,
	})
	if err != nil || resp == nil || len(resp.Aggregations) == 0 {
		return nil
	}
	return resp.Aggregations[0]
}

// FprintRootInvocationAggregationSummary prints the invocation-level Module Statuses
// and Test Verdicts summary lines when agg is non-nil.
func FprintRootInvocationAggregationSummary(out io.Writer, agg *rdbpb.TestAggregation) {
	if out == nil || agg == nil {
		return
	}
	if modSummary := FormatModuleStatusCountsSummary(agg.GetModuleStatusCounts()); modSummary != "" {
		fmt.Fprintf(out, "Module Statuses: %s\n", modSummary)
	}
	if verdictSummary := FormatVerdictCountsSummary(agg.GetTotalVerdictCounts()); verdictSummary != "" {
		fmt.Fprintf(out, "Test Verdicts:   %s\n", verdictSummary)
	}
}

// RootInvocationExternalInfo holds external result/runner links, runner name,
// and failure policy tags extracted from a RootInvocation.
type RootInvocationExternalInfo struct {
	Runner                  string
	ResultLink              string
	SpongeInvocationID      string
	TestURI                 string
	RunnerURL               string
	FailureStatus           string
	PresubmitFailureStatus  string
	PostsubmitFailureStatus string
}

// ExtractRootInvocationExternalInfo extracts external runner links, runner name,
// and failure policy tags from rootInv. For Runner, it checks the "runner" tag
// first and falls back to the "runner" string field in rootInv.Properties.
func ExtractRootInvocationExternalInfo(rootInv *rdbpb.RootInvocation) RootInvocationExternalInfo {
	if rootInv == nil {
		return RootInvocationExternalInfo{}
	}
	tags := make(map[string]string, len(rootInv.GetTags()))
	for _, t := range rootInv.GetTags() {
		k := t.GetKey()
		v := strings.TrimSpace(t.GetValue())
		if k != "" && v != "" && tags[k] == "" {
			tags[k] = v
		}
	}
	runner := tags["runner"]
	if runner == "" {
		if fields := rootInv.GetProperties().GetFields(); fields != nil {
			if val, ok := fields["runner"]; ok {
				runner = strings.TrimSpace(val.GetStringValue())
			}
		}
	}
	return RootInvocationExternalInfo{
		Runner:                  runner,
		ResultLink:              tags["result_link"],
		SpongeInvocationID:      tags["sponge_invocation_id"],
		TestURI:                 tags["test_uri"],
		RunnerURL:               tags["runner_url"],
		FailureStatus:           tags["failure_status"],
		PresubmitFailureStatus:  tags["presubmit_failure_status"],
		PostsubmitFailureStatus: tags["postsubmit_failure_status"],
	}
}

// formatFailurePolicyTags formats ATP's configured TestOptions.FailureStatus
// blocking policy tags ("what to do on test failure", e.g. ERROR vs WARN/INFO).
func formatFailurePolicyTags(info RootInvocationExternalInfo) string {
	var parts []string
	if info.FailureStatus != "" {
		parts = append(parts, fmt.Sprintf("failure_status=%s", info.FailureStatus))
	}
	if info.PresubmitFailureStatus != "" {
		parts = append(parts, fmt.Sprintf("presubmit_failure_status=%s", info.PresubmitFailureStatus))
	}
	if info.PostsubmitFailureStatus != "" {
		parts = append(parts, fmt.Sprintf("postsubmit_failure_status=%s", info.PostsubmitFailureStatus))
	}
	return strings.Join(parts, " ")
}

func padMetadataLabel(label string, labelWidth int) string {
	prefix := label + ": "
	if len(prefix) >= labelWidth {
		return prefix
	}
	return fmt.Sprintf("%-*s", labelWidth, label+":")
}

// FprintRootInvocationExternalMetadata prints populated external links, runner,
// and failure policy tags for rootInv to out, padding short labels to labelWidth.
func FprintRootInvocationExternalMetadata(out io.Writer, rootInv *rdbpb.RootInvocation, labelWidth int) {
	if out == nil || rootInv == nil {
		return
	}
	info := ExtractRootInvocationExternalInfo(rootInv)
	for _, item := range []struct {
		label string
		value string
	}{
		{label: "Runner", value: info.Runner},
		{label: "Result Link", value: info.ResultLink},
		{label: "Sponge Invocation ID", value: info.SpongeInvocationID},
		{label: "Test URI", value: info.TestURI},
		{label: "Runner URL", value: info.RunnerURL},
		{label: "Failure Policy", value: formatFailurePolicyTags(info)},
	} {
		if item.value != "" {
			fmt.Fprintf(out, "%s%s\n", padMetadataLabel(item.label, labelWidth), item.value)
		}
	}
}

// IsRedundantExternalSummary reports whether summary (after trimming whitespace)
// is empty or identical to an external link already surfaced from rootInv.
func IsRedundantExternalSummary(summary string, rootInv *rdbpb.RootInvocation) bool {
	trimmed := strings.TrimSpace(summary)
	if trimmed == "" {
		return true
	}
	extInfo := ExtractRootInvocationExternalInfo(rootInv)
	return trimmed == extInfo.ResultLink || trimmed == extInfo.TestURI || trimmed == extInfo.RunnerURL
}

// FprintRootInvocationSummary prints summary indented by two spaces when
// non-empty and distinct from surfaced external link fields on rootInv.
func FprintRootInvocationSummary(out io.Writer, summary string, rootInv *rdbpb.RootInvocation) {
	if out == nil {
		return
	}
	summary = strings.TrimSpace(strings.ReplaceAll(summary, "\r\n", "\n"))
	if IsRedundantExternalSummary(summary, rootInv) {
		return
	}
	fmt.Fprintln(out, "Summary:")
	for _, line := range strings.Split(summary, "\n") {
		if line == "" {
			fmt.Fprintln(out)
		} else {
			fmt.Fprintf(out, "  %s\n", line)
		}
	}
}

// FprintRootInvocationCoreMetadata prints populated RootInvocation state, build,
// sources, definition, and producer metadata (excluding external runner/link tags).
func FprintRootInvocationCoreMetadata(out io.Writer, rootInv *rdbpb.RootInvocation) {
	if out == nil || rootInv == nil {
		return
	}
	if s := FormatRootInvocationState(rootInv); s != "" {
		fmt.Fprintf(out, "Inv State:     %s\n", s)
	}
	if s := FormatBuildDescriptor(rootInv.GetPrimaryBuild()); s != "" {
		fmt.Fprintf(out, "Primary Build: %s\n", s)
	}
	if s := FormatExtraBuilds(rootInv.GetExtraBuilds()); s != "" {
		fmt.Fprintf(out, "Extra Builds:  %s\n", s)
	}
	if s := FormatSources(rootInv.GetSources()); s != "" {
		fmt.Fprintf(out, "Sources:       %s\n", s)
	}
	if s := FormatRootInvocationDefinition(rootInv.GetDefinition()); s != "" {
		fmt.Fprintf(out, "Definition:    %s\n", s)
	}
	if s := FormatProducerResource(rootInv.GetProducerResource()); s != "" {
		fmt.Fprintf(out, "Producer:      %s\n", s)
	}
}

// extractSpongeInvocationUUID extracts the invocation UUID from a bare UUID or a
// sponge2/fusion2 URL, returning "" if raw is empty or another URL host.
func extractSpongeInvocationUUID(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if !strings.Contains(trimmed, "://") {
		if strings.ContainsAny(trimmed, "/ \t\n") {
			return ""
		}
		return trimmed
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host != "sponge2" && host != "fusion2" && !strings.HasPrefix(host, "sponge2.") && !strings.HasPrefix(host, "fusion2.") {
		return ""
	}
	p := strings.Trim(u.Path, "/")
	p = strings.TrimPrefix(p, "invocations/")
	if p != "" && p != "invocations" && !strings.Contains(p, "/") {
		return p
	}
	if id := strings.TrimSpace(u.Query().Get("id")); id != "" && !strings.Contains(id, "/") {
		return id
	}
	return ""
}

// FormatExternalResultHints returns ordered, actionable Next-steps bullets for
// external Sponge2, Fusion2, or runner session links extracted from a RootInvocation.
// When inner (SpongeInvocationID / TestURI) and outer (ResultLink) Sponge2 UUIDs
// differ, it labels both and instructs callers to pass the bare UUID first.
func FormatExternalResultHints(extInfo RootInvocationExternalInfo) []string {
	testURIUUID := extractSpongeInvocationUUID(extInfo.TestURI)
	innerUUID := extractSpongeInvocationUUID(extInfo.SpongeInvocationID)
	if innerUUID == "" {
		innerUUID = testURIUUID
	}
	resultUUID := extractSpongeInvocationUUID(extInfo.ResultLink)

	if innerUUID != "" && resultUUID != "" && innerUUID != resultUUID {
		innerLink := "http://sponge2/" + innerUUID
		if testURIUUID == innerUUID && extInfo.TestURI != "" {
			innerLink = extInfo.TestURI
		}
		hints := []string{
			fmt.Sprintf("Inspect inner Sponge2 test targets/logs first (pass bare UUID --invocation_id=%s via sponge skill; %s)", innerUUID, innerLink),
			fmt.Sprintf("Inspect outer session in Sponge2 if inner run is absent (pass bare UUID --invocation_id=%s; %s)", resultUUID, extInfo.ResultLink),
		}
		if extInfo.TestURI != "" && testURIUUID == "" && extInfo.TestURI != extInfo.ResultLink {
			hints = append(hints, fmt.Sprintf("Inspect external test results at Test URI (%s)", extInfo.TestURI))
		}
		return hints
	}

	if innerUUID != "" {
		link := "http://sponge2/" + innerUUID
		if resultUUID == innerUUID && extInfo.ResultLink != "" {
			link = extInfo.ResultLink
		} else if testURIUUID == innerUUID && extInfo.TestURI != "" {
			link = extInfo.TestURI
		}
		hints := []string{
			fmt.Sprintf("Inspect external test results in Sponge2 (pass bare UUID --invocation_id=%s via sponge skill; %s)", innerUUID, link),
		}
		if extInfo.ResultLink != "" && resultUUID == "" {
			hints = append(hints, fmt.Sprintf("Inspect external test results at Result Link (%s)", extInfo.ResultLink))
		}
		if extInfo.TestURI != "" && testURIUUID == "" && extInfo.TestURI != extInfo.ResultLink {
			hints = append(hints, fmt.Sprintf("Inspect external test results at Test URI (%s)", extInfo.TestURI))
		}
		return hints
	}

	if resultUUID != "" {
		link := extInfo.ResultLink
		if link == "" {
			link = "http://sponge2/" + resultUUID
		}
		hints := []string{
			fmt.Sprintf("Inspect external test results in Sponge2 (pass bare UUID --invocation_id=%s via sponge skill; %s)", resultUUID, link),
		}
		if extInfo.TestURI != "" && testURIUUID == "" && extInfo.TestURI != extInfo.ResultLink {
			hints = append(hints, fmt.Sprintf("Inspect external test results at Test URI (%s)", extInfo.TestURI))
		}
		return hints
	}

	switch {
	case extInfo.ResultLink != "" && extInfo.TestURI != "" && extInfo.ResultLink != extInfo.TestURI:
		return []string{fmt.Sprintf("Inspect external test results at Result Link (%s) or Test URI (%s)", extInfo.ResultLink, extInfo.TestURI)}
	case extInfo.ResultLink != "":
		return []string{fmt.Sprintf("Inspect external test results at Result Link (%s)", extInfo.ResultLink)}
	case extInfo.TestURI != "":
		return []string{fmt.Sprintf("Inspect external test results at Test URI (%s)", extInfo.TestURI)}
	case extInfo.RunnerURL != "":
		return []string{fmt.Sprintf("Inspect external test runner session at Runner URL (%s)", extInfo.RunnerURL)}
	default:
		return nil
	}
}

// ZeroVerdictDiagnosticOptions configures contextual diagnostics printed when a
// root invocation reports 0 ResultDB test verdicts ("0 tests ran").
type ZeroVerdictDiagnosticOptions struct {
	ModuleName         string
	IncludeEmptyBanner bool
	IncludeWorkUnitGet bool
}

// FprintZeroVerdictDiagnostics prints contextual 0-verdict notes (clarifying
// Inv State: SUCCEEDED, static Failure Policy tags, and ants_cli boundaries)
// and actionable Next steps (including outer vs. inner Sponge2 UUID hints) when
// rootAgg reports 0 test verdicts. It is a no-op when rootAgg is nil or >0
// verdicts exist.
func FprintZeroVerdictDiagnostics(out io.Writer, invID string, rootInv *rdbpb.RootInvocation, rootAgg *rdbpb.TestAggregation, opts ZeroVerdictDiagnosticOptions) {
	if out == nil || rootAgg == nil {
		return
	}
	vc := rootAgg.GetTotalVerdictCounts()
	if vc == nil || VerdictCountsTotal(vc) != 0 {
		return
	}

	if opts.IncludeEmptyBanner {
		fmt.Fprintf(out, "No test verdicts were uploaded to ResultDB for invocation %q (0 tests ran).\n", invID)
	}

	extInfo := ExtractRootInvocationExternalInfo(rootInv)
	var notes []string
	if rootInv != nil && rootInv.GetState() == rdbpb.RootInvocation_SUCCEEDED {
		notes = append(notes, "Inv State: SUCCEEDED with 0 ResultDB verdicts only means the runner exited without a harness crash (it does not mean tests passed).")
	}
	if formatFailurePolicyTags(extInfo) != "" {
		notes = append(notes, "Failure Policy reflects static test config, not a pass or failure verdict.")
	}
	if base.IsAntsInvocationID(invID) {
		notes = append(notes, "Do not fall back to ants_cli when luci succeeds with 0 tests ran (ants_cli also reports 0 test results).")
	}
	if len(notes) > 0 {
		fmt.Fprintf(out, "Note: %s\n", strings.Join(notes, " "))
	}

	quotedInv := base.ShellQuoteIfNeeded(invID)
	fmt.Fprintln(out, "Next steps:")
	if opts.ModuleName != "" {
		fmt.Fprintf(out, "  - Inspect module state and setup errors: luci module get -invocationid=%s -modulename=%s\n",
			quotedInv, base.ShellQuoteIfNeeded(opts.ModuleName))
	}
	if opts.IncludeWorkUnitGet {
		fmt.Fprintf(out, "  - Inspect root work unit, child work units, and module states: luci work-unit get -invocationid=%s -workunitid=root\n", quotedInv)
	}
	fmt.Fprintf(out, "  - List invocation-level logs and artifacts: luci artifact list -invocationid=%s\n", quotedInv)
	for _, hint := range FormatExternalResultHints(extInfo) {
		fmt.Fprintf(out, "  - %s\n", hint)
	}
}

// FprintRootInvocationMetadata prints populated RootInvocation build, branch, target,
// sources, definition, external links, runner/failure policy tags, and state metadata to out.
func FprintRootInvocationMetadata(out io.Writer, rootInv *rdbpb.RootInvocation) {
	if out == nil || rootInv == nil {
		return
	}
	FprintRootInvocationCoreMetadata(out, rootInv)
	FprintRootInvocationExternalMetadata(out, rootInv, 15)
}

// FprintRootInvocationAdditionalMetadata prints extended RootInvocation metadata
// (realm, baseline ID, tags, and properties) to out.
func FprintRootInvocationAdditionalMetadata(out io.Writer, rootInv *rdbpb.RootInvocation) {
	if rootInv == nil {
		return
	}
	fprintInvocationAdditionalFields(out, rootInv.GetRealm(), rootInv.GetBaselineId(), rootInv.GetTags(), rootInv.GetProperties())
}

// FprintLegacyInvocationAdditionalMetadata prints extended legacy Invocation
// metadata (realm, baseline ID, tags, and properties) to out.
func FprintLegacyInvocationAdditionalMetadata(out io.Writer, inv *rdbpb.Invocation) {
	if inv == nil {
		return
	}
	fprintInvocationAdditionalFields(out, inv.GetRealm(), inv.GetBaselineId(), inv.GetTags(), inv.GetProperties())
}

func fprintInvocationAdditionalFields(out io.Writer, realm, baselineID string, tags []*rdbpb.StringPair, props *structpb.Struct) {
	if out == nil {
		return
	}
	if realm != "" {
		fmt.Fprintf(out, "Realm:        %s\n", realm)
	}
	if baselineID != "" {
		fmt.Fprintf(out, "Baseline ID:  %s\n", baselineID)
	}
	if len(tags) > 0 {
		fmt.Fprintln(out, "Invocation Tags:")
		for _, tag := range tags {
			fmt.Fprintf(out, "  %s: %s\n", tag.GetKey(), tag.GetValue())
		}
	}
	if props != nil {
		b, err := protojson.MarshalOptions{Multiline: true, Indent: "  "}.Marshal(props)
		if err == nil {
			fmt.Fprintf(out, "Invocation Properties:\n%s\n", string(b))
		}
	}
}

// FprintWorkUnitMetadata prints work unit metadata (full name, optional parent
// breadcrumb, module scheme, variant/hash, tags, and JSON properties) to out
// with the given line prefix indent.
func FprintWorkUnitMetadata(out io.Writer, wu *rdbpb.WorkUnit, indent string, includeParent bool) {
	if wu == nil {
		return
	}
	if wu.GetName() != "" {
		fmt.Fprintf(out, "%sFull Name:    %s\n", indent, wu.GetName())
	}
	if includeParent && wu.GetParent() != "" {
		fmt.Fprintf(out, "%sParent:       %s\n", indent, FormatWorkUnitBreadcrumb(wu.GetParent()))
	}
	if modID := wu.GetModuleId(); modID != nil {
		if modID.GetModuleScheme() != "" {
			fmt.Fprintf(out, "%sScheme:       %s\n", indent, modID.GetModuleScheme())
		}
		if varStr := FormatVariant(modID.GetModuleVariant()); varStr != "" {
			if modID.GetModuleVariantHash() != "" {
				fmt.Fprintf(out, "%sVariant:      %s (hash: %s)\n", indent, varStr, modID.GetModuleVariantHash())
			} else {
				fmt.Fprintf(out, "%sVariant:      %s\n", indent, varStr)
			}
		} else if modID.GetModuleVariantHash() != "" {
			fmt.Fprintf(out, "%sVariant Hash: %s\n", indent, modID.GetModuleVariantHash())
		}
	}
	if len(wu.GetTags()) > 0 {
		fmt.Fprintf(out, "%sTags:\n", indent)
		for _, tag := range wu.GetTags() {
			fmt.Fprintf(out, "%s  %s: %s\n", indent, tag.GetKey(), tag.GetValue())
		}
	}
	if wu.GetProperties() != nil {
		b, err := (protojson.MarshalOptions{Multiline: true, Indent: "  "}).Marshal(wu.GetProperties())
		if err == nil {
			propIndent := indent
			if indent != "" {
				propIndent = indent + "  "
			}
			s := string(b)
			if propIndent != "" {
				s = propIndent + strings.ReplaceAll(s, "\n", "\n"+propIndent)
			}
			fmt.Fprintf(out, "%sProperties:\n%s\n", indent, s)
		}
	}
}

// FormatTimeDuration formats a time.Duration into a compact human-readable
// string (e.g. "9h 42m 00s", "12m 05s", "8s", or "250ms").
func FormatTimeDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Second {
		return d.Round(time.Millisecond).String()
	}
	d = d.Round(time.Second)
	h := d / time.Hour
	d -= h * time.Hour
	m := d / time.Minute
	d -= m * time.Minute
	s := d / time.Second

	if h > 0 {
		return fmt.Sprintf("%dh %02dm %02ds", h, m, s)
	}
	if m > 0 {
		return fmt.Sprintf("%dm %02ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

func isWorkUnitTerminal(wu *rdbpb.WorkUnit) bool {
	if wu == nil {
		return false
	}
	if (wu.GetState() & rdbpb.WorkUnit_FINAL_STATE_MASK) != 0 {
		return true
	}
	fs := wu.GetFinalizationState()
	return fs == rdbpb.WorkUnit_FINALIZING || fs == rdbpb.WorkUnit_FINALIZED
}

// WorkUnitDuration computes the elapsed duration of wu relative to now.
// When FinalizeStartTime (or FinalizeTime as fallback) is set, it returns the
// elapsed duration until finalization started and running=false. Terminal work
// units missing finalize timestamps return ok=false. When still active and
// CreateTime is set, it returns now.Sub(CreateTime) and running=true. Returns
// (0, false, false) if CreateTime is missing.
func WorkUnitDuration(wu *rdbpb.WorkUnit, now time.Time) (dur time.Duration, running bool, ok bool) {
	if wu == nil || wu.GetCreateTime() == nil {
		return 0, false, false
	}
	created := wu.GetCreateTime().AsTime()
	switch {
	case wu.GetFinalizeStartTime() != nil:
		dur = wu.GetFinalizeStartTime().AsTime().Sub(created)
	case wu.GetFinalizeTime() != nil:
		dur = wu.GetFinalizeTime().AsTime().Sub(created)
	case isWorkUnitTerminal(wu):
		return 0, false, false
	default:
		dur = now.Sub(created)
		running = true
	}
	if dur < 0 {
		dur = 0
	}
	return dur, running, true
}

// FprintWorkUnitTiming prints creation, finalization, deadline (when active),
// and computed duration for wu to out with the given line prefix indent.
func FprintWorkUnitTiming(out io.Writer, wu *rdbpb.WorkUnit, indent string) {
	FprintWorkUnitTimingWithNow(out, wu, indent, time.Now())
}

// FprintWorkUnitTimingWithNow is like FprintWorkUnitTiming but uses the
// supplied current time for active work units (for deterministic testing).
func FprintWorkUnitTimingWithNow(out io.Writer, wu *rdbpb.WorkUnit, indent string, now time.Time) {
	if out == nil || wu == nil {
		return
	}
	if wu.GetCreateTime() != nil {
		fmt.Fprintf(out, "%sCreated:      %s\n", indent, wu.GetCreateTime().AsTime().UTC().Format(time.RFC3339))
	}
	var finStr string
	if wu.GetFinalizeTime() != nil {
		finStr = wu.GetFinalizeTime().AsTime().UTC().Format(time.RFC3339)
	}
	if wu.GetFinalizeStartTime() != nil {
		startStr := wu.GetFinalizeStartTime().AsTime().UTC().Format(time.RFC3339)
		if startStr != finStr {
			fmt.Fprintf(out, "%sFinalize Start: %s\n", indent, startStr)
		}
	}
	if finStr != "" {
		fmt.Fprintf(out, "%sFinalized:    %s\n", indent, finStr)
	} else if wu.GetFinalizeStartTime() == nil && !isWorkUnitTerminal(wu) && wu.GetDeadline() != nil {
		fmt.Fprintf(out, "%sDeadline:     %s\n", indent, wu.GetDeadline().AsTime().UTC().Format(time.RFC3339))
	}
	if dur, running, ok := WorkUnitDuration(wu, now); ok {
		if running {
			var suffix string
			switch wu.GetState() {
			case rdbpb.WorkUnit_PENDING:
				suffix = "pending"
			case rdbpb.WorkUnit_RUNNING, rdbpb.WorkUnit_STATE_UNSPECIFIED:
				suffix = "running"
			default:
				suffix = "elapsed"
			}
			fmt.Fprintf(out, "%sDuration:     %s (%s)\n", indent, FormatTimeDuration(dur), suffix)
		} else {
			fmt.Fprintf(out, "%sDuration:     %s\n", indent, FormatTimeDuration(dur))
		}
	}
}
