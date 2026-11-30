// Copyright 2021 The LUCI Authors.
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

import '@material/mwc-icon';

import '@/analysis/components/associated_bugs_badge';
import '@/common/components/instruction_hint';
import '@/common/components/sanitized_html';
import '@/generic_libs/components/expandable_entry';
import '@/generic_libs/components/copy_to_clipboard';
import '@/test_verdict/components/result_entry';

import { MobxLitElement } from '@adobe/lit-mobx';
import { css, html, render } from 'lit';
import { customElement } from 'lit/decorators.js';
import { repeat } from 'lit/directives/repeat.js';
import { computed, makeObservable, observable } from 'mobx';
import { fromPromise } from 'mobx-utils';
import { useEffect, useRef } from 'react';

import { MAY_REQUIRE_SIGNIN, OPTIONAL_RESOURCE } from '@/common/common_tags';
import { constructJetskiInvestigateUrl } from '@/common/components/investigate_in_jetski_button';
import {
  VERDICT_STATUS_CLASS_MAP,
  VERDICT_STATUS_ICON_MAP,
} from '@/common/constants/legacy';
import { Cluster, TestResult_Status } from '@/common/services/luci_analysis';
import {
  RESULT_LIMIT,
  TestVariant,
  TestVerdict_StatusOverride,
  WebTest_Status,
} from '@/common/services/resultdb';
import { consumeStore, StoreInstance } from '@/common/store';
import { colorClasses, commonStyles } from '@/common/styles/stylesheets';
import { pairsToPlaceholderDict } from '@/common/tools/instruction/instruction_utils';
import { logging } from '@/common/tools/logging';
import { getSortedTestVariantDef } from '@/common/tools/test_utils/variant_utils';
import { getCodeSourceUrl } from '@/common/tools/url_utils';
import { ReactLitBridge } from '@/generic_libs/components/react_lit_element';
import { unwrapObservable } from '@/generic_libs/tools/mobx_utils';
import {
  lazyRendering,
  RenderPlaceHolder,
} from '@/generic_libs/tools/observer_element';
import { attachTags, hasTags } from '@/generic_libs/tools/tag';
import { urlSetSearchQueryParam } from '@/generic_libs/tools/utils';
import { TestLocation } from '@/proto/go.chromium.org/luci/resultdb/proto/v1/test_metadata.pb';

import { consumeInvId, consumeProject, consumeTestTabUrl } from './context';

/**
 * Renders an expandable entry of the given test variant.
 */
