---
name: deploy-ui-demo
description: >-
  Deploying local Fleet Console UI changes as a live demo on App Engine
  (luci-milo-dev) and capturing Before/After screenshots for a Gerrit CL's Demo
  and UI Diff links, or troubleshooting broken/blank luci-milo-dev demo deploys.
  Don't use for backend-only Go changes, non-visual refactors, or static mock
  prototypes (use fcon-easy-mock).
---

# Deploy UI Demo Skill

> **Note**: This document contains instructions for AI code assistants working in this repository. Human developers can use it as a reference.

Use this skill when you need to deploy local UI changes to the App Engine development environment (`luci-milo-dev`) for manual verification or Gerrit CL review.

> [!IMPORTANT]
> **App Engine Live Demo (`luci-milo-dev`) vs. Static Easy Mock Prototypes**:
> - **App Engine Live Demo (`luci-milo-dev.appspot.com`)** is the **preferred demo mechanism for all Gerrit CLs where new or updated code is being added live to production** (including small UX fixes, visual polish, and 1-CL fixes).
> - **Static Easy Mock Prototypes** are strictly for **longer-term ideas that are not yet at the CL stage** (early PM/UX ideation or multi-direction design exploration before writing production CLs). Never put a static Easy Mock link in `Demo:` on a production Gerrit CL.

## Gotchas & Critical Constraints

> [!IMPORTANT]
> **DNS Label Length Limit (63 Characters)**:
> GAE versioned URLs are constructed as:
> `https://<version>-dot-<service>-dot-<project>.appspot.com`
>
> Due to DNS label limits, the concatenated prefix before the first dot (`<version>-dot-<service>-dot-<project>`) **must not exceed 63 characters**.
> - For the `ui-new` service: `-dot-ui-new-dot-luci-milo-dev` takes 29 chars. Maximum version name length is **34 characters**.
> - For the `default` service: `-dot-default-dot-luci-milo-dev` takes 30 chars. Maximum version name length is **33 characters**.
>
> **Rule**: Always use a very short, clean, and unique version name (e.g., `e24d95c-res` or `json-edit-preview`) via the `--target-version=<version>` flag. Do NOT use default generated version names.

> [!IMPORTANT]
> **Unified App Engine Deployment (Required)**:
> Do NOT deploy only the individual `ui-new` service. GAE handles request routing via a central dispatcher service. If you only deploy `ui-new` without deploying the `default` service under the same version ID, requests to static assets (like `/ui/immutable/...`) will fail with 404 console errors, resulting in a blank screen.
> Always upload **both `default` and `ui-new` services together** under the same target version.

> [!WARNING]
> **File Count Limit (10,000 files)**:
> GAE deployments will fail if the number of files uploaded exceeds 10,000. You MUST use `.gcloudignore` files to exclude local `node_modules`, build artifacts, and caches (such as `.cache` and `.tmp`).

> [!IMPORTANT]
> **VPC Connector & Redis Cache Permissions**:
> By default, the production configuration uses a Redis cache and a VPC connector. External developer accounts do not have IAM permissions to access these. You MUST temporarily disable them in `app.yaml` for the mock deployment, and revert those configuration changes immediately after.

> [!TIP]
> **Context Aware Access (CAA) Errors**:
> If the deployment fails with CAA/corporate certificate errors, configure `gcloud` to use client certificates before retrying:
> ```bash
> gcloud config set context_aware/use_client_certificate true
> ```

---

## Workflow

### Step 1: Prepare `.gcloudignore` Files
Create or update `.gcloudignore` files to prevent uploading node modules and caches.

1. Create a `.gcloudignore` file at the root of the `luci` directory:
```
**/node_modules/
**/.cache/
**/.tmp/
```

2. Create a `.gcloudignore` file at `milo/service-ui-new/.gcloudignore`:
```
**/node_modules/
**/.cache/
**/.tmp/
/ui/node_modules/
/ui/.cache/
/ui/.tmp/
```

3. Append the following to `milo/.gcloudignore`:
```
**/node_modules/
**/.cache/
**/.tmp/
```

### Step 2: Temporarily Modify `app.yaml`
Modify `milo/frontend/app.yaml` to disable the Redis cache and comment out the VPC connector.

```diff
-    DS_CACHE: redis
+    DS_CACHE: disable
     VPC_CONNECTOR: projects/luci-milo-dev/locations/us-central1/connectors/connector
     LOGIN_SESSIONS_ROOT_URL: https://luci-milo-dev.appspot.com

-vpc_access_connector:
-  name: ${VPC_CONNECTOR}
+# vpc_access_connector:
+#   name: ${VPC_CONNECTOR}
```

