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
	"encoding/json"
	"reflect"
	"sync"
	"unicode"

	jsonpbv1 "github.com/golang/protobuf/jsonpb"
	protov1 "github.com/golang/protobuf/proto"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/structpb"

	"go.chromium.org/luci/common/data/stringset"
)

var (
	fieldMaskType    = reflect.TypeOf((*fieldmaskpb.FieldMask)(nil))
	structType       = reflect.TypeOf((*structpb.Struct)(nil))
	protoMessageType = reflect.TypeOf((*protov1.Message)(nil)).Elem()
)

// UnmarshalJSONWithNonStandardFieldMasks unmarshals a JSONPB message that has
// google.protobuf.FieldMask inside that either uses non-standard field mask
// semantics (like paths that contains `*`) or uses non-standard object encoding
// (e.g. `"mask": {"paths": ["a", "b"]}` instead of `"mask": "a,b"`), or both.
//
// Such field masks are not supported by the standard JSONPB unmarshaller.
// If your message uses only standard field masks (i.e. only containing paths
// like `a.b.c` with not extra syntax, with the field mask serialized as a
// string), use the standard JSON unmarshaler from
// google.golang.org/protobuf/encoding/protojson package.
//
// Using non-standard field masks is discouraged. Deserializing them has
// significant performance overhead. This function is also more likely to break
// in the future (since it uses deprecated libraries under the hood).
//
// Giant name of this function is a hint that it should not be used.
func UnmarshalJSONWithNonStandardFieldMasks(buf []byte, msg proto.Message) error {
	v1 := protov1.MessageV1(msg)
	t := reflect.TypeOf(v1)
	if t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	buf, err := fixFieldMasksBeforeUnmarshal(buf, t)
	if err == nil {
		err = (&jsonpbv1.Unmarshaler{AllowUnknownFields: true}).Unmarshal(bytes.NewBuffer(buf), v1)
	}
	return err
}

// fixFieldMasksBeforeUnmarshal reads FieldMask fields from a JSON-encoded
// message, parses them as a string according to
// https://github.com/protocolbuffers/protobuf/blob/ec1a70913e5793a7d0a7b5fbf7e0e4f75409dd41/src/google/protobuf/field_mask.proto#L180
// and converts them to a JSON serialization format that Golang Protobuf v1
// library can unmarshal from.
//
// It is a workaround for https://github.com/golang/protobuf/issues/745.
//
// messageType must be a struct, not a struct pointer.
func fixFieldMasksBeforeUnmarshal(jsonMessage []byte, messageType reflect.Type) ([]byte, error) {
	out, _, err := fixMessageRaw(jsonMessage, messageType)
	return out, err
}

// mayContainFieldMask is a cheap pre-filter that reports whether raw might
// contain a key naming one of maskFieldNames.
//
// It is safe to skip a subtree when this returns false: jsonpb v1 matches
// object keys exactly against the proto name and the JSON name of each field,
// and both are in maskFieldNames. Field names only use [a-zA-Z0-9_], so the
// only way a key's raw bytes can differ from its decoded name is a \uXXXX
// escape (escapes like \/ or \" would decode to characters that can't appear
// in a field name).
//
// The \u check deliberately over-matches. Python json.dumps (with the default
// ensure_ascii=True) escapes all non-ASCII characters, and Go encoding/json
// escapes <, > and & as \u003c, \u003e and \u0026, so requests from those
// clients often take the slower path. That path is still much cheaper than a
// full generic decode, since subtrees that can't contain a FieldMask stay raw.
func mayContainFieldMask(raw []byte, maskFieldNames [][]byte) bool {
	if bytes.Contains(raw, []byte(`\u`)) {
		return true
	}
	for _, name := range maskFieldNames {
		if bytes.Contains(raw, name) {
			return true
		}
	}
	return false
}

