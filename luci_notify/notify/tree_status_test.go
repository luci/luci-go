// Copyright 2020 The LUCI Authors.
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

package notify

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	grpc "google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	grpcstatus "google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/logging/memlogger"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	tspb "go.chromium.org/luci/tree_status/proto/v1"

	notifypb "go.chromium.org/luci/luci_notify/api/config"
	"go.chromium.org/luci/luci_notify/common"
	"go.chromium.org/luci/luci_notify/config"
)

var defaultTestTreeProjects = map[string][]string{
	"chromium": {"chromium"},
	"v8":       {"v8", "v8-internal"},
	"infra":    {"infra", "infra-internal"},
}

// fakeTreeStatusClient simulates the behaviour of a real tree status instance,
// but locally, in-memory.
type fakeTreeStatusClient struct {
	statusForHosts map[string]treeStatus
	treesForHosts  map[string]*tspb.Tree
	getTreeErr     map[string]error
	postCalls      int
	mu             sync.Mutex
}

func (ts *fakeTreeStatusClient) getTree(c context.Context, treeName string) (*tspb.Tree, error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	if err, ok := ts.getTreeErr[treeName]; ok {
		return nil, err
	}
	if ts.treesForHosts != nil {
		if tree, ok := ts.treesForHosts[treeName]; ok {
			return tree, nil
		}
		return nil, grpcstatus.Errorf(codes.NotFound, "tree %q not found", treeName)
	}
	if projects, ok := defaultTestTreeProjects[treeName]; ok {
		return &tspb.Tree{
			Name:     fmt.Sprintf("trees/%s", treeName),
			Projects: projects,
		}, nil
	}
	return nil, grpcstatus.Errorf(codes.NotFound, "tree %q not found", treeName)
}

func (ts *fakeTreeStatusClient) getStatus(c context.Context, treeName string) (*treeStatus, error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	status, exists := ts.statusForHosts[treeName]
	if exists {
		return &status, nil
	}
	return nil, errors.New(fmt.Sprintf("No status for treeName %s", treeName))
}

func (ts *fakeTreeStatusClient) postStatus(c context.Context, message string, treeName string, status config.TreeCloserStatus, closingBuilderName string) error {
	ts.mu.Lock()
	defer ts.mu.Unlock()

	var messageStatus config.TreeCloserStatus
	if strings.Contains(message, "Tree is closed") {
		messageStatus = config.Closed
	} else {
		messageStatus = config.Open
	}
	if messageStatus != status {
		return errors.New("message status does not match provided status")
	}

	ts.postCalls++
	ts.statusForHosts[treeName] = treeStatus{
		username:           "buildbot@chromium.org",
		message:            message,
		status:             status,
		timestamp:          time.Now(),
		closingBuilderName: closingBuilderName,
	}
	return nil
}

