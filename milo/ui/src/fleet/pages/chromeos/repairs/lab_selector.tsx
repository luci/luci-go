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

import { RepairSiteSelector } from '@/fleet/components/repair_queue/repair_site_selector';

import {
  LEGACY_REPAIR_LAB_OPTIONS,
  RepairLab,
  useRepairLab,
  useRepairLabOptions,
} from './use_repair_lab';

export interface LabSelectorProps {
  value?: RepairLab;
  onChange?: (lab: RepairLab) => void;
}

export const LabSelector = ({
  value: propValue,
  onChange: propOnChange,
}: LabSelectorProps) => {
  const {
    lab: contextLab,
    setLab: contextSetLab,
    isPhysicalSitesMode,
    isLegacyFallback,
  } = useRepairLab();
  const siteOptions = useRepairLabOptions(isPhysicalSitesMode);

  return (
    <RepairSiteSelector
      value={propValue ?? contextLab}
      options={isLegacyFallback ? LEGACY_REPAIR_LAB_OPTIONS : siteOptions}
      onChange={propOnChange ?? contextSetLab}
      selectedPrefix="Lab"
      tooltip="Switch lab"
      includeAllSites={!isLegacyFallback}
      showManageSitesLink={isPhysicalSitesMode}
      triggerTestId="repair-lab-select"
      optionTestIdPrefix="repair-lab-option"
      manageSitesTestId="repair-manage-sites-link"
    />
  );
};
