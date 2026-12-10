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

package artifactcontent

import (
	"bufio"
	"context"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"google.golang.org/genproto/googleapis/bytestream"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	artifactcontenttest "go.chromium.org/luci/resultdb/internal/artifactcontent/testutil"
	"go.chromium.org/luci/resultdb/internal/testutil"
)

func TestDownloadRBECASContent(t *testing.T) {
	ftt.Run(`TestDownloadRBECASContent`, t, func(t *ftt.Test) {
		ctx := testutil.TestingContext()

		ac := &Reader{
			RBEInstance: "projects/p/instances/a",
			Hash:        "deadbeef",
			Size:        int64(10),
		}

		var str strings.Builder
		err := ac.DownloadRBECASContent(ctx, &artifactcontenttest.FakeByteStreamClient{[]byte("contentspart2\n")}, func(_ context.Context, pr io.Reader) error {
			sc := bufio.NewScanner(pr)
			for sc.Scan() {
				str.Write(sc.Bytes())
				str.Write([]byte("\n"))
			}
			return nil
		})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, str.String(), should.Equal("contentspart1\ncontentspart2\n"))
	})
}

type retryTestByteStreamServer struct {
	bytestream.UnimplementedByteStreamServer
	readAttempts  atomic.Int32
	writeAttempts atomic.Int32
}

func (s *retryTestByteStreamServer) Read(_ *bytestream.ReadRequest, stream bytestream.ByteStream_ReadServer) error {
	if s.readAttempts.Add(1) == 1 {
		return status.Error(codes.Unavailable, "transient load shedding")
	}
	return stream.Send(&bytestream.ReadResponse{Data: []byte("ok")})
}

func (s *retryTestByteStreamServer) Write(stream bytestream.ByteStream_WriteServer) error {
	s.writeAttempts.Add(1)
	return status.Error(codes.Unavailable, "transient load shedding")
}

func TestRBERetryPolicy(t *testing.T) {
	t.Parallel()

	ftt.Run("rbeRetryPolicy", t, func(t *ftt.Test) {
		lis, err := net.Listen("tcp", "127.0.0.1:0")
		assert.Loosely(t, err, should.BeNil)
		defer lis.Close()

		fake := &retryTestByteStreamServer{}
		srv := grpc.NewServer()
		bytestream.RegisterByteStreamServer(srv, fake)
		go srv.Serve(lis)
		defer srv.Stop()

		conn, err := grpc.NewClient(
			lis.Addr().String(),
			grpc.WithTransportCredentials(insecure.NewCredentials()),
			grpc.WithDefaultServiceConfig(rbeRetryPolicy),
		)
		assert.Loosely(t, err, should.BeNil)
		defer conn.Close()

		client := bytestream.NewByteStreamClient(conn)

		t.Run("retries ByteStream/Read on UNAVAILABLE", func(t *ftt.Test) {
			stream, err := client.Read(context.Background(), &bytestream.ReadRequest{ResourceName: "blobs/a/2"})
			assert.Loosely(t, err, should.BeNil)
			resp, err := stream.Recv()
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, string(resp.Data), should.Equal("ok"))
			assert.Loosely(t, fake.readAttempts.Load(), should.Equal(int32(2)))
		})

		t.Run("does not retry ByteStream/Write on UNAVAILABLE", func(t *ftt.Test) {
			stream, err := client.Write(context.Background())
			assert.Loosely(t, err, should.BeNil)
			_, err = stream.CloseAndRecv()
			assert.Loosely(t, status.Code(err), should.Equal(codes.Unavailable))
			assert.Loosely(t, fake.writeAttempts.Load(), should.Equal(int32(1)))
		})
	})
}
