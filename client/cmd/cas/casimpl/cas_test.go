// Copyright 2020 The LUCI Authors.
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

package casimpl

import (
	"context"
	"crypto"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"

	"github.com/bazelbuild/remote-apis-sdks/go/pkg/client"
	"github.com/bazelbuild/remote-apis-sdks/go/pkg/fakes"

	"go.chromium.org/luci/common/data/caching/cache"
	"go.chromium.org/luci/common/data/embeddedkvs"
	"go.chromium.org/luci/common/testing/testfs"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

type testAuthFlags struct {
	testEnv *fakes.TestEnv
}

func (af *testAuthFlags) Register(_ *flag.FlagSet) {}

func (af *testAuthFlags) Parse() error { return nil }

func (af *testAuthFlags) NewRBEClient(ctx context.Context, _ string, _ string, _ bool, opts ...client.Opt) (*client.Client, error) {
	cl, err := af.testEnv.Server.NewTestClient(ctx)
	if err != nil {
		return nil, err
	}
	for _, opt := range opts {
		opt.Apply(cl)
	}
	return cl, nil
}

func TestArchiveDownload(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	largeFile := string(make([]byte, smallFileThreshold+1))
	layout := map[string]string{
		"a":          "a",
		"b/c":        "bc",
		"large_file": largeFile,
		"empty/":     "",
	}

	setup := func(t *testing.T) (downloadRun, func(testing.TB)) {
		t.Helper()
		testEnv, cleanup := fakes.NewTestEnv(t)
		t.Cleanup(cleanup)

		uploaded := t.TempDir()
		assert.Loosely(t, testfs.Build(uploaded, layout), should.BeNil)

		var ar archiveRun
		ar.commonFlags.Init(&testAuthFlags{testEnv: testEnv})
		ar.dumpDigest = filepath.Join(t.TempDir(), "digest")
		assert.Loosely(t, ar.paths.Set(uploaded+":."), should.BeNil)
		assert.Loosely(t, ar.doArchive(ctx), should.BeNil)

		digest, err := os.ReadFile(ar.dumpDigest)
		assert.Loosely(t, err, should.BeNil)

		var dr downloadRun
		dr.commonFlags.Init(&testAuthFlags{testEnv: testEnv})
		dr.digest = string(digest)
		dr.dir = t.TempDir()

		check := func(t testing.TB) {
			t.Helper()
			downloaded, err := testfs.Collect(dr.dir)
			assert.Loosely(t, err, should.BeNil, truth.LineContext())
			assert.Loosely(t, downloaded, should.Match(layout), truth.LineContext())
		}
		return dr, check
	}

	t.Run("use cache", func(t *testing.T) {
		dr, check := setup(t)
		dr.kvs = filepath.Join(t.TempDir(), "kvs")
		dr.cacheDir = filepath.Join(t.TempDir(), "cache")
		err := dr.doDownload(ctx)
		assert.Loosely(t, err, should.BeNil)
		check(t)

		// Re-downloading into the same non-empty directory hits diskcache.Hardlink
		// and KVS without failing on existing destination files.
		err = dr.doDownload(ctx)
		assert.Loosely(t, err, should.BeNil)

		kvs, err := embeddedkvs.New(ctx, dr.kvs)
		assert.Loosely(t, err, should.BeNil)
		defer func() {
			assert.Loosely(t, kvs.Close(), should.BeNil)
		}()

		var keys, values []string
		assert.Loosely(t, kvs.ForEach(func(key string, value []byte) error {
			keys = append(keys, key)
			values = append(values, string(value))
			return nil
		}), should.BeNil)

		sha256hex := func(value string) string {
			h := sha256.Sum256([]byte(value))
			return hex.EncodeToString(h[:])
		}

		assert.Loosely(t, keys, should.Match([]string{
			sha256hex("bc"),
			sha256hex("a"),
		}))
		assert.Loosely(t, values, should.Match([]string{"bc", "a"}))

		diskcache, err := cache.New(dr.cachePolicies, dr.cacheDir, crypto.SHA256)
		assert.Loosely(t, err, should.BeNil)
		defer func() {
			assert.Loosely(t, diskcache.Close(), should.BeNil)
		}()
		assert.Loosely(t, diskcache.Touch(cache.HexDigest(sha256hex(largeFile))), should.BeTrue)
		check(t)
	})

	t.Run("not use cache", func(t *testing.T) {
		dr, check := setup(t)
		// do not set kvs.
		err := dr.doDownload(ctx)
		assert.Loosely(t, err, should.BeNil)
		check(t)
	})

	t.Run("cache init failure writes dumpJSON", func(t *testing.T) {
		dr, _ := setup(t)
		filePath := filepath.Join(t.TempDir(), "not_a_dir")
		assert.Loosely(t, os.WriteFile(filePath, []byte("data"), 0600), should.BeNil)
		dumpJSON := filepath.Join(t.TempDir(), "exit.json")

		dr.cacheDir = filePath
		dr.dumpJSON = dumpJSON
		err := dr.doDownload(ctx)
		assert.Loosely(t, err, should.NotBeNil)

		data, err := os.ReadFile(dumpJSON)
		assert.Loosely(t, err, should.BeNil)

		var result struct {
			Result string `json:"result"`
		}
		assert.Loosely(t, json.Unmarshal(data, &result), should.BeNil)
		assert.Loosely(t, result.Result, should.Equal("io_error"))
	})
}
