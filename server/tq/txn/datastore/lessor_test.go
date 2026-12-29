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

package datastore

import (
	"context"
	"sort"
	"testing"
	"time"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	ds "go.chromium.org/luci/gae/service/datastore"

	"go.chromium.org/luci/server/tq/internal/partition"
)

const (
	sectionA = "sectionA"
	sectionB = "sectionB"
)

func TestLeasing(t *testing.T) {
	t.Parallel()

	epoch := ds.RoundTime(testclock.TestRecentTimeLocal)

	setup := func() (context.Context, testclock.TestClock, *dsLessor) {
		ctx := memory.Use(context.Background())
		ctx, tclock := testclock.UseTime(ctx, epoch)
		return ctx, tclock, &dsLessor{}
	}

	setupWithLeases := func(t *testing.T) (context.Context, testclock.TestClock, *dsLessor, *lease, *lease, *lease) {
		t.Helper()
		ctx, tclock, lessor := setup()

		// Save 3 leases with 1, 2, 3 minutes expiry, respectively.
		l1, err := save(ctx, sectionA, epoch.Add(time.Minute), partition.SortedPartitions{
			partition.FromInts(10, 15),
		})
		assert.Loosely(t, err, should.BeNil)
		l2, err := save(ctx, sectionA, epoch.Add(2*time.Minute), partition.SortedPartitions{
			partition.FromInts(20, 25),
		})
		assert.Loosely(t, err, should.BeNil)
		l3, err := save(ctx, sectionA, epoch.Add(3*time.Minute), partition.SortedPartitions{
			partition.FromInts(30, 35),
		})
		assert.Loosely(t, err, should.BeNil)
		l1.parts = nil
		l2.parts = nil
		l3.parts = nil

		return ctx, tclock, lessor, l1, l2, l3
	}

	t.Run("noop for save and load", func(t *testing.T) {
		ctx, _, _ := setup()
		l, err := save(ctx, sectionA, epoch.Add(time.Minute), nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, l.Id, should.BeZero)

		active, expired, err := loadAll(ctx, sectionA)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(active)+len(expired), should.BeZero)
	})

	t.Run("diff shard", func(t *testing.T) {
		t.Run("WithLease sets context deadline at lease expiry", func(t *testing.T) {
			ctx, _, lessor, _, _, _ := setupWithLeases(t)
			active, expired, err := loadAll(ctx, sectionB)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, len(active)+len(expired), should.BeZero)

			i := inLease{}
			err = lessor.WithLease(ctx, sectionB, partition.FromInts(13, 33), time.Minute, i.clbk)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, i.deadline(), should.Match(clock.Now(ctx).Add(time.Minute)))
			assert.Loosely(t, i.parts(), should.Resemble(partition.SortedPartitions{partition.FromInts(13, 33)}))
		})

		t.Run("WithLease obeys context deadline", func(t *testing.T) {
			ctx, _, lessor, _, _, _ := setupWithLeases(t)
			active, expired, err := loadAll(ctx, sectionB)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, len(active)+len(expired), should.BeZero)

			ctx, cancel := clock.WithTimeout(ctx, time.Second)
			defer cancel()
			i := inLease{}
			err = lessor.WithLease(ctx, sectionB, partition.FromInts(13, 33), time.Minute, i.clbk)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, i.deadline(), should.Match(clock.Now(ctx).Add(time.Second)))
		})
	})

	t.Run("only active", func(t *testing.T) {
		ctx, _, lessor, l1, l2, l3 := setupWithLeases(t)
		active, expired, err := loadAll(ctx, sectionA)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, sortLeases(active...), should.Resemble(sortLeases(l1, l2, l3)))
		assert.Loosely(t, len(expired), should.BeZero)

		i := inLease{}
		err = lessor.WithLease(ctx, sectionA, partition.FromInts(13, 33), time.Minute, i.clbk)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, i.parts(), should.Resemble(partition.SortedPartitions{
			partition.FromInts(15, 20),
			partition.FromInts(25, 30),
		}))

		t.Run("WithLease may lease no partitions", func(t *testing.T) {
			i := inLease{}
			err = lessor.WithLease(ctx, sectionA, partition.FromInts(13, 15), time.Minute, i.clbk)
			assert.Loosely(t, err, should.BeNil)
			i.assertCalled()
			assert.Loosely(t, len(i.parts()), should.BeZero)
		})
	})

	t.Run("active and expired", func(t *testing.T) {
		ctx, tclock, lessor, l1, l2, l3 := setupWithLeases(t)
		tclock.Add(90 * time.Second)

		active, expired, err := loadAll(ctx, sectionA)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, sortLeases(active...), should.Resemble(sortLeases(l2, l3)))
		assert.Loosely(t, sortLeases(expired...), should.Resemble(sortLeases(l1)))

		i := inLease{}
		err = lessor.WithLease(ctx, sectionA, partition.FromInts(13, 33), time.Minute, i.clbk)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, i.parts(), should.Resemble(partition.SortedPartitions{
			partition.FromInts(13, 20),
			partition.FromInts(25, 30),
		}))
	})

	t.Run("only expired", func(t *testing.T) {
		ctx, tclock, lessor, l1, l2, l3 := setupWithLeases(t)
		tclock.Add(180 * time.Second)

		active, expired, err := loadAll(ctx, sectionA)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(active), should.BeZero)
		assert.Loosely(t, sortLeases(expired...), should.Resemble(sortLeases(l1, l2, l3)))

		i := inLease{}
		err = lessor.WithLease(ctx, sectionA, partition.FromInts(13, 33), time.Minute, i.clbk)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, i.parts(), should.Resemble(partition.SortedPartitions{partition.FromInts(13, 33)}))
	})
}

func sortLeases(ls ...*lease) []*lease {
	sort.Slice(ls, func(i, j int) bool { return ls[i].Id < ls[j].Id })
	return ls
}

// inLease captures WithLeaseCB args to assert on in test.
type inLease struct {
	ctx context.Context
	sp  partition.SortedPartitions
}

func (i *inLease) clbk(ctx context.Context, sp partition.SortedPartitions) {
	if i.ctx != nil {
		panic("called twice")
	}
	i.ctx = ctx
	i.sp = sp
}

func (i *inLease) assertCalled() {
	if i.ctx == nil {
		panic("clbk never called")
	}
}

func (i *inLease) deadline() time.Time {
	i.assertCalled()
	d, ok := i.ctx.Deadline()
	if !ok {
		panic("deadline not set")
	}
	return d
}

func (i *inLease) parts() partition.SortedPartitions {
	i.assertCalled()
	return i.sp
}
