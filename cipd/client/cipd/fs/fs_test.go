// Copyright 2014 The LUCI Authors.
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

package fs

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestCaseSensitive(t *testing.T) {
	t.Parallel()

	fs := tempFileSystem(t)

	_, err := fs.CaseSensitive()
	assert.Loosely(t, err, should.BeNil)

	// No garbage left around.
	entries, err := os.ReadDir(fs.join(""))
	assert.Loosely(t, err, should.BeNil)
	assert.Loosely(t, entries, should.HaveLength(0))
}

func TestCwdRelToAbs(t *testing.T) {
	t.Parallel()

	fs := tempFileSystem(t)
	p, err := fs.CwdRelToAbs(fs.Root())
	assert.Loosely(t, err, should.BeNil)
	assert.Loosely(t, p, should.Equal(fs.Root()))

	p, err = fs.CwdRelToAbs(fs.join("already_abs/def"))
	assert.Loosely(t, err, should.BeNil)
	assert.Loosely(t, p, should.Equal(fs.join("already_abs/def")))

	_, err = fs.CwdRelToAbs(fs.join(".."))
	assert.Loosely(t, err, should.NotBeNil)

	_, err = fs.CwdRelToAbs(fs.join("../.."))
	assert.Loosely(t, err, should.NotBeNil)

	_, err = fs.CwdRelToAbs(fs.join("../abc"))
	assert.Loosely(t, err, should.NotBeNil)
}

func TestRootRelToAbs(t *testing.T) {
	t.Parallel()

	fs := tempFileSystem(t)

	p, err := fs.RootRelToAbs(".")
	assert.Loosely(t, err, should.BeNil)
	assert.Loosely(t, p, should.Equal(fs.Root()))

	p, err = fs.RootRelToAbs(fs.join("already_abs/def"))
	assert.Loosely(t, err, should.BeNil)
	assert.Loosely(t, p, should.Equal(fs.join("already_abs/def")))

	_, err = fs.RootRelToAbs(filepath.FromSlash("abc/../../def"))
	assert.Loosely(t, err, should.NotBeNil)
}

func TestEnsureDirectory(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("EnsureDirectory checks root", func(t *testing.T) {
		fs := tempFileSystem(t)
		_, err := fs.EnsureDirectory(ctx, fs.join(".."))
		assert.Loosely(t, err, should.NotBeNil)
	})

	t.Run("EnsureDirectory works", func(t *testing.T) {
		fs := tempFileSystem(t)
		p, err := fs.EnsureDirectory(ctx, fs.join("x/../y/z"))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, p, should.Equal(fs.join("y/z")))
		assert.Loosely(t, fs.isDir("y/z"), should.BeTrue)
		// Same one.
		_, err = fs.EnsureDirectory(ctx, fs.join("x/../y/z"))
		assert.Loosely(t, err, should.BeNil)
	})

	t.Run("EnsureDirectory replaces files with directories", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("a", "xxx")
		_, err := fs.EnsureDirectory(ctx, fs.join("a/b/c"))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, fs.isDir("a/b/c"), should.BeTrue)
	})

	if runtime.GOOS != "windows" {
		t.Run("EnsureDirectory replaces file symlinks with directories", func(t *testing.T) {
			fs := tempFileSystem(t)
			fs.write("target", "xxx")
			fs.symlink("target", "a")
			_, err := fs.EnsureDirectory(ctx, fs.join("a"))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, fs.isDir("a"), should.BeTrue)
		})

		t.Run("EnsureDirectory replaces broken symlinks with directories", func(t *testing.T) {
			fs := tempFileSystem(t)
			fs.symlink("broken", "a")
			_, err := fs.EnsureDirectory(ctx, fs.join("a"))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, fs.isDir("a"), should.BeTrue)
		})
	}
}

