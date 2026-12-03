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

package main

import (
	"context"

	cloudds "cloud.google.com/go/datastore"
	"google.golang.org/api/option"

	"go.chromium.org/luci/auth"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/gae/impl/cloud"
)

func initDatastore(ctx context.Context, opts options) (context.Context, func() error, error) {
	authOpts, err := opts.authFlags.Options()
	if err != nil {
		return nil, nil, errors.Fmt("bad auth options: %w", err)
	}

	ts, err := auth.NewAuthenticator(ctx, auth.SilentLogin, authOpts).TokenSource()
	switch {
	case err == auth.ErrLoginRequired:
		return nil, nil, errors.Fmt("need to login:\n$ %s", authOpts.LoginCommandHint())
	case err != nil:
		return nil, nil, errors.Fmt("initializing auth token source: %w", err)
	}

	client, err := cloudds.NewClient(ctx, opts.cloudProject, option.WithTokenSource(ts))
	if err != nil {
		return nil, nil, errors.Fmt("initializing datastore client: %w", err)
	}

	ctx = (&cloud.ConfigLite{
		ProjectID: opts.cloudProject,
		DS:        client,
	}).Use(ctx)
	return ctx, client.Close, nil
}
