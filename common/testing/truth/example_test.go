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

package truth_test

import (
	"errors"
	"strings"

	"github.com/google/go-cmp/cmp"

	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/check"
	"go.chromium.org/luci/common/testing/truth/comparison"
	"go.chromium.org/luci/common/testing/truth/failure"
	"go.chromium.org/luci/common/testing/truth/should"
)

func Example_basic_usage() {
	// For the example we disable colorization, verbosity and fullpaths to make
	// the Output stable.
	defer disableColorization()()
	defer disableVerbosity()()
	defer disableFullpath()()

	// NOTE: in a real test, you would use `*testing.T` or similar - not something
	// like FakeTB. This will also show filename:lineno in the Output below, but
	// this is omitted for this example.
	t := new(fakeTB)

	check.That(t, 100, should.Equal(100)) // OK - no output
	check.That(t, 100, should.Equal(102)) // Fails!

	// Does not compile:
	// check.That(t, uint8(8), should.Equal(8))
	// check.That(t, 100, should.Equal("hello"))

	check.Loosely(t, 100, should.Equal(100))    // OK
	check.Loosely(t, uint8(8), should.Equal(8)) // OK, Compiles

	check.Loosely(t, 100, should.Equal(144))     // Fails!
	check.Loosely(t, 100, should.Equal("hello")) // Fails!

	// Long outputs automatically get diffed.
	veryLongA := strings.Repeat("X", 1000) + "arg" + strings.Repeat("X", 1000)
	veryLongB := strings.Repeat("X", 1000) + "B" + strings.Repeat("X", 1000)
	check.That(t, veryLongA, should.Equal(veryLongB))

	// Output:
	// --- FAIL: FakeTestName (0.00s)
	//     filename.go:NN: check.That should.Equal[int] FAILED
	//         Actual: 100
	//         Expected: 102
	//     filename.go:NN: check.Loosely should.Equal[int] FAILED
	//         Actual: 100
	//         Expected: 144
	//     filename.go:NN: check.Loosely comparison.Func[string].CastCompare FAILED
	//         ActualType: int
	//     filename.go:NN: check.That should.Equal[string] FAILED
	//         Actual [verbose value len=2005 (pass -v to see)]
	//         Expected [verbose value len=2003 (pass -v to see)]
	//         Diff: \
	//               strings.Join({
	//               	... // 872 identical bytes
	//               	"XXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX",
	//               	"XXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX",
	//             - 	"arg",
	//             + 	"B",
	//               	"XXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX",
	//               	"XXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXXX",
	//               	... // 872 identical bytes
	//               }, "")
}

func Example_helpers_with_line_context() {
	// For the example we disable colorization, verbosity and fullpaths to make
	// the Output stable.
	defer disableColorization()()
	defer disableVerbosity()()
	defer disableFullpath()()

	// NOTE: in a real test, you would use `*testing.T` or similar - not something
	// like FakeTB. This will also show filename:lineno in the Output below, but
	// this is omitted for this example.
	t := new(fakeTB)

	helper := func(expect int) {
		// tell go testing that it should skip this function when finding
		// the filename.go:NN value to print next to the error message.
		t.Helper()

		check.That(t, 10, should.Equal(expect), truth.LineContext()) // line 104
	}

	helper(10) // line 107

	helper(20) // line 109

	// Output:
	// --- FAIL: FakeTestName (0.00s)
	//     filename.go:NN: check.That should.Equal[int] FAILED
	//         (at example_test.go:104)
	//         Actual: 10
	//         Expected: 20
}

func Example_errors() {
	defer disableColorization()()
	defer disableVerbosity()()
	defer disableFullpath()()

	t := new(fakeTB)

	// Prefer assert.NoErr / check.NoErr over Loosely(t, err, should.BeNil).
	var okErr error
	assert.NoErr(t, okErr)

	// On failure, NoErr and ErrIsLike render structured error details.
	// Note: with a real *testing.T, assert.NoErr would halt the test here;
	// fakeTB.FailNow is a no-op so the example can continue.
	err := errors.New("connection refused")
	assert.NoErr(t, err)
	check.ErrIsLike(t, err, "timeout")

	// Output:
	// --- FAIL: FakeTestName (0.00s)
	//     filename.go:NN: assert.That should.ErrLikeError(nil) FAILED
	//         actual.Error(): "connection refused"
	//         errors.ParseTree: connection refused
	//     filename.go:NN: check.That should.ErrLikeString FAILED
	//         Because: `actual.Error()` is missing substring.
	//         actual.Error(): "connection refused"
	//         Expected: "timeout"
	//         errors.ParseTree: connection refused
}

