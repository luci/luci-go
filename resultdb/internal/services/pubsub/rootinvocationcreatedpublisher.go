// Copyright 2026 The LUCI Authors.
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

package pubsub

import (
	"context"

	"google.golang.org/grpc/codes"

	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/grpc/appstatus"
	"go.chromium.org/luci/server/span"
	"go.chromium.org/luci/server/tq"

	"go.chromium.org/luci/resultdb/internal/config"
	"go.chromium.org/luci/resultdb/internal/masking"
	"go.chromium.org/luci/resultdb/internal/permissions"
	"go.chromium.org/luci/resultdb/internal/rootinvocations"
	"go.chromium.org/luci/resultdb/internal/tasks"
	"go.chromium.org/luci/resultdb/internal/tasks/taskspb"
	"go.chromium.org/luci/resultdb/internal/tracing"
	pb "go.chromium.org/luci/resultdb/proto/v1"
)

// rootInvocationCreatedPublisher is a helper struct for publishing root
// invocation creation notifications.
type rootInvocationCreatedPublisher struct {
	// task is the task payload.
	task *taskspb.PublishRootInvocationCreatedTask

	// resultDBHostname is the hostname of the ResultDB service.
	resultDBHostname string
}

// handleRootInvocationCreatedPublisher handles the root invocation created
// publisher task.
func (p *rootInvocationCreatedPublisher) handleRootInvocationCreatedPublisher(ctx context.Context) (err error) {
	ctx, s := tracing.Start(ctx, "go.chromium.org/luci/resultdb/internal/services/pubsub.handleRootInvocationCreatedPublisher")
	defer func() { tracing.End(s, err) }()

	rootInvID := rootinvocations.ID(p.task.RootInvocationId)

	// 1. Read the root invocation.
	rootInv, err := rootinvocations.Read(span.Single(ctx), rootInvID)
	if err != nil {
		if appstatus.Code(err) == codes.NotFound {
			return tq.Fatal.Apply(errors.Fmt("read root invocation %q: %w", rootInvID.Name(), err))
		}
		return errors.Fmt("read root invocation %q: %w", rootInvID.Name(), err)
	}

	cfg, err := config.Service(ctx)
	if err != nil {
		return errors.Fmt("read service config: %w", err)
	}

	// 2. Construct the notification.
	notification := &pb.RootInvocationCreatedNotification{
		RootInvocation: masking.RootInvocation(rootInv, permissions.FullAccess, cfg),
		ResultdbHost:   p.resultDBHostname,
	}

	// 3. Publish notification.
	if err := tasks.NotifyRootInvocationCreated(ctx, notification); err != nil {
		return errors.Fmt("publish root invocation created notification %q: %w", rootInvID.Name(), err)
	}
	return nil
}
