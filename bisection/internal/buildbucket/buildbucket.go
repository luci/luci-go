// Copyright 2022 The LUCI Authors.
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

// Package buildbucket contains logic of interacting with Buildbucket.
package buildbucket

import (
	"context"
	"fmt"
	"net/http"

	"google.golang.org/protobuf/types/known/fieldmaskpb"

	"go.chromium.org/luci/auth/scopes"
	bbpb "go.chromium.org/luci/buildbucket/proto"
	bbgrpcpb "go.chromium.org/luci/buildbucket/proto/grpcpb"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/grpc/prpc"
	"go.chromium.org/luci/server/auth"

	pb "go.chromium.org/luci/bisection/proto/v1"
	"go.chromium.org/luci/bisection/util"
)

const (
	bbHost = "cr-buildbucket.appspot.com"
)

// mockedBBClientKey is the context key indicates using mocked buildbucket client in tests.
var mockedBBClientKey = "used in tests only for setting the mock buildbucket client"

// mockedBBBuildersClientKey is the context key indicating a mocked Buildbucket
// BuildersClient in tests.
var mockedBBBuildersClientKey = "used in tests only for setting the mock buildbucket builders client"

func newBuildsClient(ctx context.Context, host string) (bbgrpcpb.BuildsClient, error) {
	if mockClient, ok := ctx.Value(&mockedBBClientKey).(*bbgrpcpb.MockBuildsClient); ok {
		return mockClient, nil
	}

	t, err := auth.GetRPCTransport(ctx, auth.AsSelf, auth.WithScopes(scopes.BuildbucketScopeSet()...))
	if err != nil {
		return nil, err
	}
	return bbgrpcpb.NewBuildsClient(
		&prpc.Client{
			C:       &http.Client{Transport: t},
			Host:    host,
			Options: prpc.DefaultOptions(),
		}), nil
}

func newBuildersClient(ctx context.Context, host string) (bbgrpcpb.BuildersClient, error) {
	if mockClient, ok := ctx.Value(&mockedBBBuildersClientKey).(*bbgrpcpb.MockBuildersClient); ok {
		return mockClient, nil
	}

	t, err := auth.GetRPCTransport(ctx, auth.AsSelf, auth.WithScopes(scopes.BuildbucketScopeSet()...))
	if err != nil {
		return nil, err
	}
	return bbgrpcpb.NewBuildersClient(
		&prpc.Client{
			C:       &http.Client{Transport: t},
			Host:    host,
			Options: prpc.DefaultOptions(),
		}), nil
}

// BuildersClient is the client to communicate with Buildbucket Builders RPCs.
type BuildersClient struct {
	Client bbgrpcpb.BuildersClient
}

// NewBuildersClient creates a client to communicate with Buildbucket Builders
// RPCs using LUCI Bisection's own service credentials.
func NewBuildersClient(ctx context.Context, host string) (*BuildersClient, error) {
	client, err := newBuildersClient(ctx, host)
	if err != nil {
		return nil, err
	}
	return &BuildersClient{
		Client: client,
	}, nil
}

// GetBuilder returns bbpb.BuilderItem for the requested builder.
func (c *BuildersClient) GetBuilder(ctx context.Context, req *bbpb.GetBuilderRequest) (*bbpb.BuilderItem, error) {
	return c.Client.GetBuilder(ctx, req)
}

// Client is the client to communicate with Buildbucket.
// It wraps a bbgrpcpb.BuildsClient.
type Client struct {
	Client bbgrpcpb.BuildsClient
}

// NewClient creates a client to communicate with Buildbucket.
func NewClient(ctx context.Context, host string) (*Client, error) {
	client, err := newBuildsClient(ctx, host)
	if err != nil {
		return nil, err
	}

	return &Client{
		Client: client,
	}, nil
}

// GetBuild returns bbpb.Build for the requested build.
func (c *Client) GetBuild(ctx context.Context, req *bbpb.GetBuildRequest) (*bbpb.Build, error) {
	return c.Client.GetBuild(ctx, req)
}

func (c *Client) SearchBuild(ctx context.Context, req *bbpb.SearchBuildsRequest) (*bbpb.SearchBuildsResponse, error) {
	return c.Client.SearchBuilds(ctx, req)
}

func (c *Client) ScheduleBuild(ctx context.Context, req *bbpb.ScheduleBuildRequest) (*bbpb.Build, error) {
	return c.Client.ScheduleBuild(ctx, req)
}

