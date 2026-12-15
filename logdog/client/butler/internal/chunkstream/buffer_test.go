// Copyright 2015 The LUCI Authors.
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

package chunkstream

import (
	"fmt"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestBuffer(t *testing.T) {
	t.Run(`Has a length of zero.`, func(t *testing.T) {
		b := Buffer{}
		assert.Loosely(t, b.Len(), should.BeZero)
	})

	t.Run(`Has a FirstChunk of nil.`, func(t *testing.T) {
		b := Buffer{}
		assert.Loosely(t, b.FirstChunk(), should.BeNil)
	})

	t.Run(`Will panic if more than zero bytes are consumed.`, func(t *testing.T) {
		b := Buffer{}
		assert.Loosely(t, func() { b.Consume(1) }, should.Panic)
	})

	t.Run(`When Appending an empty chunk`, func(t *testing.T) {
		setup := func() (*Buffer, *testChunk) {
			b := &Buffer{}
			c := tc()
			b.Append(c)
			return b, c
		}

		t.Run(`Has a FirstChunk of nil.`, func(t *testing.T) {
			b, _ := setup()
			assert.Loosely(t, b.FirstChunk(), should.BeNil)
		})

		t.Run(`The Chunk is released.`, func(t *testing.T) {
			_, c := setup()
			assert.Loosely(t, c.released, should.BeTrue)
		})
	})

	makeChunks := func(spec [][]byte) []*testChunk {
		chunks := make([]*testChunk, len(spec))
		for i, d := range spec {
			chunks[i] = tc(d...)
		}
		return chunks
	}

	for _, spec := range [][][]byte{
		{},
		{{}},
		{{0, 1, 2}, {}, {3, 4, 5}},
	} {
		t.Run(fmt.Sprintf(`With chunks %v, can append.`, makeChunks(spec)), func(t *testing.T) {
			setup := func(t *testing.T) (*Buffer, []*testChunk, int64, []byte) {
				t.Helper()
				b := &Buffer{}
				chunks := makeChunks(spec)
				size := int64(0)
				coalesced := []byte(nil)
				for _, c := range chunks {
					b.Append(c)
					coalesced = append(coalesced, c.Bytes()...)
					size += int64(c.Len())
					assert.Loosely(t, b.Len(), should.Equal(size))
				}
				assert.Loosely(t, b.Bytes(), should.Match(coalesced))
				return b, chunks, size, coalesced
			}

			t.Run(`Can consume chunk-at-a-time.`, func(t *testing.T) {
				b, chunks, size, _ := setup(t)
				for i, c := range chunks {
					if c.Len() > 0 {
						assert.Loosely(t, b.FirstChunk(), should.Equal(chunks[i]))
					}
					assert.Loosely(t, b.Len(), should.Equal(size))
					b.Consume(int64(c.Len()))
					size -= int64(c.Len())
				}
				assert.Loosely(t, b.Len(), should.BeZero)

				t.Run(`All chunks are released.`, func(t *testing.T) {
					for _, c := range chunks {
						assert.Loosely(t, c.released, should.BeTrue)
					}
				})
			})

			t.Run(`Can consume byte-at-a-time.`, func(t *testing.T) {
				b, chunks, size, coalesced := setup(t)
				for i := range size {
					assert.Loosely(t, b.Len(), should.Equal((size - i)))
					assert.Loosely(t, b.Bytes(), should.Match(coalesced[i:]))
					b.Consume(1)
				}
				assert.Loosely(t, b.Len(), should.BeZero)

				t.Run(`All chunks are released.`, func(t *testing.T) {
					for _, c := range chunks {
						assert.Loosely(t, c.released, should.BeTrue)
					}
				})
			})

			t.Run(`Can consume two bytes at a time.`, func(t *testing.T) {
				b, chunks, size, coalesced := setup(t)
				for i := int64(0); i < size; i += 2 {
					// Final byte(s), make sure we don't over-consume.
					if b.Len() < 2 {
						i = b.Len()
					}

					assert.Loosely(t, b.Len(), should.Equal((size - i)))
					assert.Loosely(t, b.Bytes(), should.Match(coalesced[i:]))
					b.Consume(2)
				}
				assert.Loosely(t, b.Len(), should.BeZero)

				t.Run(`All chunks are released.`, func(t *testing.T) {
					for _, c := range chunks {
						assert.Loosely(t, c.released, should.BeTrue)
					}
				})
			})

			t.Run(`Can consume all at once.`, func(t *testing.T) {
				b, chunks, size, _ := setup(t)
				b.Consume(size)
				assert.Loosely(t, b.Len(), should.BeZero)

				t.Run(`All chunks are released.`, func(t *testing.T) {
					for _, c := range chunks {
						assert.Loosely(t, c.released, should.BeTrue)
					}
				})
			})
		})
	}
}
