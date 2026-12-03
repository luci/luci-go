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

// Package assert contains helper functions for making fatal fluent truth
// comparisons which call t.FailNow() on failure.
//
// Example:
//
//	assert.NoErr(t, err)
//	assert.That(t, 10, should.Equal(20))
//	assert.Loosely(t, myCustomInt(10), should.Equal(20))
//
// In the example above, the test case halts immediately on the first failing
// assertion, because `assert` functions call t.FailNow().
//
// This package has a sibling package `check` which instead calls t.Fail(),
// allowing tests to make multiple checks without halting.
//
// See [go.chromium.org/luci/common/testing/truth] for idiomatic usage guidance.
package assert
