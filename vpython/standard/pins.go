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
	"slices"
	"strings"

	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"

	caspb "go.chromium.org/luci/cipd/api/cipd/v1/caspb"
	cipdcommon "go.chromium.org/luci/cipd/common"

	"go.chromium.org/luci/vpython/api/vpython"
)

// PythonRuntime holds the resolved CIPD package versions for a target CPython
// runtime on a specific platform.
type PythonRuntime struct {
	// Version is the resolved major.minor track (e.g., "3.11") or normalized
	// explicit build (e.g., "3.14.8.chromium.1", "2@3.11.8.chromium.35").
	Version string

	// CIPDVersion is the pinned CIPD SHA-256 instance ID or explicit tag for
	// "infra/3pp/tools/cpython3/${platform}".
	CIPDVersion string

	// Virtualenv is the pinned CIPD SHA-256 instance ID for
	// "infra/3pp/tools/virtualenv", or empty on UV-only tracks.
	Virtualenv string
}

// RuntimePins is an immutable, validated runtime pin configuration loaded from
// a vpython.RuntimePins protobuf.
type RuntimePins struct {
	pb              *vpython.RuntimePins
	tracksByVersion map[string]*vpython.PythonTrack
	supportedTracks []string
}

// ParseRuntimePins parses and validates a textproto-encoded vpython.RuntimePins
// manifest.
func ParseRuntimePins(data []byte) (*RuntimePins, error) {
	pb := &vpython.RuntimePins{}
	if err := prototext.Unmarshal(data, pb); err != nil {
		return nil, fmt.Errorf("parsing runtime pins textproto: %w", err)
	}
	return NewRuntimePins(pb)
}

// NewRuntimePins validates and clones pb into an immutable RuntimePins config.
func NewRuntimePins(pb *vpython.RuntimePins) (*RuntimePins, error) {
	if pb == nil {
		return nil, fmt.Errorf("runtime pins config is nil")
	}

	cloned := proto.CloneOf(pb)
	if err := validatePlatformPin("uv", cloned.GetUv()); err != nil {
		return nil, err
	}

	if len(cloned.GetPythonTracks()) == 0 {
		return nil, fmt.Errorf("runtime pins must declare at least one python_tracks entry")
	}

	tracksByVersion := make(map[string]*vpython.PythonTrack, len(cloned.GetPythonTracks()))
	parsedVersions := make(map[string]Version, len(cloned.GetPythonTracks()))
	supportedTracks := make([]string, 0, len(cloned.GetPythonTracks()))

	for i, track := range cloned.GetPythonTracks() {
		verStr := track.GetVersion()
		parsed, err := ParseVersion(verStr)
		if err != nil || parsed.Segments != 2 || parsed.Raw != fmt.Sprintf("%d.%d", parsed.Major, parsed.Minor) || verStr != parsed.Raw {
			return nil, fmt.Errorf("python_tracks[%d] version %q must be a major.minor track (e.g., \"3.11\")", i, verStr)
		}
		if _, dup := tracksByVersion[verStr]; dup {
			return nil, fmt.Errorf("duplicate python_tracks version %q", verStr)
		}
		cpythonLabel := fmt.Sprintf("python_tracks[%q].cpython", verStr)
		if err := validatePlatformPin(cpythonLabel, track.GetCpython()); err != nil {
			return nil, err
		}
		if err := validateCPythonTag(cpythonLabel, verStr, track.GetCpython().GetTag()); err != nil {
			return nil, err
		}
		if track.GetVirtualenv() != nil {
			if err := validatePin(fmt.Sprintf("python_tracks[%q].virtualenv", verStr), track.GetVirtualenv()); err != nil {
				return nil, err
			}
		}
		tracksByVersion[verStr] = track
		parsedVersions[verStr] = parsed
		supportedTracks = append(supportedTracks, verStr)
	}

	slices.SortFunc(supportedTracks, func(a, b string) int {
		va, vb := parsedVersions[a], parsedVersions[b]
		if va.LessThan(vb) {
			return -1
		}
		if vb.LessThan(va) {
			return 1
		}
		return 0
	})

	defaultTrack := cloned.GetDefaultPythonTrack()
	if defaultTrack == "" {
		return nil, fmt.Errorf("default_python_track must be non-empty")
	}
	if _, ok := tracksByVersion[defaultTrack]; !ok {
		return nil, fmt.Errorf("default_python_track %q is not declared in python_tracks", defaultTrack)
	}

	legacyTrack := cloned.GetLegacyDefaultPythonTrack()
	if legacyTrack == "" {
		return nil, fmt.Errorf("legacy_default_python_track must be non-empty")
	}
	legacyCfg, ok := tracksByVersion[legacyTrack]
	if !ok {
		return nil, fmt.Errorf("legacy_default_python_track %q is not declared in python_tracks", legacyTrack)
	}
	if legacyCfg.GetVirtualenv() == nil {
		return nil, fmt.Errorf("legacy_default_python_track %q must declare a virtualenv pin", legacyTrack)
	}

	return &RuntimePins{
		pb:              cloned,
		tracksByVersion: tracksByVersion,
		supportedTracks: supportedTracks,
	}, nil
}

