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

// Package gitiles contains logic of interacting with Gitiles.
package gitiles

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	buildbucketpb "go.chromium.org/luci/buildbucket/proto"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/retry"
	"go.chromium.org/luci/common/retry/transient"

	"go.chromium.org/luci/bisection/model"
	"go.chromium.org/luci/bisection/util"
)

var MockedGitilesClientKey = "mocked gitiles client"

// GetChangeLogs gets a list of ChangeLogs in revision range by batch.
// The changelogs contain revisions in (startRevision, endRevision]
func GetChangeLogs(c context.Context, repoUrl string, startRevision string, endRevision string) ([]*model.ChangeLog, error) {
	if err := ValidateRepoURL(repoUrl); err != nil {
		return nil, err
	}
	if err := ValidateRevision(startRevision); err != nil {
		return nil, fmt.Errorf("invalid start revision: %w", err)
	}
	if err := ValidateRevision(endRevision); err != nil {
		return nil, fmt.Errorf("invalid end revision: %w", err)
	}
	changeLogs := []*model.ChangeLog{}
	gitilesClient := GetClient(c)
	for {
		url := getChangeLogsUrl(repoUrl, startRevision, endRevision)
		params := map[string]string{
			"n":           "100", // Number of revisions to return in each batch
			"name-status": "1",   // We set name-status so the detailed changelogs are return
			"format":      "json",
		}
		var data string
		err := retry.Retry(c, transient.Only(retry.Default), func() error {
			var err error
			data, err = gitilesClient.sendRequest(c, url, params)
			// Gitiles can return 404 for fresh commits due to replication lag.
			if status, ok := util.HTTPStatusTag.Value(err); ok && status == http.StatusNotFound {
				return transient.Tag.Apply(err)
			}
			return err
		}, retry.LogCallback(c, "gitiles.GetChangeLogs"))
		if err != nil {
			return nil, err
		}

		// Gerrit prepends )]}' to json-formatted response.
		// We need to remove it before converting to struct
		prefix := ")]}'\n"
		data = strings.TrimPrefix(data, prefix)

		resp := &model.ChangeLogResponse{}
		if err = json.Unmarshal([]byte(data), resp); err != nil {
			return nil, fmt.Errorf("Failed to unmarshal data %w. Data: %s", err, data)
		}

		changeLogs = append(changeLogs, resp.Log...)
		if resp.Next == "" { // No more revision
			break
		}
		if err := ValidateRevision(resp.Next); err != nil {
			return nil, fmt.Errorf("invalid pagination token %q: %w", resp.Next, err)
		}
		endRevision = resp.Next // Gitiles returns the most recent revision first
	}
	return changeLogs, nil
}

// VerifyCommitInRef checks via Gitiles that commit.Id is reachable from the
// exact ref commit.Ref. Callers must enforce per-project ref allowlists first.
func VerifyCommitInRef(c context.Context, commit *buildbucketpb.GitilesCommit) error {
	if commit == nil {
		return fmt.Errorf("gitiles commit must not be nil")
	}
	if err := ValidateHost(commit.Host); err != nil {
		return err
	}
	if err := ValidateProject(commit.Project); err != nil {
		return err
	}
	if err := ValidateCommitID(commit.Id); err != nil {
		return err
	}
	if err := ValidateRef(commit.Ref); err != nil {
		return err
	}
	// Resolve commit.Ref to its exact object ID first. Passing a ref containing
	// '/' straight into +log/<ref>..<id> lets Gitiles split on an existing ref
	// prefix (e.g. refs/heads/main/x) and treat the remainder as a path filter,
	// returning an empty log for any commit.Id.
	repoURL := GetRepoUrl(c, commit)
	gitilesClient := GetClient(c)
	refOID, err := resolveExactRef(c, gitilesClient, repoURL, commit.Ref)
	if err != nil {
		return fmt.Errorf("resolve ref %q: %w", commit.Ref, err)
	}
	// Querying +log/<refOID>..<id> returns commits reachable from <id> that are
	// not reachable from <refOID>, so an empty log proves <id> is an ancestor of
	// commit.Ref. Non-transient 404 errors are intentionally not retried here so
	// nonexistent or unresolvable commits fail fast.
	queryURL := getChangeLogsUrl(repoURL, refOID, commit.Id)
	params := map[string]string{"n": "1", "format": "json"}
	var data string
	err = retry.Retry(c, transient.Only(retry.Default), func() error {
		var err error
		data, err = gitilesClient.sendRequest(c, queryURL, params)
		return err
	}, retry.LogCallback(c, "gitiles.VerifyCommitInRef"))
	if err != nil {
		return fmt.Errorf("verify commit %q in ref %q: %w", commit.Id, commit.Ref, err)
	}
	data = strings.TrimPrefix(data, ")]}'\n")
	resp := &model.ChangeLogResponse{}
	if err := json.Unmarshal([]byte(data), resp); err != nil {
		return fmt.Errorf("failed to unmarshal gitiles ancestry response: %w", err)
	}
	if resp.Log == nil {
		return fmt.Errorf("gitiles ancestry response missing log field for commit %q in ref %q", commit.Id, commit.Ref)
	}
	if len(resp.Log) > 0 || resp.Next != "" {
		return fmt.Errorf("commit %q is not reachable from ref %q in %s", commit.Id, commit.Ref, repoURL)
	}
	return nil
}

