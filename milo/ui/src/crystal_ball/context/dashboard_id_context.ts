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

import { createContext } from 'react';

/**
 * ID of the dashboard being rendered, without the `dashboardStates/` prefix.
 * Provided by DashboardView so that editors inside it work on routes that
 * don't have a `:dashboardId` param, such as a dashboard collection.
 */
export const DashboardIdContext = createContext<string | undefined>(undefined);
