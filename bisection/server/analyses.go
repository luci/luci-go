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

// Package server implements the LUCI Bisection servers to handle pRPC requests.
package server

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	analysispb "go.chromium.org/luci/analysis/proto/v1"
	"go.chromium.org/luci/buildbucket/bbperms"
	buildbucketpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/pagination"
	"go.chromium.org/luci/common/pagination/dscursor"
	"go.chromium.org/luci/common/proto/mask"
	"go.chromium.org/luci/common/sync/parallel"
	"go.chromium.org/luci/gae/service/datastore"
	rdbpbutil "go.chromium.org/luci/resultdb/pbutil"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/realms"

	"go.chromium.org/luci/bisection/analysis"
	"go.chromium.org/luci/bisection/compilefailureanalysis/nthsection"
	"go.chromium.org/luci/bisection/compilefailuredetection"
	"go.chromium.org/luci/bisection/internal/buildbucket"
	"go.chromium.org/luci/bisection/internal/config"
	"go.chromium.org/luci/bisection/internal/tracing"
	"go.chromium.org/luci/bisection/llm"
	"go.chromium.org/luci/bisection/model"
	pb "go.chromium.org/luci/bisection/proto/v1"
	"go.chromium.org/luci/bisection/util"
	"go.chromium.org/luci/bisection/util/datastoreutil"
	"go.chromium.org/luci/bisection/util/loggingutil"
	"go.chromium.org/luci/bisection/util/protoutil"
)

var listAnalysesPageTokenVault = dscursor.NewVault([]byte("luci.bisection.v1.ListAnalyses"))
var listTestAnalysesPageTokenVault = dscursor.NewVault([]byte("luci.bisection.v1.ListTestAnalyses"))

// Max and default page sizes for ListAnalyses - the proto should be updated
// to reflect any changes to these values.
var listAnalysesPageSizeLimiter = PageSizeLimiter{
	Max:     200,
	Default: 50,
}

// Max and default page sizes for ListTestAnalyses - the proto should be updated
// to reflect any changes to these values.
var listTestAnalysesPageSizeLimiter = PageSizeLimiter{
	Max:     200,
	Default: 50,
}

// AnalysesServer implements the LUCI Bisection proto service for Analyses.
type AnalysesServer struct {
	pb.UnimplementedAnalysesServer
	ACL func(context.Context, string, proto.Message) (context.Context, error)
	// Hostname of the LUCI Analysis pRPC service, e.g. analysis.api.luci.app
	LUCIAnalysisHost string
	// CloudProject is the GCP project ID for this instance (e.g., "luci-bisection-dev")
	CloudProject string
}

// GetAnalysis returns the analysis given the analysis id
func (server *AnalysesServer) GetAnalysis(c context.Context, req *pb.GetAnalysisRequest) (*pb.Analysis, error) {
	c, err := server.ACL(c, "GetAnalysis", req)
	if err != nil {
		return nil, err
	}
	if req.AnalysisId <= 0 {
		return nil, status.Errorf(codes.InvalidArgument, "analysis_id must be positive")
	}
	c = loggingutil.SetAnalysisID(c, req.AnalysisId)
	analysis := &model.CompileFailureAnalysis{
		Id: req.AnalysisId,
	}
	switch err := datastore.Get(c, analysis); err {
	case nil:
		//continue
	case datastore.ErrNoSuchEntity:
		return nil, status.Errorf(codes.NotFound, "Analysis %d not found: %v", req.AnalysisId, err)
	default:
		return nil, status.Errorf(codes.Internal, "Error in retrieving analysis: %s", err)
	}
	result, err := GetAnalysisResult(c, analysis)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Error getting analysis result: %s", err)
	}
	return result, nil
}

// QueryAnalysis returns the analysis given a query
func (server *AnalysesServer) QueryAnalysis(c context.Context, req *pb.QueryAnalysisRequest) (*pb.QueryAnalysisResponse, error) {
	// Checking the requested build's realm is also sufficient when
	// GetAnalysisForBuild follows CompileFailure.MergedFailureKey: failures are
	// only merged by matching firstFailedBuild.Id from SearchOlderBuilds on the
	// same builder, so merged builds always belong to the same <project>:<bucket>
	// realm.
	c, err := server.verifyQueryAnalysisPermissions(c, req)
	if err != nil {
		return nil, err
	}
	if err := validateQueryAnalysisRequest(req); err != nil {
		return nil, err
	}
	bbid := req.BuildFailure.GetBbid()
	c = loggingutil.SetQueryBBID(c, bbid)
	logging.Infof(c, "QueryAnalysis for build %d", bbid)

	analysis, err := datastoreutil.GetAnalysisForBuild(c, bbid)
	if err != nil {
		logging.Errorf(c, "Could not query analysis for build %d: %s", bbid, err)
		return nil, status.Errorf(codes.Internal, "failed to get analysis for build %d: %s", bbid, err)
	}
	if analysis == nil {
		logging.Infof(c, "No analysis for build %d", bbid)
		return nil, status.Errorf(codes.NotFound, "analysis not found for build %d", bbid)
	}
	c = loggingutil.SetAnalysisID(c, analysis.Id)
	analysispb, err := GetAnalysisResult(c, analysis)
	if err != nil {
		logging.Errorf(c, "Could not get analysis data for build %d: %s", bbid, err)
		return nil, status.Errorf(codes.Internal, "failed to get analysis data %s", err)
	}

	res := &pb.QueryAnalysisResponse{
		Analyses: []*pb.Analysis{analysispb},
	}
	return res, nil
}

