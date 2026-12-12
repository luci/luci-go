// Copyright 2018 The LUCI Authors.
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
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	compute "google.golang.org/api/compute/v1"
	"google.golang.org/api/googleapi"
	"google.golang.org/protobuf/proto"

	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/logging"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/tq"

	"go.chromium.org/luci/gce/api/tasks/v1"
	"go.chromium.org/luci/gce/appengine/backend/internal/metrics"
	"go.chromium.org/luci/gce/appengine/model"
)

var (
	// Check createVM in queues.go for the naming logic
	hostnameSuffixMatch = regexp.MustCompile(`-[0-9]+-[a-z0-9]{4}$`)
)

// setCreated sets the GCE instance as created in the datastore if it isn't
// already, atomically finalizing any zone fallback metadata and "{{.Zone}}"
// attribute templates in the same transaction.
func setCreated(c context.Context, vm *model.VM, inst *compute.Instance) error {
	t, err := time.Parse(time.RFC3339, inst.CreationTimestamp)
	if err != nil {
		return errors.Fmt("failed to parse instance creation time: %w", err)
	}
	nics := make([]model.NetworkInterface, len(inst.NetworkInterfaces))
	for i, n := range inst.NetworkInterfaces {
		if len(n.AccessConfigs) > 0 {
			// GCE currently supports at most one access config per network interface.
			nics[i].ExternalIP = n.AccessConfigs[0].NatIP
			if len(n.AccessConfigs) > 1 {
				logging.Warningf(c, "network interface %q has more than one access config", n.Name)
			}
		}
		nics[i].InternalIP = n.NetworkIP
	}
	cur := &model.VM{
		ID: vm.ID,
	}
	put := false
	err = datastore.RunInTransaction(c, func(c context.Context) error {
		put = false
		switch err := datastore.Get(c, cur); {
		case err != nil:
			return errors.Fmt("failed to fetch VM with id: %q: %w", vm.ID, err)
		case cur.Created > 0:
			return nil
		}
		finalizeVMZone(cur, vm)
		cur.Created = t.Unix()
		cur.NetworkInterfaces = nics
		cur.URL = inst.SelfLink
		if err := datastore.Put(c, cur); err != nil {
			return errors.Fmt("failed to store VM %q: %w", vm.ID, err)
		}
		put = true
		return nil
	}, nil)
	if put && err == nil {
		metrics.ReportCreationTime(c, float64(cur.Created-cur.ConfigExpanded), cur.Prefix, cur.Attributes.GetProject(), cur.Attributes.GetZone())
	}
	return err
}

// logErrors logs the errors in the given *googleapi.Error.
func logErrors(c context.Context, actionSource, hostname string, err *googleapi.Error) {
	var errMsgs []string
	for _, err := range err.Errors {
		errMsgs = append(errMsgs, err.Message)
	}
	logging.Errorf(c, "%s %q: failed with HTTP: %d, errors: %s", actionSource, hostname, err.Code, strings.Join(errMsgs, ","))
}

// isPermanentForbiddenReason reports whether every structured error item in
// gerr carries an explicit permanent IAM/API-access denial reason ("forbidden"
// or "accessNotConfigured"). Empty Errors slices or any quota/rate-limit/other
// reason return false so transient or ambiguous 403s are preserved for retry.
func isPermanentForbiddenReason(gerr *googleapi.Error) bool {
	if gerr == nil || len(gerr.Errors) == 0 {
		return false
	}
	for _, e := range gerr.Errors {
		switch e.Reason {
		case errReasonForbidden, errReasonAccessNotConfigured:
		default:
			return false
		}
	}
	return true
}

