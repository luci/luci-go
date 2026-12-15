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
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	caspb "go.chromium.org/luci/cipd/api/cipd/v1/caspb"
	"go.chromium.org/luci/cipd/appengine/impl/gs"
	"go.chromium.org/luci/cipd/appengine/impl/testutil"
	"go.chromium.org/luci/cipd/common"
)

func TestExtractor(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	testFileBody := strings.Repeat("01234567", 8960)

	type fixture struct {
		publishedRef       *caspb.ObjectRef
		canceled           bool
		expectedUploadAlgo caspb.HashAlgo
		cas                testutil.MockCAS
		extracted          bytes.Buffer
		uploader           *trackingWriter
		ex                 Extractor
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		f := &fixture{
			expectedUploadAlgo: caspb.HashAlgo_SHA256,
		}
		f.cas = testutil.MockCAS{
			BeginUploadImpl: func(_ context.Context, r *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
				assert.Loosely(t, r.HashAlgo, should.Equal(f.expectedUploadAlgo))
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
			CancelUploadImpl: func(_ context.Context, r *caspb.CancelUploadRequest) (*caspb.UploadOperation, error) {
				assert.Loosely(t, r.UploadOperationId, should.Equal("op_id"))
				f.canceled = true
				return &caspb.UploadOperation{Status: caspb.UploadStatus_CANCELED}, nil
			},
		}
		f.uploader = &trackingWriter{w: &f.extracted}
		f.ex = Extractor{
			Reader: packageReader(map[string]string{
				"test/file": testFileBody,
			}),
			CAS:               &f.cas,
			PrimaryHash:       caspb.HashAlgo_SHA256,
			AlternativeHashes: []caspb.HashAlgo{caspb.HashAlgo_SHA1},
			Uploader:          func(ctx context.Context, size int64, uploadURL string) io.Writer { return f.uploader },
			BufferSize:        64 * 1024,
		}
		return f
	}

	t.Run("Happy path, SHA256", func(t *testing.T) {
		f := setup(t)
		res, err := f.ex.Run(ctx, "test/file")
		assert.Loosely(t, err, should.BeNil)

		// Check the return value.
		assert.Loosely(t, res.Path, should.Equal("test/file"))
		assert.Loosely(t, res.Ref, should.Match(&caspb.ObjectRef{
			HashAlgo:  caspb.HashAlgo_SHA256,
			HexDigest: hexDigest(caspb.HashAlgo_SHA256, testFileBody),
		}))
		assert.Loosely(t, res.Size, should.Equal(len(testFileBody)))
		assert.Loosely(t, res.Hashes, should.HaveLength(2))
		for _, h := range []caspb.HashAlgo{caspb.HashAlgo_SHA1, caspb.HashAlgo_SHA256} {
			assert.Loosely(t, common.HexDigest(res.Hashes[h]), should.Equal(hexDigest(h, testFileBody)))
		}

		// Check it actually uploaded the correct thing.
		assert.Loosely(t, f.extracted.String(), should.Equal(testFileBody))
		assert.Loosely(t, f.publishedRef, should.Match(&caspb.ObjectRef{
			HashAlgo:  caspb.HashAlgo_SHA256,
			HexDigest: hexDigest(caspb.HashAlgo_SHA256, testFileBody),
		}))

		// Check it was written in 64 Kb chunks, NOT 32 Kb as used by zip.Reader.
		assert.Loosely(t, f.uploader.calls, should.Match([]int{64 * 1024, 6 * 1024}))
	})

	t.Run("No such file in the package", func(t *testing.T) {
		f := setup(t)
		_, err := f.ex.Run(ctx, "unknown")
		assert.Loosely(t, err, should.ErrLike(`failed to open the file for reading: no file "unknown" inside the package`))
		assert.Loosely(t, transient.Tag.In(err), should.BeFalse)
	})

	t.Run("Internal error when initiating the upload", func(t *testing.T) {
		f := setup(t)
		f.cas.BeginUploadImpl = func(_ context.Context, r *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
			return nil, status.Errorf(codes.Internal, "boo")
		}
		_, err := f.ex.Run(ctx, "test/file")
		assert.Loosely(t, err, should.ErrLike(`failed to open a CAS upload: rpc error: code = Internal desc = boo`))
		assert.Loosely(t, transient.Tag.In(err), should.BeTrue)
	})

	t.Run("Internal error when finalizing the upload", func(t *testing.T) {
		f := setup(t)
		f.cas.FinishUploadImpl = func(_ context.Context, r *caspb.FinishUploadRequest) (*caspb.UploadOperation, error) {
			return nil, status.Errorf(codes.Internal, "boo")
		}
		_, err := f.ex.Run(ctx, "test/file")
		assert.Loosely(t, err, should.ErrLike(`failed to finalize the CAS upload: rpc error: code = Internal desc = boo`))
		assert.Loosely(t, transient.Tag.In(err), should.BeTrue)
	})

	t.Run("Asked to restart the upload", func(t *testing.T) {
		f := setup(t)
		f.uploader.err = &gs.RestartUploadError{Offset: 124}

		_, err := f.ex.Run(ctx, "test/file")
		assert.Loosely(t, err, should.ErrLike(`asked to restart the upload from faraway offset: the upload should be restarted from offset 124`))
		assert.Loosely(t, transient.Tag.In(err), should.BeTrue)
		assert.Loosely(t, f.canceled, should.BeTrue)
	})
}

func packageReader(data map[string]string) *PackageReader {
	buf := bytes.NewReader(testutil.MakeZip(data))
	size := int64(buf.Len())
	r, _ := NewPackageReader(buf, size)
	return r
}

type trackingWriter struct {
	w     io.Writer
	calls []int // sizes of each pushed chunk
	err   error // err to return from Write
}

func (w *trackingWriter) Write(p []byte) (int, error) {
	if w.err != nil {
		return 0, w.err
	}
	w.calls = append(w.calls, len(p))
	return w.w.Write(p)
}
