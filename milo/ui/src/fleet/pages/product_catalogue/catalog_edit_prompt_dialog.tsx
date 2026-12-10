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

import AutoAwesomeIcon from '@mui/icons-material/AutoAwesome';
import CheckIcon from '@mui/icons-material/Check';
import CloudUploadOutlinedIcon from '@mui/icons-material/CloudUploadOutlined';
import PhotoLibraryOutlinedIcon from '@mui/icons-material/PhotoLibraryOutlined';
import {
  Alert,
  Box,
  Button,
  CircularProgress,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Link,
  TextField,
  Typography,
} from '@mui/material';
import { useRef, useState } from 'react';

import { actionRowSx, tonalPanelSx } from '@/fleet/theme/recipes';
import {
  borders,
  controlHeights,
  fleetColors,
  fontFamilies,
  fontSizes,
  iconSizes,
  radii,
  statusTones,
} from '@/fleet/theme/tokens';

import {
  arePhotoListsEqual,
  CAPTAIN_FIN_CHAT_URL,
  MAX_PHOTOS_PER_ENTRY,
  buildJetskiPrefilledPromptUrl,
} from './catalog_edit_validation';
import {
  CatalogPhotoGalleryEditor,
  CatalogPhotoGalleryEditorProps,
} from './catalog_photo_gallery_editor';

const NOWRAP_ROW_SX = { ...actionRowSx, flexWrap: 'nowrap', gap: 1 } as const;
const DIVIDER_LINE_SX = { flex: 1, borderTop: borders.divider } as const;
const CONTROL_ICON_SX = { fontSize: iconSizes.control };
const HANDOFF_LINK_PROPS = {
  target: '_blank',
  rel: 'noopener noreferrer',
  sx: { fontWeight: 600 },
} as const;

const renderErrorCaption = (msg?: string, testId?: string) =>
  msg && (
    <Typography
      variant="caption"
      data-testid={testId}
      sx={{ color: statusTones.error.fg }}
    >
      {msg}
    </Typography>
  );

export interface CatalogPhotoEditDialogProps
  extends Omit<CatalogPhotoGalleryEditorProps, 'selectedIdx' | 'onSelectIdx'> {
  readonly open: boolean;
  readonly onClose: () => void;
  readonly onCopyPrompt: () => void;
  readonly copiedPrompt?: boolean;
  readonly prompt?: string;
  readonly isUploadingPhoto?: boolean;
  readonly photoUrlDraft: string;
  readonly photoInputError?: string;
  readonly photoUploadError?: string;
  readonly onPhotoUrlDraftChange: (value: string) => void;
  readonly onStagePhotoUrl: () => boolean;
  readonly onUploadPhotoFile?: (file: File) => Promise<boolean>;
  readonly onRetryBlockedUpload?: () => Promise<boolean>;
  readonly onResetPhotos: () => void;
}

