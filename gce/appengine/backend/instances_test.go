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
	"net/http"
	"reflect"
	"testing"
	"time"

	"google.golang.org/api/compute/v1"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"

	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/common/tsmon"
	"go.chromium.org/luci/gae/filter/featureBreaker"
	"go.chromium.org/luci/gae/impl/memory"
	"go.chromium.org/luci/gae/service/datastore"
	"go.chromium.org/luci/server/tq"
	"go.chromium.org/luci/server/tq/tqtesting"

	"go.chromium.org/luci/gce/api/tasks/v1"
	"go.chromium.org/luci/gce/appengine/backend/internal/metrics"
	"go.chromium.org/luci/gce/appengine/model"
	"go.chromium.org/luci/gce/appengine/testing/roundtripper"
)

func TestCreate(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *roundtripper.JSONRoundTripper) {
		t.Helper()
		dsp := &tq.Dispatcher{}
		registerTasks(dsp)
		rt := &roundtripper.JSONRoundTripper{}
		gce, err := compute.New(&http.Client{Transport: rt})
		assert.Loosely(t, err, should.BeNil)
		c, _ := tsmon.WithDummyInMemory(memory.Use(context.Background()))
		c, _ = tq.TestingContext(c, dsp)
		c = withCompute(withDispatcher(c, dsp), ComputeService{Stable: gce})
		return c, rt
	}

	t.Run("invalid", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			c, _ := setup(t)
			err := createInstance(c, nil)
			assert.Loosely(t, err, should.ErrLike("unexpected payload"))
		})

		t.Run("empty", func(t *testing.T) {
			c, _ := setup(t)
			err := createInstance(c, &tasks.CreateInstance{})
			assert.Loosely(t, err, should.ErrLike("ID is required"))
		})

		t.Run("datastore error", func(t *testing.T) {
			c, _ := setup(t)
			c, fb := featureBreaker.FilterRDS(c, nil)
			fb.BreakFeatures(errors.New("datastore unavailable"), "GetMulti")
			err := createInstance(c, &tasks.CreateInstance{
				Id: "id",
			})
			assert.Loosely(t, err, should.ErrLike("failed to fetch VM"))
			assert.Loosely(t, err, should.ErrLike("datastore unavailable"))
		})
	})

	t.Run("valid", func(t *testing.T) {
		t.Run("missing", func(t *testing.T) {
			c, _ := setup(t)
			err := createInstance(c, &tasks.CreateInstance{
				Id: "id",
			})
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run("exists", func(t *testing.T) {
			c, _ := setup(t)
			datastore.Put(c, &model.VM{
				ID:       "id",
				Hostname: "name",
				URL:      "url",
			})
			err := createInstance(c, &tasks.CreateInstance{
				Id: "id",
			})
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run("drained", func(t *testing.T) {
			c, rt := setup(t)
			rt.Handler = func(req any) (int, any) {
				inst, ok := req.(*compute.Instance)
				assert.Loosely(t, ok, should.BeTrue)
				assert.Loosely(t, inst.Name, should.Equal("name"))
				return http.StatusOK, &compute.Operation{}
			}
			rt.Type = reflect.TypeOf(compute.Instance{})
			datastore.Put(c, &model.VM{
				ID:       "id",
				Drained:  true,
				Hostname: "name",
			})
			err := createInstance(c, &tasks.CreateInstance{
				Id: "id",
			})
			assert.Loosely(t, err, should.BeNil)
		})

		t.Run("error", func(t *testing.T) {
			t.Run("http", func(t *testing.T) {
				t.Run("transient", func(t *testing.T) {
					c, rt := setup(t)
					rt.Handler = func(req any) (int, any) {
						return http.StatusInternalServerError, nil
					}
					rt.Type = reflect.TypeOf(compute.Instance{})
					datastore.Put(c, &model.VM{
						ID:       "id",
						Hostname: "name",
					})
					err := createInstance(c, &tasks.CreateInstance{
						Id: "id",
					})
					assert.Loosely(t, err, should.ErrLike("transiently failed to create instance"))
					v := &model.VM{
						ID: "id",
					}
					assert.Loosely(t, datastore.Get(c, v), should.BeNil)
					assert.Loosely(t, v.Hostname, should.Equal("name"))
				})

				t.Run("permanent", func(t *testing.T) {
					c, rt := setup(t)
					rt.Handler = func(req any) (int, any) {
						return http.StatusConflict, nil
					}
					rt.Type = reflect.TypeOf(compute.Instance{})
					datastore.Put(c, &model.VM{
						ID:       "id",
						Hostname: "name",
					})
					err := createInstance(c, &tasks.CreateInstance{
						Id: "id",
					})
					assert.Loosely(t, err, should.ErrLike("failed to create instance"))
					v := &model.VM{
						ID: "id",
					}
					assert.Loosely(t, datastore.Get(c, v), should.Equal(datastore.ErrNoSuchEntity))
				})
			})

			t.Run("operation", func(t *testing.T) {
				c, rt := setup(t)
				rt.Handler = func(req any) (int, any) {
					return http.StatusOK, &compute.Operation{
						Error: &compute.OperationError{
							Errors: []*compute.OperationErrorErrors{
								{},
							},
						},
					}
				}
				rt.Type = reflect.TypeOf(compute.Instance{})
				datastore.Put(c, &model.VM{
					ID:       "id",
					Hostname: "name",
				})
				err := createInstance(c, &tasks.CreateInstance{
					Id: "id",
				})
				assert.Loosely(t, err, should.ErrLike("failed to create instance"))
				v := &model.VM{
					ID: "id",
				}
				assert.Loosely(t, datastore.Get(c, v), should.Equal(datastore.ErrNoSuchEntity))
			})
		})

		t.Run("created", func(t *testing.T) {
			confFields := []any{"", "", "", "", "name"}
			setupCreated := func(t *testing.T) (context.Context, *roundtripper.JSONRoundTripper) {
				t.Helper()
				c, rt := setup(t)
				assert.Loosely(t, tsmon.Store(c).Get(c, metrics.CreatedInstanceChecked, confFields), should.BeNil)
				return c, rt
			}

			t.Run("pending", func(t *testing.T) {
				c, rt := setupCreated(t)
				rt.Handler = func(req any) (int, any) {
					inst, ok := req.(*compute.Instance)
					assert.Loosely(t, ok, should.BeTrue)
					assert.Loosely(t, inst.Name, should.Equal("name"))
					return http.StatusOK, &compute.Operation{}
				}
				rt.Type = reflect.TypeOf(compute.Instance{})
				datastore.Put(c, &model.VM{
					ID:       "id",
					Hostname: "name",
				})
				err := createInstance(c, &tasks.CreateInstance{
					Id: "id",
				})
				assert.Loosely(t, err, should.BeNil)
				v := &model.VM{
					ID: "id",
				}
				assert.Loosely(t, datastore.Get(c, v), should.BeNil)
				assert.Loosely(t, v.Created, should.BeZero)
				assert.Loosely(t, v.URL, should.BeEmpty)
			})

			t.Run("done", func(t *testing.T) {
				c, rt := setupCreated(t)
				s := tsmon.Store(c)
				rt.Handler = func(req any) (int, any) {
					switch rt.Type {
					case reflect.TypeOf(compute.Instance{}):
						// First call, to create the instance.
						inst, ok := req.(*compute.Instance)
						assert.Loosely(t, ok, should.BeTrue)
						assert.Loosely(t, inst.Name, should.Equal("name"))
						rt.Type = reflect.TypeOf(map[string]string{})
						return http.StatusOK, &compute.Operation{
							EndTime:    "2018-12-14T15:07:48.200-08:00",
							Status:     "DONE",
							TargetLink: "url",
						}
					default:
						// Second call, to check the reason for the conflict.
						// This request should have no body.
						assert.Loosely(t, *(req.(*map[string]string)), should.HaveLength(0))
						return http.StatusOK, &compute.Instance{
							CreationTimestamp: "2018-12-14T15:07:48.200-08:00",
							NetworkInterfaces: []*compute.NetworkInterface{
								{
									NetworkIP: "0.0.0.1",
								},
								{
									AccessConfigs: []*compute.AccessConfig{
										{
											NatIP: "2.0.0.0",
										},
									},
									NetworkIP: "0.0.0.2",
								},
								{
									AccessConfigs: []*compute.AccessConfig{
										{
											NatIP: "3.0.0.0",
										},
										{
											NatIP: "3.0.0.1",
										},
									},
									NetworkIP: "0.0.0.3",
								},
							},
							SelfLink: "url",
						}
					}
				}
				rt.Type = reflect.TypeOf(compute.Instance{})
				datastore.Put(c, &model.VM{
					ID:       "id",
					Hostname: "name",
				})
				err := createInstance(c, &tasks.CreateInstance{
					Id: "id",
				})
				assert.Loosely(t, err, should.BeNil)
				v := &model.VM{
					ID: "id",
				}
				assert.Loosely(t, datastore.Get(c, v), should.BeNil)
				assert.Loosely(t, v.Created, should.NotEqual(0))
				assert.Loosely(t, v.NetworkInterfaces, should.Match([]model.NetworkInterface{
					{
						InternalIP: "0.0.0.1",
					},
					{
						ExternalIP: "2.0.0.0",
						InternalIP: "0.0.0.2",
					},
					{
						ExternalIP: "3.0.0.0",
						InternalIP: "0.0.0.3",
					},
				}))
				assert.Loosely(t, v.URL, should.Equal("url"))
				assert.Loosely(t, s.Get(c, metrics.CreatedInstanceChecked, confFields), should.Equal(1))
			})
		})
	})
}

func TestDestroyInstance(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *tqtesting.Scheduler, *roundtripper.JSONRoundTripper) {
		t.Helper()
		dsp := &tq.Dispatcher{}
		registerTasks(dsp)
		rt := &roundtripper.JSONRoundTripper{}
		gce, err := compute.New(&http.Client{Transport: rt})
		assert.Loosely(t, err, should.BeNil)
		c, sched := tq.TestingContext(memory.Use(context.Background()), dsp)
		c = withCompute(withDispatcher(c, dsp), ComputeService{Stable: gce})
		return c, sched, rt
	}

	t.Run("invalid", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			c, sched, _ := setup(t)
			err := destroyInstance(c, nil)
			assert.Loosely(t, err, should.ErrLike("unexpected payload"))
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})

		t.Run("empty", func(t *testing.T) {
			c, sched, _ := setup(t)
			err := destroyInstance(c, &tasks.DestroyInstance{})
			assert.Loosely(t, err, should.ErrLike("ID is required"))
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})

		t.Run("url", func(t *testing.T) {
			c, sched, _ := setup(t)
			err := destroyInstance(c, &tasks.DestroyInstance{
				Id: "id",
			})
			assert.Loosely(t, err, should.ErrLike("URL is required"))
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})
	})

	t.Run("valid", func(t *testing.T) {
		t.Run("missing", func(t *testing.T) {
			c, sched, _ := setup(t)
			err := destroyInstance(c, &tasks.DestroyInstance{
				Id:  "id",
				Url: "url",
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})

		t.Run("replaced", func(t *testing.T) {
			c, _, _ := setup(t)
			datastore.Put(c, &model.VM{
				ID:  "id",
				URL: "new",
			})
			err := destroyInstance(c, &tasks.DestroyInstance{
				Id:  "id",
				Url: "old",
			})
			assert.Loosely(t, err, should.BeNil)
			v := &model.VM{
				ID: "id",
			}
			assert.Loosely(t, datastore.Get(c, v), should.BeNil)
			assert.Loosely(t, v.URL, should.Equal("new"))
		})

		t.Run("stale lifetime", func(t *testing.T) {
			c, sched, _ := setup(t)
			assert.Loosely(t, datastore.Put(c, &model.VM{
				ID:      "id",
				URL:     "url",
				Created: 200,
			}), should.BeNil)
			err := destroyInstance(c, &tasks.DestroyInstance{
				Id:      "id",
				Url:     "url",
				Created: 100,
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
			v := &model.VM{ID: "id"}
			assert.Loosely(t, datastore.Get(c, v), should.BeNil)
			assert.Loosely(t, v.URL, should.Equal("url"))
		})

		t.Run("reimaging", func(t *testing.T) {
			c, sched, _ := setup(t)
			assert.Loosely(t, datastore.Put(c, &model.VM{
				ID:        "id",
				URL:       "url",
				Created:   100,
				Reimaging: 150,
			}), should.BeNil)
			err := destroyInstance(c, &tasks.DestroyInstance{
				Id:      "id",
				Url:     "url",
				Created: 100,
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
			v := &model.VM{ID: "id"}
			assert.Loosely(t, datastore.Get(c, v), should.BeNil)
			assert.Loosely(t, v.URL, should.Equal("url"))
		})

		t.Run("error", func(t *testing.T) {
			t.Run("forbidden", func(t *testing.T) {
				t.Run("missing_config_grace_period", func(t *testing.T) {
					c, sched, rt := setup(t)
					t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
					c, tc := testclock.UseTime(c, t0)
					rt.Handler = func(req any) (int, any) {
						return forbiddenJSONResponse("forbidden", "Required 'compute.instances.delete' permission")
					}
					assert.Loosely(t, datastore.Put(c, &model.VM{
						ID:       "id",
						Config:   "missing-cfg",
						URL:      "url",
						Hostname: "name",
						Created:  100,
					}), should.BeNil)
					task := &tasks.DestroyInstance{
						Id:      "id",
						Url:     "url",
						Created: 100,
					}
					// First attempt records ForbiddenSince and preserves the VM.
					err := destroyInstance(c, task)
					assert.Loosely(t, err, should.ErrLike("403"))
					assert.Loosely(t, sched.Tasks(), should.BeEmpty)
					v := &model.VM{ID: "id"}
					assert.Loosely(t, datastore.Get(c, v), should.BeNil)
					assert.Loosely(t, v.ForbiddenSince, should.Equal(t0.Unix()))

					// Within default 1h grace period, retries preserve the VM without resetting ForbiddenSince.
					tc.Add(30 * time.Minute)
					err = destroyInstance(c, task)
					assert.Loosely(t, err, should.ErrLike("403"))
					assert.Loosely(t, sched.Tasks(), should.BeEmpty)
					v = &model.VM{ID: "id"}
					assert.Loosely(t, datastore.Get(c, v), should.BeNil)
					assert.Loosely(t, v.ForbiddenSince, should.Equal(t0.Unix()))

					// Once default 1h grace period elapses, destroyInstance schedules deleteBot.
					tc.Add(30 * time.Minute)
					err = destroyInstance(c, task)
					assert.Loosely(t, err, should.BeNil)
					assert.Loosely(t, sched.Tasks(), should.HaveLength(1))
				})

				t.Run("missing_config_access_not_configured", func(t *testing.T) {
					c, sched, rt := setup(t)
					t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
					c, tc := testclock.UseTime(c, t0)
					rt.Handler = func(req any) (int, any) {
						return forbiddenJSONResponse("accessNotConfigured", "Compute Engine API has not been used")
					}
					assert.Loosely(t, datastore.Put(c, &model.VM{
						ID:       "id",
						Config:   "missing-cfg",
						URL:      "url",
						Hostname: "name",
						Created:  100,
					}), should.BeNil)
					task := &tasks.DestroyInstance{
						Id:      "id",
						Url:     "url",
						Created: 100,
					}
					assert.Loosely(t, destroyInstance(c, task), should.ErrLike("403"))
					assert.Loosely(t, sched.Tasks(), should.BeEmpty)

					tc.Add(59 * time.Minute)
					assert.Loosely(t, destroyInstance(c, task), should.ErrLike("403"))
					assert.Loosely(t, sched.Tasks(), should.BeEmpty)

					tc.Add(time.Minute)
					assert.Loosely(t, destroyInstance(c, task), should.BeNil)
					assert.Loosely(t, sched.Tasks(), should.HaveLength(1))
				})

				t.Run("restored_config_clears_forbidden_since", func(t *testing.T) {
					c, sched, rt := setup(t)
					t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
					c, _ = testclock.UseTime(c, t0)
					rt.Handler = func(req any) (int, any) {
						return forbiddenJSONResponse("forbidden", "Required 'compute.instances.delete' permission")
					}
					assert.Loosely(t, datastore.Put(c, &model.Config{ID: "restored-cfg"}), should.BeNil)
					assert.Loosely(t, datastore.Put(c, &model.VM{
						ID:             "id",
						Config:         "restored-cfg",
						URL:            "url",
						Hostname:       "name",
						Created:        100,
						ForbiddenSince: t0.Add(-2 * time.Hour).Unix(),
					}), should.BeNil)
					err := destroyInstance(c, &tasks.DestroyInstance{
						Id:      "id",
						Url:     "url",
						Created: 100,
					})
					assert.Loosely(t, err, should.ErrLike("403"))
					assert.Loosely(t, sched.Tasks(), should.BeEmpty)
					v := &model.VM{ID: "id"}
					assert.Loosely(t, datastore.Get(c, v), should.BeNil)
					assert.Loosely(t, v.ForbiddenSince, should.BeZero)
				})

				t.Run("active_config", func(t *testing.T) {
					c, sched, rt := setup(t)
					calls := 0
					rt.Handler = func(req any) (int, any) {
						calls++
						return forbiddenJSONResponse("forbidden", "Required 'compute.instances.delete' permission")
					}
					assert.Loosely(t, datastore.Put(c, &model.Config{ID: "active-cfg"}), should.BeNil)
					assert.Loosely(t, datastore.Put(c, &model.VM{
						ID:       "id",
						Config:   "active-cfg",
						URL:      "url",
						Hostname: "name",
						Created:  100,
					}), should.BeNil)
					err := destroyInstance(c, &tasks.DestroyInstance{
						Id:      "id",
						Url:     "url",
						Created: 100,
					})
					assert.Loosely(t, err, should.ErrLike("403"))
					assert.Loosely(t, calls, should.Equal(1))
					assert.Loosely(t, sched.Tasks(), should.BeEmpty)
					v := &model.VM{ID: "id"}
					assert.Loosely(t, datastore.Get(c, v), should.BeNil)
					assert.Loosely(t, v.ForbiddenSince, should.BeZero)

					// Subsequent retry still attempts GCE Delete instead of silently suppressing.
					err = destroyInstance(c, &tasks.DestroyInstance{
						Id:      "id",
						Url:     "url",
						Created: 100,
					})
					assert.Loosely(t, err, should.ErrLike("403"))
					assert.Loosely(t, calls, should.Equal(2))
					assert.Loosely(t, sched.Tasks(), should.BeEmpty)
					assert.Loosely(t, datastore.Get(c, &model.VM{ID: "id"}), should.BeNil)
				})

				t.Run("rate_limit_exceeded", func(t *testing.T) {
					c, sched, rt := setup(t)
					calls := 0
					rt.Handler = func(req any) (int, any) {
						calls++
						return forbiddenJSONResponse(errReasonRateLimitExceeded, errMsgRateLimitExceeded)
					}
					assert.Loosely(t, datastore.Put(c, &model.VM{
						ID:             "id",
						Config:         "missing-cfg",
						URL:            "url",
						Hostname:       "name",
						Created:        100,
						ForbiddenSince: 50,
					}), should.BeNil)
					err := destroyInstance(c, &tasks.DestroyInstance{
						Id:      "id",
						Url:     "url",
						Created: 100,
					})
					assert.Loosely(t, err, should.ErrLike("403"))
					assert.Loosely(t, sched.Tasks(), should.BeEmpty)
					v := &model.VM{ID: "id"}
					assert.Loosely(t, datastore.Get(c, v), should.BeNil)
					assert.Loosely(t, v.ForbiddenSince, should.Equal(int64(50)))

					// Rate-limited 403 must still retry on the next attempt.
					err = destroyInstance(c, &tasks.DestroyInstance{
						Id:      "id",
						Url:     "url",
						Created: 100,
					})
					assert.Loosely(t, err, should.ErrLike("403"))
					assert.Loosely(t, calls, should.Equal(2))
				})
			})

			t.Run("http", func(t *testing.T) {
				c, sched, rt := setup(t)
				rt.Handler = func(req any) (int, any) {
					return http.StatusInternalServerError, nil
				}
				datastore.Put(c, &model.VM{
					ID:       "id",
					URL:      "url",
					Hostname: "name",
				})
				err := destroyInstance(c, &tasks.DestroyInstance{
					Id:  "id",
					Url: "url",
				})
				assert.Loosely(t, err, should.ErrLike("destroy instance \"name\": googleapi: got HTTP response code 500 with body: null"))
				v := &model.VM{
					ID: "id",
				}
				datastore.Get(c, v)
				assert.Loosely(t, v.URL, should.Equal("url"))
				assert.Loosely(t, sched.Tasks(), should.BeEmpty)
			})

			t.Run("operation", func(t *testing.T) {
				c, sched, rt := setup(t)
				rt.Handler = func(req any) (int, any) {
					return http.StatusOK, &compute.Operation{
						Error: &compute.OperationError{
							Errors: []*compute.OperationErrorErrors{
								{},
							},
						},
					}
				}
				datastore.Put(c, &model.VM{
					ID:       "id",
					URL:      "url",
					Hostname: "name",
				})
				err := destroyInstance(c, &tasks.DestroyInstance{
					Id:  "id",
					Url: "url",
				})
				assert.Loosely(t, err, should.ErrLike("Destroy instance \"name\": failed to destroy"))
				v := &model.VM{
					ID: "id",
				}
				datastore.Get(c, v)
				assert.Loosely(t, v.URL, should.Equal("url"))
				assert.Loosely(t, sched.Tasks(), should.BeEmpty)
			})
		})

		t.Run("destroys", func(t *testing.T) {
			t.Run("pending", func(t *testing.T) {
				c, sched, rt := setup(t)
				rt.Handler = func(req any) (int, any) {
					return http.StatusOK, &compute.Operation{}
				}
				datastore.Put(c, &model.VM{
					ID:             "id",
					Created:        1,
					ForbiddenSince: 1234,
					Hostname:       "name",
					URL:            "url",
				})
				err := destroyInstance(c, &tasks.DestroyInstance{
					Id:  "id",
					Url: "url",
				})
				assert.Loosely(t, err, should.BeNil)
				v := &model.VM{
					ID: "id",
				}
				datastore.Get(c, v)
				assert.Loosely(t, v.Created, should.Equal(1))
				assert.Loosely(t, v.ForbiddenSince, should.Equal(int64(0)))
				assert.Loosely(t, v.Hostname, should.Equal("name"))
				assert.Loosely(t, v.URL, should.Equal("url"))
				assert.Loosely(t, sched.Tasks(), should.BeEmpty)
			})

			t.Run("done", func(t *testing.T) {
				c, sched, rt := setup(t)
				rt.Handler = func(req any) (int, any) {
					return http.StatusOK, &compute.Operation{
						Status:     "DONE",
						TargetLink: "url",
					}
				}
				datastore.Put(c, &model.VM{
					ID:       "id",
					Created:  1,
					Hostname: "name",
					URL:      "url",
				})
				err := destroyInstance(c, &tasks.DestroyInstance{
					Id:  "id",
					Url: "url",
				})
				assert.Loosely(t, err, should.BeNil)
				v := &model.VM{
					ID: "id",
				}
				datastore.Get(c, v)
				assert.Loosely(t, v.Created, should.Equal(1))
				assert.Loosely(t, v.Hostname, should.Equal("name"))
				assert.Loosely(t, v.URL, should.Equal("url"))
				assert.Loosely(t, sched.Tasks(), should.HaveLength(1))
			})
		})
	})
}

func forbiddenJSONResponse(reason, msg string) (int, any) {
	return http.StatusForbidden, map[string]any{
		"error": googleapi.Error{
			Code:   http.StatusForbidden,
			Errors: []googleapi.ErrorItem{{Reason: reason, Message: msg}},
		},
	}
}

func TestMutateVMForbiddenSince(t *testing.T) {
	t.Parallel()

	t.Run("reuses_existing_forbidden_since", func(t *testing.T) {
		c, tc := testclock.UseTime(memory.Use(t.Context()), testclock.TestTimeUTC)
		assert.Loosely(t, datastore.Put(c, &model.VM{
			ID:             "vm-1",
			URL:            "url-1",
			Created:        10,
			ForbiddenSince: 100,
		}), should.BeNil)
		stale := &model.VM{
			ID:      "vm-1",
			URL:     "url-1",
			Created: 10,
		}
		got, gone, err := mutateVMForbiddenSince(c, stale, true)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, gone, should.BeFalse)
		assert.Loosely(t, got, should.Equal(int64(100)))
		assert.Loosely(t, tc.Now().Unix(), should.NotEqual(int64(100)))
		assert.Loosely(t, stale.ForbiddenSince, should.Equal(int64(100)))
	})

	t.Run("missing_entity_returns_gone", func(t *testing.T) {
		c := memory.Use(t.Context())
		vm := &model.VM{
			ID:      "missing-vm",
			Config:  "missing-cfg",
			URL:     "url-1",
			Created: 10,
		}
		got, gone, err := mutateVMForbiddenSince(c, vm, true)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, gone, should.BeTrue)
		assert.Loosely(t, got, should.Equal(int64(0)))

		gerr := &googleapi.Error{
			Code:   http.StatusForbidden,
			Errors: []googleapi.ErrorItem{{Reason: errReasonForbidden}},
		}
		handled, retErr := handleDestroyForbidden(c, vm, gerr)
		assert.Loosely(t, handled, should.BeTrue)
		assert.Loosely(t, retErr, should.BeNil)
	})

	t.Run("replaced_vm_returns_gone", func(t *testing.T) {
		c := memory.Use(t.Context())
		assert.Loosely(t, datastore.Put(c, &model.VM{
			ID:      "vm-1",
			URL:     "url-2",
			Created: 20,
		}), should.BeNil)
		old := &model.VM{
			ID:      "vm-1",
			URL:     "url-1",
			Created: 10,
		}
		got, gone, err := mutateVMForbiddenSince(c, old, true)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, gone, should.BeTrue)
		assert.Loosely(t, got, should.Equal(int64(0)))
	})

	t.Run("clear_noop_when_already_zero", func(t *testing.T) {
		c := memory.Use(t.Context())
		assert.Loosely(t, datastore.Put(c, &model.VM{
			ID:      "vm-1",
			URL:     "url-1",
			Created: 10,
		}), should.BeNil)
		vm := &model.VM{
			ID:             "vm-1",
			URL:            "url-1",
			Created:        10,
			ForbiddenSince: 100,
		}
		got, gone, err := mutateVMForbiddenSince(c, vm, false)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, gone, should.BeFalse)
		assert.Loosely(t, got, should.Equal(int64(0)))
	})
}

func TestIsOrphanedForbidden(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		gerr         *googleapi.Error
		configID     string
		createConfig bool
		wantOrphaned bool
		wantActive   bool
	}{
		{
			name:     "nil_error",
			configID: "missing-cfg",
		},
		{
			name:     "non_403_error",
			gerr:     &googleapi.Error{Code: http.StatusNotFound, Errors: []googleapi.ErrorItem{{Reason: errReasonForbidden}}},
			configID: "missing-cfg",
		},
		{
			name:     "empty_errors_slice",
			gerr:     &googleapi.Error{Code: http.StatusForbidden},
			configID: "missing-cfg",
		},
		{
			name:     "empty_config",
			gerr:     &googleapi.Error{Code: http.StatusForbidden, Errors: []googleapi.ErrorItem{{Reason: errReasonForbidden}}},
			configID: "",
		},
		{
			name:     "rate_limit_exceeded",
			gerr:     &googleapi.Error{Code: http.StatusForbidden, Errors: []googleapi.ErrorItem{{Reason: errReasonRateLimitExceeded}}},
			configID: "missing-cfg",
		},
		{
			name:     "user_rate_limit_exceeded",
			gerr:     &googleapi.Error{Code: http.StatusForbidden, Errors: []googleapi.ErrorItem{{Reason: errReasonUserRateLimitExceeded}}},
			configID: "missing-cfg",
		},
		{
			name:     "quota_exceeded",
			gerr:     &googleapi.Error{Code: http.StatusForbidden, Errors: []googleapi.ErrorItem{{Reason: "quotaExceeded"}}},
			configID: "missing-cfg",
		},
		{
			name:     "daily_limit_exceeded",
			gerr:     &googleapi.Error{Code: http.StatusForbidden, Errors: []googleapi.ErrorItem{{Reason: "dailyLimitExceeded"}}},
			configID: "missing-cfg",
		},
		{
			name:     "mixed_forbidden_and_quota",
			gerr:     &googleapi.Error{Code: http.StatusForbidden, Errors: []googleapi.ErrorItem{{Reason: errReasonForbidden}, {Reason: "quotaExceeded"}}},
			configID: "missing-cfg",
		},
		{
			name:         "active_config",
			gerr:         &googleapi.Error{Code: http.StatusForbidden, Errors: []googleapi.ErrorItem{{Reason: errReasonForbidden}}},
			configID:     "active-cfg",
			createConfig: true,
			wantActive:   true,
		},
		{
			name:         "missing_config_forbidden",
			gerr:         &googleapi.Error{Code: http.StatusForbidden, Errors: []googleapi.ErrorItem{{Reason: errReasonForbidden}}},
			configID:     "missing-cfg",
			wantOrphaned: true,
		},
		{
			name:         "missing_config_access_not_configured",
			gerr:         &googleapi.Error{Code: http.StatusForbidden, Errors: []googleapi.ErrorItem{{Reason: errReasonAccessNotConfigured}}},
			configID:     "missing-cfg",
			wantOrphaned: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := memory.Use(t.Context())
			if tc.createConfig {
				assert.Loosely(t, datastore.Put(c, &model.Config{ID: tc.configID}), should.BeNil)
			}
			gotOrphaned, gotActive := isOrphanedForbidden(c, tc.gerr, tc.configID)
			assert.Loosely(t, gotOrphaned, should.Equal(tc.wantOrphaned))
			assert.Loosely(t, gotActive, should.Equal(tc.wantActive))
		})
	}

	t.Run("datastore_get_error", func(t *testing.T) {
		c, fb := featureBreaker.FilterRDS(memory.Use(t.Context()), nil)
		fb.BreakFeatures(errors.New("datastore unavailable"), "GetMulti")
		gerr := &googleapi.Error{
			Code:   http.StatusForbidden,
			Errors: []googleapi.ErrorItem{{Reason: errReasonForbidden}},
		}
		gotOrphaned, gotActive := isOrphanedForbidden(c, gerr, "cfg-1")
		assert.Loosely(t, gotOrphaned, should.BeFalse)
		assert.Loosely(t, gotActive, should.BeFalse)
	})
}

