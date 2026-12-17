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

package base

import (
	"context"
	"net"
	"net/http"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	analysispb "go.chromium.org/luci/analysis/proto/v1"
	"go.chromium.org/luci/auth"
	"go.chromium.org/luci/auth/scopes"
	grpcpb "go.chromium.org/luci/buildbucket/proto/grpcpb"
	"go.chromium.org/luci/common/api/gerrit"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	gerritpb "go.chromium.org/luci/common/proto/gerrit"
	"go.chromium.org/luci/grpc/appstatus"
	"go.chromium.org/luci/grpc/prpc"
	logdog "go.chromium.org/luci/logdog/api/endpoints/coordinator/logs/v1"
	lucinotifypb "go.chromium.org/luci/luci_notify/api/service/v1"
	pb "go.chromium.org/luci/resultdb/proto/v1"
)

func (af *AuthFlags) newPRPCClient(ctx context.Context, host string) (*prpc.Client, *http.Client, error) {
	httpClient, err := af.NewHTTPClient(ctx)
	if err != nil {
		return nil, nil, errors.Fmt("failed to create http client: %w", err)
	}
	return &prpc.Client{
		C:       httpClient,
		Host:    host,
		Options: prpc.DefaultOptions(),
	}, httpClient, nil
}

// NewResultDBClient creates authenticated ResultDB and Schemas pRPC clients.
func (af *AuthFlags) NewResultDBClient(ctx context.Context, host string) (pb.ResultDBClient, pb.SchemasClient, *http.Client, error) {
	prpcClient, httpClient, err := af.newPRPCClient(ctx, host)
	if err != nil {
		return nil, nil, nil, err
	}
	return pb.NewResultDBClient(prpcClient), pb.NewSchemasClient(prpcClient), httpClient, nil
}

// NewBuildsClient creates an authenticated Buildbucket Builds pRPC client.
func (af *AuthFlags) NewBuildsClient(ctx context.Context, host string) (grpcpb.BuildsClient, *http.Client, error) {
	prpcClient, httpClient, err := af.newPRPCClient(ctx, host)
	if err != nil {
		return nil, nil, err
	}
	return grpcpb.NewBuildsClient(prpcClient), httpClient, nil
}

// NewGerritClient creates an authenticated Gerrit REST client with the required
// Gerrit OAuth scope.
func (af *AuthFlags) NewGerritClient(ctx context.Context, host string) (gerritpb.GerritClient, error) {
	if af.ParsedOpts == nil {
		return nil, errors.New("AuthFlags.Parse() must be called")
	}
	opts := *af.ParsedOpts
	opts.Scopes = scopes.GerritScopeSet()
	httpClient, err := auth.NewAuthenticator(ctx, auth.OptionalLogin, opts).Client()
	if err != nil {
		return nil, errors.Fmt("failed to create http client: %w", err)
	}
	return gerrit.NewRESTClient(httpClient, host, true)
}

// NewLogDogClient creates an authenticated LogDog Logs pRPC client restricted
// to host so OAuth credentials are never sent to another host.
func (af *AuthFlags) NewLogDogClient(ctx context.Context, host string) (logdog.LogsClient, error) {
	if af.ParsedOpts == nil {
		return nil, errors.New("AuthFlags.Parse() must be called")
	}
	hostname := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		hostname = h
	}
	if hostname == "" {
		return nil, errors.New("LogDog host must be non-empty")
	}
	opts := *af.ParsedOpts
	opts.RestrictToHosts = []string{hostname}
	httpClient, err := auth.NewAuthenticator(ctx, auth.OptionalLogin, opts).Client()
	if err != nil {
		return nil, errors.Fmt("failed to create http client: %w", err)
	}
	prpcClient := &prpc.Client{
		C:       httpClient,
		Host:    host,
		Options: prpc.DefaultOptions(),
	}
	return logdog.NewLogsClient(prpcClient), nil
}

// NewAnalysisClients creates authenticated LUCI Analysis Rules, Clusters, and TestHistory
// pRPC clients sharing a single underlying HTTP transport against host (typically
// chromeinfra.AnalysisHost, i.e. "analysis.api.luci.app").
func (af *AuthFlags) NewAnalysisClients(ctx context.Context, host string) (analysispb.RulesClient, analysispb.ClustersClient, analysispb.TestHistoryClient, error) {
	prpcClient, _, err := af.newPRPCClient(ctx, host)
	if err != nil {
		return nil, nil, nil, err
	}
	return analysispb.NewRulesClient(prpcClient), analysispb.NewClustersClient(prpcClient), analysispb.NewTestHistoryClient(prpcClient), nil
}

// NewTestHistoryClients creates authenticated LUCI Analysis TestHistory and
// TestVariantBranches pRPC clients sharing a single underlying HTTP transport
// against host (typically chromeinfra.AnalysisHost, i.e. "analysis.api.luci.app").
func (af *AuthFlags) NewTestHistoryClients(ctx context.Context, host string) (analysispb.TestHistoryClient, analysispb.TestVariantBranchesClient, error) {
	prpcClient, _, err := af.newPRPCClient(ctx, host)
	if err != nil {
		return nil, nil, err
	}
	return analysispb.NewTestHistoryClient(prpcClient), analysispb.NewTestVariantBranchesClient(prpcClient), nil
}

// NewNotifyClients creates authenticated LUCI Notify Builders and AlertGroups
// pRPC clients sharing a single underlying HTTP transport against host (typically
// chromeinfra.NotifyHost, i.e. "notify.api.luci.app").
func (af *AuthFlags) NewNotifyClients(ctx context.Context, host string) (lucinotifypb.BuildersClient, lucinotifypb.AlertGroupsClient, error) {
	prpcClient, _, err := af.newPRPCClient(ctx, host)
	if err != nil {
		return nil, nil, err
	}
	return lucinotifypb.NewBuildersClient(prpcClient), lucinotifypb.NewAlertGroupsClient(prpcClient), nil
}

// IsLegacyInvocation queries ResultDB directly to determine if an invocation is a legacy invocation
// (e.g. Fuchsia/Turquoise builds not yet migrated to ResultDB Root Invocations).
// It queries for the root invocation, and if not found, queries for the legacy invocation.
// It suppresses pRPC's Warning log when GetRootInvocation returns an expected NotFound on legacy builds.
func IsLegacyInvocation(ctx context.Context, client pb.ResultDBClient, invID string) bool {
	normalized := NormalizeInvocation(invID)
	if client == nil || normalized == "" {
		return false
	}
	probeCtx := logging.SetLevel(ctx, logging.Error)
	_, err := client.GetRootInvocation(probeCtx, &pb.GetRootInvocationRequest{
		Name: "rootInvocations/" + normalized,
	})
	if err == nil {
		return false
	}
	code := status.Code(err)
	if code == codes.Unknown {
		code = appstatus.Code(err)
	}
	if code == codes.NotFound {
		_, errLegacy := client.GetInvocation(probeCtx, &pb.GetInvocationRequest{
			Name: "invocations/" + normalized,
		})
		if errLegacy == nil {
			return true
		}
	}
	return false
}
