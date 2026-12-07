import { bindingStateLabel, effectiveRoutingRules } from '../../../shared/policyHelpers.ts';
export { bindingStateLabel } from '../../../shared/policyHelpers.ts';
import { t } from '../../../shared/i18nCore.ts';
import type { MessageKey, Params } from '../../../shared/i18nCore.ts';

/**
 * Pure presentation helpers for the workspace routing policy catalog and detail
 * page. Shapes mirror the Wails DTOs structurally so Node tests can exercise the
 * invariants without React, TanStack Query or generated bindings.
 */

export type RoutingRuleLike = {
  id: string;
  name: string;
  ruleSetIds: string[] | null;
  outbound?: { kind: string; id: string } | null;
  isFinal: boolean;
};

export type RoutingPolicyLike = {
  id: string;
  configId?: string;
  name: string;
  revision?: string;
  mode: string;
  localRules?: RoutingRuleLike[] | null;
  subscriptionRules?: RoutingRuleLike[] | null;
  origin?: { sourceConfigId?: string; originId?: string } | null;
};

export type RoutingConfigLike = {
  id: string;
  name: string;
  routingPolicyRef?: string;
};

export type RoutingLayer = 'local' | 'subscription';

export type RoutingRow = {
  rule: RoutingRuleLike;
  layer: RoutingLayer;
  index: number;
  editable: boolean;
};

export function routingHasOrigin(policy?: Pick<RoutingPolicyLike, 'origin'> | null): boolean {
  return Boolean(policy?.origin);
}

export function requiresUpstream(mode: string): boolean {
  return mode === 'follow' || mode === 'overlay';
}

/** follow/overlay are only offered when the policy carries a subscription origin. */
export function routingModeLabel(mode: string, hasOrigin: boolean): string {
  switch (mode) {
    case 'follow':
      return t(hasOrigin ? 'pol.routing.follow' : 'pol.routing.followNoOrigin');
    case 'overlay':
      return t('cfg.owned.policy.overlay');
    case 'replace':
      return t('cfg.owned.policy.replace');
    default:
      return t('cfg.config.routing.unset');
  }
}

export function routingUpstreamMissing(policy?: RoutingPolicyLike | null): boolean {
  if (!policy) return false;
  if (!requiresUpstream(policy.mode)) return false;
  return !policy.origin || (policy.subscriptionRules ?? []).length === 0;
}

/**
 * Mirrors the backend effective projection. Overlay drops a dormant local
 * fallback because NormalizeModeTransition strips it and the subscription
 * layer owns the only effective Final.
 */
export function projectRoutingRows(policy?: RoutingPolicyLike | null): RoutingRow[] {
  if (!policy) return [];
  const projected = effectiveRoutingRules(policy);
  const rows = policy.mode === 'overlay'
    ? projected.filter(({ rule, layer }) => !(layer === 'local' && rule.isFinal))
    : projected;
  return rows.map(({ rule, layer }, index) => ({
    rule: { ...rule, ruleSetIds: rule.ruleSetIds ?? null },
    layer,
    index: index + 1,
    editable: layer === 'local' && policy.mode !== 'follow',
  }));
}

export type RoutingCatalogItem = {
  id: string;
  name: string;
  mode: string;
  modeLabel: string;
  hasOrigin: boolean;
  upstreamMissing: boolean;
  referenceCount: number;
  effectiveRuleCount: number;
  finalName: string;
  missingRuleSetCount: number;
};

export function countPolicyReferences(
  policyId: string,
  configurations: readonly Pick<RoutingConfigLike, 'routingPolicyRef'>[],
): number {
  return configurations.filter((config) => config.routingPolicyRef === policyId).length;
}

export function buildRoutingCatalogItem(
  policy: RoutingPolicyLike,
  referenceCount = 0,
  knownRuleSetIds?: ReadonlySet<string>,
): RoutingCatalogItem {
  const rows = projectRoutingRows(policy);
  const final = rows.find((row) => row.rule.isFinal);
  const finalName = final?.rule.name.trim();
  const missingRuleSetIds = new Set<string>();
  if (knownRuleSetIds) {
    for (const row of rows) {
      for (const id of row.rule.ruleSetIds ?? []) {
        if (!knownRuleSetIds.has(id)) missingRuleSetIds.add(id);
      }
    }
  }
  return {
    id: policy.id,
    name: policy.name,
    mode: policy.mode,
    modeLabel: routingModeLabel(policy.mode, routingHasOrigin(policy)),
    hasOrigin: routingHasOrigin(policy),
    upstreamMissing: routingUpstreamMissing(policy),
    referenceCount,
    effectiveRuleCount: rows.filter((row) => !row.rule.isFinal).length,
    finalName: finalName ? finalName : t('pol.value.unset'),
    missingRuleSetCount: missingRuleSetIds.size,
  };
}

