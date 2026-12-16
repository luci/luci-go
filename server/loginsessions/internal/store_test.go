// Copyright 2022 The LUCI Authors.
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

package internal

import (
	"context"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"

	"go.chromium.org/luci/server/loginsessions/internal/statepb"
)

func testStore(t *testing.T, setup func(t *testing.T) (context.Context, SessionStore)) {
	t.Helper()

	t.Run("Create", func(t *testing.T) {
		ctx, store := setup(t)
		assert.Loosely(t, store.Create(ctx, &statepb.LoginSession{Id: "session-0"}), should.BeNil)
		assert.Loosely(t, store.Create(ctx, &statepb.LoginSession{Id: "session-0"}), should.NotBeNil)
	})

	t.Run("Get", func(t *testing.T) {
		ctx, store := setup(t)
		stored := &statepb.LoginSession{
			Id:                     "session-0",
			OauthS256CodeChallenge: "some-string",
		}
		assert.Loosely(t, store.Create(ctx, stored), should.BeNil)

		session, err := store.Get(ctx, "session-0")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, session, should.Match(stored))

		session, err = store.Get(ctx, "another")
		assert.Loosely(t, err, should.Equal(ErrNoSession))
		assert.Loosely(t, session, should.BeNil)
	})

	t.Run("Update", func(t *testing.T) {
		ctx, store := setup(t)
		stored := &statepb.LoginSession{
			Id:                     "session-0",
			OauthS256CodeChallenge: "some-string",
		}
		assert.Loosely(t, store.Create(ctx, stored), should.BeNil)

		unchanged, err := store.Update(ctx, "session-0", func(session *statepb.LoginSession) {
			assert.Loosely(t, session, should.Match(stored))
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, unchanged, should.Match(stored))

		updated, err := store.Update(ctx, "session-0", func(session *statepb.LoginSession) {
			session.OauthS256CodeChallenge = "updated-string"
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, updated, should.Match(&statepb.LoginSession{
			Id:                     "session-0",
			OauthS256CodeChallenge: "updated-string",
		}))

		fetched, err := store.Get(ctx, "session-0")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, fetched, should.Match(updated))
	})

	t.Run("Update missing", func(t *testing.T) {
		ctx, store := setup(t)
		_, err := store.Update(ctx, "session-0", func(*statepb.LoginSession) {
			panic("must not be called")
		})
		assert.Loosely(t, err, should.Equal(ErrNoSession))
	})

	t.Run("Update ID change", func(t *testing.T) {
		ctx, store := setup(t)
		assert.Loosely(t, store.Create(ctx, &statepb.LoginSession{
			Id:                     "session-0",
			OauthS256CodeChallenge: "some-string",
		}), should.BeNil)

		assert.Loosely(t, func() {
			store.Update(ctx, "session-0", func(session *statepb.LoginSession) {
				session.Id = "another"
			})
		}, should.Panic)
	})
}

func TestMemorySessionStore(t *testing.T) {
	t.Parallel()

	testStore(t, func(t *testing.T) (context.Context, SessionStore) {
		t.Helper()
		return context.Background(), &MemorySessionStore{}
	})
}

func TestDatastoreSessionStore(t *testing.T) {
	t.Parallel()

	now := testclock.TestRecentTimeUTC.Round(time.Millisecond)

	setup := func(t *testing.T) (context.Context, testclock.TestClock, *DatastoreSessionStore) {
		t.Helper()
		ctx, tc := testclock.UseTime(memory.Use(context.Background()), now)
		datastore.GetTestable(ctx).Consistent(true)
		return ctx, tc, &DatastoreSessionStore{}
	}

	testStore(t, func(t *testing.T) (context.Context, SessionStore) {
		t.Helper()
		ctx, _, store := setup(t)
		return ctx, store
	})

	t.Run("Cleanup", func(t *testing.T) {
		ctx, tc, store := setup(t)

		put := func(id string, dur time.Duration) {
			assert.Loosely(t, store.Create(ctx, &statepb.LoginSession{
				Id:     id,
				Expiry: timestamppb.New(now.Add(dur)),
			}), should.BeNil)
		}

		put("keep", time.Minute)
		put("delete-1", time.Second)

		// Make sure changing Expiry also moves the cleanup deadline.
		put("delete-2", time.Minute)
		_, err := store.Update(ctx, "delete-2", func(s *statepb.LoginSession) {
			s.Expiry = timestamppb.New(now.Add(time.Second))
		})
		assert.Loosely(t, err, should.BeNil)

		tc.Add(sessionCleanupDelay + 2*time.Second)
		assert.Loosely(t, store.Cleanup(ctx), should.BeNil)

		get := func(id string) bool {
			_, err := store.Get(ctx, id)
			return err == nil
		}
		assert.Loosely(t, get("keep"), should.BeTrue)
		assert.Loosely(t, get("delete-1"), should.BeFalse)
		assert.Loosely(t, get("delete-2"), should.BeFalse)
	})
}
