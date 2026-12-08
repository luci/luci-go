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

package base

import (
	"bytes"
	"flag"
	"strings"
	"testing"

	"github.com/maruel/subcommands"

	"go.chromium.org/luci/common/cli"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestNormalizeAppArgs(t *testing.T) {
	t.Parallel()

	t.Run(`NormalizeAppArgs`, func(t *testing.T) {
		newCmds := func() []*subcommands.Command {
			dummyLeafCmd := &subcommands.Command{
				UsageLine: "get <name>",
				ShortDesc: "get details",
			}
			dummyParentCmd := &subcommands.Command{
				UsageLine: "test-result <subcommand>",
				ShortDesc: "manage test results",
			}
			dummyArtifactParentCmd := &subcommands.Command{
				UsageLine: "artifact <subcommand>",
				ShortDesc: "manage artifacts",
			}
			dummyListLeafCmd := &subcommands.Command{
				UsageLine: "list <name>",
				ShortDesc: "list items",
			}
			return []*subcommands.Command{
				dummyLeafCmd,
				dummyParentCmd,
				dummyArtifactParentCmd,
				dummyListLeafCmd,
				HelpCmd(),
			}
		}

		t.Run(`empty args becomes help`, func(t *testing.T) {
			cmds := newCmds()
			assert.Loosely(t, NormalizeAppArgs(cmds, nil), should.Match([]string{"help"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{}), should.Match([]string{"help"}))
		})

		t.Run(`top-level help flags`, func(t *testing.T) {
			cmds := newCmds()
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"-h"}), should.Match([]string{"help"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"--help"}), should.Match([]string{"help"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"-help"}), should.Match([]string{"help"}))
		})

		t.Run(`leaf commands with trailing help flag or positional args`, func(t *testing.T) {
			cmds := newCmds()
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"get", "-h"}), should.Match([]string{"help", "get"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"get", "name", "-h"}), should.Match([]string{"help", "get"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"get", "-show-metadata", "-h"}), should.Match([]string{"help", "get"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"get", "-h", "name"}), should.Match([]string{"help", "get"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"list", "name", "--help"}), should.Match([]string{"help", "list"}))
		})

		t.Run(`nested parent commands translate immediate or flag-accompanied help and preserve child args`, func(t *testing.T) {
			cmds := newCmds()
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"test-result", "-h"}), should.Match([]string{"test-result", "help"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"test-result", "--help"}), should.Match([]string{"test-result", "help"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"test-result", "-h", "-invocationid", "build-123"}), should.Match([]string{"test-result", "help"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"test-result", "-invocationid", "build-123", "-h"}), should.Match([]string{"test-result", "help"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"test-result", "-h", "get"}), should.Match([]string{"test-result", "help", "get"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"test-result", "-h", "get", "-invocationid", "build-123"}), should.Match([]string{"test-result", "help", "get"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"test-result", "get", "-h"}), should.Match([]string{"test-result", "get", "-h"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"test-result", "get", "name", "-h"}), should.Match([]string{"test-result", "get", "name", "-h"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"artifact", "list", "-h"}), should.Match([]string{"artifact", "list", "-h"}))
		})

		t.Run(`normal commands unchanged`, func(t *testing.T) {
			cmds := newCmds()
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"get", "-"}), should.Match([]string{"get", "-"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"list", "name"}), should.Match([]string{"list", "name"}))
			assert.Loosely(t, NormalizeAppArgs(cmds, []string{"test-result", "get", "-"}), should.Match([]string{"test-result", "get", "-"}))
		})
	})

	t.Run(`ParsePositionalTarget`, func(t *testing.T) {
		t.Run(`empty args`, func(t *testing.T) {
			fs := flag.NewFlagSet("test", flag.ContinueOnError)
			target, err := ParsePositionalTarget(fs, nil)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, target, should.BeEmpty)
		})

		t.Run(`single positional arg`, func(t *testing.T) {
			fs := flag.NewFlagSet("test", flag.ContinueOnError)
			target, err := ParsePositionalTarget(fs, []string{"https://ci.chromium.org/ui/b/123"})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, target, should.Equal("https://ci.chromium.org/ui/b/123"))
		})

		t.Run(`positional arg followed by trailing flags`, func(t *testing.T) {
			fs := flag.NewFlagSet("test", flag.ContinueOnError)
			var all bool
			var limit int
			fs.BoolVar(&all, "all", false, "")
			fs.IntVar(&limit, "limit", 10, "")

			target, err := ParsePositionalTarget(fs, []string{"https://ci.chromium.org/ui/b/123", "-all", "-limit", "25"})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, target, should.Equal("https://ci.chromium.org/ui/b/123"))
			assert.Loosely(t, all, should.BeTrue)
			assert.Loosely(t, limit, should.Equal(25))
		})

		t.Run(`multiple positional args rejected`, func(t *testing.T) {
			fs := flag.NewFlagSet("test", flag.ContinueOnError)
			_, err := ParsePositionalTarget(fs, []string{"arg1", "arg2"})
			assert.Loosely(t, err, should.NotBeNil)
		})
	})
}