// isOrphanedForbidden reports whether GCE rejected an operation with an
// explicit permanent IAM/access-denied HTTP 403 ("forbidden" or
// "accessNotConfigured") and whether the VM's parent Config is missing
// (orphaned) or actively present (activeConfig) in Datastore. Callers must
// preserve the VM when orphaned is false so active configs, GCE rate
// limits/quotas, bare 403s, and Datastore errors are not dropped.
func isOrphanedForbidden(c context.Context, gerr *googleapi.Error, configID string) (orphaned, activeConfig bool) {
	switch {
	case gerr == nil || gerr.Code != http.StatusForbidden:
		// Only inspect HTTP 403 permission failures; other status codes retry normally.
		return false, false
	case rateLimitExceeded(gerr):
		// GCE reports API rate limits as HTTP 403; keep the VM for normal retries.
		return false, false
	case !isPermanentForbiddenReason(gerr):
		// Require explicit permanent access-denied reasons; preserve bare,
		// quota, and unknown 403s for retry.
		return false, false
	case configID == "":
		// Preserve VMs without a parent Config ID to avoid unintended deletion.
		return false, false
	}
	// Delete only when Config is definitively absent (ErrNoSuchEntity); preserve
	// the VM on active configs or transient Datastore read failures.
	switch err := datastore.Get(c, &model.Config{ID: configID}); {
	case err == nil:
		return false, true
	case errors.Is(err, datastore.ErrNoSuchEntity):
		return true, false
	default:
		return false, false
	}
}

// mutateVMForbiddenSince records (setNow=true) or clears (setNow=false)
// ForbiddenSince on vm inside a Datastore transaction guarded by vm.URL and
// vm.Created. When setNow=true and ForbiddenSince is already non-zero in
// Datastore (e.g. concurrent worker or stale dscache), it returns the stored
// timestamp without writing. gone is true if the VM entity was deleted or
// replaced.
func mutateVMForbiddenSince(c context.Context, vm *model.VM, setNow bool) (forbiddenSince int64, gone bool, err error) {
	now := clock.Now(c).Unix()
	err = datastore.RunInTransaction(c, func(c context.Context) error {
		forbiddenSince = 0
		gone = false
		cur := &model.VM{ID: vm.ID}
		switch gErr := datastore.Get(c, cur); {
		case errors.Is(gErr, datastore.ErrNoSuchEntity):
			gone = true
			return nil
		case gErr != nil:
			return errors.Fmt("failed to fetch VM %q: %w", vm.ID, gErr)
		case cur.URL != vm.URL || cur.Created != vm.Created:
			gone = true
			return nil
		}
		if setNow {
			if cur.ForbiddenSince > 0 {
				forbiddenSince = cur.ForbiddenSince
				return nil
			}
			cur.ForbiddenSince = now
		} else {
			if cur.ForbiddenSince == 0 {
				return nil
			}
			cur.ForbiddenSince = 0
		}
		if pErr := datastore.Put(c, cur); pErr != nil {
			return errors.Fmt("failed to update VM %q ForbiddenSince: %w", vm.ID, pErr)
		}
		forbiddenSince = cur.ForbiddenSince
		return nil
	}, nil)
	if err == nil && !gone {
		vm.ForbiddenSince = forbiddenSince
	}
	return forbiddenSince, gone, err
}

// handleDestroyForbidden tracks and enforces the per-VM HTTP 403 grace period
// when destroyInstance fails with a permanent 403 and missing Config. Returns
// handled=true when the caller should return retErr directly (grace expired or
// VM already deleted/replaced), or handled=false when the caller should log the
// error and retry.
func handleDestroyForbidden(c context.Context, vm *model.VM, gerr *googleapi.Error) (handled bool, retErr error) {
	orphaned, activeConfig := isOrphanedForbidden(c, gerr, vm.Config)
	if !orphaned {
		// If a deleted Config was restored while ForbiddenSince was set, clear the
		// timestamp so any future Config deletion receives a full grace period.
		if activeConfig && vm.ForbiddenSince != 0 {
			if _, _, err := mutateVMForbiddenSince(c, vm, false); err != nil {
				logging.Warningf(c, "Destroy instance %q: failed to clear ForbiddenSince: %s", vm.Hostname, err)
			}
		}
		return false, nil
	}
	forbiddenSince := vm.ForbiddenSince
	if forbiddenSince == 0 {
		var gone bool
		var err error
		forbiddenSince, gone, err = mutateVMForbiddenSince(c, vm, true)
		if err != nil {
			logging.Warningf(c, "Destroy instance %q: failed to record ForbiddenSince: %s", vm.Hostname, err)
			return false, nil
		}
		if gone {
			return true, nil
		}
	}
	const orphanGracePeriod = time.Hour
	elapsed := time.Unix(clock.Now(c).Unix(), 0).Sub(time.Unix(forbiddenSince, 0))
	if elapsed >= orphanGracePeriod {
		logging.Warningf(c, "Destroy instance %q: HTTP 403 with missing config %q persisted for %s (grace %s); deleting VM entity", vm.Hostname, vm.Config, elapsed, orphanGracePeriod)
		return true, deleteBotAsync(c, vm.ID, vm.Hostname)
	}
	logging.Warningf(c, "Destroy instance %q: HTTP 403 with missing config %q; waiting %s grace period before deleting VM entity (%s elapsed)", vm.Hostname, vm.Config, orphanGracePeriod, elapsed)
	return false, nil
}

