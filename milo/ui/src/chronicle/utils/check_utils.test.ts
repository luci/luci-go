// Copyright 2025 The LUCI Authors.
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

import { BuildCheckOptions } from '@/proto/turboci/data/build/v1/build_check_options.pb';
import { BuildCheckResults } from '@/proto/turboci/data/build/v1/build_check_results.pb';
import { GobSourceCheckOptions } from '@/proto/turboci/data/gerrit/v1/gob_source_check_options.pb';
import { PiperSourceCheckOptions } from '@/proto/turboci/data/piper/v1/piper_source_check_options.pb';
import { TestCheckDescriptionOption } from '@/proto/turboci/data/test/v1/test_check_description_option.pb';
import { TestCheckSummaryResult } from '@/proto/turboci/data/test/v1/test_check_summary_result.pb';
import { Check } from '@/proto/turboci/graph/orchestrator/v1/check.pb';
import { CheckKind } from '@/proto/turboci/graph/orchestrator/v1/check_kind.pb';
import { Stage } from '@/proto/turboci/graph/orchestrator/v1/stage.pb';
import { StageAttemptState } from '@/proto/turboci/graph/orchestrator/v1/stage_attempt_state.pb';
import { StageConcludedReason } from '@/proto/turboci/graph/orchestrator/v1/stage_concluded_reason.pb';
import { StageState } from '@/proto/turboci/graph/orchestrator/v1/stage_state.pb';
import { ValueData } from '@/proto/turboci/graph/orchestrator/v1/value_data.pb';
import { ValueRef } from '@/proto/turboci/graph/orchestrator/v1/value_ref.pb';

import {
  CheckResultStatus,
  getCheckLabel,
  getCheckResultStatus,
  getNodeSearchIndex,
  getStageLabel,
  getStageResultStatus,
  isWorknodeStage,
  StageResultStatus,
  TYPE_URL_BUILD_OPTIONS,
  TYPE_URL_BUILD_RESULT,
  TYPE_URL_BUILD_RESULTS,
  TYPE_URL_GOB_SOURCE_OPTIONS,
  TYPE_URL_PIPER_SOURCE_OPTIONS,
  TYPE_URL_TEST_OPTIONS,
  TYPE_URL_TEST_RESULT,
} from './check_utils';
import { TYPE_URL_LEGACY_WORKNODE_STAGE } from './legacy_worknode';

function createCheck(
  kind: CheckKind,
  id: string,
  valueDataMap: Map<string, ValueData>,
  optionsData: { typeUrl: string; digest: string; json: unknown }[] = [],
  resultsData: { typeUrl: string; digest: string; json: unknown }[] = [],
): Check {
  const options: ValueRef[] = optionsData.map((o) =>
    ValueRef.fromPartial({
      realm: 'test-realm',
      typeUrl: o.typeUrl,
      digest: o.digest,
    }),
  );
  optionsData.forEach((o) => {
    valueDataMap.set(o.digest, {
      json: { value: o.json !== undefined ? JSON.stringify(o.json) : '' },
    });
  });

  const results =
    resultsData.length > 0
      ? [
          {
            identifier: { check: { id, workPlan: { id: 'test-wp' } }, idx: 1 },
            owner: { orchestrator: {} },
            data: resultsData.map((r) =>
              ValueRef.fromPartial({
                realm: 'test-realm',
                typeUrl: r.typeUrl,
                digest: r.digest,
              }),
            ),
            createdAt: { ts: '2024-01-01T12:00:00Z' },
            finalizedAt: { ts: '2024-01-01T12:05:00Z' },
          },
        ]
      : [];
  resultsData.forEach((r) => {
    valueDataMap.set(r.digest, {
      json: { value: r.json !== undefined ? JSON.stringify(r.json) : '' },
    });
  });

  return {
    identifier: { id, workPlan: { id: 'test-wp' } },
    kind,
    realm: 'test-realm',
    version: { ts: '2024-01-01T12:05:00Z' },
    options,
    results,
    state: 0, // State should be set
    stateHistory: [],
    edits: [],
    attributes: [],
  } as Check;
}