func TestEnsureSymlink(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("Skipping on Windows: no symlinks")
	}

	ctx := context.Background()

	t.Run("EnsureSymlink checks root", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, fs.EnsureSymlink(ctx, fs.join(".."), fs.Root()), should.NotBeNil)
	})

	t.Run("EnsureSymlink creates new symlink", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, fs.EnsureSymlink(ctx, fs.join("symlink"), "target"), should.BeNil)
		assert.Loosely(t, fs.readLink("symlink"), should.Equal("target"))
	})

	t.Run("EnsureSymlink builds full path", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, fs.EnsureSymlink(ctx, fs.join("a/b/c"), "target"), should.BeNil)
		assert.Loosely(t, fs.readLink("a/b/c"), should.Equal("target"))
	})

	t.Run("EnsureSymlink replaces existing symlink", func(t *testing.T) {
		fs := tempFileSystem(t)
		// Replace with same one, then with another one.
		assert.Loosely(t, fs.EnsureSymlink(ctx, fs.join("symlink"), "target"), should.BeNil)
		assert.Loosely(t, fs.EnsureSymlink(ctx, fs.join("symlink"), "target"), should.BeNil)
		assert.Loosely(t, fs.EnsureSymlink(ctx, fs.join("symlink"), "another"), should.BeNil)
		assert.Loosely(t, fs.readLink("symlink"), should.Equal("another"))
	})

	t.Run("EnsureSymlink replaces existing file", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("path", "blah")
		assert.Loosely(t, fs.EnsureSymlink(ctx, fs.join("path"), "target"), should.BeNil)
		assert.Loosely(t, fs.readLink("path"), should.Equal("target"))
	})

	t.Run("EnsureSymlink replaces existing directory", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("a/b/c", "something")
		assert.Loosely(t, fs.EnsureSymlink(ctx, fs.join("a"), "target"), should.BeNil)
		assert.Loosely(t, fs.readLink("a"), should.Equal("target"))
	})
}

func TestEnsureFile(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("EnsureFile checks root", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, EnsureFile(ctx, fs, fs.join(".."), strings.NewReader("blah")), should.NotBeNil)
	})

	t.Run("EnsureFile creates new file", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, EnsureFile(ctx, fs, fs.join("name"), strings.NewReader("blah")), should.BeNil)
		assert.Loosely(t, fs.read("name"), should.Equal("blah"))
	})

	t.Run("EnsureFile builds full path", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, EnsureFile(ctx, fs, fs.join("a/b/c"), strings.NewReader("blah")), should.BeNil)
		assert.Loosely(t, fs.read("a/b/c"), should.Equal("blah"))
	})

	if runtime.GOOS != "windows" {
		t.Run("EnsureFile replaces existing symlink", func(t *testing.T) {
			fs := tempFileSystem(t)
			assert.Loosely(t, fs.EnsureSymlink(ctx, fs.join("path"), "target"), should.BeNil)
			assert.Loosely(t, EnsureFile(ctx, fs, fs.join("path"), strings.NewReader("blah")), should.BeNil)
			assert.Loosely(t, fs.read("path"), should.Equal("blah"))
		})
	}

	t.Run("EnsureFile replaces existing file", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, EnsureFile(ctx, fs, fs.join("path"), strings.NewReader("huh")), should.BeNil)
		assert.Loosely(t, EnsureFile(ctx, fs, fs.join("path"), strings.NewReader("blah")), should.BeNil)
		assert.Loosely(t, fs.read("path"), should.Equal("blah"))
	})

	t.Run("EnsureFile replaces existing file while it is being read", func(t *testing.T) {
		fs := tempFileSystem(t)

		// Create an initial file, then open it for reading.
		assert.Loosely(t, EnsureFile(ctx, fs, fs.join("path"), strings.NewReader("huh")), should.BeNil)
		fd, err := fs.OpenFile(fs.join("path"))
		assert.Loosely(t, err, should.BeNil)
		defer fd.Close()

		// Ensure a second file on top of it.
		assert.Loosely(t, EnsureFile(ctx, fs, fs.join("path"), strings.NewReader("blah")), should.BeNil)

		// Read and verify the content of the first file.
		content, err := io.ReadAll(fd)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, content, should.Match([]byte("huh")))

		// Verify the content of the second ensured file.
		assert.Loosely(t, fs.read("path"), should.Equal("blah"))

		// The first file should successfully close.
		assert.Loosely(t, fd.Close(), should.BeNil)
	})

	t.Run("EnsureFile replaces existing file while it is being written", func(t *testing.T) {
		fs := tempFileSystem(t)

		// Start one EnsureFile, pausing in the middle so another can start
		// alongside it.
		firstEnsureStartedC := make(chan struct{})
		finishFirstWriteC := make(chan struct{})
		errC := make(chan error)
		go func() {
			errC <- fs.EnsureFile(ctx, fs.join("path"), func(fd *os.File) error {
				close(firstEnsureStartedC)
				<-finishFirstWriteC
				_, err := fd.Write([]byte("foo"))
				return err
			})
		}()

		// Wait for the first to signal that it's begin, then perform a second
		// overlapping EnsureFile.
		<-firstEnsureStartedC
		assert.Loosely(t, EnsureFile(ctx, fs, fs.join("path"), strings.NewReader("overwrite me")), should.BeNil)
		close(finishFirstWriteC)
		assert.Loosely(t, <-errC, should.BeNil)

		// The first EnsureFile content should be the one that is present.
		assert.Loosely(t, fs.read("path"), should.Equal("foo"))
	})

	t.Run("EnsureFile replaces existing directory", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("a/b/c", "something")
		assert.Loosely(t, EnsureFile(ctx, fs, fs.join("a"), strings.NewReader("blah")), should.BeNil)
		assert.Loosely(t, fs.read("a"), should.Equal("blah"))
	})
}

