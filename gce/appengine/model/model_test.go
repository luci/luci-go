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

package model

import (
	"context"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	computealpha "google.golang.org/api/compute/v0.alpha"
	"google.golang.org/api/compute/v1"
	"google.golang.org/protobuf/testing/protocmp"

	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"

	"go.chromium.org/luci/gce/api/config/v1"
	"go.chromium.org/luci/gce/api/projects/v1"
)

func TestConfig(t *testing.T) {
	t.Parallel()

	c := memory.Use(context.Background())
	cfg := &Config{ID: "id"}
	err := datastore.Get(c, cfg)
	assert.Loosely(t, err, should.Equal(datastore.ErrNoSuchEntity))

	err = datastore.Put(c, &Config{
		ID: "id",
		Config: &config.Config{
			Attributes: &config.VM{
				Disk: []*config.Disk{
					{
						Image: "image",
					},
				},
				Project: "project",
			},
			Prefix: "prefix",
		},
	})
	assert.Loosely(t, err, should.BeNil)

	err = datastore.Get(c, cfg)
	assert.Loosely(t, err, should.BeNil)
	assert.Loosely(t, cmp.Diff(cfg, &Config{
		ID: "id",
		Config: &config.Config{
			Attributes: &config.VM{
				Disk: []*config.Disk{
					{
						Image: "image",
					},
				},
				Project: "project",
			},
			Prefix: "prefix",
		},
	}, cmpopts.IgnoreUnexported(*cfg), protocmp.Transform()), should.BeEmpty)
}

func TestProject(t *testing.T) {
	t.Parallel()

	c := memory.Use(context.Background())
	p := &Project{ID: "id"}
	err := datastore.Get(c, p)
	assert.Loosely(t, err, should.Equal(datastore.ErrNoSuchEntity))

	err = datastore.Put(c, &Project{
		ID: "id",
		Config: &projects.Config{
			Metric: []string{
				"metric-1",
				"metric-2",
			},
			Project: "project",
			Region: []string{
				"region-1",
				"region-2",
			},
		},
	})
	assert.Loosely(t, err, should.BeNil)

	err = datastore.Get(c, p)
	assert.Loosely(t, err, should.BeNil)

	assert.Loosely(t, p.Config, should.Match(&projects.Config{
		Metric: []string{
			"metric-1",
			"metric-2",
		},
		Project: "project",
		Region: []string{
			"region-1",
			"region-2",
		},
	}))
}

