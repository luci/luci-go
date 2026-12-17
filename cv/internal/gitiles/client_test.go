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
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
	"google.golang.org/grpc/codes"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	gitilespb "go.chromium.org/luci/common/proto/gitiles"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/caching"
)

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestMakeClientValidation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		host        string
		luciProject string
		errLike     string
	}{
		{"invalid host", "fake-googlesource.com", "chromium", "not a valid Gitiles host"},
		{"empty luciProject", "chromium.googlesource.com", "", "luciProject is empty"},
		{"swapped args", "chromium", "chromium.googlesource.com", "invalid luciProject"},
		{"slash in luciProject", "chromium.googlesource.com", "chromium/src", "invalid luciProject"},
	}

	factories := []struct {
		name string
		f    Factory
	}{
		{"prodFactory", NewFactory()},
		{"FakeFactory", NewFakeFactory()},
	}

	for _, fac := range factories {
		t.Run(fac.name, func(t *testing.T) {
			t.Parallel()
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					t.Parallel()
					c, err := fac.f.MakeClient(context.Background(), tc.host, tc.luciProject)
					assert.ErrIsLike(t, err, tc.errLike)
					assert.Loosely(t, c, should.BeNil)
				})
			}
		})
	}
}

func TestMakeClientDisablesFallbackToCVServiceAccount(t *testing.T) {
	t.Parallel()

	ctx, tc := testclock.UseTime(context.Background(), testclock.TestRecentTimeUTC)
	tc.SetTimerCallback(func(d time.Duration, timer clock.Timer) {
		if !testclock.HasTags(timer, clock.ContextDeadlineTag) {
			tc.Add(d)
		}
	})
	ctx = caching.WithEmptyProcessCache(ctx)

	const (
		tokenServerHost = "tokens.example.com"
		targetHost      = "chromium.googlesource.com"
		luciProject     = "test-proj"
	)

	var targetReqs []*http.Request
	ctx = auth.ModifyConfig(ctx, func(cfg auth.Config) auth.Config {
		cfg.AccessTokenProvider = func(_ context.Context, scopes []string) (*oauth2.Token, error) {
			return &oauth2.Token{
				AccessToken: "cv-service-account-token:" + strings.Join(scopes, ","),
				TokenType:   "Bearer",
				Expiry:      testclock.TestRecentTimeUTC.Add(time.Hour),
			}, nil
		}
		cfg.AnonymousTransport = func(context.Context) http.RoundTripper {
			return roundTripperFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == tokenServerHost && req.URL.Path == "/prpc/tokenserver.minter.TokenMinter/MintProjectToken" {
					hdr := make(http.Header)
					hdr.Set("X-Prpc-Grpc-Code", strconv.Itoa(int(codes.NotFound)))
					hdr.Set("Content-Type", "text/plain")
					return &http.Response{
						StatusCode: http.StatusNotFound,
						Header:     hdr,
						Body:       io.NopCloser(strings.NewReader("project identity not found")),
						Request:    req,
					}, nil
				}
				targetReqs = append(targetReqs, req)
				return &http.Response{
					StatusCode: http.StatusOK,
					Header:     make(http.Header),
					Body:       io.NopCloser(strings.NewReader(")]}'\n{\"log\":[]}")),
					Request:    req,
				}, nil
			})
		}
		return cfg
	})
	ctx = auth.WithState(ctx, &authtest.FakeState{
		FakeDB: authtest.NewFakeDB(
			authtest.MockTokenServiceURL("https://" + tokenServerHost),
		),
	})

	client, err := NewFactory().MakeClient(ctx, targetHost, luciProject)
	assert.NoErr(t, err)

	_, err = client.Log(ctx, &gitilespb.LogRequest{
		Project:    "chromium/src",
		Committish: "refs/heads/main",
		PageSize:   1,
	})
	assert.ErrIsLike(t, err, `project "test-proj" doesn't have a project-scoped account, can't act as this project`)
	assert.Loosely(t, targetReqs, should.BeEmpty)
}