export function filterRoutingCatalogItems(
  items: readonly RoutingCatalogItem[],
  query: string,
): RoutingCatalogItem[] {
  const q = query.trim().toLocaleLowerCase();
  if (!q) return [...items];
  return items.filter((item) => (
    item.name.toLocaleLowerCase().includes(q)
    || item.modeLabel.toLocaleLowerCase().includes(q)
    || item.finalName.toLocaleLowerCase().includes(q)
  ));
}

export type RoutingIssueCode =
  | 'name_required'
  | 'name_too_long'
  | 'copy_name_invalid'
  | 'duplicate_rule_id'
  | 'rule_name_required'
  | 'rule_name_too_long'
  | 'rule_set_required'
  | 'outbound_required'
  | 'final_missing'
  | 'multiple_final'
  | 'final_not_last'
  | 'final_rule_set_not_allowed'
  | 'upstream_required'
  | 'local_final_not_allowed';

export type RoutingIssue = {
  code: RoutingIssueCode;
  key: MessageKey;
  params?: Params;
};

/** Matches the backend's byte limit for policy and classification names. */
const nameByteLimit = 160;

export function utf8ByteLength(value: string): number {
  return new TextEncoder().encode(value).length;
}

/**
 * Mirrors the backend policy-name path: the service trims the value before
 * `validRuleName`, so the byte limit applies to the trimmed text.
 */
export function validatePolicyName(value: string): RoutingIssue[] {
  if (!value.trim()) {
    return [{ code: 'name_required', key: 'pol.validation.nameRequired' }];
  }
  if (utf8ByteLength(value.trim()) > nameByteLimit) {
    return [{
      code: 'name_too_long',
      key: 'pol.validation.nameTooLong',
      params: { max: nameByteLimit },
    }];
  }
  return [];
}

/**
 * The copy endpoint trims first and additionally rejects "://" and control
 * characters (`validSourceName`), so validate the value it actually receives.
 */
export function validatePolicyCopyName(value: string): RoutingIssue[] {
  const trimmed = value.trim();
  const nameIssues = validatePolicyName(trimmed);
  if (nameIssues.length > 0) return nameIssues;
  if (trimmed.includes('://') || /\p{Cc}/u.test(trimmed)) {
    return [{ code: 'copy_name_invalid', key: 'pol.validation.copyNameInvalid' }];
  }
  return [];
}

type LayerFinalPolicy = 'required' | 'optional' | 'forbidden';

function pushRuleNameIssues(
  issues: RoutingIssue[],
  value: string,
  index: number,
): void {
  if (!value.trim()) {
    issues.push({
      code: 'rule_name_required',
      key: 'pol.validation.ruleNameRequired',
      params: { index },
    });
  } else if (utf8ByteLength(value) > nameByteLimit) {
    issues.push({
      code: 'rule_name_too_long',
      key: 'pol.validation.ruleNameTooLong',
      params: { index, max: nameByteLimit },
    });
  }
}

/**
 * Mirrors backend `validateRoutingLayer` / `validateDormantRoutingLayer` for a
 * single layer. `required` demands exactly one trailing fallback, `optional`
 * allows none but still pins a present fallback last, and `forbidden` rejects
 * any fallback (overlay's local layer).
 */
function validateLayer(
  issues: RoutingIssue[],
  rules: readonly RoutingRuleLike[],
  offset: number,
  finalPolicy: LayerFinalPolicy,
): void {
  rules.forEach((rule, index) => {
    pushRuleNameIssues(issues, rule.name, offset + index + 1);
    const ruleSetIds = rule.ruleSetIds ?? [];
    if (rule.isFinal) {
      if (ruleSetIds.length > 0) {
        issues.push({
          code: 'final_rule_set_not_allowed',
          key: 'pol.validation.finalRuleSetNotAllowed',
        });
      }
    } else if (ruleSetIds.length === 0) {
      issues.push({
        code: 'rule_set_required',
        key: 'pol.validation.ruleSetRequired',
        params: { name: rule.name.trim() || t('pol.value.unnamedClassification') },
      });
    }
    if (rule.outbound !== undefined && (!rule.outbound?.kind || !rule.outbound?.id)) {
      issues.push({
        code: 'outbound_required',
        key: 'pol.validation.outboundRequired',
        params: { name: rule.name.trim() || t('pol.value.unnamedClassification') },
      });
    }
  });

  if (finalPolicy === 'forbidden') {
    if (rules.some((rule) => rule.isFinal)) {
      issues.push({ code: 'local_final_not_allowed', key: 'pol.validation.localFinalNotAllowed' });
    }
    return;
  }

  const finals = rules.filter((rule) => rule.isFinal);
  if (finalPolicy === 'required' && finals.length === 0) {
    issues.push({ code: 'final_missing', key: 'pol.validation.finalMissing' });
    return;
  }
  if (finals.length > 1) {
    issues.push({ code: 'multiple_final', key: 'pol.validation.multipleFinal' });
  } else if (finals.length === 1 && !rules.at(-1)?.isFinal) {
    issues.push({ code: 'final_not_last', key: 'pol.validation.finalNotLast' });
  }
}

