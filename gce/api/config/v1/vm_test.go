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

func TestVM(t *testing.T) {
	t.Parallel()

	t.Run("SetZone", func(t *testing.T) {
		t.Run("no replacement", func(t *testing.T) {
			vm := &VM{
				Disk: []*Disk{
					{
						Type: "zones/zone/diskTypes/type",
					},
				},
				MachineType: "type",
			}
			vm.SetZone("zone")
			assert.Loosely(t, vm.Disk[0].Type, should.Equal("zones/zone/diskTypes/type"))
			assert.Loosely(t, vm.MachineType, should.Equal("type"))
			assert.Loosely(t, vm.Zone, should.Equal("zone"))
		})

		t.Run("replacement", func(t *testing.T) {
			t.Run("disk type", func(t *testing.T) {
				vm := &VM{
					Disk: []*Disk{
						{
							Type: "zones/{{.Zone}}/diskTypes/type",
						},
					},
					MachineType: "type",
				}
				vm.SetZone("zone")
				assert.Loosely(t, vm.Disk[0].Type, should.Equal("zones/zone/diskTypes/type"))
				assert.Loosely(t, vm.MachineType, should.Equal("type"))
				assert.Loosely(t, vm.Zone, should.Equal("zone"))
			})

			t.Run("machine type", func(t *testing.T) {
				vm := &VM{
					Disk: []*Disk{
						{
							Type: "zones/zone/diskTypes/type",
						},
					},
					MachineType: "{{.Zone}}/type",
				}
				vm.SetZone("zone")
				assert.Loosely(t, vm.Disk[0].Type, should.Equal("zones/zone/diskTypes/type"))
				assert.Loosely(t, vm.MachineType, should.Equal("zone/type"))
				assert.Loosely(t, vm.Zone, should.Equal("zone"))
			})

			t.Run("multiple", func(t *testing.T) {
				vm := &VM{
					Disk: []*Disk{
						{
							Type: "zones/{{.Zone}}/diskTypes/type-1",
						},
						{
							Type: "zones/{{.Zone}}/diskTypes/type-2",
						},
					},
					FallbackZones: []string{"us-central1-a"},
					MachineType:   "{{.Zone}}/type",
				}
				vm.SetZone("zone")
				assert.Loosely(t, vm.Disk[0].Type, should.Equal("zones/zone/diskTypes/type-1"))
				assert.Loosely(t, vm.Disk[1].Type, should.Equal("zones/zone/diskTypes/type-2"))
				assert.Loosely(t, vm.FallbackZones, should.BeNil)
				assert.Loosely(t, vm.MachineType, should.Equal("zone/type"))
				assert.Loosely(t, vm.Zone, should.Equal("zone"))
			})
		})
	})

	t.Run("Validate", func(t *testing.T) {
		t.Run("invalid", func(t *testing.T) {
			t.Run("empty", func(t *testing.T) {
				c := &validation.Context{Context: context.Background()}
				vm := &VM{}
				vm.Validate(c, true)
				err := c.Finalize().(*validation.Error).Errors
				assert.Loosely(t, err, should.UnwrapToErrStringLike("at least one disk is required"))
				assert.Loosely(t, err, should.UnwrapToErrStringLike("machine type is required"))
				assert.Loosely(t, err, should.UnwrapToErrStringLike("at least one network interface is required"))
				assert.Loosely(t, err, should.UnwrapToErrStringLike("project is required"))
				assert.Loosely(t, err, should.UnwrapToErrStringLike("zone is required"))
			})

			t.Run("metadata", func(t *testing.T) {
				t.Run("format", func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					vm := &VM{
						Metadata: []*Metadata{
							{},
						},
					}
					vm.Validate(c, true)
					err := c.Finalize().(*validation.Error).Errors
					assert.Loosely(t, err, should.UnwrapToErrStringLike("metadata from text must be in key:value form"))
				})

				t.Run("file", func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					vm := &VM{
						Metadata: []*Metadata{
							{
								Metadata: &Metadata_FromFile{
									FromFile: "key:file",
								},
							},
						},
					}
					vm.Validate(c, true)
					err := c.Finalize().(*validation.Error).Errors
					assert.Loosely(t, err, should.UnwrapToErrStringLike("metadata from text must be in key:value form"))
				})
			})

			t.Run("fallback zones", func(t *testing.T) {
				baseVM := func() *VM {
					return &VM{
						Disk: []*Disk{
							{
								Image: "global/images/image",
								Type:  "zones/{{.Zone}}/diskTypes/type",
							},
						},
						MachineType: "zones/{{.Zone}}/machineTypes/type",
						NetworkInterface: []*NetworkInterface{
							{},
						},
						Project: "project",
						Zone:    "us-central1-c",
					}
				}

				t.Run("too many", func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					vm := baseVM()
					vm.FallbackZones = []string{
						"us-central1-a",
						"us-central1-b",
						"us-central1-f",
						"us-central1-d",
					}
					vm.Validate(c, true)
					err := c.Finalize().(*validation.Error).Errors
					assert.Loosely(t, err, should.UnwrapToErrStringLike("at most 3 fallback zones are allowed, got 4"))
				})

				t.Run("empty entry", func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					vm := baseVM()
					vm.FallbackZones = []string{""}
					vm.Validate(c, true)
					err := c.Finalize().(*validation.Error).Errors
					assert.Loosely(t, err, should.UnwrapToErrStringLike("fallback zone 0 cannot be empty"))
				})

				t.Run("same as primary", func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					vm := baseVM()
					vm.FallbackZones = []string{"us-central1-c"}
					vm.Validate(c, true)
					err := c.Finalize().(*validation.Error).Errors
					assert.Loosely(t, err, should.UnwrapToErrStringLike(`fallback zone "us-central1-c" cannot be the same as primary zone "us-central1-c"`))
				})

				t.Run("different region", func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					vm := baseVM()
					vm.FallbackZones = []string{"us-east1-b"}
					vm.Validate(c, true)
					err := c.Finalize().(*validation.Error).Errors
					assert.Loosely(t, err, should.UnwrapToErrStringLike(`fallback zone "us-east1-b" must be in the same region as primary zone "us-central1-c" ("us-central1")`))
				})

				t.Run("duplicate", func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					vm := baseVM()
					vm.FallbackZones = []string{"us-central1-a", "us-central1-a"}
					vm.Validate(c, true)
					err := c.Finalize().(*validation.Error).Errors
					assert.Loosely(t, err, should.UnwrapToErrStringLike(`duplicate fallback zone "us-central1-a"`))
				})

				t.Run("machine type missing template", func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					vm := baseVM()
					vm.FallbackZones = []string{"us-central1-a"}
					vm.MachineType = "zones/us-central1-c/machineTypes/type"
					vm.Validate(c, true)
					err := c.Finalize().(*validation.Error).Errors
					assert.Loosely(t, err, should.UnwrapToErrStringLike(`machine type "zones/us-central1-c/machineTypes/type" must contain {{.Zone}} template when fallback_zones is set`))
				})

				t.Run("disk type missing template", func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					vm := baseVM()
					vm.FallbackZones = []string{"us-central1-a"}
					vm.Disk[0].Type = "zones/us-central1-c/diskTypes/type"
					vm.Validate(c, true)
					err := c.Finalize().(*validation.Error).Errors
					assert.Loosely(t, err, should.UnwrapToErrStringLike(`disk 0 type "zones/us-central1-c/diskTypes/type" must contain {{.Zone}} template when fallback_zones is set`))
				})
			})

			t.Run("enable_display", func(t *testing.T) {
				baseVM := func() *VM {
					return &VM{
						Disk: []*Disk{
							{
								Image: "global/images/image",
								Type:  "zones/{{.Zone}}/diskTypes/type",
							},
						},
						EnableDisplay: true,
						MachineType:   "zones/{{.Zone}}/machineTypes/n2-standard-8",
						NetworkInterface: []*NetworkInterface{
							{},
						},
						Project: "project",
						Zone:    "us-central1-c",
					}
				}

				t.Run("arm machine type", func(t *testing.T) {
					for _, mt := range []string{
						"zones/{{.Zone}}/machineTypes/t2a-standard-8",
						"zones/{{.Zone}}/machineTypes/c3a-standard-8",
						"zones/{{.Zone}}/machineTypes/c4a-standard-16",
						"zones/{{.Zone}}/machineTypes/e4a-standard-8",
						"zones/{{.Zone}}/machineTypes/c5a-standard-8",
						"zones/{{.Zone}}/machineTypes/n4a-standard-8",
						"zones/{{.Zone}}/machineTypes/n5a-standard-8",
						"zones/{{.Zone}}/machineTypes/a4x-highgpu-4g",
						" zones/{{.Zone}}/machineTypes/C4A-Standard-16 ",
					} {
						sub := &validation.Context{Context: context.Background()}
						vm := baseVM()
						vm.MachineType = mt
						vm.Validate(sub, true)
						err := sub.Finalize().(*validation.Error).Errors
						assert.Loosely(t, err, should.UnwrapToErrStringLike(`enable_display is not supported with Arm machine type`))
					}
				})

				t.Run("bare-metal machine type", func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					vm := baseVM()
					vm.MachineType = "zones/{{.Zone}}/machineTypes/c3-metal"
					vm.Validate(c, true)
					err := c.Finalize().(*validation.Error).Errors
					assert.Loosely(t, err, should.UnwrapToErrStringLike(`enable_display is not supported with bare-metal machine type "zones/{{.Zone}}/machineTypes/c3-metal"`))
				})

				t.Run("gpu machine type", func(t *testing.T) {
					for _, mt := range []string{
						"zones/{{.Zone}}/machineTypes/a2-highgpu-1g",
						"zones/{{.Zone}}/machineTypes/a3-highgpu-8g",
						"zones/{{.Zone}}/machineTypes/a4-highgpu-8g",
						"zones/{{.Zone}}/machineTypes/g2-standard-4",
						"zones/{{.Zone}}/machineTypes/g4-standard-48",
					} {
						sub := &validation.Context{Context: context.Background()}
						vm := baseVM()
						vm.MachineType = mt
						vm.Validate(sub, true)
						err := sub.Finalize().(*validation.Error).Errors
						assert.Loosely(t, err, should.UnwrapToErrStringLike(`enable_display is not supported with GPU machine type`))
					}
				})

				t.Run("sandy bridge cpu platform", func(t *testing.T) {
					for _, cpu := range []string{
						"Intel Sandy Bridge",
						"sandybridge",
						"intel-sandybridge",
						" Intel-SandyBridge ",
					} {
						sub := &validation.Context{Context: context.Background()}
						vm := baseVM()
						vm.MachineType = "zones/{{.Zone}}/machineTypes/n1-standard-8"
						vm.MinCpuPlatform = cpu
						vm.Validate(sub, true)
						err := sub.Finalize().(*validation.Error).Errors
						assert.Loosely(t, err, should.UnwrapToErrStringLike(`enable_display is not supported with min_cpu_platform`))
					}
				})

				t.Run("confidential compute", func(t *testing.T) {
					c := &validation.Context{Context: context.Background()}
					vm := baseVM()
					vm.EnableConfidentialCompute = true
					vm.Validate(c, true)
					err := c.Finalize().(*validation.Error).Errors
					assert.Loosely(t, err, should.UnwrapToErrStringLike(`enable_display is not supported with enable_confidential_compute`))
				})
			})
		})

		t.Run("valid", func(t *testing.T) {
			newValidVM := func() *VM {
				return &VM{
					Disk: []*Disk{
						{
							Image: "global/images/image",
							Type:  "zones/{{.Zone}}/diskTypes/type",
						},
					},
					MachineType: "zones/{{.Zone}}/machineTypes/type",
					Metadata: []*Metadata{
						{
							Metadata: &Metadata_FromText{
								FromText: "key:value",
							},
						},
					},
					NetworkInterface: []*NetworkInterface{
						{},
					},
					Project: "project",
					Zone:    "zone",
				}
			}

			c := &validation.Context{Context: context.Background()}
			vm := newValidVM()
			vm.Validate(c, true)
			assert.Loosely(t, c.Finalize(), should.BeNil)

			t.Run("with fallback zones", func(t *testing.T) {
				c := &validation.Context{Context: context.Background()}
				vm := newValidVM()
				vm.Zone = "us-central1-c"
				vm.FallbackZones = []string{"us-central1-a", "us-central1-b", "us-central1-f"}
				vm.Validate(c, true)
				assert.Loosely(t, c.Finalize(), should.BeNil)

				vm.SetZone("us-central1-a")
				vm.Validate(c, true)
				assert.Loosely(t, c.Finalize(), should.BeNil)
			})

			t.Run("with enable_display", func(t *testing.T) {
				c := &validation.Context{Context: context.Background()}
				vm := newValidVM()
				vm.EnableDisplay = true
				vm.MachineType = "zones/{{.Zone}}/machineTypes/n2-standard-8"
				vm.MinCpuPlatform = "Intel Ice Lake"
				vm.Validate(c, true)
				assert.Loosely(t, c.Finalize(), should.BeNil)
			})

			t.Run("arm without enable_display", func(t *testing.T) {
				c := &validation.Context{Context: context.Background()}
				vm := newValidVM()
				vm.EnableDisplay = false
				vm.MachineType = "zones/{{.Zone}}/machineTypes/c4a-standard-16"
				vm.Validate(c, true)
				assert.Loosely(t, c.Finalize(), should.BeNil)
			})
		})
	})
}
