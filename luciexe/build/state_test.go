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

package build

import (
	"context"
	"fmt"
	"testing"
	"time"

	"golang.org/x/time/rate"
	"google.golang.org/protobuf/types/known/timestamppb"

	bbpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/logdog/client/butlerlib/streamclient"
)

func TestState(t *testing.T) {
	t.Parallel()

	t.Run(`State`, func(t *testing.T) {
		type fixture struct {
			ctx       context.Context
			nowpb     *timestamppb.Timestamp
			origInfra *bbpb.BuildInfra
			st        *State
		}
		setup := func(t *testing.T) *fixture {
			t.Helper()
			ctx, _ := testclock.UseTime(context.Background(), testclock.TestRecentTimeUTC)
			nowpb := timestamppb.New(testclock.TestRecentTimeUTC)

			origInfra := &bbpb.BuildInfra{
				Buildbucket: &bbpb.BuildInfra_Buildbucket{
					ServiceConfigRevision: "I am a string",
				},
			}
			st, ctx, err := Start(ctx, &bbpb.Build{
				Infra: origInfra,
			})
			assert.Loosely(t, err, should.BeNil)
			f := &fixture{
				ctx:       ctx,
				nowpb:     nowpb,
				origInfra: origInfra,
				st:        st,
			}
			t.Cleanup(func() {
				if f.st != nil {
					f.st.End(nil)
				}
			})
			return f
		}

		t.Run(`StartStep`, func(t *testing.T) {
			f := setup(t)
			step, _ := StartStep(f.ctx, "some step")
			defer func() { step.End(nil) }()

			assert.Loosely(t, f.st.buildPb.Steps, should.Match([]*bbpb.Step{
				{Name: "some step", StartTime: f.nowpb, Status: bbpb.Status_STARTED},
			}))

			t.Run(`child with explicit parent`, func(t *testing.T) {
				child, _ := step.StartStep(f.ctx, "child step")
				defer func() { child.End(nil) }()

				assert.Loosely(t, f.st.buildPb.Steps, should.Match([]*bbpb.Step{
					{Name: "some step", StartTime: f.nowpb, Status: bbpb.Status_STARTED},
					{Name: "some step|child step", StartTime: f.nowpb, Status: bbpb.Status_STARTED},
				}))
			})
		})

		t.Run(`End`, func(t *testing.T) {
			t.Run(`cannot End twice`, func(t *testing.T) {
				f := setup(t)
				f.st.End(nil)
				assert.Loosely(t, func() { f.st.End(nil) }, should.PanicLike("cannot mutate ended build"))
				f.st = nil
			})

			t.Run(`cancels context as well`, func(t *testing.T) {
				f := setup(t)
				f.st.End(nil)
				f.st = nil
				assert.Loosely(t, f.ctx.Err(), should.Resemble(context.Canceled))
			})
		})

		t.Run(`Build.Infra()`, func(t *testing.T) {
			f := setup(t)
			build := f.st.Build()
			assert.Loosely(t, build.GetInfra().Buildbucket.ServiceConfigRevision, should.Match("I am a string"))
			build.GetInfra().Buildbucket.ServiceConfigRevision = "narf"
			assert.Loosely(t, f.origInfra.Buildbucket.ServiceConfigRevision, should.Match("I am a string"))
		})
	})

	t.Run(`nil build`, func(t *testing.T) {
		st, _, err := Start(context.Background(), nil)
		assert.Loosely(t, err, should.BeNil)
		defer func() {
			if st != nil {
				st.End(nil)
			}
		}()
		assert.Loosely(t, st.Build().GetInfra(), should.BeNil)
	})
}

