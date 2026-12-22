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
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bazelbuild/remote-apis-sdks/go/pkg/client"
	"github.com/bazelbuild/remote-apis-sdks/go/pkg/digest"
	"github.com/google/safeopen"
	"github.com/maruel/subcommands"
	"golang.org/x/sync/errgroup"

	"go.chromium.org/luci/client/casclient"
	"go.chromium.org/luci/common/cli"
	"go.chromium.org/luci/common/data/caching/cache"
	"go.chromium.org/luci/common/data/text/units"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/system/signals"
)

const smallFileThreshold = 16 * 1024 // 16KiB

// checkContained checks whether target is equal to or a descendant of root.
func checkContained(root, target string) error {
	cleanRoot := filepath.Clean(root)
	cleanTarget := filepath.Clean(target)
	rel, err := filepath.Rel(cleanRoot, cleanTarget)
	if err != nil {
		return errors.Fmt("failed to compute relative path: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return errors.Fmt("path %q escapes root %q", target, root)
	}
	return nil
}

// validateOutputPath validates that a path from a CAS tree is relative,
// resolves strictly within root, and matches output.Path when set.
func validateOutputPath(root, p string, output *client.TreeOutput) error {
	if filepath.IsAbs(p) || filepath.VolumeName(p) != "" || (len(p) > 0 && os.IsPathSeparator(p[0])) {
		return errors.Fmt("path %q is absolute or contains volume name", p)
	}
	clean := filepath.Clean(p)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return errors.Fmt("path %q contains directory traversal", p)
	}
	if output != nil && !output.IsEmptyDirectory && clean == "." {
		return errors.Fmt("file path %q resolves to destination root %q", p, root)
	}
	if output != nil && output.Path != "" && output.Path != p {
		return errors.Fmt("mismatched output path %q for key %q", output.Path, p)
	}
	return nil
}

// removeExistingNonDir removes a pre-existing file or symlink at relPath under
// root. It refuses to remove directories so a tree entry cannot replace a
// directory created by createDirectories, including via case-folding aliases.
func removeExistingNonDir(root *os.Root, relPath string) error {
	fi, err := root.Lstat(relPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.IsDir() {
		return errors.Fmt("path %q is a directory", relPath)
	}
	return root.Remove(relPath)
}

func copyFileInRoot(root *os.Root, dstRel, srcRel string, mode os.FileMode) (err error) {
	in, err := root.Open(srcRel)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := in.Close(); err == nil {
			err = cerr
		}
	}()

	out, err := root.OpenFile(dstRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}()

	_, err = io.Copy(out, in)
	return err
}

// CmdDownload returns an object for the `download` subcommand.
func CmdDownload(authFlags AuthFlags) *subcommands.Command {
	return &subcommands.Command{
		UsageLine: "download <options>...",
		ShortDesc: "download directory tree or file from a CAS server.",
		LongDesc: `Downloads directory tree or a single file from the CAS server.

Tree or file is referenced by their digest "<digest hash>/<size bytes>"`,
		CommandRun: func() subcommands.CommandRun {
			c := downloadRun{}
			c.Init(authFlags)
			c.cachePolicies.AddFlags(&c.Flags)
			c.Flags.StringVar(&c.cacheDir, "cache-dir", "", "Cache directory to store downloaded files.")
			c.Flags.StringVar(&c.digest, "digest", "", `Digest of root directory proto or file blob "<digest hash>/<size bytes>".`)
			c.Flags.StringVar(&c.dir, "dir", "", "Directory to download tree.")
			c.Flags.StringVar(&c.file, "file", "", "File path to download a single file blob (mutually exclusive with -dir).")
			c.Flags.StringVar(&c.dumpJSON, "dump-json", "", "Dump download stats to json file.")
			if newSmallFileCache != nil {
				c.Flags.StringVar(&c.kvs, "kvs-dir", "", "Cache dir for small files.")
			}
			return &c
		},
	}
}

