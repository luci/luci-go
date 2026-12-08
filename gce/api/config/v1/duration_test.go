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
	"math"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/config/validation"
)

func TestDuration(t *testing.T) {
	t.Parallel()

	t.Run("ToSeconds", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			t.Run("mismatch", func(t *testing.T) {
				d := &TimePeriod_Duration{
					Duration: "1yr",
				}
				_, err := d.ToSeconds()
				assert.Loosely(t, err, should.ErrLike("duration must match regex"))
			})

			t.Run("overflow", func(t *testing.T) {
				d := &TimePeriod_Duration{
					Duration: "9223372036854775808s",
				}
				_, err := d.ToSeconds()
				assert.Loosely(t, err, should.ErrLike("duration must not exceed"))
			})
		})

		t.Run("valid", func(t *testing.T) {
			t.Run("converts", func(t *testing.T) {
				d := &TimePeriod_Duration{
					Duration: "1h",
				}
				n, err := d.ToSeconds()
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, n, should.Equal(3600))
			})

			t.Run("clamps", func(t *testing.T) {
				d := &TimePeriod_Duration{
					Duration: "9223372036854775807mo",
				}
				n, err := d.ToSeconds()
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, n, should.Equal(int64(math.MaxInt64)))
			})
		})
	})

	t.Run("Validate", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				c := &validation.Context{Context: context.Background()}
				d := &TimePeriod_Duration{}
				d.Validate(c)
				errs := c.Finalize().(*validation.Error).Errors
				assert.Loosely(t, errs, should.ErrLike("duration must match regex"))
			})

			t.Run("invalid", func(t *testing.T) {
				c := &validation.Context{Context: context.Background()}
				d := &TimePeriod_Duration{
					Duration: "1yr",
				}
				d.Validate(c)
				errs := c.Finalize().(*validation.Error).Errors
				assert.Loosely(t, errs, should.ErrLike("duration must match regex"))
			})
		})

		t.Run("valid", func(t *testing.T) {
			c := &validation.Context{Context: context.Background()}
			d := &TimePeriod_Duration{
				Duration: "1h",
			}
			d.Validate(c)
			assert.Loosely(t, c.Finalize(), should.BeNil)
		})
	})
}
