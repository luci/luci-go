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

package rerun

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/golang/mock/gomock"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	bbpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"

	"go.chromium.org/luci/bisection/internal/buildbucket"
	"go.chromium.org/luci/bisection/model"
	pb "go.chromium.org/luci/bisection/proto/v1"
	"go.chromium.org/luci/bisection/util"
	"go.chromium.org/luci/bisection/util/testutil"
)

func TestRerun(t *testing.T) {
	t.Parallel()

	type rerunFixture struct {
		c                   context.Context
		mc                  *buildbucket.MockedClient
		bootstrapProperties *structpb.Struct
		builderConfig       *structpb.Struct
		targetBuilder       *structpb.Struct
		res                 *bbpb.Build
		targetBuilderID     *bbpb.BuilderID
		builderItemRes      *bbpb.BuilderItem
	}

	setup := func(t *testing.T) rerunFixture {
		t.Helper()
		c := memory.Use(context.Background())
		cl := testclock.New(testclock.TestTimeUTC)
		c = clock.Set(c, cl)

		// Setup mock for buildbucket
		ctl := gomock.NewController(t)
		t.Cleanup(ctl.Finish)
		mc := buildbucket.NewMockedClient(c, ctl)
		c = mc.Ctx
		bootstrapProperties := &structpb.Struct{
			Fields: map[string]*structpb.Value{
				"bs_key_1": structpb.NewStringValue("bs_val_1"),
			},
		}

		builderConfig := &structpb.Struct{
			Fields: map[string]*structpb.Value{
				"some_config": structpb.NewStringValue("some_value"),
			},
		}

		targetBuilder := &structpb.Struct{
			Fields: map[string]*structpb.Value{
				"builder": structpb.NewStringValue("linux-test"),
				"group":   structpb.NewStringValue("buildergroup1"),
			},
		}

		res := &bbpb.Build{
			Builder: &bbpb.BuilderID{
				Project: "chromium",
				Bucket:  "ci",
				Builder: "linux-test",
			},
			Input: &bbpb.Build_Input{
				Properties: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"builder_group":                        structpb.NewStringValue("buildergroup1"),
						"$bootstrap/properties":                structpb.NewStructValue(bootstrapProperties),
						"$build/chromium_tests_builder_config": structpb.NewStructValue(builderConfig),
						"another_prop":                         structpb.NewStringValue("another_val"),
					},
				},
			},
			Infra: &bbpb.BuildInfra{
				Swarming: &bbpb.BuildInfra_Swarming{
					TaskDimensions: []*bbpb.RequestedDimension{
						{
							Key:   "dimen_key_1",
							Value: "dimen_val_1",
						},
						{
							Key:   "os",
							Value: "ubuntu",
						},
						{
							Key:   "gpu",
							Value: "Intel",
						},
					},
				},
			},
		}
		targetBuilderID := &bbpb.BuilderID{
			Project: "chromium",
			Bucket:  "findit",
			Builder: "gofindit-culprit-verification",
		}

		builderItemRes := &bbpb.BuilderItem{
			Id: res.Builder,
			Config: &bbpb.BuilderConfig{
				Properties: `{
					"builder_group": "buildergroup1",
					"$bootstrap/properties": {"bs_key_1": "bs_val_1"},
					"$build/chromium_tests_builder_config": {"some_config": "some_value"},
					"another_prop": "another_val"
				}`,
			},
		}
		return rerunFixture{
			c:                   c,
			mc:                  mc,
			bootstrapProperties: bootstrapProperties,
			builderConfig:       builderConfig,
			targetBuilder:       targetBuilder,
			res:                 res,
			targetBuilderID:     targetBuilderID,
			builderItemRes:      builderItemRes,
		}
	}

	t.Run("has extra prop and dim", func(t *testing.T) {
		f := setup(t)
		f.mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(f.res, nil).AnyTimes()
		f.mc.BuildersClient.EXPECT().GetBuilder(gomock.Any(), gomock.Eq(&bbpb.GetBuilderRequest{
			Id:   f.res.Builder,
			Mask: &bbpb.BuilderMask{Type: bbpb.BuilderMask_CONFIG_ONLY},
		}), gomock.Any()).Return(f.builderItemRes, nil).Times(1)
		extraProps := map[string]any{
			"analysis_id":     4646418413256704,
			"compile_targets": []string{"target"},
			"bisection_host":  "luci-bisection.appspot.com",
		}
		extraDimens := map[string]string{
			"id": "bot-12345",
		}

		props, dimens, sampleProject, err := getRerunPropertiesAndDimensions(f.c, 1234, f.targetBuilderID, extraProps, extraDimens)
		assert.Loosely(t, err, should.BeNil)
		assert.That(t, sampleProject, should.Equal("chromium"))
		assert.Loosely(t, props, should.Match(&structpb.Struct{
			Fields: map[string]*structpb.Value{
				"builder_group":  structpb.NewStringValue("buildergroup1"),
				"target_builder": structpb.NewStructValue(f.targetBuilder),
				"$bootstrap/properties": structpb.NewStructValue(&structpb.Struct{
					Fields: map[string]*structpb.Value{
						"bs_key_1": structpb.NewStringValue("bs_val_1"),
					},
				}),
				"$build/chromium_tests_builder_config": structpb.NewStructValue(f.builderConfig),
				"analysis_id":                          structpb.NewNumberValue(4646418413256704),
				"compile_targets":                      structpb.NewListValue(&structpb.ListValue{Values: []*structpb.Value{structpb.NewStringValue("target")}}),
				"bisection_host":                       structpb.NewStringValue("luci-bisection.appspot.com"),
			},
		}))
		assert.Loosely(t, dimens, should.Match([]*bbpb.RequestedDimension{
			{
				Key:   "os",
				Value: "ubuntu",
			},
			{
				Key:   "gpu",
				Value: "Intel",
			},
			{
				Key:   "id",
				Value: "bot-12345",
			},
		}))
	})

	t.Run("ignores spoofed sample build input properties and uses GetBuilder config", func(t *testing.T) {
		f := setup(t)
		spoofedBuild := &bbpb.Build{
			Builder: f.res.Builder,
			Input: &bbpb.Build_Input{
				Properties: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"builder_group": structpb.NewStringValue("spoofed-group"),
						"$bootstrap/properties": structpb.NewStructValue(&structpb.Struct{
							Fields: map[string]*structpb.Value{
								"properties_file": structpb.NewStringValue("evil/props.json"),
							},
						}),
						"$build/chromium_tests_builder_config": structpb.NewStructValue(&structpb.Struct{
							Fields: map[string]*structpb.Value{
								"evil": structpb.NewStringValue("true"),
							},
						}),
					},
				},
			},
		}
		f.mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(spoofedBuild, nil).Times(1)
		f.mc.BuildersClient.EXPECT().GetBuilder(gomock.Any(), gomock.Any(), gomock.Any()).Return(f.builderItemRes, nil).Times(1)

		props, _, _, err := getRerunPropertiesAndDimensions(f.c, 1234, f.targetBuilderID, nil, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, props, should.Match(&structpb.Struct{
			Fields: map[string]*structpb.Value{
				"builder_group":  structpb.NewStringValue("buildergroup1"),
				"target_builder": structpb.NewStructValue(f.targetBuilder),
				"$bootstrap/properties": structpb.NewStructValue(&structpb.Struct{
					Fields: map[string]*structpb.Value{
						"bs_key_1": structpb.NewStringValue("bs_val_1"),
					},
				}),
				"$build/chromium_tests_builder_config": structpb.NewStructValue(f.builderConfig),
			},
		}))
	})

	t.Run("fails closed when GetBuilder fails", func(t *testing.T) {
		f := setup(t)
		f.mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(f.res, nil).Times(1)
		f.mc.BuildersClient.EXPECT().GetBuilder(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, errors.New("builder not found")).Times(1)

		_, _, _, err := getRerunPropertiesAndDimensions(f.c, 1234, f.targetBuilderID, nil, nil)
		assert.Loosely(t, err, should.ErrLike("failed to get builder config"))
	})

	t.Run("parses legacy recipe properties from BuilderConfig", func(t *testing.T) {
		f := setup(t)
		f.mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(f.res, nil).Times(1)
		f.mc.BuildersClient.EXPECT().GetBuilder(gomock.Any(), gomock.Any(), gomock.Any()).Return(&bbpb.BuilderItem{
			Id: f.res.Builder,
			Config: &bbpb.BuilderConfig{
				Recipe: &bbpb.BuilderConfig_Recipe{
					Name:       "chromium",
					Properties: []string{"builder_group:legacy-group"},
					PropertiesJ: []string{
						`$bootstrap/properties:{"bs_key_1":"legacy_val"}`,
					},
				},
			},
		}, nil).Times(1)

		props, _, _, err := getRerunPropertiesAndDimensions(f.c, 1234, f.targetBuilderID, nil, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, props.GetFields()["builder_group"].GetStringValue(), should.Equal("legacy-group"))
		assert.Loosely(t, props.GetFields()["$bootstrap/properties"].GetStructValue().GetFields()["bs_key_1"].GetStringValue(), should.Equal("legacy_val"))
	})

	t.Run("no extra dim", func(t *testing.T) {
		f := setup(t)
		f.mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(f.res, nil).AnyTimes()
		f.mc.BuildersClient.EXPECT().GetBuilder(gomock.Any(), gomock.Any(), gomock.Any()).Return(f.builderItemRes, nil).Times(1)

		_, dimens, _, err := getRerunPropertiesAndDimensions(f.c, 1234, f.targetBuilderID, nil, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, dimens, should.Match([]*bbpb.RequestedDimension{
			{
				Key:   "os",
				Value: "ubuntu",
			},
			{
				Key:   "gpu",
				Value: "Intel",
			},
		}))
	})

	t.Run("builder is a tester", func(t *testing.T) {
		f := setup(t)
		f.res.Input.Properties.Fields["parent_build_id"] = structpb.NewStringValue("123")
		parentBuild := &bbpb.Build{
			Infra: &bbpb.BuildInfra{Swarming: &bbpb.BuildInfra_Swarming{
				TaskDimensions: []*bbpb.RequestedDimension{{Key: "os", Value: "parent os"}}},
			}}
		gomock.InOrder(
			f.mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(f.res, nil),
			f.mc.BuildersClient.EXPECT().GetBuilder(gomock.Any(), gomock.Any(), gomock.Any()).Return(f.builderItemRes, nil),
			f.mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(parentBuild, nil),
		)

		_, dimens, _, err := getRerunPropertiesAndDimensions(f.c, 1234, f.targetBuilderID, nil, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, dimens, should.Match([]*bbpb.RequestedDimension{
			{
				Key:   "os",
				Value: "parent os",
			},
		}))
	})

	t.Run("cross-project rerun strips $bootstrap/properties", func(t *testing.T) {
		f := setup(t)
		dawnBuild := &bbpb.Build{
			Builder: &bbpb.BuilderID{
				Project: "dawn",
				Bucket:  "ci",
				Builder: "dawn-linux-x64-builder-rel",
			},
		}
		f.mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(dawnBuild, nil).Times(1)
		f.mc.BuildersClient.EXPECT().GetBuilder(gomock.Any(), gomock.Any(), gomock.Any()).Return(&bbpb.BuilderItem{
			Id: dawnBuild.Builder,
			Config: &bbpb.BuilderConfig{
				Properties: `{
					"builder_group": "ci",
					"$bootstrap/properties": {"bs_key_1": "bs_val_1"},
					"$build/chromium_tests_builder_config": {"some_config": "some_value"}
				}`,
			},
		}, nil).Times(1)

		props, _, sampleProject, err := getRerunPropertiesAndDimensions(f.c, 1234, f.targetBuilderID, nil, nil)
		assert.Loosely(t, err, should.BeNil)
		assert.That(t, sampleProject, should.Equal("dawn"))
		assert.Loosely(t, props.GetFields(), should.NotContainKey("$bootstrap/properties"))
		assert.Loosely(t, props.GetFields()["$build/chromium_tests_builder_config"], should.Match(structpb.NewStructValue(f.builderConfig)))
	})

	t.Run("disallowed cross-project rerun is rejected before scheduling", func(t *testing.T) {
		f := setup(t)
		attackerBuild := &bbpb.Build{
			Builder: &bbpb.BuilderID{
				Project: "attacker-project",
				Bucket:  "ci",
				Builder: "repro",
			},
			Input: &bbpb.Build_Input{
				Properties: &structpb.Struct{
					Fields: map[string]*structpb.Value{
						"$bootstrap/properties": structpb.NewStructValue(f.bootstrapProperties),
					},
				},
			},
		}
		f.mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(attackerBuild, nil).Times(1)
		// Neither GetBuilder nor ScheduleBuild may be called.
		f.mc.BuildersClient.EXPECT().GetBuilder(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)
		f.mc.Client.EXPECT().ScheduleBuild(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

		_, err := TriggerRerun(f.c, &TriggerOptions{
			Builder: f.targetBuilderID,
			GitilesCommit: &bbpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Id:      "rev1",
				Ref:     "refs/heads/main",
			},
			SampleBuildID: 1234,
		})
		assert.Loosely(t, err, should.ErrLike(`sample build 1234 in project "attacker-project" is not allowed to trigger rerun on builder in project "chromium"`))
	})

	t.Run("disallowed gitiles host, project, or ref is rejected before scheduling", func(t *testing.T) {
		t.Parallel()
		f := setup(t)
		f.mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(f.res, nil).AnyTimes()
		f.mc.BuildersClient.EXPECT().GetBuilder(gomock.Any(), gomock.Any(), gomock.Any()).Return(f.builderItemRes, nil).AnyTimes()
		f.mc.Client.EXPECT().ScheduleBuild(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

		_, err := TriggerRerun(f.c, &TriggerOptions{
			Builder: f.targetBuilderID,
			GitilesCommit: &bbpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Id:      "rev1",
				Ref:     "refs/changes/45/12345/1",
			},
			SampleBuildID: 1234,
		})
		assert.ErrIsLike(t, err, "is not allowed for project")

		_, err = TriggerRerun(f.c, &TriggerOptions{
			Builder: f.targetBuilderID,
			GitilesCommit: &bbpb.GitilesCommit{
				Host:    "attacker.example.com",
				Project: "chromium/src",
				Id:      "rev1",
				Ref:     "refs/heads/main",
			},
			SampleBuildID: 1234,
		})
		assert.ErrIsLike(t, err, "unsupported gitiles host")

		_, err = TriggerRerun(f.c, &TriggerOptions{
			Builder: f.targetBuilderID,
			GitilesCommit: &bbpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "unallowed/repo",
				Id:      "rev1",
				Ref:     "refs/heads/main",
			},
			SampleBuildID: 1234,
		})
		assert.ErrIsLike(t, err, "is not allowed for project")

		_, err = TriggerRerun(f.c, &TriggerOptions{
			Builder: f.targetBuilderID,
			GitilesCommit: &bbpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Id:      "rev1",
				Ref:     "",
			},
			SampleBuildID: 1234,
		})
		assert.ErrIsLike(t, err, "invalid gitiles ref")
	})

	t.Run("schedules commit with lowercased host and enforces per-project allowed refs", func(t *testing.T) {
		t.Parallel()
		f := setup(t)
		chromeBuilder := &bbpb.BuilderID{
			Project: "chrome",
			Bucket:  f.targetBuilderID.Bucket,
			Builder: f.targetBuilderID.Builder,
		}
		chromeRes := &bbpb.Build{
			Builder: chromeBuilder,
			Input:   f.res.Input,
		}
		chromeBuilderItem := &bbpb.BuilderItem{
			Id:     chromeBuilder,
			Config: f.builderItemRes.Config,
		}
		f.mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, req *bbpb.GetBuildRequest, _ ...any) (*bbpb.Build, error) {
				if req.GetId() == 5678 {
					return chromeRes, nil
				}
				return f.res, nil
			},
		).Times(3)
		f.mc.BuildersClient.EXPECT().GetBuilder(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, req *bbpb.GetBuilderRequest, _ ...any) (*bbpb.BuilderItem, error) {
				if req.GetId().GetProject() == "chrome" {
					return chromeBuilderItem, nil
				}
				return f.builderItemRes, nil
			},
		).Times(3)

		var scheduled []*bbpb.GitilesCommit
		f.mc.Client.EXPECT().ScheduleBuild(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, req *bbpb.ScheduleBuildRequest, _ ...any) (*bbpb.Build, error) {
				scheduled = append(scheduled, req.GetGitilesCommit())
				return &bbpb.Build{Id: 999}, nil
			},
		).Times(2)

		inputCommit := &bbpb.GitilesCommit{
			Host:    "CHROMIUM.googlesource.com",
			Project: "chromium/src",
			Id:      "rev1",
			Ref:     "refs/heads/main",
		}
		_, err := TriggerRerun(f.c, &TriggerOptions{
			Builder:       f.targetBuilderID,
			GitilesCommit: inputCommit,
			SampleBuildID: 1234,
		})
		assert.NoErr(t, err)
		assert.That(t, inputCommit.Host, should.Equal("CHROMIUM.googlesource.com"))
		assert.That(t, scheduled[0].Host, should.Equal("chromium.googlesource.com"))

		_, err = TriggerRerun(f.c, &TriggerOptions{
			Builder: chromeBuilder,
			GitilesCommit: &bbpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Id:      "rev2",
				Ref:     "refs/tags/150.0.7000.1",
			},
			SampleBuildID: 5678,
		})
		assert.NoErr(t, err)

		_, err = TriggerRerun(f.c, &TriggerOptions{
			Builder: f.targetBuilderID,
			GitilesCommit: &bbpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Id:      "rev2",
				Ref:     "refs/tags/150.0.7000.1",
			},
			SampleBuildID: 1234,
		})
		assert.ErrIsLike(t, err, "is not allowed for project")
	})
}

