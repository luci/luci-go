// Copyright 2018 The LUCI Authors.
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

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/config/validation"
)

func TestValidateConfigs(t *testing.T) {
	t.Parallel()

	t.Run("empty", func(t *testing.T) {
		c := &validation.Context{Context: context.Background()}
		cfgs := &Configs{}
		cfgs.Validate(c, true)
		assert.Loosely(t, c.Finalize(), should.BeNil)
	})

	t.Run("prefixes", func(t *testing.T) {
		t.Run("missing", func(t *testing.T) {
			c := &validation.Context{Context: context.Background()}
			cfgs := &Configs{
				Vms: []*Config{
					{},
				},
			}
			cfgs.Validate(c, true)
			errs := c.Finalize().(*validation.Error).Errors
			assert.Loosely(t, errs, should.UnwrapToErrStringLike("prefix is required"))
		})

		t.Run("duplicate", func(t *testing.T) {
			c := &validation.Context{Context: context.Background()}
			cfgs := &Configs{
				Vms: []*Config{
					{
						Prefix: "duplicated",
					},
					{
						Prefix: "unique",
					},
					{
						Prefix: "duplicated",
					},
				},
			}
			cfgs.Validate(c, true)
			errs := c.Finalize().(*validation.Error).Errors
			assert.Loosely(t, errs, should.UnwrapToErrStringLike("is a prefix of"))
		})
	})
}
