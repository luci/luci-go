// Copyright 2022 The LUCI Authors.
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

package lang

import (
	"fmt"
	"strings"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestRules(t *testing.T) {
	t.Run(`Syntax Parsing`, func(t *testing.T) {
		parse := func(t *testing.T, input string) error {
			t.Helper()
			expr, err := Parse(input)
			if err != nil {
				assert.Loosely(t, expr, should.BeNil)
			} else {
				assert.Loosely(t, expr, should.NotBeNil)
			}
			return err
		}
		t.Run(`Valid inputs`, func(t *testing.T) {
			validInputs := []string{
				`false`,
				`true`,
				`true or true and not true`,
				`(((true)))`,
				`"" = "foo"`,
				`"" = "'"`,
				`"" = "\a\b\f\n\r\t\v\"\101\x42\u0042\U00000042\ufffd"`,
				`"" = test`,
				`"" = TesT`,
				`test = "foo"`,
				`test != "foo"`,
				`test <> "foo"`,
				`test in ("foo", "bar", reason)`,
				`test not in ("foo", "bar", reason)`,
				`not test in ("foo", "bar", reason)`,
				`test like "%arc%"`,
				`test not like "%arc%"`,
				`not test like "%arc%"`,
				`regexp_contains (test, "^arc\\.")`,
				`not regexp_contains(test, "^arc\\.")`,
				`test = "arc.Boot" AND reason LIKE "%failed%"`,
				`variant.os = "linux"`,
				`variant.os_type = "linux"`,
				`variant.os = "linux" AND test = "foo"`,
				`failure_reason.kind = "CRASH"`,
				`failure_reason.kind != "ORDINARY"`,
				`failure_reason.kind <> "ORDINARY"`,
				`failure_reason.kind in ("CRASH", "TIMEOUT")`,
				`failure_reason.kind not in ("CRASH", "TIMEOUT")`,
				`failure_reason.kind like "%"`,
				`regexp_contains(failure_reason.kind, "^CRASH$")`,
				`ANY_LIKE(failure_reason.errors.message, "%failed%")`,
				`any_like(failure_reason.errors.trace, "%panic%")`,
				`ANY_EQUALS(failure_reason.errors.message, "connection refused")`,
				`any_equals(failure_reason.errors.trace, "trace stack")`,
				`ANY_REGEXP_CONTAINS(failure_reason.errors.message, "^Socket.*")`,
				`any_regexp_contains(failure_reason.errors.trace, "panic: .*")`,
				`NOT ANY_LIKE(failure_reason.errors.message, "%failed%")`,
				`NOT ANY_EQUALS(failure_reason.errors.message, "timeout")`,
				`NOT ANY_REGEXP_CONTAINS(failure_reason.errors.trace, "panic")`,
				`test = "arc.Boot" AND failure_reason.kind = "CRASH" AND ANY_LIKE(failure_reason.errors.message, "%failed%")`,
			}
			for _, v := range validInputs {
				assert.Loosely(t, parse(t, v), should.BeNil)
			}
		})
		t.Run(`Invalid inputs`, func(t *testing.T) {
			invalidInputs := []string{
				`'' = 'foo'`,                                      // Uses single quotes.
				`"" = "\xff"`,                                     // Illegal Unicode string.
				`"" = "\xff\xfb"`,                                 // Illegal Unicode string.
				`"" = "\ud800"`,                                   // Illegal Unicode surrogate code point (D800-DFFF).
				`"" = "\udfff"`,                                   // Illegal Unicode surrogate code point (D800-DFFF).
				`"" = "\U00110000"`,                               // Above maximum Unicode code point (10FFFF).
				`"" = "\c"`,                                       // Illegal escape sequence.
				`"" = foo`,                                        // Bad identifier.
				`"" = ?`,                                          // Bad identifier.
				`test $ "foo"`,                                    // Invalid operator.
				`test like build`,                                 // Use of non-constant like pattern.
				`regexp_contains(test, "[")`,                      // bad regexp.
				`reason like "foo\\"`,                             // invalid trailing "\" escape sequence in LIKE pattern.
				`reason like "foo\\a"`,                            // invalid escape sequence "\a" in LIKE pattern.
				`regexp_contains(test, test)`,                     // Use of non-constant regexp pattern.
				`regexp_contains(test)`,                           // Incorrect argument count.
				`bad_func(test, test)`,                            // Undeclared function.
				`reason NOTLIKE "%failed%"`,                       // Bad operator.
				`variant = "linux"`,                               // variant alone is invalid.
				`variant. = "linux"`,                              // trailing dot.
				`failure_reason.errors.message = "foo"`,           // repeated field in scalar comparison (=).
				`failure_reason.errors.trace != "foo"`,            // repeated field in scalar comparison (!=).
				`failure_reason.errors.message <> "foo"`,          // repeated field in scalar comparison (<>).
				`failure_reason.errors.message LIKE "%foo%"`,      // repeated field in scalar LIKE.
				`failure_reason.errors.message IN ("foo", "bar")`, // repeated field in scalar IN.
				`regexp_contains(failure_reason.errors.message, "foo")`,      // repeated field in scalar REGEXP_CONTAINS.
				`regexp_contains(failure_reason.errors.trace, "foo")`,        // repeated field in scalar REGEXP_CONTAINS.
				`ANY_LIKE(test, "%foo%")`,                                    // scalar field in ANY_LIKE.
				`ANY_LIKE(reason, "%foo%")`,                                  // scalar field in ANY_LIKE.
				`ANY_LIKE(failure_reason.kind, "%foo%")`,                     // scalar field in ANY_LIKE.
				`ANY_LIKE(variant.os, "%foo%")`,                              // scalar field in ANY_LIKE.
				`ANY_EQUALS(test, "foo")`,                                    // scalar field in ANY_EQUALS.
				`ANY_EQUALS(reason, "foo")`,                                  // scalar field in ANY_EQUALS.
				`ANY_EQUALS(failure_reason.kind, "foo")`,                     // scalar field in ANY_EQUALS.
				`ANY_EQUALS(variant.os, "foo")`,                              // scalar field in ANY_EQUALS.
				`ANY_REGEXP_CONTAINS(test, "foo")`,                           // scalar field in ANY_REGEXP_CONTAINS.
				`ANY_REGEXP_CONTAINS(reason, "foo")`,                         // scalar field in ANY_REGEXP_CONTAINS.
				`ANY_REGEXP_CONTAINS(failure_reason.kind, "foo")`,            // scalar field in ANY_REGEXP_CONTAINS.
				`ANY_REGEXP_CONTAINS(variant.os, "foo")`,                     // scalar field in ANY_REGEXP_CONTAINS.
				`ANY_LIKE("foo", "%foo%")`,                                   // string literal in ANY_LIKE.
				`ANY_EQUALS("foo", "foo")`,                                   // string literal in ANY_EQUALS.
				`ANY_REGEXP_CONTAINS("foo", "foo")`,                          // string literal in ANY_REGEXP_CONTAINS.
				`ANY_LIKE(unknown_field, "%foo%")`,                           // undeclared identifier in ANY_LIKE.
				`ANY_EQUALS(failure_reason.errors, "foo")`,                   // undeclared identifier in ANY_EQUALS.
				`ANY_REGEXP_CONTAINS(failure_reason, "foo")`,                 // undeclared identifier in ANY_REGEXP_CONTAINS.
				`ANY_LIKE(failure_reason.errors.message)`,                    // insufficient arguments to ANY_LIKE.
				`ANY_LIKE(failure_reason.errors.message, "%a%", "%b%")`,      // too many arguments to ANY_LIKE.
				`ANY_EQUALS(failure_reason.errors.message)`,                  // insufficient arguments to ANY_EQUALS.
				`ANY_EQUALS(failure_reason.errors.message, "a", "b")`,        // too many arguments to ANY_EQUALS.
				`ANY_REGEXP_CONTAINS(failure_reason.errors.trace)`,           // insufficient arguments to ANY_REGEXP_CONTAINS.
				`ANY_REGEXP_CONTAINS(failure_reason.errors.trace, "a", "b")`, // too many arguments to ANY_REGEXP_CONTAINS.
				`ANY_LIKE(failure_reason.errors.message, test)`,              // non-constant pattern in ANY_LIKE.
				`ANY_EQUALS(failure_reason.errors.message, reason)`,          // non-constant string in ANY_EQUALS.
				`ANY_REGEXP_CONTAINS(failure_reason.errors.trace, test)`,     // non-constant pattern in ANY_REGEXP_CONTAINS.
				`ANY_LIKE(failure_reason.errors.message, "foo\\")`,           // invalid trailing escape in ANY_LIKE.
				`ANY_LIKE(failure_reason.errors.message, "foo\\a")`,          // invalid escape in ANY_LIKE.
				`ANY_REGEXP_CONTAINS(failure_reason.errors.message, "[")`,    // invalid regex in ANY_REGEXP_CONTAINS.
			}
			for _, v := range invalidInputs {
				assert.Loosely(t, parse(t, v), should.NotBeNil)
			}
		})
	})
	t.Run(`Semantics`, func(t *testing.T) {
		eval := func(t *testing.T, input string, failure Failure) bool {
			t.Helper()
			eval, err := Parse(input)
			assert.Loosely(t, err, should.BeNil)
			return eval.eval(failure)
		}
		boot := Failure{
			Test:   "tast.arc.Boot",
			Reason: "annotation 1: annotation 2: failure",
			Variant: map[string]string{
				"os":   "linux",
				"arch": "x86",
			},
			Kind: "CRASH",
			ErrorMessages: []string{
				"annotation 1: annotation 2: failure",
				"secondary error: kernel panic",
			},
			ErrorTraces: []string{
				"main.go:10\nboot.go:42",
				"kernel.c:100\npanic.c:20",
			},
		}
		dbus := Failure{
			Test:   "tast.example.DBus",
			Reason: "true was not true",
			Kind:   "TIMEOUT",
			ErrorMessages: []string{
				"true was not true",
			},
			ErrorTraces: []string{
				"dbus.go:50",
			},
		}
		t.Run(`String Expression`, func(t *testing.T) {
			assert.Loosely(t, eval(t, `test = "tast.arc.Boot"`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `test = "tast.arc.Boot"`, dbus), should.BeFalse)
			assert.Loosely(t, eval(t, `test = test`, dbus), should.BeTrue)
			escaping := Failure{
				Test: "\a\b\f\n\r\t\v\"\101\x42\u0042\U00000042",
			}
			assert.Loosely(t, eval(t, `test = "\a\b\f\n\r\t\v\"\101\x42\u0042\U00000042"`, escaping), should.BeTrue)
			assert.Loosely(t, eval(t, `variant.os = "linux"`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `variant.os = "windows"`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `variant.arch = "x86"`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `variant.missing = ""`, boot), should.BeTrue)  // Missing variant keys return empty string.
			assert.Loosely(t, eval(t, `variant.os = "linux"`, dbus), should.BeFalse) // Nil variant map returns empty string.
		})
		t.Run(`Failure Kind`, func(t *testing.T) {
			assert.Loosely(t, eval(t, `failure_reason.kind = "CRASH"`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `failure_reason.kind = "TIMEOUT"`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `failure_reason.kind != "TIMEOUT"`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `failure_reason.kind <> "TIMEOUT"`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `failure_reason.kind IN ("CRASH", "TIMEOUT")`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `failure_reason.kind IN ("ORDINARY", "TIMEOUT")`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `failure_reason.kind NOT IN ("ORDINARY", "TIMEOUT")`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `failure_reason.kind LIKE "CR%"`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `REGEXP_CONTAINS(failure_reason.kind, "^(CRASH|TIMEOUT)$")`, boot), should.BeTrue)

			emptyKind := Failure{}
			assert.Loosely(t, eval(t, `failure_reason.kind = ""`, emptyKind), should.BeTrue)
			assert.Loosely(t, eval(t, `failure_reason.kind = "CRASH"`, emptyKind), should.BeFalse)
		})
		t.Run(`Boolean Constants`, func(t *testing.T) {
			assert.Loosely(t, eval(t, `TRUE`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `tRue`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `FALSE`, boot), should.BeFalse)
		})
		t.Run(`Boolean Item`, func(t *testing.T) {
			assert.Loosely(t, eval(t, `(((TRUE)))`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `(FALSE)`, boot), should.BeFalse)
		})
		t.Run(`Boolean Predicate`, func(t *testing.T) {
			t.Run(`Comp`, func(t *testing.T) {
				assert.Loosely(t, eval(t, `test = "tast.arc.Boot"`, boot), should.BeTrue)
				assert.Loosely(t, eval(t, `test = "tast.arc.Boot"`, dbus), should.BeFalse)
				assert.Loosely(t, eval(t, `test <> "tast.arc.Boot"`, boot), should.BeFalse)
				assert.Loosely(t, eval(t, `test <> "tast.arc.Boot"`, dbus), should.BeTrue)
				assert.Loosely(t, eval(t, `test != "tast.arc.Boot"`, boot), should.BeFalse)
				assert.Loosely(t, eval(t, `test != "tast.arc.Boot"`, dbus), should.BeTrue)
			})
			t.Run(`Negatable`, func(t *testing.T) {
				assert.Loosely(t, eval(t, `test NOT LIKE "tast.arc.%"`, boot), should.BeFalse)
				assert.Loosely(t, eval(t, `test NOT LIKE "tast.arc.%"`, dbus), should.BeTrue)
				assert.Loosely(t, eval(t, `test LIKE "tast.arc.%"`, boot), should.BeTrue)
				assert.Loosely(t, eval(t, `test LIKE "tast.arc.%"`, dbus), should.BeFalse)
			})
			t.Run(`Like`, func(t *testing.T) {
				assert.Loosely(t, eval(t, `test LIKE "tast.arc.%"`, boot), should.BeTrue)
				assert.Loosely(t, eval(t, `test LIKE "tast.arc.%"`, dbus), should.BeFalse)
				assert.Loosely(t, eval(t, `test LIKE "arc.%"`, boot), should.BeFalse)
				assert.Loosely(t, eval(t, `test LIKE ".Boot"`, boot), should.BeFalse)
				assert.Loosely(t, eval(t, `test LIKE "%arc.%"`, boot), should.BeTrue)
				assert.Loosely(t, eval(t, `test LIKE "%.Boot"`, boot), should.BeTrue)
				assert.Loosely(t, eval(t, `test LIKE "tast.%.Boot"`, boot), should.BeTrue)

				escapeTest := Failure{
					Test: "a\\.+*?()|[]{}^$a",
				}
				assert.Loosely(t, eval(t, `test LIKE "\\\\.+*?()|[]{}^$a"`, escapeTest), should.BeFalse)
				assert.Loosely(t, eval(t, `test LIKE "a\\\\.+*?()|[]{}^$"`, escapeTest), should.BeFalse)
				assert.Loosely(t, eval(t, `test LIKE "a\\\\.+*?()|[]{}^$a"`, escapeTest), should.BeTrue)
				assert.Loosely(t, eval(t, `test LIKE "a\\\\.+*?()|[]{}^$_"`, escapeTest), should.BeTrue)
				assert.Loosely(t, eval(t, `test LIKE "a\\\\.+*?()|[]{}^$%"`, escapeTest), should.BeTrue)

				escapeTest2 := Failure{
					Test: "a\\.+*?()|[]{}^$_",
				}
				assert.Loosely(t, eval(t, `test LIKE "a\\\\.+*?()|[]{}^$\\_"`, escapeTest), should.BeFalse)
				assert.Loosely(t, eval(t, `test LIKE "a\\\\.+*?()|[]{}^$\\_"`, escapeTest2), should.BeTrue)

				escapeTest3 := Failure{
					Test: "a\\.+*?()|[]{}^$%",
				}

				assert.Loosely(t, eval(t, `test LIKE "a\\\\.+*?()|[]{}^$\\%"`, escapeTest), should.BeFalse)
				assert.Loosely(t, eval(t, `test LIKE "a\\\\.+*?()|[]{}^$\\%"`, escapeTest3), should.BeTrue)

				escapeTest4 := Failure{
					Reason: "a\nb",
				}
				assert.Loosely(t, eval(t, `reason LIKE "a"`, escapeTest4), should.BeFalse)
				assert.Loosely(t, eval(t, `reason LIKE "%"`, escapeTest4), should.BeTrue)
				assert.Loosely(t, eval(t, `reason LIKE "a%b"`, escapeTest4), should.BeTrue)
				assert.Loosely(t, eval(t, `reason LIKE "a_b"`, escapeTest4), should.BeTrue)
			})
			t.Run(`In`, func(t *testing.T) {
				assert.Loosely(t, eval(t, `test IN ("tast.arc.Boot")`, boot), should.BeTrue)
				assert.Loosely(t, eval(t, `test IN ("tast.arc.Clipboard", "tast.arc.Boot")`, boot), should.BeTrue)
				assert.Loosely(t, eval(t, `test IN ("tast.arc.Clipboard", "tast.arc.Boot")`, dbus), should.BeFalse)
			})
		})
		t.Run(`Boolean Function`, func(t *testing.T) {
			assert.Loosely(t, eval(t, `REGEXP_CONTAINS(test, "tast\\.arc\\..*")`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `REGEXP_CONTAINS(test, "tast\\.arc\\..*")`, dbus), should.BeFalse)
		})
		t.Run(`ANY_LIKE`, func(t *testing.T) {
			assert.Loosely(t, eval(t, `ANY_LIKE(failure_reason.errors.message, "%kernel panic%")`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `ANY_LIKE(failure_reason.errors.message, "%annotation 1%")`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `ANY_LIKE(failure_reason.errors.message, "%not found%")`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `ANY_LIKE(failure_reason.errors.trace, "%panic.c:20%")`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `ANY_LIKE(failure_reason.errors.trace, "%main.go%boot.go%")`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `ANY_LIKE(failure_reason.errors.trace, "%missing.go%")`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `NOT ANY_LIKE(failure_reason.errors.message, "%kernel panic%")`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `NOT ANY_LIKE(failure_reason.errors.message, "%not found%")`, boot), should.BeTrue)
		})
		t.Run(`ANY_EQUALS`, func(t *testing.T) {
			assert.Loosely(t, eval(t, `ANY_EQUALS(failure_reason.errors.message, "secondary error: kernel panic")`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `ANY_EQUALS(failure_reason.errors.message, "kernel panic")`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `ANY_EQUALS(failure_reason.errors.trace, "dbus.go:50")`, dbus), should.BeTrue)
			assert.Loosely(t, eval(t, `ANY_EQUALS(failure_reason.errors.trace, "dbus.go")`, dbus), should.BeFalse)
			assert.Loosely(t, eval(t, `NOT ANY_EQUALS(failure_reason.errors.message, "secondary error: kernel panic")`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `NOT ANY_EQUALS(failure_reason.errors.message, "kernel panic")`, boot), should.BeTrue)
		})
		t.Run(`ANY_REGEXP_CONTAINS`, func(t *testing.T) {
			assert.Loosely(t, eval(t, `ANY_REGEXP_CONTAINS(failure_reason.errors.message, "kernel (panic|oops)")`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `ANY_REGEXP_CONTAINS(failure_reason.errors.message, "^secondary")`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `ANY_REGEXP_CONTAINS(failure_reason.errors.message, "^kernel")`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `ANY_REGEXP_CONTAINS(failure_reason.errors.trace, "(?s)main\\.go.*boot\\.go")`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `ANY_REGEXP_CONTAINS(failure_reason.errors.trace, "^panic\\.c")`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `NOT ANY_REGEXP_CONTAINS(failure_reason.errors.message, "kernel (panic|oops)")`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `NOT ANY_REGEXP_CONTAINS(failure_reason.errors.message, "^kernel")`, boot), should.BeTrue)
		})
		t.Run(`Empty or nil ErrorMessages and ErrorTraces`, func(t *testing.T) {
			onlyReasonFailure := Failure{
				Reason: "primary error only",
			}
			assert.Loosely(t, eval(t, `ANY_LIKE(failure_reason.errors.message, "%primary%")`, onlyReasonFailure), should.BeFalse)
			assert.Loosely(t, eval(t, `ANY_EQUALS(failure_reason.errors.message, "primary error only")`, onlyReasonFailure), should.BeFalse)
			assert.Loosely(t, eval(t, `ANY_REGEXP_CONTAINS(failure_reason.errors.message, "^primary")`, onlyReasonFailure), should.BeFalse)
			assert.Loosely(t, eval(t, `ANY_LIKE(failure_reason.errors.trace, "%primary%")`, onlyReasonFailure), should.BeFalse)
			assert.Loosely(t, eval(t, `ANY_EQUALS(failure_reason.errors.trace, "primary error only")`, onlyReasonFailure), should.BeFalse)
			assert.Loosely(t, eval(t, `ANY_REGEXP_CONTAINS(failure_reason.errors.trace, "^primary")`, onlyReasonFailure), should.BeFalse)

			emptyFailure := Failure{}
			assert.Loosely(t, eval(t, `ANY_LIKE(failure_reason.errors.message, "%")`, emptyFailure), should.BeFalse)
			assert.Loosely(t, eval(t, `ANY_EQUALS(failure_reason.errors.message, "")`, emptyFailure), should.BeFalse)
			assert.Loosely(t, eval(t, `ANY_REGEXP_CONTAINS(failure_reason.errors.message, ".*")`, emptyFailure), should.BeFalse)
			assert.Loosely(t, eval(t, `ANY_LIKE(failure_reason.errors.trace, "%")`, emptyFailure), should.BeFalse)
			assert.Loosely(t, eval(t, `ANY_EQUALS(failure_reason.errors.trace, "")`, emptyFailure), should.BeFalse)
			assert.Loosely(t, eval(t, `ANY_REGEXP_CONTAINS(failure_reason.errors.trace, ".*")`, emptyFailure), should.BeFalse)
		})
		t.Run(`Boolean Factor`, func(t *testing.T) {
			assert.Loosely(t, eval(t, `NOT TRUE`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `NOT FALSE`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `NOT REGEXP_CONTAINS(test, "tast\\.arc\\..*")`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `NOT REGEXP_CONTAINS(test, "tast\\.arc\\..*")`, dbus), should.BeTrue)
		})
		t.Run(`Boolean Term`, func(t *testing.T) {
			assert.Loosely(t, eval(t, `TRUE AND TRUE`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `TRUE AND FALSE`, boot), should.BeFalse)
			assert.Loosely(t, eval(t, `NOT FALSE AND NOT FALSE`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `NOT FALSE AND NOT FALSE AND NOT FALSE`, boot), should.BeTrue)
		})
		t.Run(`Boolean Expression`, func(t *testing.T) {
			assert.Loosely(t, eval(t, `TRUE OR FALSE`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `FALSE AND FALSE OR TRUE`, boot), should.BeTrue)
			assert.Loosely(t, eval(t, `FALSE AND TRUE OR FALSE OR FALSE AND TRUE`, boot), should.BeFalse)
		})
	})
	t.Run(`Formatting`, func(t *testing.T) {
		roundtrip := func(t *testing.T, input string) string {
			t.Helper()
			eval, err := Parse(input)
			assert.Loosely(t, err, should.BeNil)
			return eval.String()
		}
		// The following statements should be formatted exactly the same when they are printed.
		inputs := []string{
			`FALSE`,
			`TRUE`,
			`TRUE OR TRUE AND NOT TRUE`,
			`(((TRUE)))`,
			`"" = "foo"`,
			`"" = "'"`,
			`"" = "\a\b\f\n\r\t\v\"\101\x42\u0042\U00000042"`,
			`"" = test`,
			`test = "foo"`,
			`test != "foo"`,
			`test <> "foo"`,
			`test IN ("foo", "bar", reason)`,
			`test NOT IN ("foo", "bar", reason)`,
			`NOT test IN ("foo", "bar", reason)`,
			`test LIKE "%arc%"`,
			`test NOT LIKE "%arc%"`,
			`NOT test LIKE "%arc%"`,
			`regexp_contains(test, "^arc\\.")`,
			`NOT regexp_contains(test, "^arc\\.")`,
			`test = "arc.Boot" AND reason LIKE "%failed%"`,
			`failure_reason.kind = "CRASH"`,
			`failure_reason.kind IN ("CRASH", "TIMEOUT")`,
			`any_like(failure_reason.errors.message, "%arc%")`,
			`NOT any_like(failure_reason.errors.message, "%arc%")`,
			`any_equals(failure_reason.errors.message, "foo")`,
			`NOT any_equals(failure_reason.errors.message, "foo")`,
			`any_regexp_contains(failure_reason.errors.trace, "^arc\\.")`,
			`NOT any_regexp_contains(failure_reason.errors.trace, "^arc\\.")`,
		}
		for _, input := range inputs {
			assert.Loosely(t, roundtrip(t, input), should.Equal(input))
		}
	})
}

// On my machine, I get the following reuslts:
// cpu: Intel(R) Xeon(R) CPU @ 2.00GHz
// BenchmarkRules-48    	      51	  22406568 ns/op	     481 B/op	       0 allocs/op
func BenchmarkRules(b *testing.B) {
	// Setup 1000 rules.
	var rules []*Expr
	for i := range 1000 {
		rule := `test LIKE "%arc.Boot` + fmt.Sprintf("%v", i) + `.%" AND reason LIKE "%failed` + fmt.Sprintf("%v", i) + `.%"`
		expr, err := Parse(rule)
		if err != nil {
			b.Error(err)
		}
		rules = append(rules, expr)
	}
	var testText strings.Builder
	var reasonText strings.Builder
	for range 100 {
		testText.WriteString("blah")
		reasonText.WriteString("blah")
	}
	testText.WriteString("arc.Boot0.")
	reasonText.WriteString("failed0.")
	for range 100 {
		testText.WriteString("blah")
		reasonText.WriteString("blah")
	}
	data := Failure{
		Test:   testText.String(),
		Reason: reasonText.String(),
	}

	// Start benchmark.
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		for j, r := range rules {
			matches := r.Evaluate(data)
			shouldMatch := j == 0
			if matches != shouldMatch {
				b.Errorf("Unexpected result at %v: got %v, want %v", j, matches, shouldMatch)
			}
		}
	}
}

