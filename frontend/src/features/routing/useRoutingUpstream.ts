import { useQuery } from '@tanstack/react-query';
import { ConfigService, PolicyService } from '../../bindings/relayloom/internal/desktop';
import type { RoutingUpstreamCandidate } from '../../bindings/relayloom/internal/desktop/models';
import type { Configuration, Ref, RoutingPolicy } from '../../bindings/relayloom/internal/domain/resources/models';
import { read } from '../../shared/api';
import { queryScope } from '../../shared/queryKeys';
import { refToKey } from '../../shared/refs';

export function useRoutingUpstreams(configId: string) {
  return useQuery({
    queryKey: [...queryScope.configurations, 'routingUpstreams', configId],
    queryFn: async () => {
      const candidates: RoutingUpstreamCandidate[] = [];
      let cursor = '';
      for (;;) {
        const page = await read(PolicyService.ListRoutingUpstreams(configId, '', cursor)) ?? [];
        candidates.push(...page);
        if (page.length < 50) return candidates;
        cursor = page[page.length - 1].configId;
      }
    },
  });
}

export function useRoutingOutboundScope(configId: string) {
  return useQuery({
    queryKey: [...queryScope.configurations, 'routingOutboundScope', configId],
    queryFn: () => read(ConfigService.GetEffectiveScope({ id: configId })),
  });
}

export function selectRoutingUpstream(draft: RoutingPolicy, source: RoutingUpstreamCandidate): RoutingPolicy {
  const mappings = draft.origin?.sourceConfigId === source.configId &&
    draft.origin.originId === source.originId
    ? draft.upstreamOutbounds ?? []
    : [];
  const targets = new Map(mappings.map((mapping) => [refToKey(mapping.source), mapping.target]));
  return {
    ...draft,
    explicitUpstream: true,
    upstreamRevision: source.revision,
    origin: { sourceConfigId: source.configId, originId: source.originId },
    upstreamOutbounds: mappings,
    subscriptionRules: (source.rules ?? []).map((rule) => ({
      ...rule,
      outbound: rule.outbound.kind === 'builtin'
        ? rule.outbound
        : targets.get(refToKey(rule.outbound)) ?? { kind: '', id: '' },
    })),
  };
}

export function updateRoutingMapping(
  draft: RoutingPolicy, source: RoutingUpstreamCandidate, original: Ref, target: Ref | null,
): RoutingPolicy {
  const mappings = (draft.upstreamOutbounds ?? [])
    .filter((mapping) => refToKey(mapping.source) !== refToKey(original));
  if (target) mappings.push({ source: original, target });
  return selectRoutingUpstream({ ...draft, upstreamOutbounds: mappings }, source);
}

export async function persistRoutingChange(
  config: Configuration, next: RoutingPolicy, prior: RoutingPolicy, currentSource?: RoutingUpstreamCandidate,
): Promise<RoutingPolicy> {
  const draft = routingChangeDraft(config, next, prior, currentSource);
  await read(PolicyService.PreviewRoutingChange(config.id, draft));
  const saved = await read(PolicyService.SaveRoutingChange(config.id, draft));
  if (!saved.policy) throw new Error('Missing saved routing policy');
  return saved.policy;
}

export function previewRoutingChange(
  config: Configuration, next: RoutingPolicy, prior: RoutingPolicy, source?: RoutingUpstreamCandidate,
) {
  return read(PolicyService.PreviewRoutingChange(config.id, routingChangeDraft(config, next, prior, source)));
}

function routingChangeDraft(
  config: Configuration, next: RoutingPolicy, prior: RoutingPolicy, currentSource?: RoutingUpstreamCandidate,
) {
  const sameSource = currentSource?.configId === prior.origin?.sourceConfigId &&
    currentSource?.originId === prior.origin?.originId && next.upstreamRevision === prior.upstreamRevision;
  return {
    configRevision: config.revision,
    policyRevision: prior.revision,
    sourceRevision: (sameSource ? currentSource?.revision : next.upstreamRevision) ?? '',
    sourceConfigId: next.origin?.sourceConfigId ?? '',
    sourceOriginId: next.origin?.originId ?? '',
    mode: next.mode,
    localRules: next.localRules ?? [],
    upstreamOutbounds: next.upstreamOutbounds ?? [],
  };
}