func TestVM(t *testing.T) {
	t.Parallel()

	t.Run("VM", func(t *testing.T) {
		c := memory.Use(context.Background())
		v := &VM{
			ID: "id",
		}
		err := datastore.Get(c, v)
		assert.Loosely(t, err, should.Equal(datastore.ErrNoSuchEntity))

		err = datastore.Put(c, &VM{
			ID: "id",
			Attributes: config.VM{
				Project: "project",
			},
		})
		assert.Loosely(t, err, should.BeNil)

		assert.Loosely(t, datastore.Get(c, v), should.BeNil)

		assert.Loosely(t, cmp.Diff(v, &VM{
			ID: "id",
			Attributes: config.VM{
				Project: "project",
			},
		}, cmpopts.IgnoreUnexported(VM{}), protocmp.Transform()), should.BeEmpty)

		t.Run("IndexAttributes", func(t *testing.T) {
			v.IndexAttributes()
			assert.Loosely(t, v.AttributesIndexed, should.BeEmpty)

			v := &VM{
				ID: "id",
				Attributes: config.VM{
					Disk: []*config.Disk{
						{
							Image: "global/images/image-1",
						},
						{
							Image: "projects/project/global/images/image-2",
						},
					},
				},
			}
			v.IndexAttributes()
			assert.Loosely(t, v.AttributesIndexed, should.Match([]string{"disk.image:image-1", "disk.image:image-2"}))
		})
	})

	t.Run("ReimageDisks", func(t *testing.T) {
		setup := func() (*VM, []*compute.AttachedDisk) {
			vm := &VM{
				Attributes: config.VM{
					Disk: []*config.Disk{
						{
							Image:     "global/images/new-boot",
							Size:      50,
							Type:      "zones/zone/diskTypes/hyperdisk-balanced",
							Interface: config.DiskInterface_NVME,
						},
						{
							Image:                 "global/images/new-data",
							Size:                  100,
							Type:                  "zones/zone/diskTypes/hyperdisk-balanced",
							Interface:             config.DiskInterface_NVME,
							ProvisionedIops:       3500,
							ProvisionedThroughput: 150,
						},
					},
				},
			}
			existing := []*compute.AttachedDisk{
				{
					AutoDelete:      true,
					Boot:            true,
					DeviceName:      "persistent-disk-0",
					DiskSizeGb:      50,
					GuestOsFeatures: []*compute.GuestOsFeature{{Type: "GVNIC"}},
					Interface:       "NVME",
					Licenses:        []string{"old-license"},
					Mode:            "READ_WRITE",
					Source:          "https://compute/disks/prefix-0-abcd",
					Type:            "PERSISTENT",
				},
				{
					AutoDelete: true,
					Boot:       false,
					DeviceName: "persistent-disk-1",
					DiskSizeGb: 100,
					Interface:  "NVME",
					Mode:       "READ_WRITE",
					Source:     "https://compute/disks/prefix-0-abcd-data",
					Type:       "PERSISTENT",
				},
			}
			return vm, existing
		}

		t.Run("recreates all disks and clears source fields", func(t *testing.T) {
			vm, existing := setup()
			got, err := vm.ReimageDisks(existing)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, got, should.HaveLength(2))
			assert.Loosely(t, got[0].Source, should.BeEmpty)
			assert.Loosely(t, got[0].Licenses, should.BeEmpty)
			assert.Loosely(t, got[0].GuestOsFeatures, should.BeEmpty)
			assert.Loosely(t, got[0].DiskSizeGb, should.BeZero)
			assert.Loosely(t, got[0].AutoDelete, should.BeTrue)
			assert.Loosely(t, got[0].Boot, should.BeTrue)
			assert.Loosely(t, got[0].DeviceName, should.Equal("persistent-disk-0"))
			assert.Loosely(t, got[0].Interface, should.Equal("NVME"))
			assert.Loosely(t, got[0].Mode, should.Equal("READ_WRITE"))
			assert.Loosely(t, got[0].Type, should.Equal("PERSISTENT"))
			assert.Loosely(t, got[0].InitializeParams.SourceImage, should.Equal("global/images/new-boot"))
			assert.Loosely(t, got[0].InitializeParams.DiskSizeGb, should.Equal(int64(50)))
			assert.Loosely(t, got[0].InitializeParams.DiskType, should.Equal("zones/zone/diskTypes/hyperdisk-balanced"))
			assert.Loosely(t, got[0].InitializeParams.OnUpdateAction, should.Equal("RECREATE_DISK"))
			assert.Loosely(t, got[1].AutoDelete, should.BeTrue)
			assert.Loosely(t, got[1].Boot, should.BeFalse)
			assert.Loosely(t, got[1].DeviceName, should.Equal("persistent-disk-1"))
			assert.Loosely(t, got[1].Interface, should.Equal("NVME"))
			assert.Loosely(t, got[1].Mode, should.Equal("READ_WRITE"))
			assert.Loosely(t, got[1].Type, should.Equal("PERSISTENT"))
			assert.Loosely(t, got[1].InitializeParams.SourceImage, should.Equal("global/images/new-data"))
			assert.Loosely(t, got[1].InitializeParams.DiskSizeGb, should.Equal(int64(100)))
			assert.Loosely(t, got[1].InitializeParams.DiskType, should.Equal("zones/zone/diskTypes/hyperdisk-balanced"))
			assert.Loosely(t, got[1].InitializeParams.ProvisionedIops, should.Equal(int64(3500)))
			assert.Loosely(t, got[1].InitializeParams.ProvisionedThroughput, should.Equal(int64(150)))
			assert.Loosely(t, got[1].InitializeParams.OnUpdateAction, should.Equal("RECREATE_DISK"))
		})

		t.Run("empty disks", func(t *testing.T) {
			_, err := (&VM{}).ReimageDisks(nil)
			assert.Loosely(t, err, should.ErrLike("instance has 0 disk(s), config has 0"))
		})

		t.Run("count mismatch", func(t *testing.T) {
			vm, existing := setup()
			_, err := vm.ReimageDisks(existing[:1])
			assert.Loosely(t, err, should.ErrLike("instance has 1 disk(s), config has 2"))
		})

		t.Run("nil disk", func(t *testing.T) {
			vm, existing := setup()
			_, err := vm.ReimageDisks([]*compute.AttachedDisk{existing[0], nil})
			assert.Loosely(t, err, should.ErrLike("disk 1: existing disk is nil"))
		})

		t.Run("scratch disk", func(t *testing.T) {
			vm, existing := setup()
			scratch := *existing[1]
			scratch.Type = "SCRATCH"
			_, err := vm.ReimageDisks([]*compute.AttachedDisk{existing[0], &scratch})
			assert.Loosely(t, err, should.ErrLike("disk 1: scratch disks cannot be recreated in place"))
		})

		t.Run("configured scratch disk", func(t *testing.T) {
			vm, existing := setup()
			scratchVM := &VM{
				Attributes: config.VM{
					Disk: []*config.Disk{
						vm.Attributes.Disk[0],
						{
							Image: "global/images/new-data",
							Size:  375,
							Type:  "zones/zone/diskTypes/local-ssd",
						},
					},
				},
			}
			_, err := scratchVM.ReimageDisks(existing)
			assert.Loosely(t, err, should.ErrLike("disk 1: scratch disks cannot be recreated in place"))
		})

		t.Run("boot mismatch", func(t *testing.T) {
			vm, existing := setup()
			nonBoot := *existing[0]
			nonBoot.Boot = false
			_, err := vm.ReimageDisks([]*compute.AttachedDisk{&nonBoot, existing[1]})
			assert.Loosely(t, err, should.ErrLike("disk 0: boot flag false does not match configured true"))
		})
	})

	t.Run("getConfidentialInstanceConfig", func(t *testing.T) {
		t.Run("zero", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				v := &VM{}
				c := v.getConfidentialInstanceConfig()
				assert.Loosely(t, c, should.BeNil)
				s := v.getScheduling()
				assert.Loosely(t, s, should.BeNil)
			})
		})
		t.Run("EnableConfidentialCompute", func(t *testing.T) {
			v := &VM{
				Attributes: config.VM{
					EnableConfidentialCompute: true,
				},
			}
			c := v.getConfidentialInstanceConfig()
			assert.Loosely(t, c, should.Match(&compute.ConfidentialInstanceConfig{
				EnableConfidentialCompute: true,
			}))
			s := v.getScheduling()
			assert.Loosely(t, s, should.Match(&compute.Scheduling{
				NodeAffinities:    []*compute.SchedulingNodeAffinity{},
				OnHostMaintenance: "TERMINATE",
			}))
		})
	})

	t.Run("getDisplayDevice", func(t *testing.T) {
		t.Run("zero", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				v := &VM{}
				d := v.getDisplayDevice()
				assert.Loosely(t, d, should.BeNil)
			})
		})
		t.Run("EnableDisplay", func(t *testing.T) {
			v := &VM{
				Attributes: config.VM{
					EnableDisplay: true,
				},
			}
			d := v.getDisplayDevice()
			assert.Loosely(t, d, should.Match(&compute.DisplayDevice{
				EnableDisplay: true,
			}))
		})
	})

	t.Run("getDisks", func(t *testing.T) {
		t.Run("zero", func(t *testing.T) {
			t.Run("nil", func(t *testing.T) {
				v := &VM{}
				d := v.getDisks()
				assert.Loosely(t, d, should.HaveLength(0))
			})

			t.Run("empty", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Disk: []*config.Disk{},
					},
				}
				d := v.getDisks()
				assert.Loosely(t, d, should.HaveLength(0))
			})
		})

		t.Run("non-zero", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Disk: []*config.Disk{
							{},
						},
					},
				}
				d := v.getDisks()
				assert.Loosely(t, d, should.HaveLength(1))
				assert.Loosely(t, d[0].AutoDelete, should.BeTrue)
				assert.Loosely(t, d[0].Boot, should.BeTrue)
				assert.Loosely(t, d[0].InitializeParams.DiskSizeGb, should.BeZero)
			})

			t.Run("non-empty", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Disk: []*config.Disk{
							{
								Image: "image",
							},
						},
					},
				}
				d := v.getDisks()
				assert.Loosely(t, d, should.HaveLength(1))
				assert.Loosely(t, d[0].InitializeParams.SourceImage, should.Equal("image"))
			})

			t.Run("multi", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Disk: []*config.Disk{
							{},
							{},
						},
					},
				}
				d := v.getDisks()
				assert.Loosely(t, d, should.HaveLength(2))
				assert.Loosely(t, d[0].Boot, should.BeTrue)
				assert.Loosely(t, d[1].Boot, should.BeFalse)
			})

			t.Run("scratch", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Disk: []*config.Disk{
							{
								Type: "zones/zone/diskTypes/pd-ssd",
							},
							{
								Type: "zones/zone/diskTypes/local-ssd",
							},
							{
								Type: "zones/zone/diskTypes/pd-standard",
							},
						},
					},
				}
				d := v.getDisks()
				assert.Loosely(t, d, should.HaveLength(3))
				assert.Loosely(t, d[0].Type, should.BeEmpty)
				assert.Loosely(t, d[1].Type, should.Equal("SCRATCH"))
				assert.Loosely(t, d[2].Type, should.BeEmpty)
			})
			t.Run("hyperdisk with performance", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Disk: []*config.Disk{
							{
								Type:                  "hyperdisk-balanced",
								Image:                 "image",
								Size:                  100,
								Interface:             config.DiskInterface_NVME,
								ProvisionedIops:       4000,
								ProvisionedThroughput: 200,
							},
						},
					},
				}
				d := v.getDisks()
				assert.Loosely(t, d, should.HaveLength(1))
				expectedParams := &compute.AttachedDiskInitializeParams{
					DiskSizeGb:            100,
					DiskType:              "hyperdisk-balanced",
					SourceImage:           "image",
					ProvisionedIops:       4000,
					ProvisionedThroughput: 200,
				}
				assert.Loosely(t, d[0].InitializeParams, should.Match(expectedParams))
				assert.Loosely(t, d[0].Interface, should.Equal("NVME"))
				assert.Loosely(t, d[0].Boot, should.BeTrue)
			})

			t.Run("hyperdisk no performance", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Disk: []*config.Disk{
							{
								Type:      "hyperdisk-extreme",
								Image:     "image",
								Size:      50,
								Interface: config.DiskInterface_NVME,
							},
						},
					},
				}
				d := v.getDisks()
				assert.Loosely(t, d, should.HaveLength(1))
				expectedParams := &compute.AttachedDiskInitializeParams{
					DiskSizeGb:  50,
					DiskType:    "hyperdisk-extreme",
					SourceImage: "image",
				}
				assert.Loosely(t, d[0].InitializeParams, should.Match(expectedParams))
				assert.Loosely(t, d[0].InitializeParams.ProvisionedIops, should.BeZero)
				assert.Loosely(t, d[0].InitializeParams.ProvisionedThroughput, should.BeZero)
			})

			t.Run("pd-standard no performance", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Disk: []*config.Disk{
							{
								Type:      "pd-standard",
								Image:     "image",
								Size:      20,
								Interface: config.DiskInterface_SCSI,
							},
						},
					},
				}
				d := v.getDisks()
				assert.Loosely(t, d, should.HaveLength(1))
				expectedParams := &compute.AttachedDiskInitializeParams{
					DiskSizeGb:  20,
					DiskType:    "pd-standard",
					SourceImage: "image",
				}
				assert.Loosely(t, d[0].InitializeParams, should.Match(expectedParams))
			})
		})
	})

	t.Run("getMetadata", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			v := &VM{}
			m := v.getMetadata()
			assert.Loosely(t, m, should.BeNil)
		})

		t.Run("empty", func(t *testing.T) {
			v := &VM{
				Attributes: config.VM{
					Metadata: []*config.Metadata{},
				},
			}
			m := v.getMetadata()
			assert.Loosely(t, m, should.BeNil)
		})

		t.Run("non-empty", func(t *testing.T) {
			t.Run("empty-nil", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Metadata: []*config.Metadata{
							{},
						},
					},
				}
				m := v.getMetadata()
				assert.Loosely(t, m.Items, should.HaveLength(1))
				assert.Loosely(t, m.Items[0].Key, should.BeEmpty)
				assert.Loosely(t, m.Items[0].Value, should.BeNil)
			})

			t.Run("key-nil", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Metadata: []*config.Metadata{
							{
								Metadata: &config.Metadata_FromText{
									FromText: "key",
								},
							},
						},
					},
				}
				m := v.getMetadata()
				assert.Loosely(t, m.Items, should.HaveLength(1))
				assert.Loosely(t, m.Items[0].Key, should.Equal("key"))
				assert.Loosely(t, m.Items[0].Value, should.BeNil)
			})

			t.Run("key-empty", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Metadata: []*config.Metadata{
							{
								Metadata: &config.Metadata_FromText{
									FromText: "key:",
								},
							},
						},
					},
				}
				m := v.getMetadata()
				assert.Loosely(t, m.Items, should.HaveLength(1))
				assert.Loosely(t, m.Items[0].Key, should.Equal("key"))
				assert.Loosely(t, *m.Items[0].Value, should.BeEmpty)
			})

			t.Run("key-value", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Metadata: []*config.Metadata{
							{
								Metadata: &config.Metadata_FromText{
									FromText: "key:value",
								},
							},
						},
					},
				}
				m := v.getMetadata()
				assert.Loosely(t, m.Items, should.HaveLength(1))
				assert.Loosely(t, m.Items[0].Key, should.Equal("key"))
				assert.Loosely(t, *m.Items[0].Value, should.Equal("value"))
			})

			t.Run("empty-value", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Metadata: []*config.Metadata{
							{
								Metadata: &config.Metadata_FromText{
									FromText: ":value",
								},
							},
						},
					},
				}
				m := v.getMetadata()
				assert.Loosely(t, m.Items, should.HaveLength(1))
				assert.Loosely(t, m.Items[0].Key, should.BeEmpty)
				assert.Loosely(t, *m.Items[0].Value, should.Equal("value"))
			})

			t.Run("from file", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Metadata: []*config.Metadata{
							{
								Metadata: &config.Metadata_FromFile{
									FromFile: "key:file",
								},
							},
						},
					},
				}
				m := v.getMetadata()
				assert.Loosely(t, m.Items, should.HaveLength(1))
				assert.Loosely(t, m.Items[0].Key, should.BeEmpty)
				assert.Loosely(t, m.Items[0].Value, should.BeNil)
			})

			t.Run("empty with dut", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Metadata: []*config.Metadata{},
					},
					DUT: "dut-1",
				}
				m := v.getMetadata()
				assert.Loosely(t, m.Items, should.HaveLength(1))
				assert.Loosely(t, m.Items[0].Key, should.Equal("dut"))
				assert.Loosely(t, *m.Items[0].Value, should.Equal("dut-1"))
			})

			t.Run("non-empty with dut", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Metadata: []*config.Metadata{
							{
								Metadata: &config.Metadata_FromText{
									FromText: "key:file",
								},
							},
						},
					},
					DUT: "dut-1",
				}
				m := v.getMetadata()
				assert.Loosely(t, m.Items, should.HaveLength(2))
				assert.Loosely(t, m.Items[0].Key, should.Equal("key"))
				assert.Loosely(t, *m.Items[0].Value, should.Equal("file"))
				assert.Loosely(t, m.Items[1].Key, should.Equal("dut"))
				assert.Loosely(t, *m.Items[1].Value, should.Equal("dut-1"))
			})
		})
	})

	t.Run("getNetworkInterfaces", func(t *testing.T) {
		t.Run("zero", func(t *testing.T) {
			t.Run("nil", func(t *testing.T) {
				v := &VM{}
				n := v.getNetworkInterfaces()
				assert.Loosely(t, n, should.HaveLength(0))
			})

			t.Run("empty", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						NetworkInterface: []*config.NetworkInterface{},
					},
				}
				n := v.getNetworkInterfaces()
				assert.Loosely(t, n, should.HaveLength(0))
			})
		})

		t.Run("non-zero", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						NetworkInterface: []*config.NetworkInterface{
							{},
						},
					},
				}
				n := v.getNetworkInterfaces()
				assert.Loosely(t, n, should.HaveLength(1))
				assert.Loosely(t, n[0].AccessConfigs, should.HaveLength(0))
				assert.Loosely(t, n[0].Network, should.BeEmpty)
				assert.Loosely(t, n[0].StackType, should.BeEmpty)
			})

			t.Run("non-empty", func(t *testing.T) {
				t.Run("network and subnetwork", func(t *testing.T) {
					v := &VM{
						Attributes: config.VM{
							NetworkInterface: []*config.NetworkInterface{
								{
									AccessConfig: []*config.AccessConfig{},
									Network:      "network",
									Subnetwork:   "subnetwork",
								},
							},
						},
					}
					n := v.getNetworkInterfaces()
					assert.Loosely(t, n, should.HaveLength(1))
					assert.Loosely(t, n[0].AccessConfigs, should.BeNil)
					assert.Loosely(t, n[0].Network, should.Equal("network"))
					assert.Loosely(t, n[0].Subnetwork, should.Equal("subnetwork"))
				})

				t.Run("network", func(t *testing.T) {
					v := &VM{
						Attributes: config.VM{
							NetworkInterface: []*config.NetworkInterface{
								{
									AccessConfig: []*config.AccessConfig{},
									Network:      "network",
								},
							},
						},
					}
					n := v.getNetworkInterfaces()
					assert.Loosely(t, n, should.HaveLength(1))
					assert.Loosely(t, n[0].AccessConfigs, should.BeNil)
					assert.Loosely(t, n[0].Network, should.Equal("network"))
				})

				t.Run("subnetwork", func(t *testing.T) {
					v := &VM{
						Attributes: config.VM{
							NetworkInterface: []*config.NetworkInterface{
								{
									AccessConfig: []*config.AccessConfig{},
									Subnetwork:   "subnetwork",
								},
							},
						},
					}
					n := v.getNetworkInterfaces()
					assert.Loosely(t, n, should.HaveLength(1))
					assert.Loosely(t, n[0].AccessConfigs, should.BeNil)
					assert.Loosely(t, n[0].Subnetwork, should.Equal("subnetwork"))
				})

				t.Run("access configs", func(t *testing.T) {
					v := &VM{
						Attributes: config.VM{
							NetworkInterface: []*config.NetworkInterface{
								{
									AccessConfig: []*config.AccessConfig{
										{
											Type: config.AccessConfigType_ONE_TO_ONE_NAT,
										},
									},
								},
							},
						},
					}
					n := v.getNetworkInterfaces()
					assert.Loosely(t, n, should.HaveLength(1))
					assert.Loosely(t, n[0].AccessConfigs, should.HaveLength(1))
					assert.Loosely(t, n[0].AccessConfigs[0].Type, should.Equal("ONE_TO_ONE_NAT"))
				})

				t.Run("stack type", func(t *testing.T) {
					v := &VM{
						Attributes: config.VM{
							NetworkInterface: []*config.NetworkInterface{
								{
									StackType: "IPV4_IPV6",
								},
							},
						},
					}
					n := v.getNetworkInterfaces()
					assert.Loosely(t, n, should.HaveLength(1))
					assert.Loosely(t, n[0].StackType, should.Equal("IPV4_IPV6"))
				})
			})
		})
	})

	t.Run("getServiceAccounts", func(t *testing.T) {
		t.Run("zero", func(t *testing.T) {
			t.Run("nil", func(t *testing.T) {
				v := &VM{}
				s := v.getServiceAccounts()
				assert.Loosely(t, s, should.HaveLength(0))
			})

			t.Run("empty", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						ServiceAccount: []*config.ServiceAccount{},
					},
				}
				s := v.getServiceAccounts()
				assert.Loosely(t, s, should.HaveLength(0))
			})
		})

		t.Run("non-zero", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						ServiceAccount: []*config.ServiceAccount{
							{},
						},
					},
				}
				s := v.getServiceAccounts()
				assert.Loosely(t, s, should.HaveLength(1))
				assert.Loosely(t, s[0].Email, should.BeEmpty)
				assert.Loosely(t, s[0].Scopes, should.HaveLength(0))
			})

			t.Run("non-empty", func(t *testing.T) {
				t.Run("email", func(t *testing.T) {
					v := &VM{
						Attributes: config.VM{
							ServiceAccount: []*config.ServiceAccount{
								{
									Email: "email",
									Scope: []string{},
								},
							},
						},
					}
					s := v.getServiceAccounts()
					assert.Loosely(t, s, should.HaveLength(1))
					assert.Loosely(t, s[0].Email, should.Equal("email"))
					assert.Loosely(t, s[0].Scopes, should.HaveLength(0))
				})

				t.Run("scopes", func(t *testing.T) {
					v := &VM{
						Attributes: config.VM{
							ServiceAccount: []*config.ServiceAccount{
								{
									Scope: []string{
										"scope",
									},
								},
							},
						},
					}
					s := v.getServiceAccounts()
					assert.Loosely(t, s, should.HaveLength(1))
					assert.Loosely(t, s[0].Email, should.BeEmpty)
					assert.Loosely(t, s[0].Scopes, should.HaveLength(1))
					assert.Loosely(t, s[0].Scopes[0], should.Equal("scope"))
				})
			})
		})
	})

	t.Run("getScheduling", func(t *testing.T) {
		t.Run("zero", func(t *testing.T) {
			t.Run("nil", func(t *testing.T) {
				v := &VM{}
				s := v.getScheduling()
				assert.Loosely(t, s, should.BeNil)
			})

			t.Run("empty", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Scheduling: &config.Scheduling{
							NodeAffinity: []*config.NodeAffinity{},
						},
					},
				}
				s := v.getScheduling()
				assert.Loosely(t, s, should.BeNil)
			})
			t.Run("empty & Confidential", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						EnableConfidentialCompute: true,
					},
				}
				s := v.getScheduling()
				assert.Loosely(t, s, should.Match(&compute.Scheduling{
					NodeAffinities:    []*compute.SchedulingNodeAffinity{},
					OnHostMaintenance: "TERMINATE",
				}))
			})
			t.Run("empty & Terminatable", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						TerminateOnMaintenance: true,
					},
				}
				s := v.getScheduling()
				assert.Loosely(t, s, should.Match(&compute.Scheduling{
					NodeAffinities:    []*compute.SchedulingNodeAffinity{},
					OnHostMaintenance: "TERMINATE",
				}))
			})
			t.Run("empty & Confidential & Terminatable", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						EnableConfidentialCompute: true,
						TerminateOnMaintenance:    true,
					},
				}
				s := v.getScheduling()
				assert.Loosely(t, s, should.Match(&compute.Scheduling{
					NodeAffinities:    []*compute.SchedulingNodeAffinity{},
					OnHostMaintenance: "TERMINATE",
				}))
			})
		})

		t.Run("non-zero", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Scheduling: &config.Scheduling{
							NodeAffinity: []*config.NodeAffinity{
								{},
							},
						},
					},
				}
				s := v.getScheduling()
				assert.Loosely(t, s, should.NotBeNil)
				assert.Loosely(t, s.NodeAffinities, should.HaveLength(1))
				assert.Loosely(t, s.NodeAffinities[0].Key, should.BeEmpty)
				assert.Loosely(t, s.NodeAffinities[0].Operator, should.Equal("OPERATOR_UNSPECIFIED"))
				assert.Loosely(t, s.NodeAffinities[0].Values, should.HaveLength(0))
			})

			t.Run("non-empty", func(t *testing.T) {
				t.Run("key", func(t *testing.T) {
					v := &VM{
						Attributes: config.VM{
							Scheduling: &config.Scheduling{
								NodeAffinity: []*config.NodeAffinity{
									{
										Key: "node-affinity-key",
									},
								},
							},
						},
					}
					s := v.getScheduling()
					assert.Loosely(t, s.NodeAffinities, should.HaveLength(1))
					assert.Loosely(t, s.NodeAffinities[0].Key, should.Equal("node-affinity-key"))
				})
				t.Run("operator", func(t *testing.T) {
					v := &VM{
						Attributes: config.VM{
							Scheduling: &config.Scheduling{
								NodeAffinity: []*config.NodeAffinity{
									{
										Operator: config.NodeAffinityOperator_IN,
									},
								},
							},
						},
					}
					s := v.getScheduling()
					assert.Loosely(t, s.NodeAffinities, should.HaveLength(1))
					assert.Loosely(t, s.NodeAffinities[0].Operator, should.Equal("IN"))
				})
				t.Run("values", func(t *testing.T) {
					v := &VM{
						Attributes: config.VM{
							Scheduling: &config.Scheduling{
								NodeAffinity: []*config.NodeAffinity{
									{
										Values: []string{"node-affinity-value"},
									},
								},
							},
						},
					}
					s := v.getScheduling()
					assert.Loosely(t, s.NodeAffinities, should.HaveLength(1))
					assert.Loosely(t, s.NodeAffinities[0].Values, should.HaveLength(1))
					assert.Loosely(t, s.NodeAffinities[0].Values[0], should.Equal("node-affinity-value"))
				})
				t.Run("not-empty other cases", func(t *testing.T) {
					inScheduling := &config.Scheduling{
						NodeAffinity: []*config.NodeAffinity{{Key: "node-affinity-key"}},
					}
					t.Run("Confidential", func(t *testing.T) {
						v := &VM{
							Attributes: config.VM{
								Scheduling:                inScheduling,
								EnableConfidentialCompute: true,
							},
						}
						s := v.getScheduling()
						assert.Loosely(t, s.NodeAffinities, should.HaveLength(1))
						assert.Loosely(t, s.NodeAffinities[0].Key, should.Equal("node-affinity-key"))
						assert.Loosely(t, s.OnHostMaintenance, should.Equal("TERMINATE"))
					})
					t.Run("Terminatable", func(t *testing.T) {
						v := &VM{
							Attributes: config.VM{
								Scheduling:             inScheduling,
								TerminateOnMaintenance: true,
							},
						}
						s := v.getScheduling()
						assert.Loosely(t, s.NodeAffinities, should.HaveLength(1))
						assert.Loosely(t, s.NodeAffinities[0].Key, should.Equal("node-affinity-key"))
						assert.Loosely(t, s.OnHostMaintenance, should.Equal("TERMINATE"))
					})
					t.Run("Confidential & Terminatable", func(t *testing.T) {
						v := &VM{
							Attributes: config.VM{
								Scheduling:                inScheduling,
								EnableConfidentialCompute: true,
								TerminateOnMaintenance:    true,
							},
						}
						s := v.getScheduling()
						assert.Loosely(t, s.NodeAffinities, should.HaveLength(1))
						assert.Loosely(t, s.NodeAffinities[0].Key, should.Equal("node-affinity-key"))
						assert.Loosely(t, s.OnHostMaintenance, should.Equal("TERMINATE"))
					})
				})
			})
		})
	})

	t.Run("getShieldedInstanceConfig", func(t *testing.T) {
		t.Run("zero", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				v := &VM{}
				c := v.getShieldedInstanceConfig()
				assert.Loosely(t, c, should.BeNil)
			})
		})
		t.Run("non-zero", func(t *testing.T) {
			t.Run("disableIntegrityMonitoring", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						DisableIntegrityMonitoring: true,
					},
				}
				c := v.getShieldedInstanceConfig()
				assert.Loosely(t, c, should.Match(&compute.ShieldedInstanceConfig{
					EnableIntegrityMonitoring: false,
					EnableSecureBoot:          false,
					EnableVtpm:                true,
				}))
			})
			t.Run("enableSecureBoot", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						EnableSecureBoot: true,
					},
				}
				c := v.getShieldedInstanceConfig()
				assert.Loosely(t, c, should.Match(&compute.ShieldedInstanceConfig{
					EnableIntegrityMonitoring: true,
					EnableSecureBoot:          true,
					EnableVtpm:                true,
				}))
			})
			t.Run("disablevTPM", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						DisableVtpm: true,
					},
				}
				c := v.getShieldedInstanceConfig()
				assert.Loosely(t, c, should.Match(&compute.ShieldedInstanceConfig{
					EnableIntegrityMonitoring: true,
					EnableSecureBoot:          false,
					EnableVtpm:                false,
				}))
			})
		})
	})

	t.Run("getTags", func(t *testing.T) {
		t.Run("zero", func(t *testing.T) {
			t.Run("nil", func(t *testing.T) {
				v := &VM{}
				tags := v.getTags()
				assert.Loosely(t, tags, should.BeNil)
			})

			t.Run("empty", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Tag: []string{},
					},
				}
				tags := v.getTags()
				assert.Loosely(t, tags, should.BeNil)
			})
		})

		t.Run("non-zero", func(t *testing.T) {
			v := &VM{
				Attributes: config.VM{
					Tag: []string{
						"tag",
					},
				},
			}
			tags := v.getTags()
			assert.Loosely(t, tags.Items, should.HaveLength(1))
			assert.Loosely(t, tags.Items[0], should.Equal("tag"))
		})
	})

	t.Run("GetLabels", func(t *testing.T) {
		t.Run("zero", func(t *testing.T) {
			t.Run("nil", func(t *testing.T) {
				v := &VM{}
				l := v.getLabels()
				assert.Loosely(t, l, should.BeEmpty)
			})

			t.Run("empty", func(t *testing.T) {
				v := &VM{
					Attributes: config.VM{
						Label: map[string]string{},
					},
				}
				l := v.getLabels()
				assert.Loosely(t, l, should.BeEmpty)
			})
		})

		t.Run("non-zero", func(t *testing.T) {
			v := &VM{
				Attributes: config.VM{
					Label: map[string]string{"key1": "value1"},
				},
			}
			l := v.getLabels()
			assert.Loosely(t, l, should.HaveLength(1))
			assert.Loosely(t, l, should.ContainKey("key1"))
			assert.Loosely(t, l["key1"], should.Equal("value1"))
		})
	})

	t.Run("GetInstance", func(t *testing.T) {
		t.Run("empty", func(t *testing.T) {
			v := &VM{}
			i := v.GetInstance().Stable
			assert.Loosely(t, i.Disks, should.HaveLength(0))
			assert.Loosely(t, i.DisplayDevice, should.BeNil)
			assert.Loosely(t, i.MachineType, should.BeEmpty)
			assert.Loosely(t, i.Metadata, should.BeNil)
			assert.Loosely(t, i.MinCpuPlatform, should.BeEmpty)
			assert.Loosely(t, i.NetworkInterfaces, should.HaveLength(0))
			assert.Loosely(t, i.Scheduling, should.BeNil)
			assert.Loosely(t, i.ServiceAccounts, should.BeNil)
			assert.Loosely(t, i.ShieldedInstanceConfig, should.BeNil)
			assert.Loosely(t, i.Tags, should.BeNil)
			assert.Loosely(t, i.Labels, should.BeNil)
			assert.Loosely(t, i.ForceSendFields, should.BeNil)
		})

		t.Run("non-empty", func(t *testing.T) {
			v := &VM{
				Attributes: config.VM{
					Disk: []*config.Disk{
						{
							Image: "image",
							Size:  100,
						},
					},
					EnableDisplay:    true,
					EnableSecureBoot: true,
					MachineType:      "type",
					MinCpuPlatform:   "plat",
					NetworkInterface: []*config.NetworkInterface{
						{
							AccessConfig: []*config.AccessConfig{
								{},
							},
							Network: "network",
						},
					},
					Scheduling: &config.Scheduling{
						NodeAffinity: []*config.NodeAffinity{
							{},
						},
					},
					ForceSendFields: []string{
						"a",
						"b",
						"c",
					},
					NullFields: []string{
						"e",
					},
				},
			}
			i := v.GetInstance().Stable
			assert.Loosely(t, i.Disks, should.HaveLength(1))
			assert.Loosely(t, i.DisplayDevice, should.NotBeNil)
			assert.Loosely(t, i.MachineType, should.Equal("type"))
			assert.Loosely(t, i.Metadata, should.BeNil)
			assert.Loosely(t, i.MinCpuPlatform, should.Equal("plat"))
			assert.Loosely(t, i.NetworkInterfaces, should.HaveLength(1))
			assert.Loosely(t, i.ServiceAccounts, should.BeNil)
			assert.Loosely(t, i.Scheduling, should.NotBeNil)
			assert.Loosely(t, i.Scheduling.NodeAffinities, should.HaveLength(1))
			assert.Loosely(t, i.ShieldedInstanceConfig, should.NotBeNil)
			assert.Loosely(t, i.Tags, should.BeNil)
			assert.Loosely(t, i.Labels, should.BeNil)
			assert.Loosely(t, i.ForceSendFields, should.NotBeNil)
			assert.Loosely(t, i.NullFields, should.NotBeNil)
		})
	})
}

