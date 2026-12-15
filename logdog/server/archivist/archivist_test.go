// Copyright 2016 The LUCI Authors.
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

package archivist

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	cl "cloud.google.com/go/logging"
	mrpb "google.golang.org/genproto/googleapis/api/monitoredres"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/emptypb"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/gcloud/gs"
	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/common/tsmon"
	"go.chromium.org/luci/common/tsmon/distribution"
	"go.chromium.org/luci/config"
	"go.chromium.org/luci/config/cfgclient"
	cfgmem "go.chromium.org/luci/config/impl/memory"
	gaemem "go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"

	logdog "go.chromium.org/luci/logdog/api/endpoints/coordinator/services/v1"
	"go.chromium.org/luci/logdog/api/logpb"
	"go.chromium.org/luci/logdog/common/storage"
	"go.chromium.org/luci/logdog/common/storage/memory"
	"go.chromium.org/luci/logdog/common/types"
	srvcfg "go.chromium.org/luci/logdog/server/config"
)

// testServicesClient implements logdog.ServicesClient sufficient for testing
// and instrumentation.
type testServicesClient struct {
	logdog.ServicesClient

	lsCallback func(*logdog.LoadStreamRequest) (*logdog.LoadStreamResponse, error)
	asCallback func(*logdog.ArchiveStreamRequest) error
}

func (sc *testServicesClient) LoadStream(c context.Context, req *logdog.LoadStreamRequest, o ...grpc.CallOption) (
	*logdog.LoadStreamResponse, error) {
	if cb := sc.lsCallback; cb != nil {
		return cb(req)
	}
	return nil, errors.New("no callback implemented")
}

func (sc *testServicesClient) ArchiveStream(c context.Context, req *logdog.ArchiveStreamRequest, o ...grpc.CallOption) (
	*emptypb.Empty, error) {
	if cb := sc.asCallback; cb != nil {
		if err := cb(req); err != nil {
			return nil, err
		}
	}
	return &emptypb.Empty{}, nil
}

// testGSClient is a testing implementation of the gsClient interface.
//
// It does not actually retain any of the written data, since that level of
// testing is done in the archive package.
type testGSClient struct {
	sync.Mutex
	gs.Client

	// objs is a map of filename to "write amount". The write amount is the
	// cumulative amount of data written to the Writer for a given GS path.
	objs   map[gs.Path]int64
	closed bool

	closeErr     error
	newWriterErr func(w *testGSWriter) error
	deleteErr    func(gs.Path) error
	renameErr    func(gs.Path, gs.Path) error
}

func (c *testGSClient) NewWriter(p gs.Path) (gs.Writer, error) {
	if l := len(p.Filename()); l > 1024 {
		panic(fmt.Errorf("too long filepath %d: %q", l, p))
	}
	w := testGSWriter{
		client: c,
		path:   p,
	}
	if c.newWriterErr != nil {
		if err := c.newWriterErr(&w); err != nil {
			return nil, err
		}
	}
	return &w, nil
}

func (c *testGSClient) Close() error {
	if c.closed {
		panic("double close")
	}
	if err := c.closeErr; err != nil {
		return err
	}
	c.closed = true
	return nil
}

func (c *testGSClient) Delete(p gs.Path) error {
	if c.deleteErr != nil {
		if err := c.deleteErr(p); err != nil {
			return err
		}
	}

	c.Lock()
	defer c.Unlock()

	delete(c.objs, p)
	return nil
}

func (c *testGSClient) Rename(src, dst gs.Path) error {
	if c.renameErr != nil {
		if err := c.renameErr(src, dst); err != nil {
			return err
		}
	}

	c.Lock()
	defer c.Unlock()

	c.objs[dst] = c.objs[src]
	delete(c.objs, src)
	return nil
}

type testGSWriter struct {
	client *testGSClient

	path       gs.Path
	closed     bool
	writeCount int64

	writeErr error
	closeErr error
}

func (w *testGSWriter) Write(d []byte) (int, error) {
	if err := w.writeErr; err != nil {
		return 0, err
	}

	w.client.Lock()
	defer w.client.Unlock()

	if w.client.objs == nil {
		w.client.objs = make(map[gs.Path]int64)
	}
	w.client.objs[w.path] += int64(len(d))
	w.writeCount += int64(len(d))
	return len(d), nil
}

func (w *testGSWriter) Close() error {
	if w.closed {
		panic("double close")
	}
	if err := w.closeErr; err != nil {
		return err
	}
	w.closed = true
	return nil
}

func (w *testGSWriter) Count() int64 {
	return w.writeCount
}

// testCLClient iis a testing implementation of the CLClient interface.
type testCLClient struct {
	closeFn  func() error
	pingFn   func(context.Context) error
	loggerFn func(string, ...cl.LoggerOption) *cl.Logger

	isClosed    bool
	clProject   string
	luciProject string
}

