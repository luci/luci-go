// Copyright 2023 The LUCI Authors.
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

package acls

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/encoding/prototext"
	"google.golang.org/protobuf/proto"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/retry/transient"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/config"
	"go.chromium.org/luci/config/cfgclient"
	cfgmem "go.chromium.org/luci/config/impl/memory"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/grpc/grpcutil/testing/grpccode"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/auth/realms"

	configpb "go.chromium.org/luci/swarming/proto/config"
	"go.chromium.org/luci/swarming/server/cfg"
)

func TestServerLevel(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	cfg := mockedConfig(&configpb.AuthSettings{
		AdminsGroup:          "admins",
		BotBootstrapGroup:    "bootstrap",
		PrivilegedUsersGroup: "privileged",
		ViewAllBotsGroup:     "view-all-bots",
		ViewAllTasksGroup:    "view-all-tasks",
	}, nil, nil)

	db := authtest.NewFakeDB(
		authtest.MockMembership("user:admin@example.com", "admins"),
		authtest.MockMembership("user:bootstrap@example.com", "bootstrap"),
		authtest.MockMembership("user:privileged@example.com", "privileged"),
		authtest.MockMembership("user:view-all-bots@example.com", "view-all-bots"),
		authtest.MockMembership("user:view-all-tasks@example.com", "view-all-tasks"),
	)

	permittedPerms := func(t *testing.T, caller identity.Identity) []realms.Permission {
		t.Helper()
		chk := Checker{cfg: cfg, db: db, caller: caller}
		var permitted []realms.Permission
		for _, perm := range allPermissions() {
			res := chk.CheckServerPerm(ctx, perm)
			assert.Loosely(t, res.InternalError, should.BeFalse)
			if res.Permitted {
				permitted = append(permitted, perm)
			}
		}
		return permitted
	}

	t.Run("Unknown", func(t *testing.T) {
		assert.Loosely(t, permittedPerms(t, "user:unknown@example.com"), should.BeEmpty)
	})

	t.Run("Admin", func(t *testing.T) {
		assertSame(t, permittedPerms(t, "user:admin@example.com"), []realms.Permission{
			PermServersPeek,
			PermTasksGet,
			PermTasksCancel,
			PermPoolsListBots,
			PermPoolsListTasks,
			PermPoolsCreateBot,
			PermPoolsDeleteBot,
			PermPoolsTerminateBot,
			PermPoolsCancelTask,
			PermPoolsCreateHighPriorityTask,
		})
	})

	t.Run("Bootstrap", func(t *testing.T) {
		assertSame(t, permittedPerms(t, "user:bootstrap@example.com"), []realms.Permission{
			PermServersPeek,
			PermPoolsCreateBot,
		})
	})

	t.Run("Privileged", func(t *testing.T) {
		assertSame(t, permittedPerms(t, "user:privileged@example.com"), []realms.Permission{
			PermServersPeek,
			PermTasksGet,
			PermPoolsListBots,
			PermPoolsListTasks,
		})
	})

	t.Run("View all bots", func(t *testing.T) {
		assertSame(t, permittedPerms(t, "user:view-all-bots@example.com"), []realms.Permission{
			PermServersPeek,
			PermPoolsListBots,
		})
	})

	t.Run("View all tasks", func(t *testing.T) {
		assertSame(t, permittedPerms(t, "user:view-all-tasks@example.com"), []realms.Permission{
			PermServersPeek,
			PermTasksGet,
			PermPoolsListTasks,
		})
	})

	t.Run("Error message", func(t *testing.T) {
		chk := Checker{cfg: cfg, db: db, caller: "user:unknown@example.com"}
		res := chk.CheckServerPerm(ctx, PermTasksCancel)
		assert.Loosely(t, res.Permitted, should.BeFalse)
		err := res.ToGrpcErr()
		assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.Loosely(t, err, should.ErrLike(`the caller "user:unknown@example.com" doesn't have server-level permission "swarming.tasks.cancel"`))

		err = res.ToTaggedError()
		assert.Loosely(t, transient.Tag.In(err), should.BeFalse)
		assert.Loosely(t, err, should.ErrLike(`the caller "user:unknown@example.com" doesn't have server-level permission "swarming.tasks.cancel"`))
	})
}

