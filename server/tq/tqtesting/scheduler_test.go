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

package tqtesting

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	taskspb "cloud.google.com/go/cloudtasks/apiv2/cloudtaskspb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/logging/gologger"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/server/tq/internal/reminder"
)

func TestScheduler(t *testing.T) {
	t.Parallel()

	var epoch = testclock.TestRecentTimeUTC

	type schedEnv struct {
		ctx     context.Context
		tc      testclock.TestClock
		exec    *testExecutor
		sched   *Scheduler
		run     func(untilCount int)
		enqueue func(payload, name string, eta time.Time, taskClassID string) codes.Code
	}

	setup := func(t *testing.T) *schedEnv {
		t.Helper()

		ctx := context.Background()
		if testing.Verbose() {
			ctx = logging.SetLevel(gologger.StdConfig.Use(ctx), logging.Debug)
		}

		ctx, tc := testclock.UseTime(ctx, epoch)
		tc.SetTimerCallback(func(d time.Duration, t clock.Timer) {
			if testclock.HasTags(t, ClockTag) {
				tc.Add(d)
			}
		})

		exec := &testExecutor{
			ctx: ctx,
			ch:  make(chan *Task, 1000), // ~= infinite buffer
		}
		sched := &Scheduler{Executor: exec}

		run := func(untilCount int) {
			t.Helper()
			ctx, cancel := context.WithCancel(ctx)

			done := make(chan struct{})
			go func() {
				defer close(done)
				sched.Run(ctx)
			}()

			exec.waitForTasks(t, untilCount)
			cancel()
			<-done

			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		}

		enqueue := func(payload, name string, eta time.Time, taskClassID string) codes.Code {
			req := &taskspb.CreateTaskRequest{
				Parent: "projects/zzz/locations/zzz/queues/zzz",
				Task: &taskspb.Task{
					MessageType: &taskspb.Task_HttpRequest{
						HttpRequest: &taskspb.HttpRequest{
							Url: payload,
						},
					},
				},
			}
			if name != "" {
				req.Task.Name = req.Parent + "/tasks/" + name
			}
			if !eta.IsZero() {
				req.Task.ScheduleTime = timestamppb.New(eta)
			}
			if taskClassID == "" {
				taskClassID = "default-task-class"
			}
			return status.Code(sched.Submit(ctx, &reminder.Payload{
				TaskClass:         taskClassID,
				CreateTaskRequest: req,
			}))
		}

		return &schedEnv{
			ctx:     ctx,
			tc:      tc,
			exec:    exec,
			sched:   sched,
			run:     run,
			enqueue: enqueue,
		}
	}

	t.Run("One by one tasks", func(t *testing.T) {
		env := setup(t)
		assert.Loosely(t, env.enqueue("1", "name", time.Time{}, ""), should.Equal(codes.OK))
		assert.Loosely(t, env.enqueue("2", "name", time.Time{}, ""), should.Equal(codes.AlreadyExists))
		assert.Loosely(t, env.enqueue("3", "", time.Time{}, ""), should.Equal(codes.OK))
		assert.Loosely(t, env.enqueue("4", "", time.Time{}, ""), should.Equal(codes.OK))

		env.run(3)

		assert.Loosely(t, orderByPayload(env.exec.tasks), should.Match([]string{"1", "3", "4"}))
	})

	t.Run("Task chain", func(t *testing.T) {
		env := setup(t)
		env.exec.execute = func(payload string, t *Task) bool {
			if len(payload) < 3 {
				env.enqueue(payload+".", "", time.Time{}, "")
			}
			return true
		}
		env.enqueue(".", "", time.Time{}, "")
		env.run(3)
		assert.Loosely(t, orderByPayload(env.exec.tasks), should.Match([]string{".", "..", "..."}))
	})

	t.Run("Tasks with ETA", func(t *testing.T) {
		env := setup(t)
		now := clock.Now(env.ctx)
		for i := 2; i >= 0; i-- {
			env.enqueue(fmt.Sprintf("B %d", i), fmt.Sprintf("B %d", i), now.Add(time.Duration(i)*time.Millisecond), "")
			env.enqueue(fmt.Sprintf("A %d", i), fmt.Sprintf("A %d", i), now.Add(time.Duration(i)*time.Millisecond), "")
		}
		env.run(6)
		assert.Loosely(t, payloads(env.exec.tasks), should.Match([]string{"A 0", "B 0", "A 1", "B 1", "A 2", "B 2"}))
	})

	t.Run("Retries", func(t *testing.T) {
		env := setup(t)
		var capturedTask *Task
		env.sched.TaskSucceeded = func(_ context.Context, t *Task) {
			capturedTask = t
		}

		env.exec.execute = func(payload string, t *Task) bool {
			return t.Attempts == 4
		}

		env.enqueue(".", "", time.Time{}, "")
		env.run(4)
		assert.Loosely(t, payloads(env.exec.tasks), should.HaveLength(4))

		assert.Loosely(t, capturedTask, should.NotBeNil)
		assert.Loosely(t, capturedTask.Attempts, should.Equal(4))
	})

	t.Run("Fails after multiple attempts", func(t *testing.T) {
		env := setup(t)
		env.sched.MaxAttempts = 10

		var capturedTask *Task
		env.sched.TaskFailed = func(_ context.Context, t *Task) {
			capturedTask = t
		}

		env.exec.execute = func(payload string, t *Task) bool {
			return false
		}

		env.enqueue(".", "", time.Time{}, "")
		env.run(10)
		assert.Loosely(t, payloads(env.exec.tasks), should.HaveLength(10))

		assert.Loosely(t, capturedTask, should.NotBeNil)
		assert.Loosely(t, capturedTask.Attempts, should.Equal(10))
	})

	t.Run("State capture", func(t *testing.T) {
		env := setup(t)
		var captured []*Task

		env.exec.execute = func(payload string, t *Task) bool {
			if payload == "A 1" {
				captured = env.sched.Tasks()
			}
			return true
		}

		now := clock.Now(env.ctx)
		for i := 2; i >= 0; i-- {
			env.enqueue(fmt.Sprintf("B %d", i), fmt.Sprintf("B %d", i), now.Add(time.Duration(i)*time.Millisecond), "")
			env.enqueue(fmt.Sprintf("A %d", i), fmt.Sprintf("A %d", i), now.Add(time.Duration(i)*time.Millisecond), "")
		}
		env.run(6)
		assert.Loosely(t, payloads(env.exec.tasks), should.Match([]string{"A 0", "B 0", "A 1", "B 1", "A 2", "B 2"}))

		assert.Loosely(t, payloads(captured), should.Match([]string{"A 1", "B 1", "A 2", "B 2"}))
		assert.Loosely(t, captured[0].Executing, should.BeTrue)
		assert.Loosely(t, captured[1].Executing, should.BeFalse)
	})

	t.Run("Run(StopWhenDrained)", func(t *testing.T) {
		t.Run("Noop if already drained", func(t *testing.T) {
			env := setup(t)
			env.exec.execute = func(string, *Task) bool { panic("must no be called") }
			env.sched.Run(env.ctx, StopWhenDrained())
			assert.Loosely(t, clock.Now(env.ctx).Equal(epoch), should.BeTrue)
		})

		t.Run("Stops after executing a pending task", func(t *testing.T) {
			env := setup(t)
			env.exec.execute = func(string, *Task) bool { return true }
			env.enqueue("1", "", epoch.Add(5*time.Second), "")
			env.sched.Run(env.ctx, StopWhenDrained())
			assert.Loosely(t, clock.Now(env.ctx).Sub(epoch), should.Equal(5*time.Second))
			assert.Loosely(t, env.exec.tasks, should.HaveLength(1))
		})

		t.Run("Stops after draining", func(t *testing.T) {
			env := setup(t)
			env.exec.execute = func(payload string, _ *Task) bool {
				if payload == "1" {
					env.enqueue("2", "", clock.Now(env.ctx).Add(5*time.Second), "")
				}
				return true
			}
			env.enqueue("1", "", epoch.Add(5*time.Second), "")
			env.sched.Run(env.ctx, StopWhenDrained())
			assert.Loosely(t, clock.Now(env.ctx).Sub(epoch), should.Equal(10*time.Second))
			assert.Loosely(t, env.exec.tasks, should.HaveLength(2))
		})
	})

	t.Run("Run(StopAfterTask)", func(t *testing.T) {
		t.Run("Stops immediately after the right task if ran serially", func(t *testing.T) {
			env := setup(t)
			env.enqueue("1", "", epoch.Add(3*time.Second), "classA")
			env.enqueue("2", "", epoch.Add(6*time.Second), "classB")
			env.enqueue("3", "", epoch.Add(9*time.Second), "classB")
			env.sched.Run(env.ctx, StopAfterTask("classB"))
			assert.Loosely(t, payloads(env.exec.tasks), should.Match([]string{"1", "2"}))

			t.Run("Doesn't take into account previously executed tasks", func(t *testing.T) {
				env.sched.Run(env.ctx, StopAfterTask("classB"))
				assert.Loosely(t, payloads(env.exec.tasks), should.Match([]string{"1", "2", "3"}))
			})
		})

		t.Run("Stops immediately after the right task in a chain if ran serially", func(t *testing.T) {
			env := setup(t)
			env.exec.execute = func(payload string, _ *Task) bool {
				switch payload {
				case "1":
					env.enqueue("2", "", clock.Now(env.ctx).Add(5*time.Second), "classB")
				case "2":
					env.enqueue("3", "", clock.Now(env.ctx).Add(5*time.Second), "classB")
				}
				return true
			}
			env.enqueue("1", "", time.Time{}, "classA")
			env.sched.Run(env.ctx, StopAfterTask("classB"))
			assert.Loosely(t, payloads(env.exec.tasks), should.Match([]string{"1", "2"}))
		})

		t.Run("Stops eventually if ran in parallel", func(t *testing.T) {
			env := setup(t)
			// Generate task tree:
			//             Z
			//       ZA         ZB
			//    ZAA  ZAB   ZBA  ZBB
			env.exec.execute = func(payload string, _ *Task) bool {
				if len(payload) <= 3 {
					env.enqueue(payload+"A", "", time.Time{}, "classA")
					env.enqueue(payload+"B", "", time.Time{}, "classB")
				}
				return true
			}
			env.enqueue("Z", "", time.Time{}, "classZ")

			env.sched.Run(env.ctx, StopAfterTask("classA"), ParallelExecute())
			// At least Z and at least one of ZA, ZAA, ZBA must have been executed.
			env.exec.waitForTasks(t, 2)
			env.exec.m.Lock()
			ps := payloads(env.exec.tasks)
			env.exec.m.Unlock()
			found := false
			for _, p := range ps {
				if strings.HasSuffix(p, "A") {
					found = true
				}
			}
			assert.Loosely(t, found, should.BeTrue)
		})
	})

	t.Run("Run(StopBeforeTask)", func(t *testing.T) {
		t.Run("Stops after the prior task if ran serially", func(t *testing.T) {
			env := setup(t)
			env.enqueue("1", "", epoch.Add(2*time.Second), "classA")
			env.enqueue("2", "", epoch.Add(4*time.Second), "classB")
			env.enqueue("3", "", epoch.Add(6*time.Second), "classA")
			env.enqueue("4", "", epoch.Add(8*time.Second), "classB")
			env.sched.Run(env.ctx, StopBeforeTask("classB"))
			assert.Loosely(t, payloads(env.exec.tasks), should.Match([]string{"1"}))

			t.Run("Even if it doesn't run anything", func(t *testing.T) {
				env.sched.Run(env.ctx, StopBeforeTask("classB"))
				// The payloasd must be exactly same.
				assert.Loosely(t, payloads(env.exec.tasks), should.Match([]string{"1"}))
			})
		})

		t.Run("Takes into account newly scheduled tasks", func(t *testing.T) {
			setupNewlyScheduled := func(t *testing.T) *schedEnv {
				t.Helper()
				env := setup(t)
				env.exec.execute = func(payload string, _ *Task) bool {
					switch payload {
					case "1":
						env.enqueue("2->a", "", clock.Now(env.ctx).Add(2*time.Second), "classA")
						env.enqueue("2->b", "", clock.Now(env.ctx).Add(2*time.Second), "classA")
					case "2->a":
						env.enqueue("3a", "", clock.Now(env.ctx).Add(8*time.Second), "classA") // eta after 3b
					case "2->b":
						env.enqueue("3b", "", clock.Now(env.ctx).Add(6*time.Second), "classB") // eta before 3a
					}
					return true
				}
				env.enqueue("1", "", time.Time{}, "classA")
				return env
			}

			t.Run("Stops before 3a and 3b if run serially", func(t *testing.T) {
				env := setupNewlyScheduled(t)
				env.sched.Run(env.ctx, StopBeforeTask("classB"))
				assert.Loosely(t, payloads(env.exec.tasks), should.Match([]string{"1", "2->a", "2->b"}))
			})
			t.Run("Stops before 3b, but 3a may be executed, if run in parallel", func(t *testing.T) {
				env := setupNewlyScheduled(t)
				env.sched.Run(env.ctx, StopBeforeTask("classB"), ParallelExecute())
				ps := orderByPayload(env.exec.tasks)
				assert.Loosely(t, ps[:3], should.Match([]string{"1", "2->a", "2->b"}))
				assert.Loosely(t, ps[3:], should.NotContain("3b"))
			})
		})
	})
}