// resolveExactRef resolves a full Git ref name to its exact hex object ID via
// Gitiles RefServlet, failing if the ref does not exist as an exact entry.
func resolveExactRef(c context.Context, client Client, repoURL, ref string) (string, error) {
	// Use format=text because it emits full ref names ("<oid> <ref>"), avoiding
	// format=json prefix-stripping ambiguity on directory prefixes.
	queryURL := fmt.Sprintf("%s/+%s", repoURL, ref)
	params := map[string]string{"format": "text"}
	var data string
	err := retry.Retry(c, transient.Only(retry.Default), func() error {
		var err error
		data, err = client.sendRequest(c, queryURL, params)
		return err
	}, retry.LogCallback(c, "gitiles.resolveExactRef"))
	if err != nil {
		return "", err
	}
	var resolved string
	for _, line := range strings.Split(data, "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		fields := strings.Split(line, " ")
		if len(fields) != 2 || fields[1] != ref {
			continue
		}
		if !objectIDPattern.MatchString(fields[0]) {
			return "", fmt.Errorf("invalid object ID %q for ref %q in %s", fields[0], ref, repoURL)
		}
		if resolved != "" && resolved != fields[0] {
			return "", fmt.Errorf("conflicting object IDs for ref %q in %s", ref, repoURL)
		}
		resolved = fields[0]
	}
	if resolved == "" {
		return "", fmt.Errorf("ref %q not found in %s", ref, repoURL)
	}
	return resolved, nil
}

// GetChangeLogsForSingleRevision returns the change log for a single revision
func GetChangeLogsForSingleRevision(c context.Context, repoURL string, revision string) (*model.ChangeLog, error) {
	startRevision := fmt.Sprintf("%s^", revision)
	changeLogs, err := GetChangeLogs(c, repoURL, startRevision, revision)
	if err != nil {
		return nil, err
	}
	if len(changeLogs) != 1 {
		return nil, fmt.Errorf("expected exactly 1 changelog for revision %s. Got %d", revision, len(changeLogs))
	}
	return changeLogs[0], nil
}

// GetParentCommit queries gitiles for the parent commit of a particular commit.
// Parent commit is the commit right before the child commit.
func GetParentCommit(c context.Context, repoURL string, childCommit string) (string, error) {
	startRevision := fmt.Sprintf("%s~2", childCommit)
	endRevision := fmt.Sprintf("%s^", childCommit)
	changeLogs, err := GetChangeLogs(c, repoURL, startRevision, endRevision)
	if err != nil {
		return "", err
	}
	// There should be exactly 1 element in changeLogs
	if len(changeLogs) != 1 {
		return "", fmt.Errorf("couldn't find parent for commit %s. Changelog has %d elements", childCommit, len(changeLogs))
	}
	return changeLogs[0].Commit, nil
}

