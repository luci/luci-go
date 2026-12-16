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
	"net"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"

	internalspb "go.chromium.org/luci/swarming/proto/internals"
	"go.chromium.org/luci/swarming/server/botinfo"
	"go.chromium.org/luci/swarming/server/botsrv"
	"go.chromium.org/luci/swarming/server/botstate"
	"go.chromium.org/luci/swarming/server/model"
)

func TestEvent(t *testing.T) {
	t.Parallel()

	const (
		botID     = "bot-id"
		botIdent  = "user:bot@example.com"
		botIP     = "192.0.2.1"
		sessionID = "session-id"
	)

	type fixture struct {
		ctx        context.Context
		srv        BotAPIServer
		srvReq     *botsrv.Request
		lastUpdate *botinfo.Update
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()

		f := &fixture{
			ctx: auth.WithState(context.Background(), &authtest.FakeState{
				Identity:       botIdent,
				PeerIPOverride: net.ParseIP(botIP),
			}),
			srvReq: &botsrv.Request{
				Session: &internalspb.Session{
					BotId:     botID,
					SessionId: sessionID,
				},
				Dimensions: []string{"id:" + botID},
			},
		}
		f.srv = BotAPIServer{
			submitUpdate: func(ctx context.Context, u *botinfo.Update) error {
				u.PanicIfInvalid(u.EventType, false)
				f.lastUpdate = u
				return nil
			},
		}
		return f
	}

	t.Run("OK minimal", func(t *testing.T) {
		f := setup(t)
		_, err := f.srv.Event(f.ctx, &EventRequest{Event: model.BotEventRebooting}, f.srvReq)
		assert.NoErr(t, err)
		assert.That(t, f.lastUpdate, should.Match(&botinfo.Update{
			BotID:     botID,
			EventType: model.BotEventRebooting,
			CallInfo: &botinfo.CallInfo{
				SessionID:       sessionID,
				ExternalIP:      botIP,
				AuthenticatedAs: botIdent,
			},
		}))
	})

	t.Run("OK full, no quarantine", func(t *testing.T) {
		f := setup(t)
		_, err := f.srv.Event(f.ctx, &EventRequest{
			RequestUUID: "request-uuid",
			Event:       model.BotEventError,
			Message:     "Boom",
			State: botstate.Dict{JSON: []byte(`{
					"state": "abc"
				}`)},
			Version: "bot-version",
		}, f.srvReq)
		assert.NoErr(t, err)
		assert.That(t, f.lastUpdate, should.Match(&botinfo.Update{
			BotID: botID,
			State: &botstate.Dict{JSON: []byte(`{
					"state": "abc"
				}`)},
			EventType:     model.BotEventError,
			EventDedupKey: "request-uuid",
			EventMessage:  "Boom",
			CallInfo: &botinfo.CallInfo{
				SessionID:       sessionID,
				ExternalIP:      botIP,
				AuthenticatedAs: botIdent,
				Version:         "bot-version",
			},
			HealthInfo: &botinfo.HealthInfo{},
		}))
	})

	t.Run("OK, quarantine", func(t *testing.T) {
		f := setup(t)
		_, err := f.srv.Event(f.ctx, &EventRequest{
			Event:   model.BotEventError,
			Message: "Boom",
			State: botstate.Dict{JSON: []byte(`{
					"quarantined": "quarantine msg",
					"maintenance": "maintenance msg"
				}`)},
		}, f.srvReq)
		assert.NoErr(t, err)
		assert.That(t, f.lastUpdate, should.Match(&botinfo.Update{
			BotID: botID,
			State: &botstate.Dict{JSON: []byte(`{
					"quarantined": "quarantine msg",
					"maintenance": "maintenance msg"
				}`)},
			EventType:    model.BotEventError,
			EventMessage: "Boom",
			CallInfo: &botinfo.CallInfo{
				SessionID:       sessionID,
				ExternalIP:      botIP,
				AuthenticatedAs: botIdent,
			},
			HealthInfo: &botinfo.HealthInfo{
				Quarantined: "quarantine msg",
				Maintenance: "maintenance msg",
			},
		}))
	})

	t.Run("Invalid: no event", func(t *testing.T) {
		f := setup(t)
		_, err := f.srv.Event(f.ctx, &EventRequest{}, f.srvReq)
		assert.That(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.That(t, err, should.ErrLike("event type is required"))
	})

	t.Run("Invalid: not allowed event", func(t *testing.T) {
		f := setup(t)
		_, err := f.srv.Event(f.ctx, &EventRequest{
			Event: model.BotEventTaskKilled,
		}, f.srvReq)
		assert.That(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.That(t, err, should.ErrLike("unsupported event type"))
	})

	t.Run("Invalid: bad request_uuid", func(t *testing.T) {
		f := setup(t)
		_, err := f.srv.Event(f.ctx, &EventRequest{
			Event:       model.BotEventLog,
			RequestUUID: "    ",
		}, f.srvReq)
		assert.That(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.That(t, err, should.ErrLike("bad request_uuid"))
	})

	t.Run("Invalid: bad state JSON", func(t *testing.T) {
		f := setup(t)
		_, err := f.srv.Event(f.ctx, &EventRequest{
			Event: model.BotEventLog,
			State: botstate.Dict{JSON: []byte("not JSON")},
		}, f.srvReq)
		assert.That(t, status.Code(err), should.Equal(codes.InvalidArgument))
		assert.That(t, err, should.ErrLike("bad state JSON dict"))
	})
}
