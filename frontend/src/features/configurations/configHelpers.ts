import type {
  Configuration, DNSResolver, Group, Ref, RoutingPolicy, RoutingRule,
} from '../../bindings/relayloom/internal/domain/resources/models.ts';
import { reorderItems } from '../../shared/editorJson.ts';
import { t } from '../../shared/i18nCore.ts';
import { DIRECT_REF, REJECT_REF, refToKey } from '../../shared/refs.ts';
export { DIRECT_REF, REJECT_REF, keyToRef, refToKey } from '../../shared/refs.ts';
export { createGroupFromSource } from '../../shared/groupHelpers.ts';

export type ConfigPreset = 'blank' | 'standard';

/** Deterministic ids used by the standard preset so bindings survive creation. */
export const STANDARD_PRESET_GROUP_ID = 'grp-proxy';
export const STANDARD_PRESET_FINAL_RULE_ID = 'rule-final';

export function ensureFinalRule(rules: RoutingRule[]): RoutingRule[] {
  const nonFinal = rules.filter((rule) => !rule.isFinal);
  const existingFinal = rules.find((rule) => rule.isFinal);
  const finalRule: RoutingRule = existingFinal
    ? { ...existingFinal, ruleSetIds: [], isFinal: true }
    : { id: STANDARD_PRESET_FINAL_RULE_ID, name: t('cfg.routing.finalDefault'), ruleSetIds: [], outbound: { ...DIRECT_REF }, isFinal: true };
  return [...nonFinal, finalRule];
}

export function reorderRoutingRules(rules: RoutingRule[], from: number, to: number): RoutingRule[] {
  const normalized = ensureFinalRule(rules);
  const nonFinal = normalized.slice(0, -1);
  const finalRule = normalized[normalized.length - 1];
  return [...reorderItems(nonFinal, from, to), finalRule];
}

/** Standard preset builds one configuration-private routing policy bound to its private group. */
export function standardPresetRoutingPolicy(configId = ''): RoutingPolicy {
  const finalRule: RoutingRule = {
    id: STANDARD_PRESET_FINAL_RULE_ID,
    name: t('cfg.routing.finalDefault'),
    ruleSetIds: [],
    outbound: { kind: 'group', id: STANDARD_PRESET_GROUP_ID },
    isFinal: true,
  };
  return {
    id: '',
    configId,
    name: t('cfg.preset.routingPolicy'),
    revision: '',
    mode: 'replace',
    localRules: [finalRule],
    subscriptionRules: [],
    updatedAt: '',
  };
}

/**
 * A new manual configuration owns private resources, groups, and private
 * routing/DNS policies (created via PolicyService with configId).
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
    dnsPolicyRef: '',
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

export function createDefaultResolver(): DNSResolver {
  return {
    id: `dns-${crypto.randomUUID()}`,
    name: '',
    protocol: 'https',
    address: 'https://dns.google/dns-query',
  };
}
