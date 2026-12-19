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

package logs

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/logging/memlogger"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/comparison"
	"go.chromium.org/luci/common/testing/truth/failure"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/filter/featureBreaker"
	ds "go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/auth/realms"

	logdog "go.chromium.org/luci/logdog/api/endpoints/coordinator/logs/v1"
	"go.chromium.org/luci/logdog/api/logpb"
	"go.chromium.org/luci/logdog/appengine/coordinator"
	ct "go.chromium.org/luci/logdog/appengine/coordinator/coordinatorTest"
	"go.chromium.org/luci/logdog/common/types"
)

func shouldHaveLogPaths(expected ...string) comparison.Func[*logdog.QueryResponse] {
	return func(actual *logdog.QueryResponse) *failure.Summary {
		paths := stringset.New(len(expected))
		if len(actual.Streams) > 0 {
			for _, s := range actual.Streams {
				paths.Add(s.Path)
			}
		}

		exp := stringset.NewFromSlice(expected...)

		diff := paths.Difference(exp)
		if diff.Len() == 0 {
			return nil
		}

		return comparison.NewSummaryBuilder("shouldHaveLogPaths").
			Actual(paths.ToSortedSlice()).
			Expected(exp.ToSortedSlice()).
			AddFindingf("Missing", "%#v", exp.ToSortedSlice()).
			Because("Missing log paths").
			Summary
	}
}

