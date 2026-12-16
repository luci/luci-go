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

package cipd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging/gologger"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/cipd/common"
	"go.chromium.org/luci/cipd/common/cipderr"
)

func TestUpload(t *testing.T) {
	ctx := makeTestContext(t)

	storage := mockStorageImpl(t, []expectedHTTPCall{
		{
			Method:  "PUT",
			Path:    "/upl",
			Body:    "01234",
			Headers: http.Header{"Content-Range": []string{"bytes 0-4/13"}},
		},
		{
			Method:  "PUT",
			Path:    "/upl",
			Body:    "56789",
			Headers: http.Header{"Content-Range": []string{"bytes 5-9/13"}},
		},
		// Insert a error.
		{
			Method:  "PUT",
			Path:    "/upl",
			Body:    "abc",
			Headers: http.Header{"Content-Range": []string{"bytes 10-12/13"}},
			Status:  500,
		},
		// Request for uploaded offset #1: failed itself.
		{
			Method:  "PUT",
			Path:    "/upl",
			Body:    "",
			Headers: http.Header{"Content-Range": []string{"bytes */13"}},
			Status:  500,
		},
		// Request for uploaded offset #2: indicates part of data uploaded.
		{
			Method:          "PUT",
			Path:            "/upl",
			Body:            "",
			Headers:         http.Header{"Content-Range": []string{"bytes */13"}},
			Status:          308,
			ResponseHeaders: http.Header{"Range": []string{"bytes=0-7"}},
		},
		// Resume of the upload from returned offset.
		{
			Method:  "PUT",
			Path:    "/upl",
			Body:    "89abc",
			Headers: http.Header{"Content-Range": []string{"bytes 8-12/13"}},
		},
	})
	err := storage.upload(ctx, "http://localhost/upl", bytes.NewReader([]byte("0123456789abc")))
	assert.Loosely(t, err, should.BeNil)
}

