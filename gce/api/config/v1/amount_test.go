// Copyright 2019 The LUCI Authors.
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

package config

import (
	"context"
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/type/dayofweek"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/config/validation"
)

func TestAmount(t *testing.T) {
	t.Parallel()

	t.Run("getAmount", func(t *testing.T) {
		now := time.Time{}
		assert.Loosely(t, now.Weekday(), should.Equal(time.Monday))
		assert.Loosely(t, now.Hour(), should.BeZero)

		t.Run("min", func(t *testing.T) {
			a := &Amount{
				Min: 1,
				Max: 3,
			}
			n, err := a.getAmount(0, now)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, n, should.Equal(1))
		})

		t.Run("max", func(t *testing.T) {
			a := &Amount{
				Min: 1,
				Max: 3,
			}
			n, err := a.getAmount(4, now)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, n, should.Equal(3))
		})

		t.Run("proposed", func(t *testing.T) {
			a := &Amount{
				Min: 1,
				Max: 3,
			}
			n, err := a.getAmount(2, now)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, n, should.Equal(2))
		})

		t.Run("equal", func(t *testing.T) {
			a := &Amount{
				Min: 2,
				Max: 2,
			}
			n, err := a.getAmount(2, now)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, n, should.Equal(2))
		})

		t.Run("schedule", func(t *testing.T) {
			a := &Amount{
				Min: 1,
				Max: 1,
				Change: []*Schedule{
					{
						Min: 2,
						Max: 2,
						Length: &TimePeriod{
							Time: &TimePeriod_Duration{
								Duration: "2h",
							},
						},
						Start: &TimeOfDay{
							Day:  dayofweek.DayOfWeek_SUNDAY,
							Time: "23:00",
						},
					},
				},
			}
			n, err := a.getAmount(5, now)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, n, should.Equal(2))

			n, err = a.getAmount(5, now.Add(time.Minute*59))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, n, should.Equal(2))

			n, err = a.getAmount(5, now.Add(time.Hour))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, n, should.Equal(1))

			n, err = a.getAmount(5, now.Add(time.Hour*-1))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, n, should.Equal(2))

			n, err = a.getAmount(5, now.Add(time.Minute*-61))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, n, should.Equal(1))
		})

		t.Run("schedules", func(t *testing.T) {
			a := &Amount{
				Min: 1,
				Max: 1,
				Change: []*Schedule{
					{
						Min: 2,
						Max: 2,
						Length: &TimePeriod{
							Time: &TimePeriod_Duration{
								Duration: "2h",
							},
						},
						Start: &TimeOfDay{
							Day:  dayofweek.DayOfWeek_SUNDAY,
							Time: "23:00",
						},
					},
					{
						Min: 3,
						Max: 3,
						Length: &TimePeriod{
							Time: &TimePeriod_Duration{
								Duration: "1m",
							},
						},
						Start: &TimeOfDay{
							Day:  dayofweek.DayOfWeek_MONDAY,
							Time: "1:00",
						},
					},
				},
			}
			n, err := a.getAmount(5, now)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, n, should.Equal(2))

			n, err = a.getAmount(5, now.Add(time.Minute*59))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, n, should.Equal(2))

			n, err = a.getAmount(5, now.Add(time.Hour))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, n, should.Equal(3))

			n, err = a.getAmount(5, now.Add(time.Minute*61))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, n, should.Equal(1))
		})
	})

	t.Run("Validate", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			cases := []struct {
				name   string
				amount *Amount
				errs   []string
			}{
				{
					name: "min",
					amount: &Amount{
						Min: -1,
					},
					errs: []string{"minimum amount must be non-negative"},
				},
				{
					name: "max",
					amount: &Amount{
						Max: -1,
					},
					errs: []string{"maximum amount must be non-negative"},
				},
				{
					name: "min > max",
					amount: &Amount{
						Min: 2,
						Max: 1,
					},
					errs: []string{"minimum amount must not exceed maximum amount"},
				},
				{
					name: "schedule/empty",
					amount: &Amount{
						Change: []*Schedule{
							{},
						},
					},
					errs: []string{
						"duration or seconds is required",
						"time must match regex",
					},
				},
				{
					name: "schedule/conflict/same day",
					amount: &Amount{
						Change: []*Schedule{
							{
								Length: &TimePeriod{
									Time: &TimePeriod_Duration{
										Duration: "2h",
									},
								},
								Start: &TimeOfDay{
									Day:  dayofweek.DayOfWeek_WEDNESDAY,
									Time: "1:00",
								},
							},
							{
								Start: &TimeOfDay{
									Day:  dayofweek.DayOfWeek_WEDNESDAY,
									Time: "2:59",
								},
							},
						},
					},
					errs: []string{"start time is before"},
				},
				{
					name: "schedule/conflict/different day",
					amount: &Amount{
						Change: []*Schedule{
							{
								Length: &TimePeriod{
									Time: &TimePeriod_Duration{
										Duration: "48h",
									},
								},
								Start: &TimeOfDay{
									Day:  dayofweek.DayOfWeek_WEDNESDAY,
									Time: "1:00",
								},
							},
							{
								Start: &TimeOfDay{
									Day:  dayofweek.DayOfWeek_THURSDAY,
									Time: "1:00",
								},
							},
						},
					},
					errs: []string{"start time is before"},
				},
				{
					name: "schedule/conflict/different week",
					amount: &Amount{
						Change: []*Schedule{
							{
								Length: &TimePeriod{
									Time: &TimePeriod_Duration{
										Duration: "6d",
									},
								},
								Start: &TimeOfDay{
									Day:  dayofweek.DayOfWeek_TUESDAY,
									Time: "1:00",
								},
							},
							{
								Start: &TimeOfDay{
									Day:  dayofweek.DayOfWeek_MONDAY,
									Time: "0:59",
								},
							},
						},
					},
					errs: []string{"start time is before"},
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					tc.amount.Validate(c)
					errs := c.Finalize().(*validation.Error).Errors
					for _, expected := range tc.errs {
						assert.Loosely(t, errs, should.UnwrapToErrStringLike(expected))
					}
				})
			}
		})

		t.Run("valid", func(t *testing.T) {
			cases := []struct {
				name   string
				amount *Amount
			}{
				{
					name:   "empty",
					amount: &Amount{},
				},
				{
					name: "non-empty",
					amount: &Amount{
						Min: 1,
						Max: 1,
					},
				},
				{
					name: "schedule/empty",
					amount: &Amount{
						Change: []*Schedule{},
					},
				},
				{
					name: "schedule/same day",
					amount: &Amount{
						Change: []*Schedule{
							{
								Length: &TimePeriod{
									Time: &TimePeriod_Duration{
										Duration: "2h",
									},
								},
								Start: &TimeOfDay{
									Day:  dayofweek.DayOfWeek_WEDNESDAY,
									Time: "1:00",
								},
							},
							{
								Length: &TimePeriod{
									Time: &TimePeriod_Duration{
										Duration: "2h",
									},
								},
								Start: &TimeOfDay{
									Day:  dayofweek.DayOfWeek_WEDNESDAY,
									Time: "3:00",
								},
							},
						},
					},
				},
				{
					name: "schedule/different day",
					amount: &Amount{
						Change: []*Schedule{
							{
								Length: &TimePeriod{
									Time: &TimePeriod_Duration{
										Duration: "48h",
									},
								},
								Start: &TimeOfDay{
									Day:  dayofweek.DayOfWeek_WEDNESDAY,
									Time: "1:00",
								},
							},
							{
								Length: &TimePeriod{
									Time: &TimePeriod_Duration{
										Duration: "48h",
									},
								},
								Start: &TimeOfDay{
									Day:  dayofweek.DayOfWeek_FRIDAY,
									Time: "1:00",
								},
							},
						},
					},
				},
				{
					name: "schedule/different week",
					amount: &Amount{
						Change: []*Schedule{
							{
								Length: &TimePeriod{
									Time: &TimePeriod_Duration{
										Duration: "6d",
									},
								},
								Start: &TimeOfDay{
									Day:      dayofweek.DayOfWeek_TUESDAY,
									Location: "America/Los_Angeles",
									Time:     "1:00",
								},
							},
							{
								Length: &TimePeriod{
									Time: &TimePeriod_Duration{
										Duration: "2h",
									},
								},
								Start: &TimeOfDay{
									Day:      dayofweek.DayOfWeek_MONDAY,
									Location: "America/Los_Angeles",
									Time:     "1:00",
								},
							},
						},
					},
				},
				{
					name: "schedule/different location",
					amount: &Amount{
						Change: []*Schedule{
							{
								Length: &TimePeriod{
									Time: &TimePeriod_Duration{
										Duration: "1h",
									},
								},
								Start: &TimeOfDay{
									Day:      dayofweek.DayOfWeek_MONDAY,
									Location: "America/Los_Angeles",
									Time:     "23:00",
								},
							},
							{
								Length: &TimePeriod{
									Time: &TimePeriod_Duration{
										Duration: "6h",
									},
								},
								Start: &TimeOfDay{
									Day:  dayofweek.DayOfWeek_TUESDAY,
									Time: "1:00",
								},
							},
						},
					},
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					tc.amount.Validate(c)
					assert.Loosely(t, c.Finalize(), should.BeNil)
				})
			}
		})
	})
}
