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
	"strings"

	buildbucketpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/errors"

	"go.chromium.org/luci/bisection/internal/gitiles"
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

type gitilesRepo struct {
	host        string
	project     string
	allowedRefs []string // Exact refs (e.g. "refs/heads/main") or prefixes ending in "/" (e.g. "refs/tags/").
}

// supportedGitilesRepos maps LUCI projects to their allowed (host, repo, refs)
// entries. Allowed refs reflect active LUCI Bisection traffic.
// TODO(beining): Move this into LUCI config.
var supportedGitilesRepos = map[string][]gitilesRepo{
	"chromium": {
		{
			host:        "chromium.googlesource.com",
			project:     "chromium/src",
			allowedRefs: []string{"refs/heads/main"},
		},
	},
	"chrome": {
		{
			host:        "chromium.googlesource.com",
			project:     "chromium/src",
			allowedRefs: []string{"refs/heads/main", "refs/branch-heads/", "refs/tags/"},
		},
		{
			host:        "chrome-internal.googlesource.com",
			project:     "chrome/src-internal",
			allowedRefs: []string{"refs/heads/main"},
		},
	},
	"dawn": {
		{
			host:        "dawn.googlesource.com",
			project:     "dawn",
			allowedRefs: []string{"refs/heads/main"},
		},
	},
}

func isAllowedGitilesRepo(luciProject, host, gitilesProject string) bool {
	for _, repo := range supportedGitilesRepos[luciProject] {
		if strings.EqualFold(repo.host, host) && repo.project == gitilesProject {
			return true
		}
	}
	return false
}

func isAllowedGitilesRef(luciProject, host, gitilesProject, ref string) bool {
	for _, repo := range supportedGitilesRepos[luciProject] {
		if !strings.EqualFold(repo.host, host) || repo.project != gitilesProject {
			continue
		}
		for _, allowed := range repo.allowedRefs {
			if strings.HasSuffix(allowed, "/") {
				if strings.HasPrefix(ref, allowed) && len(ref) > len(allowed) {
					return true
				}
			} else if ref == allowed {
				return true
			}
		}
	}
	return false
}

// ValidateGitilesRef validates that (host, gitilesProject, ref) is a valid
// ref in an approved Gitiles repository and ref allowlist for luciProject.
func ValidateGitilesRef(luciProject, host, gitilesProject, ref string) error {
	if err := gitiles.ValidateHost(host); err != nil {
		return err
	}
	if err := gitiles.ValidateProject(gitilesProject); err != nil {
		return err
	}
	if err := gitiles.ValidateRef(ref); err != nil {
		return err
	}
	if !isAllowedGitilesRepo(luciProject, host, gitilesProject) {
		return errors.Fmt("gitiles repo (%q, %q) is not allowed for project %q", host, gitilesProject, luciProject)
	}
	if !isAllowedGitilesRef(luciProject, host, gitilesProject, ref) {
		return errors.Fmt("gitiles ref %q for repo (%q, %q) is not allowed for project %q", ref, host, gitilesProject, luciProject)
	}
	return nil
}

// ValidateGitilesCommit validates commit against the Gitiles repository,
// ref allowlist, and commit ID rules for luciProject.
func ValidateGitilesCommit(luciProject string, commit *buildbucketpb.GitilesCommit) error {
	if commit == nil {
		return errors.New("gitiles commit must not be nil")
	}
	if err := ValidateGitilesRef(luciProject, commit.Host, commit.Project, commit.Ref); err != nil {
		return err
	}
	return gitiles.ValidateCommitID(commit.Id)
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
