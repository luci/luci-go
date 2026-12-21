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

func TestTruncateUTF8Prefix(t *testing.T) {
	t.Parallel()

	in := "ab日本語cd"
	// "ab" is 2 bytes, "日" is 3 bytes (indices 2..5). Cutting at 4 must stop at 2.
	if got := TruncateUTF8Prefix(in, 4); got != "ab" {
		t.Errorf("TruncateUTF8Prefix(%q, 4) = %q, want %q", in, got, "ab")
	}
}

func TestTextSectionMiddleTruncation(t *testing.T) {
	t.Parallel()

	var lines []string
	lines = append(lines, "HEAD_MARKER: NullPointerException")
	for range 40 {
		lines = append(lines, "  at com.example.MiddleFrame.run(MiddleFrame.java:42)")
	}
	lines = append(lines, "TAIL_MARKER: Caused by RootCauseException")

	sec := &TextSection{
		SectionID:    "trace",
		Title:        "Stack Trace:",
		Body:         strings.Join(lines, "\n"),
		TruncateHint: "run with -all",
	}
	got := sec.Render(&Context{}, 450, 12)
	if len(got) > 450 {
		t.Errorf("TextSection.Render(450B, 12L) len = %d, exceeds 450", len(got))
	}
	if gotLines := countLines(got); gotLines > 12 {
		t.Errorf("TextSection.Render(450B, 12L) lines = %d, exceeds 12", gotLines)
	}
	if !strings.Contains(got, "HEAD_MARKER") || !strings.Contains(got, "TAIL_MARKER") {
		t.Errorf("TextSection.Render(450B, 12L) lost head or tail:\n%s", got)
	}
	if !strings.Contains(got, "run with -all") {
		t.Errorf("TextSection.Render(450B, 12L) missing hint:\n%s", got)
	}
}

func TestTextSectionMultiLineTitleOverhead(t *testing.T) {
	t.Parallel()

	sec := &TextSection{
		SectionID: "trace",
		Title:     "Stack Trace\n(Run 1):",
		Body:      "line 1\nline 2\nline 3\nline 4",
	}
	got := sec.Render(&Context{}, 500, 4)
	if gotLines := countLines(got); gotLines > 4 {
		t.Errorf("TextSection.Render(multi-line title, maxLines=4) lines = %d, want <= 4:\n%s", gotLines, got)
	}
	if got := sec.Render(&Context{}, 500, 2); got != "" {
		t.Errorf("TextSection.Render(multi-line title, maxLines=2) = %q, want empty", got)
	}
}

func TestTruncateToBudgetNeverExceedsMaxLinesOrMaxBytes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		input    string
		maxBytes int
		maxLines int
	}{
		{
			name:     "single_long_line_max_lines_1",
			input:    strings.Repeat("a", 500),
			maxBytes: 80,
			maxLines: 1,
		},
		{
			name:     "single_long_line_max_lines_2",
			input:    strings.Repeat("b", 500),
			maxBytes: 80,
			maxLines: 2,
		},
		{
			name:     "multiline_at_limit_byte_truncated",
			input:    strings.Join([]string{strings.Repeat("1", 100), strings.Repeat("2", 100), strings.Repeat("3", 100), strings.Repeat("4", 100)}, "\n"),
			maxBytes: 150,
			maxLines: 4,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := truncateToBudget(tc.input, tc.maxBytes, tc.maxLines, "use -all")
			if len(got) > tc.maxBytes {
				t.Errorf("truncateToBudget(%dB, %dL) len = %d, exceeds %d:\n%s", tc.maxBytes, tc.maxLines, len(got), tc.maxBytes, got)
			}
			if gotLines := countLines(got); gotLines > tc.maxLines {
				t.Errorf("truncateToBudget(%dB, %dL) lines = %d, exceeds %d:\n%s", tc.maxBytes, tc.maxLines, gotLines, tc.maxLines, got)
			}
		})
	}
}
