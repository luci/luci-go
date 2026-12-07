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

package backend

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/data/stringset"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/gae/service/memcache"
	"go.chromium.org/luci/server/tq"
	swarmingpb "go.chromium.org/luci/swarming/proto/api_v2"

	tasks "go.chromium.org/luci/gce/api/tasks/v1"
	"go.chromium.org/luci/gce/appengine/backend/internal/metrics"
	"go.chromium.org/luci/gce/appengine/model"
)

// utcRFC3339 is the timestamp format used by Swarming.
// Similar to RFC3339 but with an implicit UTC time zone.
const utcRFC3339 = "2006-01-02T15:04:05"

// botListLimit is the maximum number of bots to list per query. It should be <= 1000.
const botListLimit = 500

// deleteStaleSwarmingBotBatchSize is set to 2 because it was found that on average the
// deleteStaleSwarmingBot function took about 300ms to run and the queues are limited at
// 500/s. This means we still have time left over in every run to process another bot.
// It is possible to try with 3 bots, But might be a little too close and these numbers
// are averages.
const deleteStaleSwarmingBotBatchSize = 2

// logGrpcError logs an error response from Swarming.
func logGrpcError(c context.Context, name string, err error) {
	logging.Errorf(c, "failure for %s: %s", name, err)
}

// setConnected sets the Swarming bot as connected in the datastore if it isn't already.
func setConnected(c context.Context, id, hostname string, at time.Time) error {
	// Check dscache in case vm.Connected is set now, to avoid a costly transaction.
	vm := &model.VM{
		ID: id,
	}
	switch err := datastore.Get(c, vm); {
	case err != nil:
		return errors.Fmt("failed to fetch VM with id: %q: %w", id, err)
	case vm.Hostname != hostname:
		return errors.Fmt("bot %q does not exist", hostname)
	case vm.Connected > 0:
		return nil
	}
	put := false
	err := datastore.RunInTransaction(c, func(c context.Context) error {
		put = false
		switch err := datastore.Get(c, vm); {
		case err != nil:
			return errors.Fmt("failed to fetch VM with id: %q: %w", id, err)
		case vm.Hostname != hostname:
			return errors.Fmt("bot %q does not exist", hostname)
		case vm.Connected > 0:
			return nil
		}
		vm.Connected = at.Unix()
		if err := datastore.Put(c, vm); err != nil {
			return errors.Fmt("failed to store VM: %w", err)
		}
		put = true
		return nil
	}, nil)
	if put && err == nil {
		metrics.ReportConnectionTime(c, float64(vm.Connected-vm.Created), vm.Prefix, vm.Attributes.GetProject(), vm.Swarming, vm.Attributes.GetZone())
		metrics.ReportBotConnectionTime(c, float64(vm.Connected-vm.ConfigExpanded), vm.Prefix, vm.Attributes.GetProject(), vm.Attributes.GetLabel()["resource_group"], vm.Swarming, vm.Attributes.GetZone())
	}
	return err
}

// minPendingForBotConnected is the minimal minutes (10 minutes) to wait for the swarming bot in the VM to connect to Swarming.
const minPendingForBotConnected = 10 * time.Minute

// botFromPreviousLifetime reports whether the Swarming bot record was last seen
// prior to the VM's current lifetime (for example, right after an in-place
// reimage before the rebooted bot reconnects).
func botFromPreviousLifetime(bot *swarmingpb.BotInfo, vm *model.VM) bool {
	seen := bot.GetLastSeenTs()
	return seen != nil && seen.AsTime().Unix() < vm.Created
}

// manageMissingBot manages a missing Swarming bot.
func manageMissingBot(c context.Context, vm *model.VM) error {
	// A bot that never connected in its current lifetime may be dead-on-arrival,
	// so always destroy and recreate the VM rather than reimaging in place.
	now := clock.Now(c).Unix()
	switch {
	// the case that the VM is drained is not handled here due to b/264921632, that some newly created VM
	// can be set to drained immidiately, but hasn't been connected to Swarming. If we destroy it here, there's
	// a small chance that the bot is up during the destroyment and pick up a test but fail it.
	case vm.Lifetime > 0 && vm.Created+vm.Lifetime < now:
		logging.Debugf(c, "deadline %d exceeded", vm.Created+vm.Lifetime)
		return destroyInstanceAsync(c, vm)
	case vm.Timeout > 0 && vm.Created+vm.Timeout < now:
		logging.Debugf(c, "timeout %d exceeded", vm.Created+vm.Timeout)
		return destroyInstanceAsync(c, vm)
	default:
		return nil
	}
}