// checkInstance fetches the GCE instance and either sets its creation details
// or deletes the VM if the instance doesn't exist.
func checkInstance(c context.Context, vm *model.VM) error {
	logging.Debugf(c, "Check created instance %q: checking instance creation", vm.Hostname)
	srv := getCompute(c).Stable.Instances
	call := srv.Get(vm.Attributes.GetProject(), vm.Attributes.GetZone(), vm.Hostname)
	inst, err := call.Context(c).Do()
	if err != nil {
		var gerr *googleapi.Error
		if errors.As(err, &gerr) {
			if gerr.Code == http.StatusNotFound {
				logging.Debugf(c, "Check created instance %q: instance not found in %q project", vm.Hostname, vm.Attributes.GetProject())
				metrics.UpdateFailures(c, gerr.Code, errReasonNotFound, vm)
				if err := deleteVM(c, vm.ID, vm.Hostname); err != nil {
					return errors.Fmt("check created instance %q: not found: %w", vm.Hostname, err)
				}
				return errors.Fmt("create instance %q: not found: %w", vm.Hostname, err)
			}
			logErrors(c, "Check created instance", vm.Hostname, gerr)
		}
		// If InsertInstance rotated to a fallback zone and reported DONE in the
		// same attempt, persist the active zone cursor before returning so the
		// next retry checks the winning zone while keeping "{{.Zone}}" intact.
		persistActiveZoneIfRotated(c, vm, vm.Attributes.GetZone(), 0)
		logging.Debugf(c, "Check created instance %q: fail to find in %q project", vm.Hostname, vm.Attributes.GetProject())
		return errors.Fmt("failed to fetch instance: %w", err)
	}
	logging.Debugf(c, "Check created instance %q: successfully created %s", vm.Hostname, inst.SelfLink)
	metrics.CreatedInstanceChecked.Add(c, 1, vm.Config, vm.Attributes.GetProject(), vm.ScalingType, vm.Attributes.GetZone(), vm.Hostname)
	metrics.UpdateZoneRotations(c, vm)
	return setCreated(c, vm, inst)
}

// createInstanceQueue is the name of the create instance task handler queue.
const createInstanceQueue = "create-instance"

