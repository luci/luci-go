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

package portal

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"

	"go.chromium.org/luci/auth/identity"

	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authdb"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/auth/service/protocol"
	"go.chromium.org/luci/server/router"
)

func TestInstallHandlers(t *testing.T) {
	unconfigured := authdb.ErroringDB{
		Error: fmt.Errorf("unconfigured"),
	}

	empty, err := authdb.NewSnapshotDB(&protocol.AuthDB{}, "", 1, false)
	if err != nil {
		t.Fatalf("Constructing AuthDB: %s", err)
	}

	configured, err := authdb.NewSnapshotDB(&protocol.AuthDB{
		Groups: []*protocol.AuthGroup{
			{
				Name:    AdminGroup,
				Members: []string{"user:admin@example.com"},
			},
		},
	}, "", 1, false)
	if err != nil {
		t.Fatalf("Constructing AuthDB: %s", err)
	}

	asUser := func(email string, superuser bool) auth.Method {
		return authtest.FakeAuth{
			User: &auth.User{
				Identity:  identity.Identity("user:" + email),
				Superuser: superuser,
				Email:     email,
			},
		}
	}

	cases := []struct {
		name         string
		method       auth.Method
		installed    authdb.DB
		wantHTTPCode int
	}{
		{
			name:         "admin_port_unconfigured",
			method:       AssumeTrustedPort,
			installed:    unconfigured,
			wantHTTPCode: 200,
		},
		{
			name:         "admin_port_configured",
			method:       AssumeTrustedPort,
			installed:    empty, // unused when the admin port is used
			wantHTTPCode: 200,
		},
		{
			name:         "non_admin_superuser_unconfigured",
			method:       asUser("non-admin@example.com", true),
			installed:    unconfigured,
			wantHTTPCode: 200, // relying on Superuser bit
		},
		{
			name:         "non_admin_superuser_configured",
			method:       asUser("non-admin@example.com", true),
			installed:    configured,
			wantHTTPCode: 403, // using the group
		},
		{
			name:         "admin_superuser_unconfigured",
			method:       asUser("admin@example.com", true),
			installed:    unconfigured,
			wantHTTPCode: 200, // relying on Superuser bit
		},
		{
			name:         "admin_superuser_configured",
			method:       asUser("admin@example.com", true),
			installed:    configured,
			wantHTTPCode: 200, // using the group
		},
		{
			name:         "non_admin_non_superuser_unconfigured",
			method:       asUser("non-admin@example.com", false),
			installed:    unconfigured,
			wantHTTPCode: 403, // relying on Superuser bit
		},
		{
			name:         "non_admin_non_superuser_configured",
			method:       asUser("non-admin@example.com", false),
			installed:    configured,
			wantHTTPCode: 403, // using the group
		},
		{
			name:         "admin_non_superuser_unconfigured",
			method:       asUser("admin@example.com", false),
			installed:    unconfigured,
			wantHTTPCode: 403, // relying on Superuser bit
		},
		{
			name:         "admin_non_superuser_configured",
			method:       asUser("admin@example.com", false),
			installed:    configured,
			wantHTTPCode: 200, // using the group
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := router.New()
			r.Use(router.NewMiddlewareChain(func(c *router.Context, next router.Handler) {
				c.Request = c.Request.WithContext(auth.Initialize(c.Request.Context(), &auth.Config{
					DBProvider: func(context.Context) (authdb.DB, error) {
						return tc.installed, nil
					},
				}))
				next(c)
			}))

			InstallHandlers(r, nil, tc.method)

			req := httptest.NewRequest("GET", "http://example.com/admin/portal", nil)
			rw := httptest.NewRecorder()
			r.ServeHTTP(rw, req)
			resp := rw.Result()
			if resp.StatusCode != tc.wantHTTPCode {
				t.Errorf("Unexpected response code: got %d, want %d", resp.StatusCode, tc.wantHTTPCode)
			}
		})
	}
}
