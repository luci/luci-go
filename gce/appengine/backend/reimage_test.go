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

package backend

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	compute "google.golang.org/api/compute/v1"
	"google.golang.org/protobuf/proto"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/common/tsmon"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/tq"
	"go.chromium.org/luci/server/tq/tqtesting"

	config "go.chromium.org/luci/gce/api/config/v1"
	tasks "go.chromium.org/luci/gce/api/tasks/v1"
	"go.chromium.org/luci/gce/appengine/model"
)

func baseReimageTestConfig() *model.Config {
	return &model.Config{
		ID: "cfg-1",
		Config: &config.Config{
			Prefix:          "chrome-jammy",
			Swarming:        "https://chromium-swarm-dev.appspot.com",
			CurrentAmount:   2,
			RecycleStrategy: config.RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
			Attributes: &config.VM{
				Project:       "proj-1",
				Zone:          "us-central1-c",
				FallbackZones: []string{"us-central1-a"},
				MachineType:   "zones/{{.Zone}}/machineTypes/e2-standard-4",
				Disk: []*config.Disk{
					{
						Image: "projects/img-proj/global/images/jammy-v2",
						Size:  100,
						Type:  "zones/{{.Zone}}/diskTypes/pd-ssd",
					},
				},
				Label: map[string]string{"resource_group": "chrome"},
			},
		},
	}
}

func baseReimageTestVM() *model.VM {
	attrs := &config.VM{
		Project:       "proj-1",
		Zone:          "us-central1-c",
		FallbackZones: []string{"us-central1-a"},
		MachineType:   "zones/{{.Zone}}/machineTypes/e2-standard-4",
		Disk: []*config.Disk{
			{
				Image: "projects/img-proj/global/images/jammy-v1",
				Size:  100,
				Type:  "zones/{{.Zone}}/diskTypes/pd-ssd",
			},
		},
		Label: map[string]string{"resource_group": "chrome"},
	}
	attrs.SetZone("us-central1-a")
	return &model.VM{
		ID:         "chrome-jammy-0",
		Index:      0,
		Config:     "cfg-1",
		Prefix:     "chrome-jammy",
		Hostname:   "chrome-jammy-0-abcd",
		Swarming:   "https://chromium-swarm-dev.appspot.com",
		URL:        "https://www.googleapis.com/compute/v1/projects/proj-1/zones/us-central1-a/instances/chrome-jammy-0-abcd",
		Created:    1000,
		Connected:  1010,
		Attributes: *attrs,
	}
}

func reimageTaskForVM(vm *model.VM) *tasks.ReimageInstance {
	return &tasks.ReimageInstance{
		Id:      vm.ID,
		Url:     vm.URL,
		Created: vm.Created,
	}
}

func reimageMetricCount(c context.Context, status, reason string) int64 {
	for _, cell := range tsmon.Store(c).GetAll(c) {
		if cell.MetricInfo.Name == "gce/instances/reimages" &&
			len(cell.CellData.FieldVals) == 5 &&
			cell.CellData.FieldVals[3] == status &&
			cell.CellData.FieldVals[4] == reason {
			return cell.CellData.Value.(int64)
		}
	}
	return 0
}