/**
 * Local structural validation aligned with the backend. The backend remains
 * authoritative: per-layer rule-count ceilings (1000) and rule-set existence
 * are intentionally left to it rather than duplicated here.
 */
export function validateRoutingDraft(policy: RoutingPolicyLike): RoutingIssue[] {
  const issues: RoutingIssue[] = [...validatePolicyName(policy.name)];

  const local = policy.localRules ?? [];
  const subscription = policy.subscriptionRules ?? [];
  const seen = new Set<string>();
  for (const rule of [...local, ...subscription]) {
    if (!rule.id) continue;
    if (seen.has(rule.id)) {
      issues.push({ code: 'duplicate_rule_id', key: 'pol.validation.duplicateRuleId', params: { id: rule.id } });
    } else {
      seen.add(rule.id);
    }
  }

  const upstreamMissing = requiresUpstream(policy.mode)
    && (!policy.origin || subscription.length === 0);
  if (upstreamMissing) {
    issues.push({ code: 'upstream_required', key: 'pol.validation.upstreamRequired' });
  }

  switch (policy.mode) {
    case 'replace':
      // A replace policy always owns a local final, even when the layer is
      // empty; otherwise the backend rejects it with FINAL_CLASSIFICATION_REQUIRED.
      validateLayer(issues, local, 0, 'required');
      // The backend still validates an inactive subscription layer when non-empty.
      if (subscription.length > 0) {
        validateLayer(issues, subscription, local.length, 'required');
      }
      break;
    case 'overlay':
      validateLayer(issues, local, 0, 'forbidden');
      if (!upstreamMissing) validateLayer(issues, subscription, local.length, 'required');
      break;
    case 'follow':
      // Dormant local rules are kept but must still be structurally valid.
      validateLayer(issues, local, 0, 'optional');
      if (!upstreamMissing) validateLayer(issues, subscription, 0, 'required');
      break;
    default:
      validateLayer(issues, local, 0, 'optional');
      validateLayer(issues, subscription, local.length, 'optional');
      break;
  }

  return issues;
}

export function formatRoutingIssues(issues: readonly RoutingIssue[]): string[] {
  return issues.map((issue) => t(issue.key, issue.params));
}

export function localLayerEditable(mode: string): boolean {
  return mode === 'replace' || mode === 'overlay';
}

export function routingPrerequisites(
  config: { scope?: readonly unknown[] | null; groups?: readonly unknown[] | null } | undefined,
  ruleSetsCount: number,
): { hasOutbounds: boolean; hasRuleSets: boolean; ready: boolean } {
  const hasOutbounds = Boolean(config && ((config.scope?.length ?? 0) > 0 || (config.groups?.length ?? 0) > 0));
  const hasRuleSets = ruleSetsCount > 0;
  return { hasOutbounds, hasRuleSets, ready: hasOutbounds && hasRuleSets };
}

/**
 * Reconciles a classification's saved rule-set order with a picker selection.
 * Existing entries keep their positions, removed entries disappear, and newly
 * picked entries append at the end. The save order is the routing priority.
 */
export function reconcileRuleSetReferences(
  current: readonly string[],
  selection: readonly string[],
): string[] {
  const selected = new Set(selection);
  const result = current.filter((id) => selected.has(id));
  const kept = new Set(result);
  for (const id of selection) {
    if (!kept.has(id)) {
      kept.add(id);
      result.push(id);
    }
  }
  return result;
}

/** Moves one saved rule-set reference without touching the others. */
export function moveRuleSetReference(
  ids: readonly string[],
  from: number,
  to: number,
): string[] {
  const next = [...ids];
  if (from < 0 || from >= next.length || to < 0 || to >= next.length || from === to) return next;
  const [moving] = next.splice(from, 1);
  next.splice(to, 0, moving);
  return next;
}

