// Copyright 2018 The LUCI Authors.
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
	"os"
)

// PlatformStrategy is a platform-specific strategy.
type PlatformStrategy interface {
	// autostart configures the given Swarming bot code to be executed by
	// the given python on startup for the given user, then starts
	// the Swarming bot process.
	autostart(context.Context, string, string, string) error
	// chownFile modifies the given open file or directory to be owned by the
	// given user without following symbolic links. On Windows, WindowsStrategy
	// currently falls back to path-based icacls /L, which still has a TOCTOU
	// window if the target directory is controlled by an untrusted user; see
	// the TODO in windows.go.
	chownFile(context.Context, *os.File, string, string) error
}