type downloadRun struct {
	commonFlags
	digest        string
	dir           string
	file          string
	dumpJSON      string
	cacheDir      string
	cachePolicies cache.Policies

	kvs string
}

func (r *downloadRun) parse(a subcommands.Application, args []string) error {
	if err := r.commonFlags.Parse(); err != nil {
		return err
	}
	if len(args) != 0 {
		return errors.New("position arguments not expected")
	}

	if r.cacheDir == "" && !r.cachePolicies.IsDefault() {
		return errors.New("cache-dir is necessary when cache-max-size, cache-max-items or cache-min-free-space are specified")
	}

	if r.kvs != "" && r.cacheDir == "" {
		return errors.New("if kvs-dir is set, cache-dir should be set")
	}

	if r.dir != "" && r.file != "" {
		return errors.New("-dir and -file are mutually exclusive")
	}

	if r.file != "" {
		if os.IsPathSeparator(r.file[len(r.file)-1]) {
			return errors.Fmt("invalid -file path %q", r.file)
		}
		absFile, err := filepath.Abs(r.file)
		if err != nil {
			return errors.Fmt("failed to get absolute path for -file: %w", err)
		}
		if fi, err := os.Stat(absFile); err == nil && fi.IsDir() {
			return errors.Fmt("-file %q is an existing directory", r.file)
		}
		r.file = absFile
		r.dir = filepath.Dir(absFile)
		return nil
	}

	r.dir = filepath.Clean(r.dir)
	absDir, err := filepath.Abs(r.dir)
	if err != nil {
		return errors.Fmt("failed to get absolute path for -dir: %w", err)
	}
	r.dir = absDir

	return nil
}

func createDirectories(ctx context.Context, root *os.Root, outputs map[string]*client.TreeOutput) error {
	logger := logging.Get(ctx)

	start := time.Now()

	dirset := make(map[string]struct{})

	// Extract unique directory paths for optimization.
	for path, output := range outputs {
		var dir string
		if output.IsEmptyDirectory {
			dir = filepath.Clean(path)
		} else {
			dir = filepath.Dir(path)
		}

		for dir != "." {
			if _, ok := dirset[dir]; ok {
				break
			}
			dirset[dir] = struct{}{}
			next := filepath.Dir(dir)
			if next == dir {
				break
			}
			dir = next
		}
	}

	dirs := make([]string, 0, len(dirset))
	for dir := range dirset {
		dirs = append(dirs, dir)
	}

	sort.Strings(dirs)

	logger.Infof("preprocess took %s", time.Since(start))
	start = time.Now()

	rootDir := root.Name()
	for _, dir := range dirs {
		target := filepath.Join(rootDir, dir)
		if err := checkContained(rootDir, target); err != nil {
			return errors.Fmt("directory path %q escapes root %q: %w", dir, rootDir, err)
		}
		err := root.Mkdir(dir, 0o700)
		if err == nil {
			continue
		}
		if !errors.Is(err, os.ErrExist) {
			return errors.Fmt("failed to create directory %q: %w", dir, err)
		}
		// Reject pre-existing symlinks and non-directories instead of
		// traversing through them on subsequent operations.
		fi, lerr := root.Lstat(dir)
		if lerr != nil {
			return errors.Fmt("failed to lstat existing directory %q: %w", dir, lerr)
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return errors.Fmt("path %q exists and is not a directory", dir)
		}
	}

	logger.Infof("dir creation took %s", time.Since(start))

	return nil
}