// manageBotQueue is the name of the manage bot task handler queue.
const manageBotQueue = "manage-bot"

// manageBot2Queue is the secondary manage bot task handler queue.
const manageBot2Queue = "manage-bot-2"

// manageBot manages a Swarming bot.
func manageBot(c context.Context, payload proto.Message) error {
	task, ok := payload.(*tasks.ManageBot)
	switch {
	case !ok:
		return errors.Fmt("unexpected payload %q", payload)
	case task.GetId() == "":
		return errors.New("ID is required")
	}
	vm := &model.VM{
		ID: task.Id,
	}
	switch err := datastore.Get(c, vm); {
	case errors.Is(err, datastore.ErrNoSuchEntity):
		return nil
	case err != nil:
		return errors.Fmt("failed to fetch VM with id: %q: %w", task.GetId(), err)
	case vm.URL == "":
		logging.Debugf(c, "instance %q does not exist", vm.Hostname)
		return nil
	case vm.Reimaging > 0:
		// Poll the in-flight GCE reimage operation on each 1-minute manageBot tick.
		return reimageInstanceAsync(c, vm)
	}

	logging.Debugf(c, "fetching bot %q: %s", vm.Hostname, vm.Swarming)
	bot, err := getSwarming(c, vm.Swarming).GetBot(c, &swarmingpb.BotRequest{
		BotId: vm.Hostname,
	})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			logging.Debugf(c, "bot not found (%s)", vm.Hostname)
			return manageMissingBot(c, vm)
		}
		logGrpcError(c, vm.Hostname, err)
		return errors.Fmt("failed to fetch bot: %w", err)
	}
	// After an in-place reimage, Swarming still returns the previous lifetime's
	// BotInfo until the rebooted bot reconnects; treat it as not yet connected.
	if botFromPreviousLifetime(bot, vm) {
		logging.Debugf(c, "bot %q last seen in previous lifetime", vm.Hostname)
		return manageMissingBot(c, vm)
	}
	if isDestroyable(c, bot, vm) {
		return recycleInstanceAsync(c, vm)
	}
	return nil
}

// inspectSwarmingAsync collects all the swarming servers and schedules a task for each of them
func inspectSwarmingAsync(c context.Context) error {
	// Collect all the swarming instances
	swarmings := stringset.New(10)
	qC := datastore.NewQuery("Config")
	for cfg, err := range datastore.RunQuery[*model.Config](c, qC).Results {
		if err != nil {
			return errors.Fmt("inspectSwarmingAsync: Failed to query configs: %w", err)
		}
		swarmings.Add(cfg.Config.Swarming)
	}
	// Schedule inspectSwarmingTasks
	var errs []error
	swarmings.Iter(func(sw string) bool {
		if err := getDispatcher(c).AddTask(c, &tq.Task{
			Payload: &tasks.InspectSwarming{
				Swarming: sw,
			},
		}); err != nil {
			errs = append(errs, err)
		}
		return true
	})
	if len(errs) > 0 {
		return errors.Fmt("inspectSwarmingAsync: failed to schedule task: %w", errors.NewMultiError(errs...).AsError())
	}
	return nil
}

// inspectSwarmingQueue is the name of the inspect swarming task queue
const inspectSwarmingQueue = "inspect-swarming"

