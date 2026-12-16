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
	"fmt"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	caspb "go.chromium.org/luci/cipd/api/cipd/v1/caspb"
	cipdcommon "go.chromium.org/luci/cipd/common"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/vpython/api/vpython"
)

func testSHA256IID(hexChar string) string {
	return cipdcommon.ObjectRefToInstanceID(&caspb.ObjectRef{
		HashAlgo:  caspb.HashAlgo_SHA256,
		HexDigest: strings.Repeat(hexChar, 64),
	})
}

func sampleRuntimePinsProto() *vpython.RuntimePins {
	return &vpython.RuntimePins{
		DefaultPythonTrack:       "3.11",
		LegacyDefaultPythonTrack: "3.8",
		Uv: &vpython.CIPDPlatformPin{
			Tag: "version:3@0.10.9.prebuilt",
			Instances: map[string]string{
				"linux-amd64": testSHA256IID("a"),
				"mac-arm64":   testSHA256IID("b"),
			},
		},
		PythonTracks: []*vpython.PythonTrack{
			{
				Version: "3.14",
				Cpython: &vpython.CIPDPlatformPin{
					Tag: "version:3@3.14.11.chromium.7",
					Instances: map[string]string{
						"linux-amd64": testSHA256IID("c"),
					},
				},
			},
			{
				Version: "3.8",
				Cpython: &vpython.CIPDPlatformPin{
					Tag: "version:3@3.8.10.chromium.37",
					Instances: map[string]string{
						"linux-amd64": testSHA256IID("d"),
					},
				},
				Virtualenv: &vpython.CIPDPin{
					Tag:      "version:2@16.7.12.chromium.7",
					Instance: testSHA256IID("e"),
				},
			},
			{
				Version: "3.11",
				Cpython: &vpython.CIPDPlatformPin{
					Tag: "version:3@3.11.9.chromium.41",
					Instances: map[string]string{
						"linux-amd64": testSHA256IID("f"),
					},
				},
				Virtualenv: &vpython.CIPDPin{
					Tag:      "version:2@20.25.1.chromium.8",
					Instance: testSHA256IID("1"),
				},
			},
			{
				Version: "3.15",
				Cpython: &vpython.CIPDPlatformPin{
					Tag: "version:3@3.15.0.chromium.1",
					Instances: map[string]string{
						"linux-amd64": testSHA256IID("2"),
					},
				},
			},
		},
	}
}

func TestParseRuntimePins(t *testing.T) {
	t.Parallel()

	raw := fmt.Sprintf(`
# Embedded default runtime pins for vpython3.
default_python_track: "3.11"
legacy_default_python_track: "3.8"
uv {
  tag: "version:3@0.10.9.prebuilt"
  instances { key: "linux-amd64" value: %q }
}
python_tracks {
  version: "3.8"
  cpython {
    tag: "version:3@3.8.10.chromium.37"
    instances { key: "linux-amd64" value: %q }
  }
  virtualenv {
    tag: "version:2@16.7.12.chromium.7"
    instance: %q
  }
}
python_tracks {
  version: "3.11"
  cpython {
    tag: "version:3@3.11.9.chromium.41"
    instances { key: "linux-amd64" value: %q }
  }
  virtualenv {
    tag: "version:2@20.25.1.chromium.8"
    instance: %q
  }
}
`, testSHA256IID("a"), testSHA256IID("b"), testSHA256IID("c"), testSHA256IID("d"), testSHA256IID("e"))

	pins, err := ParseRuntimePins([]byte(raw))
	assert.NoErr(t, err)
	assert.That(t, pins.DefaultPythonTrack(), should.Equal("3.11"))
	assert.That(t, pins.LegacyDefaultPythonTrack(), should.Equal("3.8"))
	assert.That(t, pins.SupportedPythonTracks(), should.Match([]string{"3.8", "3.11"}))

	_, err = ParseRuntimePins([]byte("not_a_field: 123"))
	assert.ErrIsLike(t, err, "parsing runtime pins textproto")
}

