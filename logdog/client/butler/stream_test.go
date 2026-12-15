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

package butler

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/logdog/api/logpb"
	"go.chromium.org/luci/logdog/client/butler/bundler"
)

type testBundlerStream struct {
	closed   bool
	appended []byte
	ts       []time.Time
	err      error

	data []*testBundlerData
}

func (bs *testBundlerStream) LeaseData() bundler.Data {
	d := &testBundlerData{
		value: make([]byte, 128),
	}
	bs.data = append(bs.data, d)
	return d
}

func (bs *testBundlerStream) Append(d bundler.Data) error {
	if bs.err != nil {
		return bs.err
	}

	tbd := d.(*testBundlerData)
	bs.appended = append(bs.appended, tbd.value...)
	bs.ts = append(bs.ts, d.Timestamp())
	tbd.Release()
	return nil
}

func (bs *testBundlerStream) Close() {
	if bs.closed {
		panic("double close")
	}
	bs.closed = true
}

func (bs *testBundlerStream) allReleased() bool {
	for _, d := range bs.data {
		if !d.released {
			return false
		}
	}
	return true
}

func (bs *testBundlerStream) closedAndReleased() bool {
	return (bs.allReleased() && bs.closed)
}

type testBundlerData struct {
	value    []byte
	ts       time.Time
	bound    bool
	released bool
}

func (d *testBundlerData) Release() {
	if d.released {
		panic("double release")
	}
	d.released = true
}

func (d *testBundlerData) Bytes() []byte {
	return d.value
}

func (d *testBundlerData) Bind(c int, ts time.Time) bundler.Data {
	d.ts = ts
	d.value = d.value[:c]
	d.bound = true
	return d
}

func (d *testBundlerData) Timestamp() time.Time {
	if !d.bound {
		panic("not bound, no timestamp")
	}
	return d.ts
}

type testReadCloser struct {
	data   []byte
	err    error
	closed bool
}

func (rc *testReadCloser) Read(b []byte) (int, error) {
	if len(b) < len(rc.data) {
		panic("test data too large")
	}
	if rc.closed {
		return 0, io.EOF
	}
	return copy(b, rc.data), rc.err
}

func (rc *testReadCloser) Close() error {
	if rc.closed {
		panic("double close")
	}
	rc.closed = true
	return rc.err
}

func TestStream(t *testing.T) {
	setup := func() (testclock.TestClock, *testBundlerStream, *testReadCloser, *stream) {
		c, tc := testclock.UseTime(context.Background(), testclock.TestTimeUTC)
		bs := &testBundlerStream{}
		rc := &testReadCloser{}

		s := &stream{
			log: logging.Get(c),
			now: clock.Get(c).Now,
			r:   rc,
			c:   rc,
			bs:  bs,
		}
		return tc, bs, rc, s
	}

	t.Run(`Will read chunks until EOF.`, func(t *testing.T) {
		tc, bs, rc, s := setup()
		rc.data = []byte("foo")
		assert.Loosely(t, s.readChunk(), should.BeTrue)

		rc.data = []byte(nil)
		assert.Loosely(t, s.readChunk(), should.BeTrue)

		tc.Add(time.Second)
		rc.data = []byte("bar")
		assert.Loosely(t, s.readChunk(), should.BeTrue)

		s.closeStream()
		assert.Loosely(t, s.readChunk(), should.BeFalse)
		assert.Loosely(t, bs.appended, should.Match([]byte("foobar")))
		assert.Loosely(t, bs.ts, should.Match([]time.Time{testclock.TestTimeUTC, testclock.TestTimeUTC.Add(time.Second)}))
		assert.Loosely(t, bs.closedAndReleased(), should.BeTrue)
	})

	t.Run(`Will NOT release Data on Append error.`, func(t *testing.T) {
		_, bs, rc, s := setup()
		bs.err = errors.New("test error")
		rc.data = []byte("bar")
		assert.Loosely(t, s.readChunk(), should.BeFalse)

		s.closeStream()
		assert.Loosely(t, bs.closed, should.BeTrue)
		assert.Loosely(t, bs.allReleased(), should.BeFalse)
	})

	t.Run(`Will halt if a stream error is encountered.`, func(t *testing.T) {
		_, bs, rc, s := setup()
		rc.data = []byte("foo")
		rc.err = errors.New("test error")
		assert.Loosely(t, s.readChunk(), should.BeFalse)

		s.closeStream()
		assert.Loosely(t, bs.appended, should.Match([]byte("foo")))
		assert.Loosely(t, bs.closedAndReleased(), should.BeTrue)
	})

	t.Run(`Will close Bundler Stream even if Closer returns an error.`, func(t *testing.T) {
		_, bs, rc, s := setup()
		rc.err = errors.New("test error")
		s.closeStream()
		assert.Loosely(t, bs.closedAndReleased(), should.BeTrue)
	})

	t.Run(`Will truncate stream when it exceeds maxStreamBytes.`, func(t *testing.T) {
		runStream := func(t *testing.T, tc testclock.TestClock, rc *testReadCloser, s *stream) {
			t.Helper()
			rc.data = []byte(strings.Repeat("a", 128))
			assert.Loosely(t, s.readChunk(), should.BeTrue)

			tc.Add(time.Second)
			assert.Loosely(t, s.readChunk(), should.BeTrue)

			assert.Loosely(t, s.totalSize, should.Equal(256))
			// This read should trigger truncation.
			assert.Loosely(t, s.readChunk(), should.BeTrue)
			// This chunk also gets truncated.
			assert.Loosely(t, s.readChunk(), should.BeTrue)
			// Close the stream.
			s.closeStream()
			assert.Loosely(t, s.readChunk(), should.BeFalse)
		}

		t.Run("text stream", func(t *testing.T) {
			tc, bs, rc, s := setup()
			s.maxStreamBytesOverride = 256
			s.streamType = logpb.StreamType_TEXT
			runStream(t, tc, rc, s)

			// Verify the content. The last two chunks should not have been appended.
			// The truncation message should have been appended.
			assert.Loosely(t, int64(len(bs.appended)), should.Equal(423))
			assert.Loosely(t, string(bs.appended[256:]), should.Equal("\nStream size limit of 256 bytes reached. Truncating."+
				"\n*** LOG TRUNCATED: Log stream exceeded LogDog's 256-byte limit,omitted 256 bytes, total stream size 512 bytes ***\n"))
			assert.Loosely(t, bs.closedAndReleased(), should.BeTrue)
		})

		t.Run("non-text stream", func(t *testing.T) {
			tc, bs, rc, s := setup()
			s.maxStreamBytesOverride = 256
			s.streamType = logpb.StreamType_DATAGRAM
			runStream(t, tc, rc, s)

			// Verify the content. The last two chunks should not have been appended.
			// The truncation message should not have been appended.
			assert.Loosely(t, int64(len(bs.appended)), should.Equal(256))
			assert.Loosely(t, bs.closedAndReleased(), should.BeTrue)
		})
	})
}
