// Copyright 2016 The LUCI Authors.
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

// Package portal implements HTTP routes for portal pages.
//
// These pages can be registered at init()-time, and will be routed to
// /admin/portal.
//
// Typically they read/write `settings` as defined by
// `go.chromium.org/luci/server/settings`, but they can also be used to provide
// information to administrators or to provide admin-only actions (such as
// clearing queues or providing admin tokens).
package portal

import (
	"context"
	"fmt"
	"html/template"
	"net"
	"net/http"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/retry/transient"

	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authdb"
	"go.chromium.org/luci/server/auth/xsrf"
	"go.chromium.org/luci/server/portal/internal/assets"
	"go.chromium.org/luci/server/router"
	"go.chromium.org/luci/server/templates"
)

// AssumeTrustedPort can be passed as auth.Method to InstallHandlers to indicate
// that portal endpoints are being exposed on an internal port accessible only
// to cluster administrators and no additional auth checks are required (or they
// are not possible).
var AssumeTrustedPort auth.Method = trustedPortAuth{}

// AdminGroup is a group that controls access to admin pages.
const AdminGroup = "administrators"

// InstallHandlers installs HTTP handlers that implement admin UI.
//
// `adminAuth` is the method that will be used to authenticate the access
// (regardless of what's installed in the base context). It must be able to
// distinguish admins (aka superusers) from non-admins. It is needed because
// settings UI must be usable even before auth system is configured.
//
// `adminAuth` can be a special value portal.AssumeTrustedPort which completely
// disables all authentication and authorization checks (by delegating them to
// the network layer).
func InstallHandlers(r *router.Router, base router.MiddlewareChain, adminAuth auth.Method) {
	tmpl := &templates.Bundle{
		Loader:          templates.AssetsLoader(assets.Assets()),
		DefaultTemplate: "base",
		FuncMap: template.FuncMap{
			"includeCSS": func(name string) template.CSS { return template.CSS(assets.GetAsset(name)) },
			"includeJS":  func(name string) template.JS { return template.JS(assets.GetAsset(name)) },
		},
		DefaultArgs: func(ctx context.Context, e *templates.Extra) (templates.Args, error) {
			logoutURL, err := auth.LogoutURL(ctx, "/")
			if err != nil && err != auth.ErrNoUsersAPI {
				return nil, err
			}
			return templates.Args{
				"Email":     auth.CurrentUser(ctx).Email,
				"LogoutURL": logoutURL,
			}, nil
		},
	}

	rr := r.Subrouter("/admin/portal")
	rr.Use(base.Extend(
		templates.WithTemplates(tmpl),
		installAdminAuthDB,
		auth.Authenticate(adminAuth),
		adminAutologin,
	))

	rr.GET("", nil, indexPage)
	rr.GET("/:PageKey", nil, portalPageGET)
	rr.POST("/:PageKey", router.NewMiddlewareChain(xsrf.WithTokenCheck), portalPagePOST)
	rr.GET("/:PageKey/:ActionID", nil, portalActionGETPOST)
	rr.POST("/:PageKey/:ActionID", router.NewMiddlewareChain(xsrf.WithTokenCheck), portalActionGETPOST)
}

// replyError sends HTML error page with status 500 on transient errors or 400
// on fatal ones.
//
// It assumes the caller is authorized already.
func replyError(ctx context.Context, rw http.ResponseWriter, err error) {
	if transient.Tag.In(err) {
		rw.WriteHeader(http.StatusInternalServerError)
	} else {
		rw.WriteHeader(http.StatusBadRequest)
	}
	templates.MustRender(ctx, rw, "pages/error.html", templates.Args{
		"Error": err.Error(),
	})
}

// replyAuthError logs an error and renders a generic error response HTML page.
//
// Can be used to report pre-authorization errors.
func replyAuthError(ctx context.Context, w http.ResponseWriter, what string, err error) {
	logging.WithError(err).Errorf(ctx, "Error when %s", what)
	if transient.Tag.In(err) {
		http.Error(w, fmt.Sprintf("Transient error when %s, see logs", what), 500)
	} else {
		http.Error(w, fmt.Sprintf("Fatal error when %s, see logs", what), 401)
	}
}

////////////////////////////////////////////////////////////////////////////////
// Auth related helpers.

// errUnconfiguredDB signals the AuthDB is not configured yet.
var errUnconfiguredDB = errors.New("admin: unexpected call to authdb.DB on admin page")

// trustedPortAuth is auth.Method that assumes all request are coming from a
// super-admin through a trusted internal port.
type trustedPortAuth struct{}

