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
	"bytes"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/types/known/durationpb"
)

func TestNoNetworkOrRPCImports(t *testing.T) {
	t.Parallel()

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("os.ReadDir(\".\") failed: %v", err)
	}
	forbidden := []string{
		"context",
		"net",
		"net/http",
		"google.golang.org/grpc",
		"go.chromium.org/luci/grpc",
		"go.chromium.org/luci/client/cmd/luci/",
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(".", name), nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parser.ParseFile(%q) failed: %v", name, err)
		}
		for _, imp := range f.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			for _, bad := range forbidden {
				if path == bad || strings.HasPrefix(path, bad) {
					t.Errorf("file %q imports forbidden package %q (internal/render must stay pure)", name, path)
				}
			}
		}
	}
}

func TestDocumentCanonicalSlotOrderAndDedup(t *testing.T) {
	t.Parallel()

	doc := NewDocument()
	// Register out of slot order to verify deterministic output ordering.
	doc.Add(&FixedSection{
		SectionID:   "meta",
		SectionSlot: SlotMetadata,
		Lines:       []string{"Metadata: key=val"},
	})
	doc.Add(&FixedSection{
		SectionID:   "primary",
		SectionSlot: SlotPrimary,
		Lines:       []string{"Primary body"},
	})
	doc.Add(&FixedSection{
		SectionID:   "header",
		SectionSlot: SlotHeader,
		Lines:       []string{"Header: ok"},
	})
	doc.Add(&FixedSection{
		SectionID:   "ids",
		SectionSlot: SlotDerivedIDs,
		Lines:       []string{"Invocation ID: inv-1"},
	})
	doc.AddNotice("n1", "first notice")
	doc.AddNotice("n1", "duplicate notice ignored")
	doc.AddNotice("n2", "second notice")
	doc.AddNextStep("s1", "luci artifact list inv-1")
	doc.AddNextStep("s1", "duplicate step ignored")

	got := doc.Render(DefaultBudget(false))
	want := strings.Join([]string{
		"Invocation ID: inv-1",
		"",
		"Header: ok",
		"",
		"Notice: first notice",
		"Notice: second notice",
		"",
		"Primary body",
		"",
		"Metadata: key=val",
		"",
		"Next Steps:",
		"  luci artifact list inv-1",
	}, "\n") + "\n"

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Document.Render() diff (-want +got):\n%s", diff)
	}
}

func TestSlotUnsetAndExplicitSlotDerivedIDs(t *testing.T) {
	t.Parallel()

	doc := NewDocument()
	doc.Add(&FixedSection{
		SectionID: "header_default",
		Lines:     []string{"Header line"},
	})
	doc.Add(&ListSection{
		SectionID:   "derived_list",
		SectionSlot: SlotDerivedIDs,
		Items:       []string{"Invocation ID: inv-1"},
	})
	doc.Add(&OptionalSection{
		SectionID: "default_optional",
		Lines:     []string{"Optional metadata"},
	})

	got := doc.Render(DefaultBudget(false))
	derivedPos := strings.Index(got, "Invocation ID: inv-1")
	headerPos := strings.Index(got, "Header line")
	optPos := strings.Index(got, "Optional metadata")
	if derivedPos < 0 || headerPos < 0 || optPos < 0 {
		t.Fatalf("Document.Render() missing expected sections:\n%s", got)
	}
	if !(derivedPos < headerPos && headerPos < optPos) {
		t.Errorf("Document.Render() order = (derived=%d, header=%d, optional=%d), want derived < header < optional:\n%s", derivedPos, headerPos, optPos, got)
	}
}

func TestWriteJSONProto(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	if err := WriteJSON(&buf, durationpb.New(0)); err != nil {
		t.Fatalf("WriteJSON(durationpb(0)) failed: %v", err)
	}
	if got := strings.TrimSpace(buf.String()); got != `"0s"` {
		t.Errorf("WriteJSON(durationpb(0)) = %q, want %q", got, `"0s"`)
	}
}

func TestWriteJSONStruct(t *testing.T) {
	t.Parallel()

	var buf bytes.Buffer
	in := struct {
		ID string `json:"id"`
	}{ID: "inv-1"}
	if err := WriteJSON(&buf, in); err != nil {
		t.Fatalf("WriteJSON(%+v) failed: %v", in, err)
	}
	want := "{\n  \"id\": \"inv-1\"\n}\n"
	if diff := cmp.Diff(want, buf.String()); diff != "" {
		t.Errorf("WriteJSON(%+v) diff (-want +got):\n%s", in, diff)
	}
}

func TestStatsFormatTrace(t *testing.T) {
	t.Parallel()

	st := Stats{
		MaxBytes:  9500,
		MaxLines:  200,
		UsedBytes: 4120,
		UsedLines: 88,
		Truncated: false,
	}
	want := "[budget] total=9500B/200L used=4120B/88L (no truncation)"
	if got := st.FormatTrace(); got != want {
		t.Errorf("Stats.FormatTrace() = %q, want %q", got, want)
	}
}
