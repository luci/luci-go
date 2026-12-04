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

package bqutil

import (
	"testing"

	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	resultpb "go.chromium.org/luci/resultdb/proto/v1"

	bqpb "go.chromium.org/luci/analysis/proto/bq"
)

func TestRootInvocation(t *testing.T) {
	ftt.Run(`RootInvocationDefinition`, t, func(t *ftt.Test) {
		def := &resultpb.RootInvocationDefinition{
			System: "atp",
			Name:   "test-definition",
			Properties: &resultpb.RootInvocationDefinition_Properties{
				Def: map[string]string{"run_target": "test-run-target"},
			},
			PropertiesHash: "hash",
		}
		expected := &bqpb.RootInvocationDefinition{
			System:         "atp",
			Name:           "test-definition",
			Properties:     `{"run_target":"test-run-target"}`,
			PropertiesHash: "hash",
		}

		t.Run(`empty`, func(t *ftt.Test) {
			result, err := RootInvocationDefinition(nil)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, result, should.BeNil)
		})
		t.Run(`non-empty`, func(t *ftt.Test) {
			result, err := RootInvocationDefinition(def)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, result, should.Match(expected))
		})
		t.Run(`without properties`, func(t *ftt.Test) {
			def.Properties = nil
			expected.Properties = "{}"

			result, err := RootInvocationDefinition(def)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, result, should.Match(expected))
		})
		t.Run(`with empty properties`, func(t *ftt.Test) {
			def.Properties = &resultpb.RootInvocationDefinition_Properties{}
			expected.Properties = "{}"

			result, err := RootInvocationDefinition(def)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, result, should.Match(expected))
		})
	})
	ftt.Run(`BuildDescriptor`, t, func(t *ftt.Test) {
		t.Run(`empty`, func(t *ftt.Test) {
			assert.Loosely(t, BuildDescriptor(nil), should.BeNil)
		})
		t.Run(`android build`, func(t *ftt.Test) {
			build := &resultpb.BuildDescriptor{
				Definition: &resultpb.BuildDescriptor_AndroidBuild{
					AndroidBuild: &resultpb.AndroidBuildDescriptor{
						DataRealm:   "prod",
						Branch:      "git_main",
						BuildTarget: "test-target",
						BuildId:     "123",
					},
				},
			}
			assert.Loosely(t, BuildDescriptor(build), should.Match(&bqpb.BuildDescriptor{
				Definition: &bqpb.BuildDescriptor_AndroidBuild{
					AndroidBuild: &bqpb.AndroidBuildDescriptor{
						DataRealm:   "prod",
						Branch:      "git_main",
						BuildTarget: "test-target",
						BuildId:     "123",
					},
				},
			}))
		})
		t.Run(`without definition`, func(t *ftt.Test) {
			assert.Loosely(t, BuildDescriptor(&resultpb.BuildDescriptor{}), should.BeNil)
		})
		t.Run(`without android build`, func(t *ftt.Test) {
			build := &resultpb.BuildDescriptor{
				Definition: &resultpb.BuildDescriptor_AndroidBuild{},
			}
			assert.Loosely(t, BuildDescriptor(build), should.BeNil)
		})
	})
}
