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

import "strings"

// FixedSection renders essential key-value headers, derived IDs, or short
// notices that are never dropped by the budget allocator.
type FixedSection struct {
	SectionID       string
	SectionSlot     Slot
	SectionPriority int
	Title           string
	Lines           []string
}

// ID returns the section identifier.
func (s *FixedSection) ID() string { return s.SectionID }

// Slot returns the target display slot, defaulting to SlotHeader.
func (s *FixedSection) Slot() Slot {
	if s.SectionSlot != slotUnset {
		return s.SectionSlot
	}
	return SlotHeader
}

// Priority returns the section priority, defaulting to PriorityFixed.
func (s *FixedSection) Priority() int {
	if s.SectionPriority != 0 {
		return s.SectionPriority
	}
	return PriorityFixed
}

// Atomic reports false because FixedSection is never dropped.
func (s *FixedSection) Atomic() bool { return false }

// MinBytes returns 0 because FixedSection is never dropped.
func (s *FixedSection) MinBytes() int { return 0 }

// FallbackHint returns an empty string because FixedSection is never omitted.
func (s *FixedSection) FallbackHint() string { return "" }

// Render returns the formatted fixed section content.
func (s *FixedSection) Render(_ *Context, _, _ int) string {
	if len(s.Lines) == 0 {
		return ""
	}
	var b strings.Builder
	if s.Title != "" {
		b.WriteString(s.Title)
		b.WriteByte('\n')
	}
	for i, line := range s.Lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
	}
	return b.String()
}

// OptionalSection wraps secondary or speculative context (such as inline
// artifacts, sibling failures, or extended metadata). When IsAtomic is true,
// either 100% of the rendered section fits or it collapses to Hint; otherwise
// it renders elastically between Min and Preferred byte limits.
type OptionalSection struct {
	SectionID       string
	SectionSlot     Slot
	SectionPriority int
	Label           string
	Title           string
	IsAtomic        bool
	Min             int
	Preferred       int
	Hint            string
	AlwaysShowHint  bool
	// Body provides static pre-built lines when RenderFunc is nil.
	Lines []string
	// RenderFunc dynamically formats the section body within maxBytes and maxLines.
	RenderFunc func(rctx *Context, maxBytes, maxLines int) string
}

// ID returns the section identifier.
func (s *OptionalSection) ID() string { return s.SectionID }

// Slot returns the target display slot, defaulting to SlotMetadata.
func (s *OptionalSection) Slot() Slot {
	if s.SectionSlot != slotUnset {
		return s.SectionSlot
	}
	return SlotMetadata
}

// Priority returns the section priority, defaulting to PriorityOptional.
func (s *OptionalSection) Priority() int {
	if s.SectionPriority != 0 {
		return s.SectionPriority
	}
	return PriorityOptional
}

// Atomic reports whether this section uses all-or-hint-only allocation.
func (s *OptionalSection) Atomic() bool { return s.IsAtomic }

// MinBytes returns the minimum byte budget for elastic rendering.
func (s *OptionalSection) MinBytes() int { return s.Min }

// PreferredBytes returns the preferred upper byte limit for elastic rendering.
func (s *OptionalSection) PreferredBytes() int { return s.Preferred }

// FallbackHint returns the 1-line CLI command shown when this section is omitted.
func (s *OptionalSection) FallbackHint() string { return s.Hint }

// FallbackLabel returns the human-readable label for omitted-by-budget lines.
func (s *OptionalSection) FallbackLabel() string {
	if s.Label != "" {
		return s.Label
	}
	return s.Title
}

// Render formats the optional section within maxBytes and maxLines.
func (s *OptionalSection) Render(rctx *Context, maxBytes, maxLines int) string {
	footer := ""
	if s.Hint != "" && s.AlwaysShowHint {
		footer = "  To fetch more: " + s.Hint
	}

	overheadBytes := 0
	overheadLines := 0
	if s.Title != "" {
		overheadBytes += len(s.Title) + 1
		overheadLines += countLines(s.Title)
	}
	if footer != "" {
		overheadBytes += len(footer) + 1
		overheadLines += countLines(footer)
	}

	bodyMaxBytes := maxBytes
	if bodyMaxBytes > 0 {
		bodyMaxBytes = max(bodyMaxBytes-overheadBytes, 0)
		if bodyMaxBytes == 0 {
			return ""
		}
	}
	bodyMaxLines := maxLines
	if bodyMaxLines > 0 {
		bodyMaxLines = max(bodyMaxLines-overheadLines, 0)
		if bodyMaxLines == 0 {
			return ""
		}
	}

	var body string
	if s.RenderFunc != nil {
		body = trimOuterBlankLines(s.RenderFunc(rctx, bodyMaxBytes, bodyMaxLines))
	} else if len(s.Lines) > 0 {
		raw := strings.Join(s.Lines, "\n")
		body = raw
		if bodyMaxBytes > 0 || bodyMaxLines > 0 {
			body = truncateToBudget(raw, bodyMaxBytes, bodyMaxLines, s.Hint)
			if body != raw {
				rctx.MarkTruncated()
			}
		}
	}
	if body == "" {
		return ""
	}

	var b strings.Builder
	if s.Title != "" {
		b.WriteString(s.Title)
		b.WriteByte('\n')
	}
	b.WriteString(body)
	if footer != "" {
		b.WriteByte('\n')
		b.WriteString(footer)
	}
	return b.String()
}

