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

import '@testing-library/jest-dom';
import { render, screen, fireEvent, within } from '@testing-library/react';

import * as fcDataTableModule from '@/fleet/components/fc_data_table/use_fc_data_table';
import { SettingsProvider } from '@/fleet/context/providers';
import { Device } from '@/proto/go.chromium.org/infra/fleetconsole/api/fleetconsolerpc';
import { FakeContextProvider } from '@/testing_tools/fakes/fake_context_provider';

import { ChromeOSDevice as ChromeOSDeviceType } from '../../device_list_page/chromeos/chromeos_fields';

import { ChromeOSDeviceDimensions } from './chromeos_device_dimensions';

const ChromeOSDevice = {
  fromPartial: (
    partial: Parameters<typeof Device.fromPartial>[0],
  ): ChromeOSDeviceType => Device.fromPartial(partial),
};

const mockDevice = ChromeOSDevice.fromPartial({
  id: 'device1',
  dutId: 'dut1',
  realm: 'chromeos',
  deviceSpec: {
    labels: {
      'label-pool': { values: ['DUT_POOL_QUOTA'] },
      'label-board': { values: ['brya'] },
      'label-model': { values: ['gimble'] },
      'label-servo': { values: ['True'] },
      'label-servo_component': { values: ['servo_v4p1', 'ccd_gsc'] },
      'label-servo_deployed': { values: ['True'] },
      'label-servo_state': { values: ['WORKING'] },
      'label-servo_usb_state': { values: ['NORMAL'] },
      some_other_label: { values: ['val1'] },
      'label-amt_manager_state': { values: ['NOT_APPLICABLE'] },
      bot_config: { values: ['skylab.py'] },
      'label-phase': { values: ['EVT'] },
    },
  },
});

describe('ChromeOSDeviceDimensions', () => {
  it(
    'renders priority labels in correct order, groups all Servo labels ' +
      'contiguously, and sorts remaining labels by displayed header',
    () => {
      render(
        <FakeContextProvider>
          <SettingsProvider>
            <ChromeOSDeviceDimensions device={mockDevice} />
          </SettingsProvider>
        </FakeContextProvider>,
      );

      const rows = screen.getAllByRole('row');
      const rowTexts = rows.map((r) => r.textContent);

      const servoIndex = rows.findIndex(
        (r) => within(r).queryByText('Servo') !== null,
      );
      const servoComponentIndex = rowTexts.findIndex((t) =>
        t?.includes('Servo Component'),
      );
      const servoDeployedIndex = rowTexts.findIndex((t) =>
        t?.includes('Servo Deployed'),
      );
      const servoStateIndex = rowTexts.findIndex((t) =>
        t?.includes('Servo State'),
      );
      const servoUsbStateIndex = rowTexts.findIndex((t) =>
        t?.includes('Servo USB State'),
      );
      const poolIndex = rowTexts.findIndex((t) => t?.includes('Pool'));
      const amtIndex = rowTexts.findIndex((t) =>
        t?.includes('Amt Manager State'),
      );
      const botConfigIndex = rowTexts.findIndex((t) =>
        t?.includes('Bot Config'),
      );
      const otherIndex = rowTexts.findIndex((t) =>
        t?.includes('Some Other Label'),
      );

      expect(servoIndex).toBeGreaterThan(0);
      expect(servoComponentIndex).toBe(servoIndex + 1);
      expect(servoDeployedIndex).toBe(servoComponentIndex + 1);
      expect(servoStateIndex).toBe(servoDeployedIndex + 1);
      expect(servoUsbStateIndex).toBe(servoStateIndex + 1);
      expect(servoUsbStateIndex).toBeLessThan(poolIndex);
      expect(poolIndex).toBeLessThan(amtIndex);
      expect(amtIndex).toBeLessThan(botConfigIndex);
      expect(botConfigIndex).toBeLessThan(otherIndex);

      const searchInput = screen.getByPlaceholderText(
        'Filter dimensions by key or value...',
      );
      fireEvent.change(searchInput, { target: { value: 'servo_component' } });

      expect(screen.queryByText('Pool')).not.toBeInTheDocument();
      expect(screen.getByText('Servo Component')).toBeInTheDocument();

      fireEvent.change(searchInput, { target: { value: 'gimble' } });

      expect(screen.queryByText('Servo Component')).not.toBeInTheDocument();
      expect(screen.getByText('Model')).toBeInTheDocument();
      expect(screen.getByText('gimble')).toBeInTheDocument();

      fireEvent.change(searchInput, { target: { value: 'Some Other' } });
      expect(screen.getByText('Some Other Label')).toBeVisible();
      expect(screen.queryByText('Model')).not.toBeInTheDocument();
    },
  );

  it('disables row virtualization to allow browser in-page string search', () => {
    const spy = jest.spyOn(fcDataTableModule, 'useFCDataTable');
    render(
      <FakeContextProvider>
        <SettingsProvider>
          <ChromeOSDeviceDimensions device={mockDevice} />
        </SettingsProvider>
      </FakeContextProvider>,
    );

    expect(spy).toHaveBeenCalledWith(
      expect.objectContaining({
        enableRowVirtualization: false,
      }),
    );
    spy.mockRestore();
  });
});
