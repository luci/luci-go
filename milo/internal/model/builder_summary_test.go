// Copyright 2017 The LUCI Authors.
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

package model

import (
	"context"
	"fmt"
	"testing"
	"time"

	"go.chromium.org/luci/appengine/gaetesting"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/caching"

	"go.chromium.org/luci/milo/internal/model/milostatus"
)

func TestUpdateBuilder(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *BuilderSummary, []*BuildSummary, func(build *BuildSummary)) {
		t.Helper()
		c := gaetesting.TestingContextWithAppID("luci-milo-dev")

		builder := &BuilderSummary{BuilderID: "fake"}

		// Populate a few BuildSummaries. For convenience, ordered by creation time.
		builds := make([]*BuildSummary, 10)
		for i := range 10 {
			builds[i] = &BuildSummary{
				BuildKey:  datastore.MakeKey(c, "fakeBuild", i),
				BuilderID: builder.BuilderID,
				BuildID:   fmt.Sprintf("build_id/%d", i),
				Created:   testclock.TestRecentTimeUTC.Add(time.Duration(i) * time.Hour),
			}
		}

		c = caching.WithRequestCache(c)

		updateBuilder := func(build *BuildSummary) {
			t.Helper()
			err := datastore.RunInTransaction(c, func(c context.Context) error {
				return UpdateBuilderForBuild(c, build)
			}, nil)
			assert.Loosely(t, err, should.BeNil)
			err = datastore.Get(c, builder)
			assert.Loosely(t, err, should.BeNil)
		}

		return c, builder, builds, updateBuilder
	}

	t.Run("Updating appropriate builder having existing last finished build", func(t *testing.T) {
		setupWithLastFinished := func(t *testing.T) (*BuilderSummary, []*BuildSummary, func(build *BuildSummary)) {
			t.Helper()
			c, builder, builds, updateBuilder := setup(t)
			builder.LastFinishedCreated = builds[5].Created
			builder.LastFinishedStatus = milostatus.Success
			builder.LastFinishedBuildID = builds[5].BuildID
			err := datastore.Put(c, builder)
			assert.Loosely(t, err, should.BeNil)
			return builder, builds, updateBuilder
		}

		t.Run("with finished build should not update last finished build info", func(t *testing.T) {
			builder, builds, updateBuilder := setupWithLastFinished(t)
			builds[6].Summary.Status = milostatus.Failure
			updateBuilder(builds[6])
			assert.Loosely(t, builder.LastFinishedStatus, should.Equal(milostatus.Failure))
			assert.Loosely(t, builder.LastFinishedBuildID, should.Equal(builds[6].BuildID))
		})

		t.Run("for build created earlier than last finished", func(t *testing.T) {
			builder, builds, updateBuilder := setupWithLastFinished(t)
			builds[4].Summary.Status = milostatus.Failure
			updateBuilder(builds[4])
			assert.Loosely(t, builder.LastFinishedStatus, should.Equal(milostatus.Success))
			assert.Loosely(t, builder.LastFinishedBuildID, should.Equal(builds[5].BuildID))
		})

		t.Run("for build created later than last finished", func(t *testing.T) {
			builder, builds, updateBuilder := setupWithLastFinished(t)
			builds[6].Summary.Status = milostatus.NotRun
			updateBuilder(builds[6])
			assert.Loosely(t, builder.LastFinishedStatus, should.Equal(milostatus.Success))
			assert.Loosely(t, builder.LastFinishedBuildID, should.Equal(builds[5].BuildID))
		})
	})

	t.Run("Updating appropriate builder with no last finished build should initialize it", func(t *testing.T) {
		_, builder, builds, updateBuilder := setup(t)
		builds[5].Summary.Status = milostatus.Failure
		updateBuilder(builds[5])
		assert.Loosely(t, builder.LastFinishedStatus, should.Equal(milostatus.Failure))
		assert.Loosely(t, builder.LastFinishedBuildID, should.Equal(builds[5].BuildID))
	})
}

func TestBuildIDLink(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		buildID string
		project string
		want    string
	}{
		{
			name:    "Buildbot with valid BuildID",
			buildID: "buildbot/buildergroup/builder/number",
			project: "proj",
			want:    "/buildbot/buildergroup/builder/number",
		},
		{
			name:    "Buildbot with too few tokens",
			buildID: "buildbot/wat",
			project: "proj",
			want:    "#invalid-build-id",
		},
		{
			name:    "Buildbot with too many tokens",
			buildID: "buildbot/wat/wat/wat/wat",
			project: "proj",
			want:    "#invalid-build-id",
		},
		{
			name:    "Buildbucket with bucket info",
			buildID: "buildbucket/luci.proj.bucket/builder/123",
			project: "",
			want:    "/p/proj/builders/bucket/builder/123",
		},
		{
			name:    "Buildbucket with only ID info",
			buildID: "buildbucket/123",
			project: "proj",
			want:    "/b/123",
		},
		{
			name:    "Buildbucket missing bucket info",
			buildID: "buildbucket/",
			project: "proj",
			want:    "#invalid-build-id",
		},
		{
			name:    "Invalid with unknown source",
			buildID: "unknown/1",
			project: "proj",
			want:    "#invalid-build-id",
		},
		{
			name:    "Invalid with too few tokens",
			buildID: "source",
			project: "proj",
			want:    "#invalid-build-id",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Loosely(t, buildIDLink(tc.buildID, tc.project), should.Equal(tc.want))
		})
	}
}
