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

package processing

import (
	"bytes"
	"context"
	"io"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"

	caspb "go.chromium.org/luci/cipd/api/cipd/v1/caspb"
	"go.chromium.org/luci/cipd/appengine/impl/model"
	"go.chromium.org/luci/cipd/appengine/impl/testutil"
)

func TestBootstrapPackageExtractor(t *testing.T) {
	t.Parallel()

	type fixture struct {
		ctx            context.Context
		testInstance   *model.Instance
		testBody       string
		testBodyDigest string
		publishedRef   *caspb.ObjectRef
		extracted      bytes.Buffer
		ex             BootstrapPackageExtractor
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx := memory.Use(context.Background())
		testBody := "12345678"
		f := &fixture{
			ctx:            ctx,
			testInstance:   instance(ctx, "some/pkg", caspb.HashAlgo_SHA256),
			testBody:       testBody,
			testBodyDigest: hexDigest(caspb.HashAlgo_SHA256, testBody),
		}

		cas := &testutil.MockCAS{
			BeginUploadImpl: func(_ context.Context, r *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
				assert.Loosely(t, r.HashAlgo, should.Equal(caspb.HashAlgo_SHA256))
				return &caspb.UploadOperation{
					OperationId: "op_id",
					UploadUrl:   "http://example.com/upload",
				}, nil
			},
			FinishUploadImpl: func(_ context.Context, r *caspb.FinishUploadRequest) (*caspb.UploadOperation, error) {
				assert.Loosely(t, r.UploadOperationId, should.Equal("op_id"))
				f.publishedRef = r.ForceHash
				return &caspb.UploadOperation{Status: caspb.UploadStatus_PUBLISHED}, nil
			},
		}

		f.ex = BootstrapPackageExtractor{
			CAS:      cas,
			uploader: func(ctx context.Context, size int64, uploadURL string) io.Writer { return &f.extracted },
		}
		return f
	}

	t.Run("Happy path", func(t *testing.T) {
		f := setup(t)
		res, err := f.ex.Run(f.ctx, f.testInstance, packageReader(map[string]string{
			"some_binary.exe":       f.testBody,
			"some_binary.bat":       "zzz",
			".cipdpkg/ignored":      "zzz",
			".cipdpkg/also ignored": "zzz",
		}))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Err, should.BeNil)

		assert.Loosely(t, res.Result.(BootstrapExtractorResult), should.Match(BootstrapExtractorResult{
			File:       "some_binary.exe",
			HashAlgo:   "SHA256",
			HashDigest: f.testBodyDigest,
			Size:       int64(len(f.testBody)),
		}))

		assert.Loosely(t, f.extracted.String(), should.Equal(f.testBody))
		assert.Loosely(t, f.publishedRef, should.Match(&caspb.ObjectRef{
			HashAlgo:  caspb.HashAlgo_SHA256,
			HexDigest: f.testBodyDigest,
		}))
	})

	t.Run("Many files", func(t *testing.T) {
		f := setup(t)
		res, err := f.ex.Run(f.ctx, f.testInstance, packageReader(map[string]string{
			"some_binary.exe":    f.testBody,
			"another_binary.exe": f.testBody,
		}))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Err, should.ErrLike("contains multiple files"))
	})

	t.Run("No files", func(t *testing.T) {
		f := setup(t)
		res, err := f.ex.Run(f.ctx, f.testInstance, packageReader(map[string]string{
			".cipdpkg/ignored":      "zzz",
			".cipdpkg/also ignored": "zzz",
		}))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Err, should.ErrLike("contains no files"))
	})

	t.Run("Not at root", func(t *testing.T) {
		f := setup(t)
		res, err := f.ex.Run(f.ctx, f.testInstance, packageReader(map[string]string{
			"dir/some_binary.exe": f.testBody,
		}))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res.Err, should.ErrLike("not at the package root"))
	})
}
