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

package uitest

import (
	"context"
	"html/template"
	"maps"
	"net/http"
	"net/url"
	"strings"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/router"
)

// FakeUserQueryParam is the query parameter used to set or clear the active
// logged-in user on any demo/test server route.
const FakeUserQueryParam = "fakeuser"

const fakeUserCookieName = "cipd_uidemo_fakeuser"

var fakeUserOverrideCtxKey = "cipd/ui/uitest fakeUserOverride"

type fakeUserOverride struct {
	email string // empty means explicitly anonymous
}

type fakeAuthMethod struct{}

var _ interface {
	auth.Method
	auth.UsersAPI
} = (*fakeAuthMethod)(nil)

func (*fakeAuthMethod) Authenticate(ctx context.Context, meta auth.RequestMetadata) (*auth.User, auth.Session, error) {
	var email string
	if ov, ok := ctx.Value(&fakeUserOverrideCtxKey).(*fakeUserOverride); ok {
		email = ov.email
	} else if c, err := meta.Cookie(fakeUserCookieName); err == nil && c != nil {
		email = c.Value
	}
	if email == "" {
		return nil, nil, nil
	}
	ident, err := identity.MakeIdentity("user:" + email)
	if err != nil {
		return nil, nil, err
	}
	return &auth.User{
		Identity: ident,
		Email:    email,
		Name:     email,
	}, nil, nil
}

func (*fakeAuthMethod) LoginURL(_ context.Context, dest string) (string, error) {
	return "/auth/login?r=" + url.QueryEscape(dest), nil
}

func (*fakeAuthMethod) LogoutURL(_ context.Context, dest string) (string, error) {
	return "/auth/logout?r=" + url.QueryEscape(dest), nil
}

// applyFakeUserParam inspects ?fakeuser=... on incoming requests, updates the
// session cookie for browser persistence, and attaches a request-scoped
// override so the current request immediately authenticates as that user.
func applyFakeUserParam(ctx context.Context, rw http.ResponseWriter, req *http.Request) (context.Context, error) {
	if !req.URL.Query().Has(FakeUserQueryParam) {
		return ctx, nil
	}
	raw := strings.TrimSpace(req.URL.Query().Get(FakeUserQueryParam))
	raw = strings.TrimPrefix(raw, "user:")
	if raw == "" || raw == "anonymous" || raw == string(identity.AnonymousIdentity) {
		http.SetCookie(rw, &http.Cookie{
			Name:     fakeUserCookieName,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
		})
		return context.WithValue(ctx, &fakeUserOverrideCtxKey, &fakeUserOverride{email: ""}), nil
	}
	if _, err := identity.MakeIdentity("user:" + raw); err != nil {
		return ctx, errors.Fmt("invalid %s %q: %w", FakeUserQueryParam, raw, err)
	}
	http.SetCookie(rw, &http.Cookie{
		Name:     fakeUserCookieName,
		Value:    raw,
		Path:     "/",
		HttpOnly: true,
	})
	return context.WithValue(ctx, &fakeUserOverrideCtxKey, &fakeUserOverride{email: raw}), nil
}

var loginPageTmpl = template.Must(template.New("login").Parse(`<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>CIPD Demo Login</title>
  <link href="/static/bootstrap/css/bootstrap.min.css" rel="stylesheet">
</head>
<body class="pt-4">
  <div class="container" style="max-width: 640px;">
    <h4 class="mb-3">Select Demo User</h4>
    <p class="text-muted">
      You can also append <code>?fakeuser=&lt;email&gt;</code> (or <code>?fakeuser=</code> for anonymous) to any URL.
    </p>
    <form method="GET" action="{{.DestPath}}" class="mb-4 d-flex gap-2">
      {{range $k, $vals := .DestQuery}}
        {{range $vals}}
          <input type="hidden" name="{{$k}}" value="{{.}}">
        {{end}}
      {{end}}
      <input type="text" class="form-control" name="fakeuser" placeholder="user@example.com" autofocus>
      <button type="submit" class="btn btn-primary">Login</button>
    </form>
    <h6>Preconfigured Users</h6>
    <div class="list-group mb-3">
      <a class="list-group-item list-group-item-action" href="{{.AnonHref}}">
        <code>anonymous:anonymous</code> (logged out)
      </a>
      {{range .Users}}
      <a class="list-group-item list-group-item-action" href="{{.Href}}">
        <code>{{.Email}}</code>
      </a>
      {{end}}
    </div>
  </div>
</body>
</html>`))

func installAuthRoutes(r *router.Router, knownUsers []string) {
	r.GET("/auth/logout", nil, func(c *router.Context) {
		dest := sanitizeRedirect(c.Request.URL.Query().Get("r"))
		http.SetCookie(c.Writer, &http.Cookie{
			Name:     fakeUserCookieName,
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
		})
		http.Redirect(c.Writer, c.Request, stripFakeUserParam(dest), http.StatusFound)
	})

	r.GET("/auth/login", nil, func(c *router.Context) {
		dest := sanitizeRedirect(c.Request.URL.Query().Get("r"))
		u, _ := url.Parse(dest)
		q := u.Query()
		q.Del(FakeUserQueryParam)

		type userLink struct {
			Email string
			Href  string
		}
		links := make([]userLink, len(knownUsers))
		for i, email := range knownUsers {
			links[i] = userLink{
				Email: email,
				Href:  withFakeUserParam(u.Path, q, email),
			}
		}

		c.Writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = loginPageTmpl.Execute(c.Writer, map[string]any{
			"DestPath":  u.Path,
			"DestQuery": q,
			"AnonHref":  withFakeUserParam(u.Path, q, ""),
			"Users":     links,
		})
	})
}

func sanitizeRedirect(raw string) string {
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.Contains(raw, `\`) {
		return "/"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host != "" || u.Scheme != "" {
		return "/"
	}
	return raw
}

func stripFakeUserParam(dest string) string {
	u, err := url.Parse(dest)
	if err != nil {
		return "/"
	}
	q := u.Query()
	q.Del(FakeUserQueryParam)
	u.RawQuery = q.Encode()
	return u.String()
}

func withFakeUserParam(path string, baseQuery url.Values, email string) string {
	q := maps.Clone(baseQuery)
	if q == nil {
		q = make(url.Values, 1)
	}
	q.Set(FakeUserQueryParam, email)
	return (&url.URL{Path: path, RawQuery: q.Encode()}).String()
}
