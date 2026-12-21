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

package render

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestAtomicOptionalSectionFitsOrCollapsesToFallbackHint(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		maxBytes    int
		maxLines    int
		wantContain string
		wantOmitted []string
		wantTrunc   bool
	}{
		{
			name:        "fits_completely",
			maxBytes:    500,
			maxLines:    50,
			wantContain: "com.example.AlphaTest#testOne - java.lang.AssertionError: expected 1",
			wantTrunc:   false,
		},
		{
			name:        "exceeds_bytes_collapses_to_hint",
			maxBytes:    140,
			maxLines:    50,
			wantContain: "Sibling Failures: (4 lines omitted by budget; run: luci verdict list inv-1)",
			wantOmitted: []string{"siblings"},
			wantTrunc:   true,
		},
		{
			name:        "exceeds_lines_collapses_to_hint",
			maxBytes:    1000,
			maxLines:    5,
			wantContain: "Sibling Failures: (4 lines omitted by budget; run: luci verdict list inv-1)",
			wantOmitted: []string{"siblings"},
			wantTrunc:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			doc := NewDocument()
			doc.Add(&FixedSection{
				SectionID:   "header",
				SectionSlot: SlotHeader,
				Lines:       []string{"Test: Foo#bar"},
			})
			doc.Add(&OptionalSection{
				SectionID:       "siblings",
				SectionSlot:     SlotErrors,
				SectionPriority: PrioritySecondary,
				Label:           "Sibling Failures",
				Title:           "Sibling Failures:",
				IsAtomic:        true,
				Hint:            "luci verdict list inv-1",
				Lines: []string{
					"com.example.AlphaTest#testOne - java.lang.AssertionError: expected 1",
					"com.example.AlphaTest#testTwo - java.lang.AssertionError: expected 2",
					"com.example.AlphaTest#testThree - java.lang.AssertionError: expected 3",
				},
			})

			got, st := doc.RenderWithStats(Budget{MaxBytes: tc.maxBytes, MaxLines: tc.maxLines})
			if !strings.Contains(got, tc.wantContain) {
				t.Errorf("RenderWithStats(%dB, %dL) output =\n%s\nwant substring %q", tc.maxBytes, tc.maxLines, got, tc.wantContain)
			}
			if st.Truncated != tc.wantTrunc {
				t.Errorf("RenderWithStats(%dB, %dL) Truncated = %v, want %v", tc.maxBytes, tc.maxLines, st.Truncated, tc.wantTrunc)
			}
			if diff := cmp.Diff(tc.wantOmitted, st.OmittedIDs); diff != "" {
				t.Errorf("RenderWithStats(%dB, %dL) OmittedIDs diff (-want +got):\n%s", tc.maxBytes, tc.maxLines, diff)
			}
			if len(got) > tc.maxBytes {
				t.Errorf("RenderWithStats(%dB, %dL) len(got) = %d, exceeds MaxBytes %d", tc.maxBytes, tc.maxLines, len(got), tc.maxBytes)
			}
			if gotLines := countLines(got); gotLines > tc.maxLines {
				t.Errorf("RenderWithStats(%dB, %dL) lines = %d, exceeds MaxLines %d", tc.maxBytes, tc.maxLines, gotLines, tc.maxLines)
			}
		})
	}
}

