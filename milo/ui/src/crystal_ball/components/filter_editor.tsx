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

import {
  Add as AddIcon,
  ContentPaste as ContentPasteIcon,
  CopyAll as CopyAllIcon,
  Delete as DeleteIcon,
  ExpandMore as ExpandMoreIcon,
  InfoOutlined as InfoIcon,
} from '@mui/icons-material';
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  Badge,
  Box,
  Button,
  Chip,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  IconButton,
  Menu,
  MenuItem,
  Tooltip,
  Typography,
} from '@mui/material';
import { useMemo, useState } from 'react';

import {
  CHECKBOX_FILTERS,
  Column,
  COMMON_MESSAGES,
  GLOBAL_TIME_RANGE_COLUMN,
  OPERATOR_DISPLAY_NAMES,
  MAX_FILTER_CHIP_WIDTH,
  STATISTICAL_KEY_COLUMN,
} from '@/crystal_ball/constants';
import {
  useEditorUiState,
  useFiltersClipboard,
  useToast,
  UseEditorUiStateOptions,
} from '@/crystal_ball/hooks';
import { DataTestId } from '@/crystal_ball/tests';
import {
  getColumnDisplayName,
  getColumnDisplayNameMap,
  getFilterLabel,
  trimValuesForOperator,
} from '@/crystal_ball/utils';
import {
  MeasurementFilterColumn,
  MeasurementFilterColumn_ColumnDataType,
  measurementFilterColumn_ColumnDataTypeFromJSON,
  PerfFilter,
  PerfFilterDefault,
  PerfFilterDefault_FilterOperator,
  perfFilterDefault_FilterOperatorFromJSON,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

import { FilterEditorRow } from './filter_editor_row';

/**
 * Props for the FilterEditor component.
 */
interface FilterEditorProps {
  title?: string;
  filters: PerfFilter[];
  globalFilters?: readonly PerfFilter[];
  onUpdateFilters: (updatedFilters: PerfFilter[]) => void;
  dataSpecId: string;
  availableColumns: readonly MeasurementFilterColumn[];
  /**
   * Whether metric key columns in `availableColumns` can be picked. Metric
   * keys are normally chosen by the series metric field, so they are hidden
   * unless a RegEx/Wildcard series needs them to exclude matched metrics.
   */
  allowMetricKeyColumns?: boolean;
  isLoadingColumns?: boolean;
  disableAccordion?: boolean;
  titleIcon?: React.ReactNode;
  children?: React.ReactNode;
  uiStateOptions?: UseEditorUiStateOptions;
  /** Tooltip message to show next to the title. */
  titleTooltip?: string;
}

interface FilterEditorHeaderActionsProps {
  expanded: boolean;
  setExpanded: (val: boolean) => void;
  clipboardCount: number;
  setPasteMenuAnchor: (el: HTMLElement | null) => void;
  handleAddFilter: () => void;
  handleCopyFilters: () => void;
  handleClearFilters: () => void;
  disableAccordion?: boolean;
}

function FilterEditorHeaderActions({
  expanded,
  setExpanded,
  clipboardCount,
  setPasteMenuAnchor,
  handleAddFilter,
  handleCopyFilters,
  handleClearFilters,
  disableAccordion = false,
}: FilterEditorHeaderActionsProps) {
  return (
    <Box
      sx={{
        display: 'flex',
        alignItems: 'center',
        ml: 1,
        alignSelf: 'center',
      }}
    >
      <Tooltip title={COMMON_MESSAGES.ADD_FILTER}>
        <Button
          data-testid={DataTestId.ADD_FILTER_BUTTON_TOP}
          startIcon={<AddIcon />}
          onClick={(e) => {
            e.stopPropagation();
            if (!disableAccordion && !expanded) {
              setExpanded(true);
            }
            handleAddFilter();
          }}
          variant="text"
          size="small"
          color="primary"
          sx={{
            textTransform: 'none',
            fontWeight: (theme) => theme.typography.fontWeightBold,
            ml: disableAccordion ? 1 : 0,
          }}
        >
          {COMMON_MESSAGES.ADD}
        </Button>
      </Tooltip>
      <Divider orientation="vertical" flexItem sx={{ mx: 0.5, my: 0.5 }} />
      <Box sx={{ display: 'flex', gap: 0.5 }}>
        <Tooltip title={COMMON_MESSAGES.PASTE_FILTERS}>
          <span>
            <IconButton
              aria-label={COMMON_MESSAGES.PASTE_FILTERS}
              size="small"
              sx={{
                color: 'text.secondary',
                '&.Mui-disabled': {
                  color: 'text.disabled',
                },
              }}
              onClick={(e) => {
                e.stopPropagation();
                setPasteMenuAnchor(e.currentTarget);
              }}
              disabled={clipboardCount === 0}
            >
              <Badge
                badgeContent={clipboardCount}
                color="primary"
                invisible={clipboardCount === 0}
                sx={{
                  '& .MuiBadge-badge': {
                    height: 16,
                    minWidth: 16,
                  },
                }}
              >
                <ContentPasteIcon fontSize="small" />
              </Badge>
            </IconButton>
          </span>
        </Tooltip>
        <Tooltip title={COMMON_MESSAGES.COPY_FILTERS}>
          <IconButton
            aria-label={COMMON_MESSAGES.COPY_FILTERS}
            size="small"
            sx={{ color: 'text.secondary' }}
            onClick={(e) => {
              e.stopPropagation();
              handleCopyFilters();
            }}
          >
            <CopyAllIcon fontSize="small" />
          </IconButton>
        </Tooltip>
        <Tooltip title={COMMON_MESSAGES.CLEAR_ALL_FILTERS}>
          <IconButton
            aria-label={COMMON_MESSAGES.CLEAR_ALL_FILTERS}
            size="small"
            onClick={(e) => {
              e.stopPropagation();
              handleClearFilters();
            }}
            sx={{ color: 'text.secondary' }}
          >
            <DeleteIcon fontSize="small" />
          </IconButton>
        </Tooltip>
      </Box>
    </Box>
  );
}

/**
 * Renders an editor for managing multiple performance filters.
 */
export function FilterEditor({
  title,
  filters,
  globalFilters,
  onUpdateFilters,
  dataSpecId,
  availableColumns,
  allowMetricKeyColumns = false,
  isLoadingColumns,
  disableAccordion = false,
  titleIcon,
  uiStateOptions,
  titleTooltip,
  children,
}: FilterEditorProps) {
  const { showSuccessToast, showWarningToast } = useToast();
  const [expanded, setExpanded] = useEditorUiState({
    initialValue: false,
    ...uiStateOptions,
  });
  const [confirmClearOpen, setConfirmClearOpen] = useState(false);

  const columnDisplayNameMap = useMemo(
    () => getColumnDisplayNameMap(availableColumns),
    [availableColumns],
  );

  const [draggedIndex, setDraggedIndex] = useState<number | null>(null);

  const displayFilters = useMemo(
    () => filters.filter((f) => f.column !== STATISTICAL_KEY_COLUMN),
    [filters],
  );
  const hiddenFilters = useMemo(
    () => filters.filter((f) => f.column === STATISTICAL_KEY_COLUMN),
    [filters],
  );

  const handleUpdateDisplayFilters = (updatedDisplayFilters: PerfFilter[]) => {
    onUpdateFilters([...updatedDisplayFilters, ...hiddenFilters]);
  };

  const { clipboardCount, copyFilters, getClipboardFilters, clearClipboard } =
    useFiltersClipboard();
  const [pasteMenuAnchor, setPasteMenuAnchor] = useState<null | HTMLElement>(
    null,
  );

  const handleCopyFilters = () => {
    copyFilters(displayFilters);
    showSuccessToast('Filters copied to clipboard');
  };

  const handlePasteFilters = (replace: boolean) => {
    const pastedFilters = getClipboardFilters();

    // Filter out filters that don't match available columns in the target context
    const validFilters = pastedFilters.filter(
      (f) =>
        f.column !== STATISTICAL_KEY_COLUMN &&
        availableColumns.some((c) => c.column === f.column),
    );
    const invalidCount = pastedFilters.length - validFilters.length;

    const newFilters = validFilters.map((f) => ({
      ...f,
      id: `filter-${crypto.randomUUID()}`,
      dataSpecId: dataSpecId,
    }));
    if (replace) {
      handleUpdateDisplayFilters(newFilters);
    } else {
      handleUpdateDisplayFilters([...displayFilters, ...newFilters]);
    }

    let msg = '';
    if (validFilters.length > 0) {
      msg += `${validFilters.length} filter(s) pasted.`;
    }
    if (invalidCount > 0) {
      msg += ` ${invalidCount} filter(s) ignored.`;
    }

    if (invalidCount > 0) {
      showWarningToast(msg.trim());
    } else if (validFilters.length > 0) {
      showSuccessToast(msg.trim());
    }

    setPasteMenuAnchor(null);
  };

  const handleClearFilters = () => {
    if (displayFilters.length > 0) {
      setConfirmClearOpen(true);
    }
  };

  const handleDragStart = (index: number) => {
    setDraggedIndex(index);
  };

  const handleDrop = (targetIndex: number) => {
    if (draggedIndex === null || draggedIndex === targetIndex) return;
    const updatedFilters = [...displayFilters];
    const [removed] = updatedFilters.splice(draggedIndex, 1);
    updatedFilters.splice(targetIndex, 0, removed);
    handleUpdateDisplayFilters(updatedFilters);
    setDraggedIndex(null);
  };

  const handleAddFilter = () => {
    const newFilterId = `filter-${crypto.randomUUID()}`;
    const validCols = availableColumns.filter(
      (c) =>
        c.column !== STATISTICAL_KEY_COLUMN &&
        !c.isMetricKey &&
        c.column !== GLOBAL_TIME_RANGE_COLUMN,
    );
    const atpTestColumn = validCols.find(
      (c) => c.column === Column.ATP_TEST_NAME,
    );
    const selectedColumn = atpTestColumn ?? validCols[0];
    const isNumber =
      selectedColumn?.dataType ===
        MeasurementFilterColumn_ColumnDataType.INT64 ||
      selectedColumn?.dataType ===
        MeasurementFilterColumn_ColumnDataType.DOUBLE;

    const newFilter: PerfFilter = {
      id: newFilterId,
      column: selectedColumn?.column ?? '',
      dataSpecId: dataSpecId,
      displayName: COMMON_MESSAGES.NEW_FILTER,
      ...(isNumber
        ? {
            numberInput: {
              defaultValue: {
                values: [''],
                filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
              },
            },
          }
        : {
            textInput: {
              defaultValue: {
                values: [''],
                filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
              },
            },
          }),
    };
    handleUpdateDisplayFilters([...displayFilters, newFilter]);
  };

  const handleRemoveFilter = (index: number) => {
    const updatedFilters = [...displayFilters];
    updatedFilters.splice(index, 1);
    handleUpdateDisplayFilters(updatedFilters);
  };

  const handleFilterChange = (
    index: number,
    updatedFilterPart: Partial<PerfFilter>,
  ) => {
    const updatedFilters = [...displayFilters];
    updatedFilters[index] = {
      ...updatedFilters[index],
      ...updatedFilterPart,
    };
    handleUpdateDisplayFilters(updatedFilters);
  };

  const handleColumnChange = (index: number, column: string) => {
    const colDef = availableColumns.find((c) => c.column === column);
    const isNumber =
      colDef?.dataType === MeasurementFilterColumn_ColumnDataType.INT64 ||
      colDef?.dataType === MeasurementFilterColumn_ColumnDataType.DOUBLE;
    const isCheckboxFilter = CHECKBOX_FILTERS.includes(column);

    handleFilterChange(index, {
      column,
      ...(isNumber
        ? {
            numberInput: {
              defaultValue: {
                values: [],
                filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
              },
            },
          }
        : {
            textInput: {
              defaultValue: {
                values: [],
                filterOperator: isCheckboxFilter
                  ? PerfFilterDefault_FilterOperator.IN
                  : PerfFilterDefault_FilterOperator.EQUAL,
              },
            },
          }),
    });
  };

  const updateDefaultValue = (
    index: number,
    update: Partial<PerfFilterDefault>,
  ) => {
    const updatedFilters = [...displayFilters];
    const currentFilter = updatedFilters[index];

    if (currentFilter.numberInput?.defaultValue) {
      updatedFilters[index] = {
        ...currentFilter,
        numberInput: {
          ...currentFilter.numberInput,
          defaultValue: {
            ...currentFilter.numberInput.defaultValue,
            ...update,
          },
        },
      };
      handleUpdateDisplayFilters(updatedFilters);
    } else if (currentFilter.textInput?.defaultValue) {
      updatedFilters[index] = {
        ...currentFilter,
        textInput: {
          ...currentFilter.textInput,
          defaultValue: {
            ...currentFilter.textInput.defaultValue,
            ...update,
          },
        },
      };
      handleUpdateDisplayFilters(updatedFilters);
    }
  };

  /**
   * Changes the operator and drops the values the new operator does not use.
   * Values are first trimmed for the current operator too, so a saved filter
   * that has more values than its operator uses (e.g. = with several values,
   * of which the editor shows and the backend applies only the first) does
   * not bring the hidden values back when switched to IN.
   */
  const handleOperatorChange = (
    index: number,
    operator: PerfFilterDefault_FilterOperator,
  ) => {
    const currentDefault =
      displayFilters[index].numberInput?.defaultValue ??
      displayFilters[index].textInput?.defaultValue;
    if (!currentDefault) {
      return;
    }
    // Raw proto3 JSON omits the default operator (shown as = by
    // FilterEditorRow) and empty value lists.
    const currentOperator =
      currentDefault.filterOperator !== undefined
        ? perfFilterDefault_FilterOperatorFromJSON(
            currentDefault.filterOperator,
          )
        : PerfFilterDefault_FilterOperator.EQUAL;
    updateDefaultValue(index, {
      filterOperator: operator,
      values: trimValuesForOperator(
        operator,
        trimValuesForOperator(currentOperator, currentDefault.values),
      ),
    });
  };

  const primaryColumns = useMemo(
    () =>
      availableColumns
        .filter(
          (c) =>
            c.primary &&
            !!c.column &&
            c.column !== STATISTICAL_KEY_COLUMN &&
            (allowMetricKeyColumns || !c.isMetricKey) &&
            c.column !== GLOBAL_TIME_RANGE_COLUMN,
        )
        .sort((a, b) =>
          getColumnDisplayName(a).localeCompare(getColumnDisplayName(b)),
        ),
    [availableColumns, allowMetricKeyColumns],
  );

  const secondaryColumns = useMemo(
    () =>
      availableColumns
        .filter(
          (c) =>
            !c.primary &&
            !!c.column &&
            c.column !== STATISTICAL_KEY_COLUMN &&
            (allowMetricKeyColumns || !c.isMetricKey) &&
            c.column !== GLOBAL_TIME_RANGE_COLUMN,
        )
        .sort((a, b) =>
          getColumnDisplayName(a).localeCompare(getColumnDisplayName(b)),
        ),
    [availableColumns, allowMetricKeyColumns],
  );

  const content = (
    <>
      {isLoadingColumns ? (
        <Box sx={{ display: 'flex', justifySelf: 'center', p: 2 }}>
          <CircularProgress size={24} />
        </Box>
      ) : (
        <>
          {displayFilters.length === 0 && (
            <Box
              sx={{
                border: '1px dashed',
                borderColor: 'divider',
                borderRadius: 1,
                p: 1.5,
                textAlign: 'center',
                mb: 1.5,
                bgcolor: 'background.paper',
              }}
            >
              <Typography
                variant="body2"
                color="text.secondary"
                sx={{ fontStyle: 'italic' }}
              >
                No filters applied.
              </Typography>
            </Box>
          )}
          {displayFilters.map((filter, index) => {
            const colDef = availableColumns.find(
              (c) => c.column === filter.column,
            );
            const rawType = colDef
              ? colDef.dataType
              : MeasurementFilterColumn_ColumnDataType.COLUMN_DATA_TYPE_UNSPECIFIED;
            const dataType =
              measurementFilterColumn_ColumnDataTypeFromJSON(rawType);

            return (
              <FilterEditorRow
                key={`${filter.id}-${filter.column}`}
                filter={filter}
                dataSpecId={dataSpecId}
                primaryColumns={primaryColumns}
                secondaryColumns={secondaryColumns}
                dataType={dataType}
                isCheckboxFilter={CHECKBOX_FILTERS.includes(filter.column)}
                onUpdateColumn={(column) => handleColumnChange(index, column)}
                onUpdateOperator={(operator) =>
                  handleOperatorChange(index, operator)
                }
                onUpdateValue={(values) =>
                  updateDefaultValue(index, { values })
                }
                onRemove={() => handleRemoveFilter(index)}
                onDragStart={() => handleDragStart(index)}
                onDrop={() => handleDrop(index)}
                globalFilters={globalFilters}
                widgetFilters={displayFilters}
              />
            );
          })}
        </>
      )}
    </>
  );

  const mainContent = disableAccordion ? (
    <Box
      sx={{
        mt: 1,
        display: 'block',
        alignItems: 'stretch',
        gap: 0,
      }}
    >
      {title && (
        <Box
          sx={{
            display: 'flex',
            alignItems: 'center',
            gap: 0.5,
            mb: 1,
            width: '100%',
          }}
        >
          {titleIcon}
          <Typography
            variant="caption"
            sx={{
              color: 'text.secondary',
              fontWeight: (theme) => theme.typography.fontWeightBold,
              textTransform: 'uppercase',
              lineHeight: 1,
            }}
          >
            {title}
          </Typography>
          {titleTooltip && (
            <Tooltip title={titleTooltip}>
              <IconButton
                size="small"
                sx={{ p: 0, ml: 0.5, color: 'text.secondary' }}
              >
                <InfoIcon fontSize="inherit" />
              </IconButton>
            </Tooltip>
          )}
          <Box sx={{ flexGrow: 1 }} />
          <FilterEditorHeaderActions
            expanded={true}
            setExpanded={() => {}}
            clipboardCount={clipboardCount}
            setPasteMenuAnchor={setPasteMenuAnchor}
            handleAddFilter={handleAddFilter}
            handleCopyFilters={handleCopyFilters}
            handleClearFilters={handleClearFilters}
            disableAccordion={true}
          />
        </Box>
      )}
      {content}
      {children}
    </Box>
  ) : (
    <Box sx={{ mt: 0 }}>
      <Accordion
        expanded={expanded}
        onChange={() => setExpanded(!expanded)}
        disableGutters
        elevation={0}
        square
        sx={{
          bgcolor: 'transparent',
          '&:before': { display: 'none' },
          border: 'none',
          boxShadow: 'none',
        }}
      >
        <AccordionSummary
          component="div"
          expandIcon={<ExpandMoreIcon />}
          aria-controls="filters-content"
          id="filters-header"
          sx={{
            px: 2,
            flexDirection: 'row-reverse',
            minHeight: (theme) => theme.spacing(4.5),
            '&.Mui-expanded': {
              minHeight: (theme) => theme.spacing(4.5),
            },
            '& .MuiAccordionSummary-expandIconWrapper': {
              marginRight: (theme) => theme.spacing(1),
            },
            '& .MuiAccordionSummary-content': {
              alignItems: 'center',
              flexWrap: 'nowrap',
              gap: 1,
              margin: '4px 0',
              width: '100%',
              minWidth: 0,
              '&.Mui-expanded': {
                margin: '4px 0',
              },
            },
          }}
        >
          <Box
            sx={{
              display: 'flex',
              alignItems: 'center',
              gap: 0.5,
              flexShrink: 0,
            }}
          >
            <Typography
              variant="caption"
              sx={{
                flexShrink: 0,
                color: 'text.secondary',
                fontWeight: (theme) => theme.typography.fontWeightBold,
                textTransform: 'uppercase',
                lineHeight: 1,
              }}
            >
              {title ?? COMMON_MESSAGES.FILTERS}
            </Typography>
            {titleTooltip && (
              <Tooltip title={titleTooltip}>
                <IconButton
                  size="small"
                  sx={{ p: 0, ml: 0.5, color: 'text.secondary' }}
                >
                  <InfoIcon fontSize="inherit" />
                </IconButton>
              </Tooltip>
            )}
          </Box>
          <Box
            sx={{
              display: 'flex',
              flexWrap: 'wrap',
              gap: 0.5,
              flexGrow: 1,
              mx: 1,
              minWidth: 0,
            }}
          >
            {!expanded &&
              displayFilters.map((filter) => (
                <Chip
                  key={filter.id}
                  label={getFilterLabel(
                    filter,
                    OPERATOR_DISPLAY_NAMES,
                    columnDisplayNameMap,
                  )}
                  size="small"
                  sx={{
                    maxWidth: MAX_FILTER_CHIP_WIDTH,
                    '& .MuiChip-label': {
                      overflow: 'hidden',
                      textOverflow: 'ellipsis',
                    },
                  }}
                />
              ))}
            {!expanded && displayFilters.length === 0 && (
              <Typography
                variant="caption"
                sx={{ color: 'text.secondary', fontStyle: 'italic' }}
              >
                {COMMON_MESSAGES.NO_FILTERS_APPLIED}
              </Typography>
            )}
          </Box>
          <FilterEditorHeaderActions
            expanded={expanded}
            setExpanded={setExpanded}
            clipboardCount={clipboardCount}
            setPasteMenuAnchor={setPasteMenuAnchor}
            handleAddFilter={handleAddFilter}
            handleCopyFilters={handleCopyFilters}
            handleClearFilters={handleClearFilters}
            disableAccordion={false}
          />
        </AccordionSummary>
        <AccordionDetails sx={{ pt: 1, pb: 2, px: 2 }}>
          {content}
          {children}
        </AccordionDetails>
      </Accordion>
    </Box>
  );

  return (
    <>
      {mainContent}
      <Menu
        anchorEl={pasteMenuAnchor}
        open={Boolean(pasteMenuAnchor)}
        onClose={() => setPasteMenuAnchor(null)}
        onClick={(e) => e.stopPropagation()}
      >
        <MenuItem onClick={() => handlePasteFilters(false)}>
          {COMMON_MESSAGES.APPEND_FILTERS}
        </MenuItem>
        <MenuItem onClick={() => handlePasteFilters(true)}>
          {COMMON_MESSAGES.REPLACE_FILTERS}
        </MenuItem>
        <Divider />
        <MenuItem
          onClick={() => {
            clearClipboard();
            setPasteMenuAnchor(null);
            showSuccessToast('Clipboard cleared');
          }}
        >
          {COMMON_MESSAGES.CLEAR_CLIPBOARD}
        </MenuItem>
      </Menu>
      <Dialog
        open={confirmClearOpen}
        onClose={() => setConfirmClearOpen(false)}
      >
        <DialogTitle>Clear all filters</DialogTitle>
        <DialogContent>
          <Typography>Are you sure you want to clear all filters?</Typography>
        </DialogContent>
        <DialogActions sx={{ p: 2, pt: 0 }}>
          <Button onClick={() => setConfirmClearOpen(false)} color="inherit">
            Cancel
          </Button>
          <Button
            onClick={() => {
              handleUpdateDisplayFilters([]);
              setConfirmClearOpen(false);
            }}
            color="error"
            variant="contained"
            disableElevation
            data-testid="confirm-dialog-confirm"
          >
            Clear
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
}
