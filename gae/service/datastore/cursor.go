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

package datastore

import (
	"context"
	"encoding/base64"
	"fmt"

	"google.golang.org/protobuf/proto"

	mc "go.chromium.org/luci/gae/service/datastore/internal/protos/multicursor"
)

const (
	// maxCursorLen is the maximum allowed byte length of a serialized cursor.
	//
	// BUG(b/598700771) - Bring this down to 32KB.
	maxCursorLen = 256 * 1024

	// maxMultiCursors is the maximum number of sub-cursors allowed in a
	// multi-cursor.
	//
	// BUG(b/598700771) - Bring this down to 1024.
	maxMultiCursors = 4096
)

// Cursor is a high-level cursor from QueryIter[V]. This may be comprised of
// one or more RawCursors, corresponding to the underlying queries.
type Cursor []RawCursor

func decodeBase64(s string) ([]byte, error) {
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	if b, err := base64.URLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.StdEncoding.DecodeString(s)
}

// String encodes the cursor into a form that can be passed back to the RPC
// caller and later decoded with [DecodeCursor].
func (c Cursor) String() string {
	if c == nil {
		panic("cannot serialize nil Cursor")
	}

	// TODO: Encrypt this.

	// If Cursor only contains one RawCursor, return it directly. Our DecodeCursor
	// routine can decode either single or multi-cursor as appropriate, but older
	// versions of the code can *only* decode RawCursors.
	if len(c) == 1 {
		return c[0].String()
	}

	encoded := make([]string, len(c))
	for i, raw := range c {
		if raw != nil {
			encoded[i] = raw.String()
		}
	}
	bytes, _ := proto.Marshal(&mc.Cursors{
		Cursors:     encoded,
		MagicNumber: multiCursorMagic,
		Version:     multiCursorVersion,
	})
	return base64.RawURLEncoding.EncodeToString(bytes)
}

// unmarshalMultiCursor decodes s as a multi-cursor proto if it fits within
// maxCursorLen and carries multiCursorMagic.
func unmarshalMultiCursor(s string) (*mc.Cursors, bool) {
	if len(s) > maxCursorLen {
		return nil, false
	}
	cursBuf, err := decodeBase64(s)
	if err != nil {
		return nil, false
	}
	var curs mc.Cursors
	if err := proto.Unmarshal(cursBuf, &curs); err != nil || curs.GetMagicNumber() != multiCursorMagic {
		return nil, false
	}
	return &curs, true
}

// DecodeCursor converts a string returned by a Cursor into a Cursor instance.
// It will return an error if the supplied string is not valid, or could not
// be decoded by the implementation.
func DecodeCursor(ctx context.Context, s string) (Cursor, error) {
	if len(s) > maxCursorLen {
		return nil, fmt.Errorf("cursor is too long (%d bytes, max %d)", len(s), maxCursorLen)
	}

	// TODO: Decrypt this.
	if curs, ok := unmarshalMultiCursor(s); ok {
		// This is a multi cursor.
		if curs.Version != multiCursorVersion {
			return nil, fmt.Errorf(
				"Cursor version mismatch. Need %v, got %v", multiCursorVersion, curs.Version)
		}
		if len(curs.Cursors) > maxMultiCursors {
			return nil, fmt.Errorf(
				"too many sub-cursors (%d, max %d)", len(curs.Cursors), maxMultiCursors)
		}

		rawIface := Raw(ctx)

		decodedCursors := make(Cursor, len(curs.Cursors))
		for i, cursor := range curs.Cursors {
			if cursor == "" {
				continue
			}
			decoded, err := rawIface.DecodeCursor(cursor)
			if err != nil {
				return nil, fmt.Errorf("decoding sub-cursor %d: %w", i, err)
			}
			decodedCursors[i] = decoded
		}
		return decodedCursors, nil
	}

	// Cannot be a multiCursor - fall back to raw for now.
	single, err := Raw(ctx).DecodeCursor(s)
	if err != nil {
		return nil, err
	}
	return Cursor{single}, nil
}
