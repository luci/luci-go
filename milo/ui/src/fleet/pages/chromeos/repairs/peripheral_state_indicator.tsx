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

import BluetoothIcon from '@mui/icons-material/Bluetooth';
import CableIcon from '@mui/icons-material/Cable';
import HeadphonesIcon from '@mui/icons-material/Headphones';
import WifiIcon from '@mui/icons-material/Wifi';
import Box from '@mui/material/Box';
import Tooltip from '@mui/material/Tooltip';

import { ChameleonIcon } from '@/fleet/components/repair_queue/chameleon_icon';
import { toneColors } from '@/fleet/theme/tokens';
import { PeripheralState } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc/chromeos.pb';

export { ChameleonIcon };

export interface SinglePeripheralIconProps {
  label: string;
  state?: PeripheralState;
  icon: React.ReactElement;
  testId?: string;
}

/**
 * SinglePeripheralIcon renders an individual peripheral's semantic icon colored by health:
 * - Green for OK
 * - Red for BROKEN
 * - Orange for MISSING
 *
 * If the peripheral is NOT present / NOT_APPLICABLE / UNSPECIFIED on the device,
 * this component renders nothing (null) to keep the table compact and free of visual noise.
 */
export const SinglePeripheralIcon = ({
  label,
  state,
  icon,
  testId,
}: SinglePeripheralIconProps) => {
  if (
    state === undefined ||
    state === PeripheralState.PERIPHERAL_STATE_UNSPECIFIED ||
    state === PeripheralState.PERIPHERAL_STATE_NOT_APPLICABLE
  ) {
    return null;
  }

  let color: string;
  let statusText: string;

  switch (state) {
    case PeripheralState.PERIPHERAL_STATE_OK:
      color = toneColors.success.accent;
      statusText = 'OK';
      break;
    case PeripheralState.PERIPHERAL_STATE_BROKEN:
      color = toneColors.error.main;
      statusText = 'BROKEN';
      break;
    case PeripheralState.PERIPHERAL_STATE_MISSING:
      color = toneColors.caution.main;
      statusText = 'MISSING';
      break;
    default:
      return null;
  }

  return (
    <Tooltip title={`${label}: ${statusText}`}>
      <Box
        component="span"
        data-testid={testId}
        sx={{
          display: 'inline-flex',
          alignItems: 'center',
          color,
          lineHeight: 0,
          '& svg': {
            fontSize: 18,
          },
        }}
      >
        {icon}
      </Box>
    </Tooltip>
  );
};

export interface PeripheralsCellProps {
  wifiState?: PeripheralState;
  bluetoothState?: PeripheralState;
  servoState?: PeripheralState;
  chameleonState?: PeripheralState;
  audioboxJackpluggerState?: PeripheralState;
}

/**
 * PeripheralsCell displays icons for all configured peripherals on a DUT.
 * Peripherals not present or not applicable to the device are omitted.
 * If no peripherals are configured at all, renders nothing (null).
 */
export const PeripheralsCell = ({
  wifiState,
  bluetoothState,
  servoState,
  chameleonState,
  audioboxJackpluggerState,
}: PeripheralsCellProps) => {
  const isAnyConfigured = [
    wifiState,
    bluetoothState,
    servoState,
    chameleonState,
    audioboxJackpluggerState,
  ].some(
    (state) =>
      state !== undefined &&
      state !== PeripheralState.PERIPHERAL_STATE_UNSPECIFIED &&
      state !== PeripheralState.PERIPHERAL_STATE_NOT_APPLICABLE,
  );

  if (!isAnyConfigured) {
    return null;
  }

  return (
    <Box sx={{ display: 'flex', alignItems: 'center', gap: 0.75 }}>
      <SinglePeripheralIcon
        label="Wi-Fi"
        state={wifiState}
        icon={<WifiIcon />}
        testId="wifi-indicator"
      />
      <SinglePeripheralIcon
        label="Bluetooth"
        state={bluetoothState}
        icon={<BluetoothIcon />}
        testId="bluetooth-indicator"
      />
      <SinglePeripheralIcon
        label="Servo"
        state={servoState}
        icon={<CableIcon />}
        testId="servo-indicator"
      />
      <SinglePeripheralIcon
        label="Chameleon"
        state={chameleonState}
        icon={<ChameleonIcon />}
        testId="chameleon-indicator"
      />
      <SinglePeripheralIcon
        label="Audiobox Jackplugger"
        state={audioboxJackpluggerState}
        icon={<HeadphonesIcon />}
        testId="audiobox-indicator"
      />
    </Box>
  );
};
