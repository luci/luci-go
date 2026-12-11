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
	"testing"
	"time"

	"cloud.google.com/go/spanner"
	"google.golang.org/grpc/codes"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/grpc/appstatus"
	"go.chromium.org/luci/server/caching"
	"go.chromium.org/luci/server/span"
	"go.chromium.org/luci/server/tq"
	"go.chromium.org/luci/server/tq/tqtesting"

	"go.chromium.org/luci/resultdb/internal/config"
	"go.chromium.org/luci/resultdb/internal/masking"
	"go.chromium.org/luci/resultdb/internal/permissions"
	"go.chromium.org/luci/resultdb/internal/rootinvocations"
	"go.chromium.org/luci/resultdb/internal/tasks/taskspb"
	"go.chromium.org/luci/resultdb/internal/testutil"
	pb "go.chromium.org/luci/resultdb/proto/v1"
)

func TestHandleRootInvocationCreatedPublisher(t *testing.T) {
	setup := func(t *testing.T) (context.Context, *tqtesting.Scheduler) {
		t.Helper()
		ctx := testutil.SpannerTestContext(t)
		ctx = caching.WithEmptyProcessCache(ctx) // For config in-process cache.
		ctx = memory.Use(ctx)                    // For config datastore cache.

		cfg := config.CreatePlaceholderServiceConfig()
		assert.NoErr(t, config.SetServiceConfigForTesting(ctx, cfg))

		ctx, sched := tq.TestingContext(ctx, nil)
		return ctx, sched
	}

	t.Run("Active root invocation", func(t *testing.T) {
		ctx, sched := setup(t)
		ri := rootinvocations.NewBuilder("root-inv").
			WithRealm("test:realm").
			WithState(pb.RootInvocation_PENDING).
			WithFinalizationState(pb.RootInvocation_ACTIVE).
			WithCreatedBy("user:test@example.com").
			WithUninterestingTestVerdictsExpirationTime(spanner.NullTime{Time: time.Now().Add(time.Hour), Valid: true}).
			Build()
		testutil.MustApply(ctx, t, rootinvocations.InsertForTesting(ri)...)

		p := &rootInvocationCreatedPublisher{
			task: &taskspb.PublishRootInvocationCreatedTask{
				RootInvocationId: "root-inv",
			},
			resultDBHostname: "resultdb.example.com",
		}

		assert.NoErr(t, p.handleRootInvocationCreatedPublisher(ctx))

		assert.Loosely(t, sched.Tasks(), should.HaveLength(1))
		assert.Loosely(t, sched.Tasks().Payloads()[0], should.HaveType[*taskspb.NotifyRootInvocationCreated])
		task := sched.Tasks().Payloads()[0].(*taskspb.NotifyRootInvocationCreated)

		rootInv, err := rootinvocations.Read(span.Single(ctx), "root-inv")
		assert.NoErr(t, err)

		compiledCfg, err := config.Service(ctx)
		assert.NoErr(t, err)

		expectedMsg := &pb.RootInvocationCreatedNotification{
			RootInvocation: masking.RootInvocation(rootInv, permissions.FullAccess, compiledCfg),
			ResultdbHost:   "resultdb.example.com",
		}
		assert.That(t, task.Message, should.Match(expectedMsg))
	})

	t.Run("Already finalized root invocation", func(t *testing.T) {
		ctx, sched := setup(t)
		// Creation notifications should still publish even if the root
		// invocation finalized before the creation task executed.
		ri := rootinvocations.NewBuilder("root-inv-finalized").
			WithRealm("test:realm").
			WithState(pb.RootInvocation_SUCCEEDED).
			WithFinalizationState(pb.RootInvocation_FINALIZING).
			WithCreatedBy("user:test@example.com").
			WithUninterestingTestVerdictsExpirationTime(spanner.NullTime{Time: time.Now().Add(time.Hour), Valid: true}).
			Build()
		testutil.MustApply(ctx, t, rootinvocations.InsertForTesting(ri)...)
		testutil.MustApply(ctx, t, rootinvocations.MarkFinalized("root-inv-finalized")...)

		p := &rootInvocationCreatedPublisher{
			task: &taskspb.PublishRootInvocationCreatedTask{
				RootInvocationId: "root-inv-finalized",
			},
			resultDBHostname: "resultdb.example.com",
		}

		assert.NoErr(t, p.handleRootInvocationCreatedPublisher(ctx))

		assert.Loosely(t, sched.Tasks(), should.HaveLength(1))
		assert.Loosely(t, sched.Tasks().Payloads()[0], should.HaveType[*taskspb.NotifyRootInvocationCreated])
		task := sched.Tasks().Payloads()[0].(*taskspb.NotifyRootInvocationCreated)

		rootInv, err := rootinvocations.Read(span.Single(ctx), "root-inv-finalized")
		assert.NoErr(t, err)

		compiledCfg, err := config.Service(ctx)
		assert.NoErr(t, err)

		expectedMsg := &pb.RootInvocationCreatedNotification{
			RootInvocation: masking.RootInvocation(rootInv, permissions.FullAccess, compiledCfg),
			ResultdbHost:   "resultdb.example.com",
		}
		assert.That(t, task.Message, should.Match(expectedMsg))
	})

	t.Run("Not found", func(t *testing.T) {
		ctx, sched := setup(t)
		p := &rootInvocationCreatedPublisher{
			task: &taskspb.PublishRootInvocationCreatedTask{
				RootInvocationId: "non-existent",
			},
			resultDBHostname: "resultdb.example.com",
		}

		err := p.handleRootInvocationCreatedPublisher(ctx)
		assert.ErrIsLike(t, err, `read root invocation "rootInvocations/non-existent"`)
		assert.ErrIsLike(t, err, `"rootInvocations/non-existent" not found`)
		assert.That(t, appstatus.Code(err), should.Equal(codes.NotFound))
		assert.That(t, tq.Fatal.In(err), should.BeTrue)
		assert.Loosely(t, sched.Tasks(), should.BeEmpty)
	})
}