func TestEnsureFileGone(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("EnsureFileGone checks root", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, fs.EnsureFileGone(ctx, fs.join("../abc")), should.NotBeNil)
	})

	t.Run("EnsureFileGone works", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("abc", "")
		assert.Loosely(t, fs.EnsureFileGone(ctx, fs.join("abc")), should.BeNil)
		assert.Loosely(t, fs.isMissing("abc"), should.BeTrue)
	})

	t.Run("EnsureFileGone works with missing file", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, fs.EnsureFileGone(ctx, fs.join("abc")), should.BeNil)
	})

	t.Run("EnsureFileGone works with empty directory", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.mkdir("abc")
		assert.Loosely(t, fs.EnsureFileGone(ctx, fs.join("abc")), should.BeNil)
		assert.Loosely(t, fs.isMissing("abc"), should.BeTrue)
	})

	t.Run("EnsureFileGone fails with non-empty directory", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("abc/file", "zzz")
		assert.Loosely(t, fs.EnsureFileGone(ctx, fs.join("abc")), should.NotBeNil)
	})

	t.Run("EnsureFileGone skips paths that use files as if they are dirs", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("abc/file", "zzz")
		assert.Loosely(t, fs.EnsureFileGone(ctx, fs.join("abc/file/huh")), should.BeNil)
	})

	if runtime.GOOS != "windows" {
		t.Run("EnsureFileGone works with symlink", func(t *testing.T) {
			fs := tempFileSystem(t)
			assert.Loosely(t, fs.EnsureSymlink(ctx, fs.join("abc"), "target"), should.BeNil)
			assert.Loosely(t, fs.EnsureFileGone(ctx, fs.join("abc")), should.BeNil)
			assert.Loosely(t, fs.isMissing("abc"), should.BeTrue)
		})
	}

	t.Run("crbug.com/936911: EnsureFileGone can delete files opened with OpenFile", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("abc/file", "zzz")
		f, err := fs.OpenFile(fs.join("abc/file"))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, f.Close(), should.BeNil)
		assert.Loosely(t, fs.EnsureFileGone(ctx, f.Name()), should.BeNil)
	})
}

func TestEnsureDirectoryGone(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("EnsureDirectoryGone checks root", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, fs.EnsureDirectoryGone(ctx, fs.join("../abc")), should.NotBeNil)
	})

	t.Run("EnsureDirectoryGone works", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("dir/a/1", "")
		fs.write("dir/a/2", "")
		fs.write("dir/b/1", "")
		assert.Loosely(t, fs.EnsureDirectoryGone(ctx, fs.join("dir")), should.BeNil)
		assert.Loosely(t, fs.isMissing("dir"), should.BeTrue)
	})

	t.Run("EnsureDirectoryGone works with missing dir", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, fs.EnsureDirectoryGone(ctx, fs.join("missing")), should.BeNil)
	})
}

