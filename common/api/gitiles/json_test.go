// Copyright 2017 The LUCI Authors.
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

package gitiles

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/logging/memlogger"
	"go.chromium.org/luci/common/proto/git"
	"go.chromium.org/luci/common/testing/ftt"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestTimestamp(t *testing.T) {
	t.Parallel()

	ftt.Run("Marshal and Unmarshal ts", t, func(t *ftt.Test) {
		// Nanoseconds must be zero because the string format in between
		// does not contain nanoseconds.
		tBefore := ts{Time: time.Date(12, 2, 5, 6, 1, 3, 0, time.UTC)}
		bytes, err := json.Marshal(tBefore)
		assert.Loosely(t, err, should.BeNil)

		var tAfter ts
		err = json.Unmarshal(bytes, &tAfter)
		assert.Loosely(t, err, should.BeNil)

		assert.That(t, tAfter.Time, should.Match(tBefore.Time))
		assert.NoErr(t, tAfter.parseErr)
	})
}

func TestUser(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ftt.Run(`Test user.Proto`, t, func(t *ftt.Test) {
		u := &user{
			Name:  "Some name",
			Email: "some.name@example.com",
			Time:  ts{Time: time.Date(2016, 3, 9, 3, 46, 18, 0, time.UTC)},
		}

		t.Run(`basic`, func(t *ftt.Test) {
			uPB := u.Proto(ctx, "deadbeef", "author")
			assert.Loosely(t, uPB, should.Match(&git.Commit_User{
				Name:  "Some name",
				Email: "some.name@example.com",
				Time: &timestamppb.Timestamp{
					Seconds: 1457495178,
				},
			}))
		})

		t.Run(`empty ts`, func(t *ftt.Test) {
			u.Time = ts{}
			uPB := u.Proto(ctx, "deadbeef", "author")
			assert.Loosely(t, uPB, should.Match(&git.Commit_User{
				Name:  "Some name",
				Email: "some.name@example.com",
			}))
		})
	})
}

func TestUserInvalidTimestamps(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		rawJSON     string
		wantTime    *timestamppb.Timestamp
		wantWarning bool
	}{
		{
			name:        "max valid protobuf timestamp",
			rawJSON:     `"Fri Dec 31 23:59:59 9999 +0000"`,
			wantTime:    &timestamppb.Timestamp{Seconds: 253402300799},
			wantWarning: false,
		},
		{
			name:        "year 10000 with timezone",
			rawJSON:     `"Sat Jan 01 00:00:00 10000 +0000"`,
			wantTime:    nil,
			wantWarning: true,
		},
		{
			name:        "year 10000 without timezone",
			rawJSON:     `"Sat Jan 01 00:00:00 10000"`,
			wantTime:    nil,
			wantWarning: true,
		},
		{
			name:        "local year 9999 UTC year 10000",
			rawJSON:     `"Fri Dec 31 23:59:59 9999 -1200"`,
			wantTime:    nil,
			wantWarning: true,
		},
		{
			name:        "year 0000",
			rawJSON:     `"Sat Jan 01 00:00:00 0000 +0000"`,
			wantTime:    nil,
			wantWarning: true,
		},
		{
			name:        "local year 0001 UTC year 0000",
			rawJSON:     `"Mon Jan 01 00:00:00 0001 +0100"`,
			wantTime:    nil,
			wantWarning: true,
		},
		{
			name:        "malformed timezone offset",
			rawJSON:     `"Mon Jan 01 00:00:00 2025 +9999"`,
			wantTime:    nil,
			wantWarning: true,
		},
		{
			name:        "empty string",
			rawJSON:     `""`,
			wantTime:    nil,
			wantWarning: false,
		},
		{
			name:        "json null",
			rawJSON:     `null`,
			wantTime:    nil,
			wantWarning: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := memlogger.Use(context.Background())
			var u user
			err := json.Unmarshal([]byte(`{"name":"Alice","email":"alice@example.com","time":`+tc.rawJSON+`}`), &u)
			assert.NoErr(t, err)

			got := u.Proto(ctx, "deadbeef", "author")
			assert.That(t, got, should.Match(&git.Commit_User{
				Name:  "Alice",
				Email: "alice@example.com",
				Time:  tc.wantTime,
			}))

			logs := logging.Get(ctx).(*memlogger.MemLogger).Messages()
			if tc.wantWarning {
				assert.That(t, len(logs), should.Equal(1))
				assert.That(t, logs[0].Level, should.Equal(logging.Warning))
			} else {
				assert.That(t, len(logs), should.Equal(0))
			}
		})
	}

	t.Run("non-string json returns error", func(t *testing.T) {
		t.Parallel()
		var u user
		err := json.Unmarshal([]byte(`{"name":"Alice","email":"alice@example.com","time":12345}`), &u)
		assert.ErrIsLike(t, err, "cannot unmarshal number")
	})
}

func TestCommit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	ftt.Run(`Test commit.Proto`, t, func(t *ftt.Test) {
		c := &commit{
			Commit: strings.Repeat("deadbeef", 5),
			Tree:   strings.Repeat("ac1df00d", 5),
			Parents: []string{
				strings.Repeat("d15c0bee", 5),
				strings.Repeat("daff0d11", 5),
			},
			Author:    user{"author", "author@example.com", ts{Time: time.Date(2016, 3, 9, 3, 46, 18, 0, time.UTC)}},
			Committer: user{"committer", "committer@example.com", ts{Time: time.Date(2016, 3, 9, 3, 46, 18, 0, time.UTC)}},
			Message:   "I am\na\nbanana",
		}

		t.Run(`basic`, func(t *ftt.Test) {
			cPB := c.Proto(ctx)
			assert.Loosely(t, cPB, should.Match(&git.Commit{
				Id:   strings.Repeat("deadbeef", 5),
				Tree: strings.Repeat("ac1df00d", 5),
				Parents: []string{
					strings.Repeat("d15c0bee", 5),
					strings.Repeat("daff0d11", 5),
				},
				Author: &git.Commit_User{
					Name:  "author",
					Email: "author@example.com",
					Time:  &timestamppb.Timestamp{Seconds: 1457495178},
				},
				Committer: &git.Commit_User{
					Name:  "committer",
					Email: "committer@example.com",
					Time:  &timestamppb.Timestamp{Seconds: 1457495178},
				},
				Message: "I am\na\nbanana",
			}))
		})
	})
}
