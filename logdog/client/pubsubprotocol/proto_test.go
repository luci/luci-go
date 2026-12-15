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

package pubsubprotocol

import (
	"bytes"
	"io"
	"testing"

	"google.golang.org/protobuf/proto"

	"go.chromium.org/luci/common/data/recordio"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/logdog/api/logpb"
)

func read(ir io.Reader) (*Reader, error) {
	r := Reader{}
	if err := r.Read(ir); err != nil {
		return nil, err
	}
	return &r, nil
}

func TestReader(t *testing.T) {
	type readerFixture struct {
		r          Reader
		buf        bytes.Buffer
		writeFrame func([]byte) error
		push       func(proto.Message)
		md         logpb.ButlerMetadata
		bundle     logpb.ButlerLogBundle
	}

	setup := func() *readerFixture {
		f := &readerFixture{
			// Test case templates.
			md: logpb.ButlerMetadata{
				Type:         logpb.ButlerMetadata_ButlerLogBundle,
				ProtoVersion: logpb.Version,
			},
		}
		fw := recordio.NewWriter(&f.buf)

		f.writeFrame = func(data []byte) error {
			if _, err := fw.Write(data); err != nil {
				return err
			}
			if err := fw.Flush(); err != nil {
				return err
			}
			return nil
		}

		f.push = func(m proto.Message) {
			data, err := proto.Marshal(m)
			if err != nil {
				panic(err)
			}
			if err := f.writeFrame(data); err != nil {
				panic(err)
			}
		}
		return f
	}

	t.Run(`Can read a ButlerLogBundle entry.`, func(t *testing.T) {
		f := setup()
		f.push(&f.md)
		f.push(&f.bundle)

		assert.Loosely(t, f.r.Read(&f.buf), should.BeNil)
		assert.Loosely(t, f.r.Bundle, should.NotBeNil)
	})

	t.Run(`Will fail to Read an unknown type.`, func(t *testing.T) {
		f := setup()
		// Assert that we are testing an unknown type.
		unknownType := logpb.ButlerMetadata_ContentType(-1)
		assert.Loosely(t, logpb.ButlerMetadata_ContentType_name[int32(unknownType)], should.BeEmpty)

		f.md.Type = unknownType
		f.push(&f.md)

		err := f.r.Read(&f.buf)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err, should.ErrLike("unknown data type"))
	})

	t.Run(`Will not decode contents if an unknown protocol version is identified.`, func(t *testing.T) {
		f := setup()
		// Assert that we are testing an unknown type.
		f.md.ProtoVersion = "DEFINITELY NOT VALID"
		f.push(&f.md)
		f.push(&f.bundle)

		assert.Loosely(t, f.r.Read(&f.buf), should.BeNil)
		assert.Loosely(t, f.r.Bundle, should.BeNil)
	})

	t.Run(`Will fail to read junk metadata.`, func(t *testing.T) {
		f := setup()
		assert.Loosely(t, f.writeFrame([]byte{0xd0, 0x6f, 0x00, 0xd5}), should.BeNil)

		err := f.r.Read(&f.buf)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err, should.ErrLike("failed to unmarshal Metadata frame"))
	})

	t.Run(`With a proper Metadata frame`, func(t *testing.T) {
		t.Run(`Will fail if the bundle data is junk.`, func(t *testing.T) {
			f := setup()
			f.push(&f.md)
			assert.Loosely(t, f.writeFrame([]byte{0xd0, 0x6f, 0x00, 0xd5}), should.BeNil)

			err := f.r.Read(&f.buf)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, err, should.ErrLike("failed to unmarshal Bundle frame"))
		})
	})

	t.Run(`With a proper compressed Metadata frame`, func(t *testing.T) {
		setupCompressed := func() *readerFixture {
			f := setup()
			f.md.Compression = logpb.ButlerMetadata_ZLIB
			f.push(&f.md)
			return f
		}

		t.Run(`Will fail if the data frame is missing.`, func(t *testing.T) {
			f := setupCompressed()
			err := f.r.Read(&f.buf)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, err, should.ErrLike("failed to read Bundle data"))
		})

		t.Run(`Will fail if there is junk compressed data.`, func(t *testing.T) {
			f := setupCompressed()
			assert.Loosely(t, f.writeFrame(bytes.Repeat([]byte{0x55, 0xAA}, 16)), should.BeNil)

			err := f.r.Read(&f.buf)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, err, should.ErrLike("failed to initialize zlib reader"))
		})
	})

	t.Run(`Will refuse to read a frame larger than our maximum size.`, func(t *testing.T) {
		f := setup()
		f.r.maxSize = 16
		assert.Loosely(t, f.writeFrame(bytes.Repeat([]byte{0x55}, 17)), should.BeNil)

		err := f.r.Read(&f.buf)
		assert.Loosely(t, err, should.Equal(recordio.ErrFrameTooLarge))
	})

	t.Run(`Will refuse to read a compressed protobuf larger than our maximum size.`, func(t *testing.T) {
		f := setup()
		// We are crafting this data such that its compressed (frame) size is
		// below our threshold (16), but its decompressed size exceeds it. Repeated
		// bytes compress very well :)
		//
		// Note: Go 1.27's compress/flate fast encoder emits a 77-byte stored block
		// for 64-byte inputs, whereas >= 128 repeated bytes compress to 12 bytes
		// on both Go 1.26 and Go 1.27.
		//
		// Because the frame is smaller than our threshold, our FrameReader will
		// not outright reject the frame. However, the data is still larger than
		// we're allowed, and we must reject it.
		f.r.maxSize = 16
		w := Writer{
			Compress:          true,
			CompressThreshold: 0,
		}
		assert.Loosely(t, w.writeData(recordio.NewWriter(&f.buf), logpb.ButlerMetadata_ButlerLogBundle,
			bytes.Repeat([]byte{0x55}, 128)), should.BeNil)

		err := f.r.Read(&f.buf)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err, should.ErrLike("limit exceeded"))
	})
}

