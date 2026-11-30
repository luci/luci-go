// Copyright 2019 The LUCI Authors.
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

package proto

import (
	"bytes"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/structpb"

	"go.chromium.org/luci/common/proto/internal/testingpb"
	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestFixFieldMasks(t *testing.T) {
	t.Parallel()

	ftt.Run("OK", t, func(t *ftt.Test) {
		cases := []struct {
			name     string
			body     string
			expected proto.Message
		}{
			{
				"no field mask",
				`{"id": "1"}`,
				&testingpb.Simple{Id: 1},
			},
			{
				"works with str",
				`{"fields": "id,someField"}`,
				&testingpb.Simple{Fields: &fieldmaskpb.FieldMask{Paths: []string{
					"id", "some_field",
				}}},
			},
			{
				"works with obj",
				`{"fields": {"paths": ["id", "someField"]}}`,
				&testingpb.Simple{Fields: &fieldmaskpb.FieldMask{Paths: []string{
					"id", "some_field",
				}}},
			},
			{
				"works with obj and snake case",
				`{"fields": {"paths": ["id", "some_field"]}}`,
				&testingpb.Simple{Fields: &fieldmaskpb.FieldMask{Paths: []string{
					"id", "some_field",
				}}},
			},
			{
				"JSONPB field names in the message itself",
				`{"otherSome": {"i": 1}, "customJSON": {"i": 2}, "otherFields": "id,someField"}`,
				&testingpb.Simple{
					OtherSome:     &testingpb.Some{I: 1},
					OtherSomeJson: &testingpb.Some{I: 2},
					OtherFields: &fieldmaskpb.FieldMask{Paths: []string{
						"id", "some_field",
					}},
				},
			},
			{
				"proto field names in the message itself",
				`{"other_some": {"i": 1}, "other_some_json": {"i": 2}, "other_fields": "id,someField"}`,
				&testingpb.Simple{
					OtherSome:     &testingpb.Some{I: 1},
					OtherSomeJson: &testingpb.Some{I: 2},
					OtherFields: &fieldmaskpb.FieldMask{Paths: []string{
						"id", "some_field",
					}},
				},
			},
			{
				"unknown field in the message itself",
				`{"this_field_isnt_defined": 1}`,
				&testingpb.Simple{},
			},
			{
				"structpb",
				`{"properties": {"foo": "bar"}}`,
				&testingpb.Props{
					Properties: &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"foo": {Kind: &structpb.Value_StringValue{StringValue: "bar"}},
						},
					},
				},
			},
			{
				"nested type",
				`{"msgs": [{"simple": {"fields": "id,someField"}}]}`,
				&testingpb.WithInner{
					Msgs: []*testingpb.WithInner_Inner{
						{
							Msg: &testingpb.WithInner_Inner_Simple{
								Simple: &testingpb.Simple{Fields: &fieldmaskpb.FieldMask{Paths: []string{
									"id", "some_field",
								}}},
							},
						},
					},
				},
			},
			{
				"unicode escaped key",
				`{"\u0066ields": "id,someField"}`,
				&testingpb.Simple{Fields: &fieldmaskpb.FieldMask{Paths: []string{
					"id", "some_field",
				}}},
			},
			{
				"null field mask",
				`{"fields": null, "id": "1"}`,
				&testingpb.Simple{Id: 1},
			},
			{
				"structpb with field mask string value",
				`{"properties": {"fields": "a,b"}}`,
				&testingpb.Props{
					Properties: &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"fields": {Kind: &structpb.Value_StringValue{StringValue: "a,b"}},
						},
					},
				},
			},
			{
				"large int64 number survives a rewrite",
				`{"fields": "id,someField", "id": 9007199254740993}`,
				&testingpb.Simple{
					Id: 9007199254740993,
					Fields: &fieldmaskpb.FieldMask{Paths: []string{
						"id", "some_field",
					}},
				},
			},
			{
				"repeated message with mask in some elements",
				`{"msgs": [{"simple": {"id": "1"}}, {"simple": {"fields": "id,someField"}}, {"simple": {}}]}`,
				&testingpb.WithInner{
					Msgs: []*testingpb.WithInner_Inner{
						{
							Msg: &testingpb.WithInner_Inner_Simple{
								Simple: &testingpb.Simple{Id: 1},
							},
						},
						{
							Msg: &testingpb.WithInner_Inner_Simple{
								Simple: &testingpb.Simple{Fields: &fieldmaskpb.FieldMask{Paths: []string{
									"id", "some_field",
								}}},
							},
						},
						{
							Msg: &testingpb.WithInner_Inner_Simple{
								Simple: &testingpb.Simple{},
							},
						},
					},
				},
			},
			{
				"unicode escaped key in nested message",
				`{"msgs": [{"simple": {"\u0066ields": "id,someField"}}]}`,
				&testingpb.WithInner{
					Msgs: []*testingpb.WithInner_Inner{
						{
							Msg: &testingpb.WithInner_Inner_Simple{
								Simple: &testingpb.Simple{Fields: &fieldmaskpb.FieldMask{Paths: []string{
									"id", "some_field",
								}}},
							},
						},
					},
				},
			},
		}

		for _, c := range cases {
			t.Run(c.name, func(t *ftt.Test) {
				clone := proto.Clone(c.expected)
				proto.Reset(clone)
				assert.NoErr(t, UnmarshalJSONWithNonStandardFieldMasks([]byte(c.body), clone))
				assert.That(t, clone, should.Match(c.expected))
			})
		}
	})

	ftt.Run("skip path returns the input bytes", t, func(t *ftt.Test) {
		body := []byte(`{"id": "1", "x": [1, 2, 3]}`)
		out, err := fixFieldMasksBeforeUnmarshal(body, reflect.TypeOf(testingpb.Simple{}))
		assert.NoErr(t, err)
		assert.Loosely(t, bytes.Equal(out, body), should.BeTrue)
	})

	ftt.Run("Fails", t, func(t *ftt.Test) {
		t.Run("quotes", func(t *ftt.Test) {
			assert.That(t, parseFieldMaskString("`a,b`,c"), should.Match([]string{"`a,b`", "c"}))
		})

		t.Run("two seps", func(t *ftt.Test) {
			assert.That(t, parseFieldMaskString("a,b,c"), should.Match([]string{"a", "b", "c"}))
		})
	})
}