func TestCheckInstanceMissingConfig403PreservesVM(t *testing.T) {
	t.Parallel()

	rt := &roundtripper.JSONRoundTripper{
		Handler: func(req any) (int, any) {
			return forbiddenJSONResponse(errReasonForbidden, "Required 'compute.instances.get' permission")
		},
	}
	gce, err := compute.New(&http.Client{Transport: rt})
	assert.Loosely(t, err, should.BeNil)
	c, _ := tsmon.WithDummyInMemory(memory.Use(t.Context()))
	c = withCompute(c, ComputeService{Stable: gce})
	vm := &model.VM{
		ID:       "id",
		Config:   "missing-cfg",
		Hostname: "name",
	}
	assert.Loosely(t, datastore.Put(c, vm), should.BeNil)
	assert.Loosely(t, checkInstance(c, vm), should.ErrLike("403"))
	assert.Loosely(t, datastore.Get(c, &model.VM{ID: "id"}), should.BeNil)
}

func TestAuditInstanceInZone(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) (context.Context, *tqtesting.Scheduler, *roundtripper.JSONRoundTripper) {
		t.Helper()
		dsp := &tq.Dispatcher{}
		registerTasks(dsp)
		rt := &roundtripper.JSONRoundTripper{}
		c, sched := tq.TestingContext(memory.Use(context.Background()), dsp)
		gce, err := compute.NewService(c, option.WithHTTPClient(&http.Client{Transport: rt}))
		assert.Loosely(t, err, should.BeNil)
		c = withCompute(withDispatcher(c, dsp), ComputeService{Stable: gce})
		datastore.GetTestable(c).Consistent(true)
		return c, sched, rt
	}

	t.Run("invalid", func(t *testing.T) {
		t.Run("nil", func(t *testing.T) {
			c, sched, _ := setup(t)
			err := auditInstanceInZone(c, nil)
			assert.Loosely(t, err, should.ErrLike("Unexpected payload"))
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})

		t.Run("empty", func(t *testing.T) {
			c, sched, _ := setup(t)
			err := auditInstanceInZone(c, &tasks.AuditProject{})
			assert.Loosely(t, err, should.ErrLike("Project is required"))
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})

		t.Run("empty region", func(t *testing.T) {
			c, sched, _ := setup(t)
			err := auditInstanceInZone(c, &tasks.AuditProject{
				Project: "libreboot",
			})
			assert.Loosely(t, err, should.ErrLike("Zone is required"))
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})
	})

	t.Run("valid", func(t *testing.T) {
		t.Run("VM entry exists", func(t *testing.T) {
			c, sched, rt := setup(t)
			count := 0
			// The first request must be to the List API. Should not
			// do any consequent requests
			rt.Handler = func(req any) (int, any) {
				switch count {
				case 0:
					count += 1
					return http.StatusOK, &compute.InstanceList{
						Items: []*compute.Instance{{
							Name: "double-11-puts",
						}},
					}
				default:
					count += 1
					return http.StatusInternalServerError, nil
				}
			}
			err := datastore.Put(c, &model.VM{
				ID:       "double-11",
				Hostname: "double-11-puts",
				Prefix:   "double",
			})
			assert.Loosely(t, err, should.BeNil)
			err = auditInstanceInZone(c, &tasks.AuditProject{
				Project: "libreboot",
				Zone:    "us-mex-1",
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, count, should.Equal(1))
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})

		t.Run("VM entry exists double, page token", func(t *testing.T) {
			c, sched, rt := setup(t)
			count := 0
			rt.Handler = func(req any) (int, any) {
				switch count {
				case 0:
					count += 1
					return http.StatusOK, &compute.InstanceList{
						Items: []*compute.Instance{{
							Name: "double-11-puts",
						}, {
							Name: "thes-1-puts",
						}},
						NextPageToken: "next-page",
					}
				default:
					count += 1
					return http.StatusInternalServerError, nil
				}
			}
			err := datastore.Put(c, &model.VM{
				ID:       "double-11",
				Hostname: "double-11-puts",
				Prefix:   "double",
			})
			assert.Loosely(t, err, should.BeNil)
			err = datastore.Put(c, &model.VM{
				ID:       "thes-1",
				Hostname: "thes-1-puts",
				Prefix:   "thes",
			})
			assert.Loosely(t, err, should.BeNil)
			err = auditInstanceInZone(c, &tasks.AuditProject{
				Project: "libreboot",
				Zone:    "us-mex-1",
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, count, should.Equal(1))
			// The next token should schedule a job
			assert.Loosely(t, sched.Tasks(), should.HaveLength(1))
		})

		t.Run("VM leaked (single)", func(t *testing.T) {
			c, sched, rt := setup(t)
			count := 0
			rt.Handler = func(req any) (int, any) {
				switch count {
				case 0:
					count += 1
					return http.StatusOK, &compute.InstanceList{
						Items: []*compute.Instance{{
							Name: "double-11-acrd",
						}},
					}
				case 1:
					count += 1
					return http.StatusOK, &compute.Operation{}
				default:
					count += 1
					return http.StatusInternalServerError, nil
				}
			}
			err := datastore.Put(c, &model.VM{
				ID:       "double-11",
				Hostname: "double-11-puts",
				Prefix:   "double",
			})
			assert.Loosely(t, err, should.BeNil)
			err = auditInstanceInZone(c, &tasks.AuditProject{
				Project: "libreboot",
				Zone:    "us-mex-1",
			})
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, count, should.Equal(2))
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})

		t.Run("VM leaked (double)", func(t *testing.T) {
			c, sched, rt := setup(t)
			count := 0
			rt.Handler = func(req any) (int, any) {
				switch count {
				case 0:
					count += 1
					return http.StatusOK, &compute.InstanceList{
						Items: []*compute.Instance{{
							Name: "double-12-acrd",
						}, {
							Name: "thes-1-acrd",
						}},
					}
				case 1:
					count += 1
					return http.StatusOK, &compute.Operation{}
				case 2:
					count += 1
					return http.StatusOK, &compute.Operation{}
				default:
					count += 1
					return http.StatusInternalServerError, nil
				}
			}
			err := datastore.Put(c, &model.VM{
				ID:       "double-11",
				Hostname: "double-11-puts",
				Prefix:   "double",
			})
			assert.Loosely(t, err, should.BeNil)
			err = datastore.Put(c, &model.VM{
				ID:       "thes-1",
				Hostname: "thes-1-puts",
				Prefix:   "thes",
			})
			assert.Loosely(t, err, should.BeNil)
			err = auditInstanceInZone(c, &tasks.AuditProject{
				Project: "libreboot",
				Zone:    "us-mex-1",
			})
			assert.Loosely(t, count, should.Equal(3))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})

		t.Run("VM leaked (mix)", func(t *testing.T) {
			c, sched, rt := setup(t)
			count := 0
			rt.Handler = func(req any) (int, any) {
				switch count {
				case 0:
					count += 1
					return http.StatusOK, &compute.InstanceList{
						Items: []*compute.Instance{{
							Name: "double-12-acrd",
						}, {
							Name: "thes-1-puts",
						}},
					}
				case 1:
					count += 1
					return http.StatusOK, &compute.Operation{
						Status: "Done",
					}
				default:
					count += 1
					return http.StatusInternalServerError, nil
				}
			}
			err := datastore.Put(c, &model.VM{
				ID:       "double-11",
				Hostname: "double-11-puts",
				Prefix:   "double",
			})
			assert.Loosely(t, err, should.BeNil)
			err = auditInstanceInZone(c, &tasks.AuditProject{
				Project: "libreboot",
				Zone:    "us-mex-1",
			})
			assert.Loosely(t, count, should.Equal(2))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})
	})

	t.Run("error", func(t *testing.T) {
		t.Run("list failure", func(t *testing.T) {
			c, sched, rt := setup(t)
			rt.Handler = func(req any) (int, any) {
				return http.StatusInternalServerError, nil
			}
			err := auditInstanceInZone(c, &tasks.AuditProject{
				Project: "libreboot",
				Zone:    "us-mex-1",
			})
			assert.Loosely(t, err, should.ErrLike("failed to list"))
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})
		t.Run("VM delete failure", func(t *testing.T) {
			c, sched, rt := setup(t)
			count := 0
			rt.Handler = func(req any) (int, any) {
				switch count {
				case 0:
					count += 1
					return http.StatusOK, &compute.InstanceList{
						Items: []*compute.Instance{{
							Name: "double-12-acrd",
						}},
					}
				case 1:
					count += 1
					return http.StatusOK, &compute.Operation{
						Error: &compute.OperationError{
							Errors: []*compute.OperationErrorErrors{
								{},
							},
						},
					}
				default:
					count += 1
					return http.StatusInternalServerError, nil
				}
			}
			err := datastore.Put(c, &model.VM{
				ID:       "double-11",
				Hostname: "double-11-puts",
				Prefix:   "double",
			})
			assert.Loosely(t, err, should.BeNil)
			err = auditInstanceInZone(c, &tasks.AuditProject{
				Project: "libreboot",
				Zone:    "us-mex-1",
			})
			assert.Loosely(t, count, should.Equal(2))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, sched.Tasks(), should.BeEmpty)
		})
	})
}

