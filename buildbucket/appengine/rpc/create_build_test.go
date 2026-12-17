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

package rpc

import (
	"context"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/structpb"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/data/rand/mathrand"
	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/filter/txndefer"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/secrets"
	"go.chromium.org/luci/server/secrets/testsecrets"
	"go.chromium.org/luci/server/tq"

	"go.chromium.org/luci/buildbucket"
	"go.chromium.org/luci/buildbucket/appengine/internal/buildtoken"
	"go.chromium.org/luci/buildbucket/appengine/internal/config"
	"go.chromium.org/luci/buildbucket/appengine/internal/metrics"
	"go.chromium.org/luci/buildbucket/appengine/model"
	"go.chromium.org/luci/buildbucket/appengine/rpc/testutil"
	"go.chromium.org/luci/buildbucket/bbperms"
	pb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/buildbucket/protoutil"
)

func validCreateBuildRequest() *pb.CreateBuildRequest {
	return &pb.CreateBuildRequest{
		Build: &pb.Build{
			Builder: &pb.BuilderID{
				Project: "project",
				Bucket:  "bucket",
				Builder: "builder",
			},
			Infra: &pb.BuildInfra{
				Bbagent: &pb.BuildInfra_BBAgent{
					PayloadPath: "kitchen-checkout",
					CacheDir:    "cache",
				},
				Buildbucket: &pb.BuildInfra_Buildbucket{
					Agent: &pb.BuildInfra_Buildbucket_Agent{
						Source: &pb.BuildInfra_Buildbucket_Agent_Source{
							DataType: &pb.BuildInfra_Buildbucket_Agent_Source_Cipd{
								Cipd: &pb.BuildInfra_Buildbucket_Agent_Source_CIPD{
									Package: "infra/tools/luci/bbagent/${platform}",
									Version: "canary-version",
									Server:  "cipd server",
								},
							},
						},
						Input: &pb.BuildInfra_Buildbucket_Agent_Input{
							Data: map[string]*pb.InputDataRef{
								"path_a": {
									DataType: &pb.InputDataRef_Cipd{
										Cipd: &pb.InputDataRef_CIPD{
											Specs: []*pb.InputDataRef_CIPD_PkgSpec{{Package: "pkg_a/${platform}", Version: "latest"}},
										},
									},
									OnPath: []string{"path_a/bin", "path_a"},
								},
								"path_b": {
									DataType: &pb.InputDataRef_Cipd{
										Cipd: &pb.InputDataRef_CIPD{
											Specs: []*pb.InputDataRef_CIPD_PkgSpec{{Package: "pkg_b/${platform}", Version: "latest"}},
										},
									},
									OnPath: []string{"path_b/bin", "path_b"},
								},
							},
						},
					},
				},
				Swarming: &pb.BuildInfra_Swarming{
					Hostname: "chromium-swarm.appspot.com",
					Priority: 25,
					TaskDimensions: []*pb.RequestedDimension{
						{
							Key:   "pool",
							Value: "example.pool",
						},
					},
					TaskServiceAccount: "example@account.com",
					Caches: []*pb.BuildInfra_Swarming_CacheEntry{
						{
							Name: "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
							Path: "builder",
							WaitForWarmCache: &durationpb.Duration{
								Seconds: 240,
							},
						},
					},
				},
				Logdog: &pb.BuildInfra_LogDog{
					Hostname: "host",
					Project:  "project",
				},
				Resultdb: &pb.BuildInfra_ResultDB{
					Hostname: "host",
				},
				Led: &pb.BuildInfra_Led{
					ShadowedBucket: "bucket",
				},
			},
			Input: &pb.Build_Input{
				Properties: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"key": {
							Kind: &structpb.Value_StringValue{
								StringValue: "value",
							},
						},
					},
				},
				GerritChanges: []*pb.GerritChange{
					{
						Host:     "h1",
						Project:  "b",
						Change:   1,
						Patchset: 1,
					},
				},
				Experiments: []string{"customized.exp.name", "luci.wellknown.exp"},
			},
			Exe: &pb.Executable{
				Cmd: []string{"recipes"},
			},
		},
		RequestId: "request_id",
	}
}

