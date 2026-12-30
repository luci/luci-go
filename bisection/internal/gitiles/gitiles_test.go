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

package gitiles

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	buildbucketpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/bisection/util"
)

type recordedRequest struct {
	url    string
	params map[string]string
}

type flakyGitilesClient struct {
	calls     int
	requests  []recordedRequest
	responses []struct {
		data string
		err  error
	}
}

func (f *flakyGitilesClient) sendRequest(c context.Context, url string, params map[string]string) (string, error) {
	idx := f.calls
	f.calls++
	f.requests = append(f.requests, recordedRequest{url: url, params: params})
	if len(f.responses) == 0 {
		return "", fmt.Errorf("unexpected gitiles request to %s", url)
	}
	if idx >= len(f.responses) {
		idx = len(f.responses) - 1
	}
	return f.responses[idx].data, f.responses[idx].err
}

func TestGetChangeLogs(t *testing.T) {
	t.Parallel()

	setup := func() context.Context {
		ctx, tc := testclock.UseTime(context.Background(), testclock.TestRecentTimeUTC)
		tc.SetTimerCallback(func(d time.Duration, tmr clock.Timer) {
			tc.Add(d)
		})
		return ctx
	}

	validResp := ")]}'\n" + `{"log":[{"commit":"abc123"}]}`

	t.Run("retries transient 504 and succeeds", func(t *testing.T) {
		ctx := setup()
		client := &flakyGitilesClient{
			responses: []struct {
				data string
				err  error
			}{
				{err: transient.Tag.Apply(fmt.Errorf("Bad response code: 504"))},
				{err: transient.Tag.Apply(fmt.Errorf("Bad response code: 504"))},
				{data: validResp},
			},
		}
		c := context.WithValue(ctx, MockedGitilesClientKey, client)
		logs, err := GetChangeLogs(c, "https://chromium.googlesource.com/chromium/src", "rev1", "rev2")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(logs), should.Equal(1))
		assert.Loosely(t, logs[0].Commit, should.Equal("abc123"))
		assert.Loosely(t, client.calls, should.Equal(3))
	})

	t.Run("retries 404 replication lag and succeeds", func(t *testing.T) {
		ctx := setup()
		client := &flakyGitilesClient{
			responses: []struct {
				data string
				err  error
			}{
				{err: util.HTTPStatusTag.ApplyValue(fmt.Errorf("Bad response code: 404"), http.StatusNotFound)},
				{data: validResp},
			},
		}
		c := context.WithValue(ctx, MockedGitilesClientKey, client)
		logs, err := GetChangeLogs(c, "https://chromium.googlesource.com/chromium/src", "rev1", "rev2")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(logs), should.Equal(1))
		assert.Loosely(t, client.calls, should.Equal(2))
	})

	t.Run("does not retry non-transient 403", func(t *testing.T) {
		ctx := setup()
		client := &flakyGitilesClient{
			responses: []struct {
				data string
				err  error
			}{
				{err: util.HTTPStatusTag.ApplyValue(fmt.Errorf("Bad response code: 403"), http.StatusForbidden)},
				{data: validResp},
			},
		}
		c := context.WithValue(ctx, MockedGitilesClientKey, client)
		_, err := GetChangeLogs(c, "https://chromium.googlesource.com/chromium/src", "rev1", "rev2")
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, client.calls, should.Equal(1))
	})

	t.Run("returns error after exhausting retries", func(t *testing.T) {
		ctx := setup()
		client := &flakyGitilesClient{
			responses: []struct {
				data string
				err  error
			}{
				{err: util.HTTPStatusTag.ApplyValue(fmt.Errorf("Bad response code: 404"), http.StatusNotFound)},
			},
		}
		c := context.WithValue(ctx, MockedGitilesClientKey, client)
		_, err := GetChangeLogs(c, "https://chromium.googlesource.com/chromium/src", "rev1", "rev2")
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, client.calls, should.Equal(11))
	})
}

