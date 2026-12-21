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
	"fmt"
	"strings"
	"unicode/utf8"
)

// TextSection renders long summaries, stack traces, or logs with UTF-8 and
// line-boundary-aware 60/40 middle truncation when output exceeds budget.
type TextSection struct {
	SectionID       string
	SectionSlot     Slot
	SectionPriority int
	Title           string
	Body            string
	TruncateHint    string
	Min             int
	Hint            string
}

// ID returns the section identifier.
func (s *TextSection) ID() string { return s.SectionID }

// Slot returns the target display slot, defaulting to SlotPrimary.
func (s *TextSection) Slot() Slot {
	if s.SectionSlot != slotUnset {
		return s.SectionSlot
	}
	return SlotPrimary
}

// Priority returns the section priority, defaulting to PriorityPrimary.
func (s *TextSection) Priority() int {
	if s.SectionPriority != 0 {
		return s.SectionPriority
	}
	return PriorityPrimary
}

// Atomic reports false because TextSection truncates elastically.
func (s *TextSection) Atomic() bool { return false }

// MinBytes returns the minimum byte budget before dropping.
func (s *TextSection) MinBytes() int { return s.Min }

// FallbackHint returns the 1-line CLI command shown if dropped.
func (s *TextSection) FallbackHint() string { return s.Hint }

// FallbackLabel returns the human-readable label for omitted-by-budget lines.
func (s *TextSection) FallbackLabel() string { return s.Title }

// Render returns the text section truncated to fit maxBytes and maxLines.
func (s *TextSection) Render(rctx *Context, maxBytes, maxLines int) string {
	body := trimOuterBlankLines(s.Body)
	if body == "" {
		return ""
	}
	hint := s.TruncateHint
	if hint == "" {
		hint = s.Hint
	}
	if hint == "" {
		hint = "re-run with -all for full output"
	}

	bodyBytes := maxBytes
	bodyLines := maxLines
	if s.Title != "" {
		if bodyBytes > 0 {
			bodyBytes = max(bodyBytes-len(s.Title)-1, 0)
			if bodyBytes == 0 {
				return ""
			}
		}
		if bodyLines > 0 {
			bodyLines = max(bodyLines-countLines(s.Title), 0)
			if bodyLines == 0 {
				return ""
			}
		}
	}

	truncated := truncateToBudget(body, bodyBytes, bodyLines, hint)
	if truncated != body {
		rctx.MarkTruncated()
	}
	if truncated == "" {
		return ""
	}
	if s.Title == "" {
		return truncated
	}
	return s.Title + "\n" + truncated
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

// TruncateMiddleBytes middle-truncates s to at most maxBytes UTF-8 bytes when
// len(s) > maxBytes, preserving the leading ~60% (headers and primary error)
// and trailing ~40% (bottom stack frames) with an inline marker containing hint.
func TruncateMiddleBytes(s string, maxBytes int, hint string) string {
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

// TruncateMiddleLines middle-truncates s to at most maxLines lines, preserving
// ~60% leading lines and ~40% trailing lines with an inline marker.
func TruncateMiddleLines(s string, maxLines int, hint string) string {
	if maxLines <= 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	if maxLines == 1 {
		return fmt.Sprintf("... (%d lines truncated; %s) ...", len(lines), hint)
	}
	avail := maxLines - 1
	head := (avail * 3) / 5
	if head == 0 {
		head = 1
	}
	tail := avail - head
	omitted := len(lines) - head - tail
	marker := fmt.Sprintf("... (%d lines truncated; %s) ...", omitted, hint)

	out := make([]string, 0, maxLines)
	out = append(out, lines[:head]...)
	out = append(out, marker)
	if tail > 0 {
		out = append(out, lines[len(lines)-tail:]...)
	}
	return strings.Join(out, "\n")
}

func truncateToBudget(s string, maxBytes, maxLines int, hint string) string {
	if hint == "" {
		hint = "re-run with -all for full output"
	}
	out := s
	if maxLines > 0 {
		out = TruncateMiddleLines(out, maxLines, hint)
	}
	if maxBytes > 0 && len(out) > maxBytes {
		if maxLines > 0 && maxLines <= 2 {
			// TruncateMiddleBytes inserts a marker wrapped in two newlines (>= 3 lines),
			// which would exceed maxLines <= 2; clamp without adding lines.
			return clampLinesToBytes(out, maxBytes, maxLines)
		}
		out = TruncateMiddleBytes(out, maxBytes, hint)
		if maxLines > 0 && countLines(out) > maxLines {
			out = TruncateMiddleLines(out, maxLines, hint)
		}
		if len(out) > maxBytes {
			out = clampLinesToBytes(out, maxBytes, maxLines)
		}
	}
	return out
}

func clampLinesToBytes(s string, maxBytes, maxLines int) string {
	if maxBytes <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	var out []string
	used := 0
	for i, line := range lines {
		sep := 0
		if i > 0 {
			sep = 1
		}
		rem := maxBytes - used - sep
		if rem <= 0 {
			break
		}
		if len(line) <= rem {
			out = append(out, line)
			used += sep + len(line)
			continue
		}
		if rem > 3 {
			out = append(out, TruncateUTF8Prefix(line, rem-3)+"...")
		} else {
			out = append(out, TruncateUTF8Prefix(line, rem))
		}
		break
	}
	return strings.Join(out, "\n")
}
