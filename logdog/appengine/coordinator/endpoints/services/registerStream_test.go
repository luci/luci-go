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
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc/codes"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/filter/featureBreaker"
	ds "go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/gae/service/taskqueue"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"

	logdog "go.chromium.org/luci/logdog/api/endpoints/coordinator/services/v1"
	"go.chromium.org/luci/logdog/api/logpb"
	"go.chromium.org/luci/logdog/appengine/coordinator"
	ct "go.chromium.org/luci/logdog/appengine/coordinator/coordinatorTest"
	"go.chromium.org/luci/logdog/common/types"
)

func TestRegisterStream(t *testing.T) {
	t.Parallel()

	type testFixture struct {
		c       context.Context
		env     *ct.Environment
		svr     logdog.ServicesServer
		tls     *ct.TestStream
		req     logdog.RegisterStreamRequest
		expResp *logdog.RegisterStreamResponse
	}

	setup := func(t *testing.T) *testFixture {
		t.Helper()

		c, env := ct.Install(t.Context())
		env.AddProject(c, "proj-foo")

		// By default, the testing user is a service.
		env.ActAsService()

		svr := New(ServerSettings{NumQueues: 2})

		// The testable TQ object.
		ts := taskqueue.GetTestable(c)
		ts.CreatePullQueue(RawArchiveQueueName(0))
		ts.CreatePullQueue(RawArchiveQueueName(1))

		return &testFixture{
			c:   c,
			env: env,
			svr: svr,
		}
	}

	t.Run(`Returns Forbidden error if not a service.`, func(t *testing.T) {
		f := setup(t)
		f.env.ActAsNobody()

		_, err := f.svr.RegisterStream(f.c, &logdog.RegisterStreamRequest{})
		assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
	})

	t.Run(`When registering a testing log sream, "testing/+/foo/bar"`, func(t *testing.T) {
		setupStream := func(t *testing.T) *testFixture {
			t.Helper()
			f := setup(t)
			f.tls = ct.MakeStream(f.c, "proj-foo", "some-realm", "testing/+/foo/bar")
			f.req = logdog.RegisterStreamRequest{
				Project:       string(f.tls.Project),
				Secret:        f.tls.Prefix.Secret,
				ProtoVersion:  logpb.Version,
				Desc:          f.tls.DescBytes(),
				TerminalIndex: -1,
			}
			return f
		}

		t.Run(`Returns FailedPrecondition when the Prefix is not registered.`, func(t *testing.T) {
			f := setupStream(t)
			_, err := f.svr.RegisterStream(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.FailedPrecondition))
		})

		t.Run(`When the Prefix is registered`, func(t *testing.T) {
			setupWithPrefix := func(t *testing.T) *testFixture {
				t.Helper()
				f := setupStream(t)
				f.tls.WithProjectNamespace(f.c, func(c context.Context) {
					if err := ds.Put(c, f.tls.Prefix); err != nil {
						panic(err)
					}
				})
				f.expResp = &logdog.RegisterStreamResponse{
					Id: string(f.tls.Stream.ID),
					State: &logdog.InternalLogStreamState{
						Secret:        f.tls.Prefix.Secret,
						ProtoVersion:  logpb.Version,
						TerminalIndex: -1,
					},
				}
				return f
			}

			t.Run(`Can register the stream.`, func(t *testing.T) {
				setupRegistered := func(t *testing.T) (*testFixture, time.Time) {
					t.Helper()
					f := setupWithPrefix(t)
					created := ds.RoundTime(f.env.Clock.Now())

					resp, err := f.svr.RegisterStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
					assert.Loosely(t, resp, should.Match(f.expResp))
					ds.GetTestable(f.c).CatchupIndexes()

					assert.Loosely(t, f.tls.Get(f.c), should.BeNil)

					// Registers the log stream.
					assert.Loosely(t, f.tls.Stream.Created, should.Match(created))
					assert.Loosely(t, f.tls.Stream.ExpireAt, should.Match(created.Add(coordinator.LogStreamExpiry)))

					// Registers the log stream state.
					assert.Loosely(t, f.tls.State.Created, should.Match(created))
					assert.Loosely(t, f.tls.State.Updated, should.Match(created))
					assert.Loosely(t, f.tls.State.ExpireAt, should.Match(created.Add(coordinator.LogStreamStateExpiry)))
					assert.Loosely(t, f.tls.State.Secret, should.Match(f.req.Secret))
					assert.Loosely(t, f.tls.State.TerminalIndex, should.Equal(-1))
					assert.Loosely(t, f.tls.State.Terminated(), should.BeFalse)
					// Pessimistic archival is scheduled.
					assert.Loosely(t, f.tls.State.ArchivalState(), should.Equal(coordinator.ArchiveTasked))

					// Should also register the log stream Prefix.
					assert.Loosely(t, f.tls.Prefix.Created, should.Match(created))
					assert.Loosely(t, f.tls.Prefix.Secret, should.Match(f.req.Secret))

					return f, created
				}

				setupRegistered(t)

				t.Run(`Can register the stream again (idempotent).`, func(t *testing.T) {
					f, created := setupRegistered(t)
					f.env.Clock.Set(created.Add(10 * time.Minute))

					resp, err := f.svr.RegisterStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
					assert.Loosely(t, resp, should.Match(f.expResp))

					f.tls.WithProjectNamespace(f.c, func(c context.Context) {
						assert.Loosely(t, ds.Get(c, f.tls.Stream, f.tls.State), should.BeNil)
					})
					assert.Loosely(t, f.tls.State.Created, should.Match(created))
					assert.Loosely(t, f.tls.State.ExpireAt, should.Match(created.Add(coordinator.LogStreamStateExpiry)))
					assert.Loosely(t, f.tls.Stream.Created, should.Match(created))
					assert.Loosely(t, f.tls.Stream.ExpireAt, should.Match(created.Add(coordinator.LogStreamExpiry)))

					t.Run(`Skips archival completely after 3 weeks`, func(t *testing.T) {
						// Three weeks and an hour later
						threeWeeks := (time.Hour * 24 * 7 * 3) + time.Hour
						f.env.Clock.Set(created.Add(threeWeeks))
						// Make it so that any 2s sleep timers progress.
						f.env.Clock.SetTimerCallback(func(d time.Duration, tmr clock.Timer) {
							f.env.Clock.Add(3 * time.Second)
						})

						f.tls.WithProjectNamespace(f.c, func(c context.Context) {
							assert.Loosely(t, ds.Get(c, f.tls.State), should.BeNil)
						})
						// XXX: why is this skipped?
						// assert.That(t, f.tls.State.ArchivedTime, should.HappenAfter(created.Add(threeWeeks)))
					})
				})

				t.Run(`Will not re-register if secrets don't match.`, func(t *testing.T) {
					f, _ := setupRegistered(t)
					f.req.Secret[0] = 0xAB
					_, err := f.svr.RegisterStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
					assert.Loosely(t, err, should.ErrLike("invalid secret"))
				})
			})

			t.Run(`Can register a terminal stream.`, func(t *testing.T) {
				f := setupWithPrefix(t)
				// Make it so that any 2s sleep timers progress.
				f.env.Clock.SetTimerCallback(func(d time.Duration, tmr clock.Timer) {
					f.env.Clock.Add(3 * time.Second)
				})
				prefixCreated := ds.RoundTime(f.env.Clock.Now())
				streamCreated := prefixCreated // same time as the prefix
				f.req.TerminalIndex = 1337
				f.expResp.State.TerminalIndex = 1337

				resp, err := f.svr.RegisterStream(f.c, &f.req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
				assert.Loosely(t, resp, should.Match(f.expResp))
				ds.GetTestable(f.c).CatchupIndexes()

				assert.Loosely(t, f.tls.Get(f.c), should.BeNil)

				// Registers the log stream.
				assert.Loosely(t, f.tls.Stream.Created, should.Match(streamCreated))
				assert.Loosely(t, f.tls.Stream.ExpireAt, should.Match(streamCreated.Add(coordinator.LogStreamExpiry)))

				// Registers the log stream state.
				assert.Loosely(t, f.tls.State.Created, should.Match(streamCreated))
				assert.Loosely(t, f.tls.State.ExpireAt, should.Match(streamCreated.Add(coordinator.LogStreamStateExpiry)))
				// Tasking for archival should happen after creation.
				assert.Loosely(t, f.tls.State.Updated.Before(streamCreated), should.BeFalse)
				assert.Loosely(t, f.tls.State.Secret, should.Match(f.req.Secret))
				assert.Loosely(t, f.tls.State.TerminalIndex, should.Equal(1337))
				assert.Loosely(t, f.tls.State.TerminatedTime, should.Match(streamCreated))
				assert.Loosely(t, f.tls.State.Terminated(), should.BeTrue)
				assert.Loosely(t, f.tls.State.ArchivalState(), should.Equal(coordinator.ArchiveTasked))

				// Should also register the log stream Prefix.
				assert.Loosely(t, f.tls.Prefix.Created, should.Match(prefixCreated))
				assert.Loosely(t, f.tls.Prefix.Secret, should.Match(f.req.Secret))

				// When we advance to our settle delay, an archival task is scheduled.
				f.env.Clock.Add(10 * time.Minute)
			})

			t.Run(`Will schedule the correct archival expiration delay`, func(t *testing.T) {
				t.Run(`When there is no project config delay.`, func(t *testing.T) {
					f := setupWithPrefix(t)
					// Make it so that any 2s sleep timers progress.
					f.env.Clock.SetTimerCallback(func(d time.Duration, tmr clock.Timer) {
						f.env.Clock.Add(3 * time.Second)
					})

					_, err := f.svr.RegisterStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
					ds.GetTestable(f.c).CatchupIndexes()
				})

				t.Run(`When there is no service or project config delay.`, func(t *testing.T) {
					f := setupWithPrefix(t)
					// Make it so that any 2s sleep timers progress.
					f.env.Clock.SetTimerCallback(func(d time.Duration, tmr clock.Timer) {
						f.env.Clock.Add(3 * time.Second)
					})

					_, err := f.svr.RegisterStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
					ds.GetTestable(f.c).CatchupIndexes()
				})
			})

			t.Run(`Returns internal server error if the datastore Get() fails.`, func(t *testing.T) {
				f := setupWithPrefix(t)
				c, fb := featureBreaker.FilterRDS(f.c, nil)
				fb.BreakFeatures(errors.New("test error"), "GetMulti")

				_, err := f.svr.RegisterStream(c, &f.req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.Internal))
			})

			t.Run(`Returns internal server error if the Prefix Put() fails.`, func(t *testing.T) {
				f := setupWithPrefix(t)
				c, fb := featureBreaker.FilterRDS(f.c, nil)
				fb.BreakFeatures(errors.New("test error"), "PutMulti")

				_, err := f.svr.RegisterStream(c, &f.req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.Internal))
			})

			t.Run(`Registration failure cases`, func(t *testing.T) {
				t.Run(`Will not register a stream if its prefix has expired.`, func(t *testing.T) {
					f := setupWithPrefix(t)
					f.env.Clock.Set(f.tls.Prefix.Expiration)

					_, err := f.svr.RegisterStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.FailedPrecondition))
					assert.Loosely(t, err, should.ErrLike("prefix has expired"))
				})

				t.Run(`Will not register a stream without a protobuf version.`, func(t *testing.T) {
					f := setupWithPrefix(t)
					f.req.ProtoVersion = ""
					_, err := f.svr.RegisterStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
					assert.Loosely(t, err, should.ErrLike("Unrecognized protobuf version"))
				})

				t.Run(`Will not register a stream with an unknown protobuf version.`, func(t *testing.T) {
					f := setupWithPrefix(t)
					f.req.ProtoVersion = "unknown"
					_, err := f.svr.RegisterStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
					assert.Loosely(t, err, should.ErrLike("Unrecognized protobuf version"))
				})

				t.Run(`Will not register with an empty descriptor.`, func(t *testing.T) {
					f := setupWithPrefix(t)
					f.req.Desc = nil

					_, err := f.svr.RegisterStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
					assert.Loosely(t, err, should.ErrLike("Invalid log stream descriptor"))
				})

				t.Run(`Will not register if the descriptor doesn't validate.`, func(t *testing.T) {
					f := setupWithPrefix(t)
					f.tls.Desc.ContentType = ""
					assert.Loosely(t, f.tls.Desc.Validate(true), should.NotBeNil)
					f.req.Desc = f.tls.DescBytes()

					_, err := f.svr.RegisterStream(f.c, &f.req)
					assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
					assert.Loosely(t, err, should.ErrLike("Invalid log stream descriptor"))
				})
			})
		})
	})
}

func BenchmarkRegisterStream(b *testing.B) {
	c, env := ct.Install(b.Context())

	// By default, the testing user is a service.
	env.ActAsService()

	const (
		prefix  = types.StreamName("testing")
		project = "proj-foo"
	)

	env.AddProject(c, project)
	tls := ct.MakeStream(c, project, "some-realm", prefix.Join(types.StreamName("foo/bar")))
	tls.WithProjectNamespace(c, func(c context.Context) {
		if err := ds.Put(c, tls.Prefix); err != nil {
			b.Fatalf("failed to register prefix: %v", err)
		}
	})

	svr := New(ServerSettings{NumQueues: 2})

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		tls := ct.MakeStream(c, project, "some-realm", prefix.Join(types.StreamName(fmt.Sprintf("foo/bar/%d", i))))

		req := logdog.RegisterStreamRequest{
			Project:       string(tls.Project),
			Secret:        tls.Prefix.Secret,
			ProtoVersion:  logpb.Version,
			Desc:          tls.DescBytes(),
			TerminalIndex: -1,
		}

		_, err := svr.RegisterStream(c, &req)
		if err != nil {
			b.Fatalf("failed to get OK response (%s)", err)
		}
	}
}
