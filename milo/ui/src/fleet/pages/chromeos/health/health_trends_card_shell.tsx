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

import {
  Alert,
  Box,
  Card,
  CardContent,
  CardHeader,
  CircularProgress,
  Divider,
  Typography,
} from '@mui/material';
import { ReactNode } from 'react';

import { elevations, radii } from '@/fleet/theme/tokens';

import { CHART_HEIGHT } from './trends_chart_data';

export interface HealthTrendsCardShellProps {
  readonly title: string;
  readonly subtitle: string;
  readonly chips?: ReactNode;
  readonly controls?: ReactNode;
  readonly testId?: string;
  readonly isLoading: boolean;
  readonly loadingContent?: ReactNode;
  readonly isError: boolean;
  readonly errorMessage?: string;
  readonly overflow?: 'hidden' | 'visible';
  readonly children: ReactNode;
}

/**
 * Shared card layout shell for historical Health and Activity Monitor trend
 * charts across ChromeOS and Android/Pixel dashboards.
 */
export const HealthTrendsCardShell = ({
  title,
  subtitle,
  chips,
  controls,
  testId,
  isLoading,
  loadingContent,
  isError,
  errorMessage,
  overflow = 'hidden',
  children,
}: HealthTrendsCardShellProps) => (
  <Card
    variant="outlined"
    data-testid={testId}
    sx={{
      borderRadius: radii.md,
      width: '100%',
      overflow,
      boxSizing: 'border-box',
      flexShrink: 0,
      boxShadow: elevations.card,
    }}
  >
    <CardHeader
      title={
        <Box
          sx={{
            display: 'flex',
            alignItems: 'center',
            justifyContent: 'space-between',
            flexWrap: 'wrap',
            gap: 1.5,
            width: '100%',
          }}
        >
          <Box>
            <Box
              sx={{
                display: 'flex',
                alignItems: 'center',
                flexWrap: 'wrap',
                gap: 1,
                mb: 0.5,
              }}
            >
              <Typography
                variant="h6"
                component="h2"
                sx={{ fontWeight: 'bold', fontSize: 16 }}
              >
                {title}
              </Typography>
              {chips}
            </Box>
            <Typography variant="caption" color="text.secondary">
              {subtitle}
            </Typography>
          </Box>

          {controls && (
            <Box
              sx={{
                display: 'flex',
                alignItems: 'center',
                gap: 1.5,
                ml: 'auto',
                flexWrap: 'wrap',
              }}
            >
              {controls}
            </Box>
          )}
        </Box>
      }
    />
    <Divider />
    <CardContent sx={{ p: 2, pb: 1, '&:last-child': { pb: 1 } }}>
      {isLoading ? (
        (loadingContent ?? (
          <Box
            data-testid="trends-loading"
            sx={{
              display: 'flex',
              justifyContent: 'center',
              alignItems: 'center',
              height: CHART_HEIGHT,
            }}
          >
            <CircularProgress size={36} />
          </Box>
        ))
      ) : isError ? (
        <Alert severity="error" sx={{ mb: 1 }}>
          {errorMessage ?? 'Failed to load historical trendlines.'}
        </Alert>
      ) : (
        children
      )}
    </CardContent>
  </Card>
);