func TestCreateRerunBuildModel(t *testing.T) {
	t.Parallel()

	type createRerunFixture struct {
		c        context.Context
		res      *bbpb.Build
		build    *bbpb.Build
		analysis *model.CompileFailureAnalysis
		nsa      *model.CompileNthSectionAnalysis
		suspect  *model.Suspect
	}

	setup := func(t *testing.T) createRerunFixture {
		t.Helper()
		c := memory.Use(context.Background())
		cl := testclock.New(testclock.TestTimeUTC)
		c = clock.Set(c, cl)

		// Setup mock for buildbucket
		ctl := gomock.NewController(t)
		t.Cleanup(ctl.Finish)
		mc := buildbucket.NewMockedClient(c, ctl)
		c = mc.Ctx
		res := &bbpb.Build{
			Infra: &bbpb.BuildInfra{
				Swarming: &bbpb.BuildInfra_Swarming{
					TaskDimensions: []*bbpb.RequestedDimension{
						{
							Key:   "dimen_key_1",
							Value: "dimen_val_1",
						},
						{
							Key:   "os",
							Value: "ubuntu",
						},
						{
							Key:   "gpu",
							Value: "Intel",
						},
					},
				},
			},
		}
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(res, nil).AnyTimes()

		build := &bbpb.Build{
			Builder: &bbpb.BuilderID{
				Project: "chromium",
				Bucket:  "findit",
				Builder: "luci-bisection-single-revision",
			},
			Input: &bbpb.Build_Input{
				GitilesCommit: &bbpb.GitilesCommit{
					Host:    "chromium.googlesource.com",
					Project: "chromium/src",
					Ref:     "ref",
					Id:      "3425",
				},
			},
			Id:         123,
			Status:     bbpb.Status_STARTED,
			CreateTime: &timestamppb.Timestamp{Seconds: 100},
			StartTime:  &timestamppb.Timestamp{Seconds: 101},
		}

		compileFailure := &model.CompileFailure{
			Id:            111,
			OutputTargets: []string{"target1"},
		}
		assert.Loosely(t, datastore.Put(c, compileFailure), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		analysis := &model.CompileFailureAnalysis{
			Id:             444,
			CompileFailure: datastore.KeyForObj(c, compileFailure),
		}
		assert.Loosely(t, datastore.Put(c, analysis), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		nsa := &model.CompileNthSectionAnalysis{
			ParentAnalysis: datastore.KeyForObj(c, analysis),
		}
		assert.Loosely(t, datastore.Put(c, nsa), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		genaiAnalysis := &model.CompileGenAIAnalysis{
			ParentAnalysis: datastore.KeyForObj(c, analysis),
		}
		assert.Loosely(t, datastore.Put(c, genaiAnalysis), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		suspect := &model.Suspect{
			Score:          10,
			ParentAnalysis: datastore.KeyForObj(c, genaiAnalysis),
			GitilesCommit: bbpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Ref:     "ref",
				Id:      "3425",
			},
		}
		assert.Loosely(t, datastore.Put(c, suspect), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		return createRerunFixture{
			c:        c,
			res:      res,
			build:    build,
			analysis: analysis,
			nsa:      nsa,
			suspect:  suspect,
		}
	}

	t.Run("Invalid data", func(t *testing.T) {
		f := setup(t)
		_, err := CreateRerunBuildModel(f.c, f.build, model.RerunBuildType_CulpritVerification, nil, f.nsa, 0)
		assert.Loosely(t, err, should.NotBeNil)
		_, err = CreateRerunBuildModel(f.c, f.build, model.RerunBuildType_NthSection, f.suspect, nil, 0)
		assert.Loosely(t, err, should.NotBeNil)
	})

	t.Run("Culprit verification", func(t *testing.T) {
		f := setup(t)
		rerunBuildModel, err := CreateRerunBuildModel(f.c, f.build, model.RerunBuildType_CulpritVerification, f.suspect, nil, 100)
		datastore.GetTestable(f.c).CatchupIndexes()
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, rerunBuildModel, should.Match(&model.CompileRerunBuild{
			Id: 123,
			LuciBuild: model.LuciBuild{
				BuildId: 123,
				Project: "chromium",
				Bucket:  "findit",
				Builder: "luci-bisection-single-revision",
				Status:  bbpb.Status_STARTED,
				GitilesCommit: bbpb.GitilesCommit{
					Host:    "chromium.googlesource.com",
					Project: "chromium/src",
					Ref:     "ref",
					Id:      "3425",
				},
				CreateTime: f.build.CreateTime.AsTime(),
				StartTime:  f.build.StartTime.AsTime(),
			},
		}))

		// Check SingleRerun
		q := datastore.NewQuery("SingleRerun").Eq("rerun_build", datastore.KeyForObj(f.c, rerunBuildModel))
		singleReruns, err := datastore.RunQuery[*model.SingleRerun](f.c, q).AsSlice()
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(singleReruns), should.Equal(1))
		assert.Loosely(t, singleReruns[0].Suspect, should.Match(datastore.KeyForObj(f.c, f.suspect)))
		assert.Loosely(t, singleReruns[0].Analysis, should.Match(datastore.KeyForObj(f.c, f.analysis)))
		assert.Loosely(t, singleReruns[0].Type, should.Equal(model.RerunBuildType_CulpritVerification))
		assert.Loosely(t, singleReruns[0].Dimensions, should.Match(util.ToDimensionsPB(f.res.Infra.Swarming.TaskDimensions)))
	})

	t.Run("Nth Section", func(t *testing.T) {
		f := setup(t)
		f.build.Id = 124
		rerunBuildModel1, err := CreateRerunBuildModel(f.c, f.build, model.RerunBuildType_NthSection, nil, f.nsa, 100)
		datastore.GetTestable(f.c).CatchupIndexes()
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, rerunBuildModel1, should.Match(&model.CompileRerunBuild{
			Id: 124,
			LuciBuild: model.LuciBuild{
				BuildId: 124,
				Project: "chromium",
				Bucket:  "findit",
				Builder: "luci-bisection-single-revision",
				Status:  bbpb.Status_STARTED,
				GitilesCommit: bbpb.GitilesCommit{
					Host:    "chromium.googlesource.com",
					Project: "chromium/src",
					Ref:     "ref",
					Id:      "3425",
				},
				CreateTime: f.build.CreateTime.AsTime(),
				StartTime:  f.build.StartTime.AsTime(),
			},
		}))

		// Check SingleRerun
		q := datastore.NewQuery("SingleRerun").Eq("rerun_build", datastore.KeyForObj(f.c, rerunBuildModel1))
		singleReruns, err := datastore.RunQuery[*model.SingleRerun](f.c, q).AsSlice()
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, len(singleReruns), should.Equal(1))
		assert.Loosely(t, singleReruns[0].NthSectionAnalysis, should.Match(datastore.KeyForObj(f.c, f.nsa)))
		assert.Loosely(t, singleReruns[0].Analysis, should.Match(datastore.KeyForObj(f.c, f.analysis)))
		assert.Loosely(t, singleReruns[0].Type, should.Equal(model.RerunBuildType_NthSection))
		assert.Loosely(t, singleReruns[0].Dimensions, should.Match(util.ToDimensionsPB(f.res.Infra.Swarming.TaskDimensions)))
	})
}

