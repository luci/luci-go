// Copyright 2023 The LUCI Authors.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//	http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package actions

import (
	"context"
	"embed"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"testing"

	"go.chromium.org/luci/common/system/environ"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/cipkg/core"
	"go.chromium.org/luci/cipkg/testutils"
)

func TestProcessCopy(t *testing.T) {
	ctx := context.Background()

	t.Run("ok", func(t *testing.T) {
		ap := NewActionProcessor()
		pm := testutils.NewMockPackageManage("")

		copy := &core.ActionFilesCopy{
			Files: map[string]*core.ActionFilesCopy_Source{
				"test/file": {
					Content: &core.ActionFilesCopy_Source_Local_{
						Local: &core.ActionFilesCopy_Source_Local{Path: "something"},
					},
					Mode: uint32(fs.ModeSymlink),
				},
			},
		}

		pkg, err := ap.Process(ctx, "", pm, &core.Action{
			Name: "copy",
			Deps: []*core.Action{
				{Name: "something", Spec: &core.Action_Command{Command: &core.ActionCommand{}}},
			},
			Spec: &core.Action_Copy{Copy: copy},
		})
		assert.Loosely(t, err, should.BeNil)

		checkReexecArg(t, pkg.Derivation.Args, copy)
		assert.Loosely(t, environ.New(pkg.Derivation.Env).Get("something"), should.Equal(pkg.BuildDependencies[0].Handler.OutputDirectory()))
	})

	// DerivationID shouldn't depend on path if version is set.
	t.Run("version", func(t *testing.T) {
		ap := NewActionProcessor()
		pm := testutils.NewMockPackageManage("")

		copy1 := &core.ActionFilesCopy{
			Files: map[string]*core.ActionFilesCopy_Source{
				"test/file": {
					Content: &core.ActionFilesCopy_Source_Local_{
						Local: &core.ActionFilesCopy_Source_Local{Path: "something"},
					},
					Mode:    uint32(fs.ModeDir),
					Version: "abc",
				},
			},
		}

		pkg1, err := ap.Process(ctx, "", pm, &core.Action{
			Name: "copy",
			Deps: []*core.Action{
				{Name: "something", Spec: &core.Action_Command{Command: &core.ActionCommand{}}},
			},
			Spec: &core.Action_Copy{Copy: copy1},
		})
		assert.Loosely(t, err, should.BeNil)

		copy2 := &core.ActionFilesCopy{
			Files: map[string]*core.ActionFilesCopy_Source{
				"test/file": {
					Content: &core.ActionFilesCopy_Source_Local_{
						Local: &core.ActionFilesCopy_Source_Local{Path: "somethingelse"},
					},
					Mode:    uint32(fs.ModeDir),
					Version: "abc",
				},
			},
		}

		pkg2, err := ap.Process(ctx, "", pm, &core.Action{
			Name: "copy",
			Deps: []*core.Action{
				{Name: "something", Spec: &core.Action_Command{Command: &core.ActionCommand{}}},
			},
			Spec: &core.Action_Copy{Copy: copy2},
		})
		assert.Loosely(t, err, should.BeNil)

		assert.Loosely(t, pkg1.Derivation.Args, should.NotMatch(pkg2.Derivation.Args))
		assert.Loosely(t, pkg1.DerivationID, should.Equal(pkg2.DerivationID))
	})

	t.Run("version embedded", func(t *testing.T) {
		ap := NewActionProcessor()
		pm := testutils.NewMockPackageManage("")

		copyEmbed := &core.ActionFilesCopy{
			Files: map[string]*core.ActionFilesCopy_Source{
				"test/file": {
					Content: &core.ActionFilesCopy_Source_Embed_{
						Embed: &core.ActionFilesCopy_Source_Embed{Ref: "ref1", Path: "something"},
					},
					Mode:    uint32(fs.ModeDir),
					Version: "abc",
				},
			},
		}

		_, err := ap.Process(ctx, "", pm, &core.Action{
			Name: "copy",
			Spec: &core.Action_Copy{Copy: copyEmbed},
		})
		assert.Loosely(t, err, should.BeNil)
	})

	t.Run("output", func(t *testing.T) {
		ap := NewActionProcessor()
		pm := testutils.NewMockPackageManage("")

		copyOut := &core.ActionFilesCopy{
			Files: map[string]*core.ActionFilesCopy_Source{
				".": {
					Content: &core.ActionFilesCopy_Source_Output_{
						Output: &core.ActionFilesCopy_Source_Output{Name: "dep", Path: "."},
					},
					Mode: uint32(fs.ModeDir),
				},
			},
		}

		pkg1, err := ap.Process(ctx, "", pm, &core.Action{
			Name: "copy",
			Deps: []*core.Action{
				{Name: "dep", Spec: &core.Action_Command{Command: &core.ActionCommand{Args: []string{"v1"}}}},
			},
			Spec: &core.Action_Copy{Copy: copyOut},
		})
		assert.NoErr(t, err)

		pkg2, err := ap.Process(ctx, "", pm, &core.Action{
			Name: "copy",
			Deps: []*core.Action{
				{Name: "dep", Spec: &core.Action_Command{Command: &core.ActionCommand{Args: []string{"v2"}}}},
			},
			Spec: &core.Action_Copy{Copy: copyOut},
		})
		assert.NoErr(t, err)

		assert.That(t, pkg1.DerivationID, should.NotEqual(pkg2.DerivationID))

		// Relocatable when dep derivation ID is stable across storage paths.
		pm2 := testutils.NewMockPackageManage("/other")
		pkg3, err := ap.Process(ctx, "", pm2, &core.Action{
			Name: "copy",
			Deps: []*core.Action{
				{Name: "dep", Spec: &core.Action_Command{Command: &core.ActionCommand{Args: []string{"v1"}}}},
			},
			Spec: &core.Action_Copy{Copy: copyOut},
		})
		assert.NoErr(t, err)
		assert.That(t, pkg1.DerivationID, should.Equal(pkg3.DerivationID))
	})
}

