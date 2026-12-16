// Copyright 2025 The LUCI Authors.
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

package botapi

import (
	"context"
	"errors"
	"math/rand"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/data/rand/mathrand"
	"go.chromium.org/luci/common/testing/registry"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/secrets"

	configpb "go.chromium.org/luci/swarming/proto/config"
	internalspb "go.chromium.org/luci/swarming/proto/internals"
	"go.chromium.org/luci/swarming/server/botinfo"
	"go.chromium.org/luci/swarming/server/botsession"
	"go.chromium.org/luci/swarming/server/botsrv"
	"go.chromium.org/luci/swarming/server/botstate"
	"go.chromium.org/luci/swarming/server/cfg"
	"go.chromium.org/luci/swarming/server/cfg/cfgtest"
	"go.chromium.org/luci/swarming/server/hmactoken"
	"go.chromium.org/luci/swarming/server/model"
)

func init() {
	registry.RegisterCmpOption(cmp.AllowUnexported(pollRequest{}))
}

func TestProcessPoll(t *testing.T) {
	t.Parallel()

	const (
		testBotID       = "test-bot"
		testBotPool     = "test-pool"
		testSessionID   = "session-id"
		testBotVersion  = "test-version"
		testRequestUUID = "test-uuid"
		testRBEInstance = "test-rbe-instance"

		testNonRBEBotID = "test-bot-non-rbe"
		testNonRBEPool  = "test-pool-non-rbe"

		testEffectiveBotID = "test-bot-effective"
		testEffectivePool  = "test-pool-effective"
		testEffectiveDim   = "bot-effective-id"
	)

	var testTime = time.Date(2044, time.February, 3, 4, 5, 0, 0, time.UTC)

	goodSession := &internalspb.Session{
		BotId:     testBotID,
		SessionId: testSessionID,
		Expiry:    timestamppb.New(testTime.Add(time.Minute)),
		BotConfig: &internalspb.BotConfig{
			Expiry: timestamppb.New(testTime.Add(10 * time.Minute)),
		},
		LastSeenConfig: timestamppb.New(testTime),
	}

	secret := hmactoken.NewStaticSecret(secrets.Secret{
		Active: []byte("secret"),
	})

	fakeSession := func(s *internalspb.Session) []byte {
		blob, err := botsession.Marshal(s, secret)
		if err != nil {
			panic(err)
		}
		return blob
	}

	setup := func(t *testing.T) (context.Context, BotAPIServer) {
		t.Helper()

		ctx := memory.Use(context.Background())
		ctx, _ = testclock.UseTime(ctx, testTime)

		conf := cfgtest.NewMockedConfigs()

		// A normal RBE bot.
		conf.MockBot(testBotID, testBotPool, "extra:2", "extra:1")
		conf.MockPool(testBotPool, "proj:realm").RbeMigration = &configpb.Pool_RBEMigration{
			RbeInstance:    testRBEInstance,
			RbeModePercent: 100,
			BotModeAllocation: []*configpb.Pool_RBEMigration_BotModeAllocation{
				{
					Mode:    configpb.Pool_RBEMigration_BotModeAllocation_RBE,
					Percent: 100,
				},
			},
		}

		// A bot without RBE config.
		conf.MockBot(testNonRBEBotID, testNonRBEPool)
		conf.MockPool(testNonRBEPool, "proj:realm").RbeMigration = &configpb.Pool_RBEMigration{
			RbeInstance:    testRBEInstance,
			RbeModePercent: 100,
			BotModeAllocation: []*configpb.Pool_RBEMigration_BotModeAllocation{
				{
					Mode:    configpb.Pool_RBEMigration_BotModeAllocation_HYBRID,
					Percent: 100,
				},
			},
		}

		// A bot that uses effective_bot_id.
		conf.MockBot(testEffectiveBotID, testEffectivePool)
		conf.MockPool(testEffectivePool, "proj:realm").RbeMigration = &configpb.Pool_RBEMigration{
			RbeInstance:    testRBEInstance,
			RbeModePercent: 100,
			BotModeAllocation: []*configpb.Pool_RBEMigration_BotModeAllocation{
				{
					Mode:    configpb.Pool_RBEMigration_BotModeAllocation_RBE,
					Percent: 100,
				},
			},
			EffectiveBotIdDimension: testEffectiveDim,
		}

		srv := BotAPIServer{
			cfg:        cfgtest.MockConfigs(ctx, conf),
			hmacSecret: secret,
			authorizeBot: func(ctx context.Context, botID string, methods []*configpb.BotAuth) error {
				if !strings.HasPrefix(botID, "test-bot") {
					return errors.New("boo")
				}
				return nil
			},
		}
		return ctx, srv
	}

	t.Run("OK", func(t *testing.T) {
		ctx, srv := setup(t)
		req, err := srv.processPoll(ctx, &PollRequest{
			Session: fakeSession(goodSession),
			Dimensions: map[string][]string{
				"id":          {testBotID},
				"pool":        {testBotPool, "will-be-ignored"},
				"more":        {"b", "a"},
				"quarantined": {"boom"},
			},
			State:       botstate.Dict{JSON: []byte(`{"key": "val"}`)},
			Version:     testBotVersion,
			RequestUUID: testRequestUUID,
		})
		assert.NoErr(t, err)

		assert.Loosely(t, req.conf, should.NotBeNil)
		req.conf = nil
		assert.Loosely(t, req.group.Pools(), should.Match([]string{testBotPool}))
		req.group = nil

		assert.That(t, req, should.Match(&pollRequest{
			botID:       testBotID,
			session:     goodSession,
			version:     testBotVersion,
			requestUUID: testRequestUUID,
			state:       botstate.Dict{JSON: []byte(`{"key": "val"}`)},
			dims: []string{
				"extra:1",
				"extra:2",
				"id:test-bot",
				"more:a",
				"more:b",
				"pool:test-pool",
				"quarantined:boom",
			},
			conf:  req.conf,
			group: req.group,
			rbeConf: cfg.RBEConfig{
				Mode:     configpb.Pool_RBEMigration_BotModeAllocation_RBE,
				Instance: testRBEInstance,
			},
			effectiveBotID: &botinfo.RBEEffectiveBotIDInfo{},
			quarantined:    []string{"boom"},
		}))
	})

	t.Run("OK with effective bot ID", func(t *testing.T) {
		ctx, srv := setup(t)
		req, err := srv.processPoll(ctx, &PollRequest{
			Dimensions: map[string][]string{
				"id":             {testEffectiveBotID},
				"pool":           {testEffectivePool, "will-be-ignored"},
				testEffectiveDim: {"effective-val"},
			},
			Version: testBotVersion,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, req.errs, should.HaveLength(0))
		assert.That(t, req.botID, should.Equal(testEffectiveBotID))
		assert.That(t, req.effectiveBotID, should.Match(&botinfo.RBEEffectiveBotIDInfo{
			RBEEffectiveBotID: "test-pool-effective:bot-effective-id:effective-val",
		}))
	})

	t.Run("Non-RBE bot", func(t *testing.T) {
		ctx, srv := setup(t)
		req, err := srv.processPoll(ctx, &PollRequest{
			Dimensions: map[string][]string{
				"id":   {testNonRBEBotID},
				"pool": {testNonRBEPool},
			},
			Version: testBotVersion,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, req.errs, should.HaveLength(1))
		assert.That(t, req.errs[0], should.ErrLike(`unsupported RBE mode HYBRID`))
	})

	t.Run("Ambiguous effective bot ID", func(t *testing.T) {
		ctx, srv := setup(t)
		req, err := srv.processPoll(ctx, &PollRequest{
			Dimensions: map[string][]string{
				"id":             {testEffectiveBotID},
				"pool":           {testEffectivePool, "will-be-ignored"},
				testEffectiveDim: {"effective-val-1", "effective-val-2"},
			},
			Version: testBotVersion,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, req.errs, should.HaveLength(1))
		assert.That(t, req.errs[0], should.ErrLike(`effective bot ID dimension "bot-effective-id" must have only one value`))
	})

	t.Run("Missing effective bot ID", func(t *testing.T) {
		ctx, srv := setup(t)
		req, err := srv.processPoll(ctx, &PollRequest{
			Dimensions: map[string][]string{
				"id":   {testEffectiveBotID},
				"pool": {testEffectivePool, "will-be-ignored"},
			},
			Version: testBotVersion,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, req.errs, should.HaveLength(0))
		assert.That(t, req.effectiveBotID, should.Match(&botinfo.RBEEffectiveBotIDInfo{}))
	})

	t.Run("Bad dimensions", func(t *testing.T) {
		ctx, srv := setup(t)
		req, err := srv.processPoll(ctx, &PollRequest{
			Session: fakeSession(goodSession),
			Dimensions: map[string][]string{
				"id":          {testBotID},
				"pool":        {testBotPool},
				"more":        {"a", "a"}, // dup
				"  bad key":   {"a"},
				"quarantined": {"boom"},
			},
			Version: testBotVersion,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, req.errs, should.HaveLength(2))
		assert.That(t, req.errs[0], should.ErrLike(`bad dimensions: key "  bad key"`))
		assert.That(t, req.errs[1], should.ErrLike(`bad dimensions: key "more"`))
		assert.Loosely(t, req.dims, should.BeNil)
		assert.That(t, req.quarantined, should.Match([]string{"boom"}))
	})

	t.Run("Bad dimensions with effective bot ID", func(t *testing.T) {
		ctx, srv := setup(t)
		req, err := srv.processPoll(ctx, &PollRequest{
			Dimensions: map[string][]string{
				"id":        {testEffectiveBotID},
				"pool":      {testEffectivePool},
				"  bad key": {"a"},
			},
			Version: testBotVersion,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, req.errs, should.HaveLength(1))
		assert.Loosely(t, req.dims, should.BeNil)
		// Can't derive it if dimensions are broken.
		assert.Loosely(t, req.effectiveBotID, should.BeNil)
	})

	t.Run("Missing ID dim", func(t *testing.T) {
		ctx, srv := setup(t)
		_, err := srv.processPoll(ctx, &PollRequest{
			Session: fakeSession(goodSession),
			Dimensions: map[string][]string{
				"pool": {testBotPool},
			},
			Version: testBotVersion,
		})
		assert.That(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.That(t, err, should.ErrLike("no `id` dimension reported"))
	})

	t.Run("Session bot ID != dimensions bot ID", func(t *testing.T) {
		ctx, srv := setup(t)
		req, err := srv.processPoll(ctx, &PollRequest{
			Session: fakeSession(goodSession),
			Dimensions: map[string][]string{
				"id":   {"wrong-bot-id"},
				"pool": {testBotPool},
			},
			Version: testBotVersion,
		})
		assert.NoErr(t, err)
		assert.That(t, req.botID, should.Equal(testBotID))
		assert.Loosely(t, req.errs, should.HaveLength(1))
		assert.That(t, req.errs[0], should.ErrLike(`"id" dimension "wrong-bot-id" doesn't match bot ID in the session "test-bot"`))
		assert.Loosely(t, req.dims, should.BeNil)
	})

	t.Run("Missing session", func(t *testing.T) {
		ctx, srv := setup(t)
		req, err := srv.processPoll(ctx, &PollRequest{
			Dimensions: map[string][]string{
				"id":   {testBotID},
				"pool": {testBotPool},
			},
			Version: testBotVersion,
		})
		assert.NoErr(t, err)
		assert.That(t, req.botID, should.Equal(testBotID))
		assert.Loosely(t, req.session, should.BeNil)
		assert.That(t, req.sessionBroken, should.BeFalse)
		assert.Loosely(t, req.errs, should.HaveLength(0))
	})

	t.Run("Expired session", func(t *testing.T) {
		ctx, srv := setup(t)
		req, err := srv.processPoll(ctx, &PollRequest{
			Session: fakeSession(&internalspb.Session{
				BotId:          testBotID,
				SessionId:      testSessionID,
				Expiry:         timestamppb.New(testTime.Add(-time.Minute)),
				BotConfig:      &internalspb.BotConfig{},
				LastSeenConfig: timestamppb.New(testTime.Add(-time.Minute)),
			}),
			Dimensions: map[string][]string{
				"id":   {testBotID},
				"pool": {testBotPool},
			},
			Version: testBotVersion,
		})
		assert.NoErr(t, err)
		assert.That(t, req.botID, should.Equal(testBotID))
		assert.Loosely(t, req.session, should.BeNil)
		assert.That(t, req.sessionBroken, should.BeTrue)
		assert.Loosely(t, req.errs, should.HaveLength(0))
	})

	t.Run("Broken state", func(t *testing.T) {
		ctx, srv := setup(t)
		req, err := srv.processPoll(ctx, &PollRequest{
			Session: fakeSession(goodSession),
			Dimensions: map[string][]string{
				"id":   {testBotID},
				"pool": {testBotPool},
			},
			State:   botstate.Dict{JSON: []byte(`not JSON`)},
			Version: testBotVersion,
		})
		assert.NoErr(t, err)
		assert.Loosely(t, req.errs, should.HaveLength(1))
		assert.That(t, req.errs[0], should.ErrLike("bad state dict"))
		assert.That(t, req.state.IsEmpty(), should.BeTrue)
	})

	t.Run("Missing version", func(t *testing.T) {
		ctx, srv := setup(t)
		req, err := srv.processPoll(ctx, &PollRequest{
			Session: fakeSession(goodSession),
			Dimensions: map[string][]string{
				"id":   {testBotID},
				"pool": {testBotPool},
			},
		})
		assert.NoErr(t, err)
		assert.Loosely(t, req.errs, should.HaveLength(1))
		assert.That(t, req.errs[0], should.ErrLike("no `version` in the request"))
	})

	t.Run("Unauthorized", func(t *testing.T) {
		ctx, srv := setup(t)
		_, err := srv.processPoll(ctx, &PollRequest{
			Dimensions: map[string][]string{
				"id":   {"unknown-bot-id"},
				"pool": {testBotPool},
			},
			Version: testBotVersion,
		})
		assert.That(t, status.Code(err), should.Equal(codes.Unauthenticated))
		assert.That(t, err, should.ErrLike("the bot is not in bots.cfg or wrong credentials passed: boo"))
	})
}

func TestPollResponse(t *testing.T) {
	t.Parallel()

	const (
		testBotID       = "bot-id"
		testBotPool     = "test-pool"
		testSessionID   = "session-id"
		testBotVersion  = "test-version"
		testRequestUUID = "test-uuid"
		testBotIdent    = "user:bot@example.com"
		testBotIP       = "192.0.2.1"
	)

	var testTime = time.Date(2044, time.February, 3, 4, 5, 0, 0, time.UTC)

	fakePollRequest := func() *pollRequest {
		return &pollRequest{
			botID: testBotID,
			session: &internalspb.Session{
				BotId:          testBotID,
				SessionId:      testSessionID,
				Expiry:         timestamppb.New(testTime.Add(time.Minute)),
				BotConfig:      &internalspb.BotConfig{},
				LastSeenConfig: timestamppb.New(testTime),
			},
			version:     testBotVersion,
			requestUUID: testRequestUUID,
			state:       botstate.Dict{JSON: []byte(`{"rbe_idle": false}`)},
			dims: []string{
				"id:" + testBotID,
				"pool:" + testBotPool,
			},
			group: &cfg.BotGroup{
				Dimensions: map[string][]string{
					"pool": {testBotPool},
				},
			},
		}
	}

	type fixture struct {
		ctx        context.Context
		srv        BotAPIServer
		lastUpdate *botinfo.Update
		updateErr  error
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx, _ := testclock.UseTime(context.Background(), testTime)
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity:       testBotIdent,
			PeerIPOverride: net.ParseIP(testBotIP),
		})

		f := &fixture{ctx: ctx}
		f.srv = BotAPIServer{
			submitUpdate: func(ctx context.Context, u *botinfo.Update) error {
				u.PanicIfInvalid(u.EventType, false)
				f.lastUpdate = u
				return f.updateErr
			},
		}
		return f
	}

	t.Run("RBE idle", func(t *testing.T) {
		f := setup(t)
		req := fakePollRequest()
		req.state = botstate.Dict{JSON: []byte(`{"rbe_idle": true}`)}

		resp, err := f.srv.pollResponse(f.ctx, req, &PollResponse{
			Cmd: PollRBE,
			RBE: &BotRBEParams{
				Instance: "some-instance",
			},
		})
		assert.NoErr(t, err)
		assert.That(t, resp, should.Match(botsrv.Response(&PollResponse{
			Cmd: PollRBE,
			RBE: &BotRBEParams{
				Instance: "some-instance",
			},
		})))

		assert.That(t, f.lastUpdate, should.Match(&botinfo.Update{
			BotID:         testBotID,
			EventType:     model.BotEventIdle,
			EventDedupKey: testRequestUUID,
			Dimensions:    req.dims,
			State:         &botstate.Dict{JSON: []byte(`{"rbe_idle": true}`)},
			CallInfo: &botinfo.CallInfo{
				SessionID:       testSessionID,
				Version:         testBotVersion,
				ExternalIP:      testBotIP,
				AuthenticatedAs: testBotIdent,
			},
			BotGroupInfo: &botinfo.BotGroupInfo{
				Dimensions: map[string][]string{
					"pool": {testBotPool},
				},
			},
			HealthInfo: &botinfo.HealthInfo{},
		}))
	})

	t.Run("RBE polling", func(t *testing.T) {
		f := setup(t)
		req := fakePollRequest()
		req.state = botstate.Dict{JSON: []byte(`{"rbe_idle": false}`)}

		_, err := f.srv.pollResponse(f.ctx, req, &PollResponse{
			Cmd: PollRBE,
			RBE: &BotRBEParams{
				Instance: "some-instance",
			},
		})
		assert.NoErr(t, err)
		assert.That(t, f.lastUpdate.EventType, should.Equal(model.BotEventPolling))
	})

	t.Run("Quarantined via dims", func(t *testing.T) {
		f := setup(t)
		req := fakePollRequest()
		req.state = botstate.Dict{}
		req.dims = append(req.dims, "quarantined:boom")
		req.quarantined = []string{"boom"}

		_, err := f.srv.pollResponse(f.ctx, req, &PollResponse{Cmd: PollSleep})
		assert.NoErr(t, err)

		assert.That(t, f.lastUpdate, should.Match(&botinfo.Update{
			BotID:         testBotID,
			EventType:     model.BotEventSleep,
			EventDedupKey: testRequestUUID,
			Dimensions:    req.dims,
			State:         &botstate.Dict{JSON: []byte(`{"quarantined": "boom"}`)},
			CallInfo: &botinfo.CallInfo{
				SessionID:       testSessionID,
				Version:         testBotVersion,
				ExternalIP:      testBotIP,
				AuthenticatedAs: testBotIdent,
			},
			BotGroupInfo: &botinfo.BotGroupInfo{
				Dimensions: map[string][]string{
					"pool": {testBotPool},
				},
			},
			HealthInfo: &botinfo.HealthInfo{
				Quarantined: "boom",
			},
		}))
	})

	t.Run("Quarantined via validation errors", func(t *testing.T) {
		f := setup(t)
		req := fakePollRequest()
		req.state = botstate.Dict{}
		req.validationErr(f.ctx, errors.New("boom"))

		_, err := f.srv.pollResponse(f.ctx, req, &PollResponse{Cmd: PollSleep})
		assert.NoErr(t, err)

		assert.That(t, f.lastUpdate, should.Match(&botinfo.Update{
			BotID:         testBotID,
			EventType:     model.BotEventSleep,
			EventDedupKey: testRequestUUID,
			Dimensions:    req.dims,
			State:         &botstate.Dict{JSON: []byte(`{"quarantined": "boom"}`)},
			CallInfo: &botinfo.CallInfo{
				SessionID:       testSessionID,
				Version:         testBotVersion,
				ExternalIP:      testBotIP,
				AuthenticatedAs: testBotIdent,
			},
			BotGroupInfo: &botinfo.BotGroupInfo{
				Dimensions: map[string][]string{
					"pool": {testBotPool},
				},
			},
			HealthInfo: &botinfo.HealthInfo{
				Quarantined: "boom",
			},
		}))
	})

	t.Run("SubmitUpdate error", func(t *testing.T) {
		f := setup(t)
		f.updateErr = errors.New("boom")

		_, err := f.srv.pollResponse(f.ctx, fakePollRequest(), &PollResponse{
			Cmd: PollRBE,
			RBE: &BotRBEParams{
				Instance: "some-instance",
			},
		})
		assert.That(t, status.Code(err), should.Equal(codes.Internal))
		assert.That(t, err, should.ErrLike("failed to update bot info: boom"))
	})
}

func TestPoll(t *testing.T) {
	t.Parallel()

	const (
		testBotID       = "test-bot"
		testBotPool     = "test-pool"
		testSessionID   = "session-id"
		testRBEInstance = "test-rbe-instance"
		testBotIdent    = "user:bot@example.com"
		testBotIP       = "192.0.2.1"
	)

	var testTime = time.Date(2044, time.February, 3, 4, 5, 0, 0, time.UTC)

	secret := hmactoken.NewStaticSecret(secrets.Secret{
		Active: []byte("secret"),
	})

	encodeSession := func(pb *internalspb.Session) []byte {
		blob, err := botsession.Marshal(pb, secret)
		if err != nil {
			panic(err)
		}
		return blob
	}

	decodeSession := func(blob []byte) *internalspb.Session {
		pb, err := botsession.Unmarshal(blob, secret)
		if err != nil {
			panic(err)
		}
		return pb
	}

	type fixture struct {
		ctx           context.Context
		tc            testclock.TestClock
		srv           *BotAPIServer
		stableVersion string
		lastUpdate    *botinfo.Update
		mockedConf    func(rbeInstance string, extraDims ...string) *cfg.Provider
		fakeSession   func(rbeBotSessionId string) *internalspb.Session
		call          func(req *PollRequest) *PollResponse
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		ctx := memory.Use(context.Background())
		ctx, tc := testclock.UseTime(ctx, testTime)
		ctx = mathrand.Set(ctx, rand.New(rand.NewSource(12345)))
		ctx = auth.WithState(ctx, &authtest.FakeState{
			Identity:       testBotIdent,
			PeerIPOverride: net.ParseIP(testBotIP),
		})

		mockedConf := func(rbeInstance string, extraDims ...string) *cfg.Provider {
			conf := cfgtest.NewMockedConfigs()
			conf.MockBotPackage("stable", map[string]string{"version": "stable"})
			groupCfg := conf.MockBot(testBotID, testBotPool, extraDims...)
			groupCfg.Owners = []string{"owner-1@example.com", "owner-2@example.com"}
			conf.MockPool(testBotPool, "proj:realm").RbeMigration = &configpb.Pool_RBEMigration{
				RbeInstance:    rbeInstance,
				RbeModePercent: 100,
				BotModeAllocation: []*configpb.Pool_RBEMigration_BotModeAllocation{
					{
						Mode:    configpb.Pool_RBEMigration_BotModeAllocation_RBE,
						Percent: 100,
					},
				},
			}
			return cfgtest.MockConfigs(ctx, conf)
		}

		conf := mockedConf(testRBEInstance)
		stableVersion := conf.Cached(ctx).VersionInfo.StableBot.Digest

		f := &fixture{
			ctx:           ctx,
			tc:            tc,
			stableVersion: stableVersion,
			mockedConf:    mockedConf,
		}
		f.srv = &BotAPIServer{
			cfg:        conf,
			hmacSecret: secret,
			version:    "server-ver",
			authorizeBot: func(ctx context.Context, botID string, methods []*configpb.BotAuth) error {
				// Authorization errors are tested in TestProcessPoll.
				return nil
			},
			submitUpdate: func(ctx context.Context, u *botinfo.Update) error {
				u.PanicIfInvalid(u.EventType, false)
				f.lastUpdate = u
				return nil
			},
		}

		f.fakeSession = func(rbeBotSessionId string) *internalspb.Session {
			cfg, err := f.srv.cfg.Latest(ctx)
			if err != nil {
				panic(err)
			}
			rbeConf, err := cfg.RBEConfig(testBotID)
			if err != nil {
				panic(err)
			}
			pb := botsession.Create(ctx, &botsession.SessionParameters{
				SessionID:     testSessionID,
				BotID:         testBotID,
				BotGroup:      cfg.BotGroup(testBotID),
				RBEConfig:     rbeConf,
				ServerConfig:  cfg,
				ServerVersion: f.srv.version,
			})
			pb.RbeBotSessionId = rbeBotSessionId
			pb.LastSeenConfig = timestamppb.New(clock.Now(ctx).Add(-10 * time.Minute))
			pb.LastSyncTime = timestamppb.New(clock.Now(ctx).Add(-15 * time.Minute))
			return pb
		}

		f.call = func(req *PollRequest) *PollResponse {
			t.Helper()
			resp, err := f.srv.Poll(ctx, req, nil)
			assert.NoErr(t, err) // errors are tested in TestProcessPoll and TestPollResponse
			return resp.(*PollResponse)
		}

		return f
	}

	t.Run("OK: nothing changing", func(t *testing.T) {
		f := setup(t)
		session := f.fakeSession("some-rbe-session-id")

		resp := f.call(&PollRequest{
			Session: encodeSession(session),
			Dimensions: map[string][]string{
				"id":   {testBotID},
				"pool": {testBotPool},
				"dim":  {"val"},
			},
			State:   botstate.Dict{JSON: []byte(`{"key": "val"}`)},
			Version: f.stableVersion,
		})

		assert.That(t, resp, should.Match(&PollResponse{
			Cmd:     PollRBE,
			Session: resp.Session,
			RBE: &BotRBEParams{
				Instance: testRBEInstance,
			},
		}))

		assert.That(t, decodeSession(resp.Session), should.Match(&internalspb.Session{
			BotId:     session.BotId,
			SessionId: session.SessionId,
			Expiry:    timestamppb.New(testTime.Add(botsession.Expiry)), // updated
			DebugInfo: &internalspb.DebugInfo{
				Created:         timestamppb.New(testTime),
				SwarmingVersion: "server-ver",
				RequestId:       "00000000000000000000000000000000",
			},
			BotConfig: &internalspb.BotConfig{
				Expiry: timestamppb.New(testTime.Add(botsession.Expiry)), // updated
				DebugInfo: &internalspb.DebugInfo{
					Created:         timestamppb.New(testTime),
					SwarmingVersion: "server-ver",
					RequestId:       "00000000000000000000000000000000",
				},
				BotAuth:     session.BotConfig.BotAuth,
				RbeInstance: testRBEInstance,
			},
			HandshakeConfigHash: session.HandshakeConfigHash, // unchanged
			RbeBotSessionId:     "some-rbe-session-id",       // preserved
			LastSeenConfig:      timestamppb.New(testTime),   // updated
			LastSyncTime:        timestamppb.New(testTime),   // updated
		}))

		assert.That(t, f.lastUpdate, should.Match(&botinfo.Update{
			BotID:      testBotID,
			EventType:  model.BotEventPolling,
			Dimensions: []string{"dim:val", "id:test-bot", "pool:test-pool"},
			State:      &botstate.Dict{JSON: []byte(`{"key": "val"}`)},
			CallInfo: &botinfo.CallInfo{
				SessionID:       testSessionID,
				Version:         f.stableVersion,
				ExternalIP:      testBotIP,
				AuthenticatedAs: testBotIdent,
			},
			BotGroupInfo: &botinfo.BotGroupInfo{
				Dimensions: map[string][]string{"pool": {"test-pool"}},
				Owners:     []string{"owner-1@example.com", "owner-2@example.com"},
			},
			HealthInfo:         &botinfo.HealthInfo{},
			EffectiveBotIDInfo: &botinfo.RBEEffectiveBotIDInfo{},
		}))
	})

	t.Run("OK: non-handshake config changes", func(t *testing.T) {
		f := setup(t)
		session := f.fakeSession("some-rbe-session-id")

		f.tc.Add(time.Minute)
		f.srv.cfg = f.mockedConf("another-instance")

		resp := f.call(&PollRequest{
			Session: encodeSession(session),
			Dimensions: map[string][]string{
				"id":   {testBotID},
				"pool": {testBotPool},
			},
			Version: f.stableVersion,
		})

		assert.That(t, resp, should.Match(&PollResponse{
			Cmd:     PollRBE,
			Session: resp.Session,
			RBE: &BotRBEParams{
				Instance: "another-instance",
			},
		}))

		now := clock.Now(f.ctx)
		assert.That(t, decodeSession(resp.Session), should.Match(&internalspb.Session{
			BotId:     session.BotId,
			SessionId: session.SessionId,
			Expiry:    timestamppb.New(now.Add(botsession.Expiry)), // updated
			DebugInfo: &internalspb.DebugInfo{
				Created:         timestamppb.New(now),
				SwarmingVersion: "server-ver",
				RequestId:       "00000000000000000000000000000000",
			},
			BotConfig: &internalspb.BotConfig{
				Expiry: timestamppb.New(now.Add(botsession.Expiry)), // updated
				DebugInfo: &internalspb.DebugInfo{
					Created:         timestamppb.New(now),
					SwarmingVersion: "server-ver",
					RequestId:       "00000000000000000000000000000000",
				},
				BotAuth:     session.BotConfig.BotAuth,
				RbeInstance: "another-instance", // updated
			},
			HandshakeConfigHash: session.HandshakeConfigHash, // unchanged
			RbeBotSessionId:     "some-rbe-session-id",       // preserved
			LastSeenConfig:      timestamppb.New(now),        // updated
			LastSyncTime:        timestamppb.New(now),        // updated
		}))
	})

	t.Run("OK: handshake config changes", func(t *testing.T) {
		f := setup(t)
		session := f.fakeSession("some-rbe-session-id")

		f.tc.Add(time.Minute)
		f.srv.cfg = f.mockedConf("another-instance", "extra:1")

		resp := f.call(&PollRequest{
			Session: encodeSession(session),
			Dimensions: map[string][]string{
				"id":   {testBotID},
				"pool": {testBotPool},
			},
			Version: f.stableVersion,
		})

		assert.That(t, resp, should.Match(&PollResponse{
			Cmd:     PollBotRestart,
			Session: resp.Session,
			Message: "Restarting to pick up new bots.cfg config",
		}))

		now := clock.Now(f.ctx)
		assert.That(t, decodeSession(resp.Session), should.Match(&internalspb.Session{
			BotId:     session.BotId,
			SessionId: session.SessionId,
			Expiry:    timestamppb.New(now.Add(botsession.Expiry)), // updated
			DebugInfo: &internalspb.DebugInfo{
				Created:         timestamppb.New(now),
				SwarmingVersion: "server-ver",
				RequestId:       "00000000000000000000000000000000",
			},
			BotConfig: &internalspb.BotConfig{
				Expiry: timestamppb.New(now.Add(botsession.Expiry)), // updated
				DebugInfo: &internalspb.DebugInfo{
					Created:         timestamppb.New(now),
					SwarmingVersion: "server-ver",
					RequestId:       "00000000000000000000000000000000",
				},
				BotAuth:     session.BotConfig.BotAuth,
				RbeInstance: "another-instance", // updated
			},
			HandshakeConfigHash: session.HandshakeConfigHash, // unchanged
			RbeBotSessionId:     "some-rbe-session-id",       // preserved
			LastSeenConfig:      timestamppb.New(now),        // updated
			LastSyncTime:        timestamppb.New(now),        // updated
		}))
	})

	t.Run("Self-update, healthy session", func(t *testing.T) {
		f := setup(t)
		resp := f.call(&PollRequest{
			Session: encodeSession(f.fakeSession("some-rbe-session-id")),
			Dimensions: map[string][]string{
				"id":   {testBotID},
				"pool": {testBotPool},
			},
			State:   botstate.Dict{JSON: []byte(`{"key": "val"}`)},
			Version: "not-stable",
		})
		assert.That(t, resp, should.Match(&PollResponse{
			Cmd:     PollUpdate,
			Version: f.stableVersion,
		}))
	})

	t.Run("Self-update, missing session", func(t *testing.T) {
		f := setup(t)
		resp := f.call(&PollRequest{
			Dimensions: map[string][]string{
				"id":   {testBotID},
				"pool": {testBotPool},
			},
			State:   botstate.Dict{JSON: []byte(`{"key": "val"}`)},
			Version: "not-stable",
		})
		assert.That(t, resp, should.Match(&PollResponse{
			Cmd:     PollUpdate,
			Version: f.stableVersion,
		}))
	})

	t.Run("Self-update, bad dimensions", func(t *testing.T) {
		f := setup(t)
		resp := f.call(&PollRequest{
			Dimensions: map[string][]string{
				"id":        {testBotID},
				"pool":      {testBotPool},
				" bad key ": {"val"},
			},
			State:   botstate.Dict{JSON: []byte(`{"key": "val"}`)},
			Version: "not-stable",
		})
		assert.That(t, resp, should.Match(&PollResponse{
			Cmd:     PollUpdate,
			Version: f.stableVersion,
		}))
		assert.That(t, f.lastUpdate.EventType, should.Equal(model.BotEventUpdate))
		assert.That(t, f.lastUpdate.HealthInfo.Quarantined, should.NotEqual(""))
	})

	t.Run("Expired session", func(t *testing.T) {
		f := setup(t)
		session := f.fakeSession("some-rbe-session-id")
		f.tc.Add(botsession.Expiry + time.Minute)

		resp := f.call(&PollRequest{
			Session: encodeSession(session),
			Dimensions: map[string][]string{
				"id":   {testBotID},
				"pool": {testBotPool},
			},
			Version: f.stableVersion,
		})

		assert.That(t, resp, should.Match(&PollResponse{
			Cmd:     PollBotRestart,
			Message: "Bot session expired",
		}))
	})

	t.Run("Missing session token in up-to-date bot", func(t *testing.T) {
		f := setup(t)
		resp := f.call(&PollRequest{
			Dimensions: map[string][]string{
				"id":   {testBotID},
				"pool": {testBotPool},
			},
			Version: f.stableVersion,
		})
		assert.That(t, resp, should.Match(&PollResponse{
			Cmd:      PollSleep,
			Duration: resp.Duration,
		}))
		assert.That(t, f.lastUpdate.EventType, should.Equal(model.BotEventSleep))
		assert.That(t, f.lastUpdate.HealthInfo.Quarantined, should.Equal("no session token"))
	})

	t.Run("Bot self-quarantine", func(t *testing.T) {
		f := setup(t)
		resp := f.call(&PollRequest{
			Session: encodeSession(f.fakeSession("some-rbe-session-id")),
			Dimensions: map[string][]string{
				"id":          {testBotID},
				"pool":        {testBotPool},
				"quarantined": {"blew up"},
			},
			Version: f.stableVersion,
		})
		assert.That(t, resp, should.Match(&PollResponse{
			Cmd:      PollSleep,
			Session:  resp.Session,
			Duration: resp.Duration,
		}))
		assert.That(t, f.lastUpdate.EventType, should.Equal(model.BotEventSleep))
		assert.That(t, f.lastUpdate.HealthInfo.Quarantined, should.Equal("blew up"))
	})

	t.Run("Bot maintenance", func(t *testing.T) {
		f := setup(t)
		resp := f.call(&PollRequest{
			Session: encodeSession(f.fakeSession("some-rbe-session-id")),
			Dimensions: map[string][]string{
				"id":   {testBotID},
				"pool": {testBotPool},
			},
			State: botstate.Dict{JSON: []byte(`{
					"maintenance": "busy"
				}`)},
			Version: f.stableVersion,
		})
		assert.That(t, resp, should.Match(&PollResponse{
			Cmd:      PollSleep,
			Session:  resp.Session,
			Duration: resp.Duration,
		}))
		assert.That(t, f.lastUpdate.EventType, should.Equal(model.BotEventSleep))
		assert.That(t, f.lastUpdate.HealthInfo.Maintenance, should.Equal("busy"))
	})
}