// Proto returns a deep clone of the underlying RuntimePins protobuf.
func (p *RuntimePins) Proto() *vpython.RuntimePins {
	if p == nil {
		return nil
	}
	return proto.CloneOf(p.pb)
}

// DefaultPythonTrack returns the default major.minor CPython track for UV specs.
func (p *RuntimePins) DefaultPythonTrack() string {
	if p == nil {
		return ""
	}
	return p.pb.GetDefaultPythonTrack()
}

// LegacyDefaultPythonTrack returns the default major.minor CPython track for
// legacy .vpython3 specs without python_version and spec-less runs.
func (p *RuntimePins) LegacyDefaultPythonTrack() string {
	if p == nil {
		return ""
	}
	return p.pb.GetLegacyDefaultPythonTrack()
}

// SupportedPythonTracks returns a copy of the declared CPython major.minor
// tracks sorted in ascending version order.
func (p *RuntimePins) SupportedPythonTracks() []string {
	if p == nil {
		return nil
	}
	return slices.Clone(p.supportedTracks)
}

// ParseChromiumBuild extracts the track, normalized build string, and CIPD tag
// for an explicit .chromium.N build targeting one of the declared tracks.
func (p *RuntimePins) ParseChromiumBuild(s string) (track, build, cipdVersion string, ok bool) {
	if p == nil {
		return "", "", "", false
	}
	return ParseChromiumBuildForTracks(s, p.supportedTracks)
}

// ResolveTargetVersion matches a PEP 440 requires-python constraint or explicit
// .chromium.N override against the declared tracks, preferring
// default_python_track when satisfied, then the lowest matching track above it,
// and otherwise the highest matching track below it.
func (p *RuntimePins) ResolveTargetVersion(constraint string) (string, error) {
	if p == nil {
		return "", fmt.Errorf("runtime pins config is nil")
	}
	return ResolveTargetVersion(constraint, p.pb.GetDefaultPythonTrack(), p.supportedTracks)
}

