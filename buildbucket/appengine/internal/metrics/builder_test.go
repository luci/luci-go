// Copyright 2021 The LUCI Authors.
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

package metrics

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/common/tsmon"
	"go.chromium.org/luci/common/tsmon/distribution"
	"go.chromium.org/luci/common/tsmon/store"
	"go.chromium.org/luci/common/tsmon/target"
	"go.chromium.org/luci/gae/filter/featureBreaker"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"

	"go.chromium.org/luci/buildbucket/appengine/model"
	modeldefs "go.chromium.org/luci/buildbucket/appengine/model/defs"
	pb "go.chromium.org/luci/buildbucket/proto"
)

func TestReportBuilderMetrics(t *testing.T) {
	t.Parallel()

	prj, bkt := "infra", "ci"
	type testFixture struct {
		ctx           context.Context
		clock         testclock.TestClock
		store         store.Store
		target        func(builder string) context.Context
		createBuilder func(builder string) error
		deleteBuilder func(builder string) error
	}
	setup := func() *testFixture {
		ctx, clock := testclock.UseTime(
			WithServiceInfo(memory.Use(context.Background()), "svc", "job", "ins"),
			testclock.TestTimeUTC.Truncate(time.Millisecond),
		)
		ctx, _ = WithCustomMetrics(ctx, &pb.SettingsCfg{})
		ctx, _ = tsmon.WithDummyInMemory(ctx)
		datastore.GetTestable(ctx).AutoIndex(true)
		datastore.GetTestable(ctx).Consistent(true)

		s := tsmon.Store(ctx)
		task := &target.Task{
			ServiceName: "svc",
			JobName:     "job",
			HostName:    "ins",
			TaskNum:     0,
		}
		s.SetDefaultTarget(task)
		return &testFixture{
			ctx:   ctx,
			clock: clock,
			store: s,
			target: func(builder string) context.Context {
				return WithBuilder(ctx, prj, bkt, builder)
			},
			createBuilder: func(builder string) error {
				return datastore.Put(
					ctx,
					&model.Bucket{Parent: model.ProjectKey(ctx, prj), ID: bkt},
					&model.Builder{Parent: model.BucketKey(ctx, prj, bkt), ID: builder},
					&model.BuilderStat{ID: prj + ":" + bkt + ":" + builder},
				)
			},
			deleteBuilder: func(builder string) error {
				return datastore.Delete(
					ctx,
					&model.Bucket{Parent: model.ProjectKey(ctx, prj), ID: bkt},
					&model.Builder{Parent: model.BucketKey(ctx, prj, bkt), ID: builder},
					&model.BuilderStat{ID: prj + ":" + bkt + ":" + builder},
				)
			},
		}
	}

	t.Run("report v2.BuilderPresence", func(t *testing.T) {
		setupPresence := func(t *testing.T) *testFixture {
			t.Helper()
			f := setup()
			assert.Loosely(t, f.createBuilder("b1"), should.BeNil)
			assert.Loosely(t, f.createBuilder("b2"), should.BeNil)
			assert.Loosely(t, ReportBuilderMetrics(f.ctx), should.BeNil)
			assert.Loosely(t, f.store.Get(f.target("b1"), V2.BuilderPresence, nil), should.Equal(true))
			assert.Loosely(t, f.store.Get(f.target("b2"), V2.BuilderPresence, nil), should.Equal(true))
			assert.Loosely(t, f.store.Get(f.target("b3"), V2.BuilderPresence, nil), should.BeNil)
			return f
		}

		setupPresence(t)

		t.Run("w/o removed builder", func(t *testing.T) {
			f := setupPresence(t)
			assert.Loosely(t, f.deleteBuilder("b1"), should.BeNil)
			assert.Loosely(t, ReportBuilderMetrics(f.ctx), should.BeNil)
			assert.Loosely(t, f.store.Get(f.target("b1"), V2.BuilderPresence, nil), should.BeNil)
			assert.Loosely(t, f.store.Get(f.target("b2"), V2.BuilderPresence, nil), should.Equal(true))
		})

		t.Run("w/o inactive builder", func(t *testing.T) {
			f := setupPresence(t)
			// Let's pretend that b1 was inactive for 4 weeks, and
			// got unregistered from the BuilderStat.
			assert.Loosely(t, datastore.Delete(f.ctx, &model.BuilderStat{ID: prj + ":" + bkt + ":b1"}), should.BeNil)
			assert.Loosely(t, ReportBuilderMetrics(f.ctx), should.BeNil)
			// b1 should no longer be reported in the presence metric.
			assert.Loosely(t, f.store.Get(f.target("b1"), V2.BuilderPresence, nil), should.BeNil)
			assert.Loosely(t, f.store.Get(f.target("b2"), V2.BuilderPresence, nil), should.Equal(true))
		})
	})

	t.Run("report MaxAgeScheduled", func(t *testing.T) {
		setupMaxAge := func(t *testing.T) (*testFixture, []*model.Build, time.Time) {
			t.Helper()
			f := setup()
			assert.Loosely(t, f.createBuilder("b1"), should.BeNil)
			builderID := &pb.BuilderID{
				Project: prj,
				Bucket:  bkt,
				Builder: "b1",
			}
			builds := []*model.Build{
				{
					Proto: &pb.Build{Id: 1, Builder: builderID, Status: pb.Status_SCHEDULED},
					Tags:  []string{"builder:b1"},
				},
				{
					Proto: &pb.Build{Id: 2, Builder: builderID, Status: pb.Status_SCHEDULED},
					Tags:  []string{"builder:b1"},
				},
			}
			builds[0].NeverLeased = true
			builds[1].NeverLeased = false
			return f, builds, f.clock.Now()
		}

		t.Run("never_leased_age >= leased_age", func(t *testing.T) {
			f, builds, now := setupMaxAge(t)
			builds[0].Proto.CreateTime = timestamppb.New(now.Add(-2 * time.Hour))
			builds[1].Proto.CreateTime = timestamppb.New(now.Add(-1 * time.Hour))
			assert.Loosely(t, datastore.Put(f.ctx, builds[0], builds[1]), should.BeNil)
			assert.Loosely(t, ReportBuilderMetrics(f.ctx), should.BeNil)

			age := (2 * time.Hour).Seconds()

			t.Run("v1", func(t *testing.T) {
				// the ages should be the same.
				fields := []any{bkt, "b1", true}
				assert.Loosely(t, f.store.Get(f.ctx, V1.MaxAgeScheduled, fields), should.Equal(age))
				fields = []any{bkt, "b1", false}
				assert.Loosely(t, f.store.Get(f.ctx, V1.MaxAgeScheduled, fields), should.Equal(age))
			})

			t.Run("v2", func(t *testing.T) {
				assert.Loosely(t, f.store.Get(f.target("b1"), V2.MaxAgeScheduled, nil), should.Equal(age))
			})
		})

		t.Run("v1: never_leased_age < leased_age", func(t *testing.T) {
			setupLess := func(t *testing.T) (*testFixture, []*model.Build, float64) {
				t.Helper()
				f, builds, now := setupMaxAge(t)
				builds[0].Proto.CreateTime = timestamppb.New(now.Add(-1 * time.Hour))
				builds[1].Proto.CreateTime = timestamppb.New(now.Add(-2 * time.Hour))
				assert.Loosely(t, datastore.Put(f.ctx, builds[0], builds[1]), should.BeNil)
				assert.Loosely(t, ReportBuilderMetrics(f.ctx), should.BeNil)
				return f, builds, time.Hour.Seconds()
			}

			f, _, age := setupLess(t)

			t.Run("v1", func(t *testing.T) {
				// the ages should be different.
				fields := []any{bkt, "b1", true}
				assert.Loosely(t, f.store.Get(f.ctx, V1.MaxAgeScheduled, fields), should.Equal(age))
				fields = []any{bkt, "b1", false}
				assert.Loosely(t, f.store.Get(f.ctx, V1.MaxAgeScheduled, fields), should.Equal(2*age))
			})

			t.Run("v2", func(t *testing.T) {
				assert.Loosely(t, f.store.Get(f.target("b1"), V2.MaxAgeScheduled, nil), should.Equal(2*age))
			})

			t.Run("custom", func(t *testing.T) {
				base := pb.CustomMetricBase_CUSTOM_METRIC_BASE_MAX_AGE_SCHEDULED
				name := "chrome/infra/custom/builds/max_age"

				setupCustomBase := func(t *testing.T) (context.Context, []*model.Build, float64) {
					t.Helper()
					f, builds, age := setupLess(t)
					globalCfg := &pb.SettingsCfg{
						CustomMetrics: []*pb.CustomMetric{
							{
								Name: name,
								Class: &pb.CustomMetric_MetricBase{
									MetricBase: base,
								},
							},
						},
					}
					ctx := WithBuilder(f.ctx, prj, bkt, "b1")
					ctx, _ = WithCustomMetrics(ctx, globalCfg)
					return ctx, builds, age
				}

				t.Run("builder no custom metric", func(t *testing.T) {
					ctx, _, _ := setupCustomBase(t)
					assert.Loosely(t, ReportBuilderMetrics(ctx), should.BeNil)
					res, err := GetCustomMetricsData(ctx, base, name, nil)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, res, should.BeNil)
				})

				setupCustomBuilder := func(t *testing.T) (context.Context, []*model.Build, float64) {
					t.Helper()
					ctx, builds, age := setupCustomBase(t)
					bldr := &model.Builder{
						Parent: model.BucketKey(ctx, prj, bkt),
						ID:     "b1",
						Config: &pb.BuilderConfig{
							CustomMetricDefinitions: []*pb.CustomMetricDefinition{
								{
									Name: name,
								},
							},
						},
					}
					assert.Loosely(t, datastore.Put(ctx, bldr), should.BeNil)
					bldrMetrics := &model.CustomBuilderMetrics{
						Key:        model.CustomBuilderMetricsKey(ctx),
						LastUpdate: testclock.TestRecentTimeUTC,
						Metrics: &modeldefs.CustomBuilderMetrics{
							Metrics: []*modeldefs.CustomBuilderMetric{
								{
									Name: name,
									Builders: []*pb.BuilderID{
										{
											Project: prj,
											Bucket:  bkt,
											Builder: "b1",
										},
									},
								},
							},
						},
					}
					assert.Loosely(t, datastore.Put(ctx, bldrMetrics), should.BeNil)
					return ctx, builds, age
				}

				t.Run("no build populates the metric", func(t *testing.T) {
					ctx, _, _ := setupCustomBuilder(t)
					assert.Loosely(t, ReportBuilderMetrics(ctx), should.BeNil)
					res, err := GetCustomMetricsData(ctx, base, name, nil)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, res, should.Equal(0.0))
				})

				t.Run("work", func(t *testing.T) {
					setupWork := func(t *testing.T) (context.Context, []*model.Build, float64) {
						t.Helper()
						ctx, builds, age := setupCustomBuilder(t)
						builds[0].CustomBuilderMaxAgeMetrics = []string{name}
						assert.Loosely(t, datastore.Put(ctx, builds[0]), should.BeNil)
						assert.Loosely(t, ReportBuilderMetrics(ctx), should.BeNil)

						res, err := GetCustomMetricsData(ctx, base, name, nil)
						assert.Loosely(t, err, should.BeNil)
						assert.Loosely(t, res, should.Equal(age))
						return ctx, builds, age
					}

					t.Run("drops to 0 when queue drains", func(t *testing.T) {
						ctx, builds, _ := setupWork(t)
						builds[0].Proto.Status = pb.Status_STARTED
						assert.Loosely(t, datastore.Put(ctx, builds[0]), should.BeNil)
						assert.Loosely(t, ReportBuilderMetrics(ctx), should.BeNil)

						res, err := GetCustomMetricsData(ctx, base, name, nil)
						assert.Loosely(t, err, should.BeNil)
						assert.Loosely(t, res, should.Equal(0.0))
					})

					t.Run("datastore error preserves existing metric", func(t *testing.T) {
						ctx, _, age := setupWork(t)
						errCtx, fb := featureBreaker.FilterRDS(ctx, nil)
						fb.BreakFeatures(errors.New("datastore error"), "RunQuery")
						assert.Loosely(t, reportMaxAge(errCtx, prj, bkt, bkt, "b1", []string{name}), should.NotBeNil)

						res, err := GetCustomMetricsData(ctx, base, name, nil)
						assert.Loosely(t, err, should.BeNil)
						assert.Loosely(t, res, should.Equal(age))
					})
				})
			})
		})

		t.Run("w/ swarming config in bucket", func(t *testing.T) {
			f, builds, _ := setupMaxAge(t)
			assert.Loosely(t, datastore.Put(f.ctx, &model.Bucket{
				Parent: model.ProjectKey(f.ctx, prj), ID: bkt,
				Proto: &pb.Bucket{Swarming: &pb.Swarming{}},
			}), should.BeNil)
			assert.Loosely(t, datastore.Put(f.ctx, builds[0], builds[1]), should.BeNil)
			assert.Loosely(t, ReportBuilderMetrics(f.ctx), should.BeNil)

			t.Run("v1", func(t *testing.T) {
				// Data should have been reported with "luci.$project.$bucket"
				fields := []any{bkt, "b1", true}
				assert.Loosely(t, f.store.Get(f.ctx, V1.MaxAgeScheduled, fields), should.BeNil)
				fields = []any{"luci." + prj + "." + bkt, "b1", true}
				assert.Loosely(t, f.store.Get(f.ctx, V1.MaxAgeScheduled, fields), should.NotBeNilInterface)
			})

			t.Run("v2", func(t *testing.T) {
				// V2 doesn't care. It always reports the bucket name as it is.
				assert.Loosely(t, f.store.Get(f.target("b1"), V2.MaxAgeScheduled, nil), should.NotBeNilInterface)
			})
		})
	})

	t.Run("report BuildCount", func(t *testing.T) {
		t.Run("successful case with pending builds", func(t *testing.T) {
			f := setup()
			assert.Loosely(t, f.createBuilder("b1"), should.BeNil)

			ts := f.clock.Now()
			builds := []*model.Build{}

			// Generate pendingTime distribution
			// The calcuations can be found below
			for i := range 6 {
				pendingTime := -(math.Pow(2, float64(i)))

				B := func(status pb.Status, changedAt time.Time) *model.Build {
					return &model.Build{
						Proto: &pb.Build{
							Builder: &pb.BuilderID{
								Project: prj,
								Bucket:  bkt,
								Builder: "b1",
							}, Status: status,
							UpdateTime: timestamppb.New(changedAt),
							CreateTime: timestamppb.New(ts.Add(time.Duration(pendingTime) * time.Minute)),
						},
						Tags: []string{"builder:b1"},
					}
				}

				builds = append(builds, B(pb.Status_SCHEDULED, ts.Add(-2*time.Minute)))
				builds = append(builds, B(pb.Status_STARTED, ts.Add(-1*time.Minute)))
			}

			count := func(s string) any {
				return f.store.Get(f.target("b1"), V2.BuildCount, []any{s})
			}

			assert.Loosely(t, datastore.Put(f.ctx, builds), should.BeNil)
			assert.Loosely(t, ReportBuilderMetrics(f.ctx), should.BeNil)
			assert.Loosely(t, count("SCHEDULED"), should.Equal(6))
			assert.Loosely(t, count("STARTED"), should.Equal(6))
			// The pending times inserted by this test case would be
			// {1, 2, 4, 8, 16, 32} * 60 = {60, 120, 240, 320, 960, 1920}
			// Sum = 3780, Count = 6
			age := f.store.Get(f.target("b1"), V2.Age, []any{"SCHEDULED"})
			assert.Loosely(t, age.(*distribution.Distribution).Sum(), should.Equal(3780.00))
			assert.Loosely(t, age.(*distribution.Distribution).Count(), should.Equal(6))
		})
		t.Run("no builds in pending", func(t *testing.T) {
			f := setup()
			assert.Loosely(t, f.createBuilder("b1"), should.BeNil)

			ts := f.clock.Now()
			builds := []*model.Build{}

			// Generate pendingTime distribution
			// The calcuations can be found below
			for i := range 6 {
				pendingTime := -(math.Pow(2, float64(i)))

				B := func(status pb.Status, changedAt time.Time) *model.Build {
					return &model.Build{
						Proto: &pb.Build{
							Builder: &pb.BuilderID{
								Project: prj,
								Bucket:  bkt,
								Builder: "b1",
							}, Status: status,
							UpdateTime: timestamppb.New(changedAt),
							CreateTime: timestamppb.New(ts.Add(time.Duration(pendingTime) * time.Minute)),
						},
						Tags: []string{"builder:b1"},
					}
				}

				builds = append(builds, B(pb.Status_STARTED, ts.Add(-2*time.Minute)))
			}
			count := func(s string) any {
				return f.store.Get(f.target("b1"), V2.BuildCount, []any{s})
			}

			assert.Loosely(t, datastore.Put(f.ctx, builds), should.BeNil)
			assert.Loosely(t, ReportBuilderMetrics(f.ctx), should.BeNil)
			assert.Loosely(t, count("SCHEDULED"), should.Equal(0))
			assert.Loosely(t, count("STARTED"), should.Equal(6))
			age := f.store.Get(f.target("b1"), V2.Age, []any{"SCHEDULED"})
			assert.Loosely(t, age.(*distribution.Distribution).Sum(), should.Equal(0.0))
			assert.Loosely(t, age.(*distribution.Distribution).Count(), should.Equal(0))
		})
		t.Run("custom", func(t *testing.T) {
			f := setup()
			base := pb.CustomMetricBase_CUSTOM_METRIC_BASE_COUNT
			name1 := "chrome/infra/custom/builds/count1"
			name2 := "chrome/infra/custom/builds/count2"

			globalCfg := &pb.SettingsCfg{
				CustomMetrics: []*pb.CustomMetric{
					{
						Name: name1,
						Class: &pb.CustomMetric_MetricBase{
							MetricBase: base,
						},
					},
					{
						Name: name2,
						Class: &pb.CustomMetric_MetricBase{
							MetricBase: base,
						},
					},
				},
			}

			assert.Loosely(t, f.createBuilder("b1"), should.BeNil)
			ctx := WithBuilder(f.ctx, prj, bkt, "b1")
			ctx, _ = WithCustomMetrics(ctx, globalCfg)

			bldrMetrics := &model.CustomBuilderMetrics{
				Key:        model.CustomBuilderMetricsKey(ctx),
				LastUpdate: testclock.TestRecentTimeUTC,
				Metrics: &modeldefs.CustomBuilderMetrics{
					Metrics: []*modeldefs.CustomBuilderMetric{
						{
							Name: name1,
							Builders: []*pb.BuilderID{
								{
									Project: prj,
									Bucket:  bkt,
									Builder: "b1",
								},
							},
						},
						{
							Name: name2,
							Builders: []*pb.BuilderID{
								{
									Project: prj,
									Bucket:  bkt,
									Builder: "b1",
								},
							},
						},
					},
				},
			}
			assert.Loosely(t, datastore.Put(ctx, bldrMetrics), should.BeNil)

			var builds []*model.Build
			for _, b := range []struct {
				status       pb.Status
				metrics      []string
				experimental bool
			}{
				{pb.Status_SCHEDULED, []string{name1}, false},
				{pb.Status_SCHEDULED, []string{name1, name2, "ignored"}, false},
				{pb.Status_STARTED, []string{name1}, false},
				{pb.Status_STARTED, []string{name1, name2, "ignored"}, false},
				// Ignored, wrong status.
				{pb.Status_FAILURE, []string{name1}, false},
				// Ignored, experimental.
				{pb.Status_SCHEDULED, []string{name1}, true},
			} {
				builds = append(builds, &model.Build{
					Proto: &pb.Build{
						Builder: &pb.BuilderID{
							Project: prj,
							Bucket:  bkt,
							Builder: "b1",
						},
						Status: b.status,
						Input:  &pb.Build_Input{Experimental: b.experimental},
					},
					CustomBuilderCountMetrics: b.metrics,
				})
			}
			assert.Loosely(t, datastore.Put(ctx, builds), should.BeNil)

			assert.Loosely(t, ReportBuilderMetrics(ctx), should.BeNil)

			res, err := GetCustomMetricsData(ctx, base, name1, []any{"SCHEDULED"})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, res, should.Equal(2))
			res, err = GetCustomMetricsData(ctx, base, name1, []any{"STARTED"})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, res, should.Equal(2))
			res, err = GetCustomMetricsData(ctx, base, name2, []any{"SCHEDULED"})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, res, should.Equal(1))
			res, err = GetCustomMetricsData(ctx, base, name2, []any{"STARTED"})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, res, should.Equal(1))
		})
	})

	t.Run("report ConsecutiveFailures", func(t *testing.T) {
		builderID := &pb.BuilderID{
			Project: prj,
			Bucket:  bkt,
			Builder: "b1",
		}
		B := func(status pb.Status, changedAt time.Time) *model.Build {
			return &model.Build{
				Proto: &pb.Build{
					Builder: builderID, Status: status,
					UpdateTime: timestamppb.New(changedAt)},
				Tags: []string{"builder:b1"},
			}
		}
		setupFailures := func(t *testing.T) (*testFixture, func(string) any, time.Time) {
			t.Helper()
			f := setup()
			assert.Loosely(t, f.createBuilder("b1"), should.BeNil)
			count := func(s string) any {
				return f.store.Get(f.target("b1"), V2.ConsecutiveFailureCount, []any{s})
			}
			return f, count, f.clock.Now()
		}

		t.Run("w/o success", func(t *testing.T) {
			f, count, ts := setupFailures(t)
			builds := []*model.Build{
				B(pb.Status_CANCELED, ts.Add(-4*time.Minute)),
				B(pb.Status_FAILURE, ts.Add(-3*time.Minute)),
				B(pb.Status_INFRA_FAILURE, ts.Add(-2*time.Minute)),
				B(pb.Status_CANCELED, ts.Add(-1*time.Minute)),
			}
			assert.Loosely(t, datastore.Put(f.ctx, builds), should.BeNil)
			assert.Loosely(t, ReportBuilderMetrics(f.ctx), should.BeNil)
			assert.Loosely(t, count("FAILURE"), should.Equal(1))
			assert.Loosely(t, count("INFRA_FAILURE"), should.Equal(1))
			assert.Loosely(t, count("CANCELED"), should.Equal(2))
		})

		t.Run("w/ success only", func(t *testing.T) {
			f, count, ts := setupFailures(t)
			builds := []*model.Build{
				B(pb.Status_SUCCESS, ts.Add(-3*time.Minute)),
				B(pb.Status_SUCCESS, ts.Add(-2*time.Minute)),
				B(pb.Status_SUCCESS, ts.Add(-1*time.Minute)),
			}
			assert.Loosely(t, datastore.Put(f.ctx, builds), should.BeNil)
			assert.Loosely(t, ReportBuilderMetrics(f.ctx), should.BeNil)
			// The count for each status should still be reported w/o 0.
			assert.Loosely(t, count("FAILURE"), should.BeZero)
			assert.Loosely(t, count("INFRA_FAILURE"), should.BeZero)
			assert.Loosely(t, count("CANCELED"), should.BeZero)
		})

		t.Run("w/ a series of failures after success", func(t *testing.T) {
			f, count, ts := setupFailures(t)
			builds := []*model.Build{
				B(pb.Status_CANCELED, ts.Add(-6*time.Minute)),
				B(pb.Status_SUCCESS, ts.Add(-5*time.Minute)),
				B(pb.Status_FAILURE, ts.Add(-4*time.Minute)),
				B(pb.Status_FAILURE, ts.Add(-3*time.Minute)),
				B(pb.Status_INFRA_FAILURE, ts.Add(-2*time.Minute)),
				B(pb.Status_CANCELED, ts.Add(-1*time.Minute)),
			}
			assert.Loosely(t, datastore.Put(f.ctx, builds), should.BeNil)
			assert.Loosely(t, ReportBuilderMetrics(f.ctx), should.BeNil)
			// 2 failures, 1 infra-failure, and 1 cancel.
			// Note that the first cancel is ignored because it happened before
			// the success.
			assert.Loosely(t, count("FAILURE"), should.Equal(2))
			assert.Loosely(t, count("INFRA_FAILURE"), should.Equal(1))
			assert.Loosely(t, count("CANCELED"), should.Equal(1))

			t.Run("custom", func(t *testing.T) {
				base := pb.CustomMetricBase_CUSTOM_METRIC_BASE_CONSECUTIVE_FAILURE_COUNT
				name1 := "chrome/infra/custom/builds/failures1"
				name2 := "chrome/infra/custom/builds/failures2"

				globalCfg := &pb.SettingsCfg{
					CustomMetrics: []*pb.CustomMetric{
						{
							Name: name1,
							Class: &pb.CustomMetric_MetricBase{
								MetricBase: base,
							},
						},
						{
							Name: name2,
							Class: &pb.CustomMetric_MetricBase{
								MetricBase: base,
							},
						},
					},
				}
				ctx := WithBuilder(f.ctx, prj, bkt, "b1")
				ctx, _ = WithCustomMetrics(ctx, globalCfg)

				bldrMetrics := &model.CustomBuilderMetrics{
					Key:        model.CustomBuilderMetricsKey(ctx),
					LastUpdate: testclock.TestRecentTimeUTC,
					Metrics: &modeldefs.CustomBuilderMetrics{
						Metrics: []*modeldefs.CustomBuilderMetric{
							{
								Name: name1,
								Builders: []*pb.BuilderID{
									{
										Project: prj,
										Bucket:  bkt,
										Builder: "b1",
									},
								},
							},
							{
								Name: name2,
								Builders: []*pb.BuilderID{
									{
										Project: prj,
										Bucket:  bkt,
										Builder: "b1",
									},
								},
							},
						},
					},
				}
				assert.Loosely(t, datastore.Put(ctx, bldrMetrics), should.BeNil)
				for _, b := range builds {
					b.CustomBuilderConsecutiveFailuresMetrics = []string{name1}
				}
				builds[2].CustomBuilderConsecutiveFailuresMetrics = append(builds[2].CustomBuilderConsecutiveFailuresMetrics, name2)
				assert.Loosely(t, datastore.Put(ctx, builds), should.BeNil)
				assert.Loosely(t, ReportBuilderMetrics(ctx), should.BeNil)
				res, err := GetCustomMetricsData(ctx, base, name1, []any{"FAILURE"})
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, res, should.Equal(2))
				res, err = GetCustomMetricsData(ctx, base, name1, []any{"INFRA_FAILURE"})
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, res, should.Equal(1))
				res, err = GetCustomMetricsData(ctx, base, name1, []any{"CANCELED"})
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, res, should.Equal(1))
				res, err = GetCustomMetricsData(ctx, base, name2, []any{"FAILURE"})
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, res, should.Equal(1))
				res, err = GetCustomMetricsData(ctx, base, name2, []any{"INFRA_FAILURE"})
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, res, should.BeZero)
			})
		})
		t.Run("w/ a series of failures before a success", func(t *testing.T) {
			f, count, ts := setupFailures(t)
			builds := []*model.Build{
				B(pb.Status_CANCELED, ts.Add(-5*time.Minute)),
				B(pb.Status_SUCCESS, ts.Add(-4*time.Minute)),
				B(pb.Status_FAILURE, ts.Add(-3*time.Minute)),
				B(pb.Status_INFRA_FAILURE, ts.Add(-2*time.Minute)),
				B(pb.Status_CANCELED, ts.Add(-1*time.Minute)),
				B(pb.Status_SUCCESS, ts.Add(time.Minute)),
			}
			assert.Loosely(t, datastore.Put(f.ctx, builds), should.BeNil)
			assert.Loosely(t, ReportBuilderMetrics(f.ctx), should.BeNil)
			assert.Loosely(t, count("FAILURE"), should.BeZero)
			assert.Loosely(t, count("INFRA_FAILURE"), should.BeZero)
			assert.Loosely(t, count("CANCELED"), should.BeZero)
		})
	})
}
