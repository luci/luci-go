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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/cipd/appengine/ui/uitest"
)

func TestPrefixMetadataPanel(t *testing.T) {
	t.Parallel()

	env := uitest.MustNew(t)

	t.Run("Realms-only prefix with diagnoseACL and hyphenated subrealm", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "diagnose@example.com", "/p/chromium/refs_only_pkg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("Owning project"))
		assert.That(t, body, should.ContainSubstring(`href="/_config/config_set/projects/chromium"`))
		assert.That(t, body, should.ContainSubstring("chromium"))
		assert.That(t, body, should.ContainSubstring("Realm"))
		assert.That(t, body, should.ContainSubstring(`href="/_config/config_set/projects/chromium?path=realms.cfg#:~:text=name%3A%20%22-,refs%2Donly,-%22"`))
		assert.That(t, body, should.ContainSubstring("chromium:refs-only"))
		assert.That(t, body, should.ContainSubstring("Disabled"))
		// 5 group chips in GlobalACLs order: ACL Viewer (2/2 -> green),
		// Reader (8/8 -> green), Cleaner/Package Deleter/Writer (0 -> grey).
		diagIdx := strings.Index(body, `data-bs-target="#perm-group-acl-viewer"`)
		readerIdx := strings.Index(body, `data-bs-target="#perm-group-reader"`)
		cleanerIdx := strings.Index(body, `data-bs-target="#perm-group-cleaner"`)
		deleterIdx := strings.Index(body, `data-bs-target="#perm-group-package-deleter"`)
		writerIdx := strings.Index(body, `data-bs-target="#perm-group-writer"`)
		assert.That(t, diagIdx, should.BeGreaterThan(0))
		assert.That(t, readerIdx, should.BeGreaterThan(diagIdx))
		assert.That(t, cleanerIdx, should.BeGreaterThan(readerIdx))
		assert.That(t, deleterIdx, should.BeGreaterThan(cleanerIdx))
		assert.That(t, writerIdx, should.BeGreaterThan(deleterIdx))
		assert.That(t, strings.Count(body, `perm-chip btn-success`), should.Equal(2))
		assert.That(t, strings.Count(body, `perm-chip btn-secondary`), should.Equal(3))
		assert.That(t, body, should.ContainSubstring(`ACL Viewer <span class="perm-chip-count ms-1">2/2</span>`))
		assert.That(t, body, should.ContainSubstring(`Reader <span class="perm-chip-count ms-1">8/8</span>`))
		assert.That(t, body, should.ContainSubstring(`Writer <span class="perm-chip-count ms-1">0/4</span>`))
		// Full permission names with tooltip descriptions.
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.diagnoseACL</code>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.listInstances</code>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.listRefs</code>`))
		assert.That(t, body, should.ContainSubstring(`data-bs-toggle="tooltip" title="List package instances`))
		assert.That(t, body, should.NotContainSubstring("Your legacy roles"))
		assert.That(t, body, should.NotContainSubstring("<h6 class=\"mb-2\"><b>Legacy ACLs</b></h6>"))
	})

	t.Run("Partial group permissions render blue chips", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "instances-only@example.com", "/p/chromium/ci")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		// ACL Viewer has 1/2 (diagnoseACL) and Reader has 2/8 (listInstances, readInstanceInfo).
		assert.That(t, strings.Count(body, `perm-chip btn-primary`), should.Equal(2))
		assert.That(t, strings.Count(body, `perm-chip btn-secondary`), should.Equal(3))
		assert.That(t, strings.Count(body, `perm-chip btn-success`), should.Equal(0))
		assert.That(t, body, should.ContainSubstring(`ACL Viewer <span class="perm-chip-count ms-1">1/2</span>`))
		assert.That(t, body, should.ContainSubstring(`Reader <span class="perm-chip-count ms-1">2/8</span>`))
	})

	t.Run("Dev auth service links realms to realms-dev.cfg", func(t *testing.T) {
		t.Parallel()

		devEnv, err := uitest.New(t.Context(), &uitest.Options{
			Now:            uitest.DefaultTestTime,
			AuthServiceURL: "https://chrome-infra-auth-dev.appspot.com",
		})
		assert.NoErr(t, err)

		rec := devEnv.GetAs(t, "diagnose@example.com", "/p/chromium/refs_only_pkg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring(`href="/_config/config_set/projects/chromium?path=realms-dev.cfg#:~:text=name%3A%20%22-,refs%2Donly,-%22"`))
	})

	t.Run("Realms-only unowned prefix without permissions", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "nobody@example.com", "/p/unowned/pkg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.NotContainSubstring("Owning project"))
		assert.That(t, body, should.NotContainSubstring("<b>Realm</b>"))
		assert.That(t, body, should.NotContainSubstring("Disabled"))
		assert.That(t, body, should.NotContainSubstring("Your legacy roles"))
		assert.That(t, body, should.NotContainSubstring("<h6 class=\"mb-2\"><b>Legacy ACLs</b></h6>"))
		assert.That(t, body, should.ContainSubstring("Your permissions"))
		assert.That(t, strings.Count(body, `perm-chip btn-secondary`), should.Equal(5))
		assert.That(t, body, should.NotContainSubstring(`perm-chip btn-success`))
		assert.That(t, body, should.NotContainSubstring(`perm-chip btn-primary`))
	})

	t.Run("Realms-only unowned prefix with diagnoseACL", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "prefixes-viewer@example.com", "/p/unowned/pkg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("Owning project"))
		assert.That(t, body, should.ContainSubstring("<i>none</i>"))
		assert.That(t, body, should.ContainSubstring("Disabled"))
		assert.That(t, body, should.NotContainSubstring("<b>Realm</b>"))
		assert.That(t, body, should.ContainSubstring("Your permissions"))
		assert.That(t, body, should.ContainSubstring(`perm-chip btn-success`))
		assert.That(t, body, should.ContainSubstring(`ACL Viewer <span class="perm-chip-count ms-1">2/2</span>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.diagnoseACL</code>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.readLegacyRoles</code>`))
		assert.That(t, body, should.NotContainSubstring("Your legacy roles"))
		assert.That(t, body, should.NotContainSubstring("<h6 class=\"mb-2\"><b>Legacy ACLs</b></h6>"))
	})

	t.Run("Unowned legacy-enabled root prefix with diagnoseACL shows Owning project none", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "prefixes-viewer@example.com", "/")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("Owning project"))
		assert.That(t, body, should.ContainSubstring("<i>none</i>"))
		assert.That(t, body, should.NotContainSubstring("<b>Realm</b>"))
		assert.That(t, body, should.NotContainSubstring("Disabled"))
		assert.That(t, body, should.ContainSubstring("<b>Legacy ACLs</b>"))
		assert.That(t, body, should.ContainSubstring("administrators"))
	})

	t.Run("Global admin on realms-only prefix shows global permissions without legacy ACLs", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "admin@example.com", "/p/chromium/refs_only_pkg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("Owning project"))
		assert.That(t, body, should.ContainSubstring("chromium:refs-only"))
		assert.That(t, body, should.ContainSubstring("Disabled"))
		assert.That(t, strings.Count(body, `perm-chip btn-success`), should.Equal(5))
		assert.That(t, strings.Count(body, `perm-chip btn-secondary`), should.Equal(0))
		assert.That(t, body, should.ContainSubstring(`Package Deleter <span class="perm-chip-count ms-1">1/1</span>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.delete</code>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.listInstances</code>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.writeInstance</code>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.hide</code>`))
		assert.That(t, body, should.NotContainSubstring("<h6 class=\"mb-2\"><b>Legacy ACLs</b></h6>"))
		assert.That(t, body, should.NotContainSubstring("Your legacy roles"))
	})

	t.Run("Hybrid prefix with full legacy ACL visibility and missing group check", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "legacy-viewer@example.com", "/p/infra/tools/cipd")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.NotContainSubstring("No such package or prefix"))
		assert.That(t, body, should.ContainSubstring("Owning project"))
		assert.That(t, body, should.ContainSubstring("infra"))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.readLegacyRoles</code>`))
		assert.That(t, body, should.ContainSubstring("<b>Legacy ACLs</b>"))

		knownIdx := strings.Index(body, "https://auth.example.com/auth/groups/known-grp")
		adminIdx := strings.Index(body, "https://auth.example.com/auth/groups/administrators")
		missingIdx := strings.Index(body, "https://auth.example.com/auth/groups/missing-grp")
		allIdx := strings.Index(body, "https://auth.example.com/auth/groups/all")
		readerIdx := strings.Index(body, "legacy-reader@example.com")

		assert.That(t, knownIdx, should.BeGreaterThan(0))
		assert.That(t, adminIdx, should.BeGreaterThan(knownIdx))
		assert.That(t, missingIdx, should.BeGreaterThan(adminIdx))
		assert.That(t, allIdx, should.BeGreaterThan(missingIdx))
		assert.That(t, readerIdx, should.BeGreaterThan(allIdx))

		// Only missing-grp should carry the "No such group" warning icon.
		assert.That(t, strings.Count(body, "No such group"), should.Equal(1))
		assert.That(t, body[missingIdx:allIdx], should.ContainSubstring("No such group"))
	})

	t.Run("Hybrid prefix without readLegacyRoles shows caller roles and permission hint", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "legacy-reader@example.com", "/p/infra/tools/cipd")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("infra"))
		assert.That(t, body, should.ContainSubstring(`Reader <span class="perm-chip-count ms-1">8/8</span>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.listInstances</code>`))
		assert.That(t, body, should.ContainSubstring("Your legacy roles"))
		assert.That(t, body, should.ContainSubstring("<li>Reader</li>"))
		assert.That(t, body, should.ContainSubstring("cipd.packages.readLegacyRoles"))
		assert.That(t, body, should.NotContainSubstring("To view all ACLs you must be an owner."))
	})

	t.Run("Hybrid prefix with realm diagnoseACL and no legacy roles shows None", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "nobody@example.com", "/p/public/sdk")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("Owning project"))
		assert.That(t, body, should.ContainSubstring("public:@root"))
		assert.That(t, body, should.ContainSubstring("Your legacy roles"))
		assert.That(t, body, should.ContainSubstring("<p>None</p>"))
	})

	t.Run("Anonymous caller sees public permissions plus login prompt", func(t *testing.T) {
		t.Parallel()

		rec := env.Get(t, "/p/public/sdk")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("public"))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.listInstances</code>`))
		assert.That(t, body, should.ContainSubstring(">login</a> to view more."))
		assert.That(t, body, should.NotContainSubstring("Your legacy roles"))
	})

	t.Run("Anonymous caller with no permissions hides Your permissions heading", func(t *testing.T) {
		t.Parallel()

		rec := env.Get(t, "/p/unowned/pkg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.NotContainSubstring("Your permissions"))
		assert.That(t, body, should.NotContainSubstring("Owning project"))
		assert.That(t, body, should.ContainSubstring(">login</a> to view more."))
	})

	t.Run("ReadLegacyRoles without diagnoseACL on realms-only prefix does not render disabled legacy ACLs", func(t *testing.T) {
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
  name: "customRole/cipd.onlyLegacyRoles"
  permissions: "cipd.packages.readLegacyRoles"
}
realms {
  name: "@root"
  bindings {
    role: "customRole/cipd.onlyLegacyRoles"
    principals: "user:legacy-only@example.com"
  }
}
`)
		writeFixtureFile(t, tmpDir, "packages/proj/.metadata.json", `{"READER": ["user:stale-reader@example.com"]}`)

		customEnv, err := uitest.New(t.Context(), &uitest.Options{
			DataDir: tmpDir,
			Now:     uitest.DefaultTestTime,
		})
		assert.NoErr(t, err)

		rec := customEnv.GetAs(t, "legacy-only@example.com", "/p/proj")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring(`ACL Viewer <span class="perm-chip-count ms-1">1/2</span>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.readLegacyRoles</code>`))
		assert.That(t, body, should.NotContainSubstring("Owning project"))
		assert.That(t, body, should.NotContainSubstring("<b>Legacy ACLs</b>"))
		assert.That(t, body, should.NotContainSubstring("stale-reader@example.com"))
	})
}

func writeFixtureFile(t testing.TB, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, rel)
	assert.NoErr(t, os.MkdirAll(filepath.Dir(full), 0o755))
	assert.NoErr(t, os.WriteFile(full, []byte(content), 0o644))
}
