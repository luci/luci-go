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
	"testing"

	"go.chromium.org/luci/auth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestPathValidation(t *testing.T) {
	t.Run(`Path too short.`, func(t *testing.T) {
		err := validateCryptoKeysKMSPath("bad/path")
		assert.Loosely(t, err, should.ErrLike("path should have the form"))
	})
	t.Run(`Path too long.`, func(t *testing.T) {
		err := validateCryptoKeysKMSPath("bad/long/long/long/long/long/long/long/long/long/path")
		assert.Loosely(t, err, should.ErrLike("path should have the form"))
	})
	t.Run(`Path misspelling.`, func(t *testing.T) {
		err := validateCryptoKeysKMSPath("projects/chromium/oops/global/keyRings/test/cryptoKeys/my_key")
		assert.Loosely(t, err, should.ErrLike("expected component 3"))
	})
	t.Run(`Good path.`, func(t *testing.T) {
		err := validateCryptoKeysKMSPath("projects/chromium/locations/global/keyRings/test/cryptoKeys/my_key")
		assert.Loosely(t, err, should.BeNil)
	})
	t.Run(`Good path with version.`, func(t *testing.T) {
		err := validateCryptoKeysKMSPath("projects/chromium/locations/global/keyRings/test/cryptoKeys/my_key/cryptoKeyVersions/1")
		assert.Loosely(t, err, should.BeNil)
	})
	t.Run(`Support leading slash.`, func(t *testing.T) {
		err := validateCryptoKeysKMSPath("/projects/chromium/locations/global/keyRings/test/cryptoKeys/my_key")
		assert.Loosely(t, err, should.BeNil)
	})
}

func TestCryptoRunParse(t *testing.T) {
	ctx := context.Background()
	path := "/projects/chromium/locations/global/keyRings/test/cryptoKeys/my_key"
	flags := []string{"-input", "hello", "-output", "goodbye"}
	testParse := func(flags, args []string) error {
		c := cryptRun{}
		c.Init(auth.Options{})
		c.GetFlags().Parse(flags)
		return c.Parse(ctx, args)
	}
	t.Run(`Make sure that Parse fails with no positional args.`, func(t *testing.T) {
		err := testParse(flags, []string{})
		assert.Loosely(t, err, should.ErrLike("positional arguments missing"))
	})
	t.Run(`Make sure that Parse fails with too many positional args.`, func(t *testing.T) {
		err := testParse(flags, []string{"one", "two"})
		assert.Loosely(t, err, should.ErrLike("unexpected positional arguments"))
	})
	t.Run(`Make sure that Parse fails with no input.`, func(t *testing.T) {
		err := testParse([]string{"-output", "goodbye"}, []string{path})
		assert.Loosely(t, err, should.ErrLike("input file"))
	})
	t.Run(`Make sure that Parse fails with no output.`, func(t *testing.T) {
		err := testParse([]string{"-input", "hello"}, []string{path})
		assert.Loosely(t, err, should.ErrLike("output location"))
	})
	t.Run(`Make sure that Parse fails with bad key path.`, func(t *testing.T) {
		err := testParse(flags, []string{"abcdefg"})
		assert.Loosely(t, err, should.NotBeNil)
	})
	t.Run(`Make sure that Parse works with everything set right.`, func(t *testing.T) {
		err := testParse(flags, []string{path})
		assert.Loosely(t, err, should.BeNil)
	})
}