// TestGetInstanceReturnsAlpha tests the conversion of various input VMs to the
// alpha GCP API.
func TestGetInstanceReturnsAlpha(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		input  *VM
		output *computealpha.Instance
	}{
		{
			name: "only alpha",
			input: &VM{
				Attributes: config.VM{
					GcpChannel: config.GCPChannel_GCP_CHANNEL_ALPHA,
				},
			},
			output: &computealpha.Instance{},
		},
		{
			name: "hostname",
			input: &VM{
				Hostname: "awesome-host",
				Attributes: config.VM{
					GcpChannel: config.GCPChannel_GCP_CHANNEL_ALPHA,
				},
			},
			output: &computealpha.Instance{
				Name: "awesome-host",
			},
		},
		{
			name: "display device",
			input: &VM{
				Attributes: config.VM{
					GcpChannel:    config.GCPChannel_GCP_CHANNEL_ALPHA,
					EnableDisplay: true,
				},
			},
			output: &computealpha.Instance{
				DisplayDevice: &computealpha.DisplayDevice{
					EnableDisplay: true,
				},
			},
		},
		{
			name: "network interface stack type",
			input: &VM{
				Attributes: config.VM{
					GcpChannel: config.GCPChannel_GCP_CHANNEL_ALPHA,
					NetworkInterface: []*config.NetworkInterface{
						{
							StackType: "IPV4_IPV6",
						},
					},
				},
			},
			output: &computealpha.Instance{
				NetworkInterfaces: []*computealpha.NetworkInterface{
					{
						StackType: "IPV4_IPV6",
					},
				},
			},
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			expected := tt.output
			actual := tt.input.GetInstance().Alpha

			if diff := cmp.Diff(expected, actual, protocmp.Transform()); diff != "" {
				t.Errorf("unexpected diff (-want +got): %s", diff)
			}
		})
	}
}