func TestValidateCreateBuildRequest(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, stringset.Set, *pb.CreateBuildRequest) {
		t.Helper()
		req := validCreateBuildRequest()
		wellknownExps := stringset.NewFromSlice("luci.wellknown.exp")
		ctx := memory.Use(context.Background())
		datastore.GetTestable(ctx).AutoIndex(true)
		datastore.GetTestable(ctx).Consistent(true)

		testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
			Acls: []*pb.Acl{
				{
					Identity: "user:caller@example.com",
					Role:     pb.Acl_SCHEDULER,
				},
			},
			Name: "bucket",
			Constraints: &pb.Bucket_Constraints{
				Pools:           []string{"example.pool"},
				ServiceAccounts: []string{"example@account.com"},
			},
		})

		assert.Loosely(t, config.SetTestSettingsCfg(ctx, &pb.SettingsCfg{
			Backends: []*pb.BackendSetting{
				{
					Target:   "swarming://chromium-swarm",
					Hostname: "chromium-swarm.appspot.com",
				},
			},
			Experiment: &pb.ExperimentSettings{
				Experiments: []*pb.ExperimentSettings_Experiment{
					{
						Name: "luci.wellknown.exp",
					},
				},
			},
			Logdog: &pb.LogDogSettings{
				Hostname: "host",
			},
			Resultdb: &pb.ResultDBSettings{
				Hostname: "host",
			},
			Cipd: &pb.CipdSettings{
				Server: "cipd server",
			},
			KnownPublicGerritHosts: []string{"global.example.com"},
		}), should.BeNil)

		return ctx, wellknownExps, req
	}

	t.Run("works", func(t *testing.T) {
		ctx, wellknownExps, req := setup(t)
		_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
		assert.Loosely(t, err, should.BeNil)
	})

	t.Run("properties over the ScheduleBuild size limit", func(t *testing.T) {
		// The limit on the properties of a ScheduleBuild request doesn't apply.
		ctx, wellknownExps, req := setup(t)
		req.Build.Input.Properties = propertiesOfSize(t, maxRequestedPropertiesSize+1)
		req.Build.Infra.Buildbucket.RequestedProperties = propertiesOfSize(t, maxRequestedPropertiesSize+1)
		_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
		assert.NoErr(t, err)
	})

	t.Run("mask", func(t *testing.T) {
		ctx, wellknownExps, req := setup(t)
		req.Mask = &pb.BuildMask{
			Fields: &fieldmaskpb.FieldMask{
				Paths: []string{
					"invalid",
				},
			},
		}
		_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
		assert.Loosely(t, err, should.ErrLike(`invalid mask`))
	})

	t.Run("RequestID", func(t *testing.T) {
		ctx, wellknownExps, req := setup(t)
		req.RequestId = "request/id"
		_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
		assert.Loosely(t, err, should.ErrLike(`request_id cannot contain '/'`))
	})

	t.Run("Build", func(t *testing.T) {
		t.Run("Builder", func(t *testing.T) {
			t.Run("invalid Builder", func(t *testing.T) {
				ctx, wellknownExps, req := setup(t)
				req.Build.Builder = &pb.BuilderID{
					Project: "project",
				}
				_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
				assert.Loosely(t, err, should.ErrLike(`build: builder: bucket is required`))
			})
			t.Run("w/o Builder", func(t *testing.T) {
				ctx, wellknownExps, req := setup(t)
				req.Build.Builder = nil
				_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
				assert.Loosely(t, err, should.ErrLike(`.build.builder: required`))
			})
		})

		t.Run("Exe", func(t *testing.T) {
			t.Run("cipd_package not specified", func(t *testing.T) {
				ctx, wellknownExps, req := setup(t)
				req.Build.Exe = &pb.Executable{
					Cmd: []string{"recipes"},
				}
				_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
				assert.Loosely(t, err, should.BeNil)
			})
			t.Run("cipd_package", func(t *testing.T) {
				ctx, wellknownExps, req := setup(t)
				req.Build.Exe = &pb.Executable{
					CipdPackage: "{Invalid}/${platform}",
				}
				_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
				assert.Loosely(t, err, should.ErrLike(`build: exe: cipd_package`))
			})
			t.Run("cipd_version", func(t *testing.T) {
				ctx, wellknownExps, req := setup(t)
				req.Build.Exe = &pb.Executable{
					CipdPackage: "valid/package/name/${platform}",
					CipdVersion: "+100",
				}
				_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
				assert.Loosely(t, err, should.ErrLike(`build: exe: cipd_version`))
			})
			t.Run("exe doesn't match agent", func(t *testing.T) {
				setupMismatch := func(t *testing.T) (context.Context, stringset.Set, *pb.CreateBuildRequest) {
					t.Helper()
					ctx, wellknownExps, req := setup(t)
					req.Build.Exe = &pb.Executable{
						CipdPackage: "valid/package/name/${platform}",
						CipdVersion: "version",
					}
					req.Build.Infra.Buildbucket.Agent.Purposes = map[string]pb.BuildInfra_Buildbucket_Agent_Purpose{
						"payload_path": pb.BuildInfra_Buildbucket_Agent_PURPOSE_EXE_PAYLOAD,
					}
					return ctx, wellknownExps, req
				}
				t.Run("payload in agentInput is not a CIPD Package", func(t *testing.T) {
					ctx, wellknownExps, req := setupMismatch(t)
					req.Build.Infra.Buildbucket.Agent.Input = &pb.BuildInfra_Buildbucket_Agent_Input{
						Data: map[string]*pb.InputDataRef{
							"payload_path": {
								DataType: &pb.InputDataRef_Cas{
									Cas: &pb.InputDataRef_CAS{
										CasInstance: "projects/project/instances/instance",
										Digest: &pb.InputDataRef_CAS_Digest{
											Hash:      "hash",
											SizeBytes: 1,
										},
									},
								},
							},
						},
					}
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: exe: not match build.infra.buildbucket.agent`))
				})
				t.Run("different package", func(t *testing.T) {
					ctx, wellknownExps, req := setupMismatch(t)
					req.Build.Infra.Buildbucket.Agent.Input = &pb.BuildInfra_Buildbucket_Agent_Input{
						Data: map[string]*pb.InputDataRef{
							"payload_path": {
								DataType: &pb.InputDataRef_Cipd{
									Cipd: &pb.InputDataRef_CIPD{
										Specs: []*pb.InputDataRef_CIPD_PkgSpec{{Package: "another", Version: "latest"}},
									},
								},
							},
						},
					}
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: exe: cipd_package does not match build.infra.buildbucket.agent`))
				})
				t.Run("different version", func(t *testing.T) {
					ctx, wellknownExps, req := setupMismatch(t)
					req.Build.Infra.Buildbucket.Agent.Input = &pb.BuildInfra_Buildbucket_Agent_Input{
						Data: map[string]*pb.InputDataRef{
							"payload_path": {
								DataType: &pb.InputDataRef_Cipd{
									Cipd: &pb.InputDataRef_CIPD{
										Specs: []*pb.InputDataRef_CIPD_PkgSpec{{Package: "valid/package/name/${platform}", Version: "latest"}},
									},
								},
							},
						},
					}
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: exe: cipd_version does not match build.infra.buildbucket.agent`))
				})
			})
		})

		t.Run("Input", func(t *testing.T) {
			t.Run("gerrit_changes", func(t *testing.T) {
				ctx, wellknownExps, req := setup(t)
				req.Build.Input.GerritChanges = []*pb.GerritChange{
					{
						Host: "host",
					},
				}
				_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
				assert.Loosely(t, err, should.ErrLike(`build: input: gerrit_changes`))
			})
			t.Run("gitiles_commit", func(t *testing.T) {
				ctx, wellknownExps, req := setup(t)
				req.Build.Input.GitilesCommit = &pb.GitilesCommit{
					Host: "host",
				}
				_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
				assert.Loosely(t, err, should.ErrLike(`build: input: gitiles_commit`))
			})
			t.Run("properties", func(t *testing.T) {
				ctx, wellknownExps, req := setup(t)
				req.Build.Input.Properties = &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"$recipe_engine/buildbucket": {
							Kind: &structpb.Value_StringValue{
								StringValue: "value",
							},
						},
					},
				}
				_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
				assert.Loosely(t, err, should.ErrLike(`build: input: properties`))
			})
			t.Run("experiments", func(t *testing.T) {
				ctx, wellknownExps, req := setup(t)
				req.Build.Input.Experiments = []string{"luci.not.wellknown"}
				_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
				assert.Loosely(t, err, should.ErrLike(`build: input: experiment "luci.not.wellknown"`))
			})
		})

		t.Run("Tags", func(t *testing.T) {
			cases := []struct {
				name string
				tags []*pb.StringPair
				err  any
			}{
				{
					name: "build_address",
					tags: []*pb.StringPair{
						{
							Key:   "build_address",
							Value: "value2",
						},
					},
					err: `tag "build_address" is reserved`,
				},
				{
					name: "leading_space",
					tags: []*pb.StringPair{
						{
							Key:   "k",
							Value: " v",
						},
					},
					err: `the value should have no leading or trailing spaces`,
				},
				{
					name: "trailing_space",
					tags: []*pb.StringPair{
						{
							Key:   "k",
							Value: "v ",
						},
					},
					err: `the value should have no leading or trailing spaces`,
				},
				{
					name: "key_has_colon",
					tags: []*pb.StringPair{
						{
							Key:   "k:k2",
							Value: "v",
						},
					},
					err: `tag key "k:k2" cannot have a colon`,
				},
				{
					name: "builder_conflicts",
					tags: []*pb.StringPair{
						{
							Key:   "builder",
							Value: "bldr1",
						},
						{
							Key:   "builder",
							Value: "bldr2",
						},
					},
					err: `tag "builder:bldr2" conflicts with tag "builder:bldr1"`,
				},
				{
					name: "buildset_too_long",
					tags: []*pb.StringPair{
						{
							Key:   "buildset",
							Value: strings.Repeat("a", buildSetMaxLength),
						},
					},
					err: `buildset tag is too long`,
				},
				{
					name: "buildset_not_match_gitiles_regex",
					tags: []*pb.StringPair{
						{
							Key:   "buildset",
							Value: "commit/gitiles/",
						},
					},
					err: `does not match regex`,
				},
				{
					name: "buildset_not_match_gerrit_regex",
					tags: []*pb.StringPair{
						{
							Key:   "buildset",
							Value: "patch/gerrit/",
						},
					},
					err: `does not match regex`,
				},
				{
					name: "buildset_gitiles_project_wrong_prefix",
					tags: []*pb.StringPair{
						{
							Key:   "buildset",
							Value: "commit/gitiles/prpject.example.com/a/prpject/src/+/d81d2e89d6c4c23a19e04187ca03adda2272f895",
						},
					},
					err: `gitiles project must not start with "a/"`,
				},
				{
					name: "buildset_gitiles_project_wrong_suffix",
					tags: []*pb.StringPair{
						{
							Key:   "buildset",
							Value: "commit/gitiles/prpject.example.com/prpject/src.git/+/d81d2e89d6c4c23a19e04187ca03adda2272f895",
						},
					},
					err: `gitiles project must not end with ".git"`,
				},
			}

			for _, c := range cases {
				t.Run(c.name, func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Tags = c.tags
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.That(t, err, should.ErrLike(c.err))
				})
			}
		})

		t.Run("Infra", func(t *testing.T) {
			t.Run("buildbucket", func(t *testing.T) {
				t.Run("host", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Buildbucket.Hostname = "wrong.appspot.com"
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: infra: buildbucket: incorrect hostname, want: app.appspot.com, got: wrong.appspot.com`))
				})
				t.Run("agent", func(t *testing.T) {
					t.Run("input", func(t *testing.T) {
						t.Run("package", func(t *testing.T) {
							ctx, wellknownExps, req := setup(t)
							req.Build.Infra.Buildbucket.Agent.Input = &pb.BuildInfra_Buildbucket_Agent_Input{
								Data: map[string]*pb.InputDataRef{
									"path_a": {
										DataType: &pb.InputDataRef_Cipd{
											Cipd: &pb.InputDataRef_CIPD{
												Specs: []*pb.InputDataRef_CIPD_PkgSpec{{Package: "", Version: "latest"}},
											},
										},
									},
								},
							}
							_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
							assert.Loosely(t, err, should.ErrLike(`build: infra: buildbucket: agent: input: [path_a]: [0]: cipd.package`))
						})
						t.Run("version", func(t *testing.T) {
							ctx, wellknownExps, req := setup(t)
							req.Build.Infra.Buildbucket.Agent.Input = &pb.BuildInfra_Buildbucket_Agent_Input{
								Data: map[string]*pb.InputDataRef{
									"path_a": {
										DataType: &pb.InputDataRef_Cipd{
											Cipd: &pb.InputDataRef_CIPD{
												Specs: []*pb.InputDataRef_CIPD_PkgSpec{{Package: "a/package/${platform}", Version: ""}},
											},
										},
									},
								},
							}
							_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
							assert.Loosely(t, err, should.ErrLike(`build: infra: buildbucket: agent: input: [path_a]: [0]: cipd.version`))
						})
						t.Run("cas instance", func(t *testing.T) {
							ctx, wellknownExps, req := setup(t)
							req.Build.Infra.Buildbucket.Agent.Input = &pb.BuildInfra_Buildbucket_Agent_Input{
								Data: map[string]*pb.InputDataRef{
									"path_a": {
										DataType: &pb.InputDataRef_Cas{
											Cas: &pb.InputDataRef_CAS{
												CasInstance: "instance",
											},
										},
									},
								},
							}
							_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
							assert.Loosely(t, err, should.ErrLike(`build: infra: buildbucket: agent: input: [path_a]: cas.cas_instance`))
						})
						t.Run("cas digest", func(t *testing.T) {
							ctx, wellknownExps, req := setup(t)
							req.Build.Infra.Buildbucket.Agent.Input = &pb.BuildInfra_Buildbucket_Agent_Input{
								Data: map[string]*pb.InputDataRef{
									"path_a": {
										DataType: &pb.InputDataRef_Cas{
											Cas: &pb.InputDataRef_CAS{
												CasInstance: "projects/project/instances/instance",
											},
										},
									},
								},
							}
							_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
							assert.Loosely(t, err, should.ErrLike(`build: infra: buildbucket: agent: input: [path_a]: cas.digest`))
						})
						t.Run("cas digest size", func(t *testing.T) {
							ctx, wellknownExps, req := setup(t)
							req.Build.Infra.Buildbucket.Agent.Input = &pb.BuildInfra_Buildbucket_Agent_Input{
								Data: map[string]*pb.InputDataRef{
									"path_a": {
										DataType: &pb.InputDataRef_Cas{
											Cas: &pb.InputDataRef_CAS{
												CasInstance: "projects/project/instances/instance",
												Digest: &pb.InputDataRef_CAS_Digest{
													Hash:      "hash",
													SizeBytes: -1,
												},
											},
										},
									},
								},
							}
							_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
							assert.Loosely(t, err, should.ErrLike(`build: infra: buildbucket: agent: input: [path_a]: cas.digest.size_bytes`))
						})
						t.Run("data cipd server incorrect", func(t *testing.T) {
							ctx, wellknownExps, req := setup(t)
							req.Build.Infra.Buildbucket.Agent.Input.Data["path_a"].GetCipd().Server = "wrong_server"
							_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
							assert.Loosely(t, err, should.ErrLike(`build: infra: buildbucket: agent: input: [path_a]: cipd.server: incorrect server, want: cipd server, got: wrong_server`))
						})
						t.Run("data cipd server defaulted", func(t *testing.T) {
							ctx, wellknownExps, req := setup(t)
							req.Build.Infra.Buildbucket.Agent.Input.Data["path_a"].GetCipd().Server = ""
							_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
							assert.Loosely(t, err, should.BeNil)
							assert.Loosely(t, req.Build.Infra.Buildbucket.Agent.Input.Data["path_a"].GetCipd().Server, should.Equal("cipd server"))
						})
					})
					t.Run("source", func(t *testing.T) {
						t.Run("package", func(t *testing.T) {
							ctx, wellknownExps, req := setup(t)
							req.Build.Infra.Buildbucket.Agent.Source.GetCipd().Package = "cipd/package"
							_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
							assert.Loosely(t, err, should.ErrLike(`build: infra: buildbucket: agent: source: cipd.package`))
						})
						t.Run("version", func(t *testing.T) {
							ctx, wellknownExps, req := setup(t)
							req.Build.Infra.Buildbucket.Agent.Source.GetCipd().Version = "+100"
							_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
							assert.Loosely(t, err, should.ErrLike(`build: infra: buildbucket: agent: source: cipd.version`))
						})
						t.Run("server incorrect", func(t *testing.T) {
							ctx, wellknownExps, req := setup(t)
							req.Build.Infra.Buildbucket.Agent.Source.GetCipd().Server = "wrong_server"
							_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
							assert.Loosely(t, err, should.ErrLike(`build: infra: buildbucket: agent: source: cipd.server: incorrect server, want: cipd server, got: wrong_server`))
						})
						t.Run("server defaulted", func(t *testing.T) {
							ctx, wellknownExps, req := setup(t)
							req.Build.Infra.Buildbucket.Agent.Source.GetCipd().Server = ""
							_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
							assert.Loosely(t, err, should.BeNil)
							assert.Loosely(t, req.Build.Infra.Buildbucket.Agent.Source.GetCipd().Server, should.Equal("cipd server"))
						})
					})
					t.Run("purposes", func(t *testing.T) {
						ctx, wellknownExps, req := setup(t)
						req.Build.Infra.Buildbucket.Agent.Input = &pb.BuildInfra_Buildbucket_Agent_Input{
							Data: map[string]*pb.InputDataRef{
								"path_a": {
									DataType: &pb.InputDataRef_Cipd{
										Cipd: &pb.InputDataRef_CIPD{
											Specs: []*pb.InputDataRef_CIPD_PkgSpec{{Package: "pkg_a/${platform}", Version: "latest"}},
										},
									},
									OnPath: []string{"path_a/bin", "path_a"},
								},
							},
						}
						req.Build.Infra.Buildbucket.Agent.Purposes = map[string]pb.BuildInfra_Buildbucket_Agent_Purpose{
							"path_b": pb.BuildInfra_Buildbucket_Agent_PURPOSE_BBAGENT_UTILITY,
						}
						_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
						assert.Loosely(t, err, should.ErrLike(`build: infra: buildbucket: agent: purposes`))
					})
				})
				t.Run("known_public_gerrit_hosts", func(t *testing.T) {
					t.Run("syntax", func(t *testing.T) {
						ctx, wellknownExps, req := setup(t)
						req.Build.Infra.Buildbucket.KnownPublicGerritHosts = []string{"https://host"}
						_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
						assert.Loosely(t, err, should.ErrLike(`build: infra: buildbucket: known_public_gerrit_hosts: must not contain "://"`))
					})
					t.Run("merging", func(t *testing.T) {
						ctx, wellknownExps, req := setup(t)
						req.Build.Infra.Buildbucket.KnownPublicGerritHosts = []string{"custom.example.com"}
						_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
						assert.Loosely(t, err, should.BeNil)
						assert.Loosely(t, req.Build.Infra.Buildbucket.KnownPublicGerritHosts, should.Match([]string{"custom.example.com", "global.example.com"}))
					})
				})
			})

			t.Run("swarming", func(t *testing.T) {
				t.Run("hostname", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Swarming.Hostname = "https://host"
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: infra: swarming: hostname: unknown host`))
				})
				t.Run("priority", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Swarming.Priority = 500
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: infra: swarming: priority must be in [0, 255]`))
				})
				t.Run("task_dimensions", func(t *testing.T) {
					t.Run("empty key", func(t *testing.T) {
						ctx, wellknownExps, req := setup(t)
						req.Build.Infra.Swarming.TaskDimensions = []*pb.RequestedDimension{
							{
								Key: "",
							},
						}
						_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
						assert.Loosely(t, err, should.ErrLike(`build: infra: swarming: task_dimensions: [0]: the key cannot be empty`))
					})
					t.Run("empty value", func(t *testing.T) {
						ctx, wellknownExps, req := setup(t)
						req.Build.Infra.Swarming.TaskDimensions = []*pb.RequestedDimension{
							{
								Key:   "key",
								Value: "",
							},
						}
						_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
						assert.Loosely(t, err, should.ErrLike(`build: infra: swarming: task_dimensions: [0]: the value cannot be empty`))
					})
					t.Run("expiration", func(t *testing.T) {
						ctx, wellknownExps, req := setup(t)
						req.Build.Infra.Swarming.TaskDimensions = []*pb.RequestedDimension{
							{
								Key:   "key",
								Value: "value",
								Expiration: &durationpb.Duration{
									Seconds: 200,
								},
							},
						}
						_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
						assert.Loosely(t, err, should.ErrLike(`build: infra: swarming: task_dimensions: [0]: expiration:`))
					})
				})
			})

			t.Run("logdog", func(t *testing.T) {
				t.Run("hostname incorrect", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Logdog.Hostname = "wrong_host"
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: infra: logdog: hostname: incorrect hostname, want: host, got: wrong_host`))
				})
				t.Run("hostname required", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Logdog.Hostname = ""
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`.build.infra.logdog.hostname: required`))
				})
			})

			t.Run("resultdb", func(t *testing.T) {
				t.Run("hostname incorrect", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Resultdb.Hostname = "wrong_host"
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: infra: resultdb: hostname: incorrect hostname, want: host, got: wrong_host`))
				})
				t.Run("hostname required", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Resultdb.Hostname = ""
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`.build.infra.resultdb.hostname: required`))
				})
			})
			t.Run("led", func(t *testing.T) {
				t.Run("required", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Led = nil
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`.build.infra.led: required`))
				})
			})
			t.Run("backend", func(t *testing.T) {
				t.Run("swarmingAndBackendBothSet", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Backend = &pb.BuildInfra_Backend{
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "swarming://chromium-swarm",
							},
						},
					}
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: infra: can only have one of backend or swarming in build infra. both were provided`))
				})
				t.Run("targetIsNotValid", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Swarming = nil
					req.Build.Infra.Backend = &pb.BuildInfra_Backend{
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "swarming://v8-swarm",
							},
						},
					}
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: infra: backend: could not find target in global config settings`))
				})
				t.Run("task_dimensions", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Swarming = nil
					req.Build.Infra.Backend = &pb.BuildInfra_Backend{
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "swarming://chromium-swarm",
							},
						},
						TaskDimensions: []*pb.RequestedDimension{
							{
								Key: "",
							},
						},
					}
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: infra: backend: task_dimensions: [0]: the key cannot be empty`))
				})
				t.Run("caches", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Swarming = nil
					req.Build.Infra.Backend = &pb.BuildInfra_Backend{
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "swarming://chromium-swarm",
							},
						},
						Caches: []*pb.CacheEntry{
							{
								Path: "builder",
								WaitForWarmCache: &durationpb.Duration{
									Seconds: 240,
								},
							},
						},
					}
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: infra: backend: caches: 0th cache: name unspecified`))
				})
				t.Run("priority too large", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Swarming = nil
					req.Build.Infra.Backend = &pb.BuildInfra_Backend{
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "swarming://chromium-swarm",
							},
						},
						Config: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"priority": {
									Kind: &structpb.Value_NumberValue{NumberValue: 500},
								},
							},
						},
					}
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: infra: backend: config: priority must be in [0, 255]`))
				})
				t.Run("priority not number", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Swarming = nil
					req.Build.Infra.Backend = &pb.BuildInfra_Backend{
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "swarming://chromium-swarm",
							},
						},
						Config: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"priority": {
									Kind: &structpb.Value_StringValue{StringValue: "a"},
								},
							},
						},
					}
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: infra: backend: config: priority must be a number`))
				})
				t.Run("hostname incorrect", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Swarming = nil
					req.Build.Infra.Backend = &pb.BuildInfra_Backend{
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "swarming://chromium-swarm",
							},
						},
						Hostname: "wrong_host",
					}
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.ErrLike(`build: infra: backend: hostname: incorrect hostname, want: chromium-swarm.appspot.com, got: wrong_host`))
				})
				t.Run("hostname defaulted", func(t *testing.T) {
					ctx, wellknownExps, req := setup(t)
					req.Build.Infra.Swarming = nil
					req.Build.Infra.Backend = &pb.BuildInfra_Backend{
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "swarming://chromium-swarm",
							},
						},
						TaskDimensions: []*pb.RequestedDimension{
							{
								Key:   "pool",
								Value: "example.pool",
							},
						},
						Config: &structpb.Struct{
							Fields: map[string]*structpb.Value{
								"service_account": {
									Kind: &structpb.Value_StringValue{StringValue: "example@account.com"},
								},
							},
						},
					}
					_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, req.Build.Infra.Backend.Hostname, should.Equal("chromium-swarm.appspot.com"))
				})
			})
		})

		t.Run("output_only fields are cleared", func(t *testing.T) {
			ctx, wellknownExps, req := setup(t)
			req.Build.Id = 87654321
			_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, req.Build.Id, should.BeZero)
		})
	})

	t.Run("BucketConstraints", func(t *testing.T) {
		t.Run("no bucket constraints", func(t *testing.T) {
			ctx, wellknownExps, req := setup(t)
			testutil.PutBucket(ctx, "project", "bucket", nil)

			ctx = auth.WithState(ctx, &authtest.FakeState{
				Identity: "user:someone@example.com",
				IdentityPermissions: []authtest.RealmPermission{
					{Realm: "project:bucket", Permission: bbperms.BuildsCreate},
				},
			})
			_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
			assert.Loosely(t, err, should.ErrLike(`constraints for project:bucket not found`))
		})
		t.Run("pool not allowed", func(t *testing.T) {
			ctx, wellknownExps, req := setup(t)
			testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
				Constraints: &pb.Bucket_Constraints{
					Pools:           []string{"different.pool"},
					ServiceAccounts: []string{"example@account.com"},
				}})

			ctx = auth.WithState(ctx, &authtest.FakeState{
				Identity: "user:someone@example.com",
				IdentityPermissions: []authtest.RealmPermission{
					{Realm: "project:bucket", Permission: bbperms.BuildsCreate},
				},
			})
			_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
			assert.Loosely(t, err, should.ErrLike(`pool: example.pool not allowed`))
		})
		t.Run("service account not allowed", func(t *testing.T) {
			ctx, wellknownExps, req := setup(t)
			testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
				Constraints: &pb.Bucket_Constraints{
					Pools:           []string{"example.pool"},
					ServiceAccounts: []string{"different@account.com"},
				}})

			ctx = auth.WithState(ctx, &authtest.FakeState{
				Identity: "user:someone@example.com",
				IdentityPermissions: []authtest.RealmPermission{
					{Realm: "project:bucket", Permission: bbperms.BuildsCreate},
				},
			})
			_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
			assert.Loosely(t, err, should.ErrLike(`service_account: example@account.com not allowed`))
		})

		t.Run("backend", func(t *testing.T) {
			setupBackend := func(t *testing.T) (context.Context, stringset.Set, *pb.CreateBuildRequest) {
				t.Helper()
				ctx, wellknownExps, req := setup(t)
				req.Build.Infra.Swarming = nil
				req.Build.Infra.Backend = &pb.BuildInfra_Backend{
					Task: &pb.Task{
						Id: &pb.TaskID{
							Target: "swarming://chromium-swarm",
						},
					},
					TaskDimensions: []*pb.RequestedDimension{
						{
							Key:   "pool",
							Value: "example.pool",
						},
					},
					Config: &structpb.Struct{
						Fields: map[string]*structpb.Value{
							"service_account": {
								Kind: &structpb.Value_StringValue{StringValue: "example@account.com"},
							},
						},
					},
				}
				return ctx, wellknownExps, req
			}

			t.Run("pool not allowed", func(t *testing.T) {
				ctx, wellknownExps, req := setupBackend(t)
				testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
					Constraints: &pb.Bucket_Constraints{
						Pools:           []string{"different.pool"},
						ServiceAccounts: []string{"example@account.com"},
					}})

				ctx = auth.WithState(ctx, &authtest.FakeState{
					Identity: "user:someone@example.com",
					IdentityPermissions: []authtest.RealmPermission{
						{Realm: "project:bucket", Permission: bbperms.BuildsCreate},
					},
				})
				_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
				assert.Loosely(t, err, should.ErrLike(`pool: example.pool not allowed`))
			})
			t.Run("service account not allowed", func(t *testing.T) {
				ctx, wellknownExps, req := setupBackend(t)
				testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
					Constraints: &pb.Bucket_Constraints{
						Pools:           []string{"example.pool"},
						ServiceAccounts: []string{"different@account.com"},
					}})

				ctx = auth.WithState(ctx, &authtest.FakeState{
					Identity: "user:someone@example.com",
					IdentityPermissions: []authtest.RealmPermission{
						{Realm: "project:bucket", Permission: bbperms.BuildsCreate},
					},
				})
				_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
				assert.Loosely(t, err, should.ErrLike(`service_account: example@account.com not allowed`))
			})
		})
	})

	t.Run("invalid request", func(t *testing.T) {
		ctx, wellknownExps, req := setup(t)
		testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
			Constraints: &pb.Bucket_Constraints{
				Pools:           []string{"example.pool"},
				ServiceAccounts: []string{"example@account.com"},
			}})

		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: "user:someone@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{Realm: "project:bucket", Permission: bbperms.BuildsCreate},
			},
		})
		req.RequestId = "request/id"
		_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
		assert.Loosely(t, err, should.ErrLike(`request_id cannot contain '/'`))
	})

	t.Run("CreateBuild specified output_only fields are cleared", func(t *testing.T) {
		ctx, wellknownExps, req := setup(t)
		req.Build.Status = pb.Status_SCHEDULED
		req.Build.SummaryMarkdown = "random string"
		_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, req.Build.Status, should.Equal(pb.Status_STATUS_UNSPECIFIED))
		assert.Loosely(t, req.Build.SummaryMarkdown, should.BeEmpty)
	})

	t.Run("CreateBuild ensures required fields", func(t *testing.T) {
		t.Run("top level required fields are ensured", func(t *testing.T) {
			ctx, wellknownExps, req := setup(t)
			req.Build.Infra = nil
			_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
			assert.Loosely(t, err, should.ErrLike(".build.infra: required"))
		})

		t.Run("sub fields are required if their upper level is non nil", func(t *testing.T) {
			ctx, wellknownExps, req := setup(t)
			req.Build.Infra.Swarming = nil
			req.Build.Infra.Backend = &pb.BuildInfra_Backend{
				Task: &pb.Task{
					Id: &pb.TaskID{
						Target: "swarming://chromium-swarm",
					},
				},
				TaskDimensions: []*pb.RequestedDimension{
					{
						Key:   "pool",
						Value: "example.pool",
					},
				},
				Config: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"service_account": {
							Kind: &structpb.Value_StringValue{StringValue: "example@account.com"},
						},
					},
				},
			}
			_, err := validateCreateBuildRequest(ctx, wellknownExps, req)
			assert.Loosely(t, err, should.BeNil)

			req.Build.Infra.Backend = nil
			req.Build.Infra.Swarming = &pb.BuildInfra_Swarming{}
			_, err = validateCreateBuildRequest(ctx, wellknownExps, req)
			assert.Loosely(t, err, should.ErrLike(".build.infra.swarming.hostname: required"))
		})
	})
}

