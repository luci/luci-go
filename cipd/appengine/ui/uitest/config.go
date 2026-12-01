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
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"go.chromium.org/luci/server/router"
)

func installConfigRoutes(r *router.Router, dataDir, appID string) {
	fileServer := http.StripPrefix("/_config", http.FileServer(http.Dir(dataDir)))

	r.GET("/_config", nil, func(c *router.Context) {
		http.Redirect(c.Writer, c.Request, "/_config/", http.StatusFound)
	})

	r.GET("/_config/*path", nil, func(c *router.Context) {
		sub := strings.TrimPrefix(c.Params.ByName("path"), "/")
		if sub == "config_set" || strings.HasPrefix(sub, "config_set/") {
			serveConfigSetRedirect(c, dataDir, appID, strings.Trim(strings.TrimPrefix(sub, "config_set"), "/"))
			return
		}
		if strings.HasSuffix(sub, ".cfg") {
			c.Writer.Header().Set("Content-Type", "text/plain; charset=utf-8")
		}
		fileServer.ServeHTTP(c.Writer, c.Request)
	})
}

func serveConfigSetRedirect(c *router.Context, dataDir, appID, cs string) {
	switch {
	case cs == "":
		http.Redirect(c.Writer, c.Request, "/_config/", http.StatusFound)

	case strings.HasPrefix(cs, "projects/"):
		proj := strings.TrimPrefix(cs, "projects/")
		if proj == "" || strings.Contains(proj, "/") || !filepath.IsLocal(proj) {
			http.NotFound(c.Writer, c.Request)
			return
		}
		projDir := filepath.Join(dataDir, "projects", proj)
		if st, err := os.Stat(projDir); err != nil || !st.IsDir() {
			http.NotFound(c.Writer, c.Request)
			return
		}
		projBase := (&url.URL{Path: "/_config/projects"}).JoinPath(proj)
		if reqPath := c.Request.URL.Query().Get("path"); reqPath != "" && filepath.IsLocal(reqPath) {
			diskPath := filepath.Join(projDir, filepath.FromSlash(reqPath))
			if st, err := os.Stat(diskPath); err == nil && !st.IsDir() {
				target := projBase.JoinPath(strings.Split(reqPath, "/")...).String()
				http.Redirect(c.Writer, c.Request, target, http.StatusFound)
				return
			}
		}
		http.Redirect(c.Writer, c.Request, projBase.String()+"/", http.StatusFound)

	case strings.HasPrefix(cs, "services/"):
		svc := strings.TrimPrefix(cs, "services/")
		if svc == "" || strings.Contains(svc, "/") || svc != appID {
			http.NotFound(c.Writer, c.Request)
			return
		}
		if c.Request.URL.Query().Get("path") == "prefixes.cfg" {
			http.Redirect(c.Writer, c.Request, "/_config/prefixes.cfg", http.StatusFound)
			return
		}
		http.Redirect(c.Writer, c.Request, "/_config/", http.StatusFound)

	default:
		http.NotFound(c.Writer, c.Request)
	}
}