// fixMessageRaw rewrites FieldMask values inside the JSON object raw, which
// encodes a message of type messageType (a struct, not a struct pointer).
//
// It returns (out, modified, err). modified is true if any FieldMask was
// rewritten. If modified is false, out is raw unchanged. Values it doesn't
// rewrite (including numbers) are kept as raw JSON bytes.
//
// Each nesting level re-scans its subtree in mayContainFieldMask, and on the
// slow path json.Unmarshal into json.RawMessage copies the subtree, so the
// cost is O(depth x size). That is fine for the shallow request messages this
// is used with.
func fixMessageRaw(raw json.RawMessage, messageType reflect.Type) (json.RawMessage, bool, error) {
	info := getFieldTypeInfo(messageType)
	if !info.hasFieldMask {
		return raw, false, nil
	}

	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) <= 2 || trimmed[0] != '{' {
		return raw, false, nil
	}
	if !mayContainFieldMask(trimmed, info.maskFieldNames) {
		return raw, false, nil
	}

	// Decode only top-level keys; nested values remain raw JSON bytes unless
	// their protobuf schema can contain a FieldMask.
	var msg map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &msg); err != nil {
		return nil, false, err
	}

	modified := false
	for name, val := range msg {
		typ := info.fields[name]
		if typ == nil {
			continue // no such field, leave untouched for AllowUnknownFields: true
		}
		valTrimmed := bytes.TrimSpace(val)
		if bytes.Equal(valTrimmed, []byte("null")) {
			continue
		}

		switch {
		case typ == fieldMaskType:
			if valTrimmed[0] == '"' {
				var s string
				if err := json.Unmarshal(valTrimmed, &s); err != nil {
					return nil, false, err
				}
				fixed, err := json.Marshal(convertFieldMask(s))
				if err != nil {
					return nil, false, err
				}
				msg[name] = fixed
				modified = true
			} else if valTrimmed[0] == '{' {
				fixed, ok, err := convertObjectFieldMaskRaw(valTrimmed)
				if err != nil {
					return nil, false, err
				}
				if ok {
					msg[name] = fixed
					modified = true
				}
			}

		case typ != structType && typ.Kind() == reflect.Ptr && typ.Implements(protoMessageType):
			updated, ok, err := fixMessageRaw(val, typ.Elem())
			if err != nil {
				return nil, false, err
			}
			if ok {
				msg[name] = updated
				modified = true
			}

		case typ.Kind() == reflect.Slice && typ.Elem().Kind() == reflect.Ptr && typ.Elem().Implements(protoMessageType):
			elemType := typ.Elem().Elem()
			elemInfo := getFieldTypeInfo(elemType)
			if !elemInfo.hasFieldMask || valTrimmed[0] != '[' || !mayContainFieldMask(valTrimmed, elemInfo.maskFieldNames) {
				continue
			}
			var arr []json.RawMessage
			if err := json.Unmarshal(valTrimmed, &arr); err != nil {
				return nil, false, err
			}
			sliceModified := false
			for i, el := range arr {
				updated, ok, err := fixMessageRaw(el, elemType)
				if err != nil {
					return nil, false, err
				}
				if ok {
					arr[i] = updated
					sliceModified = true
				}
			}
			if sliceModified {
				marshaledArr, err := json.Marshal(arr)
				if err != nil {
					return nil, false, err
				}
				msg[name] = marshaledArr
				modified = true
			}
		}
	}

	if !modified {
		return raw, false, nil
	}
	out, err := json.Marshal(msg)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

// convertFieldMask converts a FieldMask from a string according to
// https://github.com/protocolbuffers/protobuf/blob/ec1a70913e5793a7d0a7b5fbf7e0e4f75409dd41/src/google/protobuf/field_mask.proto#L180
// and converts them to a JSON object that Golang Protobuf library understands.
func convertFieldMask(s string) map[string]any {
	paths := parseFieldMaskString(s)
	for i := range paths {
		paths[i] = toSnakeCase(paths[i])
	}
	return map[string]any{
		"paths": paths,
	}
}