func copyFiles(ctx context.Context, dsts []*client.TreeOutput, srcs map[digest.Digest]*client.TreeOutput, root *os.Root) error {
	eg, _ := errgroup.WithContext(ctx)

	// limit the number of concurrent I/O operations.
	ch := make(chan struct{}, runtime.NumCPU())

	rootDir := root.Name()
	for _, dst := range dsts {
		src, ok := srcs[dst.Digest]
		if !ok || src == nil {
			return errors.Fmt("missing source file for digest %s", dst.Digest)
		}

		srcPath := filepath.Join(rootDir, src.Path)
		dstPath := filepath.Join(rootDir, dst.Path)
		if err := checkContained(rootDir, srcPath); err != nil {
			return errors.Fmt("source file path %q escapes root %q: %w", src.Path, rootDir, err)
		}
		if err := checkContained(rootDir, dstPath); err != nil {
			return errors.Fmt("destination file path %q escapes root %q: %w", dst.Path, rootDir, err)
		}

		ch <- struct{}{}
		eg.Go(func() (err error) {
			defer func() { <-ch }()
			mode := 0o600
			if dst.IsExecutable {
				mode = 0o700
			}

			if err := copyFileInRoot(root, filepath.Clean(dst.Path), filepath.Clean(src.Path), os.FileMode(mode)); err != nil {
				return errors.Fmt("failed to copy file from %q to %q: %w", src.Path, dst.Path, err)
			}

			return nil
		})
	}

	return eg.Wait()
}

type smallFileCache interface {
	Close() error
	GetMulti(context.Context, []string, func(string, []byte) error) error
	SetMulti(func(func(string, []byte) error) error) error
}

var newSmallFileCache func(context.Context, string) (smallFileCache, error)

func copySmallFilesFromCache(ctx context.Context, kvs smallFileCache, smallFiles map[string][]*client.TreeOutput, root string) error {
	smallFileHashes := make([]string, 0, len(smallFiles))
	for smallFile := range smallFiles {
		smallFileHashes = append(smallFileHashes, smallFile)
	}

	var mu sync.Mutex

	// limit the number of concurrent I/O operations.
	ch := make(chan struct{}, runtime.NumCPU())

	// Sort hashes by one of corresponding file path.
	sort.Slice(smallFileHashes, func(i, j int) bool {
		filei := smallFiles[smallFileHashes[i]][0]
		filej := smallFiles[smallFileHashes[j]][0]
		return filei.Path < filej.Path
	})

	// Extract small files from kvs.
	return kvs.GetMulti(ctx, smallFileHashes, func(key string, value []byte) error {
		ch <- struct{}{}
		defer func() { <-ch }()

		mu.Lock()
		files := smallFiles[key]
		delete(smallFiles, key)
		mu.Unlock()

		for _, file := range files {
			mode := 0o600
			if file.IsExecutable {
				mode = 0o700
			}
			if err := safeopen.WriteFileBeneath(root, file.Path, value, os.FileMode(mode)); err != nil {
				return errors.Fmt("failed to write file: %w", err)
			}
		}

		return nil
	})
}

func cacheSmallFiles(ctx context.Context, kvs smallFileCache, root *os.Root, outputs []*client.TreeOutput) error {
	// limit the number of concurrent I/O operations.
	ch := make(chan struct{}, runtime.NumCPU())

	rootDir := root.Name()
	return kvs.SetMulti(func(set func(key string, value []byte) error) error {
		var eg errgroup.Group

		for _, output := range outputs {
			filePath := filepath.Join(rootDir, output.Path)
			if err := checkContained(rootDir, filePath); err != nil {
				return errors.Fmt("file path %q escapes root %q: %w", output.Path, rootDir, err)
			}
			cleanRel := filepath.Clean(output.Path)
			eg.Go(func() error {
				b, err := func() ([]byte, error) {
					ch <- struct{}{}
					defer func() { <-ch }()
					return root.ReadFile(cleanRel)
				}()

				if err != nil {
					return errors.Fmt("failed to read file: %s: %w", output.Path, err)
				}
				return set(output.Digest.Hash, b)
			})
		}

		return eg.Wait()
	})
}