func TestStateLogging(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (streamclient.Fake, *bbpb.BuildInfra, *State) {
		t.Helper()
		scFake, lc := streamclient.NewUnregisteredFake("fakeNS")

		ctx, _ := testclock.UseTime(context.Background(), testclock.TestRecentTimeUTC)
		buildInfra := &bbpb.BuildInfra{
			Logdog: &bbpb.BuildInfra_LogDog{
				Hostname: "logs.chromium.org",
				Project:  "example",
				Prefix:   "builds/8888888888",
			},
		}
		st, _, err := Start(ctx, &bbpb.Build{
			Output: &bbpb.Build_Output{
				Logs: []*bbpb.Log{
					{Name: "something"},
					{Name: "other"},
				},
			},
			Infra: buildInfra,
		}, OptLogsink(lc))
		assert.Loosely(t, err, should.BeNil)
		t.Cleanup(func() { st.End(nil) })
		assert.Loosely(t, st, should.NotBeNil)
		return scFake, buildInfra, st
	}

	t.Run(`existing logs are reserved`, func(t *testing.T) {
		_, _, st := setup(t)
		assert.Loosely(t, st.logNames.pool, should.Match(map[string]int{
			"something": 1,
			"other":     1,
		}))
	})

	t.Run(`can open logs`, func(t *testing.T) {
		scFake, buildInfra, st := setup(t)
		log := st.Log("some log")
		fmt.Fprintln(log, "here's some stuff")
		assert.Loosely(t, st.buildPb, should.Match(&bbpb.Build{
			StartTime: timestamppb.New(testclock.TestRecentTimeUTC),
			Status:    bbpb.Status_STARTED,
			Input:     &bbpb.Build_Input{},
			Output: &bbpb.Build_Output{
				Logs: []*bbpb.Log{
					{Name: "something"},
					{Name: "other"},
					{Name: "some log", Url: "log/2"},
				},
				Status: bbpb.Status_STARTED,
			},
			Infra: buildInfra,
		}))

		assert.Loosely(t, scFake.Data()["fakeNS/log/2"].GetStreamData(), should.ContainSubstring("here's some stuff"))

		// Check the link.
		wantLink := "https://logs.chromium.org/logs/example/builds/8888888888/+/fakeNS/log/2"
		assert.Loosely(t, log.UILink(), should.Equal(wantLink))
	})

	t.Run(`can open datagram logs`, func(t *testing.T) {
		scFake, buildInfra, st := setup(t)
		log := st.LogDatagram("some log")
		log.WriteDatagram([]byte("here's some stuff"))

		assert.Loosely(t, st.buildPb, should.Match(&bbpb.Build{
			StartTime: timestamppb.New(testclock.TestRecentTimeUTC),
			Status:    bbpb.Status_STARTED,
			Input:     &bbpb.Build_Input{},
			Output: &bbpb.Build_Output{
				Logs: []*bbpb.Log{
					{Name: "something"},
					{Name: "other"},
					{Name: "some log", Url: "log/2"},
				},
				Status: bbpb.Status_STARTED,
			},
			Infra: buildInfra,
		}))

		assert.Loosely(t, scFake.Data()["fakeNS/log/2"].GetDatagrams(), should.Contain("here's some stuff"))
	})
}

type buildItem struct {
	vers  int64
	build *bbpb.Build
}

type buildWaiter chan buildItem

func newBuildWaiter() buildWaiter {
	// 100 depth is cheap way to queue all changes
	return make(chan buildItem, 100)
}

func (b buildWaiter) waitFor(target int64) *bbpb.Build {
	var last int64
	for {
		select {
		case cur := <-b:
			last = cur.vers
			if cur.vers >= target {
				return cur.build
			}

		case <-time.After(50 * time.Millisecond):
			panic(fmt.Errorf("buildWaiter.waitFor timed out: last version %d", last))
		}
	}
}

func (b buildWaiter) sendFn(vers int64, build *bbpb.Build) {
	b <- buildItem{vers, build}
}