// createInstance creates a GCE instance, sequentially attempting configured
// fallback zones within the same task when a hard GCP capacity stockout occurs.
func createInstance(ctx context.Context, payload proto.Message) error {
	task, ok := payload.(*tasks.CreateInstance)
	switch {
	case !ok:
		return errors.Fmt("create instance: unexpected payload %q", payload)
	case task.GetId() == "":
		return errors.New("create instance: instance ID is required")
	}
	vm := &model.VM{
		ID: task.Id,
	}
	switch err := datastore.Get(ctx, vm); {
	case errors.Is(err, datastore.ErrNoSuchEntity):
		// Skip stale queued tasks whose VM entity was deleted before
		// execution (e.g. stockout or quota errors).
		logging.Debugf(ctx, "Create instance: VM %q does not exist", task.GetId())
		return nil
	case err != nil:
		return errors.Fmt("Create instance: failed to fetch VM with id: %q: %w", task.GetId(), err)
	case vm.URL != "":
		logging.Debugf(ctx, "Create instance: instance already %s", vm.URL)
		return nil
	}
	logging.Debugf(ctx, "Create instance %q: with ID %q", vm.Hostname, vm.ID)
	op, err := insertInstanceWithFallback(ctx, vm)
	if err != nil {
		return err
	}
	if op.GetStatus() == "DONE" {
		logging.Debugf(ctx, "Create instance %q: reported as created, next step is to check it.", vm.Hostname)
		return checkInstance(ctx, vm)
	}
	// Instance creation is pending.
	logging.Debugf(ctx, "Create instance %q: instance not created yet, waiting, will check with next attempt", vm.Hostname)
	return nil
}

// destroyInstanceAsync schedules a task queue task to destroy a GCE instance.
func destroyInstanceAsync(c context.Context, vm *model.VM) error {
	t := &tq.Task{
		Payload: &tasks.DestroyInstance{
			Id:      vm.ID,
			Url:     vm.URL,
			Created: vm.Created,
		},
	}
	if err := getDispatcher(c).AddTask(c, t); err != nil {
		return errors.Fmt("failed to schedule destroy task: %w", err)
	}
	return nil
}

// destroyInstanceQueue is the name of the destroy instance task handler queue.
const destroyInstanceQueue = "destroy-instance"

// destroyInstance destroys a GCE instance.
func destroyInstance(c context.Context, payload proto.Message) error {
	task, ok := payload.(*tasks.DestroyInstance)
	switch {
	case !ok:
		return errors.Fmt("unexpected payload type %T", payload)
	case task.GetId() == "":
		return errors.New("ID is required")
	case task.GetUrl() == "":
		return errors.New("URL is required")
	}
	vm := &model.VM{
		ID: task.Id,
	}
	switch err := datastore.Get(c, vm); {
	case errors.Is(err, datastore.ErrNoSuchEntity):
		return nil
	case err != nil:
		return errors.Fmt("destroy instance: failed to fetch VM %s: %w", vm.ID, err)
	case vm.URL != task.Url:
		// Instance is already destroyed and replaced. Don't destroy the new one.
		logging.Debugf(c, "Destroy instance %q: does not exist %s", vm.Hostname, task.Url)
		return nil
	case task.GetCreated() != 0 && task.GetCreated() != vm.Created:
		// Instance was reimaged into a new lifetime since this task was scheduled.
		logging.Debugf(c, "Destroy instance %q: stale lifetime %d != %d", vm.Hostname, task.GetCreated(), vm.Created)
		return nil
	case vm.Reimaging > 0:
		// Instance is currently reimaging; let the reimage handler finish or abandon it.
		logging.Debugf(c, "Destroy instance %q: reimaging in progress", vm.Hostname)
		return nil
	}
	logging.Debugf(c, "Destroy instance %q: starting...", vm.Hostname)
	rID := uuid.NewSHA1(uuid.Nil, []byte(fmt.Sprintf("destroy-%s", vm.Hostname)))
	srv := getCompute(c).Stable.Instances
	call := srv.Delete(vm.Attributes.GetProject(), vm.Attributes.GetZone(), vm.Hostname)
	op, err := call.RequestId(rID.String()).Context(c).Do()
	metrics.DestroyInstanceUnchecked.Add(c, 1, vm.Config, vm.Attributes.GetProject(), vm.Attributes.GetZone(), vm.Hostname)
	if err != nil {
		var gerr *googleapi.Error
		if errors.As(err, &gerr) {
			switch {
			case gerr.Code == http.StatusNotFound:
				// Instance is already destroyed.
				logging.Debugf(c, "Distroy instance %q: does not exist: %s", vm.Hostname, vm.URL)
				return deleteBotAsync(c, task.Id, vm.Hostname)
			case gerr.Code == http.StatusForbidden:
				if handled, retErr := handleDestroyForbidden(c, vm, gerr); handled {
					return retErr
				}
			}
			logErrors(c, "Destroy instance", vm.Hostname, gerr)
		}
		logging.Debugf(c, "Destroy instance %q: failed to destroy %s", vm.Hostname, err)
		return errors.Fmt("destroy instance %q: %w", vm.Hostname, err)
	}
	if op.Error != nil && len(op.Error.Errors) > 0 {
		logging.Debugf(c, "Destroy instance %q: failed to destroy with %d erroros: %s", vm.Hostname, len(op.Error.Errors))
		for _, err := range op.Error.Errors {
			logging.Errorf(c, "Destroy instance %q: failed with code %s: %s", vm.Hostname, err.Code, err.Message)
		}
		return errors.Fmt("Destroy instance %q: failed to destroy", vm.Hostname)
	}
	if op.Status == "DONE" {
		logging.Debugf(c, "Destroy instance %q: done", op.TargetLink)
		return deleteBotAsync(c, task.Id, vm.Hostname)
	}
	// If a previous permanent 403 recorded ForbiddenSince and Delete now
	// succeeded asynchronously, clear ForbiddenSince so retries stay clean.
	if vm.ForbiddenSince != 0 {
		if _, _, clearErr := mutateVMForbiddenSince(c, vm, false); clearErr != nil {
			logging.Warningf(c, "Destroy instance %q: failed to clear ForbiddenSince: %s", vm.Hostname, clearErr)
		}
	}
	logging.Debugf(c, "Destroy instance %q: instance not destroyed yet, waiting, will check with next attempt.", vm.Hostname)
	// Instance destruction is pending.
	return nil
}