func TestIsLeakHuerestic(t *testing.T) {
	t.Parallel()

	setup := func(t *testing.T) context.Context {
		t.Helper()
		c := context.Background()
		c = memory.Use(c)
		datastore.GetTestable(c).Consistent(true)

		err := datastore.Put(c, &model.VM{
			ID:       "host-vm-test-time-10",
			Hostname: "host-vm-test-time-10-xyz3",
			Prefix:   "host-vm-test-time",
		})
		assert.Loosely(t, err, should.BeNil)
		err = datastore.Put(c, &model.VM{
			ID:       "host-vm-test-time-11",
			Hostname: "host-vm-test-time-11-xwz2",
			Prefix:   "host-vm-test-time",
		})
		assert.Loosely(t, err, should.BeNil)
		return c
	}

	t.Run("positive results", func(t *testing.T) {
		t.Run("valid leak with replacement", func(t *testing.T) {
			c := setup(t)
			// Leak replaced by host-vm-test-time-10-xyz3
			leak := isLeakHuerestic(c, "host-vm-test-time-10-ijk1", "project", "us-numba-1")
			assert.Loosely(t, leak, should.BeTrue)
		})
		t.Run("valid leak resized pool", func(t *testing.T) {
			c := setup(t)
			// Leak and pool resized
			leak := isLeakHuerestic(c, "host-vm-test-time-12-abc2", "project", "us-numba-1")
			assert.Loosely(t, leak, should.BeTrue)
		})
	})
	t.Run("negative results", func(t *testing.T) {
		t.Run("non gce-provider instance", func(t *testing.T) {
			c := setup(t)
			// gce-provider didn't create this instance
			leak := isLeakHuerestic(c, "sha512-collision-detect", "project", "us-numba-1")
			assert.Loosely(t, leak, should.BeFalse)
		})
		t.Run("instance without a current config", func(t *testing.T) {
			c := setup(t)
			// Config is deleted for this prefix
			leak := isLeakHuerestic(c, "dut-12-abc2", "project", "us-numba-1")
			assert.Loosely(t, leak, should.BeFalse)
		})
	})
}