func TestPoolLevel(t *testing.T) {
	const (
		unknownID    identity.Identity = "user:unknown@example.com"
		privilegedID identity.Identity = "user:privileged@example.com"
		authorizedID identity.Identity = "user:authorized@example.com"
		anotherID    identity.Identity = "user:another@example.com"
	)

	t.Parallel()

	ctx := context.Background()

	allPools := []string{
		"visible-pool-1",
		"visible-pool-2",
		"hidden-pool-1",
		"hidden-pool-2",
		"deleted-pool-1", // has no realm association
		"deleted-pool-2", // has no realm association
	}

	cfg := mockedConfig(&configpb.AuthSettings{
		PrivilegedUsersGroup: "privileged",
	}, map[string]string{
		"visible-pool-1": "project:visible-realm",
		"visible-pool-2": "project:visible-realm",
		"hidden-pool-1":  "project:hidden-realm",
		"hidden-pool-2":  "project:hidden-realm",
	}, nil)

	db := authtest.NewFakeDB(
		authtest.MockMembership(privilegedID, "privileged"),
		authtest.MockPermission(authorizedID, "project:visible-realm", PermPoolsListBots),
		authtest.MockPermission(anotherID, "project:hidden-realm", PermPoolsListBots),
	)

	t.Run("CheckPoolPerm", func(t *testing.T) {
		// Note the implementation doesn't depend on exact permission being checked,
		// we'll check only PermPoolsListBots.
		poolsWithListBots := func(t *testing.T, caller identity.Identity) []string {
			t.Helper()
			chk := Checker{cfg: cfg, db: db, caller: caller}
			var pools []string
			for _, pool := range allPools {
				res := chk.CheckPoolPerm(ctx, pool, PermPoolsListBots)
				assert.Loosely(t, res.InternalError, should.BeFalse)
				if res.Permitted {
					pools = append(pools, pool)
				}
			}
			return pools
		}

		t.Run("Unknown", func(t *testing.T) {
			assert.Loosely(t, poolsWithListBots(t, unknownID), should.BeEmpty)
		})

		t.Run("Privileged", func(t *testing.T) {
			assert.Loosely(t, poolsWithListBots(t, privilegedID), should.Match(allPools))
		})

		t.Run("Authorized", func(t *testing.T) {
			assert.Loosely(t, poolsWithListBots(t, authorizedID), should.Match([]string{
				"visible-pool-1",
				"visible-pool-2",
			}))
		})

		t.Run("Error message", func(t *testing.T) {
			chk := Checker{cfg: cfg, db: db, caller: unknownID}
			for _, pool := range allPools {
				res := chk.CheckPoolPerm(ctx, pool, PermPoolsListBots)
				assert.Loosely(t, res.Permitted, should.BeFalse)
				err := res.ToGrpcErr()
				assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
				assert.Loosely(t, err, should.ErrLike(
					fmt.Sprintf(`the caller "user:unknown@example.com" doesn't have permission "swarming.pools.listBots"`+
						` in the pool %q or the pool doesn't exist`, pool)))
			}
		})
	})

	t.Run("FilterPoolsByPerm", func(t *testing.T) {
		poolsWithListBots := func(t *testing.T, caller identity.Identity) []string {
			t.Helper()
			chk := Checker{cfg: cfg, db: db, caller: caller}
			pools, err := chk.FilterPoolsByPerm(ctx, allPools, PermPoolsListBots)
			assert.NoErr(t, err)
			return pools
		}

		t.Run("Unknown", func(t *testing.T) {
			assert.Loosely(t, poolsWithListBots(t, unknownID), should.BeEmpty)
		})

		t.Run("Privileged", func(t *testing.T) {
			assert.Loosely(t, poolsWithListBots(t, privilegedID), should.Match(allPools))
		})

		t.Run("Authorized", func(t *testing.T) {
			assert.Loosely(t, poolsWithListBots(t, authorizedID), should.Match([]string{
				"visible-pool-1",
				"visible-pool-2",
			}))
		})
	})

	t.Run("CheckAllPoolsPerm", func(t *testing.T) {
		checkAll := func(t *testing.T, caller identity.Identity, pools []string) bool {
			t.Helper()
			chk := Checker{cfg: cfg, db: db, caller: caller}
			res := chk.CheckAllPoolsPerm(ctx, pools, PermPoolsListBots)
			assert.Loosely(t, res.InternalError, should.BeFalse)
			return res.Permitted
		}

		t.Run("Unknown", func(t *testing.T) {
			assert.Loosely(t, checkAll(t, unknownID, []string{"visible-pool-1"}), should.BeFalse)
			assert.Loosely(t, checkAll(t, unknownID, []string{"visible-pool-1", "visible-pool-2"}), should.BeFalse)
			assert.Loosely(t, checkAll(t, unknownID, allPools), should.BeFalse)
		})

		t.Run("Privileged", func(t *testing.T) {
			assert.Loosely(t, checkAll(t, privilegedID, []string{"visible-pool-1"}), should.BeTrue)
			assert.Loosely(t, checkAll(t, privilegedID, []string{"visible-pool-1", "visible-pool-2"}), should.BeTrue)
			assert.Loosely(t, checkAll(t, privilegedID, []string{"hidden-pool-1"}), should.BeTrue)
			assert.Loosely(t, checkAll(t, privilegedID, []string{"hidden-pool-1", "hidden-pool-2"}), should.BeTrue)
			assert.Loosely(t, checkAll(t, privilegedID, allPools), should.BeTrue)
		})

		t.Run("Authorized", func(t *testing.T) {
			assert.Loosely(t, checkAll(t, authorizedID, []string{"visible-pool-1"}), should.BeTrue)
			assert.Loosely(t, checkAll(t, authorizedID, []string{"visible-pool-1", "visible-pool-2"}), should.BeTrue)
			assert.Loosely(t, checkAll(t, authorizedID, []string{"hidden-pool-1"}), should.BeFalse)
			assert.Loosely(t, checkAll(t, authorizedID, []string{"hidden-pool-1", "hidden-pool-2"}), should.BeFalse)
			assert.Loosely(t, checkAll(t, authorizedID, []string{"visible-pool-1", "visible-pool-2", "hidden-pool-1"}), should.BeFalse)
			assert.Loosely(t, checkAll(t, authorizedID, []string{"visible-pool-1", "visible-pool-2", "deleted-pool-1"}), should.BeFalse)
		})

		t.Run("Error message", func(t *testing.T) {
			chk := Checker{cfg: cfg, db: db, caller: authorizedID}
			res := chk.CheckAllPoolsPerm(ctx, allPools, PermPoolsListBots)
			assert.Loosely(t, res.InternalError, should.BeFalse)
			err := res.ToGrpcErr()
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.Loosely(t, err, should.ErrLike(`the caller "user:authorized@example.com" doesn't have permission "swarming.pools.listBots" in some of the requested pools`))
		})
	})

	t.Run("CheckAnyPoolsPerm", func(t *testing.T) {
		checkAny := func(t *testing.T, caller identity.Identity, pools []string) bool {
			t.Helper()
			chk := Checker{cfg: cfg, db: db, caller: caller}
			res := chk.CheckAnyPoolsPerm(ctx, pools, PermPoolsListBots)
			assert.Loosely(t, res.InternalError, should.BeFalse)
			return res.Permitted
		}

		t.Run("Unknown", func(t *testing.T) {
			assert.Loosely(t, checkAny(t, unknownID, []string{"visible-pool-1"}), should.BeFalse)
			assert.Loosely(t, checkAny(t, unknownID, []string{"visible-pool-1", "visible-pool-2"}), should.BeFalse)
			assert.Loosely(t, checkAny(t, unknownID, allPools), should.BeFalse)
		})

		t.Run("Privileged", func(t *testing.T) {
			assert.Loosely(t, checkAny(t, privilegedID, []string{"visible-pool-1"}), should.BeTrue)
			assert.Loosely(t, checkAny(t, privilegedID, []string{"visible-pool-1", "visible-pool-2"}), should.BeTrue)
			assert.Loosely(t, checkAny(t, privilegedID, []string{"hidden-pool-1"}), should.BeTrue)
			assert.Loosely(t, checkAny(t, privilegedID, []string{"hidden-pool-1", "hidden-pool-2"}), should.BeTrue)
			assert.Loosely(t, checkAny(t, privilegedID, allPools), should.BeTrue)
		})

		t.Run("Authorized", func(t *testing.T) {
			assert.Loosely(t, checkAny(t, authorizedID, []string{"visible-pool-1"}), should.BeTrue)
			assert.Loosely(t, checkAny(t, authorizedID, []string{"visible-pool-1", "visible-pool-2"}), should.BeTrue)
			assert.Loosely(t, checkAny(t, authorizedID, []string{"hidden-pool-1"}), should.BeFalse)
			assert.Loosely(t, checkAny(t, authorizedID, []string{"hidden-pool-1", "hidden-pool-2"}), should.BeFalse)
			assert.Loosely(t, checkAny(t, authorizedID, []string{"deleted-pool-1"}), should.BeFalse)
			assert.Loosely(t, checkAny(t, authorizedID, []string{"deleted-pool-1", "deleted-pool-2"}), should.BeFalse)
			assert.Loosely(t, checkAny(t, authorizedID, []string{"hidden-pool-1", "visible-pool-1"}), should.BeTrue)
			assert.Loosely(t, checkAny(t, authorizedID, []string{"deleted-pool-1", "visible-pool-1"}), should.BeTrue)
		})

		t.Run("Error message", func(t *testing.T) {
			chk := Checker{cfg: cfg, db: db, caller: authorizedID}
			res := chk.CheckAnyPoolsPerm(ctx, []string{"hidden-pool-1", "deleted-pool-1"}, PermPoolsListBots)
			assert.Loosely(t, res.InternalError, should.BeFalse)
			err := res.ToGrpcErr()
			assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
			assert.Loosely(t, err, should.ErrLike(`the caller "user:authorized@example.com" doesn't have permission "swarming.pools.listBots" in any of the requested pools`))
		})
	})
}

