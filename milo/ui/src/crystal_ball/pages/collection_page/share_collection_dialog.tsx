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

import { ContentCopy as ContentCopyIcon } from '@mui/icons-material';
import {
  Alert,
  Box,
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  IconButton,
  InputAdornment,
  Switch,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material';
import { useEffect, useState } from 'react';

import { useGetDashboardState } from '@/crystal_ball/hooks/use_dashboard_state_api';
import { CRYSTAL_BALL_ROUTES } from '@/crystal_ball/routes';
import {
  extractIdFromName,
  isNotFoundOrForbiddenError,
  retryUnlessNotFoundOrForbidden,
} from '@/crystal_ball/utils';
import {
  DashboardCollection,
  DashboardCollectionTab,
} from '@/proto/go.chromium.org/luci/crystal_ball/api/perf_service.pb';

/**
 * Props for {@link ShareCollectionDialog}.
 */
export interface ShareCollectionDialogProps {
  /** The collection being shared. */
  readonly collection: DashboardCollection;
  /** Error to show, for example from a failed save. */
  readonly errorMsg?: string;
  /** Whether the parent is saving. */
  readonly isPending?: boolean;
  /** Called with the new visibility when the user applies a change. */
  readonly onApply: (publiclyViewable: boolean) => void;
  /** Called when the dialog is dismissed. */
  readonly onClose: () => void;
  /** Whether the dialog is open. */
  readonly open: boolean;
}

/**
 * Lists a tab's dashboard unless it is known to be public and live, since
 * viewers of a public collection may not be able to open it. Renders nothing
 * for public dashboards.
 */
function PrivateDashboardItem({ tab }: { tab: DashboardCollectionTab }) {
  const {
    data: dashboard,
    error,
    isPending,
  } = useGetDashboardState(
    { name: tab.dashboardState },
    { retry: retryUnlessNotFoundOrForbidden },
  );
  const label =
    tab.displayName ||
    dashboard?.displayName ||
    extractIdFromName(tab.dashboardState);
  let note = '';
  if (isNotFoundOrForbiddenError(error)) {
    note = " (you can't see this dashboard)";
  } else if (error) {
    note = " (couldn't check this dashboard)";
  } else if (isPending) {
    note = ' (checking…)';
  } else if (dashboard?.deleteTime) {
    note = ' (deleted)';
  } else if (dashboard?.isPublic) {
    return null;
  }
  return (
    <li>
      {label}
      {note}
    </li>
  );
}

/**
 * Dialog that copies a link to a collection and lets its owner make it
 * viewable by anyone.
 */
export function ShareCollectionDialog({
  collection,
  errorMsg = '',
  isPending = false,
  onApply,
  onClose,
  open,
}: ShareCollectionDialogProps) {
  const [copied, setCopied] = useState(false);
  // The API returns raw proto JSON, which omits `false`.
  const isPublicStored = Boolean(collection.publiclyViewable);
  const [draftIsPublic, setDraftIsPublic] = useState(isPublicStored);
  const url = new URL(
    CRYSTAL_BALL_ROUTES.COLLECTION_DETAIL(extractIdFromName(collection.name)),
    window.location.origin,
  ).href;
  const tabs = collection.collectionContent?.tabs ?? [];

  useEffect(() => {
    if (open) setDraftIsPublic(isPublicStored);
  }, [open, isPublicStored, collection.name]);

  useEffect(() => {
    if (!copied) return;
    const timer = setTimeout(() => setCopied(false), 2000);
    return () => clearTimeout(timer);
  }, [copied]);

  return (
    <Dialog
      fullWidth
      maxWidth="xs"
      onClose={isPending ? undefined : onClose}
      open={open}
    >
      <DialogTitle>Share Collection</DialogTitle>
      <DialogContent>
        <Box sx={{ display: 'flex', flexDirection: 'column', gap: 2, pt: 1 }}>
          {errorMsg && <Alert severity="error">{errorMsg}</Alert>}
          <TextField
            fullWidth
            label="Link to this collection"
            size="small"
            slotProps={{
              input: {
                endAdornment: (
                  <InputAdornment position="end">
                    <Tooltip title={copied ? 'Copied!' : 'Copy to clipboard'}>
                      <IconButton
                        aria-label="Copy link"
                        edge="end"
                        onClick={() => {
                          void navigator.clipboard.writeText(url);
                          setCopied(true);
                        }}
                        size="small"
                      >
                        <ContentCopyIcon fontSize="small" />
                      </IconButton>
                    </Tooltip>
                  </InputAdornment>
                ),
                readOnly: true,
              },
            }}
            value={url}
          />
          <Box sx={{ borderColor: 'divider', borderTop: '1px solid', pt: 1 }}>
            <FormControlLabel
              control={
                <Switch
                  checked={draftIsPublic}
                  disabled={isPending}
                  onChange={(e) => setDraftIsPublic(e.target.checked)}
                  size="small"
                />
              }
              label={
                <Box>
                  <Typography variant="body2">Public Access</Typography>
                  <Typography color="text.secondary" variant="caption">
                    Anyone with the link can view the collection
                  </Typography>
                </Box>
              }
            />
          </Box>
          {draftIsPublic && tabs.length > 0 && (
            <Alert
              severity="info"
              sx={{ '&:has(ul:empty)': { display: 'none' } }}
            >
              Viewers also need access to each dashboard. These dashboards may
              not be visible to everyone:
              <Box component="ul" sx={{ m: 0, pl: 2.5 }}>
                {tabs.map((tab) => (
                  <PrivateDashboardItem key={tab.dashboardState} tab={tab} />
                ))}
              </Box>
            </Alert>
          )}
        </Box>
      </DialogContent>
      <DialogActions>
        <Button disabled={isPending} onClick={onClose}>
          Cancel
        </Button>
        <Button
          disabled={draftIsPublic === isPublicStored || isPending}
          onClick={() => onApply(draftIsPublic)}
          variant="contained"
        >
          {isPending ? 'Saving...' : 'Apply Changes'}
        </Button>
      </DialogActions>
    </Dialog>
  );
}
