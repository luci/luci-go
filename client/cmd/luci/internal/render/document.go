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

// Package render implements a pure, slotted document model and centralized
// output budgeter for the luci CLI.
//
// Package render must not perform network I/O or import context, net/http, or
// RPC client packages. All network fetches finish before rendering begins.
package render

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const (
	// DefaultMaxBytes is the default agent output byte cap (9.5 KB).
	DefaultMaxBytes = 9500
	// DefaultMaxLines is the default agent output line ceiling. It is set to
	// 200 so existing ~100-item listings (plus headers, notices, and next
	// steps) stay primarily governed by DefaultMaxBytes while still capping
	// dense short-line output; individual commands may set a tighter MaxLines
	// (for example, 100) in their Budget.
	DefaultMaxLines = 200
)

// Slot identifies the canonical display region of a Section within a Document.
// Sections are emitted in ascending Slot order regardless of registration or
// fetch completion order. Zero is reserved as an unset sentinel so sections can
// distinguish an omitted SectionSlot from an explicit SlotDerivedIDs.
type Slot int

const (
	slotUnset Slot = iota
	SlotDerivedIDs
	SlotHeader
	SlotNotices
	SlotPrimary
	SlotErrors
	SlotArtifacts
	SlotMetadata
	SlotNextSteps
)

// Priority tiers establish relative survival order when output exceeds the
// configured Budget. Higher values win budget first.
const (
	PriorityFixed     = 1000
	PriorityNotice    = 950
	PriorityNextStep  = 900
	PriorityPrimary   = 800
	PrioritySecondary = 600
	PriorityOptional  = 400
	PriorityDeep      = 200
)

// Budget configures byte and line limits for rendering a Document.
type Budget struct {
	MaxBytes  int
	MaxLines  int
	Unlimited bool
}

// DefaultBudget returns the standard 9.5 KB / 200-line budget, or an unlimited
// budget when unlimited is true (for example, when -all is passed).
func DefaultBudget(unlimited bool) Budget {
	return Budget{
		MaxBytes:  DefaultMaxBytes,
		MaxLines:  DefaultMaxLines,
		Unlimited: unlimited,
	}
}

// Context carries shared rendering state across sections during the
// single-threaded render pass (such as unlimited mode and cross-section
// deduplication state).
type Context struct {
	Unlimited bool
	truncated bool
}

// MarkTruncated records that a section truncated its own content to fit the
// allocated budget.
func (c *Context) MarkTruncated() {
	if c != nil {
		c.truncated = true
	}
}

// Truncated reports whether any section truncated its content during rendering.
func (c *Context) Truncated() bool {
	return c != nil && c.truncated
}

// Section is a renderable unit attached to a Document Slot.
type Section interface {
	// ID uniquely identifies this section within a Document for deterministic
	// tie-breaking and priority overrides.
	ID() string
	// Slot returns the canonical display slot where this section appears.
	Slot() Slot
	// Priority returns the default budget priority; higher values survive
	// tighter budgets.
	Priority() int
	// Atomic reports whether this section uses all-or-hint-only allocation:
	// either 100% of its full output fits in the remaining budget, or it
	// collapses to its 1-line FallbackHint.
	Atomic() bool
	// MinBytes returns the minimum byte budget required for an elastic
	// section. If fewer bytes remain, the section collapses to FallbackHint
	// (or is omitted when FallbackHint is empty).
	MinBytes() int
	// FallbackHint returns a copy-pasteable 1-line CLI command shown when an
	// atomic or optional section is omitted by budget.
	FallbackHint() string
	// Render formats the section to fit within maxBytes and maxLines.
	// Non-positive maxBytes or maxLines indicates no limit on that dimension.
	Render(rctx *Context, maxBytes, maxLines int) string
}

// PreferredSizer is an optional interface implemented by elastic sections that
// cap their own budget consumption below the total remaining budget so lower-
// priority sections still receive room.
type PreferredSizer interface {
	PreferredBytes() int
}

