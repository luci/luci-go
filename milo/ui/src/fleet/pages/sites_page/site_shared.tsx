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

import ChevronLeftIcon from '@mui/icons-material/ChevronLeft';
import ChevronRightIcon from '@mui/icons-material/ChevronRight';
import DeleteOutlineIcon from '@mui/icons-material/DeleteOutline';
import MoreVertIcon from '@mui/icons-material/MoreVert';
import OpenInNewIcon from '@mui/icons-material/OpenInNew';
import PhotoCameraOutlinedIcon from '@mui/icons-material/PhotoCameraOutlined';
import {
  Box,
  IconButton,
  Link,
  ListItemIcon,
  ListItemText,
  Menu,
  MenuItem,
  Tooltip,
  Typography,
} from '@mui/material';
import { SxProps, Theme } from '@mui/material/styles';
import { useState } from 'react';

import { AdminAccessRequiredDialog } from '@/fleet/components/actions/shared/admin_access_required_dialog';
import { HighlightCharacter } from '@/fleet/components/highlight_character';
import { StatusPill } from '@/fleet/components/status_pill/status_pill';
import { actionRowSx, iconButtonSx } from '@/fleet/theme/recipes';
import * as tk from '@/fleet/theme/tokens';
import { fuzzySubstring } from '@/fleet/utils/fuzzy_sort';
import { PhysicalSite } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { DeleteSiteDialog } from './delete_site_dialog';
import { SiteFormDialog, SitePhotosDialog } from './site_form_dialog';
import { getCampusMapsUrl, normalizeSiteImageUrl } from './site_helpers';
import { SiteCrudDialogsState } from './use_site_crud_dialogs';

const ctrlIconSx = { fontSize: tk.iconSizes.control } as const;
const tipProps = { disableInteractive: true } as const;
const colFlex = { display: 'flex', flexDirection: 'column' } as const;
const pillInnerSx = {
  ...actionRowSx,
  gap: 0.5,
  fontFamily: tk.fontFamilies.mono,
  color: tk.fleetColors.primary,
} as const;
const photoPillSx = {
  position: 'absolute',
  bottom: 8,
  right: 8,
  ...actionRowSx,
  flexWrap: 'nowrap',
  gap: 0.25,
  px: 0.5,
  height: tk.controlHeights.chip,
  borderRadius: tk.radii.pill,
  backgroundColor: tk.fleetColors.scrim,
  color: tk.fleetColors.onScrim,
} as const;
const scrimBtnBaseSx = {
  p: 0,
  color: tk.fleetColors.onScrim,
  '&:hover': { backgroundColor: tk.fleetColors.scrimHover },
  '&:focus-visible': {
    outline: `2px solid ${tk.fleetColors.onScrim}`,
    outlineOffset: -2,
  },
} as const;
const photoNavBtnSx = {
  ...scrimBtnBaseSx,
  width: tk.controlHeights.chipCompact,
  height: tk.controlHeights.chipCompact,
} as const;
const photoCountSx = {
  color: tk.fleetColors.onScrim,
  fontWeight: 500,
  px: 0.5,
  fontVariantNumeric: 'tabular-nums',
  userSelect: 'none',
} as const;
const carouselBaseSx = {
  position: 'relative',
  width: '100%',
  height: 172,
  overflow: 'hidden',
  backgroundColor: tk.fleetColors.surfaceTonal,
  display: 'flex',
  alignItems: 'center',
  justifyContent: 'center',
  flexShrink: 0,
} as const;
const photoImgSx = {
  position: 'absolute',
  inset: 0,
  width: '100%',
  height: '100%',
  objectFit: 'cover',
} as const;
const placeholderStackSx = {
  ...colFlex,
  alignItems: 'center',
  gap: 0.5,
  color: tk.fleetColors.textTertiary,
} as const;
const photoEditBtnSx = {
  ...scrimBtnBaseSx,
  position: 'absolute',
  top: 8,
  right: 8,
  width: tk.controlHeights.button,
  height: tk.controlHeights.button,
  backgroundColor: tk.fleetColors.scrim,
} as const;

export interface SitePhotoCarouselProps {
  readonly site: PhysicalSite;
  readonly onManagePhotos?: (site: PhysicalSite) => void;
  readonly sx?: SxProps<Theme>;
}

