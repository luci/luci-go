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

//go:build unix

package recipespy

import (
	"path/filepath"
	"syscall"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
)

func TestBundleRejectsFIFO(t *testing.T) {
	t.Parallel()
	repoDir := setupExampleRepo(t)
	fifoPath := filepath.Join(repoDir, "recipes", "recipes", "hang.py")
	assert.NoErr(t, syscall.Mkfifo(fifoPath, 0644))

	err := Bundle(t.Context(), repoDir, t.TempDir(), nil)
	assert.ErrIsLike(t, err, "non-regular file")
}
