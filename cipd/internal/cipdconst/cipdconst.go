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

// Package cipdconst defines shared CIPD service directory and manifest format
// constants with zero dependencies.
package cipdconst

const (
	// SiteServiceDir is the name of the directory inside an installation root
	// reserved for CIPD state.
	SiteServiceDir = ".cipd"

	// PackageServiceDir is the name of the directory inside a package zip
	// archive reserved for CIPD metadata.
	PackageServiceDir = ".cipdpkg"

	// ManifestName is the full path of the manifest file inside a package.
	ManifestName = PackageServiceDir + "/manifest.json"

	// ManifestFormatVersion is the current manifest format version written to
	// package manifests.
	ManifestFormatVersion = "1.1"
)
