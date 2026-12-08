// Copyright 2015 The LUCI Authors.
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

package meta

import (
	"context"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/gae/impl/memory"
	ds "go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/gae/service/info"
)

func TestNamespaces(t *testing.T) {
	t.Parallel()

	// Call to add a datastore entry under the supplied namespace.
	addNamespace := func(ctx context.Context, ns string) context.Context {
		if ns != "" {
			ctx = info.MustNamespace(ctx, ns)
		}

		err := ds.Raw(ctx).PutMulti(
			[]*ds.Key{
				ds.NewKey(ctx, "Warblegarble", "", 1, nil),
			},
			[]ds.PropertyMap{
				make(ds.PropertyMap),
			},
			func(int, *ds.Key, error) {})
		if err != nil {
			panic(err)
		}

		ds.GetTestable(ctx).CatchupIndexes()
		return ctx
	}

	t.Run(`A datastore with no namespaces returns {}.`, func(t *testing.T) {
		ctx := memory.Use(context.Background())
		var coll []string
		for ns, err := range Namespaces(ctx) {
			assert.NoErr(t, err)
			coll = append(coll, ns)
		}
		assert.Loosely(t, coll, should.BeNil)
	})

	t.Run(`With namespaces {<default>, foo, bar, baz-a, baz-b}`, func(t *testing.T) {
		setup := func() context.Context {
			ctx := memory.Use(context.Background())
			ctx = addNamespace(ctx, "")
			ctx = addNamespace(ctx, "foo")
			ctx = addNamespace(ctx, "bar")
			ctx = addNamespace(ctx, "baz-a")
			ctx = addNamespace(ctx, "baz-b")
			return ctx
		}

		t.Run(`Can collect all namespaces.`, func(t *testing.T) {
			ctx := setup()
			var coll []string
			for ns, err := range Namespaces(ctx) {
				assert.NoErr(t, err)
				coll = append(coll, ns)
			}
			assert.Loosely(t, coll, should.Match([]string{"", "bar", "baz-a", "baz-b", "foo"}))
		})

		t.Run(`Can get namespaces with prefix "baz-".`, func(t *testing.T) {
			ctx := setup()
			var coll []string
			for ns, err := range NamespacesWithPrefix(ctx, "baz-") {
				assert.NoErr(t, err)
				coll = append(coll, ns)
			}
			assert.Loosely(t, coll, should.Match([]string{"baz-a", "baz-b"}))
		})
	})
}
