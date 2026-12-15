// Copyright 2019 The LUCI Authors.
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

package cli

import (
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	pb "go.chromium.org/luci/buildbucket/proto"
)

func TestParseCommit(t *testing.T) {
	cases := []struct {
		input    string
		confirm  bool
		expected *pb.GitilesCommit
	}{
		{
			input:   "https://chromium.googlesource.com/infra/luci/luci-go/+/7a63166bfab5de38ddb2cb8e29aca756bdc2a28d",
			confirm: false,
			expected: &pb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "infra/luci/luci-go",
				Ref:     "",
				Id:      "7a63166bfab5de38ddb2cb8e29aca756bdc2a28d",
			},
		},
		{
			input:   "https://chromium.googlesource.com/infra/luci/luci-go/+/refs/heads/x",
			confirm: false,
			expected: &pb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "infra/luci/luci-go",
				Ref:     "refs/heads/x",
				Id:      "",
			},
		},
		{
			input:   "https://chromium.googlesource.com/infra/luci/luci-go/+/refs/tags/10.0.1",
			confirm: true,
			expected: &pb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "infra/luci/luci-go",
				Ref:     "refs/tags/10.0.1",
				Id:      "",
			},
		},
		{
			input:   "https://chromium.googlesource.com/infra/luci/luci-go/+/refs/heads/x/y",
			confirm: true,
			expected: &pb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "infra/luci/luci-go",
				Ref:     "refs/heads/x",
				Id:      "",
			},
		},
		{
			input:   "https://chromium.googlesource.com/infra/luci/luci-go/+/refs/branch-heads/x",
			confirm: true,
			expected: &pb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "infra/luci/luci-go",
				Ref:     "refs/branch-heads/x",
				Id:      "",
			},
		},
		{
			input:   "https://chromium.googlesource.com/infra/luci/luci-go/+/main",
			confirm: true,
			expected: &pb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "infra/luci/luci-go",
				Ref:     "refs/heads/main",
				Id:      "",
			},
		},
		{
			input:   "https://chromium.googlesource.com/infra/luci/luci-go/+/refs/x",
			confirm: true,
			expected: &pb.GitilesCommit{
				Host:    "chromium.googlesource.com",
				Project: "infra/luci/luci-go",
				Ref:     "refs/x",
				Id:      "",
			},
		},
		{
			input:   "https://chromium-foo.googlesource.com/infra/luci/luci-go/+/refs/x",
			confirm: true,
			expected: &pb.GitilesCommit{
				Host:    "chromium-foo.googlesource.com",
				Project: "infra/luci/luci-go",
				Ref:     "refs/x",
				Id:      "",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			actual, confirm, err := parseCommit(tc.input)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, confirm, should.Equal(tc.confirm))
			assert.Loosely(t, actual, should.Match(tc.expected))
		})
	}
}
