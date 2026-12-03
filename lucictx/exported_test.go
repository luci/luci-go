// Copyright 2016 The LUCI Authors.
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

package lucictx

import (
	"os"
	"os/exec"
	"testing"

	"go.chromium.org/luci/common/system/environ"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
)

func TestLiveExported(t *testing.T) {
	// t.Parallel() because of os.Environ manipulation

	dir, err := os.MkdirTemp(os.TempDir(), "exported_test")
	if err != nil {
		t.Fatalf("could not create tempdir! %s", err)
	}
	defer os.RemoveAll(dir)

	setup := func(t *testing.T) (*liveExport, *bool) {
		t.Helper()
		os.Unsetenv(EnvKey)

		tf, err := os.CreateTemp(dir, "exported_test.liveExport")
		assert.Loosely(t, err, should.BeNil)
		tfn := tf.Name()
		tf.Close()
		t.Cleanup(func() { os.Remove(tfn) })

		closed := false
		le := &liveExport{
			path:   tfn,
			closer: func() { closed = true },
		}
		return le, &closed
	}

	t.Run("Can only be closed once", func(t *testing.T) {
		le, _ := setup(t)
		le.Close()
		assert.Loosely(t, func() { le.Close() }, should.Panic)
	})

	t.Run("Calls closer when it is closed", func(t *testing.T) {
		le, closed := setup(t)
		assert.Loosely(t, *closed, should.BeFalse)
		le.Close()
		assert.Loosely(t, *closed, should.BeTrue)
	})

	t.Run("Can add to command", func(t *testing.T) {
		le, _ := setup(t)
		cmd := exec.Command("test", "arg")
		cmd.Env = os.Environ()
		le.SetInCmd(cmd)
		assert.Loosely(t, len(cmd.Env), should.Equal(len(os.Environ())+1))
		assert.Loosely(t, cmd.Env[len(cmd.Env)-1], should.HavePrefix(EnvKey))
		assert.Loosely(t, cmd.Env[len(cmd.Env)-1], should.HaveSuffix(le.path))
	})

	t.Run("Can modify in command", func(t *testing.T) {
		le, _ := setup(t)
		cmd := exec.Command("test", "arg")
		cmd.Env = os.Environ()
		cmd.Env[0] = EnvKey + "=helloworld"
		le.SetInCmd(cmd)
		assert.Loosely(t, len(cmd.Env), should.Equal(len(os.Environ())))
		assert.Loosely(t, cmd.Env[0], should.HavePrefix(EnvKey))
		assert.Loosely(t, cmd.Env[0], should.HaveSuffix(le.path))
	})

	t.Run("Can add to environ", func(t *testing.T) {
		le, _ := setup(t)
		env := environ.System()
		_, ok := env.Lookup(EnvKey)
		assert.Loosely(t, ok, should.BeFalse)
		le.SetInEnviron(env)
		val, ok := env.Lookup(EnvKey)
		assert.Loosely(t, ok, should.BeTrue)
		assert.Loosely(t, val, should.Equal(le.path))
	})
}

func TestNullExported(t *testing.T) {
	t.Parallel()

	n := nullExport{}
	someEnv := []string{"SOME_STUFF=0"}

	t.Run("SetInCmd, no LUCI_CONTEXT", func(t *testing.T) {
		cmd := exec.Cmd{
			Env: append([]string(nil), someEnv...),
		}
		n.SetInCmd(&cmd)
		assert.Loosely(t, cmd.Env, should.Match(someEnv))
	})

	t.Run("SetInCmd, with LUCI_CONTEXT", func(t *testing.T) {
		cmd := exec.Cmd{
			Env: append([]string{"LUCI_CONTEXT=abc"}, someEnv...),
		}
		n.SetInCmd(&cmd)
		assert.Loosely(t, cmd.Env, should.Match(someEnv)) // no LUCI_CONTEXT anymore
	})

	t.Run("SetInEnviron, no LUCI_CONTEXT", func(t *testing.T) {
		env := environ.New(someEnv)
		n.SetInEnviron(env)
		assert.Loosely(t, env.Sorted(), should.Match(someEnv))
	})

	t.Run("SetInEnviron, with LUCI_CONTEXT", func(t *testing.T) {
		env := environ.New(append([]string{"LUCI_CONTEXT=abc"}, someEnv...))
		n.SetInEnviron(env)
		assert.Loosely(t, env.Sorted(), should.Match(someEnv)) // no LUCI_CONTEXT anymore
	})
}
