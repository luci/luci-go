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

package bundler

import (
	"bytes"
	"testing"
	"time"

	"go.chromium.org/luci/common/data/recordio"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/logdog/api/logpb"
	"go.chromium.org/luci/logdog/client/butler/internal/chunkstream"
)

func dgram(d ...byte) []byte {
	buf := bytes.Buffer{}
	recordio.WriteFrame(&buf, d)
	return buf.Bytes()
}

func spread(ts time.Time, inc time.Duration, size int, d []byte) ([]chunkstream.Chunk, time.Duration) {
	if len(d) == 0 {
		return nil, 0
	}
	if size == 0 {
		size = len(d)
	}

	result := make([]chunkstream.Chunk, 0, (len(d)/size)+1)
	offset := time.Duration(0)
	for len(d) > 0 {
		if size > len(d) {
			size = len(d)
		}
		result = append(result, data(ts.Add(offset), d[:size]...))
		d = d[size:]
		offset += inc
	}
	return result, offset
}

func TestDatagramParser(t *testing.T) {
	setup := func() (*parserTestStream, *datagramParser, *constraints) {
		s := &parserTestStream{
			now:         time.Date(2015, 1, 1, 0, 0, 0, 0, time.UTC),
			prefixIndex: 1337,
		}
		p := &datagramParser{
			baseParser: s.base(),
			maxSize:    64,
		}
		c := &constraints{
			limit: 32,
		}
		return s, p, c
	}

	t.Run(`Loaded with {<2>, 0xca, 0xfe}, {<0>, }, {<5>, 0xd0, 0x65, 0x10, 0xbb, 0x12}`, func(t *testing.T) {
		setupLoaded := func() (*parserTestStream, *datagramParser, *constraints) {
			s, p, c := setup()
			now := s.now
			for _, b := range [][]byte{
				{0xca, 0xfe},
				{},
				{0xd0, 0x65, 0x10, 0xbb, 0x12},
			} {
				chunks, offset := spread(now, time.Second, 2, dgram(b...))
				p.Append(chunks...)
				now = now.Add(offset)
			}
			return s, p, c
		}

		t.Run(`Yields the 3 datagrams as individual LogEntry.`, func(t *testing.T) {
			s, p, c := setupLoaded()
			le, err := p.nextEntry(c)
			assert.Loosely(t, err, should.BeNil)
			shouldMatchLogEntry(t, le, s.le(0, logpb.Datagram{
				Data: []byte{0xca, 0xfe},
			}))

			le, err = p.nextEntry(c)
			assert.Loosely(t, err, should.BeNil)
			shouldMatchLogEntry(t, le, s.add(2*time.Second).le(1, logpb.Datagram{}))

			le, err = p.nextEntry(c)
			assert.Loosely(t, err, should.BeNil)
			shouldMatchLogEntry(t, le, s.add(time.Second).le(2, logpb.Datagram{
				Data: []byte{0xd0, 0x65, 0x10, 0xbb, 0x12},
			}))
		})

		t.Run(`With a limit of 2`, func(t *testing.T) {
			t.Run(`When not truncating, only yields the first two datagrams.`, func(t *testing.T) {
				s, p, c := setupLoaded()
				c.limit = 2

				le, err := p.nextEntry(c)
				assert.Loosely(t, err, should.BeNil)
				shouldMatchLogEntry(t, le, s.le(0, logpb.Datagram{
					Data: []byte{0xca, 0xfe},
				}))

				le, err = p.nextEntry(c)
				assert.Loosely(t, err, should.BeNil)
				shouldMatchLogEntry(t, le, s.add(2*time.Second).le(1, logpb.Datagram{}))

				le, err = p.nextEntry(c)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, le, should.BeNil)
			})

			t.Run(`When truncating, yields all three, the last as partial.`, func(t *testing.T) {
				s, p, c := setupLoaded()
				c.limit = 2
				c.allowSplit = true

				le, err := p.nextEntry(c)
				assert.Loosely(t, err, should.BeNil)
				shouldMatchLogEntry(t, le, s.le(0, logpb.Datagram{
					Data: []byte{0xca, 0xfe},
				}))

				le, err = p.nextEntry(c)
				assert.Loosely(t, err, should.BeNil)
				shouldMatchLogEntry(t, le, s.add(2*time.Second).le(1, logpb.Datagram{}))

				le, err = p.nextEntry(c)
				assert.Loosely(t, err, should.BeNil)
				shouldMatchLogEntry(t, le, s.add(time.Second).le(2, logpb.Datagram{
					Data: []byte{0xd0, 0x65},
					Partial: &logpb.Datagram_Partial{
						Size:  5,
						Index: 0,
					},
				}))

				le, err = p.nextEntry(c)
				assert.Loosely(t, err, should.BeNil)
				shouldMatchLogEntry(t, le, s.add(time.Second).le(2, logpb.Datagram{
					Data: []byte{0x10, 0xbb},
					Partial: &logpb.Datagram_Partial{
						Size:  5,
						Index: 1,
					},
				}))

				le, err = p.nextEntry(c)
				assert.Loosely(t, err, should.BeNil)
				shouldMatchLogEntry(t, le, s.add(time.Second).le(2, logpb.Datagram{
					Data: []byte{0x12},
					Partial: &logpb.Datagram_Partial{
						Size:  5,
						Index: 2,
						Last:  true,
					},
				}))

				le, err = p.nextEntry(c)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, le, should.BeNil)
			})
		})
	})

	t.Run(`Datagram [<1>, 0xFF]`, func(t *testing.T) {
		t.Run(`Returns nothing when the data is only partially available.`, func(t *testing.T) {
			s, p, c := setup()
			p.Append(data(s.now, 0x01))
			c.limit = 1
			c.allowSplit = true

			le, err := p.nextEntry(c)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, le, should.BeNil)
		})
	})

	t.Run(`A datagram with a incomplete size header {0x80, 0x80}`, func(t *testing.T) {
		t.Run(`Returns no log entries.`, func(t *testing.T) {
			s, p, c := setup()
			p.Append(data(s.now, 0x80, 0x80))

			le, err := p.nextEntry(c)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, le, should.BeNil)
		})
	})

	t.Run(`A datagram that is larger than the maximum size`, func(t *testing.T) {
		t.Run(`Returns no log entries.`, func(t *testing.T) {
			s, p, c := setup()
			p.Append(data(s.now, 0x80, 0x80, 0x01))

			_, err := p.nextEntry(c)
			assert.Loosely(t, err, should.Equal(recordio.ErrFrameTooLarge))
		})
	})
}
