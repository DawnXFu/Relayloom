import type {
  Configuration, DNSResolver, Group, Ref, RoutingPolicy, RoutingRule,
} from '../../bindings/relayloom/internal/domain/resources/models.ts';
import { reorderItems } from '../../shared/editorJson.ts';
import { t } from '../../shared/i18nCore.ts';

export type ConfigPreset = 'blank' | 'standard';

export const DIRECT_REF: Ref = { kind: 'builtin', id: 'DIRECT' };
export const REJECT_REF: Ref = { kind: 'builtin', id: 'REJECT' };

/** Deterministic ids used by the standard preset so bindings survive creation. */
export const STANDARD_PRESET_GROUP_ID = 'grp-proxy';
export const STANDARD_PRESET_FINAL_RULE_ID = 'rule-final';

export type PresetRoutingPolicy = {
  policy: RoutingPolicy;
  categoryBindings: Record<string, Ref>;
};

export function refToKey(ref?: Ref | null): string {
  if (!ref || !ref.kind || !ref.id) return '';
  return `${ref.kind}/${ref.id}`;
}

export function keyToRef(key: string): Ref {
  const slash = key.indexOf('/');
  if (slash <= 0) return { kind: 'builtin', id: 'DIRECT' };
  return { kind: key.slice(0, slash), id: key.slice(slash + 1) };
}

/**
 * RoutingRule no longer carries an outbound; the concrete outbound lives on
 * Configuration.CategoryBindings. This helper only guarantees the policy's
 * mandatory single trailing fallback.
 */
export function ensureFinalRule(rules: RoutingRule[]): RoutingRule[] {
  const nonFinal = rules.filter((rule) => !rule.isFinal);
  const existingFinal = rules.find((rule) => rule.isFinal);
  const finalRule: RoutingRule = existingFinal
    ? { ...existingFinal, ruleSetIds: [], isFinal: true }
    : { id: STANDARD_PRESET_FINAL_RULE_ID, name: t('cfg.routing.finalDefault'), ruleSetIds: [], isFinal: true };
  return [...nonFinal, finalRule];
}

export function reorderRoutingRules(rules: RoutingRule[], from: number, to: number): RoutingRule[] {
  const normalized = ensureFinalRule(rules);
  const nonFinal = normalized.slice(0, -1);
  const finalRule = normalized[normalized.length - 1];
  return [...reorderItems(nonFinal, from, to), finalRule];
}

/** Standard preset needs one workspace routing policy bound to its private group. */
export function standardPresetRoutingPolicy(): PresetRoutingPolicy {
  const finalRule: RoutingRule = {
    id: STANDARD_PRESET_FINAL_RULE_ID,
    name: t('cfg.routing.finalDefault'),
    ruleSetIds: [],
    isFinal: true,
  };
  return {
    policy: {
      id: '',
      name: t('cfg.preset.routingPolicy'),
      revision: '',
      mode: 'replace',
      localRules: [finalRule],
      subscriptionRules: [],
      updatedAt: '',
    },
    categoryBindings: {
      [finalRule.id]: { kind: 'group', id: STANDARD_PRESET_GROUP_ID },
    },
  };
}

/**
 * A new manual configuration owns only private resources, policy references and
 * outbound bindings. Policy definitions are created separately through
 * PolicyService so nothing is fabricated in the frontend.
 */
export function createEmptyConfig(name: string, formats: string[], preset: ConfigPreset = 'blank'): Configuration {
  const targets = formats.map((format) => ({ id: '', format }));
  const groups: Group[] = preset === 'standard'
    ? [{
        id: STANDARD_PRESET_GROUP_ID,
        name: t('cfg.preset.proxyGroup'),
        mode: 'select',
        members: [{ ...DIRECT_REF }],
      }]
    : [];
  return {
    id: '',
    revision: '',
    name,
    scope: [],
    groups,
    routingPolicyRef: '',
    categoryBindings: {},
    dnsPolicyRef: '',
    resolverOutboundBindings: {},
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
  };
}
