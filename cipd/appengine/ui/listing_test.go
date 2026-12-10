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
	"html"
	"net/http"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/cipd/appengine/ui/uitest"
)

func TestListingPage(t *testing.T) {
	t.Parallel()

	env := uitest.MustNew(t)

	t.Run("Redacted RegisteredTs, hidden realm without diagnoseACL, and denied ListRefs", func(t *testing.T) {
		t.Parallel()

		iid := env.InstanceID("chromium/ci/builder", "2")
		rec := env.GetAs(t, "redacted@example.com", "/p/chromium/ci/builder")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := html.UnescapeString(rec.Body.String())
		assert.That(t, body, should.ContainSubstring("/p/chromium/ci/builder/+/"+iid))
		assert.That(t, body, should.ContainSubstring("Hidden (missing cipd.packages.readInstanceInfo permission)"))
		assert.That(t, body, should.ContainSubstring("Hidden (missing cipd.packages.listRefs permission)"))
		assert.That(t, body, should.NotContainSubstring("Owning project"))
		assert.That(t, body, should.NotContainSubstring("<b>Realm</b>"))
		assert.That(t, body, should.NotContainSubstring("(inactive)"))
		assert.That(t, body, should.NotContainSubstring("<b>Legacy roles</b>"))
		assert.That(t, body, should.NotContainSubstring("Your legacy roles"))
		assert.That(t, body, should.NotContainSubstring("years"))
	})

	t.Run("ListInstances with readInstanceInfo and denied ListRefs shows ages and hides refs", func(t *testing.T) {
		t.Parallel()

		iid := env.InstanceID("chromium/ci/builder", "2")
		rec := env.GetAs(t, "instances-only@example.com", "/p/chromium/ci/builder")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := html.UnescapeString(rec.Body.String())
		assert.That(t, body, should.ContainSubstring("/p/chromium/ci/builder/+/"+iid))
		assert.That(t, body, should.ContainSubstring("2 hours"))
		assert.That(t, body, should.NotContainSubstring("Hidden (missing cipd.packages.readInstanceInfo permission)"))
		assert.That(t, body, should.ContainSubstring("Hidden (missing cipd.packages.listRefs permission)"))
	})

	t.Run("ListRefs permitted while ListInstances denied still displays package and refs", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "refs-only@example.com", "/p/chromium/refs_only_pkg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := html.UnescapeString(rec.Body.String())
		assert.That(t, body, should.NotContainSubstring("No such package or prefix"))
		assert.That(t, body, should.ContainSubstring("/p/chromium/sibling_pkg"))
		assert.That(t, body, should.ContainSubstring("Hidden (missing cipd.packages.listInstances permission)"))
		assert.That(t, body, should.ContainSubstring("/p/chromium/refs_only_pkg/+/latest"))
		assert.That(t, body, should.ContainSubstring("by bot@example.com"))
	})

	t.Run("ListRefs permitted on package with zero refs still renders package section", func(t *testing.T) {
		t.Parallel()

		tmpDir := t.TempDir()
		writeFixtureFile(t, tmpDir, "prefixes.cfg", `
prefix {
  path: "proj"
  owning_luci_project: "proj"
  enable_legacy_acl_fallback: false
}
`)
		writeFixtureFile(t, tmpDir, "projects/proj/realms.cfg", `
custom_roles {
  name: "customRole/cipd.refsOnly"
  permissions: "cipd.packages.listRefs"
}
realms {
  name: "@root"
  bindings {
    role: "customRole/cipd.refsOnly"
    principals: "user:refs-only@example.com"
  }
}
`)
		writeFixtureFile(t, tmpDir, "packages/proj/empty_refs_pkg/.instances/1/file.txt", "hello")

		customEnv, err := uitest.New(t.Context(), &uitest.Options{
			DataDir: tmpDir,
			Now:     uitest.DefaultTestTime,
		})
		assert.NoErr(t, err)

		rec := customEnv.GetAs(t, "refs-only@example.com", "/p/proj/empty_refs_pkg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := html.UnescapeString(rec.Body.String())
		assert.That(t, body, should.NotContainSubstring("No such package or prefix"))
		assert.That(t, body, should.ContainSubstring("<h4 class=\"mb-3\">Instances</h4>"))
		assert.That(t, body, should.ContainSubstring("Hidden (missing cipd.packages.listInstances permission)"))
		assert.That(t, body, should.ContainSubstring("Refs"))
		assert.That(t, body, should.ContainSubstring("<p>None</p>"))
	})

	t.Run("Package with neither ListInstances nor ListRefs shows missing without leaking package", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "nobody@example.com", "/p/chromium/ci/builder")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("No such package or prefix"))
		assert.That(t, body, should.NotContainSubstring("<h4 class=\"mb-3\">Instances</h4>"))
	})

	t.Run("Pure prefix with denied ListInstances and ListRefs does not render package section", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "refs-only@example.com", "/p/chromium/restricted")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("/p/chromium/restricted/visible_sub"))
		assert.That(t, body, should.NotContainSubstring("<h4 class=\"mb-3\">Instances</h4>"))
	})
}
