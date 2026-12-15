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

package tasks

import (
	"context"
	"testing"
	"time"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/filter/txndefer"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/tq"
	"go.chromium.org/luci/server/tq/tqtesting"

	"go.chromium.org/luci/buildbucket/appengine/model"
	taskdef "go.chromium.org/luci/buildbucket/appengine/tasks/defs"
	pb "go.chromium.org/luci/buildbucket/proto"
)

func TestTasks(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *tqtesting.Scheduler) {
		t.Helper()
		ctx := txndefer.FilterRDS(memory.Use(context.Background()))
		datastore.GetTestable(ctx).AutoIndex(true)
		datastore.GetTestable(ctx).Consistent(true)
		ctx, sch := tq.TestingContext(ctx, nil)
		return ctx, sch
	}

	t.Run("ExportBigQuery", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			t.Run("zero", func(t *testing.T) {
				ctx, sch := setup(t)
				assert.Loosely(t, ExportBigQuery(ctx, 0), should.ErrLike("build_id is invalid"))
				assert.Loosely(t, sch.Tasks(), should.BeEmpty)
			})
		})

		t.Run("valid - to Go", func(t *testing.T) {
			ctx, sch := setup(t)
			assert.Loosely(t, datastore.RunInTransaction(ctx, func(ctx context.Context) error {
				return ExportBigQuery(ctx, 1)
			}, nil), should.BeNil)
			assert.Loosely(t, sch.Tasks(), should.HaveLength(1))
			assert.Loosely(t, sch.Tasks().Payloads()[0], should.Match(&taskdef.ExportBigQueryGo{
				BuildId: 1,
			}))
		})
	})

	t.Run("SyncWithBackend", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			t.Run("empty backend", func(t *testing.T) {
				ctx, sch := setup(t)
				assert.Loosely(t, SyncWithBackend(ctx, "", "project"), should.ErrLike("backend is required"))
				assert.Loosely(t, sch.Tasks(), should.BeEmpty)
			})

			t.Run("empty project", func(t *testing.T) {
				ctx, sch := setup(t)
				assert.Loosely(t, SyncWithBackend(ctx, "backend", ""), should.ErrLike("project is required"))
				assert.Loosely(t, sch.Tasks(), should.BeEmpty)
			})
		})

		t.Run("valid", func(t *testing.T) {
			ctx, sch := setup(t)
			assert.Loosely(t, SyncWithBackend(ctx, "backend", "project"), should.BeNil)
			assert.Loosely(t, sch.Tasks(), should.HaveLength(1))
		})
	})

	t.Run("CancelBackendTask", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			t.Run("empty target", func(t *testing.T) {
				ctx, _ := setup(t)
				assert.Loosely(t, CancelBackendTask(ctx, &taskdef.CancelBackendTask{
					Project: "project",
					TaskId:  "123",
				}), should.ErrLike("target is required"))
			})

			t.Run("empty task_id", func(t *testing.T) {
				ctx, _ := setup(t)
				assert.Loosely(t, CancelBackendTask(ctx, &taskdef.CancelBackendTask{
					Project: "project",
					Target:  "123",
				}), should.ErrLike("task_id is required"))
			})
			t.Run("invalid project", func(t *testing.T) {
				ctx, _ := setup(t)
				assert.Loosely(t, CancelBackendTask(ctx, &taskdef.CancelBackendTask{
					TaskId: "123",
					Target: "123",
				}), should.ErrLike("project is required"))
			})
		})

		t.Run("valid", func(t *testing.T) {
			ctx, sch := setup(t)
			assert.Loosely(t, CancelBackendTask(ctx, &taskdef.CancelBackendTask{
				Target:  "abc",
				TaskId:  "123",
				Project: "project",
			}), should.BeNil)
			assert.Loosely(t, sch.Tasks(), should.HaveLength(1))
		})
	})

	t.Run("CheckBuildLiveness", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			t.Run("build id", func(t *testing.T) {
				ctx, sch := setup(t)
				assert.Loosely(t, CheckBuildLiveness(ctx, 0, 0, time.Duration(1)), should.ErrLike("build_id is invalid"))
				assert.Loosely(t, sch.Tasks(), should.BeEmpty)
			})
		})

		t.Run("valid", func(t *testing.T) {
			ctx, sch := setup(t)
			assert.Loosely(t, datastore.RunInTransaction(ctx, func(ctx context.Context) error {
				return CheckBuildLiveness(ctx, 123, 60, time.Duration(1))
			}, nil), should.BeNil)
			assert.Loosely(t, sch.Tasks(), should.HaveLength(1))
		})
	})

	t.Run("CreatePushPendingTask", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			t.Run("empty build_id", func(t *testing.T) {
				ctx, sch := setup(t)
				assert.Loosely(t, CreatePushPendingBuildTask(ctx, &taskdef.PushPendingBuildTask{
					BuilderId: &pb.BuilderID{Builder: "builder", Bucket: "bucket", Project: "project"},
				}), should.ErrLike("build_id is required"))
				assert.Loosely(t, sch.Tasks(), should.BeEmpty)
			})

			t.Run("empty builder_id", func(t *testing.T) {
				ctx, sch := setup(t)
				assert.Loosely(t, CreatePushPendingBuildTask(ctx, &taskdef.PushPendingBuildTask{
					BuildId: 123,
				}), should.ErrLike("builder_id is required"))
				assert.Loosely(t, sch.Tasks(), should.BeEmpty)
			})
		})

		t.Run("valid", func(t *testing.T) {
			ctx, sch := setup(t)
			assert.Loosely(t, datastore.RunInTransaction(ctx, func(ctx context.Context) error {
				return CreatePushPendingBuildTask(ctx, &taskdef.PushPendingBuildTask{
					BuildId:   123,
					BuilderId: &pb.BuilderID{Builder: "builder", Bucket: "bucket", Project: "project"},
				})
			}, nil), should.BeNil)
			assert.Loosely(t, sch.Tasks(), should.HaveLength(1))
		})
	})

	t.Run("CreatePopPendingTask", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			ctx, sch := setup(t)
			assert.Loosely(t, CreatePopPendingBuildTask(ctx, &taskdef.PopPendingBuildTask{
				BuildId: 123,
			}, ""), should.ErrLike("builder_id is required"))
			assert.Loosely(t, sch.Tasks(), should.BeEmpty)
		})

		t.Run("valid", func(t *testing.T) {
			ctx, sch := setup(t)
			assert.Loosely(t, CreatePopPendingBuildTask(ctx, &taskdef.PopPendingBuildTask{
				BuildId:   123,
				BuilderId: &pb.BuilderID{Builder: "builder", Bucket: "bucket", Project: "project"},
			}, ""), should.BeNil)
			assert.Loosely(t, sch.Tasks(), should.HaveLength(1))
		})
	})

	t.Run("endTurboCIStageAttempt", func(t *testing.T) {
		t.Run("bypass", func(t *testing.T) {
			ctx, _ := setup(t)
			assert.NoErr(t, endTurboCIStageAttempt(ctx, &model.Build{}))
		})

		t.Run("valid", func(t *testing.T) {
			ctx, sch := setup(t)
			err := datastore.RunInTransaction(ctx, func(ctx context.Context) error {
				return endTurboCIStageAttempt(ctx, &model.Build{
					ID:                123,
					StageAttemptID:    "stage-attempt-id",
					StageAttemptToken: "token",
				})
			}, nil)
			assert.NoErr(t, err)
			assert.Loosely(t, sch.Tasks(), should.HaveLength(1))
		})
	})
}