func TestBotLevel(t *testing.T) {
	const (
		unknownID    identity.Identity = "user:unknown@example.com"
		privilegedID identity.Identity = "user:privileged@example.com"
		authorizedID identity.Identity = "user:authorized@example.com"
	)

	t.Parallel()

	ctx := context.Background()

	cfg := mockedConfig(&configpb.AuthSettings{
		PrivilegedUsersGroup: "privileged",
	}, map[string]string{
		"visible-pool": "project:visible-realm",
		"hidden-pool":  "project:hidden-realm",
	}, map[string][]string{
		"visible-bot": {"visible-pool", "hidden-pool"},
		"hidden-bot":  {"hidden-pool"},
	})

	db := authtest.NewFakeDB(
		authtest.MockMembership(privilegedID, "privileged"),
		authtest.MockPermission(authorizedID, "project:visible-realm", PermPoolsListBots),
	)

	checkBotVisible := func(t *testing.T, caller identity.Identity, botID string) bool {
		t.Helper()
		chk := Checker{cfg: cfg, db: db, caller: caller}
		res := chk.CheckBotPerm(ctx, botID, PermPoolsListBots)
		assert.Loosely(t, res.InternalError, should.BeFalse)
		return res.Permitted
	}

	t.Run("Unknown", func(t *testing.T) {
		assert.Loosely(t, checkBotVisible(t, unknownID, "visible-bot"), should.BeFalse)
		assert.Loosely(t, checkBotVisible(t, unknownID, "hidden-bot"), should.BeFalse)
		assert.Loosely(t, checkBotVisible(t, unknownID, "unknown-bot"), should.BeFalse)
	})

	t.Run("Privileged", func(t *testing.T) {
		assert.Loosely(t, checkBotVisible(t, privilegedID, "visible-bot"), should.BeTrue)
		assert.Loosely(t, checkBotVisible(t, privilegedID, "hidden-bot"), should.BeTrue)
		assert.Loosely(t, checkBotVisible(t, privilegedID, "unknown-bot"), should.BeTrue)
	})

	t.Run("Authorized", func(t *testing.T) {
		assert.Loosely(t, checkBotVisible(t, authorizedID, "visible-bot"), should.BeTrue)
		assert.Loosely(t, checkBotVisible(t, authorizedID, "hidden-bot"), should.BeFalse)
		assert.Loosely(t, checkBotVisible(t, authorizedID, "unknown-bot"), should.BeFalse)
	})

	t.Run("Error message", func(t *testing.T) {
		chk := Checker{cfg: cfg, db: db, caller: authorizedID}
		res := chk.CheckBotPerm(ctx, "hidden-bot", PermPoolsListBots)
		assert.Loosely(t, res.InternalError, should.BeFalse)
		err := res.ToGrpcErr()
		assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.Loosely(t, err, should.ErrLike(`the caller "user:authorized@example.com" doesn't have permission `+
			`"swarming.pools.listBots" in the pool that contains bot "hidden-bot" or this bot doesn't exist`))
	})
}