// inspectSwarming is the task queue handler for inspect swarming queue
func inspectSwarming(c context.Context, payload proto.Message) error {
	task, ok := payload.(*tasks.InspectSwarming)
	switch {
	case !ok:
		return errors.Fmt("InspectSwarming: unexpected payload %q", payload)
	case task.GetSwarming() == "":
		return errors.New("InspectSwarming: swarming is required")
	}
	listRPCResp, err := getSwarming(c, task.GetSwarming()).ListBots(c, &swarmingpb.BotsRequest{
		Limit:  botListLimit,
		Cursor: task.Cursor,
	})
	if err != nil {
		return errors.Fmt("InspectSwarming: failed to List instances from swarming: %w", err)
	}
	// Schedule the new task with the new cursor
	if listRPCResp.Cursor != "" {
		task.Cursor = listRPCResp.Cursor
		if err := getDispatcher(c).AddTask(c, &tq.Task{Payload: task}); err != nil {
			// Log error and process the bots
			logging.Errorf(c, "InspectSwarming: failed to schedule inspect swarming task. %v", err)
		}
	}
	batchPayload := &tasks.DeleteStaleSwarmingBots{}
	var subtaskErrs []error
	for _, bot := range listRPCResp.Items {
		qV := datastore.NewQuery("VM").Eq("hostname", bot.BotId)
		for vm, err := range datastore.RunQuery[*model.VM](c, qV).Results {
			if err != nil {
				logging.Debugf(c, "bot %s query error: %s", bot.BotId, err)
				continue
			}
			if vm.Swarming != task.GetSwarming() {
				logging.Warningf(c, "InspectSwarming: skipping VM %s (%s) belonging to swarming %q (inspecting %q)", vm.ID, vm.Hostname, vm.Swarming, task.GetSwarming())
				continue
			}
			// Skip VMs currently reimaging or whose Swarming bot record still
			// reflects a previous lifetime; manageBot handles their timeouts.
			if vm.Reimaging > 0 || botFromPreviousLifetime(bot, vm) {
				continue
			}
			if isDestroyable(c, bot, vm) {
				if err := recycleInstanceAsync(c, vm); err != nil {
					subtaskErrs = append(subtaskErrs, err)
				}
			} else {
				batchPayload.Bots = append(batchPayload.Bots, &tasks.DeleteStaleSwarmingBot{
					Id:          vm.ID,
					FirstSeenTs: bot.FirstSeenTs.AsTime().UTC().Format(utcRFC3339),
					Created:     vm.Created,
				})
				if len(batchPayload.GetBots()) == deleteStaleSwarmingBotBatchSize {
					// Schedule a task to check and delete the bot if needed
					if err := getDispatcher(c).AddTask(c, &tq.Task{
						Payload: batchPayload,
					}); err != nil {
						subtaskErrs = append(subtaskErrs, err)
					}
					batchPayload = &tasks.DeleteStaleSwarmingBots{}
				}
			}
		}
	}
	if len(batchPayload.GetBots()) > 0 {
		// Schedule a task to check and delete the bot if needed
		if err := getDispatcher(c).AddTask(c, &tq.Task{
			Payload: batchPayload,
		}); err != nil {
			subtaskErrs = append(subtaskErrs, err)
		}
	}
	if len(subtaskErrs) > 0 {
		return errors.Fmt("InspectSwarming: failed to schedule sub task(s): %w", errors.NewMultiError(subtaskErrs...).AsError())
	}
	return nil
}

// terminateBotAsync schedules a task queue task to terminate a Swarming bot.
func terminateBotAsync(c context.Context, vm *model.VM) error {
	t := &tq.Task{
		Payload: &tasks.TerminateBot{
			Id:       vm.ID,
			Hostname: vm.Hostname,
			Created:  vm.Created,
		},
	}
	if err := getDispatcher(c).AddTask(c, t); err != nil {
		return errors.Fmt("failed to schedule terminate task: %w", err)
	}
	return nil
}

// terminateBotQueue is the name of the terminate bot task handler queue.
const terminateBotQueue = "terminate-bot"

