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

import ArrowDropDownIcon from '@mui/icons-material/ArrowDropDown';
import CheckIcon from '@mui/icons-material/Check';
import PlaceIcon from '@mui/icons-material/Place';
import SettingsOutlinedIcon from '@mui/icons-material/SettingsOutlined';
import {
  Box,
  Button,
  Divider,
  ListItemIcon,
  Menu,
  MenuItem,
  Tooltip,
  Typography,
} from '@mui/material';
import { useMemo, useState } from 'react';
import { Link as RouterLink } from 'react-router';

import { StatusPill } from '@/fleet/components/status_pill/status_pill';
import { SITES_PATH } from '@/fleet/constants/paths';
import { borders, fleetColors, iconSizes, radii } from '@/fleet/theme/tokens';

export interface RepairSiteOption {
  readonly id: string;
  readonly displayName: string;
  readonly brokenCount?: number | null;
  readonly subtitle?: string;
}

export interface RepairSiteSelectorProps {
  value: string;
  options: readonly RepairSiteOption[];
  onChange: (siteId: string) => void;
  allSitesLabel?: string;
  allSitesSubtitle?: string;
  allSitesBrokenCount?: number | null;
  includeAllSites?: boolean;
  selectedPrefix?: string;
  tooltip?: string;
  showManageSitesLink?: boolean;
  manageSitesTo?: string;
  triggerTestId?: string;
  optionTestIdPrefix?: string;
  manageSitesTestId?: string;
  ariaLabel?: string;
}

const siteMenuItemSx = {
  borderRadius: radii.sm,
  py: 0.75,
  px: 1.25,
  mb: 0.25,
  gap: 1,
  fontVariantNumeric: 'tabular-nums',
  '&.Mui-selected': {
    backgroundColor: fleetColors.primaryContainer,
    color: fleetColors.primary,
    '&:hover': {
      backgroundColor: fleetColors.primaryContainerHover,
    },
  },
} as const;

const checkSlotSx = {
  width: iconSizes.control,
  flexShrink: 0,
  display: 'inline-flex',
  alignItems: 'center',
  justifyContent: 'center',
} as const;

