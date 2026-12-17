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

package gitiles

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"google.golang.org/grpc"

	"go.chromium.org/luci/auth/scopes"
	gitilesapi "go.chromium.org/luci/common/api/gitiles"
	gitilespb "go.chromium.org/luci/common/proto/gitiles"
	"go.chromium.org/luci/server/auth"
)

func validateMakeClientArgs(host, luciProject string) error {
	if luciProject == "" {
		return errors.New("luciProject is empty")
	}
	if strings.ContainsAny(luciProject, "./\\") {
		return fmt.Errorf("invalid luciProject %q", luciProject)
	}
	return gitilesapi.ValidateRepoHost(host)
}

// Client defines a subset of the Gitiles API used by CV.
type Client interface {
	// Log retrieves commit log.
	Log(ctx context.Context, in *gitilespb.LogRequest, opts ...grpc.CallOption) (*gitilespb.LogResponse, error)
}

// Factory creates Client tied to Gitiles host and LUCI project.
//
// Callers must pass only trusted, config- or CL-derived hosts.
type Factory interface {
	MakeClient(ctx context.Context, host, luciProject string) (Client, error)
}

// NewFactory returns a Factory for use in production.
func NewFactory() Factory {
	return prodFactory{}
}

type prodFactory struct{}

// MakeClient implements Factory.
func (prodFactory) MakeClient(ctx context.Context, host, luciProject string) (Client, error) {
	if err := validateMakeClientArgs(host, luciProject); err != nil {
		return nil, err
	}
	// Use AsProject with WithProjectNoFallback so a missing PSSA fails closed
	// rather than falling back to CV's global service account.
	rt, err := auth.GetRPCTransport(ctx, auth.AsProject,
		auth.WithProjectNoFallback(luciProject),
		auth.WithScopes(scopes.GerritScopeSet()...),
	)
	if err != nil {
		return nil, err
	}
	// We pass true for auth because we want to make authenticated calls.
	return gitilesapi.NewRESTClient(&http.Client{Transport: rt}, host, true)
}