func TestDownload(t *testing.T) {
	ctx := makeTestContext(t)

	t.Run("Download full flow", func(t *testing.T) {
		var out bytes.Buffer

		storage := mockStorageImpl(t, []expectedHTTPCall{
			// Simulate a transient error.
			{
				Method: "GET",
				Path:   "/dwn",
				Status: 500,
				Reply:  "error",
			},
			{
				Method: "GET",
				Path:   "/dwn",
				Status: 200,
				Reply:  "file data",
			},
		})
		h := sha256.New()
		err := storage.download(ctx, "http://localhost/dwn", &out, h)
		assert.Loosely(t, err, should.BeNil)

		assert.Loosely(t, out.String(), should.Equal("file data"))
		assert.Loosely(t, common.HexDigest(h), should.Equal("86f3c70fb6673cf303d2206db5f23c237b665d5df9d3e44efef5114845fc9f59"))
	})

	t.Run("Partial downloads", func(t *testing.T) {
		var out bytes.Buffer

		storage := mockStorageImpl(t, []expectedHTTPCall{
			// Initial response: 200 OK promising 9 bytes, connection closes after 4.
			{
				Method: "GET",
				Path:   "/dwn",
				Status: http.StatusOK,
				Reply:  "file",
				ResponseHeaders: http.Header{
					"Content-Length": []string{"9"},
				},
			},
			// First range response: promises 5 bytes, connection closes after 3.
			{
				Method: "GET",
				Path:   "/dwn",
				Status: http.StatusPartialContent,
				Reply:  " da",
				Headers: http.Header{
					"Range": []string{"bytes=4-"},
				},
				ResponseHeaders: http.Header{
					"Content-Range":  []string{"bytes 4-8/9"},
					"Content-Length": []string{"5"},
				},
			},
			// Second range response: delivers remaining 2 bytes.
			{
				Method: "GET",
				Path:   "/dwn",
				Status: http.StatusPartialContent,
				Reply:  "ta",
				Headers: http.Header{
					"Range": []string{"bytes=7-"},
				},
				ResponseHeaders: http.Header{
					"Content-Range":  []string{"bytes 7-8/9"},
					"Content-Length": []string{"2"},
				},
			},
		})
		h := sha256.New()
		err := storage.download(ctx, "http://localhost/dwn", &out, h)
		assert.Loosely(t, err, should.BeNil)

		assert.Loosely(t, out.String(), should.Equal("file data"))
		assert.Loosely(t, common.HexDigest(h), should.Equal("86f3c70fb6673cf303d2206db5f23c237b665d5df9d3e44efef5114845fc9f59"))
	})

	t.Run("Range ignored with 200 OK fails", func(t *testing.T) {
		var out bytes.Buffer

		storage := mockStorageImpl(t, []expectedHTTPCall{
			{
				Method: "GET",
				Path:   "/dwn",
				Status: http.StatusOK,
				Reply:  "file",
				ResponseHeaders: http.Header{
					"Content-Length": []string{"9"},
				},
			},
			{
				Method: "GET",
				Path:   "/dwn",
				Status: http.StatusOK,
				Reply:  "file data",
				Headers: http.Header{
					"Range": []string{"bytes=4-"},
				},
				ResponseHeaders: http.Header{
					"Content-Length": []string{"9"},
				},
			},
		})
		h := sha256.New()
		err := storage.download(ctx, "http://localhost/dwn", &out, h)
		assert.Loosely(t, cipderr.ToCode(err), should.Equal(cipderr.CAS))
		assert.Loosely(t, err, should.ErrLike("unexpected HTTP status 200 when resuming download at offset 4"))
		assert.Loosely(t, out.String(), should.Equal("file"))
	})

	t.Run("Mismatched Content-Range on 206 fails", func(t *testing.T) {
		var out bytes.Buffer

		storage := mockStorageImpl(t, []expectedHTTPCall{
			{
				Method: "GET",
				Path:   "/dwn",
				Status: http.StatusOK,
				Reply:  "file",
				ResponseHeaders: http.Header{
					"Content-Length": []string{"9"},
				},
			},
			{
				Method: "GET",
				Path:   "/dwn",
				Status: http.StatusPartialContent,
				Reply:  "file data",
				Headers: http.Header{
					"Range": []string{"bytes=4-"},
				},
				ResponseHeaders: http.Header{
					"Content-Range":  []string{"bytes 0-8/9"},
					"Content-Length": []string{"9"},
				},
			},
		})
		h := sha256.New()
		err := storage.download(ctx, "http://localhost/dwn", &out, h)
		assert.Loosely(t, cipderr.ToCode(err), should.Equal(cipderr.CAS))
		assert.Loosely(t, err, should.ErrLike("unexpected Content-Range"))
		assert.Loosely(t, out.String(), should.Equal("file"))
	})

	t.Run("416 at exact EOF completes when Content-Range total matches", func(t *testing.T) {
		var out bytes.Buffer
		var attempt atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if attempt.Add(1) == 1 {
				// Chunked response: write all 9 bytes, then drop before final 0-chunk.
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("file data"))
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
				if hj, ok := w.(http.Hijacker); ok {
					if conn, _, err := hj.Hijack(); err == nil {
						_ = conn.Close()
					}
				}
				return
			}
			assert.Loosely(t, r.Header.Get("Range"), should.Equal("bytes=9-"))
			w.Header().Set("Content-Range", "bytes */9")
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		}))
		defer srv.Close()

		storage := &storageImpl{
			chunkSize: 5,
			client:    srv.Client(),
		}
		h := sha256.New()
		err := storage.download(ctx, srv.URL+"/dwn", &out, h)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, out.String(), should.Equal("file data"))
		assert.Loosely(t, common.HexDigest(h), should.Equal("86f3c70fb6673cf303d2206db5f23c237b665d5df9d3e44efef5114845fc9f59"))
	})

	t.Run("416 with mismatched total fails", func(t *testing.T) {
		var out bytes.Buffer

		storage := mockStorageImpl(t, []expectedHTTPCall{
			{
				Method: "GET",
				Path:   "/dwn",
				Status: http.StatusOK,
				Reply:  "file",
				ResponseHeaders: http.Header{
					"Content-Length": []string{"9"},
				},
			},
			{
				Method: "GET",
				Path:   "/dwn",
				Status: http.StatusRequestedRangeNotSatisfiable,
				Headers: http.Header{
					"Range": []string{"bytes=4-"},
				},
				ResponseHeaders: http.Header{
					"Content-Range": []string{"bytes */9"},
				},
			},
		})
		h := sha256.New()
		err := storage.download(ctx, "http://localhost/dwn", &out, h)
		assert.Loosely(t, cipderr.ToCode(err), should.Equal(cipderr.CAS))
		assert.Loosely(t, err, should.ErrLike("HTTP code 416"))
	})

	t.Run("Output write error fails immediately without retry", func(t *testing.T) {
		storage := mockStorageImpl(t, []expectedHTTPCall{
			{
				Method: "GET",
				Path:   "/dwn",
				Status: http.StatusOK,
				Reply:  "file data",
				ResponseHeaders: http.Header{
					"Content-Length": []string{"9"},
				},
			},
		})
		fw := &partialFailWriter{failErr: errors.New("disk full")}
		h := sha256.New()
		err := storage.download(ctx, "http://localhost/dwn", fw, h)
		assert.Loosely(t, cipderr.ToCode(err), should.Equal(cipderr.IO))
		assert.Loosely(t, err, should.ErrLike("disk full"))
	})

	t.Run("Progress credit allows more than downloadMaxAttempts partial chunks", func(t *testing.T) {
		const payload = "0123456789ab" // 12 bytes (> downloadMaxAttempts=10)
		calls := make([]expectedHTTPCall, 0, len(payload))
		for i := range len(payload) {
			call := expectedHTTPCall{
				Method: "GET",
				Path:   "/dwn",
				Reply:  payload[i : i+1],
				ResponseHeaders: http.Header{
					"Content-Length": []string{fmt.Sprintf("%d", len(payload)-i)},
				},
			}
			if i == 0 {
				call.Status = http.StatusOK
			} else {
				call.Status = http.StatusPartialContent
				call.Headers = http.Header{"Range": []string{fmt.Sprintf("bytes=%d-", i)}}
				call.ResponseHeaders["Content-Range"] = []string{fmt.Sprintf("bytes %d-%d/%d", i, len(payload)-1, len(payload))}
			}
			calls = append(calls, call)
		}

		var out bytes.Buffer
		storage := mockStorageImpl(t, calls)
		h := sha256.New()
		err := storage.download(ctx, "http://localhost/dwn", &out, h)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, out.String(), should.Equal(payload))
	})

	t.Run("Consecutive no-progress errors fail after downloadMaxAttempts", func(t *testing.T) {
		calls := make([]expectedHTTPCall, 0, downloadMaxAttempts)
		for range downloadMaxAttempts {
			calls = append(calls, expectedHTTPCall{
				Method: "GET",
				Path:   "/dwn",
				Status: http.StatusInternalServerError,
				Reply:  "err",
			})
		}

		var out bytes.Buffer
		storage := mockStorageImpl(t, calls)
		h := sha256.New()
		err := storage.download(ctx, "http://localhost/dwn", &out, h)
		assert.Loosely(t, cipderr.ToCode(err), should.Equal(cipderr.CAS))
		assert.Loosely(t, err, should.ErrLike("failed to download after multiple attempts"))
	})
}