func cacheOutputFiles(ctx context.Context, diskcache *cache.Cache, kvs smallFileCache, root *os.Root, outputs map[digest.Digest]*client.TreeOutput) error {
	var smallOutputs, largeOutputs []*client.TreeOutput

	for _, output := range outputs {
		if kvs != nil && output.Digest.Size <= smallFileThreshold {
			smallOutputs = append(smallOutputs, output)
		} else {
			largeOutputs = append(largeOutputs, output)
		}
	}

	// This is to utilize locality of disk access.
	sort.Slice(smallOutputs, func(i, j int) bool {
		return smallOutputs[i].Path < smallOutputs[j].Path
	})

	sort.Slice(largeOutputs, func(i, j int) bool {
		return largeOutputs[i].Path < largeOutputs[j].Path
	})

	logger := logging.Get(ctx)

	if kvs != nil {
		start := time.Now()
		if err := cacheSmallFiles(ctx, kvs, root, smallOutputs); err != nil {
			return err
		}
		logger.Infof("finished cacheSmallFiles %d, took %s", len(smallOutputs), time.Since(start))
	}

	rootDir := root.Name()
	start := time.Now()
	for _, output := range largeOutputs {
		filePath := filepath.Join(rootDir, output.Path)
		if err := checkContained(rootDir, filePath); err != nil {
			return errors.Fmt("file path %q escapes root %q: %w", output.Path, rootDir, err)
		}
		cleanRel := filepath.Clean(output.Path)
		fi, err := root.Lstat(cleanRel)
		if err != nil {
			return errors.Fmt("failed to lstat file %q: %w", cleanRel, err)
		}
		if !fi.Mode().IsRegular() {
			return errors.Fmt("file %q is not a regular file", cleanRel)
		}
		if err := diskcache.AddFileWithoutValidation(ctx, cache.HexDigest(output.Digest.Hash), filePath); err != nil {
			return errors.Fmt("failed to add cache; path=%s digest=%s: %w", output.Path, output.Digest, err)
		}
	}
	logger.Infof("finished cache large files %d, took %s", len(largeOutputs), time.Since(start))

	return nil
}

// doDownload downloads directory tree or a single file from the CAS server.
func (r *downloadRun) doDownload(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer signals.HandleInterrupt(cancel)()
	ctx, err := casclient.ContextWithMetadata(ctx, "cas")
	if err != nil {
		return err
	}

	d, err := digest.NewFromString(r.digest)
	if err != nil {
		return writeExitError(r.dumpJSON, DigestInvalid, r.digest, errors.Fmt("failed to parse digest: %s: %w", r.digest, err))
	}

	if r.file != "" {
		return r.doDownloadFile(ctx, d)
	}
	return r.doDownloadDir(ctx, d)
}

// doDownloadFile downloads a single file blob referenced by digest d to r.file.
func (r *downloadRun) doDownloadFile(ctx context.Context, d digest.Digest) error {
	// Single-file downloads do not use BatchReadBlobs, so skip the extra
	// StartupCapabilities RPC round-trip.
	c, err := r.newRBEClient(ctx, r.dumpJSON, true, client.StartupCapabilities(false))
	if err != nil {
		return err
	}
	defer c.Close()

	name := filepath.Base(r.file)
	outputs := map[string]*client.TreeOutput{
		name: {Digest: d, Path: name},
	}
	return r.downloadOutputs(ctx, c, outputs)
}

// doDownloadDir fetches the directory tree for digest d and downloads its files into r.dir.
func (r *downloadRun) doDownloadDir(ctx context.Context, d digest.Digest) error {
	c, err := r.newRBEClient(ctx, r.dumpJSON, true)
	if err != nil {
		return err
	}
	defer c.Close()

	outputs, err := fetchAndFlattenTree(ctx, c, d, r.dumpJSON)
	if err != nil {
		return err
	}
	return r.downloadOutputs(ctx, c, outputs)
}

