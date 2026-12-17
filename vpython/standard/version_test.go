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

package standard

import (
	"testing"

	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestVersionParsingAndMatching(t *testing.T) {
	t.Parallel()

	t.Run("Version Parsing", func(t *testing.T) {
		t.Run("Parses exact single, double, and triple versions", func(t *testing.T) {
			v, err := ParseVersion("3")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, v, should.Match(Version{Major: 3, Minor: 0, Patch: 0, Segments: 1, Raw: "3"}))

			v, err = ParseVersion("3.11")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, v, should.Match(Version{Major: 3, Minor: 11, Patch: 0, Segments: 2, Raw: "3.11"}))

			v, err = ParseVersion("v3.8.10")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, v, should.Match(Version{Major: 3, Minor: 8, Patch: 10, Segments: 3, Raw: "3.8.10"}))

			// Verify trailing build/prerelease suffixes are safely allowed and stripped
			v, err = ParseVersion("3.8.10.chromium.31")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, v, should.Match(Version{Major: 3, Minor: 8, Patch: 10, Segments: 3, Raw: "3.8.10.chromium.31"}))

			v, err = ParseVersion("3.11-rc")
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, v, should.Match(Version{Major: 3, Minor: 11, Patch: 0, Segments: 2, Raw: "3.11-rc"}))
		})

		t.Run("Fails on invalid formats", func(t *testing.T) {
			_, err := ParseVersion("abc")
			assert.Loosely(t, err, should.NotBeNil)

			_, err = ParseVersion("3..5")
			assert.Loosely(t, err, should.NotBeNil) // Double dots are blocked!
		})
	})

	t.Run("Interpreter Selection Rules", func(t *testing.T) {
		available := []string{"3.8.10", "3.11.2", "3.11.8"}

		t.Run("Selects highest available when no constraint is provided", func(t *testing.T) {
			matched, err := MatchInterpreter("", available)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, matched, should.Equal("3.11.8"))
		})

		t.Run("Selects correct versions under strict exact match rules (==)", func(t *testing.T) {
			// Two-segment exact match acts as a prefix-wildcard in PEP 440 (allows patch variations)
			matched, err := MatchInterpreter("==3.8", available)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, matched, should.Equal("3.8.10"))

			// Exact match wildcard "==3.11" matches both 3.11.2 and 3.11.8, selecting the highest!
			matched, err = MatchInterpreter("==3.11", available)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, matched, should.Equal("3.11.8"))

			// Three-segment exact match strictly requires a patch version match
			_, err = MatchInterpreter("==3.8.0", available)
			assert.Loosely(t, err, should.NotBeNil) // Mismatch (available is 3.8.10, not 3.8.0!)
		})

		t.Run("Protects against patch down-grading errors (>=)", func(t *testing.T) {
			// >=3.11.4 should correctly skip 3.11.2 and select 3.11.8!
			matched, err := MatchInterpreter(">=3.11.4", available)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, matched, should.Equal("3.11.8"))

			// If the requested patch is higher than all available, throw an error
			_, err = MatchInterpreter(">=3.11.9", available)
			assert.Loosely(t, err, should.NotBeNil)
		})

		t.Run("Enforces correct PEP 440 compatible release boundaries (~=)", func(t *testing.T) {
			// ~=3.8.0 allows >=3.8.0, <3.9.0 (excl. 3.11!)
			matched, err := MatchInterpreter("~=3.8.0", available)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, matched, should.Equal("3.8.10"))

			// ~=3.8 allows >=3.8, <4.0 (incl. 3.11, selecting highest candidate)
			matched, err = MatchInterpreter("~=3.8", available)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, matched, should.Equal("3.11.8"))
		})

		t.Run("Fails with error when no matching targets exist", func(t *testing.T) {
			_, err := MatchInterpreter(">=3.12", available)
			assert.Loosely(t, err, should.NotBeNil)

			_, err = MatchInterpreter("==3.9.0", available)
			assert.Loosely(t, err, should.NotBeNil)
		})

		t.Run("Fails with error on malformed constraint syntax", func(t *testing.T) {
			_, err := MatchInterpreter(">=abc", available)
			assert.Loosely(t, err, should.NotBeNil)
		})

		t.Run("Fails with error when the list of available interpreters is empty", func(t *testing.T) {
			_, err := MatchInterpreter("", []string{})
			assert.Loosely(t, err, should.NotBeNil)
		})

		t.Run("Fails with error when the available list only contains invalid versions", func(t *testing.T) {
			_, err := MatchInterpreter("", []string{"abc", "def"})
			assert.Loosely(t, err, should.NotBeNil)
		})

		t.Run("Evaluates boundary operators like <= and >", func(t *testing.T) {
			// <= operator: select highest version <= 3.11.2 (picks 3.11.2, skips 3.11.8)
			matched, err := MatchInterpreter("<=3.11.2", available)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, matched, should.Equal("3.11.2"))

			// > operator: select highest version > 3.11.2 (picks 3.11.8)
			matched, err = MatchInterpreter(">3.11.2", available)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, matched, should.Equal("3.11.8"))
		})

		t.Run("Evaluates inequality operators like !=", func(t *testing.T) {
			// Two-segment inequality: acts as a wildcard exclusion (excludes all 3.11.x, selects 3.8.10)
			matched, err := MatchInterpreter("!=3.11", available)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, matched, should.Equal("3.8.10"))

			// Three-segment inequality: strict patch exclusion (excludes only 3.11.2, selects highest 3.11.8!)
			matched, err = MatchInterpreter("!=3.11.2", available)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, matched, should.Equal("3.11.8"))
		})

		t.Run("Evaluates arbitrary equality operators like ===", func(t *testing.T) {
			customAvailable := []string{"3.8.10.chromium.31", "3.8.10"}

			// === requires an exact, character-for-character match (after trimming spaces/leading 'v')
			matched, err := MatchInterpreter("===3.8.10.chromium.31", customAvailable)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, matched, should.Equal("3.8.10.chromium.31"))

			matched, err = MatchInterpreter("===3.8.10", customAvailable)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, matched, should.Equal("3.8.10"))

			// If no target string matches exactly, throw error
			_, err = MatchInterpreter("===3.8.10.chromium.32", customAvailable)
			assert.Loosely(t, err, should.NotBeNil)
		})

		t.Run("Handles unrecognized operators safely by returning false (Default Case)", func(t *testing.T) {
			// Manually construct a private subConstraint with an invalid operator
			invalidSub := subConstraint{
				op:  "invalid_op",
				ver: Version{Major: 3, Minor: 11, Patch: 0, Segments: 2},
			}
			satisfied := invalidSub.isSatisfied(Version{Major: 3, Minor: 11, Patch: 0, Segments: 2})
			assert.Loosely(t, satisfied, should.BeFalse)
		})

		t.Run("ResolveTargetVersion prefers defaultVer when satisfied", func(t *testing.T) {
			const defaultVer = "3.11"
			multiAvailable := []string{"3.8", "3.11", "3.14"}

			for _, constraint := range []string{"", ">=3.8", ">=3.11", ">=3.11,<3.12", "~=3.11.0"} {
				matched, err := ResolveTargetVersion(constraint, defaultVer, multiAvailable)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, matched, should.Equal("3.11"))
			}

			for _, constraint := range []string{">=3.8,<3.9", "==3.8.*", "~=3.8.0"} {
				matched, err := ResolveTargetVersion(constraint, defaultVer, multiAvailable)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, matched, should.Equal("3.8"))
			}

			for _, constraint := range []string{">=3.14", ">=3.14,<3.15", "==3.14.*", "~=3.14.0"} {
				matched, err := ResolveTargetVersion(constraint, defaultVer, multiAvailable)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, matched, should.Equal("3.14"))
			}

			_, err := ResolveTargetVersion(">=3.12,<3.14", defaultVer, multiAvailable)
			assert.Loosely(t, err, should.NotBeNil)

			_, err = ResolveTargetVersion(">=abc", defaultVer, multiAvailable)
			assert.Loosely(t, err, should.NotBeNil)

			_, err = ResolveTargetVersion("", "abc", []string{"abc", "3.11"})
			assert.Loosely(t, err, should.NotBeNil)

			matched, err := ResolveTargetVersion("==3.14.8.chromium.1", defaultVer, multiAvailable)
			assert.NoErr(t, err)
			assert.That(t, matched, should.Equal("3.14.8.chromium.1"))

			matched, err = ResolveTargetVersion("==2@3.11.8.chromium.35", defaultVer, multiAvailable)
			assert.NoErr(t, err)
			assert.That(t, matched, should.Equal("2@3.11.8.chromium.35"))

			_, err = ResolveTargetVersion("==3.12.9.chromium.38", defaultVer, multiAvailable)
			assert.That(t, err != nil, should.BeTrue)

			_, err = ResolveTargetVersion("==3.13.3.chromium.1", defaultVer, multiAvailable)
			assert.That(t, err != nil, should.BeTrue)
		})

		t.Run("ResolveTargetVersion anchors fallback around defaultVer", func(t *testing.T) {
			const defaultVer = "3.11"
			availableWith315 := []string{"3.15", "3.14", "3.11", "3.8"}

			// Above default: pick lowest matching track >= default so >=3.14 stays on 3.14.
			matched, err := ResolveTargetVersion(">=3.14", defaultVer, availableWith315)
			assert.NoErr(t, err)
			assert.That(t, matched, should.Equal("3.14"))

			// Excluding default: prefer lowest track above default rather than downgrading to 3.8.
			for _, constraint := range []string{"!=3.11", ">=3.8,!=3.11"} {
				matched, err := ResolveTargetVersion(constraint, defaultVer, availableWith315)
				assert.NoErr(t, err)
				assert.That(t, matched, should.Equal("3.14"))
			}

			// Below default: pick highest matching track < default so bumping default to 3.14
			// keeps <3.14 specs on 3.11 instead of downgrading to 3.8.
			for _, constraint := range []string{"<3.14", ">=3.8,<3.14"} {
				matched, err := ResolveTargetVersion(constraint, "3.14", availableWith315)
				assert.NoErr(t, err)
				assert.That(t, matched, should.Equal("3.11"))
			}

			// Empty or absent default stays on highest/above-default track rather than 3.8.
			matched, err = ResolveTargetVersion(">=3.8", "", []string{"3.8", "3.14"})
			assert.NoErr(t, err)
			assert.That(t, matched, should.Equal("3.14"))

			matched, err = ResolveTargetVersion(">=3.8", "3.11", []string{"3.8", "3.14"})
			assert.NoErr(t, err)
			assert.That(t, matched, should.Equal("3.14"))

			for _, constraint := range []string{">=3.15,<3.16", "~=3.15.0", "==3.15.*"} {
				matched, err := ResolveTargetVersion(constraint, defaultVer, availableWith315)
				assert.NoErr(t, err)
				assert.That(t, matched, should.Equal("3.15"))
			}

			matched, err = ResolveTargetVersion("==3.15.0.chromium.1", defaultVer, availableWith315)
			assert.NoErr(t, err)
			assert.That(t, matched, should.Equal("3.15.0.chromium.1"))
		})
	})
}