func TestReplace(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("Replace checks root", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, fs.Replace(ctx, fs.join("../abc"), fs.join("def")), should.NotBeNil)
		fs.write("def", "")
		assert.Loosely(t, fs.Replace(ctx, fs.join("def"), fs.join("../abc")), should.NotBeNil)
	})

	t.Run("Replace does nothing if oldpath == newpath", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, fs.Replace(ctx, fs.join("abc"), fs.join("abc/d/..")), should.BeNil)
	})

	t.Run("Replace recognizes missing oldpath", func(t *testing.T) {
		fs := tempFileSystem(t)
		assert.Loosely(t, fs.Replace(ctx, fs.join("missing"), fs.join("abc")), should.NotBeNil)
	})

	t.Run("Replace creates file and dir if missing", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("a/123", "")
		assert.Loosely(t, fs.Replace(ctx, fs.join("a/123"), fs.join("b/c/d")), should.BeNil)
		assert.Loosely(t, fs.isMissing("a/123"), should.BeTrue)
		assert.Loosely(t, fs.isFile("b/c/d/"), should.BeTrue)
	})

	t.Run("Replace replaces regular file with a file", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("a/123", "xxx")
		fs.write("b/c/d", "yyy")
		assert.Loosely(t, fs.Replace(ctx, fs.join("a/123"), fs.join("b/c/d")), should.BeNil)
		assert.Loosely(t, fs.isMissing("a/123"), should.BeTrue)
		assert.Loosely(t, fs.read("b/c/d"), should.Equal("xxx"))
	})

	t.Run("Replace replaces regular file with a dir", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("a/123/456", "xxx")
		fs.write("b/c/d", "yyy")
		assert.Loosely(t, fs.Replace(ctx, fs.join("a/123"), fs.join("b/c/d")), should.BeNil)
		assert.Loosely(t, fs.isMissing("a/123"), should.BeTrue)
		assert.Loosely(t, fs.read("b/c/d/456"), should.Equal("xxx"))
	})

	t.Run("Replace replaces empty dir with a file", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("a/123", "xxx")
		_, err := fs.EnsureDirectory(ctx, fs.join("b/c/d"))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, fs.Replace(ctx, fs.join("a/123"), fs.join("b/c/d")), should.BeNil)
		assert.Loosely(t, fs.isMissing("a/123"), should.BeTrue)
		assert.Loosely(t, fs.read("b/c/d"), should.Equal("xxx"))
	})

	t.Run("Replace replaces empty dir with a dir", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("a/123/456", "xxx")
		_, err := fs.EnsureDirectory(ctx, fs.join("b/c/d"))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, fs.Replace(ctx, fs.join("a/123"), fs.join("b/c/d")), should.BeNil)
		assert.Loosely(t, fs.isMissing("a/123"), should.BeTrue)
		assert.Loosely(t, fs.read("b/c/d/456"), should.Equal("xxx"))
	})

	t.Run("Replace replaces dir with a file", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("a/123", "xxx")
		fs.write("b/c/d/456", "yyy")
		assert.Loosely(t, fs.Replace(ctx, fs.join("a/123"), fs.join("b/c/d")), should.BeNil)
		assert.Loosely(t, fs.isMissing("a/123"), should.BeTrue)
		assert.Loosely(t, fs.read("b/c/d"), should.Equal("xxx"))
	})

	t.Run("Replace replaces dir with a dir", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("a/123/456", "xxx")
		fs.write("b/c/d/456", "yyy")
		assert.Loosely(t, fs.Replace(ctx, fs.join("a/123"), fs.join("b/c/d")), should.BeNil)
		assert.Loosely(t, fs.isMissing("a/123"), should.BeTrue)
		assert.Loosely(t, fs.read("b/c/d/456"), should.Equal("xxx"))
	})

	t.Run("Replace replaces file in dir path with a directory", func(t *testing.T) {
		fs := tempFileSystem(t)
		fs.write("a/123", "xxx")
		fs.write("f", "yyy")
		assert.Loosely(t, fs.Replace(ctx, fs.join("f"), fs.join("a/123/456")), should.BeNil)
		assert.Loosely(t, fs.read("a/123/456"), should.Equal("yyy"))
	})

	t.Run("Replace works for very long paths", func(t *testing.T) {
		fs := tempFileSystem(t)
		// Windows runs into trouble with paths > 260 chars
		longPath1 := strings.Repeat("abc/", 260/4) + "file"
		longPath2 := strings.Repeat("xyz/", 260/4) + "file"
		assert.Loosely(t, len(longPath1), should.BeGreaterThan(260))
		fs.write(longPath1, "hi")
		fs.write(longPath2, "there")
		assert.Loosely(t, fs.Replace(ctx, fs.join(longPath1), fs.join(longPath2)), should.BeNil)
		assert.Loosely(t, fs.read(longPath2), should.Equal("hi"))
	})

	t.Run("Concurrency test", func(t *testing.T) {
		t.Skip("TODO(crbug/1442427): Test failed on windows.")

		const threads = 50
		fs := tempFileSystem(t)
		wg := sync.WaitGroup{}
		wg.Add(threads)
		for th := range threads {
			go func() {
				defer wg.Done()
				var oldpath string
				switch th % 3 {
				case 0: // replacing with a file
					oldpath = fmt.Sprintf("file_%d", th)
					fs.write(oldpath, "...")
				case 1: // replacing with an empty directory
					oldpath = fmt.Sprintf("empty_%d", th)
					fs.mkdir(oldpath)
				case 2: // replacing with a non-empty directory
					oldpath = fmt.Sprintf("dir_%d", th)
					fs.write(oldpath+"/file", "...")
				}
				if err := fs.Replace(ctx, fs.join(oldpath), fs.join("new/path")); err != nil {
					panic(err)
				}
			}()
		}
		wg.Wait()
	})
}

