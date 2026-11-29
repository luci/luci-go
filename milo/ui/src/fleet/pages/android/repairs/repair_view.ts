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

export type AndroidRepairView = 'metrics' | 'queue';

export const ANDROID_REPAIR_VIEW_PARAM_KEY = 'view';

export const DEFAULT_ANDROID_REPAIR_VIEW: AndroidRepairView = 'metrics';

export function parseAndroidRepairView(
  rawView: string | null,
): AndroidRepairView {
  if (rawView === 'metrics' || rawView === 'queue') {
    return rawView;
  }
  return DEFAULT_ANDROID_REPAIR_VIEW;
}
