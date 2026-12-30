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

package gitiles

import (
	"fmt"
	"regexp"
	"strings"
)

const pathSegment = `[a-zA-Z0-9_][a-zA-Z0-9._-]*`

var (
	hostPattern               = regexp.MustCompile(`^[a-zA-Z0-9.-]{1,255}$`)
	allowedGitilesHostPattern = regexp.MustCompile(`^([a-z0-9]+(-[a-z0-9]+)*\.)+googlesource\.com$`)
	projectPattern            = regexp.MustCompile(`^` + pathSegment + `(/` + pathSegment + `)*$`)
	repoURLPattern            = regexp.MustCompile(`^https://([a-zA-Z0-9.-]{1,255})/(.+)$`)
	refPattern                = regexp.MustCompile(`^refs/` + pathSegment + `(/` + pathSegment + `)*$`)
	commitIDPattern           = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,254}$`)
	revisionPattern           = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._~^-]{0,254}$`)
	gitilesPathPattern        = regexp.MustCompile(`^[!-~]+$`)
	requestURLPattern         = regexp.MustCompile(`^https://([a-zA-Z0-9.-]{1,255})(/[!-~]+)$`)
	dotSegmentPattern         = regexp.MustCompile(`(^|/)\.\.?(/|$)`)
	objectIDPattern           = regexp.MustCompile(`^[a-f0-9]{40}([a-f0-9]{24})?$`)
)

// ValidateHost checks that host is an approved ASCII Gitiles host.
// Example valid string: "example.googlesource.com"
func ValidateHost(host string) error {
	// Require ASCII before lowercasing so Unicode letters (such as U+212A)
	// cannot fold into ASCII host characters.
	if !hostPattern.MatchString(host) || !allowedGitilesHostPattern.MatchString(strings.ToLower(host)) {
		return fmt.Errorf("unsupported gitiles host %q", host)
	}
	return nil
}

// ValidateProject checks that project is a clean Gitiles repository path.
// Example valid string: "example/repo"
func ValidateProject(project string) error {
	if len(project) > 255 || !projectPattern.MatchString(project) {
		return fmt.Errorf("invalid gitiles project %q: invalid path segment", project)
	}
	return nil
}

// ValidateRepoURL checks that repoURL is a clean https://<host>/<project> URL.
// Example valid string: "https://example.googlesource.com/example/repo"
func ValidateRepoURL(repoURL string) error {
	if strings.ContainsAny(repoURL, "?#%\\") {
		return fmt.Errorf("invalid gitiles repo URL %q", repoURL)
	}
	m := repoURLPattern.FindStringSubmatch(repoURL)
	if m == nil {
		return fmt.Errorf("invalid gitiles repo URL %q", repoURL)
	}
	if err := ValidateHost(m[1]); err != nil {
		return err
	}
	return ValidateProject(m[2])
}

// ValidateRef checks that ref is a syntactically valid full Git ref under
// refs/. Allowed ref prefixes and names per repository are enforced separately
// by supportedGitilesRepos in bisection/internal/config.
// Example valid string: "refs/heads/main"
func ValidateRef(ref string) error {
	// Keep length, "..", trailing ".", and ".lock" checks outside RE2 so the
	// segment regex stays simple and avoids unsupported lookaheads.
	if len(ref) > 255 || strings.Contains(ref, "..") || strings.HasSuffix(ref, ".") ||
		strings.Contains(ref, ".lock/") || strings.HasSuffix(ref, ".lock") ||
		!refPattern.MatchString(ref) {
		return fmt.Errorf("invalid gitiles ref %q", ref)
	}
	return nil
}

// ValidateCommitID checks that commitID is a single safe commit token.
// Example valid string: "0123456789abcdef0123456789abcdef01234567"
func ValidateCommitID(commitID string) error {
	if !commitIDPattern.MatchString(commitID) || strings.Contains(commitID, "..") || strings.HasSuffix(commitID, ".") {
		return fmt.Errorf("invalid gitiles commit ID %q", commitID)
	}
	return nil
}

// ValidateRevision checks that revision is a safe Gitiles revision token.
// Example valid string: "0123456789abcdef0123456789abcdef01234567^1"
func ValidateRevision(revision string) error {
	if !revisionPattern.MatchString(revision) || strings.Contains(revision, "..") || strings.HasSuffix(revision, ".") {
		return fmt.Errorf("invalid gitiles revision %q", revision)
	}
	return nil
}

// validateGitilesPath checks that path is a safe repository-relative path.
// Example valid string: "dir/sub/file.txt" (or "" when allowEmpty is true)
func validateGitilesPath(path string, allowEmpty bool) error {
	if path == "" {
		if allowEmpty {
			return nil
		}
		return fmt.Errorf("invalid gitiles path %q", path)
	}
	if strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#%\\") ||
		!gitilesPathPattern.MatchString(path) || dotSegmentPattern.MatchString(path) {
		return fmt.Errorf("invalid gitiles path %q", path)
	}
	return nil
}

// validateRequestURL checks that rawURL is a safe outbound Gitiles HTTPS URL.
// Example valid string: "https://example.googlesource.com/example/repo/+log/rev1^1..rev2"
func validateRequestURL(rawURL string) error {
	if strings.ContainsAny(rawURL, "?#%\\") {
		return fmt.Errorf("invalid gitiles URL %q", rawURL)
	}
	m := requestURLPattern.FindStringSubmatch(rawURL)
	if m == nil {
		return fmt.Errorf("invalid gitiles URL %q", rawURL)
	}
	if err := ValidateHost(m[1]); err != nil {
		return err
	}
	// Reject dot-segments without forbidding ".." inside a "+log/a..b" revision range token.
	if dotSegmentPattern.MatchString(m[2]) {
		return fmt.Errorf("invalid gitiles path %q", m[2])
	}
	return nil
}