// convertObjectFieldMaskRaw takes a JSON map with a field mask proto (i.e.
// `{"paths": [...]}`) and returns new JSON bytes with the paths converted to
// snake case, plus modified=true. If there is nothing to convert, it returns
// raw unchanged and modified=false.
//
// It ignores any extra keys or any type mismatches: all these errors will be
// dealt with when trying to deserialize the resulting JSON for real.
func convertObjectFieldMaskRaw(raw []byte) (json.RawMessage, bool, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, false, err
	}
	rawPaths, ok := m["paths"]
	if !ok {
		return raw, false, nil
	}
	var slice []json.RawMessage
	if err := json.Unmarshal(rawPaths, &slice); err != nil || len(slice) == 0 {
		return raw, false, nil
	}
	fixed := make([]string, len(slice))
	for i, el := range slice {
		var p string
		if err := json.Unmarshal(el, &p); err != nil {
			return raw, false, nil
		}
		fixed[i] = toSnakeCase(p)
	}
	marshaledPaths, err := json.Marshal(fixed)
	if err != nil {
		return nil, false, err
	}
	m["paths"] = marshaledPaths
	out, err := json.Marshal(m)
	if err != nil {
		return nil, false, err
	}
	return out, true, nil
}

func toSnakeCase(s string) string {
	buf := &bytes.Buffer{}
	buf.Grow(len(s) + 5) // accounts for 5 underscores
	for _, c := range s {
		if unicode.IsUpper(c) {
			buf.WriteString("_")
			buf.WriteRune(unicode.ToLower(c))
		} else {
			buf.WriteRune(c)
		}
	}
	return buf.String()
}

// parseFieldMaskString parses a google.protobuf.FieldMask string according to
// https://github.com/protocolbuffers/protobuf/blob/ec1a70913e5793a7d0a7b5fbf7e0e4f75409dd41/src/google/protobuf/field_mask.proto#L180
// Does not convert JSON names (e.g. fooBar) to original names (e.g. foo_bar).
func parseFieldMaskString(s string) (paths []string) {
	inQuote := false
	var seps []int
	for i, c := range s {
		switch {
		case c == '`':
			inQuote = !inQuote

		case inQuote:
			continue

		case c == ',':
			seps = append(seps, i)
		}
	}

	if len(seps) == 0 {
		return []string{s}
	}

	paths = make([]string, 0, len(seps)+1)
	for i := range seps {
		start := 0
		if i > 0 {
			start = seps[i-1] + 1
		}
		paths = append(paths, s[start:seps[i]])
	}
	paths = append(paths, s[seps[len(seps)-1]+1:])
	return paths
}

// fieldTypeInfo is cached per message struct type.
type fieldTypeInfo struct {
	// fields maps the proto name and the JSON name of each direct field
	// (including oneof fields) to its Go type.
	fields map[string]reflect.Type
	// hasFieldMask is true if a google.protobuf.FieldMask is reachable from
	// this message through singular or repeated message fields. Map fields and
	// google.protobuf.Struct are not traversed.
	hasFieldMask bool
	// maskFieldNames is the union of the proto and JSON names of every
	// reachable FieldMask field, pre-converted to []byte to avoid per-request
	// allocations in bytes.Contains. Its order follows map iteration, so it is
	// not deterministic; callers only use it for membership checks.
	maskFieldNames [][]byte
}

// fieldTypeCache caches reflection and FieldMask reachability metadata per
// protobuf message struct type so per-request preprocessing avoids reflection.
var fieldTypeCache struct {
	sync.RWMutex
	// rawFields maps a message struct type to its direct fields (proto and JSON
	// names -> Go reflect.Type). Shared across getFieldTypeInfo BFS runs so
	// common sub-messages are only reflected once.
	rawFields map[reflect.Type]map[string]reflect.Type
	// info maps a message struct type to its full direct-field and transitive
	// FieldMask reachability metadata.
	info map[reflect.Type]*fieldTypeInfo
}

