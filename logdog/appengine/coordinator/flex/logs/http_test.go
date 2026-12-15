// Copyright 2018 The LUCI Authors.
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

package logs

import (
	"bytes"
	"context"
	"fmt"
	"html/template"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/server/router"

	"go.chromium.org/luci/logdog/api/logpb"
	ct "go.chromium.org/luci/logdog/appengine/coordinator/coordinatorTest"
	"go.chromium.org/luci/logdog/common/viewer"
)

func TestHTTP(t *testing.T) {
	t.Parallel()

	type testFixture struct {
		c        context.Context
		tc       testclock.TestClock
		tls      *ct.TestStream
		resp     *httptest.ResponseRecorder
		options  userOptions
		fakeData func(data []logResp) logData
	}

	setup := func(t *testing.T) *testFixture {
		t.Helper()

		c, env := ct.Install(t.Context())
		c, tc := testclock.UseTime(c, testclock.TestRecentTimeUTC)

		const project = "proj-foo"
		const realm = "some-realm"

		env.AddProject(c, project)
		env.ActAsReader(project, realm)

		tls := ct.MakeStream(c, project, realm, "testing/+/foo/bar")
		assert.Loosely(t, tls.Put(c), should.BeNil)

		f := &testFixture{
			c:    c,
			tc:   tc,
			tls:  tls,
			resp: httptest.NewRecorder(),
		}
		f.fakeData = func(data []logResp) logData {
			ch := make(chan logResp)
			result := logData{
				ch:      ch,
				options: f.options,
				logDesc: tls.Desc,
			}
			go func() {
				defer close(ch)
				for _, item := range data {
					ch <- item
				}
			}()
			return result
		}

		return f
	}

	t.Run(`Do nothing`, func(t *testing.T) {
		f := setup(t)
		data := f.fakeData([]logResp{})
		assert.Loosely(t, serve(f.c, data, f.resp), should.BeNil)
	})

	t.Run(`Single Log raw`, func(t *testing.T) {
		f := setup(t)
		f.options.format = "raw"
		data := f.fakeData([]logResp{
			{desc: f.tls.Desc, log: f.tls.LogEntry(f.c, 0)},
		})
		assert.Loosely(t, serve(f.c, data, f.resp), should.BeNil)
		assert.Loosely(t, f.resp.Body.String(), should.Match("log entry #0\n"))
		// Note: It's not helpful to assert HTTP header values here,
		// because this tests serve(), which doesn't set HTTP headers.
	})

	t.Run(`Single Log full HTML`, func(t *testing.T) {
		f := setup(t)
		f.options.format = "full"
		l1 := f.tls.LogEntry(f.c, 0)
		f.tc.Add(time.Minute)
		l2 := f.tls.LogEntry(f.c, 1)
		data := f.fakeData([]logResp{
			{desc: f.tls.Desc, log: l1},
			{desc: f.tls.Desc, log: l2},
		})
		assert.Loosely(t, serve(f.c, data, f.resp), should.BeNil)
		body := f.resp.Body.String()
		body = strings.Replace(body, "\n", "", -1)
		body = strings.Replace(body, "\t", "", -1)
		assert.Loosely(t, body, should.ContainSubstring(`<div class="line" id="L0_0">`))
		assert.Loosely(t, body, should.ContainSubstring(`data-timestamp="1454472306000"`))
		assert.Loosely(t, body, should.ContainSubstring(`log entry #1`))
	})

	t.Run(`Single error, full HTML`, func(t *testing.T) {
		f := setup(t)
		f.options.format = "full"
		msg := "error encountered <script>alert()</script>"
		data := f.fakeData([]logResp{
			{err: errors.New(msg)},
		})
		assert.Loosely(t, serve(f.c, data, f.resp).Error(), should.Match(msg))
		body := f.resp.Body.String()
		body = strings.Replace(body, "\n", "", -1)
		body = strings.Replace(body, "\t", "", -1)
		// Note: HTML escapes don't show up in the GoConvey web interface.
		assert.Loosely(t, body, should.Equal(fmt.Sprintf(`<div class="error line">LOGDOG ERROR: %s</div>`, template.HTMLEscapeString(msg))))
	})
}

