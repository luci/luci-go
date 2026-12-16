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

package cron

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"go.chromium.org/luci/common/logging/gologger"
	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/common/tsmon"
	"go.chromium.org/luci/common/tsmon/distribution"
	"go.chromium.org/luci/common/tsmon/store"
	"go.chromium.org/luci/common/tsmon/target"
	"go.chromium.org/luci/common/tsmon/types"

	"go.chromium.org/luci/server/router"
)

func TestDispatcher(t *testing.T) {
	t.Parallel()

	type fixture struct {
		d          *Dispatcher
		call       func(path string) int
		metric     func(m types.Metric, fieldVals ...any) any
		metricDist func(m types.Metric, fieldVals ...any) int64
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()
		ctx := context.Background()
		ctx = gologger.StdConfig.Use(ctx)
		ctx, _, _ = tsmon.WithFakes(ctx)
		tsmon.GetState(ctx).SetStore(store.NewInMemory(&target.Task{}))

		metric := func(m types.Metric, fieldVals ...any) any {
			return tsmon.GetState(ctx).Store().Get(ctx, m, fieldVals)
		}

		metricDist := func(m types.Metric, fieldVals ...any) (count int64) {
			t.Helper()
			val := metric(m, fieldVals...)
			if val != nil {
				assert.Loosely(t, val, should.HaveType[*distribution.Distribution])
				count = val.(*distribution.Distribution).Count()
			}
			return
		}

		d := &Dispatcher{DisableAuth: true}

		srv := router.New()
		d.InstallCronRoutes(srv, "/crons")

		call := func(path string) int {
			req := httptest.NewRequest("GET", path, nil).WithContext(ctx)
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			return rec.Result().StatusCode
		}

		return &fixture{
			d:          d,
			call:       call,
			metric:     metric,
			metricDist: metricDist,
		}
	}

	t.Run("Handler IDs", func(t *testing.T) {
		f := setup(t)
		f.d.RegisterHandler("h1", func(ctx context.Context) error { return nil })
		f.d.RegisterHandler("h2", func(ctx context.Context) error { return nil })
		assert.Loosely(t, f.d.handlerIDs(), should.Match([]string{"h1", "h2"}))
	})

	t.Run("Works", func(t *testing.T) {
		f := setup(t)
		called := false
		f.d.RegisterHandler("ok", func(ctx context.Context) error {
			called = true
			return nil
		})
		assert.Loosely(t, f.call("/crons/ok"), should.Equal(200))
		assert.Loosely(t, called, should.BeTrue)
		assert.Loosely(t, f.metric(callsCounter, "ok", "OK"), should.Equal(1))
		assert.Loosely(t, f.metricDist(callsDurationMS, "ok", "OK"), should.Equal(1))
	})

	t.Run("Fatal error", func(t *testing.T) {
		f := setup(t)
		f.d.RegisterHandler("boom", func(ctx context.Context) error {
			return errors.New("boom")
		})
		assert.Loosely(t, f.call("/crons/boom"), should.Equal(202))
		assert.Loosely(t, f.metric(callsCounter, "boom", "fatal"), should.Equal(1))
		assert.Loosely(t, f.metricDist(callsDurationMS, "boom", "fatal"), should.Equal(1))
	})

	t.Run("Transient error", func(t *testing.T) {
		f := setup(t)
		f.d.RegisterHandler("smaller-boom", func(ctx context.Context) error {
			return transient.Tag.Apply(errors.New("smaller boom"))
		})
		assert.Loosely(t, f.call("/crons/smaller-boom"), should.Equal(500))
		assert.Loosely(t, f.metric(callsCounter, "smaller-boom", "transient"), should.Equal(1))
		assert.Loosely(t, f.metricDist(callsDurationMS, "smaller-boom", "transient"), should.Equal(1))
	})

	t.Run("Unknown handler", func(t *testing.T) {
		f := setup(t)
		assert.Loosely(t, f.call("/crons/blerbplerp"), should.Equal(202))
		assert.Loosely(t, f.metric(callsCounter, "<unknown>", "no_handler"), should.Equal(1))
	})

	t.Run("Panic", func(t *testing.T) {
		f := setup(t)
		f.d.RegisterHandler("panic", func(ctx context.Context) error {
			panic("boom")
		})
		assert.Loosely(t, func() { f.call("/crons/panic") }, should.Panic)
		assert.Loosely(t, f.metric(callsCounter, "panic", "panic"), should.Equal(1))
		assert.Loosely(t, f.metricDist(callsDurationMS, "panic", "panic"), should.Equal(1))
	})
}
