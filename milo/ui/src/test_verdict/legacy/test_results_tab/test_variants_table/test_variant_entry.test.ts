// Copyright 2022 The LUCI Authors.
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

import { GrpcError, RpcCode } from '@chopsui/prpc-client';
import {
  aTimeout,
  fixture,
  fixtureCleanup,
  html,
} from '@open-wc/testing-helpers';
import { LitElement } from 'lit';
import { customElement } from 'lit/decorators.js';
import { destroy } from 'mobx-state-tree';

import './test_variant_entry';
import { ANONYMOUS_IDENTITY } from '@/common/api/auth_state';
import { Cluster } from '@/common/services/luci_analysis';
import {
  FrameworkExtensions,
  TestResult_Status,
  TestResultBundle,
  TestVariant,
  TestVerdict_Status,
  TestVerdict_StatusOverride,
  WebTest_Status,
} from '@/common/services/resultdb';
import { provideStore, Store, StoreInstance } from '@/common/store';
import { logging } from '@/common/tools/logging';
import { ExpandableEntryElement } from '@/generic_libs/components/expandable_entry';
import { provider } from '@/generic_libs/tools/lit_context';
import {
  Notifier,
  provideNotifier,
} from '@/generic_libs/tools/observer_element';
import { DeepMutable } from '@/generic_libs/types';

import { provideInvId, provideProject, provideTestTabUrl } from './context';
import { TestVariantEntryElement } from './test_variant_entry';

jest.mock('@/test_verdict/components/result_entry', () => ({}));

const clusteringVersion = {
  algorithmsVersion: '1',
  rulesVersion: '1',
  configVersion: '1',
};

const cluster1: Cluster = {
  clusterId: {
    algorithm: 'rule',
    id: 'cluster1',
  },
  bug: {
    system: 'monorail',
    id: '1234',
    linkText: 'crbug.com/1234',
    url: 'http://crbug.com/1234',
  },
};

const cluster2: Cluster = {
  clusterId: {
    algorithm: 'rule',
    id: 'cluster2',
  },
  bug: {
    system: 'monorail',
    id: '5678',
    linkText: 'crbug.com/5678',
    url: 'http://crbug.com/5678',
  },
};

const cluster3: Cluster = {
  clusterId: {
    algorithm: 'rule',
    id: 'cluster2',
  },
  bug: {
    system: 'buganizer',
    id: '1234',
    linkText: 'b/1234',
    url: 'http://b/1234',
  },
};

@customElement('milo-test-variant-entry-test-context')
@provider
class TestVariantEntryTestContextElement extends LitElement {
  @provideStore()
  store!: StoreInstance;

  @provideNotifier()
  notifier: Notifier = {
    subscribe(ele) {
      ele.notify();
    },
    unsubscribe(_ele) {},
  };

  @provideProject()
  proj = 'proj';

  @provideInvId()
  inv = 'inv';

  @provideTestTabUrl()
  testTabUrl = 'https://test.com/test-results';

  protected render() {
    return html`<slot></slot>`;
  }
}

