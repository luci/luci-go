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

import AutoAwesomeIcon from '@mui/icons-material/AutoAwesome';
import { Button, ButtonProps } from '@mui/material';
import { useInRouterContext, useLocation } from 'react-router';

import {
  canBeGooglerLinkedEmail,
  isGooglerEmail,
} from '@/common/api/auth_state';
import { useAuthState } from '@/common/components/auth_state_provider';
import { useIsLinkedGoogler } from '@/common/hooks/use_is_linked_googler';

import { constructJetskiInvestigateUrl } from './utils';

export interface InvestigateInJetskiButtonProps
  extends Omit<ButtonProps<'a'>, 'href'> {
  readonly targetUrl?: string;
  readonly promptPrefix?: string;
  /**
   * Optional allowlist of query parameter keys to retain when canonicalizing
   * the target URL for the Jetski prompt. `#hash` fragments are always stripped.
   */
  readonly allowedQueryParams?: readonly string[];
}

function JetskiButtonLink({
  targetUrl,
  promptPrefix = 'Investigate this LUCI URL',
  allowedQueryParams,
  variant = 'contained',
  size = 'small',
  children = 'Investigate in Jetski',
  ...props
}: InvestigateInJetskiButtonProps) {
  const resolvedUrl = targetUrl || window.location.href;
  const jetskiUrl = constructJetskiInvestigateUrl(
    resolvedUrl,
    promptPrefix,
    allowedQueryParams,
  );

  return (
    <Button
      component="a"
      variant={variant}
      size={size}
      startIcon={<AutoAwesomeIcon />}
      href={jetskiUrl}
      target="_blank"
      rel="noopener noreferrer"
      data-testid="investigate-in-jetski-button"
      {...props}
    >
      {children}
    </Button>
  );
}

function RouterAwareJetskiButtonLink(props: InvestigateInJetskiButtonProps) {
  const location = useLocation();
  const targetUrl =
    props.targetUrl ||
    new URL(
      `${location.pathname}${location.search}`,
      window.location.origin,
    ).toString();
  return <JetskiButtonLink {...props} targetUrl={targetUrl} />;
}

function LinkedGooglerGate({
  children,
}: {
  readonly children: React.ReactNode;
}) {
  const isGoogler = useIsLinkedGoogler();
  if (!isGoogler) {
    return null;
  }
  return <>{children}</>;
}

export function InvestigateInJetskiButton(
  props: InvestigateInJetskiButtonProps,
) {
  const { email } = useAuthState();
  const inRouterContext = useInRouterContext();
  const button = inRouterContext ? (
    <RouterAwareJetskiButtonLink {...props} />
  ) : (
    <JetskiButtonLink {...props} />
  );

  if (isGooglerEmail(email)) {
    return button;
  }
  if (canBeGooglerLinkedEmail(email)) {
    return <LinkedGooglerGate>{button}</LinkedGooglerGate>;
  }
  return null;
}
