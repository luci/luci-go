// Copyright 2023 The LUCI Authors.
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

package imports

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/julienschmidt/httprouter"
	"google.golang.org/grpc/codes"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/filter/txndefer"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/router"
	"go.chromium.org/luci/server/tq"
	"go.chromium.org/luci/server/tq/tqtesting"

	"go.chromium.org/luci/auth_service/api/configspb"
	"go.chromium.org/luci/auth_service/impl/info"
	"go.chromium.org/luci/auth_service/impl/model"
	"go.chromium.org/luci/auth_service/internal/configs/srvcfg/importscfg"
	"go.chromium.org/luci/auth_service/testsupport"
)

func TestIngestTarball(t *testing.T) {
	t.Parallel()

	callEndpoint := func(ctx context.Context, tarballName string, body io.ReadCloser) ([]byte, error) {
		rw := httptest.NewRecorder()

		rctx := &router.Context{
			Writer: rw,
			Request: (&http.Request{
				Method: "PUT",
				Body:   body,
			}).WithContext(ctx),
			Params: []httprouter.Param{
				{
					Key:   "tarballName",
					Value: tarballName,
				},
			},
		}

		if err := HandleTarballIngestHandler(rctx); err != nil {
			return nil, err
		}
		return rw.Body.Bytes(), nil
	}

	// Set up data for test cases.
	testConfig := &configspb.GroupImporterConfig{
		TarballUpload: []*configspb.GroupImporterConfig_TarballUploadEntry{
			{
				Name:               "test_groups.tar.gz",
				AuthorizedUploader: []string{"test-user@example.com"},
				Systems:            []string{"test"},
			},
		},
	}

	tarfile := testsupport.BuildTargz(map[string][]byte{
		"at_root":      []byte("a\nb"),
		"test/group-1": []byte("a@example.com\nb@example.com"),
		"test/group-2": []byte("a@example.com\nb@example.com"),
	})

	setup := func(t *testing.T) (context.Context, *tqtesting.Scheduler) {
		t.Helper()
		ctx := auth.WithState(memory.Use(context.Background()), &authtest.FakeState{
			Identity: "user:test-user@example.com",
		})
		ctx = info.SetImageVersion(ctx, "test-version")
		ctx, taskScheduler := tq.TestingContext(txndefer.FilterRDS(ctx), nil)

		assert.Loosely(t, datastore.Put(ctx, &model.AuthDBSnapshotLatest{
			Kind:         "AuthDBSnapshotLatest",
			ID:           "latest",
			AuthDBRev:    42,
			AuthDBSha256: "test-sha",
			ModifiedTS:   time.Date(2021, time.August, 16, 12, 20, 0, 0, time.UTC),
		}), should.BeNil)
		return ctx, taskScheduler
	}

	t.Run("not configured", func(t *testing.T) {
		ctx, _ := setup(t)
		_, err := callEndpoint(ctx, "test_groups.tar.gz", io.NopCloser(bytes.NewReader(nil)))
		assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
	})

	t.Run("with importer configuration", func(t *testing.T) {
		setupConfigured := func(t *testing.T) (context.Context, *tqtesting.Scheduler) {
			t.Helper()
			ctx, taskScheduler := setup(t)
			assert.Loosely(t, importscfg.SetInTest(ctx, testConfig, nil), should.BeNil)
			return ctx, taskScheduler
		}

		t.Run("not authorized", func(t *testing.T) {
			ctx, _ := setupConfigured(t)
			ctx = auth.WithState(ctx, &authtest.FakeState{
				Identity: "user:somebody@example.com",
			})
			_, err := callEndpoint(ctx, "test_groups.tar.gz", io.NopCloser(bytes.NewReader(tarfile)))
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		})

		t.Run("empty tarball", func(t *testing.T) {
			ctx, _ := setupConfigured(t)
			_, err := callEndpoint(ctx, "test_groups.tar.gz", io.NopCloser(bytes.NewReader(nil)))
			assert.Loosely(t, err, grpccode.ShouldBe(codes.InvalidArgument))
		})

		t.Run("aborts if admin group doesn't exist", func(t *testing.T) {
			ctx, _ := setupConfigured(t)
			_, err := callEndpoint(ctx, "test_groups.tar.gz", io.NopCloser(bytes.NewReader(tarfile)))
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		})

		t.Run("groups actually imported", func(t *testing.T) {
			ctx, taskScheduler := setupConfigured(t)
			// Set up datastore to have the admin group.
			assert.Loosely(t, datastore.Put(ctx, &model.AuthGroup{
				Kind:   "AuthGroup",
				ID:     model.AdminGroup,
				Parent: model.RootKey(ctx),
			}), should.BeNil)

			res, err := callEndpoint(ctx, "test_groups.tar.gz", io.NopCloser(bytes.NewReader(tarfile)))
			assert.Loosely(t, err, should.BeNil)

			actual := GroupsJSON{}
			assert.Loosely(t, json.Unmarshal(res, &actual), should.BeNil)

			expected := GroupsJSON{
				Groups: []string{
					"test/group-1",
					"test/group-2",
				},
				AuthDBRev: 1,
			}
			assert.Loosely(t, actual, should.Match(expected))
			assert.Loosely(t, taskScheduler.Tasks(), should.HaveLength(2))
		})
	})
}