describe('check_utils', () => {
  describe('getCheckResultStatus', () => {
    type TestCase = {
      name: string;
      kind: CheckKind;
      results: { typeUrl: string; digest: string; json: unknown }[];
      valueDataMap: Map<string, ValueData>;
      expected: CheckResultStatus;
    };
    const DIGEST = 'test-digest';

    const testCases: TestCase[] = [
      {
        name: 'returns UNKNOWN if no results present',
        kind: CheckKind.CHECK_KIND_BUILD,
        results: [],
        valueDataMap: new Map(),
        expected: CheckResultStatus.UNKNOWN,
      },
      {
        name: 'returns UNKNOWN if result type is unknown',
        kind: CheckKind.CHECK_KIND_BUILD,
        results: [
          { typeUrl: 'unknown.Type', digest: DIGEST, json: { success: true } },
        ],
        valueDataMap: new Map(),
        expected: CheckResultStatus.UNKNOWN,
      },
      {
        name: 'returns SUCCESS for BuildCheckResults with success=true',
        kind: CheckKind.CHECK_KIND_BUILD,
        results: [
          {
            typeUrl: TYPE_URL_BUILD_RESULTS,
            digest: DIGEST,
            json: { success: true } as BuildCheckResults,
          },
        ],
        valueDataMap: new Map(),
        expected: CheckResultStatus.SUCCESS,
      },
      {
        name: 'returns FAILURE for BuildCheckResults with success=false',
        kind: CheckKind.CHECK_KIND_BUILD,
        results: [
          {
            typeUrl: TYPE_URL_BUILD_RESULTS,
            digest: DIGEST,
            json: { success: false } as BuildCheckResults,
          },
        ],
        valueDataMap: new Map(),
        expected: CheckResultStatus.FAILURE,
      },
      {
        name: 'returns SUCCESS for TestCheckSummaryResult with success=true',
        kind: CheckKind.CHECK_KIND_TEST,
        results: [
          {
            typeUrl: TYPE_URL_TEST_RESULT,
            digest: DIGEST,
            json: { success: true } as TestCheckSummaryResult,
          },
        ],
        valueDataMap: new Map(),
        expected: CheckResultStatus.SUCCESS,
      },
      {
        name: 'returns FAILURE for TestCheckSummaryResult with success=false',
        kind: CheckKind.CHECK_KIND_TEST,
        results: [
          {
            typeUrl: TYPE_URL_TEST_RESULT,
            digest: DIGEST,
            json: { success: false } as TestCheckSummaryResult,
          },
        ],
        valueDataMap: new Map(),
        expected: CheckResultStatus.FAILURE,
      },
      {
        name: 'ignores results without JSON data',
        kind: CheckKind.CHECK_KIND_BUILD,
        results: [
          {
            typeUrl: TYPE_URL_BUILD_RESULTS,
            digest: DIGEST,
            json: undefined,
          },
        ],
        valueDataMap: new Map(),
        expected: CheckResultStatus.UNKNOWN,
      },
      {
        name: 'returns SUCCESS for BuildCheckResults with success=true using backwards-compatible type_url',
        kind: CheckKind.CHECK_KIND_BUILD,
        results: [
          {
            typeUrl: TYPE_URL_BUILD_RESULT,
            digest: DIGEST,
            json: { success: true } as BuildCheckResults,
          },
        ],
        valueDataMap: new Map(),
        expected: CheckResultStatus.SUCCESS,
      },
    ];

    testCases.forEach((tc) => {
      it(`${tc.name}`, () => {
        const view = createCheck(
          tc.kind,
          'check-id',
          tc.valueDataMap,
          [],
          tc.results,
        );
        expect(getCheckResultStatus(view, tc.valueDataMap)).toBe(tc.expected);
      });
    });
  });

  describe('getCheckLabel', () => {
    type TestCase = {
      name: string;
      kind: CheckKind;
      id: string;
      options: { typeUrl: string; digest: string; json: unknown }[];
      valueDataMap: Map<string, ValueData>;
      expected: string;
    };
    const DIGEST = 'test-digest';

    const testCases: TestCase[] = [
      {
        name: 'Build: uses namespace and name',
        kind: CheckKind.CHECK_KIND_BUILD,
        id: 'C1',
        options: [
          {
            typeUrl: TYPE_URL_BUILD_OPTIONS,
            digest: DIGEST,
            json: {
              target: { namespace: 'ci', name: 'linux-rel' },
            } as BuildCheckOptions,
          },
        ],
        valueDataMap: new Map(),
        expected: 'Build ci:linux-rel',
      },
      {
        name: 'Build: falls back to ID if target options missing',
        kind: CheckKind.CHECK_KIND_BUILD,
        id: 'C3',
        options: [
          {
            typeUrl: TYPE_URL_BUILD_OPTIONS,
            digest: DIGEST,
            json: {} as BuildCheckOptions,
          },
        ],
        valueDataMap: new Map(),
        expected: 'Build Check: C3',
      },
      {
        name: 'Test: uses title',
        kind: CheckKind.CHECK_KIND_TEST,
        id: 'T1',
        options: [
          {
            typeUrl: TYPE_URL_TEST_OPTIONS,
            digest: DIGEST,
            json: {
              title: 'Unit Tests',
            } as TestCheckDescriptionOption,
          },
        ],
        valueDataMap: new Map(),
        expected: 'Test Unit Tests',
      },
      {
        name: 'Test: falls back to ID if title missing',
        kind: CheckKind.CHECK_KIND_TEST,
        id: 'T2',
        options: [
          {
            typeUrl: TYPE_URL_TEST_OPTIONS,
            digest: DIGEST,
            json: {} as TestCheckDescriptionOption,
          },
        ],
        valueDataMap: new Map(),
        expected: 'Test Check: T2',
      },
      {
        name: 'GoB Source: uses first gerrit change',
        kind: CheckKind.CHECK_KIND_SOURCE,
        id: 'S1',
        options: [
          {
            typeUrl: TYPE_URL_GOB_SOURCE_OPTIONS,
            digest: DIGEST,
            json: {
              gerritChanges: [
                {
                  hostname: 'chromium',
                  changeNumber: '123456',
                  patchset: 1,
                  mountsToApply: [],
                },
              ],
            } as GobSourceCheckOptions,
          },
        ],
        valueDataMap: new Map(),
        expected: 'Source chromium/123456/1',
      },
      {
        name: 'GoB Source: falls back to ID if no changes',
        kind: CheckKind.CHECK_KIND_SOURCE,
        id: 'S2',
        options: [
          {
            typeUrl: TYPE_URL_GOB_SOURCE_OPTIONS,
            digest: DIGEST,
            json: { gerritChanges: [] } as GobSourceCheckOptions,
          },
        ],
        valueDataMap: new Map(),
        expected: 'Source Check: S2',
      },
      {
        name: 'Piper Source: uses CL number',
        kind: CheckKind.CHECK_KIND_SOURCE,
        id: 'P1',
        options: [
          {
            typeUrl: TYPE_URL_PIPER_SOURCE_OPTIONS,
            digest: DIGEST,
            json: { clNumber: '987654321' } as PiperSourceCheckOptions,
          },
        ],
        valueDataMap: new Map(),
        expected: 'Source google3@987654321',
      },
      {
        name: 'Piper Source: uses HEAD if CL number missing',
        kind: CheckKind.CHECK_KIND_SOURCE,
        id: 'P2',
        options: [
          {
            typeUrl: TYPE_URL_PIPER_SOURCE_OPTIONS,
            digest: DIGEST,
            json: {} as PiperSourceCheckOptions,
          },
        ],
        valueDataMap: new Map(),
        expected: 'Source google3@HEAD',
      },
      {
        name: 'Fallback: unknown kind uses generic label with ID',
        kind: CheckKind.CHECK_KIND_UNKNOWN,
        id: 'U1',
        options: [],
        valueDataMap: new Map(),
        expected: 'Check: U1',
      },
    ];

    testCases.forEach((tc) => {
      it(`${tc.name}`, () => {
        const view = createCheck(tc.kind, tc.id, tc.valueDataMap, tc.options);
        expect(getCheckLabel(view, tc.valueDataMap)).toBe(tc.expected);
      });
    });
  });

  describe('getStageLabel', () => {
    it('returns legacy WorkNode label from stage.args', () => {
      const valueDataMap = new Map<string, ValueData>([
        [
          'digest-1',
          {
            json: {
              value: JSON.stringify({
                workExecutorType: 'PENDING_CHANGE_BUILD',
                workParameters: {
                  submitQueue: {
                    branch: 'master',
                    target: 'aosp_arm64-userdebug',
                  },
                },
              }),
            },
          },
        ],
      ]);

      const stage: Stage = {
        identifier: { id: 'stage-1', isWorknode: true },
        legacy: {
          worknode: {
            typeUrl:
              'type.googleapis.com/wireless.android.launchcontrol.WorkNode',
            digest: 'digest-1',
          },
        },
      } as Stage;

      expect(getStageLabel(stage, valueDataMap)).toBe(
        'build master:aosp_arm64-userdebug',
      );
    });

    it('returns default Stage label if no legacy data present', () => {
      const stage: Stage = {
        identifier: { id: 'stage-2' },
      } as Stage;
      expect(getStageLabel(stage, new Map())).toBe('Stage: stage-2');
    });
  });

  describe('isWorknodeStage', () => {
    it('returns true when stage.identifier.isWorknode is true', () => {
      const stage: Stage = {
        identifier: { id: 's1', isWorknode: true },
      } as Stage;
      expect(isWorknodeStage(stage)).toBe(true);
    });

    it('returns false when stage.identifier.isWorknode is false', () => {
      const stage: Stage = {
        identifier: { id: 's1', isWorknode: false },
      } as Stage;
      expect(isWorknodeStage(stage)).toBe(false);
    });

    it('returns true when stage.args.typeUrl matches TYPE_URL_LEGACY_WORKNODE_STAGE', () => {
      const stage: Stage = {
        identifier: { id: 's1' },
        args: { typeUrl: TYPE_URL_LEGACY_WORKNODE_STAGE },
      } as Stage;
      expect(isWorknodeStage(stage)).toBe(true);
    });

    it('returns false when no worknode indicator is present', () => {
      const stage: Stage = {
        identifier: { id: 's1' },
      } as Stage;
      expect(isWorknodeStage(stage)).toBe(false);
    });
  });

  describe('getNodeSearchIndex', () => {
    it('combines node id, label, and serialized check JSON in lowercase', () => {
      const check: Check = {
        identifier: { id: 'check-1' },
        realm: 'ci-realm',
      } as unknown as Check;
      const index = getNodeSearchIndex('check-1', 'Build check-1', check);
      expect(index).toContain('check-1 build check-1');
      expect(index).toContain('"realm":"ci-realm"');
    });

    it('excludes assignments and dependencies fields when indexing nodes', () => {
      const stage: Stage = {
        identifier: { id: 'stage-1' },
        assignments: [{ check: { id: 'check-1' } }],
        dependencies: { edges: [{ check: { identifier: { id: 'dep-1' } } }] },
        executor: { label: 'linux-runner' },
      } as unknown as Stage;
      const index = getNodeSearchIndex('stage-1', 'Stage runner', stage);
      expect(index).toContain('stage-1 stage runner');
      expect(index).toContain('"label":"linux-runner"');
      expect(index).not.toContain('assignments');
      expect(index).not.toContain('dependencies');
    });

    it('includes canonical string identifier with token prefix right in search index', () => {
      const stage: Stage = {
        identifier: {
          workPlan: { id: 'test_plan' },
          id: '52000030948763694',
          isWorknode: true,
        },
      } as unknown as Stage;
      const index = getNodeSearchIndex(
        '52000030948763694',
        'Stage: 52000030948763694',
        stage,
      );
      expect(index).toContain('n52000030948763694');
    });

    it('indexes the full untruncated label including characters past 60 chars', () => {
      const longLabel =
        'Build ci:very-long-build-target-name-that-exceeds-sixty-characters-in-total-length';
      const check: Check = {
        identifier: { id: 'check-long' },
      } as unknown as Check;
      const index = getNodeSearchIndex('check-long', longLabel, check);
      expect(index).toContain(
        'very-long-build-target-name-that-exceeds-sixty-characters-in-total-length',
      );
    });

    it('indexes Stage ValueRef payloads from valueDataMap including WorkNode workParameters', () => {
      const stage = Stage.fromPartial({
        identifier: { id: 'S52000030948763694', isWorknode: true },
        args: { digest: 'digest-worknode' },
        legacy: { worknode: { digest: 'digest-worknode' } },
        attempts: [
          {
            details: [{ digest: 'digest-attempt-detail' }],
            progress: [{ details: [{ digest: 'digest-progress-detail' }] }],
          },
        ],
      });
      const valueDataMap = new Map<string, ValueData>([
        [
          'digest-worknode',
          ValueData.fromPartial({
            json: {
              value: JSON.stringify({
                workExecutorType: 'PENDING_CHANGE_BUILD',
                workParameters: {
                  pendingChangeBuild: {
                    changes: [
                      {
                        changeNumber: '36481920',
                        patchset: 4,
                        host: 'googleplex-android-review.googlesource.com',
                      },
                    ],
                  },
                },
              }),
            },
          }),
        ],
        [
          'digest-attempt-detail',
          ValueData.fromPartial({
            json: {
              value: JSON.stringify({ buildId: 'P987654321' }),
            },
          }),
        ],
        [
          'digest-progress-detail',
          ValueData.fromPartial({
            json: {
              value: JSON.stringify({ stepName: 'compile_target_xyz' }),
            },
          }),
        ],
      ]);

      const index = getNodeSearchIndex(
        'S52000030948763694',
        'Pending Change Build',
        stage,
        valueDataMap,
      );
      expect(index).toContain('36481920');
      expect(index).toContain('p987654321');
      expect(index).toContain('compile_target_xyz');
    });

    it('indexes Check ValueRef payloads from valueDataMap including options and results', () => {
      const check = Check.fromPartial({
        identifier: { id: 'check-1' },
        options: [{ digest: 'digest-check-opt' }],
        results: [{ data: [{ digest: 'digest-check-res' }] }],
      });
      const valueDataMap = new Map<string, ValueData>([
        [
          'digest-check-opt',
          ValueData.fromPartial({
            json: {
              value: JSON.stringify({ targetBranch: 'git_main' }),
            },
          }),
        ],
        [
          'digest-check-res',
          ValueData.fromPartial({
            json: {
              value: JSON.stringify({ testModule: 'CtsMediaTestCases' }),
            },
          }),
        ],
      ]);

      const index = getNodeSearchIndex(
        'check-1',
        'Check 1',
        check,
        valueDataMap,
      );
      expect(index).toContain('git_main');
      expect(index).toContain('ctsmediatestcases');
    });
  });

  describe('getStageResultStatus', () => {
    it('returns UNKNOWN for undefined stage', () => {
      expect(getStageResultStatus(undefined as unknown as Stage)).toBe(
        StageResultStatus.UNKNOWN,
      );
    });

    it('maps STAGE_STATE_PLANNED to PENDING', () => {
      const stage = Stage.fromPartial({
        state: StageState.STAGE_STATE_PLANNED,
      });
      expect(getStageResultStatus(stage)).toBe(StageResultStatus.PENDING);
    });

    it('maps STAGE_STATE_ATTEMPTING states based on latest attempt', () => {
      const runningStage = Stage.fromPartial({
        state: StageState.STAGE_STATE_ATTEMPTING,
        attempts: [{ state: StageAttemptState.STAGE_ATTEMPT_STATE_RUNNING }],
      });
      expect(getStageResultStatus(runningStage)).toBe(
        StageResultStatus.RUNNING,
      );

      const cancellingStage = Stage.fromPartial({
        state: StageState.STAGE_STATE_ATTEMPTING,
        attempts: [{ state: StageAttemptState.STAGE_ATTEMPT_STATE_CANCELLING }],
      });
      expect(getStageResultStatus(cancellingStage)).toBe(
        StageResultStatus.CANCELLED,
      );

      const pendingAttemptStage = Stage.fromPartial({
        state: StageState.STAGE_STATE_ATTEMPTING,
        attempts: [{ state: StageAttemptState.STAGE_ATTEMPT_STATE_PENDING }],
      });
      expect(getStageResultStatus(pendingAttemptStage)).toBe(
        StageResultStatus.PENDING,
      );
    });

    it('maps STAGE_STATE_FINAL based on concludedReason and legacy work output', () => {
      const successStage = Stage.fromPartial({
        state: StageState.STAGE_STATE_FINAL,
        concludedReason:
          StageConcludedReason.STAGE_CONCLUDED_REASON_ATTEMPT_COMPLETE,
      });
      expect(getStageResultStatus(successStage)).toBe(
        StageResultStatus.SUCCESS,
      );

      const cancelledStage = Stage.fromPartial({
        state: StageState.STAGE_STATE_FINAL,
        concludedReason: StageConcludedReason.STAGE_CONCLUDED_REASON_CANCELLED,
      });
      expect(getStageResultStatus(cancelledStage)).toBe(
        StageResultStatus.CANCELLED,
      );

      const failedStage = Stage.fromPartial({
        state: StageState.STAGE_STATE_FINAL,
        concludedReason:
          StageConcludedReason.STAGE_CONCLUDED_REASON_NO_RETRIES_LEFT,
      });
      expect(getStageResultStatus(failedStage)).toBe(StageResultStatus.FAILURE);

      // Legacy worknode with workOutput.success = false
      const legacyFailedStage = Stage.fromPartial({
        state: StageState.STAGE_STATE_FINAL,
        concludedReason:
          StageConcludedReason.STAGE_CONCLUDED_REASON_ATTEMPT_COMPLETE,
        legacy: {
          worknode: {
            digest: 'digest-legacy-fail',
          },
        },
      });
      const valueDataMap = new Map<string, ValueData>([
        [
          'digest-legacy-fail',
          ValueData.fromPartial({
            json: {
              value: JSON.stringify({
                workExecutorType: 'PENDING_CHANGE_BUILD',
                workParameters: {},
                workOutput: {
                  success: false,
                  displayMessage: 'Skipped by PresubmitResultWatcher',
                },
              }),
            },
          }),
        ],
      ]);
      expect(getStageResultStatus(legacyFailedStage, valueDataMap)).toBe(
        StageResultStatus.FAILURE,
      );

      // Legacy worknode with workOutput.success = true
      const legacySuccessStage = Stage.fromPartial({
        state: StageState.STAGE_STATE_FINAL,
        concludedReason:
          StageConcludedReason.STAGE_CONCLUDED_REASON_ATTEMPT_COMPLETE,
        legacy: {
          worknode: {
            digest: 'digest-legacy-success',
          },
        },
      });
      const successValueDataMap = new Map<string, ValueData>([
        [
          'digest-legacy-success',
          ValueData.fromPartial({
            json: {
              value: JSON.stringify({
                workExecutorType: 'PENDING_CHANGE_BUILD',
                workParameters: {},
                workOutput: {
                  success: true,
                },
              }),
            },
          }),
        ],
      ]);
      expect(
        getStageResultStatus(legacySuccessStage, successValueDataMap),
      ).toBe(StageResultStatus.SUCCESS);

      // Incomplete attempt without explicit work output
      const incompleteAttemptStage = Stage.fromPartial({
        state: StageState.STAGE_STATE_FINAL,
        concludedReason:
          StageConcludedReason.STAGE_CONCLUDED_REASON_ATTEMPT_COMPLETE,
        attempts: [{ state: StageAttemptState.STAGE_ATTEMPT_STATE_INCOMPLETE }],
      });
      expect(getStageResultStatus(incompleteAttemptStage)).toBe(
        StageResultStatus.FAILURE,
      );
    });
  });
});