func TestGitilesValidationAndVerifyCommitInRef(t *testing.T) {
	t.Parallel()

	t.Run("GetChangeLogs rejects unsafe repo URL, revisions, and pagination tokens", func(t *testing.T) {
		t.Parallel()
		ctx := MockedGitilesClientContext(context.Background(), nil)
		_, err := GetChangeLogs(ctx, "https://attacker.example.com/chromium/src", "rev1", "rev2")
		assert.ErrIsLike(t, err, "unsupported gitiles host")

		_, err = GetChangeLogs(ctx, "https://chromium.googlesource.com:/chromium/src", "rev1", "rev2")
		assert.ErrIsLike(t, err, "invalid gitiles repo URL")

		_, err = GetChangeLogs(ctx, "https://chromium.googlesource.com/chromium/../secret", "rev1", "rev2")
		assert.ErrIsLike(t, err, "invalid path segment")

		_, err = GetChangeLogs(ctx, "https://chromium.googlesource.com/chromium/src?x=1", "rev1", "rev2")
		assert.ErrIsLike(t, err, "invalid gitiles repo URL")

		_, err = GetChangeLogs(ctx, "https://chromium.googlesource.com/chromium/src", "rev1..rev2", "rev3")
		assert.ErrIsLike(t, err, "invalid start revision")

		_, err = GetChangeLogs(ctx, "https://chromium.googlesource.com/chromium/src", "rev1.", "rev2")
		assert.ErrIsLike(t, err, "invalid start revision")

		_, err = GetChangeLogs(ctx, "https://chromium.googlesource.com/chromium/src", "-flag", "rev2")
		assert.ErrIsLike(t, err, "invalid start revision")

		ctxBadNext := MockedGitilesClientContext(context.Background(), map[string]string{
			"https://chromium.googlesource.com/chromium/src/+log/rev1..rev2": ")]}'\n{\"log\":[],\"next\":\"../bad\"}",
		})
		_, err = GetChangeLogs(ctxBadNext, "https://chromium.googlesource.com/chromium/src", "rev1", "rev2")
		assert.ErrIsLike(t, err, "invalid pagination token")
	})

	t.Run("DownloadFile and GetDirectoryTree reject unsafe paths", func(t *testing.T) {
		t.Parallel()
		ctx := MockedGitilesClientContext(context.Background(), nil)
		_, err := DownloadFile(ctx, "https://chromium.googlesource.com/chromium/src", "rev1", "../secret")
		assert.ErrIsLike(t, err, "invalid gitiles path")

		_, err = DownloadFile(ctx, "https://chromium.googlesource.com/chromium/src", "rev1", "")
		assert.ErrIsLike(t, err, "invalid gitiles path")

		_, err = GetDirectoryTree(ctx, "https://chromium.googlesource.com/chromium/src", "rev1", "dir/../secret")
		assert.ErrIsLike(t, err, "invalid gitiles path")

		_, err = GetDirectoryTree(ctx, "https://chromium.googlesource.com/chromium/src", "rev1", "dir?x=1")
		assert.ErrIsLike(t, err, "invalid gitiles path")
	})

	t.Run("VerifyCommitInRef", func(t *testing.T) {
		t.Parallel()
		const (
			repoURL = "https://chromium.googlesource.com/chromium/src"
			tipOID  = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		)

		t.Run("succeeds when commit is an ancestor of ref and records exact requests", func(t *testing.T) {
			t.Parallel()
			client := &flakyGitilesClient{
				responses: []struct {
					data string
					err  error
				}{
					{data: tipOID + " refs/heads/main\n"},
					{data: ")]}'\n{\"log\":[]}"},
				},
			}
			ctx := context.WithValue(context.Background(), MockedGitilesClientKey, client)
			err := VerifyCommitInRef(ctx, &buildbucketpb.GitilesCommit{
				Host:    "CHROMIUM.googlesource.com",
				Project: "chromium/src",
				Ref:     "refs/heads/main",
				Id:      "abc123",
			})
			assert.NoErr(t, err)
			assert.That(t, client.calls, should.Equal(2))
			assert.That(t, client.requests[0].url, should.Equal(repoURL+"/+refs/heads/main"))
			assert.That(t, client.requests[0].params, should.Match(map[string]string{"format": "text"}))
			assert.That(t, client.requests[1].url, should.Equal(repoURL+"/+log/"+tipOID+"..abc123"))
			assert.That(t, client.requests[1].params, should.Match(map[string]string{"n": "1", "format": "json"}))
		})

		t.Run("succeeds for valid nested branch ref", func(t *testing.T) {
			t.Parallel()
			ctx := MockedGitilesClientContext(context.Background(), MockBranchAncestry(repoURL, "refs/heads/releases/f20", tipOID, "abc123"))
			err := VerifyCommitInRef(ctx, &buildbucketpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Ref:     "refs/heads/releases/f20",
				Id:      "abc123",
			})
			assert.NoErr(t, err)
		})

		t.Run("rejects nonexistent nested ref under existing branch", func(t *testing.T) {
			t.Parallel()
			client := &flakyGitilesClient{
				responses: []struct {
					data string
					err  error
				}{
					{data: ""},
					{data: ")]}'\n{\"log\":[]}"},
				},
			}
			ctx := context.WithValue(context.Background(), MockedGitilesClientKey, client)
			err := VerifyCommitInRef(ctx, &buildbucketpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Ref:     "refs/heads/main/x",
				Id:      "0123456789abcdef0123456789abcdef01234567",
			})
			assert.ErrIsLike(t, err, `ref "refs/heads/main/x" not found`)
			assert.That(t, client.calls, should.Equal(1))
			assert.That(t, client.requests[0].url, should.Equal(repoURL+"/+refs/heads/main/x"))
		})

		t.Run("rejects directory prefix ref and invalid or conflicting object IDs", func(t *testing.T) {
			t.Parallel()
			ctx := MockedGitilesClientContext(context.Background(), map[string]string{
				repoURL + "/+refs/heads/infra":    tipOID + " refs/heads/infra/config\n",
				repoURL + "/+refs/heads/badoid":   "not-a-hex-oid refs/heads/badoid\n",
				repoURL + "/+refs/heads/conflict": tipOID + " refs/heads/conflict\nbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb refs/heads/conflict\n",
			})
			err := VerifyCommitInRef(ctx, &buildbucketpb.GitilesCommit{
				Host: "chromium.googlesource.com", Project: "chromium/src", Ref: "refs/heads/infra", Id: "abc123",
			})
			assert.ErrIsLike(t, err, `ref "refs/heads/infra" not found`)

			err = VerifyCommitInRef(ctx, &buildbucketpb.GitilesCommit{
				Host: "chromium.googlesource.com", Project: "chromium/src", Ref: "refs/heads/badoid", Id: "abc123",
			})
			assert.ErrIsLike(t, err, "invalid object ID")

			err = VerifyCommitInRef(ctx, &buildbucketpb.GitilesCommit{
				Host: "chromium.googlesource.com", Project: "chromium/src", Ref: "refs/heads/conflict", Id: "abc123",
			})
			assert.ErrIsLike(t, err, "conflicting object IDs")
		})

		t.Run("rejects commit not reachable from ref", func(t *testing.T) {
			t.Parallel()
			ctx := MockedGitilesClientContext(context.Background(), map[string]string{
				repoURL + "/+refs/heads/main":              tipOID + " refs/heads/main\n",
				repoURL + "/+log/" + tipOID + "..bad0c0de": ")]}'\n{\"log\":[{\"commit\":\"bad0c0de\"}]}",
			})
			err := VerifyCommitInRef(ctx, &buildbucketpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Ref:     "refs/heads/main",
				Id:      "bad0c0de",
			})
			assert.ErrIsLike(t, err, "not reachable from ref")
		})

		t.Run("rejects non-empty next token even when log is empty", func(t *testing.T) {
			t.Parallel()
			ctx := MockedGitilesClientContext(context.Background(), map[string]string{
				repoURL + "/+refs/heads/main":              tipOID + " refs/heads/main\n",
				repoURL + "/+log/" + tipOID + "..bad0c0de": ")]}'\n{\"log\":[],\"next\":\"deadbeef\"}",
			})
			err := VerifyCommitInRef(ctx, &buildbucketpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Ref:     "refs/heads/main",
				Id:      "bad0c0de",
			})
			assert.ErrIsLike(t, err, "not reachable from ref")
		})

		t.Run("rejects response missing log field", func(t *testing.T) {
			t.Parallel()
			ctx := MockedGitilesClientContext(context.Background(), map[string]string{
				repoURL + "/+refs/heads/main":            tipOID + " refs/heads/main\n",
				repoURL + "/+log/" + tipOID + "..abc123": ")]}'\n{}",
			})
			err := VerifyCommitInRef(ctx, &buildbucketpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Ref:     "refs/heads/main",
				Id:      "abc123",
			})
			assert.ErrIsLike(t, err, "missing log field")
		})

		t.Run("does not retry 404 on ref or log lookup", func(t *testing.T) {
			t.Parallel()
			ctx, tc := testclock.UseTime(context.Background(), testclock.TestRecentTimeUTC)
			tc.SetTimerCallback(func(d time.Duration, tmr clock.Timer) {
				tc.Add(d)
			})
			refClient := &flakyGitilesClient{
				responses: []struct {
					data string
					err  error
				}{
					{err: util.HTTPStatusTag.ApplyValue(fmt.Errorf("Bad response code: 404"), http.StatusNotFound)},
					{data: tipOID + " refs/heads/main\n"},
				},
			}
			err := VerifyCommitInRef(context.WithValue(ctx, MockedGitilesClientKey, refClient), &buildbucketpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Ref:     "refs/heads/main",
				Id:      "missing123",
			})
			assert.ErrIsLike(t, err, "404")
			assert.That(t, refClient.calls, should.Equal(1))

			logClient := &flakyGitilesClient{
				responses: []struct {
					data string
					err  error
				}{
					{data: tipOID + " refs/heads/main\n"},
					{err: util.HTTPStatusTag.ApplyValue(fmt.Errorf("Bad response code: 404"), http.StatusNotFound)},
					{data: ")]}'\n{\"log\":[]}"},
				},
			}
			err = VerifyCommitInRef(context.WithValue(ctx, MockedGitilesClientKey, logClient), &buildbucketpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Ref:     "refs/heads/main",
				Id:      "missing123",
			})
			assert.ErrIsLike(t, err, "404")
			assert.That(t, logClient.calls, should.Equal(2))
		})

		t.Run("retries transient error", func(t *testing.T) {
			t.Parallel()
			ctx, tc := testclock.UseTime(context.Background(), testclock.TestRecentTimeUTC)
			tc.SetTimerCallback(func(d time.Duration, tmr clock.Timer) {
				tc.Add(d)
			})
			client := &flakyGitilesClient{
				responses: []struct {
					data string
					err  error
				}{
					{err: transient.Tag.Apply(fmt.Errorf("Bad response code: 500"))},
					{data: tipOID + " refs/heads/main\n"},
					{err: transient.Tag.Apply(fmt.Errorf("Bad response code: 500"))},
					{data: ")]}'\n{\"log\":[]}"},
				},
			}
			ctx = context.WithValue(ctx, MockedGitilesClientKey, client)
			err := VerifyCommitInRef(ctx, &buildbucketpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Ref:     "refs/heads/main",
				Id:      "abc123",
			})
			assert.NoErr(t, err)
			assert.That(t, client.calls, should.Equal(4))
		})

		t.Run("rejects invalid refs without contacting Gitiles", func(t *testing.T) {
			t.Parallel()
			client := &flakyGitilesClient{}
			ctx := context.WithValue(context.Background(), MockedGitilesClientKey, client)
			for _, ref := range []string{"heads/main", "refs/heads/main/../../x"} {
				err := VerifyCommitInRef(ctx, &buildbucketpb.GitilesCommit{
					Host:    "chromium.googlesource.com",
					Project: "chromium/src",
					Ref:     ref,
					Id:      "bad0c0de",
				})
				assert.ErrIsLike(t, err, "invalid gitiles ref")
			}
			assert.That(t, client.calls, should.Equal(0))
		})
	})
}
