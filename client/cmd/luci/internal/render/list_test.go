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

func TestListSectionPrefixSumAndLineCaps(t *testing.T) {
	t.Parallel()

	items := []string{
		"1. test.Alpha",
		"2. test.Beta",
		"3. test.Gamma",
		"4. test.Delta",
		"5. test.Epsilon",
	}
	sec := &ListSection{
		SectionID:    "verdicts",
		Title:        "Verdicts:",
		Items:        items,
		OmissionHint: "pass -limit=0",
	}

	// Unlimited renders all 5 items without footer.
	full := sec.Render(&Context{Unlimited: true}, 0, 0)
	if !strings.Contains(full, "5. test.Epsilon") || strings.Contains(full, "omitted") {
		t.Errorf("ListSection.Render(unlimited) =\n%s\nwant all 5 items without footer", full)
	}

	// Cap at 4 lines: Title (1) + 2 items (2) + footer (1) = 4 lines.
	cappedLines := sec.Render(&Context{}, 1000, 4)
	wantLines := "Verdicts:\n1. test.Alpha\n2. test.Beta\n... (3 more omitted; pass -limit=0)"
	if diff := cmp.Diff(wantLines, cappedLines); diff != "" {
		t.Errorf("ListSection.Render(maxLines=4) diff (-want +got):\n%s", diff)
	}

	// Cap by bytes to fit 1 item + footer.
	cappedBytes := sec.Render(&Context{}, 65, 100)
	if len(cappedBytes) > 65 {
		t.Errorf("ListSection.Render(maxBytes=65) len = %d, exceeds 65:\n%s", len(cappedBytes), cappedBytes)
	}
	if !strings.Contains(cappedBytes, "... (4 more omitted; pass -limit=0)") {
		t.Errorf("ListSection.Render(maxBytes=65) missing omission footer:\n%s", cappedBytes)
	}
}

func TestListSectionInlineSeparatorLineCounting(t *testing.T) {
	t.Parallel()

	sec := &ListSection{
		SectionID:     "tags",
		Title:         "Tags:",
		Items:         []string{"a=1", "b=2", "c=3", "d=4"},
		ItemSeparator: ", ",
	}
	// Title (1 line) + "a=1, b=2, c=3, d=4" (1 line) = 2 lines total.
	got := sec.Render(&Context{}, 500, 2)
	want := "Tags:\na=1, b=2, c=3, d=4"
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("ListSection.Render(inline sep, maxLines=2) diff (-want +got):\n%s", diff)
	}
}

func TestListSectionStarvedReturnsEmptyAndCollapsesToHint(t *testing.T) {
	t.Parallel()

	sec := &ListSection{
		SectionID:    "verdicts",
		Title:        "Failing Verdicts:",
		Items:        []string{"test.Alpha", "test.Beta"},
		OmissionHint: "pass -limit=0",
		Hint:         "luci verdict list inv-1",
	}

	// Direct Render when even Title + footer (2 lines) exceeds maxLines=1.
	if got := sec.Render(&Context{}, 500, 1); got != "" {
		t.Errorf("ListSection.Render(maxLines=1) = %q, want empty string", got)
	}

	// Inside Document, budget-starved ListSection collapses cleanly to FallbackHint
	// and records its ID in Stats.OmittedIDs.
	doc := NewDocument()
	doc.Add(&FixedSection{
		SectionID:   "header",
		SectionSlot: SlotHeader,
		Lines:       []string{"Header line"},
	})
	doc.Add(sec)

	got, st := doc.RenderWithStats(Budget{MaxBytes: 200, MaxLines: 4})
	if !strings.Contains(got, "Failing Verdicts: (3 lines omitted by budget; run: luci verdict list inv-1)") {
		t.Errorf("Document.RenderWithStats() starved list output =\n%s\nwant fallback hint", got)
	}
	if !st.Truncated {
		t.Errorf("Document.RenderWithStats() starved list Truncated = false, want true")
	}
	if diff := cmp.Diff([]string{"verdicts"}, st.OmittedIDs); diff != "" {
		t.Errorf("Document.RenderWithStats() OmittedIDs diff (-want +got):\n%s", diff)
	}
}