func TestParseChromiumBuildForTracks(t *testing.T) {
	t.Parallel()

	defaultTracks := []string{"3.8", "3.11", "3.14"}
	tests := []struct {
		name        string
		input       string
		tracks      []string
		wantTrack   string
		wantBuild   string
		wantCIPDVer string
		wantOK      bool
	}{
		{
			name:        "default_epoch_3_equality",
			input:       "==3.14.8.chromium.1",
			tracks:      defaultTracks,
			wantTrack:   "3.14",
			wantBuild:   "3.14.8.chromium.1",
			wantCIPDVer: "version:3@3.14.8.chromium.1",
			wantOK:      true,
		},
		{
			name:        "explicit_epoch_3_stripped_from_build",
			input:       "3@3.11.9.chromium.39",
			tracks:      defaultTracks,
			wantTrack:   "3.11",
			wantBuild:   "3.11.9.chromium.39",
			wantCIPDVer: "version:3@3.11.9.chromium.39",
			wantOK:      true,
		},
		{
			name:        "epoch_2_at_preserved",
			input:       "==2@3.8.10.chromium.34",
			tracks:      defaultTracks,
			wantTrack:   "3.8",
			wantBuild:   "2@3.8.10.chromium.34",
			wantCIPDVer: "version:2@3.8.10.chromium.34",
			wantOK:      true,
		},
		{
			name:        "epoch_2_pep440_bang_normalized",
			input:       "===2!3.11.8.chromium.35",
			tracks:      defaultTracks,
			wantTrack:   "3.11",
			wantBuild:   "2@3.11.8.chromium.35",
			wantCIPDVer: "version:2@3.11.8.chromium.35",
			wantOK:      true,
		},
		{
			name:        "custom_track_3_15_accepted",
			input:       "==3.15.0.chromium.1",
			tracks:      []string{"3.11", "3.14", "3.15"},
			wantTrack:   "3.15",
			wantBuild:   "3.15.0.chromium.1",
			wantCIPDVer: "version:3@3.15.0.chromium.1",
			wantOK:      true,
		},
		{
			name:   "undeclared_track_3_15_rejected",
			input:  "==3.15.0.chromium.1",
			tracks: []string{"3.11", "3.14"},
			wantOK: false,
		},
		{
			name:   "unsupported_track_3_12_rejected",
			input:  "==3.12.9.chromium.38",
			tracks: defaultTracks,
			wantOK: false,
		},
		{
			name:   "range_operator_rejected",
			input:  ">=3.11.9.chromium.39",
			tracks: defaultTracks,
			wantOK: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			track, build, cipdVer, ok := ParseChromiumBuildForTracks(tc.input, tc.tracks)
			assert.That(t, ok, should.Equal(tc.wantOK))
			assert.That(t, track, should.Equal(tc.wantTrack))
			assert.That(t, build, should.Equal(tc.wantBuild))
			assert.That(t, cipdVer, should.Equal(tc.wantCIPDVer))
		})
	}
}