// SplitSection composes two peer sections (for example, side-by-side failure
// and baseline outputs in artifact compare) with a 50/50 split of the section's
// budget, redistributing any unused budget from the shorter child to the longer
// child without complicating the global budget allocator.
type SplitSection struct {
	SectionID       string
	SectionSlot     Slot
	SectionPriority int
	First           Section
	Second          Section
}

// ID returns the section identifier.
func (s *SplitSection) ID() string { return s.SectionID }

// Slot returns the target display slot, defaulting to SlotPrimary.
func (s *SplitSection) Slot() Slot {
	if s.SectionSlot != slotUnset {
		return s.SectionSlot
	}
	return SlotPrimary
}

// Priority returns the section priority, defaulting to PriorityPrimary.
func (s *SplitSection) Priority() int {
	if s.SectionPriority != 0 {
		return s.SectionPriority
	}
	return PriorityPrimary
}

// Atomic reports false because SplitSection adapts elastically to its budget.
func (s *SplitSection) Atomic() bool { return false }

// MinBytes returns 0.
func (s *SplitSection) MinBytes() int { return 0 }

// FallbackHint returns an empty string.
func (s *SplitSection) FallbackHint() string { return "" }

// Render allocates budget evenly between First and Second, passing any unused
// budget from one child to the other.
func (s *SplitSection) Render(rctx *Context, maxBytes, maxLines int) string {
	if s.First == nil && s.Second == nil {
		return ""
	}
	if s.First == nil {
		return trimOuterBlankLines(s.Second.Render(rctx, maxBytes, maxLines))
	}
	if s.Second == nil {
		return trimOuterBlankLines(s.First.Render(rctx, maxBytes, maxLines))
	}

	if maxBytes <= 0 && maxLines <= 0 {
		a := trimOuterBlankLines(s.First.Render(rctx, 0, 0))
		b := trimOuterBlankLines(s.Second.Render(rctx, 0, 0))
		return joinNonEmpty("\n\n", a, b)
	}

	// Probe full sizes first with an isolated Context so a small child gives its
	// surplus to its sibling without prematurely marking rctx truncated.
	probeCtx := &Context{Unlimited: true}
	fullA := trimOuterBlankLines(s.First.Render(probeCtx, 0, 0))
	fullB := trimOuterBlankLines(s.Second.Render(probeCtx, 0, 0))
	if fullA == "" {
		return trimOuterBlankLines(s.Second.Render(rctx, maxBytes, maxLines))
	}
	if fullB == "" {
		return trimOuterBlankLines(s.First.Render(rctx, maxBytes, maxLines))
	}

	// Separating two non-empty children with "\n\n" requires at least 4 bytes
	// (1 + 2 + 1) and 3 lines (1 + 1 + 1). If tighter, render only First within
	// the full budget so neither child ever receives a 0 (unlimited) bound.
	if (maxBytes > 0 && maxBytes < 4) || (maxLines > 0 && maxLines < 3) {
		rctx.MarkTruncated()
		return trimOuterBlankLines(s.First.Render(rctx, maxBytes, maxLines))
	}

	// Reserve 2 bytes / 1 line for the blank-line separator between children.
	availBytes := 0
	halfBytes := 0
	if maxBytes > 0 {
		availBytes = maxBytes - 2
		halfBytes = availBytes / 2
	}
	availLines := 0
	halfLines := 0
	if maxLines > 0 {
		availLines = maxLines - 1
		halfLines = availLines / 2
	}

	bytesA, linesA := len(fullA), countLines(fullA)
	bytesB, linesB := len(fullB), countLines(fullB)

	allocBytesA, allocBytesB := splitDimension(availBytes, halfBytes, bytesA, bytesB)
	allocLinesA, allocLinesB := splitDimension(availLines, halfLines, linesA, linesB)

	outA := fullA
	if (allocBytesA > 0 && bytesA > allocBytesA) || (allocLinesA > 0 && linesA > allocLinesA) {
		outA = trimOuterBlankLines(s.First.Render(rctx, allocBytesA, allocLinesA))
	}
	outB := fullB
	if (allocBytesB > 0 && bytesB > allocBytesB) || (allocLinesB > 0 && linesB > allocLinesB) {
		outB = trimOuterBlankLines(s.Second.Render(rctx, allocBytesB, allocLinesB))
	}
	if outA == "" || outB == "" {
		rctx.MarkTruncated()
	}
	return joinNonEmpty("\n\n", outA, outB)
}

func splitDimension(total, half, needA, needB int) (int, int) {
	if total <= 0 {
		return 0, 0
	}
	if needA+needB <= total {
		return needA, needB
	}
	if needA <= half {
		return needA, total - needA
	}
	if needB <= total-half {
		return total - needB, needB
	}
	return half, total - half
}

func joinNonEmpty(sep string, parts ...string) string {
	var nonEmpty []string
	for _, p := range parts {
		if p != "" {
			nonEmpty = append(nonEmpty, p)
		}
	}
	return strings.Join(nonEmpty, sep)
}
