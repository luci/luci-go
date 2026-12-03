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
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/testing/registry"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"

	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/appengine/impl/metadata"
)

func init() {
	registry.RegisterCmpOption(cmp.AllowUnexported(captureRoot{}))
}

func TestResolveCaptureRoots(t *testing.T) {
	t.Parallel()

	t.Run("defaults to root when no includes", func(t *testing.T) {
		roots, err := resolveCaptureRoots(nil, nil)
		assert.NoErr(t, err)
		assert.That(t, roots, should.Match([]captureRoot{
			{prefix: ""},
		}))
		assert.That(t, formatCommand(roots), should.Equal("cipd_acl_capture"))
	})

	t.Run("normalizes and deduplicates includes", func(t *testing.T) {
		roots, err := resolveCaptureRoots([]string{"b/", "a/sub", "a/", "b"}, nil)
		assert.NoErr(t, err)
		assert.That(t, roots, should.Match([]captureRoot{
			{prefix: "a"},
			{prefix: "b"},
		}))
	})

	t.Run("attaches excludes to owning root", func(t *testing.T) {
		roots, err := resolveCaptureRoots(
			[]string{"some/prefix"},
			[]string{"some/prefix/unrelated/", "some/prefix/deep/child"},
		)
		assert.NoErr(t, err)
		assert.That(t, roots, should.Match([]captureRoot{
			{
				prefix:   "some/prefix",
				excludes: []string{"some/prefix/deep/child", "some/prefix/unrelated"},
			},
		}))
	})

	t.Run("drops redundant and out-of-scope excludes", func(t *testing.T) {
		roots, err := resolveCaptureRoots(
			[]string{"some/prefix"},
			[]string{
				"other",
				"some",
				"some/prefix/deep",
				"some/prefix/deep/child",
			},
		)
		assert.NoErr(t, err)
		assert.That(t, roots, should.Match([]captureRoot{
			{
				prefix:   "some/prefix",
				excludes: []string{"some/prefix/deep"},
			},
		}))
	})

	t.Run("supports re-inclusion under excluded subtree", func(t *testing.T) {
		roots, err := resolveCaptureRoots(
			[]string{"a", "a/b/c", "a/b/c/d"},
			[]string{"a/b", "a/b/e", "a/b/c/f", "a/g"},
		)
		assert.NoErr(t, err)
		assert.That(t, roots, should.Match([]captureRoot{
			{
				prefix:   "a",
				excludes: []string{"a/b", "a/g"},
			},
			{
				prefix:   "a/b/c",
				excludes: []string{"a/b/c/f"},
			},
		}))
	})

	t.Run("supports root with exclude and re-inclusion", func(t *testing.T) {
		roots, err := resolveCaptureRoots(
			[]string{"/", "a/b"},
			[]string{"a"},
		)
		assert.NoErr(t, err)
		assert.That(t, roots, should.Match([]captureRoot{
			{
				prefix:   "",
				excludes: []string{"a"},
			},
			{
				prefix: "a/b",
			},
		}))
		assert.That(t, formatCommand(roots), should.Equal("cipd_acl_capture -exclude a / a/b"))
	})

	t.Run("rejects bad include prefix", func(t *testing.T) {
		_, err := resolveCaptureRoots([]string{"/leading"}, nil)
		assert.ErrIsLike(t, err, `bad prefix "/leading"`)
	})

	t.Run("rejects bad exclude prefix", func(t *testing.T) {
		_, err := resolveCaptureRoots([]string{"a"}, []string{"BAD_CAPS"})
		assert.ErrIsLike(t, err, `exclude: bad prefix "BAD_CAPS"`)
	})

	t.Run("rejects exact include and exclude collision", func(t *testing.T) {
		_, err := resolveCaptureRoots([]string{"a/b"}, []string{"a/b/"})
		assert.ErrIsLike(t, err, `prefix "a/b" cannot be both included and excluded`)
	})

	t.Run("rejects excluding default root", func(t *testing.T) {
		_, err := resolveCaptureRoots(nil, []string{"/"})
		assert.ErrIsLike(t, err, `prefix "" cannot be both included and excluded`)
	})
}

