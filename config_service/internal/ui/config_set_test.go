// Copyright 2026 The LUCI Authors.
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

package ui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/julienschmidt/httprouter"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/server"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/router"
	"go.chromium.org/luci/server/secrets"
	"go.chromium.org/luci/server/secrets/testsecrets"
	"go.chromium.org/luci/server/templates"

	configpb "go.chromium.org/luci/config_service/proto"
)

type fakeConfigsServer struct {
	configpb.UnimplementedConfigsServer
	cs          *configpb.ConfigSet
	reimportReq *configpb.ReimportConfigSetRequest
	reimportErr error
}

func (f *fakeConfigsServer) GetConfigSet(ctx context.Context, req *configpb.GetConfigSetRequest) (*configpb.ConfigSet, error) {
	return f.cs, nil
}

func (f *fakeConfigsServer) ReimportConfigSet(ctx context.Context, req *configpb.ReimportConfigSetRequest) (*configpb.ConfigSet, error) {
	f.reimportReq = req
	if f.reimportErr != nil {
		return nil, f.reimportErr
	}
	return &configpb.ConfigSet{Name: req.GetConfigSet()}, nil
}

func TestConfigSetPagePathQuery(t *testing.T) {
	t.Parallel()

	srv := &fakeConfigsServer{
		cs: &configpb.ConfigSet{
			Name:              "projects/my-proj",
			LastImportAttempt: &configpb.ConfigSet_Attempt{Success: true},
			Revision:          &configpb.ConfigSet_Revision{Timestamp: timestamppb.Now()},
			Configs: []*configpb.Config{
				{Path: "found.cfg", Url: "https://example.com/found.cfg"},
				{Path: "nourl.cfg", Url: ""},
			},
		},
	}

	call := func(t *testing.T, target string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		ctx := auth.WithState(req.Context(), &authtest.FakeState{})
		ctx = secrets.Use(ctx, &testsecrets.Store{})
		ctx = context.WithValue(ctx, &pageStartTimeContextKey, time.Now().UTC())
		ctx = context.WithValue(ctx, &configsServerContextKey, configpb.ConfigsServer(srv))
		ctx = templates.Use(ctx, prepareTemplates(&server.Options{Prod: true}), &templates.Extra{Request: req})
		req = req.WithContext(ctx)

		rec := httptest.NewRecorder()
		err := configSetPage(&router.Context{
			Writer:  rec,
			Request: req,
			Params:  httprouter.Params{{Key: "ConfigSet", Value: "/projects/my-proj"}},
		})
		assert.NoErr(t, err)
		return rec
	}

	t.Run("redirects when path has non-empty URL", func(t *testing.T) {
		t.Parallel()
		rec := call(t, "/config_set/projects/my-proj?path=found.cfg")
		assert.That(t, rec.Code, should.Equal(http.StatusFound))
		assert.That(t, rec.Header().Get("Location"), should.Equal("https://example.com/found.cfg"))
	})

	t.Run("renders page when path has empty URL", func(t *testing.T) {
		t.Parallel()
		rec := call(t, "/config_set/projects/my-proj?path=nourl.cfg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		assert.That(t, rec.Header().Get("Location"), should.Equal(""))
	})

	t.Run("renders page when path is not found", func(t *testing.T) {
		t.Parallel()
		rec := call(t, "/config_set/projects/my-proj?path=missing.cfg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		assert.That(t, rec.Header().Get("Location"), should.Equal(""))
	})
}

func TestReimportConfigSet(t *testing.T) {
	t.Parallel()

	invoke := func(t *testing.T, srv *fakeConfigsServer, param string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/internal/frontend/reimport"+param, nil)
		ctx := context.WithValue(req.Context(), &configsServerContextKey, configpb.ConfigsServer(srv))
		rec := httptest.NewRecorder()
		reimportConfigSet(&router.Context{
			Writer:  rec,
			Request: req.WithContext(ctx),
			Params:  httprouter.Params{{Key: "ConfigSet", Value: param}},
		})
		return rec
	}

	t.Run("ok", func(t *testing.T) {
		t.Parallel()
		srv := &fakeConfigsServer{}
		rec := invoke(t, srv, "/services/myservice")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		assert.That(t, srv.reimportReq.GetConfigSet(), should.Equal("services/myservice"))
	})

	t.Run("maps gRPC errors to HTTP status and body", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name     string
			err      error
			wantCode int
			wantBody string
		}{
			{
				name:     "InvalidArgument",
				err:      status.Error(codes.InvalidArgument, "config_set is not specified"),
				wantCode: http.StatusBadRequest,
				wantBody: "config_set is not specified\n",
			},
			{
				name:     "PermissionDenied",
				err:      status.Error(codes.PermissionDenied, "denied"),
				wantCode: http.StatusForbidden,
				wantBody: "denied\n",
			},
			{
				name:     "NotFound",
				err:      status.Error(codes.NotFound, "missing"),
				wantCode: http.StatusNotFound,
				wantBody: "missing\n",
			},
			{
				name:     "Internal",
				err:      status.Error(codes.Internal, "boom"),
				wantCode: http.StatusInternalServerError,
				wantBody: "boom\n",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				srv := &fakeConfigsServer{reimportErr: tc.err}
				rec := invoke(t, srv, "/services/myservice")
				assert.That(t, rec.Code, should.Equal(tc.wantCode))
				assert.That(t, rec.Body.String(), should.Equal(tc.wantBody))
			})
		}
	})
}
