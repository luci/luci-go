# Fleet Console Static Prototype Builder Architecture

The static prototype builder ([`scripts/build_prototype.ts`](../scripts/build_prototype.ts)) compiles the Fleet Console React application into a self-contained static HTML/JS/CSS bundle (`milo/ui/.tmp/dist_proto/`) that runs offline without a live backend server or authentication flow.

## Overview

When engineers or designers prototype UI changes, waiting on backend RPC implementations or deploying a full backend environment slows down iteration. The static prototype builder produces a portable bundle with relative asset paths (`base: './'`), hash routing (`createHashRouter`), and in-memory mock RPC handlers so any route under `/ui/fleet/*` can be previewed in a static file host.

## Compilation Pipeline

Running `make build-prototype` from `milo/ui/src/fleet/` (or `node --experimental-strip-types ./src/fleet/scripts/build_prototype.ts` from `milo/ui/`) executes `scripts/build_prototype.ts`, which performs three steps:

1. **Programmatic Vite Build (`fcon-easy-mock-static-builder`)**:
   - **Virtual & Repo Module Stubs**: Replaces non-Fleet runtime dependencies (storage, Firestore, MobX, non-Fleet routes) with lightweight in-memory stubs.
   - **Minimal App Router (`src/App.tsx` `load` hook)**: Replaces `src/App.tsx` with `scripts/prototype_app.tsx`, which initializes [`FleetConsoleMockAPI.initPrototypeMode()`](../testing_tools/mock_api/mock_api_handler.ts) and mounts `fleetRoutes` under `/ui/fleet` using `createHashRouter` inside `AuthStateContext.Provider` (`MOCK_AUTH_CTX`).
   - **Dev Environment Feature Flags**: Rewrites `getCurrentEnvironment()` in `src/common/feature_flags/context.ts` to return `'dev'` so dev-gated Fleet feature flags are active in static previews.
   - **Proto Wire Stripping**: Strips unused binary protobuf wire methods from `src/proto/**/*.pb.ts` to keep the single-chunk static bundle compact.
2. **Inline HTML Bootstrap (`scripts/prototype_index.html`)**: Injects `window.SETTINGS`, `self.UI_VERSION`, and default hash-route bootstrapping directly into `index.html`, then strips `crossorigin` attributes for static host compatibility.
3. **Reproducible Source Artifacts**: Automatically writes `changes.patch` (full-index tracked + untracked diff under `src/fleet/`, excluding `FLEET_PATCH_EXCLUDED_PATHS`), `source_tree/`, and `.prototype-meta.json` (`slug`, `title`, `description`, `defaultRoute`, `timestamp`, `baseCommitSha`, `modifiedFiles`, optional `liveData`) into the output directory.

## Mock RPC Layer (`FleetConsoleMockAPI`)

In prototype mode, [`FleetConsoleMockAPI`](../testing_tools/mock_api/mock_api_handler.ts) intercepts both `window.fetch` and `XMLHttpRequest` calls targeting `fleetconsole.FleetConsole/*` and `luci.resultdb.v1.*` pRPC endpoints:

- **AIP-160 Filter Evaluation**: `ListDevices` and `CountDevices` parse filter strings with [`parseFilter()`](../utils/aip160/parser/parser.ts) and evaluate the resulting AST against the in-memory device fixtures, supporting boolean `AND`/`OR`/`NOT`, parenthesized expressions, quoted string literals, and `labels."<key>"` lookups.
- **Dynamic Aggregation**: `CountDevices` computes task state (`busy`, `idle`) and device state (`ready`, `needManualRepair`, `needRepair`, `repairFailed`) totals directly from the filtered fixture slice so summary counters stay synchronized with active table filters.
- **Persistent Mutations**: Repack, repair, and resource request updates mutate the in-memory fixture store and persist across reloads via `localStorage`.