func TestCapture(t *testing.T) {
	t.Parallel()

	ctx := memory.Use(context.Background())
	storage := metadata.GetStorage()
	ts := timestamppb.New(time.Unix(1700000000, 0).UTC())

	seed := func(prefix string, acls ...*repopb.PrefixMetadata_ACL) {
		t.Helper()
		_, err := storage.UpdateMetadata(ctx, prefix, func(_ context.Context, md *repopb.PrefixMetadata) error {
			md.UpdateTime = ts
			md.UpdateUser = "user:seeder@example.com"
			md.Acls = acls
			return nil
		})
		assert.NoErr(t, err)
	}

	acl := func(role repopb.Role, principals ...string) *repopb.PrefixMetadata_ACL {
		return &repopb.PrefixMetadata_ACL{
			Role:       role,
			Principals: principals,
		}
	}

	seed("some",
		acl(repopb.Role_READER, "group:some-readers"),
		acl(repopb.Role_OWNER, "user:top-owner@example.com"),
	)
	seed("some/prefix",
		acl(repopb.Role_READER, "anonymous:anonymous", "group:some-readers"),
		acl(repopb.Role_WRITER, "group:prefix-writers"),
		acl(repopb.Role_OWNER, "group:administrators"),
	)
	seed("some/prefix/sub",
		acl(repopb.Role_READER, "group:prefix-writers"),
		acl(repopb.Role_WRITER, "user:sub-writer@example.com"),
		acl(repopb.Role_OWNER, "group:prefix-writers"),
	)
	seed("some/prefix/redundant",
		acl(repopb.Role_READER, "group:some-readers", "group:prefix-writers"),
	)
	seed("some/prefix/deep",
		acl(repopb.Role_READER, "group:deep-readers"),
	)
	seed("some/prefix/deep/child",
		acl(repopb.Role_OWNER, "group:other-project-owners"),
	)
	seed("some/prefix/deep/child/grandchild",
		acl(repopb.Role_WRITER, "group:grandchild-writers"),
	)
	seed("some/prefix/deep/child/grandchild/back",
		acl(repopb.Role_READER, "group:back-readers"),
	)
	seed("some/prefix/deep/child-sibling",
		acl(repopb.Role_WRITER, "group:sibling-writers"),
	)
	seed("some/prefix/unrelated/nested",
		acl(repopb.Role_OWNER, "group:unrelated-owners"),
	)
	seed("other",
		acl(repopb.Role_OWNER, "group:other-owners"),
	)

	cases := []struct {
		name     string
		includes []string
		excludes []string
		golden   string
	}{
		{
			name:     "basic",
			includes: []string{"some/prefix"},
			golden:   "basic.star",
		},
		{
			name:     "exclude",
			includes: []string{"some/prefix"},
			excludes: []string{"some/prefix/deep/child", "some/prefix/unrelated"},
			golden:   "exclude.star",
		},
		{
			name:     "reinclude",
			includes: []string{"some/prefix", "some/prefix/deep/child/grandchild/back"},
			excludes: []string{"some/prefix/deep/child", "some/prefix/unrelated"},
			golden:   "reinclude.star",
		},
		{
			name:     "root with exclude",
			excludes: []string{"some/prefix/deep/child", "other"},
			golden:   "root_with_exclude.star",
		},
		{
			name:     "empty root",
			includes: []string{"empty/prefix"},
			golden:   "empty_root.star",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			roots, err := resolveCaptureRoots(tc.includes, tc.excludes)
			assert.NoErr(t, err)

			var buf bytes.Buffer
			err = capture(ctx, &buf, roots)
			assert.NoErr(t, err)

			want, err := os.ReadFile(filepath.Join("testdata", tc.golden))
			assert.NoErr(t, err)

			assert.That(t, buf.String(), should.Equal(string(want)))
		})
	}
}
