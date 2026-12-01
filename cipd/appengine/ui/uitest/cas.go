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

package uitest

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/server/router"

	caspb "go.chromium.org/luci/cipd/api/cipd/v1/caspb"
	casgrpcpb "go.chromium.org/luci/cipd/api/cipd/v1/caspb/grpcpb"
	"go.chromium.org/luci/cipd/appengine/impl/cas"
	"go.chromium.org/luci/cipd/appengine/impl/gs"
	"go.chromium.org/luci/cipd/appengine/impl/testutil"
	"go.chromium.org/luci/cipd/common"
)

// memoryCAS is an in-memory cas.StorageServer storing built CIPD package zips.
type memoryCAS struct {
	casgrpcpb.UnimplementedStorageServer

	blobs map[string][]byte // instanceID => zip bytes
}

var _ cas.StorageServer = (*memoryCAS)(nil)

func newMemoryCAS() *memoryCAS {
	return &memoryCAS{
		blobs: make(map[string][]byte),
	}
}

func (m *memoryCAS) put(iid string, zipBytes []byte) {
	m.blobs[iid] = zipBytes
}

func (m *memoryCAS) GetReader(_ context.Context, ref *caspb.ObjectRef, _ string) (gs.Reader, error) {
	iid := common.ObjectRefToInstanceID(ref)
	data, ok := m.blobs[iid]
	if !ok {
		return nil, status.Errorf(codes.NotFound, "object %q is not in CAS", iid)
	}
	return testutil.NewMockGSReader(data), nil
}

func (m *memoryCAS) GetObjectURL(_ context.Context, req *caspb.GetObjectURLRequest) (*caspb.ObjectURL, error) {
	iid := common.ObjectRefToInstanceID(req.Object)
	if _, ok := m.blobs[iid]; !ok {
		return nil, status.Errorf(codes.NotFound, "object %q is not in CAS", iid)
	}
	filename := req.DownloadFilename
	if filename == "" {
		filename = iid + ".zip"
	}
	return &caspb.ObjectURL{
		SignedUrl: fmt.Sprintf("/cas/%s/%s", url.PathEscape(iid), url.PathEscape(filename)),
	}, nil
}

func (m *memoryCAS) BeginUpload(_ context.Context, req *caspb.BeginUploadRequest) (*caspb.UploadOperation, error) {
	iid := common.ObjectRefToInstanceID(req.Object)
	if _, ok := m.blobs[iid]; ok {
		return nil, status.Errorf(codes.AlreadyExists, "object %q already exists", iid)
	}
	return nil, status.Errorf(codes.Unimplemented, "uploads are not supported in uitest")
}

func (m *memoryCAS) FinishUpload(_ context.Context, _ *caspb.FinishUploadRequest) (*caspb.UploadOperation, error) {
	return nil, status.Errorf(codes.Unimplemented, "uploads are not supported in uitest")
}

func (m *memoryCAS) CancelUpload(_ context.Context, _ *caspb.CancelUploadRequest) (*caspb.UploadOperation, error) {
	return nil, status.Errorf(codes.Unimplemented, "uploads are not supported in uitest")
}

func (m *memoryCAS) installRoutes(r *router.Router) {
	r.GET("/cas/:iid/:filename", nil, func(c *router.Context) {
		iid := c.Params.ByName("iid")
		filename := c.Params.ByName("filename")
		data, ok := m.blobs[iid]
		if !ok {
			http.Error(c.Writer, "no such CAS object", http.StatusNotFound)
			return
		}
		c.Writer.Header().Set("Content-Type", "application/zip")
		c.Writer.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
		_, _ = c.Writer.Write(data)
	})
}
