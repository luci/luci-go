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

package config

import (
	"context"
	"testing"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/config/validation"
)

func TestDisk(t *testing.T) {
	t.Parallel()

	t.Run("IsPersistentDisk", func(t *testing.T) {
		assert.Loosely(t, (&Disk{Type: "zones/zone/diskTypes/pd-standard"}).IsPersistentDisk(), should.BeTrue)
		assert.Loosely(t, (&Disk{Type: "zones/zone/diskTypes/pd-ssd"}).IsPersistentDisk(), should.BeTrue)
		assert.Loosely(t, (&Disk{Type: "zones/zone/diskTypes/local-ssd"}).IsPersistentDisk(), should.BeFalse)
		assert.Loosely(t, (&Disk{Type: "zones/zone/diskTypes/hyperdisk-balanced"}).IsPersistentDisk(), should.BeFalse)
	})

	t.Run("IsScratchDisk", func(t *testing.T) {
		assert.Loosely(t, (&Disk{Type: "zones/zone/diskTypes/local-ssd"}).IsScratchDisk(), should.BeTrue)
		assert.Loosely(t, (&Disk{Type: "zones/zone/diskTypes/pd-standard"}).IsScratchDisk(), should.BeFalse)
		assert.Loosely(t, (&Disk{Type: "zones/zone/diskTypes/hyperdisk-balanced"}).IsScratchDisk(), should.BeFalse)
	})

	t.Run("isHyperdisk", func(t *testing.T) {
		assert.Loosely(t, (&Disk{Type: "zones/zone/diskTypes/hyperdisk-balanced"}).isHyperdisk(), should.BeTrue)
		assert.Loosely(t, (&Disk{Type: "zones/zone/diskTypes/hyperdisk-throughput"}).isHyperdisk(), should.BeTrue)
		assert.Loosely(t, (&Disk{Type: "zones/zone/diskTypes/pd-standard"}).isHyperdisk(), should.BeFalse)
		assert.Loosely(t, (&Disk{Type: "zones/zone/diskTypes/local-ssd"}).isHyperdisk(), should.BeFalse)
	})

	t.Run("isValidImage", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			assert.Loosely(t, isValidImage("image"), should.BeFalse)
			assert.Loosely(t, isValidImage("global/image"), should.BeFalse)
			assert.Loosely(t, isValidImage("global/images/notfamily/image"), should.BeFalse)
			assert.Loosely(t, isValidImage("projects/image"), should.BeFalse)
			assert.Loosely(t, isValidImage("projects/global/image"), should.BeFalse)
			assert.Loosely(t, isValidImage("projects/project/region/image"), should.BeFalse)
			assert.Loosely(t, isValidImage("projects/project/region/images/image"), should.BeFalse)
			assert.Loosely(t, isValidImage("projects/project/global/images/notfamily/image"), should.BeFalse)
		})

		t.Run("valid", func(t *testing.T) {
			assert.Loosely(t, isValidImage("global/images/image"), should.BeTrue)
			assert.Loosely(t, isValidImage("global/images/family/family"), should.BeTrue)
			assert.Loosely(t, isValidImage("projects/project/global/images/image"), should.BeTrue)
			assert.Loosely(t, isValidImage("projects/project/global/images/family/family"), should.BeTrue)
		})
	})

	t.Run("GetImageBase", func(t *testing.T) {
		t.Run("short", func(t *testing.T) {
			d := &Disk{
				Image: "global/images/image",
			}
			assert.Loosely(t, d.GetImageBase(), should.Equal("image"))
		})

		t.Run("long", func(t *testing.T) {
			d := &Disk{
				Image: "projects/project/global/images/image",
			}
			assert.Loosely(t, d.GetImageBase(), should.Equal("image"))
		})
	})

	t.Run("Validate", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			cases := []struct {
				name string
				disk *Disk
				errs []string
			}{
				{
					name: "Persistent + NVMe",
					disk: &Disk{
						Type:      "zones/zone/diskTypes/pd-standard",
						Interface: DiskInterface_NVME,
						Image:     "global/images/image",
					},
					errs: []string{"persistent disk must use SCSI"},
				},
				{
					name: "Persistent + No Image",
					disk: &Disk{
						Type:      "zones/zone/diskTypes/pd-ssd",
						Interface: DiskInterface_SCSI,
						Image:     "",
					},
					errs: []string{"image must match"},
				},
				{
					name: "Scratch + Image",
					disk: &Disk{
						Type:      "zones/zone/diskTypes/local-ssd",
						Interface: DiskInterface_NVME,
						Image:     "global/images/image",
					},
					errs: []string{"local ssd cannot use an image"},
				},
				{
					name: "Hyperdisk + Invalid Provisioning",
					disk: &Disk{
						Type:                  "zones/zone/diskTypes/hyperdisk-balanced",
						Interface:             DiskInterface_NVME,
						Image:                 "global/images/image",
						ProvisionedIops:       -1,
						ProvisionedThroughput: -1,
					},
					errs: []string{
						"provisioned_iops must be non-negative",
						"provisioned_throughput must be non-negative",
					},
				},
				{
					name: "Persistent + Provisioned",
					disk: &Disk{
						Type:                  "zones/zone/diskTypes/pd-standard",
						Interface:             DiskInterface_SCSI,
						Image:                 "global/images/image",
						ProvisionedIops:       1000,
						ProvisionedThroughput: 100,
					},
					errs: []string{
						"provisioned_iops can only be set for Hyperdisk types",
						"provisioned_throughput can only be set for Hyperdisk types",
					},
				},
				{
					name: "Scratch + Provisioned",
					disk: &Disk{
						Type:                  "zones/zone/diskTypes/local-ssd",
						Interface:             DiskInterface_NVME,
						ProvisionedIops:       1000,
						ProvisionedThroughput: 100,
					},
					errs: []string{
						"provisioned_iops can only be set for Hyperdisk types",
						"provisioned_throughput can only be set for Hyperdisk types",
					},
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					tc.disk.Validate(c)
					err := c.Finalize()
					assert.Loosely(t, err, should.NotBeNil)
					errs := err.(*validation.Error).Errors
					for _, expected := range tc.errs {
						assert.Loosely(t, errs, should.ErrLike(expected))
					}
				})
			}
		})

		t.Run("valid", func(t *testing.T) {
			cases := []struct {
				name string
				disk *Disk
			}{
				{
					name: "Persistent + SCSI + Image",
					disk: &Disk{
						Type:      "zones/zone/diskTypes/pd-standard",
						Interface: DiskInterface_SCSI,
						Image:     "global/images/image",
					},
				},
				{
					name: "Scratch + No Image",
					disk: &Disk{
						Type:      "zones/zone/diskTypes/local-ssd",
						Interface: DiskInterface_NVME,
						Image:     "",
					},
				},
				{
					name: "Hyperdisk + NVME + Image",
					disk: &Disk{
						Type:                  "zones/zone/diskTypes/hyperdisk-balanced",
						Interface:             DiskInterface_NVME,
						Image:                 "global/images/image",
						ProvisionedIops:       1000,
						ProvisionedThroughput: 100,
					},
				},
			}

			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					tc.disk.Validate(c)
					assert.Loosely(t, c.Finalize(), should.BeNil)
				})
			}
		})
	})
}