func TestTaskLevel(t *testing.T) {
	const (
		unknownID    identity.Identity = "user:unknown@example.com"
		adminID      identity.Identity = "user:admin@example.com"
		authorizedID identity.Identity = "user:authorized@example.com"
	)

	t.Parallel()

	ctx := context.Background()

	cfg := mockedConfig(&configpb.AuthSettings{
		AdminsGroup: "admins",
	}, map[string]string{
		"visible-pool": "project:visible-pool-realm",
		"hidden-pool":  "project:hidden-pool-realm",
	}, map[string][]string{
		"visible-bot": {"visible-pool", "hidden-pool"},
		"hidden-bot":  {"hidden-pool"},
	})

	db := authtest.NewFakeDB(
		authtest.MockMembership(adminID, "admins"),
		authtest.MockPermission(authorizedID, "project:visible-task-realm", PermTasksCancel),
		authtest.MockPermission(authorizedID, "project:visible-pool-realm", PermPoolsCancelTask),
	)

	checkCanCancel := func(t *testing.T, caller identity.Identity, info TaskAuthInfo) bool {
		t.Helper()
		info.TaskID = "65aba3a3e6b99310"
		chk := Checker{cfg: cfg, db: db, caller: caller}
		res := chk.CheckTaskPerm(ctx, &mockedTask{info: info}, PermTasksCancel)
		assert.Loosely(t, res.InternalError, should.BeFalse)
		return res.Permitted
	}

	t.Run("Unknown", func(t *testing.T) {
		assert.Loosely(t, checkCanCancel(t, unknownID, TaskAuthInfo{
			Realm:     "project:visible-task-realm",
			Pool:      "visible-pool",
			Submitter: authorizedID,
		}), should.BeFalse)
	})

	t.Run("Submitter", func(t *testing.T) {
		assert.Loosely(t, checkCanCancel(t, unknownID, TaskAuthInfo{
			Realm:     "project:doesnt-matter",
			Pool:      "doesnt-matter",
			Submitter: unknownID,
		}), should.BeTrue)
	})

	t.Run("Admin", func(t *testing.T) {
		assert.Loosely(t, checkCanCancel(t, adminID, TaskAuthInfo{
			Realm:     "project:doesnt-matter",
			Pool:      "doesnt-matter",
			Submitter: unknownID,
		}), should.BeTrue)
	})

	t.Run("Via task realm", func(t *testing.T) {
		assert.Loosely(t, checkCanCancel(t, authorizedID, TaskAuthInfo{
			Realm:     "project:visible-task-realm",
			Pool:      "doesnt-matter",
			Submitter: unknownID,
		}), should.BeTrue)

		assert.Loosely(t, checkCanCancel(t, authorizedID, TaskAuthInfo{
			Realm:     "project:hidden-task-realm",
			Pool:      "doesnt-matter",
			Submitter: unknownID,
		}), should.BeFalse)
	})

	t.Run("Via pool realm", func(t *testing.T) {
		assert.Loosely(t, checkCanCancel(t, authorizedID, TaskAuthInfo{
			Realm:     "project:doesnt-matter",
			Pool:      "visible-pool",
			Submitter: unknownID,
		}), should.BeTrue)

		assert.Loosely(t, checkCanCancel(t, authorizedID, TaskAuthInfo{
			Realm:     "project:doesnt-matter",
			Pool:      "hidden-pool",
			Submitter: unknownID,
		}), should.BeFalse)
	})

	t.Run("Via bot realm", func(t *testing.T) {
		assert.Loosely(t, checkCanCancel(t, authorizedID, TaskAuthInfo{
			Realm:     "project:doesnt-matter",
			BotID:     "visible-bot",
			Submitter: unknownID,
		}), should.BeTrue)

		assert.Loosely(t, checkCanCancel(t, authorizedID, TaskAuthInfo{
			Realm:     "project:doesnt-matter",
			BotID:     "hidden-bot",
			Submitter: unknownID,
		}), should.BeFalse)
	})

	t.Run("Error message", func(t *testing.T) {
		chk := Checker{cfg: cfg, db: db, caller: authorizedID}
		res := chk.CheckTaskPerm(ctx, &mockedTask{
			info: TaskAuthInfo{
				TaskID:    "65aba3a3e6b99310",
				Realm:     "project:doesnt-matter",
				BotID:     "hidden-bot",
				Submitter: unknownID,
			},
		}, PermTasksCancel)
		assert.Loosely(t, res.InternalError, should.BeFalse)
		err := res.ToGrpcErr()
		assert.Loosely(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.Loosely(t, err, should.ErrLike(`the caller "user:authorized@example.com" doesn't have `+
			`permission "swarming.tasks.cancel" for the task "65aba3a3e6b99310"`))
	})

	t.Run("Error from TaskAuthInfo", func(t *testing.T) {
		chk := Checker{cfg: cfg, db: db, caller: authorizedID}
		res := chk.CheckTaskPerm(ctx, &mockedTask{err: errors.New("BOOM")}, PermTasksCancel)
		assert.Loosely(t, res.InternalError, should.BeTrue)
		assert.Loosely(t, res.ToGrpcErr(), grpccode.ShouldBe(codes.Internal))
		assert.Loosely(t, transient.Tag.In(res.ToTaggedError()), should.BeTrue)
	})
}

////////////////////////////////////////////////////////////////////////////////

// allPermissions returns all registered Swarming permissions.
func allPermissions() []realms.Permission {
	var perms []realms.Permission
	for perm := range realms.RegisteredPermissions() {
		if strings.HasPrefix(perm.String(), "swarming.") {
			perms = append(perms, perm)
		}
	}
	sort.Slice(perms, func(i, j int) bool { return perms[i].String() < perms[j].String() })
	return perms
}

// assertSame fails if permissions sets have differences.
func assertSame(t testing.TB, got, want []realms.Permission) {
	t.Helper()

	asSet := func(x []realms.Permission) []string {
		s := stringset.New(len(x))
		for _, p := range x {
			s.Add(p.String())
		}
		return s.ToSortedSlice()
	}
	assert.Loosely(t, asSet(got), should.Match(asSet(want)), truth.LineContext())
}

// mockedConfig prepares a queryable config.
func mockedConfig(settings *configpb.AuthSettings, pools map[string]string, bots map[string][]string) *cfg.Config {
	// Note this logic is the same as in rpcs.MockConfigs, but we can't use it
	// directly due to import cycles. It is a relatively small chunk of code, it's
	// not worth extracting into a separate package. So just repeat it.
	//
	// It essentially uses the real config loading implementation, just on top of
	// fake temporary datastore.

	// Prepare minimal pools.cfg.
	var poolpb []*configpb.Pool
	for pool, realm := range pools {
		poolpb = append(poolpb, &configpb.Pool{
			Name:  []string{pool},
			Realm: realm,
		})
	}
	sort.Slice(poolpb, func(i, j int) bool { return poolpb[i].Name[0] < poolpb[j].Name[0] })

	// Prepare minimal bots.cfg.
	var botpb []*configpb.BotGroup
	for botID, pools := range bots {
		var dims []string
		for _, pool := range pools {
			dims = append(dims, "pool:"+pool)
		}
		botpb = append(botpb, &configpb.BotGroup{
			BotId:      []string{botID},
			Dimensions: dims,
			Auth: []*configpb.BotAuth{ // required field
				{
					RequireLuciMachineToken: new(configpb.BotAuth_LuciMachineToken),
				},
			},
		})
	}
	sort.Slice(botpb, func(i, j int) bool { return botpb[i].BotId[0] < botpb[j].BotId[0] })

	// Convert configs to raw proto text files.
	files := make(cfgmem.Files)
	putPb := func(path string, msg proto.Message) {
		if msg != nil {
			blob, err := prototext.Marshal(msg)
			if err != nil {
				panic(err)
			}
			files[path] = string(blob)
		}
	}
	putPb("settings.cfg", &configpb.SettingsCfg{Auth: settings})
	putPb("pools.cfg",
		&configpb.PoolsCfg{
			Pool: poolpb,
			DefaultExternalServices: &configpb.ExternalServices{
				Cipd: &configpb.ExternalServices_CIPD{
					Server: "https://cipd.example.com",
					ClientPackage: &configpb.CipdPackage{
						PackageName: "client/pkg",
						Version:     "latest",
					},
				},
			},
		})
	putPb("bots.cfg", &configpb.BotsCfg{
		TrustedDimensions: []string{"pool"},
		BotGroup:          botpb,
	})

	// Put new configs into a temporary fake datastore.
	ctx := memory.Use(context.Background())
	err := cfg.UpdateConfigs(cfgclient.Use(ctx, cfgmem.New(map[config.Set]cfgmem.Files{
		"services/${appid}": files,
	})), nil, nil)
	if err != nil {
		panic(err)
	}

	// Load them back in a queriable form.
	p, err := cfg.NewProvider(ctx)
	if err != nil {
		panic(err)
	}
	return p.Cached(ctx)
}

type mockedTask struct {
	info TaskAuthInfo
	err  error
}

func (m *mockedTask) TaskAuthInfo(ctx context.Context) (*TaskAuthInfo, error) {
	return &m.info, m.err
}

func TestCheckCanCreateInRealm(t *testing.T) {
	const (
		unknownID    = "user:unknown@example.com"
		authorizedID = "user:authorized@example.com"
		allowedRealm = "project:allowed-realm"
		unknownRealm = "project:unknown-realm"
	)

	t.Parallel()

	ctx := context.Background()
	cfg := mockedConfig(nil, nil, nil)
	db := authtest.NewFakeDB(
		authtest.MockPermission(authorizedID, allowedRealm, PermTasksCreateInRealm),
	)

	check := func(caller identity.Identity, taskRealm string) CheckResult {
		chk := Checker{cfg: cfg, db: db, caller: caller}
		res := chk.CheckCanCreateInRealm(ctx, taskRealm)
		assert.That(t, res.InternalError, should.BeFalse)
		return res
	}

	t.Run("OK", func(t *testing.T) {
		res := check(authorizedID, allowedRealm)
		assert.That(t, res.Permitted, should.BeTrue)
	})

	t.Run("Unauthorized user", func(t *testing.T) {
		res := check(unknownID, allowedRealm)
		assert.That(t, res.Permitted, should.BeFalse)
		err := res.ToGrpcErr()
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.That(t, err, should.ErrLike(
			`doesn't have permission "swarming.tasks.createInRealm" in the realm "project:allowed-realm"`))
	})

	t.Run("Unknown realm", func(t *testing.T) {
		res := check(authorizedID, unknownRealm)
		assert.That(t, res.Permitted, should.BeFalse)
		err := res.ToGrpcErr()
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.That(t, err, should.ErrLike(
			`doesn't have permission "swarming.tasks.createInRealm" in the realm "project:unknown-realm"`))
	})
}

func TestCheckTaskCanActAsServiceAccount(t *testing.T) {
	const (
		irrelevantCaller = "user:some-irrelevant-caller@example.com"
		unknownSA        = "unknown@example.com"
		authorizedSA     = "authorized@example.com"
		allowedRealm     = "project:allowed-realm"
		unknownRealm     = "project:unknown-realm"
	)

	t.Parallel()

	ctx := context.Background()
	cfg := mockedConfig(nil, nil, nil)
	db := authtest.NewFakeDB(
		authtest.MockPermission("user:"+authorizedSA, allowedRealm, PermTasksActAs),
		// These should be irrelevant.
		authtest.MockPermission(irrelevantCaller, allowedRealm, PermTasksActAs),
		authtest.MockPermission(irrelevantCaller, unknownRealm, PermTasksActAs),
	)

	check := func(taskRealm, sa string) CheckResult {
		chk := Checker{cfg: cfg, db: db, caller: irrelevantCaller}
		res := chk.CheckTaskCanActAsServiceAccount(ctx, taskRealm, sa)
		assert.That(t, res.InternalError, should.BeFalse)
		return res
	}

	t.Run("OK", func(t *testing.T) {
		res := check(allowedRealm, authorizedSA)
		assert.That(t, res.Permitted, should.BeTrue)
	})

	t.Run("Unauthorized account", func(t *testing.T) {
		res := check(allowedRealm, unknownSA)
		assert.That(t, res.Permitted, should.BeFalse)
		err := res.ToGrpcErr()
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.That(t, err, should.ErrLike(
			`doesn't have permission "swarming.tasks.actAs" in the realm "project:allowed-realm"`))
	})

	t.Run("Unknown realm", func(t *testing.T) {
		res := check(unknownRealm, authorizedSA)
		assert.That(t, res.Permitted, should.BeFalse)
		err := res.ToGrpcErr()
		assert.That(t, err, grpccode.ShouldBe(codes.PermissionDenied))
		assert.That(t, err, should.ErrLike(
			`doesn't have permission "swarming.tasks.actAs" in the realm "project:unknown-realm"`))
	})
}
