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

import FileDownloadOutlinedIcon from '@mui/icons-material/FileDownloadOutlined';
import SaveAltIcon from '@mui/icons-material/SaveAlt';
import TableChartOutlinedIcon from '@mui/icons-material/TableChartOutlined';
import {
  AlertColor,
  Button,
  CircularProgress,
  Divider,
  ListItemIcon,
  ListItemText,
  ListSubheader,
  Menu,
  MenuItem,
  Typography,
} from '@mui/material';
import { MRT_RowData, MRT_TableInstance } from 'material-react-table';
import {
  MouseEvent,
  SyntheticEvent,
  useEffect,
  useMemo,
  useRef,
  useState,
} from 'react';

import { useFleetAnalytics } from '@/fleet/hooks/use_fleet_analytics';
import { useIsGoogler } from '@/fleet/hooks/use_is_googler';
import { getErrorMessage } from '@/fleet/utils/errors';
import { exportAs } from '@/fleet/utils/export';
import {
  hasCachedFleetGoogleAccessToken,
  preloadGoogleGisScript,
  requestFleetGoogleAccessToken,
  resolveFleetGoogleOAuthClientId,
} from '@/fleet/utils/google_oauth';
import {
  closePendingGoogleSheetTab,
  describeSheetsExportError,
  formatGoogleSheetTitle,
  navigateGoogleSheetTab,
  openPendingGoogleSheetTab,
  uploadCsvToGoogleSheets,
} from '@/fleet/utils/google_sheets_export';
import { Column } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import {
  ExportNotificationState,
  ExportNotificationToast,
} from './export_notification_toast';

export interface FleetCSVExportButtonProps<TData extends MRT_RowData> {
  table: MRT_TableInstance<TData>;
  filter: string;
  fileName: string;
  onExport: (
    columns: Column[],
    filter: string,
    ids?: string[],
  ) => Promise<{ csvData?: string }>;
}

type ExportTarget = 'csv' | 'sheets';

