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
	"testing"

	"google.golang.org/grpc/codes"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"

	apiv0pb "go.chromium.org/luci/cv/api/v0"
)

func TestGetCLRunInfo(t *testing.T) {
	t.Parallel()

	gis := GerritIntegrationServer{}
	resp, err := gis.GetCLRunInfo(context.Background(), &apiv0pb.GetCLRunInfoRequest{
		GerritChange: &apiv0pb.GerritChange{
			Host:     "chromium-review.googlesource.com",
			Change:   1,
			Patchset: 39,
		},
	})
	assert.Loosely(t, resp, should.BeNil)
	assert.That(t, err, grpccode.ShouldBe(codes.Unimplemented))
}
