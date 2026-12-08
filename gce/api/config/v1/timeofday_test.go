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

func TestTimeOfDay(t *testing.T) {
	t.Parallel()

	t.Run("toTime", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			t.Run("location", func(t *testing.T) {
				tod := &TimeOfDay{
					Location: "location",
					Time:     "1:23",
				}
				_, err := tod.toTime()
				assert.Loosely(t, err, should.ErrLike("invalid location"))
			})

			t.Run("time", func(t *testing.T) {
				t.Run("mismatch", func(t *testing.T) {
					tod := &TimeOfDay{
						Time: "1/1/1970",
					}
					_, err := tod.toTime()
					assert.Loosely(t, err, should.ErrLike("time must match regex"))
				})

				t.Run("overflow", func(t *testing.T) {
					t.Run("hour", func(t *testing.T) {
						tod := &TimeOfDay{
							Time: "24:00",
						}
						_, err := tod.toTime()
						assert.Loosely(t, err, should.ErrLike("time must not exceed"))
					})

					t.Run("minute", func(t *testing.T) {
						tod := &TimeOfDay{
							Time: "00:60",
						}
						_, err := tod.toTime()
						assert.Loosely(t, err, should.ErrLike("time must not exceed"))
					})
				})
			})
		})

		t.Run("valid", func(t *testing.T) {
			t.Run("location", func(t *testing.T) {
				t.Run("implicit", func(t *testing.T) {
					tod := &TimeOfDay{
						Time: "1:23",
					}
					rel, err := tod.toTime()
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, rel.Location(), should.Equal(time.UTC))
				})

				t.Run("explicit", func(t *testing.T) {
					tod := &TimeOfDay{
						Location: "America/Los_Angeles",
						Time:     "1:23",
					}
					rel, err := tod.toTime()
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, rel.Location().String(), should.Equal("America/Los_Angeles"))
				})
			})

			t.Run("time", func(t *testing.T) {
				t.Run("UTC", func(t *testing.T) {
					tod := &TimeOfDay{
						Time: "1:23",
					}
					rel, err := tod.toTime()
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, rel.Hour(), should.Equal(1))
					assert.Loosely(t, rel.Minute(), should.Equal(23))
					assert.Loosely(t, rel.UTC().Hour(), should.Equal(1))
				})

				t.Run("MTV", func(t *testing.T) {
					tod := &TimeOfDay{
						Location: "America/Los_Angeles",
						Time:     "1:23",
					}
					rel, err := tod.toTime()
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, rel.Hour(), should.Equal(1))
					assert.Loosely(t, rel.Minute(), should.Equal(23))
					assert.Loosely(t, rel.UTC().Hour(), should.NotEqual(1))
				})
			})
		})
	})

	t.Run("Validate", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				c := &validation.Context{Context: context.Background()}
				tod := &TimeOfDay{}
				tod.Validate(c)
				errs := c.Finalize().(*validation.Error).Errors
				assert.Loosely(t, errs, should.UnwrapToErrStringLike("time must match regex"))
				assert.Loosely(t, errs, should.UnwrapToErrStringLike("day must be specified"))
			})

			t.Run("day", func(t *testing.T) {
				c := &validation.Context{Context: context.Background()}
				tod := &TimeOfDay{
					Day: dayofweek.DayOfWeek_DAY_OF_WEEK_UNSPECIFIED,
				}
				tod.Validate(c)
				errs := c.Finalize().(*validation.Error).Errors
				assert.Loosely(t, errs, should.ErrLike("day must be specified"))
			})

			t.Run("location", func(t *testing.T) {
				c := &validation.Context{Context: context.Background()}
				tod := &TimeOfDay{
					Location: "location",
				}
				tod.Validate(c)
				errs := c.Finalize().(*validation.Error).Errors
				assert.Loosely(t, errs, should.UnwrapToErrStringLike("invalid location"))
			})
		})

		t.Run("valid", func(t *testing.T) {
			c := &validation.Context{Context: context.Background()}
			tod := &TimeOfDay{
				Day:  dayofweek.DayOfWeek_MONDAY,
				Time: "1:23",
			}
			tod.Validate(c)
			assert.Loosely(t, c.Finalize(), should.BeNil)
		})
	})
}
