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

// Package app provides the shared execution harness, explicit Session client
// lifecycle, and unified singleflight Cache for luci CLI subcommands.
package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"

	analysispb "go.chromium.org/luci/analysis/proto/v1"
	"go.chromium.org/luci/auth"
	"go.chromium.org/luci/auth/scopes"
	grpcpb "go.chromium.org/luci/buildbucket/proto/grpcpb"
	"go.chromium.org/luci/client/cmd/luci/base"
	gerritpb "go.chromium.org/luci/common/proto/gerrit"
	"go.chromium.org/luci/grpc/prpc"
	"go.chromium.org/luci/hardcoded/chromeinfra"
	logdogpb "go.chromium.org/luci/logdog/api/endpoints/coordinator/logs/v1"
	lucinotifypb "go.chromium.org/luci/luci_notify/api/service/v1"
	rdbpb "go.chromium.org/luci/resultdb/proto/v1"
)

// HostConfig holds backend service hostnames and endpoint overrides for a
// Session. Empty fields fall back to chromeinfra defaults.
type HostConfig struct {
	ResultDB    string
	Buildbucket string
	Analysis    string
	Notify      string
	LogDog      string
	AntsBaseURL string
}

// DefaultHostConfig returns a HostConfig populated with standard production
// LUCI service hosts. AntsBaseURL is left empty so Session.AntsBaseURL applies
// explicit HostConfig overrides ahead of ANTS_BASE_URL and base.DefaultAntsBaseURL.
func DefaultHostConfig() HostConfig {
	return HostConfig{
		ResultDB:    chromeinfra.ResultDBHost,
		Buildbucket: chromeinfra.BuildbucketHost,
		Analysis:    chromeinfra.AnalysisHost,
		Notify:      chromeinfra.NotifyHost,
	}
}

// AnalysisClients bundles LUCI Analysis pRPC clients sharing one HTTP transport.
type AnalysisClients struct {
	Rules               analysispb.RulesClient
	Clusters            analysispb.ClustersClient
	TestHistory         analysispb.TestHistoryClient
	TestVariantBranches analysispb.TestVariantBranchesClient
}

// NotifyClients bundles LUCI Notify pRPC clients sharing one HTTP transport.
type NotifyClients struct {
	Builders    lucinotifypb.BuildersClient
	AlertGroups lucinotifypb.AlertGroupsClient
}

// Session holds explicit, concurrency-safe lazy service clients, shared cache
// state, and output streams for a single CLI command invocation.
//
// Replacing context-smuggled caches and HTTP clients with an explicit Session
// makes dependencies visible and lets unit tests inject fake clients directly.
type Session struct {
	Auth  *base.AuthFlags
	Hosts HostConfig
	Cache *Cache
	Out   io.Writer
	Err   io.Writer
	Debug bool

	mu            sync.Mutex
	rdb           rdbpb.ResultDBClient
	schemas       rdbpb.SchemasClient
	builds        grpcpb.BuildsClient
	analysis      *AnalysisClients
	notify        *NotifyClients
	logdogDefault logdogpb.LogsClient
	logdog        map[string]logdogpb.LogsClient
	gerrit        map[string]gerritpb.GerritClient
	httpClient    *http.Client
	antsHTTP      *http.Client
}

// NewSession initializes a Session with default hosts, a fresh Cache, and
// non-nil output writers (defaulting to os.Stdout and os.Stderr).
func NewSession(authFlags *base.AuthFlags, hosts HostConfig, out, errOut io.Writer) *Session {
	if out == nil {
		out = os.Stdout
	}
	if errOut == nil {
		errOut = os.Stderr
	}
	return &Session{
		Auth:  authFlags,
		Hosts: mergeDefaultHosts(hosts),
		Cache: NewCache(),
		Out:   out,
		Err:   errOut,
	}
}

// ResultDB returns the lazily initialized ResultDB pRPC client.
func (s *Session) ResultDB(ctx context.Context) (rdbpb.ResultDBClient, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.rdb != nil {
		return s.rdb, nil
	}
	if err := s.initResultDBLocked(ctx); err != nil {
		return nil, err
	}
	return s.rdb, nil
}

// Schemas returns the lazily initialized ResultDB Schemas pRPC client.
func (s *Session) Schemas(ctx context.Context) (rdbpb.SchemasClient, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.schemas != nil {
		return s.schemas, nil
	}
	if err := s.initResultDBLocked(ctx); err != nil {
		return nil, err
	}
	return s.schemas, nil
}

// Builds returns the lazily initialized Buildbucket Builds pRPC client sharing
// the Session's standard HTTP transport.
func (s *Session) Builds(ctx context.Context) (grpcpb.BuildsClient, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.builds != nil {
		return s.builds, nil
	}
	prpcClient, err := s.newPRPCClientLocked(ctx, s.resultHost(s.Hosts.Buildbucket, chromeinfra.BuildbucketHost))
	if err != nil {
		return nil, fmt.Errorf("initializing Buildbucket client: %w", err)
	}
	s.builds = grpcpb.NewBuildsClient(prpcClient)
	return s.builds, nil
}