func (c *testCLClient) Close() error {
	if c.isClosed {
		panic("double close")
	}
	c.isClosed = true
	if c.closeFn != nil {
		return c.closeFn()
	}
	return nil
}

func (c *testCLClient) Ping(ctx context.Context) error {
	if c.pingFn != nil {
		return c.pingFn(ctx)
	}
	return nil
}

func (c *testCLClient) Logger(logID string, opts ...cl.LoggerOption) *cl.Logger {
	if c.loggerFn != nil {
		return c.loggerFn(logID, opts...)
	}
	return nil
}

func TestHandleArchive(t *testing.T) {
	t.Parallel()

	type archivistFixture struct {
		c                context.Context
		tc               testclock.TestClock
		st               *memory.Storage
		gsc              *testGSClient
		clc              *testCLClient
		clcFactory       func(ctx context.Context, luciProject, clProject string, onError func(err error)) (CLClient, error)
		project          string
		clProject        string
		desc             logpb.LogStreamDescriptor
		lucicfg          map[config.Set]cfgmem.Files
		expired          time.Duration
		task             *logdog.ArchiveTask
		stream           logdog.LoadStreamResponse
		archiveRequest   *logdog.ArchiveStreamRequest
		archiveStreamErr error
		sc               testServicesClient
		CLBufferLimit    int
		ar               Archivist

		addTestEntry func(p string, idxs ...int)
		reloadDesc   func()
		gsURL        func(project, name string) string
		hasStreams   func(t *testing.T, log, index, data bool) bool
	}

	setup := func(t *testing.T) *archivistFixture {
		t.Helper()
		c, tc := testclock.UseTime(context.Background(), testclock.TestTimeUTC)
		c, _ = tsmon.WithDummyInMemory(c)
		c = gaemem.Use(c)
		c = srvcfg.WithStore(c, &srvcfg.Store{})

		fx := &archivistFixture{
			c:         c,
			tc:        tc,
			st:        &memory.Storage{},
			gsc:       &testGSClient{},
			project:   "test-project",
			clProject: "test-cloud-project",
			desc: logpb.LogStreamDescriptor{
				Prefix: "testing",
				Name:   "foo",
			},
			CLBufferLimit: 12334,
		}

		gscFactory := func(context.Context, string) (gs.Client, error) {
			return fx.gsc, nil
		}

		fx.clcFactory = func(ctx context.Context, luciProject, clProject string, onError func(err error)) (CLClient, error) {
			fx.clc = &testCLClient{
				clProject:   clProject,
				luciProject: luciProject,
			}
			return fx.clc, nil
		}

		// mock project config
		fx.lucicfg = map[config.Set]cfgmem.Files{
			"services/${appid}": {
				"services.cfg": `coordinator { admin_auth_group: "a" }`,
			},
			config.Set("projects/" + fx.project): {
				"${appid}.cfg": `archive_gs_bucket: "a"`,
			},
		}
		fx.c = cfgclient.Use(fx.c, cfgmem.New(fx.lucicfg))
		assert.Loosely(t, srvcfg.Sync(fx.c), should.BeNil)
		datastore.GetTestable(fx.c).CatchupIndexes()

		// Utility function to add a log entry for "ls".
		fx.addTestEntry = func(p string, idxs ...int) {
			for _, v := range idxs {
				le := logpb.LogEntry{
					PrefixIndex: uint64(v),
					StreamIndex: uint64(v),
					Content: &logpb.LogEntry_Text{&logpb.Text{
						Lines: []*logpb.Text_Line{
							{
								Value:     []byte(fmt.Sprintf("line #%d", v)),
								Delimiter: "\n",
							},
						},
					}},
				}

				d, err := proto.Marshal(&le)
				if err != nil {
					panic(err)
				}

				err = fx.st.Put(fx.c, storage.PutRequest{
					Project: p,
					Path:    fx.desc.Path(),
					Index:   types.MessageIndex(v),
					Values:  [][]byte{d},
				})
				if err != nil {
					panic(err)
				}

				// Advance the time for each log entry.
				fx.tc.Add(time.Second)
			}
		}

		// Set up our testing archival task.
		fx.expired = 10 * time.Minute
		fx.task = &logdog.ArchiveTask{
			Project: fx.project,
			Id:      "coordinator-stream-id",
			Realm:   "foo:bar",
		}
		fx.expired++ // This represents a time PAST CompletePeriod.

		// Set up our test Coordinator client stubs.
		fx.stream = logdog.LoadStreamResponse{
			State: &logdog.InternalLogStreamState{
				ProtoVersion:  logpb.Version,
				TerminalIndex: -1,
				Archived:      false,
				Purged:        false,
			},
		}

		// Allow tests to modify the log stream descriptor.
		fx.reloadDesc = func() {
			descBytes, err := proto.Marshal(&fx.desc)
			if err != nil {
				panic(err)
			}
			fx.stream.Desc = descBytes
		}
		fx.reloadDesc()

		fx.sc = testServicesClient{
			lsCallback: func(req *logdog.LoadStreamRequest) (*logdog.LoadStreamResponse, error) {
				return &fx.stream, nil
			},
			asCallback: func(req *logdog.ArchiveStreamRequest) error {
				fx.archiveRequest = req
				return fx.archiveStreamErr
			},
		}

		stBase := Settings{}
		fx.ar = Archivist{
			Service: &fx.sc,
			SettingsLoader: func(c context.Context, project string) (*Settings, error) {
				// Extra slashes to test concatenation,.
				st := stBase
				st.GSBase = gs.Path(fmt.Sprintf("gs://archival/%s/path/to/archive/", project))
				st.GSStagingBase = gs.Path(fmt.Sprintf("gs://archival-staging/%s/path/to/archive/", project))
				st.CloudLoggingProjectID = func() string { return fx.clProject }()
				st.CloudLoggingBufferLimit = fx.CLBufferLimit
				return &st, nil
			},
			Storage:         fx.st,
			GSClientFactory: gscFactory,
			CLClientFactory: fx.clcFactory,
		}

		fx.gsURL = func(project, name string) string {
			return fmt.Sprintf("gs://archival/%s/path/to/archive/%s/%s/%s", project, project, fx.desc.Path(), name)
		}

		// hasStreams can be called to check that the retained archiveRequest had
		// data sizes for the named archive stream types.
		//
		// After checking, the values are set to zero. This allows us to use
		// ShouldEqual without hardcoding specific archival sizes into the results.
		fx.hasStreams = func(t *testing.T, log, index, data bool) bool {
			t.Helper()
			assert.Loosely(t, fx.archiveRequest, should.NotBeNil)
			if (log && fx.archiveRequest.StreamSize <= 0) ||
				(index && fx.archiveRequest.IndexSize <= 0) {
				return false
			}

			fx.archiveRequest.StreamSize = 0
			fx.archiveRequest.IndexSize = 0
			return true
		}

		return fx
	}

	t.Run(`Will return task and fail to archive if the specified stream state could not be loaded.`, func(t *testing.T) {
		fx := setup(t)
		fx.sc.lsCallback = func(*logdog.LoadStreamRequest) (*logdog.LoadStreamResponse, error) {
			return nil, errors.New("does not exist")
		}

		assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.ErrLike("does not exist"))
	})

	t.Run(`Will consume task and refrain from archiving if the stream is already archived.`, func(t *testing.T) {
		fx := setup(t)
		fx.stream.State.Archived = true

		assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
		assert.Loosely(t, fx.archiveRequest, should.BeNil)
	})

	t.Run(`Will consume task and refrain from archiving if the stream is purged.`, func(t *testing.T) {
		fx := setup(t)
		fx.stream.State.Purged = true

		assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
		assert.Loosely(t, fx.archiveRequest, should.BeNil)
	})

	t.Run(`With terminal index "3"`, func(t *testing.T) {
		setupTerminal3 := func(t *testing.T) *archivistFixture {
			t.Helper()
			fx := setup(t)
			fx.stream.State.TerminalIndex = 3
			return fx
		}

		t.Run(`Will consume the task if the log stream has no entries.`, func(t *testing.T) {
			fx := setupTerminal3(t)
			assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.BeZero)
			assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
			assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.BeZero)
		})

		t.Run(`Will archive {0, 1, 2, 4} (incomplete).`, func(t *testing.T) {
			fx := setupTerminal3(t)
			fx.addTestEntry(fx.project, 0, 1, 2, 4)
			assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.Equal(4))
			assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
			assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.BeZero)
		})

		t.Run(`Will successfully archive {0, 1, 2, 3, 4}, stopping at the terminal index.`, func(t *testing.T) {
			fx := setupTerminal3(t)
			fx.addTestEntry(fx.project, 0, 1, 2, 3, 4)

			assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.Equal(5))
			assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
			assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.BeZero)

			assert.Loosely(t, fx.hasStreams(t, true, true, true), should.BeTrue)

			assert.Loosely(t, fx.archiveRequest, should.Match(&logdog.ArchiveStreamRequest{
				Project:       fx.project,
				Id:            fx.task.Id,
				LogEntryCount: 4,
				TerminalIndex: 3,

				StreamUrl: fx.gsURL(fx.project, "logstream.entries"),
				IndexUrl:  fx.gsURL(fx.project, "logstream.index"),
			}))
		})

		t.Run(`Will truncate long descriptor paths in GS filenames`, func(t *testing.T) {
			fx := setupTerminal3(t)
			fx.desc.Name = strings.Repeat("very/long/prefix/", 200)
			assert.Loosely(t, len(fx.desc.Path()), should.BeGreaterThan(2048))
			fx.reloadDesc()
			fx.addTestEntry(fx.project, 0, 1)

			assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)

			// GS allows up to 1024 bytes long names.
			assert.Loosely(t, len(fx.archiveRequest.StreamUrl[len("gs://archival/"):]), should.BeLessThan(1024))
			assert.Loosely(t, len(fx.archiveRequest.IndexUrl[len("gs://archival/"):]), should.BeLessThan(1024))

			// While not essential, it's nice to put both files under the same
			// GS "directory".
			gsDirName := func(p string) string { return p[0:strings.LastIndex(p, "/")] }
			assert.Loosely(t, gsDirName(fx.archiveRequest.StreamUrl), should.Equal(gsDirName(fx.archiveRequest.IndexUrl)))
		})

		t.Run(`When a transient archival error occurs, will not consume the task.`, func(t *testing.T) {
			fx := setupTerminal3(t)
			fx.addTestEntry(fx.project, 0, 1, 2, 3, 4)
			fx.gsc.newWriterErr = func(*testGSWriter) error { return errors.New("test error", transient.Tag) }

			assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.Equal(5))
			assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.ErrLike("test error"))
			assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.Equal(5))
		})

		t.Run(`When a non-transient archival error occurs`, func(t *testing.T) {
			setupNonTransient := func(t *testing.T) (*archivistFixture, *error) {
				t.Helper()
				fx := setupTerminal3(t)
				fx.addTestEntry(fx.project, 0, 1, 2, 3, 4)
				archiveErr := errors.New("archive failure error")
				fx.gsc.newWriterErr = func(*testGSWriter) error { return archiveErr }
				return fx, &archiveErr
			}

			t.Run(`If remote report returns an error, do not consume the task.`, func(t *testing.T) {
				fx, _ := setupNonTransient(t)
				fx.archiveStreamErr = errors.New("test error", transient.Tag)

				assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.Equal(5))
				assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.ErrLike("test error"))
				assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.Equal(5))

				assert.Loosely(t, fx.archiveRequest, should.Match(&logdog.ArchiveStreamRequest{
					Project: fx.project,
					Id:      fx.task.Id,
					Error:   "archive failure error",
				}))
			})

			t.Run(`If remote report returns success, the task is consumed.`, func(t *testing.T) {
				fx, _ := setupNonTransient(t)
				assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.Equal(5))
				assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
				assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.BeZero)
				assert.Loosely(t, fx.archiveRequest, should.Match(&logdog.ArchiveStreamRequest{
					Project: fx.project,
					Id:      fx.task.Id,
					Error:   "archive failure error",
				}))
			})

			t.Run(`If an empty error string is supplied, the generic error will be filled in.`, func(t *testing.T) {
				fx, archiveErr := setupNonTransient(t)
				*archiveErr = errors.New("")

				assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
				assert.Loosely(t, fx.archiveRequest, should.Match(&logdog.ArchiveStreamRequest{
					Project: fx.project,
					Id:      fx.task.Id,
					Error:   "archival error",
				}))
			})
		})
	})

	t.Run(`When not enforcing stream completeness`, func(t *testing.T) {
		setupExpired := func(t *testing.T) *archivistFixture {
			t.Helper()
			fx := setup(t)
			fx.stream.Age = durationpb.New(fx.expired)
			return fx
		}

		t.Run(`With no terminal index`, func(t *testing.T) {
			t.Run(`Will successfully archive if there are no entries.`, func(t *testing.T) {
				fx := setupExpired(t)
				assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)

				assert.Loosely(t, fx.hasStreams(t, true, true, false), should.BeTrue)
				assert.Loosely(t, fx.archiveRequest, should.Match(&logdog.ArchiveStreamRequest{
					Project:       fx.project,
					Id:            fx.task.Id,
					LogEntryCount: 0,
					TerminalIndex: -1,

					StreamUrl: fx.gsURL(fx.project, "logstream.entries"),
					IndexUrl:  fx.gsURL(fx.project, "logstream.index"),
				}))
			})

			t.Run(`With {0, 1, 2, 4} (incomplete) will archive the stream and update its terminal index.`, func(t *testing.T) {
				fx := setupExpired(t)
				fx.addTestEntry(fx.project, 0, 1, 2, 4)

				assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.Equal(4))
				assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
				assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.BeZero)

				assert.Loosely(t, fx.hasStreams(t, true, true, true), should.BeTrue)
				assert.Loosely(t, fx.archiveRequest, should.Match(&logdog.ArchiveStreamRequest{
					Project:       fx.project,
					Id:            fx.task.Id,
					LogEntryCount: 4,
					TerminalIndex: 4,

					StreamUrl: fx.gsURL(fx.project, "logstream.entries"),
					IndexUrl:  fx.gsURL(fx.project, "logstream.index"),
				}))
			})
		})

		t.Run(`With terminal index 3`, func(t *testing.T) {
			setupExpiredTerminal3 := func(t *testing.T) *archivistFixture {
				t.Helper()
				fx := setupExpired(t)
				fx.stream.State.TerminalIndex = 3
				return fx
			}

			t.Run(`Will successfully archive if there are no entries.`, func(t *testing.T) {
				fx := setupExpiredTerminal3(t)
				assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)

				assert.Loosely(t, fx.hasStreams(t, true, true, false), should.BeTrue)
				assert.Loosely(t, fx.archiveRequest, should.Match(&logdog.ArchiveStreamRequest{
					Project:       fx.project,
					Id:            fx.task.Id,
					LogEntryCount: 0,
					TerminalIndex: -1,

					StreamUrl: fx.gsURL(fx.project, "logstream.entries"),
					IndexUrl:  fx.gsURL(fx.project, "logstream.index"),
				}))
			})

			t.Run(`With {0, 1, 2, 4} (incomplete) will archive the stream and update its terminal index to 2.`, func(t *testing.T) {
				fx := setupExpiredTerminal3(t)
				fx.addTestEntry(fx.project, 0, 1, 2, 4)

				assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.Equal(4))
				assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
				assert.Loosely(t, fx.st.Count(fx.project, fx.desc.Path()), should.BeZero)

				assert.Loosely(t, fx.hasStreams(t, true, true, true), should.BeTrue)
				assert.Loosely(t, fx.archiveRequest, should.Match(&logdog.ArchiveStreamRequest{
					Project:       fx.project,
					Id:            fx.task.Id,
					LogEntryCount: 3,
					TerminalIndex: 2,

					StreamUrl: fx.gsURL(fx.project, "logstream.entries"),
					IndexUrl:  fx.gsURL(fx.project, "logstream.index"),
				}))
			})
		})
	})

	t.Run(`With an empty project name, will fail and consume the task.`, func(t *testing.T) {
		fx := setup(t)
		fx.task.Project = ""

		assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
	})

	t.Run(`With a project name, of which config doesn't exist, will fail and consume the task`, func(t *testing.T) {
		fx := setup(t)
		fx.task.Project = "valid-project-but-cfg-not-exist"

		_, ok := fx.lucicfg[config.Set("projects/"+fx.task.Project)]
		assert.Loosely(t, ok, should.BeFalse)
		assert.Loosely(t, config.ValidateProjectName(fx.task.Project), should.BeNil)
		assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
	})

	t.Run(`With an invalid project name, will fail and consume the task.`, func(t *testing.T) {
		fx := setup(t)
		fx.task.Project = "!!! invalid project name !!!"

		assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
	})

	// Simulate failures during the various stream generation operations.
	t.Run(`Stream generation failures`, func(t *testing.T) {
		for _, failName := range []string{"/logstream.entries", "/logstream.index"} {
			for _, testCase := range []struct {
				name  string
				setup func(fx *archivistFixture, failName string)
			}{
				{"writer create failure", func(fx *archivistFixture, failName string) {
					fx.gsc.newWriterErr = func(w *testGSWriter) error {
						if strings.HasSuffix(string(w.path), failName) {
							return errors.New("test error", transient.Tag)
						}
						return nil
					}
				}},

				{"write failure", func(fx *archivistFixture, failName string) {
					fx.gsc.newWriterErr = func(w *testGSWriter) error {
						if strings.HasSuffix(string(w.path), failName) {
							w.writeErr = errors.New("test error", transient.Tag)
						}
						return nil
					}
				}},

				{"rename failure", func(fx *archivistFixture, failName string) {
					fx.gsc.renameErr = func(src, dst gs.Path) error {
						if strings.HasSuffix(string(src), failName) {
							return errors.New("test error", transient.Tag)
						}
						return nil
					}
				}},

				{"close failure", func(fx *archivistFixture, failName string) {
					fx.gsc.newWriterErr = func(w *testGSWriter) error {
						if strings.HasSuffix(string(w.path), failName) {
							w.closeErr = errors.New("test error", transient.Tag)
						}
						return nil
					}
				}},

				{"delete failure after other failure", func(fx *archivistFixture, failName string) {
					// Simulate a write failure. This is the error that will actually
					// be returned.
					fx.gsc.newWriterErr = func(w *testGSWriter) error {
						if strings.HasSuffix(string(w.path), failName) {
							w.writeErr = errors.New("test error", transient.Tag)
						}
						return nil
					}

					// This will trigger when NewWriter fails from the above
					// instrumentation.
					fx.gsc.deleteErr = func(p gs.Path) error {
						if strings.HasSuffix(string(p), failName) {
							return errors.New("other error")
						}
						return nil
					}
				}},
			} {
				t.Run(fmt.Sprintf(`Can handle %s for %s, and will not archive.`, testCase.name, failName), func(t *testing.T) {
					fx := setup(t)
					fx.stream.State.TerminalIndex = 3
					fx.addTestEntry(fx.project, 0, 1, 2, 3)
					testCase.setup(fx, failName)

					assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.ErrLike("test error"))
					assert.Loosely(t, fx.archiveRequest, should.BeNil)
				})
			}
		}
	})

	t.Run(`Will update metric`, func(t *testing.T) {
		dSum := func(val any) float64 {
			return val.(*distribution.Distribution).Sum()
		}

		t.Run(`tsCount`, func(t *testing.T) {
			t.Run(`With failure`, func(t *testing.T) {
				fx := setup(t)
				ms := tsmon.Store(fx.c)
				fv := func(vs ...any) []any {
					ret := []any{fx.project}
					return append(ret, vs...)
				}

				fx.sc.lsCallback = func(*logdog.LoadStreamRequest) (*logdog.LoadStreamResponse, error) {
					return nil, errors.New("beep")
				}
				assert.Loosely(t, fx.ar.ArchiveTask(fx.c, fx.task), should.ErrLike("beep"))
				assert.Loosely(t, ms.Get(fx.c, tsCount, fv(false)), should.Equal(1))
			})
			t.Run(`With success`, func(t *testing.T) {
				fx := setup(t)
				ms := tsmon.Store(fx.c)
				fv := func(vs ...any) []any {
					ret := []any{fx.project}
					return append(ret, vs...)
				}

				assert.Loosely(t, fx.ar.ArchiveTask(fx.c, fx.task), should.BeNil)
				assert.Loosely(t, ms.Get(fx.c, tsCount, fv(true)), should.Equal(1))
			})
		})

		t.Run(`All others`, func(t *testing.T) {
			fx := setup(t)
			ms := tsmon.Store(fx.c)
			fv := func(vs ...any) []any {
				ret := []any{fx.project}
				return append(ret, vs...)
			}

			fx.addTestEntry(fx.project, 0, 1, 2, 3, 4)
			assert.Loosely(t, fx.ar.ArchiveTask(fx.c, fx.task), should.BeNil)

			st := logpb.StreamType_TEXT.String()
			assert.That(t, dSum(ms.Get(fx.c, tsSize, fv("entries", st))), should.Equal(116.))
			assert.That(t, dSum(ms.Get(fx.c, tsSize, fv("index", st))), should.Equal(58.))
			assert.Loosely(t, ms.Get(fx.c, tsTotalBytes, fv("entries", st)), should.Equal(116))
			assert.Loosely(t, ms.Get(fx.c, tsTotalBytes, fv("index", st)), should.Equal(58))
			assert.That(t, dSum(ms.Get(fx.c, tsLogEntries, fv(st))), should.Equal(5.))
			assert.Loosely(t, ms.Get(fx.c, tsTotalLogEntries, fv(st)), should.Equal(5))
		})
	})

	t.Run(`Will construct CLClient if CloudLoggingProjectID is set.`, func(t *testing.T) {
		setupCL := func(t *testing.T) *archivistFixture {
			t.Helper()
			fx := setup(t)
			fx.desc.StreamType = logpb.StreamType_TEXT
			fx.reloadDesc()
			return fx
		}

		t.Run(`w/ projectScope`, func(t *testing.T) {
			fx := setupCL(t)
			assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
			assert.Loosely(t, fx.clc, should.NotBeNil)
			assert.Loosely(t, fx.clc.clProject, should.Equal(fx.clProject))
			assert.Loosely(t, fx.clc.luciProject, should.Equal(fx.project))
		})

		t.Run(`w/ CommonLabels`, func(t *testing.T) {
			// CommonLabels returns a private type, commonLabels.
			findCommonLabels := func(opts []cl.LoggerOption) cl.LoggerOption {
				labelsType := reflect.TypeOf(cl.CommonLabels(nil))
				for _, opt := range opts {
					if reflect.TypeOf(opt) == labelsType {
						return opt
					}
				}
				return nil
			}

			setupCommonLabels := func(t *testing.T) (*archivistFixture, *[]cl.LoggerOption) {
				t.Helper()
				fx := setupCL(t)
				var opts []cl.LoggerOption
				fx.ar.CLClientFactory = func(ctx context.Context, lp, cp string, onError func(err error)) (CLClient, error) {
					clc, err := fx.clcFactory(fx.c, lp, cp, func(err error) {})
					clc.(*testCLClient).loggerFn = func(n string, los ...cl.LoggerOption) *cl.Logger {
						opts = los
						return &cl.Logger{}
					}
					return clc, err
				}
				return fx, &opts
			}

			t.Run(`w/ realm`, func(t *testing.T) {
				fx, opts := setupCommonLabels(t)
				fx.task.Realm = "project:bucket"
				assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
				assert.Loosely(t, fx.clc, should.NotBeNil)
				assert.Loosely(t, findCommonLabels(*opts), should.Match(cl.CommonLabels(
					map[string]string{"realm": "project:bucket"})))
			})

			t.Run(`w/o realm`, func(t *testing.T) {
				fx, opts := setupCommonLabels(t)
				fx.task.Realm = ""
				assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
				assert.Loosely(t, fx.clc, should.NotBeNil)
				assert.Loosely(t, findCommonLabels(*opts), should.Match(cl.CommonLabels(
					map[string]string{})))
			})
		})
	})

	t.Run(`Will not construct CLClient`, func(t *testing.T) {
		t.Run(`if CloudLoggingProjectID is not set.`, func(t *testing.T) {
			fx := setup(t)
			fx.desc.StreamType = logpb.StreamType_TEXT
			fx.reloadDesc()

			fx.clProject = ""
			assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
			assert.Loosely(t, fx.clc, should.BeNil)
		})

		t.Run(`if StreamType is not TEXT.`, func(t *testing.T) {
			fx := setup(t)
			fx.desc.StreamType = logpb.StreamType_BINARY
			fx.reloadDesc()

			fx.clProject = ""
			assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
			assert.Loosely(t, fx.clc, should.BeNil)
		})
	})

	t.Run(`Will close CLClient`, func(t *testing.T) {
		fx := setup(t)
		assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
		assert.Loosely(t, fx.clc.isClosed, should.BeTrue)
	})

	t.Run("Will validate CloudLoggingProjectID.", func(t *testing.T) {
		fx := setup(t)
		fx.clProject = "123-foo"
		assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.ErrLike("must start with a lowercase"))
	})

	t.Run("Will ping", func(t *testing.T) {
		fx := setup(t)
		fx.ar.CLClientFactory = func(ctx context.Context, lp, cp string, onError func(err error)) (CLClient, error) {
			clc, err := fx.clcFactory(fx.c, lp, cp, func(err error) {})
			clc.(*testCLClient).pingFn = func(context.Context) error {
				return errors.New("Permission Denied")
			}
			return clc, err
		}
		assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.ErrLike("failed to ping"))
	})

	t.Run(`Will construct Cloud Logger`, func(t *testing.T) {
		setupCloudLogger := func(t *testing.T) (*archivistFixture, *string, *[]cl.LoggerOption) {
			t.Helper()
			fx := setup(t)
			// override the loggerFn to hook the params for the logger constructor.
			var logID string
			var opts []cl.LoggerOption
			fx.ar.CLClientFactory = func(ctx context.Context, lp, cp string, onError func(err error)) (CLClient, error) {
				clc, err := fx.clcFactory(fx.c, lp, cp, func(err error) {})
				clc.(*testCLClient).loggerFn = func(l string, os ...cl.LoggerOption) *cl.Logger {
					logID, opts = l, os
					return &cl.Logger{}
				}
				return clc, err
			}
			return fx, &logID, &opts
		}

		t.Run("With BufferedByteLimit", func(t *testing.T) {
			fx, logID, opts := setupCloudLogger(t)
			assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
			assert.Loosely(t, *logID, should.Equal("luci-logs"))
			assert.Loosely(t, (*opts)[2], should.Match(cl.BufferedByteLimit(fx.CLBufferLimit*1024*1024)))
		})

		t.Run("With MonitoredResource and labels", func(t *testing.T) {
			fx, logID, opts := setupCloudLogger(t)
			fx.desc.Tags = map[string]string{"key1": "val1"}
			fx.reloadDesc()
			assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)

			assert.Loosely(t, *logID, should.Equal("luci-logs"))
			assert.Loosely(t, (*opts)[0], should.Match(cl.CommonLabels(
				map[string]string{"key1": "val1", "realm": "foo:bar"},
			)))
			assert.Loosely(t, (*opts)[1], should.Match(cl.CommonResource(&mrpb.MonitoredResource{
				Type: "generic_task",
				Labels: map[string]string{
					"project_id": fx.project,
					"location":   fx.desc.Name,
					"namespace":  fx.desc.Prefix,
					"job":        "cloud-logging-export",
				},
			})))
		})

		t.Run("With luci.CloudLogExportID", func(t *testing.T) {
			t.Run("Valid", func(t *testing.T) {
				fx, logID, _ := setupCloudLogger(t)
				fx.desc.Tags = map[string]string{"luci.CloudLogExportID": "try:pixel_1"}
				fx.reloadDesc()
				assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
				assert.Loosely(t, *logID, should.Equal("try:pixel_1"))
			})

			t.Run("Empty", func(t *testing.T) {
				fx, logID, _ := setupCloudLogger(t)
				fx.desc.Tags = map[string]string{"luci.CloudLogExportID": ""}
				fx.reloadDesc()
				assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
				assert.Loosely(t, *logID, should.Equal("luci-logs"))
			})

			t.Run("Invalid chars", func(t *testing.T) {
				fx, logID, _ := setupCloudLogger(t)
				fx.desc.Tags = map[string]string{"luci.CloudLogExportID": "/try:pixel_1"}
				fx.reloadDesc()
				assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
				assert.Loosely(t, *logID, should.Equal("luci-logs"))
			})

			t.Run("Too long", func(t *testing.T) {
				fx, logID, _ := setupCloudLogger(t)
				longID := make([]rune, 512)
				for i := range 512 {
					longID[i] = '1'
				}

				fx.desc.Tags = map[string]string{"luci.CloudLogExportID": string(longID)}
				fx.reloadDesc()
				assert.Loosely(t, fx.ar.archiveTaskImpl(fx.c, fx.task), should.BeNil)
				assert.Loosely(t, *logID, should.Equal("luci-logs"))
			})
		})
	})
}