func TestDocumentPriorityPromotion(t *testing.T) {
	t.Parallel()

	doc := NewDocument()
	doc.Add(&OptionalSection{
		SectionID:       "artifacts",
		SectionSlot:     SlotArtifacts,
		SectionPriority: PrioritySecondary,
		Label:           "Artifacts",
		IsAtomic:        true,
		Hint:            "luci artifact list inv-1",
		Lines: []string{
			"device_logcat_test_0001.txt (142 KB)",
			"subprocess-host_log_0002.txt (88 KB)",
			"tombstones_archive_0003.zip (512 KB)",
		},
	})
	doc.Add(&OptionalSection{
		SectionID:       "env",
		SectionSlot:     SlotMetadata,
		SectionPriority: PriorityOptional,
		Label:           "Environment",
		IsAtomic:        true,
		Hint:            "luci verdict get -all",
		Lines:           []string{"sdk=35", "abi=arm64", "device=pixel"},
	})
	// Boost env above artifacts; env must survive while staying in SlotMetadata.
	doc.SetPriority("env", PriorityPrimary)

	got, st := doc.RenderWithStats(Budget{MaxBytes: 120, MaxLines: 20})
	if !strings.Contains(got, "sdk=35") {
		t.Errorf("promoted env section missing from output:\n%s", got)
	}
	if strings.Contains(got, "device_logcat_test_0001.txt") {
		t.Errorf("lower-priority artifacts section should have collapsed to hint:\n%s", got)
	}
	if !strings.Contains(got, "Artifacts: (3 lines omitted by budget; run: luci artifact list inv-1)") {
		t.Errorf("expected fallback hint for artifacts in output:\n%s", got)
	}
	if diff := cmp.Diff([]string{"artifacts"}, st.OmittedIDs); diff != "" {
		t.Errorf("OmittedIDs diff (-want +got):\n%s", diff)
	}
}

func TestElasticPrimaryPreservesLowerPriorityFallbackHint(t *testing.T) {
	t.Parallel()

	var items []string
	for range 30 {
		items = append(items, "com.android.cts.LongTestClassName#testCaseThatConsumesBudget")
	}

	doc := NewDocument()
	doc.Add(&ListSection{
		SectionID:       "verdicts",
		SectionSlot:     SlotPrimary,
		SectionPriority: PriorityPrimary,
		Title:           "Verdicts:",
		Items:           items,
		OmissionHint:    "pass -limit=0",
	})
	doc.Add(&OptionalSection{
		SectionID:       "artifacts",
		SectionSlot:     SlotArtifacts,
		SectionPriority: PriorityOptional,
		Label:           "Artifacts",
		IsAtomic:        true,
		Hint:            "luci artifact list inv-1",
		Lines: []string{
			"device_logcat_test_0001.txt (142 KB)",
			"subprocess-host_log_0002.txt (88 KB)",
			"tombstones_archive_0003.zip (512 KB)",
			"bugreport_device_0004.zip (2.4 MB)",
			"perfetto_trace_0005.pb (1.1 MB)",
		},
	})

	got, st := doc.RenderWithStats(Budget{MaxBytes: 400, MaxLines: 20})
	if len(got) > 400 {
		t.Errorf("RenderWithStats(400B, 20L) len = %d, exceeds 400", len(got))
	}
	if !strings.Contains(got, "Artifacts:") || !strings.Contains(got, "luci artifact list inv-1") {
		t.Errorf("primary elastic list crowded out pre-reserved fallback hint:\n%s", got)
	}
	if !st.Truncated {
		t.Errorf("RenderWithStats(400B, 20L) Truncated = false, want true")
	}
}

func TestElasticOptionalSectionMinAndPreferredBytes(t *testing.T) {
	t.Parallel()

	doc := NewDocument()
	doc.Add(&OptionalSection{
		SectionID:       "inline_art",
		SectionSlot:     SlotArtifacts,
		SectionPriority: PriorityOptional,
		Label:           "Inline Artifacts",
		Min:             200,
		Preferred:       300,
		Hint:            "luci artifact get a1",
		RenderFunc: func(_ *Context, maxBytes, _ int) string {
			return TruncateMiddleBytes(strings.Repeat("x", 500), maxBytes, "use -all")
		},
	})

	// Below MinBytes (200): drops to fallback hint with omitted line count.
	gotSmall, stSmall := doc.RenderWithStats(Budget{MaxBytes: 150, MaxLines: 50})
	if !strings.Contains(gotSmall, "Inline Artifacts: (1 lines omitted by budget; run: luci artifact get a1)") {
		t.Errorf("below MinBytes output =\n%s\nwant fallback hint with line count", gotSmall)
	}
	if !stSmall.Truncated {
		t.Errorf("below MinBytes Truncated = false, want true")
	}

	// Plenty of total budget: capped at PreferredBytes (300).
	gotLarge, _ := doc.RenderWithStats(Budget{MaxBytes: 5000, MaxLines: 50})
	if len(gotLarge) > 305 {
		t.Errorf("PreferredBytes cap ignored: len(gotLarge) = %d, want <= 305", len(gotLarge))
	}
}

