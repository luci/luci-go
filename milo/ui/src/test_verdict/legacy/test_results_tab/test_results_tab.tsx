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

import '@material/mwc-button';
import '@/generic_libs/components/dot_spinner';
import '@/generic_libs/components/hotkey';
import './test_variants_table/test_variants_table';
import './test_variants_table/config_widget';
import './search_box';

import { css, html } from 'lit';
import { customElement } from 'lit/decorators.js';
import { makeObservable, observable, reaction } from 'mobx';
import { useLocation } from 'react-router';

import { RecoverableErrorBoundary } from '@/common/components/error_handling';
import { constructJetskiInvestigateUrl } from '@/common/components/investigate_in_jetski_button';
import { consumeStore, StoreInstance } from '@/common/store';
import {
  consumeInvocationState,
  InvocationStateInstance,
} from '@/common/store/invocation_state';
import { commonStyles } from '@/common/styles/stylesheets';
import { TrackLeafRoutePageView } from '@/generic_libs/components/google_analytics';
import { MobxExtLitElement } from '@/generic_libs/components/lit_mobx_ext';
import { ReactLitBridge } from '@/generic_libs/components/react_lit_element';
import { useDeclareTabId } from '@/generic_libs/components/routed_tabs';
import {
  errorHandler,
  forwardWithoutMsg,
  reportRenderError,
} from '@/generic_libs/tools/error_handler';
import { consumer } from '@/generic_libs/tools/lit_context';
import { URLExt, assertNonNullable } from '@/generic_libs/tools/utils';

import { TestVariantsTableElement } from './test_variants_table/test_variants_table';

/**
 * Display test results.
 */
@customElement('milo-test-results-tab')
@errorHandler(forwardWithoutMsg)
@consumer
export class TestResultsTabElement extends MobxExtLitElement {
  static get properties() {
    return {
      pathname: { type: String },
    };
  }

  private _pathname = '';
  get pathname() {
    return this._pathname;
  }
  set pathname(newVal: string) {
    if (newVal === this._pathname) {
      return;
    }
    const oldVal = this._pathname;
    this._pathname = newVal;
    this.requestUpdate('pathname', oldVal);
  }

  @observable.ref
  @consumeStore()
  store!: StoreInstance;

  @observable.ref
  @consumeInvocationState()
  invState!: InvocationStateInstance;

  private allVariantsWereExpanded = false;
  private toggleAllVariants(expand: boolean) {
    this.allVariantsWereExpanded = expand;
    assertNonNullable(
      this.shadowRoot?.querySelector<TestVariantsTableElement>(
        'milo-test-variants-table',
      ),
    ).toggleAllVariants(expand);
  }
  private readonly toggleAllVariantsByHotkey = () =>
    this.toggleAllVariants(!this.allVariantsWereExpanded);

  constructor() {
    super();
    makeObservable(this);
  }

  connectedCallback() {
    super.connectedCallback();

    // Update filters to match the querystring without saving them.
    const searchParams = new URLSearchParams(window.location.search);
    const q = searchParams.get('q');
    if (q !== null) {
      this.invState.setSearchText(q);
    }
    const cols = searchParams.get('cols');
    if (cols !== null) {
      this.invState.setColumnKeys(cols.split(',').filter((col) => col !== ''));
    }
    const sortBy = searchParams.get('sortby');
    if (sortBy !== null) {
      this.invState.setSortingKeys(
        sortBy.split(',').filter((col) => col !== ''),
      );
    }
    const groupBy = searchParams.get('groupby');
    if (groupBy !== null) {
      this.invState.setGroupingKeys(
        groupBy.split(',').filter((key) => key !== ''),
      );
    }

    // Update the querystring when filters are updated.
    this.addDisposer(
      reaction(
        () => {
          const newUrl = new URLExt(window.location.href)
            .setSearchParam('q', this.invState.searchText)
            .setSearchParam('cols', this.invState.columnKeys.join(','))
            .setSearchParam('sortby', this.invState.sortingKeys.join(','))
            .setSearchParam('groupby', this.invState.groupingKeys.join(','))
            // Make the URL shorter.
            .removeMatchedParams({
              q: '',
              cols: this.invState.defaultColumnKeys.join(','),
              sortby: this.invState.defaultSortingKeys.join(','),
              groupby: this.invState.defaultGroupingKeys.join(','),
            });
          return newUrl.toString();
        },
        (newUrl) => {
          window.history.replaceState(null, '', newUrl);
        },
        { fireImmediately: true },
      ),
    );
  }

  private renderBody() {
    const state = this.invState;

    if (state.invocationId === '') {
      return html`
        <div id="no-invocation">
          No associated invocation.<br />
          You need to integrate with ResultDB to see the test results.<br />
          See <a href="http://go/resultdb" target="_blank">go/resultdb</a> or
          ask
          <a href="mailto: luci-eng@google.com" target="_blank">luci-eng@</a>
          for help.
        </div>
      `;
    }

    return html`
      ${this.invState.warning
        ? html`<div id="test-results-tab-warning">
            ${this.invState.warning}
          </div>`
        : ''}
      <milo-test-variants-table></milo-test-variants-table>
    `;
  }

