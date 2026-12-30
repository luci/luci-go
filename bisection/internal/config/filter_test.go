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

package config

import (
	"context"
	"testing"

	buildbucketpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"

	configpb "go.chromium.org/luci/bisection/proto/config"
)

func TestFilter(t *testing.T) {
	t.Parallel()

	t.Run("GetExcludedBuilderGroupsForCompile", func(t *testing.T) {
		t.Run("No config", func(t *testing.T) {
			ctx := memory.Use(context.Background())
			res, err := GetExcludedBuilderGroupsForCompile(ctx, "chromium")
			assert.Loosely(t, err, should.ErrLike(ErrNotFoundProjectConfig))
			assert.Loosely(t, res, should.BeNil)
		})

		t.Run("With config", func(t *testing.T) {
			ctx := memory.Use(context.Background())
			projectCfg := CreatePlaceholderProjectConfig()
			projectCfg.CompileAnalysisConfig.FailureIngestionFilter = &configpb.FailureIngestionFilter{
				ExcludedBuilderGroups: []string{"group1", "group2"},
			}
			configs := map[string]*configpb.ProjectConfig{
				"chromium": projectCfg,
			}
			assert.Loosely(t, SetTestProjectConfig(ctx, configs), should.BeNil)

			res, err := GetExcludedBuilderGroupsForCompile(ctx, "chromium")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, res, should.Match([]string{"group1", "group2"}))
		})
	})

	t.Run("GetExcludedBuildersForCompile", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		projectCfg := CreatePlaceholderProjectConfig()
		projectCfg.CompileAnalysisConfig.FailureIngestionFilter = &configpb.FailureIngestionFilter{
			ExcludedBuilders: []string{"builder1", "builder2"},
		}
		configs := map[string]*configpb.ProjectConfig{
			"chromium": projectCfg,
		}
		assert.Loosely(t, SetTestProjectConfig(ctx, configs), should.BeNil)

		res, err := GetExcludedBuildersForCompile(ctx, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match([]string{"builder1", "builder2"}))
	})

	t.Run("GetAllowedBuildersForCompile", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		projectCfg := CreatePlaceholderProjectConfig()
		projectCfg.CompileAnalysisConfig.FailureIngestionFilter = &configpb.FailureIngestionFilter{
			AllowedBuilders: []string{"builder3"},
		}
		configs := map[string]*configpb.ProjectConfig{
			"chromium": projectCfg,
		}
		assert.Loosely(t, SetTestProjectConfig(ctx, configs), should.BeNil)

		res, err := GetAllowedBuildersForCompile(ctx, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match([]string{"builder3"}))
	})

	t.Run("GetAllowedBuilderGroupsForCompile", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		projectCfg := CreatePlaceholderProjectConfig()
		projectCfg.CompileAnalysisConfig.FailureIngestionFilter = &configpb.FailureIngestionFilter{
			AllowedBuilderGroups: []string{"group3"},
		}
		configs := map[string]*configpb.ProjectConfig{
			"chromium": projectCfg,
		}
		assert.Loosely(t, SetTestProjectConfig(ctx, configs), should.BeNil)

		res, err := GetAllowedBuilderGroupsForCompile(ctx, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match([]string{"group3"}))
	})

	t.Run("GetExcludedBuilderGroupsForTest", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		projectCfg := CreatePlaceholderProjectConfig()
		projectCfg.TestAnalysisConfig.FailureIngestionFilter = &configpb.FailureIngestionFilter{
			ExcludedBuilderGroups: []string{"group3"},
		}
		configs := map[string]*configpb.ProjectConfig{
			"chromium": projectCfg,
		}
		assert.Loosely(t, SetTestProjectConfig(ctx, configs), should.BeNil)

		res, err := GetExcludedBuilderGroupsForTest(ctx, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match([]string{"group3"}))
	})

	t.Run("GetExcludedBuildersForTest", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		projectCfg := CreatePlaceholderProjectConfig()
		projectCfg.TestAnalysisConfig.FailureIngestionFilter = &configpb.FailureIngestionFilter{
			ExcludedBuilders: []string{"builder1", "builder2"},
		}
		configs := map[string]*configpb.ProjectConfig{
			"chromium": projectCfg,
		}
		assert.Loosely(t, SetTestProjectConfig(ctx, configs), should.BeNil)

		res, err := GetExcludedBuildersForTest(ctx, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match([]string{"builder1", "builder2"}))
	})

	t.Run("GetAllowedBuildersForTest", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		projectCfg := CreatePlaceholderProjectConfig()
		projectCfg.TestAnalysisConfig.FailureIngestionFilter = &configpb.FailureIngestionFilter{
			AllowedBuilders: []string{"builder3"},
		}
		configs := map[string]*configpb.ProjectConfig{
			"chromium": projectCfg,
		}
		assert.Loosely(t, SetTestProjectConfig(ctx, configs), should.BeNil)

		res, err := GetAllowedBuildersForTest(ctx, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match([]string{"builder3"}))
	})

	t.Run("GetAllowedBuilderGroupsForTest", func(t *testing.T) {
		ctx := memory.Use(context.Background())
		projectCfg := CreatePlaceholderProjectConfig()
		projectCfg.TestAnalysisConfig.FailureIngestionFilter = &configpb.FailureIngestionFilter{
			AllowedBuilderGroups: []string{"group4"},
		}
		configs := map[string]*configpb.ProjectConfig{
			"chromium": projectCfg,
		}
		assert.Loosely(t, SetTestProjectConfig(ctx, configs), should.BeNil)

		res, err := GetAllowedBuilderGroupsForTest(ctx, "chromium")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, res, should.Match([]string{"group4"}))
	})
}