func TestWriter(t *testing.T) {
	setup := func() (*bytes.Buffer, *Writer, *logpb.ButlerLogBundle) {
		return &bytes.Buffer{},
			&Writer{
				Compress:          true,
				CompressThreshold: 64,
			},
			&logpb.ButlerLogBundle{
				Entries: []*logpb.ButlerLogBundle_Entry{
					{},
				},
			}
	}

	t.Run(`Will not compress if below the compression threshold.`, func(t *testing.T) {
		buf, w, bundle := setup()
		assert.Loosely(t, w.Write(buf, bundle), should.BeNil)

		r, err := read(buf)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, r.Metadata.Compression, should.Equal(logpb.ButlerMetadata_NONE))
		assert.Loosely(t, r.Metadata.ProtoVersion, should.Equal(logpb.Version))
	})

	t.Run(`Will not write data larger than the maximum bundle size.`, func(t *testing.T) {
		buf, w, bundle := setup()
		w.maxSize = 16
		bundle.Secret = bytes.Repeat([]byte{'A'}, 17)
		err := w.Write(buf, bundle)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err, should.ErrLike("exceeds soft cap"))
	})

	t.Run(`Will compress data >= the threshold.`, func(t *testing.T) {
		buf, w, bundle := setup()
		bundle.Secret = bytes.Repeat([]byte{'A'}, 64)
		assert.Loosely(t, w.Write(buf, bundle), should.BeNil)

		r, err := read(buf)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, r.Metadata.Compression, should.Equal(logpb.ButlerMetadata_ZLIB))
		assert.Loosely(t, r.Metadata.ProtoVersion, should.Equal(logpb.Version))

		t.Run(`And can be reused.`, func(t *testing.T) {
			assert.Loosely(t, w.Write(buf, bundle), should.BeNil)

			r, err := read(buf)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, r.Metadata.Compression, should.Equal(logpb.ButlerMetadata_ZLIB))
			assert.Loosely(t, r.Metadata.ProtoVersion, should.Equal(logpb.Version))
		})
	})
}