// Analysis returns lazily initialized LUCI Analysis pRPC clients sharing the
// Session's standard HTTP transport.
func (s *Session) Analysis(ctx context.Context) (*AnalysisClients, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.analysis != nil {
		return s.analysis, nil
	}
	prpcClient, err := s.newPRPCClientLocked(ctx, s.resultHost(s.Hosts.Analysis, chromeinfra.AnalysisHost))
	if err != nil {
		return nil, fmt.Errorf("initializing LUCI Analysis clients: %w", err)
	}
	s.analysis = &AnalysisClients{
		Rules:               analysispb.NewRulesClient(prpcClient),
		Clusters:            analysispb.NewClustersClient(prpcClient),
		TestHistory:         analysispb.NewTestHistoryClient(prpcClient),
		TestVariantBranches: analysispb.NewTestVariantBranchesClient(prpcClient),
	}
	return s.analysis, nil
}

// Notify returns lazily initialized LUCI Notify pRPC clients sharing the
// Session's standard HTTP transport.
func (s *Session) Notify(ctx context.Context) (*NotifyClients, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.notify != nil {
		return s.notify, nil
	}
	prpcClient, err := s.newPRPCClientLocked(ctx, s.resultHost(s.Hosts.Notify, chromeinfra.NotifyHost))
	if err != nil {
		return nil, fmt.Errorf("initializing LUCI Notify clients: %w", err)
	}
	s.notify = &NotifyClients{
		Builders:    lucinotifypb.NewBuildersClient(prpcClient),
		AlertGroups: lucinotifypb.NewAlertGroupsClient(prpcClient),
	}
	return s.notify, nil
}

// LogDog returns a lazily initialized LogDog Logs pRPC client memoized per
// host (falling back to Hosts.LogDog when host is empty) and sharing the
// Session's standard HTTP transport.
func (s *Session) LogDog(ctx context.Context, host string) (logdogpb.LogsClient, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.logdogDefault != nil {
		return s.logdogDefault, nil
	}
	targetHost := host
	if targetHost == "" {
		targetHost = s.Hosts.LogDog
	}
	if targetHost == "" {
		return nil, fmt.Errorf("initializing LogDog client: host is required")
	}
	if client, ok := s.logdog[targetHost]; ok {
		return client, nil
	}
	prpcClient, err := s.newPRPCClientLocked(ctx, targetHost)
	if err != nil {
		return nil, fmt.Errorf("initializing LogDog client for %q: %w", targetHost, err)
	}
	client := logdogpb.NewLogsClient(prpcClient)
	if s.logdog == nil {
		s.logdog = make(map[string]logdogpb.LogsClient)
	}
	s.logdog[targetHost] = client
	return client, nil
}

// Gerrit returns a lazily initialized Gerrit REST client memoized per host.
func (s *Session) Gerrit(ctx context.Context, host string) (gerritpb.GerritClient, error) {
	if host == "" {
		return nil, fmt.Errorf("initializing Gerrit client: host is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if client, ok := s.gerrit[host]; ok {
		return client, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("initializing Gerrit client for %q: %w", host, err)
	}
	if s.Auth == nil {
		return nil, fmt.Errorf("initializing Gerrit client for %q: missing AuthFlags", host)
	}
	// Detach cancellation so a short-lived caller context cannot break later
	// token refreshes on the cached Authenticator.
	client, err := s.Auth.NewGerritClient(context.WithoutCancel(ctx), host)
	if err != nil {
		return nil, fmt.Errorf("initializing Gerrit client for %q: %w", host, err)
	}
	if s.gerrit == nil {
		s.gerrit = make(map[string]gerritpb.GerritClient)
	}
	s.gerrit[host] = client
	return client, nil
}

// HTTP returns the lazily initialized authenticated HTTP client.
func (s *Session) HTTP(ctx context.Context) (*http.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.httpLocked(ctx)
}

// AntsHTTP returns the lazily initialized HTTP client scoped for AnTS v4
// OnePlatform calls (androidbuild.internal + email + Google ADC fallback).
// Unless an explicit client was injected via SetAntsHTTP, Auth must be non-nil
// and parsed via Auth.Parse().
func (s *Session) AntsHTTP(ctx context.Context) (*http.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.antsHTTP != nil {
		return s.antsHTTP, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("initializing AnTS HTTP client: %w", err)
	}
	if s.Auth == nil {
		return nil, fmt.Errorf("initializing AnTS HTTP client: missing AuthFlags")
	}
	if s.Auth.ParsedOpts == nil {
		return nil, fmt.Errorf("initializing AnTS HTTP client: AuthFlags.Parse() must be called")
	}
	opts := *s.Auth.ParsedOpts
	opts.Scopes = []string{scopes.AndroidBuild, scopes.Email}
	if opts.GoogleADCPolicy == "" {
		opts.GoogleADCPolicy = auth.GoogleADCAllow
	}
	// Detach cancellation so a short-lived caller context cannot break later
	// token refreshes on the cached Authenticator.
	client, err := auth.NewAuthenticator(context.WithoutCancel(ctx), auth.OptionalLogin, opts).Client()
	if err != nil {
		return nil, fmt.Errorf("initializing AnTS HTTP client: %w", err)
	}
	s.antsHTTP = client
	return s.antsHTTP, nil
}

// AntsBaseURL resolves the effective AnTS API base URL with precedence:
// explicit Hosts.AntsBaseURL > ANTS_BASE_URL env var > base.DefaultAntsBaseURL.
func (s *Session) AntsBaseURL() string {
	baseURL := s.Hosts.AntsBaseURL
	if baseURL == "" {
		baseURL = os.Getenv("ANTS_BASE_URL")
	}
	if baseURL == "" {
		baseURL = base.DefaultAntsBaseURL
	}
	return strings.TrimRight(baseURL, "/")
}

// Tracef writes a diagnostic line to Err when Debug is enabled.
func (s *Session) Tracef(format string, args ...any) {
	if !s.Debug {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.Err
	if w == nil {
		w = os.Stderr
	}
	msg := fmt.Sprintf(format, args...)
	if !strings.HasSuffix(msg, "\n") {
		msg += "\n"
	}
	_, _ = io.WriteString(w, msg)
}

// SetResultDB injects a ResultDB client (intended for unit tests).
func (s *Session) SetResultDB(c rdbpb.ResultDBClient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rdb = c
}

// SetSchemas injects a ResultDB Schemas client (intended for unit tests).
func (s *Session) SetSchemas(c rdbpb.SchemasClient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.schemas = c
}

// SetBuilds injects a Buildbucket Builds client (intended for unit tests).
func (s *Session) SetBuilds(c grpcpb.BuildsClient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.builds = c
}

// SetAnalysis injects LUCI Analysis clients (intended for unit tests).
func (s *Session) SetAnalysis(c *AnalysisClients) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.analysis = c
}

// SetNotify injects LUCI Notify clients (intended for unit tests).
func (s *Session) SetNotify(c *NotifyClients) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.notify = c
}

