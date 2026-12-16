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

package cli

import (
	"flag"
	"testing"

	"go.chromium.org/luci/auth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/cipd/client/cipd"
)

func TestClientOptionsAuthAllowHost(t *testing.T) {
	t.Parallel()

	var co clientOptions
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	co.registerFlags(fs, Parameters{
		DefaultAuthOptions: cipd.ModifyAuthOpts(auth.Options{}),
		ServiceURL:         "https://chrome-infra-packages.appspot.com",
	}, withoutRootDir, withoutMaxThreads)

	assert.NoErr(t, fs.Parse([]string{"-auth-allow-host", "extra.example.com"}))
	authOpts, err := co.authFlags.Options()
	assert.NoErr(t, err)
	assert.That(t, authOpts.RestrictToHosts, should.Match([]string{
		"chrome-infra-packages-dev.appspot.com",
		"chrome-infra-packages.appspot.com",
		"extra.example.com",
	}))
}