func TestCreateBuild(t *testing.T) {
	setup := func(t *testing.T) (context.Context, *Builds, *pb.CreateBuildRequest, func() any) {
		t.Helper()
		srv := &Builds{}
		ctx := txndefer.FilterRDS(memory.Use(context.Background()))
		ctx = metrics.WithServiceInfo(ctx, "svc", "job", "ins")
		ctx, _ = metrics.WithCustomMetrics(ctx, &pb.SettingsCfg{})
		ctx = mathrand.Set(ctx, rand.New(rand.NewSource(0)))
		ctx, _ = testclock.UseTime(ctx, testclock.TestRecentTimeUTC)
		ctx, sch := tq.TestingContext(ctx, nil)
		store := &testsecrets.Store{
			Secrets: map[string]secrets.Secret{
				"key": {Active: []byte("stuff")},
			},
		}
		ctx = secrets.Use(ctx, store)
		ctx = secrets.GeneratePrimaryTinkAEADForTest(ctx)

		datastore.GetTestable(ctx).AutoIndex(true)
		datastore.GetTestable(ctx).Consistent(true)
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: "user:caller@example.com",
		})
		assert.Loosely(t, config.SetTestSettingsCfg(ctx, &pb.SettingsCfg{
			Backends: []*pb.BackendSetting{
				{
					Target:   "swarming://chromium-swarm",
					Hostname: "chromium-swarm.appspot.com",
				},
			},
			Experiment: &pb.ExperimentSettings{
				Experiments: []*pb.ExperimentSettings_Experiment{
					{
						Name: "luci.wellknown.exp",
					},
				},
			},
			Logdog: &pb.LogDogSettings{
				Hostname: "host",
			},
			Resultdb: &pb.ResultDBSettings{
				Hostname: "host",
			},
			Cipd: &pb.CipdSettings{
				Server: "cipd server",
			},
			KnownPublicGerritHosts: []string{"global.example.com"},
		}), should.BeNil)

		req := validCreateBuildRequest()
		req.Build.Infra.Swarming = nil
		req.Build.Infra.Backend = &pb.BuildInfra_Backend{
			Task: &pb.Task{
				Id: &pb.TaskID{
					Target: "swarming://chromium-swarm",
				},
			},
			TaskDimensions: []*pb.RequestedDimension{
				{
					Key:   "pool",
					Value: "example.pool",
				},
			},
			Config: &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"priority":        structpb.NewNumberValue(25),
					"service_account": structpb.NewStringValue("example@account.com"),
				},
			},
			Caches: []*pb.CacheEntry{
				{
					Name: "builder_1809c38861a9996b1748e4640234fbd089992359f6f23f62f68deb98528f5f2b_v2",
					Path: "builder",
					WaitForWarmCache: &durationpb.Duration{
						Seconds: 60,
					},
				},
			},
		}

		return ctx, srv, req, func() any { return sch.Tasks() }
	}

	t.Run("with parent", func(t *testing.T) {
		t.Run("parent ended", func(t *testing.T) {
			ctx, srv, req, _ := setup(t)
			pTok, err := buildtoken.GenerateToken(ctx, 97654321, pb.TokenBody_BUILD)
			assert.Loosely(t, err, should.BeNil)

			ctx = metadata.NewIncomingContext(ctx, metadata.Pairs(buildbucket.BuildbucketTokenHeader, pTok))

			ctx = auth.WithState(ctx, &authtest.FakeState{
				Identity: "user:someone@example.com",
				IdentityPermissions: []authtest.RealmPermission{
					{Realm: "project:bucket", Permission: bbperms.BuildsCreate},
					{Realm: "project:bucket", Permission: bbperms.BuildsGet},
				},
			})
			testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
				Constraints: &pb.Bucket_Constraints{
					Pools:           []string{"example.pool"},
					ServiceAccounts: []string{"example@account.com"},
				}})
			testutil.PutBuilder(ctx, "project", "bucket", "parent")
			pBld := &model.Build{
				ID: 97654321,
				Proto: &pb.Build{
					Id: 97654321,
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "parent",
					},
					Status: pb.Status_SUCCESS,
				},
				UpdateToken: pTok,
			}
			pInfra := &model.BuildInfra{Build: datastore.KeyForObj(ctx, pBld)}
			assert.Loosely(t, datastore.Put(ctx, pBld, pInfra), should.BeNil)
			_, err = srv.CreateBuild(ctx, req)
			assert.Loosely(t, err, should.ErrLike(`97654321 has ended, cannot add child to it`))
		})

		t.Run("pass", func(t *testing.T) {
			ctx, srv, req, schTasks := setup(t)
			pTok, _ := buildtoken.GenerateToken(ctx, 97654321, pb.TokenBody_BUILD)
			ctx = metadata.NewIncomingContext(ctx, metadata.Pairs(buildbucket.BuildbucketTokenHeader, pTok))

			ctx = auth.WithState(ctx, &authtest.FakeState{
				Identity: "user:someone@example.com",
				IdentityPermissions: []authtest.RealmPermission{
					{Realm: "project:bucket", Permission: bbperms.BuildsCreate},
					{Realm: "project:bucket", Permission: bbperms.BuildsGet},
				},
			})
			testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
				Constraints: &pb.Bucket_Constraints{
					Pools:           []string{"example.pool"},
					ServiceAccounts: []string{"example@account.com"},
				}})
			testutil.PutBuilder(ctx, "project", "bucket", "parent")
			pBld := &model.Build{
				ID: 97654321,
				Proto: &pb.Build{
					Id: 97654321,
					Builder: &pb.BuilderID{
						Project: "project",
						Bucket:  "bucket",
						Builder: "parent",
					},
					Status: pb.Status_STARTED,
				},
				UpdateToken: pTok,
			}
			assert.Loosely(t, datastore.Put(ctx, pBld), should.BeNil)
			assert.Loosely(t, datastore.Put(ctx, &model.BuildInfra{
				Build: datastore.KeyForObj(ctx, pBld),
				Proto: &pb.BuildInfra{
					Backend: &pb.BuildInfra_Backend{
						Task: &pb.Task{
							Id: &pb.TaskID{
								Target: "swarming://swarming-host",
								Id:     "544239050",
							},
						},
					},
				},
			}), should.BeNil)
			req.Mask = &pb.BuildMask{
				Fields: &fieldmaskpb.FieldMask{
					Paths: []string{
						"id",
						"tags",
						"ancestor_ids",
					},
				},
			}
			b, err := srv.CreateBuild(ctx, req)
			assert.Loosely(t, b, should.NotBeNil)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, schTasks(), should.HaveLength(2))
			assert.Loosely(t, protoutil.StringPairMap(b.Tags).Format(), should.Match([]string{"parent_task_id:544239051"}))
			assert.Loosely(t, b.AncestorIds, should.Match([]int64{97654321}))
		})
	})

	t.Run("passes", func(t *testing.T) {
		ctx, srv, req, schTasks := setup(t)
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: "user:someone@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{Realm: "project:bucket", Permission: bbperms.BuildsCreate},
			},
		})
		testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
			Constraints: &pb.Bucket_Constraints{
				Pools:           []string{"example.pool"},
				ServiceAccounts: []string{"example@account.com"},
			}})
		testutil.PutBuilder(ctx, "project", "bucket", "builder")

		b, err := srv.CreateBuild(ctx, req)
		assert.Loosely(t, b, should.NotBeNil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, schTasks(), should.HaveLength(2))

		// Check datastore.
		bld := &model.Build{ID: b.Id}
		bs := &model.BuildStatus{Build: datastore.KeyForObj(ctx, &model.Build{ID: b.Id})}
		assert.Loosely(t, datastore.Get(ctx, bld, bs), should.BeNil)
		assert.Loosely(t, bs.Status, should.Equal(pb.Status_SCHEDULED))
		assert.Loosely(t, bs.BuildAddress, should.Equal(fmt.Sprintf("project/bucket/builder/b%d", b.Id)))
	})

	t.Run("passes with backend", func(t *testing.T) {
		ctx, srv, req, schTasks := setup(t)
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: "user:someone@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{Realm: "project:bucket", Permission: bbperms.BuildsCreate},
			},
		})
		testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
			Constraints: &pb.Bucket_Constraints{
				Pools:           []string{"example.pool"},
				ServiceAccounts: []string{"example@account.com"},
			}})
		testutil.PutBuilder(ctx, "project", "bucket", "builder", testutil.WithBackend("swarming://chromium-swarm"))
		req.Build.Infra.Swarming = nil
		req.Build.Infra.Backend = &pb.BuildInfra_Backend{
			Task: &pb.Task{
				Id: &pb.TaskID{
					Target: "swarming://chromium-swarm",
				},
			},
			TaskDimensions: []*pb.RequestedDimension{
				{
					Key:   "pool",
					Value: "example.pool",
				},
			},
			Config: &structpb.Struct{
				Fields: map[string]*structpb.Value{
					"service_account": {
						Kind: &structpb.Value_StringValue{StringValue: "example@account.com"},
					},
				},
			},
		}

		b, err := srv.CreateBuild(ctx, req)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, b, should.NotBeNil)
		assert.Loosely(t, schTasks(), should.HaveLength(2))

		// Check datastore.
		bld := &model.Build{ID: b.Id}
		assert.Loosely(t, datastore.Get(ctx, bld), should.BeNil)
	})

	t.Run("logdog prefix", func(t *testing.T) {
		ctx, srv, req, _ := setup(t)
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity: "user:someone@example.com",
			IdentityPermissions: []authtest.RealmPermission{
				{Realm: "project:bucket", Permission: bbperms.BuildsCreate},
			},
		})
		testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
			Constraints: &pb.Bucket_Constraints{
				Pools:           []string{"example.pool"},
				ServiceAccounts: []string{"example@account.com"},
			}})
		testutil.PutBuilder(ctx, "project", "bucket", "builder")
		req.Mask = &pb.BuildMask{AllFields: true}

		b1, err := srv.CreateBuild(ctx, req)
		assert.Loosely(t, err, should.BeNil)
		// Withheld while SCHEDULED.
		assert.Loosely(t, b1.GetInfra().GetLogdog().GetPrefix(), should.BeEmpty)

		inf1 := &model.BuildInfra{Build: datastore.KeyForObj(ctx, &model.Build{ID: b1.Id})}
		assert.Loosely(t, datastore.Get(ctx, inf1), should.BeNil)
		pfx1 := inf1.Proto.GetLogdog().GetPrefix()
		assert.Loosely(t, pfx1, should.MatchRegexp(fmt.Sprintf(`^buildbucket/[^/]+/%d/[0-9a-f]{32}$`, b1.Id)))

		req.RequestId = "request_id_2"
		b2, err := srv.CreateBuild(ctx, req)
		assert.Loosely(t, err, should.BeNil)
		inf2 := &model.BuildInfra{Build: datastore.KeyForObj(ctx, &model.Build{ID: b2.Id})}
		assert.Loosely(t, datastore.Get(ctx, inf2), should.BeNil)
		assert.Loosely(t, inf2.Proto.GetLogdog().GetPrefix(), should.NotEqual(pfx1))
	})

	t.Run("fails", func(t *testing.T) {
		t.Run("permission denied", func(t *testing.T) {
			ctx, srv, req, _ := setup(t)
			ctx = auth.WithState(ctx, &authtest.FakeState{
				Identity: "user:someone@example.com",
				IdentityPermissions: []authtest.RealmPermission{
					{Realm: "project:bucket", Permission: bbperms.BuildersGet},
				},
			})
			testutil.PutBucket(ctx, "project", "bucket", &pb.Bucket{
				Constraints: &pb.Bucket_Constraints{
					Pools:           []string{"example.pool"},
					ServiceAccounts: []string{"example@account.com"},
				}})
			testutil.PutBuilder(ctx, "project", "bucket", "builder")
			bld, err := srv.CreateBuild(ctx, req)
			assert.Loosely(t, bld, should.BeNil)
			assert.Loosely(t, err, should.ErrLike(`does not have permission "buildbucket.builds.create" in bucket "project/bucket"`))
		})
	})
}