// TriggerAnalysis triggers an analysis for a failure
func (server *AnalysesServer) TriggerAnalysis(c context.Context, req *pb.TriggerAnalysisRequest) (*pb.TriggerAnalysisResponse, error) {
	c, builder, err := server.verifyTriggerAnalysisPermissions(c, req)
	if err != nil {
		return nil, err
	}

	// Validate the request
	if err := validateTriggerAnalysisRequest(req); err != nil {
		return nil, err
	}

	project := builder.GetProject()
	bucket := builder.GetBucket()
	if !config.IsSupportedCompileProjectBucket(project, bucket) {
		return nil, status.Errorf(codes.InvalidArgument, "unsupported project/bucket (%q, %q) for compile failure analysis", project, bucket)
	}

	bbid := req.BuildFailure.GetBbid()
	c = loggingutil.SetQueryBBID(c, bbid)
	logging.Infof(c, "TriggerAnalysis for build %d", bbid)

	// Create GenAI client for the analysis
	genaiClient, err := llm.NewClient(c, server.CloudProject)
	if err != nil {
		logging.Warningf(c, "Failed to create GenAI client: %v, will proceed without GenAI analysis", err)
		genaiClient = nil
	}

	// Trigger the analysis using the existing AnalyzeBuild function
	// This function will:
	// 1. Validate the build has compile failures
	// 2. Find the regression range (last passed and first failed builds)
	// 3. Create the CompileFailure model
	// 4. Call AnalyzeFailure to create the analysis and run GenAI and nth-section analysis
	analysisCreated, err := compilefailuredetection.AnalyzeBuild(c, genaiClient, bbid)
	if err != nil {
		logging.Errorf(c, "Failed to trigger analysis for build %d: %s", bbid, err)
		return nil, status.Errorf(codes.Internal, "failed to trigger analysis for build %d: %s", bbid, err)
	}

	if !analysisCreated {
		// Analysis was not triggered because build doesn't meet criteria
		// or other reasons (e.g., couldn't find regression range)
		return nil, status.Errorf(codes.InvalidArgument, "build %d does not meet criteria for analysis or analysis could not be created", bbid)
	}

	// Query for the newly created analysis
	newAnalysis, err := datastoreutil.GetAnalysisForBuild(c, bbid)
	if err != nil {
		logging.Errorf(c, "Could not query analysis for build %d after triggering: %s", bbid, err)
		return nil, status.Errorf(codes.Internal, "failed to get analysis for build %d: %s", bbid, err)
	}

	if newAnalysis == nil {
		return nil, status.Errorf(codes.Internal, "analysis was triggered but not found for build %d", bbid)
	}

	c = loggingutil.SetAnalysisID(c, newAnalysis.Id)
	logging.Infof(c, "Created new analysis %d for build %d", newAnalysis.Id, bbid)

	// Update the analysis with bug info if provided
	if len(req.BugInfo) > 0 {
		// TODO(nqmtuan): Update bug info when UpdateAnalysis is implemented
		logging.Infof(c, "Bug info provided but UpdateAnalysis not yet implemented")
	}

	analysispb, err := GetAnalysisResult(c, newAnalysis)
	if err != nil {
		logging.Errorf(c, "Could not get analysis data for build %d: %s", bbid, err)
		return nil, status.Errorf(codes.Internal, "failed to get analysis data: %s", err)
	}

	return &pb.TriggerAnalysisResponse{
		Result:        analysispb,
		IsNewAnalysis: true,
	}, nil
}

// UpdateAnalysis updates the information of an analysis.
// At the mean time, it is only used for update the bugs associated with an
// analysis.
func (server *AnalysesServer) UpdateAnalysis(c context.Context, req *pb.UpdateAnalysisRequest) (*pb.Analysis, error) {
	c, err := server.ACL(c, "UpdateAnalysis", req)
	if err != nil {
		return nil, err
	}
	// TODO(nqmtuan): Implement this
	return nil, nil
}

func (server *AnalysesServer) ListTestAnalyses(c context.Context, req *pb.ListTestAnalysesRequest) (*pb.ListTestAnalysesResponse, error) {
	c, err := server.ACL(c, "ListTestAnalyses", req)
	if err != nil {
		return nil, err
	}
	logging.Infof(c, "ListTestAnalyses for project %s", req.Project)

	// Validate the request.
	if err := validateListTestAnalysesRequest(req); err != nil {
		return nil, err
	}

	// By default, returning all fields.
	fieldMask := req.Fields
	if fieldMask == nil {
		fieldMask = defaultFieldMask()
	}
	mask, err := mask.FromFieldMask(fieldMask, &pb.TestAnalysis{}, mask.AdvancedSemantics())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "from field mask: %s", err)
	}

	// Decode cursor from page token.
	cursor, err := listTestAnalysesPageTokenVault.Cursor(c, req.PageToken)
	switch err {
	case pagination.ErrInvalidPageToken:
		return nil, status.Errorf(codes.InvalidArgument, "invalid page token")
	case nil:
		// Continue
	default:
		return nil, status.Error(codes.Internal, err.Error())
	}

	// Override the page size if necessary.
	pageSize := int(listTestAnalysesPageSizeLimiter.Adjust(req.PageSize))

	// Query datastore for test analyses.
	q := datastore.NewQuery("TestFailureAnalysis").Eq("project", req.Project).Order("-create_time").Start(cursor)
	tfas := make([]*model.TestFailureAnalysis, 0, pageSize)
	var nextCursor datastore.RawCursor
	it := datastore.RunQuery[*model.TestFailureAnalysis](c, q)
	for tfa, err := range it.Results {
		if err != nil {
			logging.Errorf(c, "%s", err.Error())
			return nil, status.Error(codes.Internal, err.Error())
		}
		tfas = append(tfas, tfa)

		// Check whether the page size limit has been reached
		if len(tfas) == pageSize {
			nextCursor, err = it.Cursor()
			if err != nil {
				logging.Errorf(c, "%s", err.Error())
				return nil, status.Error(codes.Internal, err.Error())
			}
			break
		}
	}

	// Construct the next page token.
	nextPageToken, err := listTestAnalysesPageTokenVault.PageToken(c, nextCursor)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	// Get the result for each test failure analysis.
	analyses := make([]*pb.TestAnalysis, len(tfas))
	err = parallel.FanOutIn(func(workC chan<- func() error) {
		for i, tfa := range tfas {
			// Assign to local variables.
			workC <- func() error {
				analysis, err := protoutil.TestFailureAnalysisToPb(c, tfa, mask)
				if err != nil {
					err = errors.Fmt("test failure analysis to pb: %w", err)
					logging.Errorf(c, "Could not get analysis data for analysis %d: %s", tfa.ID, err)
					return err
				}
				analyses[i] = analysis
				return nil
			}
		}
	})
	if err != nil {
		logging.Errorf(c, err.Error())
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.ListTestAnalysesResponse{
		Analyses:      analyses,
		NextPageToken: nextPageToken,
	}, nil
}