func (c *Client) CancelBuild(ctx context.Context, req *bbpb.CancelBuildRequest) (*bbpb.Build, error) {
	return c.Client.CancelBuild(ctx, req)
}

func GetBuild(c context.Context, bbid int64, mask *bbpb.BuildMask) (*bbpb.Build, error) {
	q := &bbpb.GetBuildRequest{
		Id:   bbid,
		Mask: mask,
	}

	cl, err := NewClient(c, bbHost)
	if err != nil {
		logging.Errorf(c, "Cannot create Buildbucket client")
		return nil, err
	}
	return cl.GetBuild(c, q)
}

// GetBuilder returns the trusted BuilderItem config for the given BuilderID.
func GetBuilder(c context.Context, builderID *bbpb.BuilderID) (*bbpb.BuilderItem, error) {
	cl, err := NewBuildersClient(c, bbHost)
	if err != nil {
		logging.Errorf(c, "Cannot create Buildbucket builders client")
		return nil, err
	}
	return cl.GetBuilder(c, &bbpb.GetBuilderRequest{
		Id: builderID,
		Mask: &bbpb.BuilderMask{
			Type: bbpb.BuilderMask_CONFIG_ONLY,
		},
	})
}

// SearchOlderBuilds searches for builds in the same builder and are older than a reference Build.
// More recent builds appear first. The token for the next page of builds is also returned.
func SearchOlderBuilds(c context.Context, refBuild *bbpb.Build, mask *bbpb.BuildMask, maxResultSize int32, pageToken string) ([]*bbpb.Build, string, error) {
	req := &bbpb.SearchBuildsRequest{
		Predicate: &bbpb.BuildPredicate{
			Builder: refBuild.Builder,
			Build: &bbpb.BuildRange{
				EndBuildId: refBuild.Id,
			},
		},
		Mask:      mask,
		PageSize:  maxResultSize,
		PageToken: pageToken,
	}

	// Create a new buildbucket client
	cl, err := NewClient(c, bbHost)
	if err != nil {
		logging.Errorf(c, "Cannot create Buildbucket client")
		return nil, "", err
	}

	// Execute query for older builds
	res, err := cl.SearchBuild(c, req)
	if err != nil {
		return nil, "", err
	}

	return res.Builds, res.NextPageToken, nil
}

func ScheduleBuild(c context.Context, req *bbpb.ScheduleBuildRequest) (*bbpb.Build, error) {
	// Create a new buildbucket client
	cl, err := NewClient(c, bbHost)
	if err != nil {
		logging.Errorf(c, "Cannot create Buildbucket client")
		return nil, err
	}
	return cl.ScheduleBuild(c, req)
}

func CancelBuild(c context.Context, bbid int64, reason string) (*bbpb.Build, error) {
	// Create a new buildbucket client
	cl, err := NewClient(c, bbHost)
	if err != nil {
		logging.Errorf(c, "Cannot create Buildbucket client")
		return nil, err
	}
	req := &bbpb.CancelBuildRequest{
		Id:              bbid,
		SummaryMarkdown: reason,
	}
	return cl.Client.CancelBuild(c, req)
}

func GetBuildTaskDimension(ctx context.Context, bbid int64) (*pb.Dimensions, error) {
	build, err := GetBuild(ctx, bbid, &bbpb.BuildMask{
		Fields: &fieldmaskpb.FieldMask{
			Paths: []string{"infra.swarming.task_dimensions", "infra.backend.task_dimensions"},
		},
	})
	if err != nil {
		return nil, err
	}

	return util.ToDimensionsPB(util.GetTaskDimensions(build)), nil
}

// GetFailedStepName returns the name of the first failed step in a build.
// If there are no failed steps, it returns an empty string.
// Returns an error if the build.Steps field was not populated (i.e., steps were not requested in the field mask).
func GetFailedStepName(build *bbpb.Build) (string, error) {
	// Check if steps were actually fetched. If Steps is nil, it means the field
	// was not requested in the field mask when fetching the build.
	if build.Steps == nil {
		return "", fmt.Errorf("build.Steps field not populated - ensure 'steps' is included in the field mask when fetching the build")
	}

	for _, step := range build.Steps {
		if step.Status == bbpb.Status_FAILURE || step.Status == bbpb.Status_INFRA_FAILURE || step.Status == bbpb.Status_CANCELED {
			return step.Name, nil
		}
	}
	return "", nil
}
