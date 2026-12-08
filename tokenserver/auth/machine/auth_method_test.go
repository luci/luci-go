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

package machine

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/common/logging/memlogger"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/server/auth"
	"go.chromium.org/luci/server/auth/authtest"
	"go.chromium.org/luci/server/auth/signing"
	"go.chromium.org/luci/server/auth/signing/signingtest"

	tokenserverpb "go.chromium.org/luci/tokenserver/api"
)

func TestMachineTokenAuthMethod(t *testing.T) {
	t.Parallel()

	type testFixture struct {
		ctx    context.Context
		signer *signingtest.Signer
		mint   func(tok *tokenserverpb.MachineTokenBody, sig []byte) string
		call   func(tok string) (*auth.User, error)
		hasLog func(msg string) bool
	}

	setup := func(t *testing.T) testFixture {
		t.Helper()
		ctx := makeTestContext()
		log := logging.Get(ctx).(*memlogger.MemLogger)
		signer := signingtest.NewSigner(nil)
		method := MachineTokenAuthMethod{
			certsFetcher: func(ctx context.Context, email string) (*signing.PublicCertificates, error) {
				if email == "valid-signer@example.com" {
					return signer.Certificates(ctx)
				}
				return nil, fmt.Errorf("unknown signer")
			},
		}

		mint := func(tok *tokenserverpb.MachineTokenBody, sig []byte) string {
			body, _ := proto.Marshal(tok)
			keyID, validSig, _ := signer.SignBytes(ctx, body)
			if sig == nil {
				sig = validSig
			}
			envelope, _ := proto.Marshal(&tokenserverpb.MachineTokenEnvelope{
				TokenBody: body,
				KeyId:     keyID,
				RsaSha256: sig,
			})
			return base64.RawStdEncoding.EncodeToString(envelope)
		}

		call := func(tok string) (*auth.User, error) {
			r := authtest.NewFakeRequestMetadata()
			if tok != "" {
				r.FakeHeader.Set(MachineTokenHeader, tok)
			}
			u, _, err := method.Authenticate(ctx, r)
			return u, err
		}

		hasLog := func(msg string) bool {
			return log.HasFunc(func(m *memlogger.LogEntry) bool {
				return strings.Contains(m.Msg, msg)
			})
		}

		return testFixture{
			ctx:    ctx,
			signer: signer,
			mint:   mint,
			call:   call,
			hasLog: hasLog,
		}
	}

	t.Run("valid token works", func(t *testing.T) {
		f := setup(t)
		user, err := f.call(f.mint(&tokenserverpb.MachineTokenBody{
			MachineFqdn: "some-machine.location",
			CaId:        123,
			CertSn:      []byte{1, 2, 3},
			IssuedBy:    "valid-signer@example.com",
			IssuedAt:    uint64(clock.Now(f.ctx).Unix()),
			Lifetime:    3600,
		}, nil))
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, user, should.Match(&auth.User{
			Identity: "bot:some-machine.location",
			Extra: &MachineTokenInfo{
				FQDN:   "some-machine.location",
				CA:     123,
				CertSN: []byte{1, 2, 3},
			},
		}))
	})

	t.Run("not header => not applicable", func(t *testing.T) {
		f := setup(t)
		user, err := f.call("")
		assert.Loosely(t, user, should.BeNil)
		assert.Loosely(t, err, should.BeNil)
	})

	t.Run("not base64 envelope", func(t *testing.T) {
		f := setup(t)
		_, err := f.call("not-a-valid-token")
		assert.Loosely(t, err, should.Equal(ErrBadToken))
		assert.Loosely(t, f.hasLog("Failed to deserialize the token"), should.BeTrue)
	})

	t.Run("broken envelope", func(t *testing.T) {
		f := setup(t)
		_, err := f.call("abcdef")
		assert.Loosely(t, err, should.Equal(ErrBadToken))
		assert.Loosely(t, f.hasLog("Failed to deserialize the token"), should.BeTrue)
	})

	t.Run("broken body", func(t *testing.T) {
		f := setup(t)
		envelope, _ := proto.Marshal(&tokenserverpb.MachineTokenEnvelope{
			TokenBody: []byte("bad body"),
			KeyId:     "123",
			RsaSha256: []byte("12345"),
		})
		tok := base64.RawStdEncoding.EncodeToString(envelope)
		_, err := f.call(tok)
		assert.Loosely(t, err, should.Equal(ErrBadToken))
		assert.Loosely(t, f.hasLog("Failed to deserialize the token"), should.BeTrue)
	})

	t.Run("envelope with unknown fields is rejected", func(t *testing.T) {
		f := setup(t)
		body, _ := proto.Marshal(&tokenserverpb.MachineTokenBody{
			MachineFqdn: "some-machine.location",
			IssuedBy:    "valid-signer@example.com",
			IssuedAt:    uint64(clock.Now(f.ctx).Unix()),
			Lifetime:    3600,
		})
		keyID, validSig, _ := f.signer.SignBytes(f.ctx, body)
		envelope, _ := proto.Marshal(&tokenserverpb.MachineTokenEnvelope{
			TokenBody: body,
			KeyId:     keyID,
			RsaSha256: validSig,
		})
		unknownField := protowire.AppendTag(nil, 99999, protowire.VarintType)
		unknownField = protowire.AppendVarint(unknownField, 1)
		mutatedEnvelope := append(envelope, unknownField...)
		tok := base64.RawStdEncoding.EncodeToString(mutatedEnvelope)
		_, err := f.call(tok)
		assert.Loosely(t, err, should.Equal(ErrBadToken))
		assert.Loosely(t, f.hasLog("Failed to deserialize the token"), should.BeTrue)
	})

	t.Run("envelope with padded base64 is rejected", func(t *testing.T) {
		f := setup(t)
		body, _ := proto.Marshal(&tokenserverpb.MachineTokenBody{
			MachineFqdn: "some-machine.location",
			IssuedBy:    "valid-signer@example.com",
			IssuedAt:    uint64(clock.Now(f.ctx).Unix()),
			Lifetime:    3600,
		})
		keyID, validSig, _ := f.signer.SignBytes(f.ctx, body)
		envelope, _ := proto.Marshal(&tokenserverpb.MachineTokenEnvelope{
			TokenBody: body,
			KeyId:     keyID,
			RsaSha256: validSig,
		})
		padded := base64.StdEncoding.EncodeToString(envelope)
		assert.Loosely(t, strings.HasSuffix(padded, "="), should.BeTrue)
		_, err := f.call(padded)
		assert.Loosely(t, err, should.Equal(ErrBadToken))
		assert.Loosely(t, f.hasLog("Failed to deserialize the token"), should.BeTrue)
	})

	t.Run("bad signer ID", func(t *testing.T) {
		f := setup(t)
		_, err := f.call(f.mint(&tokenserverpb.MachineTokenBody{
			MachineFqdn: "some-machine.location",
			IssuedBy:    "not-a-email.com",
			IssuedAt:    uint64(clock.Now(f.ctx).Unix()),
			Lifetime:    3600,
		}, nil))
		assert.Loosely(t, err, should.Equal(ErrBadToken))
		assert.Loosely(t, f.hasLog("Bad issued_by field"), should.BeTrue)
	})

	t.Run("unknown signer", func(t *testing.T) {
		f := setup(t)
		_, err := f.call(f.mint(&tokenserverpb.MachineTokenBody{
			MachineFqdn: "some-machine.location",
			IssuedBy:    "unknown-signer@example.com",
			IssuedAt:    uint64(clock.Now(f.ctx).Unix()),
			Lifetime:    3600,
		}, nil))
		assert.Loosely(t, err, should.Equal(ErrBadToken))
		assert.Loosely(t, f.hasLog("Unknown token issuer"), should.BeTrue)
	})

	t.Run("not yet valid", func(t *testing.T) {
		f := setup(t)
		_, err := f.call(f.mint(&tokenserverpb.MachineTokenBody{
			MachineFqdn: "some-machine.location",
			IssuedBy:    "valid-signer@example.com",
			IssuedAt:    uint64(clock.Now(f.ctx).Unix()) + 60,
			Lifetime:    3600,
		}, nil))
		assert.Loosely(t, err, should.Equal(ErrBadToken))
		assert.Loosely(t, f.hasLog("Token has expired or not yet valid"), should.BeTrue)
	})

	t.Run("expired", func(t *testing.T) {
		f := setup(t)
		_, err := f.call(f.mint(&tokenserverpb.MachineTokenBody{
			MachineFqdn: "some-machine.location",
			IssuedBy:    "valid-signer@example.com",
			IssuedAt:    uint64(clock.Now(f.ctx).Unix()) - 3620,
			Lifetime:    3600,
		}, nil))
		assert.Loosely(t, err, should.Equal(ErrBadToken))
		assert.Loosely(t, f.hasLog("Token has expired or not yet valid"), should.BeTrue)
	})

	t.Run("bad signature", func(t *testing.T) {
		f := setup(t)
		_, err := f.call(f.mint(&tokenserverpb.MachineTokenBody{
			MachineFqdn: "some-machine.location",
			IssuedBy:    "valid-signer@example.com",
			IssuedAt:    uint64(clock.Now(f.ctx).Unix()),
			Lifetime:    3600,
		}, []byte("bad signature")))
		assert.Loosely(t, err, should.Equal(ErrBadToken))
		assert.Loosely(t, f.hasLog("Bad signature"), should.BeTrue)
	})

	t.Run("bad machine_fqdn", func(t *testing.T) {
		f := setup(t)
		_, err := f.call(f.mint(&tokenserverpb.MachineTokenBody{
			MachineFqdn: "not::valid::machine::id",
			IssuedBy:    "valid-signer@example.com",
			IssuedAt:    uint64(clock.Now(f.ctx).Unix()),
			Lifetime:    3600,
		}, nil))
		assert.Loosely(t, err, should.Equal(ErrBadToken))
		assert.Loosely(t, f.hasLog("Bad machine_fqdn"), should.BeTrue)
	})

	t.Run("TokenFingerprint and EnvelopeFingerprint work", func(t *testing.T) {
		f := setup(t)
		tb := &tokenserverpb.MachineTokenBody{
			MachineFqdn: "some-machine.location",
			IssuedBy:    "valid-signer@example.com",
			IssuedAt:    uint64(clock.Now(f.ctx).Unix()),
			Lifetime:    3600,
		}
		bodyBytes, _ := proto.Marshal(tb)
		digest := sha256.Sum256(bodyBytes)
		expectedFP := hex.EncodeToString(digest[:16])

		tok := f.mint(tb, nil)
		fp, err := TokenFingerprint(tok)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, fp, should.Equal(expectedFP))

		// Unknown fields rejected by TokenFingerprint.
		raw, _ := base64.RawStdEncoding.DecodeString(tok)
		unknownField := protowire.AppendTag(nil, 99999, protowire.VarintType)
		unknownField = protowire.AppendVarint(unknownField, 1)
		mutated := append(raw, unknownField...)
		mutatedTok := base64.RawStdEncoding.EncodeToString(mutated)
		_, err = TokenFingerprint(mutatedTok)
		assert.Loosely(t, err, should.ErrLike("unknown fields"))

		// Non-strict base64 rejected by TokenFingerprint.
		_, err = TokenFingerprint(tok + "=")
		assert.Loosely(t, err, should.ErrLike("illegal base64"))
	})
}

func makeTestContext() context.Context {
	ctx := context.Background()
	ctx, _ = testclock.UseTime(ctx, time.Date(2015, time.February, 3, 4, 5, 6, 7, time.UTC))
	ctx = memlogger.Use(ctx)

	return authtest.NewFakeDB(
		authtest.MockMembership("user:valid-signer@example.com", TokenServersGroup),
	).Use(ctx)
}
