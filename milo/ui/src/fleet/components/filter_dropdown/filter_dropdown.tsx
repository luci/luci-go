// Copyright 2024 The LUCI Authors.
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

import ArrowRightIcon from '@mui/icons-material/ArrowRight';
import {
  Box,
  ClickAwayListener,
  Divider,
  MenuItem,
  MenuList,
  Paper,
  Popper,
  PopperProps,
  Skeleton,
  Typography,
} from '@mui/material';
import {
  forwardRef,
  useCallback,
  useDeferredValue,
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from 'react';

import { normalizeFilterKey } from '@/fleet/components/filters/normalize_filter_key';
import { toneColors } from '@/fleet/theme/tokens';
import {
  hasAnyModifier,
  keyboardListNavigationHandler,
  keyboardFilterDropdownNavigationHandler,
} from '@/fleet/utils';
import { shouldIgnoreClickAway } from '@/fleet/utils/click_away';
import {
  scoreTargetWithFallback,
  SortedElement,
} from '@/fleet/utils/fuzzy_sort';

import { EllipsisTooltip } from '../ellipsis_tooltip';
import { StringListFilterCategory } from '../filters/string_list_filter';
import { UnrecognizedFilterCategory } from '../filters/unrecognized_filter';
import { FilterCategory } from '../filters/use_filters';
import { HighlightCharacter } from '../highlight_character';
import {
  OptionsDropdown,
  useDropdownViewportHeight,
} from '../options_dropdown/options_dropdown';

export interface OptionComponentHandle {
  focus: () => void;
  focusFirst?: () => void;
  focusLast?: () => void;
  focusFirstPopperElement?: () => boolean;
}

export type OptionComponentProps<T> = {
  childrenSearchQuery: string;
  onNavigateUp?: (e: React.KeyboardEvent) => void;
  maxHeight?: number;
  optionComponentProps: T;
};

export type OptionComponent<T> = React.ForwardRefExoticComponent<
  OptionComponentProps<T> & React.RefAttributes<OptionComponentHandle>
>;

interface FilterDropdownProps {
  searchQuery: string;
  onSearchQueryChange: (searchQuery: string) => void;
  onSearchBarFocus: () => void;
  filterCategoryDatas: FilterCategory[];
  onApply: () => void;
  anchorEl: HTMLElement | null;
  onClose: () => void;
  isLoading?: boolean;
  commonOptions?: readonly string[];
  commonOptionsTitle?: string;
  otherOptionsTitle?: string;
  categoryValueSeparator?: string;
}

export interface FilterDropdownHandle {
  focus: () => void;
  focusFirstPopperElement?: () => boolean;
}

// randomly selected multiplier, seems to work well
const PARENT_SEARCH_SCORE_MULTIPLIER = 1.05;

export const FilterDropdown = forwardRef(function FilterDropdownNew(
  {
    searchQuery,
    onSearchQueryChange,
    onSearchBarFocus,
    filterCategoryDatas,
    onApply,
    anchorEl,
    onClose,
    isLoading,
    commonOptions,
    commonOptionsTitle = 'Common filters',
    otherOptionsTitle = 'Other filters',
    categoryValueSeparator = ':',
  }: FilterDropdownProps,
  ref: React.ForwardedRef<FilterDropdownHandle>,
) {
  const [openCategory, setOpenCategory] = useState<
    { value: FilterCategory; anchor: HTMLElement } | undefined
  >();
  useLayoutEffect(() => {
    // if the current open category is filterd out by the search it should no longer be open
    if (openCategory && !openCategory.anchor.isConnected)
      setOpenCategory(undefined);
  }, [openCategory, searchQuery]);

  const deferredSearchQuery = useDeferredValue(searchQuery);
  const openCategoryRef = useRef<OptionComponentHandle>(null);
  const firstElementRef = useRef<HTMLLIElement>(null);
  const mainPaperRef = useRef<HTMLDivElement>(null);
  const mainPopperRef = useRef<{ update: () => void } | null>(null);
  const availableViewportHeight = useDropdownViewportHeight(
    !!anchorEl,
    anchorEl,
    'bottom-start',
    mainPaperRef,
    mainPopperRef,
    184,
  );

  useImperativeHandle(ref, () => ({
    focus: () => {
      if (openCategory) {
        openCategoryRef.current?.focus();
      } else {
        firstElementRef.current?.focus();
      }
    },
    focusFirstPopperElement: () => {
      if (
        openCategoryRef.current &&
        openCategoryRef.current.focusFirstPopperElement
      ) {
        return openCategoryRef.current.focusFirstPopperElement();
      }
      return false;
    },
  }));

  useEffect(() => {
    if (openCategory) {
      // The component for the open category might forward its `focus`
      // method to a child element using `useImperativeHandle`. This can create a
      // race condition where this `useEffect` hook runs before the child component's refs are mounted.
      // `setTimeout` with a 0ms delay defers the `focus()` call to the next
      // event loop, ensuring the child component has mounted and the ref is set.
      setTimeout(() => {
        openCategoryRef.current?.focus();
      });
    }
  }, [openCategory]);

  useEffect(() => {
    if (!anchorEl) {
      setOpenCategory(undefined);
    }
  }, [anchorEl]);

  const closeInnerMenu = () => {
    setOpenCategory(undefined);
    // When closing the inner menu, we want to refocus the item in the main menu
    // to allow keyboard navigation to continue
    if (openCategory?.anchor) {
      openCategory.anchor.focus();
    }
  };

  const closeMenu = () => {
    closeInnerMenu();
    onClose();
  };

  const applyOptions = () => {
    closeMenu();
    onApply();
  };

  const splitSearchQuery = useCallback(
    (
      searchQuery: string,
    ): {
      isCategoryScoped: boolean;
      parentSearchQuery: string;
      childrenSearchQuery: string;
    } => {
      const parts = searchQuery.split(categoryValueSeparator);
      if (parts.length > 1) {
        return {
          isCategoryScoped: true,
          parentSearchQuery: parts[0],
          childrenSearchQuery: parts.slice(1).join(categoryValueSeparator),
        };
      } else {
        return {
          // if search query has no separator, we want to run the filter on both parent and children
          isCategoryScoped: false,
          parentSearchQuery: searchQuery,
          childrenSearchQuery: searchQuery,
        };
      }
    },
    [categoryValueSeparator],
  );

  const filterResults = useMemo(
    () =>
      filterCategoryDatas
        .filter((option) => !(option instanceof UnrecognizedFilterCategory))
        .map((option) => {
          const { isCategoryScoped, parentSearchQuery, childrenSearchQuery } =
            splitSearchQuery(deferredSearchQuery);

          const childrenScore = option.getChildrenSearchScore(
            childrenSearchQuery.trim(),
          );

          const parentScore = scoreTargetWithFallback(
            parentSearchQuery,
            option.label,
            normalizeFilterKey(option.key),
          );

          return {
            el: option,
            score:
              isCategoryScoped && parentScore[0] === -1
                ? -1
                : Math.max(
                    // will prioritize parent matches when children have similar scores
                    // (e.g. "id" search will prioritize "dut id" category over "label-xyz" category with value "someid")
                    parentScore[0] * PARENT_SEARCH_SCORE_MULTIPLIER,
                    childrenScore,
                  ),
            matches: parentScore[1],
          };
        })
        .filter((a) => deferredSearchQuery.trim() === '' || a.score > 0)
        .sort((a, b) => b.score - a.score),
    [deferredSearchQuery, filterCategoryDatas, splitSearchQuery],
  );

  const normalizedCommonOptions = useMemo(
    () =>
      commonOptions
        ? new Set(commonOptions.map(normalizeFilterKey))
        : undefined,
    [commonOptions],
  );

  const isCommonFilterOption = useCallback(
    (key: string) =>
      Boolean(normalizedCommonOptions?.has(normalizeFilterKey(key))),
    [normalizedCommonOptions],
  );

  const otherFilterResults = normalizedCommonOptions
    ? filterResults.filter((option) => !isCommonFilterOption(option.el.key))
    : filterResults;

  const commonFilterResults =
    normalizedCommonOptions &&
    filterResults?.filter((option) => isCommonFilterOption(option.el.key));

  const onSearchQueryChangeInternal = (newValue: string) => {
    const { isCategoryScoped } = splitSearchQuery(newValue);

    if (isCategoryScoped) {
      // already scoped to category, no autocomplete to do
      onSearchQueryChange(newValue);
      return;
    }

    if (openCategory && newValue.length > searchQuery.length) {
      const openCategoryName = openCategory.value.label;

      onSearchQueryChange(
        openCategoryName +
          categoryValueSeparator +
          newValue[newValue.length - 1],
      );
      return;
    }
    onSearchQueryChange(newValue);
  };

  const handleRandomTextInput: (e: React.KeyboardEvent<HTMLElement>) => void = (
    e: React.KeyboardEvent<HTMLElement>,
  ) => {
    // allows for 'select all' (ctrl/cmd + a)
    if (hasAnyModifier(e) && e.key === 'a') {
      onSearchBarFocus();
      return;
    }
    if (/^[a-zA-Z0-9_.\-/]$/.test(e.key) && !hasAnyModifier(e)) {
      // allow user to search when any alphanumeric key has been pressed
      onSearchBarFocus();
      onSearchQueryChangeInternal(searchQuery + e.key);
      e.preventDefault(); // Avoid race condition to type twice in the input
    }
  };

  const renderOpenCategory = () => {
    if (!openCategory) return <></>;

    const isStringListCategory =
      openCategory.value instanceof StringListFilterCategory;
    const {
      isCategoryScoped: isImmediateCategoryScoped,
      childrenSearchQuery: immediateChildrenSearchQuery,
    } = splitSearchQuery(searchQuery);
    const { childrenSearchQuery: deferredChildrenSearchQuery } =
      splitSearchQuery(deferredSearchQuery);
    const hasMatchingChild =
      openCategory.value.getChildrenSearchScore(
        deferredChildrenSearchQuery.trim(),
      ) > 0;

    return (
      <OptionsDropdown
        open={true}
        anchorEl={openCategory.anchor}
        anchorOrigin={{ vertical: 'top', horizontal: 'right' }}
        transformOrigin={{ vertical: 'top', horizontal: 'left' }}
        enableSearchInput={isStringListCategory}
        autoFocusSearchInput={false}
        disableClickAway={true}
        disableTypeToSearch={true}
        resetKey={openCategory.value}
        externalSearchQuery={
          hasMatchingChild ? deferredChildrenSearchQuery : ''
        }
        controlledSearchQuery={
          isImmediateCategoryScoped ? immediateChildrenSearchQuery : undefined
        }
        onSearchQueryChange={(val) => {
          // Always scope sub-menu searches to the open category, even when the
          // parent search query is empty or unscoped.
          onSearchQueryChange(
            openCategory.value.label + categoryValueSeparator + val,
          );
        }}
        footerButtons={[]}
        onClose={() => {
          openCategory.anchor.focus();
          closeInnerMenu();
        }}
        onApply={applyOptions}
        onKeyDownCapture={(e: React.KeyboardEvent<HTMLDivElement>) => {
          keyboardFilterDropdownNavigationHandler(e, e.currentTarget, {
            onFocusFirstList: () => {
              if (
                openCategoryRef.current &&
                openCategoryRef.current.focusFirst
              ) {
                openCategoryRef.current.focusFirst();
                return true;
              }
              return false;
            },
            onFocusLastList: () => {
              if (
                openCategoryRef.current &&
                openCategoryRef.current.focusLast
              ) {
                openCategoryRef.current.focusLast();
                return true;
              }
              return false;
            },
          });
        }}
        onKeyDown={(e: React.KeyboardEvent<HTMLDivElement>) => {
          if (isStringListCategory) {
            if (e.key === 'Backspace') {
              onSearchQueryChangeInternal(
                searchQuery.slice(0, searchQuery.length - 1),
              );
              onSearchBarFocus();
              e.preventDefault();
              return;
            }
            if (e.key === 'Delete' || e.key === 'Cancel') {
              onSearchQueryChangeInternal('');
              onSearchBarFocus();
              e.preventDefault();
              return;
            }
            handleRandomTextInput(e);
            keyboardListNavigationHandler(
              e,
              undefined,
              () => {
                openCategory.anchor.focus();
                closeInnerMenu();
              },
              'horizontal',
            );
          }
        }}
        renderChild={(effectiveChildQuery, onNavigateUp) =>
          openCategory.value.render(
            effectiveChildQuery,
            (e) => {
              if (isStringListCategory) {
                onNavigateUp(e);
              } else {
                onSearchBarFocus();
              }
            },
            applyOptions,
            closeMenu,
            openCategoryRef,
          )
        }
      />
    );
  };

  const renderOption = (
    searchResult: SortedElement<FilterCategory>,
    isFirstOption: boolean,
  ) => {
    const parent = searchResult;
    const parentMatches = parent.matches;

    const refProps = isFirstOption ? { ref: firstElementRef } : {};

    return (
      <MenuItem
        {...refProps}
        onClick={(event) => {
          // The onClick fires also when closing the menu
          if (openCategory?.value !== parent.el) {
            setOpenCategory({
              value: parent.el,
              anchor: event.currentTarget,
            });
          } else {
            closeInnerMenu();
          }
        }}
        onKeyDown={(e) => {
          keyboardListNavigationHandler(
            e,
            () => {
              if (openCategory?.value === parent.el) {
                openCategoryRef.current?.focus();
              } else {
                setOpenCategory({
                  value: parent.el,
                  anchor: e.currentTarget,
                });
              }
            },
            () => {
              closeInnerMenu();
            },
            'horizontal',
          );
        }}
        key={`item-${parent.el.key}`}
        disableRipple
        selected={openCategory?.value === parent.el}
        sx={{
          display: 'flex',
          alignItems: 'center',
          justifyContent: 'space-between',
          width: '100%',
          minHeight: 'auto',
        }}
      >
        <EllipsisTooltip tooltip={parent.el.label}>
          <HighlightCharacter
            variant="body2"
            highlightIndexes={parentMatches}
            sx={{
              overflow: 'hidden',
              textOverflow: 'ellipsis',
            }}
          >
            {parent.el.label}
          </HighlightCharacter>
        </EllipsisTooltip>
        <ArrowRightIcon />
      </MenuItem>
    );
  };

  return (
    <>
      <Popper
        popperRef={mainPopperRef as PopperProps['popperRef']}
        open={!!anchorEl}
        anchorEl={anchorEl}
        placement="bottom-start"
        style={{ zIndex: 1300 }}
        modifiers={[
          {
            name: 'flip',
            options: {
              boundary: 'viewport',
              rootBoundary: 'viewport',
            },
          },
          {
            name: 'preventOverflow',
            options: {
              boundary: 'viewport',
              rootBoundary: 'viewport',
              tether: false,
              altAxis: true,
            },
          },
          {
            name: 'offset',
            options: {
              offset: [0, 8],
            },
          },
        ]}
      >
        <ClickAwayListener
          onClickAway={(e) => {
            const path =
              'composedPath' in e && typeof e.composedPath === 'function'
                ? e.composedPath()
                : [];
            // If the click occurred inside the open sub-category popper, do not close
            if (
              openCategory &&
              path.some(
                (node) =>
                  node instanceof Element && node.matches('.MuiPopper-root'),
              )
            ) {
              return;
            }
            if (shouldIgnoreClickAway(e, anchorEl, mainPaperRef.current)) {
              return;
            }
            closeMenu();
          }}
        >
          <Paper
            ref={mainPaperRef}
            elevation={2}
            sx={
              availableViewportHeight !== undefined
                ? {
                    '--fc-dropdown-available-height': `${availableViewportHeight}px`,
                  }
                : undefined
            }
          >
            <MenuList
              sx={{
                minWidth: 300,
                maxHeight:
                  'min(400px, max(120px, calc(var(--fc-dropdown-available-height, 100vh) - 64px)))',
                overflow: 'auto',
                maxWidth: '700px',
              }}
              onKeyDown={(e) => {
                const isFirstElement = e.target === firstElementRef.current;

                keyboardListNavigationHandler(
                  e,
                  undefined,
                  isFirstElement
                    ? () => {
                        onSearchBarFocus();
                        e.preventDefault();
                        e.stopPropagation();
                      }
                    : undefined,
                );
                switch (e.key) {
                  case 'Delete':
                  case 'Cancel':
                  case 'Backspace':
                    onSearchQueryChangeInternal('');
                    onSearchBarFocus();
                    break;
                  case 'Escape':
                    onSearchBarFocus();
                    closeMenu();
                    break;
                }

                handleRandomTextInput(e);
              }}
            >
              {isLoading ? (
                <Box
                  sx={{
                    height: 300,
                    width: 258,
                    px: '10px',
                  }}
                >
                  {Array.from({ length: 8 }).map((_, index) => (
                    <Skeleton
                      key={`item-skeleton-${index}`}
                      variant="text"
                      height={36}
                      sx={{ width: '100%' }}
                    />
                  ))}
                </Box>
              ) : filterResults.length > 0 ? (
                [
                  commonFilterResults && [
                    commonFilterResults.length > 0 && (
                      <Typography
                        tabIndex={-1}
                        variant="caption"
                        color={toneColors.neutral.mainStrong}
                        fontStyle="italic"
                        sx={{
                          paddingLeft: '16px',
                          display: 'block',
                        }}
                        key="common_filters_title"
                      >
                        {commonOptionsTitle}
                      </Typography>
                    ),
                    commonFilterResults?.map((filterResult, index) =>
                      renderOption(filterResult, index === 0),
                    ),

                    otherFilterResults.length > 0 &&
                      (commonFilterResults?.length ?? 0) > 0 && (
                        <Divider
                          sx={{
                            backgroundColor: 'transparent',
                          }}
                          key="common_filters_divider"
                        />
                      ),

                    otherFilterResults.length > 0 && (
                      <Typography
                        tabIndex={-1}
                        variant="caption"
                        color={toneColors.neutral.mainStrong}
                        fontStyle="italic"
                        sx={{
                          paddingLeft: '16px',
                          paddingTop:
                            (commonFilterResults?.length ?? 0) > 0 ? '8px' : 0,
                          display: 'block',
                        }}
                        key="other_filters_title"
                      >
                        {otherOptionsTitle}
                      </Typography>
                    ),
                  ],
                  otherFilterResults.map((filterResult, index) =>
                    renderOption(
                      filterResult,
                      index === 0 && (commonFilterResults?.length ?? 0) === 0,
                    ),
                  ),
                ]
              ) : (
                <div
                  css={{
                    width: '100%',
                    height: '100%',
                    display: 'flex',
                    justifyContent: 'center',
                    alignItems: 'center',
                    padding: '16px',
                    boxSizing: 'border-box',
                    color: toneColors.neutral.main,
                  }}
                >
                  No results
                </div>
              )}
            </MenuList>
          </Paper>
        </ClickAwayListener>
      </Popper>
      {renderOpenCategory()}
    </>
  );
});
