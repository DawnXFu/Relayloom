import type { QueryClient } from '@tanstack/react-query';
import { PolicyService } from '../../bindings/relayloom/internal/desktop';
import type {
  Configuration,
  DnsPolicy,
  DNSDefinition,
  RuleSet,
} from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { t } from '../../shared/i18nCore';
import { invalidateScopes, queryScope } from '../../shared/queryKeys';
import { newResolverId } from './dnsSelectors';
import {
  cloneDnsDefinitionWithNewIDs,
  dnsMatchRuleSetIds,
  switchDnsMode,
  validateDnsDraft,
} from './presentation/dnsViewModels';
import type { DnsDefinitionLike, DnsIssue } from './presentation/dnsViewModels';

export function cloneDnsPolicy(policy: DnsPolicy): DnsPolicy {
  return JSON.parse(JSON.stringify(policy)) as DnsPolicy;
}

export function newDnsPolicy(configId = '', configName = ''): DnsPolicy {
  const resolverId = newResolverId();
  return {
    id: '',
    configId,
    name: configName ? t('pol.dns.defaultPolicyName', { name: configName }) : '',
    revision: '',
    mode: 'local',
    localDns: {
      enabled: true,
      resolvers: [{
        id: resolverId,
        name: '',
        protocol: 'udp',
        address: '',
        bootstrapId: '',
        outbound: { kind: 'builtin', id: 'DIRECT' },
        outboundReq: '',
      }],
      matches: [],
      defaultResolverId: resolverId,
    },
    subscriptionDns: { enabled: false, resolvers: [], matches: [], defaultResolverId: '' },
    updatedAt: '',
  };
}

/** The generated DTO requires a concrete definition; normalize drafts for it. */
export function asDnsDefinition(definition?: DnsDefinitionLike | null): DNSDefinition {
  return {
    enabled: Boolean(definition?.enabled),
    resolvers: [...(definition?.resolvers ?? [])],
    matches: (definition?.matches ?? []).map((match) => ({
      id: match.id ?? '',
      ruleSetIds: [...dnsMatchRuleSetIds(match)],
      resolverId: match.resolverId,
    })),
    defaultResolverId: definition?.defaultResolverId ?? '',
  };
}

/** Advisory draft validation; `prior` is undefined while creating. */
export function dnsDraftIssues(
  draft: DnsPolicy,
  prior: DnsPolicy | undefined,
  ruleSets: RuleSet[] | undefined,
): DnsIssue[] {
  return validateDnsDraft(draft, { ruleSets, prior });
}

/** Origin line rendered under the mode switch. */
export function dnsOriginText(
  draft: DnsPolicy,
  configurations: readonly Configuration[],
): string {
  if (!draft.origin) return t('pol.routing.originNone');
  if (!draft.origin.sourceConfigId) return t('pol.routing.originLinked');
  const config = configurations.find((item) => item.id === draft.origin?.sourceConfigId);
  return t('pol.routing.originConfig', {
    name: config?.name ?? t('pol.common.missingReference'),
  });
}

export function dnsModeHint(mode: string): string {
  return mode === 'follow' ? t('pol.dns.followHint') : t('pol.dns.localHint');
}

/**
 * Applies a layer switch. `local` re-homes the subscription definition with
 * fresh identifiers; `follow` flips the projection over the subscription layer.
 */
export function dnsLayerSwitch(
  draft: DnsPolicy,
  nextMode: 'local' | 'follow',
  subscriptionDef: DNSDefinition,
): { next: DnsPolicy; notice: string } {
  if (nextMode === 'local') {
    const cloned = cloneDnsDefinitionWithNewIDs(subscriptionDef, newResolverId);
    return {
      next: {
        ...draft,
        mode: 'local',
        localDns: asDnsDefinition({ ...cloned.definition, enabled: true }),
      },
      notice: t('pol.dns.modeNoticeLocal'),
    };
  }
  return {
    next: switchDnsMode(draft, nextMode),
    notice: t('pol.dns.modeNoticeFollow'),
  };
}

/** Writes a policy into the catalog cache without a refetch. */
export function cacheDnsPolicy(
  client: QueryClient,
  next: DnsPolicy,
  created: boolean,
): void {
  client.setQueryData<DnsPolicy[]>(['dnsPolicies'], (list) => {
    const current = list ?? [];
    return created
      ? [next, ...current]
      : current.map((item) => (item.id === next.id ? next : item));
  });
}

/** Creates or updates the policy and invalidates the dependent scopes. */
export async function persistDnsPolicy({
  client,
  policy,
  creating,
  next,
  prior,
  onCreated,
}: {
  client: QueryClient;
  policy?: DnsPolicy;
  creating: boolean;
  next: DnsPolicy;
  prior: DnsPolicy;
  onCreated: (policy: DnsPolicy) => void;
}): Promise<DnsPolicy> {
  let saved: DnsPolicy;
  if (creating) {
    saved = await read(PolicyService.CreateDnsPolicy({
      definition: { ...next, id: '', revision: '', updatedAt: '' },
      expectedRevision: '',
    }));
    cacheDnsPolicy(client, saved, true);
    onCreated(saved);
  } else {
    saved = await read(PolicyService.UpdateDnsPolicy({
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
    cacheDnsPolicy(client, saved, false);
  }
  await invalidateScopes(
    client,
    queryScope.dnsPolicies,
    queryScope.ruleSets,
    queryScope.configurations,
  );
  return saved;
}