describe('<TestVariantEntry />', () => {
  let store: StoreInstance;
  let logErrorMock: jest.SpyInstance;

  beforeEach(() => {
    store = Store.create({
      authState: { value: { identity: ANONYMOUS_IDENTITY } },
    });
    logErrorMock = jest.spyOn(logging, 'error').mockImplementation(() => {});
  });
  afterEach(() => {
    fixtureCleanup();
    destroy(store);
    logErrorMock.mockRestore();
  });

  test('should only query the necessary clusters', async () => {
    const clusterStub = jest.spyOn(store.services.clusters!, 'cluster');
    clusterStub.mockResolvedValueOnce({
      clusteringVersion,
      clusteredTestResults: [
        { clusters: [cluster1, cluster2, cluster3] },
        { clusters: [cluster1, cluster2, cluster3] },
      ],
    });

    function makeResult(
      resultId: string,
      statusV2: TestResult_Status,
      frameworkExtensions: FrameworkExtensions | undefined,
      failureMsg: string,
    ): TestResultBundle {
      const ret: DeepMutable<TestResultBundle> = {
        result: {
          name: 'invocations/inv/tests/test-id/results/' + resultId,
          testId: 'test-id',
          resultId,
          statusV2,
          frameworkExtensions,
          summaryHtml: '',
          startTime: '2022-01-01',
        },
      };
      if (failureMsg) {
        ret.result.failureReason = { primaryErrorMessage: failureMsg };
      }
      return ret;
    }

    const tv: TestVariant = {
      testId: 'test-id',
      sourcesId: '1',
      variantHash: 'vhash',
      statusV2: TestVerdict_Status.FLAKY,
      statusOverride: TestVerdict_StatusOverride.NOT_OVERRIDDEN,
      results: [
        // Passed result. Ignore.
        makeResult('result-1', TestResult_Status.PASSED, undefined, 'reason1'),
        // Skipped result. Ignore.
        makeResult('result-2', TestResult_Status.SKIPPED, undefined, 'reason2'),
        // Failed result. Query cluster.
        makeResult('result-3', TestResult_Status.FAILED, undefined, 'reason3'),
        // Failed result but a webtest pass. Ignored.
        makeResult(
          'result-4',
          TestResult_Status.FAILED,
          { webTest: { status: WebTest_Status.PASS } },
          'reason4',
        ),
        // Failed result that was also a failing webtest type. Query Cluster.
        makeResult(
          'result-5',
          TestResult_Status.FAILED,
          { webTest: { status: WebTest_Status.TIMEOUT } },
          '',
        ),
        // Execution errored result. Ignore.
        makeResult(
          'result-6',
          TestResult_Status.EXECUTION_ERRORED,
          undefined,
          'reason6',
        ),
        // Precluded result. Ignore.
        makeResult(
          'result-7',
          TestResult_Status.PRECLUDED,
          undefined,
          'reason7',
        ),
      ],
    };

    await fixture<TestVariantEntryElement>(html`
      <milo-test-variant-entry-test-context .store=${store}>
        <milo-test-variant-entry
          .store=${store}
          .variant=${tv}
        ></milo-test-variant-entry>
      </milo-test-variant-entry-test-context>
    `);

    expect(clusterStub.mock.calls.length).toStrictEqual(1);
    expect(clusterStub.mock.lastCall).toEqual([
      {
        project: 'proj',
        testResults: [
          {
            testId: 'test-id',
            failureReason: { primaryErrorMessage: 'reason3' },
          },
          { testId: 'test-id', failureReason: undefined },
        ],
      },
      {},
      { maxPendingMs: 1000 },
    ]);
  });

  test('should work properly if failed to query clusters from luci-analysis', async () => {
    const clusterStub = jest.spyOn(store.services.clusters!, 'cluster');
    clusterStub.mockRejectedValueOnce(
      new GrpcError(RpcCode.PERMISSION_DENIED, 'not allowed'),
    );

    const tv: TestVariant = {
      testId: 'test-id',
      sourcesId: '1',
      variantHash: 'vhash',
      statusV2: TestVerdict_Status.FAILED,
      statusOverride: TestVerdict_StatusOverride.NOT_OVERRIDDEN,
      results: [
        {
          result: {
            name: 'invocations/inv/tests/test-id/results/result-id',
            testId: 'test-id',
            resultId: 'result-id',
            statusV2: TestResult_Status.FAILED,
            summaryHtml: '',
            startTime: '2022-01-01',
          },
        },
      ],
    };

    const ele = await fixture<TestVariantEntryTestContextElement>(html`
      <milo-test-variant-entry-test-context .store=${store}>
        <milo-test-variant-entry .variant=${tv}></milo-test-variant-entry>
      </milo-test-variant-entry-test-context>
    `);
    const tvEntry = ele.querySelector<TestVariantEntryElement>(
      'milo-test-variant-entry',
    )!;
    await aTimeout(0);

    expect(clusterStub.mock.calls.length).toStrictEqual(1);
    expect(clusterStub.mock.lastCall).toEqual([
      {
        project: 'proj',
        testResults: [{ testId: 'test-id', failureReason: undefined }],
      },
      {},
      { maxPendingMs: 1000 },
    ]);

    // New interactions are still handled.
    tvEntry.expanded = true;
    await tvEntry.updateComplete;
    expect(
      tvEntry.shadowRoot!.querySelector<ExpandableEntryElement>(
        'milo-expandable-entry',
      )!.expanded,
    ).toBeTruthy();
  });

  test('should generate test URLs correctly', async () => {
    const tv: TestVariant = {
      testId: 'test-id',
      sourcesId: '1',
      variantHash: 'vhash',
      statusV2: TestVerdict_Status.FAILED,
      statusOverride: TestVerdict_StatusOverride.NOT_OVERRIDDEN,
      results: [
        {
          result: {
            name: 'invocations/inv/tests/test-id/results/result-id',
            testId: 'test-id',
            resultId: 'result-id',
            statusV2: TestResult_Status.FAILED,
            summaryHtml: '',
            startTime: '2022-01-01',
          },
        },
      ],
    };

    const ele = await fixture<TestVariantEntryTestContextElement>(html`
      <milo-test-variant-entry-test-context .store=${store}>
        <milo-test-variant-entry .variant=${tv}></milo-test-variant-entry>
      </milo-test-variant-entry-test-context>
    `);
    const tvEntry = ele.querySelector<TestVariantEntryElement>(
      'milo-test-variant-entry',
    )!;
    expect(tvEntry.selfLink).toStrictEqual(
      'https://test.com/test-results?q=ExactID%3Atest-id+VHash%3Avhash',
    );
  });

  const createFailedVariant = (
    testId = 'test/id',
    variantHash = 'vhash:1',
  ): TestVariant => ({
    testId,
    sourcesId: '1',
    variantHash,
    statusV2: TestVerdict_Status.FAILED,
    statusOverride: TestVerdict_StatusOverride.NOT_OVERRIDDEN,
    results: [
      {
        result: {
          name: `invocations/inv/tests/${testId}/results/result-id`,
          testId,
          resultId: 'result-id',
          statusV2: TestResult_Status.FAILED,
          summaryHtml: '',
          startTime: '2022-01-01',
        },
      },
    ],
  });

  test('should not render investigate in Jetski link for anonymous users', async () => {
    const ele = await fixture<TestVariantEntryTestContextElement>(html`
      <milo-test-variant-entry-test-context .store=${store}>
        <milo-test-variant-entry
          .variant=${createFailedVariant()}
          .expanded=${true}
        ></milo-test-variant-entry>
      </milo-test-variant-entry-test-context>
    `);
    const tvEntry = ele.querySelector<TestVariantEntryElement>(
      'milo-test-variant-entry',
    )!;
    await tvEntry.updateComplete;

    expect(tvEntry.shadowRoot!.textContent).not.toContain(
      'investigate in Jetski',
    );
  });

  test('should not render investigate in Jetski link for external @chromium.org users', async () => {
    store.authState.setValue({
      identity: 'user:user@chromium.org',
      email: 'user@chromium.org',
    });

    const ele = await fixture<TestVariantEntryTestContextElement>(html`
      <milo-test-variant-entry-test-context .store=${store}>
        <milo-test-variant-entry
          .variant=${createFailedVariant()}
          .expanded=${true}
        ></milo-test-variant-entry>
      </milo-test-variant-entry-test-context>
    `);
    const tvEntry = ele.querySelector<TestVariantEntryElement>(
      'milo-test-variant-entry',
    )!;
    await tvEntry.updateComplete;

    expect(tvEntry.shadowRoot!.textContent).not.toContain(
      'investigate in Jetski',
    );
  });

  test('should render investigate in Jetski link with encoded test URL for @google.com Googlers', async () => {
    store.authState.setValue({
      identity: 'user:googler@google.com',
      email: 'googler@google.com',
    });

    const ele = await fixture<TestVariantEntryTestContextElement>(html`
      <milo-test-variant-entry-test-context .store=${store} .inv=${'inv/1'}>
        <milo-test-variant-entry
          .variant=${createFailedVariant('test/id', 'vhash:1')}
          .expanded=${true}
        ></milo-test-variant-entry>
      </milo-test-variant-entry-test-context>
    `);
    const tvEntry = ele.querySelector<TestVariantEntryElement>(
      'milo-test-variant-entry',
    )!;
    await tvEntry.updateComplete;

    const jetskiLink = Array.from(
      tvEntry.shadowRoot!.querySelectorAll('a'),
    ).find((a) => a.textContent?.includes('investigate in Jetski'));
    expect(jetskiLink).toBeDefined();
    const expectedTestUrl = `${window.location.origin}/ui/test-investigate/invocations/inv%2F1/tests/test%2Fid/variants/vhash%3A1`;
    expect(jetskiLink?.getAttribute('href')).toBe(
      `https://jetski.corp.google.com/?q=${encodeURIComponent(`Investigate this LUCI test: ${expectedTestUrl}`)}`,
    );
  });

  test('should render investigate in Jetski link for @chromium.org Googlers', async () => {
    store.authState.setValue({
      identity: 'user:googler@chromium.org',
      email: 'googler@chromium.org',
    });
    store.authState.setIsGoogler('user:googler@chromium.org', true);

    const ele = await fixture<TestVariantEntryTestContextElement>(html`
      <milo-test-variant-entry-test-context .store=${store}>
        <milo-test-variant-entry
          .variant=${createFailedVariant()}
          .expanded=${true}
        ></milo-test-variant-entry>
      </milo-test-variant-entry-test-context>
    `);
    const tvEntry = ele.querySelector<TestVariantEntryElement>(
      'milo-test-variant-entry',
    )!;
    await tvEntry.updateComplete;

    expect(tvEntry.shadowRoot!.textContent).toContain('investigate in Jetski');
  });

  test('should resolve relative selfLink against origin when invId is absent', async () => {
    store.authState.setValue({
      identity: 'user:googler@google.com',
      email: 'googler@google.com',
    });

    const ele = await fixture<TestVariantEntryTestContextElement>(html`
      <milo-test-variant-entry-test-context
        .store=${store}
        .inv=${''}
        .testTabUrl=${'/ui/p/proj/test-results'}
      >
        <milo-test-variant-entry
          .variant=${createFailedVariant('test-id', 'vhash')}
          .expanded=${true}
        ></milo-test-variant-entry>
      </milo-test-variant-entry-test-context>
    `);
    const tvEntry = ele.querySelector<TestVariantEntryElement>(
      'milo-test-variant-entry',
    )!;
    await tvEntry.updateComplete;

    const jetskiLink = Array.from(
      tvEntry.shadowRoot!.querySelectorAll('a'),
    ).find((a) => a.textContent?.includes('investigate in Jetski'));
    expect(jetskiLink).toBeDefined();
    const expectedTestUrl = `${window.location.origin}/ui/p/proj/test-results?q=ExactID%3Atest-id+VHash%3Avhash`;
    expect(jetskiLink?.getAttribute('href')).toBe(
      `https://jetski.corp.google.com/?q=${encodeURIComponent(`Investigate this LUCI test: ${expectedTestUrl}`)}`,
    );
  });
});
