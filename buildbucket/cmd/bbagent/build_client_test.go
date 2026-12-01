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

package main

import (
	"context"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"go.chromium.org/luci/common/retry"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/buildbucket"
	bbpb "go.chromium.org/luci/buildbucket/proto"
	bbgrpcpb "go.chromium.org/luci/buildbucket/proto/grpcpb"
)

type fakeBuildsClient struct {
	bbgrpcpb.BuildsClient
	lastMD metadata.MD
}

func (f *fakeBuildsClient) StartBuild(ctx context.Context, in *bbpb.StartBuildRequest, opts ...grpc.CallOption) (*bbpb.StartBuildResponse, error) {
	f.lastMD, _ = metadata.FromOutgoingContext(ctx)
	return &bbpb.StartBuildResponse{UpdateBuildToken: "new-update-token"}, nil
}

func (f *fakeBuildsClient) UpdateBuild(ctx context.Context, in *bbpb.UpdateBuildRequest, opts ...grpc.CallOption) (*bbpb.Build, error) {
	f.lastMD, _ = metadata.FromOutgoingContext(ctx)
	return &bbpb.Build{}, nil
}

func TestLiveBBClientPreservesOutgoingMetadata(t *testing.T) {
	t.Parallel()

	const tp = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-00"

	t.Run("StartBuild preserves existing metadata", func(t *testing.T) {
		fake := &fakeBuildsClient{}
		client := &liveBBClient{
			startBuildToken: "start-tok",
			c:               fake,
			retryF:          retry.None,
		}
		ctx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs("traceparent", tp))
		_, err := client.StartBuild(ctx, &bbpb.StartBuildRequest{})
		assert.NoErr(t, err)
		assert.That(t, fake.lastMD.Get("traceparent"), should.Match([]string{tp}))
		assert.That(t, fake.lastMD.Get(buildbucket.BuildbucketTokenHeader), should.Match([]string{"start-tok"}))
	})

	t.Run("UpdateBuild preserves existing metadata", func(t *testing.T) {
		fake := &fakeBuildsClient{}
		client := &liveBBClient{
			buildToken: "update-tok",
			c:          fake,
			retryF:     retry.None,
		}
		ctx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs("traceparent", tp))
		_, err := client.UpdateBuild(ctx, &bbpb.UpdateBuildRequest{})
		assert.NoErr(t, err)
		assert.That(t, fake.lastMD.Get("traceparent"), should.Match([]string{tp}))
		assert.That(t, fake.lastMD.Get(buildbucket.BuildbucketTokenHeader), should.Match([]string{"update-tok"}))
	})
}