// ResolvePythonRuntime resolves a declared track or explicit .chromium.N build
// to its CIPD package versions for plat (e.g., platform.CurrentPlatform()).
//
// Declared tracks and explicit overrides matching a track's pinned tag resolve
// to the pinned per-platform SHA-256 instance ID (failing on unpinned
// platforms). Non-default explicit .chromium.N overrides resolve by tag,
// preserving explicit epochs such as "2@".
func (p *RuntimePins) ResolvePythonRuntime(ver, plat string) (PythonRuntime, error) {
	if p == nil {
		return PythonRuntime{}, fmt.Errorf("runtime pins config is nil")
	}
	if track, ok := p.tracksByVersion[ver]; ok {
		iid := track.GetCpython().GetInstances()[plat]
		if iid == "" {
			return PythonRuntime{}, fmt.Errorf("no pinned CPython %s runtime for platform %q", ver, plat)
		}
		return PythonRuntime{
			Version:     track.GetVersion(),
			CIPDVersion: iid,
			Virtualenv:  track.GetVirtualenv().GetInstance(),
		}, nil
	}
	if trackVer, build, cipdTag, ok := p.ParseChromiumBuild(ver); ok {
		track := p.tracksByVersion[trackVer]
		cipdVer := cipdTag
		if cipdTag == track.GetCpython().GetTag() {
			iid := track.GetCpython().GetInstances()[plat]
			if iid == "" {
				return PythonRuntime{}, fmt.Errorf("no pinned CPython %s runtime for platform %q", trackVer, plat)
			}
			cipdVer = iid
		}
		return PythonRuntime{
			Version:     build,
			CIPDVersion: cipdVer,
			Virtualenv:  track.GetVirtualenv().GetInstance(),
		}, nil
	}
	return PythonRuntime{}, fmt.Errorf("unsupported Python runtime version %q", ver)
}

// ResolveUV returns the pinned CIPD SHA-256 instance ID for uv on plat.
func (p *RuntimePins) ResolveUV(plat string) (string, error) {
	if p == nil {
		return "", fmt.Errorf("runtime pins config is nil")
	}
	iid := p.pb.GetUv().GetInstances()[plat]
	if iid == "" {
		return "", fmt.Errorf("no pinned uv runtime for platform %q", plat)
	}
	return iid, nil
}

func validatePlatformPin(label string, pin *vpython.CIPDPlatformPin) error {
	if pin == nil {
		return fmt.Errorf("%s pin must be set", label)
	}
	if err := cipdcommon.ValidateInstanceTag(pin.GetTag()); err != nil {
		return fmt.Errorf("%s tag: %w", label, err)
	}
	if len(pin.GetInstances()) == 0 {
		return fmt.Errorf("%s must declare at least one platform instance", label)
	}
	for plat, iid := range pin.GetInstances() {
		if plat == "" {
			return fmt.Errorf("%s has empty platform key", label)
		}
		if err := validateSHA256InstanceID(iid); err != nil {
			return fmt.Errorf("%s instance for %q: %w", label, plat, err)
		}
	}
	return nil
}

func validatePin(label string, pin *vpython.CIPDPin) error {
	if err := cipdcommon.ValidateInstanceTag(pin.GetTag()); err != nil {
		return fmt.Errorf("%s tag: %w", label, err)
	}
	if err := validateSHA256InstanceID(pin.GetInstance()); err != nil {
		return fmt.Errorf("%s instance: %w", label, err)
	}
	return nil
}

func validateSHA256InstanceID(iid string) error {
	if err := cipdcommon.ValidateInstanceID(iid, cipdcommon.KnownHash); err != nil {
		return err
	}
	if algo := cipdcommon.InstanceIDToObjectRef(iid).GetHashAlgo(); algo != caspb.HashAlgo_SHA256 {
		return fmt.Errorf("instance ID %q uses %s; SHA256 is required", iid, algo)
	}
	return nil
}

func validateCPythonTag(label, trackVer, tag string) error {
	val, ok := strings.CutPrefix(tag, "version:")
	if !ok {
		return fmt.Errorf("%s tag %q must start with \"version:\"", label, tag)
	}
	if epoch, rest, hasEpoch := strings.Cut(val, "@"); hasEpoch {
		if epoch == "" {
			return fmt.Errorf("%s tag %q has empty epoch", label, tag)
		}
		for _, r := range epoch {
			if r < '0' || r > '9' {
				return fmt.Errorf("%s tag %q has non-numeric epoch %q", label, tag, epoch)
			}
		}
		val = rest
	}
	if val != trackVer && !strings.HasPrefix(val, trackVer+".") {
		return fmt.Errorf("%s tag %q does not match track %q", label, tag, trackVer)
	}
	return nil
}
