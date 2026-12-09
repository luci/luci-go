// Copyright 2017 The LUCI Authors.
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

package swarmingimpl

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"go.chromium.org/luci/client/casclient"
	"go.chromium.org/luci/client/cmd/swarming/swarmingimpl/output"
	"go.chromium.org/luci/common/clock"
	"go.chromium.org/luci/common/clock/testclock"
	"go.chromium.org/luci/common/errors"
	"go.chromium.org/luci/common/testing/truth"
	"go.chromium.org/luci/common/testing/truth/assert"
	"go.chromium.org/luci/common/testing/truth/should"
	"go.chromium.org/luci/swarming/client/swarming"
	"go.chromium.org/luci/swarming/client/swarming/swarmingtest"
	swarmingpb "go.chromium.org/luci/swarming/proto/api_v2"
)

func TestCollectParse(t *testing.T) {
	t.Parallel()

	expectErr := func(t *testing.T, argv []string, errLike string) {
		t.Helper()
		_, code, _, stderr := SubcommandTest(
			context.Background(),
			CmdCollect,
			append([]string{"-server", "example.com"}, argv...),
			nil, nil,
		)
		assert.Loosely(t, code, should.Equal(1))
		assert.Loosely(t, stderr, should.ContainSubstring(errLike))
	}

	t.Run(`Make sure that Parse handles no task IDs given.`, func(t *testing.T) {
		expectErr(t, nil, "must specify at least one task id")
	})

	t.Run(`Make sure that Parse handles a malformed task ID.`, func(t *testing.T) {
		expectErr(t, []string{"$$$$$"}, "must be hex")
	})

	t.Run(`Make sure that Parse handles a dup task ID.`, func(t *testing.T) {
		expectErr(t, []string{"aaaaaaaaa", "aaaaaaaaa"}, "given more than once")
	})

	t.Run(`Make sure that Parse handles a negative timeout.`, func(t *testing.T) {
		expectErr(t, []string{"-timeout", "-30m", "aaaaaaaaa"}, "negative timeout")
	})
}