func TestUpdateRerunStatus(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *buildbucket.MockedClient, *bbpb.Build) {
		t.Helper()
		c := memory.Use(context.Background())
		testutil.UpdateIndices(c)

		// Setup mock for buildbucket
		ctl := gomock.NewController(t)
		t.Cleanup(ctl.Finish)
		mc := buildbucket.NewMockedClient(c, ctl)
		c = mc.Ctx
		res := &bbpb.Build{
			Id: 1234,
			Builder: &bbpb.BuilderID{
				Project: "chromium",
				Bucket:  "findit",
				Builder: "luci-bisection-single-revision",
			},
			Status:    bbpb.Status_STARTED,
			StartTime: &timestamppb.Timestamp{Seconds: 100},
			EndTime:   &timestamppb.Timestamp{Seconds: 200},
		}
		return c, mc, res
	}

	t.Run("build starts", func(t *testing.T) {
		c, mc, res := setup(t)
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(res, nil).AnyTimes()
		rerunBuild := &model.CompileRerunBuild{
			Id: 1234,
		}
		assert.Loosely(t, datastore.Put(c, rerunBuild), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()
		singleRerun := &model.SingleRerun{
			RerunBuild: datastore.KeyForObj(c, rerunBuild),
			Status:     pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
		}
		assert.Loosely(t, datastore.Put(c, singleRerun), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()
		assert.Loosely(t, UpdateCompileRerunStatus(c, 1234), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		// Checking the start time
		assert.Loosely(t, datastore.Get(c, rerunBuild), should.BeNil)
		assert.Loosely(t, rerunBuild.StartTime.Unix(), should.Equal(100))
		assert.Loosely(t, rerunBuild.Status, should.Equal(bbpb.Status_STARTED))
		assert.Loosely(t, datastore.Get(c, singleRerun), should.BeNil)
		assert.Loosely(t, singleRerun.StartTime.Unix(), should.Equal(100))
		assert.Loosely(t, singleRerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_IN_PROGRESS))
	})

	t.Run("build ends", func(t *testing.T) {
		setupEnds := func(t *testing.T) context.Context {
			t.Helper()
			c, mc, res := setup(t)
			res.Status = bbpb.Status_SUCCESS
			mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(res, nil).AnyTimes()
			return c
		}

		t.Run("rerun didn't end", func(t *testing.T) {
			c := setupEnds(t)
			rerunBuild := &model.CompileRerunBuild{
				Id: 1234,
			}
			assert.Loosely(t, datastore.Put(c, rerunBuild), should.BeNil)
			singleRerun := &model.SingleRerun{
				RerunBuild: datastore.KeyForObj(c, rerunBuild),
				Status:     pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
			}
			assert.Loosely(t, datastore.Put(c, singleRerun), should.BeNil)
			datastore.GetTestable(c).CatchupIndexes()

			assert.Loosely(t, UpdateCompileRerunStatus(c, 1234), should.BeNil)
			datastore.GetTestable(c).CatchupIndexes()
			// Checking the end time and status.
			assert.Loosely(t, datastore.Get(c, rerunBuild), should.BeNil)
			assert.Loosely(t, rerunBuild.EndTime.Unix(), should.Equal(200))
			assert.Loosely(t, rerunBuild.Status, should.Equal(bbpb.Status_SUCCESS))
			assert.Loosely(t, datastore.Get(c, singleRerun), should.BeNil)
			assert.Loosely(t, singleRerun.EndTime.Unix(), should.Equal(200))
			assert.Loosely(t, singleRerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_INFRA_FAILED))
		})
		t.Run("rerun ends", func(t *testing.T) {
			c := setupEnds(t)
			rerunBuild := &model.CompileRerunBuild{
				Id: 1234,
			}
			assert.Loosely(t, datastore.Put(c, rerunBuild), should.BeNil)
			singleRerun := &model.SingleRerun{
				RerunBuild: datastore.KeyForObj(c, rerunBuild),
				Status:     pb.RerunStatus_RERUN_STATUS_PASSED,
				EndTime:    time.Unix(101, 0).UTC(),
			}
			assert.Loosely(t, datastore.Put(c, singleRerun), should.BeNil)
			datastore.GetTestable(c).CatchupIndexes()

			assert.Loosely(t, UpdateCompileRerunStatus(c, 1234), should.BeNil)
			datastore.GetTestable(c).CatchupIndexes()
			// Checking the end time and status.
			assert.Loosely(t, datastore.Get(c, rerunBuild), should.BeNil)
			assert.Loosely(t, rerunBuild.EndTime.Unix(), should.Equal(200))
			assert.Loosely(t, rerunBuild.Status, should.Equal(bbpb.Status_SUCCESS))
			assert.Loosely(t, datastore.Get(c, singleRerun), should.BeNil)
			assert.Loosely(t, singleRerun.EndTime.Unix(), should.Equal(101))
			assert.Loosely(t, singleRerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_PASSED))
		})
	})
	t.Run("build canceled", func(t *testing.T) {
		c, mc, res := setup(t)
		res.Status = bbpb.Status_CANCELED
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(res, nil).AnyTimes()
		rerunBuild := &model.CompileRerunBuild{
			Id: 1234,
		}
		assert.Loosely(t, datastore.Put(c, rerunBuild), should.BeNil)
		singleRerun := &model.SingleRerun{
			RerunBuild: datastore.KeyForObj(c, rerunBuild),
			Status:     pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
		}
		assert.Loosely(t, datastore.Put(c, singleRerun), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		assert.Loosely(t, UpdateCompileRerunStatus(c, 1234), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()
		// Checking the end time and status.
		assert.Loosely(t, datastore.Get(c, rerunBuild), should.BeNil)
		assert.Loosely(t, rerunBuild.EndTime.Unix(), should.Equal(200))
		assert.Loosely(t, rerunBuild.Status, should.Equal(bbpb.Status_CANCELED))
		assert.Loosely(t, datastore.Get(c, singleRerun), should.BeNil)
		assert.Loosely(t, singleRerun.EndTime.Unix(), should.Equal(200))
		assert.Loosely(t, singleRerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_CANCELED))
	})
}

