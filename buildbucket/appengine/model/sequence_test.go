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

package model

import (
	"context"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
)

func TestSequence(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) context.Context {
		t.Helper()
		ctx := memory.Use(context.Background())
		datastore.GetTestable(ctx).AutoIndex(true)
		datastore.GetTestable(ctx).Consistent(true)
		return ctx
	}

	t.Run("not found", func(t *testing.T) {
		cases := []struct {
			name   string
			n      int
			first  int32
			second int32
		}{
			{name: "zero", n: 0, first: 1, second: 1},
			{name: "one", n: 1, first: 1, second: 2},
			{name: "many", n: 10, first: 1, second: 11},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ctx := setup(t)
				seq, err := GenerateSequenceNumbers(ctx, "seq", tc.n)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, seq, should.Equal(tc.first))

				seq, err = GenerateSequenceNumbers(ctx, "seq", tc.n)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, seq, should.Equal(tc.second))
			})
		}
	})

	t.Run("found", func(t *testing.T) {
		cases := []struct {
			name   string
			n      int
			first  int32
			second int32
		}{
			{name: "zero", n: 0, first: 2, second: 2},
			{name: "one", n: 1, first: 2, second: 3},
			{name: "many", n: 10, first: 2, second: 12},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				ctx := setup(t)
				assert.Loosely(t, datastore.Put(ctx, &NumberSequence{
					ID:   "seq",
					Next: 2,
				}), should.BeNil)

				seq, err := GenerateSequenceNumbers(ctx, "seq", tc.n)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, seq, should.Equal(tc.first))

				seq, err = GenerateSequenceNumbers(ctx, "seq", tc.n)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, seq, should.Equal(tc.second))
			})
		}
	})
}