### Step 3: Build the UI Assets
Build the frontend assets with the custom Milo host override pointing to your versioned URL.

Navigate to `milo/ui` and run:

```bash
# Set variables
export MY_VERSION="<short-version-name>" # e.g. "json-edit-preview"
export VITE_OVERRIDE_MILO_HOST="${MY_VERSION}-dot-luci-milo-dev.appspot.com"
export VITE_FLEET_CONSOLE_HOST="fleet-console-dev-1037063051440.us-central1.run.app"
export NODE_OPTIONS="--max-old-space-size=4096"

# Run build
npm run build
```

### Step 4: Deploy to GAE
Deploy the default and ui-new services using `gae.py` via `env.py`.

Navigate to `milo` (one level up from `ui`) and run:

```bash
export GAE_PY_USE_CLOUDBUILDHELPER=1

# Ensure depot_tools is in PATH (typically ~/depot_tools or ~/projects/depot_tools)
export PATH=$PATH:~/depot_tools

# Deploy both default and ui-new services
../../../../env.py gae.py upload -p ./ -A luci-milo-dev default ui-new -f --target-version ${MY_VERSION}
```

*Note: The command may fail at the very end when trying to update datastore indexes or cron jobs due to IAM permissions. This is expected and can be ignored if the services themselves were deployed.*

### Step 5: Verify the Deployment, Deep-Link the Route & Capture Unedited Full-App `Before` / `After` Screenshots
1. Verify that the deployed version is serving and matches your `UI_VERSION` in `/ui_version.js` (never rely on `/settings.js`, which falls back to default `ui-new`):
```bash
# Check version status
gcloud app versions list --project luci-milo-dev --filter="id=${MY_VERSION}"

# Verify /ui_version.js serves your versioned build
curl -s "https://${MY_VERSION}-dot-luci-milo-dev.appspot.com/ui_version.js"
```
2. **Construct a Direct Action Deep Link**: Include the exact `/ui/fleet/p/<platform>/...` route and query parameters (`?c=<col>&filters=<aip160>&ff=<flag>:on`) so the reviewer sees the UI element in action immediately on click.
3. **Capture & Upload Separate Unedited Full-App `Before` and `After` Screenshots (`1600x1180`)**:
   - Capture `before.png` from `https://luci-milo-dev.appspot.com/ui/fleet/p/...` and `after.png` from `https://${MY_VERSION}-dot-luci-milo-dev.appspot.com/ui/fleet/p/...` at `1600x1180` showing the **real, unedited Fleet Console App Engine UI shell** (top AppBar + populated table/page).
   - For color, surface, or status-chip changes, capture a second pair in dark mode (set `localStorage.setItem('fleet-console-theme', 'dark')` or click the header theme toggle) and add `&dark_before=<id>&dark_after=<id>` to the `UI Diff:` link.
   - **Strictly Forbidden**: Never render standalone HTML mockup cards, never stitch side-by-side images (`sbs.png`), never mount temporary `"Preview Harness"` components in the app, never edit the DOM in DevTools, and never upload a crashed React error banner as a `Before:` screenshot.
   - **Googlers**: Upload `before.png` and `after.png` via `snipit` (`http://screen/<id>`) and build `UI Diff: http://go/ui-diff?before=<before_id>&after=<after_id>&title=<Title>`.
   - **External / Open-Source Contributors**: Attach `before.png` and `after.png` on the linked issue tracker and paste the URLs in the CL description.
   Place `Demo:`, `UI Diff:`, and `Screenshots:` (`Before:` / `After:`) at the **very top** of the Gerrit CL description immediately below the title line (see [prepare-cl](../prepare-cl/SKILL.md)).

### Step 6: Workspace Cleanup (CRITICAL)

> [!CAUTION]
> **Do NOT run generic commands like `git restore .` or `git checkout .`** as this will erase your actual UI source code modifications. Only revert the temporary deployment configuration files.

Immediately after verifying the deployment, navigate to the `luci` repository root and restore the workspace to its clean state:

```bash
# Revert temporary GAE configuration modifications
git restore milo/frontend/app.yaml milo/.gcloudignore

# Delete temporary untracked gcloudignore files
rm .gcloudignore milo/service-ui-new/.gcloudignore
```

Run `git status` to verify that only your intended UI source code changes remain in the staging area.
