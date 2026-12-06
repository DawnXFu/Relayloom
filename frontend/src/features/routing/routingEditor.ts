import type { QueryClient } from '@tanstack/react-query';
import { PolicyService } from '../../bindings/relayloom/internal/desktop';
import type { Configuration, Ref, RoutingPolicy } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { invalidateScopes, queryScope } from '../../shared/queryKeys';

function newRuleId(): string {
  const random = typeof crypto !== 'undefined' && 'randomUUID' in crypto
    ? crypto.randomUUID()
    : Math.random().toString(36).slice(2);
  return `cat-${random}`;
}

export function cloneRoutingPolicy(policy: RoutingPolicy): RoutingPolicy {
  return JSON.parse(JSON.stringify(policy)) as RoutingPolicy;
}

export function newRoutingPolicy(
  configId = '',
  configName = '',
  defaultOutbound: Ref = { kind: 'builtin', id: 'DIRECT' },
): RoutingPolicy {
  return {
    id: '',
    configId,
    name: configName ? t('pol.routing.defaultPolicyName', { name: configName }) : '',
    revision: '',
    mode: 'replace',
    localRules: [{
      id: newRuleId(),
      name: t('pol.routing.defaultFinalName'),
      ruleSetIds: [],
      outbound: { ...defaultOutbound },
      isFinal: true,
    }],
    subscriptionRules: [],
    updatedAt: '',
  };
}

/** Origin line rendered under the mode switch. */
export function routingOriginText(
  draft: RoutingPolicy,
  configurations: readonly Configuration[],
): string {
  if (!draft.origin) return t('pol.routing.originNone');
  if (!draft.origin.sourceConfigId) return t('pol.routing.originLinked');
  const config = configurations.find((item) => item.id === draft.origin?.sourceConfigId);
  return t('pol.routing.originConfig', {
    name: config?.name ?? t('pol.common.missingReference'),
  });
}

export function routingModeHint(mode: string): string {
  if (mode === 'follow') return t('pol.routing.followHint');
  if (mode === 'overlay') return t('pol.routing.overlayHint');
  return t('pol.routing.replaceHint');
}

/** Writes a policy into the catalog cache without a refetch. */
export function cacheRoutingPolicy(
  client: QueryClient,
  next: RoutingPolicy,
  created: boolean,
): void {
  client.setQueryData<RoutingPolicy[]>(['routingPolicies'], (list) => {
    const current = list ?? [];
    return created
      ? [next, ...current]
      : current.map((item) => (item.id === next.id ? next : item));
  });
}

/** Creates or updates the policy and invalidates the dependent scopes. */
export async function persistRoutingPolicy({
  client,
  policy,
  creating,
  next,
  prior,
  onCreated,
}: {
  client: QueryClient;
  policy?: RoutingPolicy;
  creating: boolean;
  next: RoutingPolicy;
  prior: RoutingPolicy;
  onCreated: (policy: RoutingPolicy) => void;
}): Promise<RoutingPolicy> {
  let saved: RoutingPolicy;
  if (creating) {
    saved = await read(PolicyService.CreateRoutingPolicy({
      definition: { ...next, id: '', revision: '', updatedAt: '' },
      expectedRevision: '',
    }));
    cacheRoutingPolicy(client, saved, true);
    onCreated(saved);
  } else {
    saved = await read(PolicyService.UpdateRoutingPolicy({
      definition: {
        ...next,
        id: policy?.id ?? '',
        revision: prior.revision ?? '',
        updatedAt: prior.updatedAt,
      },
      // Keep the revision the draft was based on: if someone else changed the
      // policy meanwhile this conflicts again instead of overwriting.
      expectedRevision: prior.revision ?? '',
    }));
    cacheRoutingPolicy(client, saved, false);
  }
  await invalidateScopes(
    client,
    queryScope.routingPolicies,
    queryScope.ruleSets,
    queryScope.configurations,
  );
  return saved;
}