func (server *AnalysesServer) GetTestAnalysis(c context.Context, req *pb.GetTestAnalysisRequest) (*pb.TestAnalysis, error) {
	c, err := server.ACL(c, "GetTestAnalysis", req)
	if err != nil {
		return nil, err
	}
	if req.AnalysisId <= 0 {
		return nil, status.Errorf(codes.InvalidArgument, "analysis_id must be positive")
	}
	c = loggingutil.SetAnalysisID(c, req.AnalysisId)

	// By default, returning all fields.
	fieldMask := req.Fields
	if fieldMask == nil {
		fieldMask = defaultFieldMask()
	}
	mask, err := mask.FromFieldMask(fieldMask, &pb.TestAnalysis{}, mask.AdvancedSemantics())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "from field mask: %s", err)
	}

	tfa, err := datastoreutil.GetTestFailureAnalysis(c, req.AnalysisId)
	if err != nil {
		if errors.Is(err, datastore.ErrNoSuchEntity) {
			logging.Errorf(c, err.Error())
			return nil, status.Errorf(codes.NotFound, "analysis not found: %v", err)
		}
		err = errors.Fmt("get test failure analysis: %w", err)
		logging.Errorf(c, err.Error())
		return nil, status.Error(codes.Internal, err.Error())
	}
	result, err := protoutil.TestFailureAnalysisToPb(c, tfa, mask)
	if err != nil {
		err = errors.Fmt("test failure analysis to pb: %w", err)
		logging.Errorf(c, err.Error())
		return nil, status.Error(codes.Internal, err.Error())
	}
	return result, nil
}

func (server *AnalysesServer) BatchGetTestAnalyses(c context.Context, req *pb.BatchGetTestAnalysesRequest) (res *pb.BatchGetTestAnalysesResponse, err error) {
	c, aclErr := server.ACL(c, "BatchGetTestAnalyses", req)
	if aclErr != nil {
		return nil, aclErr
	}
	c, ts := tracing.Start(c, "go.chromium.org/luci/bisection/server/analyses.BatchGetTestAnalyses")
	defer func() { tracing.End(ts, err) }()

	// Adding a time value to the context when we are logging, so we know
	// what request we are logging, because we may process many requests at the same time.
	// We can also add hash of the request, or other information about the requests,
	// but it is not neccessary for now.
	c = logging.SetField(c, "request_time_unix_millis", time.Now().UnixMilli())

	// Validate request.
	if err := validateBatchGetTestAnalysesRequest(req); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	// By default, returning all fields.
	fieldMask := req.Fields
	if fieldMask == nil {
		fieldMask = defaultFieldMask()
	}
	tfamask, err := mask.FromFieldMask(fieldMask, &pb.TestAnalysis{}, mask.AdvancedSemantics())
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "from field mask: %s", err)
	}

	// For test failures that have source position specified, we do not need to query LUCI Analysis.
	// We only need to query LUCI Analysis for test failures that do not have source position specified.
	luciAnalysisRequests := []*pb.BatchGetTestAnalysesRequest_TestFailureIdentifier{}
	for _, tf := range req.TestFailures {
		if tf.SourcePosition == 0 {
			luciAnalysisRequests = append(luciAnalysisRequests, tf)
		}
	}

	// Query Changepoint analysis.
	changePointResults := map[string]*analysispb.TestVariantBranch{}
	if len(luciAnalysisRequests) > 0 {
		logging.Infof(c, "Start querying changepoint analysis for %d test failures", len(luciAnalysisRequests))
		client, err := analysis.NewTestVariantBranchesClient(c, server.LUCIAnalysisHost, req.Project)
		if err != nil {
			return nil, errors.Fmt("create LUCI Analysis client: %w", err)
		}

		tvbRequest := &analysispb.BatchGetTestVariantBranchRequest{}
		for _, tf := range luciAnalysisRequests {
			tvbRequest.Names = append(tvbRequest.Names, fmt.Sprintf("projects/%s/tests/%s/variants/%s/refs/%s", req.Project, url.PathEscape(tf.TestId), tf.VariantHash, tf.RefHash))
		}
		cpr, err := client.BatchGet(c, tvbRequest)
		if err != nil {
			code := status.Code(err)
			if code == codes.PermissionDenied {
				logging.Fields{
					"Project": req.Project,
				}.Warningf(c, "User requested test analyses for project %q, but obtained permission denied from LUCI Analysis while trying to read test variant branches (project may not exist).", req.Project)

				// Project does not exist (or this LUCI Bisection deployment
				// does not have access). Return an empty set of results.
				return &pb.BatchGetTestAnalysesResponse{
					TestAnalyses: make([]*pb.TestAnalysis, len(req.TestFailures)),
				}, nil
			} else {
				return nil, status.Errorf(codes.Internal, "read changepoint analysis: %s", err)
			}
		}
		logging.Infof(c, "Changepoint analysis returns %d results", len(cpr.TestVariantBranches))
		for i, tf := range luciAnalysisRequests {
			key := fmt.Sprintf("%s-%s-%s", tf.TestId, tf.VariantHash, tf.RefHash)
			changePointResults[key] = cpr.TestVariantBranches[i]
		}
	}

	result := make([]*pb.TestAnalysis, len(req.TestFailures))
	err = parallel.FanOutIn(func(workC chan<- func() error) {
		for i, tf := range req.TestFailures {
			workC <- func() error {
				var cpr *analysispb.TestVariantBranch
				if tf.SourcePosition == 0 {
					key := fmt.Sprintf("%s-%s-%s", tf.TestId, tf.VariantHash, tf.RefHash)
					cpr = changePointResults[key]
				}
				tfaProto, err := retrieveTestAnalysis(c, req.Project, tf, cpr, tfamask)
				if err != nil {
					return errors.Fmt("retrieve test analysis: %w", err)
				}
				result[i] = tfaProto
				return nil
			}
		}
	})

	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.BatchGetTestAnalysesResponse{
		TestAnalyses: result,
	}, nil
}