/** Removes exactly the addressed reference and keeps the remaining order. */
export function removeRuleSetReference(ids: readonly string[], id: string): string[] {
  return ids.filter((item) => item !== id);
}

export function makeFinalRule(
  id: string,
  name: string,
  outbound: { kind: string; id: string } = { kind: 'builtin', id: 'DIRECT' },
): RoutingRuleLike {
  return { id, name, ruleSetIds: [], outbound, isFinal: true };
}

export function makeLocalRule(
  id: string,
  name: string,
  outbound: { kind: string; id: string } = { kind: 'builtin', id: 'DIRECT' },
): RoutingRuleLike {
  return { id, name, ruleSetIds: [], outbound, isFinal: false };
}

/** New rules land before the pinned fallback; a second fallback is refused. */
export function insertLocalRule(
  rules: readonly RoutingRuleLike[],
  rule: RoutingRuleLike,
): RoutingRuleLike[] {
  const next = [...rules];
  if (rule.isFinal) {
    if (next.some((item) => item.isFinal)) return next;
    return [...next, rule];
  }
  const finalIndex = next.findIndex((item) => item.isFinal);
  if (finalIndex < 0) next.push(rule);
  else next.splice(finalIndex, 0, rule);
  return next;
}

/** Movement is confined to the editable local layer and never crosses Final. */
export function moveLocalRule(
  rules: readonly RoutingRuleLike[],
  from: number,
  to: number,
): RoutingRuleLike[] {
  const next = [...rules];
  if (from < 0 || from >= next.length || to < 0 || to >= next.length || from === to) return next;
  if (next[from].isFinal) return next;
  const finalIndex = next.findIndex((item) => item.isFinal);
  const maxIndex = finalIndex >= 0 ? finalIndex - 1 : next.length - 1;
  if (to > maxIndex) return next;
  const [moving] = next.splice(from, 1);
  next.splice(to, 0, moving);
  return next;
}

/** The pinned final fallback can never be removed. */
export function removeLocalRule(
  rules: readonly RoutingRuleLike[],
  id: string,
): RoutingRuleLike[] {
  return rules.filter((rule) => rule.isFinal || rule.id !== id);
}

/** Explicit repair for overlay's illegal local fallback (never silent). */
export function stripLocalFinal(rules: readonly RoutingRuleLike[]): RoutingRuleLike[] {
  return rules.filter((rule) => !rule.isFinal);
}

/** replace -> overlay drops the dormant local fallback, matching the backend. */
export function switchRoutingMode<T extends RoutingPolicyLike>(policy: T, nextMode: string): T {
  if (policy.mode === nextMode) return policy;
  if (nextMode === 'overlay') {
    return {
      ...policy,
      mode: nextMode,
      localRules: stripLocalFinal(policy.localRules ?? []),
    } as T;
  }
  return { ...policy, mode: nextMode } as T;
}

export type PolicyUsageLike = {
  configId: string;
  configName: string;
  bindingState: string;
  targetSummary?: string[] | null;
};

export type PolicyUsageView = {
  id: string;
  configId: string;
  configName: string;
  bindingState: string;
  stateLabel: string;
  targets: string[];
};

export function bindingStateTone(state: string): 'success' | 'warn' | 'danger' | 'muted' {
  switch (state) {
    case 'ok':
      return 'success';
    case 'missing_binding':
      return 'warn';
    case 'missing_policy':
    case 'incompatible':
      return 'danger';
    default:
      return 'muted';
  }
}

export function mapPolicyUsage(
  usage?: readonly PolicyUsageLike[] | null,
): PolicyUsageView[] {
  return (usage ?? []).map((item) => ({
    id: item.configId,
    configId: item.configId,
    configName: item.configName,
    bindingState: item.bindingState,
    stateLabel: bindingStateLabel(item.bindingState),
    targets: [...(item.targetSummary ?? [])],
  }));
}

export type RoutingScopeResolution =
  | { state: 'bound'; config: RoutingConfigLike; policy: RoutingPolicyLike }
  | { state: 'unbound'; config: RoutingConfigLike }
  | { state: 'missing'; config: RoutingConfigLike; ref: string };

/** Resolves the `configScopeId` entry: bound policy, unbound, or missing ref. */
export function resolveRoutingScope(
  config: RoutingConfigLike | undefined,
  policies: readonly RoutingPolicyLike[],
): RoutingScopeResolution | undefined {
  if (!config) return undefined;
  const ref = config.routingPolicyRef?.trim();
  if (!ref) return { state: 'unbound', config };
  const policy = policies.find((item) => item.id === ref);
  return policy
    ? { state: 'bound', config, policy }
    : { state: 'missing', config, ref };
}