// SetLogDog injects a LogDog Logs client used for all hosts (intended for unit tests).
func (s *Session) SetLogDog(c logdogpb.LogsClient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logdogDefault = c
}

// SetGerrit injects a Gerrit client for host (intended for unit tests).
func (s *Session) SetGerrit(host string, c gerritpb.GerritClient) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gerrit == nil {
		s.gerrit = make(map[string]gerritpb.GerritClient)
	}
	s.gerrit[host] = c
}

// SetHTTP injects the general HTTP client (intended for unit tests).
func (s *Session) SetHTTP(c *http.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.httpClient = c
}

// SetAntsHTTP injects the AnTS HTTP client (intended for unit tests).
func (s *Session) SetAntsHTTP(c *http.Client) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.antsHTTP = c
}

func (s *Session) initResultDBLocked(ctx context.Context) error {
	prpcClient, err := s.newPRPCClientLocked(ctx, s.resultHost(s.Hosts.ResultDB, chromeinfra.ResultDBHost))
	if err != nil {
		return fmt.Errorf("initializing ResultDB client: %w", err)
	}
	if s.rdb == nil {
		s.rdb = rdbpb.NewResultDBClient(prpcClient)
	}
	if s.schemas == nil {
		s.schemas = rdbpb.NewSchemasClient(prpcClient)
	}
	return nil
}

func (s *Session) newPRPCClientLocked(ctx context.Context, host string) (*prpc.Client, error) {
	httpClient, err := s.httpLocked(ctx)
	if err != nil {
		return nil, err
	}
	return &prpc.Client{
		C:       httpClient,
		Host:    host,
		Options: prpc.DefaultOptions(),
	}, nil
}

func (s *Session) httpLocked(ctx context.Context) (*http.Client, error) {
	if s.httpClient != nil {
		return s.httpClient, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("initializing HTTP client: %w", err)
	}
	if s.Auth == nil {
		return nil, fmt.Errorf("initializing HTTP client: missing AuthFlags")
	}
	// Detach cancellation so a short-lived caller context cannot break later
	// token refreshes on the cached Authenticator.
	client, err := s.Auth.NewHTTPClient(context.WithoutCancel(ctx))
	if err != nil {
		return nil, fmt.Errorf("initializing HTTP client: %w", err)
	}
	s.httpClient = client
	return s.httpClient, nil
}

func (s *Session) resultHost(configured, fallback string) string {
	if configured != "" {
		return configured
	}
	return fallback
}

func mergeDefaultHosts(in HostConfig) HostConfig {
	def := DefaultHostConfig()
	if in.ResultDB != "" {
		def.ResultDB = in.ResultDB
	}
	if in.Buildbucket != "" {
		def.Buildbucket = in.Buildbucket
	}
	if in.Analysis != "" {
		def.Analysis = in.Analysis
	}
	if in.Notify != "" {
		def.Notify = in.Notify
	}
	if in.LogDog != "" {
		def.LogDog = in.LogDog
	}
	if in.AntsBaseURL != "" {
		def.AntsBaseURL = in.AntsBaseURL
	}
	return def
}
