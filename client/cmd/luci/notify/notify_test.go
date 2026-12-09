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

package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/timestamppb"

	"go.chromium.org/luci/client/cmd/luci/base"
	"go.chromium.org/luci/common/cli"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	lucinotifypb "go.chromium.org/luci/luci_notify/api/service/v1"
)

type mockBuildersClient struct {
	lucinotifypb.BuildersClient
	list func(ctx context.Context, in *lucinotifypb.ListBuildersRequest) (*lucinotifypb.ListBuildersResponse, error)
}

func (m *mockBuildersClient) List(ctx context.Context, in *lucinotifypb.ListBuildersRequest, opts ...grpc.CallOption) (*lucinotifypb.ListBuildersResponse, error) {
	return m.list(ctx, in)
}

type mockAlertGroupsClient struct {
	lucinotifypb.AlertGroupsClient
	listAlertGroups func(ctx context.Context, in *lucinotifypb.ListAlertGroupsRequest) (*lucinotifypb.ListAlertGroupsResponse, error)
	getAlertGroup   func(ctx context.Context, in *lucinotifypb.GetAlertGroupRequest) (*lucinotifypb.AlertGroup, error)
}

func (m *mockAlertGroupsClient) ListAlertGroups(ctx context.Context, in *lucinotifypb.ListAlertGroupsRequest, opts ...grpc.CallOption) (*lucinotifypb.ListAlertGroupsResponse, error) {
	return m.listAlertGroups(ctx, in)
}

func (m *mockAlertGroupsClient) GetAlertGroup(ctx context.Context, in *lucinotifypb.GetAlertGroupRequest, opts ...grpc.CallOption) (*lucinotifypb.AlertGroup, error) {
	return m.getAlertGroup(ctx, in)
}

func TestBuildBuilderListFilter(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		rotation  string
		builder   string
		statuses  []string
		rawFilter string
		want      string
	}{
		{
			name:     "rotation_underscore_hyphen_or_dot",
			rotation: "chrome_browser_release",
			statuses: []string{"failure", "infra_failure"},
			want:     `(on_call_rotations = "chrome_browser_release" OR on_call_rotations = "chrome-browser-release" OR on_call_rotations = "chrome.browser.release") AND (status = "FAILURE" OR status = "INFRA_FAILURE")`,
		},
		{
			name:     "rotation_with_uppercase_resource_prefix_and_dotted_variant",
			rotation: "Rotations/chromium-gpu",
			statuses: []string{"infra-failure", "failed"},
			want:     `(on_call_rotations = "chromium-gpu" OR on_call_rotations = "chromium_gpu" OR on_call_rotations = "chromium.gpu") AND (status = "INFRA_FAILURE" OR status = "FAILURE")`,
		},
		{
			name:     "mixed_separator_rotation_keeps_exact_first",
			rotation: "chromium.gpu_extra",
			statuses: []string{"passed,cancelled,infra,fail,succeeded,pass,cancel"},
			want:     `(on_call_rotations = "chromium.gpu_extra" OR on_call_rotations = "chromium_gpu_extra" OR on_call_rotations = "chromium-gpu-extra" OR on_call_rotations = "chromium.gpu.extra") AND (status = "SUCCESS" OR status = "CANCELED" OR status = "INFRA_FAILURE" OR status = "FAILURE")`,
		},
		{
			name:      "three_part_builder_and_raw_filter",
			builder:   "chromium-m156/ci/Linux Tests",
			statuses:  []string{"FAILURE"},
			rawFilter: `on_call_rotations = "chromium"`,
			want:      `project = "chromium-m156" AND bucket = "ci" AND builder = "Linux Tests" AND status = "FAILURE" AND (on_call_rotations = "chromium")`,
		},
		{
			name:    "project_and_bucket_builder_filter",
			builder: "chromium-m156/ci",
			want:    `project = "chromium-m156" AND bucket = "ci"`,
		},
		{
			name:    "project_only_builder_filter",
			builder: "chromium",
			want:    `project = "chromium"`,
		},
		{
			name:     "comma_separated_statuses_deduplicated",
			rotation: "chromium",
			statuses: []string{"FAILURE,INFRA_FAILURE,failure"},
			want:     `on_call_rotations = "chromium" AND (status = "FAILURE" OR status = "INFRA_FAILURE")`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f, err := buildBuilderListFilter(tc.rotation, tc.builder, tc.statuses, tc.rawFilter)
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, f, should.Equal(tc.want))
		})
	}

	t.Run("errors_on_empty_or_invalid_inputs", func(t *testing.T) {
		_, err := buildBuilderListFilter("", "", nil, "")
		assert.Loosely(t, err, should.NotBeNil)

		_, err = buildBuilderListFilter("Rotations/", "", nil, "")
		assert.Loosely(t, err, should.NotBeNil)

		for _, badStatus := range []string{"NOT_A_STATUS", "STARTED", "SCHEDULED", "ENDED_MASK", "", ","} {
			_, err = buildBuilderListFilter("chromium", "", []string{badStatus}, "")
			assert.Loosely(t, err, should.NotBeNil)
		}

		for _, badBuilder := range []string{"/", "chromium//Linux Tests", "a/b/c/d"} {
			_, err = buildBuilderListFilter("", badBuilder, nil, "")
			assert.Loosely(t, err, should.NotBeNil)
		}
	})
}

