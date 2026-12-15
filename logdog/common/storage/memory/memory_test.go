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

package memory

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/logdog/common/storage"
	"go.chromium.org/luci/logdog/common/types"
)

func numRec(v types.MessageIndex) *rec {
	buf := bytes.Buffer{}
	binary.Write(&buf, binary.BigEndian, v)
	return &rec{
		index: v,
		data:  buf.Bytes(),
	}
}

func mustGetIndex(e *storage.Entry) types.MessageIndex {
	idx, err := e.GetStreamIndex()
	if err != nil {
		panic(err)
	}
	return idx
}

func TestBigTable(t *testing.T) {
	t.Parallel()

	const project = "test-project"
	const path = types.StreamPath("testing/+/foo/bar")

	type memFixture struct {
		c        context.Context
		st       *Storage
		recs     []*rec
		getRecs  []*rec
		getAllCB func(*storage.Entry) bool
	}

	setup := func(t *testing.T) *memFixture {
		t.Helper()
		c := context.TODO()

		st := &Storage{}
		t.Cleanup(func() { st.Close() })

		var indices []types.MessageIndex
		putRange := func(start types.MessageIndex, count int) error {
			req := storage.PutRequest{
				Project: project,
				Path:    path,
				Index:   start,
			}
			for i := range count {
				index := start + types.MessageIndex(i)
				req.Values = append(req.Values, numRec(index).data)
				indices = append(indices, index)
			}
			return st.Put(c, req)
		}

		assert.Loosely(t, putRange(0, 6), should.BeNil)
		assert.Loosely(t, putRange(7, 2), should.BeNil)
		assert.Loosely(t, putRange(10, 1), should.BeNil)

		// Forward-indexed records.
		recs := make([]*rec, len(indices))
		for i, idx := range indices {
			recs[i] = numRec(idx)
		}

		fx := &memFixture{
			c:    c,
			st:   st,
			recs: recs,
		}
		fx.getAllCB = func(e *storage.Entry) bool {
			fx.getRecs = append(fx.getRecs, &rec{
				index: mustGetIndex(e),
				data:  e.D,
			})
			return true
		}
		return fx
	}

	t.Run(`Put()`, func(t *testing.T) {
		t.Run(`Will return ErrExists when putting an existing entry.`, func(t *testing.T) {
			fx := setup(t)
			req := storage.PutRequest{
				Project: project,
				Path:    path,
				Values:  [][]byte{[]byte("ohai")},
			}

			assert.Loosely(t, fx.st.Put(fx.c, req), should.Equal(storage.ErrExists))
		})

		t.Run(`Will return an error if one is set.`, func(t *testing.T) {
			fx := setup(t)
			fx.st.SetErr(errors.New("test error"))

			req := storage.PutRequest{
				Project: project,
				Path:    path,
				Index:   1337,
			}
			assert.Loosely(t, fx.st.Put(fx.c, req), should.ErrLike("test error"))
		})
	})

	t.Run(`Get()`, func(t *testing.T) {
		t.Run(`Can retrieve all of the records correctly.`, func(t *testing.T) {
			fx := setup(t)
			req := storage.GetRequest{
				Project: project,
				Path:    path,
			}
			assert.Loosely(t, fx.st.Get(fx.c, req, fx.getAllCB), should.BeNil)
			assert.Loosely(t, fx.getRecs, should.Resemble(fx.recs))
		})

		t.Run(`Will adhere to GetRequest limit.`, func(t *testing.T) {
			fx := setup(t)
			req := storage.GetRequest{
				Project: project,
				Path:    path,
				Limit:   4,
			}

			assert.Loosely(t, fx.st.Get(fx.c, req, fx.getAllCB), should.BeNil)
			assert.Loosely(t, fx.getRecs, should.Resemble(fx.recs[:4]))
		})

		t.Run(`Will adhere to hard limit.`, func(t *testing.T) {
			fx := setup(t)
			fx.st.MaxGetCount = 3
			req := storage.GetRequest{
				Project: project,
				Path:    path,
				Limit:   4,
			}

			assert.Loosely(t, fx.st.Get(fx.c, req, fx.getAllCB), should.BeNil)
			assert.Loosely(t, fx.getRecs, should.Resemble(fx.recs[:3]))
		})

		t.Run(`Will stop iterating if callback returns false.`, func(t *testing.T) {
			fx := setup(t)
			req := storage.GetRequest{
				Project: project,
				Path:    path,
			}
			count := 0
			err := fx.st.Get(fx.c, req, func(*storage.Entry) bool {
				count++
				return false
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, count, should.Equal(1))
		})

		t.Run(`Will fail to retrieve records if the project doesn't exist.`, func(t *testing.T) {
			fx := setup(t)
			req := storage.GetRequest{
				Project: "project-does-not-exist",
				Path:    path,
			}

			assert.Loosely(t, fx.st.Get(fx.c, req, fx.getAllCB), should.Equal(storage.ErrDoesNotExist))
		})

		t.Run(`Will fail to retrieve records if the path doesn't exist.`, func(t *testing.T) {
			fx := setup(t)
			req := storage.GetRequest{
				Project: project,
				Path:    "testing/+/does/not/exist",
			}

			assert.Loosely(t, fx.st.Get(fx.c, req, fx.getAllCB), should.Equal(storage.ErrDoesNotExist))
		})

		t.Run(`Will return an error if one is set.`, func(t *testing.T) {
			fx := setup(t)
			fx.st.SetErr(errors.New("test error"))
			req := storage.GetRequest{
				Project: project,
				Path:    path,
			}

			assert.Loosely(t, fx.st.Get(fx.c, req, nil), should.ErrLike("test error"))
		})
	})

	t.Run(`Tail()`, func(t *testing.T) {
		t.Run(`Can retrieve the tail record, 10.`, func(t *testing.T) {
			fx := setup(t)
			e, err := fx.st.Tail(fx.c, project, path)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, e.D, should.Resemble(numRec(10).data))
			assert.Loosely(t, mustGetIndex(e), should.Equal(10))
		})

		t.Run(`Will fail to retrieve records if the project doesn't exist.`, func(t *testing.T) {
			fx := setup(t)
			_, err := fx.st.Tail(fx.c, "project-does-not-exist", path)
			assert.Loosely(t, err, should.Equal(storage.ErrDoesNotExist))
		})

		t.Run(`Will fail to retrieve records if the path doesn't exist.`, func(t *testing.T) {
			fx := setup(t)
			_, err := fx.st.Tail(fx.c, project, "testing/+/does/not/exist")
			assert.Loosely(t, err, should.Equal(storage.ErrDoesNotExist))
		})

		t.Run(`Will return an error if one is set.`, func(t *testing.T) {
			fx := setup(t)
			fx.st.SetErr(errors.New("test error"))
			_, err := fx.st.Tail(fx.c, "", "")
			assert.Loosely(t, err, should.ErrLike("test error"))
		})
	})
}
