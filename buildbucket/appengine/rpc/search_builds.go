// Copyright 2020 The LUCI Authors.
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

package rpc

import (
	"context"

	"google.golang.org/protobuf/proto"

	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/grpc/appstatus"
	"go.chromium.org/luci/server/auth/realms"

	bb "go.chromium.org/luci/buildbucket"
	"go.chromium.org/luci/buildbucket/appengine/internal/perm"
	"go.chromium.org/luci/buildbucket/appengine/internal/search"
	"go.chromium.org/luci/buildbucket/appengine/model"
	pb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/buildbucket/protoutil"
)

// maxSearchResponseSize is the limit on the total size of the builds in a
// SearchBuilds response, in bytes of their binary encoding.
//
// A page has a limited number of builds, but their size varies a lot: it
// depends on the requested mask and on what the builds have (properties,
// steps, etc.). pRPC doesn't send a response that exceeds the response size
// limit of the client, which is 32 MiB by default. The request fails instead,
// and it keeps failing on retries. A shorter page with a page token lets the
// client proceed.
//
// The limit is that much lower than 32 MiB because of clients that ask for
// JSON. A JSON response can be up to 6 times larger than a binary one: this
// is how much a string made of characters that JSON has to escape grows, e.g.
// "\u0001" for a control character. Builds that mostly consist of steps grow
// about 3 times, due to field names, timestamps and enums.
const maxSearchResponseSize = 5 * 1024 * 1024

// validateChange validates the given Gerrit change.
func validateChange(ch *pb.GerritChange) error {
	switch {
	case ch.GetHost() == "":
		return errors.New("host is required")
	case ch.GetChange() == 0:
		return errors.New("change is required")
	case ch.GetPatchset() == 0:
		return errors.New("patchset is required")
	default:
		return nil
	}
}

// validateExperiment validates a single experiment directive
func validateExperiment(exp string, canary pb.Trinary, includeExperimental bool) (plusMinus byte, expName string, err error) {
	if len(exp) < 2 {
		err = errors.New("too short (expected [+-]$experiment_name)")
		return
	}
	plusMinus = exp[0]
	if !(plusMinus == '+' || plusMinus == '-') {
		err = errors.New("first character must be + or -")
		return
	}

	expName = exp[1:]
	if expName == bb.ExperimentBBCanarySoftware && canary != pb.Trinary_UNSET {
		err = errors.Fmt("cannot specify %q and canary in the same predicate", exp[1:])
		return
	}

	return
}

// validatePredicate validates the given build predicate.
func validatePredicate(pr *pb.BuildPredicate) error {
	if b := pr.GetBuilder(); b != nil {
		switch err := protoutil.ValidateBuilderID(b); {
		case err != nil:
			return errors.Fmt("builder: %w", err)
		case b.Bucket == "" && b.Builder != "":
			return errors.New("builder: bucket is required")
		}
	}
	for i, ch := range pr.GetGerritChanges() {
		if err := validateChange(ch); err != nil {
			return errors.Fmt("gerrit_change[%d]: %w", i, err)
		}
	}
	if c := pr.GetOutputGitilesCommit(); c != nil {
		if err := validateCommit(c); err != nil {
			return errors.Fmt("output_gitiles_commit: %w", err)
		}
	}
	if pr.GetBuild() != nil && pr.CreateTime != nil {
		return errors.New("build is mutually exclusive with create_time")
	}
	if pr.GetDescendantOf() != 0 && pr.GetChildOf() != 0 {
		return errors.New("descendant_of is mutually exclusive with child_of")
	}
	expMap := make(map[string]bool, len(pr.GetExperiments()))
	for i, exp := range pr.GetExperiments() {
		plusMinus, expName, err := validateExperiment(exp, pr.GetCanary(), pr.GetIncludeExperimental())
		if err != nil {
			return errors.Fmt("experiments[%d]: %w", i, err)
		}
		enabled := plusMinus == '+'
		if cur, has := expMap[expName]; has && cur != enabled {
			return errors.Fmt("experiments %d: experiment %q has both inclusive and exclusive filter", i, expName)
		}
		expMap[expName] = enabled
	}
	// TODO(crbug/1053813): Disallow empty predicate.
	return nil
}

// validatePageToken validates the given page token.
func validatePageToken(token string) error {
	if token != "" && !search.PageTokenRegex.MatchString(token) {
		return errors.New("invalid page_token")
	}
	return nil
}

// validateSearch validates the given request.
func validateSearch(req *pb.SearchBuildsRequest) error {
	if err := validatePageSize(req.GetPageSize()); err != nil {
		return err
	}

	if err := validatePageToken(req.GetPageToken()); err != nil {
		return err
	}

	if err := validatePredicate(req.GetPredicate()); err != nil {
		return errors.Fmt("predicate: %w", err)
	}
	return nil
}

// SearchBuilds handles a request to search for builds. Implements pb.BuildsServer.
func (*Builds) SearchBuilds(ctx context.Context, req *pb.SearchBuildsRequest) (*pb.SearchBuildsResponse, error) {
	if err := validateSearch(req); err != nil {
		return nil, appstatus.BadRequest(err)
	}
	mask, err := model.NewBuildMask("builds", req.Fields, req.Mask)
	if err != nil {
		return nil, appstatus.BadRequest(errors.Fmt("invalid mask: %w", err))
	}

	rsp, err := search.NewQuery(req).Fetch(ctx)
	if err != nil {
		return nil, err
	}

	// Remember the IDs of the builds for limitResponseSize: LoadBuildDetails
	// clears them if the mask doesn't include them.
	buildIDs := make([]int64, len(rsp.Builds))
	for i, b := range rsp.Builds {
		buildIDs[i] = b.Id
	}

	bucketPermCache := make(map[string]realms.Permission)
	err = model.LoadBuildDetails(ctx, mask, func(b *pb.Build) error {
		return perm.RedactBuild(ctx, bucketPermCache, b)
	}, rsp.Builds...)
	if err != nil {
		return nil, err
	}
	limitResponseSize(rsp, buildIDs, maxSearchResponseSize)
	return rsp, nil
}

// limitResponseSize drops builds from the end of the response until the total
// size of the remaining ones is within maxSize, and sets the next page token
// to continue the search from the first dropped build.
//
// buildIDs are the IDs of the builds in the response, in the same order. The
// builds themselves may have no IDs, depending on the mask.
//
// The first build is never dropped, whatever its size is: a response without
// builds wouldn't let the client make progress.
func limitResponseSize(rsp *pb.SearchBuildsResponse, buildIDs []int64, maxSize int) {
	size := 0
	for i, b := range rsp.Builds {
		size += proto.Size(b)
		if size > maxSize && i > 0 {
			// Let GC collect the dropped builds while the response is sent.
			clear(rsp.Builds[i:])
			rsp.Builds = rsp.Builds[:i]
			rsp.NextPageToken = search.PageToken(buildIDs[i-1])
			return
		}
	}
}