const auditInstancesQueue = "audit-instances"

// Number of instances to audit per run
const auditBatchSize = 100

// auditInstanceInZone attempts to enforce the vm table as the source of truth
// for any given project. It does this by deleting anything that it doesn't
// recognize.
func auditInstanceInZone(c context.Context, payload proto.Message) error {
	task, ok := payload.(*tasks.AuditProject)
	switch {
	case !ok:
		return errors.Fmt("Unexpected payload type %T", payload)
	case task.GetProject() == "":
		return errors.New("Project is required")
	case task.GetZone() == "":
		return errors.New("Zone is required")
	}
	proj := task.GetProject()
	zone := task.GetZone()
	logging.Debugf(c, "Audit instances in project %s, zone %s", proj, zone)
	// List a bunch on instances and validate with the DB
	srv := getCompute(c).Stable.Instances
	call := srv.List(proj, zone).MaxResults(auditBatchSize)
	if task.GetPageToken() != "" {
		// Add the page token if given
		call = call.PageToken(task.GetPageToken())
	}
	op, err := call.Context(c).Do()
	if err != nil {
		if gerr, ok := err.(*googleapi.Error); ok {
			logErrors(c, "Audit instance", fmt.Sprintf("%s-%s", proj, zone), gerr)
		}
		return errors.Fmt("failed to list  %s-%s: %w", proj, zone, err)
	}

	if op.Warning != nil {
		logging.Warningf(c, "Audit instance %q: %s: %s", proj, op.Warning.Code, op.Warning.Message)
	}

	// Assign job to handle the next set of instances
	defer func(c context.Context, task *tasks.AuditProject, pageToken string) {
		if pageToken != "" {
			task.PageToken = pageToken
			if err := getDispatcher(c).AddTask(c, &tq.Task{
				Payload: task,
			}); err != nil {
				logging.Errorf(c, "Audit instance %s: failed to add audit task for %s-%s", proj, proj, zone)
			}
		}
	}(c, task, op.NextPageToken)

	// Mapping from hostname to VM
	hostToVM := make(map[string]*model.VM)
	for _, inst := range op.Items {
		// Init all the hostnames. Or as gcloud calls it names. There
		// is no hostname assigned to this VM in gclouds sense. This is
		// because it has a different meaning. We mean the hostname
		// from swarmings perspective, which is gclouds sense is just
		// name. The instance struct does have a hostname field, but
		// this is empty for all the VMs
		hostToVM[inst.Name] = nil
	}

	query := datastore.NewQuery(model.VMKind)
	// Queries will contain all the queries to be made to datastore
	var queries []*datastore.Query
	for hostname := range hostToVM {
		// Eq creates a new object everytime. So collect all the unique
		// queries
		queries = append(queries, query.Eq("hostname", hostname))
	}
	// Get all the VM records corresponding to the listed instances
	for vm, err := range datastore.RunMultiQuery[*model.VM](c, queries).Results {
		if err != nil {
			logging.Errorf(c, "Audit instance: failed to query for the VMS. %v", err)
			return err
		}
		hostToVM[vm.Hostname] = vm
	}
	var countLeaks int64
	// Delete the ones we don't know of
	for hostname, vm := range hostToVM {
		if vm == nil && isLeakHuerestic(c, hostname, proj, zone) {
			countLeaks += 1
			logging.Debugf(c, "Audit instance: plugging the instance leak in %s-%s: %s", proj, zone, hostname)
			// Send a delete request for the instance
			reqID := uuid.NewSHA1(uuid.Nil, []byte(fmt.Sprintf("plug-%s", hostname)))
			del := srv.Delete(proj, zone, hostname)
			op, err := del.RequestId(reqID.String()).Context(c).Do()
			if err != nil {
				if gerr, ok := err.(*googleapi.Error); ok {
					if gerr.Code == http.StatusNotFound {
						// Instance is already destroyed.
						logging.Debugf(c, "instance does not exist: %s", hostname)
					}
					logErrors(c, "Audit instance", hostname, gerr)
				}
				logging.Errorf(c, "Audit instance: failed to plug the leak %s. %v", hostname, err)
				continue
			}
			if op.Error != nil && len(op.Error.Errors) > 0 {
				for _, e := range op.Error.Errors {
					logging.Errorf(c, "%s: %s", e.Code, e.Message)
				}
				logging.Errorf(c, "Audit instance: failed to plug the leak %s. %v", hostname, err)
				continue
			}
			if op.Status == "DONE" {
				logging.Debugf(c, "Audit instance: plugged the leak of instance: %s", op.TargetLink)
			}
		}
	}
	logging.Debugf(c, "Audit instance %s: finished!", proj)
	metrics.UpdateLeaks(c, countLeaks, proj, zone)
	return nil
}