func TestHelpCmdAndSkillHint(t *testing.T) {
	t.Parallel()

	assert.Loosely(t, FormatTitleWithSkillHint(""), should.Equal(AgentSkillHint))
	titled := FormatTitleWithSkillHint("Subcommand title")
	assert.Loosely(t, titled, should.ContainSubstring("Subcommand title"))
	assert.Loosely(t, titled, should.ContainSubstring(AgentSkillHint))
	assert.Loosely(t, FormatTitleWithSkillHint(titled), should.Equal(titled))

	setup := func(t *testing.T) (*subcommandApp, *subcommands.Command, *bytes.Buffer, *bytes.Buffer) {
		t.Helper()
		leafCmd := &subcommands.Command{
			UsageLine: "get -id <id>",
			ShortDesc: "get item",
			LongDesc:  "Get an item by ID.",
			CommandRun: func() subcommands.CommandRun {
				r := &dummyRun{}
				r.Flags.String("id", "", "item ID")
				return r
			},
		}

		var outBuf, errBuf bytes.Buffer
		parent := &subcommandApp{
			Application: &cli.Application{Name: "luci"},
			out:         &outBuf,
			err:         &errBuf,
		}
		return parent, leafCmd, &outBuf, &errBuf
	}

	t.Run(`group help outputs skill hint once to stdout`, func(t *testing.T) {
		parent, leafCmd, outBuf, _ := setup(t)
		code := RunSubcommandApp(parent, "luci item", "Item management", []*subcommands.Command{
			leafCmd,
			subcommands.CmdHelp,
		}, []string{"-h"})
		assert.Loosely(t, code, should.BeZero)
		assert.Loosely(t, strings.Count(outBuf.String(), AgentSkillHint), should.Equal(1))
		assert.Loosely(t, outBuf.String(), should.ContainSubstring("go/luci-skill"))
	})

	t.Run(`leaf help outputs skill hint once to stderr`, func(t *testing.T) {
		parent, leafCmd, _, errBuf := setup(t)
		code := RunSubcommandApp(parent, "luci item", "Item management", []*subcommands.Command{
			leafCmd,
			subcommands.CmdHelp,
		}, []string{"get", "-h"})
		assert.Loosely(t, code, should.BeZero)
		assert.Loosely(t, strings.Count(errBuf.String(), AgentSkillHint), should.Equal(1))
		assert.Loosely(t, errBuf.String(), should.ContainSubstring("Get an item by ID."))
	})

	t.Run(`extra args on leaf help exits with code 2`, func(t *testing.T) {
		parent, leafCmd, _, _ := setup(t)
		code := RunSubcommandApp(parent, "luci item", "Item management", []*subcommands.Command{
			leafCmd,
			subcommands.CmdHelp,
		}, []string{"help", "get", "extra"})
		assert.Loosely(t, code, should.Equal(2))
	})
}

type dummyRun struct {
	subcommands.CommandRunBase
}

func (r *dummyRun) Run(a subcommands.Application, args []string, env subcommands.Env) int {
	return 0
}