func TestCreateTestRerunModel(t *testing.T) {
	t.Parallel()

	type createTestRerunFixture struct {
		c     context.Context
		build *bbpb.Build
		tfa   *model.TestFailureAnalysis
		tf1   *model.TestFailure
		tf2   *model.TestFailure
	}

	setup := func(t *testing.T) createTestRerunFixture {
		t.Helper()
		c := memory.Use(context.Background())
		testutil.UpdateIndices(c)
		cl := testclock.New(testclock.TestTimeUTC)
		c = clock.Set(c, cl)

		// Setup mock for buildbucket
		ctl := gomock.NewController(t)
		t.Cleanup(ctl.Finish)
		mc := buildbucket.NewMockedClient(c, ctl)
		c = mc.Ctx

		res := &bbpb.Build{
			Infra: &bbpb.BuildInfra{
				Swarming: &bbpb.BuildInfra_Swarming{
					TaskDimensions: []*bbpb.RequestedDimension{
						{
							Key:   "os",
							Value: "Ubuntu-22.04",
						},
						{
							Key:   "pool",
							Value: "luci.chromium.findit",
						},
					},
				},
			},
		}
		mc.Client.EXPECT().GetBuild(gomock.Any(), gomock.Any(), gomock.Any()).Return(res, nil).AnyTimes()

		build := &bbpb.Build{
			Id:     123456,
			Number: 100,
			Builder: &bbpb.BuilderID{
				Project: "chromium",
				Bucket:  "findit",
				Builder: "test-single-revision",
			},
			Input: &bbpb.Build_Input{
				GitilesCommit: &bbpb.GitilesCommit{
					Host:    "chromium.googlesource.com",
					Project: "chromium/src",
					Ref:     "refs/heads/main",
					Id:      "abc123def456",
				},
			},
			Status:     bbpb.Status_SCHEDULED,
			CreateTime: &timestamppb.Timestamp{Seconds: 1000},
			StartTime:  &timestamppb.Timestamp{Seconds: 1100},
		}

		// Create test failure analysis
		tfa := testutil.CreateTestFailureAnalysis(c, t, &testutil.TestFailureAnalysisCreationOption{
			ID:       100,
			Project:  "chromium",
			Priority: 50,
		})

		// Create test failures
		tf1 := testutil.CreateTestFailure(c, t, &testutil.TestFailureCreationOption{
			ID:        200,
			Analysis:  tfa,
			IsPrimary: true,
		})
		tf2 := testutil.CreateTestFailure(c, t, &testutil.TestFailureCreationOption{
			ID:        201,
			Analysis:  tfa,
			IsPrimary: false,
		})

		return createTestRerunFixture{
			c:     c,
			build: build,
			tfa:   tfa,
			tf1:   tf1,
			tf2:   tf2,
		}
	}

	t.Run("NthSection rerun", func(t *testing.T) {
		f := setup(t)
		nsa := testutil.CreateTestNthSectionAnalysis(f.c, t, &testutil.TestNthSectionAnalysisCreationOption{
			ID:                1000,
			ParentAnalysisKey: datastore.KeyForObj(f.c, f.tfa),
		})

		options := CreateTestRerunModelOptions{
			TestFailureAnalysis:   f.tfa,
			NthSectionAnalysisKey: datastore.KeyForObj(f.c, nsa),
			TestFailures:          []*model.TestFailure{f.tf1, f.tf2},
			Build:                 f.build,
			RerunType:             model.RerunBuildType_NthSection,
		}

		rerun, err := CreateTestRerunModel(f.c, options)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, rerun, should.NotBeNil)

		// Compare the entire struct using should.Match for better maintainability
		expected := &model.TestSingleRerun{
			ID: 123456,
			LUCIBuild: model.LUCIBuild{
				BuildID:     123456,
				Project:     "chromium",
				Bucket:      "findit",
				Builder:     "test-single-revision",
				BuildNumber: 100,
				GitilesCommit: &bbpb.GitilesCommit{
					Host:    "chromium.googlesource.com",
					Project: "chromium/src",
					Id:      "abc123def456",
					Ref:     "refs/heads/main",
				},
				Status:     bbpb.Status_SCHEDULED,
				CreateTime: time.Unix(1000, 0),
				StartTime:  time.Unix(1100, 0),
			},
			Type:                  model.RerunBuildType_NthSection,
			AnalysisKey:           datastore.KeyForObj(f.c, f.tfa),
			NthSectionAnalysisKey: datastore.KeyForObj(f.c, nsa),
			CulpritKey:            nil,
			Status:                pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
			Priority:              int32(50),
			TestResults: model.RerunTestResults{
				Results: []model.RerunSingleTestResult{
					{TestFailureKey: datastore.KeyForObj(f.c, f.tf1)},
					{TestFailureKey: datastore.KeyForObj(f.c, f.tf2)},
				},
			},
			Dimensions: &pb.Dimensions{
				Dimensions: []*pb.Dimension{
					{Key: "os", Value: "Ubuntu-22.04"},
					{Key: "pool", Value: "luci.chromium.findit"},
				},
			},
		}
		assert.Loosely(t, rerun, should.Match(expected))
	})

	t.Run("Culprit verification rerun", func(t *testing.T) {
		f := setup(t)
		nsa := testutil.CreateTestNthSectionAnalysis(f.c, t, &testutil.TestNthSectionAnalysisCreationOption{
			ID:                1001,
			ParentAnalysisKey: datastore.KeyForObj(f.c, f.tfa),
		})

		suspect := &model.Suspect{
			Type: model.SuspectType_NthSection,
			GitilesCommit: bbpb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "chromium/src",
				Ref:     "refs/heads/main",
				Id:      "def456abc789",
			},
			ParentAnalysis:     datastore.KeyForObj(f.c, nsa),
			VerificationStatus: model.SuspectVerificationStatus_Unverified,
		}
		assert.Loosely(t, datastore.Put(f.c, suspect), should.BeNil)
		datastore.GetTestable(f.c).CatchupIndexes()

		f.build.Id = 123457

		options := CreateTestRerunModelOptions{
			TestFailureAnalysis: f.tfa,
			SuspectKey:          datastore.KeyForObj(f.c, suspect),
			TestFailures:        []*model.TestFailure{f.tf1, f.tf2},
			Build:               f.build,
			RerunType:           model.RerunBuildType_CulpritVerification,
		}

		rerun, err := CreateTestRerunModel(f.c, options)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, rerun, should.NotBeNil)

		// Compare the entire struct using should.Match for better maintainability
		expected := &model.TestSingleRerun{
			ID: 123457,
			LUCIBuild: model.LUCIBuild{
				BuildID:     123457,
				Project:     "chromium",
				Bucket:      "findit",
				Builder:     "test-single-revision",
				BuildNumber: 100,
				GitilesCommit: &bbpb.GitilesCommit{
					Host:    "chromium.googlesource.com",
					Project: "chromium/src",
					Id:      "abc123def456",
					Ref:     "refs/heads/main",
				},
				Status:     bbpb.Status_SCHEDULED,
				CreateTime: time.Unix(1000, 0),
				StartTime:  time.Unix(1100, 0),
			},
			Type:                  model.RerunBuildType_CulpritVerification,
			AnalysisKey:           datastore.KeyForObj(f.c, f.tfa),
			NthSectionAnalysisKey: nil,
			CulpritKey:            datastore.KeyForObj(f.c, suspect),
			Status:                pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
			Priority:              int32(50),
			TestResults: model.RerunTestResults{
				Results: []model.RerunSingleTestResult{
					{TestFailureKey: datastore.KeyForObj(f.c, f.tf1)},
					{TestFailureKey: datastore.KeyForObj(f.c, f.tf2)},
				},
			},
			Dimensions: &pb.Dimensions{
				Dimensions: []*pb.Dimension{
					{Key: "os", Value: "Ubuntu-22.04"},
					{Key: "pool", Value: "luci.chromium.findit"},
				},
			},
		}
		assert.Loosely(t, rerun, should.Match(expected))
	})
}

