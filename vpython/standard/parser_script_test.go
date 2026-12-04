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
	"os"
	"path/filepath"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestPEP723ParserAndScanners(t *testing.T) {
	t.Parallel()

	t.Run("Successfully parses valid script inline metadata", func(t *testing.T) {
		scriptContent := `#!/usr/bin/env vpython3
# /// script
# requires-python = ">=3.11"
# dependencies = [
#     "requests>=2.31.0",
#     "numpy>=1.24.0",
# ]
# ///

import requests
import numpy as np
print("Running standalone script!")
`
		spec, err := ParseScriptMetadataContent([]byte(scriptContent))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, spec, should.NotBeNil)
		assert.Loosely(t, spec.RequiresPython, should.Equal(">=3.11"))
		assert.Loosely(t, spec.Dependencies, should.Match([]string{
			"requests>=2.31.0",
			"numpy>=1.24.0",
		}))
	})

	t.Run("Returns error when a non-comment line is found inside the metadata block", func(t *testing.T) {
		brokenScript := `
# /// script
# requires-python = ">=3.11"
this-line-is-not-commented-out = true
# dependencies = ["requests"]
# ///
`
		_, err := ParseScriptMetadataContent([]byte(brokenScript))
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring("non-comment line inside metadata block"))
	})

	t.Run("Returns error when closing sentinel is missing (unterminated block)", func(t *testing.T) {
		unterminatedScript := `
# /// script
# requires-python = ">=3.11"
# dependencies = ["requests"]
`
		_, err := ParseScriptMetadataContent([]byte(unterminatedScript))
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring("unterminated PEP 723 script metadata block (missing closing # /// sentinel)"))
	})

	t.Run("Silently ignores scripts missing a PEP 723 metadata block", func(t *testing.T) {
		plainScript := `
import os
print("No inline metadata here!")
`
		spec, err := ParseScriptMetadataContent([]byte(plainScript))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, spec, should.BeNil)
	})

	t.Run("Silently ignores empty blocks", func(t *testing.T) {
		emptyBlockScript := `
# /// script
# ///
`
		spec, err := ParseScriptMetadataContent([]byte(emptyBlockScript))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, spec, should.BeNil)
	})

	t.Run("Successfully loads and parses from a physical disk script file path", func(t *testing.T) {
		tmpPath := filepath.Join(t.TempDir(), "script_test.py")
		content := `
# /// script
# requires-python = ">=3.11"
# dependencies = ["requests"]
# ///
`
		err := os.WriteFile(tmpPath, []byte(content), 0644)
		assert.Loosely(t, err, should.BeNil)

		spec, err := ParseScriptMetadata(tmpPath)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, spec, should.NotBeNil)
		assert.Loosely(t, spec.RequiresPython, should.Equal(">=3.11"))
		assert.Loosely(t, spec.Dependencies, should.Match([]string{"requests"}))
	})

	t.Run("Returns error when the physical file does not exist", func(t *testing.T) {
		nonExistentPath := filepath.Join(t.TempDir(), "non_existent_script_file_path_xyz.py")
		_, err := ParseScriptMetadata(nonExistentPath)
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring("failed to open script file at"))
	})

	t.Run("Returns error when standard field has a valid TOML syntax but invalid schema types", func(t *testing.T) {
		typeMismatchScript := `
# /// script
# requires-python = ">=3.11"
# dependencies = "should-be-a-list-but-is-a-string"
# ///
`
		_, err := ParseScriptMetadataContent([]byte(typeMismatchScript))
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring("failed to decode PEP 723 TOML schema"))
	})

	t.Run("Returns error when scanner read fails", func(t *testing.T) {
		_, err := parseScriptMetadataReader(errReader{err: os.ErrPermission})
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring("error scanning script content"))
	})

	t.Run("Silently ignores blocks with unparsed metadata fields only", func(t *testing.T) {
		unparsedScript := `
# /// script
# my-custom-field = "hello"
# [some-other-table]
# foo = "bar"
# ///
`
		spec, err := ParseScriptMetadataContent([]byte(unparsedScript))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, spec, should.BeNil) // Silently skipped!
	})

	t.Run("Preserves significant trailing whitespace inside block lines", func(t *testing.T) {
		scriptWithTrailing := `
# /// script
# dependencies = [
#     "requests; sys_platform == 'win32'  ",
# ]
# ///
`
		spec, err := ParseScriptMetadataContent([]byte(scriptWithTrailing))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, spec, should.NotBeNil)
		assert.Loosely(t, spec.Dependencies, should.Match([]string{
			"requests; sys_platform == 'win32'  ",
		}))
	})

	t.Run("Returns error when a metadata block is placed after executable Python code statements", func(t *testing.T) {
		misplacedScript := `#!/usr/bin/env vpython3
import sys
print("Code before sentinel!")

# /// script
# dependencies = ["requests"]
# ///
`
		_, err := ParseScriptMetadataContent([]byte(misplacedScript))
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring("block must be placed before any executable code or docstring statements"))
	})

	t.Run("Returns error when a metadata block is placed after module-level docstrings", func(t *testing.T) {
		docstringScript := `"""Module-level docstring statement."""
# /// script
# requires-python = ">=3.11"
# ///
`
		_, err := ParseScriptMetadataContent([]byte(docstringScript))
		assert.Loosely(t, err, should.NotBeNil)
		assert.Loosely(t, err.Error(), should.ContainSubstring("block must be placed before any executable code or docstring statements"))
	})
}

type errReader struct {
	err error
}

func (r errReader) Read(p []byte) (int, error) {
	return 0, r.err
}
