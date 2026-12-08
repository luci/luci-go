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

package config

import (
	"context"
	"testing"
	"time"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/config/validation"
)

func TestConfig(t *testing.T) {
	t.Parallel()

	t.Run("ComputeAmount", func(t *testing.T) {
		cfg := &Config{
			Amount: &Amount{
				Min: 1,
				Max: 3,
			},
		}
		amt, err := cfg.ComputeAmount(2, time.Time{})
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, amt, should.Equal(2))
	})

	t.Run("Validate", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			cases := []struct {
				name string
				cfg  *Config
				errs []string
			}{
				{
					name: "empty",
					cfg:  &Config{},
					errs: []string{
						"at least one disk is required",
						"prefix is required",
						"duration or seconds is required",
					},
				},
				{
					name: "current amount",
					cfg: &Config{
						CurrentAmount: 1,
					},
					errs: []string{"current amount must not be specified"},
				},
				{
					name: "revision",
					cfg: &Config{
						Revision: "revision",
					},
					errs: []string{"revision must not be specified"},
				},
				{
					name: "unknown recycle strategy",
					cfg: &Config{
						RecycleStrategy: RecycleStrategy(99),
					},
					errs: []string{"unknown recycle strategy"},
				},
				{
					name: "reimage in place with local ssd",
					cfg: &Config{
						Attributes: &VM{
							Disk: []*Disk{
								{Image: "global/images/image"},
								{Type: "zones/zone/diskTypes/local-ssd", Interface: DiskInterface_NVME},
							},
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"disk 1: local-ssd scratch disks are not supported with RECYCLE_STRATEGY_REIMAGE_IN_PLACE"},
				},
				{
					name: "reimage in place without boot disk image on hyperdisk",
					cfg: &Config{
						Attributes: &VM{
							Disk: []*Disk{
								{Type: "zones/zone/diskTypes/hyperdisk-balanced", Interface: DiskInterface_NVME, Size: 100},
							},
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"disk 0: boot disk image \"\" must match projects/<project>/global/images/[family/]<image> or global/images/[family/]<image> with RECYCLE_STRATEGY_REIMAGE_IN_PLACE"},
				},
				{
					name: "reimage in place with invalid secondary disk image",
					cfg: &Config{
						Attributes: &VM{
							Disk: []*Disk{
								{Image: "global/images/image"},
								{Type: "zones/zone/diskTypes/hyperdisk-balanced", Interface: DiskInterface_NVME, Image: "invalid-image"},
							},
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"disk 1: image \"invalid-image\" must match projects/<project>/global/images/[family/]<image> or global/images/[family/]<image> with RECYCLE_STRATEGY_REIMAGE_IN_PLACE"},
				},
				{
					name: "reimage in place with zero-size blank secondary disk",
					cfg: &Config{
						Attributes: &VM{
							Disk: []*Disk{
								{Image: "global/images/image"},
								{Type: "zones/zone/diskTypes/hyperdisk-extreme", Interface: DiskInterface_NVME},
							},
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"disk 1: blank secondary disk without image requires size > 0 with RECYCLE_STRATEGY_REIMAGE_IN_PLACE"},
				},
				{
					name: "reimage in place with lssd machine type",
					cfg: &Config{
						Attributes: &VM{
							Disk:        []*Disk{{Image: "global/images/image"}},
							MachineType: "zones/zone/machineTypes/c4d-standard-8-lssd",
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"has built-in local SSDs, which are not supported with RECYCLE_STRATEGY_REIMAGE_IN_PLACE"},
				},
				{
					name: "reimage in place with bundled-lssd machine family",
					cfg: &Config{
						Attributes: &VM{
							Disk:        []*Disk{{Image: "global/images/image"}},
							MachineType: "zones/{{.Zone}}/machineTypes/z3-highmem-88",
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"has built-in local SSDs, which are not supported with RECYCLE_STRATEGY_REIMAGE_IN_PLACE"},
				},
				{
					name: "reimage in place with bare-metal machine type",
					cfg: &Config{
						Attributes: &VM{
							Disk:        []*Disk{{Image: "global/images/image"}},
							MachineType: "zones/zone/machineTypes/c3-standard-192-metal",
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"bare-metal machine_type \"zones/zone/machineTypes/c3-standard-192-metal\" is not supported with RECYCLE_STRATEGY_REIMAGE_IN_PLACE"},
				},
				{
					name: "reimage in place with sole-tenant node affinity",
					cfg: &Config{
						Attributes: &VM{
							Disk: []*Disk{{Image: "global/images/image"}},
							Scheduling: &Scheduling{
								NodeAffinity: []*NodeAffinity{
									{Key: "node-group", Operator: NodeAffinityOperator_IN, Values: []string{"group-a"}},
								},
							},
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"scheduling.node_affinity (sole-tenant instances) is not supported with RECYCLE_STRATEGY_REIMAGE_IN_PLACE"},
				},
				{
					name: "reimage in place with confidential compute",
					cfg: &Config{
						Attributes: &VM{
							Disk:                      []*Disk{{Image: "global/images/image"}},
							EnableConfidentialCompute: true,
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"enable_confidential_compute is not supported with RECYCLE_STRATEGY_REIMAGE_IN_PLACE"},
				},
				{
					name: "reimage in place with alpha channel",
					cfg: &Config{
						Attributes: &VM{
							Disk:       []*Disk{{Image: "global/images/image"}},
							GcpChannel: GCPChannel_GCP_CHANNEL_ALPHA,
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"gcp_channel GCP_CHANNEL_ALPHA is not supported with RECYCLE_STRATEGY_REIMAGE_IN_PLACE; only GCP_CHANNEL_STABLE is supported"},
				},
				{
					name: "reimage in place with beta channel",
					cfg: &Config{
						Attributes: &VM{
							Disk:       []*Disk{{Image: "global/images/image"}},
							GcpChannel: GCPChannel_GCP_CHANNEL_BETA,
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"gcp_channel GCP_CHANNEL_BETA is not supported with RECYCLE_STRATEGY_REIMAGE_IN_PLACE; only GCP_CHANNEL_STABLE is supported"},
				},
				{
					name: "reimage in place with performance monitoring unit",
					cfg: &Config{
						Attributes: &VM{
							Disk:                      []*Disk{{Image: "global/images/image"}},
							PerformanceMonitoringUnit: PerformanceMonitoringUnit_ARCHITECTURAL,
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"performance_monitoring_unit ARCHITECTURAL is not supported with RECYCLE_STRATEGY_REIMAGE_IN_PLACE"},
				},
				{
					name: "reimage in place with force send fields",
					cfg: &Config{
						Attributes: &VM{
							Disk:            []*Disk{{Image: "global/images/image"}},
							ForceSendFields: []string{"MinCpuPlatform"},
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"force_send_fields is not supported with RECYCLE_STRATEGY_REIMAGE_IN_PLACE"},
				},
				{
					name: "reimage in place with null fields",
					cfg: &Config{
						Attributes: &VM{
							Disk:       []*Disk{{Image: "global/images/image"}},
							NullFields: []string{"MinCpuPlatform"},
						},
						RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE,
					},
					errs: []string{"null_fields is not supported with RECYCLE_STRATEGY_REIMAGE_IN_PLACE"},
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					tc.cfg.Validate(c, true)
					errs := c.Finalize().(*validation.Error).Errors
					for _, expected := range tc.errs {
						assert.Loosely(t, errs, should.UnwrapToErrStringLike(expected))
					}
				})
			}
		})

		t.Run("valid", func(t *testing.T) {
			newValidConfig := func() *Config {
				return &Config{
					Attributes: &VM{
						Disk: []*Disk{
							{
								Image: "global/images/image",
							},
						},
						MachineType: "type",
						NetworkInterface: []*NetworkInterface{
							{},
						},
						Project: "project",
						Zone:    "zone",
					},
					Lifetime: &TimePeriod{
						Time: &TimePeriod_Seconds{
							Seconds: 3600,
						},
					},
					Prefix:          "prefix",
					RecycleStrategy: RecycleStrategy_RECYCLE_STRATEGY_DELETE_AND_RECREATE,
				}
			}

			c := &validation.Context{Context: context.Background()}
			cfg := newValidConfig()
			cfg.Validate(c, true)
			assert.Loosely(t, c.Finalize(), should.BeNil)

			t.Run("reimage in place", func(t *testing.T) {
				c := &validation.Context{Context: context.Background()}
				cfg := newValidConfig()
				cfg.RecycleStrategy = RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE
				cfg.Validate(c, true)
				assert.Loosely(t, c.Finalize(), should.BeNil)
			})

			t.Run("reimage in place with sized blank secondary disk", func(t *testing.T) {
				c := &validation.Context{Context: context.Background()}
				cfg := newValidConfig()
				cfg.RecycleStrategy = RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE
				cfg.Attributes.Disk = append(cfg.Attributes.Disk, &Disk{
					Type:      "zones/zone/diskTypes/hyperdisk-extreme",
					Interface: DiskInterface_NVME,
					Size:      200,
				})
				cfg.Validate(c, true)
				assert.Loosely(t, c.Finalize(), should.BeNil)
			})

			t.Run("reimage in place with image family", func(t *testing.T) {
				c := &validation.Context{Context: context.Background()}
				cfg := newValidConfig()
				cfg.RecycleStrategy = RecycleStrategy_RECYCLE_STRATEGY_REIMAGE_IN_PLACE
				cfg.Attributes.Disk = []*Disk{
					{
						Type:      "zones/zone/diskTypes/pd-ssd",
						Interface: DiskInterface_SCSI,
						Image:     "projects/cos-cloud/global/images/family/cos-stable",
					},
				}
				cfg.Validate(c, true)
				assert.Loosely(t, c.Finalize(), should.BeNil)
			})
		})
	})
}
