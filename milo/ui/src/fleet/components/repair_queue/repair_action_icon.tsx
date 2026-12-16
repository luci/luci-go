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

import AutorenewIcon from '@mui/icons-material/Autorenew';
import BatteryChargingFullIcon from '@mui/icons-material/BatteryChargingFull';
import CableIcon from '@mui/icons-material/Cable';
import CheckIcon from '@mui/icons-material/Check';
import CloseIcon from '@mui/icons-material/Close';
import DeveloperBoardIcon from '@mui/icons-material/DeveloperBoard';
import DeveloperModeIcon from '@mui/icons-material/DeveloperMode';
import DnsIcon from '@mui/icons-material/Dns';
import HeadphonesIcon from '@mui/icons-material/Headphones';
import HealingIcon from '@mui/icons-material/Healing';
import LaptopChromebookIcon from '@mui/icons-material/LaptopChromebook';
import MemoryIcon from '@mui/icons-material/Memory';
import MouseIcon from '@mui/icons-material/Mouse';
import OutletIcon from '@mui/icons-material/Outlet';
import PowerIcon from '@mui/icons-material/Power';
import RemoveCircleOutlineIcon from '@mui/icons-material/RemoveCircleOutline';
import SecurityIcon from '@mui/icons-material/Security';
import SettingsEthernetIcon from '@mui/icons-material/SettingsEthernet';
import SettingsInputComponentIcon from '@mui/icons-material/SettingsInputComponent';
import SettingsInputHdmiIcon from '@mui/icons-material/SettingsInputHdmi';
import StorageIcon from '@mui/icons-material/Storage';
import SwapHorizIcon from '@mui/icons-material/SwapHoriz';
import SwapVertIcon from '@mui/icons-material/SwapVert';
import SystemUpdateAltIcon from '@mui/icons-material/SystemUpdateAlt';
import UploadIcon from '@mui/icons-material/Upload';
import UsbIcon from '@mui/icons-material/Usb';
import WifiIcon from '@mui/icons-material/Wifi';
import { Box, SvgIconProps, Tooltip } from '@mui/material';
import { ComponentType } from 'react';

import {
  fleetColors,
  fontSizes,
  iconSizes,
  radii,
  toneColors,
} from '@/fleet/theme/tokens';
import { RepairActionType } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

import { ChameleonIcon } from './chameleon_icon';

type OperationBadgeKind =
  | 'cycle'
  | 'replug'
  | 'swap'
  | 'flash'
  | 'verify'
  | 'decom';

interface OperationBadge {
  readonly kind: OperationBadgeKind;
  readonly shortLabel: string;
  readonly label: string;
  readonly color: string;
  readonly icon: ComponentType<SvgIconProps>;
}

const OPERATION_BADGES: readonly OperationBadge[] = [
  {
    kind: 'cycle',
    shortLabel: 'Cycle',
    label: 'Power Cycle / Reboot',
    color: toneColors.warning.accent,
    icon: AutorenewIcon,
  },
  {
    kind: 'replug',
    shortLabel: 'Unplug',
    label: 'Unplug & Replug',
    color: toneColors.info.accent,
    icon: SwapVertIcon,
  },
  {
    kind: 'swap',
    shortLabel: 'Swap',
    label: 'Swap Hardware',
    color: toneColors.special.accent,
    icon: SwapHorizIcon,
  },
  {
    kind: 'flash',
    shortLabel: 'Flash',
    label: 'Flash / Reimage',
    color: toneColors.caution.onContainer,
    icon: UploadIcon,
  },
  {
    kind: 'verify',
    shortLabel: 'Verify',
    label: 'Verify / Run Task',
    color: toneColors.success.accent,
    icon: CheckIcon,
  },
  {
    kind: 'decom',
    shortLabel: 'Decom',
    label: 'Decom / RMA',
    color: toneColors.error.accent,
    icon: CloseIcon,
  },
];

const OPERATION_BADGE_BY_KIND: Record<OperationBadgeKind, OperationBadge> =
  Object.fromEntries(OPERATION_BADGES.map((b) => [b.kind, b])) as Record<
    OperationBadgeKind,
    OperationBadge
  >;

interface ActionIconSpec {
  readonly subject: ComponentType<SvgIconProps>;
  readonly badge: OperationBadgeKind;
}

