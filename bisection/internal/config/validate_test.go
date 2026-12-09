// Copyright 2022 The LUCI Authors.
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

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/config/validation"

	configpb "go.chromium.org/luci/bisection/proto/config"
)

func TestValidateProjectConfig(t *testing.T) {
	t.Parallel()

	validate := func(project string, cfg *configpb.ProjectConfig) error {
		ctx := validation.Context{Context: context.Background()}
		validateProjectConfig(&ctx, project, cfg)
		return ctx.Finalize()
	}

	t.Run("missing test analysis config", func(t *testing.T) {
		cfg := &configpb.ProjectConfig{CompileAnalysisConfig: &configpb.CompileAnalysisConfig{
			GerritConfig: createPlaceHolderGerritConfig(),
			BuildConfig:  createPlaceHolderCompileBuildConfig(),
		}}
		assert.Loosely(t, validate("chromium", cfg), should.ErrLike("missing test analysis config"))
	})

	t.Run("missing compile analysis config", func(t *testing.T) {
		cfg := &configpb.ProjectConfig{TestAnalysisConfig: &configpb.TestAnalysisConfig{
			GerritConfig: createPlaceHolderGerritConfig(),
			BuildConfig:  createPlaceHolderTestBuildConfig(),
		}}
		assert.Loosely(t, validate("chromium", cfg), should.ErrLike("missing compile analysis config"))
	})

	t.Run("unauthorized project cannot enable gerrit actions", func(t *testing.T) {
		cfg := CreatePlaceholderProjectConfig()
		cfg.CompileAnalysisConfig.GerritConfig.ActionsEnabled = true
		assert.Loosely(t, validate("unauthorized", cfg), should.ErrLike("project \"unauthorized\" is not authorized to enable Gerrit actions"))
	})

	t.Run("authorized project can enable gerrit actions", func(t *testing.T) {
		cfg := CreatePlaceholderProjectConfig()
		cfg.CompileAnalysisConfig.GerritConfig.ActionsEnabled = true
		cfg.TestAnalysisConfig.GerritConfig.ActionsEnabled = true
		assert.Loosely(t, validate("chromium", cfg), should.BeNil)
	})
}

func TestValidateBuildConfig(t *testing.T) {
	t.Parallel()

	validate := func(project string, cfg *configpb.BuildConfig) error {
		ctx := validation.Context{Context: context.Background()}
		validateBuildConfig(&ctx, project, cfg)
		return ctx.Finalize()
	}

	t.Run("build config is nil", func(t *testing.T) {
		assert.Loosely(t, validate("chromium", nil), should.ErrLike("missing build config"))
	})

	t.Run("missing builder config", func(t *testing.T) {
		cfg := &configpb.BuildConfig{}
		assert.Loosely(t, validate("chromium", cfg), should.ErrLike("missing builder config"))
	})

	t.Run("missing project", func(t *testing.T) {
		cfg := &configpb.BuildConfig{
			Builder: &configpb.Builder{},
		}
		assert.Loosely(t, validate("chromium", cfg), should.ErrLike("missing project"))
	})

	t.Run("missing bucket", func(t *testing.T) {
		cfg := &configpb.BuildConfig{
			Builder: &configpb.Builder{
				Project: "chromium",
			},
		}
		assert.Loosely(t, validate("chromium", cfg), should.ErrLike("missing bucket"))
	})

	t.Run("missing builder", func(t *testing.T) {
		cfg := &configpb.BuildConfig{
			Builder: &configpb.Builder{
				Project: "chromium",
				Bucket:  "findit",
			},
		}
		assert.Loosely(t, validate("chromium", cfg), should.ErrLike("missing builder"))
	})

	t.Run("same project builder is valid", func(t *testing.T) {
		cfg := &configpb.BuildConfig{
			Builder: &configpb.Builder{
				Project: "chrome",
				Bucket:  "findit",
				Builder: "gofindit-culprit-verification",
			},
		}
		assert.Loosely(t, validate("chrome", cfg), should.BeNil)
	})

	t.Run("dawn targeting chromium rerun builder is valid", func(t *testing.T) {
		cfg := &configpb.BuildConfig{
			Builder: &configpb.Builder{
				Project: "chromium",
				Bucket:  "findit",
				Builder: "gofindit-culprit-verification",
			},
		}
		assert.Loosely(t, validate("dawn", cfg), should.BeNil)
	})

	t.Run("unauthorized cross-project builder is invalid", func(t *testing.T) {
		cfg := &configpb.BuildConfig{
			Builder: &configpb.Builder{
				Project: "chromium",
				Bucket:  "findit",
				Builder: "gofindit-culprit-verification",
			},
		}
		assert.Loosely(t, validate("attacker-project", cfg), should.ErrLike(`project "attacker-project" is not allowed to use rerun builder in project "chromium"`))
		assert.Loosely(t, validate("chrome", cfg), should.ErrLike(`project "chrome" is not allowed to use rerun builder in project "chromium"`))
	})
}

