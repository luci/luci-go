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

package casimpl

import (
	"crypto"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/bazelbuild/remote-apis-sdks/go/pkg/client"
	"github.com/bazelbuild/remote-apis-sdks/go/pkg/digest"
	"github.com/bazelbuild/remote-apis-sdks/go/pkg/fakes"
	repb "github.com/bazelbuild/remote-apis/build/bazel/remote/execution/v2"

	"go.chromium.org/luci/common/data/caching/cache"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/check"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestPathValidation(t *testing.T) {
	t.Parallel()

	root := filepath.Join(string(filepath.Separator), "tmp", "download_root")

	t.Run(`Valid relative paths`, func(t *testing.T) {
		assert.NoErr(t, checkContained(root, filepath.Join(root, "file.txt")))
		assert.NoErr(t, checkContained(root, filepath.Join(root, "a", "b", "c.txt")))
		assert.NoErr(t, validateOutputPath(root, "file.txt", &client.TreeOutput{}))
		assert.NoErr(t, validateOutputPath(root, "a/b/c.txt", &client.TreeOutput{}))
		assert.NoErr(t, validateOutputPath(root, "a/../b/c.txt", &client.TreeOutput{}))
		if runtime.GOOS == "windows" {
			assert.NoErr(t, validateOutputPath(root, "a\\b\\c.txt", &client.TreeOutput{}))
			assert.NoErr(t, validateOutputPath(root, "a\\..\\b\\c.txt", &client.TreeOutput{}))
		}
	})

	t.Run(`Empty directory at root`, func(t *testing.T) {
		assert.NoErr(t, validateOutputPath(root, "", &client.TreeOutput{IsEmptyDirectory: true}))
		assert.NoErr(t, validateOutputPath(root, ".", &client.TreeOutput{IsEmptyDirectory: true}))
	})

	t.Run(`File resolving to root is rejected`, func(t *testing.T) {
		assert.ErrIsLike(t, validateOutputPath(root, "", &client.TreeOutput{IsEmptyDirectory: false}), "resolves to destination root")
		assert.ErrIsLike(t, validateOutputPath(root, ".", &client.TreeOutput{IsEmptyDirectory: false}), "resolves to destination root")
	})

	t.Run(`Traversal paths rejected`, func(t *testing.T) {
		assert.ErrIsLike(t, checkContained(root, filepath.Join(root, "..")), "escapes root")
		assert.ErrIsLike(t, checkContained(root, filepath.Join(root, "..", "escaped")), "escapes root")
		assert.ErrIsLike(t, validateOutputPath(root, "..", &client.TreeOutput{}), "directory traversal")
		assert.ErrIsLike(t, validateOutputPath(root, "../escaped.txt", &client.TreeOutput{}), "directory traversal")
		assert.ErrIsLike(t, validateOutputPath(root, "../../escaped.txt", &client.TreeOutput{}), "directory traversal")
		assert.ErrIsLike(t, validateOutputPath(root, "a/../../escaped.txt", &client.TreeOutput{}), "directory traversal")
		if runtime.GOOS == "windows" {
			assert.ErrIsLike(t, validateOutputPath(root, "..\\escaped.txt", &client.TreeOutput{}), "directory traversal")
			assert.ErrIsLike(t, validateOutputPath(root, "..\\..\\escaped.txt", &client.TreeOutput{}), "directory traversal")
			assert.ErrIsLike(t, validateOutputPath(root, "a\\..\\..\\escaped.txt", &client.TreeOutput{}), "directory traversal")
		}
	})

	t.Run(`Absolute paths rejected`, func(t *testing.T) {
		assert.ErrIsLike(t, validateOutputPath(root, "/etc/passwd", &client.TreeOutput{}), "absolute or contains volume name")
		if runtime.GOOS == "windows" {
			assert.ErrIsLike(t, validateOutputPath(root, "\\Windows\\System32", &client.TreeOutput{}), "absolute or contains volume name")
			assert.ErrIsLike(t, validateOutputPath(root, "C:\\foo", &client.TreeOutput{}), "absolute or contains volume name")
			assert.ErrIsLike(t, validateOutputPath(root, "C:/foo", &client.TreeOutput{}), "absolute or contains volume name")
		}
	})

	t.Run(`Mismatched output path rejected`, func(t *testing.T) {
		check.NoErr(t, validateOutputPath(root, "a/b.txt", &client.TreeOutput{Path: "a/b.txt"}))
		check.NoErr(t, validateOutputPath(root, "a/b.txt", nil))
		check.ErrIsLike(t, validateOutputPath(root, "a/b.txt", &client.TreeOutput{Path: "a/c.txt"}), "mismatched output path")
	})
}

