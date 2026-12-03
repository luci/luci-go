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
	"fmt"
	"strings"

	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
)

type principal interface {
	asPrincipalString() string
}

type userPrincipal string

func (u userPrincipal) asPrincipalString() string { return fmt.Sprintf("user:%s", u) }

type groupPrincipal string

func (u groupPrincipal) asPrincipalString() string { return fmt.Sprintf("group:%s", u) }

func principalFromStr(ctx context.Context, p string) principal {
	if p == "anonymous:anonymous" {
		return groupPrincipal("all")
	}

	if group, ok := strings.CutPrefix(p, "group:"); ok {
		if group == "" {
			panic(errors.Fmt("empty group name in principal %q", p))
		}
		return groupPrincipal(group)
	}

	if user, ok := strings.CutPrefix(p, "user:"); ok {
		if user == "" {
			panic(errors.Fmt("empty user email in principal %q", p))
		}
		return userPrincipal(user)
	}

	logging.Warningf(ctx, "ignoring principal %q", p)
	return nil
}
