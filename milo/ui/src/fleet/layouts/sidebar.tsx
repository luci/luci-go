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

import LaunchIcon from '@mui/icons-material/Launch';
import { Chip, styled, Tooltip } from '@mui/material';
import MuiDrawer from '@mui/material/Drawer';
import MaterialLink from '@mui/material/Link';
import List from '@mui/material/List';
import ListItem from '@mui/material/ListItem';
import ListItemButton from '@mui/material/ListItemButton';
import ListItemIcon from '@mui/material/ListItemIcon';
import ListItemText from '@mui/material/ListItemText';
import ListSubheader from '@mui/material/ListSubheader';
import Toolbar from '@mui/material/Toolbar';
import { Fragment, useMemo } from 'react';
import { Link, useLocation } from 'react-router';

import { useFeatureFlag } from '@/common/feature_flags';
import {
  ValidPlatform,
  isAdminTasksSupportedPlatform,
} from '@/fleet/constants/paths';
import { enableAndroidHealth } from '@/fleet/features';
import { shellBackdropSx } from '@/fleet/theme/recipes';
import { fleetColors } from '@/fleet/theme/tokens';
import { Platform } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { usePendingAdminTasksCount } from '../hooks/use_pending_admin_tasks';

import { DRAWER_WIDTH, MAX_BADGE_COUNT } from './constants';
import { generateSidebarSections } from './sidebar_sections';

const Drawer = styled(MuiDrawer)(({ theme, open }) => ({
  width: 0,
  transition: theme.transitions.create('width', {
    easing: theme.transitions.easing.sharp,
    duration: theme.transitions.duration.leavingScreen,
  }),
  ...(open && {
    transition: theme.transitions.create('width', {
      easing: theme.transitions.easing.easeOut,
      duration: theme.transitions.duration.enteringScreen,
    }),
    width: `${DRAWER_WIDTH}px`,
  }),
}));

export const Sidebar = ({
  open,
  platform,
  routePlatform,
}: {
  open: boolean;
  platform: ValidPlatform;
  routePlatform?: Platform | null;
}) => {
  const location = useLocation();
  const isAdminTasksEnabled = isAdminTasksSupportedPlatform(platform);
  const pendingAdminTasksCount = usePendingAdminTasksCount({
    enabled: isAdminTasksEnabled,
  });
  const isAndroidHealthEnabled = useFeatureFlag(enableAndroidHealth);
  const sidebarSections = useMemo(() => {
    return generateSidebarSections(
      platform,
      pendingAdminTasksCount,
      {
        isAndroidHealthEnabled,
      },
      routePlatform,
    );
  }, [platform, pendingAdminTasksCount, isAndroidHealthEnabled, routePlatform]);

  return (
    <Drawer
      sx={{
        position: 'relative',
        height: '100%',
        // Double-ampersand ensures `shellBackdropSx` applies uniformly behind
        // every nav row inside the MUI Drawer paper.
        '&& .MuiDrawer-paper': {
          width: DRAWER_WIDTH,
          boxSizing: 'border-box',
          height: 'min(100vh, 100%)',
          position: 'sticky',
          top: '0px',
          ...shellBackdropSx,
        },
        '& .MuiListSubheader-root': {
          ...shellBackdropSx,
        },
      }}
      variant="persistent"
      anchor="left"
      open={open}
      role="complementary"
    >
      <Toolbar
        variant="dense"
        sx={{ minHeight: 64, height: 64, flexShrink: 0 }}
      />
      <List sx={{ mb: '40px', pt: 0 }}>
        {sidebarSections.map((sidebarSection) => (
          <Fragment key={sidebarSection.title}>
            {sidebarSection.title && (
              <ListSubheader>{sidebarSection.title}</ListSubheader>
            )}
            {sidebarSection.pages.map((sidebarPage) => {
              const button = (
                <ListItemButton
                  sx={{
                    mx: 1,
                    px: 1.5,
                    borderRadius: '20px',
                    '&.Mui-selected': {
                      backgroundColor: fleetColors.navSelected,
                      color: fleetColors.onNavSelected,
                      '& .MuiListItemIcon-root': {
                        color: fleetColors.onNavSelected,
                      },
                      '& .MuiListItemText-primary': {
                        fontWeight: 500,
                      },
                      '&:hover': {
                        backgroundColor: fleetColors.navSelectedHover,
                      },
                    },
                  }}
                  selected={sidebarPage.url.split('?')[0] === location.pathname}
                  component={sidebarPage.external ? MaterialLink : Link}
                  to={sidebarPage.url}
                  target={sidebarPage.external ? '_blank' : ''}
                  disabled={sidebarPage.disabled}
                >
                  <ListItemIcon sx={{ minWidth: 0, mr: 1 }}>
                    {sidebarPage.icon}
                  </ListItemIcon>

                  <ListItemText primary={sidebarPage.label} />

                  {typeof sidebarPage.badgeCount === 'number' &&
                    sidebarPage.badgeCount > 0 && (
                      <Chip
                        label={
                          sidebarPage.badgeCount > MAX_BADGE_COUNT
                            ? `${MAX_BADGE_COUNT}+`
                            : sidebarPage.badgeCount
                        }
                        aria-label={
                          sidebarPage.badgeAriaLabel ||
                          `${sidebarPage.badgeCount} ${sidebarPage.label}`
                        }
                        size="small"
                        color="primary"
                        sx={{
                          height: 20,
                          fontSize: '0.75rem',
                          fontWeight: 600,
                          ml: 1,
                        }}
                      />
                    )}

                  {sidebarPage.external && (
                    <ListItemIcon sx={{ minWidth: 0, mr: 1 }}>
                      <LaunchIcon color="inherit" />
                    </ListItemIcon>
                  )}
                </ListItemButton>
              );

              return (
                <ListItem
                  dense
                  key={sidebarPage.url}
                  disablePadding
                  sx={{ display: 'block' }}
                >
                  {sidebarPage.tooltip ? (
                    <Tooltip
                      title={sidebarPage.tooltip}
                      placement="right"
                      arrow
                    >
                      <span style={{ display: 'block' }}>{button}</span>
                    </Tooltip>
                  ) : (
                    button
                  )}
                </ListItem>
              );
            })}
          </Fragment>
        ))}
      </List>
    </Drawer>
  );
};