func TestBuilderListCommand(t *testing.T) {
	t.Parallel()

	ts := timestamppb.New(time.Date(2026, 11, 5, 4, 30, 0, 0, time.UTC))

	newMockClient := func() (*mockBuildersClient, *string, *int) {
		var capturedFilter string
		var calls int
		mockClient := &mockBuildersClient{
			list: func(ctx context.Context, in *lucinotifypb.ListBuildersRequest) (*lucinotifypb.ListBuildersResponse, error) {
				calls++
				capturedFilter = in.Filter
				if in.PageToken == "" {
					return &lucinotifypb.ListBuildersResponse{
						Builders: []*lucinotifypb.BuilderStatus{
							{
								Name:            "chromium-m156/ci/Linux Tests",
								Project:         "chromium-m156",
								Bucket:          "ci",
								Builder:         "Linux Tests",
								Status:          "FAILURE",
								BuildId:         8682736451234567890,
								UpdateTime:      ts,
								OnCallRotations: []string{"chrome_browser_release"},
							},
						},
						NextPageToken: "page2",
					}, nil
				}
				return &lucinotifypb.ListBuildersResponse{
					Builders: []*lucinotifypb.BuilderStatus{
						{
							Name:            "chromium-m156/ci/Mac Tests",
							Project:         "chromium-m156",
							Bucket:          "ci",
							Builder:         "Mac Tests",
							Status:          "INFRA_FAILURE",
							BuildId:         8682736451234567891,
							UpdateTime:      ts,
							OnCallRotations: []string{"chrome_browser_release"},
						},
					},
				}, nil
			},
		}
		return mockClient, &capturedFilter, &calls
	}

	t.Run("human_readable_output_with_positional_url_and_pagination", func(t *testing.T) {
		mockClient, capturedFilter, calls := newMockClient()
		cmd := BuilderListCmd(base.NewAuthFlags())
		run := cmd.CommandRun().(*builderListRun)
		var out bytes.Buffer
		run.out = &out
		run.buildersClient = mockClient

		code := run.Run(&cli.Application{Name: "luci"}, []string{
			"-status", "FAILURE,INFRA_FAILURE",
			"https://ci.chromium.org/ui/labs/monitoring/chrome-browser-release",
		}, nil)
		assert.Loosely(t, code, should.BeZero)
		assert.Loosely(t, *calls, should.Equal(2))
		assert.Loosely(t, *capturedFilter, should.Equal(`(on_call_rotations = "chrome-browser-release" OR on_call_rotations = "chrome_browser_release" OR on_call_rotations = "chrome.browser.release") AND (status = "FAILURE" OR status = "INFRA_FAILURE")`))

		got := out.String()
		assert.Loosely(t, got, should.ContainSubstring("Rotation:          chrome-browser-release"))
		assert.Loosely(t, got, should.ContainSubstring("Builders (2):"))
		assert.Loosely(t, got, should.ContainSubstring("Builder:       chromium-m156/ci/Linux Tests"))
		assert.Loosely(t, got, should.ContainSubstring("Flags:         -buildid 8682736451234567890 -invocationid build-8682736451234567890"))
		assert.Loosely(t, got, should.ContainSubstring("luci build get -buildid 8682736451234567890"))
		assert.Loosely(t, got, should.ContainSubstring("luci verdict list -invocationid build-8682736451234567890"))
	})

	t.Run("json_output_matches_protojson_schema_and_respects_limit", func(t *testing.T) {
		mockClient, _, calls := newMockClient()
		cmd := BuilderListCmd(base.NewAuthFlags())
		run := cmd.CommandRun().(*builderListRun)
		assert.Loosely(t, run.limit, should.Equal(20))
		var out, errOut bytes.Buffer
		run.out = &out
		run.errOut = &errOut
		run.buildersClient = mockClient

		code := run.Run(&cli.Application{Name: "luci"}, []string{
			"-rotation", "chrome_browser_release",
			"-limit", "1",
			"-json",
		}, nil)
		assert.Loosely(t, code, should.BeZero)
		assert.Loosely(t, *calls, should.Equal(1))
		assert.Loosely(t, errOut.String(), should.ContainSubstring("(showing 1 builders; use -limit 0 to fetch all)"))

		var parsed map[string]any
		assert.Loosely(t, json.Unmarshal(out.Bytes(), &parsed), should.BeNil)
		buildersRaw, ok := parsed["builders"].([]any)
		assert.Loosely(t, ok, should.BeTrue)
		assert.Loosely(t, len(buildersRaw), should.Equal(1))
		first := buildersRaw[0].(map[string]any)
		assert.Loosely(t, first["name"], should.Equal("chromium-m156/ci/Linux Tests"))
		assert.Loosely(t, first["status"], should.Equal("FAILURE"))

		*calls = 0
		cmdUnfiltered := BuilderListCmd(base.NewAuthFlags())
		runUnfiltered := cmdUnfiltered.CommandRun().(*builderListRun)
		var unfilteredOut bytes.Buffer
		runUnfiltered.out = &unfilteredOut
		runUnfiltered.buildersClient = mockClient
		assert.Loosely(t, runUnfiltered.Run(&cli.Application{Name: "luci"}, []string{
			"-rotation", "chrome_browser_release",
			"-limit", "1",
		}, nil), should.BeZero)
		assert.Loosely(t, *calls, should.Equal(1))
		assert.Loosely(t, unfilteredOut.String(), should.ContainSubstring("Builders (showing 1; use -status FAILURE,INFRA_FAILURE to filter failures or -limit 0 to see all):"))

		*calls = 0
		cmdFiltered := BuilderListCmd(base.NewAuthFlags())
		runFiltered := cmdFiltered.CommandRun().(*builderListRun)
		var filteredOut bytes.Buffer
		runFiltered.out = &filteredOut
		runFiltered.buildersClient = mockClient
		assert.Loosely(t, runFiltered.Run(&cli.Application{Name: "luci"}, []string{
			"-rotation", "chrome_browser_release",
			"-status", "FAILURE,INFRA_FAILURE",
			"-limit", "1",
		}, nil), should.BeZero)
		assert.Loosely(t, *calls, should.Equal(1))
		assert.Loosely(t, filteredOut.String(), should.ContainSubstring("Builders (showing 1; use -limit 0 to see all):"))
	})

	t.Run("positional_rotation_and_builder_flag_targets", func(t *testing.T) {
		targetTests := []struct {
			name       string
			args       []string
			wantFilter string
		}{
			{
				name:       "canonical_rotation_resource_name",
				args:       []string{"rotations/chrome-browser-release"},
				wantFilter: `(on_call_rotations = "chrome-browser-release" OR on_call_rotations = "chrome_browser_release" OR on_call_rotations = "chrome.browser.release")`,
			},
			{
				name:       "monitoring_alerts_url_extracts_rotation",
				args:       []string{"https://ci.chromium.org/ui/labs/monitoring/chrome-browser-release/alerts/chrome%2Fm146%2Fmac64%2Fcompile"},
				wantFilter: `(on_call_rotations = "chrome-browser-release" OR on_call_rotations = "chrome_browser_release" OR on_call_rotations = "chrome.browser.release")`,
			},
			{
				name:       "three_segment_builder_flag",
				args:       []string{"-builder", "chrome/m146/mac64"},
				wantFilter: `project = "chrome" AND bucket = "m146" AND builder = "mac64"`,
			},
		}
		for _, tc := range targetTests {
			t.Run(tc.name, func(t *testing.T) {
				mockClient, capturedFilter, _ := newMockClient()
				cmd := BuilderListCmd(base.NewAuthFlags())
				run := cmd.CommandRun().(*builderListRun)
				var out bytes.Buffer
				run.out = &out
				run.buildersClient = mockClient

				code := run.Run(&cli.Application{Name: "luci"}, tc.args, nil)
				assert.Loosely(t, code, should.BeZero)
				assert.Loosely(t, *capturedFilter, should.Equal(tc.wantFilter))
			})
		}
	})

	t.Run("rejects_non_rotation_and_alert_group_positional_targets_without_rpc", func(t *testing.T) {
		mockClient, _, calls := newMockClient()
		for _, badArgs := range [][]string{
			{"-status", "FAILURE", "https://ci.chromium.org/ui/b/8765432109876543210"},
			{"b/581174243"},
			{"581174243"},
		} {
			*calls = 0
			cmd := BuilderListCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*builderListRun)
			var out, errOut bytes.Buffer
			run.out = &out
			run.errOut = &errOut
			run.buildersClient = mockClient

			code := run.Run(&cli.Application{Name: "luci"}, badArgs, nil)
			assert.Loosely(t, code, should.Equal(1))
			assert.Loosely(t, *calls, should.BeZero)
		}

		for _, alertGroupArg := range []string{
			"rotations/chrome-browser-release/alertGroups/m146-compile",
			"https://ci.chromium.org/ui/labs/monitoring/chrome-browser-release/alert-groups/m146-compile",
		} {
			*calls = 0
			cmd := BuilderListCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*builderListRun)
			var out, errOut bytes.Buffer
			run.out = &out
			run.errOut = &errOut
			run.buildersClient = mockClient

			code := run.Run(&cli.Application{Name: "luci"}, []string{alertGroupArg}, nil)
			assert.Loosely(t, code, should.Equal(1))
			assert.Loosely(t, *calls, should.BeZero)
			assert.Loosely(t, errOut.String(), should.ContainSubstring("positional target is an alert group, not a rotation"))
			assert.Loosely(t, errOut.String(), should.ContainSubstring("luci notify alert-group get -rotation chrome-browser-release -id m146-compile"))
		}
	})

	t.Run("pagination_stops_on_empty_page", func(t *testing.T) {
		emptyLoopCalls := 0
		emptyLoopClient := &mockBuildersClient{
			list: func(ctx context.Context, in *lucinotifypb.ListBuildersRequest) (*lucinotifypb.ListBuildersResponse, error) {
				emptyLoopCalls++
				return &lucinotifypb.ListBuildersResponse{
					NextPageToken: "stuck-token",
				}, nil
			},
		}
		got, hasMore, err := fetchBuilders(t.Context(), emptyLoopClient, `project = "chromium"`, 0)
		assert.Loosely(t, err, should.BeNil)
		assert.Loosely(t, hasMore, should.BeFalse)
		assert.Loosely(t, len(got), should.BeZero)
		assert.Loosely(t, emptyLoopCalls, should.Equal(1))
	})
}