@customElement('milo-test-variant-entry')
@lazyRendering
export class TestVariantEntryElement
  extends MobxLitElement
  implements RenderPlaceHolder
{
  @observable.ref @consumeStore() store!: StoreInstance;
  @observable.ref @consumeProject() project: string | undefined;
  @observable.ref @consumeInvId() invId: string | undefined;
  @observable.ref @consumeTestTabUrl() testTabUrl: string | undefined;

  @observable.ref variant!: TestVariant;
  @observable.ref columnGetters: Array<(v: TestVariant) => unknown> = [];
  @observable.ref historyUrl = '';

  @observable.ref private _expanded = false;
  @computed get expanded() {
    return this._expanded;
  }
  set expanded(newVal: boolean) {
    this._expanded = newVal;
    // Always render the content once it was expanded so the descendants' states
    // don't get reset after the node is collapsed.
    this.shouldRenderContent = this.shouldRenderContent || newVal;
  }

  @observable.ref private shouldRenderContent = false;

  @computed
  private get shortName() {
    if (this.variant.testMetadata?.name) {
      return this.variant.testMetadata.name;
    }

    if (this.variant.testId.length <= 80) {
      // Name is already short enough as-is, no need to truncate.
      return this.variant.testId;
    }

    // Generate a good enough short name base on the test ID.
    const suffix = this.variant.testId.match(/^.*[./]([^./]*?.{60})$/);
    if (suffix) {
      return '...' + suffix[1];
    }
    return this.variant.testId;
  }

  @computed
  private get longName() {
    if (this.variant.testMetadata?.name) {
      return this.variant.testMetadata.name;
    }
    return this.variant.testId;
  }

  @computed
  private get clustersByResultId$() {
    if (!this.project || !this.store.services.clusters) {
      return fromPromise(Promise.race([]));
    }

    // We only care about failed results that are not
    // unexpectedly passed/skipped web tests. Filter the rest out.
    const results = this.variant.results?.filter(
      (r) =>
        r.result.statusV2 === TestResult_Status.FAILED &&
        ![WebTest_Status.PASS, WebTest_Status.SKIP].includes(
          r.result.frameworkExtensions?.webTest?.status ||
            WebTest_Status.STATUS_UNSPECIFIED,
        ),
    );

    if (!results?.length) {
      return fromPromise(Promise.resolve([]));
    }

    return fromPromise(
      this.store.services.clusters
        .cluster(
          {
            project: this.project,
            testResults: results.map((r) => ({
              testId: this.variant.testId,
              failureReason: r.result.failureReason && {
                primaryErrorMessage:
                  r.result.failureReason?.primaryErrorMessage,
              },
            })),
          },
          {},
          { maxPendingMs: 1000 },
        )
        .catch((err) => {
          attachTags(err, OPTIONAL_RESOURCE);
          throw err;
        })
        .then((res) => {
          return res.clusteredTestResults.map(
            (ctr, i) =>
              [results[i].result.resultId, ctr.clusters] as readonly [
                string,
                readonly Cluster[],
              ],
          );
        }),
    );
  }

  @computed
  private get clustersByResultId(): ReadonlyArray<
    readonly [string, readonly Cluster[]]
  > {
    try {
      return unwrapObservable(this.clustersByResultId$, []);
    } catch (err) {
      if (!hasTags(err, MAY_REQUIRE_SIGNIN)) {
        logging.error(err);
      }
      // LUCI-Analysis integration should not break the rest of the component.
      return [];
    }
  }

  @computed
  private get clustersMap(): ReadonlyMap<string, readonly Cluster[]> {
    return new Map(this.clustersByResultId);
  }

  @computed
  private get uniqueClusters(): readonly Cluster[] {
    const clusters = this.clustersByResultId.flatMap(
      ([_, clusters]) => clusters,
    );
    const seen = new Set<string>();
    const uniqueClusters: Cluster[] = [];
    for (const cluster of clusters) {
      const key = cluster.clusterId.algorithm + '/' + cluster.clusterId.id;
      if (seen.has(key)) {
        continue;
      }
      seen.add(key);
      uniqueClusters.push(cluster);
    }
    return uniqueClusters;
  }

  @computed
  get selfLink() {
    if (!this.testTabUrl) {
      return null;
    }

    return urlSetSearchQueryParam(
      this.testTabUrl,
      'q',
      `ExactID:${this.variant.testId} VHash:${this.variant.variantHash}`,
    );
  }

  @computed
  private get sourceUrl() {
    const testLocation = this.variant?.testMetadata?.location;
    return testLocation
      ? getCodeSourceUrl(TestLocation.fromPartial(testLocation))
      : null;
  }

  @computed
  private get jetskiUrl() {
    if (!this.store?.authState?.isGoogler) {
      return null;
    }
    const encodedInvId = this.invId ? encodeURIComponent(this.invId) : '';
    const encodedTestId = encodeURIComponent(this.variant.testId);
    const encodedVHash = encodeURIComponent(this.variant.variantHash);
    const fallbackUrl = this.selfLink
      ? new URL(this.selfLink, window.location.origin).toString()
      : window.location.href;
    const testUrl = encodedInvId
      ? `${window.location.origin}/ui/test-investigate/invocations/${encodedInvId}/tests/${encodedTestId}/variants/${encodedVHash}`
      : fallbackUrl;
    return constructJetskiInvestigateUrl(testUrl, 'Investigate this LUCI test');
  }

  @computed
  private get hasSingleChild() {
    return (
      (this.variant.results?.length ?? 0) +
        (this.variant.exonerations?.length ?? 0) ===
      1
    );
  }

  @computed
  private get variantDef() {
    return getSortedTestVariantDef(this.variant.variant?.def || {});
  }

  @computed
  private get expandedResultIndex() {
    // If there's only a single result, just expand it (even if it passed).
    if (this.hasSingleChild) {
      return 0;
    }
    // Otherwise expand the first failed result, or -1 if there aren't any.
    return (
      this.variant.results?.findIndex(
        (e) =>
          ![TestResult_Status.PASSED, TestResult_Status.SKIPPED].includes(
            e.result.statusV2,
          ),
      ) ?? -1
    );
  }

  @computed private get columnValues() {
    return this.columnGetters.map((fn) => fn(this.variant));
  }

  @computed
  private get instructionPlaceHolderData() {
    const resultBundle = this.variant.results || [];
    const tagDict = pairsToPlaceholderDict(resultBundle[0].result.tags);
    return {
      test: {
        id: this.variant.testId,
        metadata: this.variant.testMetadata || {},
        variant: this.variant.variant?.def || {},
        tags: tagDict,
      },
    };
  }

  constructor() {
    super();
    makeObservable(this);
  }

  private renderBody() {
    if (!this.shouldRenderContent) {
      return html``;
    }
    return html`
      <div id="basic-info">
        <div id="test-id">
          <span class="greyed-out" title=${this.variant.testId}
            >ID: ${this.variant.testId}</span
          >
          <milo-copy-to-clipboard
            .textToCopy=${this.variant.testId}
            @click=${(e: Event) => e.stopPropagation()}
            title="copy test ID to clipboard"
          ></milo-copy-to-clipboard>
        </div>
        ${this.variantDef.length !== 0 ? '|' : ''}
        <span class="greyed-out">
          ${this.variantDef.map(
            ([k, v]) =>
              html` <span class="kv">
                <span class="kv-key">${k}</span>
                <span class="kv-value">${v}</span>
              </span>`,
          )}
        </span>
      </div>
      <div>
        ${this.variant.instruction?.instruction
          ? html`<milo-instruction-hint
                lit-link
                instruction-name=${this.variant.instruction?.instruction}
                title="rerun instructions"
                .placeholderData=${this.instructionPlaceHolderData}
              ></milo-instruction-hint>
              | `
          : null}
        ${this.historyUrl
          ? html`<a href=${this.historyUrl} target="_blank">history</a> |`
          : ''}
        ${this.sourceUrl
          ? html`<a href=${this.sourceUrl} target="_blank">source</a>${this
                .jetskiUrl
                ? ' |'
                : ''}`
          : ''}
        ${this.jetskiUrl
          ? html`<a
              href=${this.jetskiUrl}
              target="_blank"
              rel="noopener noreferrer"
              >investigate in Jetski</a
            >`
          : ''}
      </div>
      ${this.variant.results?.length === RESULT_LIMIT
        ? html`<div id="result-limit-warning">
            Only the first ${RESULT_LIMIT} results are displayed.
          </div>`
        : ''}
      ${repeat(
        this.variant.exonerations || [],
        (e) => e.exonerationId,
        (e) => html`
          <div class="explanation-html">
            <milo-sanitized-html
              html=${e.explanationHtml ||
              'This test variant had unexpected results, but was exonerated (reason not provided).'}
            >
            </milo-sanitized-html>
          </div>
        `,
      )}
      ${repeat(
        this.variant.results || [],
        (r) => r.result.resultId,
        (r, i) => html`
          <milo-result-entry
            .id=${i + 1}
            .testResult=${r.result}
            .clusters=${this.clustersMap.get(r.result.resultId) || []}
            .project=${this.project}
            .expanded=${i === this.expandedResultIndex}
          ></milo-result-entry>
        `,
      )}
    `;
  }

  renderPlaceHolder() {
    // Trigger the cluster RPC even when the entry is not rendered yet.
    // So we can batch more requests into one instead of waiting for new entries
    // to be progressively rendered.
    void this.clustersByResultId$;
    return '';
  }

  protected render() {
    const effectiveStatus =
      this.variant.statusOverride === TestVerdict_StatusOverride.EXONERATED
        ? this.variant.statusOverride
        : this.variant.statusV2;
    return html`
      <milo-expandable-entry
        .expanded=${this.expanded}
        .onToggle=${(expanded: boolean) => (this.expanded = expanded)}
      >
        <div id="header" slot="header">
          <mwc-icon class=${VERDICT_STATUS_CLASS_MAP[effectiveStatus]}>
            ${VERDICT_STATUS_ICON_MAP[effectiveStatus]}
          </mwc-icon>
          ${this.columnValues.map((v) => html`<div title=${v}>${v}</div>`)}
          <div id="test-name">
            <span title=${this.longName}>${this.shortName}</span>
            ${this.uniqueClusters.length && !this.expanded
              ? html`<milo-associated-bugs-badge
                  .project=${this.project}
                  .clusters=${this.uniqueClusters}
                  @click=${(e: Event) => e.stopPropagation()}
                ></milo-associated-bugs-badge>`
              : ''}
            ${this.variant.instruction?.instruction
              ? html`<milo-instruction-hint
                  instruction-name=${this.variant.instruction?.instruction}
                  title="How to reproduce this test result"
                  .placeholderData=${this.instructionPlaceHolderData}
                ></milo-instruction-hint>`
              : html``}
            <milo-copy-to-clipboard
              .textToCopy=${this.longName}
              @click=${(e: Event) => e.stopPropagation()}
              title="copy test name to clipboard"
            ></milo-copy-to-clipboard>
            ${this.selfLink
              ? html` <milo-copy-to-clipboard
                  id="link-copy-button"
                  .textToCopy=${this.selfLink}
                  @click=${(e: Event) => e.stopPropagation()}
                  title="copy link to the test"
                >
                  <mwc-icon slot="copy-icon">link</mwc-icon>
                </milo-copy-to-clipboard>`
              : ''}
          </div>
        </div>
        <div id="body" slot="content">${this.renderBody()}</div>
      </milo-expandable-entry>
    `;
  }

  private static _styles = [
    commonStyles,
    colorClasses,
    css`
      :host {
        display: block;
        min-height: 24px;
      }

      #header {
        display: grid;
        grid-template-columns: var(--tvt-columns);
        grid-gap: 5px;
        font-size: 16px;
        line-height: 24px;
      }
      #header > * {
        overflow: hidden;
        text-overflow: ellipsis;
      }

      #test-name {
        display: flex;
        font-size: 16px;
        line-height: 24px;
      }
      #test-name > span {
        overflow: hidden;
        text-overflow: ellipsis;
      }

      #body {
        overflow: hidden;
      }

      #basic-info {
        font-weight: 500;
        line-height: 24px;
        margin-left: 5px;
      }

      #test-id {
        display: inline-flex;
        max-width: 300px;
        overflow: hidden;
        white-space: nowrap;
      }
      #test-id > span {
        display: inline-block;
        overflow: hidden;
        text-overflow: ellipsis;
      }
      .kv-key::after {
        content: ':';
      }
      .kv-value::after {
        content: ',';
      }
      .kv:last-child > .kv-value::after {
        content: '';
      }
      #def-table {
        margin-left: 29px;
      }

      .greyed-out {
        color: var(--greyed-out-text-color);
      }

      .explanation-html {
        background-color: var(--block-background-color);
        padding: 5px;
      }

      milo-copy-to-clipboard {
        flex: 0 0 16px;
        margin-left: 2px;
        display: none;
      }
      :hover > milo-copy-to-clipboard {
        display: inline-block;
      }

      #result-limit-warning {
        padding: 5px;
        background-color: var(--warning-color);
        font-weight: 500;
      }

      milo-associated-bugs-badge {
        max-width: 150px;
        flex-shrink: 0;
        margin-left: 4px;
      }
    `,
  ];
  public static get styles() {
    return TestVariantEntryElement._styles;
  }
  public static set styles(value) {
    TestVariantEntryElement._styles = value;
  }
}

export interface TestVariantEntryProps {
  readonly variant: TestVariant;
  readonly columnGetters: Array<(v: TestVariant) => unknown>;
  readonly historyUrl?: string;
}

export function TestVariantEntry({
  variant,
  columnGetters,
  historyUrl,
}: TestVariantEntryProps) {
  const container = useRef<HTMLDivElement>(null);

  useEffect(() => {
    // This will never happen. But useful for type checking.
    if (!container.current) {
      return;
    }
    render(
      html`<milo-test-variant-entry
        .variant=${variant}
        .columnGetters=${columnGetters}
        .historyUrl=${historyUrl}
      ></milo-test-variant-entry>`,
      container.current,
    );
  }, [variant, columnGetters, historyUrl]);

  return (
    <ReactLitBridge>
      <div ref={container} />
    </ReactLitBridge>
  );
}