type KnownRepairActionType = Exclude<
  RepairActionType,
  RepairActionType.REPAIR_ACTION_TYPE_UNSPECIFIED
>;

const ACTION_ICON_SPECS: Record<KnownRepairActionType, ActionIconSpec> = {
  // Power & Battery
  [RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_DUT_MANUAL]: {
    subject: LaptopChromebookIcon,
    badge: 'cycle',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_BATTERY_DISCONNECT_DRAIN]: {
    subject: BatteryChargingFullIcon,
    badge: 'cycle',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_CHARGER_PSU_SWAP]: {
    subject: PowerIcon,
    badge: 'swap',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_RPM_PDU]: {
    subject: OutletIcon,
    badge: 'cycle',
  },

  // Servo & Debug
  [RepairActionType.REPAIR_ACTION_TYPE_SERVO_POWER_CYCLE_REPLUG]: {
    subject: CableIcon,
    badge: 'replug',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_SERVO_RESTART_SERVOD]: {
    subject: CableIcon,
    badge: 'cycle',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_SERVO_FW_UPDATE_CCD]: {
    subject: CableIcon,
    badge: 'flash',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_SERVO_HARDWARE_SWAP]: {
    subject: CableIcon,
    badge: 'swap',
  },

  // Cables & Ports
  [RepairActionType.REPAIR_ACTION_TYPE_USB_HUB_POWER_CYCLE_SWAP]: {
    subject: UsbIcon,
    badge: 'cycle',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_CABLE_USB_TYPEC_REPLUG_SWAP]: {
    subject: UsbIcon,
    badge: 'swap',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_CABLE_HDMI_DISPLAY_REPLUG_SWAP]: {
    subject: SettingsInputHdmiIcon,
    badge: 'swap',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_CABLE_ETHERNET_DONGLE_SWAP]: {
    subject: SettingsEthernetIcon,
    badge: 'swap',
  },

  // OS & Firmware
  [RepairActionType.REPAIR_ACTION_TYPE_FLASH_EC_FIRMWARE]: {
    subject: SettingsInputComponentIcon,
    badge: 'flash',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_FLASH_AP_BIOS_FIRMWARE]: {
    subject: DeveloperBoardIcon,
    badge: 'flash',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_REIMAGE_OS_REMOTE_SWARMING]: {
    subject: SystemUpdateAltIcon,
    badge: 'flash',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_REIMAGE_OS_RECOVERY_USB]: {
    subject: UsbIcon,
    badge: 'flash',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_RMA_SHIM_FACTORY_RESET]: {
    subject: SecurityIcon,
    badge: 'flash',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_MALLET_RECOVERY_PLAN]: {
    subject: HealingIcon,
    badge: 'verify',
  },

  // Labstation & Net
  [RepairActionType.REPAIR_ACTION_TYPE_LABSTATION_REBOOT_POWERCYCLE]: {
    subject: DnsIcon,
    badge: 'cycle',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_NETWORK_SWITCH_DHCP_IP_FIX]: {
    subject: SettingsEthernetIcon,
    badge: 'replug',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_LABSTATION_UPDATE_REPAIR]: {
    subject: DnsIcon,
    badge: 'flash',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_ANDROID_ADB_DEVMODE_CONFIG]: {
    subject: DeveloperModeIcon,
    badge: 'verify',
  },

  // DUT HW Swap
  [RepairActionType.REPAIR_ACTION_TYPE_HW_SWAP_SSD_STORAGE]: {
    subject: StorageIcon,
    badge: 'swap',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_HW_SWAP_WIFI_NIC_MODULE]: {
    subject: WifiIcon,
    badge: 'swap',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_HW_SWAP_BATTERY]: {
    subject: BatteryChargingFullIcon,
    badge: 'swap',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_HW_SWAP_RAM_MEMORY]: {
    subject: MemoryIcon,
    badge: 'swap',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_HW_SWAP_KVM_SWITCH]: {
    subject: MouseIcon,
    badge: 'swap',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_HW_SWAP_BOARD_OR_WHOLE_DUT]: {
    subject: LaptopChromebookIcon,
    badge: 'swap',
  },

  // Peripherals
  [RepairActionType.REPAIR_ACTION_TYPE_PERIPHERAL_AP_ROUTER_BTPEER_FIX]: {
    subject: WifiIcon,
    badge: 'cycle',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_PERIPHERAL_CHAMELEON_RESET_SWAP]: {
    subject: ChameleonIcon,
    badge: 'cycle',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_PERIPHERAL_AUDIO_CAMERA_PHONE_FIX]: {
    subject: HeadphonesIcon,
    badge: 'replug',
  },

  // Decom & UFS
  [RepairActionType.REPAIR_ACTION_TYPE_UFS_SHIVAS_MANUAL_UPDATE]: {
    subject: DnsIcon,
    badge: 'verify',
  },
  [RepairActionType.REPAIR_ACTION_TYPE_RMA_HART_DECOMMISSION]: {
    subject: RemoveCircleOutlineIcon,
    badge: 'decom',
  },
};