func TestRequirementSatisfied(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		specifiers string
		version    string
		want       bool
	}{
		{name: "exact_match", specifiers: "==1.16.0", version: "1.16.0", want: true},
		{name: "exact_mismatch", specifiers: "==1.17.0", version: "1.16.0", want: false},
		{name: "zero_padded_match", specifiers: "==1.0", version: "1.0.0", want: true},
		{name: "two_segment_patch_mismatch", specifiers: "==1.0", version: "1.0.5", want: false},
		{name: "four_segment_mismatch", specifiers: "==3.7.4.3", version: "3.7.4.2", want: false},
		{name: "local_version_match", specifiers: "==1.15.1+chromium.2", version: "1.15.1+chromium.2", want: true},
		{name: "local_version_mismatch", specifiers: "==1.15.1+chromium.2", version: "1.15.1+chromium.1", want: false},
		{name: "public_spec_ignores_candidate_local", specifiers: "==1.15.1", version: "1.15.1+chromium.1", want: true},
		{name: "prerelease_mismatch", specifiers: "==2.0rc1", version: "2.0", want: false},
		{name: "wildcard_match", specifiers: "==1.2.*", version: "1.2.5", want: true},
		{name: "wildcard_mismatch", specifiers: "==1.2.*", version: "1.3.0", want: false},
		{name: "not_equal_match", specifiers: "!=1.25.0", version: "2.0.0", want: true},
		{name: "not_equal_mismatch", specifiers: "!=1.25.0", version: "1.25.0", want: false},
		{name: "ge_match", specifiers: ">=2.0.0", version: "2.22.0", want: true},
		{name: "ge_mismatch", specifiers: ">=2.0.0", version: "1.9", want: false},
		{name: "compound_range_match", specifiers: ">=1.0,<2.0", version: "1.5", want: true},
		{name: "compound_range_mismatch", specifiers: ">=1.0,<2.0", version: "2.0", want: false},
		{name: "gt_equal_is_false", specifiers: ">1.0", version: "1.0", want: false},
		{name: "le_zero_padded_match", specifiers: "<=1.0", version: "1.0.0", want: true},
		{name: "compatible_patch_match", specifiers: "~=1.4.5", version: "1.4.9", want: true},
		{name: "compatible_patch_mismatch", specifiers: "~=1.4.5", version: "1.5.0", want: false},
		{name: "compatible_minor_match", specifiers: "~=2.2", version: "2.9", want: true},
		{name: "compatible_minor_mismatch", specifiers: "~=2.2", version: "3.0", want: false},
		{name: "arbitrary_equality_match", specifiers: "===1.0+abc", version: "1.0+abc", want: true},
		{name: "arbitrary_equality_mismatch", specifiers: "===1.0+abc", version: "1.0", want: false},
		{name: "wildcard_single_segment_candidate", specifiers: "==1.0.*", version: "1", want: true},
		{name: "wildcard_prerelease_candidate", specifiers: "==1.0.*", version: "1.0rc1", want: true},
		{name: "postrelease_mismatch", specifiers: "==1.0.post1", version: "1.0.post2", want: false},
		{name: "ge_higher_major", specifiers: ">=2.0", version: "1.9rc1", want: false},
		{name: "lt_higher_major", specifiers: "<2.0", version: "1.9.post1", want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := RequirementSatisfied(tc.specifiers, tc.version)
			assert.NoErr(t, err)
			assert.That(t, got, should.Equal(tc.want), truth.Explain("%s vs %s", tc.specifiers, tc.version))
		})
	}

	t.Run("invalid_specifier", func(t *testing.T) {
		t.Parallel()
		_, err := RequirementSatisfied("==abc", "1.0")
		assert.Loosely(t, err, should.NotBeNil)
	})
}