func TestFixFieldMasksNoMemoryAmplification(t *testing.T) {
	// Do not mark t.Parallel() because runtime.ReadMemStats measures process-wide TotalAlloc.
	simpleType := reflect.TypeOf(testingpb.Simple{})
	// Warm the one-time reflection metadata cache before measuring per-request allocations.
	_ = getFieldTypeInfo(simpleType)

	measurePreprocess := func(body []byte) uint64 {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)

		_, err := fixFieldMasksBeforeUnmarshal(body, simpleType)
		assert.NoErr(t, err)

		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}

	ftt.Run("no amplification on large unknown arrays", t, func(t *ftt.Test) {
		t.Run("without field mask", func(t *ftt.Test) {
			body := largeFieldMaskBody(false)
			preprocessAlloc := measurePreprocess(body)
			assert.Loosely(t, preprocessAlloc, should.BeLessThan(uint64(1024)))
		})

		t.Run("with field mask", func(t *ftt.Test) {
			body := largeFieldMaskBody(true)
			preprocessAlloc := measurePreprocess(body)
			assert.Loosely(t, preprocessAlloc, should.BeLessThan(uint64(10*len(body))))
		})
	})
}

// largeFieldMaskBody returns a testingpb.Simple JSON request with a large
// unknown array field, optionally with a "fields" FieldMask.
func largeFieldMaskBody(withMask bool) []byte {
	var buf bytes.Buffer
	buf.WriteString(`{`)
	if withMask {
		buf.WriteString(`"fields":"id,someField",`)
	}
	buf.WriteString(`"x":[`)
	buf.WriteString(strings.Repeat("0,", 999999))
	buf.WriteString(`0]}`)
	return buf.Bytes()
}

func BenchmarkFixFieldMasks(b *testing.B) {
	simpleType := reflect.TypeOf(testingpb.Simple{})
	for _, bc := range []struct {
		name     string
		withMask bool
	}{
		{"without field mask", false},
		{"with field mask", true},
	} {
		body := largeFieldMaskBody(bc.withMask)
		b.Run(bc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(body)))
			for b.Loop() {
				if _, err := fixFieldMasksBeforeUnmarshal(body, simpleType); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
