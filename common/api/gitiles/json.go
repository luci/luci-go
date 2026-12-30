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
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/proto/git"
)

// This file implements structs to parse Gitiles' JSON.

// ts is a wrapper around time.Time for clean JSON interoperation with
// Gitiles time encoded as a string. This allows for the time to be
// parsed from a Gitiles Commit JSON object at decode time, which makes
// the User struct more idiomatic.
//
// If the timestamp string cannot be parsed (for example, years >= 10000),
// UnmarshalJSON leaves Time zero and records raw/parseErr so conversion to
// protobuf can log a warning and omit the timestamp instead of failing the
// entire log page.
//
// Note: we cannot use name "timestamp" because it is reserved by the
// timestamp proto package.
type ts struct {
	time.Time
	raw      string
	parseErr error
}

// MarshalJSON converts Time to an ANSIC string before marshalling.
func (t ts) MarshalJSON() ([]byte, error) {
	stringTime := t.Format(time.ANSIC)
	return json.Marshal(stringTime)
}

// UnmarshalJSON unmarshals an ANSIC string before parsing it into a Time.
func (t *ts) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	t.Time = time.Time{}
	t.raw = ""
	t.parseErr = nil
	if s == "" {
		return nil
	}
	parsedTime, err := time.Parse(time.ANSIC, s)
	if err != nil {
		// Try it with the appended timezone version.
		parsedTime, err = time.Parse(time.ANSIC+" -0700", s)
	}
	if err != nil {
		t.raw = s
		t.parseErr = err
		return nil
	}
	t.Time = parsedTime
	return nil
}

// user is the author or the committer returned from gitiles.
type user struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Time  ts     `json:"time"`
}

// Proto converts this User to its protobuf equivalent.
// If the timestamp could not be parsed or is outside the protobuf Timestamp
// range ([0001-01-01T00:00:00Z, 9999-12-31T23:59:59.999999999Z]), it logs a
// warning and leaves Time unset.
func (u *user) Proto(ctx context.Context, commitID, role string) *git.Commit_User {
	ret := &git.Commit_User{
		Name:  u.Name,
		Email: u.Email,
	}
	if u.Time.parseErr != nil {
		logging.Warningf(ctx, "gitiles: ignoring unparseable %s timestamp %q for commit %s: %s", role, u.Time.raw, commitID, u.Time.parseErr)
		return ret
	}
	if !u.Time.IsZero() {
		pb := timestamppb.New(u.Time.Time)
		if err := pb.CheckValid(); err != nil {
			logging.Warningf(ctx, "gitiles: ignoring out-of-range %s timestamp %s for commit %s: %s", role, u.Time.Time, commitID, err)
			return ret
		}
		ret.Time = pb
	}
	return ret
}

// commit is the information of a commit returned from gitiles.
type commit struct {
	Commit    string                 `json:"commit"`
	Tree      string                 `json:"tree"`
	Parents   []string               `json:"parents"`
	Author    user                   `json:"author"`
	Committer user                   `json:"committer"`
	Message   string                 `json:"message"`
	TreeDiff  []*git.Commit_TreeDiff `json:"tree_diff"`
}

// Proto converts this git.Commit to its protobuf equivalent.
func (c *commit) Proto(ctx context.Context) *git.Commit {
	return &git.Commit{
		Id:        c.Commit,
		Tree:      c.Tree,
		Parents:   c.Parents,
		Author:    c.Author.Proto(ctx, c.Commit, "author"),
		Committer: c.Committer.Proto(ctx, c.Commit, "committer"),
		Message:   c.Message,
		TreeDiff:  c.TreeDiff,
	}
}

// project is the information of a project returned from gitiles.
type project struct {
	Name        string `json:"name"`
	CloneURL    string `json:"clone_url"`
	Description string `json:"description"`
}