func TestUnknownCommandHints(t *testing.T) {
	t.Parallel()

	t.Run(`SuggestCommands`, func(t *testing.T) {
		cmds := []*subcommands.Command{
			{UsageLine: "get <id>"},
			{UsageLine: "list <id>"},
			{UsageLine: "log <subcommand>"},
			{UsageLine: "invocation <subcommand>"},
			{UsageLine: "test-result <subcommand>"},
			subcommands.Section("Auth\n"),
			{UsageLine: "auth-info"},
			{UsageLine: "auth-login"},
			{UsageLine: "auth-logout"},
			HelpCmd(),
		}

		assert.Loosely(t, SuggestCommands(cmds, "lst"), should.Match([]string{"list"}))
		assert.Loosely(t, SuggestCommands(cmds, "logs"), should.Match([]string{"log"}))
		assert.Loosely(t, SuggestCommands(cmds, "inv"), should.Match([]string{"invocation"}))
		assert.Loosely(t, SuggestCommands(cmds, "auth"), should.Match([]string{"auth-info", "auth-login", "auth-logout"}))
		assert.Loosely(t, SuggestCommands(cmds, "result"), should.Match([]string{"test-result"}))
		assert.Loosely(t, SuggestCommands(cmds, "I43300010665891529"), should.BeEmpty)
		assert.Loosely(t, SuggestCommands(cmds, "-invocationid"), should.BeEmpty)
		assert.Loosely(t, SuggestCommands(cmds, "foobar"), should.BeEmpty)
	})

	t.Run(`RunSubcommandApp unknown command handling`, func(t *testing.T) {
		mkCmd := func(usage string) *subcommands.Command {
			return &subcommands.Command{
				UsageLine:  usage,
				CommandRun: func() subcommands.CommandRun { return &dummyRun{} },
			}
		}

		t.Run(`single-action group suggests verb when passed a target ID or flag`, func(t *testing.T) {
			var outBuf, errBuf bytes.Buffer
			parent := &subcommandApp{Application: &cli.Application{Name: "luci"}, out: &outBuf, err: &errBuf}

			code := RunSubcommandApp(parent, "luci item", "Items", []*subcommands.Command{
				mkCmd("get <id>"),
				subcommands.CmdHelp,
			}, []string{"I43300010665891529"})
			assert.Loosely(t, code, should.Equal(2))
			assert.Loosely(t, outBuf.String(), should.BeEmpty)
			assert.Loosely(t, errBuf.String(), should.ContainSubstring("luci item: unknown command `I43300010665891529`"))
			assert.Loosely(t, errBuf.String(), should.ContainSubstring("Hint: 'luci item' only supports 'get'. Try:\n  luci item get I43300010665891529"))
			assert.Loosely(t, errBuf.String(), should.ContainSubstring("Run 'luci item help' for usage."))

			errBuf.Reset()
			code = RunSubcommandApp(parent, "luci item", "Items", []*subcommands.Command{
				mkCmd("get <id>"),
				subcommands.CmdHelp,
			}, []string{"-id", "abc"})
			assert.Loosely(t, code, should.Equal(2))
			assert.Loosely(t, errBuf.String(), should.ContainSubstring("luci item get -id abc"))
		})

		t.Run(`single-action group lists available subcommands for non-ID unknown verbs`, func(t *testing.T) {
			var outBuf, errBuf bytes.Buffer
			parent := &subcommandApp{Application: &cli.Application{Name: "luci"}, out: &outBuf, err: &errBuf}

			code := RunSubcommandApp(parent, "luci item", "Items", []*subcommands.Command{
				mkCmd("get <id>"),
				subcommands.CmdHelp,
			}, []string{"list"})
			assert.Loosely(t, code, should.Equal(2))
			assert.Loosely(t, errBuf.String(), should.ContainSubstring("Available subcommands for 'luci item': get"))
			assert.Loosely(t, errBuf.String(), should.NotContainSubstring("luci item get list"))
		})

		t.Run(`multi-action group prints fuzzy suggestion and available subcommands`, func(t *testing.T) {
			var outBuf, errBuf bytes.Buffer
			parent := &subcommandApp{Application: &cli.Application{Name: "luci"}, out: &outBuf, err: &errBuf}
			cmds := []*subcommands.Command{
				mkCmd("get <id>"),
				mkCmd("list <id>"),
				mkCmd("log <subcommand>"),
				subcommands.CmdHelp,
			}

			// Ambiguous prefix ("l") and ambiguous short typo ("ls") are rejected by
			// subcommands.FindNearestCommand and surface our fuzzy suggestions.
			code := RunSubcommandApp(parent, "luci item", "Items", cmds, []string{"l"})
			assert.Loosely(t, code, should.Equal(2))
			assert.Loosely(t, errBuf.String(), should.ContainSubstring("Did you mean: log, list?"))
			assert.Loosely(t, errBuf.String(), should.ContainSubstring("Available subcommands for 'luci item': get, list, log"))

			errBuf.Reset()
			code = RunSubcommandApp(parent, "luci item", "Items", cmds, []string{"ls"})
			assert.Loosely(t, code, should.Equal(2))
			assert.Loosely(t, errBuf.String(), should.ContainSubstring("Did you mean: list, log?"))

			errBuf.Reset()
			code = RunSubcommandApp(parent, "luci item", "Items", cmds, []string{"show"})
			assert.Loosely(t, code, should.Equal(2))
			assert.Loosely(t, errBuf.String(), should.NotContainSubstring("Did you mean:"))
			assert.Loosely(t, errBuf.String(), should.ContainSubstring("Available subcommands for 'luci item': get, list, log"))
		})

		t.Run(`RunSubcommandAppWithHint applies custom hint to direct and help invocations and falls back on empty`, func(t *testing.T) {
			customHint := func(a subcommands.Application, cmd string, rest []string) string {
				if cmd == "list" {
					return "Use 'luci other list' instead."
				}
				return ""
			}
			cmds := []*subcommands.Command{
				mkCmd("get <id>"),
				mkCmd("artifact <subcommand>"),
				subcommands.CmdHelp,
			}

			for _, args := range [][]string{{"list"}, {"help", "list"}} {
				var outBuf, errBuf bytes.Buffer
				parent := &subcommandApp{Application: &cli.Application{Name: "luci"}, out: &outBuf, err: &errBuf}
				code := RunSubcommandAppWithHint(parent, "luci item", "Items", cmds, args, customHint)
				assert.Loosely(t, code, should.Equal(2))
				assert.Loosely(t, errBuf.String(), should.ContainSubstring("Use 'luci other list' instead."))
			}

			var outBuf, errBuf bytes.Buffer
			parent := &subcommandApp{Application: &cli.Application{Name: "luci"}, out: &outBuf, err: &errBuf}
			code := RunSubcommandAppWithHint(parent, "luci item", "Items", cmds, []string{"get-details"}, customHint)
			assert.Loosely(t, code, should.Equal(2))
			assert.Loosely(t, errBuf.String(), should.ContainSubstring("Did you mean: get?"))
		})
	})
}
