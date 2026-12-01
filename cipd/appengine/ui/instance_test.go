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

package ui_test

import (
	"net/http"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/cipd/appengine/ui/uitest"
)

func TestInstancePage(t *testing.T) {
	t.Parallel()

	env := uitest.MustNew(t)
	iid := env.InstanceID("chromium/ci/builder", "2")

	t.Run("Direct Instance ID skips ResolveVersion", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "no-resolve@example.com", "/p/chromium/ci/builder/+/"+iid)
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("uploader@example.com"))
		assert.That(t, body, should.ContainSubstring("/cas/"+iid+"/ci-builder.zip"))
		assert.That(t, body, should.ContainSubstring("git_repo"))
		assert.That(t, body, should.ContainSubstring("https://chromium.googlesource.com/src"))
		assert.That(t, body, should.ContainSubstring("git_revision:2222222"))
		assert.That(t, body, should.ContainSubstring("by bot@example.com"))
		assert.That(t, body, should.NotContainSubstring("<b>Version</b>"))
	})

	t.Run("Ref version calls ResolveVersion and renders Version row", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "diagnose@example.com", "/p/chromium/ci/builder/+/latest")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("<b>Version</b>"))
		assert.That(t, body, should.ContainSubstring(">latest<"))
		assert.That(t, body, should.ContainSubstring(iid))
	})

	t.Run("Tag version without resolveVersion returns HTTP 403", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "no-resolve@example.com", "/p/chromium/ci/builder/+/git_revision:2222222")
		assert.That(t, rec.Code, should.Equal(http.StatusForbidden))
		assert.That(t, rec.Body.String(), should.ContainSubstring("cipd.packages.resolveVersion"))
	})

	t.Run("Partial permissions render omitted notices for Info, Metadata, Refs, and Tags", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "redacted@example.com", "/p/chromium/ci/builder/+/"+iid)
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("Hidden (missing cipd.packages.readInstanceInfo permission)"))
		assert.That(t, body, should.ContainSubstring("Hidden (missing cipd.packages.readInstanceMetadata permission)"))
		assert.That(t, body, should.ContainSubstring("Hidden (missing cipd.packages.listRefs permission)"))
		assert.That(t, body, should.ContainSubstring("Hidden (missing cipd.packages.readInstanceTags permission)"))
		assert.That(t, body, should.NotContainSubstring("years"))
		assert.That(t, body, should.NotContainSubstring("uploader@example.com"))
		assert.That(t, body, should.NotContainSubstring("git_repo"))
		assert.That(t, body, should.NotContainSubstring("git_revision:2222222"))
		assert.That(t, body, should.NotContainSubstring("by bot@example.com"))
	})

	t.Run("Missing readInstanceData returns HTTP 403 and does not mint signed URL", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "instances-only@example.com", "/p/chromium/ci/builder/+/"+iid)
		assert.That(t, rec.Code, should.Equal(http.StatusForbidden))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("cipd.packages.readInstanceData"))
		assert.That(t, body, should.NotContainSubstring("/cas/"))
	})
}