// isLeakHuerestic determines if the given hostname is a leak from gce-provider
// using a heuristic.
func isLeakHuerestic(ctx context.Context, hostname, proj, zone string) bool {
	// If this was an instance created by gce-provider. There must be a set
	// of VM records for the prefix matching the hostname. Checking the
	// existence of these will let us determine if this was a leak
	id := hostname[:len(hostname)-5] // Remove the last 5 characters
	prefix := hostnameSuffixMatch.ReplaceAllString(hostname, "")
	q := datastore.NewQuery(model.VMKind)
	// Get all the VMs under the prefix
	q = q.Eq("prefix", prefix)
	// Update the leak var based on the VM records that we find
	leak := false
	for vm, err := range datastore.RunQuery[*model.VM](ctx, q).Results {
		if err != nil {
			logging.Errorf(ctx, "isLeakHuerestic -- [%s]Error querying DB %v", hostname, err)
			leak = false
			break
		}
		if vm.Hostname == hostname {
			logging.Debugf(ctx, "%s record exists. Not a leak", hostname)
			leak = false
			break
		}
		if vm.ID == id {
			logging.Debugf(ctx, "%s is a leaked instance replaced by %s", hostname, vm.Hostname)
			leak = true
			break
		}
		// Prefix matches but we cannot find the id that matches. Maybe the pool
		// was resized. Might be a leak unless above conditions are true for
		// other matches
		leak = true
	}
	if leak {
		logging.Debugf(ctx, "%s is probably a leak in %s and %s", hostname, proj, zone)
	} else {
		logging.Debugf(ctx, "Cannot determine if %s is a leak in %s and %s", hostname, proj, zone)
	}
	return leak
}