func TestCollect(t *testing.T) {
	t.Parallel()

	type collectFixture struct {
		ctx             context.Context
		casOutputDir    string
		service         *swarmingtest.Client
		sleeps          int
		onSleep         func()
		mockedState     map[string]swarmingpb.TaskState
		mockedHasCAS    map[string]bool
		mockedErr       map[string]codes.Code
		mockedStdoutErr error
		mockedCASErr    error
	}

	setup := func(t *testing.T) *collectFixture {
		t.Helper()
		f := &collectFixture{
			casOutputDir: t.TempDir(),
			onSleep:      func() {},
			mockedState:  map[string]swarmingpb.TaskState{},
			mockedHasCAS: map[string]bool{},
			mockedErr:    map[string]codes.Code{},
		}

		ctx, clk := testclock.UseTime(context.Background(), testclock.TestRecentTimeUTC)
		clk.SetTimerCallback(func(d time.Duration, t clock.Timer) {
			clk.Add(d)
			f.sleeps += 1
			f.onSleep()
		})
		f.ctx = ctx

		f.service = &swarmingtest.Client{
			TaskResultsMock: func(ctx context.Context, taskIDs []string, fields *swarming.TaskResultFields) ([]swarming.ResultOrErr, error) {
				out := make([]swarming.ResultOrErr, len(taskIDs))
				for i, taskID := range taskIDs {
					if code, ok := f.mockedErr[taskID]; ok {
						out[i] = swarming.ResultOrErr{Err: status.Errorf(code, "some error")}
					} else if state, ok := f.mockedState[taskID]; ok {
						out[i] = swarming.ResultOrErr{
							Result: &swarmingpb.TaskResultResponse{
								TaskId: taskID,
								State:  state,
							},
						}
						if f.mockedHasCAS[taskID] {
							out[i].Result.CasOutputRoot = &swarmingpb.CASReference{
								CasInstance: "cas-instance",
								Digest: &swarmingpb.Digest{
									Hash: "cas-" + taskID,
								},
							}
						}
					} else {
						panic(fmt.Sprintf("unexpected task %q", taskID))
					}
				}
				return out, nil
			},

			TaskOutputMock: func(ctx context.Context, taskID string, out io.Writer) (swarmingpb.TaskState, error) {
				if f.mockedStdoutErr != nil {
					return 0, f.mockedStdoutErr
				}
				_, err := fmt.Fprintf(out, "Output of %s", taskID)
				return swarmingpb.TaskState_COMPLETED, err
			},

			FilesFromCASMock: func(ctx context.Context, outdir string, casRef *swarmingpb.CASReference, opts *casclient.DownloadOptions) ([]string, error) {
				if casRef.CasInstance != "cas-instance" {
					panic("unexpected CAS instance")
				}
				if !strings.HasPrefix(casRef.Digest.Hash, "cas-") {
					panic("unexpected fake digest")
				}
				taskID := casRef.Digest.Hash[len("cas-"):]
				if want := filepath.Join(f.casOutputDir, taskID); want != outdir {
					panic(fmt.Sprintf("expecting out dir %q, got %q", want, outdir))
				}
				return []string{"out-" + taskID}, f.mockedCASErr
			},
		}
		return f
	}

	t.Run(`Happy path`, func(t *testing.T) {
		f := setup(t)
		f.mockedState["a0"] = swarmingpb.TaskState_PENDING
		f.mockedHasCAS["a0"] = true

		f.mockedState["a1"] = swarmingpb.TaskState_COMPLETED
		f.mockedHasCAS["a1"] = true

		f.mockedState["a2"] = swarmingpb.TaskState_COMPLETED
		f.mockedHasCAS["a2"] = false

		f.onSleep = func() {
			f.mockedState["a0"] = swarmingpb.TaskState_COMPLETED
		}

		_, code, stdout, _ := SubcommandTest(
			f.ctx,
			CmdCollect,
			[]string{
				"-server", "example.com",
				"-json-output", "-",
				"-task-output-stdout", "json",
				"-output-dir", f.casOutputDir,
				"a1", "a0", "a2",
			},
			nil, f.service,
		)
		assert.Loosely(t, code, should.BeZero)
		assert.Loosely(t, sortJSON(stdout), should.Equal(`{
 "a0": {
  "output": "Output of a0",
  "outputs": [
   "out-a0"
  ],
  "results": {
   "task_id": "a0",
   "cas_output_root": {
    "cas_instance": "cas-instance",
    "digest": {
     "hash": "cas-a0"
    }
   },
   "state": "COMPLETED"
  }
 },
 "a1": {
  "output": "Output of a1",
  "outputs": [
   "out-a1"
  ],
  "results": {
   "task_id": "a1",
   "cas_output_root": {
    "cas_instance": "cas-instance",
    "digest": {
     "hash": "cas-a1"
    }
   },
   "state": "COMPLETED"
  }
 },
 "a2": {
  "output": "Output of a2",
  "results": {
   "task_id": "a2",
   "state": "COMPLETED"
  }
 }
}
`))

		// Check actually created output directories, even for tasks with no
		// outputs.
		for _, taskID := range []string{"a0", "a1", "a2"} {
			s, err := os.Stat(filepath.Join(f.casOutputDir, taskID))
			assert.Loosely(t, err, should.BeNil)
			assert.Loosely(t, s.IsDir(), should.BeTrue)
		}
	})

	t.Run(`Collect error`, func(t *testing.T) {
		f := setup(t)
		f.mockedState["a0"] = swarmingpb.TaskState_COMPLETED
		f.mockedErr["a1"] = codes.PermissionDenied

		_, code, stdout, _ := SubcommandTest(
			f.ctx,
			CmdCollect,
			[]string{
				"-server", "example.com",
				"-json-output", "-",
				"-task-output-stdout", "json",
				"-output-dir", f.casOutputDir,
				"a0", "a1",
			},
			nil, f.service,
		)
		assert.Loosely(t, code, should.BeZero)
		assert.Loosely(t, sortJSON(stdout), should.Equal(`{
 "a0": {
  "output": "Output of a0",
  "results": {
   "task_id": "a0",
   "state": "COMPLETED"
  }
 },
 "a1": {
  "error": "rpc error: code = PermissionDenied desc = some error"
 }
}
`))
	})

	t.Run(`Stdout fetch error`, func(t *testing.T) {
		f := setup(t)
		f.mockedState["a0"] = swarmingpb.TaskState_COMPLETED
		f.mockedStdoutErr = errors.New("boom")

		_, code, stdout, _ := SubcommandTest(
			f.ctx,
			CmdCollect,
			[]string{
				"-server", "example.com",
				"-json-output", "-",
				"-task-output-stdout", "json",
				"-output-dir", f.casOutputDir,
				"a0",
			},
			nil, f.service,
		)
		assert.Loosely(t, code, should.BeZero)
		assert.Loosely(t, sortJSON(stdout), should.Equal(`{
 "a0": {
  "error": "fetching console output of a0: boom",
  "results": {
   "task_id": "a0",
   "state": "COMPLETED"
  }
 }
}
`))
	})

	t.Run(`CAS fetch error`, func(t *testing.T) {
		f := setup(t)
		f.mockedState["a0"] = swarmingpb.TaskState_COMPLETED
		f.mockedHasCAS["a0"] = true
		f.mockedCASErr = errors.New("boom")

		_, code, stdout, _ := SubcommandTest(
			f.ctx,
			CmdCollect,
			[]string{
				"-server", "example.com",
				"-json-output", "-",
				"-task-output-stdout", "json",
				"-output-dir", f.casOutputDir,
				"a0",
			},
			nil, f.service,
		)
		assert.Loosely(t, code, should.BeZero)
		assert.Loosely(t, sortJSON(stdout), should.Equal(`{
 "a0": {
  "error": "fetching isolated output of a0: boom",
  "output": "Output of a0",
  "results": {
   "task_id": "a0",
   "cas_output_root": {
    "cas_instance": "cas-instance",
    "digest": {
     "hash": "cas-a0"
    }
   },
   "state": "COMPLETED"
  }
 }
}
`))
	})

	t.Run(`Timeout waiting`, func(t *testing.T) {
		f := setup(t)
		f.mockedState["a0"] = swarmingpb.TaskState_PENDING

		_, code, stdout, _ := SubcommandTest(
			f.ctx,
			CmdCollect,
			[]string{
				"-server", "example.com",
				"-json-output", "-",
				"-task-output-stdout", "json",
				"-output-dir", f.casOutputDir,
				"-timeout", "1h",
				"a0",
			},
			nil, f.service,
		)
		assert.Loosely(t, code, should.BeZero)
		assert.Loosely(t, sortJSON(stdout), should.Equal(`{
 "a0": {
  "error": "rpc_timeout",
  "results": {
   "task_id": "a0",
   "state": "PENDING"
  }
 }
}
`))
	})

	t.Run(`No waiting`, func(t *testing.T) {
		f := setup(t)
		f.mockedState["a0"] = swarmingpb.TaskState_PENDING
		f.mockedState["a1"] = swarmingpb.TaskState_PENDING

		f.onSleep = func() {
			panic("must not sleep")
		}

		_, code, stdout, _ := SubcommandTest(
			f.ctx,
			CmdCollect,
			[]string{
				"-server", "example.com",
				"-json-output", "-",
				"-task-output-stdout", "json",
				"-output-dir", f.casOutputDir,
				"-wait=false",
				"a1", "a0",
			},
			nil, f.service,
		)
		assert.Loosely(t, code, should.BeZero)
		assert.Loosely(t, sortJSON(stdout), should.Equal(`{
 "a0": {
  "results": {
   "task_id": "a0",
   "state": "PENDING"
  }
 },
 "a1": {
  "results": {
   "task_id": "a1",
   "state": "PENDING"
  }
 }
}
`))
	})

	t.Run(`Waiting any`, func(t *testing.T) {
		f := setup(t)
		f.mockedState["a0"] = swarmingpb.TaskState_PENDING
		f.mockedState["a1"] = swarmingpb.TaskState_PENDING
		f.mockedState["a2"] = swarmingpb.TaskState_PENDING

		f.onSleep = func() {
			f.mockedState["a1"] = swarmingpb.TaskState_COMPLETED
			f.mockedState["a2"] = swarmingpb.TaskState_COMPLETED
		}

		_, code, stdout, _ := SubcommandTest(
			f.ctx,
			CmdCollect,
			[]string{
				"-server", "example.com",
				"-json-output", "-",
				"-task-output-stdout", "json",
				"-output-dir", f.casOutputDir,
				"-eager",
				"a1", "a0", "a2",
			},
			nil, f.service,
		)
		assert.Loosely(t, code, should.BeZero)
		assert.Loosely(t, sortJSON(stdout), should.Equal(`{
 "a0": {
  "results": {
   "task_id": "a0",
   "state": "PENDING"
  }
 },
 "a1": {
  "output": "Output of a1",
  "results": {
   "task_id": "a1",
   "state": "COMPLETED"
  }
 },
 "a2": {
  "output": "Output of a2",
  "results": {
   "task_id": "a2",
   "state": "COMPLETED"
  }
 }
}
`))
	})
}