export function FleetCSVExportButton<TData extends MRT_RowData>({
  table,
  filter,
  fileName,
  onExport,
}: FleetCSVExportButtonProps<TData>) {
  const { trackEvent } = useFleetAnalytics();
  const isGoogler = useIsGoogler();
  const canExportToSheets =
    isGoogler && Boolean(resolveFleetGoogleOAuthClientId());

  const selectedRowIds = Object.keys(table.getState().rowSelection);
  const exportSelected = selectedRowIds.length > 0;
  const pageRows = table.getRowModel().rows;
  const scopedDisabled = !exportSelected && pageRows.length === 0;
  const scopedRowLabel = exportSelected
    ? `Selected rows (${selectedRowIds.length})`
    : pageRows.length > 0
      ? `Current page (${pageRows.length})`
      : 'Current page';

  const columnsToExport = useMemo(
    () =>
      table
        .getVisibleLeafColumns()
        .filter(
          (column) =>
            column.id !== 'mrt-row-select' && column.id !== '__check__',
        )
        .map((column) => ({
          name: column.id,
          displayName:
            typeof column.columnDef.header === 'string'
              ? column.columnDef.header
              : column.id,
        })),
    [table],
  );

  const [anchorEl, setAnchorEl] = useState<HTMLElement | null>(null);
  const handleClose = () => setAnchorEl(null);
  const handleOpen = (event: MouseEvent<HTMLButtonElement>) => {
    setAnchorEl(event.currentTarget);
    if (canExportToSheets) {
      void preloadGoogleGisScript().catch(() => {
        // Preload failures are surfaced only if the user picks Google Sheets.
      });
    }
  };

  const [notification, setNotification] = useState<ExportNotificationState>({
    open: false,
    message: '',
    severity: 'info',
    autoHideDuration: 4000,
  });
  const showNotification = (
    message: string,
    severity: AlertColor,
    autoHideDuration: number | null = 6000,
    actionUrl?: string,
  ) =>
    setNotification({
      open: true,
      message,
      severity,
      autoHideDuration,
      actionUrl,
    });
  const handleNotificationClose = (
    _: SyntheticEvent | Event,
    reason?: string,
  ) => {
    if (reason !== 'clickaway')
      setNotification((prev) => ({ ...prev, open: false }));
  };

  const [activeExport, setActiveExport] = useState<ExportTarget | null>(null);
  const isExporting = activeExport !== null;
  const isExportingRef = useRef(false);
  const isMountedRef = useRef(true);
  useEffect(() => {
    isMountedRef.current = true;
    return () => {
      isMountedRef.current = false;
    };
  }, []);

  const getScopedIds = () =>
    exportSelected ? selectedRowIds : pageRows.map((row) => row.id);

  const executeExport = async (target: ExportTarget, ids?: string[]) => {
    if (isExportingRef.current) return;
    isExportingRef.current = true;
    handleClose();
    setNotification((prev) => (prev.open ? { ...prev, open: false } : prev));
    setActiveExport(target);

    // Pre-open a tab when OAuth is cached; otherwise keep gesture for GIS.
    const isSheets = target === 'sheets';
    const pendingTab =
      isSheets && hasCachedFleetGoogleAccessToken()
        ? openPendingGoogleSheetTab()
        : null;
    let sheetTabUsed = false;

    try {
      if (isSheets) {
        await requestFleetGoogleAccessToken();
        if (!isMountedRef.current) return;
      }
      trackEvent(isSheets ? 'export_google_sheets' : 'export_csv', {
        componentName: isSheets
          ? 'export_google_sheets_button'
          : 'export_csv_button',
        dutCount: ids?.length,
      });

      const result = await onExport(columnsToExport, filter, ids);
      if (!isMountedRef.current) return;
      if (!result?.csvData?.trim()) {
        showNotification('No rows to export.', 'info', 4000);
        return;
      }

      if (target === 'csv') {
        const blob = new Blob([result.csvData], {
          type: 'text/csv;charset=utf-8',
        });
        exportAs(blob, 'csv', fileName);
        return;
      }

      const title = formatGoogleSheetTitle(
        fileName,
        ids && exportSelected ? ids.length : 0,
      );
      const sheetUrl = await uploadCsvToGoogleSheets(result.csvData, title);
      if (!isMountedRef.current) return;
      sheetTabUsed = true;
      const openedTab = navigateGoogleSheetTab(pendingTab, sheetUrl);
      showNotification(
        openedTab ? 'Google Sheet created.' : 'Google Sheet ready.',
        'success',
        openedTab ? 6000 : null,
        sheetUrl,
      );
    } catch (error) {
      if (!isMountedRef.current) return;
      if (target === 'sheets') {
        const { message, severity, autoHideDuration } =
          describeSheetsExportError(error);
        showNotification(message, severity, autoHideDuration);
      } else {
        showNotification(
          `Export failed: ${getErrorMessage(error, 'csv export')}`,
          'error',
        );
      }
    } finally {
      if (!sheetTabUsed) closePendingGoogleSheetTab(pendingTab);
      isExportingRef.current = false;
      if (isMountedRef.current) setActiveExport(null);
    }
  };

  const renderSectionHeader = (key: string, label: string) => (
    <ListSubheader key={key} disableSticky sx={{ lineHeight: '28px' }}>
      <Typography variant="caption" color="text.secondary" fontWeight={500}>
        {label}
      </Typography>
    </ListSubheader>
  );

  const renderSectionItems = (target: ExportTarget, grouped: boolean) => {
    const format = target === 'sheets' ? 'Google Sheets' : 'CSV';
    const icon =
      target === 'sheets' ? (
        <TableChartOutlinedIcon fontSize="small" />
      ) : (
        <FileDownloadOutlinedIcon fontSize="small" />
      );
    const suffix = grouped ? '' : ` (${format})`;
    return [
      <MenuItem
        key={`${target}-all`}
        disabled={isExporting}
        aria-label={grouped ? `All matching rows (${format})` : undefined}
        onClick={() => executeExport(target, undefined)}
      >
        <ListItemIcon>{icon}</ListItemIcon>
        <ListItemText primary={`All matching rows${suffix}`} />
      </MenuItem>,
      <MenuItem
        key={`${target}-scoped`}
        disabled={isExporting || scopedDisabled}
        aria-label={grouped ? `${scopedRowLabel} (${format})` : undefined}
        onClick={() => executeExport(target, getScopedIds())}
      >
        <ListItemIcon>{icon}</ListItemIcon>
        <ListItemText primary={`${scopedRowLabel}${suffix}`} />
      </MenuItem>,
    ];
  };

  const triggerLabel =
    activeExport === 'sheets'
      ? 'Creating Sheet...'
      : activeExport === 'csv'
        ? 'Exporting CSV...'
        : 'Export';

  return (
    <>
      <Button
        onClick={handleOpen}
        variant="toolbar"
        size="small"
        disabled={isExporting}
        aria-haspopup="menu"
        aria-expanded={Boolean(anchorEl)}
        startIcon={
          isExporting ? (
            <CircularProgress size={16} color="inherit" />
          ) : (
            <SaveAltIcon />
          )
        }
      >
        {triggerLabel}
      </Button>
      <Menu anchorEl={anchorEl} open={Boolean(anchorEl)} onClose={handleClose}>
        {canExportToSheets
          ? [
              renderSectionHeader('sheets-header', 'Google Sheets'),
              ...renderSectionItems('sheets', true),
              <Divider key="export-divider" />,
              renderSectionHeader('csv-header', 'CSV'),
              ...renderSectionItems('csv', true),
            ]
          : renderSectionItems('csv', false)}
      </Menu>
      <ExportNotificationToast
        notification={notification}
        onClose={handleNotificationClose}
      />
    </>
  );
}
