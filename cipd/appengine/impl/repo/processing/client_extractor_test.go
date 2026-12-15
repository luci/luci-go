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

package processing

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"

	caspb "go.chromium.org/luci/cipd/api/cipd/v1/caspb"
	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/appengine/impl/gs"
	"go.chromium.org/luci/cipd/appengine/impl/model"
	"go.chromium.org/luci/cipd/appengine/impl/testutil"
	"go.chromium.org/luci/cipd/common"
)

func phonyHexDigest(algo caspb.HashAlgo, letter string) string {
	return strings.Repeat(letter, map[caspb.HashAlgo]int{
		caspb.HashAlgo_SHA1:   40,
		caspb.HashAlgo_SHA256: 64,
	}[algo])
}

func phonyInstanceID(algo caspb.HashAlgo, letter string) string {
	return common.ObjectRefToInstanceID(&caspb.ObjectRef{
		HashAlgo:  algo,
		HexDigest: phonyHexDigest(algo, letter),
	})
}

func instance(ctx context.Context, pkg string, algo caspb.HashAlgo) *model.Instance {
	return &model.Instance{
		InstanceID: phonyInstanceID(algo, "a"),
		Package:    model.PackageKey(ctx, pkg),
	}
}

func hexDigest(algo caspb.HashAlgo, body string) string {
	h := common.MustNewHash(algo)
	if _, err := h.Write([]byte(body)); err != nil {
		panic(err)
	}
	return common.HexDigest(h)
}

func TestGetClientPackage(t *testing.T) {
	t.Parallel()

	t.Run("works", func(t *testing.T) {
		pkg, err := GetClientPackage("linux-amd64")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, pkg, should.Equal("infra/tools/cipd/linux-amd64"))
	})

	t.Run("fails", func(t *testing.T) {
		_, err := GetClientPackage("../sneaky")
		assert.Loosely(t, err, should.ErrLike("invalid package name"))
	})
}

func TestClientExtractor(t *testing.T) {
	t.Parallel()

	ctx := memory.Use(context.Background())

	originalBody := strings.Repeat("01234567", 8960)
	expectedDigests := map[string]string{
		"SHA1":   hexDigest(caspb.HashAlgo_SHA1, originalBody),
		"SHA256": hexDigest(caspb.HashAlgo_SHA256, originalBody),
	}

	instSHA256 := instance(ctx, "infra/tools/cipd/linux-amd64", caspb.HashAlgo_SHA256)
	instSHA1 := instance(ctx, "infra/tools/cipd/linux-amd64", caspb.HashAlgo_SHA1)

	goodPkg := packageReader(map[string]string{"cipd": originalBody})

	t.Run("With mocks", func(t *testing.T) {
		type fixture struct {
			publishedRef       *caspb.ObjectRef
			canceled           bool
			expectedUploadAlgo caspb.HashAlgo
			cas                testutil.MockCAS
			extracted          bytes.Buffer
			uploader           *trackingWriter
			ce                 ClientExtractor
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
			f.ce = ClientExtractor{
				CAS: &f.cas,

				uploader:   func(ctx context.Context, size int64, uploadURL string) io.Writer { return f.uploader },
				bufferSize: 64 * 1024,
			}
			return f
		}

		t.Run("Happy path, SHA256", func(t *testing.T) {
			f := setup(t)
			res, err := f.ce.Run(ctx, instSHA256, goodPkg)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, res.Err, should.BeNil)

			r := res.Result.(ClientExtractorResult)
			assert.Loosely(t, r.ClientBinary.Size, should.Equal(len(originalBody)))
			assert.Loosely(t, r.ClientBinary.HashAlgo, should.Equal("SHA256"))
			assert.Loosely(t, r.ClientBinary.HashDigest, should.Equal(expectedDigests["SHA256"]))
			assert.Loosely(t, r.ClientBinary.AllHashDigests, should.Match(expectedDigests))

			assert.Loosely(t, f.extracted.String(), should.Equal(originalBody))
			assert.Loosely(t, f.publishedRef, should.Match(&caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA256,
				HexDigest: expectedDigests["SHA256"],
			}))

			// Was written by 64 Kb chunks, NOT 32 Kb (as used by zip.Reader).
			assert.Loosely(t, f.uploader.calls, should.Match([]int{64 * 1024, 6 * 1024}))
		})

		// TODO(vadimsh): Delete this test once SHA1 uploads are forbidden.
		t.Run("Happy path, SHA1", func(t *testing.T) {
			f := setup(t)
			f.expectedUploadAlgo = caspb.HashAlgo_SHA1
			res, err := f.ce.Run(ctx, instSHA1, goodPkg)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, res.Err, should.BeNil)

			r := res.Result.(ClientExtractorResult)
			assert.Loosely(t, r.ClientBinary.Size, should.Equal(len(originalBody)))
			assert.Loosely(t, r.ClientBinary.HashAlgo, should.Equal("SHA1"))
			assert.Loosely(t, r.ClientBinary.HashDigest, should.Equal(expectedDigests["SHA1"]))
			assert.Loosely(t, r.ClientBinary.AllHashDigests, should.Match(expectedDigests))

			assert.Loosely(t, f.publishedRef, should.Match(&caspb.ObjectRef{
				HashAlgo:  caspb.HashAlgo_SHA1,
				HexDigest: expectedDigests["SHA1"],
			}))
		})

		t.Run("No such file in the package", func(t *testing.T) {
			f := setup(t)
			res, err := f.ce.Run(ctx, instSHA256, packageReader(nil))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, res.Err, should.ErrLike(`failed to open the file for reading: no file "cipd" inside the package`))
		})

		t.Run("Internal error when initiating the upload", func(t *testing.T) {
			f := setup(t)
			f.cas.BeginUploadImpl = func(_ context.Context, r *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
				return nil, status.Errorf(codes.Internal, "boo")
			}
			_, err := f.ce.Run(ctx, instSHA256, goodPkg)
			assert.Loosely(t, err, should.ErrLike(`failed to open a CAS upload: rpc error: code = Internal desc = boo`))
		})

		t.Run("Internal error when finalizing the upload", func(t *testing.T) {
			f := setup(t)
			f.cas.FinishUploadImpl = func(_ context.Context, r *caspb.FinishUploadRequest) (*caspb.UploadOperation, error) {
				return nil, status.Errorf(codes.Internal, "boo")
			}
			_, err := f.ce.Run(ctx, instSHA256, goodPkg)
			assert.Loosely(t, err, should.ErrLike(`failed to finalize the CAS upload: rpc error: code = Internal desc = boo`))
		})

		t.Run("Asked to restart the upload", func(t *testing.T) {
			f := setup(t)
			f.uploader.err = &gs.RestartUploadError{Offset: 124}

			_, err := f.ce.Run(ctx, instSHA256, goodPkg)
			assert.Loosely(t, err, should.ErrLike(`asked to restart the upload from faraway offset: the upload should be restarted from offset 124`))
			assert.Loosely(t, f.canceled, should.BeTrue)
		})
	})

	t.Run("Applicable works", func(t *testing.T) {
		ce := ClientExtractor{}

		res, err := ce.Applicable(ctx, instance(ctx, "infra/tools/cipd/linux", caspb.HashAlgo_SHA256))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.BeTrue)

		res, err = ce.Applicable(ctx, instance(ctx, "infra/tools/stuff/linux", caspb.HashAlgo_SHA256))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.BeFalse)
	})
}

