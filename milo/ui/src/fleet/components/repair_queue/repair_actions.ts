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

import { RepairActionType } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';

export interface RepairAction {
  readonly actionType: RepairActionType;
  readonly shortTitle: string;
  readonly label: string;
}

export interface RepairActionSection {
  readonly title: string;
  readonly actions: readonly RepairAction[];
}

/**
 * Grouped ChromeOS manual repair actions rendered in the Repair Actions modal.
 * Array order defines the display order of sections and tiles.
 */
export const REPAIR_ACTION_SECTIONS: readonly RepairActionSection[] = [
  {
    title: 'Power & Battery',
    actions: [
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_DUT_MANUAL,
        shortTitle: 'Cycle DUT',
        label: 'Manual DUT power cycle (power button / AC unplug-replug)',
      },
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_BATTERY_DISCONNECT_DRAIN,
        shortTitle: 'Drain Battery',
        label: 'Disconnect & reconnect battery / drain (EC hard reset)',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_CHARGER_PSU_SWAP,
        shortTitle: 'Swap PSU',
        label: 'Swap power adapter / PSU (replace power brick or AC cord)',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_POWER_CYCLE_RPM_PDU,
        shortTitle: 'Cycle RPM',
        label: 'Remote RPM / PDU power cycle (remote outlet reset)',
      },
    ],
  },
  {
    title: 'Servo & Debug',
    actions: [
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_SERVO_POWER_CYCLE_REPLUG,
        shortTitle: 'Replug Servo',
        label:
          'Power cycle / unplug & replug Servo (servo_v4, servo_micro, c2d2)',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_SERVO_RESTART_SERVOD,
        shortTitle: 'Restart servod',
        label: 'Restart / reload servod daemon on labstation',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_SERVO_FW_UPDATE_CCD,
        shortTitle: 'Servo FW/CCD',
        label:
          'Update Servo FW (servo_updater) or unlock CCD (ccd open / gsctool)',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_SERVO_HARDWARE_SWAP,
        shortTitle: 'Swap Servo',
        label:
          'Physically replace Servo / SuzyQ / C2D2 board with known-good unit',
      },
    ],
  },
  {
    title: 'Cables & Ports',
    actions: [
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_USB_HUB_POWER_CYCLE_SWAP,
        shortTitle: 'Cycle USB Hub',
        label: 'Power cycle, reseat, or replace active USB hub',
      },
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_CABLE_USB_TYPEC_REPLUG_SWAP,
        shortTitle: 'Swap USB-C',
        label:
          'Reseat or replace USB / Type-C / micro-USB cable (DUT <-> Servo/Hub)',
      },
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_CABLE_HDMI_DISPLAY_REPLUG_SWAP,
        shortTitle: 'Swap HDMI/DP',
        label: 'Reseat or replace HDMI / DisplayPort cable or EDID emulator',
      },
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_CABLE_ETHERNET_DONGLE_SWAP,
        shortTitle: 'Swap Ethernet',
        label: 'Reseat or replace Ethernet (RJ45) cable or USB-Ethernet dongle',
      },
    ],
  },
  {
    title: 'OS & Firmware',
    actions: [
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_FLASH_EC_FIRMWARE,
        shortTitle: 'Flash EC',
        label: 'Flash EC controller firmware (flash_ec / ectool)',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_FLASH_AP_BIOS_FIRMWARE,
        shortTitle: 'Flash AP/BIOS',
        label:
          'Flash AP / BIOS firmware (futility / flashrom / external programmer)',
      },
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_REIMAGE_OS_REMOTE_SWARMING,
        shortTitle: 'Remote Reimage',
        label:
          'Remote OS reimage / provision (Swarming / shivas / fastboot / adb)',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_REIMAGE_OS_RECOVERY_USB,
        shortTitle: 'USB Recovery',
        label: 'Manual OS recovery install from USB stick (cros-recover / USB)',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_RMA_SHIM_FACTORY_RESET,
        shortTitle: 'RMA Shim',
        label: 'Run RMA shim / shimless RMA / reset HWID or GBB flags',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_MALLET_RECOVERY_PLAN,
        shortTitle: 'Mallet Recovery',
        label:
          'Run Mallet / Paris recovery plan (run plan cros / run recovery)',
      },
    ],
  },
  {
    title: 'Labstation & Net',
    actions: [
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_LABSTATION_REBOOT_POWERCYCLE,
        shortTitle: 'Reboot Labstn',
        label: 'Reboot or power cycle labstation host',
      },
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_NETWORK_SWITCH_DHCP_IP_FIX,
        shortTitle: 'Fix DHCP/Port',
        label: 'Fix network connectivity / DHCP / static IP / switch port',
      },
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_LABSTATION_UPDATE_REPAIR,
        shortTitle: 'Update Labstn',
        label: 'Update OS image / repair / replace labstation host',
      },
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_ANDROID_ADB_DEVMODE_CONFIG,
        shortTitle: 'ADB / Dev Mode',
        label:
          'Enable ADB over network / Dev Mode / Stay Awake (Android / AL config)',
      },
    ],
  },
  {
    title: 'DUT HW Swap',
    actions: [
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_HW_SWAP_SSD_STORAGE,
        shortTitle: 'Swap SSD',
        label: 'Replace internal SSD / NVMe / eMMC / UFS storage drive',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_HW_SWAP_WIFI_NIC_MODULE,
        shortTitle: 'Swap WiFi NIC',
        label: 'Replace WiFi card / WLAN / Bluetooth / LTE/5G modem / antenna',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_HW_SWAP_BATTERY,
        shortTitle: 'Swap Battery',
        label:
          'Physically replace internal DUT battery (swollen / dead battery)',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_HW_SWAP_RAM_MEMORY,
        shortTitle: 'Swap RAM',
        label: 'Replace internal RAM memory module',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_HW_SWAP_KVM_SWITCH,
        shortTitle: 'Swap KVM',
        label: 'Replace or reset KVM switch / USB mouse-keyboard emulator',
      },
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_HW_SWAP_BOARD_OR_WHOLE_DUT,
        shortTitle: 'Swap MLB/DUT',
        label: 'Replace main logic board (MLB) or swap whole DUT unit',
      },
    ],
  },
  {
    title: 'Peripherals',
    actions: [
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_PERIPHERAL_AP_ROUTER_BTPEER_FIX,
        shortTitle: 'Cycle AP/BT',
        label:
          'Restart / reconfigure / swap WiFi AP router, RF attenuator, or BT peer',
      },
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_PERIPHERAL_CHAMELEON_RESET_SWAP,
        shortTitle: 'Cycle Chameleon',
        label: 'Reset / power cycle / swap Chameleon board',
      },
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_PERIPHERAL_AUDIO_CAMERA_PHONE_FIX,
        shortTitle: 'Fix Audio/Cam',
        label:
          'Fix / reseat audio speaker/mic, camerabox, or paired Android phone',
      },
    ],
  },
  {
    title: 'Decom & UFS',
    actions: [
      {
        actionType:
          RepairActionType.REPAIR_ACTION_TYPE_UFS_SHIVAS_MANUAL_UPDATE,
        shortTitle: 'Update UFS',
        label: 'Manually update state / location / labels in UFS or shivas',
      },
      {
        actionType: RepairActionType.REPAIR_ACTION_TYPE_RMA_HART_DECOMMISSION,
        shortTitle: 'HART RMA Decom',
        label: 'Decommission unit / send for RMA + file HART LabReport',
      },
    ],
  },
];

export const REPAIR_ACTION_BY_TYPE: Partial<
  Record<RepairActionType, RepairAction>
> = Object.fromEntries(
  REPAIR_ACTION_SECTIONS.flatMap((section) =>
    section.actions.map((action) => [action.actionType, action] as const),
  ),
);
