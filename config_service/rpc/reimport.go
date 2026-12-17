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

package rpc

import (
	"context"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/config"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/auth"

	"go.chromium.org/luci/config_service/internal/acl"
	"go.chromium.org/luci/config_service/internal/model"
	pb "go.chromium.org/luci/config_service/proto"
)

// configImporter is implemented by `*importer.Importer`.
type configImporter interface {
	ImportConfigSet(ctx context.Context, cfgSet config.Set) error
}

// ReimportConfigSet reimports a single config set from its Gitiles repository
// and returns the resulting ConfigSet. Implements pb.ConfigsServer.
func (c Configs) ReimportConfigSet(ctx context.Context, req *pb.ReimportConfigSetRequest) (*pb.ConfigSet, error) {
	// Validate the request.
	if req.GetConfigSet() == "" {
		return nil, status.Errorf(codes.InvalidArgument, "config_set is not specified")
	}
	cs := config.Set(req.ConfigSet)
	if err := cs.Validate(); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}

	m, err := toConfigSetMaskWithDefault(req.GetFields(), defaultReimportConfigSetMask)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid fields mask: %s", err)
	}

	ctx = logging.SetFields(ctx, logging.Fields{"ConfigSet": req.ConfigSet})

	// Check reimport permission before probing Datastore existence so
	// unauthorized callers cannot distinguish nonexistent config sets.
	caller := auth.CurrentIdentity(ctx)
	if caller.Kind() == identity.Anonymous {
		return nil, status.Error(codes.PermissionDenied, "user must be authenticated to reimport config")
	}
	switch hasPerm, err := acl.CanReimportConfigSet(ctx, cs); {
	case err != nil:
		logging.Errorf(ctx, "cannot check permission for %q: %s", caller, err)
		return nil, status.Errorf(codes.Internal, "error while checking permission for %q", caller)
	case !hasPerm:
		logging.Infof(ctx, "%q does not have reimport access", caller)
		return nil, status.Errorf(codes.PermissionDenied, "%q does not have permission to reimport config set %q", caller, cs)
	}

	switch exists, err := datastore.Exists(ctx, &model.ConfigSet{ID: cs}); {
	case err != nil:
		logging.Errorf(ctx, "failed to check existence of %s: %s", cs, err)
		return nil, status.Errorf(codes.Internal, "error while checking the existence of config set %q", cs)
	case !exists.All():
		logging.Infof(ctx, "config set %s doesn't exist", cs)
		return nil, status.Errorf(codes.NotFound, "config set %q is not found", cs)
	}

	if err := c.Importer.ImportConfigSet(ctx, cs); err != nil {
		logging.Errorf(ctx, "cannot reimport config set %s: %s", cs, err)
		return nil, status.Errorf(codes.Internal, "error while reimporting config set %q", cs)
	}

	return fetchConfigSet(ctx, cs, m)
}
