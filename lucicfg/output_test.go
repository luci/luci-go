// Copyright 2019 The LUCI Authors.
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

package lucicfg

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestOutput(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	original := map[string][]byte{
		"a.cfg":        []byte("a\n"),
		"subdir/b.cfg": []byte("b\n"),
	}

	setupDir := func(t *testing.T) (tmp string, read func(string) string, write func(string, string)) {
		t.Helper()
		tmp = t.TempDir()
		path := func(p string) string {
			return filepath.Join(tmp, filepath.FromSlash(p))
		}
		read = func(p string) string {
			t.Helper()
			body, err := os.ReadFile(path(p))
			assert.Loosely(t, err, should.BeNil)
			return string(body)
		}
		write = func(p, body string) {
			t.Helper()
			assert.Loosely(t, os.WriteFile(path(p), []byte(body), 0600), should.BeNil)
		}
		assert.Loosely(t, os.Mkdir(path("subdir"), 0700), should.BeNil)
		for k, v := range original {
			write(k, string(v))
		}
		return tmp, read, write
	}

	t.Run("Writing", func(t *testing.T) {
		tmp, read, _ := setupDir(t)
		out := Output{
			Data: map[string]Datum{
				"a":     BlobDatum("111"),
				"dir/a": BlobDatum("222"),
			},
		}
		changed, unchanged, err := out.Write(tmp, false)
		assert.Loosely(t, changed, should.Match([]string{"a", "dir/a"}))
		assert.Loosely(t, unchanged, should.HaveLength(0))
		assert.Loosely(t, err, should.BeNil)

		assert.Loosely(t, read("a"), should.Match("111"))
		assert.Loosely(t, read("dir/a"), should.Match("222"))

		out.Data["a"] = BlobDatum("333")
		changed, unchanged, err = out.Write(tmp, false)
		assert.Loosely(t, changed, should.Match([]string{"a"}))
		assert.Loosely(t, unchanged, should.Match([]string{"dir/a"}))
		assert.Loosely(t, err, should.BeNil)

		assert.Loosely(t, read("a"), should.Match("333"))
	})

	t.Run("DiscardChangesToUntracked", func(t *testing.T) {
		generated := func() Output {
			return Output{
				Data: map[string]Datum{
					"a.cfg":        BlobDatum("new a\n"),
					"subdir/b.cfg": BlobDatum("new b\n"),
				},
			}
		}

		t.Run("No untracked", func(t *testing.T) {
			out := generated()
			assert.Loosely(t, out.DiscardChangesToUntracked(ctx, []string{"**/*"}, "-"), should.BeNil)
			assert.Loosely(t, out.Data, should.Match(generated().Data))
		})

		t.Run("Untracked files are restored from disk", func(t *testing.T) {
			tmp, _, _ := setupDir(t)
			out := generated()
			assert.Loosely(t, out.DiscardChangesToUntracked(ctx, []string{"!*/b.cfg"}, tmp), should.BeNil)
			assert.Loosely(t, out.Data, should.Match(map[string]Datum{
				"a.cfg":        generated().Data["a.cfg"],
				"subdir/b.cfg": BlobDatum(original["subdir/b.cfg"]),
			}))
		})

		t.Run("Untracked files are discarded when dumping to stdout", func(t *testing.T) {
			out := generated()
			assert.Loosely(t, out.DiscardChangesToUntracked(ctx, []string{"!*/b.cfg"}, "-"), should.BeNil)
			assert.Loosely(t, out.Data, should.Match(map[string]Datum{
				"a.cfg": generated().Data["a.cfg"],
			}))
		})

		t.Run("Untracked files are discarded if don't exist on disk", func(t *testing.T) {
			tmp, _, _ := setupDir(t)
			out := Output{
				Data: map[string]Datum{
					"c.cfg": BlobDatum("generated"),
				},
			}
			assert.Loosely(t, out.DiscardChangesToUntracked(ctx, []string{"!c.cfg"}, tmp), should.BeNil)
			assert.Loosely(t, out.Data, should.HaveLength(0))
		})
	})

	t.Run("Reading", func(t *testing.T) {
		newOut := func() Output {
			return Output{
				Data: map[string]Datum{
					"m1": BlobDatum("111"),
					"m2": BlobDatum("222"),
				},
			}
		}

		t.Run("Success", func(t *testing.T) {
			tmp, _, write := setupDir(t)
			out := newOut()
			write("m1", "new 1")
			write("m2", "new 2")

			assert.Loosely(t, out.Read(tmp), should.BeNil)
			assert.Loosely(t, out.Data, should.Match(map[string]Datum{
				"m1": BlobDatum("new 1"),
				"m2": BlobDatum("new 2"),
			}))
		})

		t.Run("Missing file", func(t *testing.T) {
			tmp, _, write := setupDir(t)
			out := newOut()
			write("m1", "new 1")
			assert.Loosely(t, out.Read(tmp), should.NotBeNil)
		})
	})

	t.Run("Compares protos semantically", func(t *testing.T) {
		setupProtos := func(t *testing.T) (tmp string, out Output, read func(string) string, write func(string, string)) {
			t.Helper()
			tmp, read, write = setupDir(t)
			// Write the initial version.
			out = Output{
				Data: map[string]Datum{
					"m1": &MessageDatum{Header: "", Message: testMessage(111, 0)},
					"m2": &MessageDatum{Header: "# Header\n", Message: testMessage(222, 0)},
				},
			}
			changed, unchanged, err := out.Write(tmp, false)
			assert.Loosely(t, changed, should.Match([]string{"m1", "m2"}))
			assert.Loosely(t, unchanged, should.HaveLength(0))
			assert.Loosely(t, err, should.BeNil)

			assert.Loosely(t, read("m1"), should.Match("i: 111\n"))
			assert.Loosely(t, read("m2"), should.Match("# Header\ni: 222\n"))
			return tmp, out, read, write
		}

		t.Run("Ignores formatting", func(t *testing.T) {
			setupUnformatted := func(t *testing.T) (tmp string, out Output, read func(string) string) {
				t.Helper()
				tmp, out, read, write := setupProtos(t)
				// Mutate m2 in insignificant way (strip the header).
				write("m2", "i:     222")

				// If using semantic comparison, recognizes nothing has changed.
				cmp, err := out.Compare(tmp, true)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, cmp, should.Match(map[string]CompareResult{
					"m1": Identical,
					"m2": SemanticallyEqual,
				}))

				// Byte-to-byte comparison recognizes the change.
				cmp, err = out.Compare(tmp, false)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, cmp, should.Match(map[string]CompareResult{
					"m1": Identical,
					"m2": Different,
				}))
				return tmp, out, read
			}

			t.Run("Write, force=false", func(t *testing.T) {
				tmp, out, _ := setupUnformatted(t)
				// Output didn't really change, so nothing is overwritten.
				changed, unchanged, err := out.Write(tmp, false)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, changed, should.HaveLength(0))
				assert.Loosely(t, unchanged, should.Match([]string{"m1", "m2"}))
			})

			t.Run("Write, force=true", func(t *testing.T) {
				tmp, out, read := setupUnformatted(t)
				// We ask to overwrite files even if they all are semantically same.
				changed, unchanged, err := out.Write(tmp, true)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, changed, should.Match([]string{"m2"}))
				assert.Loosely(t, unchanged, should.Match([]string{"m1"}))

				// Overwrote it on disk.
				assert.Loosely(t, read("m2"), should.Match("# Header\ni: 222\n"))
			})
		})

		t.Run("Detects real changes", func(t *testing.T) {
			tmp, out, _, write := setupProtos(t)
			// Overwrite m2 with something semantically different.
			write("m2", "i: 333")

			// Detected it.
			cmp, err := out.Compare(tmp, true)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, cmp, should.Match(map[string]CompareResult{
				"m1": Identical,
				"m2": Different,
			}))

			// Writes it to disk, even when force=false.
			changed, unchanged, err := out.Write(tmp, false)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, changed, should.Match([]string{"m2"}))
			assert.Loosely(t, unchanged, should.Match([]string{"m1"}))
		})

		t.Run("Handles bad protos", func(t *testing.T) {
			tmp, out, _, write := setupProtos(t)
			// Overwrite m2 with some garbage.
			write("m2", "not a text proto")

			// Detected the file as changed.
			cmp, err := out.Compare(tmp, true)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, cmp, should.Match(map[string]CompareResult{
				"m1": Identical,
				"m2": Different,
			}))
		})
	})

	t.Run("ConfigSets", func(t *testing.T) {
		data := map[string]Datum{
			"f1":          BlobDatum("0"),
			"dir1/f2":     BlobDatum("1"),
			"dir1/f3":     BlobDatum("2"),
			"dir1/sub/f4": BlobDatum("3"),
			"dir2/f5":     BlobDatum("4"),
		}

		// Same data, as raw bytes.
		everything := map[string][]byte{}
		for k, v := range data {
			everything[k], _ = v.Bytes()
		}

		cases := []struct {
			name   string
			roots  map[string]string
			expect []ConfigSet
		}{
			{
				name:   "No roots",
				roots:  map[string]string{},
				expect: nil,
			},
			{
				name:  "Empty set",
				roots: map[string]string{"set": "zzz"},
				expect: []ConfigSet{
					{
						Name: "set",
						Data: map[string][]byte{},
					},
				},
			},
			{
				name:  "`.` root",
				roots: map[string]string{"set": "."},
				expect: []ConfigSet{
					{
						Name: "set",
						Data: everything,
					},
				},
			},
			{
				name:  "Subdir root",
				roots: map[string]string{"set": "dir1/."},
				expect: []ConfigSet{
					{
						Name: "set",
						Data: map[string][]byte{
							"f2":     []byte("1"),
							"f3":     []byte("2"),
							"sub/f4": []byte("3"),
						},
					},
				},
			},
			{
				name: "Multiple roots",
				roots: map[string]string{
					"set1": "dir1",
					"set2": "dir2",
					"set3": "dir1/sub", // intersecting sets are OK
				},
				expect: []ConfigSet{
					{
						Name: "set1",
						Data: map[string][]byte{
							"f2":     []byte("1"),
							"f3":     []byte("2"),
							"sub/f4": []byte("3"),
						},
					},
					{
						Name: "set2",
						Data: map[string][]byte{
							"f5": []byte("4"),
						},
					},
					{
						Name: "set3",
						Data: map[string][]byte{
							"f4": []byte("3"),
						},
					},
				},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				out := Output{
					Data:  data,
					Roots: tc.roots,
				}
				cs, err := out.ConfigSets()
				assert.Loosely(t, err, should.BeNil)
				if tc.expect == nil {
					assert.Loosely(t, cs, should.HaveLength(0))
				} else {
					assert.Loosely(t, cs, should.Match(tc.expect))
				}
			})
		}
	})
}