func TestAlertGroupCommands(t *testing.T) {
	t.Parallel()

	ts := timestamppb.New(time.Date(2026, 11, 5, 5, 0, 0, 0, time.UTC))
	sampleGroup := &lucinotifypb.AlertGroup{
		Name:          "rotations/chrome-browser-release/alertGroups/12345",
		DisplayName:   "M156 Linux compile failure",
		StatusMessage: "Bisecting regression range\nSecond line details",
		AlertKeys: []string{
			"alerts/chromium-m156%2Fci%2FLinux%20Tests%2Fbrowser_tests",
			"alerts/chromium-m156%2Fci%2FMac%20Tests",
		},
		Bugs:       []int64{0, 561846969, 581174243},
		UpdateTime: ts,
		UpdatedBy:  "user:gardener@google.com",
		Etag:       `W/"abc123"`,
	}

	t.Run("luci_notify_alert_group_list", func(t *testing.T) {
		newMockClient := func() (*mockAlertGroupsClient, *int) {
			var listCalls int
			mockClient := &mockAlertGroupsClient{
				listAlertGroups: func(ctx context.Context, in *lucinotifypb.ListAlertGroupsRequest) (*lucinotifypb.ListAlertGroupsResponse, error) {
					listCalls++
					if in.Parent != "rotations/chrome-browser-release" && in.Parent != "rotations/chromium-gpu" {
						return nil, errors.Fmt("unexpected parent %q", in.Parent)
					}
					return &lucinotifypb.ListAlertGroupsResponse{
						AlertGroups:   []*lucinotifypb.AlertGroup{sampleGroup},
						NextPageToken: "more-groups",
					}, nil
				},
			}
			return mockClient, &listCalls
		}

		t.Run("normalizes_underscore_rotation_and_formats_alert_keys", func(t *testing.T) {
			var listCalls int
			singlePageClient := &mockAlertGroupsClient{
				listAlertGroups: func(ctx context.Context, in *lucinotifypb.ListAlertGroupsRequest) (*lucinotifypb.ListAlertGroupsResponse, error) {
					listCalls++
					return &lucinotifypb.ListAlertGroupsResponse{
						AlertGroups: []*lucinotifypb.AlertGroup{sampleGroup},
					}, nil
				},
			}
			cmd := AlertGroupListCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*alertGroupListRun)
			var out bytes.Buffer
			run.out = &out
			run.alertGroupsClient = singlePageClient

			code := run.Run(&cli.Application{Name: "luci"}, []string{
				"-rotation", "chrome_browser_release",
			}, nil)
			assert.Loosely(t, code, should.BeZero)
			assert.Loosely(t, listCalls, should.Equal(1))
			got := out.String()
			assert.Loosely(t, got, should.ContainSubstring("Alert Groups (1):"))
			assert.Loosely(t, got, should.ContainSubstring("Name:          rotations/chrome-browser-release/alertGroups/12345"))
			assert.Loosely(t, got, should.ContainSubstring("Display Name:  M156 Linux compile failure"))
			assert.Loosely(t, got, should.ContainSubstring("Bugs:          b/561846969, b/581174243"))
			assert.Loosely(t, got, should.NotContainSubstring("b/0"))
			assert.Loosely(t, got, should.ContainSubstring("Status Msg (truncated): Bisecting regression range"))
			assert.Loosely(t, got, should.NotContainSubstring("Second line details"))
			assert.Loosely(t, got, should.ContainSubstring("  - chromium-m156/ci/Linux Tests/browser_tests"))
		})

		t.Run("shows_truncation_header_when_limit_reached", func(t *testing.T) {
			mockClient, listCalls := newMockClient()
			cmd := AlertGroupListCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*alertGroupListRun)
			var out bytes.Buffer
			run.out = &out
			run.alertGroupsClient = mockClient

			code := run.Run(&cli.Application{Name: "luci"}, []string{
				"-rotation", "chrome-browser-release",
				"-limit", "1",
			}, nil)
			assert.Loosely(t, code, should.BeZero)
			assert.Loosely(t, *listCalls, should.Equal(1))
			assert.Loosely(t, out.String(), should.ContainSubstring("Alert Groups (showing 1; use -limit 0 to see all):"))
		})

		t.Run("json_output_matches_protojson_schema", func(t *testing.T) {
			mockClient, listCalls := newMockClient()
			cmd := AlertGroupListCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*alertGroupListRun)
			assert.Loosely(t, run.limit, should.Equal(20))
			var out, errOut bytes.Buffer
			run.out = &out
			run.errOut = &errOut
			run.alertGroupsClient = mockClient

			code := run.Run(&cli.Application{Name: "luci"}, []string{
				"-rotation", "Rotations/chrome_browser_release",
				"-limit", "1",
				"-json",
			}, nil)
			assert.Loosely(t, code, should.BeZero)
			assert.Loosely(t, *listCalls, should.Equal(1))
			assert.Loosely(t, errOut.String(), should.ContainSubstring("(showing 1 alert groups; use -limit 0 to fetch all)"))

			var parsed map[string]any
			assert.Loosely(t, json.Unmarshal(out.Bytes(), &parsed), should.BeNil)
			groupsRaw, ok := parsed["alertGroups"].([]any)
			assert.Loosely(t, ok, should.BeTrue)
			assert.Loosely(t, len(groupsRaw), should.Equal(1))
			first := groupsRaw[0].(map[string]any)
			assert.Loosely(t, first["name"], should.Equal("rotations/chrome-browser-release/alertGroups/12345"))
			assert.Loosely(t, first["displayName"], should.Equal("M156 Linux compile failure"))
		})

		t.Run("normalizes_dotted_monitoring_url", func(t *testing.T) {
			mockClient, listCalls := newMockClient()
			cmd := AlertGroupListCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*alertGroupListRun)
			var out bytes.Buffer
			run.out = &out
			run.alertGroupsClient = mockClient

			code := run.Run(&cli.Application{Name: "luci"}, []string{
				"-limit", "1",
				"https://ci.chromium.org/ui/monitoring/chromium.gpu",
			}, nil)
			assert.Loosely(t, code, should.BeZero)
			assert.Loosely(t, *listCalls, should.Equal(1))
			assert.Loosely(t, out.String(), should.ContainSubstring("Rotation:          chromium-gpu"))
		})

		t.Run("rejects_missing_non_rotation_and_alert_group_targets_without_rpc", func(t *testing.T) {
			mockClient, listCalls := newMockClient()
			for _, badArgs := range [][]string{
				{},
				{"-rotation", "Rotations/"},
				{"https://ci.chromium.org/ui/b/8765432109876543210"},
				{"b/581174243"},
			} {
				cmd := AlertGroupListCmd(base.NewAuthFlags())
				run := cmd.CommandRun().(*alertGroupListRun)
				var out, errOut bytes.Buffer
				run.out = &out
				run.errOut = &errOut
				run.alertGroupsClient = mockClient

				code := run.Run(&cli.Application{Name: "luci"}, badArgs, nil)
				assert.Loosely(t, code, should.Equal(1))
				assert.Loosely(t, *listCalls, should.BeZero)
			}

			for _, alertGroupArg := range []string{
				"rotations/chrome-browser-release/alertGroups/m146-compile",
				"https://ci.chromium.org/ui/labs/monitoring/chrome_browser_release/alert-groups/m146-compile",
			} {
				cmd := AlertGroupListCmd(base.NewAuthFlags())
				run := cmd.CommandRun().(*alertGroupListRun)
				var out, errOut bytes.Buffer
				run.out = &out
				run.errOut = &errOut
				run.alertGroupsClient = mockClient

				code := run.Run(&cli.Application{Name: "luci"}, []string{alertGroupArg}, nil)
				assert.Loosely(t, code, should.Equal(1))
				assert.Loosely(t, *listCalls, should.BeZero)
				assert.Loosely(t, errOut.String(), should.ContainSubstring("positional target is an alert group, not a rotation"))
				assert.Loosely(t, errOut.String(), should.ContainSubstring("luci notify alert-group get -rotation chrome-browser-release -id m146-compile"))
			}
		})
	})

	t.Run("luci_notify_alert_group_get", func(t *testing.T) {
		newMockClient := func() (*mockAlertGroupsClient, *int) {
			var getCalls int
			mockClient := &mockAlertGroupsClient{
				getAlertGroup: func(ctx context.Context, in *lucinotifypb.GetAlertGroupRequest) (*lucinotifypb.AlertGroup, error) {
					getCalls++
					switch in.Name {
					case "rotations/chrome-browser-release/alertGroups/12345",
						"rotations/chromium-gpu/alertGroups/12345",
						"rotations/chrome-browser-release/alertGroups/override-id":
						return sampleGroup, nil
					default:
						return nil, errors.Fmt("unexpected name %q", in.Name)
					}
				},
			}
			return mockClient, &getCalls
		}

		t.Run("syncs_derived_id_when_explicit_id_overrides_positional_target", func(t *testing.T) {
			mockClient, getCalls := newMockClient()
			cmd := AlertGroupGetCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*alertGroupGetRun)
			var out bytes.Buffer
			run.out = &out
			run.alertGroupsClient = mockClient

			code := run.Run(&cli.Application{Name: "luci"}, []string{
				"-id", "override-id",
				"rotations/chrome-browser-release/alertGroups/12345",
			}, nil)
			assert.Loosely(t, code, should.BeZero)
			assert.Loosely(t, *getCalls, should.Equal(1))
			got := out.String()
			assert.Loosely(t, got, should.ContainSubstring("Alert Group ID:    override-id"))
			assert.Loosely(t, got, should.NotContainSubstring("Alert Group ID:    12345"))
		})

		t.Run("caps_detail_alert_keys_and_extracts_som_builder_hint", func(t *testing.T) {
			manySOMKeys := make([]string, 53)
			for i := range manySOMKeys {
				manySOMKeys[i] = fmt.Sprintf("alerts/chromium$!chromium-m156$!ci$!Linux Tests (dbg)(1)$!browser_tests$!%d", i)
			}
			var out bytes.Buffer
			err := FormatAlertGroup(&out, &lucinotifypb.AlertGroup{
				Name:      "rotations/chrome-browser-release/alertGroups/som-only",
				AlertKeys: manySOMKeys,
			})
			assert.Loosely(t, err, should.BeNil)
			got := out.String()
			assert.Loosely(t, got, should.ContainSubstring("Alerts (53):"))
			assert.Loosely(t, got, should.ContainSubstring("browser_tests$!49"))
			assert.Loosely(t, got, should.NotContainSubstring("browser_tests$!50"))
			assert.Loosely(t, got, should.ContainSubstring("... and 3 more (use -json to see all)"))
			assert.Loosely(t, got, should.ContainSubstring(`luci notify builder list -builder "chromium-m156/ci/Linux Tests (dbg)(1)"`))
		})

		t.Run("resolves_positional_milo_monitoring_alert_group_url", func(t *testing.T) {
			mockClient, getCalls := newMockClient()
			cmd := AlertGroupGetCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*alertGroupGetRun)
			var out bytes.Buffer
			run.out = &out
			run.alertGroupsClient = mockClient

			code := run.Run(&cli.Application{Name: "luci"}, []string{
				"https://ci.chromium.org/ui/monitoring/chrome_browser_release?alerts_tab=group%3Arotations%2Fchrome-browser-release%2FalertGroups%2F12345",
			}, nil)
			assert.Loosely(t, code, should.BeZero)
			assert.Loosely(t, *getCalls, should.Equal(1))
			got := out.String()
			assert.Loosely(t, got, should.ContainSubstring("Rotation:          chrome-browser-release"))
			assert.Loosely(t, got, should.ContainSubstring("Alert Group ID:    12345"))
			assert.Loosely(t, got, should.ContainSubstring("Display Name:  M156 Linux compile failure"))
			assert.Loosely(t, got, should.ContainSubstring("Status Msg:    Bisecting regression range\n               Second line details"))
			assert.Loosely(t, got, should.NotContainSubstring("b/0"))
			assert.Loosely(t, got, should.ContainSubstring(`Etag:          W/"abc123"`))
			assert.Loosely(t, got, should.ContainSubstring(`luci notify builder list -builder "chromium-m156/ci/Linux Tests"`))
			assert.Loosely(t, got, should.ContainSubstring("luci analysis rule get b/561846969"))
		})

		t.Run("json_output_and_flag_combinations", func(t *testing.T) {
			mockClient, getCalls := newMockClient()
			cmd := AlertGroupGetCmd(base.NewAuthFlags())
			run := cmd.CommandRun().(*alertGroupGetRun)
			var out bytes.Buffer
			run.out = &out
			run.alertGroupsClient = mockClient

			code := run.Run(&cli.Application{Name: "luci"}, []string{
				"-rotation", "chrome_browser_release",
				"-id", "12345",
				"-json",
			}, nil)
			assert.Loosely(t, code, should.BeZero)
			assert.Loosely(t, *getCalls, should.Equal(1))

			var parsed map[string]any
			assert.Loosely(t, json.Unmarshal(out.Bytes(), &parsed), should.BeNil)
			assert.Loosely(t, parsed["name"], should.Equal("rotations/chrome-browser-release/alertGroups/12345"))

			for _, validArgs := range [][]string{
				{"rotations/chrome-browser-release/alertGroups/12345"},
				{"-id", "12345", "rotations/chrome_browser_release"},
				{"-rotation", "Rotations/chrome_browser_release", "-id", "12345"},
				{"https://ci.chromium.org/ui/monitoring/chromium.gpu?alerts_tab=group%3Arotations%2Fchromium-gpu%2FalertGroups%2F12345"},
			} {
				*getCalls = 0
				cmd2 := AlertGroupGetCmd(base.NewAuthFlags())
				run2 := cmd2.CommandRun().(*alertGroupGetRun)
				var out2, errOut2 bytes.Buffer
				run2.out = &out2
				run2.errOut = &errOut2
				run2.alertGroupsClient = mockClient
				assert.Loosely(t, run2.Run(&cli.Application{Name: "luci"}, validArgs, nil), should.BeZero)
				assert.Loosely(t, *getCalls, should.Equal(1))
			}
		})

		t.Run("rejects_missing_flags_or_non_notify_targets_without_rpc", func(t *testing.T) {
			mockClient, getCalls := newMockClient()
			for _, badArgs := range [][]string{
				{},
				{"-rotation", "chrome-browser-release"},
				{"https://ci.chromium.org/ui/monitoring/chromium.gpu"},
				{"https://ci.chromium.org/ui/b/8765432109876543210"},
				{"b/581174243"},
			} {
				*getCalls = 0
				cmd := AlertGroupGetCmd(base.NewAuthFlags())
				run := cmd.CommandRun().(*alertGroupGetRun)
				var out, errOut bytes.Buffer
				run.out = &out
				run.errOut = &errOut
				run.alertGroupsClient = mockClient
				assert.Loosely(t, run.Run(&cli.Application{Name: "luci"}, badArgs, nil), should.Equal(1))
				assert.Loosely(t, *getCalls, should.BeZero)
			}
		})
	})
}