func TestNewRuntimePinsValidation(t *testing.T) {
	t.Parallel()

	cloneMutate := func(fn func(*vpython.RuntimePins)) *vpython.RuntimePins {
		pb := proto.CloneOf(sampleRuntimePinsProto())
		fn(pb)
		return pb
	}

	tests := []struct {
		name    string
		pb      *vpython.RuntimePins
		wantErr string
	}{
		{
			name:    "nil_proto",
			pb:      nil,
			wantErr: "nil",
		},
		{
			name:    "missing_uv",
			pb:      cloneMutate(func(pb *vpython.RuntimePins) { pb.Uv = nil }),
			wantErr: "uv pin must be set",
		},
		{
			name:    "invalid_uv_tag",
			pb:      cloneMutate(func(pb *vpython.RuntimePins) { pb.Uv.Tag = "0.10.9.prebuilt" }),
			wantErr: "uv tag",
		},
		{
			name:    "invalid_uv_instance_id",
			pb:      cloneMutate(func(pb *vpython.RuntimePins) { pb.Uv.Instances["linux-amd64"] = "version:3@0.10.9.prebuilt" }),
			wantErr: "not a valid package instance ID",
		},
		{
			name:    "empty_python_tracks",
			pb:      cloneMutate(func(pb *vpython.RuntimePins) { pb.PythonTracks = nil }),
			wantErr: "at least one python_tracks",
		},
		{
			name: "three_segment_track_version",
			pb: cloneMutate(func(pb *vpython.RuntimePins) {
				pb.PythonTracks[0].Version = "3.14.11"
			}),
			wantErr: "major.minor track",
		},
		{
			name: "duplicate_track_version",
			pb: cloneMutate(func(pb *vpython.RuntimePins) {
				pb.PythonTracks = append(pb.PythonTracks, proto.CloneOf(pb.PythonTracks[0]))
			}),
			wantErr: "duplicate python_tracks version",
		},
		{
			name: "invalid_cpython_instance_id",
			pb: cloneMutate(func(pb *vpython.RuntimePins) {
				pb.PythonTracks[0].Cpython.Instances["linux-amd64"] = "bad-iid"
			}),
			wantErr: "not a valid package instance ID",
		},
		{
			name: "sha1_cpython_instance_id_rejected",
			pb: cloneMutate(func(pb *vpython.RuntimePins) {
				pb.PythonTracks[0].Cpython.Instances["linux-amd64"] = strings.Repeat("a", 40)
			}),
			wantErr: "SHA1",
		},
		{
			name: "sha1_virtualenv_instance_id_rejected",
			pb: cloneMutate(func(pb *vpython.RuntimePins) {
				pb.PythonTracks[1].Virtualenv.Instance = strings.Repeat("b", 40)
			}),
			wantErr: "SHA1",
		},
		{
			name: "cpython_tag_without_version_prefix",
			pb: cloneMutate(func(pb *vpython.RuntimePins) {
				pb.PythonTracks[0].Cpython.Tag = "foo:bar"
			}),
			wantErr: `must start with "version:"`,
		},
		{
			name: "cpython_tag_track_mismatch",
			pb: cloneMutate(func(pb *vpython.RuntimePins) {
				pb.PythonTracks[2].Cpython.Tag = "version:3@3.14.11.chromium.7"
			}),
			wantErr: `does not match track "3.11"`,
		},
		{
			name: "cpython_tag_invalid_epoch",
			pb: cloneMutate(func(pb *vpython.RuntimePins) {
				pb.PythonTracks[0].Cpython.Tag = "version:x@3.14.11.chromium.7"
			}),
			wantErr: "non-numeric epoch",
		},
		{
			name: "invalid_virtualenv_instance_id",
			pb: cloneMutate(func(pb *vpython.RuntimePins) {
				pb.PythonTracks[1].Virtualenv.Instance = "version:2@16.7.12.chromium.7"
			}),
			wantErr: "not a valid package instance ID",
		},
		{
			name: "undeclared_default_python_track",
			pb: cloneMutate(func(pb *vpython.RuntimePins) {
				pb.DefaultPythonTrack = "3.12"
			}),
			wantErr: "default_python_track",
		},
		{
			name: "undeclared_legacy_default_python_track",
			pb: cloneMutate(func(pb *vpython.RuntimePins) {
				pb.LegacyDefaultPythonTrack = "3.9"
			}),
			wantErr: "legacy_default_python_track",
		},
		{
			name: "legacy_default_without_virtualenv",
			pb: cloneMutate(func(pb *vpython.RuntimePins) {
				pb.LegacyDefaultPythonTrack = "3.14"
			}),
			wantErr: "must declare a virtualenv pin",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := NewRuntimePins(tc.pb)
			assert.ErrIsLike(t, err, tc.wantErr)
		})
	}
}

