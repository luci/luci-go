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
  Button,
  Card,
  CardContent,
  CardHeader,
  Divider,
  Link,
  List,
  ListItem,
  Skeleton,
  Tooltip,
  Typography,
} from '@mui/material';

import { EntityTriggerButton } from '@/fleet/components/entity_details_modal';
import { HealthTooltip } from '@/fleet/components/health/health_tooltip';
import { getBugUrl } from '@/fleet/components/repair_queue/utils';
import { StatusPill } from '@/fleet/components/status_pill/status_pill';
import { elevations, fleetColors, radii } from '@/fleet/theme/tokens';

import {
  getIncidentEffectiveModel,
  useSupportRiskIncidents,
} from './use_support_risk_incidents';

export interface SupportRiskIncidentsPanelProps {
  onShowModel?: (model: string) => void;
}

export const SupportRiskIncidentsPanel = ({
  onShowModel,
}: SupportRiskIncidentsPanelProps) => {
  const { data, isLoading, isError } = useSupportRiskIncidents();
  const incidents = data?.incidents ?? [];

  return (
    <Card
      variant="outlined"
      sx={{
        display: 'flex',
        flexDirection: 'column',
        flexGrow: 1,
        height: '100%',
        minHeight: { xs: 260, lg: 0 },
        maxHeight: { xs: 420, lg: 'none' },
        boxSizing: 'border-box',
        borderRadius: 2,
        bgcolor: fleetColors.surface,
        boxShadow: elevations.card,
      }}
    >
      <CardHeader
        title={
          <Typography component="h2" sx={{ fontWeight: 'bold', fontSize: 15 }}>
            Active Support Risk Incidents
          </Typography>
        }
      />
      <Divider />
      <CardContent
        sx={{
          p: 0,
          flexGrow: 1,
          display: 'flex',
          flexDirection: 'column',
          minHeight: 0,
          overflowY: 'auto',
          scrollbarWidth: 'thin',
          '&::-webkit-scrollbar': { width: '6px' },
          '&::-webkit-scrollbar-thumb': {
            backgroundColor: 'divider',
            borderRadius: '4px',
          },
          '&:last-child': { pb: 0 },
        }}
      >
        {isLoading && (
          <List dense sx={{ p: 0 }} aria-label="Loading incidents">
            {[1, 2, 3].map((key) => (
              <ListItem
                key={key}
                sx={{
                  py: 1.25,
                  px: 2,
                  borderBottom: '1px solid',
                  borderColor: 'divider',
                  display: 'flex',
                  justifyContent: 'space-between',
                  alignItems: 'center',
                  '&:last-child': { borderBottom: 'none' },
                }}
              >
                <Box sx={{ minWidth: 0, flex: 1, mr: 1 }}>
                  <Skeleton
                    variant="text"
                    width={key === 1 ? '75%' : key === 2 ? '60%' : '80%'}
                    height={20}
                  />
                  <Skeleton
                    variant="text"
                    width="35%"
                    height={16}
                    sx={{ mt: 0.25 }}
                  />
                </Box>
                <Box sx={{ flexShrink: 0 }}>
                  <Skeleton
                    variant="rounded"
                    width={96}
                    height={24}
                    sx={{ borderRadius: 1 }}
                  />
                </Box>
              </ListItem>
            ))}
          </List>
        )}

        {isError && (
          <Box p={2}>
            <Alert severity="error">
              Failed to load support risk incidents.
            </Alert>
          </Box>
        )}

        {!isLoading && !isError && incidents.length === 0 && (
          <Box
            display="flex"
            flexDirection="column"
            alignItems="center"
            justifyContent="center"
            py={4}
            px={2}
          >
            <Typography variant="body2" color="text.secondary">
              No active Support Risk incidents.
            </Typography>
          </Box>
        )}

        {!isLoading && !isError && incidents.length > 0 && (
          <List dense sx={{ p: 0 }}>
            {incidents.map((incident) => {
              const explicitModel = incident.model.trim();
              const effectiveModel = getIncidentEffectiveModel(incident);
              const isHeuristicModel =
                !explicitModel && Boolean(effectiveModel);

              return (
                <ListItem
                  key={incident.id}
                  sx={{
                    py: 1.25,
                    px: 2,
                    borderBottom: '1px solid',
                    borderColor: 'divider',
                    display: 'flex',
                    justifyContent: 'space-between',
                    alignItems: 'center',
                    '&:hover': { bgcolor: 'action.hover' },
                    '&:last-child': { borderBottom: 'none' },
                  }}
                >
                  <Box sx={{ minWidth: 0, flex: 1, mr: 1 }}>
                    <Link
                      href={getBugUrl(incident.buganizerId)}
                      target="_blank"
                      rel="noopener noreferrer"
                      underline="hover"
                      variant="body2"
                      title={`b/${incident.buganizerId} - ${incident.title}`}
                      sx={{
                        display: 'block',
                        fontWeight: 'bold',
                        color: 'primary.main',
                        fontSize: 13,
                        overflow: 'hidden',
                        textOverflow: 'ellipsis',
                        whiteSpace: 'nowrap',
                      }}
                    >
                      b/{incident.buganizerId} - {incident.title}
                    </Link>
                    <Box
                      sx={{
                        display: 'flex',
                        alignItems: 'center',
                        flexWrap: 'wrap',
                        gap: 0.75,
                        mt: 0.25,
                      }}
                    >
                      <Typography
                        variant="caption"
                        color="text.secondary"
                        sx={{ fontSize: 12 }}
                      >
                        Model:{' '}
                        {effectiveModel ? (
                          <EntityTriggerButton
                            entityType="model"
                            value={effectiveModel}
                            bold
                          />
                        ) : (
                          <b>—</b>
                        )}
                      </Typography>
                      {isHeuristicModel && (
                        <HealthTooltip
                          leaveDelay={200}
                          title={
                            <Box sx={{ p: 0.5 }}>
                              <Typography
                                variant="caption"
                                display="block"
                                sx={{ fontWeight: 'bold', mb: 0.5 }}
                              >
                                Auto-matched model
                              </Typography>
                              <Typography variant="caption" display="block">
                                Inferred from the bug title. Set the{' '}
                                <b>Model</b> custom field on{' '}
                                <Link
                                  href={getBugUrl(incident.buganizerId)}
                                  target="_blank"
                                  rel="noopener noreferrer"
                                  underline="hover"
                                >
                                  b/{incident.buganizerId}
                                </Link>{' '}
                                to override it with an exact match.
                              </Typography>
                            </Box>
                          }
                        >
                          <Box
                            component="span"
                            tabIndex={0}
                            data-testid="heuristic-model-badge"
                            sx={{
                              display: 'inline-flex',
                              alignItems: 'center',
                              cursor: 'help',
                              borderRadius: radii.pill,
                              '&:focus-visible': {
                                outline: '2px solid',
                                outlineColor: 'primary.main',
                                outlineOffset: '1px',
                              },
                            }}
                          >
                            <StatusPill
                              tone="warning"
                              dot={false}
                              size="compact"
                            >
                              Auto-matched
                            </StatusPill>
                          </Box>
                        </HealthTooltip>
                      )}
                    </Box>
                  </Box>
                  <Box
                    sx={{
                      display: 'flex',
                      gap: 0.5,
                      alignItems: 'center',
                      flexShrink: 0,
                    }}
                  >
                    <Tooltip
                      title={effectiveModel ? '' : 'No model set on this bug'}
                    >
                      <span tabIndex={effectiveModel ? undefined : 0}>
                        <Button
                          size="small"
                          variant="outlined"
                          disabled={!effectiveModel}
                          onClick={() => onShowModel?.(effectiveModel)}
                          sx={{
                            textTransform: 'none',
                            fontSize: 12,
                            py: 0.2,
                            px: 1.2,
                            whiteSpace: 'nowrap',
                          }}
                        >
                          Filter by model
                        </Button>
                      </span>
                    </Tooltip>
                  </Box>
                </ListItem>
              );
            })}
          </List>
        )}
      </CardContent>
    </Card>
  );
};
