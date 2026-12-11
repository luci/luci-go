---
name: fcon-easy-mock
description: Building, previewing, and sharing a standalone static Fleet Console UI prototype with mocked backend data—for multi-page UX explorations, major redesigns, or features whose backend RPCs don't exist yet. Don't use for routine fixes, small 1-CL changes, or production CL demos (use prepare-cl and deploy-ui-demo).
---

# FCon Easy Mock Skill (`fcon-easy-mock`)

> **Note**: This document contains instructions for AI agents and developers working in `milo/ui/src/fleet/`.

Use this skill when building, packaging, or sharing a **standalone static Fleet Console UX prototype** (`.tmp/dist_proto/`) that runs in the browser using client-side mock data (`FleetConsoleMockAPI`) without deploying backend services.

> [!IMPORTANT]
> **When to Use Static Prototyping (`fcon-easy-mock`) vs. Standard CL Demos (`deploy-ui-demo`)**:
> - Use `fcon-easy-mock` for **multi-page UX explorations, major layout redesigns, or features requiring mocked RPCs that do not exist in the backend yet**.
> - For **routine frontend fixes, visual polish, column/filter additions, and 1-CL changes (`<= 150` LOC)**, follow the standard CL workflow ([prepare-cl](../prepare-cl/SKILL.md) + [deploy-ui-demo](../deploy-ui-demo/SKILL.md)).

---

## Architecture Boundary

Fleet Console static prototyping separates **open-source bundle generation** from **static asset hosting** (see [`easy-mock-architecture.md`](../../../docs/easy-mock-architecture.md)):

1. **Open-Source Fleet Console (`milo/ui/src/fleet/`)**:
   - Owns the UI components, routes, and [`FleetConsoleMockAPI`](../../../testing_tools/mock_api/mock_api_handler.ts), which intercepts `/prpc/fleetconsole.FleetConsole/*` and `/auth/openid/state` requests in the browser.
   - Compiles a self-contained static directory (`milo/ui/.tmp/dist_proto/`) via [`scripts/build_prototype.ts`](../../../scripts/build_prototype.ts).
2. **Static Hosting (Bring Your Own Host)**:
   - The generated `.tmp/dist_proto/` directory is host-agnostic and can be served from any local or remote static HTTP server (`npx serve .tmp/dist_proto`, GitHub Pages, Firebase Hosting, Netlify, S3, or GCS).

---

## Step-by-Step Instructions: Building and Previewing a Prototype

### Step 1: Compile the Static UI Bundle (`.tmp/dist_proto/`)
From `milo/ui/src/fleet/`, run the static prototype builder target:

```bash
make build-prototype
```

Or run the script directly from `milo/ui/`:

```bash
node --experimental-strip-types ./src/fleet/scripts/build_prototype.ts
```

Optional CLI flags: `--slug`, `--title`, `--description`, `--route` (default `/ui/fleet/p/chromeos/devices`), `--out-dir` (default `.tmp/dist_proto`), `--live-data`.

This script automatically:
- Bootstraps [`FleetConsoleMockAPI.initPrototypeMode()`](../../../testing_tools/mock_api/mock_api_handler.ts) via `scripts/prototype_app.tsx` before mounting the app.
- Replaces `src/App.tsx` with `scripts/prototype_app.tsx` (`createHashRouter` mounting `fleetRoutes` under `/ui/fleet` inside `AuthStateContext.Provider` with `MOCK_AUTH_CTX`).
- Rewrites `getCurrentEnvironment()` in `src/common/feature_flags/context.ts` to return `'dev'` so dev-gated feature flags are enabled in static previews.
- Inlines `window.SETTINGS` and `self.UI_VERSION` into `index.html` using `scripts/prototype_index.html` with relative `./assets/*` paths.
- Generates reproducible source artifacts automatically inside the output directory: `changes.patch` (`--full-index`, including untracked files under `src/fleet/` and excluding `FLEET_PATCH_EXCLUDED_PATHS`), `source_tree/`, and `.prototype-meta.json`.

### Step 2: Preview Locally or Upload to a Static Host
Verify that `milo/ui/.tmp/dist_proto/` contains:
- `index.html`, `assets/*`, `.prototype-meta.json`, `changes.patch`, and `source_tree/`

Preview locally (from `milo/ui/`):
```bash
npx serve .tmp/dist_proto
```
Then upload the `.tmp/dist_proto/` directory to your static host. To reconstruct a prototype's source changes on a clean checkout from `milo/ui/`, run `git apply --3way --directory=milo/ui changes.patch`.

---

## UX Guardrails for Prototypes
- **Use Native Navigation**: Do not inject floating prototype bottom navbars; use the native Fleet Console sidebar and header.
- **Follow UX & Writing Guidelines**: Adhere to [writing-and-ux-principles](../writing-and-ux-principles/SKILL.md) and [high-density-ui](../high-density-ui/SKILL.md).

## Related Skills
- [ux-prototyping](../ux-prototyping/SKILL.md)
- [deploy-ui-demo](../deploy-ui-demo/SKILL.md)
- [high-density-ui](../high-density-ui/SKILL.md)