export const CatalogPhotoEditDialog = ({
  open,
  onClose,
  onCopyPrompt,
  copiedPrompt = false,
  prompt = '',
  isUploadingPhoto = false,
  photoUrlDraft,
  photoInputError,
  photoUploadError,
  onPhotoUrlDraftChange,
  onStagePhotoUrl,
  onUploadPhotoFile,
  onRetryBlockedUpload,
  onResetPhotos,
  ...galleryProps
}: CatalogPhotoEditDialogProps) => {
  const { originalPhotos, stagedPhotos } = galleryProps;
  const [selectedIdx, setSelectedIdx] = useState(0);
  const [isDraggingOver, setIsDraggingOver] = useState(false);
  const fileInputRef = useRef<HTMLInputElement | null>(null);
  const hasPhotoChanges = !arePhotoListsEqual(originalPhotos, stagedPhotos);
  const canUploadMorePhotos =
    !isUploadingPhoto && stagedPhotos.length < MAX_PHOTOS_PER_ENTRY;
  const hasDimErrors = stagedPhotos.some(
    (u) => galleryProps.photoDimensionErrors[u] && !originalPhotos.includes(u),
  );
  const canSavePrompt = hasPhotoChanges && !hasDimErrors && !isUploadingPhoto;
  const SaveIcon = copiedPrompt ? CheckIcon : AutoAwesomeIcon;
  const uploadIcon = isUploadingPhoto ? (
    <CircularProgress size={iconSizes.control} color="inherit" />
  ) : (
    <CloudUploadOutlinedIcon sx={CONTROL_ICON_SX} />
  );

  const selectIfStaged = (ok: boolean) => {
    const next = stagedPhotos.length;
    if (ok && next < MAX_PHOTOS_PER_ENTRY) setSelectedIdx(next);
  };
  const runUpload = async (run: () => Promise<boolean>) => {
    if (canUploadMorePhotos) selectIfStaged(await run());
  };

  return (
    <Dialog
      open={open}
      onClose={onClose}
      maxWidth="md"
      fullWidth
      data-testid="catalog-photo-editor-panel"
      slotProps={{
        paper: { sx: { borderRadius: radii.md, border: borders.default } },
      }}
    >
      <DialogTitle sx={{ ...actionRowSx, py: 1.5, px: 2.5, gap: 1 }}>
        <PhotoLibraryOutlinedIcon
          sx={{ color: fleetColors.primary, fontSize: iconSizes.logo }}
        />
        <Typography
          variant="h6"
          component="span"
          sx={{
            fontFamily: fontFamilies.display,
            fontSize: fontSizes.title,
            fontWeight: 700,
            color: fleetColors.textPrimary,
          }}
        >
          Edit reference photos for {galleryProps.productCatalogId}
        </Typography>
      </DialogTitle>
      <DialogContent dividers sx={{ py: 2, px: 2.5, display: 'grid', gap: 2 }}>
        {copiedPrompt && (
          <Alert severity="success" data-testid="handoff-guidance">
            <Typography variant="body2" sx={{ fontSize: fontSizes.label }}>
              <strong>
                Copied prompt for {galleryProps.productCatalogId}!
              </strong>{' '}
              Paste into{' '}
              <Link
                href={CAPTAIN_FIN_CHAT_URL}
                data-testid="open-captain-fin-btn"
                {...HANDOFF_LINK_PROPS}
              >
                @Captain Fin
              </Link>{' '}
              or{' '}
              <Link
                href={buildJetskiPrefilledPromptUrl(prompt)}
                data-testid="open-in-jetski-btn"
                {...HANDOFF_LINK_PROPS}
              >
                Jetski
              </Link>{' '}
              to create the CL.
            </Typography>
            {prompt && (
              <pre
                data-testid="generated-catalog-prompt"
                style={{ display: 'none' }}
              >
                {prompt}
              </pre>
            )}
          </Alert>
        )}
        <Box
          sx={{
            display: 'grid',
            gridTemplateColumns: { xs: '1fr', md: '360px 1fr' },
            gap: 2.5,
            alignItems: 'start',
          }}
        >
          <CatalogPhotoGalleryEditor
            {...galleryProps}
            selectedIdx={selectedIdx}
            onSelectIdx={setSelectedIdx}
          />
          <Box sx={{ ...tonalPanelSx, p: 2, display: 'grid', gap: 1.5 }}>
            <Typography
              variant="subtitle2"
              sx={{ fontSize: fontSizes.label, fontWeight: 600 }}
            >
              Add photo
            </Typography>
            {onUploadPhotoFile && (
              <>
                <Box
                  data-testid="upload-photo-dropzone"
                  onDragOver={(e) => {
                    e.preventDefault();
                    if (canUploadMorePhotos) setIsDraggingOver(true);
                    else if (e.dataTransfer) e.dataTransfer.dropEffect = 'none';
                  }}
                  onDragLeave={(e) => {
                    const t = e.relatedTarget;
                    if (!(t instanceof Node) || !e.currentTarget.contains(t)) {
                      setIsDraggingOver(false);
                    }
                  }}
                  onDrop={(e) => {
                    e.preventDefault();
                    setIsDraggingOver(false);
                    const f = e.dataTransfer?.files?.[0];
                    if (f) void runUpload(() => onUploadPhotoFile(f));
                  }}
                  sx={{
                    border: isDraggingOver
                      ? `2px dashed ${fleetColors.primary}`
                      : `1px dashed ${fleetColors.borderEmphasis}`,
                    borderRadius: radii.md,
                    p: 2,
                    backgroundColor: isDraggingOver
                      ? fleetColors.primaryContainer
                      : fleetColors.surface,
                    textAlign: 'center',
                    display: 'grid',
                    justifyItems: 'center',
                    gap: 0.75,
                  }}
                >
                  <input
                    ref={fileInputRef}
                    type="file"
                    accept="image/png,image/jpeg,image/webp"
                    onChange={(e) => {
                      const f = e.target.files?.[0];
                      if (f) void runUpload(() => onUploadPhotoFile(f));
                      e.target.value = '';
                    }}
                    data-testid="upload-photo-file-input"
                    style={{ display: 'none' }}
                  />
                  <Button
                    variant="contained"
                    size="small"
                    disabled={!canUploadMorePhotos}
                    onClick={() => fileInputRef.current?.click()}
                    startIcon={uploadIcon}
                    data-testid="upload-photo-file-btn"
                  >
                    {isUploadingPhoto ? 'Uploading photo...' : 'Upload photo'}
                  </Button>
                  <Typography variant="caption" color="text.secondary">
                    or drag and drop PNG, JPG, or WebP (min 220×140 px, max 5
                    MB)
                  </Typography>
                </Box>
                {photoUploadError && (
                  <Box sx={{ ...actionRowSx, gap: 1 }}>
                    {renderErrorCaption(photoUploadError, 'photo-upload-error')}
                    {onRetryBlockedUpload && (
                      <Button
                        variant="text"
                        size="small"
                        disabled={!canUploadMorePhotos}
                        onClick={() => void runUpload(onRetryBlockedUpload)}
                        data-testid="retry-blocked-upload-btn"
                        sx={{ minWidth: 0, px: 0.75, py: 0, flexShrink: 0 }}
                      >
                        Sign in &amp; retry
                      </Button>
                    )}
                  </Box>
                )}
                <Box sx={NOWRAP_ROW_SX}>
                  <Box sx={DIVIDER_LINE_SX} aria-hidden="true" />
                  <Typography
                    variant="caption"
                    sx={{ color: fleetColors.textTertiary }}
                  >
                    or paste an image link
                  </Typography>
                  <Box sx={DIVIDER_LINE_SX} aria-hidden="true" />
                </Box>
              </>
            )}
            <Box sx={NOWRAP_ROW_SX}>
              <TextField
                size="small"
                fullWidth
                disabled={isUploadingPhoto}
                placeholder="Paste image URL (http://screen/... or https://...)"
                value={photoUrlDraft}
                error={Boolean(photoInputError)}
                onChange={(e) => onPhotoUrlDraftChange(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    selectIfStaged(onStagePhotoUrl());
                  }
                }}
                sx={{ backgroundColor: fleetColors.surface }}
                slotProps={{ htmlInput: { 'data-testid': 'photo-url-input' } }}
              />
              <Button
                variant="outlined"
                size="small"
                disabled={isUploadingPhoto}
                onClick={() => selectIfStaged(onStagePhotoUrl())}
                data-testid="add-photo-url-btn"
                sx={{ height: controlHeights.input, px: 2, flexShrink: 0 }}
              >
                Add
              </Button>
            </Box>
            {renderErrorCaption(photoInputError)}
          </Box>
        </Box>
      </DialogContent>
      <DialogActions
        sx={{
          ...actionRowSx,
          px: 2.5,
          py: 1.5,
          justifyContent: 'space-between',
        }}
      >
        <Box sx={{ ...actionRowSx, gap: 1.5 }}>
          {hasPhotoChanges && (
            <Button
              variant="text"
              size="small"
              color="inherit"
              disabled={isUploadingPhoto}
              onClick={() => {
                onResetPhotos();
                setSelectedIdx(0);
              }}
              data-testid="reset-staged-photos-btn"
            >
              Reset photos
            </Button>
          )}
          <Typography variant="caption" color="text.secondary">
            Copy a prompt for @Captain Fin or Jetski to save.
          </Typography>
        </Box>
        <Box sx={actionRowSx}>
          <Button
            variant="outlined"
            size="small"
            onClick={onClose}
            data-testid="keep-editing-photos-btn"
          >
            Close
          </Button>
          <Button
            variant="contained"
            size="small"
            color={copiedPrompt ? 'success' : 'primary'}
            disabled={!canSavePrompt}
            onClick={onCopyPrompt}
            startIcon={<SaveIcon sx={CONTROL_ICON_SX} />}
            data-testid="save-photos-by-prompt-btn"
          >
            {copiedPrompt ? 'Copied prompt!' : 'Copy prompt to save'}
          </Button>
        </Box>
      </DialogActions>
    </Dialog>
  );
};