func TestTaskList(t *testing.T) {
	t.Parallel()

	t.Run("With task list", func(t *testing.T) {
		var epoch = time.Unix(1442540000, 0)

		task := func(payload int, exec bool, eta int, class, name string) *Task {
			return &Task{
				Name:      name,
				Class:     class,
				Executing: exec,
				ETA:       epoch.Add(time.Duration(eta) * time.Second),
				Payload:   &durationpb.Duration{Seconds: int64(payload)},
			}
		}

		makeTaskList := func() TaskList {
			return TaskList{
				task(0, true, 3, "", ""),
				task(1, false, 1, "", ""),
				task(2, true, 2, "", ""),
				task(3, false, 4, "", ""),
				task(4, true, 5, "classB", ""),
				task(5, true, 5, "classA", ""),
				task(6, true, 5, "classA", "b"),
				task(7, true, 5, "classA", "a"),
			}
		}

		t.Run("Payloads", func(t *testing.T) {
			tl := makeTaskList()
			assert.Loosely(t, tl.Payloads(), should.Match([]protoreflect.ProtoMessage{
				&durationpb.Duration{Seconds: 0},
				&durationpb.Duration{Seconds: 1},
				&durationpb.Duration{Seconds: 2},
				&durationpb.Duration{Seconds: 3},
				&durationpb.Duration{Seconds: 4},
				&durationpb.Duration{Seconds: 5},
				&durationpb.Duration{Seconds: 6},
				&durationpb.Duration{Seconds: 7},
			}))
		})

		t.Run("Executing/Pending", func(t *testing.T) {
			tl := makeTaskList()
			assert.Loosely(t, tl.Executing().Payloads(), should.Match([]protoreflect.ProtoMessage{
				&durationpb.Duration{Seconds: 0},
				&durationpb.Duration{Seconds: 2},
				&durationpb.Duration{Seconds: 4},
				&durationpb.Duration{Seconds: 5},
				&durationpb.Duration{Seconds: 6},
				&durationpb.Duration{Seconds: 7},
			}))

			assert.Loosely(t, tl.Pending().Payloads(), should.Match([]protoreflect.ProtoMessage{
				&durationpb.Duration{Seconds: 1},
				&durationpb.Duration{Seconds: 3},
			}))
		})

		t.Run("SortByETA", func(t *testing.T) {
			tl := makeTaskList()
			assert.Loosely(t, tl.SortByETA().Payloads(), should.Match([]protoreflect.ProtoMessage{
				&durationpb.Duration{Seconds: 2},
				&durationpb.Duration{Seconds: 0},
				&durationpb.Duration{Seconds: 5},
				&durationpb.Duration{Seconds: 7},
				&durationpb.Duration{Seconds: 6},
				&durationpb.Duration{Seconds: 4},
				&durationpb.Duration{Seconds: 1},
				&durationpb.Duration{Seconds: 3},
			}))
		})
	})

	t.Run("TasksCollector", func(t *testing.T) {
		var tl TaskList
		cb := TasksCollector(&tl)
		cb(context.Background(), &Task{})
		cb(context.Background(), &Task{})
		assert.Loosely(t, tl, should.HaveLength(2))
	})
}

