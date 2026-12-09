// Copyright 2017 The LUCI Authors.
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

package gs

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestImpl(t *testing.T) {
	t.Parallel()

	type call struct {
		Method   string
		Path     string
		Query    url.Values
		Range    string // value of Range request header
		Code     int
		Response any
		Location string // value of Location response header
		NonJSON  bool   // if true, do not put alt=json in the expected URL
	}

	setup := func(t *testing.T) (context.Context, *impl, *httptest.Server, func(call), func(string) *impl) {
		t.Helper()
		ctx, cl := testclock.UseTime(context.Background(), testclock.TestRecentTimeUTC)
		cl.SetTimerCallback(func(d time.Duration, t clock.Timer) { cl.Add(d) })

		lock := sync.Mutex{}
		expected := []call{}

		expect := func(c call) {
			lock.Lock()
			defer lock.Unlock()
			if c.Query == nil {
				c.Query = url.Values{}
			}
			if c.Query.Get("alt") == "" && !c.NonJSON {
				c.Query.Set("alt", "json")
			}
			if c.Response == nil {
				c.Response = map[string]string{"size": "123"}
			}
			expected = append(expected, c)
		}

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			lock.Lock()
			next := call{Method: "???", Path: "???"}
			if len(expected) > 0 {
				next = expected[0]
				expected = expected[1:]
			}
			lock.Unlock()

			q := r.URL.Query()
			q.Del("prettyPrint") // not really relevant to anything

			assert.Loosely(t, r.Method+" "+r.URL.Path, should.Equal(next.Method+" "+next.Path))
			assert.Loosely(t, q, should.Match(next.Query))
			assert.Loosely(t, r.Header.Get("Range"), should.Equal(next.Range))

			var response []byte
			var err error

			if next.Response != nil {
				if str, yep := next.Response.(string); yep {
					w.Header().Set("Content-Type", "application/octet-stream")
					response = []byte(str)
				} else {
					w.Header().Set("Content-Type", "application/json")
					response, err = json.Marshal(next.Response)
					assert.Loosely(t, err, should.BeNil)
				}
			}

			if next.Location != "" {
				w.Header().Set("Location", next.Location)
			}
			if next.Code != 0 {
				w.WriteHeader(next.Code)
			}
			if next.Response != nil {
				w.Write(response)
			}
		}))
		t.Cleanup(srv.Close)

		gs := &impl{
			ctx:              ctx,
			testingTransport: http.DefaultTransport,
			testingBasePath:  srv.URL,
		}

		withProject := func(proj string) *impl {
			return &impl{
				ctx:              ctx,
				userProject:      proj,
				testingTransport: http.DefaultTransport,
				testingBasePath:  srv.URL,
			}
		}

		return ctx, gs, srv, expect, withProject
	}

	t.Run("Size - exists", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "GET",
			Path:   "/b/bucket/o/a/b/c",
		})
		s, yes, err := gs.Size(ctx, "/bucket/a/b/c")
		assert.Loosely(t, err, should.BeNil)
		assert.That(t, s, should.Equal[uint64](123))
		assert.Loosely(t, yes, should.BeTrue)
	})

	t.Run("Size - user project", func(t *testing.T) {
		ctx, _, _, expect, withProject := setup(t)
		expect(call{
			Method: "GET",
			Path:   "/b/bucket/o/a/b/c",
			Query:  url.Values{"userProject": {"proj"}},
		})
		s, yes, err := withProject("proj").Size(ctx, "/bucket/a/b/c")
		assert.Loosely(t, err, should.BeNil)
		assert.That(t, s, should.Equal[uint64](123))
		assert.Loosely(t, yes, should.BeTrue)
	})

	t.Run("Size - missing", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "GET",
			Path:   "/b/bucket/o/a/b/c",
			Code:   http.StatusNotFound,
		})
		s, yes, err := gs.Size(ctx, "/bucket/a/b/c")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, s, should.BeZero)
		assert.Loosely(t, yes, should.BeFalse)
	})

	t.Run("Size - error", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "GET",
			Path:   "/b/bucket/o/a/b/c",
			Code:   http.StatusForbidden,
		})
		s, yes, err := gs.Size(ctx, "/bucket/a/b/c")
		assert.Loosely(t, StatusCode(err), should.Equal(http.StatusForbidden))
		assert.Loosely(t, s, should.BeZero)
		assert.Loosely(t, yes, should.BeFalse)
	})

	t.Run("Copy unconditional", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/b/src_bucket/o/src_obj/copyTo/b/dst_bucket/o/dst_obj",
		})
		assert.Loosely(t, gs.Copy(ctx, "/dst_bucket/dst_obj", -1, "/src_bucket/src_obj", -1), should.BeNil)
	})

	t.Run("Copy, user project", func(t *testing.T) {
		ctx, _, _, expect, withProject := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/b/src_bucket/o/src_obj/copyTo/b/dst_bucket/o/dst_obj",
			Query:  url.Values{"userProject": {"proj"}},
		})
		assert.Loosely(t, withProject("proj").Copy(ctx, "/dst_bucket/dst_obj", -1, "/src_bucket/src_obj", -1), should.BeNil)
	})

	t.Run("Copy conditional", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/b/src_bucket/o/src_obj/copyTo/b/dst_bucket/o/dst_obj",
			Query: url.Values{
				"ifSourceGenerationMatch": {"1"},
				"ifGenerationMatch":       {"2"},
			},
		})
		assert.Loosely(t, gs.Copy(ctx, "/dst_bucket/dst_obj", 2, "/src_bucket/src_obj", 1), should.BeNil)
	})

	t.Run("Copy error", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/b/src_bucket/o/src_obj/copyTo/b/dst_bucket/o/dst_obj",
			Code:   http.StatusForbidden,
		})
		err := gs.Copy(ctx, "/dst_bucket/dst_obj", -1, "/src_bucket/src_obj", -1)
		assert.Loosely(t, StatusCode(err), should.Equal(http.StatusForbidden))
	})

	t.Run("Delete present", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "DELETE",
			Path:   "/b/bucket/o/a/b/c",
		})
		assert.Loosely(t, gs.Delete(ctx, "/bucket/a/b/c"), should.BeNil)
	})

	t.Run("Delete present, user project", func(t *testing.T) {
		ctx, _, _, expect, withProject := setup(t)
		expect(call{
			Method: "DELETE",
			Path:   "/b/bucket/o/a/b/c",
			Query:  url.Values{"userProject": {"proj"}},
		})
		assert.Loosely(t, withProject("proj").Delete(ctx, "/bucket/a/b/c"), should.BeNil)
	})

	t.Run("Delete missing", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "DELETE",
			Path:   "/b/bucket/o/a/b/c",
			Code:   http.StatusNotFound,
		})
		assert.Loosely(t, gs.Delete(ctx, "/bucket/a/b/c"), should.BeNil)
	})

	t.Run("Delete error", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "DELETE",
			Path:   "/b/bucket/o/a/b/c",
			Code:   http.StatusForbidden,
		})
		assert.Loosely(t, StatusCode(gs.Delete(ctx, "/bucket/a/b/c")), should.Equal(http.StatusForbidden))
	})

	t.Run("Publish success", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/b/src_bucket/o/src_obj/copyTo/b/dst_bucket/o/dst_obj",
			Query: url.Values{
				"ifGenerationMatch":       {"0"},
				"ifSourceGenerationMatch": {"1"},
			},
		})
		assert.Loosely(t, gs.Publish(ctx, "/dst_bucket/dst_obj", "/src_bucket/src_obj", 1), should.BeNil)
	})

	t.Run("Publish success, user project", func(t *testing.T) {
		ctx, _, _, expect, withProject := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/b/src_bucket/o/src_obj/copyTo/b/dst_bucket/o/dst_obj",
			Query: url.Values{
				"ifGenerationMatch":       {"0"},
				"ifSourceGenerationMatch": {"1"},
				"userProject":             {"proj"},
			},
		})
		assert.Loosely(t, withProject("proj").Publish(ctx, "/dst_bucket/dst_obj", "/src_bucket/src_obj", 1), should.BeNil)
	})

	t.Run("Publish bad precondition on srcGen", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/b/src_bucket/o/src_obj/copyTo/b/dst_bucket/o/dst_obj",
			Query: url.Values{
				"ifGenerationMatch":       {"0"},
				"ifSourceGenerationMatch": {"1"},
			},
			Code: http.StatusPreconditionFailed,
		})
		expect(call{
			Method: "GET",
			Path:   "/b/dst_bucket/o/dst_obj",
			Code:   http.StatusNotFound,
		})
		err := gs.Publish(ctx, "/dst_bucket/dst_obj", "/src_bucket/src_obj", 1)
		assert.Loosely(t, StatusCode(err), should.Equal(http.StatusPreconditionFailed))
		assert.Loosely(t, err, should.ErrLike("unexpected generation number"))
	})

	t.Run("Publish general error", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/b/src_bucket/o/src_obj/copyTo/b/dst_bucket/o/dst_obj",
			Query: url.Values{
				"ifGenerationMatch":       {"0"},
				"ifSourceGenerationMatch": {"1"},
			},
			Code: http.StatusForbidden,
		})
		err := gs.Publish(ctx, "/dst_bucket/dst_obj", "/src_bucket/src_obj", 1)
		assert.Loosely(t, StatusCode(err), should.Equal(http.StatusForbidden))
	})

	t.Run("Publish missing source object", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/b/src_bucket/o/src_obj/copyTo/b/dst_bucket/o/dst_obj",
			Query: url.Values{
				"ifGenerationMatch":       {"0"},
				"ifSourceGenerationMatch": {"1"},
			},
			Code: http.StatusNotFound,
		})
		expect(call{
			Method: "GET",
			Path:   "/b/dst_bucket/o/dst_obj",
			Code:   http.StatusNotFound,
		})
		err := gs.Publish(ctx, "/dst_bucket/dst_obj", "/src_bucket/src_obj", 1)
		assert.Loosely(t, StatusCode(err), should.Equal(http.StatusNotFound))
		assert.Loosely(t, err, should.ErrLike("the source object is missing"))
	})

	t.Run("Publish already published (failed precondition on dstGen)", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/b/src_bucket/o/src_obj/copyTo/b/dst_bucket/o/dst_obj",
			Query: url.Values{
				"ifGenerationMatch":       {"0"},
				"ifSourceGenerationMatch": {"1"},
			},
			Code: http.StatusPreconditionFailed,
		})
		expect(call{
			Method: "GET",
			Path:   "/b/dst_bucket/o/dst_obj",
		})
		assert.Loosely(t, gs.Publish(ctx, "/dst_bucket/dst_obj", "/src_bucket/src_obj", 1), should.BeNil)
	})

	t.Run("Publish already published, only srcDst precondition", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/b/src_bucket/o/src_obj/copyTo/b/dst_bucket/o/dst_obj",
			Query: url.Values{
				"ifGenerationMatch": {"0"},
			},
			Code: http.StatusPreconditionFailed,
		})
		assert.Loosely(t, gs.Publish(ctx, "/dst_bucket/dst_obj", "/src_bucket/src_obj", -1), should.BeNil)
	})

	t.Run("Publish error when checking presence", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/b/src_bucket/o/src_obj/copyTo/b/dst_bucket/o/dst_obj",
			Query: url.Values{
				"ifGenerationMatch":       {"0"},
				"ifSourceGenerationMatch": {"1"},
			},
			Code: http.StatusNotFound,
		})
		expect(call{
			Method: "GET",
			Path:   "/b/dst_bucket/o/dst_obj",
			Code:   http.StatusForbidden,
		})
		err := gs.Publish(ctx, "/dst_bucket/dst_obj", "/src_bucket/src_obj", 1)
		assert.Loosely(t, StatusCode(err), should.Equal(http.StatusForbidden))
	})

	t.Run("StartUpload success", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/upload/storage/v1/b/bucket/o",
			Query: url.Values{
				"name":       {"a/b/c"},
				"uploadType": {"resumable"},
			},
			Location: "http://upload-session.example.com/a/b/c",
		})
		url, err := gs.StartUpload(ctx, "/bucket/a/b/c")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, url, should.Equal("http://upload-session.example.com/a/b/c"))
	})

	t.Run("StartUpload success, user project", func(t *testing.T) {
		ctx, _, _, expect, withProject := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/upload/storage/v1/b/bucket/o",
			Query: url.Values{
				"name":        {"a/b/c"},
				"uploadType":  {"resumable"},
				"userProject": {"proj"},
			},
			Location: "http://upload-session.example.com/a/b/c",
		})
		url, err := withProject("proj").StartUpload(ctx, "/bucket/a/b/c")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, url, should.Equal("http://upload-session.example.com/a/b/c"))
	})

	t.Run("StartUpload error", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "POST",
			Path:   "/upload/storage/v1/b/bucket/o",
			Query: url.Values{
				"name":       {"a/b/c"},
				"uploadType": {"resumable"},
			},
			Code: http.StatusForbidden,
		})
		url, err := gs.StartUpload(ctx, "/bucket/a/b/c")
		assert.Loosely(t, StatusCode(err), should.Equal(http.StatusForbidden))
		assert.Loosely(t, url, should.BeEmpty)
	})

	t.Run("CancelUpload success", func(t *testing.T) {
		ctx, gs, srv, expect, _ := setup(t)
		expect(call{
			Method:  "DELETE",
			Path:    "/upload_url",
			NonJSON: true,
			Code:    499,
		})
		assert.Loosely(t, gs.CancelUpload(ctx, srv.URL+"/upload_url"), should.BeNil)
	})

	t.Run("CancelUpload error", func(t *testing.T) {
		ctx, gs, srv, expect, _ := setup(t)
		expect(call{
			Method:  "DELETE",
			Path:    "/upload_url",
			NonJSON: true,
			Code:    400,
		})
		assert.Loosely(t, gs.CancelUpload(ctx, srv.URL+"/upload_url"), should.NotBeNil)
	})

	t.Run("Reader works", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "GET",
			Path:   "/b/bucket/o/a/b/c",
			Response: map[string]string{
				"generation": "123",
				"size":       "1000",
			},
		})
		r, err := gs.Reader(ctx, "/bucket/a/b/c", 0, 0)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, r, should.NotBeNil)

		assert.Loosely(t, r.Generation(), should.Equal(123))
		assert.Loosely(t, r.Size(), should.Equal(1000))

		// Read from the middle.
		expect(call{
			Method: "GET",
			Path:   "/b/bucket/o/a/b/c",
			Query: url.Values{
				"alt":        {"media"},
				"generation": {"123"},
			},
			Range:    "bytes=100-104",
			Response: "12345",
		})
		buf := make([]byte, 5)
		n, err := r.ReadAt(buf, 100)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, n, should.Equal(5))
		assert.Loosely(t, string(buf), should.Equal("12345"))

		// Read close to the end.
		expect(call{
			Method: "GET",
			Path:   "/b/bucket/o/a/b/c",
			Query: url.Values{
				"alt":        {"media"},
				"generation": {"123"},
			},
			Range:    "bytes=998-999",
			Response: "12",
		})
		buf = make([]byte, 5)
		n, err = r.ReadAt(buf, 998)
		assert.Loosely(t, err, should.Equal(io.EOF))
		assert.Loosely(t, n, should.Equal(2))
		assert.Loosely(t, string(buf), should.Equal("12\x00\x00\x00"))

		// Read past the end.
		n, err = r.ReadAt(buf, 1000)
		assert.Loosely(t, err, should.Equal(io.EOF))
		assert.Loosely(t, n, should.BeZero)
	})

	t.Run("Reader with generation", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "GET",
			Path:   "/b/bucket/o/a/b/c",
			Query: url.Values{
				"generation": {"123"},
			},
			Response: map[string]string{
				"generation": "123",
				"size":       "1000",
			},
		})
		r, err := gs.Reader(ctx, "/bucket/a/b/c", 123, 0)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, r, should.NotBeNil)
		assert.Loosely(t, r.Generation(), should.Equal(123))
		assert.Loosely(t, r.Size(), should.Equal(1000))
	})

	t.Run("Reader with user project", func(t *testing.T) {
		ctx, _, _, expect, withProject := setup(t)
		expect(call{
			Method: "GET",
			Path:   "/b/bucket/o/a/b/c",
			Query: url.Values{
				"userProject": {"proj"},
			},
			Response: map[string]string{
				"size": "1000",
			},
		})
		r, err := withProject("proj").Reader(ctx, "/bucket/a/b/c", 0, 0)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, r, should.NotBeNil)
		assert.Loosely(t, r.Size(), should.Equal(1000))
	})

	t.Run("Reader with speed limit", func(t *testing.T) {
		ctx, gs, _, expect, _ := setup(t)
		expect(call{
			Method: "GET",
			Path:   "/b/bucket/o/a/b/c",
			Query: url.Values{
				"generation": {"123"},
			},
			Response: map[string]string{
				"generation": "123",
				"size":       "1000",
			},
		})
		r, err := gs.Reader(ctx, "/bucket/a/b/c", 123, 100)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, r, should.NotBeNil)

		buf := make([]byte, 100)
		expect(call{
			Method: "GET",
			Path:   "/b/bucket/o/a/b/c",
			Query: url.Values{
				"alt":        {"media"},
				"generation": {"123"},
			},
			Range:    "bytes=899-998",
			Response: strings.Repeat("A", 100),
		})
		n, err := r.ReadAt(buf, 899)
		assert.NoErr(t, err)
		assert.That(t, n, should.Equal(100))
	})
}

func TestTimeoutForSize(t *testing.T) {
	type tc struct {
		minSpeed int64
		size     int64
		expect   time.Duration
	}

	doit := func(tc tc) func(t *testing.T) {
		return func(t *testing.T) {
			t.Helper()
			assert.That(t, timeoutForSize(tc.minSpeed, tc.size), should.Equal(tc.expect), truth.LineContext())
		}
	}

	t.Run("50b @ 100bps", doit(tc{
		minSpeed: 100,
		size:     50,
		expect:   (500 * time.Millisecond) + timeoutConstantExtra,
	}))

	t.Run("100b @ 100bps", doit(tc{
		minSpeed: 100,
		size:     100,
		expect:   time.Second + timeoutConstantExtra,
	}))

	t.Run("64MB @ 4MBps", doit(tc{
		minSpeed: 4 * 1000 * 1000,
		size:     64 * 1000 * 1000,
		expect:   (16 * time.Second) + timeoutConstantExtra,
	}))

	t.Run("64MB @ 64MBps", doit(tc{
		minSpeed: 64 * 1000 * 1000,
		size:     64 * 1000 * 1000,
		expect:   time.Second + timeoutConstantExtra,
	}))
}
