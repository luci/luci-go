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

package resultdb

import (
	"context"
	"encoding/hex"
	"slices"
	"sort"

	"github.com/golang/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	gproto "google.golang.org/protobuf/proto"

	"go.chromium.org/luci/common/proto"
	rdbpbutil "go.chromium.org/luci/resultdb/pbutil"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"
	"go.chromium.org/luci/resultdb/rdbperms"
)

type FakeClient struct {
	// Embed the interface so we do not need to re-implement every method. This will be set to
	// nil so any unimplemented methods will lead to a nil reference panic.
	rdbpb.ResultDBClient

	// The TestMetadata accessible via the client.
	TestMetadata []*rdbpb.TestMetadataDetail

	// TestMetadataBySubRealm optionally maps sub-realm -> TestMetadataDetail
	// for tests exercising QueryTestMetadata sub_realms filtering and
	// MIN(SubRealm) tie-breaking. When non-empty, QueryTestMetadata queries
	// this map instead of TestMetadata.
	TestMetadataBySubRealm map[string][]*rdbpb.TestMetadataDetail

	// QueryTestMetadataCalls records all QueryTestMetadata requests received.
	QueryTestMetadataCalls []*rdbpb.QueryTestMetadataRequest

	// Whether to simulate the caller has no access and the service should return a PermissionDenied error.
	IsAccessDenied bool
}

func (f *FakeClient) QueryTestMetadata(ctx context.Context, in *rdbpb.QueryTestMetadataRequest, opts ...grpc.CallOption) (*rdbpb.QueryTestMetadataResponse, error) {
	if in.PageToken != "" || in.PageSize != 0 {
		panic("pagination not implemented in fake")
	}
	f.QueryTestMetadataCalls = append(f.QueryTestMetadataCalls, in)

	if f.IsAccessDenied {
		return nil, status.Errorf(codes.PermissionDenied, `caller does not have permission %v in any realm in project %q`, rdbperms.PermListTestMetadata, in.Project)
	}

	if len(f.TestMetadataBySubRealm) > 0 {
		return f.queryTestMetadataBySubRealm(in), nil
	}

	var results []*rdbpb.TestMetadataDetail
	for _, item := range f.TestMetadata {
		if item.Project != in.Project || !slices.Contains(in.GetPredicate().GetTestIds(), item.TestId) {
			continue
		}
		if len(in.GetPredicate().GetSubRealms()) > 0 && !slices.Contains(in.Predicate.SubRealms, item.SubRealm) {
			continue
		}
		results = append(results, item)
	}
	return &rdbpb.QueryTestMetadataResponse{
		TestMetadata: results,
	}, nil
}

func (f *FakeClient) queryTestMetadataBySubRealm(in *rdbpb.QueryTestMetadataRequest) *rdbpb.QueryTestMetadataResponse {
	subRealms := make([]string, 0, len(f.TestMetadataBySubRealm))
	for sr := range f.TestMetadataBySubRealm {
		if len(in.GetPredicate().GetSubRealms()) > 0 && !slices.Contains(in.Predicate.SubRealms, sr) {
			continue
		}
		subRealms = append(subRealms, sr)
	}
	// Process sub-realms in ascending order so the lexicographically minimum
	// sub-realm wins per (TestId, RefHash), mirroring ResultDB's SQL query.
	sort.Strings(subRealms)

	type key struct {
		testID  string
		refHash string
	}
	byKey := make(map[key]*rdbpb.TestMetadataDetail)
	var keys []key
	for _, sr := range subRealms {
		for _, item := range f.TestMetadataBySubRealm[sr] {
			if item.Project != in.Project || !slices.Contains(in.GetPredicate().GetTestIds(), item.TestId) {
				continue
			}
			refHash := item.RefHash
			if refHash == "" && item.SourceRef != nil {
				refHash = hex.EncodeToString(rdbpbutil.SourceRefHash(item.SourceRef))
			}
			k := key{testID: item.TestId, refHash: refHash}
			if _, exists := byKey[k]; !exists {
				cloned := gproto.Clone(item).(*rdbpb.TestMetadataDetail)
				if cloned.SubRealm == "" {
					cloned.SubRealm = sr
				}
				if cloned.RefHash == "" {
					cloned.RefHash = refHash
				}
				byKey[k] = cloned
				keys = append(keys, k)
			}
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].testID != keys[j].testID {
			return keys[i].testID < keys[j].testID
		}
		return keys[i].refHash < keys[j].refHash
	})
	results := make([]*rdbpb.TestMetadataDetail, 0, len(keys))
	for _, k := range keys {
		results = append(results, byKey[k])
	}
	return &rdbpb.QueryTestMetadataResponse{
		TestMetadata: results,
	}
}