export const RepairSiteSelector = ({
  value,
  options,
  onChange,
  allSitesLabel = 'All sites',
  allSitesSubtitle,
  allSitesBrokenCount = null,
  includeAllSites = true,
  selectedPrefix = 'Site',
  tooltip,
  showManageSitesLink = true,
  manageSitesTo = SITES_PATH,
  triggerTestId = 'repair-site-select',
  optionTestIdPrefix = 'repair-site-option',
  manageSitesTestId = 'repair-manage-sites-link',
  ariaLabel,
}: RepairSiteSelectorProps) => {
  const [anchorEl, setAnchorEl] = useState<HTMLElement | null>(null);
  const close = () => setAnchorEl(null);
  const pick = (id: string) => {
    onChange(id);
    close();
  };

  const menuOptions = useMemo(() => {
    const siteItems = options.filter((o) => o.id !== '');
    if (!includeAllSites) return siteItems;
    const existingAll = options.find((o) => o.id === '');
    const allItem: RepairSiteOption = existingAll
      ? {
          ...existingAll,
          displayName: existingAll.displayName || allSitesLabel,
          subtitle: existingAll.subtitle ?? allSitesSubtitle,
          brokenCount: existingAll.brokenCount ?? allSitesBrokenCount,
        }
      : {
          id: '',
          displayName: allSitesLabel,
          subtitle: allSitesSubtitle,
          brokenCount: allSitesBrokenCount,
        };
    return [allItem, ...siteItems];
  }, [
    allSitesBrokenCount,
    allSitesLabel,
    allSitesSubtitle,
    includeAllSites,
    options,
  ]);

  const triggerButton = (
    <Button
      variant="toolbar"
      onClick={(e) => setAnchorEl(e.currentTarget)}
      startIcon={<PlaceIcon />}
      endIcon={<ArrowDropDownIcon />}
      aria-haspopup="menu"
      aria-expanded={Boolean(anchorEl)}
      aria-label={ariaLabel}
      data-testid={triggerTestId}
    >
      {value ? `${selectedPrefix}: ${value}` : allSitesLabel}
    </Button>
  );

  return (
    <>
      {tooltip ? (
        <Tooltip title={anchorEl ? '' : tooltip}>{triggerButton}</Tooltip>
      ) : (
        triggerButton
      )}
      <Menu
        anchorEl={anchorEl}
        open={Boolean(anchorEl)}
        onClose={close}
        anchorOrigin={{ vertical: 'bottom', horizontal: 'right' }}
        transformOrigin={{ vertical: 'top', horizontal: 'right' }}
        slotProps={{
          paper: {
            elevation: 2,
            sx: {
              mt: 0.75,
              border: borders.default,
              minWidth: 280,
              maxHeight: 360,
            },
          },
          list: { sx: { p: 0.75 } },
        }}
      >
        {menuOptions.map((o) => {
          const selected = o.id === value;
          const hasCount =
            o.brokenCount !== null && o.brokenCount !== undefined;
          return (
            <MenuItem
              key={o.id || '__all__'}
              selected={selected}
              data-testid={`${optionTestIdPrefix}-${o.id || 'all'}`}
              sx={siteMenuItemSx}
              onClick={() => pick(o.id)}
            >
              <ListItemIcon sx={{ minWidth: 24 }}>
                <PlaceIcon
                  sx={{
                    fontSize: iconSizes.control,
                    color: selected
                      ? fleetColors.primary
                      : fleetColors.textSecondary,
                  }}
                />
              </ListItemIcon>
              <Box sx={{ flex: 1, minWidth: 0 }}>
                <Box
                  component="span"
                  sx={{
                    display: 'block',
                    whiteSpace: 'nowrap',
                    overflow: 'hidden',
                    textOverflow: 'ellipsis',
                    fontWeight: selected ? 600 : 500,
                    color: selected
                      ? fleetColors.primary
                      : fleetColors.textPrimary,
                  }}
                >
                  {o.displayName}
                </Box>
                {o.subtitle && (
                  <Typography
                    variant="caption"
                    sx={{
                      display: 'block',
                      color: fleetColors.textTertiary,
                    }}
                  >
                    {o.subtitle}
                  </Typography>
                )}
              </Box>
              {hasCount &&
                (o.brokenCount! > 0 ? (
                  <StatusPill tone="error" dot={false} size="compact">
                    {`${o.brokenCount!.toLocaleString()} broken`}
                  </StatusPill>
                ) : (
                  <Typography
                    variant="caption"
                    sx={{
                      color: fleetColors.textTertiary,
                      fontVariantNumeric: 'tabular-nums',
                      whiteSpace: 'nowrap',
                      px: 1.25,
                    }}
                  >
                    0 broken
                  </Typography>
                ))}
              <Box component="span" sx={checkSlotSx}>
                {selected && (
                  <CheckIcon
                    sx={{
                      fontSize: iconSizes.control,
                      color: fleetColors.primary,
                    }}
                  />
                )}
              </Box>
            </MenuItem>
          );
        })}
        {showManageSitesLink && <Divider sx={{ my: 0.5 }} />}
        {showManageSitesLink && (
          <MenuItem
            component={RouterLink}
            to={manageSitesTo}
            onClick={close}
            data-testid={manageSitesTestId}
            sx={{
              borderRadius: radii.sm,
              py: 0.625,
              px: 1.25,
              gap: 1,
              color: fleetColors.textSecondary,
            }}
          >
            <ListItemIcon sx={{ minWidth: 24 }}>
              <SettingsOutlinedIcon
                sx={{
                  fontSize: iconSizes.control,
                  color: fleetColors.textSecondary,
                }}
              />
            </ListItemIcon>
            Manage sites
          </MenuItem>
        )}
      </Menu>
    </>
  );
};
