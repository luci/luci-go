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
)

func TestOptionalSectionMultiLineTitleOverhead(t *testing.T) {
	t.Parallel()

	sec := &OptionalSection{
		SectionID: "multi_title_opt",
		Title:     "Artifacts\n(filtered):",
		Lines:     []string{"line 1", "line 2", "line 3", "line 4"},
	}

	// Title occupies 2 lines; with maxLines=4, body receives 2 lines so total <= 4.
	got := sec.Render(&Context{}, 500, 4)
	if gotLines := countLines(got); gotLines > 4 {
		t.Errorf("OptionalSection.Render(multi-line title, maxLines=4) lines = %d, want <= 4:\n%s", gotLines, got)
	}
	// With maxLines=2, Title alone consumes all 2 lines -> returns "".
	if got := sec.Render(&Context{}, 500, 2); got != "" {
		t.Errorf("OptionalSection.Render(multi-line title, maxLines=2) = %q, want empty", got)
	}
}

func TestSplitSectionRedistributesSurplus(t *testing.T) {
	t.Parallel()

	split := &SplitSection{
		SectionID: "compare",
		First: &TextSection{
			SectionID: "left",
			Title:     "Baseline:",
			Body:      "short baseline",
		},
		Second: &TextSection{
			SectionID:    "right",
			Title:        "Failure:",
			Body:         strings.Repeat("failure line\n", 30),
			TruncateHint: "use -all",
		},
	}

	// Total 260 bytes; left uses ~24 bytes, so right should receive ~230 bytes instead of only 130.
	got := split.Render(&Context{}, 260, 14)
	if !strings.Contains(got, "short baseline") {
		t.Errorf("SplitSection dropped short child:\n%s", got)
	}
	if len(got) > 260 {
		t.Errorf("SplitSection len = %d, exceeds 260", len(got))
	}
	if len(got) < 160 {
		t.Errorf("SplitSection did not redistribute unused budget to second child: len = %d\n%s", len(got), got)
	}
}

func TestSplitSectionTightBoundsNeverPassUnlimited(t *testing.T) {
	t.Parallel()

	makeSplit := func() *SplitSection {
		return &SplitSection{
			SectionID: "compare",
			First: &TextSection{
				SectionID: "left",
				Body:      strings.Repeat("left line\n", 10),
			},
			Second: &TextSection{
				SectionID: "right",
				Body:      strings.Repeat("right line\n", 10),
			},
		}
	}

	tests := []struct {
		name     string
		maxBytes int
		maxLines int
	}{
		{name: "max_lines_1", maxBytes: 500, maxLines: 1},
		{name: "max_lines_2", maxBytes: 500, maxLines: 2},
		{name: "max_lines_3", maxBytes: 500, maxLines: 3},
		{name: "max_bytes_3", maxBytes: 3, maxLines: 10},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rctx := &Context{}
			got := makeSplit().Render(rctx, tc.maxBytes, tc.maxLines)
			if len(got) > tc.maxBytes {
				t.Errorf("SplitSection.Render(%dB, %dL) len = %d, exceeds %d:\n%s", tc.maxBytes, tc.maxLines, len(got), tc.maxBytes, got)
			}
			if gotLines := countLines(got); gotLines > tc.maxLines {
				t.Errorf("SplitSection.Render(%dB, %dL) lines = %d, exceeds %d:\n%s", tc.maxBytes, tc.maxLines, gotLines, tc.maxLines, got)
			}
		})
	}
}

func TestSplitSectionMarksTruncatedWhenChildStarved(t *testing.T) {
	t.Parallel()

	split := &SplitSection{
		SectionID: "compare",
		First: &TextSection{
			SectionID: "left",
			Body:      "short left",
		},
		Second: &TextSection{
			SectionID: "right",
			Title:     "Very Long Diagnostic Title That Exceeds Remaining Bytes:",
			Body:      "important failure body",
		},
	}

	rctx := &Context{}
	// Total 40 bytes: First fits (10B), leaving ~28B for Second, which is smaller
	// than Second's Title so Second returns "". rctx must record truncation.
	got := split.Render(rctx, 40, 10)
	if got != "short left" {
		t.Errorf("SplitSection.Render(40B, 10L) = %q, want %q", got, "short left")
	}
	if !rctx.Truncated() {
		t.Errorf("SplitSection.Render() with starved child set rctx.Truncated() = false, want true")
	}
}