export const SitePhotoCarousel = ({
  site,
  onManagePhotos,
  sx,
}: SitePhotoCarouselProps) => {
  const urlsKey = (site.imageUrls ?? []).join('\n');
  const [carouselState, setCarouselState] = useState({
    key: urlsKey,
    idx: 0,
    failed: {} as Record<string, boolean>,
  });
  const photoIdx = carouselState.key === urlsKey ? carouselState.idx : 0;
  const failedUrls = carouselState.key === urlsKey ? carouselState.failed : {};
  const validUrls = [
    ...new Set(
      (site.imageUrls ?? [])
        .map(normalizeSiteImageUrl)
        .filter((u): u is string => u !== null && !failedUrls[u]),
    ),
  ];
  const safeIdx = validUrls.length > 0 ? photoIdx % validUrls.length : 0;
  const activeUrl = validUrls[safeIdx] ?? null;
  const stepPhoto = (d: number) =>
    setCarouselState((prev) => {
      const curFailed = prev.key === urlsKey ? prev.failed : {};
      const curValid = [
        ...new Set(
          (site.imageUrls ?? [])
            .map(normalizeSiteImageUrl)
            .filter((u): u is string => u !== null && !curFailed[u]),
        ),
      ];
      if (curValid.length === 0) return prev;
      const curIdx = (prev.key === urlsKey ? prev.idx : 0) % curValid.length;
      return {
        key: urlsKey,
        idx: (curIdx + d + curValid.length) % curValid.length,
        failed: curFailed,
      };
    });
  const markUrlFailed = (url: string) =>
    setCarouselState((prev) => ({
      key: urlsKey,
      idx: prev.key === urlsKey ? prev.idx : 0,
      failed: {
        ...(prev.key === urlsKey ? prev.failed : {}),
        [url]: true,
      },
    }));
  const boxSx: SxProps<Theme> = sx
    ? [carouselBaseSx, ...(Array.isArray(sx) ? sx : [sx])]
    : carouselBaseSx;

  if (!activeUrl) {
    return (
      <Box data-testid={`site-photo-placeholder-${site.id}`} sx={boxSx}>
        <Box sx={placeholderStackSx}>
          <PhotoCameraOutlinedIcon sx={{ fontSize: tk.iconSizes.inline }} />
          <Typography variant="caption" color="text.secondary">
            No facility photo
          </Typography>
          {onManagePhotos && (
            <Link
              component="button"
              type="button"
              variant="caption"
              underline="hover"
              aria-label={`Manage photos for ${site.name}`}
              onClick={() => onManagePhotos(site)}
              sx={{ fontWeight: 500 }}
            >
              Add photos
            </Link>
          )}
        </Box>
      </Box>
    );
  }

  return (
    <Box data-testid={`site-photo-carousel-${site.id}`} sx={boxSx}>
      {validUrls.map((url, idx) => (
        <Box
          key={url}
          component="img"
          src={url}
          alt={`${site.name} facility photo ${idx + 1}`}
          onError={() => markUrlFailed(url)}
          sx={{ ...photoImgSx, display: idx === safeIdx ? 'block' : 'none' }}
        />
      ))}
      {onManagePhotos && (
        <Tooltip {...tipProps} title="Manage facility photos">
          <IconButton
            size="small"
            aria-label={`Manage photos for ${site.name}`}
            onClick={() => onManagePhotos(site)}
            sx={photoEditBtnSx}
          >
            <PhotoCameraOutlinedIcon sx={{ fontSize: tk.fontSizes.caption }} />
          </IconButton>
        </Tooltip>
      )}
      {validUrls.length > 1 && (
        <Box sx={photoPillSx}>
          <IconButton
            size="small"
            aria-label={`Previous photo for ${site.name}`}
            onClick={() => stepPhoto(-1)}
            sx={photoNavBtnSx}
          >
            <ChevronLeftIcon sx={ctrlIconSx} />
          </IconButton>
          <Typography variant="caption" sx={photoCountSx}>
            {`${safeIdx + 1} / ${validUrls.length}`}
          </Typography>
          <IconButton
            size="small"
            aria-label={`Next photo for ${site.name}`}
            onClick={() => stepPhoto(1)}
            sx={photoNavBtnSx}
          >
            <ChevronRightIcon sx={ctrlIconSx} />
          </IconButton>
        </Box>
      )}
    </Box>
  );
};

export interface SiteCodeBadgeProps {
  readonly siteId: string;
  readonly searchQuery?: string;
}