func TestUpdateTestRerunStatus(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *bbpb.Build) {
		t.Helper()
		c := memory.Use(context.Background())
		testutil.UpdateIndices(c)
		cl := testclock.New(testclock.TestTimeUTC)
		cl.Set(time.Unix(10000, 0).UTC())
		c = clock.Set(c, cl)

		build := &bbpb.Build{
			Id: 1234,
			Builder: &bbpb.BuilderID{
				Project: "chromium",
				Bucket:  "findit",
				Builder: "luci-bisection-single-revision",
			},
			Status:    bbpb.Status_STARTED,
			StartTime: &timestamppb.Timestamp{Seconds: 100},
			EndTime:   &timestamppb.Timestamp{Seconds: 200},
		}
		return c, build
	}

	t.Run("build starts", func(t *testing.T) {
		c, build := setup(t)
		singleRerun := &model.TestSingleRerun{
			ID:     1234,
			Status: pb.RerunStatus_RERUN_STATUS_IN_PROGRESS,
		}
		assert.Loosely(t, datastore.Put(c, singleRerun), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()
		assert.Loosely(t, UpdateTestRerunStatus(c, build), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		// Checking the start time
		assert.Loosely(t, datastore.Get(c, singleRerun), should.BeNil)
		assert.Loosely(t, singleRerun.LUCIBuild.StartTime.Unix(), should.Equal(100))
		assert.Loosely(t, singleRerun.LUCIBuild.Status, should.Equal(bbpb.Status_STARTED))
	})

	t.Run("build ends", func(t *testing.T) {
		t.Run("rerun didn't end", func(t *testing.T) {
			c, build := setup(t)
			build.Status = bbpb.Status_SUCCESS
			tfa := testutil.CreateTestFailureAnalysis(c, t, &testutil.TestFailureAnalysisCreationOption{
				ID: 100,
			})
			nsa := testutil.CreateTestNthSectionAnalysis(c, t, &testutil.TestNthSectionAnalysisCreationOption{
				ID:                1000,
				ParentAnalysisKey: datastore.KeyForObj(c, tfa),
			})
			singleRerun := testutil.CreateTestSingleRerun(c, t, &testutil.TestSingleRerunCreationOption{
				AnalysisKey: datastore.KeyForObj(c, tfa),
				ID:          1234,
			})
			assert.Loosely(t, datastore.Put(c, singleRerun), should.BeNil)
			datastore.GetTestable(c).CatchupIndexes()

			assert.Loosely(t, UpdateTestRerunStatus(c, build), should.BeNil)
			datastore.GetTestable(c).CatchupIndexes()

			// Checking the end time and status.
			assert.Loosely(t, datastore.Get(c, singleRerun), should.BeNil)
			assert.Loosely(t, singleRerun.LUCIBuild.EndTime.Unix(), should.Equal(200))
			assert.Loosely(t, singleRerun.LUCIBuild.Status, should.Equal(bbpb.Status_SUCCESS))
			assert.Loosely(t, singleRerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_INFRA_FAILED))

			assert.Loosely(t, datastore.Get(c, nsa), should.BeNil)
			assert.Loosely(t, nsa.Status, should.Equal(pb.AnalysisStatus_ERROR))
			assert.Loosely(t, nsa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
			assert.Loosely(t, nsa.EndTime.Unix(), should.Equal(10000))

			assert.Loosely(t, datastore.Get(c, tfa), should.BeNil)
			assert.Loosely(t, tfa.Status, should.Equal(pb.AnalysisStatus_ERROR))
			assert.Loosely(t, tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
			assert.Loosely(t, tfa.EndTime.Unix(), should.Equal(10000))
		})

		t.Run("rerun ends", func(t *testing.T) {
			c, build := setup(t)
			build.Status = bbpb.Status_SUCCESS
			singleRerun := &model.TestSingleRerun{
				ID:     1234,
				Status: pb.RerunStatus_RERUN_STATUS_PASSED,
			}
			assert.Loosely(t, datastore.Put(c, singleRerun), should.BeNil)
			datastore.GetTestable(c).CatchupIndexes()

			assert.Loosely(t, UpdateTestRerunStatus(c, build), should.BeNil)
			datastore.GetTestable(c).CatchupIndexes()
			// Checking the end time and status.
			assert.Loosely(t, datastore.Get(c, singleRerun), should.BeNil)
			assert.Loosely(t, singleRerun.LUCIBuild.EndTime.Unix(), should.Equal(200))
			assert.Loosely(t, singleRerun.LUCIBuild.Status, should.Equal(bbpb.Status_SUCCESS))
			assert.Loosely(t, singleRerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_PASSED))
		})
	})
	t.Run("build canceled", func(t *testing.T) {
		c, build := setup(t)
		build.Status = bbpb.Status_CANCELED
		tfa := testutil.CreateTestFailureAnalysis(c, t, &testutil.TestFailureAnalysisCreationOption{
			ID: 100,
		})
		nsa := testutil.CreateTestNthSectionAnalysis(c, t, &testutil.TestNthSectionAnalysisCreationOption{
			ID:                1000,
			ParentAnalysisKey: datastore.KeyForObj(c, tfa),
		})
		singleRerun := testutil.CreateTestSingleRerun(c, t, &testutil.TestSingleRerunCreationOption{
			AnalysisKey: datastore.KeyForObj(c, tfa),
			ID:          1234,
		})
		assert.Loosely(t, datastore.Put(c, singleRerun), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		assert.Loosely(t, UpdateTestRerunStatus(c, build), should.BeNil)
		datastore.GetTestable(c).CatchupIndexes()

		// Checking the end time and status.
		assert.Loosely(t, datastore.Get(c, singleRerun), should.BeNil)
		assert.Loosely(t, singleRerun.LUCIBuild.EndTime.Unix(), should.Equal(200))
		assert.Loosely(t, singleRerun.LUCIBuild.Status, should.Equal(bbpb.Status_CANCELED))
		assert.Loosely(t, singleRerun.Status, should.Equal(pb.RerunStatus_RERUN_STATUS_CANCELED))

		assert.Loosely(t, datastore.Get(c, nsa), should.BeNil)
		assert.Loosely(t, nsa.Status, should.Equal(pb.AnalysisStatus_ERROR))
		assert.Loosely(t, nsa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))

		assert.Loosely(t, datastore.Get(c, tfa), should.BeNil)
		assert.Loosely(t, tfa.Status, should.Equal(pb.AnalysisStatus_ERROR))
		assert.Loosely(t, tfa.RunStatus, should.Equal(pb.AnalysisRunStatus_ENDED))
	})
}
