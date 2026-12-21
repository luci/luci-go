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
	"sort"
	"strings"
)

// ListSection renders a list of formatted item entries, fitting as many leading
// items (k of N) as possible within maxBytes and maxLines using prefix-sum
// binary search and appending a consistent omission footer when truncated.
type ListSection struct {
	SectionID       string
	SectionSlot     Slot
	SectionPriority int
	Title           string
	Items           []string
	// ItemSeparator separates consecutive items; defaults to "\n".
	ItemSeparator string
	// EmptyText is rendered when Items is empty; if empty, the section is omitted.
	EmptyText string
	// OmissionHint is interpolated into the omission footer (for example,
	// "pass -limit=0 to show all").
	OmissionHint string
	Min          int
	Hint         string
}

// ID returns the section identifier.
func (s *ListSection) ID() string { return s.SectionID }

// Slot returns the target display slot, defaulting to SlotPrimary.
func (s *ListSection) Slot() Slot {
	if s.SectionSlot != slotUnset {
		return s.SectionSlot
	}
	return SlotPrimary
}

// Priority returns the section priority, defaulting to PriorityPrimary.
func (s *ListSection) Priority() int {
	if s.SectionPriority != 0 {
		return s.SectionPriority
	}
	return PriorityPrimary
}

// Atomic reports false because ListSection fits k of N items elastically.
func (s *ListSection) Atomic() bool { return false }

// MinBytes returns the minimum byte budget before dropping.
func (s *ListSection) MinBytes() int { return s.Min }

// FallbackHint returns the 1-line CLI command shown if dropped.
func (s *ListSection) FallbackHint() string { return s.Hint }

// FallbackLabel returns the human-readable label for omitted-by-budget lines.
func (s *ListSection) FallbackLabel() string { return s.Title }

// Render formats as many leading Items as fit within maxBytes and maxLines.
func (s *ListSection) Render(rctx *Context, maxBytes, maxLines int) string {
	if len(s.Items) == 0 {
		if s.EmptyText == "" {
			return ""
		}
		if s.Title == "" {
			return s.EmptyText
		}
		return s.Title + "\n" + s.EmptyText
	}

	sep := s.ItemSeparator
	if sep == "" {
		sep = "\n"
	}
	sepNewlines := strings.Count(sep, "\n")

	n := len(s.Items)
	prefixBytes := make([]int, n+1)
	prefixNewlines := make([]int, n+1)
	for i, item := range s.Items {
		itemBytes := len(item)
		itemNewlines := strings.Count(item, "\n")
		if i > 0 {
			itemBytes += len(sep)
			itemNewlines += sepNewlines
		}
		prefixBytes[i+1] = prefixBytes[i] + itemBytes
		prefixNewlines[i+1] = prefixNewlines[i] + itemNewlines
	}

	titleBytes := 0
	titleLines := 0
	if s.Title != "" {
		titleBytes = len(s.Title) + 1
		titleLines = countLines(s.Title)
	}

	fits := func(k int) bool {
		totalBytes := titleBytes + prefixBytes[k]
		itemLines := 0
		if k > 0 {
			itemLines = 1 + prefixNewlines[k]
		}
		totalLines := titleLines + itemLines
		if k < n {
			footer := s.formatFooter(n - k)
			if k > 0 {
				totalBytes += 1 + len(footer)
			} else {
				totalBytes += len(footer)
			}
			totalLines++
		}
		if maxBytes > 0 && totalBytes > maxBytes {
			return false
		}
		if maxLines > 0 && totalLines > maxLines {
			return false
		}
		return true
	}

	if fits(n) {
		return s.joinItems(n, sep)
	}

	// Binary search for the largest k in [0, n-1] that fits with the footer.
	k := sort.Search(n, func(i int) bool {
		return !fits(i)
	}) - 1
	if k < 0 {
		return ""
	}
	rctx.MarkTruncated()
	return s.joinItems(k, sep)
}

func (s *ListSection) joinItems(k int, sep string) string {
	var b strings.Builder
	if s.Title != "" {
		b.WriteString(s.Title)
		b.WriteByte('\n')
	}
	for i := range k {
		if i > 0 {
			b.WriteString(sep)
		}
		b.WriteString(s.Items[i])
	}
	if k < len(s.Items) {
		if k > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(s.formatFooter(len(s.Items) - k))
	}
	return b.String()
}

func (s *ListSection) formatFooter(omitted int) string {
	hint := s.OmissionHint
	if hint == "" {
		hint = s.Hint
	}
	if hint == "" {
		return fmt.Sprintf("... (%d more omitted)", omitted)
	}
	return fmt.Sprintf("... (%d more omitted; %s)", omitted, hint)
}