func TestStagingPaths(t *testing.T) {
	newSA := func() stagedArchival {
		return stagedArchival{
			Settings: &Settings{
				GSBase:        gs.MakePath("base-bucket", "base-dir"),
				GSStagingBase: gs.MakePath("staging-bucket", "staging-dir"),
			},
			project: "some-project",
		}
	}

	t.Run("Fits limits", func(t *testing.T) {
		sa := newSA()
		sa.path = "some-prefix/+/a/b/c/d/e"
		assert.Loosely(t, sa.makeStagingPaths(120), should.BeNil)

		assert.Loosely(t, sa.stream.staged, should.Equal(gs.Path("gs://staging-bucket/staging-dir/some-project/p/lvAr3dzO3sXWufWt_4VTeV3-Me1qanKMnwLP90BacPQ/+/a/b/c/d/e/logstream.entries")))
		assert.Loosely(t, sa.stream.final, should.Equal(gs.Path("gs://base-bucket/base-dir/some-project/some-prefix/+/a/b/c/d/e/logstream.entries")))

		assert.Loosely(t, sa.index.staged, should.Equal(gs.Path("gs://staging-bucket/staging-dir/some-project/p/lvAr3dzO3sXWufWt_4VTeV3-Me1qanKMnwLP90BacPQ/+/a/b/c/d/e/logstream.index")))
		assert.Loosely(t, sa.index.final, should.Equal(gs.Path("gs://base-bucket/base-dir/some-project/some-prefix/+/a/b/c/d/e/logstream.index")))
	})

	t.Run("Gets truncated", func(t *testing.T) {
		sa := newSA()
		sa.path = "some-prefix/+/1234567890abcdef1234567890abcdef1234567890abcdef1234567890abcdef"
		assert.Loosely(t, sa.makeStagingPaths(120), should.BeNil)

		assert.Loosely(t, sa.stream.staged, should.Equal(gs.Path("gs://staging-bucket/staging-dir/some-project/p/lvAr3dzO3sXWufWt_4VTeV3-Me1qanKMnwLP90BacPQ/+/12-TRUNCATED-NatSoX9rqDX5JD2f/logstream.entries")))
		assert.Loosely(t, sa.stream.final, should.Equal(gs.Path("gs://base-bucket/base-dir/some-project/some-prefix/+/12-TRUNCATED-NatSoX9rqDX5JD2f/logstream.entries")))

		assert.Loosely(t, sa.index.staged, should.Equal(gs.Path("gs://staging-bucket/staging-dir/some-project/p/lvAr3dzO3sXWufWt_4VTeV3-Me1qanKMnwLP90BacPQ/+/12-TRUNCATED-NatSoX9rqDX5JD2f/logstream.index")))
		assert.Loosely(t, sa.index.final, should.Equal(gs.Path("gs://base-bucket/base-dir/some-project/some-prefix/+/12-TRUNCATED-NatSoX9rqDX5JD2f/logstream.index")))

		for _, p := range []stagingPaths{sa.stream, sa.index} {
			assert.Loosely(t, len(p.staged.Filename()), should.BeLessThanOrEqual(120))
			assert.Loosely(t, len(p.final.Filename()), should.BeLessThanOrEqual(120))
		}
	})
}
