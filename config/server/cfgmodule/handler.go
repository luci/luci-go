// Copyright 2017 The LUCI Authors.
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

package cfgmodule

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/emptypb"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/data/text/pattern"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	cfgpb "go.chromium.org/luci/common/proto/config"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/srvhttp"

	"go.chromium.org/luci/config"
	"go.chromium.org/luci/config/validation"
)

// Members of this group can call the validation endpoint directly.
const adminGroup = "administrators"

// ConsumerServer implements `cfgpb.Consumer` interface that will be called
// by LUCI Config.
type ConsumerServer struct {
	cfgpb.UnimplementedConsumerServer
	// Rules is a rule set to use for the config validation.
	Rules *validation.RuleSet
	// GetConfigServiceAccountFn returns a function that can fetch the service
	// account of the LUCI Config service. It is used by ACL checking.
	GetConfigServiceAccountFn func(context.Context) (string, error)
}

// GetMetadata implements cfgpb.Consumer.GetMetadata.
func (srv *ConsumerServer) GetMetadata(ctx context.Context, _ *emptypb.Empty) (*cfgpb.ServiceMetadata, error) {
	if err := srv.checkCaller(ctx); err != nil {
		return nil, err
	}
	patterns, err := srv.Rules.ConfigPatterns(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "collecting config patterns: %s", err)
	}
	ret := &cfgpb.ServiceMetadata{}
	if len(patterns) > 0 {
		ret.ConfigPatterns = make([]*cfgpb.ConfigPattern, len(patterns))
		for i, pattern := range patterns {
			ret.ConfigPatterns[i] = &cfgpb.ConfigPattern{
				ConfigSet: pattern.ConfigSet.String(),
				Path:      pattern.Path.String(),
			}
		}
	}
	return ret, nil
}

// ValidateConfigs implements cfgpb.Consumer.ValidateConfigs.
func (srv *ConsumerServer) ValidateConfigs(ctx context.Context, req *cfgpb.ValidateConfigsRequest) (*cfgpb.ValidationResult, error) {
	if err := srv.checkCaller(ctx); err != nil {
		return nil, err
	}
	if err := checkValidateInput(req); err != nil {
		return nil, err
	}

	patterns, err := srv.Rules.ConfigPatterns(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "collecting config patterns: %s", err)
	}
	configSet := req.GetConfigSet()
	var pathPatterns []pattern.Pattern
	for _, pat := range patterns {
		if pat.ConfigSet.Match(configSet) {
			pathPatterns = append(pathPatterns, pat.Path)
		}
	}

	files := make(map[string][]byte, len(req.GetFiles().GetFiles()))

	var toFetch []*cfgpb.ValidateConfigsRequest_File
	for _, file := range req.GetFiles().GetFiles() {
		if slices.ContainsFunc(pathPatterns, func(p pattern.Pattern) bool { return p.Match(file.GetPath()) }) {
			switch x := file.GetContent().(type) {
			case *cfgpb.ValidateConfigsRequest_File_RawContent:
				files[file.GetPath()] = x.RawContent

			case *cfgpb.ValidateConfigsRequest_File_SignedUrl:
				toFetch = append(toFetch, file)

			default:
				panic(fmt.Errorf("unrecognized file content type: %T", file.GetContent()))
			}
		}
	}

	// If nothing matched any rules, we can quit.
	if len(files) == 0 && len(toFetch) == 0 {
		return &cfgpb.ValidationResult{}, nil
	}

	var mu sync.Mutex

	httpClient := srvhttp.DefaultClient(ctx)
	eg, ectx := errgroup.WithContext(ctx)
	eg.SetLimit(8)

	for _, file := range toFetch {
		eg.Go(func() error {
			raw, err := config.DownloadConfigFromSignedURL(ectx, httpClient, file.GetSignedUrl())
			if err != nil {
				return fmt.Errorf("downloading %q: %w", file.Path, err)
			}
			mu.Lock()
			files[file.GetPath()] = raw
			mu.Unlock()
			return nil
		})
	}

	if err := eg.Wait(); err != nil {
		return nil, status.Errorf(codes.Internal, "%s", err)
	}

	vc := &validation.Context{Context: ctx}
	if err := srv.Rules.ValidateConfigSet(vc, configSet, files); err != nil {
		return nil, status.Errorf(codes.Internal, "validating: %s", err)
	}

	ret := &cfgpb.ValidationResult{}
	var vErr *validation.Error
	switch err := vc.Finalize(); {
	case errors.As(err, &vErr):
		ret.Messages = vErr.ToValidationResultMsgs(ctx)
	case err != nil:
		ret.Messages = []*cfgpb.ValidationResult_Message{
			{
				Severity: cfgpb.ValidationResult_ERROR,
				Text:     err.Error(),
			},
		}
	}
	return ret, nil
}

// only LUCI Config and identity in admin group is allowed to call.
func (srv *ConsumerServer) checkCaller(ctx context.Context) error {
	configServiceAccount, err := srv.GetConfigServiceAccountFn(ctx)
	if err != nil {
		logging.Errorf(ctx, "Failed to get LUCI Config service account: %s", err)
		return status.Errorf(codes.Internal, "getting LUCI Config service account failed")
	}
	caller := auth.CurrentIdentity(ctx)
	if caller.Kind() == identity.User && caller.Value() == configServiceAccount {
		return nil
	}
	switch admin, err := auth.IsMember(ctx, adminGroup); {
	case err != nil:
		logging.Errorf(ctx, "Failed to check ACL: %s", err)
		return status.Errorf(codes.Internal, "checking ACL failed")
	case admin:
		return nil
	}
	return status.Errorf(codes.PermissionDenied, "%q is not authorized", caller)
}

func checkValidateInput(req *cfgpb.ValidateConfigsRequest) error {
	switch {
	case req.GetConfigSet() == "":
		return status.Errorf(codes.InvalidArgument, "req.config_set: required")
	case len(req.GetFiles().GetFiles()) == 0:
		return status.Errorf(codes.InvalidArgument, "req.files: at least 1 file required")
	}
	seenPaths := stringset.New(len(req.GetFiles().GetFiles()))
	for i, file := range req.GetFiles().GetFiles() {
		if file.GetPath() == "" {
			return status.Errorf(codes.InvalidArgument, "req.file[%d].path: required", i)
		}
		if !seenPaths.Add(file.GetPath()) {
			return status.Errorf(codes.InvalidArgument, "req.file[%d].path: duplicate path %q", i, file.GetPath())
		}
		if file.GetRawContent() == nil && file.GetSignedUrl() == "" {
			return status.Errorf(codes.InvalidArgument, "req.file[%d (path=%q)].content: must provide raw_content or signed_url", i, file.GetPath())
		}
	}
	return nil
}
