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

package clustering

import (
	"encoding/hex"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestValidate(t *testing.T) {
	newValidID := func() ClusterID {
		return ClusterID{
			Algorithm: "blah-v2",
			ID:        hex.EncodeToString([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}),
		}
	}
	cases := []struct {
		name    string
		mutate  func(*ClusterID)
		wantErr string
	}{
		{
			name:    `Algorithm missing`,
			mutate:  func(id *ClusterID) { id.Algorithm = "" },
			wantErr: `algorithm not valid`,
		},
		{
			name:    `Algorithm invalid`,
			mutate:  func(id *ClusterID) { id.Algorithm = "!!!" },
			wantErr: `algorithm not valid`,
		},
		{
			name:    `ID missing`,
			mutate:  func(id *ClusterID) { id.ID = "" },
			wantErr: `ID is empty`,
		},
		{
			name:    `ID invalid`,
			mutate:  func(id *ClusterID) { id.ID = "!!!" },
			wantErr: `ID is not valid lowercase hexadecimal bytes`,
		},
		{
			name:    `ID not lowercase`,
			mutate:  func(id *ClusterID) { id.ID = "AA" },
			wantErr: `ID is not valid lowercase hexadecimal bytes`,
		},
		{
			name: `ID too long`,
			mutate: func(id *ClusterID) {
				id.ID = hex.EncodeToString([]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17})
			},
			wantErr: `ID is too long (got 17 bytes, want at most 16 bytes)`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id := newValidID()
			tc.mutate(&id)
			err := id.Validate()
			assert.Loosely(t, err, should.ErrLike(tc.wantErr))
		})
	}
}