func retrieveTestAnalysis(ctx context.Context, project string, tf *pb.BatchGetTestAnalysesRequest_TestFailureIdentifier, changepointResult *analysispb.TestVariantBranch, tfamask *mask.Mask) (analysis *pb.TestAnalysis, err error) {
	ctx, ts := tracing.Start(ctx, "go.chromium.org/luci/bisection/server/analyses.retrieveTestAnalysis", attribute.String("test_id", tf.TestId), attribute.String("ref_hash", tf.RefHash), attribute.String("variant_hash", tf.VariantHash))
	defer func() { tracing.End(ts, err) }()
	logging.Infof(ctx, "Start getting test failures for test_id = %q refHash = %q variantHash = %q", tf.TestId, tf.RefHash, tf.VariantHash)
	tfs, err := datastoreutil.GetTestFailures(ctx, project, tf.TestId, tf.RefHash, tf.VariantHash)
	if err != nil {
		return nil, errors.Fmt("get test failures: %w", err)
	}
	if len(tfs) == 0 {
		return nil, nil
	}

	var testFailure *model.TestFailure
	if tf.SourcePosition > 0 {
		// If source position is specified, we find the test failure that has the source position
		// within its regression range.
		for _, t := range tfs {
			if !t.IsDiverged && tf.SourcePosition >= t.RegressionStartPosition && tf.SourcePosition <= t.RegressionEndPosition {
				testFailure = t
				break
			}
		}
	} else {
		// If source position is not specified, we find the latest test failure.
		sort.Slice(tfs, func(i, j int) bool {
			return tfs[i].RegressionStartPosition > tfs[j].RegressionStartPosition
		})
		testFailure = tfs[0]
		if testFailure.IsDiverged {
			// Do not return test analysis if diverged.
			// Because diverged test failure is considered excluded from the test analyses.
			return nil, nil
		}
		ongoing, reason := isTestFailureDeterministicallyOngoing(testFailure, changepointResult)
		// Do not return the test analysis if the failure is not ongoing.
		if !ongoing {
			logging.Infof(ctx, "no bisection returned for test %s %s %s because %s", tf.TestId, tf.VariantHash, tf.RefHash, reason)
			return nil, nil
		}
	}

	if testFailure == nil {
		return nil, nil
	}

	// Return the test analysis that analyze this test failure.
	tfa, err := datastoreutil.GetTestFailureAnalysis(ctx, testFailure.AnalysisKey.IntID())
	if err != nil {
		return nil, errors.Fmt("get test failure analysis: %w", err)
	}
	tfaProto, err := protoutil.TestFailureAnalysisToPb(ctx, tfa, tfamask)
	if err != nil {
		return nil, errors.Fmt("convert test failure analysis to protobuf: %w", err)
	}
	logging.Infof(ctx, "Finished getting test failures for test_id = %q refHash = %q variantHash = %q", tf.TestId, tf.RefHash, tf.VariantHash)
	return tfaProto, nil
}

// IsTestFailureDeterministicallyOngoing returns a boolean which indicate whether
// a test failure is still deterministically failing.
// It also returns a string to explain why it is not deterministically failing.
func isTestFailureDeterministicallyOngoing(tf *model.TestFailure, changepointResult *analysispb.TestVariantBranch) (bool, string) {
	if changepointResult == nil {
		return false, "changepoint is not found"
	}
	segments := changepointResult.Segments
	if len(segments) < 2 {
		return false, "not deterministically failing"
	}
	curSegment := segments[0]
	prevSegment := segments[1]
	// The latest failure is not deterministically failing, return false.
	if curSegment.Counts.TotalResults != curSegment.Counts.UnexpectedResults {
		return false, "not deterministically failing"
	}
	// If the test failure is still ongoing, the regression range of the failure
	// on record should equal or contain the current regression range of
	// the latest segment in changepoint analysis.
	// Because the regression range of deterministic failure obtained from changepoint analysis
	// only shrinks or stays the same over time.
	if (curSegment.StartPosition <= tf.RegressionEndPosition) &&
		(prevSegment.EndPosition >= tf.RegressionStartPosition) {
		return true, ""
	}
	return false, "latest bisected failure is not ongoing"
}

// analysisPrefetch holds child Datastore entities fetched in parallel for a
// CompileFailureAnalysis so GetAnalysisResult can assemble the response without
// redundant or sequential Datastore round-trips.
type analysisPrefetch struct {
	failedBuild        *model.LuciFailedBuild
	failedBuildErr     error
	genaiAnalysis      *model.CompileGenAIAnalysis
	genaiErr           error
	nsa                *model.CompileNthSectionAnalysis
	nsaErr             error
	suspectsErr        error
	suspectsByKey      map[string]*model.Suspect
	suspectsByParent   map[string][]*model.Suspect
	reruns             []*model.SingleRerun
	rerunsErr          error
	lastRerunByBuildID map[int64]*model.SingleRerun
}

func prefetchAnalysisData(c context.Context, analysis *model.CompileFailureAnalysis, prefetchedBuild *model.LuciFailedBuild, buildPrefetched bool) *analysisPrefetch {
	p := &analysisPrefetch{
		failedBuild: prefetchedBuild,
	}
	var allSuspects []*model.Suspect
	var wg sync.WaitGroup
	if !buildPrefetched && analysis.CompileFailure != nil && analysis.CompileFailure.Parent() != nil {
		bbid := analysis.CompileFailure.Parent().IntID()
		wg.Go(func() {
			p.failedBuild, p.failedBuildErr = datastoreutil.GetBuild(c, bbid)
		})
	}
	wg.Go(func() {
		p.genaiAnalysis, p.genaiErr = datastoreutil.GetGenAIAnalysis(c, analysis)
	})
	wg.Go(func() {
		p.nsa, p.nsaErr = datastoreutil.GetNthSectionAnalysis(c, analysis)
	})
	wg.Go(func() {
		allSuspects, p.suspectsErr = datastoreutil.SuspectsForAnalysis(c, analysis)
	})
	wg.Go(func() {
		p.reruns, p.rerunsErr = datastoreutil.GetRerunsForAnalysis(c, analysis)
	})
	wg.Wait()

	if p.suspectsErr == nil {
		p.suspectsByKey = make(map[string]*model.Suspect, len(allSuspects))
		p.suspectsByParent = make(map[string][]*model.Suspect)
		for _, s := range allSuspects {
			p.suspectsByKey[datastore.KeyForObj(c, s).Encode()] = s
			if s.ParentAnalysis != nil {
				parentKey := s.ParentAnalysis.Encode()
				p.suspectsByParent[parentKey] = append(p.suspectsByParent[parentKey], s)
			}
		}
	}

	// GetRerunsForAnalysis orders by start_time ascending, so iterating in order
	// records the latest SingleRerun per CompileRerunBuild ID.
	p.lastRerunByBuildID = make(map[int64]*model.SingleRerun, len(p.reruns))
	if p.rerunsErr == nil {
		for _, r := range p.reruns {
			if r.RerunBuild != nil {
				p.lastRerunByBuildID[r.RerunBuild.IntID()] = r
			}
		}
	}
	return p
}

func selectSingleSuspect(c context.Context, suspects []*model.Suspect, analysisLabel string) *model.Suspect {
	if len(suspects) == 0 {
		return nil
	}
	if len(suspects) > 1 {
		logging.Warningf(c, "%s has more than 1 suspect %d", analysisLabel, len(suspects))
	}
	return suspects[0]
}