func TestHelperFunctions(t *testing.T) {
	t.Parallel()

	t.Run(`linkify changes URLs to HTML links`, func(t *testing.T) {
		t.Run(`with nothing that looks like a URL`, func(t *testing.T) {
			assert.Loosely(t, linkify(""), should.Equal(template.HTML("")))
			assert.Loosely(t, linkify(" foo "), should.Equal(template.HTML(" foo ")))
		})

		t.Run(`does normal HTML escaping`, func(t *testing.T) {
			assert.Loosely(t, linkify("<foo>"), should.Equal(template.HTML("&lt;foo&gt;")))
		})

		t.Run(`with invalid URLs`, func(t *testing.T) {
			assert.Loosely(t, linkify("example.com"), should.Equal(template.HTML("example.com")))
			assert.Loosely(t, linkify("http: //example.com"), should.Equal(template.HTML("http: //example.com")))
			assert.Loosely(t, linkify("ftp://example.com/foo"), should.Equal(template.HTML("ftp://example.com/foo")))
			assert.Loosely(t, linkify("xhttp://example.com/"), should.Equal(template.HTML("xhttp://example.com/")))
			assert.Loosely(t, linkify("http://ex~ample.com"), should.Equal(template.HTML("http://ex~ample.com")))
		})

		t.Run(`with single simple URLs`, func(t *testing.T) {
			assert.Loosely(t, linkify("http://example.com"), should.Equal(
				template.HTML(`<a href="http://example.com">http://example.com</a>`)))
			assert.Loosely(t, linkify("https://example2.com"), should.Equal(
				template.HTML(`<a href="https://example2.com">https://example2.com</a>`)))
			assert.Loosely(t, linkify("https://example.com/$foo"), should.Equal(
				template.HTML(`<a href="https://example.com/$foo">https://example.com/$foo</a>`)))
			assert.Loosely(t, linkify("https://example.com/5%20%22/#x x"), should.Equal(
				template.HTML(`<a href="https://example.com/5%20%22/#x">https://example.com/5%20%22/#x</a> x`)))
			assert.Loosely(t, linkify("https://example.com.:443"), should.Equal(
				template.HTML(`<a href="https://example.com.:443">https://example.com.:443</a>`)))
		})

		t.Run(`with single URLs that have " and & in the path part`, func(t *testing.T) {
			assert.Loosely(t, linkify("https://example.com/\"/x"), should.Equal(
				template.HTML(`<a href="https://example.com/%22/x">https://example.com/&#34;/x</a>`)))
			assert.Loosely(t, linkify("https://example.com/&/x"), should.Equal(
				template.HTML(`<a href="https://example.com/&amp;/x">https://example.com/&amp;/x</a>`)))
		})

		t.Run(`with single URLs that have " and <> immediately after the domain`, func(t *testing.T) {
			assert.Loosely(t, linkify(`https://example.com"lol</a>CRAFTED_HTML`), should.Equal(
				template.HTML(`<a href="https://example.com">https://example.com</a>&#34;lol&lt;/a&gt;CRAFTED_HTML`)))
		})

		t.Run(`with single URLs that have " and <> in the path part`, func(t *testing.T) {
			assert.Loosely(t, linkify(`https://example.com/"lol</a>CRAFTED_HTML`), should.Equal(
				template.HTML(`<a href="https://example.com/%22lol%3c/a%3eCRAFTED_HTML">https://example.com/&#34;lol&lt;/a&gt;CRAFTED_HTML</a>`)))
		})

		t.Run(`with multiple URLs`, func(t *testing.T) {
			assert.Loosely(t, linkify("x http://x.com z http://y.com y"), should.Equal(
				template.HTML(`x <a href="http://x.com">http://x.com</a> z <a href="http://y.com">http://y.com</a> y`)))
			assert.Loosely(t, linkify("http://x.com http://y.com"), should.Equal(
				template.HTML(`<a href="http://x.com">http://x.com</a> <a href="http://y.com">http://y.com</a>`)))
		})

		t.Run(`lineTemplate uses linkify`, func(t *testing.T) {
			lt := logLineStruct{Text: "See https://crbug.com/1167332."}
			w := bytes.NewBuffer([]byte{})
			assert.Loosely(t, lineTemplate.Execute(w, lt), should.BeNil)
			assert.Loosely(t, w.String(), should.ContainSubstring(
				`<span class="text">See <a href="https://crbug.com/1167332">https://crbug.com/1167332</a>.</span>`))
		})
	})

	t.Run(`contentTypeHeader adjusts based on format and data content type`, func(t *testing.T) {
		// Using incomplete logData as the headers only depend on metadata, not
		// actual log responses. This is a small unit test only testing one
		// small behavior which is not covered by the larger serve() tests
		// above.

		t.Run(`Raw text with default text encoding`, func(t *testing.T) {
			assert.Loosely(t, contentTypeHeader(logData{
				options: userOptions{format: "raw"},
				logDesc: &logpb.LogStreamDescriptor{ContentType: "text/plain; charset=utf-8"},
			}), should.Equal("text/plain; charset=utf-8"))
		})

		t.Run(`Raw text with alternate text encoding`, func(t *testing.T) {
			assert.Loosely(t, contentTypeHeader(logData{
				options: userOptions{format: "raw"},
				logDesc: &logpb.LogStreamDescriptor{ContentType: "text/plain; charset=iso-unicorns"},
			}), should.Equal("text/plain; charset=iso-unicorns"))
		})

		t.Run(`Raw text with dangerous HTML content type is sanitized`, func(t *testing.T) {
			assert.Loosely(t, contentTypeHeader(logData{
				options: userOptions{format: "raw"},
				logDesc: &logpb.LogStreamDescriptor{ContentType: "text/html"},
			}), should.Equal("text/plain; charset=utf-8"))
		})

		t.Run(`Raw text with dangerous SVG content type is sanitized`, func(t *testing.T) {
			assert.Loosely(t, contentTypeHeader(logData{
				options: userOptions{format: "raw"},
				logDesc: &logpb.LogStreamDescriptor{ContentType: "image/svg+xml"},
			}), should.Equal("text/plain; charset=utf-8"))
		})

		t.Run(`HTML with default text encoding`, func(t *testing.T) {
			assert.Loosely(t, contentTypeHeader(logData{
				options: userOptions{format: "full"},
				logDesc: &logpb.LogStreamDescriptor{ContentType: "text/plain; charset=utf-8"},
			}), should.Equal("text/html; charset=utf-8"))
		})

		t.Run(`HTML with alternate text encoding`, func(t *testing.T) {
			assert.Loosely(t, contentTypeHeader(logData{
				options: userOptions{format: "full"},
				logDesc: &logpb.LogStreamDescriptor{ContentType: "text/plain; charset=iso-unicorns"},
			}), should.Equal("text/html; charset=iso-unicorns"))
		})

		t.Run(`HTML with HTML content type retains HTML`, func(t *testing.T) {
			assert.Loosely(t, contentTypeHeader(logData{
				options: userOptions{format: "full"},
				logDesc: &logpb.LogStreamDescriptor{ContentType: "text/html"},
			}), should.Equal("text/html; charset=utf-8"))
		})
	})

	t.Run(`Raw format with HTML content type is sanitized and served safely`, func(t *testing.T) {
		resp := httptest.NewRecorder()
		rctx := &router.Context{
			Writer: resp,
		}
		data := logData{
			options: userOptions{format: "raw"},
			logDesc: &logpb.LogStreamDescriptor{ContentType: "text/html"},
		}
		writeOKHeaders(rctx, data)

		assert.Loosely(t, resp.Header().Get("Content-Type"), should.Equal("text/plain; charset=utf-8"))
		assert.Loosely(t, resp.Header().Get("X-Content-Type-Options"), should.Equal("nosniff"))
		assert.Loosely(t, resp.Header().Get("Content-Disposition"), should.Equal(`inline; filename="log.txt"`))
	})
}