func BenchmarkFailureReasonRules(b *testing.B) {
	// Setup 1000 rules using failure_reason fields and ANY_* functions.
	var rules []*Expr
	for i := range 1000 {
		rule := `failure_reason.kind = "CRASH" AND ANY_LIKE(failure_reason.errors.message, "%failed` + fmt.Sprintf("%v", i) + `.%") AND ANY_EQUALS(failure_reason.errors.trace, "trace` + fmt.Sprintf("%v", i) + `")`
		expr, err := Parse(rule)
		if err != nil {
			b.Error(err)
		}
		rules = append(rules, expr)
	}
	var msgText strings.Builder
	for range 100 {
		msgText.WriteString("blah")
	}
	msgText.WriteString("failed0.")
	for range 100 {
		msgText.WriteString("blah")
	}
	data := Failure{
		Kind: "CRASH",
		ErrorMessages: []string{
			"something else",
			msgText.String(),
		},
		ErrorTraces: []string{
			"other trace",
			"trace0",
		},
	}

	// Start benchmark.
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		for j, r := range rules {
			matches := r.Evaluate(data)
			shouldMatch := j == 0
			if matches != shouldMatch {
				b.Errorf("Unexpected result at %v: got %v, want %v", j, matches, shouldMatch)
			}
		}
	}
}