func readDumpJSONResult(t testing.TB, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read dump-json: %v", err)
	}
	var res struct {
		Result string `json:"result"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatalf("failed to unmarshal dump-json: %v", err)
	}
	return res.Result
}

func TestDownloadPathTraversal(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (*fakes.TestEnv, *client.Client, string, func(testing.TB)) {
		t.Helper()
		testEnv, cleanup := fakes.NewTestEnv(t)
		t.Cleanup(cleanup)

		c, err := testEnv.Server.NewTestClient(t.Context())
		assert.NoErr(t, err)

		testParentDir := t.TempDir()
		downloadDir := filepath.Join(testParentDir, "download_target")
		assert.NoErr(t, os.Mkdir(downloadDir, 0o700))

		verifyNoEscape := func(t testing.TB) {
			t.Helper()
			entries, err := os.ReadDir(testParentDir)
			assert.NoErr(t, err)
			names := make([]string, 0, len(entries))
			for _, e := range entries {
				names = append(names, e.Name())
			}
			assert.That(t, names, should.Match([]string{"download_target"}))
		}
		return testEnv, c, downloadDir, verifyNoEscape
	}

	t.Run(`Reject DirectoryNode with ".." name`, func(t *testing.T) {
		testEnv, c, downloadDir, verifyNoEscape := setup(t)
		childDir := &repb.Directory{}
		childDg, err := c.WriteProto(t.Context(), childDir)
		assert.NoErr(t, err)

		rootDir := &repb.Directory{
			Directories: []*repb.DirectoryNode{
				{
					Name:   "..",
					Digest: childDg.ToProto(),
				},
			},
		}
		rootDg, err := c.WriteProto(t.Context(), rootDir)
		assert.NoErr(t, err)

		dumpJSONPath := filepath.Join(t.TempDir(), "dump.json")
		dr := downloadRun{
			digest:   rootDg.String(),
			dir:      downloadDir,
			dumpJSON: dumpJSONPath,
		}
		dr.commonFlags.Init(&testAuthFlags{testEnv: testEnv})

		err = dr.doDownload(t.Context())
		assert.ErrIsLike(t, err, "in CAS tree")
		assert.That(t, readDumpJSONResult(t, dumpJSONPath), should.Equal("arguments_invalid"))
		verifyNoEscape(t)
	})

	t.Run(`Reject FileNode with "../../escaped.txt"`, func(t *testing.T) {
		testEnv, c, downloadDir, verifyNoEscape := setup(t)
		blob := []byte("malicious file content")
		blobDg, err := c.WriteBlob(t.Context(), blob)
		assert.NoErr(t, err)

		rootDir := &repb.Directory{
			Files: []*repb.FileNode{
				{
					Name:   "../../escaped.txt",
					Digest: blobDg.ToProto(),
				},
			},
		}
		rootDg, err := c.WriteProto(t.Context(), rootDir)
		assert.NoErr(t, err)

		dumpJSONPath := filepath.Join(t.TempDir(), "dump.json")
		dr := downloadRun{
			digest:   rootDg.String(),
			dir:      downloadDir,
			dumpJSON: dumpJSONPath,
		}
		dr.commonFlags.Init(&testAuthFlags{testEnv: testEnv})

		err = dr.doDownload(t.Context())
		assert.ErrIsLike(t, err, "in CAS tree")
		assert.That(t, readDumpJSONResult(t, dumpJSONPath), should.Equal("arguments_invalid"))
		verifyNoEscape(t)
	})

	t.Run(`Reject FileNode with leading slash or absolute path`, func(t *testing.T) {
		testEnv, c, downloadDir, verifyNoEscape := setup(t)
		blob := []byte("malicious file content")
		blobDg, err := c.WriteBlob(t.Context(), blob)
		assert.NoErr(t, err)

		rootDir := &repb.Directory{
			Files: []*repb.FileNode{
				{
					Name:   "/escaped_abs.txt",
					Digest: blobDg.ToProto(),
				},
			},
		}
		rootDg, err := c.WriteProto(t.Context(), rootDir)
		assert.NoErr(t, err)

		dumpJSONPath := filepath.Join(t.TempDir(), "dump.json")
		dr := downloadRun{
			digest:   rootDg.String(),
			dir:      downloadDir,
			dumpJSON: dumpJSONPath,
		}
		dr.commonFlags.Init(&testAuthFlags{testEnv: testEnv})

		err = dr.doDownload(t.Context())
		assert.ErrIsLike(t, err, "in CAS tree")
		assert.That(t, readDumpJSONResult(t, dumpJSONPath), should.Equal("arguments_invalid"))
		verifyNoEscape(t)
	})

	t.Run(`Reject mixed duplicate digest payload aiming to bypass checks via copyFiles`, func(t *testing.T) {
		testEnv, c, downloadDir, verifyNoEscape := setup(t)
		blob := []byte("duplicate shared content")
		blobDg, err := c.WriteBlob(t.Context(), blob)
		assert.NoErr(t, err)

		rootDir := &repb.Directory{
			Files: []*repb.FileNode{
				{
					Name:   "good.txt",
					Digest: blobDg.ToProto(),
				},
				{
					Name:   "../../escaped_dup.txt",
					Digest: blobDg.ToProto(),
				},
			},
		}
		rootDg, err := c.WriteProto(t.Context(), rootDir)
		assert.NoErr(t, err)

		dumpJSONPath := filepath.Join(t.TempDir(), "dump.json")
		dr := downloadRun{
			digest:   rootDg.String(),
			dir:      downloadDir,
			dumpJSON: dumpJSONPath,
		}
		dr.commonFlags.Init(&testAuthFlags{testEnv: testEnv})

		err = dr.doDownload(t.Context())
		assert.ErrIsLike(t, err, "in CAS tree")
		assert.That(t, readDumpJSONResult(t, dumpJSONPath), should.Equal("arguments_invalid"))
		verifyNoEscape(t)
	})

	t.Run(`Reject SymlinkNode targeting outside root`, func(t *testing.T) {
		testEnv, c, downloadDir, verifyNoEscape := setup(t)
		rootDir := &repb.Directory{
			Symlinks: []*repb.SymlinkNode{
				{
					Name:   "../evil_symlink",
					Target: "some_target",
				},
			},
		}
		rootDg, err := c.WriteProto(t.Context(), rootDir)
		assert.NoErr(t, err)

		dumpJSONPath := filepath.Join(t.TempDir(), "dump.json")
		dr := downloadRun{
			digest:   rootDg.String(),
			dir:      downloadDir,
			dumpJSON: dumpJSONPath,
		}
		dr.commonFlags.Init(&testAuthFlags{testEnv: testEnv})

		err = dr.doDownload(t.Context())
		assert.ErrIsLike(t, err, "in CAS tree")
		assert.That(t, readDumpJSONResult(t, dumpJSONPath), should.Equal("arguments_invalid"))
		verifyNoEscape(t)
	})
}

func TestSinkHardening(t *testing.T) {
	t.Parallel()

	setupDir := func(t *testing.T) (string, string, *os.Root) {
		t.Helper()
		testParentDir := t.TempDir()
		downloadDir := filepath.Join(testParentDir, "download_target")
		assert.NoErr(t, os.Mkdir(downloadDir, 0o700))
		root, err := os.OpenRoot(downloadDir)
		assert.NoErr(t, err)
		t.Cleanup(func() { _ = root.Close() })
		return testParentDir, downloadDir, root
	}

	t.Run(`createDirectories rejects escaping paths`, func(t *testing.T) {
		verifyParent := func(t *testing.T, testParentDir string) {
			t.Helper()
			entries, err := os.ReadDir(testParentDir)
			assert.NoErr(t, err)
			assert.That(t, len(entries), should.Equal(1))
			assert.That(t, entries[0].Name(), should.Equal("download_target"))
		}

		t.Run(`empty directory`, func(t *testing.T) {
			testParentDir, _, root := setupDir(t)
			outputs := map[string]*client.TreeOutput{
				"../evil_dir": {IsEmptyDirectory: true},
			}
			err := createDirectories(t.Context(), root, outputs)
			assert.ErrIsLike(t, err, "escapes root")
			verifyParent(t, testParentDir)
		})

		t.Run(`file parent directory`, func(t *testing.T) {
			testParentDir, _, root := setupDir(t)
			outputs := map[string]*client.TreeOutput{
				"../evil_dir/file.txt": {IsEmptyDirectory: false},
			}
			err := createDirectories(t.Context(), root, outputs)
			assert.ErrIsLike(t, err, "escapes root")
			verifyParent(t, testParentDir)
		})

		t.Run(`pre-existing symlink directory`, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("creating symlinks requires elevated privileges or Developer Mode on Windows")
			}
			testParentDir, downloadDir, root := setupDir(t)
			assert.NoErr(t, os.Symlink("..", filepath.Join(downloadDir, "a")))
			outputs := map[string]*client.TreeOutput{
				"a/sub/file.txt": {IsEmptyDirectory: false},
			}
			err := createDirectories(t.Context(), root, outputs)
			assert.ErrIsLike(t, err, "is not a directory")
			verifyParent(t, testParentDir)
		})
	})

	t.Run(`copyFiles rejects escaping paths`, func(t *testing.T) {
		d := digest.Digest{Hash: "abc", Size: 10}

		t.Run(`escaped dst`, func(t *testing.T) {
			_, _, root := setupDir(t)
			dsts := []*client.TreeOutput{
				{Path: "../evil_dst.txt", Digest: d},
			}
			srcs := map[digest.Digest]*client.TreeOutput{
				d: {Path: "good_src.txt", Digest: d},
			}
			err := copyFiles(t.Context(), dsts, srcs, root)
			assert.ErrIsLike(t, err, "escapes root")
		})

		t.Run(`escaped src`, func(t *testing.T) {
			_, _, root := setupDir(t)
			dsts := []*client.TreeOutput{
				{Path: "good_dst.txt", Digest: d},
			}
			srcs := map[digest.Digest]*client.TreeOutput{
				d: {Path: "../evil_src.txt", Digest: d},
			}
			err := copyFiles(t.Context(), dsts, srcs, root)
			assert.ErrIsLike(t, err, "escapes root")
		})

		t.Run(`symlink parent in dst`, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("creating symlinks requires elevated privileges or Developer Mode on Windows")
			}
			testParentDir, downloadDir, root := setupDir(t)
			assert.NoErr(t, os.WriteFile(filepath.Join(downloadDir, "good_src.txt"), []byte("payload"), 0o600))
			assert.NoErr(t, os.Symlink("..", filepath.Join(downloadDir, "a")))
			dsts := []*client.TreeOutput{
				{Path: "a/escaped.txt", Digest: d},
			}
			srcs := map[digest.Digest]*client.TreeOutput{
				d: {Path: "good_src.txt", Digest: d},
			}
			err := copyFiles(t.Context(), dsts, srcs, root)
			assert.ErrIsLike(t, err, "escapes")
			_, statErr := os.Lstat(filepath.Join(testParentDir, "escaped.txt"))
			assert.That(t, os.IsNotExist(statErr), should.BeTrue, truth.Explain("statErr=%v", statErr))
		})
	})

	t.Run(`cacheOutputFiles rejects symlink parent`, func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("creating symlinks requires elevated privileges or Developer Mode on Windows")
		}
		testParentDir, downloadDir, root := setupDir(t)
		secret := []byte("outside secret")
		assert.NoErr(t, os.WriteFile(filepath.Join(testParentDir, "secret.txt"), secret, 0o600))
		assert.NoErr(t, os.Symlink("..", filepath.Join(downloadDir, "a")))

		diskcache, err := cache.New(cache.Policies{}, filepath.Join(t.TempDir(), "cache"), crypto.SHA256)
		assert.NoErr(t, err)
		t.Cleanup(func() { _ = diskcache.Close() })

		dg := digest.NewFromBlob(secret)
		outputs := map[digest.Digest]*client.TreeOutput{
			dg: {Path: "a/secret.txt", Digest: dg},
		}
		err = cacheOutputFiles(t.Context(), diskcache, nil, root, outputs)
		assert.ErrIsLike(t, err, "escapes")
		assert.That(t, diskcache.Touch(cache.HexDigest(dg.Hash)), should.BeFalse)
	})
}

func isCaseInsensitiveFS(t testing.TB) bool {
	t.Helper()
	probeDir := t.TempDir()
	assert.NoErr(t, os.WriteFile(filepath.Join(probeDir, "caseprobe"), []byte("x"), 0o600), truth.LineContext())
	_, err := os.Lstat(filepath.Join(probeDir, "CASEPROBE"))
	return err == nil
}

func TestDownloadSymlinkParentTraversal(t *testing.T) {
	t.Parallel()

	type env struct {
		testEnv     *fakes.TestEnv
		client      *client.Client
		parentDir   string
		outsideFile string
		downloadDir string
	}
	setup := func(t *testing.T) env {
		t.Helper()
		testEnv, cleanup := fakes.NewTestEnv(t)
		t.Cleanup(cleanup)

		c, err := testEnv.Server.NewTestClient(t.Context())
		assert.NoErr(t, err, truth.LineContext())

		parentDir := t.TempDir()
		outsideFile := filepath.Join(parentDir, "victim.txt")
		assert.NoErr(t, os.WriteFile(outsideFile, []byte("original"), 0o600), truth.LineContext())

		downloadDir := filepath.Join(parentDir, "download_target")
		assert.NoErr(t, os.Mkdir(downloadDir, 0o700), truth.LineContext())
		return env{
			testEnv:     testEnv,
			client:      c,
			parentDir:   parentDir,
			outsideFile: outsideFile,
			downloadDir: downloadDir,
		}
	}
	runDownload := func(t *testing.T, e env, dg digest.Digest, dir, cacheDir, kvsDir string) (error, string) {
		t.Helper()
		dumpJSONPath := filepath.Join(t.TempDir(), "dump.json")
		dr := downloadRun{
			digest:   dg.String(),
			dir:      dir,
			cacheDir: cacheDir,
			kvs:      kvsDir,
			dumpJSON: dumpJSONPath,
		}
		dr.commonFlags.Init(&testAuthFlags{testEnv: e.testEnv})
		return dr.doDownload(t.Context()), dumpJSONPath
	}
	verifyVictimIntact := func(t testing.TB, outsideFile string) {
		t.Helper()
		got, err := os.ReadFile(outsideFile)
		if check.NoErr(t, err, truth.LineContext()) {
			check.That(t, string(got), should.Equal("original"), truth.LineContext())
		}
	}
	skipSymlinkOnWindows := func(t *testing.T) {
		t.Helper()
		if runtime.GOOS == "windows" {
			t.Skip("creating symlinks requires elevated privileges or Developer Mode on Windows")
		}
	}

	t.Run(`Reject single-tree symlink plus slash child`, func(t *testing.T) {
		t.Parallel()
		e := setup(t)
		blobDg, err := e.client.WriteBlob(t.Context(), []byte("attacker"))
		assert.NoErr(t, err)

		rootDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files: []*repb.FileNode{
				{Name: "0good", Digest: blobDg.ToProto()},
				{Name: "a/victim.txt", Digest: blobDg.ToProto(), IsExecutable: true},
			},
			Symlinks: []*repb.SymlinkNode{
				{Name: "a", Target: ".."},
				{Name: "a/planted_link", Target: "/etc/passwd"},
			},
		})
		assert.NoErr(t, err)

		err, dumpJSON := runDownload(t, e, rootDg, e.downloadDir, "", "")
		if check.ErrIsLike(t, err, "is a directory") {
			check.That(t, readDumpJSONResult(t, dumpJSON), should.Equal("io_error"))
		}
		verifyVictimIntact(t, e.outsideFile)
		_, statErr := os.Lstat(filepath.Join(e.parentDir, "planted_link"))
		check.That(t, os.IsNotExist(statErr), should.BeTrue, truth.Explain("statErr=%v", statErr))
	})

	t.Run(`Reject single-tree duplicate symlink and directory name`, func(t *testing.T) {
		t.Parallel()
		e := setup(t)
		blobDg, err := e.client.WriteBlob(t.Context(), []byte("attacker"))
		assert.NoErr(t, err)
		subDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files: []*repb.FileNode{{Name: "victim.txt", Digest: blobDg.ToProto(), IsExecutable: true}},
		})
		assert.NoErr(t, err)
		rootDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files:       []*repb.FileNode{{Name: "0good", Digest: blobDg.ToProto()}},
			Symlinks:    []*repb.SymlinkNode{{Name: "a", Target: ".."}},
			Directories: []*repb.DirectoryNode{{Name: "a", Digest: subDg.ToProto()}},
		})
		assert.NoErr(t, err)

		err, dumpJSON := runDownload(t, e, rootDg, e.downloadDir, "", "")
		if check.ErrIsLike(t, err, "is a directory") {
			check.That(t, readDumpJSONResult(t, dumpJSON), should.Equal("io_error"))
		}
		verifyVictimIntact(t, e.outsideFile)
	})

	t.Run(`Reject single-tree symlink parent containing only a symlink`, func(t *testing.T) {
		t.Parallel()
		e := setup(t)
		subDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Symlinks: []*repb.SymlinkNode{{Name: "planted_link", Target: "target"}},
		})
		assert.NoErr(t, err)
		rootDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Symlinks:    []*repb.SymlinkNode{{Name: "a", Target: ".."}},
			Directories: []*repb.DirectoryNode{{Name: "a", Digest: subDg.ToProto()}},
		})
		assert.NoErr(t, err)

		err, dumpJSON := runDownload(t, e, rootDg, e.downloadDir, "", "")
		if check.ErrIsLike(t, err, "is a directory") {
			check.That(t, readDumpJSONResult(t, dumpJSON), should.Equal("io_error"))
		}
		_, statErr := os.Lstat(filepath.Join(e.parentDir, "planted_link"))
		check.That(t, os.IsNotExist(statErr), should.BeTrue, truth.Explain("statErr=%v", statErr))
	})

	t.Run(`Handle case-folded symlink and directory collision`, func(t *testing.T) {
		t.Parallel()
		caseInsensitive := isCaseInsensitiveFS(t)
		if !caseInsensitive {
			skipSymlinkOnWindows(t)
		}
		e := setup(t)
		blobDg, err := e.client.WriteBlob(t.Context(), []byte("attacker"))
		assert.NoErr(t, err)
		subDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files: []*repb.FileNode{{Name: "victim.txt", Digest: blobDg.ToProto(), IsExecutable: true}},
		})
		assert.NoErr(t, err)
		rootDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files:       []*repb.FileNode{{Name: "0good", Digest: blobDg.ToProto()}},
			Symlinks:    []*repb.SymlinkNode{{Name: "A", Target: ".."}},
			Directories: []*repb.DirectoryNode{{Name: "a", Digest: subDg.ToProto()}},
		})
		assert.NoErr(t, err)

		err, dumpJSON := runDownload(t, e, rootDg, e.downloadDir, "", "")
		if caseInsensitive {
			if check.ErrIsLike(t, err, "is a directory") {
				check.That(t, readDumpJSONResult(t, dumpJSON), should.Equal("io_error"))
			}
		} else if check.NoErr(t, err) {
			got, rerr := os.ReadFile(filepath.Join(e.downloadDir, "a", "victim.txt"))
			assert.NoErr(t, rerr)
			check.That(t, string(got), should.Equal("attacker"))
		}
		verifyVictimIntact(t, e.outsideFile)
	})

	t.Run(`Handle cross-directory case-folded symlink ancestor`, func(t *testing.T) {
		t.Parallel()
		caseInsensitive := isCaseInsensitiveFS(t)
		if !caseInsensitive {
			skipSymlinkOnWindows(t)
		}
		e := setup(t)
		blobDg, err := e.client.WriteBlob(t.Context(), []byte("attacker"))
		assert.NoErr(t, err)
		symDirDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Symlinks: []*repb.SymlinkNode{{Name: "A", Target: "../.."}},
		})
		assert.NoErr(t, err)
		nestedDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files: []*repb.FileNode{{Name: "victim.txt", Digest: blobDg.ToProto()}},
		})
		assert.NoErr(t, err)
		fileParentDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Directories: []*repb.DirectoryNode{{Name: "a", Digest: nestedDg.ToProto()}},
		})
		assert.NoErr(t, err)
		rootDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files: []*repb.FileNode{{Name: "0good", Digest: blobDg.ToProto()}},
			Directories: []*repb.DirectoryNode{
				{Name: "Sub", Digest: symDirDg.ToProto()},
				{Name: "sub", Digest: fileParentDg.ToProto()},
			},
		})
		assert.NoErr(t, err)

		err, dumpJSON := runDownload(t, e, rootDg, e.downloadDir, "", "")
		if caseInsensitive {
			if check.ErrIsLike(t, err, "is a directory") {
				check.That(t, readDumpJSONResult(t, dumpJSON), should.Equal("io_error"))
			}
		} else if check.NoErr(t, err) {
			got, rerr := os.ReadFile(filepath.Join(e.downloadDir, "sub", "a", "victim.txt"))
			assert.NoErr(t, rerr)
			check.That(t, string(got), should.Equal("attacker"))
		}
		verifyVictimIntact(t, e.outsideFile)
	})

	t.Run(`Reject pre-existing in-root symlink parent`, func(t *testing.T) {
		t.Parallel()
		skipSymlinkOnWindows(t)
		e := setup(t)
		blobDg, err := e.client.WriteBlob(t.Context(), []byte("attacker"))
		assert.NoErr(t, err)

		assert.NoErr(t, os.Mkdir(filepath.Join(e.downloadDir, "real"), 0o700))
		assert.NoErr(t, os.Symlink("real", filepath.Join(e.downloadDir, "link")))

		subDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files: []*repb.FileNode{{Name: "overwrite.txt", Digest: blobDg.ToProto()}},
		})
		assert.NoErr(t, err)
		rootDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Directories: []*repb.DirectoryNode{{Name: "link", Digest: subDg.ToProto()}},
		})
		assert.NoErr(t, err)

		err, dumpJSON := runDownload(t, e, rootDg, e.downloadDir, "", "")
		if check.ErrIsLike(t, err, "is not a directory") {
			check.That(t, readDumpJSONResult(t, dumpJSON), should.Equal("io_error"))
		}
		_, statErr := os.Lstat(filepath.Join(e.downloadDir, "real", "overwrite.txt"))
		check.That(t, os.IsNotExist(statErr), should.BeTrue, truth.Explain("statErr=%v", statErr))
	})

	t.Run(`Reject two canonical downloads into same dir through pre-existing symlink`, func(t *testing.T) {
		t.Parallel()
		skipSymlinkOnWindows(t)
		e := setup(t)
		blobDg, err := e.client.WriteBlob(t.Context(), []byte("attacker"))
		assert.NoErr(t, err)

		tree1Dg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Symlinks: []*repb.SymlinkNode{{Name: "a", Target: ".."}},
		})
		assert.NoErr(t, err)
		err, _ = runDownload(t, e, tree1Dg, e.downloadDir, "", "")
		assert.NoErr(t, err)

		nestedDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files: []*repb.FileNode{{Name: "deep.txt", Digest: blobDg.ToProto()}},
		})
		assert.NoErr(t, err)
		subDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files:       []*repb.FileNode{{Name: "victim.txt", Digest: blobDg.ToProto(), IsExecutable: true}},
			Directories: []*repb.DirectoryNode{{Name: "sub", Digest: nestedDg.ToProto()}},
		})
		assert.NoErr(t, err)
		tree2Dg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files:       []*repb.FileNode{{Name: "0good", Digest: blobDg.ToProto()}},
			Directories: []*repb.DirectoryNode{{Name: "a", Digest: subDg.ToProto()}},
		})
		assert.NoErr(t, err)

		err, dumpJSON := runDownload(t, e, tree2Dg, e.downloadDir, "", "")
		if check.ErrIsLike(t, err, "is not a directory") {
			check.That(t, readDumpJSONResult(t, dumpJSON), should.Equal("io_error"))
		}
		verifyVictimIntact(t, e.outsideFile)
		_, statErr := os.Lstat(filepath.Join(e.parentDir, "sub"))
		check.That(t, os.IsNotExist(statErr), should.BeTrue, truth.Explain("statErr=%v", statErr))
	})

	t.Run(`Reject cached hardlink and KVS escape via pre-existing symlink`, func(t *testing.T) {
		t.Parallel()
		skipSymlinkOnWindows(t)
		e := setup(t)
		cacheDir := filepath.Join(t.TempDir(), "cache")
		var kvsDir string
		if newSmallFileCache != nil {
			kvsDir = filepath.Join(t.TempDir(), "kvs")
		}

		smallDg, err := e.client.WriteBlob(t.Context(), []byte("small attacker payload"))
		assert.NoErr(t, err)
		largeBlob := make([]byte, smallFileThreshold+10)
		copy(largeBlob, "large attacker payload")
		largeDg, err := e.client.WriteBlob(t.Context(), largeBlob)
		assert.NoErr(t, err)

		warmDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files: []*repb.FileNode{
				{Name: "small.bin", Digest: smallDg.ToProto()},
				{Name: "large.bin", Digest: largeDg.ToProto()},
			},
		})
		assert.NoErr(t, err)
		err, _ = runDownload(t, e, warmDg, t.TempDir(), cacheDir, kvsDir)
		assert.NoErr(t, err)

		tree1Dg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Symlinks: []*repb.SymlinkNode{{Name: "a", Target: ".."}},
		})
		assert.NoErr(t, err)
		err, _ = runDownload(t, e, tree1Dg, e.downloadDir, cacheDir, kvsDir)
		assert.NoErr(t, err)

		subDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files: []*repb.FileNode{
				{Name: "victim.txt", Digest: largeDg.ToProto()},
				{Name: "small_escape.txt", Digest: smallDg.ToProto()},
			},
		})
		assert.NoErr(t, err)
		tree2Dg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Directories: []*repb.DirectoryNode{{Name: "a", Digest: subDg.ToProto()}},
		})
		assert.NoErr(t, err)

		err, dumpJSON := runDownload(t, e, tree2Dg, e.downloadDir, cacheDir, kvsDir)
		if check.ErrIsLike(t, err, "is not a directory") {
			check.That(t, readDumpJSONResult(t, dumpJSON), should.Equal("io_error"))
		}
		verifyVictimIntact(t, e.outsideFile)
		_, statErr := os.Lstat(filepath.Join(e.parentDir, "small_escape.txt"))
		check.That(t, os.IsNotExist(statErr), should.BeTrue, truth.Explain("statErr=%v", statErr))
	})

	t.Run(`Empty root directory downloads cleanly`, func(t *testing.T) {
		t.Parallel()
		e := setup(t)
		rootDg, err := e.client.WriteProto(t.Context(), &repb.Directory{})
		assert.NoErr(t, err)
		err, _ = runDownload(t, e, rootDg, e.downloadDir, "", "")
		assert.NoErr(t, err)
	})

	t.Run(`Valid tree with files, duplicates, and symlinks re-downloads cleanly`, func(t *testing.T) {
		t.Parallel()
		skipSymlinkOnWindows(t)
		e := setup(t)
		blobDg, err := e.client.WriteBlob(t.Context(), []byte("shared file payload"))
		assert.NoErr(t, err)
		subDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files:    []*repb.FileNode{{Name: "dup.txt", Digest: blobDg.ToProto(), IsExecutable: true}},
			Symlinks: []*repb.SymlinkNode{{Name: "link_to_good", Target: "../0good.txt"}},
		})
		assert.NoErr(t, err)
		rootDg, err := e.client.WriteProto(t.Context(), &repb.Directory{
			Files:       []*repb.FileNode{{Name: "0good.txt", Digest: blobDg.ToProto()}},
			Directories: []*repb.DirectoryNode{{Name: "sub", Digest: subDg.ToProto()}},
		})
		assert.NoErr(t, err)

		// A pre-existing leaf symlink at a file destination is replaced without touching its target.
		assert.NoErr(t, os.Symlink("../victim.txt", filepath.Join(e.downloadDir, "0good.txt")))

		cacheDir := filepath.Join(t.TempDir(), "cache")
		err, _ = runDownload(t, e, rootDg, e.downloadDir, cacheDir, "")
		assert.NoErr(t, err)
		err, _ = runDownload(t, e, rootDg, e.downloadDir, cacheDir, "")
		assert.NoErr(t, err)

		got, err := os.ReadFile(filepath.Join(e.downloadDir, "sub", "dup.txt"))
		assert.NoErr(t, err)
		check.That(t, string(got), should.Equal("shared file payload"))
		target, err := os.Readlink(filepath.Join(e.downloadDir, "sub", "link_to_good"))
		assert.NoErr(t, err)
		check.That(t, target, should.Equal("../0good.txt"))
		verifyVictimIntact(t, e.outsideFile)
	})
}

func TestDownloadFile(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (*fakes.TestEnv, []byte, func(args ...string) (*downloadRun, error)) {
		t.Helper()
		testEnv, cleanup := fakes.NewTestEnv(t)
		t.Cleanup(cleanup)

		c, err := testEnv.Server.NewTestClient(t.Context())
		assert.NoErr(t, err)

		content := []byte("single file payload")
		dg, err := c.WriteBlob(t.Context(), content)
		assert.NoErr(t, err)

		cmd := CmdDownload(&testAuthFlags{testEnv: testEnv})
		parseFlags := func(args ...string) (*downloadRun, error) {
			t.Helper()
			dr := cmd.CommandRun().(*downloadRun)
			base := []string{"-cas-instance", "projects/test/instances/default", "-digest", dg.String()}
			assert.NoErr(t, dr.Flags.Parse(append(base, args...)))
			return dr, dr.parse(nil, nil)
		}
		return testEnv, content, parseFlags
	}

	t.Run(`Flag validation`, func(t *testing.T) {
		_, _, parseFlags := setup(t)
		targetFile := filepath.Join(t.TempDir(), "file.bin")
		dr, err := parseFlags("-file", targetFile)
		assert.NoErr(t, err)
		assert.That(t, dr.file, should.Equal(targetFile))
		assert.That(t, dr.dir, should.Equal(filepath.Dir(targetFile)))

		_, err = parseFlags("-dir", t.TempDir(), "-file", targetFile)
		assert.ErrIsLike(t, err, "-dir and -file are mutually exclusive")

		for _, bad := range []string{".", "..", "/", "a/b/", t.TempDir()} {
			_, err = parseFlags("-file", bad)
			assert.Loosely(t, err, should.NotBeNil)
		}
	})

	t.Run(`Cold and cached download`, func(t *testing.T) {
		testEnv, content, parseFlags := setup(t)
		destFile := filepath.Join(t.TempDir(), "nested", "out.bin")
		cacheDir := filepath.Join(t.TempDir(), "cache")

		dr, err := parseFlags("-file", destFile, "-cache-dir", cacheDir)
		assert.NoErr(t, err)
		assert.NoErr(t, dr.doDownload(t.Context()))
		got, err := os.ReadFile(destFile)
		assert.NoErr(t, err)
		assert.That(t, got, should.Match(content))

		// Second download overwrites destFile from cache even after CAS server is cleared.
		testEnv.Server.Clear()
		assert.NoErr(t, dr.doDownload(t.Context()))
		got, err = os.ReadFile(destFile)
		assert.NoErr(t, err)
		assert.That(t, got, should.Match(content))
	})
}