func GetClient(c context.Context) Client {
	if mockClient, ok := c.Value(MockedGitilesClientKey).(Client); ok {
		return mockClient
	}
	return &GitilesClient{}
}

func GetRepoUrl(c context.Context, commit *buildbucketpb.GitilesCommit) string {
	return fmt.Sprintf("https://%s/%s", strings.ToLower(commit.Host), commit.Project)
}

// getChangeLogsUrl generates a URL for change logs in (startRevision, endRevision]
func getChangeLogsUrl(repoUrl string, startRevision string, endRevision string) string {
	return fmt.Sprintf("%s/+log/%s..%s", repoUrl, startRevision, endRevision)
}

// DownloadFile downloads a file from Gitiles and decodes the base64 content.
func DownloadFile(c context.Context, repoUrl string, revision string, path string) (string, error) {
	if err := ValidateRepoURL(repoUrl); err != nil {
		return "", err
	}
	if err := ValidateRevision(revision); err != nil {
		return "", err
	}
	if err := validateGitilesPath(path, false); err != nil {
		return "", err
	}
	gitilesClient := GetClient(c)
	url := fmt.Sprintf("%s/+/%s/%s", repoUrl, revision, path)
	params := map[string]string{
		"format": "text", // Gitiles returns base64 encoded file content
	}

	data, err := gitilesClient.sendRequest(c, url, params)
	if err != nil {
		return "", err
	}

	decoded, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return "", fmt.Errorf("failed to decode base64 file content %w", err)
	}

	return string(decoded), nil
}

// TreeEntry represents an item in a Gitiles directory tree.
type TreeEntry struct {
	Mode int    `json:"mode"`
	Type string `json:"type"` // "blob", "tree", "commit"
	Id   string `json:"id"`
	Name string `json:"name"`
}

// TreeResponse is the Gitiles tree JSON response.
type TreeResponse struct {
	Id      string      `json:"id"`
	Entries []TreeEntry `json:"entries"`
}

// GetDirectoryTree downloads a directory's tree from Gitiles and returns the filenames of files (blobs) within it.
func GetDirectoryTree(c context.Context, repoUrl string, revision string, dirPath string) ([]string, error) {
	if err := ValidateRepoURL(repoUrl); err != nil {
		return nil, err
	}
	if err := ValidateRevision(revision); err != nil {
		return nil, err
	}
	if err := validateGitilesPath(dirPath, true); err != nil {
		return nil, err
	}
	gitilesClient := GetClient(c)
	url := fmt.Sprintf("%s/+/%s/%s", repoUrl, revision, dirPath)
	params := map[string]string{
		"format": "JSON",
	}

	data, err := gitilesClient.sendRequest(c, url, params)
	if err != nil {
		return nil, err
	}

	prefix := ")]}'\n"
	data = strings.TrimPrefix(data, prefix)

	resp := &TreeResponse{}
	if err = json.Unmarshal([]byte(data), resp); err != nil {
		return nil, fmt.Errorf("Failed to unmarshal data %w. Data: %s", err, data)
	}

	var files []string
	for _, entry := range resp.Entries {
		if entry.Type == "blob" {
			// Note: Gitiles only returns the base filename, so we just return the base filename.
			// The caller will need to prepend dirPath if they want the full path.
			files = append(files, entry.Name)
		}
	}
	return files, nil
}

// We need the interface for testing purpose
type Client interface {
	sendRequest(c context.Context, url string, params map[string]string) (string, error)
}

type GitilesClient struct{}

func (cl *GitilesClient) sendRequest(c context.Context, rawURL string, params map[string]string) (string, error) {
	if err := validateRequestURL(rawURL); err != nil {
		return "", err
	}
	req, err := http.NewRequest("GET", rawURL, nil)
	if err != nil {
		return "", err
	}

	q := req.URL.Query()
	for k, v := range params {
		q.Add(k, v)
	}
	req.URL.RawQuery = q.Encode()

	logging.Infof(c, "Sending request to gitiles %s", req.URL.String())
	return util.SendHTTPRequest(c, req, 30*time.Second, false)
}