func TestStateSend(t *testing.T) {
	t.Parallel()

	type fixture struct {
		lastBuildVers buildWaiter
		ctx           context.Context
		ts            *timestamppb.Timestamp
		st            *State
	}
	setup := func(t *testing.T) *fixture {
		t.Helper()
		lastBuildVers := newBuildWaiter()

		ctx, _ := testclock.UseTime(context.Background(), testclock.TestRecentTimeUTC)
		ts := timestamppb.New(testclock.TestRecentTimeUTC)
		st, ctx, err := Start(ctx, nil, OptSend(rate.Inf, lastBuildVers.sendFn))
		assert.Loosely(t, err, should.BeNil)
		f := &fixture{
			lastBuildVers: lastBuildVers,
			ctx:           ctx,
			ts:            ts,
			st:            st,
		}
		t.Cleanup(func() {
			if f.st != nil {
				f.st.End(nil)
			}
		})
		return f
	}

	t.Run(`startup causes no send`, func(t *testing.T) {
		f := setup(t)
		assert.Loosely(t, func() { f.lastBuildVers.waitFor(1) }, should.PanicLike("timed out"))
	})

	t.Run(`adding a step sends`, func(t *testing.T) {
		setupStep := func(t *testing.T) (*fixture, *Step) {
			t.Helper()
			f := setup(t)
			step, _ := StartStep(f.ctx, "something")
			assert.Loosely(t, f.lastBuildVers.waitFor(2), should.Match(&bbpb.Build{
				Status:    bbpb.Status_STARTED,
				StartTime: f.ts,
				Input:     &bbpb.Build_Input{},
				Output: &bbpb.Build_Output{
					Status: bbpb.Status_STARTED,
				},
				Steps: []*bbpb.Step{
					{
						Name:      "something",
						StartTime: f.ts,
						Status:    bbpb.Status_STARTED,
					},
				},
			}))
			return f, step
		}

		t.Run(`closing a step sends`, func(t *testing.T) {
			f, step := setupStep(t)
			step.End(nil)
			assert.Loosely(t, f.lastBuildVers.waitFor(3), should.Match(&bbpb.Build{
				Status:    bbpb.Status_STARTED,
				StartTime: f.ts,
				Input:     &bbpb.Build_Input{},
				Output: &bbpb.Build_Output{
					Status: bbpb.Status_STARTED,
				},
				Steps: []*bbpb.Step{
					{
						Name:      "something",
						StartTime: f.ts,
						EndTime:   f.ts,
						Status:    bbpb.Status_SUCCESS,
					},
				},
			}))
		})

		t.Run(`manipulating a step sends`, func(t *testing.T) {
			f, step := setupStep(t)
			step.SetSummaryMarkdown("hey")
			assert.Loosely(t, f.lastBuildVers.waitFor(3), should.Match(&bbpb.Build{
				Status:    bbpb.Status_STARTED,
				StartTime: f.ts,
				Input:     &bbpb.Build_Input{},
				Output: &bbpb.Build_Output{
					Status: bbpb.Status_STARTED,
				},
				Steps: []*bbpb.Step{
					{
						Name:            "something",
						StartTime:       f.ts,
						Status:          bbpb.Status_STARTED,
						SummaryMarkdown: "hey",
					},
				},
			}))
		})
	})

	t.Run(`ending build sends`, func(t *testing.T) {
		f := setup(t)
		f.st.End(nil)
		f.st = nil
		assert.Loosely(t, f.lastBuildVers.waitFor(1), should.Match(&bbpb.Build{
			Status:    bbpb.Status_SUCCESS,
			StartTime: f.ts,
			EndTime:   f.ts,
			Input:     &bbpb.Build_Input{},
			Output: &bbpb.Build_Output{
				Status: bbpb.Status_SUCCESS,
			},
		}))
	})
}

func TestStateView(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) *State {
		t.Helper()
		st, _, err := Start(context.Background(), nil)
		assert.Loosely(t, err, should.BeNil)
		t.Cleanup(func() { st.End(nil) })
		return st
	}

	t.Run(`SetSummaryMarkdown`, func(t *testing.T) {
		st := setup(t)
		st.SetSummaryMarkdown("hi")

		assert.Loosely(t, st.buildPb.SummaryMarkdown, should.Match("hi"))

		st.SetSummaryMarkdown("there")

		assert.Loosely(t, st.buildPb.SummaryMarkdown, should.Match("there"))
	})

	t.Run(`SetCritical`, func(t *testing.T) {
		st := setup(t)
		st.SetCritical(bbpb.Trinary_YES)

		assert.Loosely(t, st.buildPb.Critical, should.Match(bbpb.Trinary_YES))

		st.SetCritical(bbpb.Trinary_NO)

		assert.Loosely(t, st.buildPb.Critical, should.Match(bbpb.Trinary_NO))

		st.SetCritical(bbpb.Trinary_UNSET)

		assert.Loosely(t, st.buildPb.Critical, should.Match(bbpb.Trinary_UNSET))
	})

	t.Run(`SetGitilesCommit`, func(t *testing.T) {
		st := setup(t)
		st.SetGitilesCommit(&bbpb.GitilesCommit{
			Host: "a host",
		})

		assert.Loosely(t, st.buildPb.Output.GitilesCommit, should.Match(&bbpb.GitilesCommit{
			Host: "a host",
		}))

		st.SetGitilesCommit(nil)

		assert.Loosely(t, st.buildPb.Output.GitilesCommit, should.BeNil)
	})
}