// FallbackLabeler is an optional interface implemented by sections that supply
// a human-readable label for their omitted-by-budget fallback line.
type FallbackLabeler interface {
	FallbackLabel() string
}

// Stats summarizes how a Document render spent its byte and line budgets.
type Stats struct {
	MaxBytes   int
	MaxLines   int
	UsedBytes  int
	UsedLines  int
	Unlimited  bool
	Truncated  bool
	OmittedIDs []string
}

// FormatTrace formats Stats as a compact single-line diagnostic trace suitable
// for --debug output on stderr.
func (st Stats) FormatTrace() string {
	if st.Unlimited {
		return fmt.Sprintf("[budget] unlimited used=%dB/%dL", st.UsedBytes, st.UsedLines)
	}
	state := "no truncation"
	if st.Truncated {
		if len(st.OmittedIDs) > 0 {
			state = fmt.Sprintf("omitted=%v", st.OmittedIDs)
		} else {
			state = "truncated"
		}
	}
	return fmt.Sprintf("[budget] total=%dB/%dL used=%dB/%dL (%s)", st.MaxBytes, st.MaxLines, st.UsedBytes, st.UsedLines, state)
}

type keyedLine struct {
	id   string
	text string
}

// Document collects sections, deduplicated notices, deduplicated next steps,
// and priority overrides for deterministic budgeted rendering.
type Document struct {
	sections          []Section
	priorityOverrides map[string]int
	notices           []keyedLine
	noticeIndex       map[string]int
	nextSteps         []keyedLine
	nextStepIndex     map[string]int
}

// NewDocument constructs an empty Document.
func NewDocument() *Document {
	return &Document{}
}

// Add registers a non-nil Section on the Document. If a section with the same
// non-empty ID was already registered, it is replaced in place.
func (d *Document) Add(sec Section) {
	if sec == nil {
		return
	}
	id := sec.ID()
	if id != "" {
		for i, existing := range d.sections {
			if existing.ID() == id {
				d.sections[i] = sec
				return
			}
		}
	}
	d.sections = append(d.sections, sec)
}

// SetPriority overrides the effective budget priority for the section matching
// id without changing its display Slot.
func (d *Document) SetPriority(id string, priority int) {
	if id == "" {
		return
	}
	if d.priorityOverrides == nil {
		d.priorityOverrides = make(map[string]int)
	}
	d.priorityOverrides[id] = priority
}

// AddNotice records a notice deduplicated by id. Subsequent calls with the
// same id are ignored.
func (d *Document) AddNotice(id, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if d.noticeIndex == nil {
		d.noticeIndex = make(map[string]int)
	}
	key := id
	if key == "" {
		key = text
	}
	if _, exists := d.noticeIndex[key]; exists {
		return
	}
	d.noticeIndex[key] = len(d.notices)
	d.notices = append(d.notices, keyedLine{id: key, text: text})
}

// AddNextStep records a follow-up CLI hint deduplicated by id. Subsequent
// calls with the same id are ignored.
func (d *Document) AddNextStep(id, text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if d.nextStepIndex == nil {
		d.nextStepIndex = make(map[string]int)
	}
	key := id
	if key == "" {
		key = text
	}
	if _, exists := d.nextStepIndex[key]; exists {
		return
	}
	d.nextStepIndex[key] = len(d.nextSteps)
	d.nextSteps = append(d.nextSteps, keyedLine{id: key, text: text})
}

// WriteJSON encodes v to w using indented protojson for proto.Message values
// (preserving established raw protojson CLI contracts) and indented encoding/json
// for regular Go values.
func WriteJSON(w io.Writer, v any) error {
	if msg, ok := v.(proto.Message); ok {
		b, err := (protojson.MarshalOptions{
			Multiline: true,
			Indent:    "  ",
		}).Marshal(msg)
		if err != nil {
			return fmt.Errorf("marshaling protojson: %w", err)
		}
		if _, err := w.Write(b); err != nil {
			return err
		}
		_, err = io.WriteString(w, "\n")
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}