func TestVerifyRunParse(t *testing.T) {
	ctx := context.Background()
	path := "/projects/chromium/locations/global/keyRings/test/cryptoKeys/my_key/cryptoKeyVersions/1"
	flags := []string{"-input", "hello", "-input-sig", "goodbye"}
	testParse := func(flags, args []string) error {
		v := verifyRun{}
		v.Init(auth.Options{})
		v.GetFlags().Parse(flags)
		return v.Parse(ctx, args)
	}
	t.Run(`Make sure that Parse fails with no positional args.`, func(t *testing.T) {
		err := testParse(flags, []string{})
		assert.Loosely(t, err, should.ErrLike("positional arguments missing"))
	})
	t.Run(`Make sure that Parse fails with too many positional args.`, func(t *testing.T) {
		err := testParse(flags, []string{"one", "two"})
		assert.Loosely(t, err, should.ErrLike("unexpected positional arguments"))
	})
	t.Run(`Make sure that Parse fails with no input.`, func(t *testing.T) {
		err := testParse([]string{"-input-sig", "goodbye"}, []string{path})
		assert.Loosely(t, err, should.ErrLike("input file"))
	})
	t.Run(`Make sure that Parse fails with no input sig.`, func(t *testing.T) {
		err := testParse([]string{"-input", "hello"}, []string{path})
		assert.Loosely(t, err, should.ErrLike("input sig"))
	})
	t.Run(`Make sure that Parse fails with bad key path.`, func(t *testing.T) {
		err := testParse(flags, []string{"abcdefg"})
		assert.Loosely(t, err, should.NotBeNil)
	})
	t.Run(`Make sure that Parse works with everything set right.`, func(t *testing.T) {
		err := testParse(flags, []string{path})
		assert.Loosely(t, err, should.BeNil)
	})
}

func TestSignRunParse(t *testing.T) {
	ctx := context.Background()
	path := "/projects/chromium/locations/global/keyRings/test/cryptoKeys/my_key/cryptoKeyVersions/1"
	flags := []string{"-input", "hello", "-output", "goodbye"}
	testParse := func(flags, args []string) error {
		s := signRun{}
		s.Init(auth.Options{})
		s.GetFlags().Parse(flags)
		return s.Parse(ctx, args)
	}
	t.Run(`Make sure that Parse fails with no positional args.`, func(t *testing.T) {
		err := testParse(flags, []string{})
		assert.Loosely(t, err, should.ErrLike("positional arguments missing"))
	})
	t.Run(`Make sure that Parse fails with too many positional args.`, func(t *testing.T) {
		err := testParse(flags, []string{"one", "two"})
		assert.Loosely(t, err, should.ErrLike("unexpected positional arguments"))
	})
	t.Run(`Make sure that Parse fails with no input.`, func(t *testing.T) {
		err := testParse([]string{"-output", "goodbye"}, []string{path})
		assert.Loosely(t, err, should.ErrLike("input file"))
	})
	t.Run(`Make sure that Parse fails with no input sig.`, func(t *testing.T) {
		err := testParse([]string{"-input", "hello"}, []string{path})
		assert.Loosely(t, err, should.ErrLike("output location"))
	})
	t.Run(`Make sure that Parse fails with bad key path.`, func(t *testing.T) {
		err := testParse(flags, []string{"abcdefg"})
		assert.Loosely(t, err, should.NotBeNil)
	})
	t.Run(`Make sure that Parse works with everything set right.`, func(t *testing.T) {
		err := testParse(flags, []string{path})
		assert.Loosely(t, err, should.BeNil)
	})
}

func TestDownloadRunParse(t *testing.T) {
	ctx := context.Background()
	path := "/projects/chromium/locations/global/keyRings/test/cryptoKeys/my_key/cryptoKeyVersions/1"
	flags := []string{"-output", "goodbye"}
	testParse := func(flags, args []string) error {
		d := downloadRun{}
		d.Init(auth.Options{})
		d.GetFlags().Parse(flags)
		return d.Parse(ctx, args)
	}
	t.Run(`Make sure that Parse fails with no positional args.`, func(t *testing.T) {
		err := testParse(flags, []string{})
		assert.Loosely(t, err, should.ErrLike("positional arguments missing"))
	})
	t.Run(`Make sure that Parse fails with too many positional args.`, func(t *testing.T) {
		err := testParse(flags, []string{"one", "two"})
		assert.Loosely(t, err, should.ErrLike("unexpected positional arguments"))
	})
	t.Run(`Make sure that Parse fails with input.`, func(t *testing.T) {
		err := testParse([]string{"-input", "hello", "-output", "goodbye"}, []string{path})
		assert.Loosely(t, err, should.ErrLike("output location"))
	})
	t.Run(`Make sure that Parse fails with bad key path.`, func(t *testing.T) {
		err := testParse(flags, []string{"abcdefg"})
		assert.Loosely(t, err, should.NotBeNil)
	})
	t.Run(`Make sure that Parse works with everything set right.`, func(t *testing.T) {
		err := testParse(flags, []string{path})
		assert.Loosely(t, err, should.BeNil)
	})
}