// GetAnalysisResult returns an analysis for pRPC from CompileFailureAnalysis
func GetAnalysisResult(c context.Context, analysis *model.CompileFailureAnalysis) (*pb.Analysis, error) {
	return buildAnalysisResult(c, analysis, nil, false)
}

func buildAnalysisResult(c context.Context, analysis *model.CompileFailureAnalysis, prefetchedBuild *model.LuciFailedBuild, buildPrefetched bool) (*pb.Analysis, error) {
	result := &pb.Analysis{
		AnalysisId:      analysis.Id,
		Status:          analysis.Status,
		RunStatus:       analysis.RunStatus,
		CreatedTime:     timestamppb.New(analysis.CreateTime),
		FirstFailedBbid: analysis.FirstFailedBuildId,
		LastPassedBbid:  analysis.LastPassedBuildId,
	}

	if analysis.HasEnded() {
		result.EndTime = timestamppb.New(analysis.EndTime)
	}

	prefetched := prefetchAnalysisData(c, analysis, prefetchedBuild, buildPrefetched)

	// Populate Builder and BuildFailureType data
	if prefetched.failedBuildErr != nil {
		return nil, prefetched.failedBuildErr
	}
	if prefetched.failedBuild != nil {
		result.Builder = &buildbucketpb.BuilderID{
			Project: prefetched.failedBuild.Project,
			Bucket:  prefetched.failedBuild.Bucket,
			Builder: prefetched.failedBuild.Builder,
		}
		result.BuildFailureType = prefetched.failedBuild.BuildFailureType
	}

	if prefetched.genaiErr != nil {
		logging.Errorf(c, "Failed to get GenAI result for analysis %d: %s", analysis.Id, prefetched.genaiErr)
	} else if prefetched.genaiAnalysis != nil {
		if prefetched.suspectsErr != nil {
			logging.Errorf(c, "Failed to get suspect from datastore: %s", prefetched.suspectsErr)
		} else {
			suspect := selectSingleSuspect(
				c,
				prefetched.suspectsByParent[datastore.KeyForObj(c, prefetched.genaiAnalysis).Encode()],
				"genaiAnalysis",
			)
			pbGenAIResult := &pb.GenAiAnalysisResult{
				Status:    prefetched.genaiAnalysis.Status,
				StartTime: timestamppb.New(prefetched.genaiAnalysis.StartTime),
			}

			if suspect != nil {
				pbSuspect := &pb.GenAiSuspect{
					Commit:          &suspect.GitilesCommit,
					ReviewUrl:       suspect.ReviewUrl,
					ReviewTitle:     suspect.ReviewTitle,
					Justification:   suspect.Justification,
					ConfidenceScore: int32(suspect.Score),
					SubCommit:       suspect.SubCommit,
				}
				verificationDetails, err := constructSuspectVerificationDetails(c, suspect, prefetched.lastRerunByBuildID)
				if err != nil {
					return nil, errors.Fmt("couldn't constructSuspectVerificationDetails: %w", err)
				}
				pbSuspect.VerificationDetails = verificationDetails
				pbGenAIResult.Suspect = pbSuspect
			}

			if prefetched.genaiAnalysis.HasEnded() {
				pbGenAIResult.EndTime = timestamppb.New(prefetched.genaiAnalysis.EndTime)
			}
			result.GenAiResult = pbGenAIResult
		}
	}

	// Get culprits, reusing suspects already loaded under the analysis entity
	// group and batch-fetching any remaining culprits as a fallback.
	culpritSuspects := make([]*model.Suspect, len(analysis.VerifiedCulprits))
	var missingCulprits []*model.Suspect
	var missingIndices []int
	for i, culprit := range analysis.VerifiedCulprits {
		if s, ok := prefetched.suspectsByKey[culprit.Encode()]; ok {
			culpritSuspects[i] = s
			continue
		}
		s := &model.Suspect{
			Id:             culprit.IntID(),
			ParentAnalysis: culprit.Parent(),
		}
		missingCulprits = append(missingCulprits, s)
		missingIndices = append(missingIndices, i)
	}
	if len(missingCulprits) > 0 {
		if err := datastore.Get(c, missingCulprits); err != nil {
			return nil, err
		}
		for idx, s := range missingCulprits {
			culpritSuspects[missingIndices[idx]] = s
		}
	}

	culprits := make([]*pb.Culprit, len(culpritSuspects))
	for i, suspect := range culpritSuspects {
		pbCulprit := &pb.Culprit{
			Commit:      &suspect.GitilesCommit,
			ReviewUrl:   suspect.ReviewUrl,
			ReviewTitle: suspect.ReviewTitle,
		}

		// Add suspect verification details for the culprit
		verificationDetails, err := constructSuspectVerificationDetails(c, suspect, prefetched.lastRerunByBuildID)
		if err != nil {
			return nil, err
		}
		pbCulprit.VerificationDetails = verificationDetails
		pbCulprit.CulpritAction = protoutil.CulpritActionsForSuspect(suspect)
		culprits[i] = pbCulprit
	}
	result.Culprits = culprits

	nthSectionResult, err := buildNthSectionResult(c, analysis, prefetched)
	if err != nil {
		// If fetching nthSection analysis result failed for some reasons, print
		// out the error, but we still continue.
		logging.Errorf(c, "getNthSectionResult for analysis %d: %s", analysis.Id, err)
	} else {
		result.NthSectionResult = nthSectionResult
	}

	// TODO (nqmtuan): add culprit actions for:
	//     * commenting on related bugs

	return result, nil
}