func Example_check_and_gating() {
	defer disableColorization()()
	defer disableVerbosity()()
	defer disableFullpath()()

	t := new(fakeTB)

	type item struct {
		Name  string
		Count int
	}

	// check.* logs failures without stopping the test, and returns true iff
	// the assertion passed. Gate dependent checks on the return value to avoid
	// panics while still reporting all independent field mismatches.
	got := &item{Name: "widget", Count: 2}
	if check.Loosely(t, got, should.NotBeNil) {
		check.That(t, got.Name, should.Equal("gadget"))
		check.That(t, got.Count, should.Equal(5))
	}

	// Output:
	// --- FAIL: FakeTestName (0.00s)
	//     filename.go:NN: check.That should.Equal[string] FAILED
	//         Actual: "widget"
	//         Expected: "gadget"
	//     filename.go:NN: check.That should.Equal[int] FAILED
	//         Actual: 2
	//         Expected: 5
}

func Example_explain() {
	defer disableColorization()()
	defer disableVerbosity()()
	defer disableFullpath()()

	t := new(fakeTB)

	isAllowed := func(user, action string) bool {
		return user == "admin"
	}

	// Boolean assertions only report that the result was false; pass
	// truth.Explain to attach the context needed to debug the failure.
	user, action := "guest", "delete"
	check.That(t, isAllowed(user, action), should.BeTrue,
		truth.Explain("user=%q action=%q", user, action))

	// Output:
	// --- FAIL: FakeTestName (0.00s)
	//     filename.go:NN: check.That should.BeTrue FAILED
	//         Explanation: user="guest" action="delete"
}

func Example_custom_comparison() {
	defer disableColorization()()
	defer disableVerbosity()()
	defer disableFullpath()()

	t := new(fakeTB)

	type task struct {
		ID     int
		Status string
	}

	// Custom comparison.Func[T] helpers give compile-time type checking with
	// check.That / assert.That and produce focused failure messages.
	shouldHaveStatus := func(want string) comparison.Func[task] {
		return func(actual task) *failure.Summary {
			if actual.Status == want {
				return nil
			}
			return comparison.NewSummaryBuilder("shouldHaveStatus").
				Because("task %d had unexpected status", actual.ID).
				Actual(actual.Status).
				Expected(want).
				Summary
		}
	}

	check.That(t, task{ID: 7, Status: "DONE"}, shouldHaveStatus("DONE"))
	check.That(t, task{ID: 8, Status: "FAILED"}, shouldHaveStatus("DONE"))

	// Output:
	// --- FAIL: FakeTestName (0.00s)
	//     filename.go:NN: check.That shouldHaveStatus FAILED
	//         Because: task 8 had unexpected status
	//         Actual: "FAILED"
	//         Expected: "DONE"
}

func Example_match() {
	defer disableColorization()()
	defer disableVerbosity()()
	defer disableFullpath()()

	t := new(fakeTB)

	type record struct {
		Name   string
		secret int
	}

	// Prefer should.Match over the deprecated should.Resemble. should.Match
	// does not automatically inspect unexported fields. For package types with
	// unexported fields, register options ahead of time via
	// common/testing/registry.RegisterCmpOption (in TestMain/init), or pass a
	// cmp.Option directly in rare one-off cases:
	got := record{Name: "alpha", secret: 1}
	want := record{Name: "alpha", secret: 2}
	check.That(t, got, should.Match(want, cmp.AllowUnexported(record{})))

	// Output:
	// --- FAIL: FakeTestName (0.00s)
	//     filename.go:NN: check.That should.Match[truth_test.record] FAILED
	//         Actual [verbose value len=41 (pass -v to see)]
	//         Expected [verbose value len=41 (pass -v to see)]
	//         Diff: \
	//               truth_test.record{
	//               	Name:   "alpha",
	//             - 	secret: 2,
	//             + 	secret: 1,
	//               }
}
