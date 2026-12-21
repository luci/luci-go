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

import { BLANK_VALUE } from '@/fleet/constants/filters';
import * as ast from '@/fleet/utils/aip160/ast/ast';
import { printFilter } from '@/fleet/utils/aip160/printer/printer';
import { humanizeColumnLabel } from '@/fleet/utils/humanize_column';
import { quoteAipKey } from '@/fleet/utils/search_param';

import { MenuSkeleton } from '../filter_dropdown/menu_skeleton';

import { normalizeFilterKey } from './normalize_filter_key';
import { StringListFilterCategory } from './string_list_filter';
import type { FilterCategory } from './use_filters';

const isBlankTerm = (t: ast.Term & { simple: ast.Restriction }) =>
  t.simple.comparator === ':' &&
  t.simple.arg?.kind === 'Comparable' &&
  ast.memberToString(t.simple.arg.member) === '*';

const printTerm = (t: ast.Term & { simple: ast.Restriction }, key: string) => {
  const { comparator: cmp, arg } = t.simple;
  if (!cmp || !arg) return t.negated ? `NOT ${key}` : key;
  const val =
    arg.kind === 'Expression' ? `(${printFilter(arg)})` : printFilter(arg);
  const expr = cmp === ':' ? `${key}:${val}` : `${key} ${cmp} ${val}`;
  return t.negated ? `NOT ${expr}` : expr;
};

const serializeLoadingTerms = (
  key: string,
  label: string,
  terms: (ast.Term & { simple: ast.Restriction })[],
): { aip160: string; chipLabel: string } => {
  const blank = [{ label: BLANK_VALUE, value: BLANK_VALUE }];
  const res = StringListFilterCategory.create(
    label,
    key,
    blank,
    [],
    () => {},
    terms,
    '=',
    true,
  );
  if (!res.isError) {
    return {
      aip160: res.value.toAIP160(),
      chipLabel: res.value.getChipLabel(),
    };
  }
  const blankTerms = terms.filter(isBlankTerm);
  const other = terms
    .filter((t) => !isBlankTerm(t))
    .map((t) => printTerm(t, key))
    .filter(Boolean)
    .join(' AND ');
  let aip160 = other;
  if (blankTerms.some((t) => t.negated)) {
    aip160 = other ? `(NOT ${key}:* OR (${other}))` : `NOT ${key}:*`;
  } else if (blankTerms.length > 0) {
    aip160 = other ? `${key}:* AND ${other}` : `${key}:*`;
  }
  return { aip160, chipLabel: `${terms.length} | ${label}` };
};

export class LoadingFilterCategory implements FilterCategory {
  public label: string;
  public key: string;
  private chipLabel: string;
  private serializedAip160: string;
  private isActiveInternal = true;
  private reRender: () => void = () => {};

  constructor(
    key: string,
    terms: (ast.Term & { simple: ast.Restriction })[] = [],
  ) {
    this.key = quoteAipKey(key);
    this.label = humanizeColumnLabel(normalizeFilterKey(this.key));
    ({ aip160: this.serializedAip160, chipLabel: this.chipLabel } =
      serializeLoadingTerms(this.key, this.label, terms));
  }

  public setReRender(reRender: (newFilter: FilterCategory) => void) {
    this.reRender = () => reRender(this);
  }

  public toAIP160(): string {
    return this.isActiveInternal ? this.serializedAip160 : '';
  }

  public render(
    _childrenSearchQuery: string,
    _onNavigateUp: (e: React.KeyboardEvent) => void,
    _onApply: () => void,
    _onClose: () => void,
    _ref?: React.Ref<unknown>,
  ) {
    return <MenuSkeleton itemCount={10} maxHeight={400} />;
  }
  public getChipLabel() {
    return this.chipLabel;
  }

  public isActive() {
    return this.isActiveInternal;
  }
  public clear() {
    this.isActiveInternal = false;
    this.reRender();
  }

  public getChildrenSearchScore(_searchQuery: string) {
    return 0;
  }
}