func buildNthSectionResult(c context.Context, cfa *model.CompileFailureAnalysis, prefetched *analysisPrefetch) (*pb.NthSectionAnalysisResult, error) {
	if prefetched.nsaErr != nil {
		return nil, errors.Fmt("getting nthsection analysis: %w", prefetched.nsaErr)
	}
	nsa := prefetched.nsa
	if nsa == nil {
		return nil, nil
	}
	if nsa.BlameList == nil {
		return nil, errors.New("couldn't find blamelist")
	}
	result := &pb.NthSectionAnalysisResult{
		Status:    nsa.Status,
		StartTime: timestamppb.New(nsa.StartTime),
		BlameList: nsa.BlameList,
	}
	if nsa.HasEnded() {
		result.EndTime = timestamppb.New(nsa.EndTime)
	}

	if prefetched.rerunsErr != nil {
		return nil, prefetched.rerunsErr
	}

	for _, rerun := range prefetched.reruns {
		rerunResult := &pb.SingleRerun{
			StartTime: timestamppb.New(rerun.StartTime),
			RerunResult: &pb.RerunResult{
				RerunStatus: rerun.Status,
			},
			Bbid:   rerun.RerunBuild.IntID(),
			Commit: &rerun.GitilesCommit,
			Type:   string(rerun.Type),
		}
		if rerun.HasEnded() {
			rerunResult.EndTime = timestamppb.New(rerun.EndTime)
		}
		index, err := findRerunIndexInBlameList(rerun, nsa.BlameList)
		if err != nil {
			// There is only one case where we cannot find the rerun in blamelist
			// It is when the rerun is part of the culprit verification and is
			// the "last pass" revision.
			// In this case, we should just log and continue, and the run will appear
			// as part of culprit verification component.
			logging.Warningf(c, "couldn't find index for rerun: %s", err)
			continue
		}
		rerunResult.Index = strconv.FormatInt(int64(index), 10)
		result.Reruns = append(result.Reruns, rerunResult)
	}

	// Find remaining regression range using pre-fetched reruns.
	snapshot := nthsection.CreateSnapshotWithReruns(nsa, prefetched.reruns)

	ff, lp, err := snapshot.GetCurrentRegressionRange()
	// GetCurrentRegressionRange return error if the regression is invalid
	// We don't want to return the error here, but just continue
	if err != nil {
		// Log as Debugf because it is not exactly an error, but just a state of the analysis
		logging.Debugf(c, "getCurrentRegressionRange: %s", err)
	} else {
		result.RemainingNthSectionRange = &pb.RegressionRange{
			FirstFailed: getCommitFromIndex(ff, nsa.BlameList, cfa),
			LastPassed:  getCommitFromIndex(lp, nsa.BlameList, cfa),
		}
	}

	// Find suspect from pre-fetched suspects, falling back to Datastore if needed.
	var suspect *model.Suspect
	if nsa.Suspect != nil {
		if s, ok := prefetched.suspectsByKey[nsa.Suspect.Encode()]; ok {
			suspect = s
		} else {
			suspect, err = datastoreutil.GetSuspectForNthSectionAnalysis(c, nsa)
			if err != nil {
				return nil, err
			}
		}
	} else {
		if prefetched.suspectsErr != nil {
			return nil, prefetched.suspectsErr
		}
		suspect = selectSingleSuspect(
			c,
			prefetched.suspectsByParent[datastore.KeyForObj(c, nsa).Encode()],
			"nthsectionAnalysis",
		)
	}
	if suspect != nil {
		pbSuspect := &pb.NthSectionSuspect{
			GitilesCommit: &suspect.GitilesCommit,
			ReviewUrl:     suspect.ReviewUrl,
			ReviewTitle:   suspect.ReviewTitle,
			Commit:        &suspect.GitilesCommit,
		}

		verificationDetails, err := constructSuspectVerificationDetails(c, suspect, prefetched.lastRerunByBuildID)
		if err != nil {
			return nil, errors.Fmt("couldn't constructSuspectVerificationDetails: %w", err)
		}
		pbSuspect.VerificationDetails = verificationDetails
		result.Suspect = pbSuspect
	}

	return result, nil
}

func findRerunIndexInBlameList(rerun *model.SingleRerun, blamelist *pb.BlameList) (int32, error) {
	for i, commit := range blamelist.Commits {
		if commit.Commit == rerun.GitilesCommit.Id {
			return int32(i), nil
		}
	}
	return -1, fmt.Errorf("couldn't find index for rerun %d", rerun.Id)
}

func getCommitFromIndex(index int, blamelist *pb.BlameList, cfa *model.CompileFailureAnalysis) *buildbucketpb.GitilesCommit {
	return &buildbucketpb.GitilesCommit{
		Id:      blamelist.Commits[index].Commit,
		Host:    cfa.InitialRegressionRange.FirstFailed.Host,
		Project: cfa.InitialRegressionRange.FirstFailed.Project,
		Ref:     cfa.InitialRegressionRange.FirstFailed.Ref,
	}
}

// constructSingleRerun constructs a pb.SingleRerun using pre-fetched reruns
// when available, falling back to Datastore on a cache miss.
func constructSingleRerun(c context.Context, rerunBBID int64, lastRerunByBuildID map[int64]*model.SingleRerun) (*pb.SingleRerun, error) {
	singleRerun, ok := lastRerunByBuildID[rerunBBID]
	if !ok {
		var err error
		singleRerun, err = datastoreutil.GetLastRerunForRerunBuild(c, &model.CompileRerunBuild{Id: rerunBBID})
		if err != nil {
			return nil, errors.Fmt("failed getting single rerun: %w", err)
		}
		if lastRerunByBuildID != nil {
			lastRerunByBuildID[rerunBBID] = singleRerun
		}
	}

	result := &pb.SingleRerun{
		StartTime: timestamppb.New(singleRerun.StartTime),
		Bbid:      rerunBBID,
		RerunResult: &pb.RerunResult{
			RerunStatus: singleRerun.Status,
		},
		Commit: &singleRerun.GitilesCommit,
	}
	if singleRerun.HasEnded() {
		result.EndTime = timestamppb.New(singleRerun.EndTime)
	}
	return result, nil
}

// constructSuspectVerificationDetails constructs a pb.SuspectVerificationDetails for the given suspect
func constructSuspectVerificationDetails(c context.Context, suspect *model.Suspect, lastRerunByBuildID map[int64]*model.SingleRerun) (*pb.SuspectVerificationDetails, error) {
	// Add the current verification status
	verificationDetails := &pb.SuspectVerificationDetails{
		Status: string(suspect.VerificationStatus),
	}

	// Add rerun details for the suspect commit
	if suspect.SuspectRerunBuild != nil {
		singleRerun, err := constructSingleRerun(c, suspect.SuspectRerunBuild.IntID(), lastRerunByBuildID)
		if err != nil {
			return nil, errors.Fmt("failed getting verification rerun for suspect commit: %w", err)
		}
		verificationDetails.SuspectRerun = singleRerun
	}

	// Add rerun details for the parent commit of suspect
	if suspect.ParentRerunBuild != nil {
		singleRerun, err := constructSingleRerun(c, suspect.ParentRerunBuild.IntID(), lastRerunByBuildID)
		if err != nil {
			return nil, errors.Fmt("failed getting verification rerun for parent commit of suspect: %w", err)
		}
		verificationDetails.ParentRerun = singleRerun
	}

	return verificationDetails, nil
}

