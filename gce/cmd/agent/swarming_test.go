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
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/check"
	"go.chromium.org/luci/common/testing/truth/should"
)

type fakeStrategy struct {
	chownFilePaths []string
	chownFileErrs  map[string]error
	autostartCalls [][3]string
}

func (f *fakeStrategy) autostart(_ context.Context, path, user, python string) error {
	f.autostartCalls = append(f.autostartCalls, [3]string{path, user, python})
	return nil
}

func (f *fakeStrategy) chownFile(_ context.Context, file *os.File, path, _ string) error {
	if file == nil {
		panic("chownFile called with nil *os.File")
	}
	if _, err := file.Stat(); err != nil {
		panic(fmt.Sprintf("chownFile called with invalid *os.File for %s: %v", path, err))
	}
	f.chownFilePaths = append(f.chownFilePaths, path)
	return f.chownFileErrs[path]
}

func TestSwarmingConfigure(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("installs into new directory", func(t *testing.T) {
		t.Parallel()
		const payload = "fake-bot-zip"
		downloads := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !check.That(t, r.URL.Path, should.Equal("/bot_code")) {
				http.Error(w, "unexpected path", http.StatusNotFound)
				return
			}
			downloads++
			_, _ = w.Write([]byte(payload))
		}))
		defer srv.Close()

		dir := filepath.Join(t.TempDir(), "bot")
		strat := &fakeStrategy{}
		cli := &SwarmingClient{
			Client:           srv.Client(),
			PlatformStrategy: strat,
			server:           srv.URL,
		}

		err := cli.Configure(ctx, dir, "chrome-bot", "/usr/bin/python3")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, downloads, should.Equal(1))

		zipPath := filepath.Join(dir, "swarming_bot.zip")
		got, err := os.ReadFile(zipPath)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, string(got), should.Equal(payload))
		assert.Loosely(t, strat.chownFilePaths, should.Match([]string{dir, zipPath}))
		assert.Loosely(t, strat.autostartCalls, should.Match([][3]string{{zipPath, "chrome-bot", "/usr/bin/python3"}}))
	})

	t.Run("already installed regular file", func(t *testing.T) {
		t.Parallel()
		downloads := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			downloads++
		}))
		defer srv.Close()

		dir := t.TempDir()
		zipPath := filepath.Join(dir, "swarming_bot.zip")
		assert.Loosely(t, os.WriteFile(zipPath, []byte("existing"), 0644), should.BeNil)

		strat := &fakeStrategy{}
		cli := &SwarmingClient{
			Client:           srv.Client(),
			PlatformStrategy: strat,
			server:           srv.URL,
		}

		err := cli.Configure(ctx, dir, "chrome-bot", "/usr/bin/python3")
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, downloads, should.Equal(0))
		assert.Loosely(t, strat.chownFilePaths, should.Match([]string{dir}))
		assert.Loosely(t, strat.autostartCalls, should.BeEmpty)
		got, err := os.ReadFile(zipPath)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, string(got), should.Equal("existing"))
	})

	t.Run("rejects dangling symlink for swarming_bot.zip", func(t *testing.T) {
		t.Parallel()
		downloads := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			downloads++
			_, _ = w.Write([]byte("payload"))
		}))
		defer srv.Close()

		base := t.TempDir()
		dir := filepath.Join(base, "bot")
		outside := filepath.Join(base, "outside")
		assert.Loosely(t, os.MkdirAll(dir, 0755), should.BeNil)
		assert.Loosely(t, os.MkdirAll(outside, 0755), should.BeNil)

		target := filepath.Join(outside, "created-by-agent")
		zipPath := filepath.Join(dir, "swarming_bot.zip")
		assert.Loosely(t, os.Symlink(target, zipPath), should.BeNil)

		strat := &fakeStrategy{}
		cli := &SwarmingClient{
			Client:           srv.Client(),
			PlatformStrategy: strat,
			server:           srv.URL,
		}

		err := cli.Configure(ctx, dir, "chrome-bot", "/usr/bin/python3")
		assert.Loosely(t, err, should.ErrLike("not a regular file"))
		assert.Loosely(t, downloads, should.Equal(0))
		assert.Loosely(t, strat.chownFilePaths, should.Match([]string{dir}))
		assert.Loosely(t, strat.autostartCalls, should.BeEmpty)

		_, statErr := os.Lstat(target)
		assert.Loosely(t, os.IsNotExist(statErr), should.BeTrue)
	})

	t.Run("rejects symlink to existing file", func(t *testing.T) {
		t.Parallel()
		downloads := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			downloads++
		}))
		defer srv.Close()

		base := t.TempDir()
		dir := filepath.Join(base, "bot")
		outside := filepath.Join(base, "outside")
		assert.Loosely(t, os.MkdirAll(dir, 0755), should.BeNil)
		assert.Loosely(t, os.MkdirAll(outside, 0755), should.BeNil)

		target := filepath.Join(outside, "existing")
		assert.Loosely(t, os.WriteFile(target, []byte("keep-me"), 0644), should.BeNil)
		zipPath := filepath.Join(dir, "swarming_bot.zip")
		assert.Loosely(t, os.Symlink(target, zipPath), should.BeNil)

		strat := &fakeStrategy{}
		cli := &SwarmingClient{
			Client:           srv.Client(),
			PlatformStrategy: strat,
			server:           srv.URL,
		}

		err := cli.Configure(ctx, dir, "chrome-bot", "/usr/bin/python3")
		assert.Loosely(t, err, should.ErrLike("not a regular file"))
		assert.Loosely(t, downloads, should.Equal(0))
		assert.Loosely(t, strat.autostartCalls, should.BeEmpty)
	})

	t.Run("rejects directory at swarming_bot.zip", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		zipPath := filepath.Join(dir, "swarming_bot.zip")
		assert.Loosely(t, os.MkdirAll(zipPath, 0755), should.BeNil)

		strat := &fakeStrategy{}
		cli := &SwarmingClient{
			Client:           http.DefaultClient,
			PlatformStrategy: strat,
		}

		err := cli.Configure(ctx, dir, "chrome-bot", "/usr/bin/python3")
		assert.Loosely(t, err, should.ErrLike("not a regular file"))
		assert.Loosely(t, strat.autostartCalls, should.BeEmpty)
	})

	t.Run("rejects symlink dir including trailing slash", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		realDir := filepath.Join(base, "real")
		assert.Loosely(t, os.MkdirAll(realDir, 0755), should.BeNil)
		linkDir := filepath.Join(base, "link")
		assert.Loosely(t, os.Symlink(realDir, linkDir), should.BeNil)

		for _, candidate := range []string{linkDir, linkDir + string(filepath.Separator)} {
			strat := &fakeStrategy{}
			cli := &SwarmingClient{
				Client:           http.DefaultClient,
				PlatformStrategy: strat,
			}
			err := cli.Configure(ctx, candidate, "chrome-bot", "/usr/bin/python3")
			assert.Loosely(t, err, should.ErrLike("failed to open root"))
			assert.Loosely(t, strat.chownFilePaths, should.BeEmpty)
		}
	})

	t.Run("rejects regular file dir", func(t *testing.T) {
		t.Parallel()
		fileDir := filepath.Join(t.TempDir(), "not-a-dir")
		assert.Loosely(t, os.WriteFile(fileDir, []byte("file"), 0644), should.BeNil)

		strat := &fakeStrategy{}
		cli := &SwarmingClient{
			Client:           http.DefaultClient,
			PlatformStrategy: strat,
		}
		err := cli.Configure(ctx, fileDir, "chrome-bot", "/usr/bin/python3")
		assert.Loosely(t, err, should.ErrLike("failed to open root"))
		assert.Loosely(t, strat.chownFilePaths, should.BeEmpty)
	})

	t.Run("rejects empty dir", func(t *testing.T) {
		t.Parallel()
		strat := &fakeStrategy{}
		cli := &SwarmingClient{
			Client:           http.DefaultClient,
			PlatformStrategy: strat,
		}
		err := cli.Configure(ctx, "", "chrome-bot", "/usr/bin/python3")
		assert.Loosely(t, err, should.ErrLike("dir is required"))
		assert.Loosely(t, strat.chownFilePaths, should.BeEmpty)
	})

	t.Run("rejects dangling symlink planted during fetch", func(t *testing.T) {
		t.Parallel()
		base := t.TempDir()
		dir := filepath.Join(base, "bot")
		outside := filepath.Join(base, "outside")
		assert.Loosely(t, os.MkdirAll(dir, 0755), should.BeNil)
		assert.Loosely(t, os.MkdirAll(outside, 0755), should.BeNil)

		target := filepath.Join(outside, "race-target")
		zipPath := filepath.Join(dir, "swarming_bot.zip")

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !check.NoErr(t, os.Symlink(target, zipPath)) {
				http.Error(w, "symlink failed", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte("raced-payload"))
		}))
		defer srv.Close()

		strat := &fakeStrategy{}
		cli := &SwarmingClient{
			Client:           srv.Client(),
			PlatformStrategy: strat,
			server:           srv.URL,
		}

		err := cli.Configure(ctx, dir, "chrome-bot", "/usr/bin/python3")
		assert.Loosely(t, err, should.ErrLike("failed to open"))
		assert.Loosely(t, strat.chownFilePaths, should.Match([]string{dir}))
		assert.Loosely(t, strat.autostartCalls, should.BeEmpty)

		_, statErr := os.Lstat(target)
		assert.Loosely(t, os.IsNotExist(statErr), should.BeTrue)
	})

	t.Run("removes swarming_bot.zip when write fails", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("partial"))
			conn, _, err := http.NewResponseController(w).Hijack()
			if !check.NoErr(t, err) {
				return
			}
			_ = conn.Close()
		}))
		defer srv.Close()

		dir := filepath.Join(t.TempDir(), "bot")
		zipPath := filepath.Join(dir, "swarming_bot.zip")
		strat := &fakeStrategy{}
		cli := &SwarmingClient{
			Client:           srv.Client(),
			PlatformStrategy: strat,
			server:           srv.URL,
		}

		err := cli.Configure(ctx, dir, "chrome-bot", "/usr/bin/python3")
		assert.Loosely(t, err, should.ErrLike("failed to write"))
		assert.Loosely(t, strat.chownFilePaths, should.Match([]string{dir}))
		assert.Loosely(t, strat.autostartCalls, should.BeEmpty)

		_, statErr := os.Lstat(zipPath)
		assert.Loosely(t, os.IsNotExist(statErr), should.BeTrue)
	})

	t.Run("removes swarming_bot.zip when chownFile fails", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte("fake-bot-zip"))
		}))
		defer srv.Close()

		dir := filepath.Join(t.TempDir(), "bot")
		zipPath := filepath.Join(dir, "swarming_bot.zip")
		strat := &fakeStrategy{
			chownFileErrs: map[string]error{
				zipPath: errors.New("chown boom"),
			},
		}
		cli := &SwarmingClient{
			Client:           srv.Client(),
			PlatformStrategy: strat,
			server:           srv.URL,
		}

		err := cli.Configure(ctx, dir, "chrome-bot", "/usr/bin/python3")
		assert.Loosely(t, err, should.ErrLike("failed to chown"))
		assert.Loosely(t, strat.chownFilePaths, should.Match([]string{dir, zipPath}))
		assert.Loosely(t, strat.autostartCalls, should.BeEmpty)

		_, statErr := os.Lstat(zipPath)
		assert.Loosely(t, os.IsNotExist(statErr), should.BeTrue)
	})

	t.Run("fails on non-200 HTTP response without creating swarming_bot.zip", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "upstream error", http.StatusInternalServerError)
		}))
		defer srv.Close()

		dir := filepath.Join(t.TempDir(), "bot")
		zipPath := filepath.Join(dir, "swarming_bot.zip")
		strat := &fakeStrategy{}
		cli := &SwarmingClient{
			Client:           srv.Client(),
			PlatformStrategy: strat,
			server:           srv.URL,
		}

		err := cli.Configure(ctx, dir, "chrome-bot", "/usr/bin/python3")
		assert.Loosely(t, err, should.ErrLike("server returned"))
		assert.Loosely(t, strat.chownFilePaths, should.Match([]string{dir}))
		assert.Loosely(t, strat.autostartCalls, should.BeEmpty)

		_, statErr := os.Lstat(zipPath)
		assert.Loosely(t, os.IsNotExist(statErr), should.BeTrue)
	})
}