func TestGetResult(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *caspb.ObjectRef, func(*ClientExtractorResult, string)) {
		t.Helper()

		ctx := memory.Use(context.Background())

		instRef := &caspb.ObjectRef{
			HashAlgo:  caspb.HashAlgo_SHA256,
			HexDigest: phonyHexDigest(caspb.HashAlgo_SHA256, "a"),
		}

		write := func(res *ClientExtractorResult, err string) {
			t.Helper()
			r := model.ProcessingResult{
				ProcID: ClientExtractorProcID,
				Instance: datastore.KeyForObj(ctx, &model.Instance{
					InstanceID: common.ObjectRefToInstanceID(instRef),
					Package:    model.PackageKey(ctx, "a/b/c"),
				}),
			}
			if res != nil {
				r.Success = true
				assert.Loosely(t, r.WriteResult(&res), should.BeNil)
			} else {
				r.Error = err
			}
			assert.Loosely(t, datastore.Put(ctx, &r), should.BeNil)
		}

		return ctx, instRef, write
	}

	t.Run("Happy path", func(t *testing.T) {
		ctx, instRef, write := setup(t)

		res := ClientExtractorResult{}
		res.ClientBinary.HashAlgo = "SHA256"
		res.ClientBinary.HashDigest = phonyHexDigest(caspb.HashAlgo_SHA256, "b")
		res.ClientBinary.AllHashDigests = map[string]string{
			"SHA1":   phonyHexDigest(caspb.HashAlgo_SHA1, "c"),
			"SHA256": phonyHexDigest(caspb.HashAlgo_SHA256, "b"),
			"SHA999": strings.Repeat("e", 99), // should silently be skipped
		}
		write(&res, "")

		out, err := GetClientExtractorResult(ctx, &repopb.Instance{
			Package:  "a/b/c",
			Instance: instRef,
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, out, should.Match(&res))

		ref, err := out.ToObjectRef()
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, ref, should.Match(&caspb.ObjectRef{
			HashAlgo:  caspb.HashAlgo_SHA256,
			HexDigest: res.ClientBinary.HashDigest,
		}))

		assert.Loosely(t, out.ObjectRefAliases(), should.Match([]*caspb.ObjectRef{
			{HashAlgo: caspb.HashAlgo_SHA1, HexDigest: phonyHexDigest(caspb.HashAlgo_SHA1, "c")},
			{HashAlgo: caspb.HashAlgo_SHA256, HexDigest: phonyHexDigest(caspb.HashAlgo_SHA256, "b")},
		}))
	})

	t.Run("Legacy SHA1 record with no AllHashDigests", func(t *testing.T) {
		res := ClientExtractorResult{}
		res.ClientBinary.HashAlgo = "SHA1"
		res.ClientBinary.HashDigest = phonyHexDigest(caspb.HashAlgo_SHA1, "a")

		ref, err := res.ToObjectRef()
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, ref, should.Match(&caspb.ObjectRef{
			HashAlgo:  caspb.HashAlgo_SHA1,
			HexDigest: res.ClientBinary.HashDigest,
		}))

		assert.Loosely(t, res.ObjectRefAliases(), should.Match([]*caspb.ObjectRef{
			{HashAlgo: caspb.HashAlgo_SHA1, HexDigest: res.ClientBinary.HashDigest},
		}))
	})

	t.Run("Failed processor", func(t *testing.T) {
		ctx, instRef, write := setup(t)
		write(nil, "boom")

		_, err := GetClientExtractorResult(ctx, &repopb.Instance{
			Package:  "a/b/c",
			Instance: instRef,
		})
		assert.Loosely(t, err, should.ErrLike("boom"))
	})

	t.Run("No result", func(t *testing.T) {
		ctx, instRef, _ := setup(t)

		_, err := GetClientExtractorResult(ctx, &repopb.Instance{
			Package:  "a/b/c",
			Instance: instRef,
		})
		assert.Loosely(t, err, should.Equal(datastore.ErrNoSuchEntity))
	})
}
