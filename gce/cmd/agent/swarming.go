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
	"io"
	"net/http"
	"os"
	"path/filepath"

	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
)

// SwarmingClient is a Swarming server client.
type SwarmingClient struct {
	// Client is the *http.Client to use to communicate with the Swarming server.
	*http.Client
	// PlatformStrategy is the platform-specific strategy to use.
	PlatformStrategy
	// server is the Swarming server URL.
	server string
}

// swrKey is the key to a *SwarmingClient in the context.
var swrKey = "swr"

// withSwarming returns a new context with the given *SwarmingClient installed.
func withSwarming(c context.Context, cli *SwarmingClient) context.Context {
	return context.WithValue(c, &swrKey, cli)
}

// getSwarming returns the *SwarmingClient installed in the current context.
func getSwarming(c context.Context) *SwarmingClient {
	return c.Value(&swrKey).(*SwarmingClient)
}

const swarmingBotZip = "swarming_bot.zip"

// fetch fetches the Swarming bot code into root under zipName.
func (s *SwarmingClient) fetch(c context.Context, root *os.Root, dir, zipName, user string) error {
	botCode := s.server + "/bot_code"
	logging.Infof(c, "downloading: %s", botCode)
	rsp, err := s.Get(botCode)
	if err != nil {
		return errors.Fmt("failed to fetch bot code: %w", err)
	}
	defer rsp.Body.Close()
	if rsp.StatusCode != http.StatusOK {
		return errors.Fmt("server returned %q", rsp.Status)
	}

	path := filepath.Join(dir, zipName)
	logging.Infof(c, "installing: %s", path)
	// 0644 allows the bot code to be read by all users.
	// Useful when SSHing to the instance.
	// O_EXCL ensures open fails if a symlink or file is created concurrently.
	out, err := root.OpenFile(zipName, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0644)
	if err != nil {
		return errors.Fmt("failed to open: %s: %w", path, err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = out.Close()
			_ = root.Remove(zipName)
		}
	}()
	if _, err := io.Copy(out, rsp.Body); err != nil {
		return errors.Fmt("failed to write: %s: %w", path, err)
	}
	if err := s.chownFile(c, out, path, user); err != nil {
		return errors.Fmt("failed to chown: %s: %w", path, err)
	}
	closed = true
	if err := out.Close(); err != nil {
		_ = root.Remove(zipName)
		return errors.Fmt("failed to close: %s: %w", path, err)
	}
	return nil
}

// Configure fetches the Swarming bot code and configures it to run on startup.
func (s *SwarmingClient) Configure(c context.Context, dir, user string, python string) error {
	if dir == "" {
		return errors.New("dir is required")
	}
	dir = filepath.Clean(dir)
	parent, leaf := filepath.Dir(dir), filepath.Base(dir)
	if leaf == "." || leaf == string(filepath.Separator) {
		return errors.Fmt("refusing to use %s: invalid directory path", dir)
	}
	// 0755 allows the directory structure to be read and listed by all users.
	// Useful when SSHing to the instance.
	if err := os.MkdirAll(parent, 0755); err != nil {
		return errors.Fmt("failed to create: %s: %w", parent, err)
	}
	parentRoot, err := os.OpenRoot(parent)
	if err != nil {
		return errors.Fmt("failed to open parent root: %s: %w", parent, err)
	}
	defer parentRoot.Close()

	if err := parentRoot.Mkdir(leaf, 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return errors.Fmt("failed to create: %s: %w", dir, err)
	}
	// (*os.Root).OpenRoot uses O_NOFOLLOW, closing the TOCTOU window on dir.
	root, err := parentRoot.OpenRoot(leaf)
	if err != nil {
		return errors.Fmt("failed to open root: %s: %w", dir, err)
	}
	defer root.Close()

	dirFile, err := root.Open(".")
	if err != nil {
		return errors.Fmt("failed to open dir: %s: %w", dir, err)
	}
	chownErr := s.chownFile(c, dirFile, dir, user)
	closeErr := dirFile.Close()
	if chownErr != nil {
		return errors.Fmt("failed to chown: %s: %w", dir, chownErr)
	}
	if closeErr != nil {
		return errors.Fmt("failed to close: %s: %w", dir, closeErr)
	}

	zip := filepath.Join(dir, swarmingBotZip)
	switch info, err := root.Lstat(swarmingBotZip); {
	case os.IsNotExist(err):
	case err != nil:
		return errors.Fmt("failed to stat: %s: %w", zip, err)
	case !info.Mode().IsRegular():
		return errors.Fmt("refusing to use %s: not a regular file (%s)", zip, info.Mode())
	default:
		logging.Infof(c, "already installed: %s", zip)
		return nil
	}
	if err := s.fetch(c, root, dir, swarmingBotZip, user); err != nil {
		return err
	}
	return s.autostart(c, zip, user, python)
}