func TestViewerURL(t *testing.T) {
	t.Parallel()

	allowedCases := []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "cr-buildbucket prod",
			raw:  "https://cr-buildbucket.appspot.com/build/87654321",
			want: "https://cr-buildbucket.appspot.com/build/87654321",
		},
		{
			name: "cr-buildbucket dev",
			raw:  "https://cr-buildbucket-dev.appspot.com/build/87654321",
			want: "https://cr-buildbucket-dev.appspot.com/build/87654321",
		},
		{
			name: "ci.chromium.org",
			raw:  "https://ci.chromium.org/b/87654321",
			want: "https://ci.chromium.org/b/87654321",
		},
		{
			name: "luci-milo prod",
			raw:  "https://luci-milo.appspot.com/b/87654321",
			want: "https://luci-milo.appspot.com/b/87654321",
		},
		{
			name: "luci-milo dev",
			raw:  "https://luci-milo-dev.appspot.com/b/87654321",
			want: "https://luci-milo-dev.appspot.com/b/87654321",
		},
		{
			name: "uppercase allowed host",
			raw:  "https://CR-BUILDBUCKET.APPSPOT.COM/build/123",
			want: "https://CR-BUILDBUCKET.APPSPOT.COM/build/123",
		},
	}

	rejectedCases := []struct {
		name    string
		logDesc *logpb.LogStreamDescriptor
	}{
		{
			name:    "nil logDesc",
			logDesc: nil,
		},
		{
			name:    "empty viewer_url",
			logDesc: &logpb.LogStreamDescriptor{Tags: map[string]string{viewer.LogDogViewerURLTag: ""}},
		},
		{
			name:    "disallowed host",
			logDesc: &logpb.LogStreamDescriptor{Tags: map[string]string{viewer.LogDogViewerURLTag: "https://phish.example/fake-milo"}},
		},
		{
			name:    "non-HTTPS scheme",
			logDesc: &logpb.LogStreamDescriptor{Tags: map[string]string{viewer.LogDogViewerURLTag: "http://cr-buildbucket.appspot.com/build/123"}},
		},
		{
			name:    "protocol-relative URL",
			logDesc: &logpb.LogStreamDescriptor{Tags: map[string]string{viewer.LogDogViewerURLTag: "//phish.example/fake"}},
		},
		{
			name:    "javascript URI",
			logDesc: &logpb.LogStreamDescriptor{Tags: map[string]string{viewer.LogDogViewerURLTag: "javascript:alert(1)"}},
		},
		{
			name:    "opaque https URL",
			logDesc: &logpb.LogStreamDescriptor{Tags: map[string]string{viewer.LogDogViewerURLTag: "https:ci.chromium.org/b/123"}},
		},
		{
			name:    "userinfo host spoofing",
			logDesc: &logpb.LogStreamDescriptor{Tags: map[string]string{viewer.LogDogViewerURLTag: "https://ci.chromium.org@phish.example/"}},
		},
		{
			name:    "userinfo on allowed host",
			logDesc: &logpb.LogStreamDescriptor{Tags: map[string]string{viewer.LogDogViewerURLTag: "https://user@ci.chromium.org/b/123"}},
		},
		{
			name:    "non-standard port",
			logDesc: &logpb.LogStreamDescriptor{Tags: map[string]string{viewer.LogDogViewerURLTag: "https://ci.chromium.org:8443/b/123"}},
		},
		{
			name:    "subdomain of allowed host",
			logDesc: &logpb.LogStreamDescriptor{Tags: map[string]string{viewer.LogDogViewerURLTag: "https://evil.ci.chromium.org/b/123"}},
		},
		{
			name:    "suffix attack on allowed host",
			logDesc: &logpb.LogStreamDescriptor{Tags: map[string]string{viewer.LogDogViewerURLTag: "https://ci.chromium.org.evil.com/b/123"}},
		},
		{
			name:    "broken standalone LED URL with empty host",
			logDesc: &logpb.LogStreamDescriptor{Tags: map[string]string{viewer.LogDogViewerURLTag: "https:///build/0"}},
		},
	}

	renderHeader := func(t *testing.T, data logData) string {
		t.Helper()
		c, _ := ct.Install(t.Context())
		resp := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/logs/proj-foo/testing/+/foo/bar", nil).WithContext(c)
		writeHTMLHeader(&router.Context{
			Writer:  resp,
			Request: req,
		}, data)
		return resp.Body.String()
	}

	for _, tc := range allowedCases {
		t.Run("allows "+tc.name, func(t *testing.T) {
			data := logData{
				logDesc: &logpb.LogStreamDescriptor{
					Tags: map[string]string{viewer.LogDogViewerURLTag: tc.raw},
				},
			}
			assert.Loosely(t, data.viewerURL(), should.Equal(tc.want), truth.Explain("case %s", tc.name))

			body := renderHeader(t, data)
			assert.Loosely(t, body, should.ContainSubstring(fmt.Sprintf(`<a href="%s">Back to build</a>`, template.HTMLEscapeString(tc.want))))
		})
	}

	for _, tc := range rejectedCases {
		t.Run("rejects "+tc.name, func(t *testing.T) {
			data := logData{logDesc: tc.logDesc}
			assert.Loosely(t, data.viewerURL(), should.BeEmpty, truth.Explain("case %s", tc.name))

			body := renderHeader(t, data)
			assert.Loosely(t, strings.Contains(body, "Back to build"), should.BeFalse, truth.Explain("case %s should omit Back to build link", tc.name))
		})
	}
}