// terminateBot terminates an existing Swarming bot.
func terminateBot(c context.Context, payload proto.Message) error {
	task, ok := payload.(*tasks.TerminateBot)
	switch {
	case !ok:
		return errors.Fmt("unexpected payload %q", payload)
	case task.GetId() == "":
		return errors.New("ID is required")
	case task.GetHostname() == "":
		return errors.New("hostname is required")
	}
	vm := &model.VM{
		ID: task.Id,
	}
	switch err := datastore.Get(c, vm); {
	case errors.Is(err, datastore.ErrNoSuchEntity):
		return nil
	case err != nil:
		return errors.Fmt("failed to fetch VM with id: %q: %w", task.GetId(), err)
	case vm.Hostname != task.Hostname:
		// Instance is already destroyed and replaced. Don't terminate the new bot.
		logging.Debugf(c, "Terminate bot %q: vm does not exist. Skipping...", task.Hostname)
		return nil
	case vm.Reimaging > 0:
		// Instance is reimaging in place; do not send a late terminate.
		logging.Debugf(c, "Terminate bot %q: VM is reimaging. Skipping...", task.Hostname)
		return nil
	case task.GetCreated() != 0 && vm.Created != task.GetCreated():
		// Instance started a new lifetime (e.g. reimaged in place). Don't terminate the new lifetime's bot.
		logging.Debugf(c, "Terminate bot %q: stale lifetime (%d != %d). Skipping...", task.Hostname, task.GetCreated(), vm.Created)
		return nil
	}
	// 1 terminate task should normally suffice to terminate a bot, but in case
	// users or bugs interfere, resend terminate task after 1 hour. Include
	// vm.Created in the key so a new lifetime after an in-place reimage is not
	// suppressed by the previous lifetime's 1-hour entry.
	mi := memcache.NewItem(c, fmt.Sprintf("terminate-%s/%s/%d", vm.Swarming, vm.Hostname, vm.Created))
	if err := memcache.Get(c, mi); err == nil {
		logging.Debugf(c, "Terminate bot %q: already has a terminate task from us", task.Hostname)
		return nil
	}
	logging.Debugf(c, "Terminate bot %q: target swarming %q", vm.Hostname, vm.Swarming)
	_, err := getSwarming(c, vm.Swarming).TerminateBot(c, &swarmingpb.TerminateRequest{
		BotId:  vm.Hostname,
		Reason: "GCE Provider",
	})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			// Bot is already deleted.
			logging.Debugf(c, "Terminate bot %q: bot not found in swarming. We are good to skip...", vm.Hostname)
			return nil
		}
		logGrpcError(c, vm.Hostname, err)
		return errors.Fmt("terminate bot %q: %w", vm.Hostname, err)
	}
	if err := memcache.Set(c, mi.SetExpiration(time.Hour)); err != nil {
		logging.Warningf(c, "Terminate bot %q: failed to record task in memcache: %s", vm.Hostname, err)
	}
	return nil
}

// deleteBotAsync schedules a task queue task to delete a Swarming bot.
func deleteBotAsync(c context.Context, id, hostname string) error {
	t := &tq.Task{
		Payload: &tasks.DeleteBot{
			Id:       id,
			Hostname: hostname,
		},
	}
	if err := getDispatcher(c).AddTask(c, t); err != nil {
		return errors.Fmt("Destroy instance %q: failed to schedule delete bot task.: %w", hostname, err)
	}
	logging.Debugf(c, "Destroy instance %q: scheduled task to delete bot.", hostname)
	return nil
}

// deleteBotQueue is the name of the delete bot task handler queue.
const deleteBotQueue = "delete-bot"

// deleteBot deletes an existing Swarming bot.
func deleteBot(c context.Context, payload proto.Message) error {
	task, ok := payload.(*tasks.DeleteBot)
	switch {
	case !ok:
		return errors.Fmt("delete bot: unexpected payload %q", payload)
	case task.GetId() == "":
		return errors.New("delete bot:ID is required")
	case task.GetHostname() == "":
		return errors.New("delete bot: hostname is required")
	}
	vm := &model.VM{
		ID: task.Id,
	}
	switch err := datastore.Get(c, vm); {
	case errors.Is(err, datastore.ErrNoSuchEntity):
		return nil
	case err != nil:
		return errors.Fmt("delete bot: failed to fetch VM with id: %q: %w", task.GetId(), err)
	case vm.Hostname != task.Hostname:
		// Instance is already destroyed and replaced. Don't delete the new bot.
		logging.Debugf(c, "Delete bot %q: vm does not exist (replaced by %q). Skipping...", task.Hostname, vm.Hostname)
		return nil
	}
	logging.Debugf(c, "Delete bot %q: on swarming %s.", vm.Hostname, vm.Swarming)
	_, err := getSwarming(c, vm.Swarming).DeleteBot(c, &swarmingpb.BotRequest{
		BotId: vm.Hostname,
	})
	if err != nil {
		if status.Code(err) == codes.NotFound {
			// Bot is already deleted.
			logging.Debugf(c, "Delete bot %q: not found in swarming %s.", vm.Hostname, vm.Swarming)
			return deleteVM(c, task.Id, vm.Hostname)
		}
		logGrpcError(c, vm.Hostname, err)
		return errors.Fmt("failed to delete bot: %w", err)
	}
	logging.Debugf(c, "Delete bot %q: done!", vm.Hostname)
	return deleteVM(c, task.Id, vm.Hostname)
}