func TestCollectSummarizeResults(t *testing.T) {
	t.Parallel()

	result1 := &swarmingpb.TaskResultResponse{
		CurrentTaskSlice: 0,
		Duration:         1,
		ExitCode:         0,
		State:            swarmingpb.TaskState_COMPLETED,
		PerformanceStats: &swarmingpb.PerformanceStats{
			BotOverhead: 0.1,
			CacheTrim:   &swarmingpb.OperationStats{Duration: 0.1},
			Cleanup:     &swarmingpb.OperationStats{Duration: 0.1},
			// Stats with 0 value also should be kept.
			IsolatedDownload: &swarmingpb.CASOperationStats{
				Duration:            0.1,
				InitialNumberItems:  0,
				InitialSize:         0,
				ItemsCold:           []byte(""),
				ItemsHot:            []byte("download_hot"),
				NumItemsCold:        0,
				NumItemsHot:         1,
				TotalBytesItemsCold: 0,
				TotalBytesItemsHot:  1,
			},
			IsolatedUpload: &swarmingpb.CASOperationStats{
				Duration:            0.1,
				InitialNumberItems:  0,
				InitialSize:         0,
				ItemsCold:           []byte(""),
				ItemsHot:            []byte("upload_hot"),
				NumItemsCold:        0,
				NumItemsHot:         1,
				TotalBytesItemsCold: 0,
				TotalBytesItemsHot:  1,
			},
			NamedCachesInstall:   &swarmingpb.OperationStats{Duration: 0.1},
			NamedCachesUninstall: &swarmingpb.OperationStats{Duration: 0.1},
			PackageInstallation:  &swarmingpb.OperationStats{Duration: 0.1},
		},
	}
	result2 := &swarmingpb.TaskResultResponse{
		CurrentTaskSlice: 1,
		Duration:         1,
		ExitCode:         -1,
		State:            swarmingpb.TaskState_COMPLETED,
		PerformanceStats: &swarmingpb.PerformanceStats{
			BotOverhead:          0.1,
			CacheTrim:            &swarmingpb.OperationStats{},
			Cleanup:              &swarmingpb.OperationStats{},
			IsolatedDownload:     &swarmingpb.CASOperationStats{},
			IsolatedUpload:       &swarmingpb.CASOperationStats{},
			NamedCachesInstall:   &swarmingpb.OperationStats{},
			NamedCachesUninstall: &swarmingpb.OperationStats{},
			PackageInstallation:  &swarmingpb.OperationStats{},
		},
	}
	result3 := &swarmingpb.TaskResultResponse{
		CurrentTaskSlice: 0,
		Duration:         1,
		ExitCode:         -1,
		State:            swarmingpb.TaskState_KILLED,
		PerformanceStats: &swarmingpb.PerformanceStats{
			BotOverhead: 0.1,
			CacheTrim:   &swarmingpb.OperationStats{Duration: 0.1},
			Cleanup:     &swarmingpb.OperationStats{Duration: 0.1},
			IsolatedDownload: &swarmingpb.CASOperationStats{
				Duration:            0.1,
				InitialNumberItems:  0,
				InitialSize:         0,
				ItemsCold:           []byte(""),
				ItemsHot:            []byte("download_hot"),
				NumItemsCold:        0,
				NumItemsHot:         1,
				TotalBytesItemsCold: 0,
				TotalBytesItemsHot:  1,
			},
			IsolatedUpload:       &swarmingpb.CASOperationStats{},
			NamedCachesInstall:   &swarmingpb.OperationStats{Duration: 0.1},
			NamedCachesUninstall: &swarmingpb.OperationStats{},
			PackageInstallation:  &swarmingpb.OperationStats{Duration: 0.1},
		},
	}
	result4 := &swarmingpb.TaskResultResponse{
		CurrentTaskSlice: 0,
		Duration:         1,
		State:            swarmingpb.TaskState_RUNNING,
	}

	tmpDir := t.TempDir()

	emitted := passThroughEmitter(t, func(sink *output.Sink) summaryEmitter {
		return &defaultSummaryEmitter{
			sink:           sink,
			populateStdout: true,
		}
	}, []*taskResult{
		{
			taskID: "task1",
			result: result1,
			output: fakeTextOutput(t, tmpDir, "Output"),
		},
		{
			taskID: "task2",
			result: result2,
			output: fakeTextOutput(t, tmpDir, "Output"),
		},
		{
			taskID: "task3",
			result: result3,
			output: fakeTextOutput(t, tmpDir, "Output"),
		},
		{
			taskID: "task4",
			result: result4,
			output: fakeTextOutput(t, tmpDir, "Output"),
		},
	})

	assert.Loosely(t, emitted, should.Equal(`{
 "task1": {
  "output": "Output",
  "results": {
   "duration": 1,
   "state": "COMPLETED",
   "performance_stats": {
    "bot_overhead": 0.1,
    "isolated_download": {
     "duration": 0.1,
     "items_hot": "ZG93bmxvYWRfaG90",
     "num_items_hot": "1",
     "total_bytes_items_hot": "1"
    },
    "isolated_upload": {
     "duration": 0.1,
     "items_hot": "dXBsb2FkX2hvdA==",
     "num_items_hot": "1",
     "total_bytes_items_hot": "1"
    },
    "package_installation": {
     "duration": 0.1
    },
    "cache_trim": {
     "duration": 0.1
    },
    "named_caches_install": {
     "duration": 0.1
    },
    "named_caches_uninstall": {
     "duration": 0.1
    },
    "cleanup": {
     "duration": 0.1
    }
   }
  }
 },
 "task2": {
  "output": "Output",
  "results": {
   "duration": 1,
   "exit_code": "-1",
   "state": "COMPLETED",
   "performance_stats": {
    "bot_overhead": 0.1,
    "isolated_download": {},
    "isolated_upload": {},
    "package_installation": {},
    "cache_trim": {},
    "named_caches_install": {},
    "named_caches_uninstall": {},
    "cleanup": {}
   },
   "current_task_slice": 1
  }
 },
 "task3": {
  "output": "Output",
  "results": {
   "duration": 1,
   "exit_code": "-1",
   "state": "KILLED",
   "performance_stats": {
    "bot_overhead": 0.1,
    "isolated_download": {
     "duration": 0.1,
     "items_hot": "ZG93bmxvYWRfaG90",
     "num_items_hot": "1",
     "total_bytes_items_hot": "1"
    },
    "isolated_upload": {},
    "package_installation": {
     "duration": 0.1
    },
    "cache_trim": {
     "duration": 0.1
    },
    "named_caches_install": {
     "duration": 0.1
    },
    "named_caches_uninstall": {},
    "cleanup": {
     "duration": 0.1
    }
   }
  }
 },
 "task4": {
  "output": "Output",
  "results": {
   "duration": 1,
   "state": "RUNNING"
  }
 }
}
`))
}