func validateBuildFailureBBID(bf *pb.BuildFailure) error {
	if bf == nil {
		return status.Errorf(codes.InvalidArgument, "BuildFailure must not be empty")
	}
	bbid := bf.GetBbid()
	if bbid == 0 {
		return status.Errorf(codes.InvalidArgument, "BuildFailure bbid must not be empty")
	}
	if bbid < 0 {
		return status.Errorf(codes.InvalidArgument, "BuildFailure bbid must be positive")
	}
	return nil
}

// verifyBuildGetPermission verifies that the caller has buildbucket.builds.get
// permission on the requested build's <project>:<bucket> realm.
// It returns codes.NotFound when the caller lacks permission (matching the
// build-not-found case) to avoid leaking whether a build exists.
func verifyBuildGetPermission(c context.Context, bbid int64) (*buildbucketpb.BuilderID, error) {
	build, err := buildbucket.GetBuild(c, bbid, &buildbucketpb.BuildMask{
		Fields: &fieldmaskpb.FieldMask{
			Paths: []string{"id", "builder"},
		},
	})
	if err != nil {
		code := status.Code(err)
		switch code {
		case codes.NotFound:
			return nil, status.Error(codes.NotFound, "build not found")
		case codes.Canceled:
			return nil, status.Error(codes.Canceled, "request canceled")
		case codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted:
			logging.Errorf(c, "Transient error fetching build %d from Buildbucket: %s", bbid, err)
			return nil, status.Error(code, "failed to verify access to build")
		default:
			logging.Errorf(c, "Failed to fetch build %d from Buildbucket: %s", bbid, err)
			return nil, status.Error(codes.Internal, "failed to verify access to build")
		}
	}

	project := build.GetBuilder().GetProject()
	bucket := build.GetBuilder().GetBucket()
	if project == "" || bucket == "" {
		logging.Errorf(c, "Build %d has empty project or bucket", bbid)
		return nil, status.Error(codes.Internal, "failed to verify access to build")
	}
	realm := realms.Join(project, bucket)
	switch allowed, err := auth.HasPermission(c, bbperms.BuildsGet, realm, nil); {
	case err != nil:
		logging.Errorf(c, "Failed to check permission %s in realm %q for build %d: %s", bbperms.BuildsGet, realm, bbid, err)
		return nil, status.Error(codes.Internal, "failed to check permission")
	case !allowed:
		// Return NotFound instead of PermissionDenied to avoid leaking whether
		// the build exists.
		return nil, status.Error(codes.NotFound, "build not found")
	}
	return build.GetBuilder(), nil
}

// verifyQueryAnalysisPermissions verifies that the caller has permission to
// query analyses for the requested build.
func (server *AnalysesServer) verifyQueryAnalysisPermissions(c context.Context, req *pb.QueryAnalysisRequest) (context.Context, error) {
	c, err := server.ACL(c, "QueryAnalysis", req)
	if err != nil {
		return nil, err
	}

	// Only perform validation that is necessary for performing authorization
	// checks; full request validation occurs after these checks pass.
	if err := validateBuildFailureBBID(req.GetBuildFailure()); err != nil {
		return nil, err
	}

	// TODO(b/537393319): This is a temporary solution to resolve the
	// vulnerability flagged in b/537393319. The long-term solution should
	// set up an access model for LUCI Bisection resources.
	if _, err := verifyBuildGetPermission(c, req.BuildFailure.GetBbid()); err != nil {
		return nil, err
	}
	return c, nil
}

// validateQueryAnalysisRequest checks if the request is valid.
func validateQueryAnalysisRequest(req *pb.QueryAnalysisRequest) error {
	if err := validateBuildFailureBBID(req.GetBuildFailure()); err != nil {
		return err
	}
	// Include "generate_build_files" failures as well.
	if req.BuildFailure.FailedStepName != "compile" && req.BuildFailure.FailedStepName != "generate_build_files" {
		return status.Errorf(codes.InvalidArgument, "failed_step_name: only compile and generate_build_files are supported")
	}
	return nil
}

// verifyTriggerAnalysisPermissions verifies that the caller has permission to
// trigger an analysis for the requested build.
func (server *AnalysesServer) verifyTriggerAnalysisPermissions(c context.Context, req *pb.TriggerAnalysisRequest) (context.Context, *buildbucketpb.BuilderID, error) {
	c, err := server.ACL(c, "TriggerAnalysis", req)
	if err != nil {
		return nil, nil, err
	}

	// Only perform validation that is necessary for performing authorization
	// checks; full request validation occurs after these checks pass.
	if err := validateBuildFailureBBID(req.GetBuildFailure()); err != nil {
		return nil, nil, err
	}

	// TODO(b/537393319): This is a temporary solution to resolve the
	// vulnerability flagged in b/537393319. The long-term solution should
	// set up an access model for LUCI Bisection resources.
	builder, err := verifyBuildGetPermission(c, req.BuildFailure.GetBbid())
	if err != nil {
		return nil, nil, err
	}
	return c, builder, nil
}

// validateTriggerAnalysisRequest checks if the request is valid.
func validateTriggerAnalysisRequest(req *pb.TriggerAnalysisRequest) error {
	if err := validateBuildFailureBBID(req.GetBuildFailure()); err != nil {
		return err
	}
	// Only "generate_build_files" and "compile" failures are allowed.
	if req.BuildFailure.FailedStepName != "compile" && req.BuildFailure.FailedStepName != "generate_build_files" {
		return status.Errorf(codes.InvalidArgument, "only compile and generate_build_files failures are supported")
	}
	return nil
}

