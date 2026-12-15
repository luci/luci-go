// Copyright 2023 The LUCI Authors.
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

	"github.com/golang/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/server/caching"

	"go.chromium.org/luci/buildbucket/appengine/internal/clients"
	"go.chromium.org/luci/buildbucket/appengine/internal/config"
	pb "go.chromium.org/luci/buildbucket/proto"
)

func TestHandleCancelBackendTask(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *clients.MockTaskBackendClient) {
		t.Helper()
		ctl := gomock.NewController(t)
		t.Cleanup(ctl.Finish)
		mockBackend := clients.NewMockTaskBackendClient(ctl)
		now := testclock.TestRecentTimeUTC
		ctx, _ := testclock.UseTime(context.Background(), now)
		ctx = context.WithValue(ctx, clients.MockTaskBackendClientKey, mockBackend)
		ctx = caching.WithEmptyProcessCache(ctx)
		ctx = memory.UseWithAppID(ctx, "dev~app-id")
		backendSetting := []*pb.BackendSetting{
			{
				Target:   "swarming://chromium-swarm-dev",
				Hostname: "hostname2",
				Mode: &pb.BackendSetting_FullMode_{
					FullMode: &pb.BackendSetting_FullMode{
						BuildSyncSetting: &pb.BackendSetting_BuildSyncSetting{
							Shards:              5,
							SyncIntervalSeconds: 300,
						},
					},
				},
				TaskCreatingTimeout: durationpb.New(8 * time.Minute),
			},
			{
				Target:   "lite://taskbackendlite",
				Hostname: "taskbackendlite",
				Mode: &pb.BackendSetting_LiteMode_{
					LiteMode: &pb.BackendSetting_LiteMode{},
				},
			},
		}
		settingsCfg := &pb.SettingsCfg{Backends: backendSetting}
		err := config.SetTestSettingsCfg(ctx, settingsCfg)
		assert.Loosely(t, err, should.BeNil)
		return ctx, mockBackend
	}

	t.Run("ok", func(t *testing.T) {
		ctx, mockBackend := setup(t)
		mockBackend.EXPECT().CancelTasks(gomock.Any(), gomock.Any()).Return(&pb.CancelTasksResponse{
			Tasks: []*pb.Task{
				{
					Id:       &pb.TaskID{Id: "abc123", Target: "swarming://chromium-swarm"},
					Link:     "this_is_a_url_link",
					UpdateId: 1,
				},
			},
		}, nil)
		assert.Loosely(t, HandleCancelBackendTask(ctx, "project:bucket", "swarming://chromium-swarm-dev", "a83908f94as40"), should.BeNil)
	})

	t.Run("ok with responses", func(t *testing.T) {
		ctx, mockBackend := setup(t)
		mockBackend.EXPECT().CancelTasks(gomock.Any(), gomock.Any()).Return(&pb.CancelTasksResponse{
			Responses: []*pb.CancelTasksResponse_Response{
				{
					Response: &pb.CancelTasksResponse_Response_Task{
						Task: &pb.Task{
							Id:       &pb.TaskID{Id: "abc123", Target: "swarming://chromium-swarm"},
							Link:     "this_is_a_url_link",
							UpdateId: 1,
						},
					},
				},
			},
		}, nil)
		assert.Loosely(t, HandleCancelBackendTask(ctx, "project:bucket", "swarming://chromium-swarm-dev", "a83908f94as40"), should.BeNil)
	})

	t.Run("bypass TaskBackendLite", func(t *testing.T) {
		ctx, _ := setup(t)
		assert.Loosely(t, HandleCancelBackendTask(ctx, "project:bucket", "lite://taskbackendlite", "taskid"), should.BeNil)
	})

	t.Run("failed CancelTasks RPC call", func(t *testing.T) {
		ctx, mockBackend := setup(t)
		mockBackend.EXPECT().CancelTasks(gomock.Any(), gomock.Any()).Return(nil, status.Errorf(codes.Internal, "Internal"))
		err := HandleCancelBackendTask(ctx, "project:bucket", "swarming://chromium-swarm-dev", "a83908f94as40")
		assert.Loosely(t, err, should.ErrLike("transient error in canceling task a83908f94as40 for target swarming://chromium-swarm-dev"))
	})

	t.Run("failure in response fatal", func(t *testing.T) {
		ctx, mockBackend := setup(t)
		mockBackend.EXPECT().CancelTasks(gomock.Any(), gomock.Any()).Return(&pb.CancelTasksResponse{
			Responses: []*pb.CancelTasksResponse_Response{
				{
					Response: &pb.CancelTasksResponse_Response_Error{
						Error: status.New(codes.PermissionDenied, "PermissionDenied").Proto(),
					},
				},
			},
		}, nil)
		err := HandleCancelBackendTask(ctx, "project:bucket", "swarming://chromium-swarm-dev", "a83908f94as40")
		assert.Loosely(t, err, should.ErrLike("fatal error in canceling task a83908f94as40 for target swarming://chromium-swarm-dev: PermissionDenied"))
	})

	t.Run("failure in response transient", func(t *testing.T) {
		ctx, mockBackend := setup(t)
		mockBackend.EXPECT().CancelTasks(gomock.Any(), gomock.Any()).Return(&pb.CancelTasksResponse{
			Responses: []*pb.CancelTasksResponse_Response{
				{
					Response: &pb.CancelTasksResponse_Response_Error{
						Error: status.New(codes.Internal, "Internal").Proto(),
					},
				},
			},
		}, nil)
		err := HandleCancelBackendTask(ctx, "project:bucket", "swarming://chromium-swarm-dev", "a83908f94as40")
		assert.Loosely(t, err, should.ErrLike("transient error in canceling task a83908f94as40 for target swarming://chromium-swarm-dev: Internal"))
	})
}