// deleteVM deletes the given VM from the datastore if it exists.
func deleteVM(c context.Context, id, hostname string) error {
	vm := &model.VM{
		ID: id,
	}
	logging.Debugf(c, "Delete VM record %q: starting...", hostname)
	return datastore.RunInTransaction(c, func(c context.Context) error {
		switch err := datastore.Get(c, vm); {
		case errors.Is(err, datastore.ErrNoSuchEntity):
			return nil
		case err != nil:
			return errors.Fmt("delete VM %q: failed to fetch VM with id: %q: %w", hostname, id, err)
		case vm.Hostname != hostname:
			logging.Debugf(c, "Delete VM %q: not found.", hostname)
			return nil
		}
		logging.Debugf(c, "Delete VM %q: VM found and ready to delete.", hostname)
		if err := datastore.Delete(c, vm); err != nil {
			return errors.Fmt("failed to delete VM: %w", err)
		}
		logging.Debugf(c, "Deleted VM %q: done!", hostname)
		return nil
	}, nil)
}

// deleteStaleSwarmingBotsQueue is the name of the queue that deletes stale swarming bots in batches
const deleteStaleSwarmingBotsQueue = "delete-stale-swarming-bots"

// deleteStaleSwarmingBots2Queue is the secondary queue that deletes stale swarming bots in batches
const deleteStaleSwarmingBots2Queue = "delete-stale-swarming-bots-2"

func deleteStaleSwarmingBots(c context.Context, payload proto.Message) error {
	task, ok := payload.(*tasks.DeleteStaleSwarmingBots)
	switch {
	case !ok:
		return errors.Fmt("deleteStaleSwarmingBots: unexpected payload %q", payload)
	case task.GetBots() == nil:
		return errors.New("deleteStaleSwarmingBots: No Bots to process")
	}
	var errs []error
	for _, dssb := range task.GetBots() {
		if err := deleteStaleSwarmingBot(c, dssb); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.NewMultiError(errs...).AsError()
	}
	return nil
}

