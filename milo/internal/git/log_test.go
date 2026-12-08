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

package git

import (
	"context"
	"encoding/hex"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/golang/mock/gomock"
	"github.com/gomodule/redigo/redis"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/proto"
	gitpb "go.chromium.org/luci/common/proto/git"
	gitilespb "go.chromium.org/luci/common/proto/gitiles"
	"go.chromium.org/luci/common/proto/gitiles/mock_gitiles"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/redisconn"

	"go.chromium.org/luci/milo/internal/git/gitacls"
	configpb "go.chromium.org/luci/milo/proto/config"
)

func TestLog(t *testing.T) {
	t.Parallel()

	const host = "limited.googlesource.com"

	fakeCommits := make([]*gitpb.Commit, 255)
	commitID := make([]byte, 20)
	commitID[0] = 255
	for i := range fakeCommits {
		fakeCommits[i] = &gitpb.Commit{Id: hex.EncodeToString(commitID)}
		if i > 0 {
			fakeCommits[i-1].Parents = []string{fakeCommits[i].Id}
		}

		commitID[0]--
	}

	type logFixture struct {
		c           context.Context
		gitilesMock *mock_gitiles.MockGitilesClient
		impl        implementation
		cAllowed    context.Context
		cDenied     context.Context
	}

	setup := func(t *testing.T) *logFixture {
		t.Helper()
		c := memory.Use(context.Background())

		// Set up a test redis server.
		s, err := miniredis.Run()
		assert.Loosely(t, err, should.BeNil)
		t.Cleanup(s.Close)
		c = redisconn.UsePool(c, &redis.Pool{
			Dial: func() (redis.Conn, error) {
				return redis.Dial("tcp", s.Addr())
			},
		})

		ctl := gomock.NewController(t)
		t.Cleanup(ctl.Finish)
		gitilesMock := mock_gitiles.NewMockGitilesClient(ctl)

		acls, err := gitacls.FromConfig(c, []*configpb.Settings_SourceAcls{
			{Hosts: []string{host}, Readers: []string{"allowed@example.com"}},
		})
		assert.Loosely(t, err, should.BeNil)
		impl := implementation{mockGitiles: gitilesMock, acls: acls}
		c = Use(c, &impl)
		cAllowed := auth.WithState(c, &authtest.FakeState{Identity: "user:allowed@example.com"})
		cDenied := auth.WithState(c, &authtest.FakeState{Identity: identity.AnonymousIdentity})

		return &logFixture{
			c:           c,
			gitilesMock: gitilesMock,
			impl:        impl,
			cAllowed:    cAllowed,
			cDenied:     cDenied,
		}
	}

	t.Run("cold cache", func(t *testing.T) {
		t.Run("ACLs respected", func(t *testing.T) {
			f := setup(t)
			_, err := f.impl.Log(f.cDenied, host, "project", "refs/heads/main", &LogOptions{Limit: 50})
			assert.Loosely(t, err.Error(), should.ContainSubstring("not logged in"))
		})

		setupWarmCache := func(t *testing.T) (*logFixture, *gitilespb.LogResponse) {
			t.Helper()
			f := setup(t)
			req := &gitilespb.LogRequest{
				Project:    "project",
				Committish: "refs/heads/main",
				PageSize:   100,
			}
			res := &gitilespb.LogResponse{
				Log: fakeCommits[1:101], // return 100 commits
			}
			f.gitilesMock.EXPECT().Log(gomock.Any(), proto.MatcherEqual(req)).Return(res, nil)

			commits, err := f.impl.Log(f.cAllowed, host, "project", "refs/heads/main", &LogOptions{Limit: 100})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, commits, should.Match(res.Log))
			return f, res
		}

		// Now that we have something in cache, call Log with cached commits.
		// gitiles.Log was already called maximum number of times, which is 1,
		// so another call with cause a test failure.

		t.Run("ACLs respected even with cache", func(t *testing.T) {
			f, _ := setupWarmCache(t)
			_, err := f.impl.Log(f.cDenied, host, "project", "refs/heads/main", &LogOptions{Limit: 50})
			assert.Loosely(t, err.Error(), should.ContainSubstring("not logged in"))
		})

		t.Run("with exactly one last commit not in cache", func(t *testing.T) {
			f, _ := setupWarmCache(t)
			req2 := &gitilespb.LogRequest{
				Project:    "project",
				Committish: fakeCommits[100].Id,
				PageSize:   100, // we always fetch 100
			}
			res2 := &gitilespb.LogResponse{
				Log: fakeCommits[100:200],
			}
			f.gitilesMock.EXPECT().Log(gomock.Any(), proto.MatcherEqual(req2)).Return(res2, nil)
			commits, err := f.impl.Log(f.cAllowed, host, "project", "refs/heads/main", &LogOptions{Limit: 101})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, commits, should.Match(fakeCommits[1:102]))
		})

		t.Run("with exactly the proceeding commit not in cache", func(t *testing.T) {
			f, _ := setupWarmCache(t)
			req2 := &gitilespb.LogRequest{
				Project:    "project",
				Committish: fakeCommits[51].Id,
				PageSize:   100, // we always fetch 100
			}
			res2 := &gitilespb.LogResponse{
				Log: fakeCommits[51:150],
			}
			f.gitilesMock.EXPECT().Log(gomock.Any(), proto.MatcherEqual(req2)).Return(res2, nil).Times(0)
			commits, err := f.impl.Log(f.cAllowed, host, "project", fakeCommits[51].Id, &LogOptions{Limit: 50})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, commits, should.Match(fakeCommits[51:101]))
		})

		t.Run("with ref in cache", func(t *testing.T) {
			f, res := setupWarmCache(t)
			commits, err := f.impl.Log(f.cAllowed, host, "project", "refs/heads/main", &LogOptions{Limit: 50})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, commits, should.Match(res.Log[:50]))
		})

		t.Run("with top commit in cache", func(t *testing.T) {
			f, res := setupWarmCache(t)
			commits, err := f.impl.Log(f.cAllowed, host, "project", fakeCommits[1].Id, &LogOptions{Limit: 50})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, commits, should.Match(res.Log[:50]))
		})

		t.Run("with ancestor commit in cache", func(t *testing.T) {
			f, res := setupWarmCache(t)
			commits, err := f.impl.Log(f.cAllowed, host, "project", fakeCommits[2].Id, &LogOptions{Limit: 50})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, commits, should.Match(res.Log[1:51]))
		})

		t.Run("with second ancestor commit in cache", func(t *testing.T) {
			f, res := setupWarmCache(t)
			commits, err := f.impl.Log(f.cAllowed, host, "project", fakeCommits[3].Id, &LogOptions{Limit: 50})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, commits, should.Match(res.Log[2:52]))
		})

		t.Run("min is honored", func(t *testing.T) {
			f, _ := setupWarmCache(t)
			req2 := &gitilespb.LogRequest{
				Project:    "project",
				Committish: fakeCommits[2].Id,
				PageSize:   100,
			}
			res2 := &gitilespb.LogResponse{
				Log: fakeCommits[2:102],
			}
			f.gitilesMock.EXPECT().Log(gomock.Any(), proto.MatcherEqual(req2)).Return(res2, nil)

			commits, err := f.impl.Log(f.cAllowed, host, "project", fakeCommits[2].Id, &LogOptions{Limit: 100})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, commits, should.HaveLength(100))
			assert.Loosely(t, commits, should.Match(res2.Log))
		})

		t.Run("request of item not in cache", func(t *testing.T) {
			f, _ := setupWarmCache(t)
			req2 := &gitilespb.LogRequest{
				Project:    "project",
				Committish: fakeCommits[101].Id,
				PageSize:   100,
			}
			res2 := &gitilespb.LogResponse{
				Log: fakeCommits[101:201],
			}
			f.gitilesMock.EXPECT().Log(gomock.Any(), proto.MatcherEqual(req2)).Return(res2, nil)
			commits, err := f.impl.Log(f.cAllowed, host, "project", fakeCommits[101].Id, &LogOptions{Limit: 50})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, commits, should.HaveLength(50))
			assert.Loosely(t, commits, should.Match(res2.Log[:50]))
		})

		t.Run("do not update cache entries that have more info", func(t *testing.T) {
			f, _ := setupWarmCache(t)
			refCacheKey := (&logReq{
				host:    host,
				project: "project",
			}).mkCacheKey(f.c, "refs/heads/main")

			conn, err := redisconn.Get(f.c)
			assert.Loosely(t, err, should.BeNil)
			defer conn.Close()
			_, err = conn.Do("DEL", refCacheKey)
			assert.Loosely(t, err, should.BeNil)

			req2 := &gitilespb.LogRequest{
				Project:    "project",
				Committish: "refs/heads/main",
				PageSize:   100,
			}
			res2 := &gitilespb.LogResponse{
				Log: fakeCommits[:100],
			}
			f.gitilesMock.EXPECT().Log(gomock.Any(), proto.MatcherEqual(req2)).Return(res2, nil)
			commits, err := f.impl.Log(f.cAllowed, host, "project", "refs/heads/main", &LogOptions{Limit: 50})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, commits, should.Match(res2.Log[:50]))
		})
	})

	t.Run("paging", func(t *testing.T) {
		f := setup(t)
		req1 := &gitilespb.LogRequest{
			Project:    "project",
			Committish: "refs/heads/main",
			PageSize:   100,
		}
		res1 := &gitilespb.LogResponse{
			Log: fakeCommits[:100],
		}
		req2 := &gitilespb.LogRequest{
			Project:    "project",
			Committish: res1.Log[len(res1.Log)-1].Id,
			PageSize:   100, // we always fetch 100
		}
		res2 := &gitilespb.LogResponse{
			Log: fakeCommits[99:199],
		}
		f.gitilesMock.EXPECT().Log(gomock.Any(), proto.MatcherEqual(req1)).Return(res1, nil)
		f.gitilesMock.EXPECT().Log(gomock.Any(), proto.MatcherEqual(req2)).Return(res2, nil)

		commits, err := f.impl.Log(f.cAllowed, host, "project", "refs/heads/main", &LogOptions{Limit: 150})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, commits, should.Match(fakeCommits[:150]))
	})
}