type testExecutor struct {
	ctx     context.Context
	execute func(payload string, t *Task) bool
	ch      chan *Task

	m     sync.Mutex
	tasks []*Task
}

func (exe *testExecutor) Execute(ctx context.Context, t *Task, done func(retry bool)) {
	t = t.Copy()

	success := true
	if exe.execute != nil {
		success = exe.execute(t.Task.GetHttpRequest().Url, t)
	}

	exe.m.Lock()
	exe.tasks = append(exe.tasks, t)
	exe.m.Unlock()
	exe.ch <- t
	done(!success)
}

func (exe *testExecutor) waitForTasks(t testing.TB, n int) {
	t.Helper()

	for ; n > 0; n-- {
		select {
		case <-exe.ch:
		case <-exe.ctx.Done():
			assert.Loosely(t, "the scheduler is stuck", should.BeNil, truth.LineContext())
		}
	}
}

func payloads(tasks []*Task) []string {
	payloads := make([]string, len(tasks))
	for i, t := range tasks {
		payloads[i] = t.Task.GetHttpRequest().Url
	}
	return payloads
}

func orderByPayload(tasks []*Task) []string {
	sort.Slice(tasks, func(i, j int) bool {
		l, r := tasks[i].Task, tasks[j].Task
		return l.GetHttpRequest().Url < r.GetHttpRequest().Url
	})
	return payloads(tasks)
}
