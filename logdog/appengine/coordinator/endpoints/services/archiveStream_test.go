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

package services

import (
	"context"
	"errors"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/filter/featureBreaker"
	ds "go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"

	logdog "go.chromium.org/luci/logdog/api/endpoints/coordinator/services/v1"
	"go.chromium.org/luci/logdog/appengine/coordinator"
	ct "go.chromium.org/luci/logdog/appengine/coordinator/coordinatorTest"
)

func TestArchiveStream(t *testing.T) {
	t.Parallel()

	type testFixture struct {
		c   context.Context
		env *ct.Environment
		svr logdog.ServicesServer
		tls *ct.TestStream
		now time.Time
		req *logdog.ArchiveStreamRequest
	}

	setup := func(t *testing.T) *testFixture {
		t.Helper()

		c, env := ct.Install(t.Context())

		svr := New(ServerSettings{NumQueues: 2})

		// Register a testing log stream with an archive tasked.
		env.AddProject(c, "proj-foo")
		tls := ct.MakeStream(c, "proj-foo", "some-realm", "testing/+/foo")
		tls.State.ArchivalKey = []byte("archival key")
		assert.Loosely(t, tls.State.ArchivalState(), should.Equal(coordinator.ArchiveTasked))
		if err := tls.Put(c); err != nil {
			panic(err)
		}

		// Advance the clock to differentiate updates from new stream.
		env.Clock.Add(time.Hour)
		now := ds.RoundTime(env.Clock.Now().UTC())

		req := &logdog.ArchiveStreamRequest{
			Project:       string(tls.Project),
			Id:            string(tls.Stream.ID),
			TerminalIndex: 13,
			LogEntryCount: 14,
			StreamUrl:     "gs://fake.stream",
			StreamSize:    10,
			IndexUrl:      "gs://fake.index",
			IndexSize:     20,
		}

		return &testFixture{
			c:   c,
			env: env,
			svr: svr,
			tls: tls,
			now: now,
			req: req,
		}
	}

	t.Run(`Returns Forbidden error if not a service.`, func(t *testing.T) {
		f := setup(t)
		_, err := f.svr.ArchiveStream(f.c, f.req)
		assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
	})

	t.Run(`When logged in as a service`, func(t *testing.T) {
		setupService := func(t *testing.T) *testFixture {
			t.Helper()
			f := setup(t)
			f.env.ActAsService()
			return f
		}

		t.Run(`Will mark the stream as archived.`, func(t *testing.T) {
			f := setupService(t)
			_, err := f.svr.ArchiveStream(f.c, f.req)
			assert.Loosely(t, err, should.BeNil)

			assert.Loosely(t, f.tls.Get(f.c), should.BeNil)
			assert.Loosely(t, f.tls.State.Terminated(), should.BeTrue)
			assert.Loosely(t, f.tls.State.ArchivalState(), should.Equal(coordinator.ArchivedComplete))

			assert.Loosely(t, f.tls.State.Updated, should.Match(f.now))
			assert.Loosely(t, f.tls.State.ArchivalKey, should.BeNil)
			assert.Loosely(t, f.tls.State.TerminatedTime, should.Match(f.now))
			assert.Loosely(t, f.tls.State.ArchivedTime, should.Match(f.now))
			assert.Loosely(t, f.tls.State.TerminalIndex, should.Equal(13))
			assert.Loosely(t, f.tls.State.ArchiveLogEntryCount, should.Equal(14))
			assert.Loosely(t, f.tls.State.ArchiveStreamURL, should.Equal("gs://fake.stream"))
			assert.Loosely(t, f.tls.State.ArchiveStreamSize, should.Equal(10))
			assert.Loosely(t, f.tls.State.ArchiveIndexURL, should.Equal("gs://fake.index"))
			assert.Loosely(t, f.tls.State.ArchiveIndexSize, should.Equal(20))
		})

		t.Run(`Will mark the stream as partially archived if not complete.`, func(t *testing.T) {
			f := setupService(t)
			f.req.LogEntryCount = 13

			_, err := f.svr.ArchiveStream(f.c, f.req)
			assert.Loosely(t, err, should.BeNil)

			assert.Loosely(t, f.tls.Get(f.c), should.BeNil)
			assert.Loosely(t, f.tls.State.Terminated(), should.BeTrue)
			assert.Loosely(t, f.tls.State.ArchivalState(), should.Equal(coordinator.ArchivedPartial))

			assert.Loosely(t, f.tls.State.Updated, should.Match(f.now))
			assert.Loosely(t, f.tls.State.ArchivalKey, should.BeNil)
			assert.Loosely(t, f.tls.State.TerminatedTime, should.Match(f.now))
			assert.Loosely(t, f.tls.State.ArchivedTime, should.Match(f.now))
			assert.Loosely(t, f.tls.State.TerminalIndex, should.Equal(13))
			assert.Loosely(t, f.tls.State.ArchiveLogEntryCount, should.Equal(13))
			assert.Loosely(t, f.tls.State.ArchiveStreamURL, should.Equal("gs://fake.stream"))
			assert.Loosely(t, f.tls.State.ArchiveStreamSize, should.Equal(10))
			assert.Loosely(t, f.tls.State.ArchiveIndexURL, should.Equal("gs://fake.index"))
			assert.Loosely(t, f.tls.State.ArchiveIndexSize, should.Equal(20))
		})

		t.Run(`Will refuse to process an invalid stream hash.`, func(t *testing.T) {
			f := setupService(t)
			f.req.Id = "!!!invalid!!!"
			_, err := f.svr.ArchiveStream(f.c, f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("Invalid ID"))
		})

		t.Run(`If index URL is missing, will refuse to mark the stream archived.`, func(t *testing.T) {
			f := setupService(t)
			f.req.IndexUrl = ""

			_, err := f.svr.ArchiveStream(f.c, f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})

		t.Run(`If stream URL is missing, will refuse to mark the stream archived.`, func(t *testing.T) {
			f := setupService(t)
			f.req.StreamUrl = ""

			_, err := f.svr.ArchiveStream(f.c, f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})

		t.Run(`If stream is already archived, will not update and return success.`, func(t *testing.T) {
			f := setupService(t)
			f.tls.State.TerminalIndex = 1337
			f.tls.State.ArchiveLogEntryCount = 42
			f.tls.State.ArchivedTime = f.now
			f.tls.State.TerminatedTime = f.now

			assert.Loosely(t, f.tls.State.Terminated(), should.BeTrue)
			assert.Loosely(t, f.tls.State.ArchivalState(), should.Equal(coordinator.ArchivedPartial))
			assert.Loosely(t, f.tls.Put(f.c), should.BeNil)

			_, err := f.svr.ArchiveStream(f.c, f.req)
			assert.Loosely(t, err, should.BeNil)

			f.tls.State.TerminalIndex = -1 // To make sure it reloaded.
			assert.Loosely(t, f.tls.Get(f.c), should.BeNil)
			assert.Loosely(t, f.tls.State.Terminated(), should.BeTrue)
			assert.Loosely(t, f.tls.State.ArchivalState(), should.Equal(coordinator.ArchivedPartial))

			assert.Loosely(t, f.tls.State.TerminalIndex, should.Equal(1337))
			assert.Loosely(t, f.tls.State.ArchiveLogEntryCount, should.Equal(42))
		})

		t.Run(`If the archive has failed, it is archived as an empty stream.`, func(t *testing.T) {
			f := setupService(t)
			f.req.Error = "archive error"

			_, err := f.svr.ArchiveStream(f.c, f.req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, f.tls.Get(f.c), should.BeNil)
			assert.Loosely(t, f.tls.State.ArchivalState(), should.Equal(coordinator.ArchivedComplete))

			assert.Loosely(t, f.tls.State.ArchivalKey, should.BeNil)
			assert.Loosely(t, f.tls.State.TerminalIndex, should.Equal(-1))
			assert.Loosely(t, f.tls.State.ArchiveLogEntryCount, should.BeZero)
		})

		t.Run(`When datastore Get fails, returns internal error.`, func(t *testing.T) {
			f := setupService(t)
			c, fb := featureBreaker.FilterRDS(f.c, nil)
			fb.BreakFeatures(errors.New("test error"), "GetMulti")

			_, err := f.svr.ArchiveStream(c, f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.Internal))
		})

		t.Run(`When datastore Put fails, returns internal error.`, func(t *testing.T) {
			f := setupService(t)
			c, fb := featureBreaker.FilterRDS(f.c, nil)
			fb.BreakFeatures(errors.New("test error"), "PutMulti")

			_, err := f.svr.ArchiveStream(c, f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.Internal))
		})
	})
}