func TestIsSupportedCompileProjectBucket(t *testing.T) {
	t.Parallel()

	assert.Loosely(t, IsSupportedCompileProjectBucket("chromium", "ci"), should.BeTrue)
	assert.Loosely(t, IsSupportedCompileProjectBucket("chrome", "ci"), should.BeTrue)
	assert.Loosely(t, IsSupportedCompileProjectBucket("chrome", "official"), should.BeTrue)
	assert.Loosely(t, IsSupportedCompileProjectBucket("dawn", "ci"), should.BeTrue)

	assert.Loosely(t, IsSupportedCompileProjectBucket("chromium", "try"), should.BeFalse)
	assert.Loosely(t, IsSupportedCompileProjectBucket("chromium", "ci.shadow"), should.BeFalse)
	assert.Loosely(t, IsSupportedCompileProjectBucket("chromium", "try.shadow"), should.BeFalse)
	assert.Loosely(t, IsSupportedCompileProjectBucket("chromium", "official"), should.BeFalse)
	assert.Loosely(t, IsSupportedCompileProjectBucket("dawn", "try"), should.BeFalse)
	assert.Loosely(t, IsSupportedCompileProjectBucket("attacker", "ci"), should.BeFalse)
}

func TestValidateGitilesRef(t *testing.T) {
	t.Parallel()

	assert.NoErr(t, ValidateGitilesRef("chromium", "chromium.googlesource.com", "chromium/src", "refs/heads/main"))
	assert.NoErr(t, ValidateGitilesRef("chrome", "chromium.googlesource.com", "chromium/src", "refs/heads/main"))
	assert.NoErr(t, ValidateGitilesRef("chrome", "chromium.googlesource.com", "chromium/src", "refs/branch-heads/7922"))
	assert.NoErr(t, ValidateGitilesRef("chrome", "chromium.googlesource.com", "chromium/src", "refs/tags/150.0.7000.1"))
	assert.NoErr(t, ValidateGitilesRef("dawn", "dawn.googlesource.com", "dawn", "refs/heads/main"))

	assert.ErrIsLike(t, ValidateGitilesRef("chromium", "chromium.googlesource.com", "chromium/src", "refs/branch-heads/6778"), "is not allowed for project")
	assert.ErrIsLike(t, ValidateGitilesRef("chromium", "chromium.googlesource.com", "chromium/src", "refs/tags/v1.0"), "is not allowed for project")
	assert.ErrIsLike(t, ValidateGitilesRef("chromium", "chromium.googlesource.com", "chromium/src", "refs/tags/150.0.7000.1"), "is not allowed for project")
	assert.ErrIsLike(t, ValidateGitilesRef("chromium", "chromium.googlesource.com", "chromium/src", "refs/heads/main2"), "is not allowed for project")
	assert.ErrIsLike(t, ValidateGitilesRef("chromium", "chromium.googlesource.com", "chromium/src", "refs/heads/main/x"), "is not allowed for project")
	assert.ErrIsLike(t, ValidateGitilesRef("chromium", "chromium.googlesource.com", "chromium/src", "refs/changes/45/12345/1"), "is not allowed for project")
	assert.ErrIsLike(t, ValidateGitilesRef("chrome", "chromium.googlesource.com", "chromium/src", "refs/changes/45/12345/1"), "is not allowed for project")
	assert.ErrIsLike(t, ValidateGitilesRef("chrome", "chromium.googlesource.com", "chromium/src", "refs/branch-heads/"), "invalid gitiles ref")
	assert.ErrIsLike(t, ValidateGitilesRef("turquoise", "fuchsia.googlesource.com", "integration", "refs/heads/main"), "is not allowed for project")
	assert.ErrIsLike(t, ValidateGitilesRef("chromium", "chromium.googlesource.com", "chromium/src", "refs/heads/main\u2028refs/changes/1/2/3"), "invalid gitiles ref")
	assert.ErrIsLike(t, ValidateGitilesRef("chromium", "attacker.example.com", "chromium/src", "refs/heads/main"), "unsupported gitiles host")
	assert.ErrIsLike(t, ValidateGitilesRef("chromium", "dawn.googlesource.com", "dawn", "refs/heads/main"), "is not allowed for project")
	assert.ErrIsLike(t, ValidateGitilesRef("unknown", "chromium.googlesource.com", "chromium/src", "refs/heads/main"), "is not allowed for project")

	assert.NoErr(t, ValidateGitilesCommit("chrome", &buildbucketpb.GitilesCommit{
		Host:    "chromium.googlesource.com",
		Project: "chromium/src",
		Ref:     "refs/tags/150.0.7000.1",
		Id:      "abc123",
	}))
	assert.ErrIsLike(t, ValidateGitilesCommit("chromium", &buildbucketpb.GitilesCommit{
		Host:    "chromium.googlesource.com",
		Project: "chromium/src",
		Id:      "abc123",
	}), "invalid gitiles ref")
	assert.ErrIsLike(t, ValidateGitilesCommit("chromium", nil), "must not be nil")
	assert.ErrIsLike(t, ValidateGitilesCommit("chromium", &buildbucketpb.GitilesCommit{
		Host:    "chromium.googlesource.com",
		Project: "chromium/src",
		Ref:     "refs/tags/150.0.7000.1",
		Id:      "abc123",
	}), "is not allowed for project")
	assert.ErrIsLike(t, ValidateGitilesCommit("chrome", &buildbucketpb.GitilesCommit{
		Host:    "chromium.googlesource.com",
		Project: "chromium/src",
		Ref:     "refs/changes/45/12345/1",
		Id:      "abc123",
	}), "is not allowed for project")
	assert.ErrIsLike(t, ValidateGitilesCommit("chromium", &buildbucketpb.GitilesCommit{
		Host:    "chromium.googlesource.com",
		Project: "chromium/src",
		Ref:     "refs/heads/main",
		Id:      "--bad-commit",
	}), "invalid gitiles commit ID")
}
