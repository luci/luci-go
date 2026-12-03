// Copyright 2024 The LUCI Authors.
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

// Package check contains helper functions for making non-fatal fluent truth
// comparisons which call t.Fail() on failure.
//
// This is the preferred form for assertions that do not need to halt the test
// on failure, allowing subsequent checks to still run and report all failures
// at once.
//
// Example:
//
//	check.NoErr(t, err)
//	check.That(t, 10, should.Equal(20))
//	check.Loosely(t, myCustomInt(10), should.Equal(20))
//
// The functions in check return a boolean value (`true` if the check passed),
// and can be used to gate dependent checks or assertions:
//
//	if check.Loosely(t, got, should.NotBeNil) {
//	  check.That(t, got.Field, should.Equal("expected"))
//	}
//
// This package has a sibling package `assert` which instead calls t.FailNow(),
// causing tests to immediately halt on the first failure.
//
// See [go.chromium.org/luci/common/testing/truth] for idiomatic usage guidance.
package check
