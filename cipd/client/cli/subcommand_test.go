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

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/cipd/common"
	"go.chromium.org/luci/cipd/common/cipderr"
)

func TestDoneWithBarePins(t *testing.T) {
	t.Parallel()

	t.Run("Success writes flat pin slice JSON and exits 0", func(t *testing.T) {
		t.Parallel()
		outPath := filepath.Join(t.TempDir(), "out.json")
		c := &cipdSubcommand{jsonOutput: outPath}

		pin := common.Pin{PackageName: "a/b", InstanceID: "deadbeef"}
		code := c.doneWithBarePins([]pinInfo{{Pkg: "a/b", Pin: &pin}}, nil)
		assert.That(t, code, should.Equal(0))

		raw, err := os.ReadFile(outPath)
		assert.NoErr(t, err)
		var decoded struct {
			Error  string    `json:"error"`
			Result []pinInfo `json:"result"`
		}
		assert.NoErr(t, json.Unmarshal(raw, &decoded))
		assert.That(t, decoded.Error, should.Equal(""))
		assert.That(t, len(decoded.Result), should.Equal(1))
		assert.That(t, decoded.Result[0].Pkg, should.Equal("a/b"))
		assert.That(t, decoded.Result[0].Pin, should.Match(&pin))
		assert.That(t, decoded.Result[0].Error, should.Equal(""))
	})

	t.Run("Per-pin error exits 1 and hoists error into JSON", func(t *testing.T) {
		t.Parallel()
		outPath := filepath.Join(t.TempDir(), "out.json")
		c := &cipdSubcommand{jsonOutput: outPath}

		pinErr := cipderr.Auth.Apply(errors.New("permission denied"))
		pins := []pinInfo{
			{
				Pkg:       "a/b",
				Error:     pinErr.Error(),
				ErrorCode: cipderr.ToCode(pinErr),
				err:       pinErr,
			},
		}
		code := c.doneWithBarePins(pins, nil)
		assert.That(t, code, should.Equal(1))

		raw, err := os.ReadFile(outPath)
		assert.NoErr(t, err)
		var decoded struct {
			Error     string       `json:"error"`
			ErrorCode cipderr.Code `json:"error_code"`
			Result    []pinInfo    `json:"result"`
		}
		assert.NoErr(t, json.Unmarshal(raw, &decoded))
		assert.That(t, decoded.Error, should.ContainSubstring("permission denied"))
		assert.That(t, decoded.ErrorCode, should.Equal(cipderr.Auth))
		assert.That(t, len(decoded.Result), should.Equal(1))
		assert.That(t, decoded.Result[0].Pkg, should.Equal("a/b"))
		assert.That(t, decoded.Result[0].Error, should.Equal("permission denied"))
	})

	t.Run("Overall error exits 1 without result", func(t *testing.T) {
		t.Parallel()
		outPath := filepath.Join(t.TempDir(), "out.json")
		c := &cipdSubcommand{jsonOutput: outPath}

		code := c.doneWithBarePins(nil, cipderr.InvalidVersion.Apply(errors.New("not found")))
		assert.That(t, code, should.Equal(1))

		raw, err := os.ReadFile(outPath)
		assert.NoErr(t, err)
		var decoded map[string]any
		assert.NoErr(t, json.Unmarshal(raw, &decoded))
		assert.Loosely(t, decoded["error"], should.Equal("not found"))
		_, hasResult := decoded["result"]
		assert.That(t, hasResult, should.BeFalse)
	})
}
