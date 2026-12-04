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
	"encoding/json"

	rdbpb "go.chromium.org/luci/resultdb/proto/v1"

	"go.chromium.org/luci/analysis/pbutil"
	bqpb "go.chromium.org/luci/analysis/proto/bq"
)

// RootInvocationDefinition prepares a BQ RootInvocationDefinition proto
// corresponding to the given ResultDB root invocation definition.
func RootInvocationDefinition(def *rdbpb.RootInvocationDefinition) (*bqpb.RootInvocationDefinition, error) {
	if def == nil {
		// The definition is an optional field in ResultDB.
		return nil, nil
	}
	properties := pbutil.EmptyJSON
	if propertiesDef := def.GetProperties().GetDef(); len(propertiesDef) > 0 {
		b, err := json.Marshal(propertiesDef)
		if err != nil {
			return nil, err
		}
		properties = string(b)
	}
	return &bqpb.RootInvocationDefinition{
		System:         def.System,
		Name:           def.Name,
		Properties:     properties,
		PropertiesHash: def.PropertiesHash,
	}, nil
}

// BuildDescriptor prepares a BQ BuildDescriptor proto corresponding to the
// given ResultDB build descriptor. Returns nil if the build descriptor is
// unset or does not describe a build type supported by the export.
func BuildDescriptor(build *rdbpb.BuildDescriptor) *bqpb.BuildDescriptor {
	androidBuild := AndroidBuildDescriptor(build.GetAndroidBuild())
	if androidBuild == nil {
		return nil
	}
	return &bqpb.BuildDescriptor{
		Definition: &bqpb.BuildDescriptor_AndroidBuild{
			AndroidBuild: androidBuild,
		},
	}
}

// AndroidBuildDescriptor prepares a BQ AndroidBuildDescriptor proto
// corresponding to the given ResultDB Android build descriptor.
func AndroidBuildDescriptor(build *rdbpb.AndroidBuildDescriptor) *bqpb.AndroidBuildDescriptor {
	if build == nil {
		return nil
	}
	return &bqpb.AndroidBuildDescriptor{
		DataRealm:   build.DataRealm,
		Branch:      build.Branch,
		BuildTarget: build.BuildTarget,
		BuildId:     build.BuildId,
	}
}