type partialFailWriter struct {
	failErr error
}

func (w *partialFailWriter) Write(p []byte) (int, error) {
	if len(p) > 2 {
		return 2, w.failErr
	}
	return 0, w.failErr
}

////////////////////////////////////////////////////////////////////////////////

func makeTestContext(t testing.TB) context.Context {
	ctx, tc := testclock.UseTime(t.Context(), testclock.TestTimeLocal)
	tc.SetTimerCallback(func(d time.Duration, t clock.Timer) {
		tc.Add(d)
	})
	return (&gologger.LoggerConfig{Out: t.Output()}).Use(ctx)
}

func mockStorageImpl(t testing.TB, expectations []expectedHTTPCall) *storageImpl {
	return &storageImpl{
		chunkSize: 5,
		client:    mockClient(t, expectations),
	}
}

type expectedHTTPCall struct {
	Method          string
	Path            string
	Query           url.Values
	Body            string
	Headers         http.Header
	Reply           string
	Status          int
	ResponseHeaders http.Header
}

// mockClient returns http.Client that hits the given mocks.
func mockClient(t testing.TB, expectations []expectedHTTPCall) *http.Client {
	handler := &expectedHTTPCallHandler{t, expectations, 0}
	server := httptest.NewServer(handler)
	t.Cleanup(func() {
		server.Close()
		// All expected calls should be made.
		if handler.index != len(handler.calls) {
			t.Logf("Unfinished calls: %v\n", handler.calls[handler.index:])
		}
		assert.That(t, handler.index, should.Equal(len(handler.calls)))
	})
	return &http.Client{
		Transport: &http.Transport{
			Proxy: func(req *http.Request) (*url.URL, error) {
				return url.Parse(server.URL)
			},
		},
	}
}

// expectedHTTPCallHandler is http.Handler that serves mocked HTTP calls.
type expectedHTTPCallHandler struct {
	t     testing.TB
	calls []expectedHTTPCall
	index int
}

func (s *expectedHTTPCallHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Unexpected call?
	if s.index == len(s.calls) {
		s.t.Logf("Unexpected call: %v\n", r)
	}
	assert.That(s.t, s.index, should.BeLessThan(len(s.calls)))

	// Fill in defaults.
	exp := s.calls[s.index]
	if exp.Method == "" {
		exp.Method = "GET"
	}
	if exp.Query == nil {
		exp.Query = url.Values{}
	}
	if exp.Headers == nil {
		exp.Headers = http.Header{}
	}

	// Read body and essential headers.
	body, err := io.ReadAll(r.Body)
	assert.NoErr(s.t, err)
	ignorelist := map[string]bool{
		"Accept-Encoding": true,
		"Content-Length":  true,
		"Content-Type":    true,
		"User-Agent":      true,
	}
	headers := http.Header{}
	for k, v := range r.Header {
		_, isExpected := exp.Headers[k]
		if isExpected || !ignorelist[k] {
			headers[k] = v
		}
	}

	// Check that request is what it is expected to be.
	assert.That(s.t, r.Method, should.Equal(exp.Method))
	assert.That(s.t, r.URL.Path, should.Equal(exp.Path))
	assert.That(s.t, r.URL.Query(), should.Match(exp.Query))
	assert.That(s.t, headers, should.Match(exp.Headers))
	assert.That(s.t, string(body), should.Equal(exp.Body))

	// Mocked reply.
	if exp.Status != 0 {
		for k, v := range exp.ResponseHeaders {
			for _, s := range v {
				w.Header().Add(k, s)
			}
		}
		w.WriteHeader(exp.Status)
	}
	if exp.Reply != "" {
		w.Write([]byte(exp.Reply))
	}
	s.index++
}