// deleteStaleSwarmingBot manages the existing swarming bot
func deleteStaleSwarmingBot(c context.Context, task *tasks.DeleteStaleSwarmingBot) error {
	switch {
	case task == nil:
		return errors.New("deleteStaleSwarmingBot: Bad input?")
	case task.GetId() == "":
		return errors.New("deleteStaleSwarmingBot: Missing bot id")
	case task.GetFirstSeenTs() == "":
		return errors.New("deleteStaleSwarmingBot: Missing timestamp")
	}
	vm := &model.VM{
		ID: task.GetId(),
	}
	switch err := datastore.Get(c, vm); {
	case errors.Is(err, datastore.ErrNoSuchEntity):
		return nil
	case err != nil:
		return errors.Fmt("deleteStaleSwarmingBot: failed to fetch VM %s: %w", task.GetId(), err)
	case vm.URL == "":
		logging.Debugf(c, "deleteStaleSwarmingBot: instance %q does not exist", vm.Hostname)
		return nil
	case vm.Reimaging > 0:
		// Skip VMs currently reimaging in place until the GCE update completes.
		logging.Debugf(c, "deleteStaleSwarmingBot: instance %q is reimaging", vm.Hostname)
		return nil
	case task.GetCreated() != 0 && vm.Created != task.GetCreated():
		// Skip tasks scheduled during a prior lifetime before an in-place reimage completed.
		logging.Debugf(c, "deleteStaleSwarmingBot: instance %q started new lifetime (%d != %d)", vm.Hostname, task.GetCreated(), vm.Created)
		return nil
	}
	// bot_terminate occurs when the bot starts the termination task and is normally followed
	// by task_completed and bot_shutdown. Responses also include the full set of dimensions
	// when the event was recorded. Limit response size by fetching only recent events, and only
	// the type of each.
	// A VM may be recreated multiple times with the same name, so it is important to only
	// query swarming for events since the current VM's creation.
	events, err := getSwarming(c, vm.Swarming).ListBotEvents(c, &swarmingpb.BotEventsRequest{
		BotId: vm.Hostname,
		Limit: 5,
		Start: timestamppb.New(time.Unix(vm.Created, 0)),
	})
	if err != nil {
		logGrpcError(c, vm.Hostname, err)
		return errors.Fmt("deleteStaleSwarmingBot: failed to fetch bot events for %s: %w", vm.Hostname, err)
	}
	for _, e := range events.Items {
		if e.EventType == "bot_terminate" {
			logging.Debugf(c, "deleteStaleSwarmingBot: bot terminated (%s)", vm.Hostname)
			return recycleInstanceAsync(c, vm)
		}
	}
	now := clock.Now(c)
	switch {
	case vm.Lifetime > 0 && vm.Created+vm.Lifetime < now.Unix():
		logging.Debugf(c, "deleteStaleSwarmingBot: %s deadline %d exceeded", vm.ID, vm.Created+vm.Lifetime)
		return terminateBotAsync(c, vm)
	case vm.Drained:
		logging.Debugf(c, "deleteStaleSwarmingBot: VM %s drained", vm.ID)
		return terminateBotAsync(c, vm)
	}
	// This value of vm.Connected may be several seconds old, because the VM was fetched
	// prior to sending an RPC to Swarming. Still, check it here to save a costly operation
	// in setConnected, since DeleteStaleSwarmingBot may be called thousands of times per minute.
	if vm.Connected == 0 {
		t, err := time.Parse(utcRFC3339, task.GetFirstSeenTs())
		if err != nil {
			return errors.Fmt("deleteStaleSwarmingBot: %s failed to parse bot connection time: %w", vm.ID, err)
		}
		// Swarming preserves FirstSeenTs across in-place reimages of the same
		// BotId, so clamp connection timestamps from prior lifetimes.
		if t.Unix() < vm.Created {
			t = now
		}
		if err := setConnected(c, vm.ID, vm.Hostname, t); err != nil {
			return errors.Fmt("deleteStaleSwarmingBot: %s failed to set connected time: %w", vm.ID, err)
		}
	}
	return nil
}

// isDestroyable returns true if the given instance can be destroyed.
// A given instance can be destroyed if
//  1. Bot is dead and has a termination_task_id
//  2. Bot is dead and was last seen more than vm.Timeout time ago
//
// An exception to the above logic is on VM first boot. The VM gets at
// least 10 minute timeout (irrespective of the vm config timeout)
func isDestroyable(ctx context.Context, bot *swarmingpb.BotInfo, vm *model.VM) bool {
	now := clock.Now(ctx)
	// botIsDeeeead represents that the bot is in dead state and was last seen more than `vm.Timeout` seconds ago
	botIsDeeeead := bot.IsDead && now.Sub(bot.LastSeenTs.AsTime()) > time.Duration(vm.Timeout*int64(time.Second))
	// botIsTerminated is set if it has been terminated in swarming
	botIsTerminated := bot.IsDead && bot.GetTerminationTaskId() != ""
	if botIsDeeeead || bot.Deleted || botIsTerminated {
		// If the bot is dead or deleted, schedule a task to destroy the instance
		logging.Debugf(ctx, "isDestroyable: bot %s is_dead[%v] deleted[%v] terminated[%v]  time since last_seen[%s] timeout[%v]. Destroying instance", bot.BotId, bot.IsDead, bot.Deleted, bot.TerminationTaskId, now.Sub(bot.LastSeenTs.AsTime()).String(), vm.Timeout)
		// A bot may be returned as deleted or dead if a bot with the same ID was previously connected to Swarming, but this new VM's bot hasn't connected yet
		if now.Sub(time.Unix(vm.Created, 0)) <= minPendingForBotConnected {
			logging.Debugf(ctx, "isDestroyable: bot %s is newly created, wait for %.0f minutes at least to destroy", vm.Hostname, minPendingForBotConnected.Minutes())
			return false
		}
		return true
	}
	return false
}