func TestCollectSummarizeResultsPython(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()

	emitted := passThroughEmitter(t, func(sink *output.Sink) summaryEmitter {
		return &legacySummaryEmitter{
			sink:           sink,
			populateStdout: true,
			taskIDs:        []string{"failed1", "finished", "failed2"},
			resultByID:     map[string]*taskResult{},
		}
	}, []*taskResult{
		{
			taskID: "finished",
			result: &swarmingpb.TaskResultResponse{
				State:    swarmingpb.TaskState_COMPLETED,
				Duration: 1,
				ExitCode: 0,
			},
			output: fakeTextOutput(t, tmpDir, "Output"),
		},
		{
			taskID: "failed1",
			err:    errors.New("boom"),
		},
		{
			taskID: "failed2",
			err:    errors.New("boom"),
		},
	})

	assert.Loosely(t, emitted, should.Equal(`{
 "shards": [
  null,
  {
   "duration": 1,
   "output": "Output",
   "state": "COMPLETED"
  },
  null
 ]
}
`))
}

func sortJSON(s string) string {
	var top map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &top); err != nil {
		panic(err)
	}
	blob, err := json.MarshalIndent(top, "", " ")
	if err != nil {
		panic(err)
	}
	return string(blob) + "\n"
}

func passThroughEmitter(t testing.TB, emitter func(sink *output.Sink) summaryEmitter, results []*taskResult) string {
	t.Helper()
	var merr errors.MultiError
	var buf bytes.Buffer
	sink := output.NewSink(&buf)
	em := emitter(sink)
	em.start(&merr)
	for _, res := range results {
		em.emit(res, &merr)
	}
	em.finish(&merr)
	assert.Loosely(t, merr, should.BeEmpty, truth.LineContext())
	assert.Loosely(t, sink.Finalize(), should.BeNil, truth.LineContext())
	return buf.String()
}

func fakeTextOutput(t testing.TB, tmpDir string, text string) *textOutput {
	t.Helper()
	file, err := os.CreateTemp(tmpDir, "swarming_collect_test_*.txt")
	assert.Loosely(t, err, should.BeNil, truth.LineContext())
	_, err = file.WriteString(text)
	assert.Loosely(t, err, should.BeNil, truth.LineContext())
	return &textOutput{
		file: file,
		temp: true,
	}
}
