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
	"io"
	"sort"
	"strings"
)

type sectionEntry struct {
	sec           Section
	priority      int
	rendered      string
	fallbackText  string
	reservedBytes int
	reservedLines int
	selected      bool
	usedFallback  bool
}

// Render formats the Document under budget b and returns the rendered text.
func (d *Document) Render(b Budget) string {
	out, _ := d.RenderWithStats(b)
	return out
}

// WriteTo renders the Document under budget b, writes it to w, and returns
// budget utilization stats.
func (d *Document) WriteTo(w io.Writer, b Budget) (Stats, error) {
	out, st := d.RenderWithStats(b)
	if out == "" {
		return st, nil
	}
	_, err := io.WriteString(w, out)
	return st, err
}

// RenderWithStats formats the Document under budget b and returns both the
// final output string and budget utilization statistics.
func (d *Document) RenderWithStats(b Budget) (string, Stats) {
	entries := d.collectEntries()
	if len(entries) == 0 {
		return "", Stats{
			MaxBytes:  b.MaxBytes,
			MaxLines:  b.MaxLines,
			Unlimited: b.Unlimited,
		}
	}

	rctx := &Context{Unlimited: b.Unlimited}
	if b.Unlimited {
		for _, e := range entries {
			e.rendered = trimOuterBlankLines(e.sec.Render(rctx, 0, 0))
			if e.rendered != "" {
				e.selected = true
			}
		}
		out := assembleOutput(entries)
		return out, Stats{
			UsedBytes: len(out),
			UsedLines: countLines(out),
			Unlimited: true,
		}
	}

	maxBytes := b.MaxBytes
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	maxLines := b.MaxLines
	if maxLines <= 0 {
		maxLines = DefaultMaxLines
	}

	usedBytes := 0
	usedLines := 0

	// Sort candidate indices by descending effective priority, tie-breaking by
	// canonical (Slot, ID) order so both fallback reservation and allocation are
	// deterministic and priority-ordered.
	allocOrder := make([]int, len(entries))
	for i := range entries {
		allocOrder[i] = i
	}
	sort.SliceStable(allocOrder, func(i, j int) bool {
		a, b := entries[allocOrder[i]], entries[allocOrder[j]]
		if a.priority != b.priority {
			return a.priority > b.priority
		}
		if a.sec.Slot() != b.sec.Slot() {
			return a.sec.Slot() < b.sec.Slot()
		}
		return a.sec.ID() < b.sec.ID()
	})

	// Pass 1: Render FixedSections first so their non-droppable cost is
	// accounted for before reserving optional fallback hints.
	for _, idx := range allocOrder {
		e := entries[idx]
		if !isFixedSection(e.sec) {
			continue
		}
		rendered := trimOuterBlankLines(e.sec.Render(rctx, 0, 0))
		if rendered == "" {
			continue
		}
		rBytes, rLines := blockCost(rendered)
		usedBytes += rBytes
		usedLines += rLines
		e.rendered = rendered
		e.selected = true
	}

	// Pass 2: Pre-reserve 1-line fallback hints in priority order so higher-
	// priority optional sections win hint budget ahead of lower-priority ones
	// and total reserved hints never push FixedSections + hints over budget.
	for _, idx := range allocOrder {
		e := entries[idx]
		if isFixedSection(e.sec) {
			continue
		}
		hint := strings.TrimSpace(e.sec.FallbackHint())
		if hint == "" {
			continue
		}
		fb := formatFallbackLine(e.sec, 0, hint)
		fbBytes, fbLines := blockCost(fb)
		if usedBytes+fbBytes <= maxBytes && usedLines+fbLines <= maxLines {
			e.fallbackText = fb
			e.reservedBytes = fbBytes
			e.reservedLines = fbLines
			usedBytes += fbBytes
			usedLines += fbLines
		}
	}

	var omittedIDs []string
	truncated := false

	// Pass 3: Allocate remaining budget to non-fixed sections in priority order.
	for _, idx := range allocOrder {
		e := entries[idx]
		if isFixedSection(e.sec) {
			continue
		}
		remBytes := max(maxBytes-usedBytes, 0)
		remLines := max(maxLines-usedLines, 0)
		availBytes := remBytes + e.reservedBytes
		availLines := remLines + e.reservedLines

		if e.sec.Atomic() {
			full := trimOuterBlankLines(e.sec.Render(rctx, 0, 0))
			if full == "" {
				refundReservation(e, &usedBytes, &usedLines)
				continue
			}
			fullBytes, fullLines := blockCost(full)
			if fullBytes <= availBytes && fullLines <= availLines {
				usedBytes = usedBytes - e.reservedBytes + fullBytes
				usedLines = usedLines - e.reservedLines + fullLines
				e.rendered = full
				e.selected = true
				continue
			}
			collapseToFallback(e, countLines(full), availBytes, availLines, &usedBytes, &usedLines)
			truncated = true
			if e.sec.ID() != "" {
				omittedIDs = append(omittedIDs, e.sec.ID())
			}
			continue
		}

		// Elastic section.
		minBytes := e.sec.MinBytes()
		allocBytes := availBytes
		if ps, ok := e.sec.(PreferredSizer); ok {
			if pref := ps.PreferredBytes(); pref > 0 && pref < allocBytes {
				allocBytes = pref
			}
		}
		renderBytes := max(allocBytes-2, 0)
		renderLines := max(availLines-1, 0)

		if (minBytes > 0 && availBytes < minBytes) || renderBytes == 0 || renderLines == 0 {
			full := probeUnlimited(e.sec)
			if full == "" {
				refundReservation(e, &usedBytes, &usedLines)
				continue
			}
			collapseToFallback(e, countLines(full), availBytes, availLines, &usedBytes, &usedLines)
			truncated = true
			if e.sec.ID() != "" {
				omittedIDs = append(omittedIDs, e.sec.ID())
			}
			continue
		}

		rendered := trimOuterBlankLines(e.sec.Render(rctx, renderBytes, renderLines))
		if rendered == "" {
			// Distinguish inherently empty sections from sections whose title/footer
			// overhead exceeded the remaining budget.
			full := probeUnlimited(e.sec)
			if full == "" {
				refundReservation(e, &usedBytes, &usedLines)
				continue
			}
			collapseToFallback(e, countLines(full), availBytes, availLines, &usedBytes, &usedLines)
			truncated = true
			if e.sec.ID() != "" {
				omittedIDs = append(omittedIDs, e.sec.ID())
			}
			continue
		}

		rBytes, rLines := blockCost(rendered)
		if rBytes > availBytes || rLines > availLines {
			// Guard against custom elastic sections exceeding their allowance.
			rendered = truncateToBudget(rendered, max(availBytes-2, 0), max(availLines-1, 0), e.sec.FallbackHint())
			rBytes, rLines = blockCost(rendered)
			truncated = true
		}

		usedBytes = usedBytes - e.reservedBytes + rBytes
		usedLines = usedLines - e.reservedLines + rLines
		e.rendered = rendered
		e.selected = true
	}

	out := assembleOutput(entries)
	if rctx.Truncated() || len(out) > maxBytes || countLines(out) > maxLines {
		truncated = true
	}
	return out, Stats{
		MaxBytes:   maxBytes,
		MaxLines:   maxLines,
		UsedBytes:  len(out),
		UsedLines:  countLines(out),
		Truncated:  truncated,
		OmittedIDs: omittedIDs,
	}
}