func TestRuntimePinsResolution(t *testing.T) {
	t.Parallel()

	pins, err := NewRuntimePins(sampleRuntimePinsProto())
	assert.NoErr(t, err)

	// Tracks must be sorted by numeric version, not lexicographically.
	assert.That(t, pins.SupportedPythonTracks(), should.Match([]string{"3.8", "3.11", "3.14", "3.15"}))

	t.Run("resolve_target_version", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			constraint string
			want       string
			wantErr    bool
		}{
			{constraint: "", want: "3.11"},
			{constraint: ">=3.8", want: "3.11"},
			{constraint: ">=3.11", want: "3.11"},
			{constraint: ">=3.8,<3.9", want: "3.8"},
			{constraint: "!=3.11", want: "3.14"},
			{constraint: ">=3.8,!=3.11", want: "3.14"},
			{constraint: ">=3.14", want: "3.14"},
			{constraint: ">=3.14,<3.15", want: "3.14"},
			{constraint: ">=3.15,<3.16", want: "3.15"},
			{constraint: "~=3.15.0", want: "3.15"},
			{constraint: "==3.15.*", want: "3.15"},
			{constraint: "==3.15.0.chromium.1", want: "3.15.0.chromium.1"},
			{constraint: "==2@3.11.8.chromium.35", want: "2@3.11.8.chromium.35"},
			{constraint: "==3.12.0.chromium.1", wantErr: true},
			{constraint: ">=3.12,<3.14", wantErr: true},
		}
		for _, tc := range cases {
			got, err := pins.ResolveTargetVersion(tc.constraint)
			if tc.wantErr {
				assert.That(t, err != nil, should.BeTrue)
				continue
			}
			assert.NoErr(t, err)
			assert.That(t, got, should.Equal(tc.want))
		}
	})

	t.Run("resolve_python_runtime", func(t *testing.T) {
		t.Parallel()
		// Declared track with virtualenv resolves to pinned SHA-256 IDs.
		rt, err := pins.ResolvePythonRuntime("3.11", "linux-amd64")
		assert.NoErr(t, err)
		assert.That(t, rt, should.Match(PythonRuntime{
			Version:     "3.11",
			CIPDVersion: testSHA256IID("f"),
			Virtualenv:  testSHA256IID("1"),
		}))

		// Declared UV-only track omits virtualenv.
		rt, err = pins.ResolvePythonRuntime("3.14", "linux-amd64")
		assert.NoErr(t, err)
		assert.That(t, rt, should.Match(PythonRuntime{
			Version:     "3.14",
			CIPDVersion: testSHA256IID("c"),
			Virtualenv:  "",
		}))

		// Explicit .chromium.N matching a track's pinned tag reuses the manifest ID.
		rt, err = pins.ResolvePythonRuntime("3.14.11.chromium.7", "linux-amd64")
		assert.NoErr(t, err)
		assert.That(t, rt, should.Match(PythonRuntime{
			Version:     "3.14.11.chromium.7",
			CIPDVersion: testSHA256IID("c"),
			Virtualenv:  "",
		}))

		// Explicit .chromium.N differing from pinned tag resolves by tag, preserving epoch.
		rt, err = pins.ResolvePythonRuntime("2@3.11.8.chromium.35", "linux-amd64")
		assert.NoErr(t, err)
		assert.That(t, rt, should.Match(PythonRuntime{
			Version:     "2@3.11.8.chromium.35",
			CIPDVersion: "version:2@3.11.8.chromium.35",
			Virtualenv:  testSHA256IID("1"),
		}))

		// Unpinned platform fails closed on default tracks and tag-matched overrides.
		_, err = pins.ResolvePythonRuntime("3.11", "linux-s390x")
		assert.ErrIsLike(t, err, `no pinned CPython 3.11 runtime for platform "linux-s390x"`)

		_, err = pins.ResolvePythonRuntime("3.14.11.chromium.7", "linux-s390x")
		assert.ErrIsLike(t, err, `no pinned CPython 3.14 runtime for platform "linux-s390x"`)

		// Unknown track fails explicitly instead of falling back.
		_, err = pins.ResolvePythonRuntime("3.12", "linux-amd64")
		assert.ErrIsLike(t, err, `unsupported Python runtime version "3.12"`)
	})

	t.Run("resolve_uv", func(t *testing.T) {
		t.Parallel()
		got, err := pins.ResolveUV("mac-arm64")
		assert.NoErr(t, err)
		assert.That(t, got, should.Equal(testSHA256IID("b")))

		_, err = pins.ResolveUV("linux-s390x")
		assert.ErrIsLike(t, err, `no pinned uv runtime for platform "linux-s390x"`)
	})
}
