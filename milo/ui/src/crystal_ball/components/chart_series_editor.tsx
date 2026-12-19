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
  AddBox as AddBoxIcon,
  BarChart as BarChartIcon,
  CallSplit as SplitIcon,
  ChevronRight as ChevronRightIcon,
  Delete as DeleteIcon,
  Edit as EditIcon,
  FilterAlt as FunnelIcon,
  Functions as FunctionsIcon,
  IndeterminateCheckBox as IndeterminateCheckBoxIcon,
  LibraryAdd as LibraryAddIcon,
  Palette as PaletteIcon,
  TrendingDown as TrendingDownIcon,
  TrendingFlat as TrendingFlatIcon,
  TrendingUp as TrendingUpIcon,
  UnfoldMore as UnfoldMoreIcon,
  Visibility as VisibilityIcon,
  VisibilityOff as VisibilityOffIcon,
} from '@mui/icons-material';
import {
  Accordion,
  AccordionDetails,
  AccordionSummary,
  alpha,
  Autocomplete,
  Box,
  Button,
  Chip,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogContentText,
  DialogTitle,
  Divider,
  IconButton,
  MenuItem,
  Select,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material';
import { useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { useDebounce } from 'react-use';

import {
  FilterEditor,
  SplitSeriesDialog,
  TimeSeriesDataSet,
} from '@/crystal_ball/components';
import {
  AUTOCOMPLETE_DEBOUNCE_DELAY_MS,
  Column,
  COMMON_MESSAGES,
  MAX_SUGGEST_RESULTS,
  OPERATOR_DISPLAY_NAMES,
  RAW_DATA_STAT_LABEL,
  STATISTICAL_KEY_COLUMN,
  UNCACHED_SUGGEST_STALE_TIME_MS,
} from '@/crystal_ball/constants';
import { EditorUiContext } from '@/crystal_ball/context';
import {
  EditorUiKeyPrefix,
  useEditorUiState,
  UseEditorUiStateOptions,
  useSuggestMeasurementFilterValues,
} from '@/crystal_ball/hooks';
import { useDashboardId } from '@/crystal_ball/hooks/use_dashboard_id';
import {
  BackgroundAlpha,
  COMPACT_ICON_SX,
  COMPACT_SELECT_SX,
  COMPACT_TEXTFIELD_SX,
} from '@/crystal_ball/styles';
import {
  buildFilterString,
  calculateChange,
  formatChange,
  generateColor,
  getColumnDisplayNameMap,
  getEffectiveMatchType,
  getFilterLabel,
  getSafeCssColor,
  getTrendInfo,
  isPatternMatchType,
  isStringArray,
} from '@/crystal_ball/utils';
import {
  MeasurementFilterColumn,
  MeasurementFilterColumn_FilterScope,
  PerfChartSeries,
  PerfChartSeries_MatchType,
  perfChartSeries_MatchTypeFromJSON,
  PerfFilter,
  PerfFilterDefault_FilterOperator,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

const MATCH_TYPE_TO_OPERATOR: Partial<
  Record<PerfChartSeries_MatchType, PerfFilterDefault_FilterOperator>
> = {
  [PerfChartSeries_MatchType.REGEX]:
    PerfFilterDefault_FilterOperator.REGEX_MATCH,
  [PerfChartSeries_MatchType.WILDCARD]: PerfFilterDefault_FilterOperator.LIKE,
};

interface ChartSeriesEditorProps {
  series: readonly PerfChartSeries[];
  onUpdateSeries: (updatedSeries: PerfChartSeries[]) => void;
  dataSpecId: string;
  globalFilters?: readonly PerfFilter[];
  widgetFilters?: readonly PerfFilter[];
  filterColumns: readonly MeasurementFilterColumn[];
  isLoadingFilterColumns?: boolean;
  chartData?: TimeSeriesDataSet[];
  disableRegression?: boolean;
}

export function ChartSeriesEditor({
  series,
  onUpdateSeries,
  dataSpecId,
  globalFilters,
  widgetFilters,
  filterColumns,
  isLoadingFilterColumns,
  chartData,
  disableRegression,
}: ChartSeriesEditorProps) {
  const [listExpanded, setListExpanded] = useEditorUiState({
    initialValue: true,
    key: 'chart_series_list',
    prefix: EditorUiKeyPrefix.CHART_SERIES,
  });

  const getRegressionInfo = (s: PerfChartSeries) => {
    if (disableRegression || !chartData) return undefined;
    const currentData = chartData.find((d) => {
      return d.seriesId === s.id || d.name === s.displayName;
    });
    if (!currentData || currentData.data.length === 0) return undefined;

    const latestPt = currentData.data[currentData.data.length - 1];
    const scale = currentData.yScaleFactor ?? 1;
    const { diff, pctChange } = calculateChange(
      currentData.data[0].y * scale,
      latestPt.y * scale,
    );

    return {
      diff,
      pctChange,
      latestVal: latestPt.y * scale,
    };
  };

  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false);
  const [seriesIndexToDelete, setSeriesIndexToDelete] = useState<number | null>(
    null,
  );

  const openDeleteConfirm = (index: number) => {
    setSeriesIndexToDelete(index);
    setDeleteConfirmOpen(true);
  };

  const closeDeleteConfirm = () => {
    setDeleteConfirmOpen(false);
    setSeriesIndexToDelete(null);
  };

  const context = useContext(EditorUiContext);
  const uiStates = context?.uiStates ?? {};
  const setUiState = context?.setUiState;

  const getChildrenExpanded = (seriesId: string) => {
    return (
      uiStates[`${EditorUiKeyPrefix.CHART_SERIES}:${seriesId}:children`] ??
      false
    );
  };

  const toggleChildrenExpanded = (seriesId: string) => {
    const key = `${EditorUiKeyPrefix.CHART_SERIES}:${seriesId}:children`;
    setUiState?.(key, !getChildrenExpanded(seriesId));
  };

  const handleAddSeries = () => {
    const id = crypto.randomUUID();
    const newSeries: PerfChartSeries = PerfChartSeries.fromPartial({
      id,
      displayName: `series-${id}`,
      metricField: '',
      dataSpecId: dataSpecId,
      color: generateColor(series.length),
      filters: [],
    });
    onUpdateSeries([...series, newSeries]);
  };

  const handleUpdateSeriesItem = useCallback(
    (index: number, updatedItem: PerfChartSeries) => {
      const updatedSeries = [...series];
      updatedSeries[index] = updatedItem;
      onUpdateSeries(updatedSeries);
    },
    [series, onUpdateSeries],
  );

  const handleRemoveSeries = useCallback(
    (index: number, deleteChildren: boolean) => {
      const seriesToDelete = series[index];
      const seriesIdToDelete = seriesToDelete.id;

      if (deleteChildren) {
        const getIdsToRemove = (parentId: string): string[] => {
          if (!parentId) return [];
          const childIds = series
            .filter((s) => s.parentSeriesId === parentId && s.id !== parentId)
            .flatMap((s) => [s.id, ...getIdsToRemove(s.id)]);
          return childIds;
        };

        const idsToRemove = new Set([
          seriesIdToDelete,
          ...getIdsToRemove(seriesIdToDelete),
        ]);
        const updatedSeries = series.filter((s) => !idsToRemove.has(s.id));
        onUpdateSeries(updatedSeries);
      } else {
        const newParentId = seriesToDelete.parentSeriesId;
        let updatedSeries = series.map((s) => {
          if (s.parentSeriesId === seriesIdToDelete) {
            return PerfChartSeries.fromPartial({
              ...s,
              parentSeriesId: newParentId,
            });
          }
          return s;
        });
        updatedSeries = updatedSeries.filter((s) => s.id !== seriesIdToDelete);
        onUpdateSeries(updatedSeries);
      }
      closeDeleteConfirm();
    },
    [series, onUpdateSeries],
  );

  const handleItemRemove = useCallback(
    (index: number) => {
      const seriesItem = series[index];
      const hasChildren = series.some(
        (s) => s.parentSeriesId === seriesItem.id && s.id !== seriesItem.id,
      );
      if (hasChildren) {
        openDeleteConfirm(index);
      } else {
        handleRemoveSeries(index, true);
      }
    },
    [series, handleRemoveSeries],
  );

  const handleDuplicateSeries = useCallback(
    (index: number) => {
      const sourceSeries = series[index];
      const id = crypto.randomUUID();
      const newSeries: PerfChartSeries = PerfChartSeries.fromPartial({
        ...sourceSeries,
        id,
        displayName: `${sourceSeries.displayName}${COMMON_MESSAGES.COPY_SUFFIX}`,
        filters:
          sourceSeries.filters?.map((f) =>
            PerfFilter.fromPartial({
              ...f,
              id: `filter-${crypto.randomUUID()}`,
            }),
          ) ?? [],
      });
      const updatedSeries = [...series];
      updatedSeries.splice(index + 1, 0, newSeries);
      onUpdateSeries(updatedSeries);
    },
    [series, onUpdateSeries],
  );

  const handleToggleVisibility = useCallback(
    (index: number) => {
      const updatedSeries = [...series];
      const s = updatedSeries[index];
      updatedSeries[index] = PerfChartSeries.fromPartial({
        ...s,
        hidden: !(s.hidden ?? false),
      });
      onUpdateSeries(updatedSeries);
    },
    [series, onUpdateSeries],
  );

  const handleShowOnly = useCallback(
    (index: number) => {
      const updatedSeries = series.map((s, i) =>
        PerfChartSeries.fromPartial({
          ...s,
          hidden: i !== index,
        }),
      );
      onUpdateSeries(updatedSeries);
    },
    [series, onUpdateSeries],
  );

  const handleShowAll = useCallback(() => {
    const updatedSeries = series.map((s) =>
      PerfChartSeries.fromPartial({
        ...s,
        hidden: false,
      }),
    );
    onUpdateSeries(updatedSeries);
  }, [series, onUpdateSeries]);

  const handleHideAll = useCallback(() => {
    const updatedSeries = series.map((s) =>
      PerfChartSeries.fromPartial({
        ...s,
        hidden: true,
      }),
    );
    onUpdateSeries(updatedSeries);
  }, [series, onUpdateSeries]);

  const [splitDialogOpen, setSplitDialogOpen] = useState(false);
  const [seriesToSplit, setSeriesToSplit] = useState<PerfChartSeries | null>(
    null,
  );

  const handleSplitSeries = useCallback(
    (index: number) => {
      setSeriesToSplit(series[index]);
      setSplitDialogOpen(true);
    },
    [series],
  );

  const handleCompleteSplit = useCallback(
    (selectedValues: string[], column: string) => {
      if (!seriesToSplit) return;

      const newSeriesList: PerfChartSeries[] = [];
      selectedValues.forEach((val, i) => {
        const id = crypto.randomUUID();
        const newSeries: PerfChartSeries = PerfChartSeries.fromPartial({
          ...seriesToSplit,
          id,
          color: generateColor(series.length + i),
          displayName: `${seriesToSplit.displayName} - ${val}`,
          parentSeriesId: seriesToSplit.id,
          filters: [
            ...(seriesToSplit.filters?.map((f) =>
              PerfFilter.fromPartial({
                ...f,
                id: `filter-${crypto.randomUUID()}`,
              }),
            ) ?? []),
            {
              id: `filter-${crypto.randomUUID()}`,
              column: column,
              dataSpecId: dataSpecId,
              displayName: `${column} = ${val}`,
              textInput: {
                defaultValue: {
                  values: [val],
                  filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
                },
              },
            },
          ],
        });
        newSeriesList.push(newSeries);
      });

      const index = series.findIndex((s) => s.id === seriesToSplit.id);
      const updatedSeries = [...series];
      updatedSeries.splice(index + 1, 0, ...newSeriesList);
      onUpdateSeries(updatedSeries);
    },
    [series, seriesToSplit, onUpdateSeries, dataSpecId],
  );

  const metricFilterColumns = useMemo(
    () =>
      filterColumns.filter(
        (c) =>
          c.column !== STATISTICAL_KEY_COLUMN &&
          (c.applicableScopes?.includes(
            MeasurementFilterColumn_FilterScope.METRIC,
          ) ||
            (isStringArray(c.applicableScopes) &&
              c.applicableScopes.includes('METRIC'))),
      ),
    [filterColumns],
  );

  // Metric key columns are not general series filters, but RegEx/Wildcard
  // series may exclude matched metrics with a metric key filter.
  const metricKeyColumns = useMemo(
    () => filterColumns.filter((c) => c.isMetricKey),
    [filterColumns],
  );

  const renderSeriesTree = (
    parentId?: string,
    depth = 0,
  ): React.ReactElement[] => {
    const filteredSeries = series.filter((s) =>
      parentId
        ? s.parentSeriesId === parentId && s.id !== parentId
        : !s.parentSeriesId,
    );

    return filteredSeries.flatMap((s) => {
      const originalIndex = series.findIndex((orig) => orig.id === s.id);
      const key = s.id || String(originalIndex);
      const dynamicChildren = chartData
        ? chartData.filter(
            (d) =>
              !series.some(
                (ch) => ch.id === d.seriesId || d.seriesId === s.id,
              ) &&
              ((s.id &&
                d.seriesId &&
                d.seriesId !== s.id &&
                d.seriesId.startsWith(s.id + '_')) ||
                (d.name &&
                  s.displayName &&
                  d.name !== s.displayName &&
                  d.name.startsWith(s.displayName + ' - '))),
          )
        : [];
      const hasConfiguredChildren = s.id
        ? series.some(
            (child) => child.parentSeriesId === s.id && child.id !== s.id,
          )
        : false;
      const hasChildren = hasConfiguredChildren || dynamicChildren.length > 0;
      const childrenExpanded = getChildrenExpanded(s.id);

      return [
        <Box
          key={key}
          sx={{
            pl: depth * 3,
            bgcolor: (theme) =>
              depth > 0
                ? alpha(theme.palette.action.hover, BackgroundAlpha.LOW)
                : 'transparent',
          }}
        >
          <ChartSeriesItem
            key={key}
            uiStateOptions={{ key }}
            series={s}
            onUpdate={(updatedItem) =>
              handleUpdateSeriesItem(originalIndex, updatedItem)
            }
            onRemove={() => handleItemRemove(originalIndex)}
            onDuplicate={() => handleDuplicateSeries(originalIndex)}
            onSplit={() => handleSplitSeries(originalIndex)}
            dataSpecId={dataSpecId}
            globalFilters={globalFilters}
            widgetFilters={widgetFilters}
            metricFilterColumns={metricFilterColumns}
            metricKeyColumns={metricKeyColumns}
            isLoadingColumns={isLoadingFilterColumns}
            isVisible={!(s.hidden ?? false)}
            onToggleVisibility={() => handleToggleVisibility(originalIndex)}
            onShowOnly={() => handleShowOnly(originalIndex)}
            hasChildren={hasChildren}
            childrenExpanded={childrenExpanded}
            onToggleChildren={() => toggleChildrenExpanded(s.id)}
            regressionInfo={getRegressionInfo(s)}
          />
        </Box>,
        ...(hasConfiguredChildren && childrenExpanded && s.id
          ? renderSeriesTree(s.id, depth + 1)
          : []),
        ...(childrenExpanded && dynamicChildren.length > 0
          ? dynamicChildren.map((d, i) => {
              const dKey = `dynamic-${d.seriesId || i}`;
              const dParts = d.name.split(' - ');
              const dName =
                dParts.length > 1 ? dParts.slice(1).join(' - ') : d.name;
              let trendInfo: ReturnType<typeof getTrendInfo> | null = null;
              let regBadge: React.ReactNode = null;

              if (!disableRegression && d.data && d.data.length > 0) {
                const latestPt = d.data[d.data.length - 1];
                const scale = d.yScaleFactor ?? 1;
                const { diff, pctChange } = calculateChange(
                  d.data[0].y * scale,
                  latestPt.y * scale,
                );
                trendInfo = getTrendInfo(diff, s.metricField || '');
                if (trendInfo) {
                  const iconColor =
                    trendInfo!.color === 'error.main' ? 'error' : 'success';
                  regBadge = (
                    <Tooltip
                      title="Shows the overall change from the first point to the latest point."
                      arrow
                    >
                      <Box
                        sx={{
                          display: 'flex',
                          alignItems: 'center',
                          gap: 0.5,
                          mr: 1,
                          px: 0.8,
                          py: 0.15,
                          borderRadius: 10,
                          bgcolor: (theme) =>
                            trendInfo!.color === 'error.main'
                              ? alpha(theme.palette.error.main, 0.08)
                              : trendInfo!.color === 'success.main'
                                ? alpha(theme.palette.success.main, 0.08)
                                : 'action.hover',
                          border: '1px solid',
                          borderColor:
                            trendInfo!.color === 'error.main'
                              ? 'error.light'
                              : trendInfo!.color === 'success.main'
                                ? 'success.light'
                                : 'divider',
                          cursor: 'help',
                        }}
                      >
                        {trendInfo.trend === 'up' && (
                          <TrendingUpIcon
                            color={iconColor as 'error' | 'success' | 'inherit'}
                            fontSize="small"
                          />
                        )}
                        {trendInfo.trend === 'down' && (
                          <TrendingDownIcon
                            color={iconColor as 'error' | 'success' | 'inherit'}
                            fontSize="small"
                          />
                        )}
                        {trendInfo.trend === 'flat' && (
                          <TrendingFlatIcon color="action" fontSize="small" />
                        )}
                        <Typography
                          variant="caption"
                          sx={{
                            fontWeight: 'bold',
                            color: trendInfo!.color,
                            display: 'flex',
                            alignItems: 'center',
                            gap: 0.25,
                            lineHeight: 1.2,
                          }}
                        >
                          {formatChange(diff, pctChange)}
                        </Typography>
                      </Box>
                    </Tooltip>
                  );
                }
              }

              return (
                <Box
                  key={dKey}
                  sx={{
                    pl: (depth + 1) * 3,
                    bgcolor: (theme) =>
                      alpha(theme.palette.action.hover, BackgroundAlpha.LOW),
                  }}
                >
                  <Box
                    sx={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 0.5,
                      pl: 2,
                      minHeight: (theme) => theme.spacing(5),
                    }}
                  >
                    <Box sx={{ width: 14 }} />
                    <Box
                      sx={{
                        width: 16,
                        height: 16,
                        bgcolor: getSafeCssColor(d.stroke),
                        borderRadius: '50%',
                        border: '1px solid',
                        borderColor: 'divider',
                        mr: 0.5,
                      }}
                    />
                    <Typography
                      variant="body2"
                      sx={{
                        fontWeight: (theme) => theme.typography.fontWeightBold,
                      }}
                    >
                      {dName}
                    </Typography>
                    <Box
                      sx={{ ml: 'auto', display: 'flex', alignItems: 'center' }}
                    >
                      {regBadge}
                    </Box>
                  </Box>
                </Box>
              );
            })
          : []),
      ];
    });
  };

  return (
    <Box
      sx={{
        mt: 1,
        borderTop: '1px solid',
        borderColor: 'divider',
        mx: -2,
        mb: -2,
      }}
    >
      <Accordion
        expanded={listExpanded}
        onChange={() => setListExpanded(!listExpanded)}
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
          expandIcon={<UnfoldMoreIcon />}
          aria-controls="series-content"
          id="series-header"
          sx={{
            px: 2,
            flexDirection: 'row-reverse',
            minHeight: (theme) => theme.spacing(4.5),
            '&.Mui-expanded': {
              minHeight: (theme) => theme.spacing(4.5),
            },
            '& .MuiAccordionSummary-expandIconWrapper': {
              marginRight: (theme) => theme.spacing(1),
              transform: 'none !important',
            },
            '& .MuiAccordionSummary-content': {
              alignItems: 'center',
              flexWrap: 'nowrap',
              gap: 1,
              margin: '4px 0',
              width: '100%',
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
              CHART SERIES
            </Typography>
          </Box>
          <Box
            sx={{ ml: 'auto', display: 'flex', gap: 1, alignItems: 'center' }}
          >
            <Typography
              variant="caption"
              component="span"
              onClick={(e) => {
                e.stopPropagation();
                handleShowAll();
              }}
              sx={{
                color: 'primary.main',
                cursor: 'pointer',
                fontWeight: 'bold',
                '&:hover': { textDecoration: 'underline' },
              }}
            >
              Show All
            </Typography>
            <Divider
              orientation="vertical"
              flexItem
              sx={{ height: 12, alignSelf: 'center' }}
            />
            <Typography
              variant="caption"
              component="span"
              onClick={(e) => {
                e.stopPropagation();
                handleHideAll();
              }}
              sx={{
                color: 'primary.main',
                cursor: 'pointer',
                fontWeight: 'bold',
                '&:hover': { textDecoration: 'underline' },
              }}
            >
              Hide All
            </Typography>
          </Box>
        </AccordionSummary>
        <AccordionDetails sx={{ p: 0 }}>
          {renderSeriesTree()}
          <Button
            onClick={handleAddSeries}
            variant="text"
            fullWidth
            startIcon={<AddIcon />}
            sx={{
              justifyContent: 'flex-start',
              px: 2,
              py: 0,
              minHeight: (theme) => theme.spacing(5),
              color: 'primary.main',
              textTransform: 'none',
              typography: 'body2',
              fontWeight: (theme) => theme.typography.fontWeightBold,
            }}
          >
            {COMMON_MESSAGES.ADD_FILTER_METRIC_SERIES}
          </Button>
        </AccordionDetails>
      </Accordion>
      <SplitSeriesDialog
        open={splitDialogOpen}
        onClose={() => setSplitDialogOpen(false)}
        series={seriesToSplit}
        onSplit={handleCompleteSplit}
        dataSpecId={dataSpecId}
        globalFilters={globalFilters}
        widgetFilters={widgetFilters}
      />
      <Dialog open={deleteConfirmOpen} onClose={closeDeleteConfirm}>
        <DialogTitle>Delete Series</DialogTitle>
        <DialogContent>
          <DialogContentText>
            This series has sub-series. How would you like to proceed?
          </DialogContentText>
        </DialogContent>
        <DialogActions>
          <Button onClick={closeDeleteConfirm}>Cancel</Button>
          <Button
            onClick={() =>
              seriesIndexToDelete !== null &&
              handleRemoveSeries(seriesIndexToDelete, false)
            }
          >
            Delete Series Only
          </Button>
          <Button
            onClick={() =>
              seriesIndexToDelete !== null &&
              handleRemoveSeries(seriesIndexToDelete, true)
            }
            color="warning"
          >
            Delete Series and Sub-series
          </Button>
        </DialogActions>
      </Dialog>
    </Box>
  );
}

/**
 * Props for the ChartSeriesItem component.
 */
export interface ChartSeriesItemProps {
  series: PerfChartSeries;
  onUpdate: (updatedSeries: PerfChartSeries) => void;
  onRemove: () => void;
  onDuplicate?: () => void;
  onSplit?: () => void;
  dataSpecId: string;
  globalFilters?: readonly PerfFilter[];
  widgetFilters?: readonly PerfFilter[];
  metricFilterColumns: readonly MeasurementFilterColumn[];
  /**
   * Metric key columns. Offered as series filters only for RegEx/Wildcard
   * series, to exclude some of the matched metrics.
   */
  metricKeyColumns?: readonly MeasurementFilterColumn[];
  isLoadingColumns?: boolean;
  hideColorPicker?: boolean;
  isVisible?: boolean;
  onToggleVisibility?: () => void;
  onShowOnly?: () => void;
  hideVisibility?: boolean;
  hideMultiSeriesActions?: boolean;
  titlePlaceholder?: string;
  uiStateOptions?: UseEditorUiStateOptions;
  hasChildren?: boolean;
  childrenExpanded?: boolean;
  onToggleChildren?: (e: React.MouseEvent) => void;
  regressionInfo?: {
    diff: number;
    pctChange: number;
    latestVal: number;
  };
}

export function ChartSeriesItem({
  series,
  onUpdate,
  onRemove,
  onDuplicate,
  onSplit,
  dataSpecId,
  globalFilters,
  widgetFilters,
  metricFilterColumns,
  metricKeyColumns = [],
  isLoadingColumns,
  hideColorPicker,
  isVisible = true,
  onToggleVisibility,
  onShowOnly,
  hideVisibility = false,
  hideMultiSeriesActions = false,
  titlePlaceholder,
  uiStateOptions,
  hasChildren = false,
  childrenExpanded = false,
  onToggleChildren,
  regressionInfo,
}: ChartSeriesItemProps) {
  const columnDisplayNameMap = useMemo(
    () => getColumnDisplayNameMap(metricFilterColumns),
    [metricFilterColumns],
  );

  const allowMetricKeyFilters = isPatternMatchType(
    getEffectiveMatchType(series.matchType),
  );
  const seriesFilterColumns = useMemo(
    () =>
      allowMetricKeyFilters
        ? [
            ...metricFilterColumns,
            ...metricKeyColumns.filter(
              (k) => !metricFilterColumns.some((c) => c.column === k.column),
            ),
          ]
        : metricFilterColumns,
    [allowMetricKeyFilters, metricFilterColumns, metricKeyColumns],
  );

  const trendInfo = useMemo(() => {
    if (!regressionInfo) return null;
    return getTrendInfo(regressionInfo.diff, series.metricField);
  }, [regressionInfo, series.metricField]);

  const iconColor = trendInfo
    ? trendInfo!.color === 'error.main'
      ? 'error'
      : 'success'
    : 'inherit';

  const tooltipTitle =
    'Shows the overall change from the first point (beginning of period) to the latest point of the period.';

  const [expanded, setExpanded] = useEditorUiState({
    initialValue: false,
    prefix: EditorUiKeyPrefix.CHART_SERIES,
    ...uiStateOptions,
  });
  const [displayName, setDisplayName] = useState(series.displayName);
  const [color, setColor] = useState(series.color);
  const [inputValue, setInputValue] = useState(series.metricField);
  const [debouncedQuery, setDebouncedQuery] = useState(inputValue);
  const [isFocused, setIsFocused] = useState(false);

  useEffect(() => {
    setInputValue(series.metricField ?? '');
  }, [series.metricField]);

  useEffect(() => {
    setDisplayName(series.displayName ?? '');
  }, [series.displayName]);

  useEffect(() => {
    setColor(series.color ?? '');
  }, [series.color]);

  const isShowingPlaceholder =
    (series.displayName ?? '') === '' &&
    (series.metricField ?? '') === '' &&
    (titlePlaceholder ?? '') !== '';

  useDebounce(
    () => {
      setDebouncedQuery(inputValue);
    },
    AUTOCOMPLETE_DEBOUNCE_DELAY_MS,
    [inputValue],
  );

  const dashboardId = useDashboardId();
  const parent = dashboardId
    ? `dashboardStates/${dashboardId}/dataSpecs/${dataSpecId}`
    : '';

  const nonStatFilters = useMemo(
    () =>
      series.filters?.filter((f) => f.column !== STATISTICAL_KEY_COLUMN) ?? [],
    [series.filters],
  );

  // Scope metric suggestions to the series' own filters (e.g. atp_test_name)
  // as well as the global and widget filters. Without them, F1 has to scan
  // every test's measurements and the query times out. The series'
  // statistical_key is excluded so that metrics with other statistics are
  // still suggested.
  const filterString = useMemo(() => {
    return buildFilterString([
      ...(globalFilters ?? []),
      ...(widgetFilters ?? []),
      ...nonStatFilters,
    ]);
  }, [globalFilters, widgetFilters, nonStatFilters]);

  const { data: suggestionData, isLoading: isLoadingSuggestions } =
    useSuggestMeasurementFilterValues(
      {
        parent,
        column: Column.METRIC_KEY,
        query: debouncedQuery,
        maxResultCount: MAX_SUGGEST_RESULTS,
        filter: filterString,
        skipCache: false,
      },
      {
        enabled: !!parent && debouncedQuery.length > 0 && isFocused,
        retry: false,
      },
    );

  const options = suggestionData?.suggestions?.map((s) => s.value) ?? [];

  const statKeyFilter = series.filters?.find(
    (f) => f.column === STATISTICAL_KEY_COLUMN,
  );
  const currentStatKeyValue =
    statKeyFilter?.textInput?.defaultValue?.values?.[0] ?? '';

  const [statInputValue, setStatInputValue] = useState(
    currentStatKeyValue === '' ? RAW_DATA_STAT_LABEL : currentStatKeyValue,
  );

  useEffect(() => {
    setStatInputValue(
      currentStatKeyValue === '' ? RAW_DATA_STAT_LABEL : currentStatKeyValue,
    );
  }, [currentStatKeyValue]);

  const effectiveMetricField = (
    series.metricField ||
    debouncedQuery ||
    ''
  ).trim();

  const statKeyFilterString = useMemo(() => {
    return buildFilterString([
      ...(globalFilters ?? []),
      ...(widgetFilters ?? []),
      ...(effectiveMetricField
        ? [
            PerfFilter.fromPartial({
              column: Column.METRIC_KEY,
              textInput: {
                defaultValue: {
                  values: [effectiveMetricField],
                  filterOperator:
                    MATCH_TYPE_TO_OPERATOR[
                      getEffectiveMatchType(series.matchType)
                    ] ?? PerfFilterDefault_FilterOperator.EQUAL,
                },
              },
            }),
          ]
        : []),
    ]);
  }, [globalFilters, widgetFilters, effectiveMetricField, series.matchType]);

  // Statistical keys are fetched with skipCache (the server-side cache is not
  // scoped by metric), which makes each request a slow, uncached F1 query.
  // Only fetch them once the user opens the Precomputed Statistic dropdown,
  // rather than for every mounted series (including collapsed ones) on load.
  const [statKeysRequested, setStatKeysRequested] = useState(false);

  const {
    data: statKeySuggestionData,
    isLoading: isLoadingStatKeysQuery,
    isFetching: isFetchingStatKeys,
  } = useSuggestMeasurementFilterValues(
    {
      parent,
      column: STATISTICAL_KEY_COLUMN,
      query: '',
      maxResultCount: 50,
      filter: statKeyFilterString,
      skipCache: true,
    },
    {
      enabled: !!parent && effectiveMetricField !== '' && statKeysRequested,
      retry: false,
      staleTime: UNCACHED_SUGGEST_STALE_TIME_MS,
    },
  );
  const isLoadingStatKeys =
    (isLoadingStatKeysQuery || isFetchingStatKeys) &&
    effectiveMetricField !== '';

  const statKeyOptions = useMemo(() => {
    const validNonEmptyOptions = new Set<string>();
    if (statKeySuggestionData) {
      const fromSuggestions =
        statKeySuggestionData.suggestions?.map((s) => s.value ?? '') ?? [];
      const fromValues =
        statKeySuggestionData.values?.map((v) => v ?? '') ?? [];
      const backendOptions =
        fromSuggestions.length > 0 ? fromSuggestions : fromValues;
      for (const opt of backendOptions) {
        if (opt && typeof opt === 'string' && opt.trim() !== '') {
          validNonEmptyOptions.add(opt.trim());
        }
      }
    }
    if (currentStatKeyValue && currentStatKeyValue.trim() !== '') {
      validNonEmptyOptions.add(currentStatKeyValue.trim());
    }
    const sortedNonEmpties = Array.from(validNonEmptyOptions).sort();
    return ['', ...sortedNonEmpties];
  }, [statKeySuggestionData, currentStatKeyValue]);

  const handleBlurDisplayName = () => {
    if (displayName !== series.displayName) {
      onUpdate({ ...series, displayName });
    }
  };

  const handleBlurColor = () => {
    if (color !== series.color) {
      onUpdate({ ...series, color });
    }
  };

  const handleStatisticalKeyChange = (newValue: string) => {
    const otherFilters =
      series.filters?.filter((f) => f.column !== STATISTICAL_KEY_COLUMN) ?? [];
    const updatedFilter = PerfFilter.fromPartial({
      id: statKeyFilter?.id ?? crypto.randomUUID(),
      column: STATISTICAL_KEY_COLUMN,
      textInput: {
        defaultValue: {
          values: [newValue],
          filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
        },
      },
    });
    onUpdate({
      ...series,
      filters: [...otherFilters, updatedFilter],
    });
  };

  const handleMetricFieldChange = (newValue: string) => {
    if (newValue === series.metricField && statKeyFilter) {
      return;
    }

    setInputValue(newValue);
    const isDefaultOrEmpty =
      (series.displayName ?? '') === '' ||
      series.displayName.startsWith('series-');
    const newDisplayName = isDefaultOrEmpty
      ? newValue !== ''
        ? newValue
        : series.displayName
      : series.displayName;
    setDisplayName(newDisplayName);

    const otherFilters =
      series.filters?.filter((f) => f.column !== STATISTICAL_KEY_COLUMN) ?? [];
    let updatedFilters: PerfFilter[];
    if (newValue === '') {
      updatedFilters = otherFilters;
    } else {
      updatedFilters = [
        ...otherFilters,
        PerfFilter.fromPartial({
          id: statKeyFilter?.id ?? crypto.randomUUID(),
          column: STATISTICAL_KEY_COLUMN,
          textInput: {
            defaultValue: {
              values: [''],
              filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
            },
          },
        }),
      ];
    }

    onUpdate({
      ...series,
      metricField: newValue,
      displayName: newDisplayName,
      filters: updatedFilters,
    });
  };

  const handleUpdateFilters = (updatedFilters: PerfFilter[]) => {
    const currentStatFilter = series.filters?.find(
      (f) => f.column === STATISTICAL_KEY_COLUMN,
    );
    const newFilters = currentStatFilter
      ? [
          ...updatedFilters.filter((f) => f.column !== STATISTICAL_KEY_COLUMN),
          currentStatFilter,
        ]
      : updatedFilters;
    onUpdate({ ...series, filters: newFilters });
  };

  return (
    <Accordion
      expanded={expanded}
      onChange={() => setExpanded(!expanded)}
      disableGutters
      sx={{
        boxShadow: 'none',
        borderBottom: '1px solid',
        borderColor: 'divider',
        '&:before': { display: 'none' },
        '&.Mui-expanded': { m: 0 },
        '& .MuiAccordionSummary-root': { px: 2 },
        '& .MuiAccordionSummary-root:hover': { bgcolor: 'action.hover' },
        '& .MuiAccordionDetails-root': {
          px: 2,
          pb: 1,
          bgcolor: (theme) =>
            alpha(theme.palette.action.hover, BackgroundAlpha.HIGH),
        },
      }}
    >
      <AccordionSummary
        component="div"
        expandIcon={null}
        aria-controls={`series-${series.id || series.displayName}-content`}
        id={`series-${series.id || series.displayName}-header`}
        sx={{
          py: 0,
          minHeight: (theme) => theme.spacing(5),
          '&.Mui-expanded': {
            minHeight: (theme) => theme.spacing(5),
          },
          '& .MuiAccordionSummary-content': {
            alignItems: 'center',
            gap: 0.5,
            width: '100%',
            margin: '4px 0',
          },
          '&.Mui-expanded .MuiAccordionSummary-content': {
            margin: '4px 0',
          },
          '&:hover .only-button': {
            opacity: 1,
            visibility: 'visible',
          },
        }}
      >
        {hasChildren && (
          <IconButton
            onClick={(e) => {
              e.stopPropagation();
              onToggleChildren?.(e);
            }}
            size="small"
            sx={{ p: 0, mr: 0.5 }}
            aria-label="Toggle child series"
          >
            {childrenExpanded ? (
              <IndeterminateCheckBoxIcon fontSize="small" />
            ) : (
              <AddBoxIcon fontSize="small" />
            )}
          </IconButton>
        )}
        {!isShowingPlaceholder && (
          <ChevronRightIcon
            fontSize="small"
            sx={{
              transform: expanded ? 'rotate(90deg)' : 'rotate(0deg)',
              transition: 'transform 0.2s',
              cursor: 'pointer',
            }}
          />
        )}
        {isShowingPlaceholder && <AddIcon fontSize="small" color="primary" />}
        {!hideColorPicker && (
          <Box
            data-testid="series-color-circle"
            sx={{
              width: 16,
              height: 16,
              bgcolor: getSafeCssColor(series.color) ?? getSafeCssColor(color),
              borderRadius: '50%',
              border: '1px solid',
              borderColor: 'divider',
            }}
          />
        )}
        <Typography
          variant="body2"
          sx={{
            fontWeight: (theme) => theme.typography.fontWeightBold,
            color:
              !series.displayName && !series.metricField && titlePlaceholder
                ? 'primary.main'
                : 'inherit',
          }}
        >
          {series.displayName ||
            series.metricField ||
            titlePlaceholder ||
            'Untitled Series'}
        </Typography>
        {!expanded &&
          (series.filters?.filter((f) => f.column !== STATISTICAL_KEY_COLUMN)
            ?.length ?? 0) > 0 && (
            <Box sx={{ display: 'flex', flexWrap: 'wrap', gap: 0.5, ml: 1 }}>
              {series.filters
                ?.filter((f) => f.column !== STATISTICAL_KEY_COLUMN)
                .map((filter) => {
                  const label = getFilterLabel(
                    filter,
                    OPERATOR_DISPLAY_NAMES,
                    columnDisplayNameMap,
                  );
                  return <Chip key={filter.id} label={label} size="small" />;
                })}
            </Box>
          )}
        <Box
          sx={{ display: 'flex', gap: 0.5, ml: 'auto', alignItems: 'center' }}
        >
          {regressionInfo && trendInfo && (
            <Tooltip title={tooltipTitle} arrow>
              <Box
                sx={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 0.5,
                  mr: 1,
                  px: 0.8,
                  py: 0.15,
                  borderRadius: 10,
                  bgcolor: (theme) =>
                    trendInfo!.color === 'error.main'
                      ? alpha(theme.palette.error.main, 0.08)
                      : trendInfo!.color === 'success.main'
                        ? alpha(theme.palette.success.main, 0.08)
                        : 'action.hover',
                  border: '1px solid',
                  borderColor:
                    trendInfo!.color === 'error.main'
                      ? 'error.light'
                      : trendInfo!.color === 'success.main'
                        ? 'success.light'
                        : 'divider',
                  cursor: 'help',
                }}
              >
                {trendInfo.trend === 'up' && (
                  <TrendingUpIcon color={iconColor} fontSize="small" />
                )}
                {trendInfo.trend === 'down' && (
                  <TrendingDownIcon color={iconColor} fontSize="small" />
                )}
                {trendInfo.trend === 'flat' && (
                  <TrendingFlatIcon color="action" fontSize="small" />
                )}
                <Typography
                  variant="caption"
                  sx={{
                    fontWeight: 'bold',
                    color: trendInfo!.color,
                    display: 'flex',
                    alignItems: 'center',
                    gap: 0.25,
                    lineHeight: 1.2,
                  }}
                >
                  {formatChange(regressionInfo.diff, regressionInfo.pctChange)}
                </Typography>
              </Box>
            </Tooltip>
          )}
          {!hideVisibility && (
            <Typography
              className="only-button"
              variant="caption"
              component="span"
              onClick={(e) => {
                e.stopPropagation();
                onShowOnly?.();
              }}
              sx={{
                color: 'primary.main',
                cursor: 'pointer',
                fontWeight: 'bold',
                opacity: 0,
                visibility: 'hidden',
                transition: 'opacity 0.2s, visibility 0.2s',
                '&:hover': {
                  textDecoration: 'underline',
                },
                ml: 0.5,
                mr: 0.5,
              }}
            >
              Only
            </Typography>
          )}
          {!hideVisibility && (
            <Tooltip title={COMMON_MESSAGES.TOGGLE_VISIBILITY}>
              <IconButton
                onClick={(e) => {
                  e.stopPropagation();
                  onToggleVisibility?.();
                }}
                aria-label="Toggle series visibility"
                size="small"
                sx={{ p: 0.25 }}
              >
                {isVisible ? (
                  <VisibilityIcon fontSize="small" />
                ) : (
                  <VisibilityOffIcon fontSize="small" />
                )}
              </IconButton>
            </Tooltip>
          )}
          {!hideVisibility && !hideMultiSeriesActions && (
            <Divider
              orientation="vertical"
              flexItem
              sx={{ height: 16, alignSelf: 'center' }}
            />
          )}
          {!hideMultiSeriesActions && onSplit && (
            <Tooltip title="Split Series">
              <IconButton
                onClick={(e) => {
                  e.stopPropagation();
                  onSplit?.();
                }}
                aria-label="Split Series"
                size="small"
                sx={{ p: 0.25 }}
              >
                <SplitIcon fontSize="small" />
              </IconButton>
            </Tooltip>
          )}
          {!hideMultiSeriesActions && onDuplicate && (
            <Tooltip title={COMMON_MESSAGES.DUPLICATE}>
              <IconButton
                onClick={(e) => {
                  e.stopPropagation();
                  onDuplicate?.();
                }}
                aria-label={COMMON_MESSAGES.DUPLICATE}
                size="small"
                sx={{ p: 0.25 }}
              >
                <LibraryAddIcon fontSize="small" />
              </IconButton>
            </Tooltip>
          )}
          {!hideMultiSeriesActions && (
            <Tooltip title={COMMON_MESSAGES.REMOVE_SERIES}>
              <IconButton
                onClick={(e) => {
                  e.stopPropagation();
                  onRemove();
                }}
                aria-label="Remove series"
                size="small"
                sx={{ p: 0.25, color: 'text.secondary' }}
              >
                <DeleteIcon fontSize="small" />
              </IconButton>
            </Tooltip>
          )}
        </Box>
      </AccordionSummary>
      <AccordionDetails>
        <Box sx={{ display: 'flex', flexDirection: 'column', gap: 1.5 }}>
          <Box
            sx={{
              display: 'grid',
              gridTemplateColumns: hideColorPicker
                ? '1fr'
                : (theme) => `${theme.spacing(8)} 1fr`,
              gap: 1.5,
              alignItems: 'flex-start',
            }}
          >
            {!hideColorPicker && (
              <Box>
                <Box
                  sx={{
                    display: 'flex',
                    alignItems: 'center',
                    gap: 0.5,
                    mb: 0.5,
                  }}
                >
                  <PaletteIcon sx={COMPACT_ICON_SX} />
                  <Typography
                    variant="caption"
                    sx={{
                      color: 'text.secondary',
                      fontWeight: (theme) => theme.typography.fontWeightBold,
                      textTransform: 'uppercase',
                    }}
                  >
                    {COMMON_MESSAGES.COLOR}
                  </Typography>
                </Box>
                <TextField
                  value={color}
                  onChange={(e) => setColor(e.target.value)}
                  onBlur={handleBlurColor}
                  size="small"
                  sx={{
                    width: (theme) => theme.spacing(6),
                    height: (theme) => theme.spacing(4),
                    '& .MuiOutlinedInput-notchedOutline': { border: 'none' },
                    '& .MuiInputBase-root': {
                      height: (theme) => theme.spacing(4),
                      width: (theme) => theme.spacing(6),
                      p: 0,
                    },
                    '& .MuiInputBase-input': {
                      p: 0,
                      width: '100%',
                      height: '100%',
                      cursor: 'pointer',
                      border: 'none',
                    },
                  }}
                  inputProps={{
                    'aria-label': 'Color',
                    type: 'color',
                  }}
                />
              </Box>
            )}
            <Box>
              <Box
                sx={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 0.5,
                  mb: 0.5,
                }}
              >
                <EditIcon sx={COMPACT_ICON_SX} />
                <Typography
                  variant="caption"
                  sx={{
                    color: 'text.secondary',
                    fontWeight: (theme) => theme.typography.fontWeightBold,
                    textTransform: 'uppercase',
                  }}
                >
                  {COMMON_MESSAGES.DISPLAY_NAME}
                </Typography>
              </Box>
              <TextField
                value={displayName}
                onChange={(e) => setDisplayName(e.target.value)}
                onBlur={handleBlurDisplayName}
                size="small"
                fullWidth
                inputProps={{
                  'aria-label': 'Display Name',
                }}
                sx={COMPACT_TEXTFIELD_SX}
              />
            </Box>
          </Box>

          <Box
            sx={{
              display: 'grid',
              gridTemplateColumns: '1fr 140px',
              gap: 1.5,
              alignItems: 'flex-start',
            }}
          >
            <Box>
              <Box
                sx={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 0.5,
                  mb: 0.5,
                }}
              >
                <BarChartIcon sx={COMPACT_ICON_SX} />
                <Typography
                  variant="caption"
                  sx={{
                    color: 'text.secondary',
                    fontWeight: (theme) => theme.typography.fontWeightBold,
                    textTransform: 'uppercase',
                  }}
                >
                  {COMMON_MESSAGES.METRIC_FIELD}
                </Typography>
              </Box>
              <Autocomplete
                freeSolo
                size="small"
                options={options}
                filterOptions={(x) => x}
                value={series.metricField ?? null}
                inputValue={inputValue}
                onInputChange={(_event, newInputValue) => {
                  setInputValue(newInputValue);
                }}
                onChange={(_event, newValue, reason) => {
                  if (reason === 'selectOption' || reason === 'createOption') {
                    if (typeof newValue === 'string') {
                      handleMetricFieldChange(newValue);
                    }
                  }
                }}
                onFocus={() => setIsFocused(true)}
                onBlur={() => {
                  setIsFocused(false);
                  if (inputValue !== series.metricField) {
                    handleMetricFieldChange(inputValue);
                  }
                }}
                loading={isLoadingSuggestions && isFocused}
                renderInput={(params) => (
                  <TextField
                    {...params}
                    placeholder="e.g., MemAvailable_CacheProcDirty_bytes"
                    inputProps={{
                      ...params.inputProps,
                      'aria-label': 'Metric Field',
                    }}
                    sx={COMPACT_TEXTFIELD_SX}
                  />
                )}
              />
            </Box>
            <Box>
              <Box
                sx={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 0.5,
                  mb: 0.5,
                }}
              >
                <Typography
                  variant="caption"
                  sx={{
                    color: 'text.secondary',
                    fontWeight: (theme) => theme.typography.fontWeightBold,
                    textTransform: 'uppercase',
                  }}
                >
                  Match Type
                </Typography>
              </Box>
              <Select
                size="small"
                fullWidth
                value={getEffectiveMatchType(series.matchType)}
                onChange={(e) => {
                  const matchType = perfChartSeries_MatchTypeFromJSON(
                    e.target.value,
                  );
                  onUpdate({ ...series, matchType });
                }}
                inputProps={{
                  'aria-label': 'Match Type',
                }}
                sx={COMPACT_SELECT_SX}
              >
                <MenuItem value={PerfChartSeries_MatchType.EXACT}>
                  Exact
                </MenuItem>
                <MenuItem value={PerfChartSeries_MatchType.REGEX}>
                  RegEx
                </MenuItem>
                <MenuItem value={PerfChartSeries_MatchType.WILDCARD}>
                  Wildcard
                </MenuItem>
              </Select>
            </Box>
          </Box>

          {/* Statistical Key (Mandatory when metric is selected) */}
          <Box
            sx={{
              display: 'grid',
              gridTemplateColumns: '1fr',
              gap: 1.5,
              alignItems: 'flex-start',
            }}
          >
            <Box>
              <Box
                sx={{
                  display: 'flex',
                  alignItems: 'center',
                  gap: 0.5,
                  mb: 0.5,
                }}
              >
                <FunctionsIcon
                  sx={{
                    ...COMPACT_ICON_SX,
                    color: effectiveMetricField ? 'inherit' : 'text.disabled',
                  }}
                />
                <Typography
                  variant="caption"
                  sx={{
                    color: effectiveMetricField
                      ? 'text.secondary'
                      : 'text.disabled',
                    fontWeight: (theme) => theme.typography.fontWeightBold,
                    textTransform: 'uppercase',
                  }}
                >
                  Precomputed Statistic
                </Typography>
                {isLoadingStatKeys && (
                  <Box
                    sx={{
                      display: 'flex',
                      alignItems: 'center',
                      gap: 0.5,
                      ml: 1,
                    }}
                  >
                    <CircularProgress size={12} color="primary" />
                    <Typography
                      variant="caption"
                      sx={{
                        color: 'primary.main',
                        fontWeight: (theme) =>
                          theme.typography.fontWeightMedium,
                        fontSize: '0.7rem',
                      }}
                    >
                      Searching statistics...
                    </Typography>
                  </Box>
                )}
                {!effectiveMetricField && (
                  <Typography
                    variant="caption"
                    sx={{
                      color: 'warning.main',
                      fontWeight: (theme) => theme.typography.fontWeightMedium,
                      ml: 0.5,
                    }}
                  >
                    (Select a metric field first)
                  </Typography>
                )}
              </Box>
              <Tooltip
                title={
                  !effectiveMetricField
                    ? 'Please enter or select a Metric Field above before choosing a Precomputed Statistic.'
                    : ''
                }
                arrow
                placement="top-start"
              >
                <div>
                  <Autocomplete
                    freeSolo
                    size="small"
                    fullWidth
                    openOnFocus
                    selectOnFocus
                    disabled={!effectiveMetricField}
                    loading={isLoadingStatKeys}
                    loadingText="Searching available statistics in CBDW..."
                    noOptionsText={
                      isLoadingStatKeys
                        ? 'Searching available statistics in CBDW...'
                        : 'No statistics found'
                    }
                    options={statKeyOptions}
                    inputValue={statInputValue}
                    onOpen={() => setStatKeysRequested(true)}
                    onInputChange={(_event, newInputValue, reason) => {
                      if (reason === 'reset') {
                        setStatInputValue(
                          currentStatKeyValue === ''
                            ? RAW_DATA_STAT_LABEL
                            : currentStatKeyValue,
                        );
                      } else {
                        setStatInputValue(newInputValue);
                      }
                    }}
                    onBlur={() => {
                      const trimmed = statInputValue.trim();
                      if (
                        trimmed === RAW_DATA_STAT_LABEL ||
                        trimmed.toLowerCase() ===
                          RAW_DATA_STAT_LABEL.toLowerCase() ||
                        trimmed.toLowerCase() === 'none' ||
                        trimmed === ''
                      ) {
                        if (currentStatKeyValue !== '') {
                          handleStatisticalKeyChange('');
                        }
                      } else if (trimmed !== currentStatKeyValue) {
                        handleStatisticalKeyChange(trimmed);
                      }
                    }}
                    getOptionLabel={(opt) =>
                      typeof opt === 'string' && opt === ''
                        ? RAW_DATA_STAT_LABEL
                        : typeof opt === 'string'
                          ? opt
                          : ''
                    }
                    isOptionEqualToValue={(option, val) => option === val}
                    filterOptions={(options, { inputValue }) => {
                      const trimmed = (inputValue ?? '').trim().toLowerCase();
                      const currentLabelTrimmed = (
                        currentStatKeyValue === ''
                          ? RAW_DATA_STAT_LABEL
                          : currentStatKeyValue
                      )
                        .trim()
                        .toLowerCase();
                      const rawDataLabelTrimmed =
                        RAW_DATA_STAT_LABEL.trim().toLowerCase();
                      const currentStatKeyTrimmed = currentStatKeyValue
                        .trim()
                        .toLowerCase();

                      if (
                        !trimmed ||
                        trimmed === currentLabelTrimmed ||
                        trimmed === rawDataLabelTrimmed ||
                        trimmed === currentStatKeyTrimmed
                      ) {
                        return options;
                      }

                      return options.filter((opt) => {
                        const label = (
                          opt === '' ? RAW_DATA_STAT_LABEL : opt
                        ).toLowerCase();
                        return (
                          label.includes(trimmed) ||
                          opt.toLowerCase().includes(trimmed)
                        );
                      });
                    }}
                    value={currentStatKeyValue}
                    onChange={(_event, newValue, reason) => {
                      if (reason === 'clear' || !newValue) {
                        handleStatisticalKeyChange('');
                        return;
                      }
                      if (typeof newValue === 'string') {
                        const trimmed = newValue.trim();
                        if (
                          trimmed === RAW_DATA_STAT_LABEL ||
                          trimmed.toLowerCase() ===
                            RAW_DATA_STAT_LABEL.toLowerCase() ||
                          trimmed.toLowerCase() === 'none' ||
                          trimmed === ''
                        ) {
                          handleStatisticalKeyChange('');
                        } else {
                          handleStatisticalKeyChange(trimmed);
                        }
                      }
                    }}
                    renderInput={(params) => (
                      <TextField
                        {...params}
                        placeholder={
                          !effectiveMetricField
                            ? 'Disabled — select a metric field above first'
                            : isLoadingStatKeys
                              ? 'Loading statistics...'
                              : `${RAW_DATA_STAT_LABEL} or select statistic`
                        }
                        helperText={
                          !effectiveMetricField
                            ? 'Select a Metric Field above to configure precomputed statistics or raw data.'
                            : undefined
                        }
                        FormHelperTextProps={{
                          sx: {
                            mx: 0,
                            mt: 0.5,
                            fontSize: '0.75rem',
                            color: 'text.secondary',
                          },
                        }}
                        InputProps={{
                          ...params.InputProps,
                          endAdornment: (
                            <>
                              {isLoadingStatKeys ? (
                                <CircularProgress
                                  color="inherit"
                                  size={16}
                                  sx={{ mr: 1 }}
                                />
                              ) : null}
                              {params.InputProps.endAdornment}
                            </>
                          ),
                        }}
                        inputProps={{
                          ...params.inputProps,
                          'aria-label': 'Precomputed Statistic',
                        }}
                        sx={COMPACT_TEXTFIELD_SX}
                      />
                    )}
                  />
                </div>
              </Tooltip>
            </Box>
          </Box>

          <FilterEditor
            title="SERIES FILTERS"
            titleIcon={<FunnelIcon sx={COMPACT_ICON_SX} />}
            titleTooltip={COMMON_MESSAGES.SUGGESTIONS_CACHE_WARNING}
            filters={nonStatFilters}
            onUpdateFilters={handleUpdateFilters}
            dataSpecId={dataSpecId}
            availableColumns={seriesFilterColumns}
            allowMetricKeyColumns={allowMetricKeyFilters}
            isLoadingColumns={isLoadingColumns}
            disableAccordion={true}
            globalFilters={globalFilters}
          />
        </Box>
      </AccordionDetails>
    </Accordion>
  );
}