func TestUpdateTrees(t *testing.T) {
	type env struct {
		c               context.Context
		log             *memlogger.MemLogger
		builder1        *config.Builder
		builder2        *config.Builder
		builder3        *config.Builder
		builder4        *config.Builder
		builder5        *config.Builder
		builder6        *config.Builder
		builder7        *config.Builder
		earlierTime     time.Time
		evenEarlierTime time.Time
		testUpdateTrees func(initialTreeStatus, builder1Status, builder2Status, expectedStatus config.TreeCloserStatus)
	}

	setup := func(t *testing.T) *env {
		t.Helper()
		c := memory.Use(context.Background())
		c = common.SetAppIDForTest(c, "luci-notify-test")

		datastore.GetTestable(c).Consistent(true)
		c = memlogger.Use(c)
		log := logging.Get(c).(*memlogger.MemLogger)

		project1 := &config.Project{Name: "chromium", TreeClosingEnabled: true}
		project1Key := datastore.KeyForObj(c, project1)
		builder1 := &config.Builder{ProjectKey: project1Key, ID: "ci/builder1"}
		builder2 := &config.Builder{ProjectKey: project1Key, ID: "ci/builder2"}
		builder3 := &config.Builder{ProjectKey: project1Key, ID: "ci/builder3"}
		builder4 := &config.Builder{ProjectKey: project1Key, ID: "ci/builder4"}
		builder7 := &config.Builder{ProjectKey: project1Key, ID: "buildbucket/dart/luci.dart.ci/dart-sdk-win"}

		project2 := &config.Project{Name: "infra", TreeClosingEnabled: false}
		project2Key := datastore.KeyForObj(c, project2)
		builder5 := &config.Builder{ProjectKey: project2Key, ID: "ci/builder5"}
		builder6 := &config.Builder{ProjectKey: project2Key, ID: "ci/builder6"}

		assert.Loosely(t, datastore.Put(c, project1, builder1, builder2, builder3, builder4, project2, builder5, builder6), should.BeNil)

		earlierTime := time.Now().AddDate(-1, 0, 0).UTC()
		evenEarlierTime := time.Now().AddDate(-2, 0, 0).UTC()

		// Helper function for basic tests. Sets an initial tree state, adds two tree closers
		// for the tree, and checks that updateTrees sets the tree to the correct state.
		testUpdateTrees := func(initialTreeStatus, builder1Status, builder2Status, expectedStatus config.TreeCloserStatus) {
			t.Helper()
			var statusMessage string
			if initialTreeStatus == config.Open {
				statusMessage = "Open for business"
			} else {
				statusMessage = "Closed up"
			}
			ts := fakeTreeStatusClient{
				statusForHosts: map[string]treeStatus{
					"chromium": {
						username:  botUsernames[0],
						message:   statusMessage,
						status:    initialTreeStatus,
						timestamp: earlierTime,
					},
				},
			}

			assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
				BuilderKey: datastore.KeyForObj(c, builder1),
				TreeName:   "chromium",
				TreeCloser: notifypb.TreeCloser{},
				Status:     builder1Status,
				Timestamp:  time.Now().UTC(),
				// In fully automatic operation, this should not be considered.
				BuildCreateTime: evenEarlierTime,
			}), should.BeNil)
			assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
				BuilderKey: datastore.KeyForObj(c, builder2),
				TreeName:   "chromium",
				TreeCloser: notifypb.TreeCloser{},
				Status:     builder2Status,
				Timestamp:  time.Now().UTC(),
				// In fully automatic operation, this should not be considered.
				BuildCreateTime: evenEarlierTime,
			}), should.BeNil)

			assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

			status, err := ts.getStatus(c, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, status.status, should.Equal(expectedStatus))
		}

		return &env{
			c:               c,
			log:             log,
			builder1:        builder1,
			builder2:        builder2,
			builder3:        builder3,
			builder4:        builder4,
			builder5:        builder5,
			builder6:        builder6,
			builder7:        builder7,
			earlierTime:     earlierTime,
			evenEarlierTime: evenEarlierTime,
			testUpdateTrees: testUpdateTrees,
		}
	}

	t.Run("Open, both TCs failing, closes", func(t *testing.T) {
		setup(t).testUpdateTrees(config.Open, config.Closed, config.Closed, config.Closed)
	})

	t.Run("Open, 1 failing & 1 passing TC, closes", func(t *testing.T) {
		setup(t).testUpdateTrees(config.Open, config.Closed, config.Open, config.Closed)
	})

	t.Run("Open, both TCs passing, stays open", func(t *testing.T) {
		setup(t).testUpdateTrees(config.Open, config.Open, config.Open, config.Open)
	})

	t.Run("Closed, both TCs failing, stays closed", func(t *testing.T) {
		setup(t).testUpdateTrees(config.Closed, config.Closed, config.Closed, config.Closed)
	})

	t.Run("Closed, 1 failing & 1 passing TC, stays closed", func(t *testing.T) {
		setup(t).testUpdateTrees(config.Closed, config.Closed, config.Open, config.Closed)
	})

	t.Run("Closed, both TCs, stays closed", func(t *testing.T) {
		setup(t).testUpdateTrees(config.Closed, config.Closed, config.Open, config.Closed)
	})

	t.Run("Closed manually, doesn't re-open", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  "somedev@chromium.org",
					message:   "Closed because of reasons",
					status:    config.Closed,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Open,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Closed))
	})

	t.Run("Opened manually, stays open with no new failures", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		evenEarlierTime := e.evenEarlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  "somedev@chromium.org",
					message:   "Opened, because I feel like it",
					status:    config.Open,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Closed,
			Timestamp:       evenEarlierTime,
			BuildCreateTime: evenEarlierTime,
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
		assert.Loosely(t, status.message, should.Equal("Opened, because I feel like it"))
	})

	t.Run("Opened manually, stays open with new failures on previously started builds", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		evenEarlierTime := e.evenEarlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  "somedev@chromium.org",
					message:   "Opened, because I feel like it",
					status:    config.Open,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: evenEarlierTime,
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
		assert.Loosely(t, status.message, should.Equal("Opened, because I feel like it"))
	})

	t.Run("Opened manually, closes on new failure", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  "somedev@chromium.org",
					message:   "Opened, because I feel like it",
					status:    config.Open,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Closed))
		assert.Loosely(t, status.closingBuilderName, should.Equal("projects/chromium/buckets/ci/builders/builder1"))
	})

	t.Run("Opened manually, closes on new failure, with old builder ID", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder7 := e.builder7
		earlierTime := e.earlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  "somedev@chromium.org",
					message:   "Opened, because I feel like it",
					status:    config.Open,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder7),
			TreeName:        "chromium",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Closed))
		assert.Loosely(t, status.closingBuilderName, should.BeEmpty)
	})

	t.Run("Multiple trees", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		builder2 := e.builder2
		builder3 := e.builder3
		earlierTime := e.earlierTime
		evenEarlierTime := e.evenEarlierTime
		v8Project := &config.Project{Name: "v8", TreeClosingEnabled: true}
		v8ProjectKey := datastore.KeyForObj(c, v8Project)
		v8Builder1 := &config.Builder{ProjectKey: v8ProjectKey, ID: "ci/builder1"}
		v8Builder2 := &config.Builder{ProjectKey: v8ProjectKey, ID: "ci/builder2"}
		v8Builder3 := &config.Builder{ProjectKey: v8ProjectKey, ID: "ci/builder3"}
		assert.Loosely(t, datastore.Put(c, v8Project, v8Builder1, v8Builder2, v8Builder3), should.BeNil)

		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Closed up",
					status:    config.Closed,
					timestamp: evenEarlierTime,
				},
				"v8": {
					username:  botUsernames[0],
					message:   "Open for business",
					status:    config.Open,
					timestamp: evenEarlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey: datastore.KeyForObj(c, builder1),
			TreeName:   "chromium",
			TreeCloser: notifypb.TreeCloser{},
			Status:     config.Open,
			Timestamp:  time.Now().UTC(),
		}), should.BeNil)
		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey: datastore.KeyForObj(c, builder2),
			TreeName:   "chromium",
			TreeCloser: notifypb.TreeCloser{},
			Status:     config.Open,
			Timestamp:  time.Now().UTC(),
		}), should.BeNil)
		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey: datastore.KeyForObj(c, builder3),
			TreeName:   "chromium",
			TreeCloser: notifypb.TreeCloser{},
			Status:     config.Open,
			Timestamp:  time.Now().UTC(),
		}), should.BeNil)

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey: datastore.KeyForObj(c, v8Builder1),
			TreeName:   "v8",
			TreeCloser: notifypb.TreeCloser{},
			Status:     config.Open,
			Timestamp:  time.Now().UTC(),
		}), should.BeNil)
		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey: datastore.KeyForObj(c, v8Builder2),
			TreeName:   "v8",
			TreeCloser: notifypb.TreeCloser{},
			Status:     config.Open,
			Timestamp:  time.Now().UTC(),
		}), should.BeNil)
		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, v8Builder3),
			TreeName:        "v8",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Closed,
			Timestamp:       earlierTime,
			BuildCreateTime: earlierTime,
			Message:         "Correct message",
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
		assert.Loosely(t, status.message, should.HavePrefix("Tree is open (Automatic: "))

		status, err = ts.getStatus(c, "v8")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Closed))
		assert.Loosely(t, status.message, should.Equal("Tree is closed (Automatic: Correct message)"))
		assert.Loosely(t, status.closingBuilderName, should.Equal("projects/v8/buckets/ci/builders/builder3"))
	})

	t.Run("Doesn't open when build is older than last status update", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		builder2 := e.builder2
		earlierTime := e.earlierTime
		evenEarlierTime := e.evenEarlierTime
		// This test replicates the likely state just after we've
		// automatically closed the tree: the tree is closed with
		// our username, and there is some failing TreeCloser older
		// than the status update.
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Tree is closed (Automatic: some builder failed)",
					status:    config.Closed,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Open,
			Timestamp:       evenEarlierTime,
			BuildCreateTime: evenEarlierTime,
		}, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder2),
			TreeName:        "chromium",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Closed,
			Timestamp:       evenEarlierTime,
			BuildCreateTime: evenEarlierTime,
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Closed))
		assert.Loosely(t, status.message, should.Equal("Tree is closed (Automatic: some builder failed)"))
	})

	t.Run("Doesn't open when a builder is still failing", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		builder2 := e.builder2
		earlierTime := e.earlierTime
		evenEarlierTime := e.evenEarlierTime
		// This test replicates the likely state after we've automatically
		// closed the tree, but some other builder has had a successful
		// build.
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Tree is closed (Automatic: some builder failed)",
					status:    config.Closed,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Open,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: evenEarlierTime,
		}, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder2),
			TreeName:        "chromium",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Closed,
			Timestamp:       evenEarlierTime,
			BuildCreateTime: evenEarlierTime,
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Closed))
		assert.Loosely(t, status.message, should.Equal("Tree is closed (Automatic: some builder failed)"))
	})

	t.Run("Multiple projects", func(t *testing.T) {
		e := setup(t)
		c := e.c
		log := e.log
		builder1 := e.builder1
		builder5 := e.builder5
		earlierTime := e.earlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Tree is closed (Automatic: some builder failed)",
					status:    config.Closed,
					timestamp: earlierTime,
				},
				"infra": {
					username:  botUsernames[0],
					message:   "Tree is open (Automatic: Yes!)",
					status:    config.Open,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Open,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
		}, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder5),
			TreeName:        "infra",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
			Message:         "Close it up!",
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
		assert.Loosely(t, status.message, should.HavePrefix("Tree is open (Automatic: "))

		status, err = ts.getStatus(c, "infra")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
		assert.Loosely(t, status.message, should.HavePrefix("Tree is open (Automatic: "))

		hasExpectedLog := false
		for _, log := range log.Messages() {
			if log.Level == logging.Info {
				hasExpectedLog = true
				assert.Loosely(t, log.Msg, should.Equal(`Would update status for infra to "Tree is closed (Automatic: Close it up!)"`))
			}
		}

		assert.Loosely(t, hasExpectedLog, should.BeTrue)
	})

	t.Run("Multiple projects, overlapping tree status hosts", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		builder2 := e.builder2
		builder5 := e.builder5
		builder6 := e.builder6
		earlierTime := e.earlierTime
		// Both projects are explicitly authorized on both trees here to test the
		// shared-tree case where one authorized project has tree_closing_enabled=true
		// and another authorized project has tree_closing_enabled=false.
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Tree is open (Flake)",
					status:    config.Open,
					timestamp: earlierTime,
				},
				"infra": {
					username:  botUsernames[0],
					message:   "Tree is closed (Automatic: Some builder failed)",
					status:    config.Closed,
					timestamp: earlierTime,
				},
			},
			treesForHosts: map[string]*tspb.Tree{
				"chromium": {
					Name:     "trees/chromium",
					Projects: []string{"chromium", "infra"},
				},
				"infra": {
					Name:     "trees/infra",
					Projects: []string{"infra", "chromium"},
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey: datastore.KeyForObj(c, builder1),
			TreeName:   "chromium",
			TreeCloser: notifypb.TreeCloser{},
			Status:     config.Open,
			Timestamp:  time.Now().UTC(),
		}, &config.TreeCloser{
			BuilderKey: datastore.KeyForObj(c, builder5),
			TreeName:   "chromium",
			TreeCloser: notifypb.TreeCloser{},
			Status:     config.Closed,
			Timestamp:  time.Now().UTC(),
		}, &config.TreeCloser{
			BuilderKey: datastore.KeyForObj(c, builder2),
			TreeName:   "infra",
			TreeCloser: notifypb.TreeCloser{},
			Status:     config.Open,
			Timestamp:  time.Now().UTC(),
		}, &config.TreeCloser{
			BuilderKey: datastore.KeyForObj(c, builder6),
			TreeName:   "infra",
			TreeCloser: notifypb.TreeCloser{},
			Status:     config.Closed,
			Timestamp:  time.Now().UTC(),
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
		assert.Loosely(t, status.message, should.Equal("Tree is open (Flake)"))

		status, err = ts.getStatus(c, "infra")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
		assert.Loosely(t, status.message, should.HavePrefix("Tree is open (Automatic: "))
	})

	t.Run("Message truncation", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		longCloseMessage := strings.Repeat("a", 1500)
		// Prefix: "Tree is closed (Automatic: " (length 27)
		// Postfix: "(" (length 1)
		// Expected truncated part of longMessage: 1024 - 27 ("Tree is closed (Automatic: ") - 3 ("...") - 1 = 993 'a's
		expectedClosedTruncatedMessage := "Tree is closed (Automatic: " + strings.Repeat("a", 993) + "...)"
		assert.Loosely(t, len(expectedClosedTruncatedMessage), should.Equal(1024))

		tsClose := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0], // Automatic
					message:   "Tree is open",
					status:    config.Open,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(), // Newer than treeStatus.timestamp
			BuildCreateTime: time.Now().UTC(), // Newer than treeStatus.timestamp
			Message:         longCloseMessage,
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &tsClose), should.BeNil)

		statusClose, errClose := tsClose.getStatus(c, "chromium")
		assert.Loosely(t, errClose, should.BeNil)
		assert.Loosely(t, statusClose.status, should.Equal(config.Closed))
		assert.Loosely(t, statusClose.message, should.Equal(expectedClosedTruncatedMessage))
		assert.Loosely(t, len(statusClose.message), should.Equal(1024))
	})

	t.Run("Message truncation unicode", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		// Each "é" is 2 bytes in UTF-8.
		longUnicodeMessage := strings.Repeat("é", 600) // 1200 bytes

		// Prefix: "Tree is closed (Automatic: " (length 27)
		// Suffix: ")" (length 1)
		// Ellipsis: "..." (length 3)
		// Max length for truncateString input: 1024 - 1 = 1023
		// Max length for the custom part of the message before ellipsis: 1023 - 27 (prefix) - 3 (ellipsis) = 993 bytes.
		// Number of 'é' (2 bytes) that fit in 993 bytes: floor(993 / 2) = 496 'é's.
		// Length of 496 'é's: 496 * 2 = 992 bytes.
		expectedTruncatedUnicodePart := strings.Repeat("é", 496)
		expectedClosedUnicodeMessage := "Tree is closed (Automatic: " + expectedTruncatedUnicodePart + "...)"
		// Total length: 27 (prefix) + 992 (truncated unicode part) + 3 (ellipsis) + 1 (suffix) = 1023
		assert.Loosely(t, len(expectedClosedUnicodeMessage), should.Equal(1023))

		tsCloseUnicode := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0], // Automatic
					message:   "Tree is open",
					status:    config.Open,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			TreeCloser:      notifypb.TreeCloser{},
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(), // Newer than treeStatus.timestamp
			BuildCreateTime: time.Now().UTC(), // Newer than treeStatus.timestamp
			Message:         longUnicodeMessage,
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &tsCloseUnicode), should.BeNil)

		statusCloseUnicode, errCloseUnicode := tsCloseUnicode.getStatus(c, "chromium")
		assert.Loosely(t, errCloseUnicode, should.BeNil)
		assert.Loosely(t, statusCloseUnicode.status, should.Equal(config.Closed))
		assert.Loosely(t, statusCloseUnicode.message, should.Equal(expectedClosedUnicodeMessage))
		assert.Loosely(t, len(statusCloseUnicode.message), should.Equal(1023))
	})

	// CulpritRevertEvent integration tests
	t.Run("Revert event opens tree when revert landed after all failing builds", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Tree is closed (Automatic: builder1 failed)",
					status:    config.Closed,
					timestamp: earlierTime,
				},
			},
		}

		// Failing build that started earlier
		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			Status:          config.Closed,
			Timestamp:       earlierTime,
			BuildCreateTime: earlierTime,
			Message:         "builder1 failed",
		}), should.BeNil)

		// Revert event that landed after the failing build started
		revertTime := time.Now().UTC()
		assert.Loosely(t, datastore.Put(c, &config.CulpritRevertEvent{
			TreeName:         "chromium",
			RevertLandTime:   revertTime,
			CulpritReviewURL: "https://example.com/culprit",
			RevertReviewURL:  "https://example.com/revert",
			CreatedAt:        revertTime,
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		// Tree should be opened
		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
		assert.Loosely(t, status.message, should.ContainSubstring("Culprit"))
		assert.Loosely(t, status.message, should.ContainSubstring("reverted"))

		// Event should still exist (stateless design - not marked as processed)
		event := &config.CulpritRevertEvent{TreeName: "chromium"}
		assert.Loosely(t, datastore.Get(c, event), should.BeNil)
		assert.Loosely(t, event.RevertLandTime.Unix(), should.Equal(revertTime.Unix()))
	})

	t.Run("Revert event does NOT open tree when revert landed before failing builds", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		evenEarlierTime := e.evenEarlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Tree is closed (Automatic: builder1 failed)",
					status:    config.Closed,
					timestamp: earlierTime,
				},
			},
		}

		// Revert event that landed in the past
		assert.Loosely(t, datastore.Put(c, &config.CulpritRevertEvent{
			TreeName:         "chromium",
			RevertLandTime:   evenEarlierTime,
			CulpritReviewURL: "https://example.com/culprit",
			RevertReviewURL:  "https://example.com/revert",
			CreatedAt:        evenEarlierTime,
		}), should.BeNil)

		// Failing build that started AFTER the revert
		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			Status:          config.Closed,
			Timestamp:       earlierTime,
			BuildCreateTime: earlierTime, // Build started after revert
			Message:         "builder1 failed",
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		// Tree should stay closed
		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Closed))

		// Event should still exist (stateless design - remains for future consideration)
		event := &config.CulpritRevertEvent{TreeName: "chromium"}
		assert.Loosely(t, datastore.Get(c, event), should.BeNil)
		assert.Loosely(t, event.RevertLandTime.Unix(), should.Equal(evenEarlierTime.Unix()))
	})

	t.Run("Revert event opens tree with multiple failing builds when revert is newest", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		builder2 := e.builder2
		earlierTime := e.earlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Tree is closed (Automatic: builder1 failed)",
					status:    config.Closed,
					timestamp: earlierTime,
				},
			},
		}

		// Two failing builds, both started before revert
		revertTime := time.Now().UTC()
		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			Status:          config.Closed,
			Timestamp:       earlierTime,
			BuildCreateTime: earlierTime,
			Message:         "builder1 failed",
		}, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder2),
			TreeName:        "chromium",
			Status:          config.Closed,
			Timestamp:       earlierTime.Add(30 * time.Minute),
			BuildCreateTime: earlierTime.Add(30 * time.Minute),
			Message:         "builder2 failed",
		}), should.BeNil)

		// Revert landed after both builds started
		assert.Loosely(t, datastore.Put(c, &config.CulpritRevertEvent{
			TreeName:         "chromium",
			RevertLandTime:   revertTime,
			CulpritReviewURL: "https://example.com/culprit",
			RevertReviewURL:  "https://example.com/revert",
			CreatedAt:        revertTime,
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		// Tree should be opened
		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
	})

	t.Run("Latest revert is always considered (stateless design)", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Tree is closed (Automatic: builder1 failed)",
					status:    config.Closed,
					timestamp: earlierTime,
				},
			},
		}

		revertTime := time.Now().UTC()
		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			Status:          config.Closed,
			Timestamp:       earlierTime,
			BuildCreateTime: earlierTime,
			Message:         "builder1 failed",
		}), should.BeNil)

		// Revert event (no "processed" field - always considered)
		assert.Loosely(t, datastore.Put(c, &config.CulpritRevertEvent{
			TreeName:         "chromium",
			RevertLandTime:   revertTime,
			CulpritReviewURL: "https://example.com/culprit",
			RevertReviewURL:  "https://example.com/revert",
			CreatedAt:        revertTime,
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		// Tree should be opened (revert is always considered in stateless design)
		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
		assert.Loosely(t, status.message, should.ContainSubstring("reverted"))
	})

	t.Run("No revert event - normal tree closer logic applies", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Tree is closed (Automatic: builder1 failed)",
					status:    config.Closed,
					timestamp: earlierTime,
				},
			},
		}

		// All builders passing
		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			Status:          config.Open,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
		}), should.BeNil)

		// No revert event exists

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		// Tree should be opened via normal logic (all builders passing)
		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
		assert.Loosely(t, status.message, should.NotContainSubstring("reverted"))
	})

	t.Run("Tree already open - revert event not needed", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Tree is open",
					status:    config.Open,
					timestamp: earlierTime,
				},
			},
		}

		revertTime := time.Now().UTC()
		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			Status:          config.Open,
			Timestamp:       revertTime,
			BuildCreateTime: revertTime,
		}), should.BeNil)

		assert.Loosely(t, datastore.Put(c, &config.CulpritRevertEvent{
			TreeName:         "chromium",
			RevertLandTime:   revertTime,
			CulpritReviewURL: "https://example.com/culprit",
			RevertReviewURL:  "https://example.com/revert",
			CreatedAt:        revertTime,
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		// Tree stays open (already correct status)
		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))

		// Event should still exist (stateless design)
		event := &config.CulpritRevertEvent{TreeName: "chromium"}
		assert.Loosely(t, datastore.Get(c, event), should.BeNil)
		assert.Loosely(t, event.RevertLandTime.Unix(), should.Equal(revertTime.Unix()))
	})

	t.Run("Cross-project tree closer is ignored and cannot close victim tree", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		hostileProject := &config.Project{Name: "hostile-x", TreeClosingEnabled: true}
		hostileBuilder := &config.Builder{ProjectKey: datastore.KeyForObj(c, hostileProject), ID: "ci/always-fail"}
		assert.Loosely(t, datastore.Put(c, hostileProject, hostileBuilder), should.BeNil)

		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  "gardener@chromium.org",
					message:   "Manually reopened by sheriff",
					status:    config.Open,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			Status:          config.Open,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
		}, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, hostileBuilder),
			TreeName:        "chromium",
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
			Message:         "Hostile closure attempt",
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
		assert.Loosely(t, status.message, should.Equal("Manually reopened by sheriff"))
		assert.Loosely(t, ts.postCalls, should.Equal(0))
	})

	t.Run("Cross-project tree closer targeting tree with no authorized closers makes no updates", func(t *testing.T) {
		e := setup(t)
		c := e.c
		earlierTime := e.earlierTime
		hostileProject := &config.Project{Name: "hostile-x", TreeClosingEnabled: true}
		hostileBuilder := &config.Builder{ProjectKey: datastore.KeyForObj(c, hostileProject), ID: "ci/always-fail"}
		assert.Loosely(t, datastore.Put(c, hostileProject, hostileBuilder), should.BeNil)

		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"fuchsia-stem": {
					username:  botUsernames[0],
					message:   "Tree is open",
					status:    config.Open,
					timestamp: earlierTime,
				},
			},
			treesForHosts: map[string]*tspb.Tree{
				"fuchsia-stem": {
					Name:     "trees/fuchsia-stem",
					Projects: []string{"fuchsia", "turquoise"},
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, hostileBuilder),
			TreeName:        "fuchsia-stem",
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
			Message:         "Hostile closure attempt",
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "fuchsia-stem")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
		assert.Loosely(t, ts.postCalls, should.Equal(0))
	})

	t.Run("Cross-project failing tree closer cannot block automatic reopen", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		hostileProject := &config.Project{Name: "hostile-x", TreeClosingEnabled: true}
		hostileBuilder := &config.Builder{ProjectKey: datastore.KeyForObj(c, hostileProject), ID: "ci/always-fail"}
		assert.Loosely(t, datastore.Put(c, hostileProject, hostileBuilder), should.BeNil)

		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Tree is closed (Automatic: builder1 failed)",
					status:    config.Closed,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			Status:          config.Open,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
		}, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, hostileBuilder),
			TreeName:        "chromium",
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
			Message:         "Hostile sticky closure attempt",
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Open))
		assert.Loosely(t, status.message, should.Equal("Tree is open (Automatic: All tree-closer builders are passing)"))
	})

	t.Run("Cross-project enabled project cannot hijack dry-run victim tree", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder6 := e.builder6
		earlierTime := e.earlierTime
		hostileProject := &config.Project{Name: "hostile-x", TreeClosingEnabled: true}
		hostileBuilder := &config.Builder{ProjectKey: datastore.KeyForObj(c, hostileProject), ID: "ci/always-pass"}
		assert.Loosely(t, datastore.Put(c, hostileProject, hostileBuilder), should.BeNil)

		// project2 ("infra") has TreeClosingEnabled: false (dry-run).
		// hostile-x has TreeClosingEnabled: true and a passing builder targeting "infra".
		// Because hostile-x is filtered out before computing anyEnabled, it must NOT
		// flip anyEnabled to true or force-open "infra".
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"infra": {
					username:  botUsernames[0],
					message:   "Tree is closed (Automatic: Some builder failed)",
					status:    config.Closed,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, hostileBuilder),
			TreeName:        "infra",
			Status:          config.Open,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
		}, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder6),
			TreeName:        "infra",
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
			Message:         "infra builder6 failed",
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "infra")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Closed))
		assert.Loosely(t, status.message, should.Equal("Tree is closed (Automatic: Some builder failed)"))
		assert.Loosely(t, ts.postCalls, should.Equal(0))
	})

	t.Run("Authorized secondary project can close shared multi-project tree", func(t *testing.T) {
		e := setup(t)
		c := e.c
		earlierTime := e.earlierTime
		infraInternal := &config.Project{Name: "infra-internal", TreeClosingEnabled: true}
		infraInternalBuilder := &config.Builder{ProjectKey: datastore.KeyForObj(c, infraInternal), ID: "ci/builder1"}
		assert.Loosely(t, datastore.Put(c, infraInternal, infraInternalBuilder), should.BeNil)

		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"infra": {
					username:  botUsernames[0],
					message:   "Tree is open",
					status:    config.Open,
					timestamp: earlierTime,
				},
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, infraInternalBuilder),
			TreeName:        "infra",
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
			Message:         "infra-internal failure",
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "infra")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Closed))
		assert.Loosely(t, status.closingBuilderName, should.Equal("projects/infra-internal/buckets/ci/builders/builder1"))
	})

	t.Run("getTree NotFound or PermissionDenied skips tree without failing other trees", func(t *testing.T) {
		e := setup(t)
		c := e.c
		log := e.log
		builder1 := e.builder1
		builder2 := e.builder2
		builder3 := e.builder3
		earlierTime := e.earlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Tree is open",
					status:    config.Open,
					timestamp: earlierTime,
				},
			},
			getTreeErr: map[string]error{
				"missing-tree": grpcstatus.Errorf(codes.NotFound, "not found"),
				"denied-tree":  grpcstatus.Errorf(codes.PermissionDenied, "denied"),
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
			Message:         "chromium failure",
		}, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder2),
			TreeName:        "missing-tree",
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
		}, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder3),
			TreeName:        "denied-tree",
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
		}), should.BeNil)

		assert.Loosely(t, updateTrees(c, &ts), should.BeNil)

		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, status.status, should.Equal(config.Closed))
		assert.Loosely(t, ts.postCalls, should.Equal(1))

		assert.Loosely(t, log.HasFunc(func(e *memlogger.LogEntry) bool {
			return e.Level == logging.Warning && strings.Contains(e.Msg, `Skipping tree "missing-tree": cannot fetch tree config`)
		}), should.BeTrue)
		assert.Loosely(t, log.HasFunc(func(e *memlogger.LogEntry) bool {
			return e.Level == logging.Error && strings.Contains(e.Msg, `Skipping tree "denied-tree": permission denied fetching tree config`)
		}), should.BeTrue)
	})

	t.Run("getTree transient failure fails closed", func(t *testing.T) {
		e := setup(t)
		c := e.c
		builder1 := e.builder1
		earlierTime := e.earlierTime
		ts := fakeTreeStatusClient{
			statusForHosts: map[string]treeStatus{
				"chromium": {
					username:  botUsernames[0],
					message:   "Tree is open",
					status:    config.Open,
					timestamp: earlierTime,
				},
			},
			getTreeErr: map[string]error{
				"chromium": grpcstatus.Errorf(codes.Unavailable, "backend unavailable"),
			},
		}

		assert.Loosely(t, datastore.Put(c, &config.TreeCloser{
			BuilderKey:      datastore.KeyForObj(c, builder1),
			TreeName:        "chromium",
			Status:          config.Closed,
			Timestamp:       time.Now().UTC(),
			BuildCreateTime: time.Now().UTC(),
			Message:         "chromium failure",
		}), should.BeNil)

		err := updateTrees(c, &ts)
		assert.Loosely(t, err, should.ErrLike(`getting tree "chromium"`))
		assert.Loosely(t, ts.postCalls, should.Equal(0))
	})
}

