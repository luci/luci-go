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
		assert.That(t, body, should.NotContainSubstring("<b>Legacy ACLs</b>"))
		assert.That(t, body, should.NotContainSubstring("<td>Disabled</td>"))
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
		assert.That(t, strings.Count(body, `perm-chip btn-success success`), should.Equal(2))
		assert.That(t, strings.Count(body, `perm-chip btn-secondary secondary`), should.Equal(3))
		assert.That(t, strings.Count(body, `class="perm-chip-chevron"`), should.Equal(5))
		assert.That(t, strings.Count(body, `perm-card success`), should.Equal(2))
		assert.That(t, strings.Count(body, `perm-card secondary`), should.Equal(3))
		assert.That(t, strings.Count(body, `class="btn-close perm-card-close"`), should.Equal(5))
		assert.That(t, body, should.ContainSubstring(`ACL Viewer <span class="perm-chip-count">2/2</span>`))
		assert.That(t, body, should.ContainSubstring(`Reader <span class="perm-chip-count">8/8</span>`))
		assert.That(t, body, should.ContainSubstring(`Writer <span class="perm-chip-count">0/4</span>`))
		// Full permission names with tooltip descriptions.
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.diagnoseACL</code>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.listInstances</code>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.listRefs</code>`))
		assert.That(t, body, should.ContainSubstring(`via realm <a href="/_config/config_set/projects/chromium?path=realms.cfg#:~:text=name%3A%20%22-,refs%2Donly,-%22" target="_blank"><code class="text-reset">chromium:refs-only</code></a>`))
		assert.That(t, body, should.ContainSubstring(`data-bs-toggle="tooltip" title="List package instances`))
		assert.That(t, body, should.NotContainSubstring("Your legacy roles"))
		assert.That(t, body, should.NotContainSubstring(`data-bs-target="#perm-group-legacy"`))
		assert.That(t, body, should.ContainSubstring(`<h6 class="mb-2"><b>Legacy roles</b> <span class="text-muted fw-normal help-tip" data-bs-toggle="tooltip" title="Legacy roles are disabled for this prefix, but may still apply to nested prefixes where legacy fallback is enabled.">(inactive)</span></h6>`))
		assert.That(t, body, should.ContainSubstring(`<table class="table table-striped table-sm opacity-75">`))
		assert.That(t, body, should.ContainSubstring("administrators"))
	})

	t.Run("Partial group permissions render blue chips", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "instances-only@example.com", "/p/chromium/ci")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		// ACL Viewer has 1/2 (diagnoseACL) and Reader has 2/8 (listInstances, readInstanceInfo).
		assert.That(t, strings.Count(body, `perm-chip btn-primary primary`), should.Equal(2))
		assert.That(t, strings.Count(body, `perm-chip btn-secondary secondary`), should.Equal(3))
		assert.That(t, strings.Count(body, `perm-chip btn-success`), should.Equal(0))
		assert.That(t, strings.Count(body, `perm-card primary`), should.Equal(2))
		assert.That(t, body, should.ContainSubstring(`ACL Viewer <span class="perm-chip-count">1/2</span>`))
		assert.That(t, body, should.ContainSubstring(`Reader <span class="perm-chip-count">2/8</span>`))
		assert.That(t, body, should.NotContainSubstring(`<h6 class="mb-2"><b>Legacy roles</b>`))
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
		assert.That(t, body, should.ContainSubstring(`via realm <a href="/_config/config_set/projects/chromium?path=realms-dev.cfg#:~:text=name%3A%20%22-,refs%2Donly,-%22" target="_blank"><code class="text-reset">chromium:refs-only</code></a>`))

		// Global group grants in -dev link to the dev auth service.
		adminRec := devEnv.GetAs(t, "admin@example.com", "/p/chromium/refs_only_pkg")
		assert.That(t, adminRec.Code, should.Equal(http.StatusOK))
		adminBody := adminRec.Body.String()
		assert.That(t, adminBody, should.ContainSubstring(`via group <a href="https://chrome-infra-auth-dev.appspot.com/auth/groups/administrators" target="_blank"><code class="text-reset">administrators</code></a>`))
		assert.That(t, adminBody, should.NotContainSubstring(`(chrome-infra-auth-dev.appspot.com)`))
	})

	t.Run("Realms-only unowned prefix without permissions", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "nobody@example.com", "/p/unowned/pkg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.NotContainSubstring("Owning project"))
		assert.That(t, body, should.NotContainSubstring("<b>Realm</b>"))
		assert.That(t, body, should.NotContainSubstring("(inactive)"))
		assert.That(t, body, should.NotContainSubstring("Your legacy roles"))
		assert.That(t, body, should.NotContainSubstring("<b>Legacy roles</b>"))
		assert.That(t, body, should.ContainSubstring("Your permissions"))
		assert.That(t, body, should.ContainSubstring("<p>None</p>"))
		assert.That(t, body, should.NotContainSubstring(`data-bs-target="#perm-group-`))
	})

	t.Run("Caller without diagnoseACL sees only granted groups and permissions", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "redacted@example.com", "/p/chromium/ci")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("Your permissions"))
		assert.That(t, body, should.ContainSubstring(`data-bs-target="#perm-group-reader"`))
		assert.That(t, body, should.ContainSubstring(`Reader <span class="perm-chip-count">2/8</span>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.listInstances</code>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.readInstanceData</code>`))
		// Ungranted groups and ungranted permissions within Reader are hidden.
		assert.That(t, body, should.NotContainSubstring(`data-bs-target="#perm-group-acl-viewer"`))
		assert.That(t, body, should.NotContainSubstring(`data-bs-target="#perm-group-writer"`))
		assert.That(t, body, should.NotContainSubstring(`>cipd.packages.listRefs</code>`))
		assert.That(t, body, should.NotContainSubstring(`>cipd.packages.writeInstance</code>`))
		assert.That(t, body, should.NotContainSubstring("via realm "))
	})

	t.Run("Realms-only unowned prefix with diagnoseACL", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "prefixes-viewer@example.com", "/p/unowned/pkg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("Owning project"))
		assert.That(t, body, should.ContainSubstring("<i>none</i>"))
		assert.That(t, body, should.NotContainSubstring("<b>Realm</b>"))
		assert.That(t, body, should.NotContainSubstring("<b>Legacy ACLs</b>"))
		assert.That(t, body, should.ContainSubstring("Your permissions"))
		assert.That(t, body, should.ContainSubstring(`perm-chip btn-success`))
		assert.That(t, body, should.ContainSubstring(`ACL Viewer <span class="perm-chip-count">2/2</span>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.diagnoseACL</code>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.readLegacyRoles</code>`))
		assert.That(t, body, should.NotContainSubstring("Your legacy roles"))
		assert.That(t, body, should.NotContainSubstring(`data-bs-target="#perm-group-legacy"`))
		assert.That(t, body, should.ContainSubstring(`<h6 class="mb-2"><b>Legacy roles</b> <span class="text-muted fw-normal help-tip" data-bs-toggle="tooltip" title="Legacy roles are disabled for this prefix, but may still apply to nested prefixes where legacy fallback is enabled.">(inactive)</span></h6>`))
		assert.That(t, body, should.ContainSubstring(`<table class="table table-striped table-sm opacity-75">`))
		assert.That(t, body, should.ContainSubstring("administrators"))
	})

	t.Run("Unowned legacy-enabled root prefix with diagnoseACL shows Owning project none", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "prefixes-viewer@example.com", "/")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("Owning project"))
		assert.That(t, body, should.ContainSubstring("<i>none</i>"))
		assert.That(t, body, should.NotContainSubstring("<b>Realm</b>"))
		assert.That(t, body, should.NotContainSubstring("(inactive)"))
		assert.That(t, body, should.ContainSubstring(`<h6 class="mb-2"><b>Legacy roles</b></h6>`))
		assert.That(t, body, should.ContainSubstring("administrators"))
	})

	t.Run("Global admin on realms-only prefix shows inactive legacy roles without legacy role chip", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "admin@example.com", "/p/chromium/refs_only_pkg")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("Owning project"))
		assert.That(t, body, should.ContainSubstring("chromium:refs-only"))
		assert.That(t, body, should.NotContainSubstring("<b>Legacy ACLs</b>"))
		assert.That(t, strings.Count(body, `perm-chip btn-success`), should.Equal(5))
		assert.That(t, strings.Count(body, `perm-chip btn-secondary`), should.Equal(0))
		assert.That(t, body, should.ContainSubstring(`Package Deleter <span class="perm-chip-count">1/1</span>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.delete</code>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.listInstances</code>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.writeInstance</code>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.hide</code>`))
		assert.That(t, body, should.ContainSubstring(`via group <a href="https://auth.example.com/auth/groups/administrators" target="_blank"><code class="text-reset">administrators</code></a>`))
		assert.That(t, body, should.ContainSubstring(`via group <a href="https://auth.example.com/auth/groups/cipd-prefixes-viewers" target="_blank"><code class="text-reset">cipd-prefixes-viewers</code></a>`))
		assert.That(t, body, should.NotContainSubstring(`(auth.example.com)`))
		assert.That(t, body, should.ContainSubstring(`<h6 class="mb-2"><b>Legacy roles</b> <span class="text-muted fw-normal help-tip" data-bs-toggle="tooltip" title="Legacy roles are disabled for this prefix, but may still apply to nested prefixes where legacy fallback is enabled.">(inactive)</span></h6>`))
		assert.That(t, body, should.ContainSubstring(`<table class="table table-striped table-sm opacity-75">`))
		assert.That(t, body, should.NotContainSubstring(`data-bs-target="#perm-group-legacy"`))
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
		assert.That(t, body, should.ContainSubstring(`<h6 class="mb-2"><b>Legacy roles</b></h6>`))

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

	t.Run("Hybrid prefix without readLegacyRoles shows legacy role chip", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "legacy-reader@example.com", "/p/infra/tools/cipd")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("infra"))
		assert.That(t, body, should.ContainSubstring(`Reader <span class="perm-chip-count">8/8</span>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.listInstances</code>`))
		assert.That(t, body, should.ContainSubstring(`via legacy role`))
		assert.That(t, body, should.ContainSubstring(`data-bs-target="#perm-group-legacy"`))
		assert.That(t, body, should.ContainSubstring(`<span>Legacy Reader</span>`))
		assert.That(t, body, should.ContainSubstring(`aria-label="Collapse Legacy Reader"`))
		assert.That(t, body, should.ContainSubstring(`<td>Legacy Reader</td>`))
		assert.That(t, body, should.ContainSubstring(`via <a href="/p/infra"><code class="text-reset">infra</code></a>`))
		assert.That(t, body, should.NotContainSubstring("Your legacy roles"))
		assert.That(t, body, should.NotContainSubstring("Viewing full legacy ACLs requires"))
		assert.That(t, body, should.NotContainSubstring("To view all ACLs you must be an owner."))
	})

	t.Run("Hybrid prefix with realm diagnoseACL and no legacy roles omits legacy role chip", func(t *testing.T) {
		t.Parallel()

		rec := env.GetAs(t, "nobody@example.com", "/p/public/sdk")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring("Owning project"))
		assert.That(t, body, should.ContainSubstring("public:@root"))
		assert.That(t, body, should.NotContainSubstring("Your legacy roles"))
		assert.That(t, body, should.NotContainSubstring("Legacy Reader"))
		assert.That(t, body, should.NotContainSubstring("Legacy Writer"))
		assert.That(t, body, should.NotContainSubstring("Legacy Owner"))
	})

	t.Run("Anonymous caller sees public permissions plus login prompt", func(t *testing.T) {
		t.Parallel()

		rec := env.Get(t, "/p/public/sdk")
		assert.That(t, rec.Code, should.Equal(http.StatusOK))
		body := rec.Body.String()
		assert.That(t, body, should.ContainSubstring(`Reader <span class="perm-chip-count">8/8</span>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.listInstances</code>`))
		assert.That(t, body, should.NotContainSubstring("Owning project"))
		assert.That(t, body, should.NotContainSubstring(`data-bs-target="#perm-group-acl-viewer"`))
		assert.That(t, body, should.NotContainSubstring("via realm "))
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

	t.Run("ReadLegacyRoles without diagnoseACL renders legacy ACLs without leaking disabled status", func(t *testing.T) {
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
		assert.That(t, body, should.ContainSubstring(`ACL Viewer <span class="perm-chip-count">1/2</span>`))
		assert.That(t, body, should.ContainSubstring(`>cipd.packages.readLegacyRoles</code>`))
		assert.That(t, body, should.NotContainSubstring(`>cipd.packages.diagnoseACL</code>`))
		assert.That(t, body, should.NotContainSubstring(`data-bs-target="#perm-group-reader"`))
		assert.That(t, body, should.NotContainSubstring(`data-bs-target="#perm-group-legacy"`))
		assert.That(t, body, should.NotContainSubstring("via realm "))
		assert.That(t, body, should.NotContainSubstring("via group "))
		assert.That(t, body, should.NotContainSubstring("via legacy "))
		assert.That(t, body, should.NotContainSubstring("Owning project"))
		assert.That(t, body, should.NotContainSubstring("(inactive)"))
		assert.That(t, body, should.NotContainSubstring("opacity-75"))
		assert.That(t, body, should.ContainSubstring(`<h6 class="mb-2"><b>Legacy roles</b></h6>`))
		assert.That(t, body, should.ContainSubstring("stale-reader@example.com"))
		assert.That(t, body, should.ContainSubstring("administrators"))
	})

	t.Run("Disabled parent prefix with legacy-enabled subprefix shows legacy roles on parent", func(t *testing.T) {
		t.Parallel()

		tmpDir := t.TempDir()
		writeFixtureFile(t, tmpDir, "prefixes.cfg", `
prefix {
  path: "parent"
  owning_luci_project: "proj"
  enable_legacy_acl_fallback: false
}
prefix {
  path: "parent/sub"
  owning_luci_project: "proj"
  enable_legacy_acl_fallback: true
}
`)
		writeFixtureFile(t, tmpDir, "projects/proj/realms.cfg", `
custom_roles {
  name: "customRole/cipd.viewer"
  extends: "role/cipd.reader"
  permissions: "cipd.packages.readLegacyRoles"
}
realms {
  name: "@root"
  bindings {
    role: "customRole/cipd.viewer"
    principals: "user:viewer@example.com"
  }
}
`)
		writeFixtureFile(t, tmpDir, "packages/parent/.metadata.json", `{"READER": ["user:legacy-reader@example.com"]}`)

		customEnv, err := uitest.New(t.Context(), &uitest.Options{
			DataDir: tmpDir,
			Now:     uitest.DefaultTestTime,
		})
		assert.NoErr(t, err)

		// Child prefix has legacy ACLs enabled and shows the grant inherited via parent.
		subRec := customEnv.GetAs(t, "viewer@example.com", "/p/parent/sub")
		assert.That(t, subRec.Code, should.Equal(http.StatusOK))
		subBody := subRec.Body.String()
		assert.That(t, subBody, should.ContainSubstring(`<h6 class="mb-2"><b>Legacy roles</b></h6>`))
		assert.That(t, subBody, should.NotContainSubstring("(inactive)"))
		assert.That(t, subBody, should.NotContainSubstring("opacity-75"))
		assert.That(t, subBody, should.ContainSubstring("legacy-reader@example.com"))
		assert.That(t, subBody, should.ContainSubstring(`via <a href="/p/parent">parent</a>`))

		// Navigating to the disabled parent prefix still displays its configured legacy roles,
		// clearly marked inactive with tooltip, without showing an active legacy role chip.
		parentRec := customEnv.GetAs(t, "viewer@example.com", "/p/parent")
		assert.That(t, parentRec.Code, should.Equal(http.StatusOK))
		parentBody := parentRec.Body.String()
		assert.That(t, parentBody, should.NotContainSubstring("<b>Legacy ACLs</b>"))
		assert.That(t, parentBody, should.ContainSubstring(`<h6 class="mb-2"><b>Legacy roles</b> <span class="text-muted fw-normal help-tip" data-bs-toggle="tooltip" title="Legacy roles are disabled for this prefix, but may still apply to nested prefixes where legacy fallback is enabled.">(inactive)</span></h6>`))
		assert.That(t, parentBody, should.ContainSubstring(`<table class="table table-striped table-sm opacity-75">`))
		assert.That(t, parentBody, should.ContainSubstring("legacy-reader@example.com"))
		assert.That(t, parentBody, should.ContainSubstring(`via <a href="/p/parent">parent</a>`))
		assert.That(t, parentBody, should.NotContainSubstring(`data-bs-target="#perm-group-legacy"`))
	})

	t.Run("Prefix with legacy ACL writes disabled shows read-only legacy roles", func(t *testing.T) {
		t.Parallel()

		tmpDir := t.TempDir()
		writeFixtureFile(t, tmpDir, "prefixes.cfg", `
prefix {
  path: "frozen"
  owning_luci_project: "proj"
  disable_legacy_acl_write: true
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
		writeFixtureFile(t, tmpDir, "packages/frozen/.metadata.json", `{"OWNER": ["user:frozen-owner@example.com"]}`)

		customEnv, err := uitest.New(t.Context(), &uitest.Options{
			DataDir: tmpDir,
			Now:     uitest.DefaultTestTime,
		})
		assert.NoErr(t, err)

		// Caller with diagnoseACL and active legacy role sees "(read-only)" with
		// active (non-muted) table and active Legacy Owner chip.
		ownerRec := customEnv.GetAs(t, "frozen-owner@example.com", "/p/frozen")
		assert.That(t, ownerRec.Code, should.Equal(http.StatusOK))
		ownerBody := ownerRec.Body.String()
		assert.That(t, ownerBody, should.ContainSubstring(`<h6 class="mb-2"><b>Legacy roles</b> <span class="text-muted fw-normal help-tip" data-bs-toggle="tooltip" title="Legacy roles are still active for this prefix, but cannot be modified (e.g. during migration to LUCI Realms).">(read-only)</span></h6>`))
		assert.That(t, ownerBody, should.NotContainSubstring("(inactive)"))
		assert.That(t, ownerBody, should.NotContainSubstring("opacity-75"))
		assert.That(t, ownerBody, should.ContainSubstring(`data-bs-target="#perm-group-legacy"`))
		assert.That(t, ownerBody, should.ContainSubstring("frozen-owner@example.com"))

		// Caller with readLegacyRoles but without diagnoseACL does not see "(read-only)".
		noDiagRec := customEnv.GetAs(t, "legacy-only@example.com", "/p/frozen")
		assert.That(t, noDiagRec.Code, should.Equal(http.StatusOK))
		noDiagBody := noDiagRec.Body.String()
		assert.That(t, noDiagBody, should.ContainSubstring(`<h6 class="mb-2"><b>Legacy roles</b></h6>`))
		assert.That(t, noDiagBody, should.NotContainSubstring("(read-only)"))
		assert.That(t, noDiagBody, should.NotContainSubstring("(inactive)"))
	})
}

func writeFixtureFile(t testing.TB, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, rel)
	assert.NoErr(t, os.MkdirAll(filepath.Dir(full), 0o755))
	assert.NoErr(t, os.WriteFile(full, []byte(content), 0o644))
}
