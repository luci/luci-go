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

package datastore_test

import (
	"context"
	"testing"

	"go.chromium.org/luci/common/logging/memlogger"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
)

type Foo struct {
	_kind string `gae:"$kind,Foo"`
	ID    int64  `gae:"$id"`

	MultiVals []string `gae:"multi_vals"`
	SingleVal string   `gae:"single_val"`
	Status    bool     `gae:"status"`
}

func TestRunMulti(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, []*Foo) {
		t.Helper()
		ctx := memory.Use(context.Background())
		ctx = memlogger.Use(ctx)
		datastore.GetTestable(ctx).AutoIndex(true)
		datastore.GetTestable(ctx).Consistent(true)

		foos := []*Foo{
			{
				ID:        1,
				MultiVals: []string{"m1", "m2"},
				SingleVal: "s1",
				Status:    true,
			},
			{
				ID:        2,
				MultiVals: []string{"m2", "m3"},
				SingleVal: "s1",
				Status:    false,
			},
			{
				ID:        3,
				MultiVals: []string{"m3", "m4"},
				SingleVal: "s2",
				Status:    true,
			},
			{
				ID:        4,
				MultiVals: []string{"m4", "m5"},
				SingleVal: "s2",
				Status:    false,
			},
		}

		assert.Loosely(t, datastore.Put(ctx, foos), should.BeNil)
		return ctx, foos
	}

	t.Run("ok", func(t *testing.T) {
		t.Run("default ordering", func(t *testing.T) {
			ctx, foos := setup(t)
			queries := []*datastore.Query{
				datastore.NewQuery("Foo").Gte("__key__", datastore.KeyForObj(ctx, &Foo{ID: 1})),
			}
			res, err := datastore.RunMultiQuery[*Foo](ctx, queries).AsSlice()
			assert.NoErr(t, err)
			assert.Loosely(t, res, should.Resemble(foos))
		})

		t.Run("querying key only", func(t *testing.T) {
			ctx, foos := setup(t)
			queries := []*datastore.Query{
				datastore.NewQuery("Foo").Eq("multi_vals", "m2"),
				datastore.NewQuery("Foo").Eq("multi_vals", "m3"),
			}
			keys, err := datastore.RunMultiQuery[*datastore.Key](ctx, queries).AsSlice()
			assert.NoErr(t, err)
			assert.Loosely(t, keys, should.Resemble([]*datastore.Key{
				datastore.KeyForObj(ctx, foos[0]),
				datastore.KeyForObj(ctx, foos[1]),
				datastore.KeyForObj(ctx, foos[2]),
			}))
		})

		t.Run("querying key only with extra order columns", func(t *testing.T) {
			ctx, foos := setup(t)
			// We need to convert these queries under the hood into projection
			// queries in order to properly generate the internal sort order key.
			//
			// If we just convert to keys-only, then we won't have ANY propertymap
			// content to calculate our sort keys.
			queries := []*datastore.Query{
				datastore.NewQuery("Foo").Eq("multi_vals", "m2").Order("-single_val", "status"),
				datastore.NewQuery("Foo").Eq("multi_vals", "m3").Order("-single_val", "status"),
			}
			keys, err := datastore.RunMultiQuery[*datastore.Key](ctx, queries).AsSlice()
			assert.NoErr(t, err)
			assert.Loosely(t, keys, should.Resemble([]*datastore.Key{
				datastore.KeyForObj(ctx, foos[2]),
				datastore.KeyForObj(ctx, foos[1]),
				datastore.KeyForObj(ctx, foos[0]),
			}))

			// Also works when the query already projects a subset of the order columns.
			queries = []*datastore.Query{
				datastore.NewQuery("Foo").Eq("multi_vals", "m2").Project("status").Order("-single_val"),
				datastore.NewQuery("Foo").Eq("multi_vals", "m3").Project("status").Order("-single_val"),
			}
			keys, err = datastore.RunMultiQuery[*datastore.Key](ctx, queries).AsSlice()
			assert.NoErr(t, err)
			assert.Loosely(t, keys, should.Resemble([]*datastore.Key{
				datastore.KeyForObj(ctx, foos[2]),
				datastore.KeyForObj(ctx, foos[1]),
				datastore.KeyForObj(ctx, foos[0]),
			}))
		})

		t.Run("overlapped results with non-default orders", func(t *testing.T) {
			ctx, foos := setup(t)
			queries := []*datastore.Query{
				datastore.NewQuery("Foo").Eq("multi_vals", "m2").Order("-single_val", "status"),
				datastore.NewQuery("Foo").Eq("multi_vals", "m3").Order("-single_val", "status"),
			}
			res, err := datastore.RunMultiQuery[*Foo](ctx, queries).AsSlice()
			assert.NoErr(t, err)
			assert.Loosely(t, res, should.Resemble([]*Foo{foos[2], foos[1], foos[0]}))
		})

		t.Run("multi-valued property orders", func(t *testing.T) {
			ctx, foos := setup(t)
			datastore.GetTestable(ctx).AutoIndex(true)

			ascQueries := []*datastore.Query{
				datastore.NewQuery("Foo").Eq("single_val", "s1").Order("multi_vals"),
				datastore.NewQuery("Foo").Eq("single_val", "s2").Order("multi_vals"),
			}
			resAsc, err := datastore.RunQuery[*Foo](ctx, ascQueries...).AsSlice()
			assert.NoErr(t, err)
			assert.Loosely(t, resAsc, should.Resemble([]*Foo{foos[0], foos[1], foos[2], foos[3]}))

			descQueries := []*datastore.Query{
				datastore.NewQuery("Foo").Eq("single_val", "s1").Order("-multi_vals"),
				datastore.NewQuery("Foo").Eq("single_val", "s2").Order("-multi_vals"),
			}
			resDesc, err := datastore.RunQuery[*Foo](ctx, descQueries...).AsSlice()
			assert.NoErr(t, err)
			assert.Loosely(t, resDesc, should.Resemble([]*Foo{foos[3], foos[2], foos[1], foos[0]}))
		})

		t.Run("break in loop", func(t *testing.T) {
			ctx, foos := setup(t)
			queries := []*datastore.Query{
				datastore.NewQuery("Foo").Eq("multi_vals", "m2"),
				datastore.NewQuery("Foo").Eq("multi_vals", "m3"),
			}
			var res []*Foo
			for foo, err := range datastore.RunMultiQuery[*Foo](ctx, queries).Results {
				assert.NoErr(t, err)
				res = append(res, foo)
				if len(res) == 2 {
					break
				}
			}
			assert.Loosely(t, res, should.Resemble([]*Foo{foos[0], foos[1]}))
		})

		t.Run("not found", func(t *testing.T) {
			ctx, _ := setup(t)
			queries := []*datastore.Query{
				datastore.NewQuery("Foo").Eq("single_val", "non-existent"),
			}
			res, err := datastore.RunMultiQuery[*Foo](ctx, queries).AsSlice()
			assert.NoErr(t, err)
			assert.Loosely(t, res, should.BeNil)
		})

		t.Run("with Cursor", func(t *testing.T) {
			ctx, foos := setup(t)
			queries := []*datastore.Query{
				datastore.NewQuery("Foo").Eq("single_val", "s1"),
				datastore.NewQuery("Foo").Eq("single_val", "s2"),
			}
			var cur datastore.Cursor
			var err error
			var fooses []*Foo
			it := datastore.RunMultiQuery[*Foo](ctx, queries)
			for foo, err := range it.Results {
				assert.NoErr(t, err)
				fooses = append(fooses, foo)
				if len(fooses) == 1 {
					cur, err = it.Cursor()
					assert.NoErr(t, err)
					break
				}
			}
			assert.Loosely(t, fooses, should.NotBeNil)
			assert.Loosely(t, fooses, should.Resemble([]*Foo{foos[0]}))
			// Apply the cursor to the queries
			queries, err = datastore.ApplyCursors(ctx, queries, cur)
			assert.NoErr(t, err)
			assert.Loosely(t, queries, should.NotBeNil)
			it = datastore.RunMultiQuery[*Foo](ctx, queries)
			for foo, err := range it.Results {
				assert.NoErr(t, err)
				fooses = append(fooses, foo)
				if len(fooses) == 3 {
					cur, err = it.Cursor()
					assert.NoErr(t, err)
					break
				}
			}
			assert.Loosely(t, fooses, should.NotBeNil)
			assert.Loosely(t, fooses, should.Resemble([]*Foo{foos[0], foos[1], foos[2]}))
			// Apply the cursor to the queries
			queries, err = datastore.ApplyCursors(ctx, queries, cur)
			assert.NoErr(t, err)
			assert.Loosely(t, queries, should.NotBeNil)
			for foo, err := range datastore.RunMultiQuery[*Foo](ctx, queries).Results {
				assert.NoErr(t, err)
				fooses = append(fooses, foo)
			}
			assert.Loosely(t, fooses, should.NotBeNil)
			assert.Loosely(t, fooses, should.Resemble([]*Foo{foos[0], foos[1], foos[2], foos[3]}))
		})

		t.Run("with Cursor, repeat entities", func(t *testing.T) {
			ctx, foos := setup(t)
			queries := []*datastore.Query{
				datastore.NewQuery("Foo").Eq("multi_vals", "m2"),
				datastore.NewQuery("Foo").Eq("multi_vals", "m3"),
				datastore.NewQuery("Foo").Eq("multi_vals", "m4"),
			}
			var cur datastore.Cursor
			var err error
			var fooses []*Foo
			it := datastore.RunMultiQuery[*Foo](ctx, queries)
			for foo, err := range it.Results {
				assert.NoErr(t, err)
				fooses = append(fooses, foo)
				if len(fooses) == 2 {
					cur, err = it.Cursor()
					assert.NoErr(t, err)
					break
				}
			}
			assert.Loosely(t, fooses, should.NotBeNil)
			assert.Loosely(t, fooses, should.Resemble([]*Foo{foos[0], foos[1]}))
			// Apply the cursor to the queries
			queries, err = datastore.ApplyCursors(ctx, queries, cur)
			assert.NoErr(t, err)
			assert.Loosely(t, queries, should.NotBeNil)
			for foo, err := range datastore.RunMultiQuery[*Foo](ctx, queries).Results {
				assert.NoErr(t, err)
				fooses = append(fooses, foo)
			}
			assert.Loosely(t, fooses, should.NotBeNil)
			// Multi-queries return only the unique entities for that run. If there
			// q1 and q2 are in q, which is a slice of query, and if x is a valid
			// response to both, then if the iterator yields one of the x and then
			// stops and retrieves the cursor it is possible to repeat the same
			// set of queries with the cursor applied and get x again.
			//
			// This happens because RunMulti doesn't have any knowledge of the
			// previous call and it doesn't see that x has already been returned in
			// a previous run.
			assert.Loosely(t, fooses, should.Resemble([]*Foo{foos[0], foos[1], foos[1], foos[2], foos[3]}))
		})
	})

	t.Run("bad", func(t *testing.T) {
		t.Run("Queries with more than one kind", func(t *testing.T) {
			ctx, _ := setup(t)
			queries := []*datastore.Query{
				datastore.NewQuery("Foo"),
				datastore.NewQuery("Foo1"),
			}

			for _, err := range datastore.RunMultiQuery[*Foo](ctx, queries).Results {
				assert.Loosely(t, err, should.ErrLike("should query the same kind"))
			}
		})

		t.Run("Queries with different order", func(t *testing.T) {
			ctx, _ := setup(t)
			queries := []*datastore.Query{
				datastore.NewQuery("Foo").Order("field1"),
				datastore.NewQuery("Foo").Order("-field1"),
			}

			for _, err := range datastore.RunMultiQuery[*Foo](ctx, queries).Results {
				assert.Loosely(t, err, should.ErrLike("should use the same order"))
			}
		})
	})

	t.Run("context cancelation", func(t *testing.T) {
		ctx, _ := setup(t)
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()

		queries := []*datastore.Query{
			datastore.NewQuery("Foo").Eq("multi_vals", "m2"),
			datastore.NewQuery("Foo").Eq("multi_vals", "m3"),
		}

		var gotErr error
		for _, err := range datastore.RunMultiQuery[*datastore.Key](ctx, queries).Results {
			if err != nil {
				gotErr = err
				break
			}
			cancel()
			<-ctx.Done()
		}
		assert.Loosely(t, gotErr, should.Equal(context.Canceled))
	})
}
