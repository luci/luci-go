# Fleet Console Static Prototyping Guide

This guide explains how to build, package, and host standalone static Fleet Console UI prototypes using real Fleet Console React components and `FleetConsoleMockAPI`.

## Overview

A static Fleet Console prototype ("Easy Mock") runs entirely in the browser without requiring a live Go backend or App Engine deployment.

The workflow is split into two parts:
1. **Build & Package (`milo/ui/src/fleet/`)**: Compile the Fleet Console UI with client-side mock pRPC fixtures (`FleetConsoleMockAPI`) into a self-contained static directory (`milo/ui/.tmp/dist_proto/`) using `scripts/build_prototype.ts`.
2. **Host Anywhere**: Serve `.tmp/dist_proto/` locally (`npx serve .tmp/dist_proto`), upload it to any static web host, or (for Googlers) publish it to the FCon Labs gallery at [go/fcon-labs](http://goto.google.com/fcon-labs).

## Bundle Contents (`milo/ui/.tmp/dist_proto/`)

Running `scripts/build_prototype.ts` automatically generates all artifacts needed to view the prototype in a browser and reconstruct it in source control later:

| File / Directory | Purpose |
| :--- | :--- |
| `index.html` & `assets/*` | Compiled Vite static bundle with relative `./assets/*` paths, hash routing (`createHashRouter`), and inline `window.SETTINGS` / `self.UI_VERSION` from `scripts/prototype_index.html`. |
| `changes.patch` | Complete `--full-index` git diff (tracked + untracked files under `src/fleet/`, excluding `FLEET_PATCH_EXCLUDED_PATHS`) that can be applied from `milo/ui/` with `git apply --3way --directory=milo/ui changes.patch`. |
| `source_tree/` | Snapshot copies of modified/added files under `src/fleet/` for inspection without applying a git patch. |
| `.prototype-meta.json` | JSON manifest recording `slug`, `title`, `description`, `defaultRoute`, `timestamp`, `baseCommitSha`, `modifiedFiles`, and optional `liveData`. |

## Step-by-Step Build Instructions

1. **Develop UI & Mock Fixtures**:
   Edit components under `src/fleet/` and add or customize synthetic pRPC fixtures in `src/fleet/testing_tools/mock_api/mock_api_handler.ts`.
2. **Compile Static Bundle, Source Patch & Metadata**:
   From `milo/ui/src/fleet/`:
   ```bash
   make build-prototype
   ```
   Or from `milo/ui/` (with optional `--slug`, `--title`, `--description`, `--route`, `--out-dir`):
   ```bash
   node --experimental-strip-types ./src/fleet/scripts/build_prototype.ts
   ```
   This writes `index.html`, `assets/*`, `changes.patch`, `source_tree/`, and `.prototype-meta.json` to `milo/ui/.tmp/dist_proto/`.
3. **Preview or Upload**:
   - **Local preview** (from `milo/ui/`): `npx serve .tmp/dist_proto`
   - **External static hosting**: Upload `.tmp/dist_proto/` to GitHub Pages, Firebase Hosting, Netlify, S3, or GCS.
   - **Internal gallery (Googlers)**: See [go/fcon-labs](http://goto.google.com/fcon-labs) for publishing `.tmp/dist_proto/` to the shared FCon Labs directory.

## Related Documentation
- [`mock-api-architecture.md`](../decisions/mock-api-architecture.md)
- [`adr-002-e2e-prototyping-pipeline.md`](../decisions/adr-002-e2e-prototyping-pipeline.md)
- [`fcon-easy-mock` Agent Skill](../../.agents/skills/fcon-easy-mock/SKILL.md)
