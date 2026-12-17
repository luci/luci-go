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

//go:build linux

package main

import (
	"context"
	"os"
	"os/user"
	"path/filepath"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestLinuxStrategyChownFile(t *testing.T) {
	t.Parallel()

	u, err := user.Current()
	assert.Loosely(t, err, should.BeNil)

	ctx := context.Background()
	strat := &LinuxStrategy{}

	t.Run("chownFile operates on open directory descriptor", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		root, err := os.OpenRoot(base)
		assert.Loosely(t, err, should.BeNil)
		defer root.Close()

		dirFile, err := root.Open(".")
		assert.Loosely(t, err, should.BeNil)
		defer dirFile.Close()

		assert.Loosely(t, strat.chownFile(ctx, dirFile, base, u.Username), should.BeNil)
	})

	t.Run("chownFile operates on open descriptor after unlink", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		filePath := filepath.Join(base, "swarming_bot.zip")
		f, err := os.OpenFile(filePath, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0644)
		assert.Loosely(t, err, should.BeNil)
		defer f.Close()

		// Unlink the path; descriptor-based f.Chown must still succeed.
		assert.Loosely(t, os.Remove(filePath), should.BeNil)
		assert.Loosely(t, strat.chownFile(ctx, f, filePath, u.Username), should.BeNil)
	})
}
