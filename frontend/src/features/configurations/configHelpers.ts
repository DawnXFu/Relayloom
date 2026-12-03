import type {
  Configuration, DNSResolver, Group, Ref, RoutingRule, RuleSet,
} from '../../bindings/relayloom/internal/domain/resources/models.ts';
import { reorderItems } from '../../shared/editorJson.ts';
import { t } from '../../shared/i18nCore.ts';

export type ConfigPreset = 'blank' | 'standard';

export const DIRECT_REF: Ref = { kind: 'builtin', id: 'DIRECT' };
export const REJECT_REF: Ref = { kind: 'builtin', id: 'REJECT' };

export function refToKey(ref?: Ref | null): string {
  if (!ref || !ref.kind || !ref.id) return '';
  return `${ref.kind}/${ref.id}`;
}

export function keyToRef(key: string): Ref {
  const slash = key.indexOf('/');
  if (slash <= 0) return { kind: 'builtin', id: 'DIRECT' };
  return { kind: key.slice(0, slash), id: key.slice(slash + 1) };
}

export function ensureFinalRule(rules: RoutingRule[]): RoutingRule[] {
  const nonFinal = rules.filter((rule) => !rule.isFinal);
  const existingFinal = rules.find((rule) => rule.isFinal);
  const finalRule: RoutingRule = existingFinal
    ? { ...existingFinal, ruleSetIds: [], isFinal: true }
    : { id: 'rule-final', name: t('cfg.routing.finalDefault'), ruleSetIds: [], outbound: { ...DIRECT_REF }, isFinal: true };
  return [...nonFinal, finalRule];
}

export function reorderRoutingRules(rules: RoutingRule[], from: number, to: number): RoutingRule[] {
  const normalized = ensureFinalRule(rules);
  const nonFinal = normalized.slice(0, -1);
  const finalRule = normalized[normalized.length - 1];
  return [...reorderItems(nonFinal, from, to), finalRule];
}

export function createEmptyConfig(name: string, formats: string[], preset: ConfigPreset = 'blank'): Configuration {
  const targets = formats.map((format) => ({ id: '', format }));
  if (preset === 'standard') {
    const proxyGroupId = 'grp-proxy';
    const lanRuleSetId = 'rs-lan';
    const groups: Group[] = [{
      id: proxyGroupId,
      name: t('cfg.preset.proxyGroup'),
      mode: 'select',
      members: [{ ...DIRECT_REF }],
    }];
    const ruleSets: RuleSet[] = [{
      id: lanRuleSetId,
      name: t('cfg.preset.lanRuleSet'),
      sourceKind: 'manual',
      atoms: [
        { kind: 'cidr', value: '10.0.0.0/8' },
        { kind: 'cidr', value: '172.16.0.0/12' },
        { kind: 'cidr', value: '192.168.0.0/16' },
      ],
    }];
    const rules: RoutingRule[] = [
      { id: 'rule-lan', name: t('cfg.preset.lanRule'), ruleSetIds: [lanRuleSetId], outbound: { ...DIRECT_REF }, isFinal: false },
      { id: 'rule-final', name: t('cfg.routing.finalDefault'), ruleSetIds: [], outbound: { kind: 'group', id: proxyGroupId }, isFinal: true },
    ];
    return {
      id: '',
      revision: '',
      name,
      scope: [],
      groups,
      ruleSets,
      routing: { rules },
      dns: { enabled: false, resolvers: [], matches: [], defaultResolverId: '' },
      connectionPreferences: [],
      targets,
    };
  }
  return {
    id: '',
    revision: '',
    name,
    scope: [],
    groups: [],
    ruleSets: [],
    routing: {
      rules: [{ id: 'rule-final', name: t('cfg.routing.finalDefault'), ruleSetIds: [], outbound: { ...DIRECT_REF }, isFinal: true }],
    },
    dns: { enabled: false, resolvers: [], matches: [], defaultResolverId: '' },
    connectionPreferences: [],
    targets,
  };
}

export type OutboundOption = { key: string; ref: Ref; label: string; kind: string };

export function buildOutboundOptions(
  config: Configuration,
  scopeNodes: { id: string; name: string }[],
): OutboundOption[] {
  const out: OutboundOption[] = [
    { key: refToKey(DIRECT_REF), ref: DIRECT_REF, label: t('cfg.outbound.direct'), kind: 'builtin' },
    { key: refToKey(REJECT_REF), ref: REJECT_REF, label: t('cfg.outbound.reject'), kind: 'builtin' },
  ];
  for (const group of config.groups ?? []) {
    const ref: Ref = { kind: 'group', id: group.id };
    out.push({ key: refToKey(ref), ref, label: group.name, kind: 'group' });
  }
  for (const node of scopeNodes) {
    const ref: Ref = { kind: 'node', id: node.id };
    out.push({ key: refToKey(ref), ref, label: node.name, kind: 'node' });
  }
  return out;
}

export function createGroupFromSource(
  config: Configuration,
  source: { id: string; name: string },
  mode: 'select' | 'urltest' = 'select',
): Configuration {
  const scope = [...(config.scope ?? [])];
  if (!scope.some((ref) => ref.kind === 'source' && ref.id === source.id)) {
    scope.push({ kind: 'source', id: source.id });
  }
  const existingNames = new Set((config.groups ?? []).map((g) => g.name));
  let name = source.name;
  let suffix = 2;
  while (existingNames.has(name)) {
    name = `${source.name} (${suffix++})`;
  }
  const group: Group = {
    id: `grp-${crypto.randomUUID()}`,
    name,
    mode,
    members: [{ kind: 'source', id: source.id }],
  };
  return { ...config, scope, groups: [...(config.groups ?? []), group] };
}

export function createDefaultResolver(): DNSResolver {
  return {
    id: `dns-${crypto.randomUUID()}`,
    name: '',
    protocol: 'https',
    address: 'https://dns.google/dns-query',
    outbound: { ...DIRECT_REF },
  };
}