// UseClientForTesting replaces the ResultDB client used by NewClient calls
// with the given client. Use for testing only.
func UseClientForTesting(ctx context.Context, client rdbpb.ResultDBClient) context.Context {
	return context.WithValue(ctx, &mockResultDBClientKey, client)
}

// MockedClient is a mocked ResultDB client for testing.
// It wraps a rdbpb.MockResultDBClient and a context with the mocked client.
type MockedClient struct {
	Client *rdbpb.MockResultDBClient
	Ctx    context.Context
}

// NewMockedClient creates a MockedClient for testing.
func NewMockedClient(ctx context.Context, ctl *gomock.Controller) *MockedClient {
	mockClient := rdbpb.NewMockResultDBClient(ctl)
	return &MockedClient{
		Client: mockClient,
		Ctx:    UseClientForTesting(ctx, mockClient),
	}
}

// QueryTestVariants mocks the QueryTestVariants RPC.
func (mc *MockedClient) QueryTestVariants(req *rdbpb.QueryTestVariantsRequest, res *rdbpb.QueryTestVariantsResponse) {
	mc.Client.EXPECT().QueryTestVariants(gomock.Any(), proto.MatcherEqual(req),
		gomock.Any()).Return(res, nil)
}

// QueryArtifacts mocks the QueryArtifacts RPC.
func (mc *MockedClient) QueryArtifacts(req *rdbpb.QueryArtifactsRequest, res *rdbpb.QueryArtifactsResponse) {
	mc.Client.EXPECT().QueryArtifacts(gomock.Any(), proto.MatcherEqual(req),
		gomock.Any()).Return(res, nil)
}

// QueryRunTestVerdicts mocks the QueryRunTestVerdicts RPC.
func (mc *MockedClient) QueryRunTestVerdicts(req *rdbpb.QueryRunTestVerdictsRequest, res *rdbpb.QueryRunTestVerdictsResponse) {
	mc.Client.EXPECT().QueryRunTestVerdicts(gomock.Any(), proto.MatcherEqual(req),
		gomock.Any()).Return(res, nil)
}

// GetInvocation mocks the GetInvocation RPC.
func (mc *MockedClient) GetInvocation(req *rdbpb.GetInvocationRequest, res *rdbpb.Invocation) {
	mc.Client.EXPECT().GetInvocation(gomock.Any(), proto.MatcherEqual(req),
		gomock.Any()).Return(res, nil)
}

// GetRootInvocation mocks the GetRootInvocation RPC.
func (mc *MockedClient) GetRootInvocation(req *rdbpb.GetRootInvocationRequest, res *rdbpb.RootInvocation) {
	mc.Client.EXPECT().GetRootInvocation(gomock.Any(), proto.MatcherEqual(req),
		gomock.Any()).Return(res, nil)
}

// GetRealm is a shortcut of GetInvocation to get realm of the invocation.
func (mc *MockedClient) GetRealm(inv, realm string) {
	req := &rdbpb.GetInvocationRequest{
		Name: inv,
	}
	mc.GetInvocation(req, &rdbpb.Invocation{
		Name:  inv,
		Realm: realm,
	})
}

// BatchGetTestVariants mocks the BatchGetTestVariants RPC.
func (mc *MockedClient) BatchGetTestVariants(req *rdbpb.BatchGetTestVariantsRequest, res *rdbpb.BatchGetTestVariantsResponse) {
	mc.Client.EXPECT().BatchGetTestVariants(gomock.Any(), proto.MatcherEqual(req),
		gomock.Any()).Return(res, nil)
}

// QueryWorkUnits mocks the QueryWorkUnits RPC.
func (mc *MockedClient) QueryWorkUnits(req *rdbpb.QueryWorkUnitsRequest, res *rdbpb.QueryWorkUnitsResponse) {
	mc.Client.EXPECT().QueryWorkUnits(gomock.Any(), proto.MatcherEqual(req),
		gomock.Any()).Return(res, nil)
}

// QueryTestAggregations mocks the QueryTestAggregations RPC.
func (mc *MockedClient) QueryTestAggregations(req *rdbpb.QueryTestAggregationsRequest, res *rdbpb.QueryTestAggregationsResponse) {
	mc.Client.EXPECT().QueryTestAggregations(gomock.Any(), proto.MatcherEqual(req),
		gomock.Any()).Return(res, nil)
}
