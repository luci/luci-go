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
  AutoAwesome as AutoAwesomeIcon,
  Edit as EditIcon,
  InfoOutlined as InfoOutlinedIcon,
  Share as ShareIcon,
  Star as StarIcon,
  StarBorder as StarBorderIcon,
} from '@mui/icons-material';
import {
  Alert,
  Box,
  Button,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  FormControl,
  FormControlLabel,
  FormLabel,
  IconButton,
  MenuItem,
  Popover,
  Radio,
  RadioGroup,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material';
import { useQueryClient } from '@tanstack/react-query';
import { deepEqual } from 'fast-equals';
import {
  Fragment,
  ReactNode,
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';
import {
  BlockerFunction,
  Location,
  useBlocker,
  useNavigate,
} from 'react-router';

import { RecoverableErrorBoundary } from '@/common/components/error_handling';
import {
  AddWidgetModal,
  BreakdownTableWidget,
  ChartWidget,
  DashboardDialog,
  DashboardTimeRangeSelector,
  DeleteDashboardDialog,
  FilterEditor,
  GlobalSplitsEditor,
  MarkdownWidget,
  PeriodComparisonWidget,
  ShareDashboardDialog,
  SummarizeDialog,
  WidgetContainer,
  useTopBarConfig,
} from '@/crystal_ball/components';
import {
  COMMON_MESSAGES,
  DATA_SPEC_ID,
  GLOBAL_TIME_RANGE_COLUMN,
  GLOBAL_TIME_RANGE_FILTER_ID,
  MAX_PAGE_SIZE,
  STATISTICAL_KEY_COLUMN,
  WidgetType,
} from '@/crystal_ball/constants';
import { DashboardIdContext } from '@/crystal_ball/context';
import { EditorUiKeyPrefix, useToast } from '@/crystal_ball/hooks';
import {
  getDashboardStateQueryKey,
  useCreateDashboardState,
  useDeleteDashboardState,
  useGetDashboardState,
  useStarDashboardState,
  useSummarizeDashboardState,
  useSummarizeDashboardWidget,
  useUnstarDashboardState,
  useUpdateDashboardState,
} from '@/crystal_ball/hooks/use_dashboard_state_api';
import { useListMeasurementFilterColumns } from '@/crystal_ball/hooks/use_measurement_filter_api';
import { AddToCollectionDialog } from '@/crystal_ball/pages/dashboard_page/add_to_collection_dialog';
import { CRYSTAL_BALL_ROUTES } from '@/crystal_ball/routes';
import { AI_BUTTON_STYLE } from '@/crystal_ball/styles';
import {
  extractIdFromName,
  formatApiError,
  getFilterableColumns,
  isStringArray,
  retryUnlessNotFoundOrForbidden,
  sanitizeChartWidget,
} from '@/crystal_ball/utils';
import {
  BreakdownTableConfig_BreakdownAggregation,
  CreateDashboardStateRequest,
  DashboardState,
  DeleteDashboardStateRequest,
  MeasurementFilterColumn,
  MeasurementFilterColumn_FilterScope,
  PerfChartSeries_PerfAggregationFunction,
  PerfChartWidget,
  PerfChartWidget_ChartType,
  perfChartWidget_ChartTypeFromJSON,
  PerfDataSpec,
  PerfFilter,
  PerfFilterDefault_FilterOperator,
  PerfWidget,
  PerfXAxisConfig,
  PerfXAxisConfig_Granularity,
  UpdateDashboardStateRequest,
  PerfSeriesSplit,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

/**
 * Component to display and edit the dashboard title and description in the TopBar.
 */
function DashboardTitleBar({
  dashboardState,
  onApply,
  onSummarize,
}: {
  dashboardState: DashboardState;
  onApply: (state: DashboardState) => void;
  onSummarize?: () => void;
}) {
  const [isEditing, setIsEditing] = useState(false);
  const [anchorEl, setAnchorEl] = useState<HTMLButtonElement | null>(null);

  const { mutateAsync: starDashboard } = useStarDashboardState();
  const { mutateAsync: unstarDashboard } = useUnstarDashboardState();
  const { showSuccessToast, showErrorToast } = useToast();
  const queryClient = useQueryClient();

  const handleStarClick = async () => {
    if (!dashboardState.name) return;
    try {
      if (dashboardState.starred) {
        await unstarDashboard({ name: dashboardState.name });
        showSuccessToast('Dashboard unstarred');
      } else {
        await starDashboard({ name: dashboardState.name });
        showSuccessToast('Dashboard starred');
      }
      queryClient.invalidateQueries({
        queryKey: getDashboardStateQueryKey(dashboardState.name),
      });
    } catch (e) {
      showErrorToast(
        e,
        `Failed to ${dashboardState.starred ? 'unstar' : 'star'} dashboard`,
      );
    }
  };

  const handleInfoClick = (event: React.MouseEvent<HTMLButtonElement>) => {
    setAnchorEl(event.currentTarget);
  };
  const handleInfoClose = () => {
    setAnchorEl(null);
  };
  const openInfo = Boolean(anchorEl);

  return (
    <>
      <Box
        sx={{
          display: 'flex',
          alignItems: 'center',
          gap: 1,
          '& .edit-icon-btn': {
            opacity: 0.3,
            transition: 'opacity 0.2s',
          },
          '&:hover .edit-icon-btn, &:focus-within .edit-icon-btn': {
            opacity: 1,
          },
          '& .edit-icon-btn:focus-visible': {
            opacity: 1,
            outline: '2px solid',
            outlineOffset: '2px',
          },
        }}
      >
        <Tooltip
          title={dashboardState.starred ? 'Unstar dashboard' : 'Star dashboard'}
        >
          <IconButton
            size="small"
            onClick={handleStarClick}
            aria-label={
              dashboardState.starred ? 'Unstar dashboard' : 'Star dashboard'
            }
            sx={{
              color: dashboardState.starred ? 'warning.main' : 'action.active',
            }}
          >
            {dashboardState.starred ? (
              <StarIcon fontSize="small" />
            ) : (
              <StarBorderIcon fontSize="small" />
            )}
          </IconButton>
        </Tooltip>
        {onSummarize && (
          <Tooltip title="Summarize Dashboard with AI">
            <IconButton
              size="small"
              onClick={onSummarize}
              aria-label="Summarize Dashboard with AI"
              sx={AI_BUTTON_STYLE}
            >
              <AutoAwesomeIcon fontSize="small" />
            </IconButton>
          </Tooltip>
        )}
        <Typography variant="h6">{dashboardState.displayName}</Typography>
        {dashboardState.description && (
          <>
            <Tooltip title={COMMON_MESSAGES.VIEW_DASHBOARD_DESCRIPTION}>
              <IconButton
                size="small"
                onClick={handleInfoClick}
                aria-label="View dashboard description"
              >
                <InfoOutlinedIcon fontSize="small" />
              </IconButton>
            </Tooltip>
            <Popover
              open={openInfo}
              anchorEl={anchorEl}
              onClose={handleInfoClose}
              anchorOrigin={{ vertical: 'bottom', horizontal: 'center' }}
              transformOrigin={{ vertical: 'top', horizontal: 'center' }}
            >
              <Box sx={{ p: 2, maxWidth: 400 }}>
                <Typography variant="body2">
                  {dashboardState.description}
                </Typography>
              </Box>
            </Popover>
          </>
        )}
        <Tooltip title={COMMON_MESSAGES.EDIT_DASHBOARD_TITLE_AND_DESCRIPTION}>
          <IconButton
            size="small"
            onClick={() => setIsEditing(true)}
            className="edit-icon-btn"
            aria-label="Edit dashboard title and description"
          >
            <EditIcon fontSize="small" />
          </IconButton>
        </Tooltip>
      </Box>
      <DashboardDialog
        open={isEditing}
        onClose={() => setIsEditing(false)}
        initialData={dashboardState}
        onSubmit={async (data) => {
          onApply({
            ...dashboardState,
            ...data,
          });
          setIsEditing(false);
        }}
        submitText="Apply"
      />
    </>
  );
}

function getSafeChartType(chartType: unknown): PerfChartWidget_ChartType {
  if (
    (typeof chartType === 'string' || typeof chartType === 'number') &&
    chartType in PerfChartWidget_ChartType
  ) {
    return perfChartWidget_ChartTypeFromJSON(chartType);
  }
  return PerfChartWidget_ChartType.CHART_TYPE_UNSPECIFIED;
}

function getWidgetType(widget: PerfWidget): WidgetType {
  if (widget.markdown) return WidgetType.MARKDOWN;
  if (widget.chart) {
    const chartType = getSafeChartType(widget.chart.chartType);
    switch (chartType) {
      case PerfChartWidget_ChartType.BREAKDOWN_TABLE:
        return WidgetType.CHART_BREAKDOWN_TABLE;
      case PerfChartWidget_ChartType.INVOCATION_DISTRIBUTION:
        return WidgetType.CHART_INVOCATION_DISTRIBUTION;
      case PerfChartWidget_ChartType.PERIOD_COMPARISON:
        return WidgetType.CHART_PERIOD_COMPARISON;
      default:
        return WidgetType.CHART_MULTI_METRIC;
    }
  }
  throw new Error(`Unknown widget type: ${JSON.stringify(widget)}`);
}

interface WidgetContextProps {
  globalFilters: readonly PerfFilter[];
  globalSeriesSplits: readonly PerfSeriesSplit[];
  filterColumns: readonly MeasurementFilterColumn[];
  isLoadingFilterColumns: boolean;
  dataSpecs: { [key: string]: PerfDataSpec } | undefined;
  dashboardId: string;
}

const renderChartWidget = (
  Component: React.ComponentType<{
    widget: PerfChartWidget;
    dashboardName: string;
    widgetId: string;
    globalFilters?: readonly PerfFilter[];
    globalSeriesSplits?: readonly PerfSeriesSplit[];
    filterColumns: readonly MeasurementFilterColumn[];
    isLoadingFilterColumns?: boolean;
    dataSpecs?: { [key: string]: PerfDataSpec };
    onUpdate: (updatedWidget: PerfChartWidget) => void;
  }>,
  widget: PerfWidget,
  context: WidgetContextProps,
  onUpdate: (updatedWidget: PerfWidget) => void,
) => (
  <Component
    widget={widget.chart!}
    dashboardName={`dashboardStates/${context.dashboardId}`}
    widgetId={widget.id}
    globalFilters={context.globalFilters}
    globalSeriesSplits={context.globalSeriesSplits}
    filterColumns={context.filterColumns}
    isLoadingFilterColumns={context.isLoadingFilterColumns}
    dataSpecs={context.dataSpecs}
    onUpdate={(updatedChart: PerfChartWidget) =>
      onUpdate({ ...widget, chart: updatedChart })
    }
  />
);

const WIDGET_RENDERERS: Record<
  WidgetType,
  (
    widget: PerfWidget,
    context: WidgetContextProps,
    onUpdate: (updatedWidget: PerfWidget) => void,
  ) => React.ReactNode
> = {
  [WidgetType.MARKDOWN]: (widget, _context, onUpdate) => (
    <MarkdownWidget widget={widget} onUpdate={onUpdate} />
  ),
  [WidgetType.CHART_BREAKDOWN_TABLE]: (widget, context, onUpdate) =>
    renderChartWidget(BreakdownTableWidget, widget, context, onUpdate),
  [WidgetType.CHART_MULTI_METRIC]: (widget, context, onUpdate) =>
    renderChartWidget(ChartWidget, widget, context, onUpdate),
  [WidgetType.CHART_REGRESSION_METRIC]: () => null,
  [WidgetType.CHART_INVOCATION_DISTRIBUTION]: (widget, context, onUpdate) =>
    renderChartWidget(ChartWidget, widget, context, onUpdate),
  [WidgetType.CHART_PERIOD_COMPARISON]: (widget, context, onUpdate) =>
    renderChartWidget(PeriodComparisonWidget, widget, context, onUpdate),
};

const WIDGET_CREATORS: Record<WidgetType, () => Partial<PerfWidget>> = {
  [WidgetType.MARKDOWN]: () => ({
    displayName: 'New Markdown Widget',
    markdown: { content: 'This is a new markdown widget.' },
  }),
  [WidgetType.CHART_MULTI_METRIC]: () => ({
    displayName: 'New Chart Widget',
    chart: {
      dataSpecId: DATA_SPEC_ID,
      displayName: 'New Chart Widget',
      chartType: PerfChartWidget_ChartType.MULTI_METRIC_CHART,
      effectiveChartType: PerfChartWidget_ChartType.MULTI_METRIC_CHART,
      series: [],
      filters: [],
      xAxis: PerfXAxisConfig.fromPartial({
        column: GLOBAL_TIME_RANGE_COLUMN,
        granularity: PerfXAxisConfig_Granularity.PER_VALUE,
      }),
      leftYAxis: undefined,
      rightYAxis: undefined,
      seriesSplit: undefined,
      invocationDistributionConfig: undefined,
    },
  }),
  [WidgetType.CHART_BREAKDOWN_TABLE]: () => ({
    displayName: 'New Breakdown Table',
    chart: {
      dataSpecId: DATA_SPEC_ID,
      displayName: 'New Breakdown Table',
      chartType: PerfChartWidget_ChartType.BREAKDOWN_TABLE,
      effectiveChartType: PerfChartWidget_ChartType.BREAKDOWN_TABLE,
      series: [],
      filters: [],
      xAxis: undefined,
      leftYAxis: undefined,
      rightYAxis: undefined,
      seriesSplit: undefined,
      invocationDistributionConfig: undefined,
      breakdownTableWidgetChartConfig: {
        aggregations: [
          BreakdownTableConfig_BreakdownAggregation.COUNT,
          BreakdownTableConfig_BreakdownAggregation.MIN,
          BreakdownTableConfig_BreakdownAggregation.MAX,
        ],
        defaultDimension: '',
      },
    },
  }),
  [WidgetType.CHART_REGRESSION_METRIC]: () => ({}),
  [WidgetType.CHART_INVOCATION_DISTRIBUTION]: () => ({
    displayName: 'New Distribution Widget',
    chart: {
      dataSpecId: DATA_SPEC_ID,
      displayName: 'New Distribution Widget',
      chartType: PerfChartWidget_ChartType.INVOCATION_DISTRIBUTION,
      effectiveChartType: PerfChartWidget_ChartType.INVOCATION_DISTRIBUTION,
      series: [],
      filters: [],
      xAxis: PerfXAxisConfig.fromPartial({
        column: GLOBAL_TIME_RANGE_COLUMN,
        granularity: PerfXAxisConfig_Granularity.PER_VALUE,
      }),
      leftYAxis: undefined,
      rightYAxis: undefined,
      seriesSplit: undefined,
      invocationDistributionConfig: undefined,
    },
  }),
  [WidgetType.CHART_PERIOD_COMPARISON]: () => ({
    displayName: 'New Period Comparison',
    chart: {
      dataSpecId: DATA_SPEC_ID,
      displayName: 'New Period Comparison',
      chartType: PerfChartWidget_ChartType.PERIOD_COMPARISON,
      effectiveChartType: PerfChartWidget_ChartType.PERIOD_COMPARISON,
      series: [],
      filters: [],
      xAxis: undefined,
      leftYAxis: undefined,
      rightYAxis: undefined,
      seriesSplit: undefined,
      invocationDistributionConfig: undefined,
      periodComparisonChartConfig: {
        aggregations: [PerfChartSeries_PerfAggregationFunction.MEAN],
        baselineTimeRange: undefined,
        comparisonTimeRange: undefined,
      },
    },
  }),
};

function DuplicateOptionsDialog({
  open,
  onClose,
  onSubmit,
  initialTitle,
  showChoices,
}: {
  open: boolean;
  onClose: () => void;
  onSubmit: (title: string, includeUnsaved: boolean) => void;
  initialTitle: string;
  showChoices: boolean;
}) {
  const [title, setTitle] = useState('');
  const [includeUnsaved, setIncludeUnsaved] = useState(true);

  useEffect(() => {
    if (open) {
      setTitle(initialTitle);
      setIncludeUnsaved(true);
    }
  }, [open, initialTitle]);

  return (
    <Dialog open={open} onClose={onClose} maxWidth="xs" fullWidth>
      <DialogTitle>Duplicate Dashboard</DialogTitle>
      <DialogContent>
        <Box sx={{ display: 'flex', flexDirection: 'column', gap: 2, mt: 1 }}>
          <TextField
            label="Dashboard Title"
            value={title}
            onChange={(e) => setTitle(e.target.value)}
            fullWidth
          />
          {showChoices && (
            <FormControl component="fieldset">
              <FormLabel component="legend" sx={{ mb: 1, typography: 'body2' }}>
                You have unsaved edits. How would you like to duplicate?
              </FormLabel>
              <RadioGroup
                value={includeUnsaved ? 'true' : 'false'}
                onChange={(e) => setIncludeUnsaved(e.target.value === 'true')}
              >
                <FormControlLabel
                  value="true"
                  control={<Radio size="small" />}
                  label="Duplicate with pending edits"
                />
                <FormControlLabel
                  value="false"
                  control={<Radio size="small" />}
                  label="Duplicate original saved version"
                />
              </RadioGroup>
            </FormControl>
          )}
        </Box>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>Cancel</Button>
        <Button
          variant="contained"
          onClick={() => onSubmit(title, includeUnsaved)}
          disabled={!title.trim()}
        >
          Duplicate
        </Button>
      </DialogActions>
    </Dialog>
  );
}

interface DashboardUpgradeRule {
  needsUpgrade: (state: DashboardState) => boolean;
  upgrade: (state: DashboardState) => DashboardState;
}

const DASHBOARD_UPGRADE_RULES: readonly DashboardUpgradeRule[] = [
  {
    needsUpgrade: (state) =>
      state.dashboardContent?.widgets?.some((w) =>
        w.chart?.series?.some((s) => !s.id),
      ) ?? false,
    upgrade: (state) => {
      const upgradedWidgets =
        state.dashboardContent?.widgets?.map((w) => {
          if (!w.chart?.series) return w;
          const upgradedSeries = w.chart.series.map((s) => {
            if (s.id) return s;
            return {
              ...s,
              id: crypto.randomUUID(),
            };
          });
          return PerfWidget.fromPartial({
            ...w,
            chart: {
              ...w.chart,
              series: upgradedSeries,
            },
          });
        }) ?? [];

      return DashboardState.fromPartial({
        ...state,
        dashboardContent: {
          ...state.dashboardContent,
          widgets: upgradedWidgets,
          globalSeriesSplits: state.dashboardContent?.globalSeriesSplits ?? [],
        },
      });
    },
  },
  {
    needsUpgrade: (state) =>
      state.dashboardContent?.widgets?.some((w) => {
        if (!w.chart) return false;
        const chartType = getSafeChartType(w.chart.chartType);
        const needsXAxis =
          chartType === PerfChartWidget_ChartType.MULTI_METRIC_CHART ||
          chartType === PerfChartWidget_ChartType.INVOCATION_DISTRIBUTION;
        return needsXAxis && (!w.chart.xAxis || !w.chart.xAxis.column);
      }) ?? false,
    upgrade: (state) => {
      const upgradedWidgets =
        state.dashboardContent?.widgets?.map((w) => {
          if (!w.chart) return w;
          const chartType = getSafeChartType(w.chart.chartType);
          const needsXAxis =
            chartType === PerfChartWidget_ChartType.MULTI_METRIC_CHART ||
            chartType === PerfChartWidget_ChartType.INVOCATION_DISTRIBUTION;

          if (needsXAxis && (!w.chart.xAxis || !w.chart.xAxis.column)) {
            return PerfWidget.fromPartial({
              ...w,
              chart: {
                ...w.chart,
                xAxis: PerfXAxisConfig.fromPartial({
                  column: GLOBAL_TIME_RANGE_COLUMN,
                  granularity: PerfXAxisConfig_Granularity.PER_VALUE,
                }),
              },
            });
          }
          return w;
        }) ?? [];

      return DashboardState.fromPartial({
        ...state,
        dashboardContent: {
          ...state.dashboardContent,
          widgets: upgradedWidgets,
          globalSeriesSplits: state.dashboardContent?.globalSeriesSplits ?? [],
        },
      });
    },
  },
  {
    needsUpgrade: (state) =>
      state.dashboardContent?.widgets?.some((w) =>
        w.chart?.series?.some(
          (s) =>
            (s.metricField ?? '') !== '' &&
            !s.filters?.some((f) => f.column === STATISTICAL_KEY_COLUMN),
        ),
      ) ?? false,
    upgrade: (state) => {
      const upgradedWidgets =
        state.dashboardContent?.widgets?.map((w) => {
          if (!w.chart?.series) return w;
          const upgradedSeries = w.chart.series.map((s) => {
            if (
              (s.metricField ?? '') === '' ||
              s.filters?.some((f) => f.column === STATISTICAL_KEY_COLUMN)
            ) {
              return s;
            }
            return {
              ...s,
              filters: [
                ...(s.filters ?? []),
                PerfFilter.fromPartial({
                  id: crypto.randomUUID(),
                  column: STATISTICAL_KEY_COLUMN,
                  textInput: {
                    defaultValue: {
                      values: [''],
                      filterOperator: PerfFilterDefault_FilterOperator.EQUAL,
                    },
                  },
                }),
              ],
            };
          });
          return PerfWidget.fromPartial({
            ...w,
            chart: {
              ...w.chart,
              series: upgradedSeries,
            },
          });
        }) ?? [];

      return DashboardState.fromPartial({
        ...state,
        dashboardContent: {
          ...state.dashboardContent,
          widgets: upgradedWidgets,
        },
      });
    },
  },
];

function needsDashboardUpgrade(state: DashboardState): boolean {
  return DASHBOARD_UPGRADE_RULES.some((r) => r.needsUpgrade(state));
}

function upgradeDashboardState(state: DashboardState): DashboardState {
  let upgraded = state;
  for (const rule of DASHBOARD_UPGRADE_RULES) {
    if (rule.needsUpgrade(upgraded)) {
      upgraded = rule.upgrade(upgraded);
    }
  }
  return upgraded;
}

/**
 * TopBar content supplied by a page that embeds {@link DashboardView}, such as
 * a dashboard collection.
 */
export interface DashboardViewEmbedding {
  /**
   * Shown before the dashboard title, for example a link to the collection.
   */
  readonly breadcrumb: ReactNode;
  /**
   * Shown after the breadcrumb while the dashboard is loading or can't be
   * loaded.
   */
  readonly fallbackTitle: string;
  /**
   * Shown full width below the toolbar, above the global filters.
   */
  readonly tabStrip: ReactNode;
  /**
   * Whether navigating to `location` keeps showing this dashboard, for
   * example when the URL only gains a `?tab=` naming the current tab. Such
   * navigations don't ask about unsaved changes.
   */
  readonly isSameDashboard?: (location: Location) => boolean;
}

/**
 * Props for {@link DashboardView}.
 */
export interface DashboardViewProps {
  /**
   * ID of the dashboard to render, without the `dashboardStates/` prefix.
   */
  readonly dashboardId: string;
  /**
   * When set, the TopBar shows the embedding page's breadcrumb and tab strip,
   * and dashboard sharing moves from the toolbar into the ... menu so that the
   * embedding page can own the toolbar's share button.
   */
  readonly embedding?: DashboardViewEmbedding;
}

/**
 * Renders and edits a single dashboard's widgets, global filters, and
 * TopBar controls. Takes the dashboard ID as a prop rather than reading it
 * from the route, so it can be embedded in other pages.
 */
export function DashboardView({ dashboardId, embedding }: DashboardViewProps) {
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const { showSuccessToast, showErrorToast } = useToast();
  const [deleteDialogOpen, setDeleteDialogOpen] = useState(false);
  const [addWidgetModalOpen, setAddWidgetModalOpen] = useState(false);
  const [shareDialogOpen, setShareDialogOpen] = useState(false);
  const [duplicateOptionsOpen, setDuplicateOptionsOpen] = useState(false);
  const [addToCollectionOpen, setAddToCollectionOpen] = useState(false);
  const [dashboardSummarizeOpen, setDashboardSummarizeOpen] = useState(false);
  const [widgetSummarizeOpen, setWidgetSummarizeOpen] = useState(false);
  const [summarizeWidgetId, setSummarizeWidgetId] = useState<string | null>(
    null,
  );

  const { mutateAsync: summarizeDashboard } = useSummarizeDashboardState();
  const { mutateAsync: summarizeWidget } = useSummarizeDashboardWidget();

  const {
    data: dashboardState,
    isLoading,
    error,
    refetch,
  } = useGetDashboardState(
    {
      name: `dashboardStates/${dashboardId}`,
    },
    {
      enabled: !!dashboardId,
      retry: retryUnlessNotFoundOrForbidden,
    },
  );

  const { data: filterColumnsResponse, isLoading: isLoadingFilterColumns } =
    useListMeasurementFilterColumns(
      {
        parent: `dashboardStates/${dashboardId}/dataSpecs/${DATA_SPEC_ID}`,
        pageSize: MAX_PAGE_SIZE,
        pageToken: '',
      },
      {
        enabled: !!dashboardId,
      },
    );

  const filterColumns = useMemo(
    () =>
      getFilterableColumns(
        filterColumnsResponse?.measurementFilterColumns ?? [],
      ),
    [filterColumnsResponse],
  );

  const globalFilterColumns = useMemo(
    () =>
      filterColumns.filter(
        (c) =>
          c.column !== GLOBAL_TIME_RANGE_COLUMN &&
          (c.applicableScopes?.includes(
            MeasurementFilterColumn_FilterScope.GLOBAL,
          ) ||
            (isStringArray(c.applicableScopes) &&
              c.applicableScopes.includes('GLOBAL'))),
      ),
    [filterColumns],
  );

  const [localDashboardState, setLocalDashboardState] =
    useState<DashboardState | null>(null);
  const [isSaving, setIsSaving] = useState(false);
  const [isUpgrading, setIsUpgrading] = useState(false);
  const upgradeAttemptedRef = useRef(false);

  // Whether the dashboard is loaded and live. Otherwise the page shows a
  // loading, error, or deleted message, and offers nothing to edit.
  const isEditable =
    !isLoading &&
    !isUpgrading &&
    !error &&
    !!dashboardState &&
    !dashboardState.deleteTime;

  const hasUnsavedChanges = useMemo(() => {
    // There is nothing to compare until the working copy is loaded.
    if (!localDashboardState || !dashboardState) return false;
    return (
      localDashboardState?.displayName !== dashboardState?.displayName ||
      localDashboardState?.description !== dashboardState?.description ||
      !deepEqual(
        localDashboardState?.dashboardContent?.widgets,
        dashboardState?.dashboardContent?.widgets,
      ) ||
      !deepEqual(
        localDashboardState?.dashboardContent?.globalFilters,
        dashboardState?.dashboardContent?.globalFilters,
      ) ||
      !deepEqual(
        localDashboardState?.dashboardContent?.globalSeriesSplits ?? [],
        dashboardState?.dashboardContent?.globalSeriesSplits ?? [],
      )
    );
  }, [localDashboardState, dashboardState]);

  useEffect(() => {
    // A soft-deleted dashboard has no working copy, so it can't be edited.
    if (dashboardState?.deleteTime) {
      setLocalDashboardState(null);
      return;
    }
    if (dashboardState && (!localDashboardState || !hasUnsavedChanges)) {
      setLocalDashboardState(dashboardState);
    }
  }, [dashboardState, localDashboardState, hasUnsavedChanges]);

  useEffect(() => {
    if (!hasUnsavedChanges) return;

    const handleBeforeUnload = (event: BeforeUnloadEvent) => {
      event.preventDefault();
    };

    window.addEventListener('beforeunload', handleBeforeUnload);

    return () => {
      window.removeEventListener('beforeunload', handleBeforeUnload);
    };
  }, [hasUnsavedChanges]);

  const shouldBlock = useCallback<BlockerFunction>(
    ({ currentLocation, nextLocation }) => {
      if (!hasUnsavedChanges) return false;
      if (
        currentLocation.pathname === nextLocation.pathname &&
        currentLocation.search === nextLocation.search
      ) {
        return false;
      }
      return !(embedding?.isSameDashboard?.(nextLocation) ?? false);
    },
    [embedding, hasUnsavedChanges],
  );
  const blocker = useBlocker(shouldBlock);

  useEffect(() => {
    if (blocker.state === 'blocked') {
      if (
        window.confirm(
          'You have unsaved changes. Are you sure you want to leave?',
        )
      ) {
        blocker.proceed();
      } else {
        blocker.reset();
      }
    }
  }, [blocker]);

  const { mutateAsync: updateDashboard, isPending: isUpdating } =
    useUpdateDashboardState();

  useEffect(() => {
    async function checkAndUpgrade() {
      if (
        !dashboardState ||
        dashboardState.deleteTime ||
        isUpgrading ||
        upgradeAttemptedRef.current
      ) {
        return;
      }

      if (needsDashboardUpgrade(dashboardState)) {
        upgradeAttemptedRef.current = true;
        setIsUpgrading(true);
        try {
          const upgraded = upgradeDashboardState(dashboardState);
          const payload = UpdateDashboardStateRequest.fromPartial({
            dashboardState: upgraded,
            updateMask: ['dashboardContent.widgets'],
          });
          const response = await updateDashboard(payload);
          await refetch();
          if (response.response) {
            setLocalDashboardState(response.response);
          }
        } catch (e) {
          showErrorToast(e, 'Failed to apply automatic dashboard upgrades');
        } finally {
          setIsUpgrading(false);
        }
      }
    }

    checkAndUpgrade();
  }, [dashboardState, updateDashboard, refetch, showErrorToast, isUpgrading]);

  const { mutateAsync: deleteDashboard, isPending: isDeleting } =
    useDeleteDashboardState();

  const { mutateAsync: createDashboard } = useCreateDashboardState();

  const handleDuplicateSubmit = useCallback(
    async (title: string, includeUnsaved: boolean) => {
      setDuplicateOptionsOpen(false);
      const stateToClone = includeUnsaved
        ? localDashboardState
        : dashboardState;
      if (!stateToClone) return;

      try {
        const deepClonedWidgets = JSON.parse(
          JSON.stringify(stateToClone.dashboardContent?.widgets ?? []),
        ).map((w: PerfWidget) => PerfWidget.fromPartial(w));

        const payload = DashboardState.fromPartial({
          displayName: title,
          description: stateToClone.description,
          // Duplicated dashboards always start private so copying a public
          // dashboard does not unintentionally expose the copy (b/597373220).
          isPublic: false,
          dashboardContent: {
            widgets: deepClonedWidgets,
            dataSpecs: JSON.parse(
              JSON.stringify(stateToClone.dashboardContent?.dataSpecs ?? {}),
            ),
            globalFilters: JSON.parse(
              JSON.stringify(
                stateToClone.dashboardContent?.globalFilters ?? [],
              ),
            ),
            globalSeriesSplits:
              stateToClone.dashboardContent?.globalSeriesSplits ?? [],
          },
        });

        const response = await createDashboard(
          CreateDashboardStateRequest.fromPartial({
            dashboardState: payload,
          }),
        );

        const newName = response.response?.name;
        if (!newName) {
          throw new Error(
            'Duplicated dashboard was created but resource name is undefined',
          );
        }

        const newId = extractIdFromName(newName);
        showSuccessToast('Dashboard duplicated successfully');
        const url = CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL(newId);
        window.open(url, '_blank');
      } catch (e) {
        showErrorToast(e, 'Failed to duplicate dashboard');
      }
    },
    [
      localDashboardState,
      dashboardState,
      createDashboard,
      showSuccessToast,
      showErrorToast,
    ],
  );

  const handleDelete = async () => {
    if (!dashboardState?.name) return;
    try {
      await deleteDashboard(
        DeleteDashboardStateRequest.fromPartial({ name: dashboardState.name }),
      );
      showSuccessToast('Dashboard deleted successfully');
      setDeleteDialogOpen(false);
      queryClient.removeQueries({
        queryKey: getDashboardStateQueryKey(dashboardState.name),
      });
      navigate(CRYSTAL_BALL_ROUTES.LANDING, { replace: true });
    } catch (e) {
      showErrorToast(e, 'Failed to delete dashboard');
      setDeleteDialogOpen(false);
    }
  };

  const handleUpdatePublicAccess = async (isPublic: boolean) => {
    if (!dashboardState?.name) return;
    try {
      const response = await updateDashboard(
        UpdateDashboardStateRequest.fromPartial({
          dashboardState: DashboardState.fromPartial({
            name: dashboardState.name,
            isPublic: isPublic,
          }),
          updateMask: ['isPublic'],
        }),
      );
      if (response.response) {
        setLocalDashboardState((prev) => {
          if (!prev) return response.response!;
          return {
            ...response.response!,
            displayName: prev.displayName,
            description: prev.description,
            dashboardContent: prev.dashboardContent,
          };
        });
        showSuccessToast(`Dashboard made ${isPublic ? 'public' : 'private'}`);
        setShareDialogOpen(false);
        refetch();
      }
    } catch (e) {
      showErrorToast(e, 'Failed to update public access');
    }
  };

  const handleSaveToApi = useCallback(async () => {
    if (!localDashboardState || !localDashboardState.name) return;
    setIsSaving(true);
    try {
      const sanitizedWidgets =
        localDashboardState.dashboardContent?.widgets?.map((w) => {
          if (w.chart) {
            return PerfWidget.fromPartial({
              ...w,
              chart: sanitizeChartWidget(w.chart),
            });
          }
          return PerfWidget.fromPartial(w);
        }) ?? [];

      const payload = UpdateDashboardStateRequest.fromPartial({
        dashboardState: {
          ...localDashboardState,
          dashboardContent: {
            ...localDashboardState.dashboardContent,
            widgets: sanitizedWidgets,
            dataSpecs: localDashboardState.dashboardContent?.dataSpecs ?? {},
            globalFilters:
              localDashboardState.dashboardContent?.globalFilters ?? [],
            globalSeriesSplits:
              localDashboardState.dashboardContent?.globalSeriesSplits ?? [],
          },
        },
        updateMask: [
          'displayName',
          'description',
          'dashboardContent.widgets',
          'dashboardContent.globalFilters',
          'dashboardContent.globalSeriesSplits',
        ],
      });

      const response = await updateDashboard(payload);

      if (response.response) {
        setLocalDashboardState(response.response);
        queryClient.setQueryData(
          getDashboardStateQueryKey(response.response.name),
          response.response,
        );
      }
      showSuccessToast('Dashboard saved successfully');
      await refetch();
    } catch (e) {
      showErrorToast(e, 'Failed to save dashboard');
    } finally {
      setIsSaving(false);
    }
  }, [
    updateDashboard,
    refetch,
    queryClient,
    showSuccessToast,
    showErrorToast,
    localDashboardState,
  ]);

  const handleAddWidget = useCallback((widgetType: WidgetType) => {
    setLocalDashboardState((prev: DashboardState | null) => {
      if (!prev) return null;

      const creator = WIDGET_CREATORS[widgetType];
      const widgetPartial = creator ? creator() : {};

      const newWidget = PerfWidget.fromPartial({
        id: `widget-${crypto.randomUUID()}`,
        ...widgetPartial,
      });

      return {
        ...prev,
        dashboardContent: {
          ...prev.dashboardContent,
          widgets: [...(prev.dashboardContent?.widgets ?? []), newWidget],
          dataSpecs: prev.dashboardContent?.dataSpecs ?? {},
          globalFilters: prev.dashboardContent?.globalFilters ?? [],
          globalSeriesSplits: prev.dashboardContent?.globalSeriesSplits ?? [],
        },
      };
    });
    setAddWidgetModalOpen(false);
  }, []);

  const handleUpdateWidget = useCallback(
    (index: number, updatedWidget: PerfWidget) => {
      setLocalDashboardState((prev: DashboardState | null) => {
        if (!prev || !prev.dashboardContent?.widgets) return null;
        const newWidgets = [...prev.dashboardContent.widgets];
        newWidgets[index] = updatedWidget;
        return {
          ...prev,
          dashboardContent: {
            ...prev.dashboardContent,
            widgets: newWidgets,
            dataSpecs: prev.dashboardContent?.dataSpecs ?? {},
            globalFilters: prev.dashboardContent?.globalFilters ?? [],
            globalSeriesSplits: prev.dashboardContent?.globalSeriesSplits ?? [],
          },
        };
      });
    },
    [],
  );

  const handleDeleteWidget = useCallback((index: number) => {
    setLocalDashboardState((prev: DashboardState | null) => {
      if (!prev || !prev.dashboardContent?.widgets) return prev ?? null;
      const newWidgets = [...prev.dashboardContent.widgets];
      newWidgets.splice(index, 1);
      return {
        ...prev,
        dashboardContent: {
          ...prev.dashboardContent,
          widgets: newWidgets,
          dataSpecs: prev.dashboardContent?.dataSpecs ?? {},
          globalFilters: prev.dashboardContent?.globalFilters ?? [],
          globalSeriesSplits: prev.dashboardContent?.globalSeriesSplits ?? [],
        },
      };
    });
  }, []);

  const handleDuplicateWidget = useCallback((index: number) => {
    setLocalDashboardState((prev: DashboardState | null) => {
      if (!prev || !prev.dashboardContent?.widgets) return prev ?? null;
      const originalWidget = prev.dashboardContent.widgets[index];
      if (!originalWidget) return prev;

      const newWidgets = [...prev.dashboardContent.widgets];
      const clonedWidget = JSON.parse(JSON.stringify(originalWidget));
      const duplicatedWidget = PerfWidget.fromPartial({
        ...clonedWidget,
        id: `widget-${crypto.randomUUID()}`,
        displayName: `${clonedWidget.displayName}${COMMON_MESSAGES.COPY_SUFFIX}`,
      });

      newWidgets.splice(index + 1, 0, duplicatedWidget);

      return {
        ...prev,
        dashboardContent: {
          ...prev.dashboardContent,
          widgets: newWidgets,
          dataSpecs: prev.dashboardContent?.dataSpecs ?? {},
          globalFilters: prev.dashboardContent?.globalFilters ?? [],
          globalSeriesSplits: prev.dashboardContent?.globalSeriesSplits ?? [],
        },
      };
    });
  }, []);

  const handleMoveWidget = useCallback(
    (index: number, direction: 'UP' | 'DOWN') => {
      setLocalDashboardState((prev) => {
        if (!prev || !prev.dashboardContent?.widgets) return prev;
        const newWidgets = [...prev.dashboardContent.widgets];
        const targetIndex = direction === 'UP' ? index - 1 : index + 1;
        if (targetIndex < 0 || targetIndex >= newWidgets.length) return prev;

        const temp = newWidgets[index];
        newWidgets[index] = newWidgets[targetIndex];
        newWidgets[targetIndex] = temp;

        return {
          ...prev,
          dashboardContent: {
            ...prev.dashboardContent,
            widgets: newWidgets,
            dataSpecs: prev.dashboardContent?.dataSpecs ?? {},
            globalFilters: prev.dashboardContent?.globalFilters ?? [],
            globalSeriesSplits: prev.dashboardContent?.globalSeriesSplits ?? [],
          },
        };
      });
    },
    [],
  );

  const handleUpdateGlobalSeriesSplits = useCallback(
    (updatedSplits: PerfSeriesSplit[]) => {
      setLocalDashboardState((prev: DashboardState | null) => {
        if (!prev) return null;

        return {
          ...prev,
          dashboardContent: {
            ...prev.dashboardContent,
            widgets: prev.dashboardContent?.widgets ?? [],
            dataSpecs: prev.dashboardContent?.dataSpecs ?? {},
            globalFilters: prev.dashboardContent?.globalFilters ?? [],
            globalSeriesSplits: updatedSplits,
          },
        };
      });
    },
    [],
  );

  const handleUpdateGlobalFilters = useCallback(
    (updatedFilters: PerfFilter[]) => {
      setLocalDashboardState((prev: DashboardState | null) => {
        if (!prev) return null;

        const conservedPrimaryFilters = (
          prev.dashboardContent?.globalFilters ?? []
        ).filter((f) => f.id === GLOBAL_TIME_RANGE_FILTER_ID);

        return {
          ...prev,
          dashboardContent: {
            ...prev.dashboardContent,
            widgets: prev.dashboardContent?.widgets ?? [],
            dataSpecs: prev.dashboardContent?.dataSpecs ?? {},
            globalFilters: [...conservedPrimaryFilters, ...updatedFilters],
            globalSeriesSplits: prev.dashboardContent?.globalSeriesSplits ?? [],
          },
        };
      });
    },
    [],
  );

  const handleSummarizeDashboard = useCallback(
    async (prompt: string) => {
      if (!localDashboardState) throw new Error('No dashboard state');
      const response = await summarizeDashboard(
        hasUnsavedChanges
          ? {
              dashboardContent: localDashboardState.dashboardContent,
              prompt,
              validateOnly: false,
            }
          : {
              name: localDashboardState.name,
              prompt,
              validateOnly: false,
            },
      );
      return response.summary;
    },
    [localDashboardState, summarizeDashboard, hasUnsavedChanges],
  );

  const handleSummarizeWidget = useCallback(
    async (widgetId: string, prompt: string) => {
      if (!localDashboardState) {
        throw new Error('No dashboard state');
      }
      const response = await summarizeWidget(
        hasUnsavedChanges
          ? {
              dashboardContent: localDashboardState.dashboardContent,
              widgetId,
              prompt,
              validateOnly: false,
            }
          : {
              name: localDashboardState.name,
              widgetId,
              prompt,
              validateOnly: false,
            },
      );
      return response.summary;
    },
    [localDashboardState, summarizeWidget, hasUnsavedChanges],
  );

  const topBarAction = useMemo(
    () =>
      !isEditable ? null : (
        <Box sx={{ display: 'flex', alignItems: 'center', gap: 0.5 }}>
          {localDashboardState && (
            <DashboardTimeRangeSelector
              dashboardState={localDashboardState}
              onApply={setLocalDashboardState}
            />
          )}

          <Divider
            orientation="vertical"
            flexItem
            sx={{ mx: 2, height: 24, alignSelf: 'center' }}
          />

          {(hasUnsavedChanges || isUpdating || isSaving) && (
            <>
              {!isUpdating && !isSaving && (
                <Button
                  variant="contained"
                  color="error"
                  onClick={() => setLocalDashboardState(dashboardState ?? null)}
                  disabled={isUpdating || isLoading || isSaving}
                  sx={{
                    textTransform: 'none',
                  }}
                >
                  Undo changes
                </Button>
              )}
              <Button
                variant="contained"
                onClick={handleSaveToApi}
                disabled={isUpdating || isLoading || isSaving}
                sx={{
                  textTransform: 'none',
                }}
              >
                {isUpdating || isSaving ? 'Saving...' : 'Save'}
              </Button>
              <Divider
                orientation="vertical"
                flexItem
                sx={{ mx: 2, height: 24, alignSelf: 'center' }}
              />
            </>
          )}

          {!embedding && (
            <Tooltip title={COMMON_MESSAGES.SHARE_DASHBOARD}>
              <IconButton
                onClick={() => setShareDialogOpen(true)}
                aria-label="Share dashboard"
                size="medium"
                sx={{ color: 'action.active' }}
              >
                <ShareIcon />
              </IconButton>
            </Tooltip>
          )}
        </Box>
      ),
    [
      embedding,
      localDashboardState,
      hasUnsavedChanges,
      isUpdating,
      isEditable,
      isLoading,
      handleSaveToApi,
      dashboardState,
      isSaving,
    ],
  );

  const topBarTitle = useMemo(() => {
    const dashboardTitle =
      isEditable && localDashboardState ? (
        <DashboardTitleBar
          dashboardState={localDashboardState}
          onApply={setLocalDashboardState}
          onSummarize={() => setDashboardSummarizeOpen(true)}
        />
      ) : null;
    if (!embedding) {
      return (
        dashboardTitle ??
        (isLoading || isUpgrading
          ? COMMON_MESSAGES.LOADING
          : dashboardState?.displayName || dashboardId)
      );
    }
    return (
      <Box sx={{ alignItems: 'center', display: 'flex', gap: 1 }}>
        {embedding.breadcrumb}
        <Typography aria-hidden color="text.secondary" variant="h6">
          ›
        </Typography>
        {dashboardTitle ?? (
          <Typography variant="h6">{embedding.fallbackTitle}</Typography>
        )}
      </Box>
    );
  }, [
    dashboardId,
    dashboardState,
    embedding,
    isEditable,
    isLoading,
    isUpgrading,
    localDashboardState,
  ]);

  // Share, Copy, and Delete open dialogs that are only mounted with the
  // dashboard, so they are only offered when it is shown.
  const topBarMenuItems = useMemo(
    () =>
      !isEditable ? null : (
        <>
          {embedding && (
            <MenuItem
              onClick={() =>
                navigate(CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL(dashboardId))
              }
            >
              {COMMON_MESSAGES.OPEN_DASHBOARD_PAGE}
            </MenuItem>
          )}
          {embedding && (
            <MenuItem onClick={() => setShareDialogOpen(true)}>
              {COMMON_MESSAGES.SHARE_DASHBOARD}
            </MenuItem>
          )}
          <MenuItem onClick={() => setAddToCollectionOpen(true)}>
            {COMMON_MESSAGES.ADD_TO_COLLECTION}
          </MenuItem>
          <MenuItem
            onClick={() => {
              setDuplicateOptionsOpen(true);
            }}
          >
            {COMMON_MESSAGES.COPY_DASHBOARD}
          </MenuItem>
          <MenuItem
            onClick={() => {
              setDeleteDialogOpen(true);
            }}
            sx={{ color: 'error.main' }}
          >
            {COMMON_MESSAGES.DELETE_DASHBOARD}
          </MenuItem>
        </>
      ),
    [dashboardId, embedding, isEditable, navigate],
  );

  const globalFiltersHeader = useMemo(() => {
    if (!isEditable) return null;
    if (!isLoadingFilterColumns && globalFilterColumns.length === 0)
      return null;

    const allGlobalFilters =
      localDashboardState?.dashboardContent?.globalFilters ?? [];
    const activeGlobalFilters = allGlobalFilters.filter(
      (f) => f.id !== GLOBAL_TIME_RANGE_FILTER_ID,
    );
    const globalTimeRangeFilter = allGlobalFilters.find(
      (f) => f.id === GLOBAL_TIME_RANGE_FILTER_ID,
    );

    return (
      <Box
        key={dashboardId}
        sx={{
          bgcolor: (theme) => theme.palette.action.hover,
          borderBottom: '1px solid',
          borderColor: 'divider',
        }}
      >
        <FilterEditor
          title="Global Filters"
          titleTooltip={COMMON_MESSAGES.SUGGESTIONS_CACHE_WARNING}
          filters={activeGlobalFilters}
          globalFilters={
            globalTimeRangeFilter ? [globalTimeRangeFilter] : undefined
          }
          onUpdateFilters={handleUpdateGlobalFilters}
          dataSpecId={DATA_SPEC_ID}
          availableColumns={globalFilterColumns}
          isLoadingColumns={isLoadingFilterColumns}
          uiStateOptions={{ prefix: EditorUiKeyPrefix.GLOBAL_FILTERS }}
        >
          <GlobalSplitsEditor
            splits={
              localDashboardState?.dashboardContent?.globalSeriesSplits ?? []
            }
            onUpdateSplits={handleUpdateGlobalSeriesSplits}
            availableColumns={globalFilterColumns}
          />
        </FilterEditor>
      </Box>
    );
  }, [
    isEditable,
    isLoadingFilterColumns,
    globalFilterColumns,
    localDashboardState,
    handleUpdateGlobalFilters,
    handleUpdateGlobalSeriesSplits,
    dashboardId,
  ]);

  // TopBar renders the sub-header outside this component's tree, so it needs
  // its own provider.
  const subHeader = useMemo(() => {
    if (!embedding && !globalFiltersHeader) return null;
    return (
      <DashboardIdContext.Provider value={dashboardId}>
        {embedding?.tabStrip}
        {globalFiltersHeader}
      </DashboardIdContext.Provider>
    );
  }, [dashboardId, embedding, globalFiltersHeader]);

  useTopBarConfig(topBarTitle, topBarAction, topBarMenuItems, subHeader);

  if (isLoading || isUpgrading) {
    return (
      <Box
        sx={{
          display: 'flex',
          flexDirection: 'column',
          alignItems: 'center',
          justifyContent: 'center',
          p: 3,
          gap: 2,
        }}
      >
        <CircularProgress />
        {isUpgrading && (
          <Typography variant="body2" color="text.secondary">
            Applying automatic dashboard upgrades...
          </Typography>
        )}
      </Box>
    );
  }

  if (error) {
    return (
      <Box sx={{ p: 3 }}>
        <Alert severity="error">
          Failed to load dashboard: {formatApiError(error)}
        </Alert>
      </Box>
    );
  }

  if (!dashboardState) {
    return (
      <Box sx={{ p: 3 }}>
        <Alert severity="warning">Dashboard not found</Alert>
      </Box>
    );
  }

  // Get returns soft-deleted dashboards with `deleteTime` set; don't offer
  // them for editing.
  if (dashboardState.deleteTime) {
    return (
      <Box sx={{ p: 3 }}>
        <Alert severity="warning">{COMMON_MESSAGES.DASHBOARD_DELETED}</Alert>
      </Box>
    );
  }

  return (
    <DashboardIdContext.Provider value={dashboardId}>
      <Box
        sx={{
          p: 3,
          display: 'flex',
          flexDirection: 'column',
          gap: 2,
          minWidth: 900,
        }}
      >
        {localDashboardState &&
          (!localDashboardState.dashboardContent ||
            !localDashboardState.dashboardContent.widgets ||
            localDashboardState.dashboardContent.widgets.length === 0) && (
            <EmptyDashboardState onAdd={() => setAddWidgetModalOpen(true)} />
          )}

        {localDashboardState?.dashboardContent?.widgets &&
          localDashboardState.dashboardContent.widgets?.map(
            (widget: PerfWidget, index: number) => {
              if (!widget) return null;
              const widgetType = getWidgetType(widget);

              return (
                <Fragment key={widget.id ?? `widget-${index}`}>
                  <WidgetContainer
                    title={widget.displayName ?? 'Widget'}
                    disablePadding={
                      widgetType === WidgetType.CHART_BREAKDOWN_TABLE
                    }
                    lazyLoadContent={widgetType !== WidgetType.MARKDOWN}
                    onMoveUp={
                      index > 0
                        ? () => handleMoveWidget(index, 'UP')
                        : undefined
                    }
                    onMoveDown={
                      index <
                      (localDashboardState.dashboardContent?.widgets?.length ||
                        0) -
                        1
                        ? () => handleMoveWidget(index, 'DOWN')
                        : undefined
                    }
                    onDuplicate={() => handleDuplicateWidget(index)}
                    onDelete={() => handleDeleteWidget(index)}
                    onTitleChange={(newTitle) =>
                      handleUpdateWidget(index, {
                        ...widget,
                        displayName: newTitle,
                      })
                    }
                    onSummarize={
                      widgetType !== WidgetType.MARKDOWN
                        ? () => {
                            setSummarizeWidgetId(widget.id);
                            setWidgetSummarizeOpen(true);
                          }
                        : undefined
                    }
                  >
                    {(() => {
                      const widgetType = getWidgetType(widget);
                      if (!WIDGET_RENDERERS[widgetType]) return null;
                      return (
                        <RecoverableErrorBoundary key={index}>
                          {WIDGET_RENDERERS[widgetType](
                            widget,
                            {
                              globalFilters:
                                localDashboardState?.dashboardContent
                                  ?.globalFilters ?? [],
                              globalSeriesSplits:
                                localDashboardState?.dashboardContent
                                  ?.globalSeriesSplits ?? [],
                              filterColumns,
                              isLoadingFilterColumns,
                              dataSpecs:
                                localDashboardState?.dashboardContent
                                  ?.dataSpecs,
                              dashboardId,
                            },
                            (updatedWidget) =>
                              handleUpdateWidget(index, updatedWidget),
                          )}
                        </RecoverableErrorBoundary>
                      );
                    })()}
                  </WidgetContainer>
                  {widgetType !== WidgetType.MARKDOWN && (
                    <SummarizeDialog
                      key={`summarize-dialog-${widget.id}`}
                      open={
                        widgetSummarizeOpen && summarizeWidgetId === widget.id
                      }
                      onClose={() => setWidgetSummarizeOpen(false)}
                      title={`Analyze Widget: ${widget.displayName ?? 'Widget'}`}
                      onSummarize={(prompt) =>
                        handleSummarizeWidget(widget.id, prompt)
                      }
                      mode="analyze"
                    />
                  )}
                </Fragment>
              );
            },
          )}

        {!!localDashboardState?.dashboardContent?.widgets?.length && (
          <Box sx={{ display: 'flex', justifyContent: 'center', mt: 4 }}>
            <Button
              variant="contained"
              disableElevation
              onClick={() => setAddWidgetModalOpen(true)}
            >
              Add Widget
            </Button>
          </Box>
        )}

        <AddWidgetModal
          open={addWidgetModalOpen}
          onClose={() => setAddWidgetModalOpen(false)}
          onAdd={handleAddWidget}
        />

        <DeleteDashboardDialog
          open={deleteDialogOpen}
          onClose={() => setDeleteDialogOpen(false)}
          onConfirm={handleDelete}
          isDeleting={isDeleting}
          dashboardState={dashboardState ?? null}
        />
        <ShareDashboardDialog
          open={shareDialogOpen}
          onClose={() => setShareDialogOpen(false)}
          dashboardState={localDashboardState}
          onApplyPermissions={handleUpdatePublicAccess}
          isPending={isUpdating}
          shareUrl={
            embedding
              ? new URL(
                  CRYSTAL_BALL_ROUTES.DASHBOARD_DETAIL(dashboardId),
                  window.location.origin,
                ).href
              : undefined
          }
        />
        <AddToCollectionDialog
          dashboardName={`dashboardStates/${dashboardId}`}
          onClose={() => setAddToCollectionOpen(false)}
          open={addToCollectionOpen}
        />
        <DuplicateOptionsDialog
          open={duplicateOptionsOpen}
          onClose={() => setDuplicateOptionsOpen(false)}
          onSubmit={handleDuplicateSubmit}
          initialTitle={`[Copy] ${localDashboardState?.displayName ?? 'Dashboard'}`}
          showChoices={hasUnsavedChanges}
        />
        <SummarizeDialog
          key="dashboard-dialog"
          open={dashboardSummarizeOpen}
          onClose={() => setDashboardSummarizeOpen(false)}
          title={`Summarize Dashboard: ${localDashboardState?.displayName ?? ''}`}
          onSummarize={handleSummarizeDashboard}
        />
      </Box>
    </DashboardIdContext.Provider>
  );
}

function EmptyDashboardState({ onAdd }: { onAdd: () => void }) {
  return (
    <Box
      sx={{
        display: 'flex',
        flexDirection: 'column',
        alignItems: 'center',
        justifyContent: 'center',
        p: 6,
        my: 4,
        border: '1px dashed',
        borderColor: 'divider',
        borderRadius: 2,
        bgcolor: 'background.default',
      }}
    >
      <Typography variant="h6" color="text.secondary" gutterBottom>
        This dashboard is empty
      </Typography>
      <Typography variant="body2" color="text.secondary" sx={{ mb: 3 }}>
        Add a widget to start building your custom view.
      </Typography>
      <Button variant="contained" disableElevation onClick={onAdd}>
        Add Widget
      </Button>
    </Box>
  );
}