//go:embed copy_test.go
var actionCopyTestEmbed embed.FS

func TestEmbedFSRegistration(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		e := newFilesCopyExecutor()
		assert.Loosely(t, func() { e.StoreEmbed("ref1", actionCopyTestEmbed) }, should.NotPanic)
		_, ok := e.LoadEmbed("ref1")
		assert.Loosely(t, ok, should.BeTrue)
		_, ok = e.LoadEmbed("ref2")
		assert.Loosely(t, ok, should.BeFalse)
	})
	t.Run("same ref", func(t *testing.T) {
		e := newFilesCopyExecutor()
		assert.Loosely(t, func() { e.StoreEmbed("ref1", actionCopyTestEmbed) }, should.NotPanic)
		assert.Loosely(t, func() { e.StoreEmbed("ref2", actionCopyTestEmbed) }, should.NotPanic)
		assert.Loosely(t, func() { e.StoreEmbed("ref1", actionCopyTestEmbed) }, should.Panic)
	})
	t.Run("sealed", func(t *testing.T) {
		e := newFilesCopyExecutor()
		assert.Loosely(t, func() { e.StoreEmbed("ref1", actionCopyTestEmbed) }, should.NotPanic)
		e.LoadEmbed("ref1")
		assert.Loosely(t, func() { e.StoreEmbed("ref2", actionCopyTestEmbed) }, should.Panic)
	})

	t.Run("global", func(t *testing.T) {
		RegisterEmbed("ref1", actionCopyTestEmbed)
		_, ok := defaultFilesCopyExecutor.LoadEmbed("ref1")
		assert.Loosely(t, ok, should.BeTrue)
	})
}