func TestFallbackReservationOrdersByPriorityAfterFixedSections(t *testing.T) {
	t.Parallel()

	doc := NewDocument()
	doc.Add(&FixedSection{
		SectionID:   "header",
		SectionSlot: SlotHeader,
		Lines:       []string{"Header: fixed line"},
	})
	// Lower-priority section in an earlier slot (SlotErrors).
	doc.Add(&OptionalSection{
		SectionID:       "low_early",
		SectionSlot:     SlotErrors,
		SectionPriority: PriorityDeep,
		Label:           "Low Early",
		IsAtomic:        true,
		Hint:            "luci low-cmd",
		Lines:           []string{"low 1", "low 2", "low 3", "low 4"},
	})
	// Higher-priority section in a later slot (SlotMetadata).
	doc.Add(&OptionalSection{
		SectionID:       "high_late",
		SectionSlot:     SlotMetadata,
		SectionPriority: PrioritySecondary,
		Label:           "High Late",
		IsAtomic:        true,
		Hint:            "luci high-cmd",
		Lines:           []string{"high 1", "high 2", "high 3", "high 4"},
	})

	// Budget fits FixedSection (20B, 2L) + 1 fallback hint (~60B, 2L) = ~80B, 4L,
	// not both hints. High-priority hint must win over earlier low-priority hint.
	got, _ := doc.RenderWithStats(Budget{MaxBytes: 95, MaxLines: 4})
	if !strings.Contains(got, "luci high-cmd") {
		t.Errorf("higher-priority fallback hint missing under tight budget:\n%s", got)
	}
	if strings.Contains(got, "luci low-cmd") {
		t.Errorf("lower-priority fallback hint should not fit under tight budget:\n%s", got)
	}
	if len(got) > 95 || countLines(got) > 4 {
		t.Errorf("output exceeded budget (len=%d/95, lines=%d/4):\n%s", len(got), countLines(got), got)
	}
}

func TestBudgetStarvedElasticSectionCollapsesToFallbackHint(t *testing.T) {
	t.Parallel()

	doc := NewDocument()
	doc.Add(&FixedSection{
		SectionID:   "header",
		SectionSlot: SlotHeader,
		Lines:       []string{strings.Repeat("H", 20)},
	})
	// Min == 0 elastic section whose title consumes the entire remaining line
	// allowance (MaxLines=4 -> FixedSection takes 2 lines, leaving 2 lines so
	// renderLines=1, leaving 0 body lines and causing TextSection.Render to
	// return ""). It must collapse to FallbackHint with omitted line count.
	doc.Add(&TextSection{
		SectionID:       "starved_text",
		SectionSlot:     SlotPrimary,
		SectionPriority: PriorityPrimary,
		Title:           "Trace:",
		Body:            "NullPointerException at Foo.java:42",
		Hint:            "luci test-result get -all",
	})

	got, st := doc.RenderWithStats(Budget{MaxBytes: 200, MaxLines: 4})
	if !strings.Contains(got, "Trace: (2 lines omitted by budget; run: luci test-result get -all)") {
		t.Errorf("budget-starved elastic section output =\n%s\nwant fallback hint with 2 omitted lines", got)
	}
	if !st.Truncated {
		t.Errorf("budget-starved elastic section Truncated = false, want true")
	}
	if diff := cmp.Diff([]string{"starved_text"}, st.OmittedIDs); diff != "" {
		t.Errorf("budget-starved OmittedIDs diff (-want +got):\n%s", diff)
	}
}
