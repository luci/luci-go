---
name: deploy-ui-demo
description: >-
  Deploying local Fleet Console UI changes as a live demo on luci-milo-dev via
  `make deploy-ui-demo` (GCS-backed UI dispatcher) and capturing Before/After
  screenshots for a Gerrit CL's Demo and UI Diff links, or troubleshooting
  broken/blank luci-milo-dev demo deploys. Don't use for backend-only Go
  changes, non-visual refactors, or static mock prototypes (use fcon-easy-mock).
---

# Deploy UI Demo Skill

> **Note**: This document contains instructions for AI code assistants working in this repository. Human developers can use it as a reference.

Use this skill when you need to deploy local UI changes to `luci-milo-dev.appspot.com` for manual verification or Gerrit CL review.

> [!IMPORTANT]
> **Live Demo (`luci-milo-dev`) vs. Static Easy Mock Prototypes**:
> - **Live Demo (`luci-milo-dev.appspot.com`)** is the **preferred demo mechanism for all Gerrit CLs where new or updated code is being added live to production** (including small UX fixes, visual polish, and 1-CL fixes).
> - **Static Easy Mock Prototypes** are strictly for **longer-term ideas that are not yet at the CL stage** (early PM/UX ideation or multi-direction design exploration before writing production CLs). Never put a static Easy Mock link in `Demo:` on a production Gerrit CL.

## How It Works & Guardrails

- **Use `make deploy-ui-demo`, NOT `gae.py`**: `milo/ui/Makefile` builds the UI bundle and syncs `dist/` to `gs://luci-milo-dev-temp/c<DEMO_ID>/latest/`. The `service-ui-dispatcher` on `luci-milo-dev` serves it directly at `https://c<DEMO_ID>-dot-luci-milo-dev.appspot.com/ui/`.
- **Do NOT run `gae.py upload`, edit `milo/frontend/app.yaml`, or create temporary `.gcloudignore` files** for frontend-only UI demos. (`make up-dev` / `gae.py` is only needed when modifying Milo's Go backend.)
- **Demo URL format**: `DEMO_ID` is automatically derived from your branch's Gerrit CL number (`git config --get branch.<branch>.gerritissue`), falling back to a Unix timestamp (`date +%s`) if the branch has not been uploaded yet. The dispatcher only serves GCS demos for `c<digits>[-p<digits>]-dot-luci-milo-dev.appspot.com` hostnames.
- **CI alternative**: If local `gsutil` upload fails due to permissions or auth in a headless environment, add `Deploy-Ui-Demo: true` to the Gerrit commit message footers and trigger `CQ+1` so the builder deploys the demo automatically.
- **Context Aware Access (CAA) errors**: If `gsutil` fails with corporate certificate / CAA errors, enable client certificates and retry:
  ```bash
  gcloud config set context_aware/use_client_certificate true
  ```
- **Transient files**: Save any temporary screenshots or logs strictly under `milo/ui/.tmp/` (gitignored).

---

## Workflow

> [!IMPORTANT]
> **At the start of deploying a UI demo**, you MUST copy the progress checklist below into your very next response to the user, and check off the steps sequentially as you complete them.

Progress:
- [ ] Step 1: Build and upload UI demo via `make deploy-ui-demo`
- [ ] Step 2: Verify the deployed demo URL and `/ui_version.js`
- [ ] Step 3: Capture full-app `Before` / `After` screenshots and build `http://go/ui-diff` link

### Step 1: Build and Upload UI Demo

Run `make deploy-ui-demo` from `milo/ui/src/fleet/` (sets `NODE_OPTIONS=--max-old-space-size=4096` and delegates to `milo/ui/Makefile`):

```bash
make deploy-ui-demo
```

Or run it directly from `milo/ui/`:

```bash
NODE_OPTIONS=--max-old-space-size=4096 make deploy-ui-demo
```

By default, `VITE_FLEET_CONSOLE_HOST` points to `fleet-console-dev-1037063051440.us-central1.run.app` and `VITE_OVERRIDE_MILO_HOST` points to `staging.milo.api.luci.app`. To target a different Fleet Console backend, override `VITE_FLEET_CONSOLE_HOST`:

```bash
VITE_FLEET_CONSOLE_HOST="<custom-host>" make deploy-ui-demo
```
Note the printed URL at the end of the command:
`View at: https://c<DEMO_ID>-dot-luci-milo-dev.appspot.com/ui/`

### Step 2: Verify the Deployment

Confirm that `/ui_version.js` serves your `c<DEMO_ID>` version (a 404 or mismatched version means the GCS bundle was not found):

```bash
curl -s "https://c${DEMO_ID}-dot-luci-milo-dev.appspot.com/ui_version.js"
```

Verify `git status` shows no unintended tracked or untracked changes.

### Step 3: Deep-Link the Route & Capture Unedited Full-App `Before` / `After` Screenshots

1. **Construct a Direct Action Deep Link**: Include the exact `/ui/fleet/p/<platform>/...` route and query parameters (`?c=<col>&filters=<aip160>&ff=<flag>:on`) so the reviewer sees the UI element in action immediately on click.
2. **Capture & Upload Separate Unedited Full-App `Before` and `After` Screenshots (`1600x1180`)**:
   - Save transient captures in `milo/ui/.tmp/` (`before.png` from `https://luci-milo-dev.appspot.com/ui/fleet/p/...` and `after.png` from `https://c${DEMO_ID}-dot-luci-milo-dev.appspot.com/ui/fleet/p/...`) showing the **real, unedited Fleet Console App Engine UI shell** (top AppBar + populated table/page).
   - For color, surface, or status-chip changes, capture a second pair in dark mode (set `localStorage.setItem('fleet-console-theme', 'dark')` or click the header theme toggle) and add `&dark_before=<id>&dark_after=<id>` to the `UI Diff:` link.
   - **Strictly Forbidden**: Never render standalone HTML mockup cards, never stitch side-by-side images (`sbs.png`), never mount temporary `"Preview Harness"` components in the app, never edit the DOM in DevTools, and never upload a crashed React error banner as a `Before:` screenshot.
   - **Googlers**: Upload `before.png` and `after.png` via `snipit` (`http://screen/<id>`) and build `UI Diff: http://go/ui-diff?before=<before_id>&after=<after_id>&title=<Title>`.
   - **External / Open-Source Contributors**: Attach `before.png` and `after.png` on the linked issue tracker and paste the URLs in the CL description.
   - Place `Demo:`, `UI Diff:`, and `Screenshots:` (`Before:` / `After:`) at the **very top** of the Gerrit CL description immediately below the title line (see [prepare-cl](../prepare-cl/SKILL.md)).