const ICON_SIZES = {
  sm: { basePx: 24, badgePx: 17, opPx: 16 },
  md: { basePx: 37, badgePx: 22, opPx: 20.5 },
} as const;

export interface RepairActionIconProps {
  readonly actionType: RepairActionType;
  readonly size?: 'sm' | 'md';
  readonly testId?: string;
}

/**
 * Renders a 2-layer repair action icon: a neutral hardware silhouette paired
 * with a colored Material operation badge on a circular surface chip.
 */
export const RepairActionIcon = ({
  actionType,
  size = 'md',
  testId,
}: RepairActionIconProps) => {
  if (actionType === RepairActionType.REPAIR_ACTION_TYPE_UNSPECIFIED) {
    return null;
  }
  const spec = ACTION_ICON_SPECS[actionType];
  if (!spec) {
    return null;
  }

  const badge = OPERATION_BADGE_BY_KIND[spec.badge];
  const SubjectIcon = spec.subject;
  const BadgeIcon = badge.icon;
  const { basePx, badgePx, opPx } = ICON_SIZES[size];

  return (
    <Box
      component="span"
      data-testid={testId || `repair-action-icon-${actionType}`}
      sx={{
        position: 'relative',
        display: 'inline-flex',
        alignItems: 'center',
        justifyContent: 'center',
        width: basePx,
        height: basePx,
        color: fleetColors.textTertiary,
        lineHeight: 0,
        flexShrink: 0,
        '& > svg': {
          fontSize: basePx,
        },
      }}
    >
      <SubjectIcon />
      <Box
        component="span"
        sx={{
          position: 'absolute',
          bottom: -4,
          right: -5,
          width: badgePx,
          height: badgePx,
          borderRadius: radii.pill,
          backgroundColor: fleetColors.surface,
          display: 'inline-flex',
          alignItems: 'center',
          justifyContent: 'center',
          color: badge.color,
          lineHeight: 0,
          pointerEvents: 'none',
          '& svg': {
            fontSize: opPx,
          },
        }}
      >
        <BadgeIcon />
      </Box>
    </Box>
  );
};

/**
 * Renders the compact legend of operation badges shown in the Repair Actions
 * modal header.
 */
export const RepairOperationLegend = () => (
  <Box
    sx={{
      display: 'inline-flex',
      alignItems: 'center',
      flexWrap: 'wrap',
      gap: 1.75,
      px: 1.75,
      py: 0.75,
      borderRadius: radii.md,
      backgroundColor: fleetColors.surfaceTonal,
    }}
  >
    {OPERATION_BADGES.map((badge) => {
      const BadgeIcon = badge.icon;
      return (
        <Tooltip key={badge.kind} title={badge.label} arrow>
          <Box
            sx={{
              display: 'inline-flex',
              alignItems: 'center',
              gap: 0.6,
              color: fleetColors.textSecondary,
              fontSize: fontSizes.caption,
              fontWeight: 600,
            }}
          >
            <Box
              component="span"
              sx={{
                color: badge.color,
                lineHeight: 0,
                display: 'inline-flex',
                alignItems: 'center',
                justifyContent: 'center',
                '& svg': {
                  fontSize: iconSizes.inline,
                },
              }}
            >
              <BadgeIcon />
            </Box>
            <span>{badge.shortLabel}</span>
          </Box>
        </Tooltip>
      );
    })}
  </Box>
);