func init() {
	fieldTypeCache.rawFields = map[reflect.Type]map[string]reflect.Type{}
	fieldTypeCache.info = map[reflect.Type]*fieldTypeInfo{}
}

// getRawFieldsLocked returns a map from each accepted JSON key name (both the
// proto snake_case name and camelCase JSON name) of message struct t to its Go
// reflect.Type, including oneof variants.
//
// Caller must hold fieldTypeCache.Lock().
func getRawFieldsLocked(t reflect.Type) map[string]reflect.Type {
	if ret, ok := fieldTypeCache.rawFields[t]; ok {
		return ret
	}

	ret := map[string]reflect.Type{}
	if t.Kind() != reflect.Struct {
		// Defensive guard: t.NumField() panics on non-struct types.
		fieldTypeCache.rawFields[t] = ret
		return ret
	}

	addFieldType := func(p *protov1.Properties, fieldType reflect.Type) {
		ret[p.OrigName] = fieldType
		if p.JSONName != "" {
			// it set only for fields where the JSON name is different.
			ret[p.JSONName] = fieldType
		}
	}

	n := t.NumField()
	fields := make(map[string]reflect.StructField, n)
	for i := range n {
		f := t.Field(i)
		fields[f.Name] = f
	}
	props := protov1.GetProperties(t)
	for _, p := range props.Prop {
		addFieldType(p, fields[p.Name].Type)
	}

	// Each oneof variant is a pointer to a generated 1-field wrapper struct,
	// so Elem().Field(0).Type extracts the underlying field's Go type.
	for _, of := range props.OneofTypes {
		addFieldType(of.Prop, of.Type.Elem().Field(0).Type)
	}

	fieldTypeCache.rawFields[t] = ret
	return ret
}

// getFieldTypeInfo returns cached direct-field and transitive FieldMask
// reachability metadata for message struct type t.
//
// On a cache miss, it runs a BFS over singular and repeated sub-message fields
// (skipping google.protobuf.Struct and map fields) to determine whether any
// google.protobuf.FieldMask is reachable and to collect all reachable FieldMask
// field names.
func getFieldTypeInfo(t reflect.Type) *fieldTypeInfo {
	fieldTypeCache.RLock()
	ret, ok := fieldTypeCache.info[t]
	fieldTypeCache.RUnlock()
	if ok {
		return ret
	}

	fieldTypeCache.Lock()
	defer fieldTypeCache.Unlock()

	if ret, ok = fieldTypeCache.info[t]; ok {
		return ret
	}

	directFields := getRawFieldsLocked(t)
	visited := map[reflect.Type]bool{t: true}
	queue := []reflect.Type{t}
	seenNames := stringset.New(0)
	var maskFieldNames [][]byte
	hasFieldMask := false

	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]

		for name, ft := range getRawFieldsLocked(curr) {
			if ft == nil {
				continue
			}
			switch {
			case ft == fieldMaskType:
				hasFieldMask = true
				if seenNames.Add(name) {
					maskFieldNames = append(maskFieldNames, []byte(name))
				}
			case ft != structType && ft.Kind() == reflect.Ptr && ft.Implements(protoMessageType):
				elem := ft.Elem()
				if !visited[elem] {
					visited[elem] = true
					queue = append(queue, elem)
				}
			case ft.Kind() == reflect.Slice && ft.Elem().Kind() == reflect.Ptr && ft.Elem().Implements(protoMessageType):
				elem := ft.Elem().Elem()
				if !visited[elem] {
					visited[elem] = true
					queue = append(queue, elem)
				}
			}
		}
	}

	ret = &fieldTypeInfo{
		fields:         directFields,
		hasFieldMask:   hasFieldMask,
		maskFieldNames: maskFieldNames,
	}
	fieldTypeCache.info[t] = ret
	return ret
}
