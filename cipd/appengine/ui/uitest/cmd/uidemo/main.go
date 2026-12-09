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

// Binary uidemo runs a standalone local CIPD Web UI server backed by in-memory
// storage seeded from cipd/appengine/ui/uitest/testdata.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.chromium.org/luci/server/cfgcache"

	"go.chromium.org/luci/cipd/appengine/ui/uitest"
)

func main() {
	addr := flag.String("http-addr", "127.0.0.1:8080", "HTTP listen address")
	dataDir := flag.String("data-dir", uitest.DefaultDataDir(), "Path to fixture testdata directory")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	env, err := uitest.New(ctx, &uitest.Options{
		DataDir:         *dataDir,
		ReloadTemplates: true,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to initialize demo server: %v\n", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr:              *addr,
		Handler:           env.Handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := env.RefreshConfigs(ctx); err != nil && !errors.Is(err, context.Canceled) {
					fmt.Fprintf(os.Stderr, "failed to refresh configs: %v\n", err)
				}
			}
		}
	}()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	fmt.Printf("CIPD UI demo server listening on http://%s\n", *addr)
	fmt.Printf("Browse testdata files at http://%s/_config/\n", *addr)
	fmt.Printf("View cfgcache status at http://%s%s\n", *addr, cfgcache.StatusPagePath)
	fmt.Printf("Switch user on any route via ?%s=<email> or visit http://%s/auth/login\n", uitest.FakeUserQueryParam, *addr)
	if len(env.KnownUsers) > 0 {
		fmt.Printf("Configured users: %v\n", env.KnownUsers)
	}

	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		fmt.Fprintf(os.Stderr, "HTTP server error: %v\n", err)
		os.Exit(1)
	}
}