func (d *Document) collectEntries() []*sectionEntry {
	sections := make([]Section, 0, len(d.sections)+2)
	sections = append(sections, d.sections...)

	if len(d.notices) > 0 {
		lines := make([]string, 0, len(d.notices))
		for _, n := range d.notices {
			lines = append(lines, "Notice: "+n.text)
		}
		sections = append(sections, &FixedSection{
			SectionID:       "notices",
			SectionSlot:     SlotNotices,
			SectionPriority: PriorityNotice,
			Lines:           lines,
		})
	}
	if len(d.nextSteps) > 0 {
		lines := make([]string, 0, len(d.nextSteps)+1)
		lines = append(lines, "Next Steps:")
		for _, ns := range d.nextSteps {
			lines = append(lines, "  "+ns.text)
		}
		sections = append(sections, &FixedSection{
			SectionID:       "next_steps",
			SectionSlot:     SlotNextSteps,
			SectionPriority: PriorityNextStep,
			Lines:           lines,
		})
	}

	entries := make([]*sectionEntry, 0, len(sections))
	for _, sec := range sections {
		prio := sec.Priority()
		if override, ok := d.priorityOverrides[sec.ID()]; ok {
			prio = override
		}
		entries = append(entries, &sectionEntry{
			sec:      sec,
			priority: prio,
		})
	}

	// Canonical display order: (Slot asc, effective Priority desc, ID asc).
	sort.SliceStable(entries, func(i, j int) bool {
		a, b := entries[i], entries[j]
		if a.sec.Slot() != b.sec.Slot() {
			return a.sec.Slot() < b.sec.Slot()
		}
		if a.priority != b.priority {
			return a.priority > b.priority
		}
		return a.sec.ID() < b.sec.ID()
	})
	return entries
}

