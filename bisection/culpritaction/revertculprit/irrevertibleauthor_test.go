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

package revertculprit

import (
	"context"
	"testing"

	gerritpb "go.chromium.org/luci/common/proto/gerrit"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestHasIrrevertibleAuthor(t *testing.T) {
	ctx := context.Background()

	newChange := func(author *gerritpb.GitPersonInfo) *gerritpb.ChangeInfo {
		return &gerritpb.ChangeInfo{
			Project:         "chromium/test/src",
			Number:          234567,
			CurrentRevision: "deadbeef",
			Revisions: map[string]*gerritpb.RevisionInfo{
				"deadbeef": {
					Number: 1,
					Kind:   gerritpb.RevisionInfo_REWORK,
					Uploader: &gerritpb.AccountInfo{
						AccountId:       1000096,
						Name:            "John Doe",
						Email:           "jdoe@example.com",
						SecondaryEmails: []string{"johndoe@chromium.org"},
						Username:        "jdoe",
					},
					Ref:         "refs/changes/123",
					Description: "first upload",
					Files: map[string]*gerritpb.FileInfo{
						"go/to/file.go": {
							LinesInserted: 32,
							LinesDeleted:  44,
							SizeDelta:     -567,
							Size:          11984,
						},
					},
					Commit: &gerritpb.CommitInfo{
						Id:      "",
						Message: "Title.\n\nBody is here.\n\nNOAUTOREVERT=true\n\nChange-Id: I100deadbeef",
						Parents: []*gerritpb.CommitInfo_Parent{
							{Id: "deadbeef00"},
						},
						Author: author,
					},
				},
			},
		}
	}

	cases := []struct {
		name   string
		author *gerritpb.GitPersonInfo
		want   bool
	}{
		{
			name: "author is revertible",
			author: &gerritpb.GitPersonInfo{
				Name:  "John Doe",
				Email: "jdoe@example.com",
			},
			want: false,
		},
		{
			name: "author is irrevertible with exact match",
			author: &gerritpb.GitPersonInfo{
				Name:  "ChromeOS Commit Bot",
				Email: "chromeos-commit-bot@chromium.org",
			},
			want: true,
		},
		{
			name: "author is irrevertible with pattern match",
			author: &gerritpb.GitPersonInfo{
				Name:  "Example Service Account",
				Email: "examplechromiumtest-autoroll@skia-buildbots.iam.gserviceaccount.com",
			},
			want: true,
		},
		{
			name: "author is irrevertible with pattern match extended",
			author: &gerritpb.GitPersonInfo{
				Name:  "Another Example Service Account",
				Email: "chromium-autoroll@skia-corp.google.com.iam.gserviceaccount.com",
			},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cannotRevert, err := HasIrrevertibleAuthor(ctx, newChange(tc.author))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, cannotRevert, should.Equal(tc.want))
		})
	}
}
