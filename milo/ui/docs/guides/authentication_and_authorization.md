# Authentication & Authorization

This doc only covers the UI portion of the auth space.

The server flow is implemented with an encrypted-cookie, OAuth2.0 based
authentication. Check [go/milo-cookie-based-authentication](http://go/milo-cookie-based-authentication)
for details.

## Making authenticated requests

### pRPC

If you are making a pRPC request, typically you can just use the
`usePrpcServiceClient` hook. It will take care of user session management,
auth token injection, etc for you. See [here](./make_prpc_queries.md) for
details.

### Non-pRPC

If you are making a non-pRPC request, you can obtain the auth token using
the `useGetAccessToken` and the `useGetIdToken` hooks from
`@/common/components/auth_state_provider`.

Check the documentation on those hooks for details.

## Check whether user has certain permission

This will be useful if you need to render something base on the permission the
user has (e.g. a retry build button).

You should use the `usePermCheck` hook from `@/common/hooks/perm_check`. It
automatically batches all the permission checks in the same rendering cycle
together. See the documentation on that hook for details.

Note that `usePermCheck` is only able to check permissions registered
[here](https://chromium.googlesource.com/infra/luci/luci-go/+/main/milo/rpc/batch_check_permissions.go#27).
You need to register your permission there before using this hook.

## Browser-direct Google OAuth 2.0 (GIS)

LUCI UI's encrypted-cookie session (`/auth/openid/state`) only carries scopes
configured in `milo/frontend/app.yaml`: required `gerritcodereview` (plus
OpenID profile/email for LUCI services) and optional `buganizer` and
`androidbuild.internal` scopes (mirrored locally by
`milo/ui/dev_utils/local_auth_plugin.ts` via `luci-auth`). Features that call
user-scoped Google APIs directly from the browser (such as Google Drive and
Google Sheets export in `milo/ui/src/fleet/utils/google_oauth.ts`) use Google
Identity Services (`https://accounts.google.com/gsi/client`) with an
incremental Web OAuth 2.0 client ID instead of expanding Milo's global login
scopes.

### Configuring a Web OAuth 2.0 client ID

1.  **Proto and `/settings.js` plumbing**: Add `oauth_client_id` to the target
    service block in `milo/proto/config/settings.proto` (for example,
    `Settings.FleetConsole.oauth_client_id`), regenerate
    `milo/proto/config/settings.pb.go`, expose that block in
    `milo/httpservice/settings_js_file.go`, declare it on `SETTINGS` in
    `milo/ui/src/@types/globals.d.ts`, and mirror it as a `VITE_*` env var in
    `milo/ui/dev_utils/settings_js_utils.ts` for local development.
2.  **Deploy Go servers before LUCI Config**: Both
    `milo/internal/config/validation.go` (`validateServiceCfg`) and
    `milo/internal/config/config.go` (`UpdateServiceConfig`) unmarshal
    `settings.cfg` strictly via `protoutil.UnmarshalTextML` without
    `DiscardUnknown`. Deploy the `settings.proto` change to both `luci-milo-dev`
    and `luci-milo` before adding `oauth_client_id` to their respective
    `settings.cfg` files, or config validation and sync will fail.

### Browser security and popup rules

-   **Trusted Types**: `milo/ui/index.html` enforces
    `require-trusted-types-for 'script'`. Load the GIS client via
    `createStaticTrustedURL` instead of assigning a raw string to `script.src`.
-   **Popup blockers and COOP**: Preload the GIS script before the user clicks
    so `requestAccessToken()` runs synchronously inside the click handler,
    handle `popup_failed_to_open`, and keep `Cross-Origin-Opener-Policy`
    popup-compatible (`same-origin-allow-popups` or unset, not `same-origin`).
-   **Least privilege and caching**: Request the narrowest scope (such as
    `https://www.googleapis.com/auth/drive.file`), cache access tokens only in
    memory with an expiry buffer, and retry once with forced refresh on HTTP
    401.

### Testing OAuth flows locally and on UI demos

Google Web OAuth 2.0 clients forbid wildcard JavaScript origins, so per-CL
`https://c<CL>-dot-luci-milo-dev.appspot.com` demo hosts fail origin matching.
Register these fixed dev origins on your dev Web OAuth client instead:

-   **Local dev**: `http://localhost:8080` (set
    `VITE_FLEET_CONSOLE_OAUTH_CLIENT_ID` in `milo/ui/.env.development.local`).
-   **Hosted `luci-milo-dev` demo**:
    `https://oauth-demo-dot-luci-milo-dev.appspot.com`. Deploy from `milo/ui`:

    ```sh
    make deploy-ui-demo DEMO_SLOT=oauth-demo
    ```

**Warning:**

-   **Keep dev and prod OAuth clients separate**: Never register
    `https://oauth-demo-dot-luci-milo-dev.appspot.com` or
    `http://localhost:8080` as Authorized JavaScript Origins on a **production**
    Web OAuth 2.0 client ID.
-   **Shared, unreviewed demo slot**: `oauth-demo` writes to a single shared
    developer slot (`gs://luci-milo-dev-temp/oauth-demo/latest/`), so concurrent
    `make deploy-ui-demo DEMO_SLOT=oauth-demo` runs overwrite each other and the
    origin serves unreviewed local builds.

`milo/service-ui-dispatcher` allowlists `oauth-demo` on `luci-milo-dev` only,
and `overrideMiloHostPlugin` spreads `self.SETTINGS.fleetConsole` so the
hosted demo inherits the dev `oauthClientId` from `/settings.js`.