func TestHttpTreeStatusClient(t *testing.T) {
	setup := func() (context.Context, *fakePRPCTreeStatusClient, httpTreeStatusClient) {
		c := memory.Use(context.Background())
		c = common.SetAppIDForTest(c, "luci-notify-test")

		fakePrpcClient := &fakePRPCTreeStatusClient{}
		fakeTreesClient := &fakePRPCTreesClient{}
		ts := httpTreeStatusClient{
			statusClient: fakePrpcClient,
			treesClient:  fakeTreesClient,
		}
		return c, fakePrpcClient, ts
	}

	t.Run("getTree", func(t *testing.T) {
		c, _, ts := setup()
		tree, err := ts.getTree(c, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, tree, should.Match(&tspb.Tree{
			Name:     "trees/chromium",
			Projects: []string{"chromium"},
		}))
	})

	t.Run("getStatus, open tree", func(t *testing.T) {
		c, _, ts := setup()
		status, err := ts.getStatus(c, "chromium")
		assert.Loosely(t, err, should.BeNil)

		expectedTime := time.Date(2020, time.March, 31, 5, 33, 52, 682351000, time.UTC)
		assert.Loosely(t, status, should.Resemble(&treeStatus{
			username:  "someone@google.com",
			message:   "Tree is throttled (win rel 32 appears to be a goma flake. the other builds seem to be charging ahead OK. will fully open / fully close if win32 does/doesn't improve)",
			status:    config.Closed,
			timestamp: expectedTime,
		}))
	})

	t.Run("getStatus, closed tree", func(t *testing.T) {
		c, _, ts := setup()
		status, err := ts.getStatus(c, "v8")
		assert.Loosely(t, err, should.BeNil)

		expectedTime := time.Date(2020, time.April, 2, 15, 21, 39, 981072000, time.UTC)
		assert.Loosely(t, status, should.Resemble(&treeStatus{
			username:  "someone-else@google.com",
			message:   "open (flake?)",
			status:    config.Open,
			timestamp: expectedTime,
		}))
	})

	t.Run("postStatus", func(t *testing.T) {
		c, fakePrpcClient, ts := setup()
		err := ts.postStatus(c, "open for business", "dart", config.Open, "projects/chromium/buckets/bucket/builders/builder")
		assert.Loosely(t, err, should.BeNil)

		assert.Loosely(t, fakePrpcClient.latestStatus, should.NotBeNil)
		assert.Loosely(t, fakePrpcClient.latestStatus.Message, should.Equal("open for business"))
		assert.Loosely(t, fakePrpcClient.latestStatus.GeneralState, should.Equal(tspb.GeneralState_OPEN))
		assert.Loosely(t, fakePrpcClient.latestStatus.ClosingBuilderName, should.Equal("projects/chromium/buckets/bucket/builders/builder"))
	})
}

