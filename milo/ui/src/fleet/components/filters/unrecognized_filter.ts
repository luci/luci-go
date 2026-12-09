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

import { FilterCategory } from './use_filters';

/**
 * Filter category representing an expression that could not be matched to the
 * visual filter builders (e.g. a renamed/unknown field or unsupported syntax).
 *
 * Rendered as a warning chip inside `FilterBar` with an explanatory tooltip
 * and a delete button to clear it.
 */
export class UnrecognizedFilterCategory implements FilterCategory {
  public readonly key = '__unrecognized__';
  public readonly label: string;
  public readonly rawExpression: string;
  public readonly warningMessage: string;
  private isActiveInternal = true;
  private reRender: () => void = () => {};

  constructor(rawExpression: string, warningMessage: string) {
    this.label = rawExpression;
    this.rawExpression = rawExpression;
    this.warningMessage = warningMessage;
  }

  public setReRender(reRender: (newFilter: FilterCategory) => void) {
    this.reRender = () => {
      reRender(this);
    };
  }

  public toAIP160(): string {
    return this.isActiveInternal ? this.rawExpression : '';
  }

  public render() {
    return null;
  }

  public getChipLabel(): string {
    return this.rawExpression;
  }

  public isActive(): boolean {
    return this.isActiveInternal;
  }

  public clear(): void {
    this.isActiveInternal = false;
    this.reRender();
  }

  public getChildrenSearchScore(_searchQuery: string): number {
    return 0;
  }
}