// LegacyConfigV1 is the type of an old Config struct.
// This type is used to ensure that the current (as of 2023-09-25) struct and
// the former version are compatible within datastore, i.e. records can be written
// or read with the old or new schema.
type LegacyConfigV1 struct {
	_extra datastore.PropertyMap `gae:"-,extra"`
	_kind  string                `gae:"$kind,Config"`
	ID     string                `gae:"$id"`
	Config config.Config         `gae:"binary_config,noindex"`
}

// TestReadLegacyConfigV1AsConfig tests writing a record to in-memory datastore as a
// LegacyConfigV1 and reading it out as a Config.
//
// This test is more valuable than just being a leaf test.
// Basically, the old Config field, which is a config.Config not a *config.Config,
// copies mutex fields inside a proto. We are getting rid of this by changing the type
// of the field to be a pointer and changing some of the annotations.
//
// This kind of schema change should be transparent and harmless, but I don't know that for sure.
//
// This test's purpose is to catch problems with updating datastore schemas in go projects, so
// if we encounter a problem in prod, we will go back and update this test in such a way that it
// would have caught the issue.
func TestReadLegacyConfigV1AsConfig(t *testing.T) {
	t.Parallel()
	ctx := memory.Use(context.Background())
	input := &LegacyConfigV1{
		ID: "a",
		Config: config.Config{
			Swarming: "ed18ba13-bfe7-46bc-ae77-77ec70f2c22c",
		},
	}
	output := &Config{
		ID: "a",
		Config: &config.Config{
			Swarming: "ed18ba13-bfe7-46bc-ae77-77ec70f2c22c",
		},
	}

	if err := datastore.Put(ctx, input); err != nil {
		t.Errorf("error when inserting record to datastore: %s", err)
	}

	expected := output
	actual := &Config{
		ID: "a",
	}
	if err := datastore.Get(ctx, actual); err != nil {
		t.Errorf("error when retrieving record from datastore: %s", err)
	}

	if diff := cmp.Diff(expected, actual, protocmp.Transform(), cmpopts.IgnoreUnexported(Config{})); diff != "" {
		t.Errorf("unexpected diff (-want +got): %s", diff)
	}
}
