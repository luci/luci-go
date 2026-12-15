// Copyright 2015 The LUCI Authors.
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

package services

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"
	"go.chromium.org/luci/server/auth"

	logdog "go.chromium.org/luci/logdog/api/endpoints/coordinator/services/v1"
	ct "go.chromium.org/luci/logdog/appengine/coordinator/coordinatorTest"
)

func TestServiceAuth(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *ct.Environment, *logdog.DecoratedServices) {
		t.Helper()
		c, env := ct.Install(t.Context())
		svr := New(ServerSettings{NumQueues: 2}).(*logdog.DecoratedServices)
		return c, env, svr
	}

	t.Run(`Will reject users if there is an authentication error (no state).`, func(t *testing.T) {
		c, _, svr := setup(t)
		c = auth.WithState(c, nil)

		_, err := svr.Prelude(c, "test", nil)
		assert.Loosely(t, err, grpccode.ShouldBe(codes.Internal))
	})

	t.Run(`With an authentication state`, func(t *testing.T) {
		t.Run(`Will reject users who are not logged in.`, func(t *testing.T) {
			c, _, svr := setup(t)
			_, err := svr.Prelude(c, "test", nil)
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		})

		t.Run(`When a user is logged in`, func(t *testing.T) {
			setupLoggedIn := func(t *testing.T) (context.Context, *ct.Environment, *logdog.DecoratedServices) {
				t.Helper()
				c, env, svr := setup(t)
				env.AuthState.Identity = "user:user@example.com"
				return c, env, svr
			}

			t.Run(`Will reject users who are not members of the service group.`, func(t *testing.T) {
				c, _, svr := setupLoggedIn(t)
				_, err := svr.Prelude(c, "test", nil)
				assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			})

			t.Run(`Will allow users who are members of the service group.`, func(t *testing.T) {
				c, env, svr := setupLoggedIn(t)
				env.ActAsService()

				_, err := svr.Prelude(c, "test", nil)
				assert.Loosely(t, err, should.BeNil)
			})
		})
	})
}
