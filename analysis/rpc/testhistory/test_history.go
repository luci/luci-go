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

package testhistory

import (
	"context"
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/grpc/appstatus"
	"go.chromium.org/luci/hardcoded/chromeinfra"
	rdbpbutil "go.chromium.org/luci/resultdb/pbutil"
	resultpb "go.chromium.org/luci/resultdb/proto/v1"
	"go.chromium.org/luci/resultdb/rdbperms"
	"go.chromium.org/luci/server/auth/realms"
	"go.chromium.org/luci/server/span"

	"go.chromium.org/luci/analysis/internal/resultdb"
	"go.chromium.org/luci/analysis/internal/testrealms"
	"go.chromium.org/luci/analysis/internal/testresults"
	pb "go.chromium.org/luci/analysis/proto/v1"
	"go.chromium.org/luci/analysis/rpc"
)

func init() {
	rdbperms.PermListTestResults.AddFlags(realms.UsedInQueryRealms)
	rdbperms.PermListTestExonerations.AddFlags(realms.UsedInQueryRealms)
}

type TestSearchClient interface {
	QueryTests(ctx context.Context, project, testIDSubstring string, opts testrealms.QueryTestsOptions) (testIDs []string, nextPageToken string, err error)
}

// testHistoryServer implements pb.TestHistoryServer.
type testHistoryServer struct {
	searchClient TestSearchClient
}

// NewTestHistoryServer returns a new pb.TestHistoryServer.
func NewTestHistoryServer(searchClient TestSearchClient) pb.TestHistoryServer {
	return &pb.DecoratedTestHistory{
		Service:  &testHistoryServer{searchClient: searchClient},
		Postlude: rpc.GRPCifyAndLogPostlude,
	}
}

const mainGitRef = "refs/heads/main"

func queryPreviousTestIDFromResultDB(
	ctx context.Context,
	project, testID, requestedSubRealm string,
	allowedSubRealms []string,
	now time.Time,
) (string, error) {
	cl, err := resultdb.NewCredentialForwardingClient(ctx, chromeinfra.ResultDBHost)
	if err != nil {
		return "", err
	}

	req := &resultpb.QueryTestMetadataRequest{
		Project: project,
		Predicate: &resultpb.TestMetadataPredicate{
			TestIds: []string{testID},
		},
	}
	if requestedSubRealm != "" {
		req.Predicate.SubRealms = []string{requestedSubRealm}
	}
	rsp, err := cl.QueryTestMetadata(ctx, req)
	if err != nil {
		code := status.Code(err)
		if code == codes.PermissionDenied {
			return "", appstatus.Errorf(codes.PermissionDenied, "caller does not have permission to query for previous test ID: %s", err)
		}
		return "", fmt.Errorf("query previous test ID from ResultDB: %w", err)
	}

	metadata := selectTestMetadata(rsp.TestMetadata)
	if metadata == nil {
		return "", nil
	}

	previousTestID := metadata.TestMetadata.GetPreviousTestId()
	if previousTestID == "" {
		return "", nil
	}

	// Verify that the exact (sub_realm, ref_hash) that supplied the selected
	// metadata is within the caller's authorized sub-realms and backed by a
	// clean submitted test result in LUCI Analysis. Fail closed otherwise.
	subRealm := metadata.GetSubRealm()
	if subRealm == "" || !slices.Contains(allowedSubRealms, subRealm) {
		return "", nil
	}
	refHash, ok := metadataRefHashBytes(metadata)
	if !ok {
		return "", nil
	}

	verified, err := testresults.HasCleanSubmittedTestResult(span.Single(ctx), testresults.HasCleanSubmittedTestResultOptions{
		Project:  project,
		TestID:   testID,
		SubRealm: subRealm,
		RefHash:  refHash,
	}, now)
	if err != nil {
		return "", errors.Fmt("verify clean submitted test result: %w", err)
	}
	if !verified {
		return "", nil
	}
	return previousTestID, nil
}

// selectTestMetadata picks a single candidate from QueryTestMetadata results,
// preferring the first refs/heads/main entry and otherwise falling back to the
// first entry. Callers verify only this selected candidate and fail closed if
// it lacks a clean submitted test result.
func selectTestMetadata(metadataList []*resultpb.TestMetadataDetail) *resultpb.TestMetadataDetail {
	if len(metadataList) == 0 {
		return nil
	}
	selected := metadataList[0]
	for _, md := range metadataList {
		// Prefer something from a main branch, if there is one.
		if md.SourceRef.GetGitiles().GetRef() == mainGitRef {
			return md
		}
	}
	return selected
}

func metadataRefHashBytes(md *resultpb.TestMetadataDetail) ([]byte, bool) {
	if md.GetRefHash() != "" {
		b, err := hex.DecodeString(md.RefHash)
		if err != nil || len(b) != 8 {
			return nil, false
		}
		return b, true
	}
	if sr := md.GetSourceRef(); sr != nil {
		switch sr.System.(type) {
		case *resultpb.SourceRef_Gitiles, *resultpb.SourceRef_AndroidBuild:
			return rdbpbutil.SourceRefHash(sr), true
		}
	}
	return nil, false
}