export const SiteCodeBadge = ({ siteId, searchQuery }: SiteCodeBadgeProps) => {
  const trimmed = searchQuery?.trim() ?? '';
  const matchIdx = trimmed ? fuzzySubstring(trimmed, siteId)[1] : undefined;
  const campusMapsUrl = getCampusMapsUrl(siteId);
  const idBadge = (
    <HighlightCharacter
      variant="inherit"
      component="span"
      truncate="none"
      highlightVariant="background"
      highlightIndexes={matchIdx}
      sx={{ display: 'inline', fontFamily: tk.fontFamilies.mono }}
    >
      {siteId}
    </HighlightCharacter>
  );

  if (!campusMapsUrl) {
    return (
      <StatusPill tone="neutral" dot={false}>
        {idBadge}
      </StatusPill>
    );
  }
  return (
    <Tooltip title="Open in Campus Maps">
      <Link
        href={campusMapsUrl}
        target="_blank"
        rel="noopener noreferrer"
        underline="none"
        aria-label={`Open ${siteId} in Campus Maps`}
        sx={{ display: 'inline-flex', borderRadius: tk.radii.pill }}
      >
        <StatusPill tone="neutral" dot={false}>
          <Box component="span" sx={pillInnerSx}>
            {idBadge}
            <OpenInNewIcon sx={{ fontSize: tk.fontSizes.caption }} />
          </Box>
        </StatusPill>
      </Link>
    </Tooltip>
  );
};

export interface SiteMoreMenuProps {
  readonly site: PhysicalSite;
  readonly onDelete: (site: PhysicalSite) => void;
}

export const SiteMoreMenu = ({ site, onDelete }: SiteMoreMenuProps) => {
  const [menuAnchorEl, setMenuAnchorEl] = useState<HTMLElement | null>(null);
  const closeMenu = () => setMenuAnchorEl(null);
  return (
    <>
      <Tooltip {...tipProps} title={menuAnchorEl ? '' : 'More actions'}>
        <IconButton
          size="small"
          aria-label={`More actions for ${site.name}`}
          aria-haspopup="menu"
          aria-expanded={Boolean(menuAnchorEl)}
          onClick={(e) => setMenuAnchorEl(e.currentTarget)}
          sx={iconButtonSx}
        >
          <MoreVertIcon sx={ctrlIconSx} />
        </IconButton>
      </Tooltip>
      <Menu
        anchorEl={menuAnchorEl}
        open={Boolean(menuAnchorEl)}
        onClose={closeMenu}
        anchorOrigin={{ vertical: 'bottom', horizontal: 'right' }}
        transformOrigin={{ vertical: 'top', horizontal: 'right' }}
      >
        <MenuItem
          aria-label={`Delete ${site.name}`}
          onClick={() => {
            closeMenu();
            onDelete(site);
          }}
          sx={{ color: 'error.main' }}
        >
          <ListItemIcon>
            <DeleteOutlineIcon fontSize="small" color="error" />
          </ListItemIcon>
          <ListItemText disableTypography>Delete site</ListItemText>
        </MenuItem>
      </Menu>
    </>
  );
};

export interface SiteCrudDialogsProps {
  readonly sites: readonly PhysicalSite[];
  readonly crud: SiteCrudDialogsState;
}

export const SiteCrudDialogs = ({ sites, crud }: SiteCrudDialogsProps) => {
  const formKey =
    crud.editingSite?.id ?? (crud.isFormOpen ? 'create-open' : 'create-closed');
  return (
    <>
      <SiteFormDialog
        key={formKey}
        open={crud.isFormOpen}
        editingSite={crud.editingSite}
        existingSites={sites}
        isSaving={crud.isSaving}
        error={crud.saveError}
        onClose={crud.closeForm}
        onSave={crud.handleSaveSite}
      />
      <SitePhotosDialog
        key={crud.photosSite ? `photos-${crud.photosSite.id}` : 'photos-closed'}
        site={crud.photosSite}
        isSaving={crud.isSavingPhotos}
        error={crud.photosError}
        onClose={crud.closePhotosDialog}
        onSave={crud.handleSavePhotos}
      />
      <DeleteSiteDialog
        site={crud.deletingSite}
        isDeleting={crud.isDeleting}
        error={crud.deleteError}
        onClose={crud.closeDeleteDialog}
        onConfirmDelete={crud.handleConfirmDelete}
      />
      <AdminAccessRequiredDialog
        open={crud.isAdminDialogOpen}
        onClose={crud.closeAdminDialog}
      />
    </>
  );
};
