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
  ArrowDownward as ArrowDownwardIcon,
  ArrowUpward as ArrowUpwardIcon,
  Close as CloseIcon,
} from '@mui/icons-material';
import {
  Alert,
  Autocomplete,
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  IconButton,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material';
import { useEffect, useMemo, useState } from 'react';
import { useDebounce } from 'react-use';

import { displayNameContainsFilter } from '@/crystal_ball/components/collection_dialog/dashboard_search_filter';
import {
  useGetDashboardState,
  useListDashboardStates,
} from '@/crystal_ball/hooks/use_dashboard_state_api';
import { extractIdFromName, formatApiError } from '@/crystal_ball/utils';
import {
  DashboardCollection,
  DashboardCollectionTab,
  DashboardState,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

/**
 * Most tabs a collection can hold. Matches the server limit.
 */
export const MAX_COLLECTION_TABS = 50;

/**
 * Longest collection or tab name. Matches the server limit.
 */
export const MAX_COLLECTION_NAME_LENGTH = 128;

/**
 * Longest collection description. Matches the server limit.
 */
export const MAX_COLLECTION_DESCRIPTION_LENGTH = 2048;

const SEARCH_DEBOUNCE_MS = 300;
const SEARCH_RESULTS_SHOWN = 20;
// Dashboards already in the collection are filtered out of the results on the
// client, so fetch enough that a full collection still leaves results to show.
const SEARCH_PAGE_SIZE = SEARCH_RESULTS_SHOWN + MAX_COLLECTION_TABS;

/**
 * Values the user entered in {@link CollectionDialog}.
 */
export interface CollectionFormData {
  readonly description: string;
  readonly displayName: string;
  readonly tabs: readonly DashboardCollectionTab[];
}

/**
 * Props for {@link CollectionDialog}.
 */
export interface CollectionDialogProps {
  /** Error to show above the form, for example from a failed save. */
  readonly errorMsg?: string;
  /**
   * Values to start from. The dialog edits an existing collection when this
   * has a `name`, and creates one otherwise.
   */
  readonly initialData?: DashboardCollection;
  /** Whether the parent is saving. */
  readonly isPending?: boolean;
  /** Called when the dialog is dismissed. */
  readonly onClose: () => void;
  /** Called with the form values when the user saves. */
  readonly onSubmit: (data: CollectionFormData) => Promise<void>;
  /** Whether the dialog is open. */
  readonly open: boolean;
}

function dashboardLabel(dashboard: DashboardState): string {
  return dashboard.displayName || extractIdFromName(dashboard.name);
}

/**
 * Autocomplete that searches dashboards by name and reports the one picked.
 */
function DashboardPicker({
  disabled,
  excludedNames,
  onPick,
}: {
  disabled: boolean;
  excludedNames: ReadonlySet<string>;
  onPick: (dashboard: DashboardState) => void;
}) {
  const [input, setInput] = useState('');
  const [query, setQuery] = useState('');
  useDebounce(() => setQuery(input.trim()), SEARCH_DEBOUNCE_MS, [input]);

  const { data, error, isFetching } = useListDashboardStates({
    filter: query ? displayNameContainsFilter(query) : '',
    pageSize: SEARCH_PAGE_SIZE,
    pageToken: '',
    showDeleted: false,
  });
  const options = useMemo(
    () =>
      (data?.dashboardStates ?? [])
        .filter((d) => !excludedNames.has(d.name))
        .slice(0, SEARCH_RESULTS_SHOWN),
    [data, excludedNames],
  );

  return (
    <Autocomplete
      blurOnSelect
      clearOnBlur
      disabled={disabled}
      filterOptions={(o) => o}
      getOptionKey={(o) => o.name}
      getOptionLabel={dashboardLabel}
      inputValue={input}
      loading={isFetching}
      noOptionsText={
        error
          ? `Search failed: ${formatApiError(error)}`
          : 'No matching dashboards'
      }
      onChange={(_, dashboard) => {
        if (dashboard) {
          onPick(dashboard);
          setInput('');
        }
      }}
      onInputChange={(_, value, reason) => {
        if (reason !== 'reset') setInput(value);
      }}
      options={options}
      renderInput={(params) => (
        <TextField
          {...params}
          label="Add a dashboard"
          placeholder="Search dashboards by name"
        />
      )}
      value={null}
    />
  );
}

/**
 * One tab in the dialog: the dashboard it shows, an optional tab name, and
 * controls to reorder or remove it.
 */
function TabRow({
  index,
  onChange,
  onMove,
  onRemove,
  tab,
  total,
}: {
  index: number;
  onChange: (tab: DashboardCollectionTab) => void;
  onMove: (from: number, to: number) => void;
  onRemove: () => void;
  tab: DashboardCollectionTab;
  total: number;
}) {
  const { data: dashboard, error } = useGetDashboardState({
    name: tab.dashboardState,
  });
  const dashboardTitle = error
    ? 'Unavailable dashboard'
    : (dashboard?.displayName ?? '');
  const dashboardId = extractIdFromName(tab.dashboardState);

  return (
    <Box
      data-testid="collection-tab-row"
      sx={{ alignItems: 'center', display: 'flex', gap: 1 }}
    >
      <TextField
        helperText={
          dashboardTitle ? `${dashboardTitle} (${dashboardId})` : dashboardId
        }
        label={`Tab ${index + 1} name`}
        onChange={(e) => onChange({ ...tab, displayName: e.target.value })}
        placeholder={dashboard?.displayName || dashboardId}
        size="small"
        slotProps={{ htmlInput: { maxLength: MAX_COLLECTION_NAME_LENGTH } }}
        sx={{ flex: 1 }}
        value={tab.displayName ?? ''}
      />
      <Tooltip title="Move up">
        <span>
          <IconButton
            aria-label={`Move tab ${index + 1} up`}
            disabled={index === 0}
            onClick={() => onMove(index, index - 1)}
            size="small"
          >
            <ArrowUpwardIcon fontSize="small" />
          </IconButton>
        </span>
      </Tooltip>
      <Tooltip title="Move down">
        <span>
          <IconButton
            aria-label={`Move tab ${index + 1} down`}
            disabled={index === total - 1}
            onClick={() => onMove(index, index + 1)}
            size="small"
          >
            <ArrowDownwardIcon fontSize="small" />
          </IconButton>
        </span>
      </Tooltip>
      <Tooltip title="Remove">
        <IconButton
          aria-label={`Remove tab ${index + 1}`}
          onClick={onRemove}
          size="small"
        >
          <CloseIcon fontSize="small" />
        </IconButton>
      </Tooltip>
    </Box>
  );
}

/**
 * Dialog for creating or editing a dashboard collection: its name,
 * description, and ordered tabs. Saving is delegated to `onSubmit`.
 */
export function CollectionDialog({
  errorMsg = '',
  initialData,
  isPending = false,
  onClose,
  onSubmit,
  open,
}: CollectionDialogProps) {
  const isEditing = !!initialData?.name;
  const [displayName, setDisplayName] = useState('');
  const [description, setDescription] = useState('');
  const [tabs, setTabs] = useState<readonly DashboardCollectionTab[]>([]);

  useEffect(() => {
    if (!open) return;
    setDisplayName(initialData?.displayName ?? '');
    setDescription(initialData?.description ?? '');
    setTabs(initialData?.collectionContent?.tabs ?? []);
  }, [open, initialData]);

  const tabNames = useMemo(
    () => new Set(tabs.map((t) => t.dashboardState)),
    [tabs],
  );

  const addTab = (dashboard: DashboardState) =>
    setTabs((prev) => [
      ...prev,
      DashboardCollectionTab.fromPartial({ dashboardState: dashboard.name }),
    ]);
  const updateTab = (index: number, tab: DashboardCollectionTab) =>
    setTabs((prev) => prev.map((t, i) => (i === index ? tab : t)));
  const removeTab = (index: number) =>
    setTabs((prev) => prev.filter((_, i) => i !== index));
  const moveTab = (from: number, to: number) =>
    setTabs((prev) => {
      const next = [...prev];
      const [moved] = next.splice(from, 1);
      next.splice(to, 0, moved);
      return next;
    });

  const isFormValid = displayName.trim().length > 0;

  return (
    <Dialog
      fullWidth
      maxWidth="sm"
      onClose={isPending ? undefined : onClose}
      open={open}
    >
      <DialogTitle>
        {isEditing ? 'Edit Collection' : 'Create New Collection'}
      </DialogTitle>
      <DialogContent>
        {errorMsg && (
          <Alert severity="error" sx={{ mb: 2 }}>
            {errorMsg}
          </Alert>
        )}
        <TextField
          fullWidth
          label="Collection Name"
          margin="dense"
          onChange={(e) => setDisplayName(e.target.value)}
          required
          slotProps={{ htmlInput: { maxLength: MAX_COLLECTION_NAME_LENGTH } }}
          value={displayName}
        />
        <TextField
          fullWidth
          label="Description"
          margin="dense"
          multiline
          onChange={(e) => setDescription(e.target.value)}
          rows={2}
          slotProps={{
            htmlInput: { maxLength: MAX_COLLECTION_DESCRIPTION_LENGTH },
          }}
          value={description}
        />
        <Typography sx={{ mb: 1, mt: 2 }} variant="subtitle2">
          Dashboards ({tabs.length}/{MAX_COLLECTION_TABS})
        </Typography>
        <Box sx={{ display: 'flex', flexDirection: 'column', gap: 1.5 }}>
          {tabs.length === 0 && (
            <Typography color="text.secondary" variant="body2">
              No dashboards yet. Each dashboard you add becomes a tab.
            </Typography>
          )}
          {tabs.map((tab, index) => (
            <TabRow
              index={index}
              key={tab.dashboardState}
              onChange={(t) => updateTab(index, t)}
              onMove={moveTab}
              onRemove={() => removeTab(index)}
              tab={tab}
              total={tabs.length}
            />
          ))}
          <DashboardPicker
            disabled={tabs.length >= MAX_COLLECTION_TABS}
            excludedNames={tabNames}
            onPick={addTab}
          />
        </Box>
      </DialogContent>
      <DialogActions>
        <Button disabled={isPending} onClick={onClose}>
          Cancel
        </Button>
        <Button
          disabled={!isFormValid || isPending}
          onClick={() => onSubmit({ description, displayName, tabs })}
          variant="contained"
        >
          {isPending ? 'Saving...' : isEditing ? 'Save' : 'Create'}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