  private getJetskiUrl() {
    if (!this.store?.authState?.isGoogler) {
      return '';
    }
    // Read invocationId so MobX tracks invocation changes even when `pathname`
    // is not supplied via the React wrapper.
    void this.invState?.invocationId;
    const baseUrl = `${window.location.origin}${this.pathname || window.location.pathname}`;
    const filteredUrl = this.invState
      ? new URLExt(baseUrl)
          .setSearchParam('q', this.invState.searchText)
          .setSearchParam('cols', this.invState.columnKeys.join(','))
          .setSearchParam('sortby', this.invState.sortingKeys.join(','))
          .setSearchParam('groupby', this.invState.groupingKeys.join(','))
          .removeMatchedParams({
            q: '',
            cols: this.invState.defaultColumnKeys.join(','),
            sortby: this.invState.defaultSortingKeys.join(','),
            groupby: this.invState.defaultGroupingKeys.join(','),
          })
          .toString()
      : baseUrl;
    return constructJetskiInvestigateUrl(
      filteredUrl,
      'Investigate the test failures in these LUCI test results',
    );
  }

  protected render = reportRenderError(this, () => {
    const jetskiUrl = this.getJetskiUrl();

    return html`
      <div id="header">
        <milo-tvt-config-widget
          class="filters-container"
        ></milo-tvt-config-widget>
        <div class="filters-container-delimiter"></div>
        <milo-trt-search-box></milo-trt-search-box>
        <div id="header-actions">
          ${jetskiUrl
            ? html`<a
                id="investigate-in-jetski-link"
                href=${jetskiUrl}
                target="_blank"
                rel="noopener noreferrer"
                title="Investigate the displayed test results in Jetski"
                >Investigate test results in Jetski</a
              >`
            : ''}
          <milo-hotkey
            .key=${'x'}
            .handler=${this.toggleAllVariantsByHotkey}
            title="press x to expand/collapse all entries"
          >
            <mwc-button
              dense
              unelevated
              @click=${() => this.toggleAllVariants(true)}
              >Expand All</mwc-button
            >
            <mwc-button
              dense
              unelevated
              @click=${() => this.toggleAllVariants(false)}
              >Collapse All</mwc-button
            >
          </milo-hotkey>
        </div>
      </div>
      ${this.renderBody()}
    `;
  });

  static styles = [
    commonStyles,
    css`
      :host {
        /* Required to make 'position: sticky' work in Safari. */
        display: block;
      }

      #header {
        display: grid;
        grid-template-columns: auto auto 1fr auto;
        grid-gap: 5px;
        height: 30px;
        padding: 5px 10px 3px 10px;
        position: sticky;
        top: 0px;
        background: white;
        z-index: 3;
      }
      #header-actions {
        display: flex;
        gap: 5px;
        align-items: center;
      }
      #investigate-in-jetski-link {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        box-sizing: border-box;
        height: 28px;
        margin-top: 1px;
        padding: 0 16px;
        border-radius: var(--mdc-shape-small, 4px);
        background-color: var(--mdc-theme-primary, #007bff);
        color: var(--mdc-theme-on-primary, #fff);
        font-family: var(
          --mdc-typography-button-font-family,
          var(--mdc-typography-font-family, Roboto, sans-serif)
        );
        font-size: var(--mdc-typography-button-font-size, 0.875rem);
        font-weight: var(--mdc-typography-button-font-weight, 500);
        letter-spacing: var(
          --mdc-typography-button-letter-spacing,
          0.0892857143em
        );
        text-transform: var(--mdc-typography-button-text-transform, uppercase);
        text-decoration: none;
        white-space: nowrap;
      }
      #investigate-in-jetski-link:hover {
        filter: brightness(1.08);
      }
      #investigate-in-jetski-link:focus-visible {
        outline: 2px solid var(--mdc-theme-primary, #007bff);
        outline-offset: 2px;
      }
      milo-trt-search-box {
        max-width: 1000px;
      }
      mwc-button {
        margin-top: 1px;
        width: var(--expand-button-width);
      }

      .filters-container {
        display: inline-block;
        padding: 4px 5px 0;
      }
      .filters-container-delimiter {
        border-left: 1px solid var(--divider-color);
        width: 0px;
        height: 100%;
      }

      #test-results-tab-warning {
        background-color: var(--warning-color);
        border-bottom: 1px solid var(--divider-color);
        height: 24px;
        line-height: 24px;
        text-align: center;
      }

      milo-test-variants-table {
        --tvt-top-offset: 38px;
      }
    `,
  ];
}

declare module 'react' {
  // eslint-disable-next-line @typescript-eslint/no-namespace
  namespace JSX {
    interface IntrinsicElements {
      'milo-test-results-tab': {
        pathname?: string;
      };
    }
  }
}

export function TestResultsTab() {
  const location = useLocation();
  return (
    <ReactLitBridge>
      <milo-test-results-tab pathname={location.pathname} />
    </ReactLitBridge>
  );
}

export function Component() {
  useDeclareTabId('test-results');

  return (
    <TrackLeafRoutePageView contentGroup="test-results">
      <RecoverableErrorBoundary
        // See the documentation in `<LoginPage />` to learn why we handle error
        // this way.
        key="test-results"
      >
        <TestResultsTab />
      </RecoverableErrorBoundary>
    </TrackLeafRoutePageView>
  );
}
