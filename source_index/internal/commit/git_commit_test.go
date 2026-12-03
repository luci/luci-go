// Copyright 2024 The LUCI Authors.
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

package commit

import (
	"testing"

	"go.chromium.org/luci/common/proto/git"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

const msgWithNoCommitPosition = `
commit title

commit message body.
`

const msgWithCrCommitPosition = `
commit title

Cr-Commit-Position: refs/heads/main@{#42}
`

const msgWithMultipleCrCommitPositions = `
commit title

Cr-Commit-Position: refs/heads/foo@{#41}
Cr-Commit-Position: refs/heads/main@{#42}
`

const msgWithSVNCommitPosition = `
commit title

git-svn-id: svn://svn.chromium.org/chrome/trunk/src@42 00000000-0000-0000-0000-000000000000
`

const msgWithMixedCommitPositions = `
commit title

Cr-Commit-Position: refs/heads/main@{#42}
git-svn-id: svn://svn.chromium.org/chrome/trunk/src@42 00000000-0000-0000-0000-000000000000
`

const msgWithMixedCommitPositionsSvnFirst = `
commit title

git-svn-id: svn://svn.chromium.org/chrome/trunk/src@42 00000000-0000-0000-0000-000000000000
Cr-Commit-Position: refs/heads/main@{#42}
`

const msgWithInvalidCommitPosition = `
commit title

Cr-Commit-Position: not-valid
`

func TestGitCommit(t *testing.T) {
	const (
		host       = "chromium.googlesource.com"
		repository = "chromium/src"
		commitHash = "2ebba24554e605777702c68d34617ae050024e71"
	)

	t.Run("NewGitCommit", func(t *testing.T) {
		newCommit := func() *git.Commit {
			return &git.Commit{
				Id: commitHash,
			}
		}

		t.Run("valid", func(t *testing.T) {
			commit := newCommit()
			commit.Message = msgWithNoCommitPosition

			c, err := NewGitCommit(host, repository, commit)

			assert.Loosely(t, err, should.BeNil)
			assert.That(t, c.Key(), ShouldMatchKey(Key{
				host:       host,
				commitHash: commitHash,
				repository: repository,
			}))
		})

		t.Run("with invalid commit position", func(t *testing.T) {
			commit := newCommit()
			commit.Message = msgWithInvalidCommitPosition

			c, err := NewGitCommit(host, repository, commit)

			assert.Loosely(t, err, should.BeNil)
			assert.That(t, c.Key(), ShouldMatchKey(Key{
				host:       host,
				commitHash: commitHash,
				repository: repository,
			}))
		})

		t.Run("with invalid commit key", func(t *testing.T) {
			commit := newCommit()
			commit.Id = "not-a-valid-hash"

			c, err := NewGitCommit(host, repository, commit)

			assert.That(t, err, should.ErrLike("invalid commit key"))
			assert.That(t, c, ShouldMatchGitCommit(GitCommit{}))
		})
	})

	t.Run("Position", func(t *testing.T) {
		cases := []struct {
			name    string
			message string
			want    *Position
			wantErr error
		}{
			{
				name:    "no commit position",
				message: msgWithNoCommitPosition,
				want:    nil,
			},
			{
				name:    "with Cr-Commit-Position footer",
				message: msgWithCrCommitPosition,
				want:    &Position{Ref: "refs/heads/main", Number: 42},
			},
			{
				name:    "with multiple Cr-Commit-Position footers",
				message: msgWithMultipleCrCommitPositions,
				want:    &Position{Ref: "refs/heads/main", Number: 42},
			},
			{
				name:    "with git-svn-id footer",
				message: msgWithSVNCommitPosition,
				want:    &Position{Ref: "svn://svn.chromium.org/chrome/trunk/src", Number: 42},
			},
			{
				name:    "with mixed footers",
				message: msgWithMixedCommitPositions,
				want:    &Position{Ref: "refs/heads/main", Number: 42},
			},
			{
				name:    "with mixed footers ans git-svn-id first",
				message: msgWithMixedCommitPositionsSvnFirst,
				want:    &Position{Ref: "refs/heads/main", Number: 42},
			},
			{
				name:    "with invalid footer",
				message: msgWithInvalidCommitPosition,
				wantErr: ErrInvalidPositionFooter,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				c, err := NewGitCommit(host, repository, &git.Commit{
					Id:      commitHash,
					Message: tc.message,
				})
				assert.Loosely(t, err, should.BeNil)

				pos, err := c.Position()

				if tc.wantErr != nil {
					assert.That(t, err, should.ErrLikeError(tc.wantErr))
					assert.Loosely(t, pos, should.BeNil)
				} else {
					assert.Loosely(t, err, should.BeNil)
					if tc.want == nil {
						assert.Loosely(t, pos, should.BeNil)
					} else {
						assert.That(t, pos, should.Match(tc.want))
					}
				}
			})
		}
	})
}
