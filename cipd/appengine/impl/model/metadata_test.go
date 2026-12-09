// Copyright 2020 The LUCI Authors.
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

package model

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/auth/identity"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/grpc/grpcutil"

	repopb "go.chromium.org/luci/cipd/api/cipd/v1/repopb"
	"go.chromium.org/luci/cipd/appengine/impl/testutil"
	"go.chromium.org/luci/cipd/common"
)

func TestMetadata(t *testing.T) {
	t.Parallel()

	digest := strings.Repeat("a", 40)

	fp := func(key, value string) string {
		return common.InstanceMetadataFingerprint(key, []byte(value))
	}

	type fixture struct {
		ctx     context.Context
		tc      testclock.TestClock
		as      func(string) context.Context
		putInst func(pkg, iid string, pendingProcs []string) *Instance
		getMD   func(key, value string, inst *Instance) *InstanceMetadata
		expMD   func(key, value string, inst *Instance, ct string, secs int, who identity.Identity) *InstanceMetadata
	}

	setup := func(t *testing.T) *fixture {
		t.Helper()
		ctx, tc, as := testutil.TestingContext()

		putInst := func(pkg, iid string, pendingProcs []string) *Instance {
			inst := &Instance{
				InstanceID:        iid,
				Package:           PackageKey(ctx, pkg),
				ProcessorsPending: pendingProcs,
			}
			assert.Loosely(t, datastore.Put(ctx, &Package{Name: pkg}, inst), should.BeNil)
			return inst
		}

		// Fetches metadata entity from datastore.
		getMD := func(key, value string, inst *Instance) *InstanceMetadata {
			ent := &InstanceMetadata{
				Fingerprint: fp(key, value),
				Instance:    datastore.KeyForObj(ctx, inst),
			}
			if err := datastore.Get(ctx, ent); err != datastore.ErrNoSuchEntity {
				assert.Loosely(t, err, should.BeNil)
				return ent
			}
			return nil
		}

		// Constructs expected metadata entity.
		expMD := func(key, value string, inst *Instance, ct string, secs int, who identity.Identity) *InstanceMetadata {
			return &InstanceMetadata{
				Fingerprint: fp(key, value),
				Instance:    datastore.KeyForObj(ctx, inst),
				Key:         key,
				Value:       []byte(value),
				ContentType: ct,
				AttachedBy:  string(who),
				AttachedTs:  testutil.TestTime.Add(time.Duration(secs) * time.Second),
			}
		}

		return &fixture{
			ctx:     ctx,
			tc:      tc,
			as:      as,
			putInst: putInst,
			getMD:   getMD,
			expMD:   expMD,
		}
	}

	t.Run("AttachMetadata happy paths", func(t *testing.T) {
		f := setup(t)
		inst := f.putInst("pkg", digest, nil)

		// Attach one entry and verify it exist.
		assert.Loosely(t, AttachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
			{
				Key:   "key",
				Value: []byte("some value"),
			},
		}), should.BeNil)
		assert.Loosely(t,
			f.getMD("key", "some value", inst), should.Resemble(
				f.expMD("key", "some value", inst, "text/plain", 0, testutil.TestUser),
			))

		// Attach few more at once.
		f.tc.Add(time.Second)
		assert.Loosely(t, AttachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
			{
				Key:         "key",
				Value:       []byte("some value 1"),
				ContentType: "text/plain",
			},
			{
				Key:         "another",
				Value:       []byte("some value 2"),
				ContentType: "application/octet-stream",
			},
		}), should.BeNil)
		assert.Loosely(t,
			f.getMD("key", "some value 1", inst), should.Resemble(
				f.expMD("key", "some value 1", inst, "text/plain", 1, testutil.TestUser),
			))
		assert.Loosely(t,
			f.getMD("another", "some value 2", inst), should.Resemble(
				f.expMD("another", "some value 2", inst, "application/octet-stream", 1, testutil.TestUser),
			))

		// Try to reattach an existing one (notice the change in the email),
		// should be ignored.
		assert.Loosely(t, AttachMetadata(f.as("zzz@example.com"), inst, []*repopb.InstanceMetadata{
			{
				Key:         "key",
				Value:       []byte("some value"),
				ContentType: "ignored when dedupping",
			},
		}), should.BeNil)
		assert.Loosely(t,
			f.getMD("key", "some value", inst), should.Resemble(
				f.expMD("key", "some value", inst, "text/plain", 0, testutil.TestUser),
			))

		// Try to reattach a bunch of existing ones at once.
		assert.Loosely(t, AttachMetadata(f.as("zzz@example.com"), inst, []*repopb.InstanceMetadata{
			{
				Key:         "key",
				Value:       []byte("some value 1"),
				ContentType: "ignored when dedupping",
			},
			{
				Key:         "another",
				Value:       []byte("some value 2"),
				ContentType: "ignored when dedupping",
			},
		}), should.BeNil)
		assert.Loosely(t,
			f.getMD("key", "some value 1", inst), should.Resemble(
				f.expMD("key", "some value 1", inst, "text/plain", 1, testutil.TestUser),
			))
		assert.Loosely(t,
			f.getMD("another", "some value 2", inst), should.Resemble(
				f.expMD("another", "some value 2", inst, "application/octet-stream", 1, testutil.TestUser),
			))

		// Mixed group with new and existing entries.
		f.tc.Add(time.Second)
		assert.Loosely(t, AttachMetadata(f.as("zzz@example.com"), inst, []*repopb.InstanceMetadata{
			{
				Key:         "key",
				Value:       []byte("some value 1"),
				ContentType: "ignored when dedupping",
			},
			{
				Key:         "new-key",
				Value:       []byte("value 1"),
				ContentType: "text/plain",
			},
			{
				Key:         "another",
				Value:       []byte("some value 2"),
				ContentType: "ignored when dedupping",
			},
			{
				Key:         "new-key",
				Value:       []byte("value 2"),
				ContentType: "text/plain",
			},
		}), should.BeNil)
		assert.Loosely(t,
			f.getMD("key", "some value 1", inst), should.Resemble(
				f.expMD("key", "some value 1", inst, "text/plain", 1, testutil.TestUser),
			))
		assert.Loosely(t,
			f.getMD("new-key", "value 1", inst), should.Resemble(
				f.expMD("new-key", "value 1", inst, "text/plain", 2, "user:zzz@example.com"),
			))
		assert.Loosely(t,
			f.getMD("another", "some value 2", inst), should.Resemble(
				f.expMD("another", "some value 2", inst, "application/octet-stream", 1, testutil.TestUser),
			))
		assert.Loosely(t,
			f.getMD("new-key", "value 2", inst), should.Resemble(
				f.expMD("new-key", "value 2", inst, "text/plain", 2, "user:zzz@example.com"),
			))

		// A duplicate in a batch. The first one wins.
		assert.Loosely(t, AttachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
			{
				Key:         "dup-key",
				Value:       []byte("dup-value"),
				ContentType: "text/1",
			},
			{
				Key:         "dup-key",
				Value:       []byte("dup-value"),
				ContentType: "text/2",
			},
		}), should.BeNil)
		assert.Loosely(t,
			f.getMD("dup-key", "dup-value", inst), should.Resemble(
				f.expMD("dup-key", "dup-value", inst, "text/1", 2, testutil.TestUser),
			))

		// All events have been collected.
		assert.Loosely(t, GetEvents(f.ctx), should.Resemble([]*repopb.Event{
			{
				Kind:          repopb.EventKind_INSTANCE_METADATA_ATTACHED,
				Package:       "pkg",
				Instance:      digest,
				Who:           "user:zzz@example.com",
				When:          timestamppb.New(testutil.TestTime.Add(2*time.Second + 1)),
				MdKey:         "new-key",
				MdValue:       "value 2",
				MdContentType: "text/plain",
				MdFingerprint: fp("new-key", "value 2"),
			},
			{
				Kind:          repopb.EventKind_INSTANCE_METADATA_ATTACHED,
				Package:       "pkg",
				Instance:      digest,
				Who:           "user:zzz@example.com",
				When:          timestamppb.New(testutil.TestTime.Add(2 * time.Second)),
				MdKey:         "new-key",
				MdValue:       "value 1",
				MdContentType: "text/plain",
				MdFingerprint: fp("new-key", "value 1"),
			},
			{
				Kind:          repopb.EventKind_INSTANCE_METADATA_ATTACHED,
				Package:       "pkg",
				Instance:      digest,
				Who:           string(testutil.TestUser),
				When:          timestamppb.New(testutil.TestTime.Add(2 * time.Second)),
				MdKey:         "dup-key",
				MdValue:       "dup-value",
				MdContentType: "text/1",
				MdFingerprint: fp("dup-key", "dup-value"),
			},
			{
				Kind:          repopb.EventKind_INSTANCE_METADATA_ATTACHED,
				Package:       "pkg",
				Instance:      digest,
				Who:           string(testutil.TestUser),
				When:          timestamppb.New(testutil.TestTime.Add(1*time.Second + 1)),
				MdKey:         "another",
				MdContentType: "application/octet-stream",
				MdFingerprint: fp("another", "some value 2"),
			},
			{
				Kind:          repopb.EventKind_INSTANCE_METADATA_ATTACHED,
				Package:       "pkg",
				Instance:      digest,
				Who:           string(testutil.TestUser),
				When:          timestamppb.New(testutil.TestTime.Add(1 * time.Second)),
				MdKey:         "key",
				MdValue:       "some value 1",
				MdContentType: "text/plain",
				MdFingerprint: fp("key", "some value 1"),
			},
			{
				Kind:          repopb.EventKind_INSTANCE_METADATA_ATTACHED,
				Package:       "pkg",
				Instance:      digest,
				Who:           string(testutil.TestUser),
				When:          timestamppb.New(testutil.TestTime),
				MdKey:         "key",
				MdValue:       "some value",
				MdContentType: "text/plain",
				MdFingerprint: fp("key", "some value"),
			},
		}))
	})

	t.Run("AttachMetadata to not ready instance", func(t *testing.T) {
		f := setup(t)
		inst := f.putInst("pkg", digest, []string{"proc"})

		err := AttachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
			{
				Key:   "key",
				Value: []byte("some value"),
			},
		})
		assert.Loosely(t, grpcutil.Code(err), should.Equal(codes.FailedPrecondition))
		assert.Loosely(t, err, should.ErrLike("the instance is not ready yet"))
	})

	t.Run("DetachMetadata happy paths", func(t *testing.T) {
		f := setup(t)
		inst := f.putInst("pkg", digest, nil)

		// Attach a bunch of metadata first, so we have something to detach.
		assert.Loosely(t, AttachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
			{Key: "a", Value: []byte("0"), ContentType: "text/0"},
			{Key: "a", Value: []byte("1"), ContentType: "text/1"},
			{Key: "a", Value: []byte("2"), ContentType: "text/2"},
			{Key: "a", Value: []byte("3"), ContentType: "text/3"},
			{Key: "a", Value: []byte("4"), ContentType: "text/4"},
			{Key: "a", Value: []byte("5"), ContentType: "text/5"},
		}), should.BeNil)

		// Detach one existing using a key-value pair.
		f.tc.Add(time.Second)
		assert.Loosely(t, f.getMD("a", "0", inst), should.NotBeNil)
		assert.NoErr(t, DetachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
			{Key: "a", Value: []byte("0")},
		}, nil))
		assert.Loosely(t, f.getMD("a", "0", inst), should.BeNil)

		// Detach one existing using a fingerprint pair.
		f.tc.Add(time.Second)
		assert.Loosely(t, f.getMD("a", "1", inst), should.NotBeNil)
		assert.NoErr(t, DetachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
			{Fingerprint: fp("a", "1")},
		}, nil))
		assert.Loosely(t, f.getMD("a", "1", inst), should.BeNil)

		// Detach one missing.
		assert.NoErr(t, DetachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
			{Key: "a", Value: []byte("z0")},
		}, nil))

		// Detach a bunch of existing, including dups.
		f.tc.Add(time.Second)
		assert.Loosely(t, f.getMD("a", "2", inst), should.NotBeNil)
		assert.Loosely(t, f.getMD("a", "3", inst), should.NotBeNil)
		assert.NoErr(t, DetachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
			{Key: "a", Value: []byte("2")},
			{Key: "a", Value: []byte("3")},
			{Key: "a", Value: []byte("2")},
			{Fingerprint: fp("a", "3")},
		}, nil))
		assert.Loosely(t, f.getMD("a", "2", inst), should.BeNil)
		assert.Loosely(t, f.getMD("a", "3", inst), should.BeNil)

		// Detach a bunch of missing.
		assert.NoErr(t, DetachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
			{Key: "a", Value: []byte("z1")},
			{Key: "a", Value: []byte("z2")},
		}, nil))

		// Detach rejected by checkKeys leaves metadata intact.
		assert.ErrIsLike(t, DetachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
			{Fingerprint: fp("a", "4")},
		}, func(keys []string) error {
			return errors.New("denied key " + strings.Join(keys, ","))
		}), "denied key a")
		assert.Loosely(t, f.getMD("a", "4", inst), should.NotBeNil)

		// Detach a mix of existing and missing.
		f.tc.Add(time.Second)
		assert.Loosely(t, f.getMD("a", "4", inst), should.NotBeNil)
		assert.Loosely(t, f.getMD("a", "5", inst), should.NotBeNil)
		assert.NoErr(t, DetachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
			{Key: "a", Value: []byte("z3")},
			{Key: "a", Value: []byte("4")},
			{Key: "a", Value: []byte("z4")},
			{Key: "a", Value: []byte("5")},
		}, nil))
		assert.Loosely(t, f.getMD("a", "4", inst), should.BeNil)
		assert.Loosely(t, f.getMD("a", "5", inst), should.BeNil)

		// All 'detach' events have been collected (skip checking 'attach' ones).
		assert.Loosely(t, GetEvents(f.ctx)[:6], should.Resemble([]*repopb.Event{
			{
				Kind:          repopb.EventKind_INSTANCE_METADATA_DETACHED,
				Package:       "pkg",
				Instance:      digest,
				Who:           string(testutil.TestUser),
				When:          timestamppb.New(testutil.TestTime.Add(4*time.Second + 1)),
				MdKey:         "a",
				MdValue:       "5",
				MdContentType: "text/5",
				MdFingerprint: fp("a", "5"),
			},
			{
				Kind:          repopb.EventKind_INSTANCE_METADATA_DETACHED,
				Package:       "pkg",
				Instance:      digest,
				Who:           string(testutil.TestUser),
				When:          timestamppb.New(testutil.TestTime.Add(4 * time.Second)),
				MdKey:         "a",
				MdValue:       "4",
				MdContentType: "text/4",
				MdFingerprint: fp("a", "4"),
			},
			{
				Kind:          repopb.EventKind_INSTANCE_METADATA_DETACHED,
				Package:       "pkg",
				Instance:      digest,
				Who:           string(testutil.TestUser),
				When:          timestamppb.New(testutil.TestTime.Add(3*time.Second + 1)),
				MdKey:         "a",
				MdValue:       "3",
				MdContentType: "text/3",
				MdFingerprint: fp("a", "3"),
			},
			{
				Kind:          repopb.EventKind_INSTANCE_METADATA_DETACHED,
				Package:       "pkg",
				Instance:      digest,
				Who:           string(testutil.TestUser),
				When:          timestamppb.New(testutil.TestTime.Add(3 * time.Second)),
				MdKey:         "a",
				MdValue:       "2",
				MdContentType: "text/2",
				MdFingerprint: fp("a", "2"),
			},
			{
				Kind:          repopb.EventKind_INSTANCE_METADATA_DETACHED,
				Package:       "pkg",
				Instance:      digest,
				Who:           string(testutil.TestUser),
				When:          timestamppb.New(testutil.TestTime.Add(2 * time.Second)),
				MdKey:         "a",
				MdValue:       "1",
				MdContentType: "text/1",
				MdFingerprint: fp("a", "1"),
			},
			{
				Kind:          repopb.EventKind_INSTANCE_METADATA_DETACHED,
				Package:       "pkg",
				Instance:      digest,
				Who:           string(testutil.TestUser),
				When:          timestamppb.New(testutil.TestTime.Add(1 * time.Second)),
				MdKey:         "a",
				MdValue:       "0",
				MdContentType: "text/0",
				MdFingerprint: fp("a", "0"),
			},
		}))
	})

	t.Run("Listing works", func(t *testing.T) {
		setupListing := func(t *testing.T) (*fixture, *Instance) {
			t.Helper()
			f := setup(t)
			inst := f.putInst("pkg", digest, nil)

			assert.Loosely(t, AttachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
				{Key: "a", Value: []byte("0")},
				{Key: "b", Value: []byte("0")},
				{Key: "c", Value: []byte("0")},
			}), should.BeNil)

			f.tc.Add(time.Second)
			assert.Loosely(t, AttachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
				{Key: "a", Value: []byte("1")},
				{Key: "b", Value: []byte("1")},
				{Key: "c", Value: []byte("1")},
			}), should.BeNil)

			f.tc.Add(time.Second)
			assert.Loosely(t, AttachMetadata(f.ctx, inst, []*repopb.InstanceMetadata{
				{Key: "a", Value: []byte("2")},
				{Key: "b", Value: []byte("2")},
				{Key: "c", Value: []byte("2")},
			}), should.BeNil)

			return f, inst
		}

		pairs := func(md []*InstanceMetadata) []string {
			var out []string
			for _, m := range md {
				out = append(out, m.Key+":"+string(m.Value))
			}
			return out
		}

		t.Run("ListMetadata", func(t *testing.T) {
			t.Run("Some", func(t *testing.T) {
				f, inst := setupListing(t)
				md, err := ListMetadata(f.ctx, inst)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, pairs(md), should.Resemble([]string{
					"a:2", "b:2", "c:2", "a:1", "b:1", "c:1", "a:0", "b:0", "c:0",
				}))
			})
			t.Run("None", func(t *testing.T) {
				f, _ := setupListing(t)
				inst := f.putInst("another/pkg", digest, nil)
				md, err := ListMetadata(f.ctx, inst)
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, md, should.HaveLength(0))
			})
		})

		t.Run("ListMetadataWithKeys", func(t *testing.T) {
			t.Run("Some", func(t *testing.T) {
				f, inst := setupListing(t)
				md, err := ListMetadataWithKeys(f.ctx, inst, []string{"a", "c", "missing"})
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, pairs(md), should.Resemble([]string{
					"a:2", "c:2", "a:1", "c:1", "a:0", "c:0",
				}))
			})
			t.Run("None", func(t *testing.T) {
				f, inst := setupListing(t)
				md, err := ListMetadataWithKeys(f.ctx, inst, []string{"missing"})
				assert.Loosely(t, err, should.BeNil)
				assert.Loosely(t, md, should.HaveLength(0))
			})
		})
	})
}

func TestGuessPlainText(t *testing.T) {
	t.Parallel()

	assert.Loosely(t, guessPlainText([]byte("")), should.BeTrue)
	assert.Loosely(t, guessPlainText([]byte("abc")), should.BeTrue)
	assert.Loosely(t, guessPlainText([]byte(" ~\t\r\n")), should.BeTrue)
	assert.Loosely(t, guessPlainText([]byte{0x19}), should.BeFalse)
	assert.Loosely(t, guessPlainText([]byte{0x7F}), should.BeFalse)
}