// ListAnalyses returns existing analyses
func (server *AnalysesServer) ListAnalyses(c context.Context, req *pb.ListAnalysesRequest) (*pb.ListAnalysesResponse, error) {
	c, err := server.ACL(c, "ListAnalyses", req)
	if err != nil {
		return nil, err
	}
	// Temporarily allow empty project (default to "chromium").
	// TODO: this can be removed once UI is updated to always provide the project.
	if req.Project == "" {
		req.Project = "chromium"
	}
	// Validate the request
	if err := validateListAnalysesRequest(req); err != nil {
		return nil, err
	}

	// Decode cursor from page token
	cursor, err := listAnalysesPageTokenVault.Cursor(c, req.PageToken)
	switch err {
	case pagination.ErrInvalidPageToken:
		return nil, status.Errorf(codes.InvalidArgument, "Invalid page token")
	case nil:
		// Continue
	default:
		return nil, status.Error(codes.Internal, err.Error())
	}

	// Override the page size if necessary
	pageSize := int(listAnalysesPageSizeLimiter.Adjust(req.PageSize))

	project := req.Project

	var q *datastore.Query
	var isQueryForChromium bool

	if project == "chromium" {
		// legacy chromium entries doesn't have a project set, query all and filter in memory.
		q = datastore.NewQuery("CompileFailureAnalysis").Order("-create_time").Start(cursor)
		isQueryForChromium = true
	} else {
		q = datastore.NewQuery("CompileFailureAnalysis").Eq("project", project).Order("-create_time").Start(cursor)
	}

	// Query datastore for compile failure analyses
	compileFailureAnalyses := make([]*model.CompileFailureAnalysis, 0, pageSize)
	var nextCursor datastore.RawCursor
	itCompile := datastore.RunQuery[*model.CompileFailureAnalysis](c, q)
	for compileFailureAnalysis, err := range itCompile.Results {
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
		// TODO(2026-07-11): remove this in-memory filter.
		if isQueryForChromium && compileFailureAnalysis.Project != "" && compileFailureAnalysis.Project != "chromium" {
			continue
		}
		compileFailureAnalyses = append(compileFailureAnalyses, compileFailureAnalysis)

		// Check whether the page size limit has been reached
		if len(compileFailureAnalyses) == pageSize {
			nextCursor, err = itCompile.Cursor()
			if err != nil {
				return nil, status.Error(codes.Internal, err.Error())
			}
			break
		}
	}

	// Construct the next page token
	nextPageToken, err := listAnalysesPageTokenVault.PageToken(c, nextCursor)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	// Batch-fetch LuciFailedBuild entities for all analyses in the page.
	bbids := make([]int64, 0, len(compileFailureAnalyses))
	for _, cfa := range compileFailureAnalyses {
		if cfa.CompileFailure != nil && cfa.CompileFailure.Parent() != nil {
			bbids = append(bbids, cfa.CompileFailure.Parent().IntID())
		}
	}
	failedBuildsByID, err := datastoreutil.Builds(c, bbids)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "getting failed builds: %v", err)
	}

	// Get the result for each compile failure analysis.
	// Cap outer concurrency because each buildAnalysisResult issues 4 Datastore
	// queries in parallel; with up to 200 analyses per page, 25 workers bounds
	// in-flight Datastore RPCs to at most 100 while finishing default 50-item
	// pages in 2 waves.
	const maxListAnalysesWorkers = 25
	analyses := make([]*pb.Analysis, len(compileFailureAnalyses))
	err = parallel.WorkPool(maxListAnalysesWorkers, func(workC chan<- func() error) {
		for i, compileFailureAnalysis := range compileFailureAnalyses {
			workC <- func() error {
				var prefetchedBuild *model.LuciFailedBuild
				if compileFailureAnalysis.CompileFailure != nil && compileFailureAnalysis.CompileFailure.Parent() != nil {
					prefetchedBuild = failedBuildsByID[compileFailureAnalysis.CompileFailure.Parent().IntID()]
				}
				analysis, err := buildAnalysisResult(c, compileFailureAnalysis, prefetchedBuild, true)
				if err != nil {
					logging.Errorf(c, "Could not get analysis data for analysis %d: %s",
						compileFailureAnalysis.Id, err)
					return err
				}
				analyses[i] = analysis
				return nil
			}
		}
	})
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}

	return &pb.ListAnalysesResponse{
		Analyses:      analyses,
		NextPageToken: nextPageToken,
	}, nil
}

// validateListAnalysesRequest checks if the request is valid.
func validateListAnalysesRequest(req *pb.ListAnalysesRequest) error {
	if req.Project == "" {
		return status.Errorf(codes.InvalidArgument, "project must not be empty")
	}
	if req.PageSize < 0 {
		return status.Errorf(codes.InvalidArgument, "Page size can't be negative")
	}

	return nil
}

// validateListTestAnalysesRequest checks if the ListTestAnalysesRequest is valid.
func validateListTestAnalysesRequest(req *pb.ListTestAnalysesRequest) error {
	if req.Project == "" {
		return status.Errorf(codes.InvalidArgument, "project must not be empty")
	}
	if req.PageSize < 0 {
		return status.Errorf(codes.InvalidArgument, "page size must not be negative")
	}
	return nil
}

func validateBatchGetTestAnalysesRequest(req *pb.BatchGetTestAnalysesRequest) error {
	// MaxTestFailures is the maximum number of test failures to be queried in one request.
	const MaxTestFailures = 100
	if err := util.ValidateProject(req.Project); err != nil {
		return errors.Fmt("project: %w", err)
	}
	if len(req.TestFailures) == 0 {
		return errors.New("test_failures: unspecified")
	}
	if len(req.TestFailures) > MaxTestFailures {
		return errors.Fmt("test_failures: no more than %v may be queried at a time", MaxTestFailures)
	}
	for i, tf := range req.TestFailures {
		if tf.GetTestId() == "" {
			return errors.Fmt("test_variants[%v]: test_id: unspecified", i)
		}
		if tf.VariantHash == "" {
			return errors.Fmt("test_variants[%v]: variant_hash: unspecified", i)
		}
		if tf.RefHash == "" {
			return errors.Fmt("test_variants[%v]: ref_hash: unspecified", i)
		}
		if tf.SourcePosition < 0 {
			return errors.Fmt("test_variants[%v]: source_position: must not be negative", i)
		}
		if err := rdbpbutil.ValidateTestID(tf.TestId, rdbpbutil.QuerySideTestIDLimitCallback); err != nil {
			return errors.Fmt("test_variants[%v].test_id: %w", i, err)
		}
		if err := util.ValidateVariantHash(tf.VariantHash); err != nil {
			return errors.Fmt("test_variants[%v].variant_hash: %w", i, err)
		}
		if err := util.ValidateRefHash(tf.RefHash); err != nil {
			return errors.Fmt("test_variants[%v].ref_hash: %w", i, err)
		}
	}
	return nil
}

func defaultFieldMask() *fieldmaskpb.FieldMask {
	return &fieldmaskpb.FieldMask{
		Paths: []string{"*"},
	}
}