type fakePRPCTreeStatusClient struct {
	latestStatus *tspb.Status
}

func (c *fakePRPCTreeStatusClient) ListStatus(ctx context.Context, in *tspb.ListStatusRequest, opts ...grpc.CallOption) (*tspb.ListStatusResponse, error) {
	return nil, errors.New("Not implemented")
}

func (c *fakePRPCTreeStatusClient) GetStatus(ctx context.Context, in *tspb.GetStatusRequest, opts ...grpc.CallOption) (*tspb.Status, error) {
	if c.latestStatus != nil {
		return c.latestStatus, nil
	}
	if in.Name == "trees/v8/status/latest" {
		return &tspb.Status{
			Name:         in.Name,
			GeneralState: tspb.GeneralState_OPEN,
			Message:      "open (flake?)",
			CreateUser:   "someone-else@google.com",
			CreateTime:   timestamppb.New(time.Date(2020, time.April, 2, 15, 21, 39, 981072000, time.UTC)),
		}, nil
	}
	if in.Name == "trees/chromium/status/latest" {
		return &tspb.Status{
			Name:         "trees/chromium/status/fallback",
			GeneralState: tspb.GeneralState_CLOSED,
			Message:      "Tree is throttled (win rel 32 appears to be a goma flake. the other builds seem to be charging ahead OK. will fully open / fully close if win32 does/doesn't improve)",
			CreateUser:   "someone@google.com",
			CreateTime:   timestamppb.New(time.Date(2020, time.March, 31, 5, 33, 52, 682351000, time.UTC)),
		}, nil
	}
	return nil, fmt.Errorf("status with name %q not found", in.Name)
}

func (c *fakePRPCTreeStatusClient) CreateStatus(ctx context.Context, in *tspb.CreateStatusRequest, opts ...grpc.CallOption) (*tspb.Status, error) {
	c.latestStatus = in.Status
	return in.Status, nil
}

func (c *fakePRPCTreeStatusClient) DeleteStatus(ctx context.Context, in *tspb.DeleteStatusRequest, opts ...grpc.CallOption) (*emptypb.Empty, error) {
	return nil, errors.New("Not implemented")
}

type fakePRPCTreesClient struct{}

func (c *fakePRPCTreesClient) GetTree(ctx context.Context, in *tspb.GetTreeRequest, opts ...grpc.CallOption) (*tspb.Tree, error) {
	if in.GetName() == "trees/chromium" {
		return &tspb.Tree{
			Name:     "trees/chromium",
			Projects: []string{"chromium"},
		}, nil
	}
	return nil, grpcstatus.Errorf(codes.NotFound, "tree %q not found", in.GetName())
}

func (c *fakePRPCTreesClient) QueryTrees(ctx context.Context, in *tspb.QueryTreesRequest, opts ...grpc.CallOption) (*tspb.QueryTreesResponse, error) {
	return nil, errors.New("Not implemented")
}