// downloadOutputs materializes the given CAS tree outputs under r.dir.
func (r *downloadRun) downloadOutputs(ctx context.Context, c *client.Client, outputs map[string]*client.TreeOutput) (rerr error) {
	logger := logging.Get(ctx)
	start := time.Now()

	for path, output := range outputs {
		if err := validateOutputPath(r.dir, path, output); err != nil {
			return writeExitError(r.dumpJSON, ArgumentsInvalid, "", errors.Fmt("invalid path %q in CAS tree: %w", path, err))
		}
	}

	to := make(map[digest.Digest]*client.TreeOutput)

	if r.cacheDir != "" {
		// Increase free space with to be downloaded file size.
		for _, output := range outputs {
			if output.IsEmptyDirectory || output.SymlinkTarget != "" {
				continue
			}
			r.cachePolicies.MinFreeSpace += units.Size(output.Digest.Size)
		}
	}

	diskcache, err := initCache(r.cacheDir, r.cachePolicies, r.dumpJSON)
	if err != nil {
		return err
	}
	if diskcache != nil {
		defer diskcache.Close()
	}

	var kvs smallFileCache
	if r.kvs != "" {
		kvs, err = newSmallFileCache(ctx, r.kvs)
		if err != nil {
			return err
		}
		defer func() {
			start := time.Now()
			defer func() {
				logger.Infof("closing kvs, took %s", time.Since(start))
			}()
			if err := kvs.Close(); err != nil {
				logger.Errorf("failed to close kvs cache: %v", err)
				if rerr == nil {
					rerr = errors.Fmt("failed to close kvs cache: %w", err)
				}
			}
		}()
	}

	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		return writeExitError(r.dumpJSON, IOError, "", errors.Fmt("failed to create root dir: %w", err))
	}
	// Prevent operations from following symlinked parents outside r.dir.
	// Root.Symlink also avoids probing UNC targets on Windows.
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return writeExitError(r.dumpJSON, IOError, "", errors.Fmt("failed to open root dir: %w", err))
	}
	defer func() {
		if cerr := root.Close(); rerr == nil && cerr != nil {
			rerr = errors.Fmt("failed to close root dir: %w", cerr)
		}
	}()

	if err := createDirectories(ctx, root, outputs); err != nil {
		return writeExitError(r.dumpJSON, IOError, "", err)
	}
	logger.Infof("finish createDirectories, took %s", time.Since(start))
	start = time.Now()

	// Files have the same digest are downloaded only once, so we need to
	// copy duplicates files later.
	var dups []*client.TreeOutput
	type pendingSymlink struct {
		path   string
		target string
	}
	var symlinks []pendingSymlink

	smallFiles := make(map[string][]*client.TreeOutput)

	sortedPaths := make([]string, 0, len(outputs))
	for path := range outputs {
		sortedPaths = append(sortedPaths, path)
	}
	sort.Strings(sortedPaths)

	for _, path := range sortedPaths {
		output := outputs[path]
		if output.IsEmptyDirectory {
			continue
		}

		destPath := filepath.Join(r.dir, path)
		if err := checkContained(r.dir, destPath); err != nil {
			return writeExitError(r.dumpJSON, ArgumentsInvalid, "", errors.Fmt("output path %q escapes destination dir %q: %w", path, r.dir, err))
		}
		cleanRel := filepath.Clean(path)
		if err := removeExistingNonDir(root, cleanRel); err != nil {
			return writeExitError(r.dumpJSON, IOError, "", errors.Fmt("failed to remove existing output %q: %w", cleanRel, err))
		}

		// Defer symlink creation until all regular file downloads, cache
		// operations, and duplicate copies have finished.
		if output.SymlinkTarget != "" {
			symlinks = append(symlinks, pendingSymlink{path: cleanRel, target: output.SymlinkTarget})
			continue
		}

		if kvs != nil && output.Digest.Size <= smallFileThreshold {
			smallFiles[output.Digest.Hash] = append(smallFiles[output.Digest.Hash], output)
			continue
		}

		if diskcache != nil && diskcache.Touch(cache.HexDigest(output.Digest.Hash)) {
			mode := 0o600
			if output.IsExecutable {
				mode = 0o700
			}

			// os.Root cannot hardlink across -cache-dir and -dir; parent
			// directories were verified as real by createDirectories and
			// symlinks are deferred until after all file operations.
			if err := diskcache.Hardlink(cache.HexDigest(output.Digest.Hash), destPath, os.FileMode(mode)); err != nil {
				return writeExitError(r.dumpJSON, IOError, "", err)
			}
			continue
		}

		if _, ok := to[output.Digest]; ok {
			dups = append(dups, output)
		} else {
			to[output.Digest] = output
		}
	}
	logger.Infof("finished copy from cache (if any), dups: %d, to: %d, smallFiles: %d, symlinks: %d, took %s",
		len(dups), len(to), len(smallFiles), len(symlinks), time.Since(start))

	if kvs != nil {
		start := time.Now()

		if err := copySmallFilesFromCache(ctx, kvs, smallFiles, r.dir); err != nil {
			return writeExitError(r.dumpJSON, IOError, "", err)
		}

		// Process non-cached files.
		for _, files := range smallFiles {
			for _, file := range files {
				if _, ok := to[file.Digest]; ok {
					dups = append(dups, file)
				} else {
					to[file.Digest] = file
				}
			}
		}

		logger.Infof("finished copy small files from cache (if any), to: %d, took %s", len(to), time.Since(start))
	}

	start = time.Now()
	if _, err := c.DownloadFiles(ctx, r.dir, to); err != nil {
		errorCode, digest := extractErrorCode(err)
		return writeExitError(r.dumpJSON, errorCode, digest, errors.Fmt("failed to download files: %w", err))
	}
	logger.Infof("finished DownloadFiles api call, took %s", time.Since(start))

	if diskcache != nil {
		start = time.Now()
		if err := cacheOutputFiles(ctx, diskcache, kvs, root, to); err != nil {
			return writeExitError(r.dumpJSON, IOError, "", err)
		}
		logger.Infof("finished cache addition, took %s", time.Since(start))
	}

	start = time.Now()
	if err := copyFiles(ctx, dups, to, root); err != nil {
		return writeExitError(r.dumpJSON, IOError, "", err)
	}
	logger.Infof("finished files copy of %d, took %s", len(dups), time.Since(start))

	start = time.Now()
	for _, sym := range symlinks {
		// Convert '/' to '\' on Windows to match os.Symlink (no-op on Unix and Go 1.27+).
		if err := root.Symlink(filepath.FromSlash(sym.target), sym.path); err != nil {
			return writeExitError(r.dumpJSON, IOError, "", errors.Fmt("failed to create symlink %q: %w", sym.path, err))
		}
	}
	logger.Infof("finished creating %d symlinks, took %s", len(symlinks), time.Since(start))

	if dsj := r.dumpJSON; dsj != "" {
		cold := make([]int64, 0, len(to))
		for d := range to {
			cold = append(cold, d.Size)
		}
		hot := make([]int64, 0, len(outputs)-len(to))
		for _, output := range outputs {
			d := output.Digest
			if _, ok := to[d]; !ok {
				hot = append(hot, d.Size)
			}
		}

		if err := writeStats(dsj, hot, cold); err != nil {
			return errors.Fmt("failed to write stats json: %w", err)
		}
	}

	return nil
}

func (r *downloadRun) Run(a subcommands.Application, args []string, env subcommands.Env) int {
	ctx := cli.GetContext(a, r, env)
	logging.Infof(ctx, "Starting %s", Version)

	if err := r.parse(a, args); err != nil {
		errors.Log(ctx, err)
		fmt.Fprintf(a.GetErr(), "%s: %s\n", a.GetName(), err)
		if err := writeExitResult(r.dumpJSON, ArgumentsInvalid, ""); err != nil {
			fmt.Fprintf(a.GetErr(), "failed to write json file")
		}
		return 1
	}
	defer r.profiler.Stop()

	if err := r.doDownload(ctx); err != nil {
		errors.Log(ctx, err)
		fmt.Fprintf(a.GetErr(), "%s: %s\n", a.GetName(), err)
		return 1
	}

	return 0
}