func TestExecuteCopy(t *testing.T) {
	setup := func(t *testing.T) (context.Context, *filesCopyExecutor, string) {
		t.Helper()
		return context.Background(), newFilesCopyExecutor(), t.TempDir()
	}

	t.Run("output", func(t *testing.T) {
		ctx, e, out := setup(t)
		ctx = environ.New([]string{"somedrv=/abc/efg"}).SetInCtx(ctx)
		a := &core.ActionFilesCopy{
			Files: map[string]*core.ActionFilesCopy_Source{
				filepath.FromSlash("test/file"): {
					Content: &core.ActionFilesCopy_Source_Output_{
						Output: &core.ActionFilesCopy_Source_Output{Name: "somedrv", Path: "something"},
					},
					Mode: uint32(fs.ModeSymlink),
				},
			},
		}

		err := e.Execute(ctx, a, out)
		assert.Loosely(t, err, should.BeNil)

		{
			l, err := os.Readlink(filepath.Join(out, "test/file"))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, l, should.Equal(filepath.FromSlash("/abc/efg/something")))
		}
	})

	t.Run("output dir to root", func(t *testing.T) {
		ctx, e, out := setup(t)
		src := t.TempDir()
		assert.NoErr(t, os.MkdirAll(filepath.Join(src, "bin"), 0o755))
		assert.NoErr(t, os.WriteFile(filepath.Join(src, "bin", "tool"), []byte("binary"), 0o555))

		ctx = environ.New([]string{"somedrv=" + src}).SetInCtx(ctx)
		a := &core.ActionFilesCopy{
			Files: map[string]*core.ActionFilesCopy_Source{
				".": {
					Content: &core.ActionFilesCopy_Source_Output_{
						Output: &core.ActionFilesCopy_Source_Output{Name: "somedrv", Path: "."},
					},
					Mode: uint32(fs.ModeDir),
				},
			},
		}

		assert.NoErr(t, e.Execute(ctx, a, out))
		b, err := os.ReadFile(filepath.Join(out, "bin", "tool"))
		assert.NoErr(t, err)
		assert.That(t, string(b), should.Equal("binary"))
	})

	t.Run("local", func(t *testing.T) {
		setupLocal := func(t *testing.T) (context.Context, *filesCopyExecutor, string, string) {
			t.Helper()
			ctx, e, out := setup(t)
			src := t.TempDir()
			f, err := os.Create(filepath.Join(src, "file"))
			assert.Loosely(t, err, should.BeNil)
			_, err = f.WriteString("content")
			assert.Loosely(t, err, should.BeNil)
			err = f.Close()
			assert.Loosely(t, err, should.BeNil)
			return ctx, e, out, src
		}

		t.Run("dir", func(t *testing.T) {
			ctx, e, out, src := setupLocal(t)
			a := &core.ActionFilesCopy{
				Files: map[string]*core.ActionFilesCopy_Source{
					filepath.FromSlash("test/dir"): {
						Content: &core.ActionFilesCopy_Source_Local_{
							Local: &core.ActionFilesCopy_Source_Local{Path: src},
						},
						Mode: uint32(fs.ModeDir),
					},
				},
			}

			err := e.Execute(ctx, a, out)
			assert.Loosely(t, err, should.BeNil)

			{
				f, err := os.Open(filepath.Join(out, filepath.FromSlash("test/dir/file")))
				assert.Loosely(t, err, should.BeNil)
				defer f.Close()
				b, err := io.ReadAll(f)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, string(b), should.Equal("content"))
			}
		})

		t.Run("file", func(t *testing.T) {
			ctx, e, out, src := setupLocal(t)
			a := &core.ActionFilesCopy{
				Files: map[string]*core.ActionFilesCopy_Source{
					filepath.FromSlash("test/file"): {
						Content: &core.ActionFilesCopy_Source_Local_{
							Local: &core.ActionFilesCopy_Source_Local{Path: filepath.Join(src, "file")},
						},
						Mode: uint32(0o666),
					},
				},
			}

			err := e.Execute(ctx, a, out)
			assert.Loosely(t, err, should.BeNil)

			{
				f, err := os.Open(filepath.Join(out, filepath.FromSlash("test/file")))
				assert.Loosely(t, err, should.BeNil)
				defer f.Close()
				b, err := io.ReadAll(f)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, string(b), should.Equal("content"))
			}
		})

		t.Run("symlink", func(t *testing.T) {
			ctx, e, out := setup(t)
			a := &core.ActionFilesCopy{
				Files: map[string]*core.ActionFilesCopy_Source{
					filepath.FromSlash("test/file"): {
						Content: &core.ActionFilesCopy_Source_Local_{
							Local: &core.ActionFilesCopy_Source_Local{Path: "something"},
						},
						Mode: uint32(fs.ModeSymlink),
					},
				},
			}

			err := e.Execute(ctx, a, out)
			assert.Loosely(t, err, should.BeNil)

			{
				l, err := os.Readlink(filepath.Join(out, "test/file"))
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, l, should.Equal(filepath.FromSlash("something")))
			}
		})
	})

	t.Run("embed", func(t *testing.T) {
		ctx, e, out := setup(t)
		e.StoreEmbed("something", actionCopyTestEmbed)

		a := &core.ActionFilesCopy{
			Files: map[string]*core.ActionFilesCopy_Source{
				filepath.FromSlash("test/files"): {
					Content: &core.ActionFilesCopy_Source_Embed_{
						Embed: &core.ActionFilesCopy_Source_Embed{Ref: "something"},
					},
					Mode: uint32(fs.ModeDir),
				},
				filepath.FromSlash("test/file"): {
					Content: &core.ActionFilesCopy_Source_Embed_{
						Embed: &core.ActionFilesCopy_Source_Embed{Ref: "something", Path: "copy_test.go"},
					},
					Mode: 0o666,
				},
			},
		}

		err := e.Execute(ctx, a, out)
		assert.Loosely(t, err, should.BeNil)

		{
			f, err := os.Open(filepath.Join(out, filepath.FromSlash("test/files/copy_test.go")))
			assert.Loosely(t, err, should.BeNil)
			defer f.Close()
			b, err := io.ReadAll(f)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, string(b), should.ContainSubstring("Test copy ref embed"))
		}
		{
			f, err := os.Open(filepath.Join(out, filepath.FromSlash("test/file")))
			assert.Loosely(t, err, should.BeNil)
			defer f.Close()
			b, err := io.ReadAll(f)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, string(b), should.ContainSubstring("Test copy ref embed"))
		}
	})

	t.Run("raw", func(t *testing.T) {
		t.Run("symlink", func(t *testing.T) {
			ctx, e, out := setup(t)
			a := &core.ActionFilesCopy{
				Files: map[string]*core.ActionFilesCopy_Source{
					filepath.FromSlash("test/file"): {
						Content: &core.ActionFilesCopy_Source_Raw{Raw: []byte("something")},
						Mode:    uint32(os.ModeSymlink),
					},
				},
			}

			err := e.Execute(ctx, a, out)
			assert.Loosely(t, err, should.NotBeNil)
			assert.Loosely(t, err.Error(), should.ContainSubstring("symlink is not supported"))
		})

		t.Run("dir", func(t *testing.T) {
			ctx, e, out := setup(t)
			a := &core.ActionFilesCopy{
				Files: map[string]*core.ActionFilesCopy_Source{
					filepath.FromSlash("test/file"): {
						Content: &core.ActionFilesCopy_Source_Raw{},
						Mode:    uint32(fs.ModeDir),
					},
				},
			}

			err := e.Execute(ctx, a, out)
			assert.Loosely(t, err, should.BeNil)

			{
				info, err := os.Stat(filepath.Join(out, filepath.FromSlash("test/file")))
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, info.IsDir(), should.BeTrue)
			}
		})

		t.Run("file", func(t *testing.T) {
			ctx, e, out := setup(t)
			a := &core.ActionFilesCopy{
				Files: map[string]*core.ActionFilesCopy_Source{
					filepath.FromSlash("test/file"): {
						Content: &core.ActionFilesCopy_Source_Raw{Raw: []byte("something")},
						Mode:    0o777,
					},
				},
			}

			err := e.Execute(ctx, a, out)
			assert.Loosely(t, err, should.BeNil)

			{
				f, err := os.Open(filepath.Join(out, filepath.FromSlash("test/file")))
				assert.Loosely(t, err, should.BeNil)
				defer f.Close()
				b, err := io.ReadAll(f)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, string(b), should.Equal("something"))

				// Windows will ignore mode bits
				if runtime.GOOS != "windows" {
					info, err := f.Stat()
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, info.Mode().Perm(), should.Equal(0o777))
				}
			}
		})
	})

	t.Run("mode/attrs", func(t *testing.T) {
		ctx, e, out := setup(t)
		a := &core.ActionFilesCopy{
			Files: map[string]*core.ActionFilesCopy_Source{
				filepath.FromSlash("test/file"): {
					Content:  &core.ActionFilesCopy_Source_Raw{Raw: []byte("something")},
					Mode:     0o777,
					WinAttrs: 0x4, // FILE_ATTRIBUTE_SYSTEM
				},
			},
		}

		err := e.Execute(ctx, a, out)
		assert.Loosely(t, err, should.BeNil)

		{
			f, err := os.Open(filepath.Join(out, filepath.FromSlash("test/file")))
			assert.Loosely(t, err, should.BeNil)
			defer f.Close()
			b, err := io.ReadAll(f)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, string(b), should.Equal("something"))

			info, err := f.Stat()
			assert.Loosely(t, err, should.BeNil)
			if runtime.GOOS == "windows" {
				// *syscall.Win32FileAttributeData
				assert.Loosely(t, reflect.ValueOf(info.Sys()).Elem().FieldByName("FileAttributes").Uint()&0x4, should.NotBeZero)
			} else {
				assert.Loosely(t, info.Mode().Perm(), should.Equal(0o777))
			}
		}
	})
}

func TestReexecExecuteCopy(t *testing.T) {
	ap := NewActionProcessor()
	pm := testutils.NewMockPackageManage("")
	ctx := context.Background()
	out := t.TempDir()

	pkg, err := ap.Process(ctx, "", pm, &core.Action{
		Name: "copy",
		Spec: &core.Action_Copy{Copy: &core.ActionFilesCopy{
			Files: map[string]*core.ActionFilesCopy_Source{
				filepath.FromSlash("test/file"): {
					Content: &core.ActionFilesCopy_Source_Raw{Raw: []byte("something")},
					Mode:    0o777,
				},
			},
		}},
	})
	assert.Loosely(t, err, should.BeNil)

	runWithDrv(t, ctx, pkg.Derivation, out)

	{
		f, err := os.Open(filepath.Join(out, "test", "file"))
		assert.Loosely(t, err, should.BeNil)
		defer f.Close()
		b, err := io.ReadAll(f)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, string(b), should.Equal("something"))
		// Windows will ignore mode bits
		if runtime.GOOS != "windows" {
			info, err := f.Stat()
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, info.Mode().Perm(), should.Equal(0o777))
		}
	}
}
