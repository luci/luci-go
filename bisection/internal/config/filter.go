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

package config

import (
	"context"
)

// supportedCompileProjectBuckets maps LUCI projects to their supported
// Buildbucket buckets for compile failure analysis.
// TODO (nqmtuan): Move this into LUCI config.
var supportedCompileProjectBuckets = map[string]map[string]bool{
	"chromium": {
		"ci": true,
	},
	"chrome": {
		"ci":       true,
		"official": true,
	},
	"dawn": {
		"ci": true,
	},
}

// IsSupportedCompileProjectBucket reports whether the given LUCI project and
// Buildbucket bucket are supported for compile failure analysis.
func IsSupportedCompileProjectBucket(project, bucket string) bool {
	return supportedCompileProjectBuckets[project][bucket]
}

func GetExcludedBuilderGroupsForCompile(ctx context.Context, project string) ([]string, error) {
	cfg, err := Project(ctx, project)
	if err != nil {
		return nil, err
	}
	return cfg.CompileAnalysisConfig.GetFailureIngestionFilter().GetExcludedBuilderGroups(), nil
}

func GetExcludedBuildersForCompile(ctx context.Context, project string) ([]string, error) {
	cfg, err := Project(ctx, project)
	if err != nil {
		return nil, err
	}
	return cfg.CompileAnalysisConfig.GetFailureIngestionFilter().GetExcludedBuilders(), nil
}

func GetAllowedBuildersForCompile(ctx context.Context, project string) ([]string, error) {
	cfg, err := Project(ctx, project)
	if err != nil {
		return nil, err
	}
	return cfg.CompileAnalysisConfig.GetFailureIngestionFilter().GetAllowedBuilders(), nil
}

func GetAllowedBuilderGroupsForCompile(ctx context.Context, project string) ([]string, error) {
	cfg, err := Project(ctx, project)
	if err != nil {
		return nil, err
	}
	return cfg.CompileAnalysisConfig.GetFailureIngestionFilter().GetAllowedBuilderGroups(), nil
}

func GetExcludedBuilderGroupsForTest(ctx context.Context, project string) ([]string, error) {
	cfg, err := Project(ctx, project)
	if err != nil {
		return nil, err
	}
	return cfg.TestAnalysisConfig.GetFailureIngestionFilter().GetExcludedBuilderGroups(), nil
}

func GetExcludedBuildersForTest(ctx context.Context, project string) ([]string, error) {
	cfg, err := Project(ctx, project)
	if err != nil {
		return nil, err
	}
	return cfg.TestAnalysisConfig.GetFailureIngestionFilter().GetExcludedBuilders(), nil
}

func GetAllowedBuildersForTest(ctx context.Context, project string) ([]string, error) {
	cfg, err := Project(ctx, project)
	if err != nil {
		return nil, err
	}
	return cfg.TestAnalysisConfig.GetFailureIngestionFilter().GetAllowedBuilders(), nil
}

func GetAllowedBuilderGroupsForTest(ctx context.Context, project string) ([]string, error) {
	cfg, err := Project(ctx, project)
	if err != nil {
		return nil, err
	}
	return cfg.TestAnalysisConfig.GetFailureIngestionFilter().GetAllowedBuilderGroups(), nil
}