func TestRecycleInstanceDecision(t *testing.T) {
	t.Parallel()

	t.Run("recycleInstanceAsync", func(t *testing.T) {
		setup := func(t *testing.T) (context.Context, *tqtesting.Scheduler, *model.Config, *model.VM) {
			t.Helper()
			dsp := &tq.Dispatcher{}
			registerTasks(dsp)
			c, _ := tsmon.WithDummyInMemory(memory.Use(t.Context()))
			c, sched := tq.TestingContext(c, dsp)
			c = withDispatcher(c, dsp)

			cfg := baseReimageTestConfig()
			vm := baseReimageTestVM()
			return c, sched, cfg, vm
		}

		t.Run("compatible image uprev in fallback zone schedules ReimageInstance", func(t *testing.T) {
			c, sched, cfg, vm := setup(t)
			assert.Loosely(t, datastore.Put(c, cfg, vm), should.BeNil)
			assert.Loosely(t, recycleInstanceAsync(c, vm), should.BeNil)
			assert.Loosely(t, sched.Tasks(), should.HaveLength(1))
			assert.Loosely(t, sched.Tasks().Payloads()[0], should.Match(&tasks.ReimageInstance{
				Id:      vm.ID,
				Url:     vm.URL,
				Created: vm.Created,
			}))

			gotCfg, gotTarget, reason, err := reimageConfig(c, vm)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, reason, should.BeEmpty)
			assert.Loosely(t, gotCfg, should.NotBeNil)
			assert.Loosely(t, gotTarget.GetZone(), should.Equal("us-central1-a"))
			assert.Loosely(t, gotTarget.GetMachineType(), should.Equal("zones/us-central1-a/machineTypes/e2-standard-4"))
			assert.Loosely(t, gotTarget.GetDisk()[0].GetImage(), should.Equal("projects/img-proj/global/images/jammy-v2"))
			assert.Loosely(t, gotTarget.GetDisk()[0].GetType(), should.Equal("zones/us-central1-a/diskTypes/pd-ssd"))
		})

		t.Run("delete and recreate strategy destroys without skipped metric", func(t *testing.T) {
			c, sched, cfg, vm := setup(t)
			cfg.Config.RecycleStrategy = config.RecycleStrategy_RECYCLE_STRATEGY_DELETE_AND_RECREATE
			assert.Loosely(t, datastore.Put(c, cfg, vm), should.BeNil)
			assert.Loosely(t, recycleInstanceAsync(c, vm), should.BeNil)
			assert.Loosely(t, sched.Tasks(), should.HaveLength(1))
			assert.Loosely(t, sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
			assert.Loosely(t, reimageMetricCount(c, "skipped", "drained"), should.Equal(int64(0)))
		})

		t.Run("deleted config destroys without skipped metric", func(t *testing.T) {
			c, sched, _, vm := setup(t)
			assert.Loosely(t, datastore.Put(c, vm), should.BeNil)
			assert.Loosely(t, recycleInstanceAsync(c, vm), should.BeNil)
			assert.Loosely(t, sched.Tasks(), should.HaveLength(1))
			assert.Loosely(t, sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
		})

		t.Run("drained or scaled-down VM destroys with drained metric", func(t *testing.T) {
			c, sched, cfg, vm := setup(t)
			cfg.Config.CurrentAmount = 0
			assert.Loosely(t, datastore.Put(c, cfg, vm), should.BeNil)
			assert.Loosely(t, recycleInstanceAsync(c, vm), should.BeNil)
			assert.Loosely(t, sched.Tasks(), should.HaveLength(1))
			assert.Loosely(t, sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
			assert.Loosely(t, reimageMetricCount(c, "skipped", "drained"), should.Equal(int64(1)))
		})

		t.Run("swarming server changed destroys with swarming_changed metric", func(t *testing.T) {
			c, sched, cfg, vm := setup(t)
			cfg.Config.Swarming = "https://other-swarm.appspot.com"
			assert.Loosely(t, datastore.Put(c, cfg, vm), should.BeNil)
			assert.Loosely(t, recycleInstanceAsync(c, vm), should.BeNil)
			assert.Loosely(t, sched.Tasks(), should.HaveLength(1))
			assert.Loosely(t, sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
			assert.Loosely(t, reimageMetricCount(c, "skipped", "swarming_changed"), should.Equal(int64(1)))
		})

		t.Run("active fallback zone removed destroys with zone_changed metric", func(t *testing.T) {
			c, sched, cfg, vm := setup(t)
			cfg.Config.Attributes.FallbackZones = []string{"us-central1-b"}
			assert.Loosely(t, datastore.Put(c, cfg, vm), should.BeNil)
			assert.Loosely(t, recycleInstanceAsync(c, vm), should.BeNil)
			assert.Loosely(t, sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
			assert.Loosely(t, reimageMetricCount(c, "skipped", "zone_changed"), should.Equal(int64(1)))
		})

		t.Run("disk size changed destroys with disks_changed metric", func(t *testing.T) {
			c, sched, cfg, vm := setup(t)
			cfg.Config.Attributes.Disk[0].Size = 200
			assert.Loosely(t, datastore.Put(c, cfg, vm), should.BeNil)
			assert.Loosely(t, recycleInstanceAsync(c, vm), should.BeNil)
			assert.Loosely(t, sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
			assert.Loosely(t, reimageMetricCount(c, "skipped", "disks_changed"), should.Equal(int64(1)))
		})

		t.Run("machine type changed destroys with machine_type_changed metric", func(t *testing.T) {
			c, sched, cfg, vm := setup(t)
			cfg.Config.Attributes.MachineType = "zones/{{.Zone}}/machineTypes/e2-standard-8"
			assert.Loosely(t, datastore.Put(c, cfg, vm), should.BeNil)
			assert.Loosely(t, recycleInstanceAsync(c, vm), should.BeNil)
			assert.Loosely(t, sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
			assert.Loosely(t, reimageMetricCount(c, "skipped", "machine_type_changed"), should.Equal(int64(1)))
		})

		t.Run("metadata changed destroys with attributes_changed metric", func(t *testing.T) {
			c, sched, cfg, vm := setup(t)
			cloned := proto.Clone(cfg.Config.Attributes).(*config.VM)
			cloned.Tag = []string{"new-tag"}
			cfg.Config.Attributes = cloned
			assert.Loosely(t, datastore.Put(c, cfg, vm), should.BeNil)
			assert.Loosely(t, recycleInstanceAsync(c, vm), should.BeNil)
			assert.Loosely(t, sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
			assert.Loosely(t, reimageMetricCount(c, "skipped", "attributes_changed"), should.Equal(int64(1)))
		})
	})

	t.Run("reimageInstance invalid payloads", func(t *testing.T) {
		c := memory.Use(t.Context())
		assert.Loosely(t, reimageInstance(c, nil), should.ErrLike("unexpected payload"))
		assert.Loosely(t, reimageInstance(c, &tasks.ReimageInstance{}), should.ErrLike("ID is required"))
		assert.Loosely(t, reimageInstance(c, &tasks.ReimageInstance{Id: "id"}), should.ErrLike("URL is required"))
	})
}

type funcRoundTripper func(*http.Request) (*http.Response, error)

func (f funcRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestSendReimage(t *testing.T) {
	t.Parallel()

	type sendReimageFixture struct {
		c             context.Context
		tc            testclock.TestClock
		sched         *tqtesting.Scheduler
		now           time.Time
		cfg           *model.Config
		vm            *model.VM
		gotUpdateReq  *http.Request
		gotUpdateInst compute.Instance
		putCalls      int
		decodeErr     error
		getStatus     int
		getReason     string
		updateStatus  int
		updateReason  string
		updateOp      *compute.Operation
		fetchedDisks  []*compute.AttachedDisk
	}

	setup := func(t *testing.T) *sendReimageFixture {
		t.Helper()
		dsp := &tq.Dispatcher{}
		registerTasks(dsp)

		now := time.Date(2026, 11, 4, 1, 0, 0, 0, time.UTC)
		c, tc := testclock.UseTime(memory.Use(t.Context()), now)
		c, _ = tsmon.WithDummyInMemory(c)
		c, sched := tq.TestingContext(c, dsp)

		f := &sendReimageFixture{
			tc:           tc,
			sched:        sched,
			now:          now,
			getStatus:    http.StatusOK,
			getReason:    "errReason",
			updateStatus: http.StatusOK,
			updateReason: "errReason",
			updateOp:     &compute.Operation{Name: "op-reimage-1", Status: "RUNNING"},
			fetchedDisks: []*compute.AttachedDisk{
				{
					AutoDelete: true,
					Boot:       true,
					DeviceName: "persistent-disk-0",
					Interface:  "SCSI",
					Mode:       "READ_WRITE",
					Type:       "PERSISTENT",
					Source:     "projects/proj-1/zones/us-central1-a/disks/chrome-jammy-0-abcd",
				},
			},
		}

		rt := funcRoundTripper(func(req *http.Request) (*http.Response, error) {
			switch req.Method {
			case http.MethodGet:
				if f.getStatus != http.StatusOK {
					return gceErrorHTTPResponse(f.getStatus, f.getReason, "get failed"), nil
				}
				return jsonHTTPResponse(http.StatusOK, &compute.Instance{
					Name:             "chrome-jammy-0-abcd",
					Fingerprint:      "inst-fp-1",
					LabelFingerprint: "lbl-fp-1",
					Disks:            f.fetchedDisks,
				}), nil
			case http.MethodPut:
				f.putCalls++
				f.gotUpdateReq = req
				if req.Body != nil {
					defer req.Body.Close()
					f.decodeErr = json.NewDecoder(req.Body).Decode(&f.gotUpdateInst)
				}
				if f.updateStatus != http.StatusOK {
					return gceErrorHTTPResponse(f.updateStatus, f.updateReason, "update failed"), nil
				}
				return jsonHTTPResponse(http.StatusOK, f.updateOp), nil
			default:
				return jsonHTTPResponse(http.StatusMethodNotAllowed, nil), nil
			}
		})
		gceSrv, err := compute.New(&http.Client{Transport: rt})
		assert.Loosely(t, err, should.BeNil)
		f.c = withCompute(withDispatcher(c, dsp), ComputeService{Stable: gceSrv})

		f.cfg = baseReimageTestConfig()
		f.cfg.Config.Lifetime = &config.TimePeriod{Time: &config.TimePeriod_Duration{Duration: "30m"}}
		f.cfg.Config.Timeout = &config.TimePeriod{Time: &config.TimePeriod_Seconds{Seconds: 600}}
		f.cfg.Config.Revision = "rev-2"
		f.vm = baseReimageTestVM()
		return f
	}

	t.Run("sends instances.update with RESTART, fingerprints, and RECREATE_DISK", func(t *testing.T) {
		f := setup(t)
		assert.Loosely(t, datastore.Put(f.c, f.cfg, f.vm), should.BeNil)
		assert.Loosely(t, reimageInstance(f.c, reimageTaskForVM(f.vm)), should.BeNil)
		assert.Loosely(t, f.decodeErr, should.BeNil)
		assert.Loosely(t, f.gotUpdateReq, should.NotBeNil)
		assert.Loosely(t, f.gotUpdateReq.URL.Query().Get("mostDisruptiveAllowedAction"), should.Equal("RESTART"))
		wantRID := uuid.NewSHA1(uuid.Nil, []byte(fmt.Sprintf("reimage-%s-%d", f.vm.URL, f.vm.Created))).String()
		assert.Loosely(t, f.gotUpdateReq.URL.Query().Get("requestId"), should.Equal(wantRID))
		assert.Loosely(t, f.gotUpdateInst.Fingerprint, should.Equal("inst-fp-1"))
		assert.Loosely(t, f.gotUpdateInst.LabelFingerprint, should.Equal("lbl-fp-1"))
		assert.Loosely(t, f.gotUpdateInst.Disks, should.HaveLength(1))
		assert.Loosely(t, f.gotUpdateInst.Disks[0].Source, should.BeEmpty)
		assert.Loosely(t, f.gotUpdateInst.Disks[0].InitializeParams.OnUpdateAction, should.Equal("RECREATE_DISK"))
		assert.Loosely(t, f.gotUpdateInst.Disks[0].InitializeParams.SourceImage, should.Equal("projects/img-proj/global/images/jammy-v2"))

		stored := &model.VM{ID: f.vm.ID}
		assert.Loosely(t, datastore.Get(f.c, stored), should.BeNil)
		assert.Loosely(t, stored.Reimaging, should.Equal(f.now.Unix()))
		assert.Loosely(t, stored.ReimageOp, should.Equal("op-reimage-1"))
		assert.Loosely(t, stored.Revision, should.Equal("rev-2"))
		assert.Loosely(t, stored.Timeout, should.Equal(int64(600)))
		assert.Loosely(t, stored.Attributes.GetDisk()[0].GetImage(), should.Equal("projects/img-proj/global/images/jammy-v2"))
	})

	t.Run("ignores stale Created or mismatched URL tasks without calling GCE", func(t *testing.T) {
		f := setup(t)
		assert.Loosely(t, datastore.Put(f.c, f.cfg, f.vm), should.BeNil)
		assert.Loosely(t, reimageInstance(f.c, &tasks.ReimageInstance{
			Id:      f.vm.ID,
			Url:     f.vm.URL,
			Created: f.vm.Created - 500,
		}), should.BeNil)
		assert.Loosely(t, reimageInstance(f.c, &tasks.ReimageInstance{
			Id:      f.vm.ID,
			Url:     f.vm.URL + "-other",
			Created: f.vm.Created,
		}), should.BeNil)
		assert.Loosely(t, f.putCalls, should.BeZero)
		assert.Loosely(t, f.sched.Tasks(), should.BeEmpty)
	})

	t.Run("transient 503, 412 precondition, and 403 rateLimitExceeded retry before 20m timeout", func(t *testing.T) {
		f := setup(t)
		f.updateStatus = http.StatusServiceUnavailable
		assert.Loosely(t, datastore.Put(f.c, f.cfg, f.vm), should.BeNil)
		assert.Loosely(t, reimageInstance(f.c, reimageTaskForVM(f.vm)), should.ErrLike("503"))
		assert.Loosely(t, f.sched.Tasks(), should.BeEmpty)

		// HTTP 412 fingerprint conflict and GCE 403 rateLimitExceeded also retry.
		f.updateStatus = http.StatusPreconditionFailed
		assert.Loosely(t, reimageInstance(f.c, reimageTaskForVM(f.vm)), should.ErrLike("412"))
		assert.Loosely(t, f.sched.Tasks(), should.BeEmpty)

		f.updateStatus = http.StatusForbidden
		f.updateReason = "rateLimitExceeded"
		assert.Loosely(t, reimageInstance(f.c, reimageTaskForVM(f.vm)), should.ErrLike("403"))
		assert.Loosely(t, f.sched.Tasks(), should.BeEmpty)

		stored := &model.VM{ID: f.vm.ID}
		assert.Loosely(t, datastore.Get(f.c, stored), should.BeNil)
		assert.Loosely(t, stored.Reimaging, should.Equal(f.now.Unix()))
		assert.Loosely(t, stored.ReimageOp, should.BeEmpty)

		// Exceeding maxReimageDuration latches Drained and destroys the VM.
		f.tc.Add(maxReimageDuration + time.Second)
		assert.Loosely(t, reimageInstance(f.c, reimageTaskForVM(f.vm)), should.BeNil)
		assert.Loosely(t, f.sched.Tasks(), should.HaveLength(1))
		assert.Loosely(t, f.sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
		assert.Loosely(t, reimageMetricCount(f.c, "abandoned", "timeout"), should.Equal(int64(1)))
		assert.Loosely(t, datastore.Get(f.c, stored), should.BeNil)
		assert.Loosely(t, stored.Drained, should.BeTrue)
		assert.Loosely(t, stored.Reimaging, should.Equal(int64(0)))
	})

	t.Run("permanent 400 and non-rate-limit 403 abandon with Drained latched", func(t *testing.T) {
		f := setup(t)
		f.updateStatus = http.StatusForbidden
		f.updateReason = "forbidden"
		assert.Loosely(t, datastore.Put(f.c, f.cfg, f.vm), should.BeNil)
		assert.Loosely(t, reimageInstance(f.c, reimageTaskForVM(f.vm)), should.BeNil)
		assert.Loosely(t, f.sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
		assert.Loosely(t, reimageMetricCount(f.c, "abandoned", "api_error"), should.Equal(int64(1)))

		stored := &model.VM{ID: f.vm.ID}
		assert.Loosely(t, datastore.Get(f.c, stored), should.BeNil)
		assert.Loosely(t, stored.Drained, should.BeTrue)
	})

	t.Run("404 instance not found abandons with not_found metric", func(t *testing.T) {
		f := setup(t)
		f.getStatus = http.StatusNotFound
		assert.Loosely(t, datastore.Put(f.c, f.cfg, f.vm), should.BeNil)
		assert.Loosely(t, reimageInstance(f.c, reimageTaskForVM(f.vm)), should.BeNil)
		assert.Loosely(t, f.sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
		assert.Loosely(t, reimageMetricCount(f.c, "abandoned", "not_found"), should.Equal(int64(1)))
	})

	t.Run("scratch disk mismatch abandons and destroys", func(t *testing.T) {
		f := setup(t)
		f.fetchedDisks[0].Type = "SCRATCH"
		assert.Loosely(t, datastore.Put(f.c, f.cfg, f.vm), should.BeNil)
		assert.Loosely(t, reimageInstance(f.c, reimageTaskForVM(f.vm)), should.BeNil)
		assert.Loosely(t, f.sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
		assert.Loosely(t, reimageMetricCount(f.c, "abandoned", "disk_mismatch"), should.Equal(int64(1)))
	})

	t.Run("operation error abandons and destroys", func(t *testing.T) {
		f := setup(t)
		f.updateOp = &compute.Operation{
			Name:   "op-err",
			Status: "DONE",
			Error: &compute.OperationError{
				Errors: []*compute.OperationErrorErrors{{Code: "QUOTA_EXCEEDED"}},
			},
		}
		assert.Loosely(t, datastore.Put(f.c, f.cfg, f.vm), should.BeNil)
		assert.Loosely(t, reimageInstance(f.c, reimageTaskForVM(f.vm)), should.BeNil)
		assert.Loosely(t, f.sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
		assert.Loosely(t, reimageMetricCount(f.c, "abandoned", "operation_error"), should.Equal(int64(1)))
	})
}

func TestCheckAndFinishReimage(t *testing.T) {
	t.Parallel()

	type checkReimageFixture struct {
		c          context.Context
		tc         testclock.TestClock
		sched      *tqtesting.Scheduler
		start      time.Time
		vm         *model.VM
		opGetCalls int
		putCalls   int
		polledOp   *compute.Operation
		polledInst *compute.Instance
	}

	setup := func(t *testing.T) *checkReimageFixture {
		t.Helper()
		dsp := &tq.Dispatcher{}
		registerTasks(dsp)

		start := time.Date(2026, 11, 4, 1, 0, 0, 0, time.UTC)
		c, tc := testclock.UseTime(memory.Use(t.Context()), start)
		c, _ = tsmon.WithDummyInMemory(c)
		c, sched := tq.TestingContext(c, dsp)

		f := &checkReimageFixture{
			tc:    tc,
			sched: sched,
			start: start,
			polledOp: &compute.Operation{
				Name:    "op-reimage-1",
				Status:  "DONE",
				EndTime: start.Add(20 * time.Second).Format(time.RFC3339),
			},
			polledInst: &compute.Instance{
				Name:   "chrome-jammy-0-abcd",
				Status: "RUNNING",
				Disks: []*compute.AttachedDisk{
					{
						AutoDelete: true,
						Boot:       true,
						DeviceName: "persistent-disk-0",
						Mode:       "READ_WRITE",
						Type:       "PERSISTENT",
						Source:     "projects/proj-1/zones/us-central1-a/disks/chrome-jammy-0-abcd",
					},
				},
				NetworkInterfaces: []*compute.NetworkInterface{
					{
						NetworkIP:     "10.0.0.10",
						AccessConfigs: []*compute.AccessConfig{{NatIP: "34.100.0.99"}},
					},
				},
			},
		}

		rt := funcRoundTripper(func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/projects/proj-1/zones/us-central1-a/operations/op-reimage-1") {
				f.opGetCalls++
				return jsonHTTPResponse(http.StatusOK, f.polledOp), nil
			}
			if req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/projects/proj-1/zones/us-central1-a/instances/chrome-jammy-0-abcd") {
				return jsonHTTPResponse(http.StatusOK, f.polledInst), nil
			}
			if req.Method == http.MethodPut && strings.HasSuffix(req.URL.Path, "/projects/proj-1/zones/us-central1-a/instances/chrome-jammy-0-abcd") {
				f.putCalls++
				return jsonHTTPResponse(http.StatusOK, f.polledOp), nil
			}
			return jsonHTTPResponse(http.StatusNotFound, nil), nil
		})
		gceSrv, err := compute.New(&http.Client{Transport: rt})
		assert.Loosely(t, err, should.BeNil)
		f.c = withCompute(withDispatcher(c, dsp), ComputeService{Stable: gceSrv})

		f.vm = baseReimageTestVM()
		f.vm.Reimaging = start.Unix()
		f.vm.ReimageOp = "op-reimage-1"
		return f
	}

	t.Run("RUNNING operation waits for next poll without mutating VM", func(t *testing.T) {
		f := setup(t)
		f.polledOp.Status = "RUNNING"
		assert.Loosely(t, datastore.Put(f.c, f.vm), should.BeNil)
		assert.Loosely(t, reimageInstance(f.c, reimageTaskForVM(f.vm)), should.BeNil)
		assert.Loosely(t, f.sched.Tasks(), should.BeEmpty)

		stored := &model.VM{ID: f.vm.ID}
		assert.Loosely(t, datastore.Get(f.c, stored), should.BeNil)
		assert.Loosely(t, stored.ReimageOp, should.Equal("op-reimage-1"))
	})

	t.Run("DONE operation advances Created to EndTime, refreshes IPs, emits metrics, and drops late old-lifetime tasks", func(t *testing.T) {
		f := setup(t)
		f.tc.Add(60 * time.Second)
		f.vm.ForbiddenSince = f.start.Unix()
		oldTask := reimageTaskForVM(f.vm)
		assert.Loosely(t, datastore.Put(f.c, f.vm), should.BeNil)

		assert.Loosely(t, reimageInstance(f.c, oldTask), should.BeNil)
		assert.Loosely(t, f.sched.Tasks(), should.BeEmpty)
		assert.Loosely(t, f.opGetCalls, should.Equal(1))

		stored := &model.VM{ID: f.vm.ID}
		assert.Loosely(t, datastore.Get(f.c, stored), should.BeNil)
		wantCreated := f.start.Add(20 * time.Second).Unix()
		assert.Loosely(t, stored.Created, should.Equal(wantCreated))
		assert.Loosely(t, stored.ConfigExpanded, should.Equal(wantCreated))
		assert.Loosely(t, stored.Connected, should.Equal(int64(0)))
		assert.Loosely(t, stored.ForbiddenSince, should.Equal(int64(0)))
		assert.Loosely(t, stored.Reimaging, should.Equal(int64(0)))
		assert.Loosely(t, stored.ReimageOp, should.BeEmpty)
		assert.Loosely(t, stored.NetworkInterfaces[0].ExternalIP, should.Equal("34.100.0.99"))
		assert.Loosely(t, reimageMetricCount(f.c, "success", "none"), should.Equal(int64(1)))

		// A delayed ReimageInstance task from the previous lifetime is a clean no-op.
		assert.Loosely(t, reimageInstance(f.c, oldTask), should.BeNil)
		assert.Loosely(t, f.putCalls, should.BeZero)
		assert.Loosely(t, f.opGetCalls, should.Equal(1))
	})

	t.Run("synchronous DONE from sendReimage finishes without calling ZoneOperations.Get", func(t *testing.T) {
		f := setup(t)
		cfg := baseReimageTestConfig()
		freshVM := baseReimageTestVM()
		f.tc.Add(30 * time.Second)
		assert.Loosely(t, datastore.Put(f.c, cfg, freshVM), should.BeNil)

		assert.Loosely(t, reimageInstance(f.c, reimageTaskForVM(freshVM)), should.BeNil)
		assert.Loosely(t, f.putCalls, should.Equal(1))
		assert.Loosely(t, f.opGetCalls, should.BeZero)

		stored := &model.VM{ID: freshVM.ID}
		assert.Loosely(t, datastore.Get(f.c, stored), should.BeNil)
		assert.Loosely(t, stored.Reimaging, should.Equal(int64(0)))
		assert.Loosely(t, stored.ReimageOp, should.BeEmpty)
		assert.Loosely(t, reimageMetricCount(f.c, "success", "none"), should.Equal(int64(1)))
	})

	t.Run("DONE operation with TERMINATED instance abandons and destroys", func(t *testing.T) {
		f := setup(t)
		f.polledInst.Status = "TERMINATED"
		assert.Loosely(t, datastore.Put(f.c, f.vm), should.BeNil)
		assert.Loosely(t, reimageInstance(f.c, reimageTaskForVM(f.vm)), should.BeNil)
		assert.Loosely(t, f.sched.Tasks(), should.HaveLength(1))
		assert.Loosely(t, f.sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
		assert.Loosely(t, reimageMetricCount(f.c, "abandoned", "instance_status"), should.Equal(int64(1)))
	})

	t.Run("DONE operation with async error abandons and destroys", func(t *testing.T) {
		f := setup(t)
		f.polledOp.Error = &compute.OperationError{
			Errors: []*compute.OperationErrorErrors{{Code: "INTERNAL_ERROR"}},
		}
		assert.Loosely(t, datastore.Put(f.c, f.vm), should.BeNil)
		assert.Loosely(t, reimageInstance(f.c, reimageTaskForVM(f.vm)), should.BeNil)
		assert.Loosely(t, f.sched.Tasks(), should.HaveLength(1))
		assert.Loosely(t, f.sched.Tasks().Payloads()[0], should.HaveType[*tasks.DestroyInstance])
		assert.Loosely(t, reimageMetricCount(f.c, "abandoned", "operation_error"), should.Equal(int64(1)))
	})
}
