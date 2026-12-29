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

package sweep

import (
	"context"
	"math/big"
	"testing"
	"time"

	"github.com/golang/mock/gomock"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/server/tq/internal/db"
	"go.chromium.org/luci/server/tq/internal/partition"
	"go.chromium.org/luci/server/tq/internal/reminder"
	"go.chromium.org/luci/server/tq/internal/testutil"
)

func TestScan(t *testing.T) {
	t.Parallel()

	const keySpaceBytes = 16
	epoch := testclock.TestRecentTimeLocal
	mkReminder := func(id int64, freshUntil time.Time) *reminder.Reminder {
		low, _ := partition.FromInts(id, id+1).QueryBounds(keySpaceBytes)
		return &reminder.Reminder{ID: low, FreshUntil: freshUntil}
	}
	part0to10 := partition.FromInts(0, 10)

	type scanEnv struct {
		ctx                 context.Context
		tclock              testclock.TestClock
		db                  db.DB
		tasksPerScan        int
		secondaryScanShards int
		scan                func(ctx context.Context, part *partition.Partition) ([]*reminder.Reminder, partition.SortedPartitions)
	}

	setup := func() *scanEnv {
		ctx, tclock := testclock.UseTime(context.Background(), epoch)
		env := &scanEnv{
			ctx:                 ctx,
			tclock:              tclock,
			db:                  &testutil.FakeDB{},
			tasksPerScan:        100,
			secondaryScanShards: 16,
		}
		env.scan = func(ctx context.Context, part *partition.Partition) ([]*reminder.Reminder, partition.SortedPartitions) {
			return Scan(ctx, &ScanParams{
				DB:                  env.db,
				Partition:           part,
				KeySpaceBytes:       keySpaceBytes,
				TasksPerScan:        env.tasksPerScan,
				SecondaryScanShards: env.secondaryScanShards,
			})
		}
		return env
	}

	t.Run("Normal operation", func(t *testing.T) {
		t.Run("Empty", func(t *testing.T) {
			env := setup()
			rems, more := env.scan(env.ctx, part0to10)
			assert.Loosely(t, rems, should.BeEmpty)
			assert.Loosely(t, more, should.BeEmpty)
		})

		stale := epoch.Add(30 * time.Second)
		fresh := epoch.Add(90 * time.Second)

		setupPopulated := func(t *testing.T) *scanEnv {
			t.Helper()
			env := setup()
			savedReminders := []*reminder.Reminder{
				mkReminder(1, fresh),
				mkReminder(2, stale),
				mkReminder(3, fresh),
				mkReminder(4, stale),
			}
			for _, r := range savedReminders {
				assert.Loosely(t, env.db.SaveReminder(env.ctx, r), should.BeNil)
			}
			env.tclock.Set(epoch.Add(60 * time.Second))
			return env
		}

		t.Run("Scan complete partition", func(t *testing.T) {
			env := setupPopulated(t)
			env.tasksPerScan = 10

			rems, more := env.scan(env.ctx, part0to10)
			assert.Loosely(t, more, should.BeEmpty)
			assert.Loosely(t, rems, should.Resemble([]*reminder.Reminder{
				mkReminder(2, stale),
				mkReminder(4, stale),
			}))

			t.Run("but only within given partition", func(t *testing.T) {
				rems, more := env.scan(env.ctx, partition.FromInts(0, 4))
				assert.Loosely(t, more, should.BeEmpty)
				assert.Loosely(t, rems, should.Resemble([]*reminder.Reminder{mkReminder(2, stale)}))
			})
		})

		t.Run("Scan reaches TasksPerScan limit", func(t *testing.T) {
			env := setupPopulated(t)
			// Only Reminders 01..03 will be fetched. 02 is stale.
			// Follow up scans should start from 04.
			env.tasksPerScan = 3
			env.secondaryScanShards = 2

			rems, more := env.scan(env.ctx, part0to10)

			assert.Loosely(t, rems, should.Resemble([]*reminder.Reminder{mkReminder(2, stale)}))

			t.Run("Scan returns correct follow up ScanItems", func(t *testing.T) {
				assert.Loosely(t, len(more), should.Equal(env.secondaryScanShards))
				assert.Loosely(t, more[0].Low, should.Resemble(*big.NewInt(3 + 1)))
				assert.Loosely(t, more[0].High, should.Resemble(more[1].Low))
				assert.Loosely(t, more[1].High, should.Resemble(*big.NewInt(10)))
			})
		})
	})

	t.Run("Abnormal operation", func(t *testing.T) {
		stale := epoch.Add(30 * time.Second)
		fresh := epoch.Add(90 * time.Second)

		setupAbnormal := func(t *testing.T) (*scanEnv, *testutil.MockDB, []*reminder.Reminder) {
			t.Helper()
			env := setup()
			ctrl := gomock.NewController(t)
			t.Cleanup(ctrl.Finish)
			mockDB := testutil.NewMockDB(ctrl)
			mockDB.EXPECT().Kind().AnyTimes().Return("mockdb")

			env.db = mockDB
			env.tasksPerScan = 2048
			env.secondaryScanShards = 2

			someReminders := []*reminder.Reminder{
				mkReminder(1, fresh),
				mkReminder(2, stale),
			}
			env.tclock.Set(epoch.Add(60 * time.Second))

			// Simulate context expiry by using deadline in the past.
			// TODO(tandrii): find a way to expire ctx within FetchRemindersMeta for a
			// realistic test.
			ctx, cancel := clock.WithDeadline(env.ctx, epoch)
			t.Cleanup(cancel)
			env.ctx = ctx
			assert.Loosely(t, env.ctx.Err(), should.Resemble(context.DeadlineExceeded))
			return env, mockDB, someReminders
		}

		t.Run("Timeout without anything fetched", func(t *testing.T) {
			env, mockDB, _ := setupAbnormal(t)
			mockDB.EXPECT().FetchRemindersMeta(env.ctx, gomock.Any(), gomock.Any(), gomock.Any()).
				Return(nil, errors.WrapIf(env.ctx.Err(), "failed to fetch all"))

			rems, more := env.scan(env.ctx, part0to10)

			assert.Loosely(t, rems, should.BeEmpty)
			assert.Loosely(t, len(more), should.Equal(env.secondaryScanShards))
			assert.Loosely(t, more[0].Low, should.Resemble(*big.NewInt(0)))
			assert.Loosely(t, more[1].High, should.Resemble(*big.NewInt(10)))
		})

		t.Run("Timeout after fetching some", func(t *testing.T) {
			env, mockDB, someReminders := setupAbnormal(t)
			mockDB.EXPECT().FetchRemindersMeta(env.ctx, gomock.Any(), gomock.Any(), gomock.Any()).
				Return(someReminders, env.ctx.Err())

			rems, more := env.scan(env.ctx, part0to10)

			assert.Loosely(t, rems, should.Resemble([]*reminder.Reminder{mkReminder(2, stale)}))
			assert.Loosely(t, more, should.HaveLength(1)) // partition is so small, only 1 follow up scan suffices.
			assert.Loosely(t, more[0].Low, should.Resemble(*big.NewInt(2 + 1)))
			assert.Loosely(t, more[0].High, should.Resemble(*big.NewInt(10)))
		})
	})
}