func isFixedSection(sec Section) bool {
	_, ok := sec.(*FixedSection)
	return ok
}

func probeUnlimited(sec Section) string {
	return trimOuterBlankLines(sec.Render(&Context{Unlimited: true}, 0, 0))
}

func refundReservation(e *sectionEntry, usedBytes, usedLines *int) {
	*usedBytes -= e.reservedBytes
	*usedLines -= e.reservedLines
	e.fallbackText = ""
	e.reservedBytes = 0
	e.reservedLines = 0
}

func collapseToFallback(e *sectionEntry, omittedLines, availBytes, availLines int, usedBytes, usedLines *int) {
	hint := strings.TrimSpace(e.sec.FallbackHint())
	if hint == "" {
		refundReservation(e, usedBytes, usedLines)
		return
	}
	fb := formatFallbackLine(e.sec, omittedLines, hint)
	fbBytes, fbLines := blockCost(fb)
	if fbBytes <= availBytes && fbLines <= availLines {
		*usedBytes = *usedBytes - e.reservedBytes + fbBytes
		*usedLines = *usedLines - e.reservedLines + fbLines
		e.fallbackText = fb
		e.usedFallback = true
		return
	}
	if e.fallbackText != "" && e.reservedBytes <= availBytes && e.reservedLines <= availLines {
		e.usedFallback = true
		return
	}
	refundReservation(e, usedBytes, usedLines)
}

func formatFallbackLine(sec Section, omittedLines int, hint string) string {
	label := "Section"
	if fl, ok := sec.(FallbackLabeler); ok && strings.TrimSpace(fl.FallbackLabel()) != "" {
		label = strings.TrimSuffix(strings.TrimSpace(fl.FallbackLabel()), ":")
	} else if sec.ID() != "" {
		label = sec.ID()
	}
	if omittedLines > 0 {
		return fmt.Sprintf("%s: (%d lines omitted by budget; run: %s)", label, omittedLines, hint)
	}
	return fmt.Sprintf("%s: (omitted by budget; run: %s)", label, hint)
}

func blockCost(text string) (bytes, lines int) {
	if text == "" {
		return 0, 0
	}
	// Account for the rendered text plus the trailing blank-line separator ("\n\n").
	return len(text) + 2, countLines(text) + 1
}

func assembleOutput(entries []*sectionEntry) string {
	var blocks []string
	for _, e := range entries {
		switch {
		case e.selected && e.rendered != "":
			blocks = append(blocks, e.rendered)
		case e.usedFallback && e.fallbackText != "":
			blocks = append(blocks, e.fallbackText)
		}
	}
	if len(blocks) == 0 {
		return ""
	}
	return strings.Join(blocks, "\n\n") + "\n"
}

func trimOuterBlankLines(s string) string {
	return strings.Trim(s, "\r\n")
}

func countLines(s string) int {
	if s == "" {
		return 0
	}
	trimmed := strings.TrimSuffix(s, "\n")
	return strings.Count(trimmed, "\n") + 1
}
