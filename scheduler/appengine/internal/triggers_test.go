// Copyright 2019 The LUCI Authors.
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

package internal

import (
	"testing"

	"google.golang.org/protobuf/types/known/structpb"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"

	"go.chromium.org/luci/scheduler/api/scheduler/v1"
)

func TestToPublicTriggers(t *testing.T) {
	t.Parallel()

	gitiles := &scheduler.GitilesTrigger{}

	input := &Trigger{
		Id:    "id",
		Title: "deadbeef",
		Url:   "https://example.com",
		Payload: &Trigger_Gitiles{
			Gitiles: gitiles,
		},
	}
	expected := &scheduler.Trigger{
		Id:    "id",
		Title: "deadbeef",
		Url:   "https://example.com",
		Payload: &scheduler.Trigger_Gitiles{
			Gitiles: gitiles,
		},
	}
	actual := ToPublicTrigger(input)
	assert.Loosely(t, actual, should.Match(expected))
}

func TestIsTrivialTrigger(t *testing.T) {
	t.Parallel()

	bb := func(b *scheduler.BuildbucketTrigger) *Trigger {
		return &Trigger{Payload: &Trigger_Buildbucket{Buildbucket: b}}
	}
	props, err := structpb.NewStruct(map[string]any{"k": "v"})
	if err != nil {
		t.Fatal(err)
	}

	t.Run("no payload", func(t *testing.T) {
		assert.Loosely(t, IsTrivialTrigger(&Trigger{}), should.BeTrue)
	})
	t.Run("noop and webui", func(t *testing.T) {
		assert.Loosely(t, IsTrivialTrigger(&Trigger{Payload: &Trigger_Noop{Noop: &scheduler.NoopTrigger{}}}), should.BeTrue)
		assert.Loosely(t, IsTrivialTrigger(&Trigger{Payload: &Trigger_Webui{Webui: &scheduler.WebUITrigger{}}}), should.BeTrue)
	})
	t.Run("cron and gitiles", func(t *testing.T) {
		assert.Loosely(t, IsTrivialTrigger(&Trigger{Payload: &Trigger_Cron{Cron: &scheduler.CronTrigger{}}}), should.BeFalse)
		assert.Loosely(t, IsTrivialTrigger(&Trigger{Payload: &Trigger_Gitiles{Gitiles: &scheduler.GitilesTrigger{}}}), should.BeFalse)
	})
	t.Run("empty buildbucket", func(t *testing.T) {
		assert.Loosely(t, IsTrivialTrigger(bb(&scheduler.BuildbucketTrigger{})), should.BeTrue)
	})
	t.Run("buildbucket with allowed tags", func(t *testing.T) {
		trigger := bb(&scheduler.BuildbucketTrigger{Tags: []string{"user_agent:agent"}})
		assert.Loosely(t, IsTrivialTrigger(trigger), should.BeTrue)
		// Must not mutate the input.
		assert.Loosely(t, trigger.GetBuildbucket().Tags, should.Match([]string{"user_agent:agent"}))
	})
	t.Run("buildbucket with other tags", func(t *testing.T) {
		assert.Loosely(t, IsTrivialTrigger(bb(&scheduler.BuildbucketTrigger{
			Tags: []string{"user_agent:agent", "a:b"},
		})), should.BeFalse)
	})
	t.Run("buildbucket with malformed tag", func(t *testing.T) {
		assert.Loosely(t, IsTrivialTrigger(bb(&scheduler.BuildbucketTrigger{
			Tags: []string{"user_agent"},
		})), should.BeFalse)
		assert.Loosely(t, IsTrivialTrigger(bb(&scheduler.BuildbucketTrigger{
			Tags: []string{"user_agentx"},
		})), should.BeFalse)
	})
	t.Run("buildbucket with empty key tag", func(t *testing.T) {
		assert.Loosely(t, IsTrivialTrigger(bb(&scheduler.BuildbucketTrigger{
			Tags: []string{":value"},
		})), should.BeFalse)
	})
	t.Run("buildbucket with differently cased key", func(t *testing.T) {
		assert.Loosely(t, IsTrivialTrigger(bb(&scheduler.BuildbucketTrigger{
			Tags: []string{"User_Agent:agent"},
		})), should.BeFalse)
	})
	t.Run("buildbucket with properties", func(t *testing.T) {
		assert.Loosely(t, IsTrivialTrigger(bb(&scheduler.BuildbucketTrigger{Properties: props})), should.BeFalse)
	})
	t.Run("buildbucket with properties and allowed tags", func(t *testing.T) {
		assert.Loosely(t, IsTrivialTrigger(bb(&scheduler.BuildbucketTrigger{
			Properties: props,
			Tags:       []string{"user_agent:agent"},
		})), should.BeFalse)
	})
}