func TestIsRerunBuilderProjectAllowed(t *testing.T) {
	t.Parallel()

	assert.Loosely(t, IsRerunBuilderProjectAllowed("chromium", "chromium"), should.BeTrue)
	assert.Loosely(t, IsRerunBuilderProjectAllowed("chrome", "chrome"), should.BeTrue)
	assert.Loosely(t, IsRerunBuilderProjectAllowed("turquoise", "turquoise"), should.BeTrue)
	assert.Loosely(t, IsRerunBuilderProjectAllowed("dawn", "chromium"), should.BeTrue)

	assert.Loosely(t, IsRerunBuilderProjectAllowed("", "chromium"), should.BeFalse)
	assert.Loosely(t, IsRerunBuilderProjectAllowed("chromium", ""), should.BeFalse)
	assert.Loosely(t, IsRerunBuilderProjectAllowed("attacker", "chromium"), should.BeFalse)
	assert.Loosely(t, IsRerunBuilderProjectAllowed("dawn", "chrome"), should.BeFalse)
	assert.Loosely(t, IsRerunBuilderProjectAllowed("chromium", "chrome"), should.BeFalse)
}

func TestValidateGerritConfig(t *testing.T) {
	t.Parallel()

	validate := func(project string, cfg *configpb.GerritConfig) error {
		ctx := validation.Context{Context: context.Background()}
		validateGerritConfig(&ctx, project, cfg)
		return ctx.Finalize()
	}

	t.Run("gerrit config is nil", func(t *testing.T) {
		assert.Loosely(t, validate("chromium", nil), should.ErrLike("missing gerrit config"))
	})

	t.Run("Gerrit config structure", func(t *testing.T) {
		t.Run("must not be empty", func(t *testing.T) {
			cfg := &configpb.GerritConfig{}
			assert.Loosely(t, validate("chromium", cfg), should.ErrLike("missing config for"))
		})

		t.Run("missing create revert settings is invalid", func(t *testing.T) {
			cfg := &configpb.GerritConfig{
				MaxRevertibleCulpritAge: 21600,
				SubmitRevertSettings:    &configpb.GerritConfig_RevertActionSettings{},
			}
			assert.Loosely(t, validate("chromium", cfg), should.ErrLike("missing config for creating reverts"))
		})

		t.Run("missing submit revert settings is invalid", func(t *testing.T) {
			cfg := &configpb.GerritConfig{
				MaxRevertibleCulpritAge: 21600,
				CreateRevertSettings:    &configpb.GerritConfig_RevertActionSettings{},
			}
			assert.Loosely(t, validate("chromium", cfg), should.ErrLike("missing config for submitting reverts"))
		})
	})

	t.Run("Gerrit config values", func(t *testing.T) {
		newCfg := func() *configpb.GerritConfig {
			return &configpb.GerritConfig{
				MaxRevertibleCulpritAge: 21600,
				CreateRevertSettings:    &configpb.GerritConfig_RevertActionSettings{},
				SubmitRevertSettings:    &configpb.GerritConfig_RevertActionSettings{},
			}
		}

		t.Run("max revertible culprit age", func(t *testing.T) {
			t.Run("cannot be 0", func(t *testing.T) {
				cfg := newCfg()
				cfg.MaxRevertibleCulpritAge = 0
				assert.Loosely(t, validate("chromium", cfg), should.ErrLike("invalid - must be positive number of seconds"))
			})

			t.Run("cannot be negative", func(t *testing.T) {
				cfg := newCfg()
				cfg.MaxRevertibleCulpritAge = -21600
				assert.Loosely(t, validate("chromium", cfg), should.ErrLike("invalid - must be positive number of seconds"))
			})

			t.Run("can be positive", func(t *testing.T) {
				cfg := newCfg()
				cfg.MaxRevertibleCulpritAge = 21600
				assert.Loosely(t, validate("chromium", cfg), should.BeNil)
			})
		})
	})

	t.Run("Gerrit config project authorization", func(t *testing.T) {
		newCfg := func() *configpb.GerritConfig {
			return &configpb.GerritConfig{
				MaxRevertibleCulpritAge: 21600,
				CreateRevertSettings:    &configpb.GerritConfig_RevertActionSettings{},
				SubmitRevertSettings:    &configpb.GerritConfig_RevertActionSettings{},
			}
		}

		t.Run("unauthorized project with actions enabled is invalid", func(t *testing.T) {
			cfg := newCfg()
			cfg.ActionsEnabled = true
			assert.Loosely(t, validate("unauthorized", cfg), should.ErrLike("project \"unauthorized\" is not authorized to enable Gerrit actions"))
		})

		t.Run("unauthorized project with create revert enabled is invalid", func(t *testing.T) {
			cfg := newCfg()
			cfg.ActionsEnabled = false
			cfg.CreateRevertSettings.Enabled = true
			assert.Loosely(t, validate("unauthorized", cfg), should.ErrLike("project \"unauthorized\" is not authorized to enable Gerrit actions"))
		})

		t.Run("unauthorized project with submit revert enabled is invalid", func(t *testing.T) {
			cfg := newCfg()
			cfg.ActionsEnabled = false
			cfg.SubmitRevertSettings.Enabled = true
			assert.Loosely(t, validate("unauthorized", cfg), should.ErrLike("project \"unauthorized\" is not authorized to enable Gerrit actions"))
		})

		t.Run("unauthorized project with nthsection enabled is invalid", func(t *testing.T) {
			cfg := newCfg()
			cfg.ActionsEnabled = false
			cfg.NthsectionSettings = &configpb.GerritConfig_NthSectionSettings{Enabled: true}
			assert.Loosely(t, validate("unauthorized", cfg), should.ErrLike("project \"unauthorized\" is not authorized to enable Gerrit actions"))
		})

		t.Run("unauthorized project with all actions disabled is valid", func(t *testing.T) {
			cfg := newCfg()
			cfg.ActionsEnabled = false
			cfg.CreateRevertSettings.Enabled = false
			cfg.SubmitRevertSettings.Enabled = false
			cfg.NthsectionSettings = &configpb.GerritConfig_NthSectionSettings{Enabled: false}
			assert.Loosely(t, validate("unauthorized", cfg), should.BeNil)
		})

		t.Run("authorized project with actions enabled is valid", func(t *testing.T) {
			cfg := newCfg()
			cfg.ActionsEnabled = true
			cfg.CreateRevertSettings.Enabled = true
			cfg.SubmitRevertSettings.Enabled = true
			assert.Loosely(t, validate("chromium", cfg), should.BeNil)
			assert.Loosely(t, validate("chrome", cfg), should.BeNil)
			assert.Loosely(t, validate("dawn", cfg), should.BeNil)
		})
	})
}