func TestQuery(t *testing.T) {
	t.Parallel()

	const project = "some-project"
	const realm = "some-realm"

	type testFixture struct {
		c                      context.Context
		env                    *ct.Environment
		fb                     featureBreaker.FeatureBreaker
		svr                    logdog.LogsServer
		svrBase                *server
		req                    logdog.QueryRequest
		prefixToStreamPaths    map[string][]string
		prefixToAllStreamPaths map[string][]string
		streams                map[string]*ct.TestStream
	}

	setup := func(t *testing.T) *testFixture {
		t.Helper()

		c, env := ct.Install(t.Context())
		c, fb := featureBreaker.FilterRDS(c, nil)

		svr := New()
		svrBase := svr.(*logdog.DecoratedLogs).Service.(*server)

		env.AddProject(c, project)
		env.ActAsReader(project, realm)

		// Stock query request, will be modified by each test.
		req := logdog.QueryRequest{
			Project: project,
			Path:    "prefix/+/**",
			Tags:    map[string]string{},
		}

		// Install a set of stock log streams to query against.
		prefixToStreamPaths := map[string][]string{}
		prefixToAllStreamPaths := map[string][]string{}

		streams := map[string]*ct.TestStream{}
		for i, v := range []types.StreamPath{
			"testing/+/foo",
			"testing/+/foo/bar",
			"other/+/foo/bar",
			"other/+/baz",

			"meta/+/terminated/foo",
			"meta/+/archived/foo",
			"meta/+/purged/foo",
			"meta/+/terminated/archived/purged/foo",
			"meta/+/datagram/foo",
			"meta/+/binary/foo",

			"testing/+/foo/bar/baz",
			"testing/+/baz",
		} {
			tls := ct.MakeStream(c, project, realm, v)
			tls.Desc.ContentType = tls.Stream.Prefix
			tls.Desc.Tags = map[string]string{
				"prefix": tls.Stream.Prefix,
				"name":   tls.Stream.Name,
			}

			// Set an empty tag for each name segment.
			for _, p := range types.StreamName(tls.Stream.Name).Segments() {
				tls.Desc.Tags[p] = ""
			}

			now := env.Clock.Now().UTC()
			prefix := tls.Stream.Prefix
			psegs := types.StreamName(tls.Stream.Name).Segments()
			if prefix == "meta" {
				for _, p := range psegs {
					switch p {
					case "purged":
						tls.Stream.Purged = true

					case "archived":
						tls.State.ArchiveStreamURL = "http://example.com"
						tls.State.ArchivedTime = now
						assert.Loosely(t, tls.State.ArchivalState().Archived(), should.BeTrue)
						fallthrough // Archived streams are also terminated.

					case "terminated":
						tls.State.TerminalIndex = 1337
						tls.State.TerminatedTime = now
						assert.Loosely(t, tls.State.Terminated(), should.BeTrue)

					case "datagram":
						tls.Desc.StreamType = logpb.StreamType_DATAGRAM

					case "binary":
						tls.Desc.StreamType = logpb.StreamType_BINARY
					}
				}
			}

			tls.Reload(c)
			if err := tls.Put(c); err != nil {
				panic(fmt.Errorf("failed to put log stream %d: %v", i, err))
			}

			streams[string(v)] = tls
			if !tls.Stream.Purged {
				prefixToStreamPaths[prefix] = append(
					prefixToStreamPaths[prefix], string(v))
			}
			prefixToAllStreamPaths[prefix] = append(
				prefixToAllStreamPaths[prefix], string(v))
			env.Clock.Add(time.Second)
		}
		ds.GetTestable(c).CatchupIndexes()

		// Invert streamPaths since we will return results in descending Created
		// order.
		invert := func(s []string) {
			for i := 0; i < len(s)/2; i++ {
				eidx := len(s) - i - 1
				s[i], s[eidx] = s[eidx], s[i]
			}
		}
		for _, paths := range prefixToStreamPaths {
			invert(paths)
		}
		for _, paths := range prefixToAllStreamPaths {
			invert(paths)
		}

		return &testFixture{
			c:                      c,
			env:                    env,
			fb:                     fb,
			svr:                    svr,
			svrBase:                svrBase,
			req:                    req,
			prefixToStreamPaths:    prefixToStreamPaths,
			prefixToAllStreamPaths: prefixToAllStreamPaths,
			streams:                streams,
		}
	}

	t.Run(`An empty query will return an error.`, func(t *testing.T) {
		f := setup(t)
		f.req.Path = ""
		_, err := f.svr.Query(f.c, &f.req)
		assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("invalid query `path`"))
	})

	t.Run(`Handles non-existent project.`, func(t *testing.T) {
		setupMissingProject := func(t *testing.T) *testFixture {
			t.Helper()
			f := setup(t)
			f.req.Project = "does-not-exist"
			return f
		}

		t.Run(`Anon`, func(t *testing.T) {
			f := setupMissingProject(t)
			f.env.ActAsAnon()
			_, err := f.svr.Query(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.Unauthenticated))
		})

		t.Run(`User`, func(t *testing.T) {
			f := setupMissingProject(t)
			f.env.ActAsNobody()
			_, err := f.svr.Query(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		})
	})

	t.Run(`Authorization rules`, func(t *testing.T) {
		const (
			User   = "user:caller@example.com"
			Anon   = identity.AnonymousIdentity
			Legacy = "user:legacy@example.com" // present in @legacy realm ACL
		)
		const (
			NoRealm        = ""
			AllowedRealm   = "allowed"
			ForbiddenRealm = "forbidden"
		)

		realm := func(short string) string {
			return realms.Join(project, short)
		}
		authDB := authtest.NewFakeDB(
			authtest.MockPermission(User, realm(AllowedRealm), coordinator.PermLogsList),
			authtest.MockPermission(Legacy, realm(realms.LegacyRealm), coordinator.PermLogsList),
		)

		cases := []struct {
			ident identity.Identity // who's making the call
			realm string            // the realm to put the stream in
			code  codes.Code        // the expected gRPC code
		}{
			{User, NoRealm, codes.PermissionDenied},
			{User, AllowedRealm, codes.OK},
			{User, ForbiddenRealm, codes.PermissionDenied},
			{Legacy, NoRealm, codes.OK},

			// Permission denied for anon => Unauthenticated.
			{Anon, ForbiddenRealm, codes.Unauthenticated},
			{Anon, NoRealm, codes.Unauthenticated},
		}

		for i, test := range cases {
			t.Run(fmt.Sprintf("Case #%d", i), func(t *testing.T) {
				f := setup(t)
				tls := ct.MakeStream(f.c, project, test.realm, "prefix/+/foo")
				assert.Loosely(t, tls.Put(f.c), should.BeNil)

				// Note: this overrides mocks set by ActAsReader.
				c := auth.WithState(f.c, &authtest.FakeState{
					Identity: test.ident,
					FakeDB:   authDB,
				})

				resp, err := f.svr.Query(c, &f.req)
				assert.Loosely(t, status.Code(err), should.Equal(test.code))
				if err == nil {
					assert.Loosely(t, resp.Project, should.Equal(project))
					if test.realm != "" {
						assert.Loosely(t, resp.Realm, should.Equal(test.realm))
					} else {
						assert.Loosely(t, resp.Realm, should.Equal(realms.LegacyRealm))
					}
				}
			})
		}
	})

	t.Run(`An empty query will include purged streams if admin.`, func(t *testing.T) {
		f := setup(t)
		f.env.JoinAdmins()

		f.req.Path = "meta/+/**"
		resp, err := f.svr.Query(f.c, &f.req)
		assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
		assert.Loosely(t, resp, shouldHaveLogPaths(f.prefixToAllStreamPaths["meta"]...))
	})

	t.Run(`A query with an invalid path will return BadRequest error.`, func(t *testing.T) {
		f := setup(t)
		f.req.Path = "***"

		_, err := f.svr.Query(f.c, &f.req)
		assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("invalid query `path`"))
	})

	t.Run(`A query with an invalid Next cursor will return BadRequest error.`, func(t *testing.T) {
		f := setup(t)
		f.req.Next = "invalid"
		f.req.Path = "testing/+/**"
		f.fb.BreakFeatures(errors.New("testing error"), "DecodeCursor")

		_, err := f.svr.Query(f.c, &f.req)
		assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		assert.Loosely(t, err, should.ErrLike("invalid `next` value"))
	})

	t.Run(`A datastore query error will return InternalServer error.`, func(t *testing.T) {
		f := setup(t)
		f.req.Path = "testing/+/**"
		f.fb.BreakFeatures(errors.New("testing error"), "RunQuery")

		_, err := f.svr.Query(f.c, &f.req)
		assert.Loosely(t, err, grpccode.ShouldBe(codes.Internal))
	})

	t.Run(`When querying for "testing/+/baz"`, func(t *testing.T) {
		setupBaz := func(t *testing.T) (*testFixture, *ct.TestStream) {
			t.Helper()
			f := setup(t)
			f.req.Path = "testing/+/baz"
			return f, f.streams["testing/+/baz"]
		}

		t.Run(`State is not returned.`, func(t *testing.T) {
			f, _ := setupBaz(t)
			resp, err := f.svr.Query(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
			assert.Loosely(t, resp, shouldHaveLogPaths("testing/+/baz"))

			assert.Loosely(t, resp.Streams, should.HaveLength(1))
			assert.Loosely(t, resp.Streams[0].State, should.BeNil)
			assert.Loosely(t, resp.Streams[0].Desc, should.BeNil)
			assert.Loosely(t, resp.Streams[0].DescProto, should.BeNil)
		})

		t.Run(`When requesting state`, func(t *testing.T) {
			setupBazState := func(t *testing.T) (*testFixture, *ct.TestStream) {
				t.Helper()
				f, tls := setupBaz(t)
				f.req.State = true
				return f, tls
			}

			t.Run(`When not requesting protobufs, returns a descriptor structure.`, func(t *testing.T) {
				f, tls := setupBazState(t)
				resp, err := f.svr.Query(f.c, &f.req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
				assert.Loosely(t, resp, shouldHaveLogPaths("testing/+/baz"))

				assert.Loosely(t, resp.Streams, should.HaveLength(1))
				assert.Loosely(t, resp.Streams[0].State, should.Match(buildLogStreamState(tls.Stream, tls.State)))
				assert.Loosely(t, resp.Streams[0].Desc, should.Match(tls.Desc))
				assert.Loosely(t, resp.Streams[0].DescProto, should.BeNil)
			})

			t.Run(`When not requesting protobufs, and with a corrupt descriptor, returns InternalServer error.`, func(t *testing.T) {
				f, tls := setupBazState(t)
				tls.Stream.SetDSValidate(false)
				tls.Stream.Descriptor = []byte{0x00} // Invalid protobuf, zero tag.
				if err := tls.Put(f.c); err != nil {
					panic(err)
				}
				ds.GetTestable(f.c).CatchupIndexes()

				_, err := f.svr.Query(f.c, &f.req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.Internal))
			})

			t.Run(`When requesting protobufs, returns the raw protobuf descriptor.`, func(t *testing.T) {
				f, tls := setupBazState(t)
				f.req.Proto = true

				resp, err := f.svr.Query(f.c, &f.req)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, resp, shouldHaveLogPaths("testing/+/baz"))

				assert.Loosely(t, resp.Streams, should.HaveLength(1))
				assert.Loosely(t, resp.Streams[0].State, should.Match(buildLogStreamState(tls.Stream, tls.State)))
				assert.Loosely(t, resp.Streams[0].Desc, should.Match(tls.Desc))
			})
		})
	})

	t.Run(`With a query limit of 3`, func(t *testing.T) {
		t.Run(`Can iteratively query to retrieve all stream paths.`, func(t *testing.T) {
			f := setup(t)
			f.svrBase.resultLimit = 3
			var seen []string

			f.req.Path = "testing/+/**"
			streamPaths := append([]string(nil), f.prefixToStreamPaths["testing"]...)

			next := ""
			for {
				f.req.Next = next

				resp, err := f.svr.Query(f.c, &f.req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))

				for _, svr := range resp.Streams {
					seen = append(seen, svr.Path)
				}

				next = resp.Next
				if next == "" {
					break
				}
			}

			sort.Strings(seen)
			sort.Strings(streamPaths)
			assert.Loosely(t, seen, should.Match(streamPaths))
		})
	})

	t.Run(`When querying for meta streams`, func(t *testing.T) {
		setupMeta := func(t *testing.T) *testFixture {
			t.Helper()
			f := setup(t)
			f.req.Path = "meta/+/**"
			return f
		}

		t.Run(`When purged=yes, returns BadRequest error.`, func(t *testing.T) {
			f := setupMeta(t)
			f.req.Purged = logdog.QueryRequest_YES

			_, err := f.svr.Query(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("non-admin user cannot request purged log streams"))
		})

		t.Run(`When the user is an administrator`, func(t *testing.T) {
			setupMetaAdmin := func(t *testing.T) *testFixture {
				t.Helper()
				f := setupMeta(t)
				f.env.JoinAdmins()
				return f
			}

			t.Run(`When purged=yes, returns [terminated/archived/purged, purged]`, func(t *testing.T) {
				f := setupMetaAdmin(t)
				f.req.Purged = logdog.QueryRequest_YES

				resp, err := f.svr.Query(f.c, &f.req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
				assert.Loosely(t, resp, shouldHaveLogPaths(
					"meta/+/terminated/archived/purged/foo",
					"meta/+/purged/foo",
				))
			})

			t.Run(`When purged=no, returns [binary, datagram, archived, terminated]`, func(t *testing.T) {
				f := setupMetaAdmin(t)
				f.req.Purged = logdog.QueryRequest_NO

				resp, err := f.svr.Query(f.c, &f.req)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
				assert.Loosely(t, resp, shouldHaveLogPaths(
					"meta/+/binary/foo",
					"meta/+/datagram/foo",
					"meta/+/archived/foo",
					"meta/+/terminated/foo",
				))
			})
		})

		t.Run(`When querying for text streams, returns [archived, terminated]`, func(t *testing.T) {
			f := setupMeta(t)
			f.req.StreamType = &logdog.QueryRequest_StreamTypeFilter{Value: logpb.StreamType_TEXT}

			resp, err := f.svr.Query(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
			assert.Loosely(t, resp, shouldHaveLogPaths("meta/+/archived/foo", "meta/+/terminated/foo"))
		})

		t.Run(`When querying for binary streams, returns [binary]`, func(t *testing.T) {
			f := setupMeta(t)
			f.req.StreamType = &logdog.QueryRequest_StreamTypeFilter{Value: logpb.StreamType_BINARY}

			resp, err := f.svr.Query(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
			assert.Loosely(t, resp, shouldHaveLogPaths("meta/+/binary/foo"))
		})

		t.Run(`When querying for datagram streams, returns [datagram]`, func(t *testing.T) {
			f := setupMeta(t)
			f.req.StreamType = &logdog.QueryRequest_StreamTypeFilter{Value: logpb.StreamType_DATAGRAM}

			resp, err := f.svr.Query(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
			assert.Loosely(t, resp, shouldHaveLogPaths("meta/+/datagram/foo"))
		})

		t.Run(`When querying for an invalid stream type, returns a BadRequest error.`, func(t *testing.T) {
			f := setupMeta(t)
			f.req.StreamType = &logdog.QueryRequest_StreamTypeFilter{Value: -1}

			_, err := f.svr.Query(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})
	})

	t.Run(`When querying for content type "other", returns [other/+/baz, other/+/foo/bar].`, func(t *testing.T) {
		f := setup(t)
		f.req.Path = "other/+/**"
		f.req.ContentType = "other"

		resp, err := f.svr.Query(f.c, &f.req)
		assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
		assert.Loosely(t, resp, shouldHaveLogPaths("other/+/baz", "other/+/foo/bar"))
	})

	t.Run(`When querying for tags`, func(t *testing.T) {
		t.Run(`Tag "baz", returns [testing/+/baz, testing/+/foo/bar/baz]`, func(t *testing.T) {
			f := setup(t)
			f.req.Path = "testing/+/**"
			f.req.Tags["baz"] = ""

			resp, err := f.svr.Query(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
			assert.Loosely(t, resp, shouldHaveLogPaths("testing/+/baz", "testing/+/foo/bar/baz"))
		})

		t.Run(`Tags "prefix=testing", "baz", returns [testing/+/baz, testing/+/foo/bar/baz]`, func(t *testing.T) {
			f := setup(t)
			f.req.Path = "testing/+/**"
			f.req.Tags["baz"] = ""
			f.req.Tags["prefix"] = "testing"

			resp, err := f.svr.Query(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.OK))
			assert.Loosely(t, resp, shouldHaveLogPaths("testing/+/baz", "testing/+/foo/bar/baz"))
		})

		t.Run(`When an invalid tag is specified, returns BadRequest error`, func(t *testing.T) {
			f := setup(t)
			f.req.Path = "testing/+/**"
			f.req.Tags["+++not a valid tag+++"] = ""

			_, err := f.svr.Query(f.c, &f.req)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.Loosely(t, err, should.ErrLike("invalid tag constraint"))
		})
	})

	t.Run(`Oversized invalid inputs are not logged verbatim`, func(t *testing.T) {
		oversized := strings.Repeat("x", types.MaxStreamNameLength+1)

		assertLogsBounded := func(t *testing.T, logger *memlogger.MemLogger) {
			t.Helper()
			for _, msg := range logger.Messages() {
				assert.That(t, strings.Contains(msg.Msg, oversized), should.BeFalse, truth.LineContext())
				for _, v := range msg.Data {
					assert.That(t, strings.Contains(fmt.Sprint(v), oversized), should.BeFalse, truth.LineContext())
				}
			}
		}

		t.Run(`oversized invalid path`, func(t *testing.T) {
			f := setup(t)
			ctx := memlogger.Use(f.c)
			logger := logging.Get(ctx).(*memlogger.MemLogger)
			f.req.Path = oversized

			_, err := f.svr.Query(ctx, &f.req)
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.That(t, len(err.Error()), should.BeLessThan(256))
			assertLogsBounded(t, logger)
		})

		t.Run(`oversized invalid next cursor`, func(t *testing.T) {
			f := setup(t)
			ctx := memlogger.Use(f.c)
			logger := logging.Get(ctx).(*memlogger.MemLogger)
			f.req.Path = "testing/+/**"
			f.req.Next = oversized

			_, err := f.svr.Query(ctx, &f.req)
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.That(t, len(err.Error()), should.BeLessThan(256))
			assertLogsBounded(t, logger)
		})

		t.Run(`oversized invalid tag constraint`, func(t *testing.T) {
			f := setup(t)
			ctx := memlogger.Use(f.c)
			logger := logging.Get(ctx).(*memlogger.MemLogger)
			f.req.Path = "testing/+/**"
			f.req.Tags[oversized] = oversized

			_, err := f.svr.Query(ctx, &f.req)
			assert.That(t, err, grpccode.ShouldBe(codes.InvalidArgument))
			assert.That(t, len(err.Error()), should.BeLessThan(256))
			assertLogsBounded(t, logger)
		})
	})
}