///////

// tempFileSystem returns FileSystem for tests built over a temp directory.
func tempFileSystem(t testing.TB) *tempFileSystemImpl {
	return &tempFileSystemImpl{NewFileSystem(t.TempDir(), ""), t}
}

type tempFileSystemImpl struct {
	FileSystem
	c testing.TB
}

// join returns absolute path given a slash separated path relative to Root().
func (f *tempFileSystemImpl) join(path string) string {
	return filepath.Join(f.Root(), filepath.FromSlash(path))
}

// write creates a file at a given slash separated path relative to Root().
func (f *tempFileSystemImpl) write(rel string, data string) {
	abs := f.join(rel)
	err := os.MkdirAll(filepath.Dir(abs), 0777)
	assert.NoErr(f.c, err)
	file, err := os.Create(abs)
	assert.NoErr(f.c, err)
	file.WriteString(data)
	assert.NoErr(f.c, file.Close())
}

// mkdir creates an empty directory.
func (f *tempFileSystemImpl) mkdir(rel string) {
	assert.NoErr(f.c, os.MkdirAll(f.join(rel), 0777))
}

// symlink creates a symlink.
func (f *tempFileSystemImpl) symlink(oldname, newname string) {
	assert.NoErr(f.c, os.Symlink(f.join(oldname), f.join(newname)))
}

// read reads an existing file at a given slash separated path relative to Root().
func (f *tempFileSystemImpl) read(rel string) string {
	fd, err := f.OpenFile(f.join(rel))
	assert.NoErr(f.c, err)
	defer fd.Close()

	data, err := io.ReadAll(fd)
	assert.NoErr(f.c, err)
	return string(data)
}

// readLink reads a symlink at a given slash separated path relative to Root().
func (f *tempFileSystemImpl) readLink(rel string) string {
	val, err := os.Readlink(f.join(rel))
	assert.NoErr(f.c, err)
	return val
}

// isMissing returns true if there's no file at a given slash separated path
// relative to Root().
func (f *tempFileSystemImpl) isMissing(rel string) bool {
	_, err := os.Stat(f.join(rel))
	return os.IsNotExist(err)
}

// isDir returns true if a file at a given slash separated path relative to
// Root() is a directory.
func (f *tempFileSystemImpl) isDir(rel string) bool {
	stat, err := os.Stat(f.join(rel))
	if err != nil {
		return false
	}
	return stat.IsDir()
}

// isFile returns true if a file at a given slash separated path relative to
// Root() is a file (not a directory).
func (f *tempFileSystemImpl) isFile(rel string) bool {
	stat, err := os.Stat(f.join(rel))
	if err != nil {
		return false
	}
	return !stat.IsDir()
}