// Authenticate is part of auth.Method interface.
//
// It returns User with Anonymous identity that has Superuser bit set: we
// know *some* admin is accessing endpoints (thus we set Superuser bit), but
// don't know who they are exactly (thus setting Anonymous identity).
func (trustedPortAuth) Authenticate(context.Context, auth.RequestMetadata) (*auth.User, auth.Session, error) {
	return &auth.User{
		Identity:  identity.AnonymousIdentity,
		Superuser: true,
	}, nil, nil
}

// adminAuthDB allows to access admin pages on unconfigured server.
//
// If server's AuthDB is not configured yet, this DB silently skips IP allowlist
// checks (assuming no IPs are denied) and returns errors on all other checks.
// This is needed to make admin pages accessible even when AuthDB is not
// configured (to allow to configure it). In that case authorization falls back
// to user.Superuser derived based on GAE permissions, see [adminAutologin].
//
// If server's AuthDB is already configured, just deferrs to it.
type adminAuthDB struct {
	authdb.DB
}

func (db adminAuthDB) GetAllowlistForIdentity(ctx context.Context, ident identity.Identity) (string, error) {
	res, err := db.DB.GetAllowlistForIdentity(ctx, ident)
	if errors.Is(err, errUnconfiguredDB) {
		return "", nil
	}
	return res, err
}

func (db adminAuthDB) IsAllowedIP(ctx context.Context, ip net.IP, allowlist string) (bool, error) {
	res, err := db.DB.IsAllowedIP(ctx, ip, allowlist)
	if errors.Is(err, errUnconfiguredDB) {
		return false, nil
	}
	return res, err
}

// installAdminAuthDB installs an adminAuthDB that wraps a DB in the context.
func installAdminAuthDB(c *router.Context, next router.Handler) {
	c.Request = c.Request.WithContext(auth.ModifyConfig(c.Request.Context(), func(cfg auth.Config) auth.Config {
		provider := cfg.DBProvider
		cfg.DBProvider = func(ctx context.Context) (authdb.DB, error) {
			if provider == nil {
				return adminAuthDB{DB: authdb.ErroringDB{Error: errUnconfiguredDB}}, nil
			}
			db, err := provider(ctx)
			if err != nil {
				return nil, err
			}
			if _, configured := db.(*authdb.SnapshotDB); !configured {
				db = authdb.ErroringDB{Error: errUnconfiguredDB}
			}
			return adminAuthDB{DB: db}, nil
		}
		return cfg
	}))
	next(c)
}

// isTrustedPortUser returns true if the call happened through a trusted port.
func isTrustedPortUser(ctx context.Context) bool {
	s := auth.GetState(ctx)
	if s == nil {
		return false
	}
	_, yes := s.Method().(trustedPortAuth)
	return yes
}

// isAdmin is true if the caller is a known service admin.
//
// If the AuthDB is already configured, checks the admin group. Otherwise falls
// back to user.Superuser flag for the initial bootstrap.
func isAdmin(ctx context.Context) (bool, error) {
	yes, err := auth.IsMember(ctx, AdminGroup)
	if errors.Is(err, errUnconfiguredDB) {
		return auth.CurrentUser(ctx).Superuser, nil
	}
	return yes, err
}

// adminAutologin is middleware that ensures authenticated user is an admin.
//
// If the service has AuthDB bootstrapped already, this just checks the caller
// is in "administrators" group. Otherwise it grants access only to users that
// have appengine.runtimes.actAsAdmin Cloud IAM permission in the project.
func adminAutologin(c *router.Context, next router.Handler) {
	ctx := c.Request.Context()

	// If the call came from a trusted admin port, we skip any further auth.
	if isTrustedPortUser(ctx) {
		next(c)
		return
	}

	// Redirect anonymous users to a login page.
	if auth.CurrentIdentity(ctx) == identity.AnonymousIdentity {
		// Make the current URL relative to the host.
		destURL := *c.Request.URL
		destURL.Host = ""
		destURL.Scheme = ""
		url, err := auth.LoginURL(ctx, destURL.String())
		if err != nil {
			replyAuthError(ctx, c.Writer, "generating login URL", err)
			return
		}
		http.Redirect(c.Writer, c.Request, url, 302)
		return
	}

	// Only admins can proceed.
	switch yes, err := isAdmin(ctx); {
	case err != nil:
		replyAuthError(ctx, c.Writer, "checking group membership", err)
	case !yes:
		c.Writer.WriteHeader(http.StatusForbidden)
		templates.MustRender(ctx, c.Writer, "pages/access_denied.html", nil)
	default:
		next(c)
	}
}
