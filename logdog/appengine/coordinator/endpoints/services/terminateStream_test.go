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

	"google.golang.org/grpc/codes"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/filter/featureBreaker"
	ds "go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/gae/service/taskqueue"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"

	logdog "go.chromium.org/luci/logdog/api/endpoints/coordinator/services/v1"
	"go.chromium.org/luci/logdog/appengine/coordinator"
	ct "go.chromium.org/luci/logdog/appengine/coordinator/coordinatorTest"
)

func TestTerminateStream(t *testing.T) {
	t.Parallel()

	type testFixture struct {
		c   context.Context
		env *ct.Environment
		svr logdog.ServicesServer
		tls *ct.TestStream
		req logdog.TerminateStreamRequest
	}

	setup := func(t *testing.T) *testFixture {
		t.Helper()

		c, env := ct.Install(t.Context())

		svr := New(ServerSettings{NumQueues: 2})

		env.AddProject(c, "proj-foo")
		tls := ct.MakeStream(c, "proj-foo", "some-realm", "testing/+/foo/bar")

		req := logdog.TerminateStreamRequest{
			Project:       string(tls.Project),
			Id:            string(tls.Stream.ID),
			Secret:        tls.Prefix.Secret,
			TerminalIndex: 1337,
		}

		// The testable TQ object.
		ts := taskqueue.GetTestable(c)
		ts.CreatePullQueue(RawArchiveQueueName(0))
		ts.CreatePullQueue(RawArchiveQueueName(1))

		return &testFixture{
			c:   c,
			env: env,
			svr: svr,
			tls: tls,
			req: req,
		}
	}

	t.Run(`Returns Forbidden error if not a service.`, func(t *testing.T) {
		f := setup(t)
		_, err := f.svr.TerminateStream(f.c, &f.req)
		assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
	})

	t.Run(`When logged in as a service`, func(t *testing.T) {
		setupService := func(t *testing.T) *testFixture {
			t.Helper()
			f := setup(t)
			f.env.ActAsService()
			return f
		}

		t.Run(`A non-terminal registered stream, "testing/+/foo/bar"`, func(t *testing.T) {
			setupRegistered := func(t *testing.T) *testFixture {
				t.Helper()
				f := setupService(t)
				assert.Loosely(t, f.tls.Put(f.c), should.BeNil)
				ds.GetTestable(f.c).CatchupIndexes()
				return f
			}

			t.Run(`Can be marked terminal and schedules an archival mutation.`, func(t *testing.T) {
				setupTerminated := func(t *testing.T) *testFixture {
					t.Helper()
					f := setupRegistered(t)
					_, err := f.svr.TerminateStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
					ds.GetTestable(f.c).CatchupIndexes()

					// Reload the state and confirm.
					f.tls.WithProjectNamespace(f.c, func(c context.Context) {
						assert.Loosely(t, ds.Get(c, f.tls.State), should.BeNil)
					})
					assert.Loosely(t, f.tls.State.TerminalIndex, should.Equal(1337))
					assert.Loosely(t, f.tls.State.Terminated(), should.BeTrue)
					assert.Loosely(t, f.tls.State.ArchivalState(), should.Equal(coordinator.ArchiveTasked))
					return f
				}

				setupTerminated(t)

				t.Run(`Can be marked terminal again (idempotent).`, func(t *testing.T) {
					f := setupTerminated(t)
					_, err := f.svr.TerminateStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))

					// Reload state and confirm.
					assert.Loosely(t, f.tls.Get(f.c), should.BeNil)

					assert.Loosely(t, f.tls.State.Terminated(), should.BeTrue)
					assert.Loosely(t, f.tls.State.TerminalIndex, should.Equal(1337))
					assert.Loosely(t, f.tls.State.ArchivalState(), should.Equal(coordinator.ArchiveTasked))
				})

				t.Run(`Will reject attempts to change the terminal index.`, func(t *testing.T) {
					f := setupTerminated(t)
					f.req.TerminalIndex = 1338
					_, err := f.svr.TerminateStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.FailedPrecondition))
					assert.Loosely(t, err, should.ErrLike("Log stream is incompatibly terminated."))

					// Reload state and confirm.
					assert.Loosely(t, f.tls.Get(f.c), should.BeNil)

					assert.Loosely(t, f.tls.State.TerminalIndex, should.Equal(1337))
					assert.Loosely(t, f.tls.State.Terminated(), should.BeTrue)
					assert.Loosely(t, f.tls.State.ArchivalState(), should.Equal(coordinator.ArchiveTasked))
				})

				t.Run(`Will reject attempts to clear the terminal index.`, func(t *testing.T) {
					f := setupTerminated(t)
					f.req.TerminalIndex = -1
					_, err := f.svr.TerminateStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
					assert.Loosely(t, err, should.ErrLike("Negative terminal index."))

					// Reload state and confirm.
					assert.Loosely(t, f.tls.Get(f.c), should.BeNil)

					assert.Loosely(t, f.tls.State.TerminalIndex, should.Equal(1337))
					assert.Loosely(t, f.tls.State.Terminated(), should.BeTrue)
					assert.Loosely(t, f.tls.State.ArchivalState(), should.Equal(coordinator.ArchiveTasked))
				})
			})

			t.Run(`Will return an internal server error if Put() fails.`, func(t *testing.T) {
				f := setupRegistered(t)
				c, fb := featureBreaker.FilterRDS(f.c, nil)
				fb.BreakFeatures(errors.New("test error"), "PutMulti")
				_, err := f.svr.TerminateStream(c, &f.req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.Internal))
			})

			t.Run(`Will return an internal server error if Get() fails.`, func(t *testing.T) {
				f := setupRegistered(t)
				c, fb := featureBreaker.FilterRDS(f.c, nil)
				fb.BreakFeatures(errors.New("test error"), "GetMulti")
				_, err := f.svr.TerminateStream(c, &f.req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.Internal))
			})

			t.Run(`Will return a bad request error if the secret doesn't match.`, func(t *testing.T) {
				f := setupRegistered(t)
				f.req.Secret[0] ^= 0xFF
				_, err := f.svr.TerminateStream(f.c, &f.req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
				assert.Loosely(t, err, should.ErrLike("Request secret doesn't match the stream secret."))
			})
		})

		t.Run(`Will not try and terminate a stream with an invalid path.`, func(t *testing.T) {
			f := setupService(t)
			f.req.Id = "!!!invalid path!!!"
			_, err := f.svr.TerminateStream(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("Invalid ID"))
		})

		t.Run(`Will fail if the stream does not exist.`, func(t *testing.T) {
			f := setupService(t)
			_, err := f.svr.TerminateStream(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.NotFound))
			assert.Loosely(t, err, should.ErrLike("log stream doesn't exist"))
		})
	})
}