func TestWriteErrorPage(t *testing.T) {
	t.Parallel()

	renderError := func(t *testing.T, err error, format string) *httptest.ResponseRecorder {
		t.Helper()
		c, _ := ct.Install(t.Context())
		resp := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/logs/proj-foo/testing/+/foo/bar", nil).WithContext(c)
		writeErrorPage(&router.Context{
			Writer:  resp,
			Request: req,
		}, err, logData{options: userOptions{format: format}})
		return resp
	}

	notFoundErr := errors.Fmt("start fetch: %w", status.Error(codes.NotFound, "stream path not found"))
	const wantNotFoundMsg = "Log stream not found. It may be empty or expired."

	t.Run("NotFound HTML", func(t *testing.T) {
		resp := renderError(t, notFoundErr, formatHTMLFull)
		assert.Loosely(t, resp.Code, should.Equal(http.StatusNotFound))
		assert.Loosely(t, resp.Body.String(), should.ContainSubstring(wantNotFoundMsg))
		assert.Loosely(t, resp.Body.String(), should.NotContainSubstring("start fetch"))
	})

	t.Run("NotFound raw", func(t *testing.T) {
		resp := renderError(t, notFoundErr, formatRAW)
		assert.Loosely(t, resp.Code, should.Equal(http.StatusNotFound))
		assert.Loosely(t, resp.Body.String(), should.Equal(wantNotFoundMsg))
	})

	t.Run("PermissionDenied raw", func(t *testing.T) {
		err := errors.Fmt("start fetch: %w", status.Error(codes.PermissionDenied, "access denied"))
		resp := renderError(t, err, formatRAW)
		assert.Loosely(t, resp.Code, should.Equal(http.StatusForbidden))
		assert.Loosely(t, resp.Body.String(), should.ContainSubstring("ERROR: start fetch:"))
	})
}
